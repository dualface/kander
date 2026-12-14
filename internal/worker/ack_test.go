package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

type scheduledPoll struct {
	at  time.Time
	run chan struct{}
}

// controlPolls advances the worker and service clock only when the test allows
// a probe, so the work loop can also run while an observer is parked.
func controlPolls(h *harness, seen func(context.Context, string) (bool, error)) <-chan scheduledPoll {
	polls := make(chan scheduledPoll)
	h.loop.o.waitForAckPoll = func(ctx context.Context, at time.Time) bool {
		poll := scheduledPoll{at: at, run: make(chan struct{})}
		select {
		case <-ctx.Done():
			return false
		case polls <- poll:
		}
		select {
		case <-ctx.Done():
			return false
		case <-poll.run:
			return true
		}
	}
	h.loop.o.Resolve = func(address AgentAddress) (*Target, error) {
		target, err := h.resolveRecording(address)
		target.Seen = seen
		return target, err
	}
	return polls
}

func nextAckPoll(t *testing.T, polls <-chan scheduledPoll) scheduledPoll {
	t.Helper()
	select {
	case poll := <-polls:
		return poll
	case <-time.After(5 * time.Second):
		t.Fatal("observer did not schedule the next check")
		return scheduledPoll{}
	}
}

func runAckPoll(h *harness, poll scheduledPoll) {
	h.advance(poll.at.Sub(h.now()))
	h.loop.renewRound(h.t.Context())
	close(poll.run)
}

func ackResultOf(t *testing.T, scope *deliveryScope, id string) ackResult {
	t.Helper()
	waitFor(t, "the acknowledgement result", func() bool {
		_, ok := scope.snapshotResults()[id]
		return ok
	})
	return scope.snapshotResults()[id]
}

func TestWorkerObservesAcknowledgementAcrossTheWindow(t *testing.T) {
	for _, tc := range []struct {
		name     string
		lastPoll time.Duration
		want     string
	}{
		{"draft never submits", 120 * time.Second, unconfirmedNote},
		{"marker briefly visible", 60 * time.Second, ackedNote},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			_, c := h.claimed("poll-window", true)
			r := h.request(c, "the agent may not submit this")
			sink := h.logs()
			typedAt := h.now().Add(16 * time.Second)
			polls := controlPolls(h, func(_ context.Context, marker string) (bool, error) {
				elapsed := h.now().Sub(typedAt)
				if elapsed == time.Second {
					return false, errors.New("transient pane error")
				}
				return tc.want == ackedNote && elapsed >= 60*time.Second && elapsed < 65*time.Second &&
					strings.HasPrefix(marker, ackMarkerPrefix), nil
			})
			h.workAfter(16 * time.Second)
			scope := h.loop.deliveries[keyOf(c)]
			path := filepath.Join(scope.files[r.ID].dir.Path, "request.md")
			for expected := time.Second; expected <= tc.lastPoll; {
				poll := nextAckPoll(t, polls)
				testassert.Eq(t, poll.at.Sub(typedAt), expected, "poll at")
				got := h.requests(c)[0]
				testassert.False(t, got.Note != typedNote, "before observation the request is only typed: %+v", got)
				runAckPoll(h, poll)
				if expected < 10*time.Second {
					expected += time.Second
				} else {
					expected += 2 * time.Second
				}
			}
			if got := ackResultOf(t, scope, r.ID); got.note != tc.want {
				t.Fatalf("observer result = %q, want %q", got.note, tc.want)
			}
			h.workAfter(0)
			h.workAfter(16 * time.Second)
			if got := h.requests(c)[0]; got.Status != api.RequestAccepted || got.Note != tc.want {
				t.Fatalf("request = %+v, want accepted with %q", got, tc.want)
			}
			testassert.Eq(t, len(h.lines), 1, "prompt count")
			warnings := sink.findAll("request not acknowledged")
			if tc.want == unconfirmedNote {
				testassert.False(t, len(warnings) != 1 || warnings[0]["request"] != r.ID || warnings[0]["level"] != "WARN" || warnings[0]["reason"] != unconfirmedNote || warnings[0]["target"] == "", "expected one warning with its request and the reason: %+v", warnings)
			} else if len(warnings) != 0 {
				t.Fatalf("acknowledged request warned: %v", warnings)
			}
			testassert.NoErr(t, testassert.ErrOf(os.Stat(path)), "file disappeared after observation")
		})
	}
}

func TestWorkerDoesNotWaitForAnAcknowledgementBeforeTheNextRound(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("no-wait", true)
	first := h.request(c, "first request")
	polls := controlPolls(h, func(context.Context, string) (bool, error) { return true, nil })
	h.workAfter(16 * time.Second)
	poll := nextAckPoll(t, polls)
	second := h.request(c, "next request")
	testassert.NoErr(t, testassert.ErrOf(h.loop.workRound(t.Context())))
	h.workAfter(16 * time.Second)
	lines := h.lines
	testassert.False(t, len(lines) != 2 || !strings.Contains(lines[0], first.ID) || !strings.Contains(lines[1], second.ID), "the next round did not deliver while the first observer waited: %q", lines)
	testassert.Eq(t, len(h.loop.deliveries[keyOf(c)].snapshotResults()), 0, "the parked observers must not have results")
	close(poll.run)
}

func TestWorkerCancelsAcknowledgementsWhenCredentialGoesAway(t *testing.T) {
	for _, action := range []string{"absent", "lost"} {
		t.Run(action, func(t *testing.T) {
			h := newHarness(t)
			_, c := h.claimed("gone", true)
			sink := h.logs()
			first := h.request(c, "result already waiting")
			second := h.request(c, "probe in progress")
			entered, exited := make(chan struct{}), make(chan struct{})
			var seen int
			polls := controlPolls(h, func(ctx context.Context, _ string) (bool, error) {
				seen++
				if seen == 1 {
					return true, nil
				}
				close(entered)
				<-ctx.Done()
				close(exited)
				return false, ctx.Err()
			})
			h.workAfter(16 * time.Second)
			scope := h.loop.deliveries[keyOf(c)]
			poll := nextAckPoll(t, polls)
			runAckPoll(h, poll)
			waitFor(t, "one result", func() bool { return len(scope.snapshotResults()) == 1 })
			runAckPoll(h, nextAckPoll(t, polls))
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("second observer never entered its probe")
			}
			var dirs []string
			for _, entry := range scope.files {
				dirs = append(dirs, entry.dir.Path)
			}

			if action == "absent" {
				h.loop.forgetAbsent(nil)
			} else {
				h.loop.stopLost(t.Context(), h.loop.o.Logger, remote.Credential{
					ServerURL: c.ServerURL, ProjectID: c.ProjectID, TaskID: c.TaskID, ExecutionID: c.ExecutionID, Lost: true,
				})
			}
			select {
			case <-exited:
			case <-time.After(5 * time.Second):
				t.Fatal("observer did not cancel")
			}
			testassert.False(t, h.loop.deliveries[keyOf(c)] != nil || len(scope.snapshotResults()) != 0, "lost credential retained acknowledgement state")
			h.loop.flushAcknowledgements(t.Context(), c)
			for _, r := range h.requests(c) {
				testassert.False(t, (r.ID == first.ID || r.ID == second.ID) && r.Note != typedNote, "a result was written after cancellation: %+v", r)
			}
			testassert.Eq(t, len(sink.findAll("request not acknowledged")), 0, "a canceled observer logged a timeout")
			for _, dir := range dirs {
				requireRequestDirRemoved(t, dir)
			}
		})
	}
}

func requireRequestDirRemoved(t *testing.T, dir string) {
	t.Helper()
	testassert.ErrIs(t, testassert.ErrOf(os.Stat(dir)), os.ErrNotExist, "private directory survived cleanup")
}

func TestWorkerClosesRequestFilesOnTerminalStatusOrRetention(t *testing.T) {
	h := newHarness(t)
	p, c := h.claimed("request-file-cleanup", true)
	items := []api.CollabRequest{
		h.request(c, "done"), h.request(c, "rejected"), h.request(c, "superseded"), h.request(c, "unanswered"),
	}
	h.workAfter(16 * time.Second)
	scope := h.loop.deliveries[keyOf(c)]
	dir := make(map[string]string)
	for id, entry := range scope.files {
		dir[id] = entry.dir.Path
	}
	testassert.Eq(t, len(dir), len(items), "request files created")
	for i, state := range []string{api.RequestDone, api.RequestRejected} {
		testassert.NoErr(t, testassert.ErrOf(p.AnswerRequest(t.Context(), "", c.TaskID, items[i].ID, api.CollabAnswer{Status: state}, *c.Claim())))
	}
	h.workAfter(16 * time.Second)
	// A takeover normally removes the credential before a superseded request
	// is read. Exercise that status explicitly as well.
	h.loop.closeSettledRequestFiles(keyOf(c), []api.CollabRequest{{ID: items[2].ID, Status: api.RequestSuperseded}})
	for _, item := range items[:3] {
		requireRequestDirRemoved(t, dir[item.ID])
	}
	last := items[3].ID
	h.loop.expireRequestFiles(scope.files[last].expires.Add(-time.Nanosecond))
	testassert.NoErr(t, testassert.ErrOf(os.Stat(dir[last])), "file removed before retention elapsed")
	h.loop.expireRequestFiles(scope.files[last].expires)
	requireRequestDirRemoved(t, dir[last])
	testassert.False(t, len(scope.files) != 0 || len(scope.snapshotResults()) != 0, "expired or settled request files still tracked")
	testassert.True(t, slices.Contains(h.credential().Delivered, last), "expiration must not clear the durable at-most-once flag")
}

type answerTap struct {
	mu      sync.Mutex
	answers []api.CollabAnswer
	// sends holds every answer as it arrived, for requireStableSends.
	sends []tappedSend
	fault func(http.ResponseWriter, *http.Request, http.Handler, api.CollabAnswer) bool
}

type tappedSend struct {
	request, key string
	body         []byte
	answer       api.CollabAnswer
}

func (s *answerTap) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/answer") {
			body, err := io.ReadAll(r.Body)
			var answer api.CollabAnswer
			if err != nil || json.Unmarshal(body, &answer) != nil {
				http.Error(w, "unreadable test answer", http.StatusBadRequest)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			s.mu.Lock()
			s.answers = append(s.answers, answer)
			segments := strings.Split(r.URL.Path, "/")
			s.sends = append(s.sends, tappedSend{request: segments[len(segments)-2], key: r.Header.Get(api.HeaderIdempotencyKey), body: body, answer: answer})
			s.mu.Unlock()
			if s.fault != nil && s.fault(w, r, next, answer) {
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *answerTap) revisions(note string) []uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	var revisions []uint64
	for _, answer := range s.answers {
		if answer.Note == note {
			revisions = append(revisions, answer.ExpectedRevision)
		}
	}
	return revisions
}

// withNote returns the sends whose answer has the note, as the gateway tap
// records them, for requireOneAttempt.
func (s *answerTap) withNote(note string) []gatewaySend {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found []gatewaySend
	for _, send := range s.sends {
		if send.answer.Note == note {
			found = append(found, gatewaySend{request: send.request, key: send.key, body: send.body, answer: send.answer})
		}
	}
	return found
}

// requireStableSends checks the replay invariant as the gateway tap does.
func (s *answerTap) requireStableSends(t *testing.T) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	checker := stableSends{}
	for _, send := range s.sends {
		checker.add(t, send.request, send.key, send.body, send.answer)
	}
}

func denyTestAnswer(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(api.Error{Code: code, Message: "test refusal"})
}

func TestAcknowledgementAfterUncertainTypedNote(t *testing.T) {
	for _, committed := range []bool{false, true} {
		name := "typed note failed before commit"
		if committed {
			name = "typed note committed but reply was lost"
		}
		t.Run(name, func(t *testing.T) {
			tap := &answerTap{fault: func(w http.ResponseWriter, r *http.Request, next http.Handler, answer api.CollabAnswer) bool {
				if answer.Note != typedNote {
					return false
				}
				if committed {
					next.ServeHTTP(httptest.NewRecorder(), r)
				}
				denyTestAnswer(w, http.StatusServiceUnavailable, api.CodeInternal)
				return true
			}}
			h := newHarnessWrapped(t, 0, tap.wrap)
			_, c := h.claimed("typed-failure", true)
			r := h.request(c, "write back the pane acknowledgement")
			polls := controlPolls(h, func(context.Context, string) (bool, error) { return true, nil })
			h.workAfter(16 * time.Second)
			before := h.requests(c)[0]
			reservation := r.Revision + 1
			want := []uint64{reservation}
			if committed {
				want = append(want, before.Revision)
			}
			runAckPoll(h, nextAckPoll(t, polls))
			ackResultOf(t, h.loop.deliveries[keyOf(c)], r.ID)
			h.workAfter(0)
			got := tap.revisions(ackedNote)
			testassert.True(t, slices.Equal(got, want), "acknowledgement revisions = %v, want %v", got, want)
			if got := h.requests(c)[0]; got.Note != ackedNote {
				t.Fatalf("acknowledgement not recorded: %+v", got)
			}
		})
	}
}

func TestAcknowledgementDoesNotOverwriteHolderAnswer(t *testing.T) {
	for _, status := range []string{api.RequestDone, api.RequestAccepted} {
		t.Run(status, func(t *testing.T) {
			tap := &answerTap{}
			h := newHarnessWrapped(t, 0, tap.wrap)
			p, c := h.claimed("holder-first", true)
			r := h.request(c, "a request the holder answers first")
			polls := controlPolls(h, func(context.Context, string) (bool, error) { return true, nil })
			h.workAfter(16 * time.Second)
			typed := h.requests(c)[0]
			decision, err := p.AnswerRequest(t.Context(), "", c.TaskID, r.ID, api.CollabAnswer{ExpectedRevision: typed.Revision, Status: status, Note: "holder handled the request"}, *c.Claim())
			testassert.NoErr(t, err)
			runAckPoll(h, nextAckPoll(t, polls))
			scope := h.loop.deliveries[keyOf(c)]
			ackResultOf(t, scope, r.ID)
			h.workAfter(0)
			h.workAfter(16 * time.Second)
			got := tap.revisions(ackedNote)
			testassert.True(t, slices.Equal(got, []uint64{typed.Revision}), "only the fenced stale answer may be attempted, got revisions %v", got)
			if got := h.requests(c)[0]; got.Note != decision.Note || got.Status != decision.Status || got.Revision != decision.Revision {
				t.Fatalf("holder answer was changed: %+v", got)
			}
			testassert.Eq(t, len(scope.snapshotResults()), 0, "discarded acknowledgement was retained")
		})
	}
}

func TestAcknowledgementStopsAfterClaimRefusal(t *testing.T) {
	for _, code := range []string{api.CodeLeaseInvalid, api.CodeTakenOver, api.CodeClaimRequired} {
		t.Run(code, func(t *testing.T) {
			tap := &answerTap{fault: func(w http.ResponseWriter, _ *http.Request, _ http.Handler, answer api.CollabAnswer) bool {
				if answer.Note != ackedNote {
					return false
				}
				denyTestAnswer(w, http.StatusConflict, code)
				return true
			}}
			h := newHarnessWrapped(t, 0, tap.wrap)
			_, c := h.claimed("claim-refusal", true)
			r := h.request(c, "an older claim does not write a result")
			polls := controlPolls(h, func(context.Context, string) (bool, error) { return true, nil })
			h.workAfter(16 * time.Second)
			runAckPoll(h, nextAckPoll(t, polls))
			scope := h.loop.deliveries[keyOf(c)]
			ackResultOf(t, scope, r.ID)
			h.workAfter(0)
			h.workAfter(16 * time.Second)
			testassert.False(t, len(tap.revisions(ackedNote)) != 1 || len(scope.snapshotResults()) != 0, "a fenced acknowledgement must be attempted once and then discarded")
		})
	}
}

func TestAcknowledgementRetriesTransientWriteFailureWithoutTyping(t *testing.T) {
	var attempts int
	tap := &answerTap{fault: func(w http.ResponseWriter, _ *http.Request, _ http.Handler, answer api.CollabAnswer) bool {
		if answer.Note == ackedNote {
			attempts++
			if attempts == 1 {
				denyTestAnswer(w, http.StatusBadGateway, api.CodeInternal)
				return true
			}
		}
		return false
	}}
	h := newHarnessWrapped(t, 0, tap.wrap)
	_, c := h.claimed("retry-result", true)
	r := h.request(c, "retry the receipt, not the typing")
	polls := controlPolls(h, func(context.Context, string) (bool, error) { return true, nil })
	h.workAfter(16 * time.Second)
	runAckPoll(h, nextAckPoll(t, polls))
	scope := h.loop.deliveries[keyOf(c)]
	ackResultOf(t, scope, r.ID)
	h.workAfter(0)
	open := h.openAttempts(c)
	testassert.False(t, len(open) != 1 || open[0].kind != answerResult || h.requests(c)[0].Note != typedNote, "transient error must retain the result for another round")
	h.workAfter(answerBackoffFirst)
	testassert.False(t, len(tap.revisions(ackedNote)) != 2 || len(h.lines) != 1 || h.requests(c)[0].Note != ackedNote, "result was not retried once without typing again")
	requireOneAttempt(t, "the result", tap.withNote(ackedNote))
	tap.requireStableSends(t)
}

func TestContentKeyFollowsEveryPartOfTheAnswer(t *testing.T) {
	body := api.CollabAnswer{Status: api.RequestAccepted, ExpectedRevision: 7, Note: typedNote}
	key := contentKey("exec-a", "request-1", body)
	testassert.Eq(t, contentKey("exec-a", "request-1", body), key, "the same answer gets the same key")
	testassert.False(t, !api.ValidIdentity(key) || !strings.HasPrefix(key, "answer-") || len(key) != len("answer-")+32, "the key is an identity of a fixed length: %q", key)
	for name, other := range map[string]string{
		"execution": contentKey("exec-b", "request-1", body),
		"request":   contentKey("exec-a", "request-2", body),
		"revision":  contentKey("exec-a", "request-1", api.CollabAnswer{Status: body.Status, ExpectedRevision: 8, Note: body.Note}),
		"status":    contentKey("exec-a", "request-1", api.CollabAnswer{Status: api.RequestDone, ExpectedRevision: 7, Note: body.Note}),
		"note":      contentKey("exec-a", "request-1", api.CollabAnswer{Status: body.Status, ExpectedRevision: 7, Note: ackedNote}),
	} {
		testassert.NotEq(t, other, key, "a different %s gets the same key", name)
	}
}

func TestTransientFailuresKeepTheAnswer(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reply gatewayReply
	}{
		{"503 not_ready", gatewayReply{mode: gatewayRefuse, status: http.StatusServiceUnavailable, code: api.CodeNotReady}},
		{"502", gatewayReply{mode: gatewayRefuse, status: http.StatusBadGateway, code: api.CodeInternal}},
		{"500 internal", gatewayReply{mode: gatewayRefuse, status: http.StatusInternalServerError, code: api.CodeInternal}},
		{"403 forbidden", gatewayReply{mode: gatewayRefuse, status: http.StatusForbidden, code: api.CodeForbidden}},
		{"transport error", gatewayReply{mode: gatewayHangUp}},
		// A 5xx is transient whatever code its body carries.
		{"503 with revision_conflict", gatewayReply{mode: gatewayRefuse, status: http.StatusServiceUnavailable, code: api.CodeRevisionConflict}},
		{"502 with not_found", gatewayReply{mode: gatewayRefuse, status: http.StatusBadGateway, code: api.CodeNotFound}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newReplayRig(t, "transient", func(send gatewaySend, _ int) gatewayReply {
				if send.answer.Note == typedNote {
					return tc.reply
				}
				return gatewayReply{}
			})
			rig.h.workAfter(16 * time.Second)
			open := rig.h.openAttempts(rig.c)
			testassert.False(t, len(open) != 1 || open[0].kind != answerTyped, "the typed note stays open: %+v", open)
			rig.h.workAfter(answerBackoffFirst)
			// The HTTP transport itself may resend a request that carries an
			// idempotency key after a closed connection, so the test counts
			// the rounds that sent, not the sends.
			sends := rig.g.sendsOf(rig.r.ID, typedNote)
			first, last := sends[0], sends[len(sends)-1]
			testassert.False(t, last.at.Sub(first.at) != answerBackoffFirst, "the typed note is replayed after its backoff: %v", sends)
			requireOneAttempt(t, "the typed note", sends)
			rig.g.requireStableSends(t)
		})
	}
}

func TestDeterministicRefusalsDropTheAnswer(t *testing.T) {
	for _, code := range []string{
		api.CodeRevisionConflict, api.CodeLeaseInvalid, api.CodeTakenOver, api.CodeClaimRequired, api.CodeHeldByOther,
		api.CodeNotFound, api.CodeIdempotencyMismatch, api.CodeInvalidRequest, api.CodeEvidenceIncomplete,
	} {
		t.Run(code, func(t *testing.T) {
			rig := newReplayRig(t, "refused", func(send gatewaySend, _ int) gatewayReply {
				if send.answer.Note == typedNote {
					return gatewayReply{mode: gatewayRefuse, status: http.StatusConflict, code: code}
				}
				return gatewayReply{}
			})
			rig.h.workAfter(16 * time.Second)
			open := rig.h.openAttempts(rig.c)
			testassert.False(t, len(open) != 0, "a refused typed note is dropped: %+v", open)
			rig.h.workAfter(answerBackoffMax)
			rig.h.workAfter(answerBackoffMax)
			sends := rig.g.sendsOf(rig.r.ID, typedNote)
			testassert.False(t, len(sends) != 1, "a refused typed note is not sent again: %v", sends)
		})
	}
}

// alwaysFailingTypedNote is a rig whose typed note never gets past the
// gateway.
func alwaysFailingTypedNote(t *testing.T, slug string) *replayRig {
	return newReplayRig(t, slug, func(send gatewaySend, _ int) gatewayReply {
		if send.answer.Note == typedNote {
			return gatewayReply{mode: gatewayRefuse, status: http.StatusServiceUnavailable, code: api.CodeNotReady}
		}
		return gatewayReply{}
	})
}

// A rejection that left the table without reaching Kander leaves the proposal
// open; the delivery of later renewals does not register it again.
func TestAClosedRejectionIsNotRegisteredAgain(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reply gatewayReply
		wait  time.Duration
	}{
		{"refused", gatewayReply{mode: gatewayRefuse, status: http.StatusConflict, code: api.CodeEvidenceIncomplete}, 0},
		{"abandoned", gatewayReply{mode: gatewayRefuse, status: http.StatusServiceUnavailable, code: api.CodeNotReady}, answerRetention},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newGateway(func(send gatewaySend, _ int) gatewayReply {
				if strings.HasPrefix(send.answer.Note, expiredNote) {
					return tc.reply
				}
				return gatewayReply{}
			})
			h := g.harness(t)
			_, c := h.claimed("closed-rejection-"+tc.name, true)
			r := h.proposal(c, "closed-rejection-"+tc.name, 30*time.Second)
			h.workAfter(31 * time.Second)
			for left := tc.wait; left > 0; left -= answerBackoffMax {
				h.workAfter(answerBackoffMax)
			}
			testassert.Eq(t, len(h.openAttempts(c)), 0, "the rejection left the table: %+v", h.openAttempts(c))
			sent := len(expiredSends(g, r.ID))
			for range 3 {
				h.workAfter(answerBackoffMax)
			}
			testassert.Eq(t, len(expiredSends(g, r.ID)), sent, "the delivery registered the rejection again")
			got := h.requests(c)[0]
			testassert.False(t, got.Status != api.RequestOpen, "the proposal stays open for the holder: %+v", got)
			requireOneAttempt(t, "the rejection", expiredSends(g, r.ID))
			g.requireStableSends(t)
		})
	}
}

// The retention is checked before each send: a slow call earlier in the round
// does not carry a later send past it.
func TestTheRetentionIsCheckedBeforeEverySend(t *testing.T) {
	var slow atomic.Bool
	var h *harness
	g := newGateway(func(send gatewaySend, _ int) gatewayReply {
		if send.answer.Note == typedNote && slow.CompareAndSwap(true, false) {
			h.advance(2 * time.Second)
		}
		if send.answer.Note == typedNote {
			return gatewayReply{mode: gatewayRefuse, status: http.StatusServiceUnavailable, code: api.CodeNotReady}
		}
		return gatewayReply{}
	})
	h = g.harness(t)
	sink := h.logs()
	_, c := h.claimed("retention-per-send", true)
	first, second := h.request(c, "first"), h.request(c, "second")
	h.workAfter(16 * time.Second)
	typedAt := h.now()
	open := h.openAttempts(c)
	testassert.False(t, len(open) != 2, "both typed notes are open: %+v", open)
	slow.Store(true)
	h.workAfter(answerRetention - time.Second)
	var late []gatewaySend
	for _, request := range []string{first.ID, second.ID} {
		for _, send := range g.sendsOf(request, typedNote) {
			if send.at.After(typedAt) {
				late = append(late, send)
			}
		}
	}
	testassert.Eq(t, len(late), 1, "only the send that started before the limit went out")
	requireOneAttempt(t, "the first typed note", g.sendsOf(first.ID, typedNote))
	requireOneAttempt(t, "the second typed note", g.sendsOf(second.ID, typedNote))
	abandoned := sink.findAll("request answer abandoned: still unsettled after its retention")
	testassert.False(t, len(abandoned) != 1 || abandoned[0]["request"] == late[0].request, "the answer behind the slow call is abandoned unsent: %+v", abandoned)
	g.requireStableSends(t)
}

func TestAnAnswerBacksOffBetweenSends(t *testing.T) {
	rig := alwaysFailingTypedNote(t, "backoff")
	rig.h.workAfter(16 * time.Second)
	start := rig.h.now()
	for rig.h.now().Before(start.Add(200 * time.Second)) {
		rig.h.workAfter(time.Second)
	}
	sends := rig.g.sendsOf(rig.r.ID, typedNote)
	requireOneAttempt(t, "the typed note", sends)
	want := []time.Duration{5, 10, 20, 40, 60, 60}
	testassert.Eq(t, len(sends), len(want)+1, "%d sends in 200 seconds, want %d", len(sends), len(want)+1)
	for i, gap := range want {
		// Rounds run every second, so a send that came later than its backoff
		// allows would show as a longer gap.
		got := sends[i+1].at.Sub(sends[i].at)
		testassert.False(t, got != gap*time.Second, "gap %d is %s, want %s", i+1, got, gap*time.Second)
	}
	rig.g.requireStableSends(t)
}

func TestAFailingAnswerWarnsAtMostEveryFiveMinutes(t *testing.T) {
	rig := alwaysFailingTypedNote(t, "warn-throttle")
	sink := rig.h.debugLogs()
	rig.h.workAfter(16 * time.Second)
	first := rig.h.now()
	for rig.h.now().Before(first.Add(answerRetention - 5*time.Second)) {
		rig.h.workAfter(5 * time.Second)
	}
	sends := rig.g.sendsOf(rig.r.ID, typedNote)
	var records []map[string]any
	for _, record := range sink.findAll("writing the request answer failed; retrying later") {
		if record["request"] == rig.r.ID {
			records = append(records, record)
		}
	}
	requireOneAttempt(t, "the typed note", sends)
	testassert.False(t, len(sends) < 20 || len(records) != len(sends), "one record per failed send: %d sends, %d records", len(sends), len(records))
	var warned time.Time
	for i, send := range sends {
		want := "DEBUG"
		if i == 0 || send.at.Sub(warned) >= answerWarnEvery {
			want, warned = "WARN", send.at
		}
		if records[i]["level"] != want {
			t.Fatalf("failure %d at %s logs %v, want %s", i+1, send.at.Sub(first), records[i]["level"], want)
		}
	}
	rig.g.requireStableSends(t)
}

func TestAnAnswerIsAbandonedAfterItsRetention(t *testing.T) {
	rig := alwaysFailingTypedNote(t, "retention")
	sink := rig.h.logs()
	rig.h.workAfter(16 * time.Second)
	first := rig.h.now()
	for rig.h.now().Before(first.Add(answerRetention)) {
		rig.h.workAfter(answerBackoffMax)
	}
	open := rig.h.openAttempts(rig.c)
	testassert.False(t, len(open) != 0, "the answer is dropped after its retention: %+v", open)
	abandoned := sink.findAll("request answer abandoned: still unsettled after its retention")
	testassert.False(t, len(abandoned) != 1 || abandoned[0]["request"] != rig.r.ID || abandoned[0]["level"] != "WARN", "one warning names the request: %+v", abandoned)
	sent := len(rig.g.ofRequest(rig.r.ID))
	rig.h.workAfter(answerBackoffMax)
	rig.h.workAfter(answerBackoffMax)
	testassert.Eq(t, len(rig.g.ofRequest(rig.r.ID)), sent, "an abandoned answer is not sent again")
	requireOneAttempt(t, "the typed note", rig.g.sendsOf(rig.r.ID, typedNote))
	for _, send := range rig.g.ofRequest(rig.r.ID) {
		testassert.True(t, send.at.Before(first.Add(answerRetention)), "a send after the retention: %v", send)
	}
	rig.g.requireStableSends(t)
}

// The request file and the answer have retentions of their own: a result
// observed late is still replayed once its file is gone.
func TestAnAnswerOutlivesItsRequestFile(t *testing.T) {
	g := newGateway(func(send gatewaySend, _ int) gatewayReply {
		if send.answer.Note == ackedNote {
			return gatewayReply{mode: gatewayRefuse, status: http.StatusServiceUnavailable, code: api.CodeNotReady}
		}
		return gatewayReply{}
	})
	h := g.harness(t)
	_, c := h.claimed("outlives-file", true)
	r := h.request(c, "acknowledged late")
	typedAt := h.now().Add(16 * time.Second)
	// Seen late in the window, the result is first sent almost two minutes
	// after the request file started its retention.
	seenAfter := 110 * time.Second
	polls := controlPolls(h, func(_ context.Context, _ string) (bool, error) {
		return h.now().Sub(typedAt) >= seenAfter, nil
	})
	h.workAfter(16 * time.Second)
	for {
		poll := nextAckPoll(t, polls)
		runAckPoll(h, poll)
		if poll.at.Sub(typedAt) >= seenAfter {
			break
		}
	}
	scope := h.loop.deliveries[keyOf(c)]
	ackResultOf(t, scope, r.ID)
	h.workAfter(0)
	first := g.sendsOf(r.ID, ackedNote)[0].at
	closed := typedAt.Add(requestFileRetention)
	for h.now().Before(closed.Add(2 * answerBackoffMax)) {
		h.workAfter(answerBackoffMax)
	}
	testassert.NoKey(t, scope.files, r.ID, "the request file is closed after its retention")
	var late int
	for _, send := range g.sendsOf(r.ID, ackedNote) {
		if send.at.After(closed) && send.at.Before(first.Add(answerRetention)) {
			late++
		}
	}
	if late == 0 {
		t.Fatalf("the result is replayed after its file closed: %v", g.sendsOf(r.ID, ackedNote))
	}
	requireOneAttempt(t, "the result", g.sendsOf(r.ID, ackedNote))
	g.requireStableSends(t)
}

func TestAnswersEndWithTheirCredential(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(*replayRig)
	}{
		{"removed", func(rig *replayRig) {
			testassert.NoErr(rig.h.t, testassert.ErrOf(rig.p.Move(rig.h.t.Context(), "", rig.c.TaskID, api.Move{State: "trash", Result: "trashed", Reason: "test", Decision: "test"}, rig.c.Claim())))
		}},
		{"lost", func(rig *replayRig) {
			rig.h.advance(100 * time.Second)
			rig.h.takeOver(rig.c)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := alwaysFailingTypedNote(t, "credential-"+tc.name)
			rig.h.workAfter(16 * time.Second)
			testassert.Eq(t, len(rig.h.openAttempts(rig.c)), 1, "the typed note is open")
			tc.end(rig)
			rig.h.workAfter(16 * time.Second)
			if _, kept := rig.h.loop.replays[keyOf(rig.c)]; kept {
				t.Fatalf("the open answers end with the credential: %+v", rig.h.openAttempts(rig.c))
			}
			sent := len(rig.g.ofRequest(rig.r.ID))
			rig.h.workAfter(answerBackoffMax)
			rig.h.workAfter(answerBackoffMax)
			testassert.Eq(t, len(rig.g.ofRequest(rig.r.ID)), sent, "no answer follows")
			requireOneAttempt(t, "the typed note", rig.g.sendsOf(rig.r.ID, typedNote))
			rig.g.requireStableSends(t)
		})
	}
}

func TestFallbackRule(t *testing.T) {
	c := remote.Credential{ExecutionID: "exec-a", Generation: 2}
	first := time.Date(2026, 11, 27, 1, 0, 0, 0, time.UTC)
	original := &answerAttempt{request: "r1", kind: answerResult, key: "answer-old", firstSent: first, failures: 3,
		body: api.CollabAnswer{Status: api.RequestAccepted, ExpectedRevision: 2, Note: ackedNote}}
	current := api.CollabRequest{ID: "r1", TargetGeneration: 2, Status: api.RequestAccepted, Note: typedNote, Revision: 3}
	for _, tc := range []struct {
		name   string
		change func(*api.CollabRequest)
		want   bool
	}{
		{"typed", func(*api.CollabRequest) {}, true},
		{"reserved", func(r *api.CollabRequest) { r.Note = reservationNote }, true},
		{"answered done", func(r *api.CollabRequest) { r.Status = api.RequestDone }, false},
		{"another generation", func(r *api.CollabRequest) { r.TargetGeneration = 3 }, false},
		{"another note", func(r *api.CollabRequest) { r.Note = "holder handled the request" }, false},
		{"missing", func(r *api.CollabRequest) { r.ID = "r2" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := current
			tc.change(&r)
			next := fallbackAttempt(c, original, []api.CollabRequest{r})
			testassert.Eq(t, (next != nil), tc.want, "fallback")
			if next == nil {
				return
			}
			want := api.CollabAnswer{Status: api.RequestAccepted, ExpectedRevision: r.Revision, Note: ackedNote}
			testassert.False(t, next.body != want || next.key != contentKey(c.ExecutionID, "r1", want) || !next.firstSent.Equal(first) || next.failures != 0, "the fallback expects the current revision under its content key: %+v", next)
		})
	}
}

func TestRebuildConditions(t *testing.T) {
	c := remote.Credential{ExecutionID: "exec-a", Generation: 2}
	now := time.Date(2026, 11, 27, 1, 0, 0, 0, time.UTC)
	base := api.CollabRequest{ID: "r1", TargetGeneration: 2, Status: api.RequestAccepted, Note: ackedNote, Revision: 4, UpdatedAt: now.Add(-10 * time.Minute)}
	expired := expiredNote + "; delivery was blocked before sending since 2026-11-27T00:00:00Z: busy"
	for _, tc := range []struct {
		name   string
		change func(*api.CollabRequest)
		want   []answerKind
	}{
		{"acknowledged", func(*api.CollabRequest) {}, []answerKind{answerTyped, answerResult}},
		{"unconfirmed", func(r *api.CollabRequest) { r.Note = unconfirmedNote }, []answerKind{answerTyped, answerResult}},
		{"acknowledged at revision 2", func(r *api.CollabRequest) { r.Revision = 2 }, []answerKind{answerResult}},
		{"typed", func(r *api.CollabRequest) { r.Note = typedNote }, []answerKind{answerTyped}},
		{"stale", func(r *api.CollabRequest) { r.Status, r.Note = api.RequestRejected, staleNote }, []answerKind{answerRejection}},
		{"expired", func(r *api.CollabRequest) { r.Status, r.Note = api.RequestRejected, expired }, []answerKind{answerRejection}},
		{"another generation", func(r *api.CollabRequest) { r.TargetGeneration = 1 }, nil},
		{"older than the retention", func(r *api.CollabRequest) { r.UpdatedAt = now.Add(-answerRetention - time.Second) }, nil},
		{"revision 1", func(r *api.CollabRequest) { r.Revision = 1 }, nil},
		{"accepted by the reservation", func(r *api.CollabRequest) { r.Note = reservationNote }, nil},
		{"accepted by the holder", func(r *api.CollabRequest) { r.Note = "holder handled the request" }, nil},
		{"done", func(r *api.CollabRequest) { r.Status = api.RequestDone }, nil},
		{"rejected by the holder", func(r *api.CollabRequest) { r.Status, r.Note = api.RequestRejected, "not now" }, nil},
		{"open", func(r *api.CollabRequest) { r.Status, r.Note = api.RequestOpen, "" }, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := base
			tc.change(&r)
			attempts := rebuiltAttempts(c, r, now)
			var kinds []answerKind
			for _, a := range attempts {
				kinds = append(kinds, a.kind)
			}
			testassert.Eq(t, len(kinds), len(tc.want), "kinds")
			for i, a := range attempts {
				testassert.Eq(t, a.kind, tc.want[i], "kinds = %v, want %v", kinds, tc.want)
				wantRevision, wantNote := r.Revision-1, r.Note
				if a.kind == answerTyped && r.Note != typedNote {
					wantRevision, wantNote = r.Revision-2, typedNote
				}
				testassert.False(t, a.body.ExpectedRevision != wantRevision || a.body.Note != wantNote || a.body.Status != r.Status, "attempt %d body = %+v", i, a.body)
				var wantKey string
				switch {
				case a.kind != answerRejection:
					wantKey = contentKey(c.ExecutionID, r.ID, a.body)
				case r.Note == staleNote:
					wantKey = staleKey(c.ExecutionID, r.ID)
				default:
					wantKey = expiredKey(c.ExecutionID, r.ID, r.Note)
				}
				testassert.Eq(t, a.key, wantKey, "attempt %d key = %s, want %s", i, a.key, wantKey)
			}
		})
	}
}

func TestRebuildRunsOncePerCredential(t *testing.T) {
	var failing atomic.Bool
	var reads atomic.Int32
	h := newHarnessWrapped(t, 0, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/requests") {
				reads.Add(1)
				if failing.Load() {
					denyTestAnswer(w, http.StatusServiceUnavailable, api.CodeNotReady)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	})
	_, c := h.claimed("rebuild-once")
	round := func() {
		t.Helper()
		testassert.NoErr(t, testassert.ErrOf(h.loop.workRound(t.Context())))
	}
	failing.Store(true)
	round()
	if reads.Load() != 1 || h.loop.replays[keyOf(c)].rebuilt {
		t.Fatalf("a failed read leaves the rebuild for the next round: reads=%d", reads.Load())
	}
	failing.Store(false)
	round()
	round()
	round()
	if reads.Load() != 2 || !h.loop.replays[keyOf(c)].rebuilt {
		t.Fatalf("the rebuild reads once more and then never again: reads=%d", reads.Load())
	}
}
