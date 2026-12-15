package worker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	kfs "github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
)

// oldReservationNote is the note that workers before the recovery wrote on a
// reservation. Requests that carry it are never resumed.
const oldReservationNote = "automatic delivery reserved; outcome is uncertain until observed"

// reservationLoss wraps the server handler of a test. It loses the answer of
// one reservation: the server commits the reservation, and the worker sees a
// 504. It can also refuse the next answer that is not a reservation with a 503
// before the server sees it, and it counts the reservations it saw.
type reservationLoss struct {
	mu           sync.Mutex
	lose         bool
	refuse       bool
	before       func()
	reservations int
	answers      int
}

func (l *reservationLoss) loseNext() { l.mu.Lock(); l.lose = true; l.mu.Unlock() }

// beforeNextConfirmation runs f once, while the next answer that is not a
// reservation is on its way to the server.
func (l *reservationLoss) beforeNextConfirmation(f func()) { l.mu.Lock(); l.before = f; l.mu.Unlock() }

func (l *reservationLoss) refuseNextConfirmation() { l.mu.Lock(); l.refuse = true; l.mu.Unlock() }

func (l *reservationLoss) count() int { l.mu.Lock(); defer l.mu.Unlock(); return l.reservations }

// answerCount is the number of answers of any kind the server was asked for.
func (l *reservationLoss) answerCount() int { l.mu.Lock(); defer l.mu.Unlock(); return l.answers }

func (l *reservationLoss) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/answer") {
			next.ServeHTTP(w, r)
			return
		}
		reservation := strings.HasPrefix(r.Header.Get(api.HeaderIdempotencyKey), reservationKeyPrefix)
		l.mu.Lock()
		l.answers++
		if reservation {
			l.reservations++
		}
		lose := reservation && l.lose
		refuse := !reservation && l.refuse
		var before func()
		if !reservation {
			before, l.before = l.before, nil
		}
		if lose {
			l.lose = false
		}
		if refuse {
			l.refuse = false
		}
		l.mu.Unlock()
		if before != nil {
			before()
		}
		switch {
		case lose:
			// The server commits; the answer never reaches the worker.
			next.ServeHTTP(httptest.NewRecorder(), r)
			w.WriteHeader(http.StatusGatewayTimeout)
		case refuse:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeInternal, Message: "refused by the test"})
		default:
			next.ServeHTTP(w, r)
		}
	})
}

// lostReservation builds a worker whose first reservation answer is lost, and
// runs the round that loses it. The request is accepted with the reservation
// note, the local list is empty and nothing was typed.
func lostReservation(t *testing.T) (*harness, *reservationLoss, *fakeTarget, api.CollabRequest) {
	t.Helper()
	loss := &reservationLoss{}
	h := newHarnessWrapped(t, 0, loss.wrap)
	_, c := h.claimed("lost-reservation", true)
	h.request(c, "fix the test")
	pr := h.target(nil)
	loss.loseNext()
	h.advance(16 * time.Second)
	testassert.NoErr(t, testassert.ErrOf(h.pass(t.Context())))
	got := h.requests(c)[0]
	if got.Status != api.RequestAccepted || got.Note != reservationNote || len(h.credential().Delivered) != 0 || len(pr.typedLines()) != 0 || loss.count() != 1 {
		t.Fatalf("the lost reservation was not set up: %+v delivered=%v typed=%q reservations=%d", got, h.credential().Delivered, pr.typedLines(), loss.count())
	}
	return h, loss, pr, got
}

func TestALostReservationIsRecoveredAndTypedOnce(t *testing.T) {
	h, loss, pr, reserved := lostReservation(t)
	c := h.credential()
	var atTyping api.CollabRequest
	var listed bool
	pr.onType = func() {
		atTyping = h.requests(c)[0]
		listed = slices.Contains(h.credential().Delivered, reserved.ID)
	}
	h.advance(16 * time.Second)
	testassert.NoErr(t, testassert.ErrOf(h.pass(t.Context())))
	lines := pr.typedLines()
	testassert.False(t, len(lines) != 1 || !strings.Contains(lines[0], reserved.ID), "one line typed after the lost reservation: %q", lines)
	testassert.True(t, listed, "the request ID must be on the local list when the line is typed")
	testassert.Eq(t, atTyping.Revision, reserved.Revision, "the confirmation changed the request before typing: revision")
	final := h.requests(c)[0]
	testassert.False(t, final.Status != api.RequestAccepted || final.Note != typedNote, "the final answer: %+v", final)
	testassert.Eq(t, loss.count(), 1, "recovery must not reserve again")
	h.advance(16 * time.Second)
	testassert.NoErr(t, testassert.ErrOf(h.pass(t.Context())))
	testassert.Eq(t, len(pr.typedLines()), 1, "a recovered request is typed once")
}

func TestAFailedConfirmationTypesNothingAndIsTriedAgain(t *testing.T) {
	h, loss, pr, reserved := lostReservation(t)
	loss.refuseNextConfirmation()
	h.advance(16 * time.Second)
	testassert.NoErr(t, testassert.ErrOf(h.pass(t.Context())))
	if len(pr.typedLines()) != 0 || slices.Contains(h.credential().Delivered, reserved.ID) {
		t.Fatalf("a failed confirmation must not record or type the request: %q %v", pr.typedLines(), h.credential().Delivered)
	}
	h.advance(16 * time.Second)
	testassert.NoErr(t, testassert.ErrOf(h.pass(t.Context())))
	testassert.Eq(t, len(pr.typedLines()), 1, "the next round types the request once")
}

func TestARecoveredRequestWhoseTypingFailsStaysUncertain(t *testing.T) {
	h, _, pr, _ := lostReservation(t)
	pr.typeErr = errors.New("transport closed after possible terminal delivery")
	for range 3 {
		h.advance(16 * time.Second)
		testassert.NoErr(t, testassert.ErrOf(h.pass(t.Context())))
	}
	testassert.Eq(t, len(pr.typedLines()), 1, "an uncertain typing is not repeated")
	got := h.requests(h.credential())[0]
	testassert.False(t, got.Status != api.RequestAccepted || !strings.Contains(got.Note, "uncertain"), "the request stays uncertain: %+v", got)
}

// A worker that starts again recovers the request in the first round that
// confirms a renewal: the work step follows a confirmed renewal, so the test
// advances the clock to the next due renewal and runs the renewal round instead
// of owing the work step by hand. A worker that restarts right after a renewal
// therefore types up to one renewal interval later.
func TestAWorkerThatStartsAgainRecoversALostReservation(t *testing.T) {
	h, _, _, reserved := lostReservation(t)
	h.restartLoop()
	pr := h.target(nil)
	h.advance(16 * time.Second)
	testassert.NoErr(t, testassert.ErrOf(h.pass(t.Context())))
	lines := pr.typedLines()
	testassert.False(t, len(lines) != 1 || !strings.Contains(lines[0], reserved.ID), "the first round of the new worker types the request once: %q", lines)
}

func TestRequestsThatAreNotReservedUntypedAreLeftAlone(t *testing.T) {
	for _, tc := range []struct{ name, note string }{
		{"an older reservation", oldReservationNote},
		{"a note written by hand", "handled by hand"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			p, c := h.claimed("left-alone", true)
			r := h.request(c, "x")
			testassert.NoErr(t, testassert.ErrOf(p.AnswerRequest(t.Context(), "by-hand", c.TaskID, r.ID, api.CollabAnswer{Status: api.RequestAccepted, ExpectedRevision: r.Revision, Note: tc.note}, *c.Claim())))
			before := h.requests(c)[0]
			pr := h.target(nil)
			for range 3 {
				h.advance(16 * time.Second)
				testassert.NoErr(t, testassert.ErrOf(h.pass(t.Context())))
			}
			if after := h.requests(c)[0]; len(pr.typedLines()) != 0 || after.Status != before.Status || after.Revision != before.Revision || after.Note != tc.note {
				t.Fatalf("typed=%q before=%+v after=%+v", pr.typedLines(), before, after)
			}
		})
	}
}

func TestReservedUntypedNeedsEveryCondition(t *testing.T) {
	c := &remote.Credential{Generation: 3, Delivered: []string{"listed"}}
	for _, tc := range []struct {
		name string
		r    api.CollabRequest
		want bool
	}{
		{"reserved and never typed", api.CollabRequest{ID: "r", Status: api.RequestAccepted, Note: reservationNote, TargetGeneration: 3}, true},
		{"still open", api.CollabRequest{ID: "r", Status: api.RequestOpen, Note: reservationNote, TargetGeneration: 3}, false},
		{"already done", api.CollabRequest{ID: "r", Status: api.RequestDone, Note: reservationNote, TargetGeneration: 3}, false},
		{"another generation", api.CollabRequest{ID: "r", Status: api.RequestAccepted, Note: reservationNote, TargetGeneration: 2}, false},
		{"on the local list", api.CollabRequest{ID: "listed", Status: api.RequestAccepted, Note: reservationNote, TargetGeneration: 3}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testassert.Eq(t, reservedUntyped(tc.r, c), tc.want, "reservedUntyped")
		})
	}
}

func TestAFailedSaveTakesTheRequestBackOffTheLocalList(t *testing.T) {
	c := &remote.Credential{Delivered: []string{"first"}}
	testassert.Err(t, markDelivered(c, "second", func(remote.Credential) error { return errors.New("disk full") }), "the save error must be returned")
	testassert.True(t, slices.Equal(c.Delivered, []string{"first"}), "an ID that was never saved must leave the list: %v", c.Delivered)
	var saved []string
	testassert.NoErr(t, markDelivered(c, "second", func(c remote.Credential) error { saved = slices.Clone(c.Delivered); return nil }))
	testassert.False(t, !slices.Equal(c.Delivered, []string{"first", "second"}) || !slices.Equal(saved, c.Delivered), "a saved ID stays on the list: %v saved %v", c.Delivered, saved)
}

func TestResumingALostReservationLogsAWarning(t *testing.T) {
	h, _, _, reserved := lostReservation(t)
	sink := h.logs()
	h.advance(16 * time.Second)
	testassert.NoErr(t, testassert.ErrOf(h.pass(t.Context())))
	warn := sink.findAll("request reserved earlier and never typed; typing it now")
	testassert.False(t, len(warn) != 1 || warn[0]["request"] != reserved.ID || warn[0]["level"] != "WARN", "one WARN naming the request: %v", warn)
}

// lostProposal loses the reservation of a dispatch proposal with the given
// acceptance window.
func lostProposal(t *testing.T, window time.Duration) (*harness, *reservationLoss, *fakeTarget, api.CollabRequest) {
	t.Helper()
	loss := &reservationLoss{}
	h := newHarnessWrapped(t, 0, loss.wrap)
	_, c := h.claimed("lost-proposal", true)
	proposal := h.proposal(c, "lost", window)
	pr := h.target(nil)
	loss.loseNext()
	h.advance(16 * time.Second)
	testassert.NoErr(t, testassert.ErrOf(h.pass(t.Context())))
	if got := h.requests(c)[0]; got.Status != api.RequestAccepted || got.Note != reservationNote || len(pr.typedLines()) != 0 {
		t.Fatalf("the lost reservation of the proposal was not set up: %+v typed=%q", got, pr.typedLines())
	}
	return h, loss, pr, proposal
}

func TestAReservedProposalInsideItsWindowAndOnItsCardVersionIsTypedOnce(t *testing.T) {
	h, _, pr, proposal := lostProposal(t, 120*time.Second)
	h.advance(16 * time.Second)
	testassert.NoErr(t, testassert.ErrOf(h.pass(t.Context())))
	lines := pr.typedLines()
	testassert.False(t, len(lines) != 1 || !strings.Contains(lines[0], proposal.ID), "the proposal is typed once: %q", lines)
}

func TestAReservedProposalWhoseWindowElapsedIsRejectedWithoutTyping(t *testing.T) {
	h, _, pr, proposal := lostProposal(t, 30*time.Second)
	h.advance(16 * time.Second)
	testassert.NoErr(t, testassert.ErrOf(h.pass(t.Context())))
	if got := h.requests(h.credential())[0]; got.ID != proposal.ID || got.Status != api.RequestRejected || len(pr.typedLines()) != 0 {
		t.Fatalf("an elapsed window rejects the proposal: %+v typed=%q", got, pr.typedLines())
	}
}

func TestAReservedProposalOnAnEarlierCardVersionIsRejectedWithoutTyping(t *testing.T) {
	h, _, pr, proposal := lostProposal(t, 120*time.Second)
	c := h.credential()
	p := h.project("host-a")
	card, err := p.Show(t.Context(), c.TaskID)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(p.PutDocument(t.Context(), "progress", c.TaskID, api.Document{Path: "progress.md", Text: "Later version", ExpectedRevision: card.Revision}, c.Claim())))
	h.advance(16 * time.Second)
	testassert.NoErr(t, testassert.ErrOf(h.pass(t.Context())))
	if got := h.requests(c)[0]; got.ID != proposal.ID || got.Status != api.RequestRejected || len(pr.typedLines()) != 0 {
		t.Fatalf("a changed card version rejects the proposal: %+v typed=%q", got, pr.typedLines())
	}
}

func TestAReservedRequestWhoseTargetCannotBeResolvedWaitsAsPending(t *testing.T) {
	loss := &reservationLoss{}
	h := newHarnessWrapped(t, 0, loss.wrap)
	_, c := h.claimed("lost-then-blocked", true)
	r := h.request(c, "x")
	pr := h.target(nil)
	loss.loseNext()
	h.workAfter(16 * time.Second)
	got := h.requests(c)[0]
	testassert.False(t, got.Status != api.RequestAccepted || got.Note != reservationNote, "the reservation was not lost: %+v", got)
	pr.set(errNoIdentity)
	sink := h.logs()
	answers := loss.answerCount()
	h.workAfter(16 * time.Second)
	if loss.answerCount() != answers || slices.Contains(h.credential().Delivered, r.ID) || len(pr.typedLines()) != 0 {
		t.Fatalf("a failed resolution sends no answer, records nothing and types nothing: answers %d to %d", answers, loss.answerCount())
	}
	warn := sink.findAll("request delivery blocked before sending; retrying later")
	testassert.False(t, len(warn) != 1 || warn[0]["pending"] != float64(1) || warn[0]["request"] != r.ID, "the failed resolution counts the request as pending: %v", warn)
	pr.set(nil)
	h.workAfter(30 * time.Second)
	testassert.Eq(t, len(pr.typedLines()), 1, "the first attempt after the cause is gone types the request once")
	final := h.requests(c)[0]
	testassert.False(t, final.Status != api.RequestAccepted || final.Note != typedNote, "the final answer: %+v", final)
}

// The target resolution and the confirmation of a recovered proposal may take
// as long as its window had left. The confirmation of an accepted request checks
// neither the window nor the card version, so the worker checks them again
// before it types.
func TestAReservedProposalThatTurnsUnusableBeforeTypingIsRejectedWithoutTyping(t *testing.T) {
	for _, phase := range []string{"resolution", "confirmation"} {
		for _, change := range []string{"window", "card"} {
			t.Run(phase+"/"+change, func(t *testing.T) {
				h, loss, pr, proposal := lostProposal(t, 40*time.Second)
				c := h.credential()
				p := h.project("host-a")
				apply := func() {
					if change == "window" {
						h.advance(10 * time.Second)
						return
					}
					card, err := p.Show(t.Context(), c.TaskID)
					if err != nil {
						t.Error(err)
						return
					}
					testassert.CheckNoErr(t, testassert.ErrOf(p.PutDocument(t.Context(), "progress", c.TaskID, api.Document{Path: "progress.md", Text: "Version saved while the delivery ran", ExpectedRevision: card.Revision}, c.Claim())))
				}
				if phase == "resolution" {
					h.loop.o.Resolve = func(address AgentAddress) (*Target, error) {
						apply()
						return pr.resolve(address)
					}
				} else {
					loss.beforeNextConfirmation(apply)
				}
				h.advance(16 * time.Second)
				testassert.NoErr(t, testassert.ErrOf(h.pass(t.Context())))
				if got := h.requests(c)[0]; got.ID != proposal.ID || got.Status != api.RequestRejected || len(pr.typedLines()) != 0 || slices.Contains(h.credential().Delivered, proposal.ID) {
					t.Fatalf("the proposal must be rejected before anything is recorded or typed: %+v typed=%q", got, pr.typedLines())
				}
			})
		}
	}
}

// A proposal that the recheck rejects is not waiting any more: the observation
// of the execution must not list it, and the ERROR of a long block must not
// name it.
func TestARejectedRecheckLeavesNoPendingRequest(t *testing.T) {
	h, _, pr, proposal := lostProposal(t, 60*time.Second)
	pr.set(errNoIdentity)
	h.workAfter(16 * time.Second)
	state, blocked := h.blockOf()
	testassert.False(t, !blocked || state.pending != 1, "the proposal waits behind the failed resolution: %+v %v", state, blocked)
	pr.set(nil)
	pr.cost = 15 * time.Second
	h.workAfter(15 * time.Second)
	if got := h.requests(h.credential())[0]; got.ID != proposal.ID || got.Status != api.RequestRejected || len(pr.typedLines()) != 0 {
		t.Fatalf("the window elapsed during the resolution: %+v typed=%q", got, pr.typedLines())
	}
	if state, blocked := h.blockOf(); !blocked || state.pending != 0 || state.first != "" {
		t.Fatalf("a rejected proposal is not pending: %+v %v", state, blocked)
	}
}

type harness struct {
	t    *testing.T
	at   atomic.Int64
	srv  *server.Server
	http *httptest.Server
	home string
	loop *loop
	// mu guards stopped and lines, which the work loop writes while a Serve
	// level test reads them. Tests that drive a pass read the fields directly
	// after it returns; the others use stoppedPIDs and deliveredLines.
	mu      sync.Mutex
	stopped []int
	lines   []string
}

func (h *harness) now() time.Time          { return time.Unix(0, h.at.Load()) }
func (h *harness) advance(d time.Duration) { h.at.Add(int64(d)) }

func newHarness(t *testing.T) *harness { return newHarnessRenewing(t, 0) }

// newHarnessRenewing grants leases with the given renew interval; zero keeps
// the server default.
func newHarnessRenewing(t *testing.T, renew time.Duration) *harness {
	return newHarnessWrapped(t, renew, nil)
}

// newHarnessWrapped is newHarnessRenewing with a wrapper around the server
// handler. The wrapper is installed before the test server starts: assigning
// the handler of a running server is a data race.
func newHarnessWrapped(t *testing.T, renew time.Duration, wrap func(http.Handler) http.Handler) *harness {
	h := &harness{t: t, home: t.TempDir()}
	h.at.Store(time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC).UnixNano())
	s, err := server.Open(server.Options{DataDir: t.TempDir(), Now: h.now, RenewInterval: renew, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	handler := s.Handler()
	if wrap != nil {
		handler = wrap(handler)
	}
	h.srv, h.http = s, httptest.NewServer(handler)
	t.Cleanup(func() { h.http.Close(); h.srv.Close() })
	h.loop = newLoop(h.workerOptions())
	// The cleanup reads h.loop when it runs: a test may have replaced the loop.
	t.Cleanup(func() { h.loop.closeRequestFiles() })
	return h
}

// restartLoop replaces the harness worker with a new loop that has an empty
// memory, as a worker that starts again would. The old loop closes its request
// files first, as a worker does when it exits; on Windows an open request
// directory could not be removed by the cleanup of the test.
func (h *harness) restartLoop() {
	h.loop.closeRequestFiles()
	h.loop = newLoop(h.workerOptions())
}

// workerOptions are the options of the harness worker: a quiet logger, the
// fake clock, and hooks that record what the worker did.
func (h *harness) workerOptions() Options {
	return Options{Home: h.home, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: h.now, Stop: func(pid int) error {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.stopped = append(h.stopped, pid)
		return nil
	}, Resolve: h.resolveRecording, CreateRequestFile: testRequestFiles(h.t)}
}

func testRequestFiles(t *testing.T) func(string) (*kfs.TempDir, string, error) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	testassert.NoErr(t, err)
	return func(body string) (*kfs.TempDir, string, error) {
		dir, err := kfs.CreatePrivateTempDir(root, "request-")
		if err != nil {
			return nil, "", err
		}
		path := filepath.Join(dir.Path, "request.md")
		if err := kfs.WriteTextAtomic(dir.Path, path, body, false); err != nil {
			return nil, "", errors.Join(err, dir.Close())
		}
		return dir, path, nil
	}
}

// resolveRecording is the default target resolution of the harness: it always
// resolves, and the prompt it returns records the lines typed.
func (h *harness) resolveRecording(AgentAddress) (*Target, error) {
	return &Target{Prompt: func(text string) error {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.lines = append(h.lines, text)
		return nil
	}}, nil
}

// pass is one tick of the worker with the loops run in turn: the renewals
// first, then the work they owe. A test drives it where it needs to step both
// loops without a clock or a goroutine.
func (h *harness) pass(ctx context.Context) (int, error) {
	h.loop.renewRound(ctx)
	return h.loop.workRound(ctx)
}

func (h *harness) stoppedPIDs() []int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]int(nil), h.stopped...)
}

func (h *harness) deliveredLines() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.lines...)
}

func (h *harness) project(id string) *client.Project {
	c, err := client.New(h.http.URL, id)
	testassert.NoErr(h.t, err)
	c.Backoff = time.Millisecond
	info, err := c.Register(h.t.Context(), "demo", "")
	testassert.NoErr(h.t, err)
	return c.Project(info.ID)
}

// claimed creates a todo task, claims it for host-a, and stores the
// credential the worker renews.
func (h *harness) claimed(slug string, routing ...bool) (*client.Project, remote.Credential) {
	return h.claimedAs(slug, "exec-a", routing...)
}

// claimedAs is claimed with the execution ID of the claim.
func (h *harness) claimedAs(slug, execution string, routing ...bool) (*client.Project, remote.Credential) {
	var start *api.StartInput
	if len(routing) != 0 && routing[0] {
		start = &api.StartInput{Window: "tmux:$1:@1:%1", Session: "claude local-session"}
	}
	return h.claimedWith(slug, execution, start)
}

// claimedWith is claimedAs with the start metadata of the claim; a nil start
// claims without routing facts.
func (h *harness) claimedWith(slug, execution string, start *api.StartInput) (*client.Project, remote.Credential) {
	ctx := h.t.Context()
	p := h.project("host-a")
	task, err := p.NewTask(ctx, "", api.NewTask{Type: "feature", Slug: slug, Title: slug, Language: "en"})
	testassert.NoErr(h.t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	if task, err = p.PutDocument(ctx, "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil); err != nil {
		h.t.Fatal(err)
	}
	testassert.NoErr(h.t, testassert.ErrOf(p.Move(ctx, "", task.TaskID, api.Move{State: "todo"}, nil)))
	input := api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: execution, Owner: "claude", Start: start}
	g, err := p.Claim(ctx, "", task.TaskID, input)
	testassert.NoErr(h.t, err)
	c := remote.Credential{
		ServerURL: h.http.URL, ClientID: "host-a", ProjectID: p.ID(), TaskID: task.TaskID, ExecutionID: execution,
		Generation: g.Claim.Generation, Token: g.Token, RenewInterval: g.RenewInterval, TTL: g.TTL, RenewedAt: g.Claim.RenewedAt, AgentPID: 4242,
	}
	if input.Start != nil {
		c.Window, c.Session = input.Start.Window, input.Start.Session
		testassert.NoErr(h.t, testassert.ErrOf(p.Execution(ctx, "", task.TaskID, api.ExecutionUpdate{Action: api.ExecutionConfirm}, *c.Claim())))
	}
	testassert.NoErr(h.t, remote.WriteCredential(h.home, c))
	return p, c
}

func (h *harness) credential() remote.Credential {
	all, err := remote.Credentials(h.home)
	testassert.False(h.t, err != nil || len(all) != 1, "want one credential: %+v %v", all, err)
	return all[0]
}

func TestWorkerRenewsBeyondTheTTL(t *testing.T) {
	h := newHarness(t)
	p, c := h.claimed("renew")
	for range 10 {
		h.advance(16 * time.Second)
		live, err := h.pass(t.Context())
		testassert.False(t, err != nil || live != 1, "pass: live=%d err=%v", live, err)
	}
	shown, err := p.Show(t.Context(), c.TaskID)
	testassert.False(t, err != nil || shown.Claim.Status != api.ClaimActive, "160s of renewals must keep the 90s lease active: %+v %v", shown.Claim, err)
	testassert.Eq(t, len(h.stopped), 0, "no agent may be stopped while the lease is live")
}

func TestWorkerStopsTheAgentWhenTakenOver(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("lost")
	h.advance(100 * time.Second)
	b := h.project("host-b")
	testassert.NoErr(t, testassert.ErrOf(b.Takeover(t.Context(), "", c.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "exec-b", Owner: "codex", Decision: "user", ExpectedGeneration: 1})))
	live, _ := h.pass(t.Context())
	testassert.False(t, live != 0, "a taken-over credential is not live")
	got := h.credential()
	testassert.False(t, !got.Lost || len(h.stopped) != 1 || h.stopped[0] != 4242, "the managed agent must be stopped and the credential kept as lost: %+v %v", got, h.stopped)
	if live, _ := h.pass(t.Context()); live != 0 || len(h.stopped) != 1 {
		t.Fatal("a lost credential is never renewed or stopped again")
	}
}

func TestWorkerRemovesReleasedClaims(t *testing.T) {
	h := newHarness(t)
	p, c := h.claimed("released")
	testassert.NoErr(t, testassert.ErrOf(p.Move(t.Context(), "", c.TaskID, api.Move{State: "trash", Result: "trashed", Reason: "test", Decision: "test"}, c.Claim())))
	h.advance(16 * time.Second)
	live, _ := h.pass(t.Context())
	testassert.False(t, live != 0, "a released claim is not live")
	all, _ := remote.Credentials(h.home)
	testassert.False(t, len(all) != 0 || len(h.stopped) != 0, "a released claim's credential is removed without stopping anything: %+v %v", all, h.stopped)
}

func TestSecondWorkerExits(t *testing.T) {
	home := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() {
		done <- Serve(ctx, Options{Home: home, Tick: 10 * time.Millisecond, IdleExit: time.Hour, Logger: quiet})
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		held, err := remote.WorkerHeld(home)
		testassert.NoErr(t, err)
		if held {
			break
		}
		testassert.False(t, time.Now().After(deadline), "first worker never took the lock")
		time.Sleep(10 * time.Millisecond)
	}
	testassert.Eq(t, Serve(t.Context(), Options{Home: home, Logger: quiet}), ErrRunning, "second worker must exit,")
	cancel()
	testassert.NoErr(t, <-done)
}

func TestWorkerDeliversRequestsOnce(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("deliver", true)
	b := h.project("host-b")
	r, err := b.CreateRequest(t.Context(), "", c.TaskID, api.NewCollabRequest{Kind: api.RequestFix, Message: "fix\nthe test", TargetGeneration: 1})
	testassert.NoErr(t, err)
	for range 2 {
		h.advance(16 * time.Second)
		testassert.NoErr(t, testassert.ErrOf(h.pass(t.Context())))
	}
	testassert.False(t, len(h.lines) != 1 || !strings.Contains(h.lines[0], r.ID) || strings.Contains(h.lines[0], "\n"), "one single-line delivery expected: %q", h.lines)
	testassert.True(t, strings.HasSuffix(h.lines[0], "kander request show "+c.TaskID+" "+r.ID+" --json"), "worker appended text after the request protocol: %q", h.lines[0])
	requests, err := b.Requests(t.Context(), c.TaskID)
	testassert.False(t, err != nil || requests[0].Status != api.RequestAccepted, "a delivered request is accepted: %+v %v", requests, err)
}

// An observation slower than the renew interval must not use up the time the
// same pass has for delivering requests.
func TestWorkerDeliversAfterASlowObservation(t *testing.T) {
	// The interval leaves the real HTTP calls a budget of a second; only the
	// observation is slower than it.
	const renew = time.Second
	h := newHarnessRenewing(t, renew)
	var observed atomic.Bool
	h.loop.o.Observe = func(context.Context, remote.Credential) api.AgentObservation {
		time.Sleep(renew + renew/2)
		observed.Store(true)
		return api.AgentObservation{Status: "alive"}
	}
	_, c := h.claimed("slow-observation", true)
	r, err := h.project("host-b").CreateRequest(t.Context(), "", c.TaskID, api.NewCollabRequest{Kind: api.RequestSync, Message: "status", TargetGeneration: 1})
	testassert.NoErr(t, err)
	h.advance(2 * renew)
	testassert.NoErr(t, testassert.ErrOf(h.pass(t.Context())))
	if !h.credential().RenewedAt.Equal(h.now()) || !observed.Load() {
		t.Fatalf("the pass did not renew and observe: renewed=%v observed=%v", h.credential().RenewedAt, observed.Load())
	}
	testassert.False(t, len(h.lines) != 1 || !strings.Contains(h.lines[0], r.ID), "the request was not delivered after a slow observation: %q", h.lines)
}
