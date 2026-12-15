package server

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/serverclaim"
	"github.com/dualface/kander/v2/internal/statemachine/servergrouplease"
	"github.com/dualface/kander/v2/internal/statemachine/serverintegration"
)

const maxStartupLeaseRefreshPasses = 3

var (
	boundaryRefreshStartupLeases = (*project).refreshStartupLeases
	enforceStartupLeaseBarrier   = (*Server).enforceStartupLeasePublicationBarrier
)

func (p *project) startupLeases() error {
	if p.server.closing.Load() {
		return closingError()
	}
	now := p.server.now()
	deadline := now.Add(p.server.ttl)
	var taskCount, groupCount, integrationCount int
	err := p.writeTx(context.Background(), func(tx *board.Tx) error {
		claims, err := tx.ListClaims()
		if err != nil {
			return err
		}
		for _, sc := range claims {
			r, err := claimRecordFromStored(sc)
			if err != nil {
				return err
			}
			k, err := p.projectClaim(r, true, true)
			if err != nil {
				return err
			}
			if !k.step(serverclaim.Startup{}) {
				continue
			}
			if !r.ExpiresAt.Before(deadline) {
				continue
			}
			r.ExpiresAt = deadline
			if err := p.writeClaimTx(tx, r); err != nil {
				return err
			}
			taskCount++
		}

		groupClaims, err := tx.ListGroupClaims()
		if err != nil {
			return err
		}
		for _, sc := range groupClaims {
			r, err := groupClaimRecordFromStored(sc)
			if err != nil {
				return err
			}
			k := p.projectGroup(r, true, nil)
			if !k.step(servergrouplease.Startup{}) {
				continue
			}
			if !r.ExpiresAt.Before(deadline) {
				continue
			}
			r.ExpiresAt = deadline
			if err := p.writeGroupClaimTx(tx, sc.GroupID, r); err != nil {
				return err
			}
			groupCount++
		}

		docs, err := tx.ListGroupDocuments(serviceGroup, "integrations/")
		if err != nil {
			return err
		}
		for _, doc := range docs {
			rest, ok := strings.CutPrefix(doc, "integrations/")
			if !ok {
				continue
			}
			id, ok := strings.CutSuffix(rest, "/current.json")
			if !ok || strings.Contains(id, "/") {
				continue
			}
			var r integrationRecord
			found, err := p.readServiceJSON(&tx.ReadTx, doc, &r)
			if err != nil || !found {
				if err != nil {
					return err
				}
				continue
			}
			k, err := p.projectIntegration(r.Value, true, nil)
			if err != nil {
				return err
			}
			if !k.step(serverintegration.Startup{}) {
				continue
			}
			if !r.Value.ExpiresAt.Before(deadline) {
				continue
			}
			r.Value.ExpiresAt = deadline
			if err := p.putServiceJSON(tx, doc, r); err != nil {
				return err
			}
			integrationCount++
		}
		return nil
	})
	if err != nil {
		return err
	}
	p.startupLeaseFloor = deadline
	if taskCount > 0 || groupCount > 0 || integrationCount > 0 {
		p.log().Info("active leases extended for server startup", "tasks", taskCount, "groups", groupCount, "integrations", integrationCount, "expires_at", deadline.Format(time.RFC3339))
	}
	return nil
}

func (p *project) startupLeaseHealthy(now time.Time) bool {
	return p.startupLeaseFloor.Sub(now) > p.server.ttl/2
}

func (p *project) refreshStartupLeases() error {
	return p.startupLeases()
}

func (s *Server) activateServing() {
	s.servingOnce.Do(func() {
		s.refreshServingLeases()
	})
}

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
