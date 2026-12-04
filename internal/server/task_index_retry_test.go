package server

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
)

func TestTaskIndexRequestsRespectRebuildBackoff(t *testing.T) {
	for _, tc := range []struct {
		name     string
		prepared bool
	}{
		{name: "successful writes"},
		{name: "rejected writes", prepared: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, h, _ := openRecoveryTest(t, quietIndexLogger())
			proj, p, id := recoveryProject(t, s, h)
			task, holder := recoveryClaim(t, p, id)
			backingOff := make(chan int, 4)
			s.indexRetryDelay = func(attempt int) time.Duration {
				backingOff <- attempt
				return time.Hour
			}
			var attempts atomic.Int32
			var failed atomic.Bool
			s.indexFault = func(_ *project, phase string) error {
				switch phase {
				case "update":
					if !tc.prepared && !failed.Swap(true) {
						return errors.New("injected refresh failure")
					}
				case "rebuild":
					attempts.Add(1)
					if !tc.prepared {
						return errors.New("injected rebuild failure")
					}
				case "recover":
					return errInterruptedPublication
				}
				return nil
			}

			assign := func(name string) error {
				_, err := p.Assign(t.Context(), "", id, api.Assign{Assignee: name})
				return err
			}
			var operation string
			if tc.prepared {
				failPublicationOnce(s, "prepared")
				doc := api.Document{Path: "report.md", Text: "interrupted", ExpectedRevision: task.Revision}
				if _, err := p.PutDocument(t.Context(), "", id, doc, &holder); !api.IsCode(err, api.CodeInternal) {
					t.Fatalf("interrupted put: %v", err)
				}
				operation = onlyPreparedID(t, proj)
			} else if err := assign("alice"); err != nil {
				t.Fatal(err)
			}

			if attempt := waitFor(t, backingOff, "rebuild backoff"); attempt != 1 {
				t.Fatalf("first backoff attempt = %d", attempt)
			}
			for _, name := range []string{"bob", "carol", "dave"} {
				if tc.prepared {
					_, err := p.Renew(t.Context(), id, holder)
					requirePending(t, err, operation)
				} else if err := assign(name); err != nil {
					t.Fatal(err)
				}
				proj.mu.Lock()
				queued := len(proj.indexWake)
				proj.mu.Unlock()
				if queued != 0 {
					t.Fatalf("request queued %d index rebuild wakeups", queued)
				}
			}
			select {
			case attempt := <-backingOff:
				t.Fatalf("request shortened backoff: attempt %d", attempt)
			case <-time.After(200 * time.Millisecond):
			}
			if got := attempts.Load(); got != 1 {
				t.Fatalf("rebuild attempts = %d; want 1", got)
			}
		})
	}
}

func TestServerCloseCancelsIndexRebuildBackoff(t *testing.T) {
	s, h := openTest(t, t.TempDir(), nil)
	t.Cleanup(func() { h.Close(); _ = s.Close() })
	p, id := prepareTodo(t, h.URL)
	backingOff := make(chan struct{})
	s.indexRetryDelay = func(int) time.Duration {
		close(backingOff)
		return time.Hour
	}
	s.indexFault = func(_ *project, phase string) error {
		if phase == "update" || phase == "rebuild" {
			return errors.New("injected index failure")
		}
		return nil
	}
	if _, err := p.Assign(t.Context(), "", id, api.Assign{Assignee: "alice"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, backingOff, "rebuild backoff")
	closed := make(chan error, 1)
	go func() { closed <- s.Close() }()
	if err := waitFor(t, closed, "Close during rebuild backoff"); err != nil {
		t.Fatal(err)
	}
}
