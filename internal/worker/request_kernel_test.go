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
)

func TestWorkerDeliveryKernelRefinementAndNegativeControls(t *testing.T) {
	// Negative control 1: TypePrompt before MarkDelivered is refused and leaves state unchanged.
	s0 := workerdelivery.Initial(workerDeliveryParams)
	sRes, ok := workerdelivery.Step(s0, workerdelivery.Reserve{}, workerDeliveryParams)
	if !ok {
		t.Fatal("Reserve from open must succeed")
	}
	if next, ok := workerdelivery.Step(sRes, workerdelivery.TypePrompt{Ok: true}, workerDeliveryParams); ok || next != sRes {
		t.Fatalf("TypePrompt before MarkDelivered must refuse unchanged: ok=%v next=%+v", ok, next)
	}
	if workerdelivery.CanType(sRes, workerDeliveryParams) {
		t.Fatal("CanType must be false before MarkDelivered")
	}

	// Crash before MarkDelivered safely resumes via ReservedUntyped -> Resume -> MarkDelivered -> TypePrompt.
	sBeforeCrash, ok := workerdelivery.Step(sRes, workerdelivery.WorkerRestart{}, workerDeliveryParams)
	if !ok || !workerdelivery.ReservedUntyped(sBeforeCrash, workerDeliveryParams) || !workerdelivery.Deliverable(sBeforeCrash, workerDeliveryParams) {
		t.Fatalf("crash before mark must stay reservedUntyped and deliverable: %+v", sBeforeCrash)
	}
	sResumed, ok := workerdelivery.Step(sBeforeCrash, workerdelivery.Resume{}, workerDeliveryParams)
	if !ok {
		t.Fatal("Resume from crash-before-mark must succeed")
	}
	sMarked, ok := workerdelivery.Step(sResumed, workerdelivery.MarkDelivered{}, workerDeliveryParams)
	if !ok || !workerdelivery.CanType(sMarked, workerDeliveryParams) {
		t.Fatalf("MarkDelivered must enable CanType: %+v", sMarked)
	}
	sPrompted, ok := workerdelivery.Step(sMarked, workerdelivery.TypePrompt{Ok: true}, workerDeliveryParams)
	if !ok || sPrompted.TypedCount != 1 {
		t.Fatalf("TypePrompt must increment TypedCount to 1: %+v", sPrompted)
	}

	// Negative control 2: Crash after MarkDelivered permanently suppresses Resume and TypePrompt.
	sAfterCrash, ok := workerdelivery.Step(sMarked, workerdelivery.WorkerRestart{}, workerDeliveryParams)
	if !ok {
		t.Fatal("WorkerRestart after MarkDelivered must succeed")
	}
	if workerdelivery.Deliverable(sAfterCrash, workerDeliveryParams) || workerdelivery.ReservedUntyped(sAfterCrash, workerDeliveryParams) {
		t.Fatalf("crash after mark must not be deliverable or reservedUntyped: %+v", sAfterCrash)
	}
	if next, ok := workerdelivery.Step(sAfterCrash, workerdelivery.Resume{}, workerDeliveryParams); ok || next != sAfterCrash {
		t.Fatalf("Resume after post-mark crash must refuse unchanged: ok=%v next=%+v", ok, next)
	}
	if next, ok := workerdelivery.Step(sAfterCrash, workerdelivery.TypePrompt{Ok: true}, workerDeliveryParams); ok || next != sAfterCrash {
		t.Fatalf("TypePrompt after post-mark crash must refuse unchanged: ok=%v next=%+v", ok, next)
	}

	// Negative control 3: Legacy reservation is never resumed or typed.
	cred := &remote.Credential{Generation: 2}
	legacyReq := api.CollabRequest{ID: "req-leg", Status: api.RequestAccepted, Note: "older worker note", TargetGeneration: 2}
	if got := evalCandidateFilter(legacyReq, cred); got != workerguards.CandidateVerdictSkip {
		t.Fatalf("legacy reservation got=%v want Skip", got)
	}
	if reservedUntyped(legacyReq, cred) {
		t.Fatal("legacy reservation must not match reservedUntyped")
	}
	sLeg := projectWorkerDelivery(legacyReq, false, workerdelivery.DelivStageIdle, 0)
	if sLeg.Srv != workerdelivery.SrvStateLegacyReserved {
		t.Fatalf("legacy projection srv=%v want LegacyReserved", sLeg.Srv)
	}
	if next, ok := workerdelivery.Step(sLeg, workerdelivery.Resume{}, workerDeliveryParams); ok || next != sLeg {
		t.Fatalf("Resume on legacy reservation must refuse unchanged: ok=%v", ok)
	}
	if next, ok := workerdelivery.Step(sLeg, workerdelivery.TypePrompt{Ok: true}, workerDeliveryParams); ok || next != sLeg {
		t.Fatalf("TypePrompt on legacy reservation must refuse unchanged: ok=%v", ok)
	}
}

func TestWorkerDeliveryGuardsProposalRouteAndBlock(t *testing.T) {
	// ProposalUsability: no dispatch stays Usable even if other flags are false.
	if got := evalProposalUsability(false, true, true, false); got != workerguards.ProposalVerdictUsable {
		t.Fatalf("non-dispatch proposal got=%v want Usable", got)
	}
	if got := evalProposalUsability(true, true, true, false); got != workerguards.ProposalVerdictDropAlreadyRejecting {
		t.Fatalf("already-rejecting proposal got=%v want DropAlreadyRejecting", got)
	}
	if got := evalProposalUsability(true, false, true, false); got != workerguards.ProposalVerdictRejectExpired {
		t.Fatalf("expired proposal got=%v want RejectExpired", got)
	}
	if got := evalProposalUsability(true, false, false, false); got != workerguards.ProposalVerdictRejectStale {
		t.Fatalf("stale proposal got=%v want RejectStale", got)
	}

	// RouteEligible distinguishes missing route vs local credential mismatch.
	if got := evalRouteEligible("", "codex s", "", ""); got != workerguards.RouteVerdictMissingRoute {
		t.Fatalf("missing window got=%v want MissingRoute", got)
	}
	if got := evalRouteEligible("tmux:%1", "codex s", "tmux:%2", "codex s"); got != workerguards.RouteVerdictRouteMismatch {
		t.Fatalf("mismatched window got=%v want RouteMismatch", got)
	}
	if got := evalRouteEligible("tmux:%1", "codex s", "tmux:%1", "codex s"); got != workerguards.RouteVerdictRouteOk {
		t.Fatalf("matching route got=%v want RouteOk", got)
	}

	// CanResolveGate refuses only when blocked with no wake condition.
	if evalCanResolveGate(true, false, false, false, false) {
		t.Fatal("blocked without wake condition must refuse resolution")
	}
	for name, ok := range map[string]bool{
		"unblocked":       evalCanResolveGate(false, false, false, false, false),
		"targetChanged":   evalCanResolveGate(true, true, false, false, false),
		"backoffElapsed":  evalCanResolveGate(true, false, true, false, false),
		"pathAdvanced":    evalCanResolveGate(true, false, false, true, false),
		"deadlineReached": evalCanResolveGate(true, false, false, false, true),
	} {
		if !ok {
			t.Fatalf("CanResolveGate(%s) must allow resolution", name)
		}
	}
}

func TestWorkerAnswerReplayKernelRefinementAndNegativeControls(t *testing.T) {
	// HTTP 5xx is ALWAYS transient even when carrying a deterministic error code.
	for _, code := range []string{api.CodeRevisionConflict, api.CodeNotFound, api.CodeIdempotencyMismatch, api.CodeTakenOver} {
		if _, class := evalAnswerRefusal(&api.Error{Status: http.StatusServiceUnavailable, Code: code}); class != workerguards.RefusalClassTransient {
			t.Fatalf("503 with code %s must classify Transient, got %v", code, class)
		}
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

	// AnswerSendClassify: fallback strictly requires non-rebuilt result + fallbackAllowed + RevisionConflict.
	if got := evalAnswerSend(false, workerguards.RefusalClassRevisionConflict, true, answerResult, false); got != workerguards.SendActionFallback {
		t.Fatalf("fresh result revision_conflict got=%v want Fallback", got)
	}
	if got := evalAnswerSend(false, workerguards.RefusalClassRevisionConflict, true, answerResult, true); got != workerguards.SendActionDropRefused {
		t.Fatalf("rebuilt result revision_conflict must never fallback: got=%v", got)
	}
	if got := evalAnswerSend(false, workerguards.RefusalClassRevisionConflict, false, answerResult, false); got != workerguards.SendActionDropRefused {
		t.Fatalf("second fallback round must drop: got=%v", got)
	}
	if got := evalAnswerSend(false, workerguards.RefusalClassRevisionConflict, true, answerTyped, false); got != workerguards.SendActionDropRefused {
		t.Fatalf("typed revision_conflict must drop: got=%v", got)
	}

	// Negative controls on WorkerAnswerReplay kernel state machine.
	s0 := workeranswerreplay.Initial(workerReplayParams)
	sReb, ok := workeranswerreplay.Step(s0, workeranswerreplay.Rebuild{}, workerReplayParams)
	if !ok || !sReb.Rebuilt {
		t.Fatalf("Rebuild from initial must produce Rebuilt=true: ok=%v state=%+v", ok, sReb)
	}
	if next, ok := workeranswerreplay.Step(sReb, workeranswerreplay.SendRevConflict{}, workerReplayParams); ok || next != sReb {
		t.Fatalf("rebuilt attempt must refuse SendRevConflict unchanged: ok=%v next=%+v", ok, next)
	}

	// Single fallback round: once holder finishes, FallbackResolve drops without mutating Srv.
	sSub, ok := workeranswerreplay.Step(s0, workeranswerreplay.Submit{Kind: workeranswerreplay.AnsKindResult}, workerReplayParams)
	if !ok {
		t.Fatal("Submit(result) must succeed")
	}
	sWait, ok := workeranswerreplay.Step(sSub, workeranswerreplay.SendRevConflict{}, workerReplayParams)
	if !ok || sWait.Attempt != workeranswerreplay.AttemptSlotFallbackWait {
		t.Fatalf("first SendRevConflict must enter FallbackWait: ok=%v state=%+v", ok, sWait)
	}
	sHolder, ok := workeranswerreplay.Step(sWait, workeranswerreplay.HolderDone{}, workerReplayParams)
	if !ok {
		t.Fatal("HolderDone must succeed")
	}
	sDropped, ok := workeranswerreplay.Step(sHolder, workeranswerreplay.FallbackResolve{}, workerReplayParams)
	if !ok || sDropped.Attempt != workeranswerreplay.AttemptSlotNone || sDropped.Srv != workeranswerreplay.SrvViewHolderFinal {
		t.Fatalf("FallbackResolve after HolderDone must drop preserving HolderFinal: ok=%v state=%+v", ok, sDropped)
	}

	// Closed rejection permanence: once a rejection settles or drops, Rejecting stays true and duplicate Submit is refused.
	sRej, ok := workeranswerreplay.Step(s0, workeranswerreplay.Submit{Kind: workeranswerreplay.AnsKindRejection}, workerReplayParams)
	if !ok {
		t.Fatal("Submit(rejection) must succeed")
	}
	sClosed, ok := workeranswerreplay.Step(sRej, workeranswerreplay.SettleDrop{}, workerReplayParams)
	if !ok || !workeranswerreplay.Rejecting(sClosed, workerReplayParams) {
		t.Fatalf("SettleDrop on rejection must latch Rejecting: ok=%v state=%+v", ok, sClosed)
	}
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
	if len(rebuilt) != 2 || rebuilt[0].kind != answerTyped || rebuilt[0].body.ExpectedRevision != 1 ||
		rebuilt[1].kind != answerResult || rebuilt[1].body.ExpectedRevision != 2 {
		t.Fatalf("unexpected rebuilt attempts for rev=3 acked: %+v", rebuilt)
	}
	for _, a := range rebuilt {
		if a.body.ExpectedRevision >= acked.Revision {
			t.Fatalf("rebuilt attempt expected revision %d must be strictly below current %d", a.body.ExpectedRevision, acked.Revision)
		}
	}

	// rev == 2 acked omits typed (no rev-2) and produces result only at rev-1.
	ackedRev2 := acked
	ackedRev2.Revision = 2
	rebuilt2 := rebuiltAttempts(c, ackedRev2, now)
	if len(rebuilt2) != 1 || rebuilt2[0].kind != answerResult || rebuilt2[0].body.ExpectedRevision != 1 {
		t.Fatalf("unexpected rebuilt attempts for rev=2 acked: %+v", rebuilt2)
	}

	// Holder-done request produces zero rebuilt attempts.
	holderDone := acked
	holderDone.Status = api.RequestDone
	if got := rebuiltAttempts(c, holderDone, now); len(got) != 0 {
		t.Fatalf("holder done request must rebuild nothing, got %+v", got)
	}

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
	if before.Status != api.RequestAccepted || before.Note != ackedNote || before.Revision < 3 {
		t.Fatalf("expected committed acked request at rev >= 3 before restart, got %+v", before)
	}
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
	if len(afterTyped) != beforeTyped+1 || len(afterAcked) != beforeAcked+1 {
		t.Fatalf("restarted worker must send BOTH rebuilt typed and result attempts: typed=%d->%d acked=%d->%d",
			beforeTyped, len(afterTyped), beforeAcked, len(afterAcked))
	}
	if afterTyped[beforeTyped].answer.ExpectedRevision != before.Revision-2 {
		t.Fatalf("rebuilt typed expected_revision=%d want %d", afterTyped[beforeTyped].answer.ExpectedRevision, before.Revision-2)
	}
	if afterAcked[beforeAcked].answer.ExpectedRevision != before.Revision-1 {
		t.Fatalf("rebuilt result expected_revision=%d want %d", afterAcked[beforeAcked].answer.ExpectedRevision, before.Revision-1)
	}
	after := rig.h.requests(rig.c)[0]
	if after.Status != before.Status || after.Note != before.Note || after.Revision != before.Revision {
		t.Fatalf("rebuilt sends mutated server request: before=%+v after=%+v", before, after)
	}
	if len(rig.h.openAttempts(rig.c)) != 0 {
		t.Fatalf("rebuilt attempts must drain cleanly after restart: open=%+v", rig.h.openAttempts(rig.c))
	}
	if len(rig.h.lines) != beforeLines {
		t.Fatalf("restarted worker must not re-type already delivered request: lines=%d want %d", len(rig.h.lines), beforeLines)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, want := range []string{"workerguards", "workerdelivery", "workeranswerreplay"} {
		if !slices.Contains(seenMachines, want) {
			t.Fatalf("production worker rig did not invoke kernel %q; observed=%v", want, seenMachines)
		}
	}
	if !sawRebuildEvent {
		t.Fatal("restarted worker did not invoke workeranswerreplay.Rebuild")
	}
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
	if got := rigReserved.h.requests(rigReserved.c)[0]; got.Note != ackedNote || got.Revision != 3 {
		t.Fatalf("expected ackedNote committed at rev=3 when typedNote failed pre-commit with 503, got %+v", got)
	}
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
	if sawC1Typed || !sawC1AckFromReserved {
		t.Fatalf("case 1 (pre-commit 503): want no RecordTyped and RecordAck(Reserved->Acked), got typed=%v ackReserved=%v",
			sawC1Typed, sawC1AckFromReserved)
	}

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
	if !sawC2Typed || !sawC2AckFromTyped {
		t.Fatalf("case 2 (2xx typedNote): want RecordTyped(Reserved->Typed) and RecordAck(Typed->Acked), got typed=%v ackTyped=%v",
			sawC2Typed, sawC2AckFromTyped)
	}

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
			if _, ok := tr.Event.(workerdelivery.RecordTyped); ok {
				t.Fatalf("RecordTyped must not fire when typedNote reply is lost: %+v", tr)
			}
			if _, ok := tr.Event.(workerdelivery.RecordAck); ok {
				t.Fatalf("RecordAck must not fire during delivery: %+v", tr)
			}
		}
	}
	if mid := rigLost.h.requests(rigLost.c)[0]; mid.Note != typedNote || mid.Revision != 3 {
		t.Fatalf("gatewayLostReply must have committed typedNote at rev=3 on server, got %+v", mid)
	}

	rigLost.h.workAfter(0)
	ackRoundTraces := resetTraces()
	sends := rigLost.g.sendsOf(rigLost.r.ID, ackedNote)
	if len(sends) != 2 || sends[0].status != http.StatusConflict || sends[1].status != http.StatusOK {
		t.Fatalf("expected 409 then 200 fallback on ackedNote after lost typedNote reply, got %+v", sends)
	}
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
				if before.Srv != workerdelivery.SrvStateReserved || after.Srv != workerdelivery.SrvStateTyped {
					t.Fatalf("unexpected RecordTyped transition in fallback: %+v", tr)
				}
				recordTypedIdx = i
			}
			if _, ok := tr.Event.(workerdelivery.RecordAck); ok {
				if before.Srv == workerdelivery.SrvStateReserved {
					t.Fatalf("speculative RecordAck from SrvStateReserved must not fire on lost typedNote reply: %+v", tr)
				}
				if !before.Delivered || before.Srv != workerdelivery.SrvStateTyped || after.Srv != workerdelivery.SrvStateAcked {
					t.Fatalf("unexpected RecordAck transition after fallback: %+v", tr)
				}
				recordAckIdx = i
			}
		}
	}
	if revConflictIdx == -1 || fallbackIdx <= revConflictIdx || recordTypedIdx <= fallbackIdx || recordAckIdx <= recordTypedIdx {
		t.Fatalf("expected kernel sequence SendRevConflict < FallbackResolve < RecordTyped(Reserved->Typed) < RecordAck(Typed->Acked), got indices rc=%d fb=%d rt=%d ra=%d",
			revConflictIdx, fallbackIdx, recordTypedIdx, recordAckIdx)
	}

	// Replaying the still-open typedNote attempt after backoff must settle via
	// stored server receipt without emitting a duplicate RecordTyped or mutating rev=4.
	rigLost.h.workAfter(answerBackoffFirst)
	replayTraces := resetTraces()
	for _, tr := range replayTraces {
		if tr.Machine == "workerdelivery" {
			if _, ok := tr.Event.(workerdelivery.RecordTyped); ok {
				t.Fatalf("replayed typedNote receipt after ack must not re-fire RecordTyped: %+v", tr)
			}
		}
	}
	if got := rigLost.h.requests(rigLost.c)[0]; got.Note != ackedNote || got.Revision != 4 {
		t.Fatalf("typedNote receipt replay mutated server state: %+v", got)
	}
	if len(rigLost.h.openAttempts(rigLost.c)) != 0 {
		t.Fatalf("expected replay table drained after typedNote receipt replay, open=%+v", rigLost.h.openAttempts(rigLost.c))
	}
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
	if err != nil {
		t.Fatal(err)
	}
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
				if before.Srv != workerdelivery.SrvStateTyped || after.Srv != workerdelivery.SrvStateFinished {
					t.Fatalf("unexpected HolderFinish transition during post-holder replay: %+v", tr)
				}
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
	if holderFinishCount != 1 {
		t.Fatalf("expected exactly 1 HolderFinish(Typed->Finished) on post-holder replay, got %d", holderFinishCount)
	}
	if settleDropHolderFinalCount != 2 {
		t.Fatalf("expected 2 SettleDrop(HolderFinal) events (typed + fallback), got %d", settleDropHolderFinalCount)
	}
	if got := rigHolder.h.requests(rigHolder.c)[0]; got.Status != decision.Status || got.Note != decision.Note || got.Revision != decision.Revision {
		t.Fatalf("holder terminal answer must stay unchanged: got=%+v want=%+v", got, decision)
	}
	if len(rigHolder.h.openAttempts(rigHolder.c)) != 0 {
		t.Fatalf("expected replay table drained after post-holder replay, open=%+v", rigHolder.h.openAttempts(rigHolder.c))
	}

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
		if _, ok := tr.Event.(workerdelivery.HolderFinish); ok {
			t.Fatalf("active acked replay must not step HolderFinish: %+v", tr)
		}
		if _, ok := tr.Event.(workerdelivery.RecordTyped); ok {
			t.Fatalf("active acked replay must not re-fire RecordTyped: %+v", tr)
		}
		if _, ok := tr.Event.(workerdelivery.RecordAck); ok {
			if !before.Delivered || before.Srv != workerdelivery.SrvStateTyped || after.Srv != workerdelivery.SrvStateAcked {
				t.Fatalf("unexpected RecordAck transition during active replay: %+v", tr)
			}
			recordAckCount++
		}
	}
	if recordAckCount != 1 {
		t.Fatalf("expected exactly 1 RecordAck(Typed->Acked) on active replay, got %d", recordAckCount)
	}
	if got := rigActive.h.requests(rigActive.c)[0]; got.Status != api.RequestAccepted || got.Note != ackedNote {
		t.Fatalf("expected server request to remain accepted/acked, got %+v", got)
	}
	if len(rigActive.h.openAttempts(rigActive.c)) != 0 {
		t.Fatalf("expected replay table drained after active replay, open=%+v", rigActive.h.openAttempts(rigActive.c))
	}
}
