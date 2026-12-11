package board

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/statemachine/cardlifecycle"
	"github.com/dualface/kander/v2/internal/statemachine/planevidence"
	"github.com/dualface/kander/v2/internal/statemachine/reviewobligation"
	"github.com/dualface/kander/v2/internal/statemachine/reviewplan"
)

// ReviewExclusion is the producer record of a plan or task group member that left
// the flow. Only a move into archived or trash writes it, in the transaction of
// the move, and neither state has a way back, so it cannot be forged to escape a
// review. A card that reached done is not excluded when it is archived later.
type ReviewExclusion struct {
	compacted   bool   // The prune receipt now supplies the withdrawal original.
	retiredPlan bool   // Set only by a prune receipt naming this exact former plan.
	Schema      int    `json:"schema"`
	ExclusionID string `json:"exclusion_id"`
	TaskID      string `json:"task_id"`
	PlanID      string `json:"plan_id,omitempty"`
	TaskGroup   string `json:"task_group,omitempty"`
	FromState   string `json:"from_state"`
	State       string `json:"state"`
	Result      string `json:"result"`
	Cycle       string `json:"cycle"`
	Reason      string `json:"reason"`
	Decision    string `json:"decision"`
	RecordedAt  string `json:"recorded_at"`
}

func exclusionName(id string) string { return "exclusions/" + id + ".json" }

func readMemberExclusion(tx *Transaction, id string) (e ReviewExclusion, exists bool, err error) {
	exists, err = readReviewJSON(tx, exclusionName(id), &e)
	if err != nil {
		return e, exists, err
	}
	// Cleanup may have written its receipt before removing the original.
	// Both copies must attest the same withdrawal throughout that interval.
	if !exists || e.TaskGroup != "" && e.State == "archived" {
		receipt, err := readPruneReceipt(tx.root, id)
		if err != nil {
			return e, exists, err
		}
		if exists && receipt.Withdrawal == nil && len(receipt.Plans) > 0 {
			// Startup promotes a matching legacy original before opening the
			// project. A surviving unverified pair cannot authorize a skip.
			return e, true, reviewError(id + ": unverified original for a retired review plan")
		}
		if receipt.Withdrawal != nil {
			if exists && e != *receipt.Withdrawal {
				return e, true, reviewError(id + ": conflicting archived withdrawal evidence")
			}
			version, err := readVersion(tx.root, id)
			if err != nil {
				return e, true, err
			}
			if !receiptBindsWithdrawal(receipt, version.OperationID) {
				return e, true, reviewError(id + ": archived withdrawal operation or plan changed")
			}
			e, exists = *receipt.Withdrawal, true
			e.compacted = true
			e.retiredPlan = e.PlanID != "" && slices.Contains(receipt.Plans, e.PlanID)
		}
	}
	if !exists {
		return e, false, nil
	}
	if e.Schema != 1 || e.TaskID != id || e.ExclusionID == "" {
		return e, true, reviewError("invalid member exclusion: " + id)
	}
	return e, true, nil
}

func memberExcluded(tx *Transaction, id string) (bool, error) {
	_, exists, err := readMemberExclusion(tx, id)
	return exists, err
}

// stageMemberExclusion writes the record of a member that ends without done. The
// done-to-trash path writes one too: the card no longer counts as delivered.
func stageMemberExclusion(tx *Transaction, s Snapshot, target, text string, o MoveOptions) error {
	k, known := columnState(s.Entry.State)
	to, ok := kernelColumn(target)
	if !known || !ok {
		return nil
	}
	// A move the kernel never excludes on needs no plan read.
	if probe, _ := lifecycleStep(k, cardlifecycle.Move{To: to, Member: true}); !probe.Excluded {
		return nil
	}
	id := s.Entry.TaskID
	plan, planned, err := readTaskPlan(tx, id)
	if err != nil {
		return err
	}
	group := TaskGroupFrom(text)
	if next, _ := lifecycleStep(k, cardlifecycle.Move{To: to, Member: planned || group != ""}); !next.Excluded {
		return nil
	}
	next := Snapshot{Entry: s.Entry, Text: text}
	return tx.PutGroup(reviewControlGroup, exclusionName(id), reviewJSON(ReviewExclusion{
		Schema: 1, ExclusionID: tx.record.ID, TaskID: id, PlanID: plan.PlanID, TaskGroup: group,
		FromState: s.Entry.State, State: target, Result: MetadataFrom(text, FieldResult), Cycle: planCycle(next),
		Reason: o.Reason, Decision: o.Decision, RecordedAt: nowStamp(),
	}))
}

// reviewCopyTargets lists the members that still take a card copy. An archived
// card is final, so it takes none even when it was never excluded; an excluded
// card takes none in trash either. Skipping a copy exempts a card from no gate.
// A later run names fewer members than its predecessor, so a caller may not hold
// the lock of an excluded member: the record is read first, from the control group.
func reviewCopyTargets(tx *Transaction, ids []string) ([]string, error) {
	targets := make([]string, 0, len(ids))
	for _, id := range ids {
		excluded, err := memberExcluded(tx, id)
		if err != nil {
			return nil, err
		}
		if excluded {
			continue
		}
		s, err := tx.Snapshot(id)
		if err != nil {
			return nil, err
		}
		if allowsPlanEvidence(planevidence.CopyMember{Excluded: excluded, Archived: s.Entry.State == "archived"}) {
			targets = append(targets, id)
		}
	}
	return targets, nil
}

// voidReviewBatch reports a batch with no member left. No run can reach it, so it
// never closes and the chain continues over it. Only the withdrawn records it owes
// still bind the members that remain.
func voidReviewBatch(tx *Transaction, ids []string) (bool, error) {
	allExcluded := true
	for _, id := range ids {
		excluded, err := memberExcluded(tx, id)
		if err != nil {
			return false, err
		}
		if !excluded {
			allExcluded = false
			break
		}
	}
	return allowsPlanEvidence(planevidence.VoidBatch{Nonempty: len(ids) > 0, AllExcluded: allExcluded}), nil
}

// ReviewRemainingMembers returns ids without the members that left.
func ReviewRemainingMembers(root string, ids []string) (remaining []string, err error) {
	err = WithTransaction(root, reviewScope(ids, true), func(tx *Transaction) error {
		var e error
		remaining, e = ReviewRemainingMembersInTransaction(tx, ids)
		return e
	})
	return remaining, err
}

// ReviewRemainingMembersInTransaction applies the audited exclusion records
// while the caller already holds the review control group and member locks.
func ReviewRemainingMembersInTransaction(tx *Transaction, ids []string) ([]string, error) {
	remaining := make([]string, 0, len(ids))
	for _, id := range ids {
		e, found, err := readMemberExclusion(tx, id)
		if err != nil {
			return nil, err
		}
		if !found {
			remaining = append(remaining, id)
			continue
		}
		s, err := tx.Snapshot(id)
		if err != nil {
			// A removed trash card can still have an original bound to a review run.
			var missing *Error
			if errors.As(err, &missing) && missing.Code == "board.task_does_not_exist" && e.State == "trash" {
				continue
			}
			return nil, err
		}
		p, planned, err := readTaskPlan(tx, id)
		if err != nil {
			return nil, err
		}
		if _, err = memberReviewGate(tx, s, p, planned, false, e, true, nil); err != nil {
			return nil, err
		}
	}
	return remaining, nil
}

// requireRunMembers keeps the batch member set fixed: a run names every member
// except the excluded ones, which can no longer take a review.
func requireRunMembers(tx *Transaction, batch ReviewBatch, ids []string) error {
	for _, id := range ids {
		if !containsID(batch.TaskIDs, id) {
			return reviewError("batch binding conflict: " + id + " is not a batch member")
		}
	}
	for _, id := range batch.TaskIDs {
		if containsID(ids, id) {
			continue
		}
		excluded, err := memberExcluded(tx, id)
		if err != nil {
			return err
		}
		if !excluded {
			return reviewError("batch binding conflict: the run must name member " + id)
		}
	}
	return nil
}

// requireNoStrayBatch refuses a batch outside the plan of a member before the batch
// exists. It also refuses creating or running an off-plan batch for unplanned
// members of a task group that already has an unsealed active plan, directing
// them to join that plan with add_members instead.
func requireNoStrayBatch(tx *Transaction, ids []string, batchID string) error {
	for _, id := range ids {
		p, exists, err := readTaskPlan(tx, id)
		if err != nil {
			return err
		}
		if exists {
			return reviewError(t("board.review_batch_outside_plan", batchID, id, p.PlanID))
		}
	}
	group, free, _, parallel, _, err := groupPlanFacts(tx, ReviewPlan{TaskIDs: ids})
	if err != nil {
		return err
	}
	if group != "" && !free {
		return parallelGroupPlanRefusal(group, parallel)
	}
	return nil
}

// requireNoSuccessorBatch refuses an advance that a planned successor cannot
// follow: the base of a batch is immutable and must equal the closed target of its
// predecessor.
func requireNoSuccessorBatch(tx *Transaction, b ReviewBatch) error {
	if b.PlanID == "" {
		return nil
	}
	var p ReviewPlan
	ok, err := readReviewJSON(tx, planName(b.PlanID), &p)
	if err != nil {
		return err
	}
	if !ok {
		return reviewError("batch review plan required")
	}
	at := slices.IndexFunc(p.Batches, func(pb ReviewPlanBatch) bool { return pb.BatchID == b.BatchID })
	if at < 0 || at == len(p.Batches)-1 {
		return nil
	}
	successors := make([]string, 0, len(p.Batches)-at-1)
	for _, pb := range p.Batches[at+1:] {
		successors = append(successors, pb.BatchID)
	}
	return reviewError(t("board.review_advance_has_successor", b.BatchID, strings.Join(successors, ", ")))
}

// withdrawalsOwed lists the assigned findings of a batch that wait for a withdrawn
// record of an excluded member, as `withdrawal:<run>/<finding>/<task>`. A finding
// whose latest record is confirmed or unverifiable waits too: closure refuses both
// statuses, and the member that left can no longer settle them.
func withdrawalsOwed(tx *Transaction, b ReviewBatch) ([]string, error) {
	runs, err := batchRuns(tx, b)
	if err != nil {
		return nil, err
	}
	var owed []string
	for _, run := range runs {
		var ledger dispositionLedger
		exists, err := readReviewJSON(tx, ledgerName(run.RunID), &ledger)
		if err != nil {
			return nil, err
		}
		if !exists {
			continue
		}
		latest := map[string]string{}
		for _, d := range ledger.Records {
			latest[dispositionKey(d)] = d.Status
		}
		for _, finding := range sortedKeys(ledger.Assignment.Items) {
			for _, id := range ledger.Assignment.Items[finding] {
				excluded, err := memberExcluded(tx, id)
				if err != nil {
					return nil, err
				}
				status, recorded := latest[finding+"/"+id]
				if allowsPlanEvidence(planevidence.Withdrawal{
					Excluded:     excluded,
					Recorded:     recorded,
					Confirmed:    status == "confirmed",
					Unverifiable: status == "unverifiable",
				}) {
					owed = append(owed, fmt.Sprintf("withdrawal:%s/%s/%s", run.RunID, finding, id))
				}
			}
		}
	}
	return owed, nil
}

// withdrawnRecords returns the latest records that withdrew a finding. The view
// shows them apart from the author dispositions: a withdrawal is not a fix.
func withdrawnRecords(l dispositionLedger) []ReviewDisposition {
	var out []ReviewDisposition
	for _, d := range latestDispositions(l) {
		if d.Status == "withdrawn" {
			out = append(out, d)
		}
	}
	return out
}

// cycleBatchOwed reports a batch a sealed plan must still take: one of ids has a
// rebound cycle with no batch, or a recovery that needs an actual review
// (`cycleBatchOwed`).
func cycleBatchOwed(tx *Transaction, p ReviewPlan, ids []string) (bool, error) {
	for _, id := range ids {
		k, err := loadMemberKernel(tx, p, true, id, kernelBound(p))
		if err != nil {
			return false, err
		}
		owed, err := queryKernel(k, reviewobligation.CycleBatchOwed)
		if owed || err != nil {
			return owed, err
		}
	}
	return false, nil
}

// cycleBatchMissing reports a member whose rebound cycle has no batch
// (`cycleMissing`). A batch from the recorded position on covers the cycle, so
// dropping it owes the batch again.
func cycleBatchMissing(tx *Transaction, p ReviewPlan, id string) (bool, error) {
	k, err := loadMemberKernel(tx, p, true, id, kernelBound(p))
	if err != nil {
		return false, err
	}
	return queryKernel(k, reviewobligation.CycleMissing)
}

// putPlanCopies publishes the plan to every member that still takes a copy.
func putPlanCopies(tx *Transaction, p ReviewPlan) error {
	targets, err := reviewCopyTargets(tx, p.TaskIDs)
	if err != nil {
		return err
	}
	for _, id := range targets {
		if err = tx.Put(id, "reviews/plan.json", reviewJSON(p)); err != nil {
			return err
		}
	}
	return nil
}

// dropPlanBatches removes a trailing run of batches no run has reached, so a
// predecessor can advance. The batch records stay, so a dropped ID cannot come
// back with another base, and the plan reopens: only a later seal ends it. The
// plan kernel decides the drop; each member's kernel decides what it leaves on
// the member. Replanning an advanced tail always retains its required roles.
func dropPlanBatches(tx *Transaction, pk *planKernel, p *ReviewPlan, ids []string, decision string) error {
	n := len(ids)
	trailing := n < len(p.Batches)
	var refusal error
	if !trailing {
		refusal = reviewError("drop_batches must leave one batch")
	}
	var tail []ReviewPlanBatch
	if trailing {
		tail = p.Batches[len(p.Batches)-n:]
		for i, pb := range tail {
			if pb.BatchID != ids[i] {
				trailing, refusal = false, reviewError("drop_batches must name the trailing batches in plan order")
				break
			}
		}
	}
	keep := len(p.Batches) - n
	reviewed, advanced := false, false
	if trailing {
		for i, pb := range tail {
			var b ReviewBatch
			ok, err := readReviewJSON(tx, reviewBatchName(pb.BatchID), &b)
			if err != nil {
				return err
			}
			if !ok {
				return reviewError("planned batch missing")
			}
			at := keep + i
			if pk.state.Touched[at] && !pk.state.Closed[at] {
				// On this recovery path an advance is evidence, but carries no verdict.
				if len(b.Advances) == 0 {
					reviewed = true
				} else {
					advanced = true
					runs, err := batchRuns(tx, b)
					if err != nil {
						return err
					}
					reviewed = reviewed || len(runs) != 0
				}
			}
			if pk.state.Closed[at] || pk.state.Touched[at] {
				refusal = firstError(refusal, reviewError("drop_batches accepts only a batch with no run: "+pb.BatchID))
			}
		}
	}
	groupFree, noUnplannedRuns := true, true
	var reopenRefusal error
	if p.Sealed && trailing {
		group, free, _, parallel, unplanned, err := groupPlanFacts(tx, *p)
		if err != nil {
			return err
		}
		if !free {
			groupFree = false
			reopenRefusal = parallelGroupPlanRefusal(group, parallel)
		} else if len(unplanned) > 0 {
			// Any review run on an unplanned active sibling outside p.TaskIDs is
			// off-plan for that sibling regardless of p's own batches or resolutions.
			batch, memberID, _, err := unplannedReviewRunMember(tx, ReviewPlan{}, unplanned, true, false)
			if err != nil {
				return err
			}
			if batch != "" {
				noUnplannedRuns = false
				reopenRefusal = reviewError(fmt.Sprintf("drop_batches cannot reopen sealed plan %s: unplanned execution batch %s for unplanned group member %s", p.PlanID, batch, memberID))
			}
		}
	}
	drop := reviewplan.Drop{
		N:               uint64(n),
		Cas:             true,
		Trailing:        trailing,
		GroupFree:       groupFree,
		NoUnplannedRuns: noUnplannedRuns,
	}
	if advanced {
		drop.WithoutRuns, drop.RetainRoles = !reviewed, decision == ""
	}
	if !pk.step(drop) {
		if reopenRefusal != nil && (refusal == nil || (advanced && !reviewed && decision == "")) {
			return reopenRefusal
		}
		return firstError(refusal, reopenRefusal, reviewError("drop_batches refused"))
	}
	var before, after []*memberKernel
	takes := map[string]bool{}
	for _, id := range p.TaskIDs {
		k, err := loadMemberKernel(tx, *p, true, id, kernelBound(*p))
		if err != nil {
			return err
		}
		pre := *k
		// Accepted when the drop leaves obligations on this member; it changes nothing.
		_, takes[id] = reviewobligation.Step(pre.state, reviewobligation.DropTakes{Decision: decision != ""}, pre.params)
		if !k.step(reviewobligation.Drop{Keep: uint64(keep), Decision: decision != ""}) {
			return errKernelState(id)
		}
		before, after = append(before, &pre), append(after, k)
	}
	p.Batches, p.Sealed = slices.Clone(p.Batches[:keep]), pk.state.Sealed
	return persistDrop(tx, p, tail, keep, takes, before, after)
}

// persistDrop writes what the kernels decided for a drop in the plan and the
// recovery records: every obligation moves to the new end of the plan, each
// dropped required batch leaves an obligation record naming the members whose
// kernel took obligations, and the members' remembered roles, rebound positions,
// and recovery records follow their kernels.
func persistDrop(tx *Transaction, p *ReviewPlan, tail []ReviewPlanBatch, keep int, takes map[string]bool, before, after []*memberKernel) error {
	kept := slices.Clone(p.DropObligations)
	for i := range kept {
		kept[i].FromBatch = min(kept[i].FromBatch, keep)
	}
	p.DropObligations = kept
	for _, b := range tail {
		roles := planRequiredRoles(ReviewPlan{Batches: []ReviewPlanBatch{b}})
		members := slices.DeleteFunc(slices.Clone(b.TaskIDs), func(id string) bool { return !takes[id] })
		// An obligation record with no role or no member would discharge nothing.
		if len(roles) > 0 && len(members) > 0 {
			p.DropObligations = append(p.DropObligations, ReviewDropObligation{BatchID: b.BatchID, FromBatch: keep, Roles: roles, TaskIDs: members})
		}
	}
	p.DroppedRoles = maps.Clone(p.DroppedRoles)
	for i, k := range after {
		pre := before[i].state
		if k.state.DroppedRoles != pre.DroppedRoles {
			if p.DroppedRoles == nil {
				p.DroppedRoles = map[string][]string{}
			}
			p.DroppedRoles[k.id] = roleNames(k.state.DroppedRoles)
		}
		if _, ok := p.CycleBatchFrom[k.id]; ok {
			p.CycleBatchFrom[k.id] = int(k.state.CycFrom)
		}
		if k.state.RecRoles == pre.RecRoles && k.state.RecFloor == pre.RecFloor {
			continue
		}
		var o RecoveryReview
		if _, err := readReviewJSON(tx, recoveryReviewName(k.id), &o); err != nil {
			return err
		}
		if o.PlanID == "" {
			o.Roles = roleNames(k.state.RecRoles)
		} else {
			o.FromBatch = int(k.state.RecFloor)
		}
		if err := tx.PutGroup(reviewControlGroup, recoveryReviewName(k.id), reviewJSON(o)); err != nil {
			return err
		}
	}
	return nil
}
