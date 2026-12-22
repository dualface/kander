package server

import (
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/boardrecovery"
)

const (
	openRetryInitial   = time.Second
	openRetryMax       = time.Minute
	openRetryRepeatMax = 10 * time.Minute
)

type unopenedProject struct {
	openMu     sync.Mutex
	info       api.Project
	dir        string
	err        error
	since      time.Time
	attempts   int
	loggedAt   time.Time
	loggedText string
}

func unopenedError(name string) *api.Error {
	return apiError(api.CodeNotReady, "project "+name+" is not open: the server failed to open it and tries again; the service operator finds the cause in the server log")
}

var retiredCardPattern = regexp.MustCompile(`[0-9]{8}-[a-z0-9-]+-task`)

func openFailureCause(err error) string {
	text := []rune(strings.Join(strings.Fields(err.Error()), " "))
	if len(text) > 300 {
		return string(text[:300]) + "..."
	}
	return string(text)
}

func unopenedProjectError(u *unopenedProject) *api.Error {
	if u != nil && errors.Is(u.err, errAutoMigrationFailed) {
		return apiError(api.CodeNotReady, "project "+u.info.Name+": automatic migration from the legacy v2-beta layout failed; see the server log; restart the server to retry")
	}
	if u != nil && errors.Is(u.err, errLegacyV2BetaLayout) {
		return apiError(api.CodeNotReady, "project "+u.info.Name+" uses the legacy v2-beta file layout; start the online server to migrate it automatically, or run `kander server maintain --project "+u.info.Name+" --maintenance` to migrate it to project.sqlite")
	}
	if u.err == nil {
		return unopenedError(u.info.Name)
	}
	cause := openFailureCause(u.err)
	if strings.Contains(u.err.Error(), config.Text("board.groups_retired")) {
		card := "<task-id>"
		if id := retiredCardPattern.FindString(u.err.Error()); id != "" {
			card = id
		}
		return apiError(api.CodeNotReady, "project "+u.info.Name+" is not open.\n"+
			"Cause: card "+card+" still belongs to a retired task group and blocks the project's recovery.\n"+
			"Next steps on the server host:\n"+
			"  1. Upgrade Kander to the latest version (Homebrew: brew upgrade dualface/tap/kander-beta).\n"+
			"  2. Restart the server: kander server restart\n"+
			"  3. Once the project opens, convert or trash the card: kander show "+card)
	}
	return apiError(api.CodeNotReady, "project "+u.info.Name+" is not open.\n"+
		"Cause: "+cause+"\n"+
		"The server retries every minute.\n"+
		"Next steps on the server host:\n"+
		"  1. Find the data directory: kander server status\n"+
		"  2. Read the errors for "+u.info.Name+" in server.log in that directory and fix the cause.\n"+
		"  3. Restart the server: kander server restart")
}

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

func (s *Server) discardUnpublished(id string, p *project) {
	if p != nil {
		if err := p.discardOpen(); err != nil {
			s.log.Error("closing unpublished project failed", "project", id, "error", err)
		}
	}
}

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
		if done := s.tryReopenProject(u, &delay); done {
			return
		}
	}
}

func (s *Server) tryReopenProject(u *unopenedProject, delay *time.Duration) bool {
	u.openMu.Lock()
	defer u.openMu.Unlock()
	s.mu.Lock()
	if s.closing.Load() {
		s.mu.Unlock()
		return true
	}
	revision := s.bindingRevisions[u.info.ID]
	renameRev := s.renameRevisions[u.info.ID]
	s.mu.Unlock()
	p, err := s.openProject(u.info, u.dir, revision, renameRev, true)
	s.mu.Lock()
	u.attempts++
	if err == nil && !p.startupLeaseHealthy(s.now()) {
		err = errors.New("startup lease reserve below threshold before project publication")
	}
	if err != nil {
		s.discardUnpublished(u.info.ID, p)
		if s.closing.Load() {
			s.mu.Unlock()
			return true
		}
		limit := openRetryMax
		if err.Error() == u.err.Error() {
			limit = openRetryRepeatMax
		}
		*delay, u.err = min(2*(*delay), limit), err
		s.logOpenFailure(u)
		s.mu.Unlock()
		return false
	}
	next, _ := boardrecovery.Step(boardrecovery.Initial(boardrecovery.Params{}), boardrecovery.ReopenPublish{Closing: s.closing.Load()}, boardrecovery.Params{})
	if !boardrecovery.ServesRequests(next, boardrecovery.Params{}) {
		s.mu.Unlock()
		s.discardUnpublished(u.info.ID, p)
		return true
	}
	s.projects[u.info.ID], s.byName[u.info.Name] = p, u.info.ID
	delete(s.unopened, u.info.ID)
	delete(s.unopenedByName, u.info.Name)
	s.mu.Unlock()
	s.hosts.notify()
	s.log.Info("project opened", "project", u.info.ID, "name", u.info.Name, "attempts", u.attempts, "failing_since", u.since)
	return true
}
