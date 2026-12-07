package server

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

func integrationIDs(input api.IntegrationRequest) ([]string, error) {
	if !api.IntegrationTarget(input.TargetRef) || !api.CommitSHA(input.BaseCommit) || !api.CommitSHA(input.Commit) || input.ExpectedTarget != "" && !api.CommitSHA(input.ExpectedTarget) || !api.ValidIdentity(input.ExecutionID) || !api.ValidIdentity(input.ActorExecutionID) || strings.TrimSpace(input.Decision) == "" || len(input.Members) == 0 || len(input.Members) > 256 {
		return nil, apiError(api.CodeInvalidRequest, "integration requires a target, exact commits, fixed execution, decision and complete member set")
	}
	if input.Purpose != "initialize" && input.Purpose != "assemble" && input.Purpose != "deliver" {
		return nil, apiError(api.CodeInvalidRequest, "invalid integration purpose")
	}
	if input.GroupID != "" && !board.ValidTaskGroup(input.GroupID) {
		return nil, apiError(api.CodeInvalidRequest, "invalid integration group")
	}
	if _, err := integrationContainmentEdges(input); err != nil {
		return nil, err
	}
	if input.Purpose != "deliver" && (input.GroupID == "" || input.TargetRef != "refs/heads/group/"+input.GroupID) {
		return nil, apiError(api.CodeEvidenceIncomplete, "group initialization and assembly require that group's exact branch")
	}
	if input.Purpose == "deliver" && strings.HasPrefix(input.TargetRef, "refs/heads/group/") {
		return nil, apiError(api.CodeEvidenceIncomplete, "group branch writes require its own coordinator authority")
	}
	if input.Purpose == "initialize" {
		if input.Commit != input.BaseCommit || input.ExpectedTarget != "" && input.ExpectedTarget != input.Commit {
			return nil, apiError(api.CodeEvidenceIncomplete, "initialization only publishes or adopts the exact anchor")
		}
	} else if input.ExpectedTarget == "" || input.BaseCommit != input.ExpectedTarget {
		return nil, apiError(api.CodeEvidenceIncomplete, "integration must bind the observed existing target as its fast-forward base")
	}
	ids := make([]string, 0, len(input.Members))
	for _, member := range input.Members {
		if canonical, err := board.NormalizeTaskID(member.TaskID); err != nil || canonical != member.TaskID || member.Revision == 0 || member.DeliveryCommit != "" && !api.CommitSHA(member.DeliveryCommit) {
			return nil, apiError(api.CodeInvalidRequest, "invalid integration member")
		}
		ids = append(ids, member.TaskID)
	}
	slices.Sort(ids)
	if len(slices.Compact(slices.Clone(ids))) != len(ids) {
		return nil, apiError(api.CodeInvalidRequest, "duplicate integration member")
	}
	if input.GroupID == "" && len(ids) != 1 {
		return nil, apiError(api.CodeEvidenceIncomplete, "several members require coordinator authority")
	}
	return ids, nil
}

func normalizedIntegrationEdges(edges []api.IntegrationEdge) []api.IntegrationEdge {
	value := slices.Clone(edges)
	slices.SortFunc(value, func(a, b api.IntegrationEdge) int {
		return cmp.Or(strings.Compare(a.Ancestor, b.Ancestor), strings.Compare(a.Descendant, b.Descendant))
	})
	return slices.Compact(value)
}

// nameMember prefixes a member review refusal with the member it belongs to.
// The board error keeps its code, so the API code and board_code stay the same;
// the board never returns an api.Error, and any other error passes unchanged.
func nameMember(id string, err error) error {
	var b *board.Error
	if !errors.As(err, &b) {
		return err
	}
	named := *b
	named.Message = "member " + id + ": " + b.Message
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
			"(1) for a launcher-started execution, on the holding host after confirming the executor stopped, run `kander resume %s --release --decision <reference>`, then from a process with a different execution ID than the released execution (reusing the released execution ID is refused) run `kander move %s working --owner <agent> --decision <reference>`, rebind with `rebind_cycles` from `kander review progress`, and append a batch targeting %s with `append-cycle-batch` (`kander review extend-plan`) and complete its review; "+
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
	var deliveries []string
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
		binds := exactVersions || input.Purpose == "deliver" || member.DeliveryCommit != ""
		if binds && (snapshot.Revision != member.Revision || claim.Generation != member.Generation) {
			return apiError(api.CodeRevisionConflict, "integration member version or execution changed")
		}
		if input.Purpose == "initialize" {
			if member.DeliveryCommit != "" {
				return apiError(api.CodeEvidenceIncomplete, "initialization is not a task delivery")
			}
			continue
		}
		if input.Purpose == "deliver" {
			progress, err := board.IntegrationReview(tx, member.TaskID)
			if err != nil {
				return nameMember(member.TaskID, err)
			}
			if progress.Status == "excluded" {
				continue
			}
			if progress.Status != "closed" || progress.PlanTarget != input.Commit {
				return apiError(api.CodeEvidenceIncomplete, closedTargetMismatch(member.TaskID, input.GroupID, progress, input.Commit))
			}
			// A done group member completed with an earlier receipt and stays in
			// the topology without contributing, so a member taken over after
			// that receipt can still be integrated for its new generation. A
			// done member that names a delivery falls through and is refused as
			// a contributor below.
			if input.GroupID != "" && snapshot.Entry.State == "done" && member.DeliveryCommit == "" {
				continue
			}
			if member.DeliveryCommit == "" {
				return apiError(api.CodeEvidenceIncomplete, "a remaining member has no frozen delivery")
			}
		}
		if member.DeliveryCommit == "" {
			continue
		}
		standing, err := p.hasStanding(claim, found)
		if err != nil {
			return err
		}
		if snapshot.Entry.State != "review" || !standing {
			return apiError(api.CodeLeaseInvalid, "contributor must have an active review execution")
		}
		delivery, err := p.latestDelivery(member.TaskID)
		if err != nil {
			return err
		}
		if delivery == nil || delivery.Purpose == "baseline" || delivery.Commit != member.DeliveryCommit || delivery.Generation != member.Generation || delivery.ExecutionID != claim.ExecutionID {
			return apiError(api.CodeEvidenceIncomplete, "contributor does not match its latest published delivery")
		}
		deliveries = append(deliveries, member.DeliveryCommit)
	}
	if input.Purpose != "initialize" && len(deliveries) == 0 {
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
