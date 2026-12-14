package worker

import (
	"errors"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/workeranswerreplay"
	"github.com/dualface/kander/v2/internal/statemachine/workerdelivery"
	"github.com/dualface/kander/v2/internal/statemachine/workerguards"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestWorkerDeliveryKernelRefinementAndNegativeControls(t *testing.T) {
	// Negative control 1: TypePrompt before MarkDelivered is refused and leaves state unchanged.
	s0 := workerdelivery.Initial(workerDeliveryParams)
	sRes, ok := workerdelivery.Step(s0, workerdelivery.Reserve{}, workerDeliveryParams)
	testassert.True(t, ok, "Reserve from open must succeed")
	if next, ok := workerdelivery.Step(sRes, workerdelivery.TypePrompt{Ok: true}, workerDeliveryParams); ok || next != sRes {
		t.Fatalf("TypePrompt before MarkDelivered must refuse unchanged: ok=%v next=%+v", ok, next)
	}
	testassert.False(t, workerdelivery.CanType(sRes, workerDeliveryParams), "CanType must be false before MarkDelivered")

	// Crash before MarkDelivered safely resumes via ReservedUntyped -> Resume -> MarkDelivered -> TypePrompt.
	sBeforeCrash, ok := workerdelivery.Step(sRes, workerdelivery.WorkerRestart{}, workerDeliveryParams)
	testassert.False(t, !ok || !workerdelivery.ReservedUntyped(sBeforeCrash, workerDeliveryParams) || !workerdelivery.Deliverable(sBeforeCrash, workerDeliveryParams), "crash before mark must stay reservedUntyped and deliverable: %+v", sBeforeCrash)
	sResumed, ok := workerdelivery.Step(sBeforeCrash, workerdelivery.Resume{}, workerDeliveryParams)
	testassert.True(t, ok, "Resume from crash-before-mark must succeed")
	sMarked, ok := workerdelivery.Step(sResumed, workerdelivery.MarkDelivered{}, workerDeliveryParams)
	testassert.False(t, !ok || !workerdelivery.CanType(sMarked, workerDeliveryParams), "MarkDelivered must enable CanType: %+v", sMarked)
	sPrompted, ok := workerdelivery.Step(sMarked, workerdelivery.TypePrompt{Ok: true}, workerDeliveryParams)
	testassert.False(t, !ok || sPrompted.TypedCount != 1, "TypePrompt must increment TypedCount to 1: %+v", sPrompted)

	// Negative control 2: Crash after MarkDelivered permanently suppresses Resume and TypePrompt.
	sAfterCrash, ok := workerdelivery.Step(sMarked, workerdelivery.WorkerRestart{}, workerDeliveryParams)
	testassert.True(t, ok, "WorkerRestart after MarkDelivered must succeed")
	testassert.False(t, workerdelivery.Deliverable(sAfterCrash, workerDeliveryParams) || workerdelivery.ReservedUntyped(sAfterCrash, workerDeliveryParams), "crash after mark must not be deliverable or reservedUntyped: %+v", sAfterCrash)
	if next, ok := workerdelivery.Step(sAfterCrash, workerdelivery.Resume{}, workerDeliveryParams); ok || next != sAfterCrash {
		t.Fatalf("Resume after post-mark crash must refuse unchanged: ok=%v next=%+v", ok, next)
	}
	if next, ok := workerdelivery.Step(sAfterCrash, workerdelivery.TypePrompt{Ok: true}, workerDeliveryParams); ok || next != sAfterCrash {
		t.Fatalf("TypePrompt after post-mark crash must refuse unchanged: ok=%v next=%+v", ok, next)
	}

	// Negative control 3: Legacy reservation is never resumed or typed.
	cred := &remote.Credential{Generation: 2}
	legacyReq := api.CollabRequest{ID: "req-leg", Status: api.RequestAccepted, Note: "older worker note", TargetGeneration: 2}
	testassert.Eq(t, evalCandidateFilter(legacyReq, cred), workerguards.CandidateVerdictSkip, "legacy reservation")
	testassert.False(t, reservedUntyped(legacyReq, cred), "legacy reservation must not match reservedUntyped")
	sLeg := projectWorkerDelivery(legacyReq, false, workerdelivery.DelivStageIdle, 0)
	testassert.Eq(t, sLeg.Srv, workerdelivery.SrvStateLegacyReserved, "legacy projection srv")
	if next, ok := workerdelivery.Step(sLeg, workerdelivery.Resume{}, workerDeliveryParams); ok || next != sLeg {
		t.Fatalf("Resume on legacy reservation must refuse unchanged: ok=%v", ok)
	}
	if next, ok := workerdelivery.Step(sLeg, workerdelivery.TypePrompt{Ok: true}, workerDeliveryParams); ok || next != sLeg {
		t.Fatalf("TypePrompt on legacy reservation must refuse unchanged: ok=%v", ok)
	}
}

func TestWorkerDeliveryGuardsProposalRouteAndBlock(t *testing.T) {
	testassert.
		// ProposalUsability: no dispatch stays Usable even if other flags are false.
		Eq(t, evalProposalUsability(false, true, true, false), workerguards.ProposalVerdictUsable, "non-dispatch proposal")
	testassert.Eq(t, evalProposalUsability(true, true, true, false), workerguards.ProposalVerdictDropAlreadyRejecting, "already-rejecting proposal")
	testassert.Eq(t, evalProposalUsability(true, false, true, false), workerguards.ProposalVerdictRejectExpired, "expired proposal")
	testassert.Eq(t, evalProposalUsability(true, false, false, false), workerguards.ProposalVerdictRejectStale, "stale proposal")
	testassert.Eq(

		// RouteEligible distinguishes missing route vs local credential mismatch.
		t, evalRouteEligible("", "codex s", "", ""), workerguards.RouteVerdictMissingRoute, "missing window")
	testassert.Eq(t, evalRouteEligible("tmux:%1", "codex s", "tmux:%2", "codex s"), workerguards.RouteVerdictRouteMismatch, "mismatched window")
	testassert.Eq(t, evalRouteEligible("tmux:%1", "codex s", "tmux:%1", "codex s"), workerguards.RouteVerdictRouteOk, "matching route")
	testassert.

		// CanResolveGate refuses only when blocked with no wake condition.
		False(t, evalCanResolveGate(true, false, false, false, false), "blocked without wake condition must refuse resolution")
	for name, ok := range map[string]bool{
		"unblocked":       evalCanResolveGate(false, false, false, false, false),
		"targetChanged":   evalCanResolveGate(true, true, false, false, false),
		"backoffElapsed":  evalCanResolveGate(true, false, true, false, false),
		"pathAdvanced":    evalCanResolveGate(true, false, false, true, false),
		"deadlineReached": evalCanResolveGate(true, false, false, false, true),
	} {
		testassert.True(t, ok, "CanResolveGate(%s) must allow resolution", name)
	}
}

func TestWorkerAnswerReplayKernelRefinementAndNegativeControls(t *testing.T) {
	// HTTP 5xx is ALWAYS transient even when carrying a deterministic error code.
	for _, code := range []string{api.CodeRevisionConflict, api.CodeNotFound, api.CodeIdempotencyMismatch, api.CodeTakenOver} {
		_, class := evalAnswerRefusal(&api.Error{Status: http.StatusServiceUnavailable, Code: code})
		testassert.False(t, class != workerguards.RefusalClassTransient, "503 with code %s must classify Transient, got %v", code, class)
	}
	if _, class := evalAnswerRefusal(errors.New("eof")); class != workerguards.RefusalClassTransient {
		t.Fatalf("non-API error must classify Transient, got %v", class)
	}
	if _, class := evalAnswerRefusal(&api.Error{Status: http.StatusConflict, Code: api.CodeRevisionConflict}); class != workerguards.RefusalClassRevisionConflict {
		t.Fatalf("409 revision_conflict must classify RevisionConflict, got %v", class)
	}
	if _, class := evalAnswerRefusal(&api.Error{Status: http.StatusConflict, Code: api.CodeIdempotencyMismatch}); class != workerguards.RefusalClassIdempotencyMismatch {
		t.Fatalf("409 idempotency_mismatch must classify IdempotencyMismatch, got %v", class)
	}
	testassert.

		// AnswerSendClassify: fallback strictly requires non-rebuilt result + fallbackAllowed + RevisionConflict.
		Eq(t, evalAnswerSend(false, workerguards.RefusalClassRevisionConflict, true, answerResult, false), workerguards.SendActionFallback, "fresh result revision_conflict")
	testassert.Eq(t, evalAnswerSend(false, workerguards.RefusalClassRevisionConflict, true, answerResult, true), workerguards.SendActionDropRefused, "rebuilt result revision_conflict must never fallback:")
	testassert.Eq(t, evalAnswerSend(false, workerguards.RefusalClassRevisionConflict, false, answerResult, false), workerguards.SendActionDropRefused, "second fallback round must drop:")
	testassert.Eq(t, evalAnswerSend(false, workerguards.RefusalClassRevisionConflict, true, answerTyped, false), workerguards.SendActionDropRefused, "typed revision_conflict must drop:")

	// Negative controls on WorkerAnswerReplay kernel state machine.
	s0 := workeranswerreplay.Initial(workerReplayParams)
	sReb, ok := workeranswerreplay.Step(s0, workeranswerreplay.Rebuild{}, workerReplayParams)
	testassert.False(t, !ok || !sReb.Rebuilt, "Rebuild from initial must produce Rebuilt=true: ok=%v state=%+v", ok, sReb)
	if next, ok := workeranswerreplay.Step(sReb, workeranswerreplay.SendRevConflict{}, workerReplayParams); ok || next != sReb {
		t.Fatalf("rebuilt attempt must refuse SendRevConflict unchanged: ok=%v next=%+v", ok, next)
	}

	// Single fallback round: once holder finishes, FallbackResolve drops without mutating Srv.
	sSub, ok := workeranswerreplay.Step(s0, workeranswerreplay.Submit{Kind: workeranswerreplay.AnsKindResult}, workerReplayParams)
	testassert.True(t, ok, "Submit(result) must succeed")
	sWait, ok := workeranswerreplay.Step(sSub, workeranswerreplay.SendRevConflict{}, workerReplayParams)
	testassert.False(t, !ok || sWait.Attempt != workeranswerreplay.AttemptSlotFallbackWait, "first SendRevConflict must enter FallbackWait: ok=%v state=%+v", ok, sWait)
	sHolder, ok := workeranswerreplay.Step(sWait, workeranswerreplay.HolderDone{}, workerReplayParams)
	testassert.True(t, ok, "HolderDone must succeed")
	sDropped, ok := workeranswerreplay.Step(sHolder, workeranswerreplay.FallbackResolve{}, workerReplayParams)
	testassert.False(t, !ok || sDropped.Attempt != workeranswerreplay.AttemptSlotNone || sDropped.Srv != workeranswerreplay.SrvViewHolderFinal, "FallbackResolve after HolderDone must drop preserving HolderFinal: ok=%v state=%+v", ok, sDropped)

	// Closed rejection permanence: once a rejection settles or drops, Rejecting stays true and duplicate Submit is refused.
	sRej, ok := workeranswerreplay.Step(s0, workeranswerreplay.Submit{Kind: workeranswerreplay.AnsKindRejection}, workerReplayParams)
	testassert.True(t, ok, "Submit(rejection) must succeed")
	sClosed, ok := workeranswerreplay.Step(sRej, workeranswerreplay.SettleDrop{}, workerReplayParams)
	testassert.False(t, !ok || !workeranswerreplay.Rejecting(sClosed, workerReplayParams), "SettleDrop on rejection must latch Rejecting: ok=%v state=%+v", ok, sClosed)
	if next, ok := workeranswerreplay.Step(sClosed, workeranswerreplay.Submit{Kind: workeranswerreplay.AnsKindRejection}, workerReplayParams); ok || next != sClosed {
		t.Fatalf("Submit(rejection) after closedRej must refuse unchanged: ok=%v next=%+v", ok, next)
	}
}

func TestRebuildAttemptsZeroServerMutationAndProductionTraces(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	c := remote.Credential{ExecutionID: "x-1", Generation: 4}

	// rev >= 3 acked produces typed (rev-2) then result (rev-1), strictly below current rev.
	acked := api.CollabRequest{
		ID: "req-1", TargetGeneration: 4, UpdatedAt: now.Add(-time.Minute),
		Revision: 3, Status: api.RequestAccepted, Note: ackedNote,
	}
	rebuilt := rebuiltAttempts(c, acked, now)
	testassert.False(t, len(rebuilt) != 2 || rebuilt[0].kind != answerTyped || rebuilt[0].body.ExpectedRevision != 1 || rebuilt[1].kind != answerResult || rebuilt[1].body.ExpectedRevision != 2, "unexpected rebuilt attempts for rev=3 acked: %+v", rebuilt)
	for _, a := range rebuilt {
		testassert.False(t, a.body.ExpectedRevision >= acked.Revision, "rebuilt attempt expected revision %d must be strictly below current %d", a.body.ExpectedRevision, acked.Revision)
	}

	// rev == 2 acked omits typed (no rev-2) and produces result only at rev-1.
	ackedRev2 := acked
	ackedRev2.Revision = 2
	rebuilt2 := rebuiltAttempts(c, ackedRev2, now)
	testassert.False(t, len(rebuilt2) != 1 || rebuilt2[0].kind != answerResult || rebuilt2[0].body.ExpectedRevision != 1, "unexpected rebuilt attempts for rev=2 acked: %+v", rebuilt2)

	// Holder-done request produces zero rebuilt attempts.
	holderDone := acked
	holderDone.Status = api.RequestDone
	got := rebuiltAttempts(c, holderDone, now)
	testassert.False(t, len(got) != 0, "holder done request must rebuild nothing, got %+v", got)

	// Live restart + rebuild zero-mutation refinement via real worker rig & server.
	var mu sync.Mutex
	var seenMachines []string
	var sawRebuildEvent bool
	restore := setWorkerKernelObserver(func(tr workerKernelTrace) {
		mu.Lock()
		if !slices.Contains(seenMachines, tr.Machine) {
			seenMachines = append(seenMachines, tr.Machine)
		}
		if tr.Machine == "workeranswerreplay" {
			if _, ok := tr.Event.(workeranswerreplay.Rebuild); ok && tr.Accepted {
				sawRebuildEvent = true
			}
		}
		mu.Unlock()
	})
	defer restore()

	rig := newReplayRig(t, "kernel-rebuild-live", func(send gatewaySend, _ int) gatewayReply {
		return gatewayReply{}
	})
	// Drive through reserve (rev=2), typedNote (rev=3), and ackedNote (rev=4).
	rig.typeAndAcknowledge(t)
	rig.h.workAfter(0)
	before := rig.h.requests(rig.c)[0]
	testassert.False(t, before.Status != api.RequestAccepted || before.Note != ackedNote || before.Revision < 3, "expected committed acked request at rev >= 3 before restart, got %+v", before)
	beforeTyped := len(rig.g.sendsOf(rig.r.ID, typedNote))
	beforeAcked := len(rig.g.sendsOf(rig.r.ID, ackedNote))
	beforeLines := len(rig.h.lines)

	// Restart into a brand-new worker loop sharing the same home, gateway, and server.
	// The first round rebuilds BOTH typed (rev-2) and result (rev-1) and sends both.
	rig.h.restartLoop()
	rig.h.workAfter(time.Second)
	rig.h.workAfter(answerBackoffMax)

	afterTyped := rig.g.sendsOf(rig.r.ID, typedNote)
	afterAcked := rig.g.sendsOf(rig.r.ID, ackedNote)
	testassert.False(t, len(afterTyped) != beforeTyped+1 || len(afterAcked) != beforeAcked+1, "restarted worker must send BOTH rebuilt typed and result attempts: typed=%d->%d acked=%d->%d", beforeTyped, len(afterTyped), beforeAcked, len(afterAcked))
	testassert.Eq(t, afterTyped[beforeTyped].answer.ExpectedRevision, before.Revision-2, "rebuilt typed expected_revision=%d want %d", afterTyped[beforeTyped].answer.ExpectedRevision, before.Revision-2)
	testassert.Eq(t, afterAcked[beforeAcked].answer.ExpectedRevision, before.Revision-1, "rebuilt result expected_revision=%d want %d", afterAcked[beforeAcked].answer.ExpectedRevision, before.Revision-1)
	after := rig.h.requests(rig.c)[0]
	testassert.False(t, after.Status != before.Status || after.Note != before.Note || after.Revision != before.Revision, "rebuilt sends mutated server request: before=%+v after=%+v", before, after)
	testassert.Eq(t, len(rig.h.openAttempts(rig.c)), 0, "rebuilt attempts must drain cleanly after restart: open=%+v", rig.h.openAttempts(rig.c))
	testassert.Eq(t, len(rig.h.lines), beforeLines, "restarted worker must not re-type already delivered request: lines")

	mu.Lock()
	defer mu.Unlock()
	for _, want := range []string{"workerguards", "workerdelivery", "workeranswerreplay"} {
		testassert.True(t, slices.Contains(seenMachines, want), "production worker rig did not invoke kernel %q; observed=%v", want, seenMachines)
	}
	testassert.True(t, sawRebuildEvent, "restarted worker did not invoke workeranswerreplay.Rebuild")
}

func TestRecordAckProjectsReservedAndTypedSrvState(t *testing.T) {
	// Case 1: typedNote fails transiently with 503 BEFORE commit (gatewayRefuse),
	// so server stays at SrvStateReserved (rev=2). Initial ackedNote commits at
	// rev=3, stepping RecordAck(SrvStateReserved -> SrvStateAcked) on 2xx.
	var mu sync.Mutex
	var traces []workerKernelTrace
	restore := setWorkerKernelObserver(func(tr workerKernelTrace) {
		mu.Lock()
		traces = append(traces, tr)
		mu.Unlock()
	})
	defer restore()

	resetTraces := func() []workerKernelTrace {
		mu.Lock()
		defer mu.Unlock()
		out := slices.Clone(traces)
		traces = nil
		return out
	}

	rigReserved := newReplayRig(t, "ack-srv-reserved", func(send gatewaySend, _ int) gatewayReply {
		if send.answer.Note == typedNote {
			return gatewayReply{mode: gatewayRefuse, status: http.StatusServiceUnavailable, code: api.CodeNotReady}
		}
		return gatewayReply{}
	})
	rigReserved.typeAndAcknowledge(t)
	rigReserved.h.workAfter(0)
	got := rigReserved.h.requests(rigReserved.c)[0]
	testassert.False(t, got.Note != ackedNote || got.Revision != 3, "expected ackedNote committed at rev=3 when typedNote failed pre-commit with 503, got %+v", got)
	c1Traces := resetTraces()
	sawC1Typed, sawC1AckFromReserved := false, false
	for _, tr := range c1Traces {
		if tr.Machine != "workerdelivery" || !tr.Accepted {
			continue
		}
		before, _ := tr.Before.(workerdelivery.State)
		after, _ := tr.Expected.(workerdelivery.State)
		if _, ok := tr.Event.(workerdelivery.RecordTyped); ok {
			sawC1Typed = true
		}
		if _, ok := tr.Event.(workerdelivery.RecordAck); ok &&
			before.Delivered && before.Srv == workerdelivery.SrvStateReserved && after.Srv == workerdelivery.SrvStateAcked {
			sawC1AckFromReserved = true
		}
	}
	testassert.False(t, sawC1Typed || !sawC1AckFromReserved, "case 1 (pre-commit 503): want no RecordTyped and RecordAck(Reserved->Acked), got typed=%v ackReserved=%v", sawC1Typed, sawC1AckFromReserved)

	// Case 2: typedNote succeeds (2xx, rev=3), then ackedNote succeeds (2xx, rev=4).
	rigTyped := newReplayRig(t, "ack-srv-typed", func(send gatewaySend, _ int) gatewayReply {
		return gatewayReply{}
	})
	rigTyped.typeAndAcknowledge(t)
	rigTyped.h.workAfter(0)
	if got := rigTyped.h.requests(rigTyped.c)[0]; got.Note != ackedNote || got.Revision != 4 {
		t.Fatalf("expected ackedNote committed at rev=4 after typedNote 2xx, got %+v", got)
	}
	c2Traces := resetTraces()
	sawC2Typed, sawC2AckFromTyped := false, false
	for _, tr := range c2Traces {
		if tr.Machine != "workerdelivery" || !tr.Accepted {
			continue
		}
		before, _ := tr.Before.(workerdelivery.State)
		after, _ := tr.Expected.(workerdelivery.State)
		if _, ok := tr.Event.(workerdelivery.RecordTyped); ok &&
			before.Srv == workerdelivery.SrvStateReserved && after.Srv == workerdelivery.SrvStateTyped {
			sawC2Typed = true
		}
		if _, ok := tr.Event.(workerdelivery.RecordAck); ok &&
			before.Delivered && before.Srv == workerdelivery.SrvStateTyped && after.Srv == workerdelivery.SrvStateAcked {
			sawC2AckFromTyped = true
		}
	}
	testassert.False(t, !sawC2Typed || !sawC2AckFromTyped, "case 2 (2xx typedNote): want RecordTyped(Reserved->Typed) and RecordAck(Typed->Acked), got typed=%v ackTyped=%v", sawC2Typed, sawC2AckFromTyped)

	// Case 3 (PMQA-007 gatewayLostReply): typedNote commits on server (rev=2->3)
	// with reply lost. Delivery must NOT step RecordTyped yet; initial ackedNote
	// (expRev=2) must hit 409 -> SendRevConflict -> FallbackResolve -> live read
	// observes typedNote and steps RecordTyped(Reserved->Typed) -> fallback
	// (expRev=3) commits 2xx at rev=4 and steps RecordAck(Typed->Acked), with
	// ZERO speculative RecordAck(Reserved->Acked).
	rigLost := newReplayRig(t, "ack-srv-lost-typed-reply", func(send gatewaySend, prior int) gatewayReply {
		if send.answer.Note == typedNote && prior == 0 {
			return gatewayReply{mode: gatewayLostReply}
		}
		return gatewayReply{}
	})
	rigLost.typeAndAcknowledge(t)
	deliverTraces := resetTraces()
	for _, tr := range deliverTraces {
		if tr.Machine == "workerdelivery" {
			_, ok := tr.Event.(workerdelivery.RecordTyped)
			testassert.False(t, ok, "RecordTyped must not fire when typedNote reply is lost: %+v", tr)
			if _, ok := tr.Event.(workerdelivery.RecordAck); ok {
				t.Fatalf("RecordAck must not fire during delivery: %+v", tr)
			}
		}
	}
	mid := rigLost.h.requests(rigLost.c)[0]
	testassert.False(t, mid.Note != typedNote || mid.Revision != 3, "gatewayLostReply must have committed typedNote at rev=3 on server, got %+v", mid)

	rigLost.h.workAfter(0)
	ackRoundTraces := resetTraces()
	sends := rigLost.g.sendsOf(rigLost.r.ID, ackedNote)
	testassert.False(t, len(sends) != 2 || sends[0].status != http.StatusConflict || sends[1].status != http.StatusOK, "expected 409 then 200 fallback on ackedNote after lost typedNote reply, got %+v", sends)
	if sends[0].answer.ExpectedRevision != 2 || sends[1].answer.ExpectedRevision != 3 {
		t.Fatalf("expected initial expRev=2 and fallback expRev=3, got %d and %d",
			sends[0].answer.ExpectedRevision, sends[1].answer.ExpectedRevision)
	}
	if got := rigLost.h.requests(rigLost.c)[0]; got.Status != api.RequestAccepted || got.Note != ackedNote || got.Revision != 4 {
		t.Fatalf("expected final ackedNote at rev=4 after fallback, got %+v", got)
	}

	revConflictIdx, fallbackIdx, recordTypedIdx, recordAckIdx := -1, -1, -1, -1
	for i, tr := range ackRoundTraces {
		if !tr.Accepted {
			continue
		}
		if tr.Machine == "workeranswerreplay" {
			if _, ok := tr.Event.(workeranswerreplay.SendRevConflict); ok && revConflictIdx == -1 {
				revConflictIdx = i
			}
			if _, ok := tr.Event.(workeranswerreplay.FallbackResolve); ok && fallbackIdx == -1 {
				fallbackIdx = i
			}
		}
		if tr.Machine == "workerdelivery" {
			before, _ := tr.Before.(workerdelivery.State)
			after, _ := tr.Expected.(workerdelivery.State)
			if _, ok := tr.Event.(workerdelivery.RecordTyped); ok {
				testassert.False(t, before.Srv != workerdelivery.SrvStateReserved || after.Srv != workerdelivery.SrvStateTyped, "unexpected RecordTyped transition in fallback: %+v", tr)
				recordTypedIdx = i
			}
			if _, ok := tr.Event.(workerdelivery.RecordAck); ok {
				testassert.NotEq(t, before.Srv, workerdelivery.SrvStateReserved, "speculative RecordAck from SrvStateReserved must not fire on lost typedNote reply: %+v", tr)
				testassert.False(t, !before.Delivered || before.Srv != workerdelivery.SrvStateTyped || after.Srv != workerdelivery.SrvStateAcked, "unexpected RecordAck transition after fallback: %+v", tr)
				recordAckIdx = i
			}
		}
	}
	testassert.False(t, revConflictIdx == -1 || fallbackIdx <= revConflictIdx || recordTypedIdx <= fallbackIdx || recordAckIdx <= recordTypedIdx, "expected kernel sequence SendRevConflict < FallbackResolve < RecordTyped(Reserved->Typed) < RecordAck(Typed->Acked), got indices rc=%d fb=%d rt=%d ra=%d", revConflictIdx, fallbackIdx, recordTypedIdx, recordAckIdx)

	// Replaying the still-open typedNote attempt after backoff must settle via
	// stored server receipt without emitting a duplicate RecordTyped or mutating rev=4.
	rigLost.h.workAfter(answerBackoffFirst)
	replayTraces := resetTraces()
	for _, tr := range replayTraces {
		if tr.Machine == "workerdelivery" {
			_, ok := tr.Event.(workerdelivery.RecordTyped)
			testassert.False(t, ok, "replayed typedNote receipt after ack must not re-fire RecordTyped: %+v", tr)
		}
	}
	if got := rigLost.h.requests(rigLost.c)[0]; got.Note != ackedNote || got.Revision != 4 {
		t.Fatalf("typedNote receipt replay mutated server state: %+v", got)
	}
	testassert.Eq(t, len(rigLost.h.openAttempts(rigLost.c)), 0, "expected replay table drained after typedNote receipt replay, open=%+v", rigLost.h.openAttempts(rigLost.c))
}

func TestHistoricalAckReplayAfterHolderDoneDoesNotStepRecordAck(t *testing.T) {
	var mu sync.Mutex
	var traces []workerKernelTrace
	restore := setWorkerKernelObserver(func(tr workerKernelTrace) {
		mu.Lock()
		traces = append(traces, tr)
		mu.Unlock()
	})
	defer restore()

	resetTraces := func() []workerKernelTrace {
		mu.Lock()
		defer mu.Unlock()
		out := slices.Clone(traces)
		traces = nil
		return out
	}

	// Case A (PMQA-007): fallback ackedNote commits with 503 (gatewayAuditFails),
	// holder then answers done, and next round replayAnswers runs before deliver
	// and receives the 2xx historical receipt. Reconciling live server state must
	// step HolderFinish(Typed -> Finished) once and SettleDrop(HolderFinal), with
	// ZERO RecordAck, ZERO RecordTyped, and ZERO SendOk.
	rigHolder, _ := scenarioP(t, "replay-after-holder-done", gatewayAuditFails)
	current := rigHolder.h.requests(rigHolder.c)[0]
	decision, err := rigHolder.p.AnswerRequest(t.Context(), "", rigHolder.c.TaskID, rigHolder.r.ID, api.CollabAnswer{
		ExpectedRevision: current.Revision, Status: api.RequestDone, Note: "holder handled the request",
	}, *rigHolder.c.Claim())
	testassert.NoErr(t, err)
	_ = resetTraces()

	rigHolder.h.workAfter(answerBackoffFirst)
	holderReplayTraces := resetTraces()

	holderFinishCount := 0
	settleDropHolderFinalCount := 0
	for _, tr := range holderReplayTraces {
		if !tr.Accepted {
			continue
		}
		switch tr.Machine {
		case "workerdelivery":
			before, _ := tr.Before.(workerdelivery.State)
			after, _ := tr.Expected.(workerdelivery.State)
			if _, ok := tr.Event.(workerdelivery.RecordAck); ok {
				t.Fatalf("historical ACK replay after holder done must not step RecordAck: %+v", tr)
			}
			if _, ok := tr.Event.(workerdelivery.RecordTyped); ok {
				t.Fatalf("historical typed replay after holder done must not step RecordTyped: %+v", tr)
			}
			if _, ok := tr.Event.(workerdelivery.HolderFinish); ok {
				testassert.False(t, before.Srv != workerdelivery.SrvStateTyped || after.Srv != workerdelivery.SrvStateFinished, "unexpected HolderFinish transition during post-holder replay: %+v", tr)
				holderFinishCount++
			}
		case "workeranswerreplay":
			before, _ := tr.Before.(workeranswerreplay.State)
			if _, ok := tr.Event.(workeranswerreplay.SendOk); ok {
				t.Fatalf("historical replay after holder done must step SettleDrop(HolderFinal), not SendOk: %+v", tr)
			}
			if _, ok := tr.Event.(workeranswerreplay.SettleDrop); ok && before.Srv == workeranswerreplay.SrvViewHolderFinal {
				settleDropHolderFinalCount++
			}
		}
	}
	testassert.Eq(t, holderFinishCount, 1, "expected exactly 1 HolderFinish(Typed->Finished) on post-holder replay,")
	testassert.Eq(t, settleDropHolderFinalCount, 2, "expected 2 SettleDrop(HolderFinal) events (typed + fallback),")
	got := rigHolder.h.requests(rigHolder.c)[0]
	testassert.False(t, got.Status != decision.Status || got.Note != decision.Note || got.Revision != decision.Revision, "holder terminal answer must stay unchanged: got=%+v want=%+v", got, decision)
	testassert.Eq(t, len(rigHolder.h.openAttempts(rigHolder.c)), 0, "expected replay table drained after post-holder replay, open=%+v", rigHolder.h.openAttempts(rigHolder.c))

	// Case B: same scenarioP setup WITHOUT holder answering done; live read
	// confirms RequestAccepted with ackedNote, stepping RecordAck(Typed -> Acked)
	// once with ZERO HolderFinish and ZERO duplicate RecordTyped.
	rigActive, _ := scenarioP(t, "replay-while-acked-active", gatewayAuditFails)
	_ = resetTraces()

	rigActive.h.workAfter(answerBackoffFirst)
	activeReplayTraces := resetTraces()

	recordAckCount := 0
	for _, tr := range activeReplayTraces {
		if !tr.Accepted || tr.Machine != "workerdelivery" {
			continue
		}
		before, _ := tr.Before.(workerdelivery.State)
		after, _ := tr.Expected.(workerdelivery.State)
		_, ok := tr.Event.(workerdelivery.HolderFinish)
		testassert.False(t, ok, "active acked replay must not step HolderFinish: %+v", tr)
		if _, ok := tr.Event.(workerdelivery.RecordTyped); ok {
			t.Fatalf("active acked replay must not re-fire RecordTyped: %+v", tr)
		}
		if _, ok := tr.Event.(workerdelivery.RecordAck); ok {
			testassert.False(t, !before.Delivered || before.Srv != workerdelivery.SrvStateTyped || after.Srv != workerdelivery.SrvStateAcked, "unexpected RecordAck transition during active replay: %+v", tr)
			recordAckCount++
		}
	}
	testassert.Eq(t, recordAckCount, 1, "expected exactly 1 RecordAck(Typed->Acked) on active replay,")
	if got := rigActive.h.requests(rigActive.c)[0]; got.Status != api.RequestAccepted || got.Note != ackedNote {
		t.Fatalf("expected server request to remain accepted/acked, got %+v", got)
	}
	testassert.Eq(t, len(rigActive.h.openAttempts(rigActive.c)), 0, "expected replay table drained after active replay, open=%+v", rigActive.h.openAttempts(rigActive.c))
}
