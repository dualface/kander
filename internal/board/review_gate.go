package board

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/memberdelivery"
	"github.com/dualface/kander/v2/internal/statemachine/planevidence"
	"github.com/dualface/kander/v2/internal/statemachine/reviewobligation"
)

type ReviewProgress struct {
	TaskID          string                  `json:"task_id"`
	PlanID          string                  `json:"plan_id,omitempty"`
	Status          string                  `json:"status"`
	Exclusion       *ReviewExclusion        `json:"exclusion,omitempty"`
	Pending         []string                `json:"pending,omitempty"`
	RebindCycles    map[string]string       `json:"rebind_cycles,omitempty"`
	PlanTarget      string                  `json:"plan_target,omitempty"`
	BatchTarget     string                  `json:"batch_target,omitempty"`
	BatchID         string                  `json:"batch_id,omitempty"`
	NextActions     []ReviewNextAction      `json:"next_actions,omitempty"`
	ResolvedBatches []ReviewBatchResolution `json:"resolved_batches,omitempty"`
	// BatchPolicies maps each planned batch the server checked against the
	// project policy to what it recorded then; batches without a record are
	// left out, and so is the field when none has one.
	BatchPolicies map[string]ReviewBatchPolicy `json:"batch_policies,omitempty"`
	// EmptyRange reports that every batch of the plan up to the last non-void
	// batch is a no-delivery batch on the same full SHA. Populated by
	// IntegrationReview and omitted from review progress JSON.
	EmptyRange bool `json:"-"`
	// PlanMembers holds the task IDs listed on the member's review plan.
	// Populated by IntegrationReview for delivery diagnostics and omitted from
	// review progress JSON.
	PlanMembers []string `json:"-"`
	// PlanSealed reports whether the member's review plan is already sealed.
	// Populated by IntegrationReview for delivery diagnostics and omitted from
	// review progress JSON.
	PlanSealed bool `json:"-"`
}

// ReviewBatchPolicy is the policy record of one batch in review progress.
type ReviewBatchPolicy struct {
	PolicyRevision       uint64            `json:"policy_revision,omitzero"`
	RequirementDecisions map[string]string `json:"requirement_decisions,omitempty"`
}

func reviewGateScope(root, id string, exclusive bool, warnings ...*WarningLog) (LockScope, error) {
	ids := []string{id}
	readScope := reviewScope(nil, true)
	readScope.warnings = journalWarningLog(warnings)
	err := WithTransaction(root, readScope, func(tx *Transaction) error {
		p, exists, e := readTaskPlan(tx, id)
		if e != nil {
			return e
		}
		if exists {
			ids = p.TaskIDs
		}
		return nil
	})
	scope := reviewLedgerScope(ids, false)
	scope.ExclusiveBoard = exclusive
	scope.warnings = journalWarningLog(warnings)
	return scope, err
}

// validateTaskReview is shared by completion and check. Pending work is legitimate
// during execution; completion demands all planned batches and immutable copies.
func validateTaskReview(tx *Transaction, id string, completion bool) (progress ReviewProgress, err error) {
	return validateTaskReviewMode(tx, id, completion, false)
}
func validateTaskReviewMode(tx *Transaction, id string, completion, importHistory bool) (ReviewProgress, error) {
	return validateReviewMember(tx, id, completion, importHistory, nil)
}

// A group delivery reads one locked board snapshot. A closed, nonhistorical
// member establishes the plan-wide evidence for the remaining current members.
// Each member must still enter the gate, be assigned and pass its own Done step.
func validateReviewMember(tx *Transaction, id string, completion, importHistory bool, closedPlans map[string]ReviewProgress) (progress ReviewProgress, err error) {
	tx = tx.reviewReadView()
	progress.TaskID = id
	s, err := tx.Snapshot(id)
	if err != nil {
		return progress, err
	}
	p, exists, err := readTaskPlan(tx, id)
	if err != nil {
		return progress, err
	}
	progress.PlanID = p.PlanID
	exclusion, excluded, readErr := readMemberExclusion(tx, id)
	gate, err := memberReviewGate(tx, s, p, exists, completion, exclusion, excluded, readErr)
	if err != nil {
		return progress, err
	}
	switch gate {
	case memberdelivery.GateWithdrawn:
		return excludedProgress(tx, progress, p, exclusion)
	case memberdelivery.GateLegacy:
		progress.Status = "legacy-untracked"
		return progress, nil
	case memberdelivery.GateNeedsPlan, memberdelivery.GateMissingRequired:
		progress.Status = "requirements-needed"
		if gate == memberdelivery.GateMissingRequired {
			if s.Entry.State == "archived" && TaskGroupFrom(s.Text) != "" && MetadataFrom(s.Text, FieldResult) == "cancelled" {
				return progress, reviewError(t("board.review_archived_withdrawal_missing", id))
			}
			return progress, reviewError("review plan required for execution cycle")
		}
		return progress, nil
	}
	historical := HistoricalDelivery(s.Entry.State, s.Text)
	if shared, ok := closedPlans[p.PlanID]; ok && !historical {
		shared.TaskID = id
		own, err := assignedReviewMember(tx, p, id, &shared)
		if err != nil {
			return shared, err
		}
		return finishReviewMember(shared, own, completion, historical)
	}
	if err = checkUnplannedReviewRunsMode(tx, p, importHistory); err != nil {
		return progress, err
	}
	progress.ResolvedBatches = p.ResolvedBatches
	if err = verifyPlanCopiesFor(tx, p, false); err != nil {
		return progress, err
	}
	for _, member := range p.TaskIDs {
		gone, e := memberExcluded(tx, member)
		if e != nil {
			return progress, e
		}
		if gone {
			continue
		}
		card, e := tx.Snapshot(member)
		if e != nil {
			return progress, e
		}
		if p.Cycles[member] != planCycle(card) {
			if progress.RebindCycles == nil {
				progress.RebindCycles = map[string]string{}
			}
			progress.RebindCycles[member] = planCycle(card)
		}
	}
	if len(progress.RebindCycles) > 0 {
		progress.Status = "requirements-needed"
		if allowsPlanEvidence(planevidence.NeedsCurrentCycle{Completion: completion, Historical: historical}) {
			return progress, reviewError("execution cycle changed; extend-plan with rebind_cycles retains all existing requirements and failures")
		}
		return progress, nil
	}
	if allowsPlanEvidence(planevidence.NeedsSeal{Sealed: p.Sealed, Historical: historical}) {
		progress.Pending = append(progress.Pending, "unsealed-plan")
	}
	for _, member := range sortedKeys(p.CycleBatchFrom) {
		open, e := memberObligationsOpen(tx, historical, member)
		if e != nil {
			return progress, e
		}
		if !open {
			continue
		}
		missing, e := cycleBatchMissing(tx, p, member)
		if e != nil {
			return progress, e
		}
		if missing {
			progress.Pending = append(progress.Pending, "cycle-batch:"+member)
			progress.NextActions = append(progress.NextActions, ReviewNextAction{Action: "append-cycle-batch", RunIDs: []string{}, TaskID: member})
		}
	}
	for _, member := range p.TaskIDs {
		open, e := memberObligationsOpen(tx, historical, member)
		if e != nil {
			return progress, e
		}
		if !open {
			continue
		}
		missing, owed, e := recoveryReviewOwed(tx, p, member)
		if e != nil {
			return progress, e
		}
		if owed {
			progress.Pending = append(progress.Pending, "recovery-review:"+member)
			for _, role := range missing {
				progress.Pending = append(progress.Pending, "recovery-role:"+member+"/"+role)
			}
			progress.NextActions = append(progress.NextActions, ReviewNextAction{Action: "append-cycle-batch", RunIDs: []string{}, TaskID: member})
		}
	}
	if !historical {
		owed, e := dropObligationsOwed(tx, p, true)
		if e != nil {
			return progress, e
		}
		for _, item := range owed {
			member, role, _ := strings.Cut(item, "/")
			progress.Pending = append(progress.Pending, "dropped-review:"+item)
			progress.NextActions = append(progress.NextActions, ReviewNextAction{Action: "append-required-batch", Role: role, RunIDs: []string{}, TaskID: member})
		}
	}
	own, err := assignedReviewMember(tx, p, id, &progress)
	if err != nil {
		return progress, err
	}
	previous, previousID := "", ""
	for i, pb := range p.Batches {
		var b ReviewBatch
		ok, e := readReviewJSON(tx, reviewBatchName(pb.BatchID), &b)
		if e != nil {
			return progress, e
		}
		if !ok {
			return progress, reviewError("planned batch missing")
		}
		if b.PolicyRevision != 0 || len(b.RequirementDecisions) > 0 {
			if progress.BatchPolicies == nil {
				progress.BatchPolicies = map[string]ReviewBatchPolicy{}
			}
			progress.BatchPolicies[b.BatchID] = ReviewBatchPolicy{PolicyRevision: b.PolicyRevision, RequirementDecisions: b.RequirementDecisions}
		}
		if pb.TargetCommit != b.TargetCommit {
			progress.PlanTarget = pb.TargetCommit
			progress.BatchTarget = b.TargetCommit
			progress.BatchID = b.BatchID
			progress.Status = "plan-target-mismatch"
			return progress, planBatchTargetMismatch(pb.TargetCommit, b.TargetCommit, b.BatchID)
		}
		if _, e = batchPlan(tx, b); e != nil {
			return progress, e
		}
		if allowsPlanEvidence(planevidence.BrokenChain{
			First:        i == 0,
			SamePrevious: b.PreviousBatchID == previousID,
			HasTarget:    previous != "",
			SameBase:     b.Base == previous,
		}) {
			return progress, reviewError("closed batch chain mismatch")
		}
		previousID = pb.BatchID
		var c ReviewClosure
		closed, e := readReviewJSON(tx, closureName(b.BatchID), &c)
		if e != nil {
			return progress, e
		}
		if !closed {
			void, e := voidReviewBatch(tx, b.TaskIDs)
			if e != nil {
				return progress, e
			}
			// A later batch of other members leaves a delivered card as it was.
			delivered := allowsPlanEvidence(planevidence.IgnorePeerBatch{Historical: historical, Listed: containsID(b.TaskIDs, id)})
			if !delivered {
				owed, e := withdrawalsOwed(tx, b)
				if e != nil {
					return progress, e
				}
				progress.Pending = append(progress.Pending, owed...)
			}
			if void {
				previous = b.TargetCommit
				continue
			}
			if delivered {
				previous = ""
				continue
			}
			progress.Pending = append(progress.Pending, b.BatchID)
			pending, e := checkPendingDispositions(tx, b)
			if e != nil {
				return progress, e
			}
			progress.Pending = append(progress.Pending, pending...)
			runs, e := batchRuns(tx, b)
			if e != nil {
				return progress, e
			}
			runs = withoutAbandonedRuns(runs)
			progress.NextActions = append(progress.NextActions, duplicateRunActions(b, runs)...)
			stale, e := staleRunActions(tx, b, runs)
			if e != nil {
				return progress, e
			}
			for _, a := range stale {
				progress.Pending = append(progress.Pending, fmt.Sprintf("stale-run:%s/%s/%s", a.BatchID, a.Role, a.TaskID))
			}
			progress.NextActions = append(progress.NextActions, stale...)
			previous = ""
			continue
		}
		if !allowsPlanEvidence(planevidence.ClosedPredecessor{First: i == 0, HasTarget: previous != ""}) {
			return progress, reviewError("closed batch has unclosed predecessor")
		}
		if noGitReviewBatch(b.Base, b.TargetCommit, b.Requirements) != (strings.TrimSpace(c.Git.NotApplicable) != "") {
			return progress, reviewError("Git N/A evidence binding")
		}
		if e := verifyNoDeliveryEvidence(b, c.Git); e != nil {
			return progress, e
		}
		if !allowsPlanEvidence(planevidence.ClosureBinding{
			Schema: c.Schema == 1,
			Plan:   c.PlanID == p.PlanID,
			Batch:  c.BatchID == b.BatchID,
			Target: c.TargetCommit == b.TargetCommit,
			Head:   c.Git.Head == b.TargetCommit,
			Cwd:    SameReviewCWD(c.Git.CWD, p.CWD),
		}) {
			return progress, reviewError("closed target binding")
		}
		v, e := aggregateReviewBatch(tx, b)
		if e != nil {
			return progress, e
		}
		if !reflect.DeepEqual(v, c.View) {
			return progress, reviewError("closure evidence changed")
		}
		edges, statuses, e := ReviewClosureEdges(v, c.Request)
		if e != nil {
			return progress, e
		}
		if e = verifyMechanicalEvidence(v, c.Request, c.Git); e != nil {
			return progress, e
		}
		if !reflect.DeepEqual(edges, c.Git.Edges) || !reflect.DeepEqual(statuses, c.RoleStatuses) {
			return progress, reviewError("closed conclusion mismatch")
		}
		if _, e = time.Parse(time.RFC3339Nano, c.ClosedAt); e != nil {
			return progress, reviewError("closed timestamp")
		}
		if _, e = time.Parse(time.RFC3339Nano, c.Git.VerifiedAt); e != nil {
			return progress, reviewError("Git timestamp")
		}
		if e = verifyClosureCopies(tx, c); e != nil {
			return progress, e
		}
		previous = b.TargetCommit
	}
	progress, err = finishReviewMember(progress, own, completion, historical)
	if err == nil && closedPlans != nil && !historical && progress.Status == "closed" {
		closedPlans[p.PlanID] = progress
	}
	return progress, err
}

func assignedReviewMember(tx *Transaction, p ReviewPlan, id string, progress *ReviewProgress) (*memberKernel, error) {
	own, err := loadMemberKernel(tx, p, true, id, kernelBound(p))
	if err != nil {
		return nil, err
	}
	covered, err := queryKernel(own, reviewobligation.Assigned)
	if err != nil {
		return nil, err
	}
	if !covered {
		progress.Pending = append(progress.Pending, "unassigned-member")
	}
	return own, nil
}

func finishReviewMember(progress ReviewProgress, own *memberKernel, completion, historical bool) (ReviewProgress, error) {
	progress.Status = "closed"
	if len(progress.Pending) > 0 {
		progress.Status = "pending"
		if allowsPlanEvidence(planevidence.RejectPending{Completion: completion, Historical: historical}) {
			return progress, reviewError(unclosedReviewError(progress.Pending))
		}
	}
	// A card that already took no obligation has no completion to enter.
	if completion && reviewobligation.TakesObligations(own.state, own.params) && !own.step(reviewobligation.Done{PlanClear: true}) {
		return progress, reviewError("review obligations refuse completion: " + own.id)
	}
	return progress, nil
}

// memberObligationsOpen reports whether the member still binds the subject of the gate. A delivered card answers for nobody else. A member that left owes nothing,
// and a member that reached done passed this gate itself and can take no new batch.
func memberObligationsOpen(tx *Transaction, historical bool, member string) (bool, error) {
	if historical {
		return false, nil
	}
	excluded, err := memberExcluded(tx, member)
	if err != nil || excluded {
		return false, err
	}
	card, err := tx.Snapshot(member)
	if err != nil {
		return false, err
	}
	return allowsPlanEvidence(planevidence.MemberOpen{Done: card.Entry.State == "done", Archived: card.Entry.State == "archived"}), nil
}

func unclosedReviewError(pending []string) string {
	text := "unclosed review batches: " + strings.Join(pending, ",")
	if slices.ContainsFunc(pending, func(item string) bool { return strings.HasPrefix(item, "cycle-batch:") }) {
		text += "; " + t("board.review_cycle_batch_required")
	}
	if slices.ContainsFunc(pending, func(item string) bool { return strings.HasPrefix(item, "recovery-review:") }) {
		text += "; " + t("board.review_recovery_required")
	}
	if slices.ContainsFunc(pending, func(item string) bool { return strings.HasPrefix(item, "dropped-review:") }) {
		text += "; " + t("board.review_dropped_required")
	}
	if slices.ContainsFunc(pending, func(item string) bool { return strings.HasPrefix(item, "stale-run:") }) {
		text += "; " + t("board.review_stale_run_required")
	}
	if slices.ContainsFunc(pending, func(item string) bool { return strings.HasPrefix(item, "withdrawal:") }) {
		text += "; " + t("board.review_withdrawal_owed")
	}
	return text
}

// excludedProgress answers for a member that left the plan: no gate binds it, and
// the open batches still wait for the withdrawal of its assigned findings.
func excludedProgress(tx *Transaction, progress ReviewProgress, p ReviewPlan, e ReviewExclusion) (ReviewProgress, error) {
	progress.Status, progress.Exclusion = "excluded", &e
	for _, pb := range p.Batches {
		var b ReviewBatch
		ok, err := readReviewJSON(tx, reviewBatchName(pb.BatchID), &b)
		if err != nil {
			return progress, err
		}
		var c ReviewClosure
		closed, err := readReviewJSON(tx, closureName(pb.BatchID), &c)
		if err != nil {
			return progress, err
		}
		if !ok || closed {
			continue
		}
		owed, err := withdrawalsOwed(tx, b)
		if err != nil {
			return progress, err
		}
		for _, item := range owed {
			if strings.HasSuffix(item, "/"+e.TaskID) {
				progress.Pending = append(progress.Pending, item)
			}
		}
	}
	return progress, nil
}
func checkPendingDispositions(tx *Transaction, b ReviewBatch) (pending []string, err error) {
	runs, err := batchRuns(tx, b)
	if err != nil {
		return nil, err
	}
	for _, run := range withoutAbandonedRuns(runs) {
		if run.Phase != "finalized" || !allPublished(run) {
			continue
		}
		if err = verifyPublishedReview(tx, run); err != nil {
			return nil, err
		}
		if run.ExecutionStatus != "ok" {
			continue
		}
		f, err := runFindings(tx, run)
		if errors.Is(err, errInterpretationPending) {
			pending = append(pending, "interpretation:"+run.RunID)
			continue
		}
		if err != nil {
			return nil, err
		}
		if err = validateFindingLineage(tx, run, f); err != nil {
			return nil, err
		}
		if _, err = readDispositionLedger(tx, run, false); err != nil {
			return nil, err
		}
	}
	return pending, nil
}
func ReviewTaskProgress(root, id string) (p ReviewProgress, err error) {
	scope, err := reviewGateScope(root, id, false)
	if err != nil {
		return p, err
	}
	scope.ReadOnly = true
	err = WithTransaction(root, scope, func(tx *Transaction) error { var e error; p, e = validateTaskReview(tx, id, false); return e })
	return
}

// CheckReviewGate reports structural damage, while pending conclusions remain
// ordinary execution progress. The exact same validator enforces move done.
func CheckReviewGate(root string, ids []string) []Problem {
	return reviewGateProblems(root, ids, false, func(id string) *Problem {
		if _, err := ReviewTaskProgress(root, id); err != nil {
			return &Problem{Path: id, Message: err.Error()}
		}
		return nil
	})
}

// checkUnplannedReviewRuns is the admission of a new plan: every run record of a
// member counts, an abandoned one too.
func checkUnplannedReviewRuns(tx *Transaction, p ReviewPlan) error {
	return checkUnplannedReviewRunsGate(tx, p, false, false)
}
func checkUnplannedReviewRunsMode(tx *Transaction, p ReviewPlan, importHistory bool) error {
	return checkUnplannedReviewRunsGate(tx, p, importHistory, true)
}

// checkUnplannedReviewRunsGate serves two callers, and skipAbandoned tells them
// apart. The check and the completion gate of an existing plan pass true: an
// abandoned run left its batch, so a batch that only an abandoned run named is no
// unplanned batch any more. The admission of a new plan passes false (through
// checkUnplannedReviewRuns), and add_members does the same through
// unplannedReviewRun, so every run record of a card still counts there.
func checkUnplannedReviewRunsGate(tx *Transaction, p ReviewPlan, importHistory, skipAbandoned bool) error {
	batch, listed, err := unplannedReviewRun(tx, p, p.TaskIDs, !importHistory, skipAbandoned)
	if err != nil {
		return err
	}
	if batch != "" {
		return reviewError("unplanned execution batch: " + batch)
	}
	if !listed {
		return nil
	}
	for _, r := range p.ResolvedBatches {
		if err = verifyBatchResolution(tx, p, r); err != nil {
			return err
		}
	}
	return nil
}

// unplannedReviewRun finds the first run of one of ids in a batch that no batch of
// p names and no resolution of p covers. listed is false when no run exists at
// all. With enforce false every run record is still read and validated, but none
// counts as unplanned; with skipAbandoned an abandoned run does not count either.
func unplannedReviewRun(tx *Transaction, p ReviewPlan, ids []string, enforce, skipAbandoned bool) (batch string, listed bool, err error) {
	batch, _, listed, err = unplannedReviewRunMember(tx, p, ids, enforce, skipAbandoned)
	return batch, listed, err
}

// unplannedReviewRunMember is unplannedReviewRun, also returning the member ID
// from ids whose run matched. It reuses the cached tx.reviewRuns() index under
// the review control lock.
func unplannedReviewRunMember(tx *Transaction, p ReviewPlan, ids []string, enforce, skipAbandoned bool) (batch, memberID string, listed bool, err error) {
	planned := map[string]bool{}
	for _, b := range p.Batches {
		planned[b.BatchID] = true
	}
	index := tx.reviewRuns()
	if errors.Is(index.err, os.ErrNotExist) {
		return "", "", false, nil
	}
	if index.err != nil {
		return "", "", false, index.err
	}
	for i := range index.entries {
		entry := &index.entries[i]
		if !entry.valid {
			return "", "", true, reviewError("invalid run entry")
		}
		entry.load(tx)
		if entry.err != nil {
			return "", "", true, entry.err
		}
		if !entry.exists {
			return "", "", true, reviewError("missing run")
		}
		run := entry.run
		if skipAbandoned && reviewRunAbandoned(run) {
			continue
		}
		for _, id := range ids {
			if allowsPlanEvidence(planevidence.UnplannedRun{
				Enforce:  enforce,
				Member:   containsID(run.TaskIDs, id),
				Planned:  planned[run.BatchID],
				Resolved: resolvedBatch(p, run.BatchID) != nil,
			}) {
				return run.BatchID, id, true, nil
			}
		}
	}
	return "", "", true, nil
}
