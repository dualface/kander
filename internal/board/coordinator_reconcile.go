package board

import (
	"context"
	"encoding/json"
	"reflect"
	"strconv"

	"github.com/dualface/kander/v2/internal/statemachine/coordinatorevidence"
	"github.com/dualface/kander/v2/internal/statemachine/wrapupwitness"
	"github.com/dualface/kander/v2/internal/workflow"
)

// reconcileCoordinatorMember judges one member alone. The mirror kernel decides
// whether the card moved back, whether a recovery confirmed the finished card,
// and finally whether the mirror the walk built is accepted; the walk itself is
// the shell's.
func reconcileCoordinatorMember(ctx context.Context, tx *Transaction, pass *coordinatorPass, id string, old CoordinatorMember, o CoordinatorObservation) (m CoordinatorMember, err error) {
	s, err := tx.Expect(id, "", o.Revision)
	if err != nil {
		return m, err
	}
	k := newMirrorKernel(old)
	if k.refuseRevision(s.Revision) {
		return m, coordinatorError(memberRevisionPrefix(id) + t("board.refusal_member_revision", s.Revision, old.Revision))
	}
	if _, ok := k.acceptConfirmed(s, old); ok {
		// A recovery accepted this finished execution as it is. Nothing is left to
		// check: the record of that decision replaces the facts that failed.
		m = old
		m.Revision, m.State, m.Blocked = s.Revision, s.Entry.State, nil
		return m, nil
	}
	if workflow.CoordinatorAllows(coordinatorevidence.TerminalExit{Archive: s.Entry.State == "archived", Trash: s.Entry.State == "trash"}) {
		return reconcileTerminalMember(ctx, tx, s, old, o)
	}
	if m, err = walkCoordinatorMember(ctx, tx, pass, s, old, o); err != nil {
		return m, err
	}
	if _, ok := k.accept(s, old, m); !ok {
		return m, coordinatorError("member mirror refused: " + id)
	}
	return m, nil
}

// walkCoordinatorMember builds the mirror of a member that is neither finished
// and confirmed nor terminal: it verifies the chain, the review projection, and
// the dispatch round the card is bound to.
func walkCoordinatorMember(ctx context.Context, tx *Transaction, pass *coordinatorPass, s Snapshot, old CoordinatorMember, o CoordinatorObservation) (m CoordinatorMember, err error) {
	id := s.Entry.TaskID
	if err := verifyCoordinatorHandoffs(tx, s, old); err != nil {
		return m, err
	}
	l, walk, err := coordinatorWalkChain(ctx, tx, s, old)
	if err != nil {
		return m, err
	}
	verify := pass.verify
	m = CoordinatorMember{Revision: s.Revision, State: s.Entry.State, Cycle: walk.cycle, AwaitingStart: walk.awaiting, StartAttempt: walk.attempt, DeliveryCommit: old.DeliveryCommit, TransitionSeq: walk.seq, DispatchSeq: old.DispatchSeq}

	m.ReleasedDispatches = append([]ArtifactReference(nil), old.ReleasedDispatches...)
	m.Handoffs = append([]lifecycleHandoff(nil), old.Handoffs...)
	handoffs, err := reclaimHandoffs(tx, s, l, walk)
	if err != nil {
		return m, err
	}
	m.Handoffs = append(m.Handoffs, handoffs...)
	m.UnrecordedReclaims = mirrorUnrecorded(l)
	if workflow.CoordinatorAllows(coordinatorevidence.ForgetDelivery{
		Changed:     walk.cycle != old.Cycle,
		Awaiting:    walk.awaiting,
		OldAwaiting: old.AwaitingStart,
		OldEmpty:    old.Cycle == emptyCycle(id),
	}) {
		// A previous cycle's delivery is history, never this executor's delivery.
		m.DeliveryCommit = ""
	}
	unconfirmed := l.current != nil && !l.current.ExecutionTerminal() && l.current.Status != ExecutionRunning
	if !workflow.CoordinatorAllows(coordinatorevidence.ObserveDelivery{Unconfirmed: unconfirmed, Delivered: o.DeliveryCommit != ""}) {
		return m, coordinatorError("unconfirmed start cannot establish delivery")
	}
	p, err := validateTaskReview(tx, id, false)
	if err != nil {
		return m, err
	}
	if p.PlanID != "" {
		plan, _, e := readTaskPlan(tx, id)
		if e != nil {
			return m, e
		}
		m.Review = &CoordinatorReview{PlanID: p.PlanID, Status: p.Status, Batches: []string{}, Runs: []ArtifactReference{}}
		for _, batch := range plan.Batches {
			if !containsID(batch.TaskIDs, id) {
				continue
			}
			m.Review.Batches = append(m.Review.Batches, batch.BatchID)
			var actual ReviewBatch
			if _, e = readReviewJSON(tx, reviewBatchName(batch.BatchID), &actual); e != nil {
				return m, e
			}
			runs, e := batchRuns(tx, actual)
			if e != nil {
				return m, e
			}
			for _, run := range runs {
				if !workflow.CoordinatorAllows(coordinatorevidence.PublishedReview{Complete: reviewRunComplete(run), Abandoned: reviewRunAbandoned(run)}) {
					continue
				}
				if e = verifyPublishedReview(tx, run); e != nil {
					return m, e
				}
				m.Review.Runs = append(m.Review.Runs, ArtifactReference{id, reviewIndex(run).Report})
			}
		}
	}
	if unconfirmed {
		// No dispatch is active for an execution that has not started. The round
		// the mirror held stays reachable: dispatch_seq stops before an open round,
		// so the walk validates it once a durable result ends the attempt.
		return m, nil
	}
	rounds, err := dispatchRounds(tx, s)
	if err != nil {
		return m, err
	}
	a := authFrom(s.Text)
	if err = coordinatorAdvanceRounds(tx, s, &m, old, rounds, a.DispatchID); err != nil {
		return m, err
	}
	if a == (ExecutionAuthorization{}) {
		if !workflow.CoordinatorAllows(coordinatorevidence.UnboundObservation{Dispatch: o.DispatchID != "", Epoch: o.Epoch != 0, Base: o.Base != ""}) {
			return m, roundRefusal("unbound member cannot acknowledge a dispatch: ", s, o, true)
		}
		if o.DeliveryCommit != "" {
			branch := MetadataFrom(s.Text, "TASK_BRANCH")
			if !workflow.CoordinatorAllows(coordinatorevidence.FirstDelivery{
				Review:   s.Entry.State == "review",
				Branch:   branch != "",
				Commit:   dispatchCommitPattern.MatchString(o.DeliveryCommit),
				Verifier: verify != nil,
			}) {
				return m, coordinatorError("first delivery requires review state, task branch and Git verification")
			}
			target, targetErr := IntegrationTargetOf(s.Text)
			if targetErr != nil {
				return m, targetErr
			}
			if branch == target {
				return m, coordinatorError("task branch is the integration target")
			}
			if err = verify(ctx, CoordinatorGitFacts{IntegrationTarget: target, Delivery: &CoordinatorDelivery{TaskID: id, Branch: branch, Commit: o.DeliveryCommit}}); err != nil {
				return m, err
			}
			m.DeliveryCommit = o.DeliveryCommit
		}
		// State alone never supplies a delivery or a business receipt.
		return m, nil
	}
	if a != (ExecutionAuthorization{DispatchID: o.DispatchID, Epoch: o.Epoch}) {
		return m, roundRefusal("wrong dispatch round: ", s, o, false)
	}
	d, err := readDispatch(tx, id, a.DispatchID)
	if err != nil {
		return m, err
	}
	if !workflow.CoordinatorAllows(coordinatorevidence.DispatchBinding{Authorization: d.Authorization == a, Base: d.Input.Base == o.Base}) {
		return m, dispatchBaseRefusal(s, d, o)
	}
	if d.Input.Kind == "fix" && d.State == DispatchCompleted {
		// A closed later round may supersede the batch target. Verify immutable
		// lineage without requiring an old completed intent to be sendable again.
		if err = validateDispatchFix(tx, d.Input, false, true); err != nil {
			return m, err
		}
	} else if d.Input.Kind == "wrap-up" && d.State == DispatchCompleted {
		if d.Input.Evidence.WrapUp == nil {
			return m, dispatchEvidenceError("wrap-up binding required")
		}
		if err = validateDispatchWrapUp(tx, d.Input, true, true); err != nil {
			return m, err
		}
	} else if err = validateDispatchEvidence(tx, d.Input, false); err != nil {
		return m, err
	}
	if _, err = snapshotDispatch(tx, id, s.Text, s.Revision); err != nil {
		return m, err
	}
	m.Dispatch = mirrorDispatch(id, d)
	if d.Completed != nil {
		if !workflow.CoordinatorAllows(coordinatorevidence.CompletionRecord{
			Commit: d.Completed.DeliveryCommit == o.DeliveryCommit,
			Valid:  dispatchCommitPattern.MatchString(o.DeliveryCommit),
			Review: d.Completed.State == "review",
			Done:   d.Completed.State == "done",
		}) {
			return m, coordinatorError("completion delivery mismatch: " + id)
		}
		m.DeliveryCommit = d.Completed.DeliveryCommit
	} else if o.DeliveryCommit != "" {
		return m, coordinatorError("delivery has no completed receipt: " + id)
	}
	if w := d.Input.Evidence.WrapUp; w != nil {
		completed := d.State == DispatchCompleted
		if !workflow.CoordinatorAllows(coordinatorevidence.WrapUpResult{
			Completed: completed,
			Done:      s.Entry.State == "done",
			Archive:   s.Entry.State == "archived",
			Result:    MetadataFrom(s.Text, FieldResult) == "completed",
		}) {
			return m, coordinatorError("wrap-up completion state: " + id)
		}
		recorded, e := readWrapUpEvidence(tx, pass.group, d)
		w, valid := newWitnessKernel(recorded), e == nil
		// Q9: a completed wrap-up is verified once. Later rewrites of the history
		// are for kander check delivery, not a reason to fail the group. The
		// witness kernel refuses without a passed verification exactly when Git
		// must be asked, and refuses a record that does not match its dispatch.
		if _, ok := w.step(wrapupwitness.Reconcile{Completed: completed, Valid: valid}); !ok {
			if !valid {
				return m, e
			}
			if verify == nil {
				return m, coordinatorError("Git-aware reconciliation required")
			}
			facts, e := wrapUpGitFacts(tx, id, d)
			if e != nil {
				return m, e
			}
			if err = verify(ctx, facts); err != nil {
				return m, err
			}
		}
		if next, _ := w.step(wrapupwitness.Reconcile{Completed: completed, Valid: valid, Verified: true}); next.Written && !recorded {
			pass.evidence = append(pass.evidence, newWrapUpEvidence(d, wrapUpVerifiedByReconcile))
		}
	}
	return m, ctx.Err()
}

// mirrorDispatch copies the facts of one round into a checkpoint.
func mirrorDispatch(id string, d Dispatch) *CoordinatorDispatch {
	m := &CoordinatorDispatch{ID: d.Input.ID, Epoch: d.Authorization.Epoch, Base: d.Input.Base, Kind: d.Input.Kind, Revision: d.Revision, State: d.State, Intent: ArtifactReference{id, dispatchPath(d.Input.ID, "intent")}}
	terminal := coordinatorDispatchTerminal(d.State)
	m.PendingConfirmation = !terminal && d.Accepted == nil
	m.PendingDelivery = !terminal && d.Input.Kind != "wrap-up"
	m.PendingWrapUp = !terminal && d.Input.Kind == "wrap-up"
	if w := d.Input.Evidence.WrapUp; w != nil {
		ref := w.Artifact
		m.Integration = &ref
		if d.WrapUpAuthority != nil {
			ref := ArtifactReference{id, dispatchPath(d.Input.ID, "wrap-up-authority-"+strconv.FormatUint(d.Authorization.Epoch, 10))}
			m.WrapUpAuthority = &ref
		}
	}
	return m
}

func coordinatorDispatchAdvance(tx *Transaction, id string, old CoordinatorDispatch, d Dispatch) error {
	if old.ID != d.Input.ID {
		previous, err := readDispatch(tx, id, old.ID)
		if err != nil {
			return err
		}
		if !workflow.CoordinatorAllows(coordinatorevidence.PreviousRound{
			Epoch:    previous.Authorization.Epoch >= old.Epoch,
			Terminal: coordinatorDispatchTerminal(previous.State),
		}) {
			return coordinatorError("unfinished previous dispatch: " + id)
		}
		return nil
	}
	if old.Epoch == d.Authorization.Epoch {
		if !workflow.CoordinatorAllows(coordinatorevidence.SameRound{
			Monotone:  d.Revision >= old.Revision,
			Terminal:  coordinatorDispatchTerminal(old.State),
			SameState: d.State == old.State,
		}) {
			return coordinatorError("dispatch facts regressed: " + id)
		}
		return nil
	}
	if old.Epoch > d.Authorization.Epoch {
		return coordinatorError("old execution epoch: " + id)
	}
	// Only the dispatch producer can archive and fence an earlier grant. Merely
	// observing a newer epoch value is insufficient; consume that exact original.
	raw, err := tx.Read(id, dispatchPath(d.Input.ID, "execution-"+strconv.FormatUint(old.Epoch, 10)))
	if err != nil {
		return err
	}
	var previous Dispatch
	if json.Unmarshal([]byte(raw), &previous) != nil || previous.Authorization != (ExecutionAuthorization{DispatchID: old.ID, Epoch: old.Epoch}) || !reflect.DeepEqual(previous.Input, d.Input) {
		return coordinatorError("missing fenced execution original: " + id)
	}
	return nil
}

func coordinatorDispatchTerminal(state DispatchState) bool {
	return workflow.CoordinatorAllows(coordinatorevidence.RoundTerminal{
		Completed: state == DispatchCompleted,
		Failed:    state == DispatchFailed,
		Cancelled: state == DispatchCancelled,
	})
}
