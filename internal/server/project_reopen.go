package server

import (
	"errors"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/boardrecovery"
)

const (
	openRetryInitial   = time.Second
	openRetryMax       = time.Minute
	openRetryRepeatMax = 10 * time.Minute
)

// unopenedProject retains registry metadata without exposing a partial project.
// Its mutable fields and membership in unopened are protected by Server.mu.
type unopenedProject struct {
	info       api.Project
	err        error
	since      time.Time
	attempts   int
	loggedAt   time.Time
	loggedText string
}

func unopenedError(name string) *api.Error {
	return apiError(api.CodeNotReady, "project "+name+" is not open: the server failed to open it and tries again; the service operator finds the cause in the server log")
}

// logOpenFailure uses the server clock. Open calls it before workers start;
// retry workers call it under s.mu, so one failure owns each ERROR interval.
func (s *Server) logOpenFailure(u *unopenedProject) {
	now, text := s.now(), u.err.Error()
	switch {
	case u.attempts == 1 || text != u.loggedText:
		message := "project failed to open"
		var b *board.Error
		if errors.As(u.err, &b) && b.Code == "board.transaction_conflict" {
			message = "unfinished board transaction cannot be replayed; the service operator must inspect the evidence"
		}
		s.log.Error(message, "project", u.info.ID, "name", u.info.Name, "attempt", u.attempts, "error", u.err)
	case now.Sub(u.loggedAt) >= 10*time.Minute:
		s.log.Error("project still failing to open", "project", u.info.ID, "name", u.info.Name, "attempts", u.attempts, "failing_since", u.since, "error", u.err)
	default:
		s.log.Debug("project open retry failed", "project", u.info.ID, "attempt", u.attempts, "error", u.err)
		return
	}
	u.loggedAt, u.loggedText = now, text
}

// reopenProject makes a fresh project on every attempt and never holds s.mu
// during board I/O. Close cancels waits and joins any in-flight attempt.
func (s *Server) reopenProject(u *unopenedProject) {
	delay := openRetryInitial
	for {
		wait := delay
		if s.openRetryDelay != nil {
			wait = s.openRetryDelay(u.attempts, delay)
		}
		timer := time.NewTimer(wait)
		select {
		case <-s.shutdown.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		s.mu.Lock()
		if s.closing.Load() {
			s.mu.Unlock()
			return
		}
		revision := s.bindingRevisions[u.info.ID]
		s.mu.Unlock()
		p, err := s.openProject(u.info, revision, true)
		s.mu.Lock()
		u.attempts++
		if err == nil && !p.startupLeaseHealthy(s.now()) {
			err = errors.New("startup lease reserve below threshold before project publication")
		}
		if err != nil {
			if p != nil {
				if closeErr := p.discardOpen(); closeErr != nil {
					s.log.Error("closing unpublished project failed", "project", u.info.ID, "error", closeErr)
				}
			}
			if s.closing.Load() {
				s.mu.Unlock()
				return
			}
			limit := openRetryMax
			if err.Error() == u.err.Error() {
				limit = openRetryRepeatMax
			}
			delay = min(2*delay, limit)
			u.err = err
			s.logOpenFailure(u)
			s.mu.Unlock()
			continue
		}
		next, _ := boardrecovery.Step(
			boardrecovery.Initial(boardrecovery.Params{}),
			boardrecovery.ReopenPublish{Closing: s.closing.Load()},
			boardrecovery.Params{},
		)
		if !boardrecovery.ServesRequests(next, boardrecovery.Params{}) {
			s.mu.Unlock()
			if p != nil {
				if closeErr := p.discardOpen(); closeErr != nil {
					s.log.Error("closing unpublished project failed", "project", u.info.ID, "error", closeErr)
				}
			}
			return
		}
		s.projects[u.info.ID] = p
		s.byName[u.info.Name] = u.info.ID
		delete(s.unopened, u.info.ID)
		s.mu.Unlock()
		s.hosts.notify()
		s.log.Info("project opened", "project", u.info.ID, "name", u.info.Name, "attempts", u.attempts, "failing_since", u.since)
		return
	}
}
