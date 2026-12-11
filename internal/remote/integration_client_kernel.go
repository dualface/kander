package remote

import (
	"github.com/dualface/kander/v2/internal/statemachine/integrationaction"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclient"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclientguards"
)

// Client-side integration orchestration, per-action call lifecycle, and pure
// decision guards are driven by the generated kernels in
// internal/statemachine/{integrationclient,integrationaction,integrationclientguards}
// (formal/KanderFormal/Machines/{IntegrationClient,IntegrationAction,IntegrationClientGuards}.lean).
// This file projects the persisted integration journal, observed server phase,
// and single-invocation counters into the kernel states and exposes lazy guard
// helpers without changing persisted JSON schemas or wire error codes. See
// docs/formal-verification-integration-client.md.

const (
	integrationMaxAttempts    = 32
	integrationMaxPasses      = 3
	integrationMaxActionCalls = 1024
)

var (
	integrationClientParams = integrationclient.Params{
		MaxAttempts: integrationMaxAttempts,
		MaxPasses:   integrationMaxPasses,
	}
	integrationActionParams = integrationaction.Params{
		MaxObs:   confirmObservations,
		MaxCalls: integrationMaxActionCalls,
	}
)

// integrationClientTracker holds single-invocation transient state that the
// persisted journal does not store across process restarts.
type integrationClientTracker struct {
	passes         uint64
	refreshed      bool
	lastMoved      bool
	cleaned        bool
	carriedCleared bool
	serverPushing  bool
	// actionKeys tracks distinct persisted action call idempotency keys seen
	// per (attempt ExecutionID, action name) during this invocation so the
	// IntegrationAction CallId projection verifies key preservation on
	// SendUncertain and fresh key allocation on re-staging after failure.
	actionKeys map[string][]string
}

func (tr *integrationClientTracker) actionCallID(attempt *integrationAttempt, action string, call *integrationActionCall) uint64 {
	if call == nil || call.Key == "" {
		return 0
	}
	if tr == nil {
		return 1
	}
	if tr.actionKeys == nil {
		tr.actionKeys = map[string][]string{}
	}
	execID := ""
	if attempt != nil {
		execID = attempt.Request.ExecutionID
	}
	slot := execID + "\x00" + action
	keys := tr.actionKeys[slot]
	for i, existing := range keys {
		if existing == call.Key {
			return uint64(i + 1)
		}
	}
	keys = append(keys, call.Key)
	tr.actionKeys[slot] = keys
	return uint64(len(keys))
}

func hasNonFailedAction(attempt *integrationAttempt, name string) bool {
	if attempt == nil {
		return false
	}
	call := attempt.Actions[name]
	return call != nil && !call.Failed
}

func hasSucceededAction(attempt *integrationAttempt, name string) bool {
	if attempt == nil {
		return false
	}
	call := attempt.Actions[name]
	return call != nil && !call.Failed && call.Result != nil
}

// projectIntegrationClientState projects the persisted journal, observed server
// phase, and single-invocation tracker into the IntegrationClient kernel state.
func projectIntegrationClientState(state *integrationOperation, tr *integrationClientTracker) integrationclient.State {
	out := integrationclient.Initial(integrationClientParams)
	if state == nil {
		return out
	}
	if tr != nil {
		out.Passes = tr.passes
		out.Refreshed = tr.refreshed
		out.LastMoved = tr.lastMoved
		if tr.cleaned {
			out.Op = integrationclient.OpPhaseCleaned
		}
	}
	if out.Op != integrationclient.OpPhaseCleaned && state.Result != nil {
		out.Op = integrationclient.OpPhaseFinished
	}
	out.Attempts = uint64(len(state.Attempts))
	if len(state.Attempts) == 0 {
		return out
	}
	last := state.Attempts[len(state.Attempts)-1]
	out.Contained = last.Request.AlreadyContained
	out.AutoMerge = last.Request.ViaAutoMerge
	switch {
	case last.Retired:
		out.Attempt = integrationclient.AttemptPhaseRetired
	case last.Failed:
		out.Attempt = integrationclient.AttemptPhaseFailed
	case !last.Claimed:
		out.Attempt = integrationclient.AttemptPhasePrepared
	case !last.Request.AlreadyContained && ((tr != nil && tr.serverPushing) || hasSucceededAction(last, "pushing")):
		out.Attempt = integrationclient.AttemptPhasePushing
	default:
		out.Attempt = integrationclient.AttemptPhaseClaimed
	}
	if out.Op == integrationclient.OpPhasePending &&
		(out.Attempt == integrationclient.AttemptPhaseClaimed || out.Attempt == integrationclient.AttemptPhasePushing) &&
		hasNonFailedAction(last, "release") {
		out.Releasing = true
	}
	switch {
	case out.Op == integrationclient.OpPhaseCleaned:
		out.MergeRef = integrationclient.MergeRefStateAbsent
	case tr != nil && tr.carriedCleared:
		out.MergeRef = integrationclient.MergeRefStateAbsent
	case !last.Retired && !last.Failed:
		if last.Request.ViaAutoMerge {
			out.MergeRef = integrationclient.MergeRefStatePinned
		}
	default:
		if carriedAutoMerge(state) != nil {
			out.MergeRef = integrationclient.MergeRefStateCarried
		}
	}
	return out
}

func (s *Session) stepIntegrationClient(state *integrationOperation, tr *integrationClientTracker, ev integrationclient.Event, apply func()) (integrationclient.State, bool) {
	before := projectIntegrationClientState(state, tr)
	next, ok := integrationclient.Step(before, ev, integrationClientParams)
	if !ok {
		if s != nil && s.integrationClientObserver != nil {
			s.integrationClientObserver(before, ev, next, before, false)
		}
		return before, false
	}
	if apply != nil {
		apply()
	}
	actual := projectIntegrationClientState(state, tr)
	if s != nil && s.integrationClientObserver != nil {
		s.integrationClientObserver(before, ev, next, actual, true)
	}
	return next, true
}

func integrationActionKind(action string) (integrationaction.ActionKind, bool) {
	switch action {
	case "pushing":
		return integrationaction.ActionKindPushing, true
	case "confirm":
		return integrationaction.ActionKindConfirm, true
	case "release":
		return integrationaction.ActionKindRelease, true
	default:
		return 0, false
	}
}

func projectIntegrationActionState(tr *integrationClientTracker, attempt *integrationAttempt, action string, kind integrationaction.ActionKind, obsCount uint64) integrationaction.State {
	var call *integrationActionCall
	if attempt != nil {
		call = attempt.Actions[action]
	}
	out := integrationaction.State{
		Status:   integrationaction.CallStatusIdle,
		Kind:     kind,
		ObsCount: obsCount,
		CallId:   tr.actionCallID(attempt, action, call),
	}
	if call == nil {
		return out
	}
	switch {
	case call.Failed:
		out.Status = integrationaction.CallStatusFailed
	case call.Result != nil:
		out.Status = integrationaction.CallStatusSucceeded
		out.ObsCount = 0
	default:
		out.Status = integrationaction.CallStatusPending
		out.ObsCount = 0
	}
	return out
}

func (s *Session) stepActionAndClient(state *integrationOperation, tr *integrationClientTracker, attempt *integrationAttempt, action string, kind integrationaction.ActionKind, obsCount *uint64, actEv integrationaction.Event, cliEv integrationclient.Event, apply func(nextAct integrationaction.State)) (integrationaction.State, bool) {
	beforeAct := projectIntegrationActionState(tr, attempt, action, kind, *obsCount)
	nextAct, okAct := integrationaction.Step(beforeAct, actEv, integrationActionParams)
	if !okAct {
		if s != nil && s.integrationActionObserver != nil {
			s.integrationActionObserver(action, beforeAct, actEv, nextAct, beforeAct, false)
		}
		return beforeAct, false
	}
	var beforeCli, nextCli integrationclient.State
	if cliEv != nil {
		beforeCli = projectIntegrationClientState(state, tr)
		var okCli bool
		nextCli, okCli = integrationclient.Step(beforeCli, cliEv, integrationClientParams)
		if !okCli {
			if s != nil && s.integrationClientObserver != nil {
				s.integrationClientObserver(beforeCli, cliEv, nextCli, beforeCli, false)
			}
			return beforeAct, false
		}
	}
	if apply != nil {
		apply(nextAct)
	}
	actualAct := projectIntegrationActionState(tr, attempt, action, kind, *obsCount)
	if s != nil && s.integrationActionObserver != nil {
		s.integrationActionObserver(action, beforeAct, actEv, nextAct, actualAct, true)
	}
	if cliEv != nil {
		actualCli := projectIntegrationClientState(state, tr)
		if s != nil && s.integrationClientObserver != nil {
			s.integrationClientObserver(beforeCli, cliEv, nextCli, actualCli, true)
		}
	}
	return nextAct, true
}

func evalIntegrationGuard(ev integrationclientguards.Event) (integrationclientguards.State, bool) {
	return integrationclientguards.Step(integrationclientguards.Initial(integrationclientguards.Params{}), ev, integrationclientguards.Params{})
}

func (s *Session) evalGuard(ev integrationclientguards.Event) (integrationclientguards.State, bool) {
	next, ok := evalIntegrationGuard(ev)
	if s != nil && s.integrationGuardObserver != nil {
		s.integrationGuardObserver(ev, next, ok)
	}
	return next, ok
}

func retireReasonFromString(reason string) integrationclientguards.RetireReason {
	switch reason {
	case retireTargetMoved:
		return integrationclientguards.RetireReasonTargetMoved
	case retireClaimEnded:
		return integrationclientguards.RetireReasonClaimEnded
	case retireIdentity:
		return integrationclientguards.RetireReasonIdentityChanged
	case retireScope:
		return integrationclientguards.RetireReasonScopeInvalid
	case retireAutoMergeLost:
		return integrationclientguards.RetireReasonAutoMergeLost
	default:
		return integrationclientguards.RetireReasonNone
	}
}

func retireReasonString(reason integrationclientguards.RetireReason) string {
	switch reason {
	case integrationclientguards.RetireReasonTargetMoved:
		return retireTargetMoved
	case integrationclientguards.RetireReasonClaimEnded:
		return retireClaimEnded
	case integrationclientguards.RetireReasonIdentityChanged:
		return retireIdentity
	case integrationclientguards.RetireReasonScopeInvalid:
		return retireScope
	case integrationclientguards.RetireReasonAutoMergeLost:
		return retireAutoMergeLost
	default:
		return ""
	}
}

func exitKindFromCode(code int) integrationclientguards.ExitKind {
	switch code {
	case 0:
		return integrationclientguards.ExitKindZero
	case 1:
		return integrationclientguards.ExitKindOne
	case 129:
		return integrationclientguards.ExitKindUsage
	default:
		return integrationclientguards.ExitKindOther
	}
}

func evalCarryAutoMerge(hasAttempts, retired, failed bool, reason integrationclientguards.RetireReason, viaAutoMerge bool) bool {
	_, ok := evalIntegrationGuard(integrationclientguards.CarryAutoMerge{
		HasAttempts:  hasAttempts,
		Retired:      retired,
		Failed:       failed,
		Reason:       reason,
		ViaAutoMerge: viaAutoMerge,
	})
	return ok
}

func (s *Session) evalKeepMergeOnRetire(reason integrationclientguards.RetireReason) bool {
	_, ok := s.evalGuard(integrationclientguards.KeepMergeOnRetire{Reason: reason})
	return ok
}

func (s *Session) evalReplayRangeOk(noMerges, revNonempty, revWithinMax, chainWithinMax bool) bool {
	_, ok := s.evalGuard(integrationclientguards.ReplayRangeOk{
		NoMerges:       noMerges,
		RevNonempty:    revNonempty,
		RevWithinMax:   revWithinMax,
		ChainWithinMax: chainWithinMax,
	})
	return ok
}

func (s *Session) evalVerifyReplayOk(reviewOk, replayListOk, revWithinMax, patchesEqual bool) bool {
	_, ok := s.evalGuard(integrationclientguards.VerifyReplayOk{
		ReviewOk:     reviewOk,
		ReplayListOk: replayListOk,
		RevWithinMax: revWithinMax,
		PatchesEqual: patchesEqual,
	})
	return ok
}
