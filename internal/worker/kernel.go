package worker

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/workeranswerreplay"
	"github.com/dualface/kander/v2/internal/statemachine/workerdelivery"
	"github.com/dualface/kander/v2/internal/statemachine/workerguards"
)

var (
	workerDeliveryParams = workerdelivery.Params{MaxTyped: 2}
	workerReplayParams   = workeranswerreplay.Params{}
	workerGuardParams    = workerguards.Params{}
)

// workerKernelTrace records one worker kernel evaluation for refinement tests.
type workerKernelTrace struct {
	Machine  string
	Event    any
	Accepted bool
	Before   any
	Expected any
}

var (
	workerKernelObserverMu sync.RWMutex
	workerKernelObserver   func(workerKernelTrace)
)

func setWorkerKernelObserver(fn func(workerKernelTrace)) func() {
	workerKernelObserverMu.Lock()
	prev := workerKernelObserver
	workerKernelObserver = fn
	workerKernelObserverMu.Unlock()
	return func() {
		workerKernelObserverMu.Lock()
		workerKernelObserver = prev
		workerKernelObserverMu.Unlock()
	}
}

func emitWorkerKernelTrace(machine string, before, event any, expected any, accepted bool) {
	workerKernelObserverMu.RLock()
	fn := workerKernelObserver
	workerKernelObserverMu.RUnlock()
	if fn != nil {
		fn(workerKernelTrace{Machine: machine, Before: before, Event: event, Expected: expected, Accepted: accepted})
	}
}

func stepWorkerGuards(ev workerguards.Event) (workerguards.State, bool) {
	before := workerguards.Initial(workerGuardParams)
	next, ok := workerguards.Step(before, ev, workerGuardParams)
	emitWorkerKernelTrace("workerguards", before, ev, next, ok)
	return next, ok
}

func stepWorkerDelivery(s workerdelivery.State, ev workerdelivery.Event) (workerdelivery.State, bool) {
	next, ok := workerdelivery.Step(s, ev, workerDeliveryParams)
	emitWorkerKernelTrace("workerdelivery", s, ev, next, ok)
	return next, ok
}

func stepWorkerAnswerReplay(s workeranswerreplay.State, ev workeranswerreplay.Event) (workeranswerreplay.State, bool) {
	next, ok := workeranswerreplay.Step(s, ev, workerReplayParams)
	emitWorkerKernelTrace("workeranswerreplay", s, ev, next, ok)
	return next, ok
}

// Host start-order guards (internal/worker/host.go).

func hostOrderStateOf(state string) workerguards.HostOrderState {
	switch state {
	case api.StartOrderPending:
		return workerguards.HostOrderStatePending
	case api.StartOrderAccepted:
		return workerguards.HostOrderStateAccepted
	default:
		return workerguards.HostOrderStateOther
	}
}

func evalHostTakeOrder(order api.StartOrder, clientID string) workerguards.HostTakeAction {
	st, _ := stepWorkerGuards(workerguards.HostTakeOrder{
		SameTarget: order.TargetClientID == clientID,
		State:      hostOrderStateOf(order.State),
	})
	return st.TakeAction
}

func evalHostQueueOrder(stateAccepted, known, hasOutcome, outcomeQueued, outcomeDue bool) workerguards.HostQueueAction {
	st, _ := stepWorkerGuards(workerguards.HostQueueOrder{
		StateAccepted: stateAccepted,
		Known:         known,
		HasOutcome:    hasOutcome,
		OutcomeQueued: outcomeQueued,
		OutcomeDue:    outcomeDue,
	})
	return st.QueueAction
}

func evalHostRunPrecheck(readOk, stateAccepted bool) workerguards.HostRunAction {
	st, _ := stepWorkerGuards(workerguards.HostRunPrecheck{
		ReadOk:        readOk,
		StateAccepted: stateAccepted,
	})
	return st.RunAction
}

func evalHostSettleInspect(readErr error, current api.StartOrder) workerguards.HostSettleRead {
	st, _ := stepWorkerGuards(workerguards.HostSettleInspect{
		ReadOk:        readErr == nil,
		ReadNotFound:  api.IsCode(readErr, api.CodeNotFound),
		StateAccepted: readErr == nil && current.State == api.StartOrderAccepted,
		Bound:         readErr == nil && current.Generation != 0,
	})
	return st.SettleRead
}

func evalHostSettleFailResult(failErr error) workerguards.HostSettlePost {
	st, _ := stepWorkerGuards(workerguards.HostSettleFailResult{
		FailOk:       failErr == nil,
		FailNotFound: api.IsCode(failErr, api.CodeNotFound),
	})
	return st.SettlePost
}

// Request delivery, proposal usability, routing, and block guards.

func reqStatusOf(status string) workerguards.ReqStatus {
	switch status {
	case api.RequestOpen:
		return workerguards.ReqStatusOpen
	case api.RequestAccepted:
		return workerguards.ReqStatusAccepted
	default:
		return workerguards.ReqStatusOther
	}
}

func evalCandidateFilter(r api.CollabRequest, c *remote.Credential) workerguards.CandidateVerdict {
	st, _ := stepWorkerGuards(workerguards.CandidateFilter{
		Status:               reqStatusOf(r.Status),
		ReservationNoteMatch: r.Note == reservationNote,
		SameGen:              r.TargetGeneration == c.Generation,
		AlreadyDelivered:     slices.Contains(c.Delivered, r.ID),
	})
	return st.Candidate
}

func evalProposalUsability(hasDispatch, alreadyRejecting, expired, revMatches bool) workerguards.ProposalVerdict {
	st, _ := stepWorkerGuards(workerguards.ProposalUsability{
		HasDispatch:      hasDispatch,
		AlreadyRejecting: alreadyRejecting,
		Expired:          expired,
		RevMatches:       revMatches,
	})
	return st.Proposal
}

func evalRouteEligible(window, session, credWindow, credSession string) workerguards.RouteVerdict {
	st, _ := stepWorkerGuards(workerguards.RouteEligible{
		HasWindow:     window != "",
		HasSession:    session != "",
		CredWindowOk:  credWindow == "" || credWindow == window,
		CredSessionOk: credSession == "" || credSession == session,
	})
	return st.Route
}

func evalCanResolveGate(blocked, targetChanged, backoffElapsed, pathAdvanced, deadlineReached bool) bool {
	_, ok := stepWorkerGuards(workerguards.CanResolveGate{
		Blocked:         blocked,
		TargetChanged:   targetChanged,
		BackoffElapsed:  backoffElapsed,
		PathAdvanced:    pathAdvanced,
		DeadlineReached: deadlineReached,
	})
	return ok
}

func projectWorkerDelivery(r api.CollabRequest, delivered bool, stage workerdelivery.DelivStage, typedCount uint64) workerdelivery.State {
	var srv workerdelivery.SrvState
	switch r.Status {
	case api.RequestOpen:
		srv = workerdelivery.SrvStateOpen
	case api.RequestAccepted:
		switch r.Note {
		case reservationNote:
			srv = workerdelivery.SrvStateReserved
		case typedNote:
			srv = workerdelivery.SrvStateTyped
		case ackedNote, unconfirmedNote:
			srv = workerdelivery.SrvStateAcked
		default:
			srv = workerdelivery.SrvStateLegacyReserved
		}
	case api.RequestRejected:
		srv = workerdelivery.SrvStateRejected
	default:
		srv = workerdelivery.SrvStateFinished
	}
	return workerdelivery.State{
		Srv:        srv,
		Delivered:  delivered,
		Stage:      stage,
		TypedCount: typedCount,
	}
}

// Managed answer replay guards and projection.

func ansRefusalCodeOf(code string) workerguards.AnsRefusalCode {
	switch code {
	case api.CodeRevisionConflict:
		return workerguards.AnsRefusalCodeRevisionConflict
	case api.CodeLeaseInvalid:
		return workerguards.AnsRefusalCodeLeaseInvalid
	case api.CodeTakenOver:
		return workerguards.AnsRefusalCodeTakenOver
	case api.CodeClaimRequired:
		return workerguards.AnsRefusalCodeClaimRequired
	case api.CodeHeldByOther:
		return workerguards.AnsRefusalCodeHeldByOther
	case api.CodeNotFound:
		return workerguards.AnsRefusalCodeNotFound
	case api.CodeIdempotencyMismatch:
		return workerguards.AnsRefusalCodeIdempotencyMismatch
	case api.CodeInvalidRequest:
		return workerguards.AnsRefusalCodeInvalidRequest
	case api.CodeEvidenceIncomplete:
		return workerguards.AnsRefusalCodeEvidenceIncomplete
	default:
		return workerguards.AnsRefusalCodeOther
	}
}

func guardAnsKindOf(kind answerKind) workerguards.AnsKind {
	switch kind {
	case answerTyped:
		return workerguards.AnsKindTyped
	case answerResult:
		return workerguards.AnsKindResult
	default:
		return workerguards.AnsKindRejection
	}
}

func replayAnsKindOf(kind answerKind) workeranswerreplay.AnsKind {
	switch kind {
	case answerTyped:
		return workeranswerreplay.AnsKindTyped
	case answerResult:
		return workeranswerreplay.AnsKindResult
	default:
		return workeranswerreplay.AnsKindRejection
	}
}

func evalAnswerRefusal(err error) (string, workerguards.RefusalClass) {
	var failure *api.Error
	isAPI := errors.As(err, &failure)
	var status5xx bool
	codeStr := ""
	codeEnum := workerguards.AnsRefusalCodeOther
	if isAPI {
		status5xx = failure.Status >= 500
		codeStr = failure.Code
		codeEnum = ansRefusalCodeOf(failure.Code)
	}
	st, _ := stepWorkerGuards(workerguards.AnswerRefusalClassify{
		IsApiErr:  isAPI,
		Status5xx: status5xx,
		Code:      codeEnum,
	})
	if st.Refusal == workerguards.RefusalClassTransient {
		return "", st.Refusal
	}
	return codeStr, st.Refusal
}

func evalAnswerSend(errNil bool, refusal workerguards.RefusalClass, fallbackAllowed bool, kind answerKind, rebuilt bool) workerguards.SendAction {
	st, _ := stepWorkerGuards(workerguards.AnswerSendClassify{
		ErrNil:          errNil,
		Refusal:         refusal,
		FallbackAllowed: fallbackAllowed,
		Kind:            guardAnsKindOf(kind),
		Rebuilt:         rebuilt,
	})
	return st.Send
}

func evalFallbackEligible(found, sameGen, statusAccepted, noteIsTypedOrReserved bool) bool {
	_, ok := stepWorkerGuards(workerguards.FallbackEligible{
		Found:                 found,
		SameGen:               sameGen,
		StatusAccepted:        statusAccepted,
		NoteIsTypedOrReserved: noteIsTypedOrReserved,
	})
	return ok
}

func evalRebuildClassify(c remote.Credential, r api.CollabRequest, now time.Time) workerguards.RebuildAction {
	rev := workerguards.RebuildRevLt2
	if r.Revision == 2 {
		rev = workerguards.RebuildRevEq2
	} else if r.Revision >= 3 {
		rev = workerguards.RebuildRevGe3
	}
	status := workerguards.RebuildStatusOther
	switch r.Status {
	case api.RequestAccepted:
		status = workerguards.RebuildStatusAccepted
	case api.RequestRejected:
		status = workerguards.RebuildStatusRejected
	}
	note := workerguards.RebuildNoteOther
	switch {
	case r.Note == typedNote:
		note = workerguards.RebuildNoteTyped
	case r.Note == ackedNote || r.Note == unconfirmedNote:
		note = workerguards.RebuildNoteAckOrUnconfirmed
	case r.Note == staleNote:
		note = workerguards.RebuildNoteStale
	case strings.HasPrefix(r.Note, expiredNote):
		note = workerguards.RebuildNoteExpiredPrefix
	}
	st, _ := stepWorkerGuards(workerguards.RebuildClassify{
		SameGen:         r.TargetGeneration == c.Generation,
		WithinRetention: now.Sub(r.UpdatedAt) <= answerRetention,
		Rev:             rev,
		Status:          status,
		Note:            note,
	})
	return st.Rebuild
}

func projectReplaySlot(table *replayTable, request string, kind answerKind, fallbackWait, fbUsed bool, srv workeranswerreplay.SrvView) workeranswerreplay.State {
	open := table.pending(request, kind)
	slot := workeranswerreplay.AttemptSlotNone
	rebuilt := false
	if open != nil {
		if fallbackWait {
			slot = workeranswerreplay.AttemptSlotFallbackWait
		} else {
			slot = workeranswerreplay.AttemptSlotOpen
		}
		rebuilt = open.rebuilt
	}
	_, closedRej := table.closedRejections[request]
	return workeranswerreplay.State{
		Attempt:      slot,
		OpenKind:     replayAnsKindOf(kind),
		Rebuilt:      rebuilt,
		FbUsed:       fbUsed,
		ClosedRej:    closedRej,
		TableRebuilt: table.rebuilt,
		Srv:          srv,
	}
}

// Renewal and lost-agent stop guards.

func evalRenewInitial(err error, resourceKind string) workerguards.RenewFirstAction {
	errKind := workerguards.RenewErrKindOther
	switch {
	case err == nil:
		errKind = workerguards.RenewErrKindNone
	case api.IsCode(err, api.CodeTakenOver):
		errKind = workerguards.RenewErrKindTakenOver
	case api.IsCode(err, api.CodeLeaseInvalid) || api.IsCode(err, api.CodeHeldByOther) || api.IsCode(err, api.CodeNotFound):
		errKind = workerguards.RenewErrKindLeaseRefusal
	case api.IsCode(err, api.CodeRevisionConflict):
		errKind = workerguards.RenewErrKindRevisionConflict
	}
	st, _ := stepWorkerGuards(workerguards.RenewInitial{
		ErrKind:       errKind,
		IsIntegration: resourceKind == "integration",
	})
	return st.RenewFirst
}

func evalRenewViewCheck(lookupErr error, claim *api.ClaimView, credGen uint64, renewErr error) workerguards.RenewViewAction {
	st, _ := stepWorkerGuards(workerguards.RenewViewCheck{
		LookupErrNonNotFound: lookupErr != nil && !api.IsCode(lookupErr, api.CodeNotFound),
		HasClaim:             claim != nil,
		SameGen:              claim != nil && claim.Generation == credGen,
		ClaimReleased:        claim != nil && claim.Status == api.ClaimReleased,
		ClaimStands:          claim != nil && api.ClaimStands(claim.Status),
		IsRevConflict:        api.IsCode(renewErr, api.CodeRevisionConflict),
	})
	return st.RenewView
}

func evalStopLostGate(c remote.Credential, target string, hasStopAgent, hasStopAgentReady bool) workerguards.StopGateAction {
	st, _ := stepWorkerGuards(workerguards.StopLostGate{
		HasPid:              c.AgentPID != 0,
		HasWindowAndSession: c.Window != "" && c.Session != "",
		AlreadyAttempted:    slices.Contains(c.StopAttempts, target),
		HasStopAgent:        hasStopAgent,
		HasStopAgentReady:   hasStopAgentReady,
	})
	return st.StopGate
}

func evalStopReadyPre(hasNotRun, sameInstance, pathAdvanced bool) workerguards.StopPreAction {
	st, _ := stepWorkerGuards(workerguards.StopReadyPre{
		HasNotRun:    hasNotRun,
		SameInstance: sameInstance,
		PathAdvanced: pathAdvanced,
	})
	return st.StopPre
}

func evalStopReadyPost(isRetry, readyErrNotFound bool) workerguards.StopPostAction {
	st, _ := stepWorkerGuards(workerguards.StopReadyPost{
		IsRetry:          isRetry,
		ReadyErrNotFound: readyErrNotFound,
	})
	return st.StopPost
}
