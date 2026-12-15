package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

func seenAtOnce(context.Context, string) (bool, error) { return true, nil }

// replayRig is a request typed by the harness worker behind a test gateway.
type replayRig struct {
	g     *gatewayTap
	h     *harness
	p     *client.Project
	c     remote.Credential
	r     api.CollabRequest
	files *atomic.Int32
}

func newReplayRig(t *testing.T, slug string, reply func(gatewaySend, int) gatewayReply) *replayRig {
	t.Helper()
	g := newGateway(reply)
	h := g.harness(t)
	p, c := h.claimed(slug, true)
	return &replayRig{g: g, h: h, p: p, c: c, r: h.request(c, "a request answered through the gateway"), files: h.countRequestFiles()}
}

// typeAndAcknowledge types the request in one work round, lets the observer
// see the acknowledgement at its first probe and waits for the result.
func (rig *replayRig) typeAndAcknowledge(t *testing.T) {
	t.Helper()
	polls := controlPolls(rig.h, seenAtOnce)
	rig.h.workAfter(16 * time.Second)
	runAckPoll(rig.h, nextAckPoll(t, polls))
	ackResultOf(t, rig.h.loop.deliveries[keyOf(rig.c)], rig.r.ID)
}

// requireNoRedelivery checks that replays typed nothing and created no request
// file after the first delivery.
func (rig *replayRig) requireNoRedelivery(t *testing.T) {
	t.Helper()
	if len(rig.h.lines) != 1 || rig.files.Load() != 1 {
		t.Fatalf("a replay delivered again: lines=%d request files=%d", len(rig.h.lines), rig.files.Load())
	}
}

// scenarioP brings the rig to the state of PMQA-001: the typed note committed
// with its reply lost, the result refused with a revision conflict, and the
// fallback committed by Kander with a failed audit. It returns the first send
// of the fallback.
func scenarioP(t *testing.T, slug string, fallbackMode gatewayMode) (*replayRig, gatewaySend) {
	t.Helper()
	results := 0
	rig := newReplayRig(t, slug, func(send gatewaySend, prior int) gatewayReply {
		switch {
		case send.answer.Note == typedNote && prior == 0:
			return gatewayReply{mode: gatewayLostReply}
		case send.answer.Note == ackedNote && prior == 0:
			results++
			if results == 2 {
				return gatewayReply{mode: fallbackMode, status: http.StatusServiceUnavailable, code: api.CodeNotReady}
			}
		}
		return gatewayReply{}
	})
	rig.typeAndAcknowledge(t)
	rig.h.workAfter(0)
	sends := rig.g.sendsOf(rig.r.ID, ackedNote)
	testassert.False(t, len(sends) != 2 || sends[0].status != http.StatusConflict || sends[1].status != http.StatusServiceUnavailable, "want a refused result and a fallback that failed with 503: %v", sends)
	testassert.Eq(t, sends[1].answer.ExpectedRevision, sends[0].answer.ExpectedRevision+1, "the fallback expects the revision of the typed note")
	return rig, sends[1]
}

func TestScenarioPReplaysTheCommittedFallback(t *testing.T) {
	rig, fallback := scenarioP(t, "scenario-p", gatewayAuditFails)
	rig.h.workAfter(answerBackoffFirst)
	replays := rig.g.withKey(fallback.key)
	testassert.False(t, len(replays) != 2 || !bytes.Equal(replays[0].body, replays[1].body), "the fallback is replayed once with the same key and body: %v", replays)
	testassert.Eq(t, rig.g.audited(fallback.key), 1, "the fallback key is audited once: %d", rig.g.audited(fallback.key))
	got := rig.h.requests(rig.c)[0]
	testassert.False(t, got.Note != ackedNote || got.Revision != fallback.answer.ExpectedRevision+1, "the request keeps the fallback result: %+v", got)
	rig.h.workAfter(answerBackoffMax)
	testassert.False(t, len(rig.g.withKey(fallback.key)) != 2 || len(rig.h.openAttempts(rig.c)) != 0, "a settled fallback is not sent again")
	requireOneAttempt(t, "the typed note", rig.g.sendsOf(rig.r.ID, typedNote))
	requireOneAttempt(t, "the fallback", rig.g.sendsOf(rig.r.ID, ackedNote)[1:])
	rig.requireNoRedelivery(t)
	rig.g.requireStableSends(t)
	rig.g.requireContentKeys(t, rig.c, rig.r.ID)
}

func TestScenarioPReplaysTheFallbackAfterTheHolderAnswered(t *testing.T) {
	rig, fallback := scenarioP(t, "scenario-p-holder", gatewayAuditFails)
	current := rig.h.requests(rig.c)[0]
	decision, err := rig.p.AnswerRequest(t.Context(), "", rig.c.TaskID, rig.r.ID, api.CollabAnswer{
		ExpectedRevision: current.Revision, Status: api.RequestDone, Note: "holder handled the request",
	}, *rig.c.Claim())
	testassert.NoErr(t, err)
	rig.h.workAfter(answerBackoffFirst)
	replays := rig.g.sendsOf(rig.r.ID, ackedNote)[1:]
	testassert.False(t, len(replays) != 2 || replays[0].key != fallback.key, "the fallback is replayed once after the holder answered: %v", replays)
	requireOneAttempt(t, "the fallback", rig.g.sendsOf(rig.r.ID, ackedNote)[1:])
	requireOneAttempt(t, "the typed note", rig.g.sendsOf(rig.r.ID, typedNote))
	testassert.Eq(t, rig.g.audited(fallback.key), 1, "the fallback key is audited once: %d", rig.g.audited(fallback.key))
	got := rig.h.requests(rig.c)[0]
	testassert.False(t, got.Status != decision.Status || got.Note != decision.Note || got.Revision != decision.Revision, "the holder answer stays: %+v, want %+v", got, decision)
	rig.requireNoRedelivery(t)
	rig.g.requireStableSends(t)
}

func TestFallbackFailedBeforeCommitIsDroppedAfterTheHolderAnswered(t *testing.T) {
	rig, fallback := scenarioP(t, "fallback-before-commit", gatewayRefuse)
	got := rig.h.requests(rig.c)[0]
	testassert.False(t, got.Note != typedNote, "the refused fallback never reached Kander: %+v", got)
	decision, err := rig.p.AnswerRequest(t.Context(), "", rig.c.TaskID, rig.r.ID, api.CollabAnswer{
		ExpectedRevision: rig.h.requests(rig.c)[0].Revision, Status: api.RequestDone, Note: "holder handled the request",
	}, *rig.c.Claim())
	testassert.NoErr(t, err)
	rig.h.workAfter(answerBackoffFirst)
	replays := rig.g.sendsOf(rig.r.ID, ackedNote)[1:]
	testassert.False(t, len(replays) != 2 || replays[0].key != fallback.key || replays[1].status != http.StatusConflict, "the replay of the fallback gets a revision conflict: %v", replays)
	requireOneAttempt(t, "the fallback", replays)
	requireOneAttempt(t, "the typed note", rig.g.sendsOf(rig.r.ID, typedNote))
	testassert.Eq(t, len(rig.h.openAttempts(rig.c)), 0, "the fallback is dropped: %+v", rig.h.openAttempts(rig.c))
	sent := len(rig.g.ofRequest(rig.r.ID))
	rig.h.workAfter(answerBackoffMax)
	rig.h.workAfter(answerBackoffMax)
	testassert.Eq(t, len(rig.g.ofRequest(rig.r.ID)), sent, "no answer follows the dropped fallback")
	if got := rig.h.requests(rig.c)[0]; got.Status != decision.Status || got.Note != decision.Note || got.Revision != decision.Revision {
		t.Fatalf("the holder answer stays: %+v", got)
	}
	rig.g.requireStableSends(t)
}

func TestTypedNoteIsReplayedAfterAFailedAudit(t *testing.T) {
	rig := newReplayRig(t, "typed-audit", func(send gatewaySend, prior int) gatewayReply {
		if send.answer.Note == typedNote && prior == 0 {
			return gatewayReply{mode: gatewayAuditFails}
		}
		return gatewayReply{}
	})
	rig.typeAndAcknowledge(t)
	rig.h.workAfter(0)
	rig.h.workAfter(answerBackoffFirst)
	typed := rig.g.sendsOf(rig.r.ID, typedNote)
	testassert.False(t, len(typed) != 2 || typed[0].key != typed[1].key || !bytes.Equal(typed[0].body, typed[1].body), "the typed note is replayed once with the same key and body: %v", typed)
	testassert.Eq(t, rig.g.audited(typed[0].key), 1, "the typed key is audited once: %d", rig.g.audited(typed[0].key))
	got := rig.h.requests(rig.c)[0]
	testassert.False(t, got.Note != ackedNote, "the request ends acknowledged: %+v", got)
	rig.requireNoRedelivery(t)
	rig.g.requireStableSends(t)
	rig.g.requireContentKeys(t, rig.c, rig.r.ID)
}

// staleProposal creates a dispatch proposal and moves the card past the version
// it binds.
func staleProposal(t *testing.T, h *harness, p *client.Project, c remote.Credential, id string) api.CollabRequest {
	t.Helper()
	r := h.proposal(c, id, 0)
	card, err := p.Show(t.Context(), c.TaskID)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(p.PutDocument(t.Context(), "progress-"+id, c.TaskID, api.Document{Path: "progress.md", Text: "Later version", ExpectedRevision: card.Revision}, c.Claim())))
	return r
}

func TestStaleRejectionIsReplayedAfterAFailedAudit(t *testing.T) {
	g := newGateway(func(send gatewaySend, prior int) gatewayReply {
		if send.answer.Note == staleNote && prior == 0 {
			return gatewayReply{mode: gatewayAuditFails}
		}
		return gatewayReply{}
	})
	h := g.harness(t)
	p, c := h.claimed("stale-audit", true)
	r := staleProposal(t, h, p, c, "stale-audit")
	h.workAfter(16 * time.Second)
	h.workAfter(answerBackoffFirst)
	sends := g.sendsOf(r.ID, staleNote)
	testassert.False(t, len(sends) != 2 || sends[0].key != "stale-"+c.ExecutionID+"-"+r.ID, "the stale rejection is replayed once under its key: %v", sends)
	requireOneAttempt(t, "the stale rejection", sends)
	testassert.Eq(t, g.audited(sends[0].key), 1, "the stale key is audited once: %d", g.audited(sends[0].key))
	got := h.requests(c)[0]
	testassert.False(t, got.Status != api.RequestRejected || got.Note != staleNote, "the proposal stays rejected as stale: %+v", got)
	g.requireStableSends(t)
}

func expiredSends(g *gatewayTap, request string) []gatewaySend {
	var found []gatewaySend
	for _, send := range g.ofRequest(request) {
		if strings.HasPrefix(send.answer.Note, expiredNote) {
			found = append(found, send)
		}
	}
	return found
}

func TestExpiredRejectionIsReplayedAfterAFailedAudit(t *testing.T) {
	g := newGateway(func(send gatewaySend, prior int) gatewayReply {
		if strings.HasPrefix(send.answer.Note, expiredNote) && prior == 0 {
			return gatewayReply{mode: gatewayAuditFails}
		}
		return gatewayReply{}
	})
	h := g.harness(t)
	_, c := h.claimed("expired-audit", true)
	r := h.proposal(c, "expired-audit", 30*time.Second)
	h.workAfter(31 * time.Second)
	h.workAfter(answerBackoffFirst)
	sends := expiredSends(g, r.ID)
	testassert.False(t, len(sends) != 2 || sends[0].key != expiredKey(c.ExecutionID, r.ID, sends[0].answer.Note), "the expired rejection is replayed once under its key: %v", sends)
	requireOneAttempt(t, "the expired rejection", sends)
	testassert.Eq(t, g.audited(sends[0].key), 1, "the expired key is audited once: %d", g.audited(sends[0].key))
	got := h.requests(c)[0]
	testassert.False(t, got.Status != api.RequestRejected || got.Note != sends[0].answer.Note, "the proposal stays rejected with the original note: %+v", got)
	g.requireStableSends(t)
}

// While a rejection is open, a later round neither sends another one nor
// sends the open one twice, even when the note of a new rejection would carry
// the blocked suffix the first one lacked.
func TestAnOpenRejectionIsNotSentAgainByTheDelivery(t *testing.T) {
	g := newGateway(func(send gatewaySend, prior int) gatewayReply {
		if strings.HasPrefix(send.answer.Note, expiredNote) {
			return gatewayReply{mode: gatewayRefuse, status: http.StatusServiceUnavailable, code: api.CodeNotReady}
		}
		return gatewayReply{}
	})
	h := g.harness(t)
	_, c := h.claimed("expired-dedupe", true)
	h.request(c, "a plain request that blocks the delivery")
	h.target(errNoIdentity)
	r := h.proposal(c, "expired-dedupe", 30*time.Second)
	h.workAfter(31 * time.Second)
	for rounds := 1; len(expiredSends(g, r.ID)) < 10; rounds++ {
		before := len(expiredSends(g, r.ID))
		h.workAfter(answerBackoffMax)
		sent := len(expiredSends(g, r.ID)) - before
		testassert.False(t, sent > 1, "round %d sent %d rejections", rounds, sent)
		open := 0
		for _, a := range h.openAttempts(c) {
			if a.request == r.ID && a.kind == answerRejection {
				open++
			}
		}
		testassert.Eq(t, open, 1, "round %d keeps %d open rejections, want one", rounds, open)
		testassert.False(t, rounds > 20, "the rejection is not replayed")
	}
	testassert.True(t, testassert.OkOf(h.blockOf()), "the delivery blocked while the rejection was replayed")
	// The note of a rejection made now would carry the blocked suffix; every
	// send is still the first rejection.
	requireOneAttempt(t, "the rejection", expiredSends(g, r.ID))
	g.requireStableSends(t)
}

// Without an embedder, a fallback whose reply was lost is replayed, and the
// replay still logs the unconfirmed result.
func TestPureKanderLogsTheReplayedUnconfirmedFallback(t *testing.T) {
	var typed, unconfirmed atomic.Int32
	lose := func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		next.ServeHTTP(httptest.NewRecorder(), r)
		denyTestAnswer(w, http.StatusBadGateway, api.CodeInternal)
	}
	tap := &answerTap{fault: func(w http.ResponseWriter, r *http.Request, next http.Handler, answer api.CollabAnswer) bool {
		switch {
		case answer.Note == typedNote && typed.Add(1) == 1:
			lose(w, r, next)
			return true
		case answer.Note == unconfirmedNote && unconfirmed.Add(1) == 2:
			lose(w, r, next)
			return true
		}
		return false
	}}
	h := newHarnessWrapped(t, 0, tap.wrap)
	sink := h.logs()
	_, c := h.claimed("pure-kander", true)
	r := h.request(c, "never acknowledged")
	polls := controlPolls(h, func(context.Context, string) (bool, error) { return false, nil })
	h.workAfter(16 * time.Second)
	typedAt := h.now()
	for {
		poll := nextAckPoll(t, polls)
		runAckPoll(h, poll)
		if !poll.at.Before(typedAt.Add(ackWindow)) {
			break
		}
	}
	ackResultOf(t, h.loop.deliveries[keyOf(c)], r.ID)
	h.workAfter(0)
	if got := h.requests(c)[0]; got.Note != unconfirmedNote || unconfirmed.Load() != 2 {
		t.Fatalf("the fallback committed while its reply was lost: %+v, %d sends", got, unconfirmed.Load())
	}
	h.workAfter(answerBackoffFirst)
	warnings := sink.findAll("request not acknowledged")
	if unconfirmed.Load() != 3 || len(warnings) != 1 || warnings[0]["request"] != r.ID || warnings[0]["level"] != "WARN" {
		t.Fatalf("the replay logs the unconfirmed result once: %d sends, %+v", unconfirmed.Load(), warnings)
	}
	requireOneAttempt(t, "the typed note", tap.withNote(typedNote))
	requireOneAttempt(t, "the fallback", tap.withNote(unconfirmedNote)[1:])
	tap.requireStableSends(t)
}

func TestRestartLoopClosesTheRequestFilesOfTheOldLoop(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("restart-files", true)
	r := h.request(c, "typed before the restart")
	h.workAfter(16 * time.Second)
	dir := h.loop.deliveries[keyOf(c)].files[r.ID].dir.Path
	old := h.loop
	h.restartLoop()
	testassert.False(t, h.loop == old || len(old.deliveries) != 0, "the helper replaces the loop after closing the old one")
	requireRequestDirRemoved(t, dir)
}

// Scenario R1: the worker starts again after the fallback committed and its
// audit failed.
func TestRestartReplaysTheCommittedFallback(t *testing.T) {
	rig, fallback := scenarioP(t, "restart-r1", gatewayAuditFails)
	rig.h.restartLoop()
	files := rig.h.countRequestFiles()
	results := len(rig.g.sendsOf(rig.r.ID, ackedNote))
	rig.h.workAfter(time.Second)
	sends := rig.g.sendsOf(rig.r.ID, ackedNote)
	if len(sends) != results+1 || sends[results].key != fallback.key || !bytes.Equal(sends[results].body, fallback.body) {
		t.Fatalf("the first round of the new loop sends the fallback once, as it was: %v", sends[results:])
	}
	testassert.Eq(t, rig.g.audited(fallback.key), 1, "the fallback key is audited once: %d", rig.g.audited(fallback.key))
	// The rebuilt typed note is the one sent before the restart.
	requireOneAttempt(t, "the typed note", rig.g.sendsOf(rig.r.ID, typedNote))
	rig.h.workAfter(answerBackoffMax)
	rig.h.workAfter(answerBackoffMax)
	got := len(rig.g.sendsOf(rig.r.ID, ackedNote))
	testassert.False(t, got != results+1, "later rounds send no result: %d sends, want %d", got, results+1)
	if len(rig.h.lines) != 1 || files.Load() != 0 {
		t.Fatalf("the new loop delivered again: lines=%d request files=%d", len(rig.h.lines), files.Load())
	}
	rig.g.requireStableSends(t)
	rig.g.requireContentKeys(t, rig.c, rig.r.ID)
}

// Scenario R2: the typed note and the result committed; only the audit of the
// typed note failed when the worker starts again.
func TestRestartReplaysTheTypedNoteBeforeTheResult(t *testing.T) {
	rig := newReplayRig(t, "restart-r2", func(send gatewaySend, prior int) gatewayReply {
		if send.answer.Note == typedNote && prior == 0 {
			return gatewayReply{mode: gatewayAuditFails}
		}
		return gatewayReply{}
	})
	rig.typeAndAcknowledge(t)
	rig.h.workAfter(0)
	typed := rig.g.sendsOf(rig.r.ID, typedNote)
	current := rig.h.requests(rig.c)[0]
	testassert.False(t, len(typed) != 1 || rig.g.audited(typed[0].key) != 0 || current.Note != ackedNote, "the result committed while the typed audit is open: %v %+v", typed, current)
	rig.h.restartLoop()
	files := rig.h.countRequestFiles()
	rig.h.workAfter(time.Second)
	typed = rig.g.sendsOf(rig.r.ID, typedNote)
	testassert.False(t, len(typed) != 2 || typed[1].answer.ExpectedRevision != current.Revision-2, "the new loop rebuilds the typed note two revisions back: %v", typed)
	requireOneAttempt(t, "the typed note", typed)
	// The rebuilt result is the fallback that committed before the restart:
	// the first result was refused, and every later one is that fallback.
	results := rig.g.sendsOf(rig.r.ID, ackedNote)
	testassert.False(t, len(results) != 3 || results[1].status != http.StatusOK, "the committed fallback is rebuilt once: %v", results)
	requireOneAttempt(t, "the result", results[1:])
	testassert.Eq(t, rig.g.audited(typed[0].key), 1, "the typed key is audited once: %d", rig.g.audited(typed[0].key))
	got := rig.h.requests(rig.c)[0]
	testassert.False(t, got.Status != current.Status || got.Note != current.Note || got.Revision != current.Revision, "the rebuild changes nothing: %+v, want %+v", got, current)
	if len(rig.h.lines) != 1 || files.Load() != 0 {
		t.Fatalf("the new loop delivered again: lines=%d request files=%d", len(rig.h.lines), files.Load())
	}
	rig.g.requireStableSends(t)
}

// Scenario R3: an older worker answered with random keys, so no content key
// was ever used and every rebuilt answer is refused.
func TestRestartAfterAnOlderWorkerChangesNothing(t *testing.T) {
	g := newGateway(nil)
	h := g.harness(t)
	p, c := h.claimed("restart-r3", true)
	r := h.request(c, "answered by an older worker")
	revision := r.Revision
	for _, note := range []string{reservationNote, typedNote, ackedNote} {
		answered, err := p.AnswerRequest(t.Context(), "", c.TaskID, r.ID, api.CollabAnswer{Status: api.RequestAccepted, ExpectedRevision: revision, Note: note}, *c.Claim())
		testassert.NoErr(t, err)
		revision = answered.Revision
	}
	before := h.requests(c)[0]
	written := len(g.ofRequest(r.ID))
	h.workAfter(time.Second)
	rebuilt := g.ofRequest(r.ID)[written:]
	testassert.Eq(t, len(rebuilt), 2, "the typed note and the result are rebuilt")
	for _, send := range rebuilt {
		testassert.False(t, send.status != http.StatusConflict || send.code != api.CodeRevisionConflict, "a rebuilt answer of an older worker is refused: %v", send)
	}
	got := h.requests(c)[0]
	testassert.False(t, got.Status != before.Status || got.Note != before.Note || got.Revision != before.Revision, "the rebuild changes nothing: %+v, want %+v", got, before)
	open := h.openAttempts(c)
	testassert.False(t, len(open) != 0, "no fallback follows a rebuilt result: %+v", open)
	h.workAfter(answerBackoffMax)
	h.workAfter(answerBackoffMax)
	if got := len(g.ofRequest(r.ID)); got != written+2 {
		t.Fatalf("later rounds send nothing: %d sends, want %d", got, written+2)
	}
}

// fakeTarget is the target resolution of a test: it fails with err while err is set,
// takes cost of the fake clock, and records when it was called and what its
// prompt typed.
type fakeTarget struct {
	h       *harness
	mu      sync.Mutex
	err     error
	typeErr error
	cost    time.Duration
	calls   []time.Time
	typed   []string
	onType  func()
}

func (h *harness) target(err error) *fakeTarget {
	p := &fakeTarget{h: h, err: err}
	h.loop.o.Resolve = p.resolve
	return p
}

func (p *fakeTarget) resolve(AgentAddress) (*Target, error) {
	p.mu.Lock()
	p.calls = append(p.calls, p.h.now())
	err, cost := p.err, p.cost
	p.mu.Unlock()
	if cost > 0 {
		p.h.advance(cost)
	}
	if err != nil {
		return nil, err
	}
	return &Target{Prompt: func(text string) error {
		if p.onType != nil {
			p.onType()
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		p.typed = append(p.typed, text)
		return p.typeErr
	}}, nil
}

func (p *fakeTarget) set(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.err = err
}

func (p *fakeTarget) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.calls)
}

func (p *fakeTarget) typedLines() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.typed)
}

// workAfter lets d of the fake clock pass and runs one work step of every
// credential. The renewals continue through the wait, so the lease stays active;
// the step runs once, at the end, whatever the renewal interval.
func (h *harness) workAfter(d time.Duration) {
	h.t.Helper()
	for left := d; left > 0; {
		step := min(left, 15*time.Second)
		h.advance(step)
		left -= step
		h.loop.renewRound(h.t.Context())
	}
	credentials, err := remote.Credentials(h.home)
	testassert.NoErr(h.t, err)
	h.loop.mu.Lock()
	for _, c := range credentials {
		h.loop.owed[keyOf(c)] = struct{}{}
	}
	h.loop.mu.Unlock()
	testassert.NoErr(h.t, testassert.ErrOf(h.loop.workRound(h.t.Context())))
}

// logs routes the log of the harness worker into a sink.
func (h *harness) logs() *logSink {
	sink := &logSink{}
	h.loop.o.Logger = slog.New(slog.NewJSONHandler(sink, nil))
	return sink
}

// findAll returns every log record with the message.
func (s *logSink) findAll(msg string) []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found []map[string]any
	for _, line := range strings.Split(s.buf.String(), "\n") {
		var record map[string]any
		if json.Unmarshal([]byte(line), &record) == nil && record["msg"] == msg {
			found = append(found, record)
		}
	}
	return found
}

// blockOf is the blocked state of the only credential.
func (h *harness) blockOf() (blockState, bool) {
	return h.loop.blockOf(keyOf(h.credential()))
}

// request creates a plain request for the task and returns it.
func (h *harness) request(c remote.Credential, message string) api.CollabRequest {
	h.t.Helper()
	r, err := h.project("host-b").CreateRequest(h.t.Context(), "", c.TaskID, api.NewCollabRequest{Kind: api.RequestFix, Message: message, TargetGeneration: c.Generation})
	testassert.NoErr(h.t, err)
	return r
}

func (h *harness) requests(c remote.Credential) []api.CollabRequest {
	h.t.Helper()
	requests, err := h.project("host-b").Requests(h.t.Context(), c.TaskID)
	testassert.NoErr(h.t, err)
	return requests
}

var errNoIdentity = errors.New("Session identity could not be verified: pane reported no session identity value")

func TestResolutionFailureLeavesTheRequestOpenAndUntyped(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("pre-send", true)
	r := h.request(c, "look at this")
	before := h.requests(c)[0]
	pr, sink := h.target(errNoIdentity), h.logs()
	h.workAfter(16 * time.Second)
	after := h.requests(c)
	testassert.False(t, len(after) != 1 || after[0].Status != api.RequestOpen || after[0].Revision != before.Revision, "the request must stay open and unanswered: %+v", after)
	if slices.Contains(h.credential().Delivered, r.ID) || len(pr.typedLines()) != 0 || len(h.deliveredLines()) != 0 {
		t.Fatalf("nothing may be reserved or typed: %v %v", h.credential().Delivered, pr.typedLines())
	}
	warn := sink.findAll("request delivery blocked before sending; retrying later")
	testassert.Eq(t, len(warn), 1, "one WARN per failure")
	for _, field := range []string{"request", "pending", "reason", "attempt", "blocked_since", "next_attempt"} {
		if _, ok := warn[0][field]; !ok {
			t.Fatalf("the WARN lacks %q: %v", field, warn[0])
		}
	}
	if warn[0]["request"] != r.ID || warn[0]["pending"] != float64(1) || !strings.Contains(warn[0]["reason"].(string), "no session identity value") {
		t.Fatalf("the WARN names the request, the count and the reason: %v", warn[0])
	}
}

func TestBackoffGrowsPerFailureInARow(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("backoff", true)
	h.request(c, "once")
	pr := h.target(errNoIdentity)
	h.workAfter(15 * time.Second)
	for n, wait := range []time.Duration{30, 60, 120, 240, 300, 300} {
		wait *= time.Second
		calls := pr.count()
		h.workAfter(wait - time.Second)
		testassert.Eq(t, pr.count(), calls, "failure %d: resolved %v before the backoff of %v ended", n+1, time.Second, wait)
		h.workAfter(time.Second)
		testassert.Eq(t, pr.count(), calls+1, "failure %d: the round after %v must resolve", n+1, wait)
		state, _ := h.blockOf()
		testassert.False(t, state.attempts != n+2, "failure %d: attempts = %d", n+1, state.attempts)
	}
}

// The failure counts of the first six rows are covered by
// TestBackoffGrowsPerFailureInARow; this pins that the wait stays at the cap.
func TestBackoffStaysAtTheCap(t *testing.T) {
	testassert.Eq(t, blockBackoff(40), blockBackoffMax, "backoff after 40 failures")
}

func TestOnlyTheFirstResolutionOfAnExecutionRunsPerRound(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("many", true)
	for _, message := range []string{"a", "b", "c"} {
		h.request(c, message)
	}
	pr := h.target(errNoIdentity)
	h.workAfter(16 * time.Second)
	testassert.Eq(t, pr.count(), 1, "a failed resolution ends the delivery of the execution for the round")
	state, _ := h.blockOf()
	testassert.False(t, state.pending != 3, "three requests wait: %+v", state)
}

func TestRecoveryReservesThenTypesOnceThenAcknowledges(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("recover", true)
	r := h.request(c, "after the outage")
	sink := h.logs()
	pr := h.target(errNoIdentity)
	h.workAfter(16 * time.Second)
	pr.set(nil)
	var atTyping api.CollabRequest
	pr.onType = func() { atTyping = h.requests(c)[0] }
	h.workAfter(30 * time.Second)
	lines := pr.typedLines()
	testassert.False(t, len(lines) != 1 || !strings.Contains(lines[0], r.ID), "one line typed after the recovery: %q", lines)
	testassert.False(t, atTyping.Status != api.RequestAccepted || !strings.Contains(atTyping.Note, "reserved"), "the request is reserved before it is typed: %+v", atTyping)
	final := h.requests(c)[0]
	testassert.False(t, final.Status != api.RequestAccepted || final.Note != typedNote, "the final answer: %+v", final)
	testassert.False(t, testassert.OkOf(h.blockOf()), "a typed line ends the block")
	unblocked := sink.findAll("request delivery unblocked")
	testassert.False(t, len(unblocked) != 1 || unblocked[0]["blocked_for"] == nil, "one INFO with blocked_for: %v", unblocked)
}

func TestTypingFailureStaysUncertainAndKeepsTheBlock(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("typing", true)
	h.request(c, "x")
	pr := h.target(errNoIdentity)
	h.workAfter(16 * time.Second)
	want, _ := h.blockOf()
	pr.set(nil)
	pr.typeErr = errors.New("transport closed")
	h.workAfter(30 * time.Second)
	got, blocked := h.blockOf()
	testassert.False(t, !blocked || got.since != want.since || got.attempts != want.attempts || !got.next.Equal(want.next) || got.reason != want.reason, "a failed typing does not touch the block: %+v then %+v", want, got)
	if request := h.requests(c)[0]; request.Status != api.RequestAccepted || !strings.Contains(request.Note, "uncertain") {
		t.Fatalf("an uncertain typing stays reserved: %+v", request)
	}
}

// refuseAnswers fails every request answer at the transport while armed, as a
// server that is busy or down would.
func refuseAnswers(armed *atomic.Bool, status int, code string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if armed.Load() && r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/answer") {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				_ = json.NewEncoder(w).Encode(api.Error{Code: code, Message: "refused by the test"})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func TestRefusedReservationTypesNothingAndLeavesTheBlockAlone(t *testing.T) {
	var armed atomic.Bool
	h := newHarnessWrapped(t, 0, refuseAnswers(&armed, http.StatusConflict, api.CodeRevisionConflict))
	_, c := h.claimed("refused", true)
	r := h.request(c, "x")
	pr := h.target(errNoIdentity)
	h.workAfter(16 * time.Second)
	want, _ := h.blockOf()
	pr.set(nil)
	armed.Store(true)
	h.workAfter(30 * time.Second)
	testassert.False(t, len(pr.typedLines()) != 0 || slices.Contains(h.credential().Delivered, r.ID) || h.requests(c)[0].Status != api.RequestOpen, "a refused reservation must not type, record the request, or answer it")
	got, blocked := h.blockOf()
	testassert.False(t, !blocked || got.since != want.since || got.attempts != want.attempts || !got.next.Equal(want.next), "a refused reservation does not touch the block: %+v then %+v", want, got)
	armed.Store(false)
	h.workAfter(16 * time.Second)
	testassert.Eq(t, len(pr.typedLines()), 1, "the next round tries again")
}

// A resolution may take as long as the work step allows; the reservation and the
// acknowledgement after it still get their own time. The outcome of the renewal
// is not under test: its call budget is the short interval of real time, which a
// loaded machine can exceed, so the work step is owed directly.
func TestReservationFollowsASlowResolution(t *testing.T) {
	const renew = 300 * time.Millisecond
	h := newHarnessRenewing(t, renew)
	_, c := h.claimed("slow-resolution", true)
	h.request(c, "x")
	typed := atomic.Int32{}
	h.loop.o.Resolve = func(AgentAddress) (*Target, error) {
		time.Sleep(2 * renew)
		return &Target{Prompt: func(string) error { typed.Add(1); return nil }}, nil
	}
	h.workAfter(2 * renew)
	if request := h.requests(c)[0]; typed.Load() != 1 || request.Status != api.RequestAccepted || request.Note != typedNote {
		t.Fatalf("typed=%d request=%+v", typed.Load(), request)
	}
}

func TestAWorkerThatStartsAgainResolvesAtOnce(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("restart", true)
	h.request(c, "x")
	h.target(errNoIdentity)
	h.workAfter(16 * time.Second)
	testassert.True(t, testassert.OkOf(h.blockOf()), "the first failure blocks")
	h.restartLoop()
	pr := h.target(errNoIdentity)
	h.workAfter(time.Second)
	testassert.Eq(t, pr.count(), 1, "a new worker has no memory of the block")
}

// The block follows the credential: a credential that is gone or lost takes its
// state with it.
func TestTheBlockEndsWithItsCredential(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("gone", true)
	h.request(c, "x")
	h.target(errNoIdentity)
	h.workAfter(16 * time.Second)
	key := keyOf(c)
	testassert.True(t, testassert.OkOf(h.loop.blockOf(key)), "blocked")
	testassert.NoErr(t, remote.RemoveCredential(h.home, c))
	h.workAfter(time.Second)
	testassert.False(t, testassert.OkOf(h.loop.blockOf(key)), "a removed credential keeps no block")
}

func TestTargetChangeAndBackoffDecideTheGate(t *testing.T) {
	h := newHarness(t)
	key := credentialKey{TaskID: "t"}
	start := h.now()
	h.loop.failResolution(key, "w1", "s1", "first", start, 0)
	state := h.loop.failResolution(key, "w1", "s1", "again", start.Add(30*time.Second), 0)
	testassert.False(t, state.attempts != 2 || !state.since.Equal(start), "a failure against the same target counts up: %+v", state)
	testassert.False(t, h.loop.canResolve(key, start.Add(31*time.Second), "w1", "s1", time.Time{}), "the backoff of 60 seconds is still running")
	testassert.False(t, !h.loop.canResolve(key, start.Add(31*time.Second), "w2", "s1", time.Time{}) || !h.loop.canResolve(key, start.Add(31*time.Second), "w1", "s2", time.Time{}), "a card that names another target is tried at once")
	state = h.loop.failResolution(key, "w2", "s1", "other", start.Add(31*time.Second), 0)
	testassert.False(t, state.attempts != 1 || !state.since.Equal(start) || !state.next.Equal(start.Add(61*time.Second)), "a new target counts from one and keeps the start of the block: %+v", state)
	testassert.True(t, h.loop.canResolve(key, start.Add(32*time.Second), "w2", "s1", start.Add(32*time.Second)), "a dispatch deadline that has come opens the gate")
}

func TestDelayedExecutionsKeepTheirStateAndGoFirstNextRound(t *testing.T) {
	h := newHarness(t)
	var creds []remote.Credential
	for _, name := range []string{"a-one", "b-two", "c-three", "d-four"} {
		_, c := h.claimedAs(name, "exec-"+name, true)
		h.request(c, name)
		creds = append(creds, c)
	}
	pr := h.target(errNoIdentity)
	pr.cost = 10 * time.Second
	h.workAfter(16 * time.Second)
	testassert.Eq(t, pr.count(), 3, "the budget of 30 seconds allows three resolutions of 10 seconds")
	var postponed []remote.Credential
	for _, c := range creds {
		if _, ok := h.loop.blockOf(keyOf(c)); !ok {
			postponed = append(postponed, c)
		}
	}
	testassert.Eq(t, len(postponed), 1, "the postponed execution keeps no state of a failure")
	pr.cost = 0
	h.workAfter(15 * time.Second)
	testassert.True(t, testassert.OkOf(h.loop.blockOf(keyOf(postponed[0]))), "the postponed execution resolves in the next round, with a fresh budget")
}
