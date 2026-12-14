package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

var errInterruptedPublication = errors.New("injected board publication failure")

func openRecoveryTest(t *testing.T, logger *slog.Logger) (*Server, *httptest.Server, *indexTestClock) {
	t.Helper()
	clock := &indexTestClock{}
	clock.seconds.Store(time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC).Unix())
	s, err := Open(Options{DataDir: t.TempDir(), Now: clock.now, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s.Handler())
	t.Cleanup(func() { h.Close(); _ = s.Close() })
	return s, h, clock
}

func recoveryProject(t *testing.T, s *Server, h *httptest.Server) (*project, *client.Project, string) {
	t.Helper()
	p, id := prepareTodo(t, h.URL)
	proj, err := s.project(p.ID())
	if err != nil {
		t.Fatal(err)
	}
	c, err := client.New(h.URL, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	c.Retries = 0
	return proj, c.Project(p.ID()), id
}

func recoveryClaim(t *testing.T, p *client.Project, id string) (api.Task, client.Claim) {
	t.Helper()
	g, err := p.Claim(t.Context(), "", id, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-a", Owner: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	return g.Task, client.Claim{Token: g.Token, Generation: g.Claim.Generation}
}

func failPublicationOnce(s *Server, at string) {
	failed := false // Publication runs under the project lock in these tests.
	s.publicationFault = func(stage string) error {
		if stage == at && !failed {
			failed = true
			return errInterruptedPublication
		}
		return nil
	}
}

func preparedIDs(t *testing.T, p *project) []string {
	t.Helper()
	ids, err := board.PreparedOperationIDs(p.board)
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

func onlyPreparedID(t *testing.T, p *project) string {
	t.Helper()
	ids := preparedIDs(t, p)
	if len(ids) != 1 {
		t.Fatalf("prepared IDs = %v; want one record", ids)
	}
	return ids[0]
}

func requirePending(t *testing.T, err error, id string) {
	t.Helper()
	var refusal *api.Error
	if !errors.As(err, &refusal) || refusal.Status != http.StatusServiceUnavailable ||
		refusal.Code != api.CodeNotReady || refusal.BoardCode != "board.transaction_pending" ||
		!strings.Contains(refusal.Message, id) || strings.Contains(refusal.Message, "kander server maintain") {
		t.Fatalf("expected transaction_pending for %s: %+v", id, err)
	}
}

func readRecoveryClaim(t *testing.T, p *project, id string) claimRecord {
	t.Helper()
	record, found, err := p.readClaim(id)
	if err != nil || !found {
		t.Fatalf("read claim %s: found=%v, err=%v", id, found, err)
	}
	return record
}

func requireRecoveryLease(t *testing.T, p *project, before claimRecord, now time.Time) {
	t.Helper()
	got := readRecoveryClaim(t, p, before.TaskID)
	if got.Status != api.ClaimActive || !got.ExpiresAt.Equal(now.Add(p.server.ttl)) || !got.RenewedAt.Equal(before.RenewedAt) {
		t.Fatalf("claim after recovery = %+v; want active through %v, renewed_at %v", got, now.Add(p.server.ttl), before.RenewedAt)
	}
}

func recoveryEvents(t *testing.T, p *client.Project, cursor string, reset bool) string {
	t.Helper()
	page, err := p.Events(t.Context(), cursor, 0)
	if err != nil || page.Reset != reset || page.Cursor == "" {
		t.Fatalf("events on cursor %q: %+v %v; want reset=%v", cursor, page, err, reset)
	}
	return page.Cursor
}

func waitForRecoveryList(t *testing.T, p *client.Project) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		_, err := p.List(ctx, "")
		if err == nil {
			return
		}
		if !api.IsCode(err, api.CodeIndexRebuilding) {
			t.Fatalf("waiting for list to recover: %v", err)
		}
		select {
		case <-ctx.Done():
			t.Fatal("list never recovered")
		case <-ticker.C:
		}
	}
}

func TestBoardPublicationRecoversInProcess(t *testing.T) {
	for _, stage := range []string{"prepared", "file-written", "files", "version-written", "revision"} {
		t.Run(stage, func(t *testing.T) {
			s, h, clock := openRecoveryTest(t, quietIndexLogger())
			proj, p, id := recoveryProject(t, s, h)
			task, holder := recoveryClaim(t, p, id)
			cursor := recoveryEvents(t, p, "", true)
			before := readRecoveryClaim(t, proj, id)
			var blocked atomic.Bool
			blocked.Store(true)
			s.indexFault = func(_ *project, phase string) error {
				if phase == "recover" && blocked.Load() {
					return errInterruptedPublication
				}
				return nil
			}
			s.indexRetryDelay = func(int) time.Duration { return 5 * time.Millisecond }
			failPublicationOnce(s, stage)

			const key = "interrupted-put"
			doc := api.Document{Path: "spec.md", Text: task.Text + "\nRecovery test.\n", ExpectedRevision: task.Revision}
			first, err := p.PutDocument(t.Context(), key, id, doc, &holder)
			receiptPublished := stage != "prepared" && stage != "file-written"
			if !receiptPublished {
				var failure *api.Error
				if !errors.As(err, &failure) || failure.Status < 500 || failure.Code != api.CodeInternal {
					t.Fatalf("put at %s: want an internal failure, got %+v, %v", stage, first, err)
				}
			} else if err != nil {
				t.Fatalf("put at %s must replay its staged response: %v", stage, err)
			}
			op := onlyPreparedID(t, proj)
			_, err = p.Renew(t.Context(), id, holder)
			requirePending(t, err, op)
			if _, err := p.List(t.Context(), ""); !api.IsCode(err, api.CodeIndexRebuilding) {
				t.Fatalf("list while recovery is blocked: %v", err)
			}
			_, err = p.PutDocument(t.Context(), "another-put", id, doc, &holder)
			requirePending(t, err, op)

			clock.seconds.Add(int64(2 * s.ttl / time.Second))
			blocked.Store(false)
			waitForRecoveryList(t, p)
			if left := preparedIDs(t, proj); len(left) != 0 {
				t.Fatalf("prepared operations after recovery: %v", left)
			}
			shown, err := p.Show(t.Context(), id)
			if err != nil || shown.Revision != task.Revision+1 || shown.OperationID != op || shown.Text != doc.Text {
				t.Fatalf("show after recovery = %+v, %v", shown, err)
			}
			requireRecoveryLease(t, proj, before, clock.now())
			if _, err := p.Renew(t.Context(), id, holder); err != nil {
				t.Fatalf("original holder could not renew after recovery: %v", err)
			}
			retry, err := p.PutDocument(t.Context(), key, id, doc, &holder)
			if err != nil || retry.Revision != shown.Revision || retry.OperationID != shown.OperationID {
				t.Fatalf("receipt after recovery = %+v, %v", retry, err)
			}
			if receiptPublished && (first.Revision != retry.Revision || first.OperationID != retry.OperationID) {
				t.Fatalf("first response and recovered receipt differ: %+v and %+v", first, retry)
			}
			next := api.Document{Path: "report.md", Text: "fresh write", ExpectedRevision: shown.Revision}
			if _, err := p.PutDocument(t.Context(), "", id, next, &holder); err != nil {
				t.Fatalf("new write after recovery: %v", err)
			}
			page, err := p.Events(t.Context(), cursor, 0)
			if err != nil || page.Reset || len(page.Events) != 2 {
				t.Fatalf("events after recovery on cursor %q: %+v %v; want reset=false and 2 document_updated events", cursor, page, err)
			}
			for i, ev := range page.Events {
				if ev.Type != api.EventTypeTaskDocumentUpdated || ev.TaskID != id || ev.Revision != task.Revision+uint64(i+1) {
					t.Fatalf("recovered event[%d] = %+v, want task.document_updated rev %d", i, ev, task.Revision+uint64(i+1))
				}
			}
		})
	}
}

func TestBoardRecoverySerializesWrites(t *testing.T) {
	s, h, _ := openRecoveryTest(t, quietIndexLogger())
	_, p, id := recoveryProject(t, s, h)
	task, holder := recoveryClaim(t, p, id)
	recovering, resume := make(chan struct{}), make(chan struct{})
	releaseRecovery := sync.OnceFunc(func() { close(resume) })
	defer releaseRecovery()
	s.indexFault = func(_ *project, phase string) error {
		if phase == "recover" {
			close(recovering)
			<-resume
		}
		return nil
	}
	failPublicationOnce(s, "prepared")
	doc := api.Document{Path: "spec.md", Text: task.Text + "\nRecovered change.\n", ExpectedRevision: task.Revision}
	if _, err := p.PutDocument(t.Context(), "", id, doc, &holder); !api.IsCode(err, api.CodeInternal) {
		t.Fatalf("interrupted document write: %v", err)
	}
	waitFor(t, recovering, "worker taking the project lock")

	entered := make(chan struct{})
	handler := s.Handler()
	pending := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(pending.Close)
	c, err := client.New(pending.URL, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	c.Retries = 0
	type writeResult struct {
		task api.Task
		err  error
	}
	done := make(chan writeResult, 1)
	go func() {
		next := api.Document{Path: "report.md", Text: "after recovery", ExpectedRevision: task.Revision + 1}
		written, err := c.Project(p.ID()).PutDocument(t.Context(), "", id, next, &holder)
		done <- writeResult{written, err}
	}()
	waitFor(t, entered, "write reaching the server")
	select {
	case got := <-done:
		t.Fatalf("write returned before recovery ended: %+v", got)
	case <-time.After(200 * time.Millisecond):
	}
	releaseRecovery()
	got := waitFor(t, done, "write after recovery")
	if got.err != nil || got.task.Revision != task.Revision+2 || got.task.Text != doc.Text {
		t.Fatalf("write must see the replayed card: %+v", got)
	}
}

// InterruptBoardPublication leaves the persisted cut for a restart test to
// inspect. A background index retry must not finish the pending operation.
func (s *Server) InterruptBoardPublication(stage string) {
	s.indexFault = func(_ *project, phase string) error {
		if phase == "recover" {
			return errInterruptedPublication
		}
		return nil
	}
	failPublicationOnce(s, stage)
}
