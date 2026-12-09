package server

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/memberdelivery"
	"github.com/dualface/kander/v2/internal/workflow"
)

func integrationIDs(input api.IntegrationRequest) ([]string, error) {
	if !api.IntegrationTarget(input.TargetRef) || !api.CommitSHA(input.BaseCommit) || !api.CommitSHA(input.Commit) || input.ExpectedTarget != "" && !api.CommitSHA(input.ExpectedTarget) || !api.ValidIdentity(input.ExecutionID) || !api.ValidIdentity(input.ActorExecutionID) || strings.TrimSpace(input.Decision) == "" || len(input.Members) == 0 {
		return nil, apiError(api.CodeInvalidRequest, "integration requires a target, exact commits, fixed execution, decision and complete member set")
	}
	if _, known := workflow.Purpose(input.Purpose); !known {
		return nil, apiError(api.CodeInvalidRequest, "invalid integration purpose")
	}
	if input.GroupID != "" && !board.ValidTaskGroup(input.GroupID) {
		return nil, apiError(api.CodeInvalidRequest, "invalid integration group")
	}
	if _, err := integrationContainmentEdges(input); err != nil {
		return nil, err
	}
	if !workflow.Allows(memberdelivery.TargetScope{Deliver: input.Purpose == "deliver", Grouped: input.GroupID != "", GroupTarget: strings.HasPrefix(input.TargetRef, "refs/heads/group/"), OwnBranch: input.TargetRef == "refs/heads/group/"+input.GroupID}) {
		if input.Purpose == "deliver" {
			return nil, apiError(api.CodeEvidenceIncomplete, "group branch writes require its own coordinator authority")
		}
		return nil, apiError(api.CodeEvidenceIncomplete, "group initialization and assembly require that group's exact branch")
	}
	if !workflow.Allows(memberdelivery.BaseBinding{Initialize: input.Purpose == "initialize", Expected: input.ExpectedTarget != "", BaseMatchesExpected: input.BaseCommit == input.ExpectedTarget,
		Anchor: input.Commit == input.BaseCommit, ExpectedMatchesAnchor: input.ExpectedTarget == input.Commit}) {
		if input.Purpose == "initialize" {
			return nil, apiError(api.CodeEvidenceIncomplete, "initialization only publishes or adopts the exact anchor")
		}
		return nil, apiError(api.CodeEvidenceIncomplete, "integration must bind the observed existing target as its fast-forward base")
	}
	ids := make([]string, 0, len(input.Members))
	for _, member := range input.Members {
		if err := validIntegrationMember(member); err != nil {
			return nil, err
		}
		ids = append(ids, member.TaskID)
	}
	slices.Sort(ids)
	if len(slices.Compact(slices.Clone(ids))) != len(ids) {
		return nil, apiError(api.CodeInvalidRequest, "duplicate integration member")
	}
	if !workflow.Allows(memberdelivery.Topology{Grouped: input.GroupID != "", Single: len(ids) == 1}) {
		return nil, apiError(api.CodeEvidenceIncomplete, "several members require coordinator authority")
	}
	return ids, nil
}

func validIntegrationMember(member api.IntegrationMember) error {
	if canonical, err := board.NormalizeTaskID(member.TaskID); err != nil || canonical != member.TaskID || member.Revision == 0 || member.DeliveryCommit != "" && !api.CommitSHA(member.DeliveryCommit) {
		return apiError(api.CodeInvalidRequest, "invalid integration member")
	}
	return nil
}

func normalizedIntegrationEdges(edges []api.IntegrationEdge) []api.IntegrationEdge {
	value := slices.Clone(edges)
	slices.SortFunc(value, func(a, b api.IntegrationEdge) int {
		return cmp.Or(strings.Compare(a.Ancestor, b.Ancestor), strings.Compare(a.Descendant, b.Descendant))
	})
	return slices.Compact(value)
}

// nameMember prefixes a member review refusal with the member it belongs to
// and appends the member's review plan facts and concrete next steps when a
// plan is known. The board error keeps its code, so the API code and
// board_code stay the same; any other error passes unchanged.
func nameMember(id, groupID string, progress board.ReviewProgress, requested string, err error) error {
	var b *board.Error
	if !errors.As(err, &b) {
		return err
	}
	named := *b
	named.Message = "member " + id + ": " + b.Message
	if progress.PlanID == "" && len(progress.RebindCycles) == 0 {
		return &named
	}
	planID := cmp.Or(progress.PlanID, "none")
	members := "none"
	if len(progress.PlanMembers) > 0 {
		members = strings.Join(progress.PlanMembers, ", ")
	}
	target := cmp.Or(progress.PlanTarget, "none")
	named.Message += fmt.Sprintf(". Member %s belongs to review plan %s (members: %s; target: %s)", id, planID, members, target)
	switch {
	case len(progress.RebindCycles) > 0:
		if progress.PlanSealed {
			named.Message += ". Next steps: an execution cycle changed; rebind the plan with `rebind_cycles` from `kander review progress` via `kander review extend-plan`, then append and close any required cycle batch (keep the plan sealed; do not pass `seal: true`) before running delivery again."
		} else {
			named.Message += ". Next steps: an execution cycle changed; rebind the plan with `rebind_cycles` from `kander review progress` via `kander review extend-plan`, complete any required cycle batch, and close and seal the plan before running delivery again."
		}
	case slices.ContainsFunc(progress.Pending, func(item string) bool { return item != "unsealed-plan" }):
		if slices.Contains(progress.Pending, "unsealed-plan") {
			named.Message += ". Next steps: this plan is not closed yet; finish and close its open batches (and resolve any pending review requirements), then seal the plan with `kander review extend-plan` before running delivery again."
		} else {
			named.Message += ". Next steps: this plan is not closed yet; finish and close its open batches (and resolve any pending review requirements) before running delivery again."
		}
	case slices.Contains(progress.Pending, "unsealed-plan"):
		if progress.PlanTarget != "" && progress.PlanTarget != requested {
			if groupID != "" {
				named.Message += fmt.Sprintf(
					". Next steps: plan %s is unsealed and its closed target %s differs from requested commit %s. If the group branch has new commits after %s to deliver, append a batch targeting %s with `kander review extend-plan`, close its review, and seal the plan; if the intended delivery commit is %s, seal plan %s with `kander review extend-plan` and rerun group delivery with commit %s.",
					planID, target, requested, target, requested, target, planID, target,
				)
			} else {
				named.Message += fmt.Sprintf(
					". Next steps: plan %s is unsealed and its closed target %s differs from requested commit %s. If the branch has new commits after %s to deliver, append a batch targeting %s with `kander review extend-plan`, close its review, and seal the plan; if the intended delivery commit is %s, seal plan %s with `kander review extend-plan` and rerun delivery with commit %s.",
					planID, target, requested, target, requested, target, planID, target,
				)
			}
		} else if groupID != "" {
			named.Message += fmt.Sprintf(". Next steps: plan %s is not sealed yet; join any remaining started group members with `add_members` (or remove unstarted ones with `kander coordinator remove-member` after a user decision), then seal plan %s with `kander review extend-plan` before running group delivery again.", planID, planID)
		} else {
			named.Message += fmt.Sprintf(". Next steps: plan %s is not sealed yet; seal it with `kander review extend-plan` before running delivery again.", planID)
		}
	}
	return &named
}

// closedTargetMismatch states both commits the refusal compares, the member's
// review plan facts (plan ID, members, and closed target), and the supported
// next steps by cause and execution kind. The server does not run Git and does
// not infer which plan is the group plan, so post-closure causes are stated as
// parallel conditional steps.
func closedTargetMismatch(id, groupID string, progress board.ReviewProgress, requested string) string {
	target := cmp.Or(progress.PlanTarget, "none")
	message := fmt.Sprintf("integration requires the closed review target %s of member %s; the request names %s", target, id, requested)
	if progress.Status != "closed" {
		message += fmt.Sprintf(" (review status %s)", progress.Status)
	}
	planID := cmp.Or(progress.PlanID, "none")
	members := "none"
	if len(progress.PlanMembers) > 0 {
		members = strings.Join(progress.PlanMembers, ", ")
	}
	message += fmt.Sprintf(". Member %s belongs to review plan %s (members: %s; closed target: %s)", id, planID, members, target)
	if progress.Status != "closed" {
		if len(progress.RebindCycles) > 0 {
			return message + ". Next steps: an execution cycle changed on this plan; rebind with `rebind_cycles` from `kander review progress` via `kander review extend-plan`, complete and close any required cycle batch before running delivery again."
		}
		return message + ". Next steps: this plan is not closed yet; finish and close its open batches (and resolve any pending review requirements) before running delivery again."
	}
	if groupID == "" {
		return message + fmt.Sprintf(
			". Next steps: if the intended delivery commit is %s, rerun delivery with commit %s; "+
				"if the branch has new commits after %s to deliver, append a batch targeting %s with kander review extend-plan and close its review when the plan is not sealed, or carry the new commits in a new card with its own plan when the plan is sealed.",
			target, target, target, requested,
		)
	}
	return message + fmt.Sprintf(
		". Next steps: "+
			"if plan %s already covers all members of this delivery and the intended delivery commit is %s, rerun group delivery with commit %s; "+
			"if plan %s already covers all members of this delivery and the group branch has new commits after %s to deliver, append a batch targeting %s with kander review extend-plan and close its review when the plan is not sealed, or open a new execution cycle as below when the plan is sealed. "+
			"If member %s has a separate plan (or needs a new cycle under a sealed plan): "+
			"(1) for a launcher-started execution, first check for and settle or end any active or completed dispatch binding (`kander dispatch settle` or `kander dispatch fail|cancel --decision <reference>`) while still holding the lease, then on the holding host after confirming the executor stopped run `kander resume %s --release --decision <reference>`, then from a process with a different execution ID than the released execution (reusing the released execution ID is refused) run `kander move %s working --owner <agent> --decision <reference>`, rebind with `rebind_cycles` from `kander review progress`, and append a batch targeting %s with `append-cycle-batch` (`kander review extend-plan`) and complete its review; "+
			"(2) for a `claim`, `reclaim`, or legacy launcherless `takeover` execution, this version has no release path for a group member — archive the member under a user decision (an excluded member is skipped by group delivery; while the lease is active, archiving must be done by the holding execution on the holding host); see snippets/failure-recovery.md \"Failure Recovery\" (group-member entry).",
		planID, target, target,
		planID, target, requested,
		id, id, id, requested,
	)
}

func (p *project) integrationFacts(tx *board.Transaction, input api.IntegrationRequest, exactVersions bool) error {
	ids, err := integrationIDs(input)
	if err != nil {
		return err
	}
	if input.GroupID != "" {
		if err := board.IntegrationGroupMembers(tx, input.GroupID, ids); err != nil {
			return err
		}
	}
	edges, err := integrationContainmentEdges(input)
	if err != nil {
		return err
	}
	purpose, _ := workflow.Purpose(input.Purpose)
	var deliveries []string
	review := board.GroupIntegrationReview(tx)
	for _, member := range input.Members {
		snapshot, err := tx.Snapshot(member.TaskID)
		if err != nil {
			return err
		}
		if board.TaskGroupFrom(snapshot.Text) != input.GroupID {
			return apiError(api.CodeEvidenceIncomplete, "integration member belongs to another group")
		}
		claim, found, err := p.readClaim(member.TaskID)
		if err != nil {
			return err
		}
		binds := workflow.Allows(memberdelivery.VersionBound{Exact: exactVersions, Deliver: input.Purpose == "deliver", Named: member.DeliveryCommit != ""})
		if !workflow.Allows(memberdelivery.SameVersion{Bound: binds, Revision: snapshot.Revision == member.Revision, Generation: claim.Generation == member.Generation}) {
			return apiError(api.CodeRevisionConflict, "integration member version or execution changed")
		}
		var progress board.ReviewProgress
		if purpose == memberdelivery.PurposeDeliver {
			progress, err = review(member.TaskID)
			if err != nil {
				return nameMember(member.TaskID, input.GroupID, progress, input.Commit, err)
			}
		}
		next, _ := memberdelivery.Step(memberdelivery.State{}, memberdelivery.MemberAction{
			Purpose: purpose, Named: member.DeliveryCommit != "", Excluded: progress.Status == "excluded",
			Closed: progress.Status == "closed", SameTarget: progress.PlanTarget == input.Commit,
			Grouped: input.GroupID != "", Historical: board.HistoricalDelivery(snapshot.Entry.State, snapshot.Text),
		}, memberdelivery.Params{})
		switch next.Action {
		case memberdelivery.ActionSkip:
			continue
		case memberdelivery.ActionUnexpectedInit:
			return apiError(api.CodeEvidenceIncomplete, "initialization is not a task delivery")
		case memberdelivery.ActionUnexpectedExcluded:
			return apiError(api.CodeEvidenceIncomplete, "excluded member cannot contribute a delivery")
		case memberdelivery.ActionWrongTarget:
			return apiError(api.CodeEvidenceIncomplete, closedTargetMismatch(member.TaskID, input.GroupID, progress, input.Commit))
		case memberdelivery.ActionMissingDelivery:
			return apiError(api.CodeEvidenceIncomplete, "a remaining member has no frozen delivery")
		}
		standing, err := p.hasStanding(claim, found)
		if err != nil {
			return err
		}
		if !workflow.Allows(memberdelivery.ContributorStanding{InReview: snapshot.Entry.State == "review", Standing: standing}) {
			return apiError(api.CodeLeaseInvalid, "contributor must have an active review execution")
		}
		delivery, err := p.latestDelivery(member.TaskID)
		if err != nil {
			return err
		}
		if !delivery.MatchesContribution(member.DeliveryCommit, claim.ExecutionID, member.Generation) {
			return apiError(api.CodeEvidenceIncomplete, "contributor does not match its latest published delivery")
		}
		deliveries = append(deliveries, member.DeliveryCommit)
	}
	if !workflow.Allows(memberdelivery.SufficientDeliveries{Initialize: input.Purpose == "initialize", HasContributor: len(deliveries) > 0}) {
		return apiError(api.CodeEvidenceIncomplete, "integration needs at least one delivered member")
	}
	if !integrationEdgesMatch(input, edges, deliveries) {
		return apiError(api.CodeEvidenceIncomplete, "integration lacks the exact client-verified ancestry edges")
	}
	return nil
}

func (p *project) integrationActor(input api.IntegrationRequest, h holder) (claimRecord, error) {
	if input.GroupID != "" {
		return p.requireGroup(input.GroupID, h)
	}
	return p.requireHolder(input.Members[0].TaskID, h)
}
