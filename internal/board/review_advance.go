package board

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/reviewadvance"
	"github.com/dualface/kander/v2/internal/statemachine/reviewplan"
)

type ReviewBatchAdvance struct {
	BatchID          string        `json:"batch_id"`
	ExpectedRevision uint64        `json:"expected_revision"`
	Advance          ReviewAdvance `json:"advance"`
}

func validateReviewAdvanceAttribution(advance ReviewAdvance, taskIDs []string) error {
	if len(advance.Deliveries) == 0 {
		return reviewError("member delivery required")
	}
	for commit, id := range advance.Deliveries {
		if !allowsReviewAdvance(reviewadvance.MemberDelivery{ValidCommit: validCommit(commit), Member: containsID(taskIDs, id)}) {
			return reviewError("foreign delivery")
		}
	}
	for commit, reason := range advance.ForeignCommits {
		if !allowsReviewAdvance(reviewadvance.ForeignAttribution{ValidCommit: validCommit(commit), Reason: strings.TrimSpace(reason) != ""}) {
			return reviewError("invalid foreign commit attribution")
		}
		if _, exists := advance.Deliveries[commit]; exists {
			return reviewError("duplicate advance attribution")
		}
	}
	return nil
}

// reviewPlanTargetSyncRequest records why a plan batch target was rewritten.
// Advance paths and extend-plan SyncTargets share this history shape.
type reviewPlanTargetSyncRequest struct {
	Kind            string `json:"kind"`
	BatchID         string `json:"batch_id"`
	PreviousTarget  string `json:"previous_target"`
	Target          string `json:"target"`
	Author          string `json:"author,omitempty"`
	Basis           string `json:"basis,omitempty"`
	ExpectedPlanRev uint64 `json:"expected_revision,omitempty"`
}

// requireAuthorDispositions keeps a target move from overtaking an open fix
// round: an assigned finding without an author record is a round not finished.
func requireAuthorDispositions(tx *Transaction, b ReviewBatch) error {
	runs, err := batchRuns(tx, b)
	if err != nil {
		return err
	}
	var missing []string
	for _, run := range runs {
		ledger, err := readDispositionLedger(tx, run, false)
		if err != nil {
			return err
		}
		recorded := map[string]bool{}
		for _, d := range ledger.Records {
			recorded[dispositionKey(d)] = true
		}
		for _, findingID := range slices.Sorted(maps.Keys(ledger.Assignment.Items)) {
			for _, id := range ledger.Assignment.Items[findingID] {
				if !recorded[findingID+"/"+id] {
					missing = append(missing, id+"/"+run.RunID+"/"+findingID)
				}
			}
		}
	}
	if len(missing) > 0 {
		return reviewError("missing author disposition: " + strings.Join(missing, ", "))
	}
	return nil
}

// targetAccepted checks an advance against the observed batch head. A standalone
// command validates its supplied commit; a review run binds it to the run input.
func (a ReviewAdvance) targetAccepted(head string, targetOK bool) bool {
	return allowsReviewAdvance(reviewadvance.AdvanceTarget{
		Previous: a.PreviousTarget == head, Unchanged: a.Target == a.PreviousTarget,
		Valid: targetOK, Reason: strings.TrimSpace(a.Reason) != "",
	})
}

func collectAdvanceFacts(tx *Transaction, b ReviewBatch, a ReviewAdvance, f *reviewplan.Advance) error {
	for _, check := range []struct {
		fact *bool
		run  func() error
	}{
		{&f.NoSuccessor, func() error { return requireNoSuccessorBatch(tx, b) }},
		{&f.Attribution, func() error { return validateReviewAdvanceAttribution(a, b.TaskIDs) }},
		{&f.Settled, func() error { return settledReviewBatch(tx, b.BatchID) }},
		{&f.Dispositions, func() error { return requireAuthorDispositions(tx, b) }},
	} {
		if err := check.run(); err != nil {
			return err
		}
		*check.fact = true
	}
	return nil
}

func (b *ReviewBatch) recordAdvance(a ReviewAdvance) error {
	if err := advanceReviewRevision(&b.Revision); err != nil {
		return err
	}
	b.Advances = append(b.Advances, a)
	b.TargetCommit = a.Target
	return nil
}

// AdvanceReviewBatch receives a verified in-batch delivery without starting a
// reviewer. Mechanical-only fixes need this same CAS to close at their new HEAD.
// Planned batches also rewrite the plan's recorded target in the same transaction.
func AdvanceReviewBatchWithTransaction(root string, x ReviewBatchAdvance, extensions ...TransactionExtension) error {
	if !ValidReviewID(x.BatchID) {
		return reviewError("batch_id")
	}
	var scopeIDs []string
	err := WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) error {
		var b ReviewBatch
		ok, e := readReviewJSON(tx, reviewBatchName(x.BatchID), &b)
		if e != nil {
			return e
		}
		if !ok {
			return reviewError("missing batch: " + x.BatchID)
		}
		scopeIDs = b.TaskIDs
		if b.PlanID == "" {
			return nil
		}
		var p ReviewPlan
		found, e := readReviewJSON(tx, planName(b.PlanID), &p)
		if e != nil {
			return e
		}
		if !found || p.PlanID != b.PlanID {
			return reviewError("batch review plan required")
		}
		scopeIDs = p.TaskIDs
		return nil
	})
	if err != nil {
		return err
	}
	return WithTransaction(root, reviewScope(scopeIDs, false), func(tx *Transaction) error {
		var b ReviewBatch
		ok, err := readReviewJSON(tx, reviewBatchName(x.BatchID), &b)
		if err != nil {
			return err
		}
		if !ok {
			return reviewError("missing batch: " + x.BatchID)
		}
		k, at, err := batchKernel(tx, b)
		if err != nil {
			return err
		}
		a := x.Advance
		f := reviewplan.Advance{At: uint64(at), Revision: b.Revision == x.ExpectedRevision}
		var refusal error
		switch {
		case !f.Revision:
			refusal = batchRevisionRefusal("batch revision CAS conflict", b, x.ExpectedRevision)
		case k.state.Closed[at]:
			refusal = reviewError("batch already closed")
		}
		if refusal == nil {
			f.Target = a.targetAccepted(b.TargetCommit, validCommit(a.Target))
			if !f.Target {
				refusal = advanceRefusal(a, b)
			}
		}
		if refusal == nil {
			refusal = collectAdvanceFacts(tx, b, a, &f)
		}
		if !k.step(f) {
			return firstError(refusal, reviewError("batch advance refused"))
		}
		if err := b.recordAdvance(a); err != nil {
			return err
		}
		if err = tx.PutGroup(reviewControlGroup, reviewBatchName(b.BatchID), reviewJSON(b)); err != nil {
			return err
		}
		return syncPlannedBatchTarget(tx, b, reviewPlanTargetSyncRequest{
			Kind:           "advance",
			PreviousTarget: a.PreviousTarget,
		})
	}, extensions...)
}

// syncPlannedBatchTarget rewrites one plan batch's recorded target to match the
// runtime batch. Unplanned batches are left unchanged. History keeps the prior
// plan so an old recorded target remains auditable. Callers must pass the
// pre-advance batch target as PreviousTarget so drifted legacy plans are refused
// instead of silently repaired.
func syncPlannedBatchTarget(tx *Transaction, batch ReviewBatch, request reviewPlanTargetSyncRequest) error {
	if batch.PlanID == "" {
		return nil
	}
	var p ReviewPlan
	ok, err := readReviewJSON(tx, planName(batch.PlanID), &p)
	if err != nil {
		return err
	}
	if !ok || p.PlanID != batch.PlanID {
		return reviewError("batch review plan required")
	}
	index := -1
	for i, pb := range p.Batches {
		if pb.BatchID == batch.BatchID {
			index = i
			break
		}
	}
	if index < 0 {
		return reviewError("unplanned batch")
	}
	previousTarget := p.Batches[index].TargetCommit
	if previousTarget == batch.TargetCommit {
		return nil
	}
	if request.PreviousTarget != previousTarget {
		return planBatchTargetMismatch(previousTarget, request.PreviousTarget, batch.BatchID)
	}
	request.Target = batch.TargetCommit
	request.BatchID = batch.BatchID
	previous := p
	previous.Batches = slices.Clone(p.Batches)
	p.Batches[index].TargetCommit = batch.TargetCommit
	if err := advanceReviewRevision(&p.Revision); err != nil {
		return err
	}
	if err = putPlanCopies(tx, p); err != nil {
		return err
	}
	if err = tx.PutGroup(reviewControlGroup, fmt.Sprintf("plan-history/%s/%d.json", p.PlanID, p.Revision), reviewJSON(struct {
		Previous   ReviewPlan                  `json:"previous"`
		Request    reviewPlanTargetSyncRequest `json:"request"`
		RecordedAt string                      `json:"recorded_at"`
	}{previous, request, time.Now().UTC().Format(time.RFC3339Nano)})); err != nil {
		return err
	}
	return tx.PutGroup(reviewControlGroup, planName(p.PlanID), reviewJSON(p))
}

func planBatchTargetMismatch(planTarget, batchTarget, batchID string) error {
	return &batchError{error: reviewError(fmt.Sprintf("plan target %s != batch target %s for %s", planTarget, batchTarget, batchID)), BatchID: batchID}
}
