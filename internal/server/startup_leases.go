package server

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/serverclaim"
	"github.com/dualface/kander/v2/internal/statemachine/servergrouplease"
	"github.com/dualface/kander/v2/internal/statemachine/serverintegration"
)

const maxStartupLeaseRefreshPasses = 3

// boundaryRefreshStartupLeases and enforceStartupLeaseBarrier are publication-
// boundary hooks overridden only by kernel negative-control tests.
var (
	boundaryRefreshStartupLeases = (*project).refreshStartupLeases
	enforceStartupLeaseBarrier   = (*Server).enforceStartupLeasePublicationBarrier
)

// startupLeases gives every active lease of the project (task claims, group
// leases, and integration target leases) at least one TTL from now, through
// each kernel's startup event. The server's downtime is not the holders'
// fault, so it never opens a takeover. A lease that had already lapsed before
// the server stopped is extended as well: a crashed server records no stop
// time, and the cost is that a takeover waits one more TTL. RenewedAt stays,
// since no holder renewed. Each record is written on its own, as
// reconcileClaims writes claims; a failed write stops the project from
// opening, and opening it again repeats the same writes.
func (p *project) startupLeases() error {
	if p.server.closing.Load() {
		return closingError()
	}
	deadline := p.server.now().Add(p.server.ttl)
	if err := p.extendActiveLeases(func(expires time.Time) (time.Time, bool) {
		return deadline, expires.Before(deadline)
	}, func(err error) error { return err }); err != nil {
		return err
	}
	p.startupLeaseFloor = deadline
	return nil
}

// startupLeaseHealthy reports whether every active lease extended by
// startupLeases still retains strictly more than half a TTL of reserve at now
// (preventing near-expiry pass-through such as 1s remaining after slow startup).
func (p *project) startupLeaseHealthy(now time.Time) bool {
	return p.startupLeaseFloor.Sub(now) > p.server.ttl/2
}

// refreshStartupLeases re-extends active leases at a publication boundary
// (after reconcileIndex in project.open, during Server.load and serving
// activation barriers, and after in-process recovery claim settlement + index
// reconciliation) and refreshes any dirty task-index rows whose claim expiry
// moved. When the server clock has not advanced past the earlier extension,
// no lease file or index row is written.
func (p *project) refreshStartupLeases() error {
	if err := p.startupLeases(); err != nil {
		return err
	}
	if p.index != nil && len(p.indexDirty) > 0 {
		if err := p.refreshIndex(); err != nil {
			return err
		}
		clear(p.indexDirty)
	}
	return nil
}

// activateServing runs the serving-activation startup lease publication
// barrier at most once per opened Server, shared across RunForeground
// (immediately before httpServer.Serve) and every embedded Handler() on first
// request admission. Concurrent first requests wait for the single barrier to
// finish before entering any route handler.
func (s *Server) activateServing() {
	s.servingOnce.Do(func() {
		s.refreshServingLeases()
	})
}

// refreshServingLeases re-enforces the startup lease publication barrier when
// HTTP request serving activates (RunForeground immediately before
// httpServer.Serve and embedded Handler() on first request admission). If
// Open() already left every opened project with > ttl/2 reserve, this performs
// zero disk or index writes; if port binding, listen-record persistence, Ready
// callbacks, or delayed host setup eroded the reserve, it refreshes stale
// projects (or isolates chronically slow ones) before requests are served.
// Registration under s.mu ensures Server.Close waits for any in-flight
// activation pass before releasing server.lock.
func (s *Server) refreshServingLeases() {
	if s.maintenance != nil || s.offlineImportProject != "" {
		return
	}
	s.mu.Lock()
	if s.closing.Load() || len(s.projects) == 0 {
		s.mu.Unlock()
		return
	}
	projects := make([]api.Project, 0, len(s.projects))
	for _, p := range s.projects {
		projects = append(projects, p.info)
	}
	s.servingWorkers.Add(1)
	s.mu.Unlock()
	defer s.servingWorkers.Done()
	slices.SortFunc(projects, func(a, b api.Project) int { return strings.Compare(a.ID, b.ID) })
	enforceStartupLeaseBarrier(s, projects)
}

// enforceStartupLeasePublicationBarrier ensures that every opened project in
// s.projects retains startupLeaseHealthy(s.now()) (> ttl/2 reserve) at the
// publication boundary (end of Server.load and serving activation). Refreshing
// a sibling project can consume time past an earlier project's reserve, so this
// runs up to maxStartupLeaseRefreshPasses passes re-refreshing any project at
// <= ttl/2 reserve, isolates projects that repeatedly fail to retain > ttl/2
// reserve after their own refresh, and applies a final fail-closed gate
// isolating any remaining project below the reserve threshold.
func (s *Server) enforceStartupLeasePublicationBarrier(projects []api.Project) {
	lookup := func(id string) (*project, bool) {
		s.mu.Lock()
		p, ok := s.projects[id]
		s.mu.Unlock()
		return p, ok
	}
	isolate := func(info api.Project, p *project, err error) {
		s.mu.Lock()
		if s.closing.Load() {
			s.mu.Unlock()
			return
		}
		cur, ok := s.projects[info.ID]
		if !ok || cur != p {
			s.mu.Unlock()
			return
		}
		delete(s.projects, info.ID)
		delete(s.byName, info.Name)
		u := &unopenedProject{info: info, err: err, since: s.now(), attempts: 1}
		s.unopened[info.ID] = u
		s.logOpenFailure(u)
		s.mu.Unlock()
		p.mu.Lock()
		if closeErr := p.discardOpen(); closeErr != nil {
			s.log.Error("closing isolated project failed", "project", info.ID, "error", closeErr)
		}
		p.mu.Unlock()
		// Start background reopening only after p.discardOpen closes SQLite
		// and while holding s.mu so WaitGroup.Add cannot race with s.Close.
		s.mu.Lock()
		if s.ready.Load() && !s.closing.Load() && s.unopened[info.ID] == u {
			s.openWorkers.Go(func() { s.reopenProject(u) })
		}
		s.mu.Unlock()
	}
	selfExceeded := map[string]int{}
	for pass := 0; pass < maxStartupLeaseRefreshPasses; pass++ {
		if s.closing.Load() {
			return
		}
		refreshed := false
		for _, info := range projects {
			if s.closing.Load() {
				return
			}
			p, ok := lookup(info.ID)
			if !ok {
				continue
			}
			p.mu.Lock()
			if s.closing.Load() {
				p.mu.Unlock()
				return
			}
			if p.startupLeaseHealthy(s.now()) {
				p.mu.Unlock()
				continue
			}
			refreshed = true
			err := boundaryRefreshStartupLeases(p)
			healthyAfter := err == nil && p.startupLeaseHealthy(s.now())
			closingNow := s.closing.Load()
			p.mu.Unlock()
			if closingNow {
				return
			}
			if err != nil {
				isolate(info, p, err)
				continue
			}
			if !healthyAfter {
				selfExceeded[info.ID]++
				if selfExceeded[info.ID] >= 2 {
					isolate(info, p, errors.New("startup lease refresh repeatedly eroded lease reserve"))
				}
			}
		}
		if !refreshed {
			break
		}
	}
	// Final fail-closed gate: never expose an opened project whose remaining
	// startup lease reserve is <= ttl/2 at the publication clock.
	for {
		if s.closing.Load() {
			return
		}
		isolatedAny := false
		var minFloor time.Time
		for _, info := range projects {
			if s.closing.Load() {
				return
			}
			p, ok := lookup(info.ID)
			if !ok {
				continue
			}
			p.mu.Lock()
			if s.closing.Load() {
				p.mu.Unlock()
				return
			}
			floor := p.startupLeaseFloor
			healthy := p.startupLeaseHealthy(s.now())
			p.mu.Unlock()
			if !healthy {
				isolatedAny = true
				isolate(info, p, errors.New("startup lease reserve below threshold before server became ready"))
				continue
			}
			if minFloor.IsZero() || floor.Before(minFloor) {
				minFloor = floor
			}
		}
		if !isolatedAny && (minFloor.IsZero() || minFloor.Sub(s.now()) > s.ttl/2) {
			break
		}
	}
}

// leaseExtension returns the new expiry of an active lease, and false to leave
// the lease as it is.
type leaseExtension func(expires time.Time) (time.Time, bool)

// extendActiveLeases moves the expiry of every active task claim, group lease,
// and integration target lease as extend decides. A record is active when its
// kernel accepts the startup event: the formal model names that event for a
// server start, and a board import that held the project lock uses it with the
// same meaning, since in both cases the server was unavailable to the holders
// through no fault of theirs. Only ExpiresAt changes; RenewedAt stays, since
// no holder renewed. fail receives every error; it returns nil to go on with
// the next record or the error to stop.
func (p *project) extendActiveLeases(extend leaseExtension, fail func(error) error) error {
	kinds := []struct {
		dir, suffix string
		kind        fs.Kind
		extend      func(string, leaseExtension) error
	}{
		{"claims", ".json", fs.KindFile, p.extendClaim},
		{"group-claims", ".json", fs.KindFile, p.extendGroupLease},
		{"integrations", "", fs.KindDirectory, p.extendIntegrationLease},
	}
	for _, k := range kinds {
		names, err := p.serviceNames(k.dir, k.suffix, k.kind)
		if err != nil {
			if err := fail(err); err != nil {
				return err
			}
			continue
		}
		for _, name := range names {
			if p.server.closing.Load() {
				return closingError()
			}
			if err := k.extend(name, extend); err != nil {
				if err := fail(err); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (p *project) extendClaim(task string, extend leaseExtension) error {
	r, found, err := p.readClaim(task)
	if err != nil {
		return err
	}
	k, err := p.projectClaim(r, found, false)
	if err != nil {
		return err
	}
	if !k.step(serverclaim.Startup{}) {
		return nil
	}
	expires, ok := extend(r.ExpiresAt)
	if !ok {
		return nil
	}
	r.ExpiresAt = expires
	return p.writeClaim(r)
}

func (p *project) extendGroupLease(group string, extend leaseExtension) error {
	r, found, err := p.readGroupClaim(group)
	if err != nil {
		return err
	}
	if !p.projectGroup(r, found, nil).step(servergrouplease.Startup{}) {
		return nil
	}
	expires, ok := extend(r.ExpiresAt)
	if !ok {
		return nil
	}
	r.ExpiresAt = expires
	return writeJSON(p.root, servicePath(groupClaimName(group)), r)
}

func (p *project) extendIntegrationLease(id string, extend leaseExtension) error {
	record, found, err := p.readIntegration(id)
	if err != nil || !found {
		return err
	}
	k, err := p.projectIntegration(record.Value, true, nil)
	if err != nil {
		return err
	}
	if !k.step(serverintegration.Startup{}) {
		return nil
	}
	expires, ok := extend(record.Value.ExpiresAt)
	if !ok {
		return nil
	}
	record.Value.ExpiresAt = expires
	return writeJSON(p.root, servicePath(integrationName(id)), record)
}

// serviceNames lists the entries of one kind below a service directory, with
// suffix trimmed from their names. A missing directory has no entries.
func (p *project) serviceNames(dir, suffix string, kind fs.Kind) ([]string, error) {
	path := filepath.Join(p.root, servicePath(dir))
	exists, err := fs.DirectoryExists(p.root, path)
	if err != nil || !exists {
		return nil, err
	}
	entries, err := fs.ListDirectory(p.root, path)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if entry.Kind == kind && strings.HasSuffix(entry.Name, suffix) {
			names = append(names, strings.TrimSuffix(entry.Name, suffix))
		}
	}
	return names, nil
}
