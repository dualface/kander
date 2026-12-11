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

	// End-to-end production delivery + replay trace verification via real worker rig.
	var mu sync.Mutex
	var seenMachines []string
	restore := setWorkerKernelObserver(func(tr workerKernelTrace) {
		mu.Lock()
		if !slices.Contains(seenMachines, tr.Machine) {
			seenMachines = append(seenMachines, tr.Machine)
		}
		mu.Unlock()
	})
	defer restore()

	rig := newReplayRig(t, "kernel-trace", func(send gatewaySend, _ int) gatewayReply {
		return gatewayReply{}
	})
	rig.h.workAfter(16 * time.Second)
	rig.h.workAfter(time.Second)

	mu.Lock()
	defer mu.Unlock()
	for _, want := range []string{"workerguards", "workerdelivery", "workeranswerreplay"} {
		if !slices.Contains(seenMachines, want) {
			t.Fatalf("production worker rig did not invoke kernel %q; observed=%v", want, seenMachines)
		}
	}
}
