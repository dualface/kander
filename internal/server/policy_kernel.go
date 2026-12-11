package server

import (
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/projectpolicy"
)

// Project policy CAS writes, uint64 revision ceiling protection, write-ahead
// audit crash recovery, broken-latch gating, pending-receipt applied checks,
// and server-side policy enforcement (claim branch snapshots and review batch
// role decisions) are decided by the generated kernel in
// internal/statemachine/projectpolicy
// (formal/KanderFormal/Machines/ProjectPolicy.lean). This file projects
// persisted uint64 revisions into the bounded kernel parameter while preserving
// exact ordering, ceiling refusal, HTTP status codes, and api.Code* priorities.
// See docs/formal-verification.md.

const maxDirectKernelRev uint64 = 1<<31 - 1

// projectUint64Rev maps (current, other) onto a bounded kernel parameter
// maxRev while preserving exact zero, equality, strict order, and headroom
// (projCurrent + 1 <= maxRev) across the full uint64 range. Callers pass an
// explicit Room: current != math.MaxUint64 flag to enforce the true uint64
// ceiling inside the kernel without overflow.
func projectUint64Rev(current, other uint64) (projCurrent, projOther uint64, maxRev uint32) {
	if current <= maxDirectKernelRev {
		maxRev = uint32(current + 1)
		projCurrent = current
		if other > current {
			projOther = current + 1
		} else {
			projOther = other
		}
		return projCurrent, projOther, maxRev
	}
	maxRev = 3
	projCurrent = 2
	switch {
	case other == 0:
		projOther = 0
	case other < current:
		projOther = 1
	case other == current:
		projOther = 2
	default:
		projOther = 3
	}
	return projCurrent, projOther, maxRev
}

func projectPolicyState(current api.ProjectPolicy, broken bool, otherRev uint64) (projectpolicy.State, uint64, projectpolicy.Params) {
	projCur, projOther, maxRev := projectUint64Rev(current.Revision, otherRev)
	st := projectpolicy.State{
		Rev:        projCur,
		HasEpoch:   current.Epoch != "",
		Broken:     broken,
		WritePhase: projectpolicy.WritePhaseIdle,
		Attempt:    projectpolicy.AttemptStatusNone,
	}
	return st, projOther, projectpolicy.Params{MaxRev: maxRev}
}

func (p *project) stepPolicy(st projectpolicy.State, ev projectpolicy.Event, params projectpolicy.Params) (projectpolicy.State, bool) {
	next, ok := projectpolicy.Step(st, ev, params)
	if p != nil && p.server != nil && p.server.policyObserver != nil {
		p.server.policyObserver(st, ev, next, ok)
	}
	return next, ok
}

func (p *project) policyIsBroken() bool {
	st, _, params := projectPolicyState(p.policyView(), p.policyBroken, 0)
	return projectpolicy.IsBroken(st, params)
}

func (p *project) decideOpenPolicy(found bool, current api.ProjectPolicy) error {
	st, _, params := projectPolicyState(current, false, 0)
	_, ok := p.stepPolicy(st, projectpolicy.RecoverOpen{
		DiskFound:       found,
		DiskRevPositive: current.Revision > 0,
		DiskHasEpoch:    current.Epoch != "",
		DiskHasValues:   len(current.Values) > 0,
	}, params)
	if !ok {
		return errors.New("control record " + policyFile + " of project " + p.info.Name + " is damaged")
	}
	return nil
}

// decidePolicyAuditVoid asks RecoverOpen whether an unvoided audit write record
// is unapplied relative to current and therefore must be cancelled by a void
// line at startup recovery.
func (p *project) decidePolicyAuditVoid(current api.ProjectPolicy, r policyAuditWrite) bool {
	st, projAttemptRev, params := projectPolicyState(current, false, r.Revision)
	st.Attempt = projectpolicy.AttemptStatusUnapplied
	st.AttemptRev = projAttemptRev
	st.AttemptSameEpoch = current.Revision > 0 && r.Epoch == current.Epoch
	next, ok := p.stepPolicy(st, projectpolicy.RecoverOpen{
		DiskFound:       current.Revision > 0,
		DiskRevPositive: current.Revision > 0,
		DiskHasEpoch:    current.Epoch != "",
		DiskHasValues:   len(current.Values) > 0,
	}, params)
	return ok && next.Attempt == projectpolicy.AttemptStatusVoided
}

func (p *project) decidePolicyApplied(current api.ProjectPolicy, r policyAuditWrite, voided, keyMatch bool) bool {
	st, projAttemptRev, params := projectPolicyState(current, p.policyBroken, r.Revision)
	st.AttemptRev = projAttemptRev
	st.AttemptSameEpoch = current.Revision > 0 && r.Epoch == current.Epoch
	switch {
	case voided:
		st.Attempt = projectpolicy.AttemptStatusVoided
	case r.appliedTo(current):
		st.Attempt = projectpolicy.AttemptStatusApplied
	default:
		st.Attempt = projectpolicy.AttemptStatusUnapplied
	}
	_, ok := p.stepPolicy(st, projectpolicy.CheckApplied{KeyMatch: keyMatch}, params)
	return ok
}

func (p *project) decideAdmitPut(broken, clientValid, valuesValid, receiptExists, submitterValid bool) bool {
	st, _, params := projectPolicyState(p.policyView(), broken, 0)
	_, ok := p.stepPolicy(st, projectpolicy.AdmitPut{
		ClientValid:    clientValid,
		ValuesValid:    valuesValid,
		ReceiptExists:  receiptExists,
		SubmitterValid: submitterValid,
	}, params)
	return ok
}

func (p *project) decidePolicyWriteBegin(current api.ProjectPolicy, expected uint64) (projectpolicy.State, projectpolicy.Params, error) {
	st, projExp, params := projectPolicyState(current, p.policyBroken, expected)
	next, ok := p.stepPolicy(st, projectpolicy.WriteBegin{
		Expected:       projExp,
		Room:           current.Revision != math.MaxUint64,
		ClientValid:    true,
		ValuesValid:    true,
		SubmitterValid: true,
	}, params)
	if !ok {
		switch {
		case p.policyBroken:
			return st, params, apiError(api.CodeNotReady, "project "+p.info.Name+" has a project policy write that could not be settled; restart the server to recover it")
		case expected != current.Revision:
			return st, params, apiError(api.CodePolicyRevisionConflict, "the project policy is at revision "+strconv.FormatUint(current.Revision, 10)+", not "+strconv.FormatUint(expected, 10))
		case current.Revision == math.MaxUint64:
			return st, params, apiError(api.CodePolicyRevisionConflict, "the project policy revision has reached the maximum uint64 value and cannot be incremented")
		default:
			return st, params, apiError(api.CodePolicyRevisionConflict, "project policy write refused")
		}
	}
	return next, params, nil
}

func (p *project) decideRequireCurrentPolicy(current api.ProjectPolicy, revision uint64) error {
	st, projReq, params := projectPolicyState(current, false, revision)
	if _, ok := p.stepPolicy(st, projectpolicy.RequireCurrent{ReqRev: projReq}, params); !ok {
		return apiError(api.CodePolicyRevisionStale, "the project policy is at revision "+strconv.FormatUint(current.Revision, 10)+", the request was made with revision "+strconv.FormatUint(revision, 10)+"; read the policy again and retry")
	}
	return nil
}

func (p *project) decideCheckSnapshotClaim(current api.ProjectPolicy, creates bool, revision uint64, branchMode string) error {
	modeEmpty := branchMode == ""
	modeValid := slices.Contains(config.GitBranchModes, branchMode)
	st, projReq, params := projectPolicyState(current, false, revision)
	if _, ok := p.stepPolicy(st, projectpolicy.CheckSnapshotClaim{
		Creates:         creates,
		ReqRev:          projReq,
		BranchModeValid: modeValid,
		BranchModeEmpty: modeEmpty,
	}, params); !ok {
		switch {
		case !modeEmpty && !modeValid:
			return apiError(api.CodeInvalidRequest, "invalid branch_mode "+strconv.Quote(branchMode))
		case creates && modeEmpty:
			return apiError(api.CodeInvalidRequest, "a first claim needs the branch_mode of the client")
		default:
			return apiError(api.CodePolicyRevisionStale, "the project policy is at revision "+strconv.FormatUint(current.Revision, 10)+", the request was made with revision "+strconv.FormatUint(revision, 10)+"; read the policy again and retry")
		}
	}
	return nil
}

func (p *project) decideSnapshotSource(current api.ProjectPolicy, reported string) (fromPolicy bool, err error) {
	st, _, params := projectPolicyState(current, false, 0)
	next, ok := p.stepPolicy(st, projectpolicy.SelectSnapshotSource{
		BranchModeValid: slices.Contains(config.GitBranchModes, reported),
	}, params)
	if !ok {
		return false, apiError(api.CodeInvalidRequest, "a first claim of a project without a policy needs the branch_mode of the client")
	}
	return projectpolicy.SnapshotFromPolicy(next, params), nil
}

func (p *project) decideCheckBatchRole(current api.ProjectPolicy, b newReviewBatch, scale, role string, stages map[string]map[string]string, known map[string]bool) (recordDecision bool, problem string) {
	requirement, listed := b.requirements[role]
	markedNA := listed && strings.HasPrefix(requirement, "N/A")
	decision := b.decisions[role]
	hasDecision := decision != ""
	decisionOnMember := hasDecision && known[decision]
	st, _, params := projectPolicyState(current, false, 0)
	next, ok := p.stepPolicy(st, projectpolicy.CheckBatchRole{
		AnyMemberLarge:   scale == "large",
		SmallRequired:    stages["small"][role] == "required",
		LargeRequired:    stages["large"][role] == "required",
		RoleListed:       listed,
		MarkedNA:         markedNA,
		HasDecision:      hasDecision,
		DecisionOnMember: decisionOnMember,
	}, params)
	if !ok {
		if !hasDecision {
			return false, "batch " + b.id + ": the project policy requires " + role + " for " + scale + " tasks; marking it N/A needs a decision record of a batch member"
		}
		return false, "batch " + b.id + ": decision record " + strconv.Quote(decision) + " for " + role + " does not exist on any batch member"
	}
	return projectpolicy.RecordDecision(next, params), ""
}
