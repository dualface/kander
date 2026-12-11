package server

import (
	"errors"
	"path/filepath"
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
	deadline := p.server.now().Add(p.server.ttl)
	if err := p.extendActiveLeases(func(expires time.Time) (time.Time, bool) {
		return deadline, expires.Before(deadline)
	}, func(err error) error { return err }); err != nil {
		return err
	}
	p.startupLeaseFloor = deadline
	return nil
}

// startupLeaseLive reports whether every active lease extended by startupLeases
// is still strictly unexpired at now.
func (p *project) startupLeaseLive(now time.Time) bool {
	return now.Before(p.startupLeaseFloor)
}

// refreshStartupLeases re-extends active leases at a publication boundary
// (after reconcileIndex in project.open, during Server.load's publication
// barrier, and after in-process recovery claim settlement + index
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

// enforceStartupLeasePublicationBarrier ensures that every opened project in
// s.projects still has startupLeaseLive(s.now()) == true at the exact moment
// Server.load returns to begin HTTP serving. Because refreshing a sibling
// project (including its dirty task-index rows) can consume time past an
// earlier project's TTL, this runs up to maxStartupLeaseRefreshPasses passes
// re-refreshing any lapsed project, isolates projects that repeatedly exceed
// one full TTL on their own refresh so they cannot starve healthy siblings, and
// applies a final fail-closed gate isolating any remaining project whose lease
// floor is not strictly after s.now().
func (s *Server) enforceStartupLeasePublicationBarrier(projects []api.Project) {
	isolate := func(info api.Project, p *project, err error) {
		delete(s.projects, info.ID)
		delete(s.byName, info.Name)
		if closeErr := p.discardOpen(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
		u := &unopenedProject{info: info, err: err, since: s.now(), attempts: 1}
		s.unopened[info.ID] = u
		s.logOpenFailure(u)
	}
	selfExceeded := map[string]int{}
	for pass := 0; pass < maxStartupLeaseRefreshPasses; pass++ {
		refreshed := false
		for _, info := range projects {
			p, ok := s.projects[info.ID]
			if !ok || p.startupLeaseLive(s.now()) {
				continue
			}
			refreshed = true
			if err := boundaryRefreshStartupLeases(p); err != nil {
				isolate(info, p, err)
				continue
			}
			if !p.startupLeaseLive(s.now()) {
				selfExceeded[info.ID]++
				if selfExceeded[info.ID] >= 2 {
					isolate(info, p, errors.New("startup lease refresh repeatedly exceeded lease TTL"))
				}
			}
		}
		if !refreshed {
			break
		}
	}
	// Final fail-closed gate: never expose an opened project whose lease floor
	// is no longer strictly after the publication clock.
	for {
		isolatedAny := false
		readyNow := s.now()
		for _, info := range projects {
			p, ok := s.projects[info.ID]
			if !ok {
				continue
			}
			if !p.startupLeaseLive(readyNow) {
				isolatedAny = true
				isolate(info, p, errors.New("startup lease floor expired before server became ready"))
			}
		}
		if !isolatedAny {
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
