package board

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSQLiteLegacyReviewRunRefusedAfterCycleChange(t *testing.T) {
	ctx := t.Context()
	store, err := OpenMemory()
	if err != nil {
		t.Fatalf("OpenMemory: %v", err)
	}
	defer store.Close()

	now := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)
	store.WithClock(func() time.Time { return now })

	taskID := "20261215-cycle-legacy-task"
	baseSHA := strings.Repeat("1", 40)
	targetSHA := strings.Repeat("2", 40)
	cleanReport := []byte("```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```\n")

	err = store.Write(ctx, func(tx *Tx) error {
		spec := testCardSpec("Cycle Legacy", "")
		if err := tx.PutTaskRaw(taskID, "todo", 1, "op-1", true, spec, "null"); err != nil {
			return err
		}
		_, rec1, err := tx.BeginTaskStart(taskID, TaskStartInput{Owner: "agent-1", Session: "s1", Window: "w1"})
		if err != nil {
			return err
		}
		if _, err := tx.ConfirmTaskStart(taskID, rec1.ID, "w1", nil); err != nil {
			return err
		}
		plan := ReviewPlan{
			Schema:  1,
			PlanID:  "cy-plan-1",
			Author:  "coord",
			Basis:   "legacy test",
			CWD:     "/repo",
			TaskIDs: []string{taskID},
			Batches: []ReviewPlanBatch{{
				BatchID:      "cy-b1",
				TaskIDs:      []string{taskID},
				Base:         baseSHA,
				TargetCommit: targetSHA,
				Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"},
			}},
		}
		if _, err := tx.CreateReviewPlan(plan, nil); err != nil {
			return err
		}

		run, _, err := tx.PrepareReviewRun(ReviewInput{
			RunID:          "cy-run-legacy",
			BatchID:        "cy-b1",
			TaskIDs:        []string{taskID},
			Role:           "PMQA",
			ReportLanguage: "en",
			Base:           baseSHA,
			Commit:         targetSHA,
		}, map[string][]byte{"prompt.txt": []byte("p")}, "2.0.0")
		if err != nil {
			return err
		}
		run.ExecutionStatus = "ok"
		run.MemberCycles = nil
		if _, err := tx.FinalizeReviewRun(run, cleanReport, nil); err != nil {
			return err
		}
		if _, err := tx.PublishReviewRun("cy-run-legacy"); err != nil {
			return err
		}

		sOld, err := tx.Snapshot(taskID)
		if err != nil {
			return err
		}
		oldCycle := planCycle(sOld)
		newText, err := NewClaimMetadata(sOld.Text)
		if err != nil {
			return err
		}
		newText, err = setMetadata(newText, FieldStartedAt, "2026-12-15 16:05")
		if err != nil {
			return err
		}
		if err := tx.PutDocument(taskID, "spec.md", []byte(newText)); err != nil {
			return err
		}
		sNew, err := tx.Snapshot(taskID)
		if err != nil {
			return err
		}
		newCycle := planCycle(sNew)
		if newCycle == oldCycle {
			t.Fatal("expected distinct cycle after reclaim")
		}
		if err := tx.appendExecutionTransitionTx(ExecutionTransition{
			TaskID:     taskID,
			Kind:       TransitionRecover,
			FromRecord: rec1.ID,
			ToRecord:   rec1.ID,
			FromStatus: ExecutionRunning,
			FromCycle:  oldCycle,
			ToCycle:    newCycle,
			OldOwner:   rec1.Owner,
			NewOwner:   rec1.Owner,
			OldSession: rec1.Session,
			NewSession: rec1.Session,
			OldWindow:  rec1.Window,
			NewWindow:  rec1.Window,
		}); err != nil {
			return err
		}
		if _, err := tx.ExtendReviewPlan(ReviewPlanExtension{
			PlanID:           "cy-plan-1",
			ExpectedRevision: 1,
			Author:           "coord",
			Basis:            "rebind cycle",
			RebindCycles:     map[string]string{taskID: newCycle},
		}, nil); err != nil {
			return err
		}

		v, err := tx.AggregateReviewBatch("cy-b1")
		if err != nil {
			return err
		}
		closeReq := ReviewCloseRequest{
			BatchID:          "cy-b1",
			ExpectedRevision: 1,
			ViewHash:         ReviewViewDigest(v),
			Author:           "coord",
			Roles: map[string]ReviewRoleConclusion{
				"PMQA": {RunID: "cy-run-legacy", PassedAt: targetSHA, Basis: "legacy run"},
			},
		}
		edges, _, err := ReviewClosureEdges(v, closeReq)
		if err != nil {
			return err
		}
		if _, err := tx.CloseReviewBatch(closeReq, ReviewGitEvidence{
			CWD:        "/repo",
			Head:       targetSHA,
			VerifiedAt: now.Format(time.RFC3339Nano),
			Edges:      edges,
		}); err == nil {
			t.Fatal("expected legacy run without MemberCycles to be rejected after cycle change")
		}

		runNew, _, err := tx.PrepareReviewRun(ReviewInput{
			RunID:          "cy-run-current",
			BatchID:        "cy-b1",
			PreviousRunID:  "cy-run-legacy",
			TaskIDs:        []string{taskID},
			Role:           "PMQA",
			ReportLanguage: "en",
			Base:           baseSHA,
			Commit:         targetSHA,
		}, map[string][]byte{"prompt.txt": []byte("p2")}, "2.0.0")
		if err != nil {
			return err
		}
		runNew.ExecutionStatus = "ok"
		if _, err := tx.FinalizeReviewRun(runNew, cleanReport, nil); err != nil {
			return err
		}
		if _, err := tx.PublishReviewRun("cy-run-current"); err != nil {
			return err
		}
		v2, err := tx.AggregateReviewBatch("cy-b1")
		if err != nil {
			return err
		}
		closeReq2 := ReviewCloseRequest{
			BatchID:          "cy-b1",
			ExpectedRevision: 1,
			ViewHash:         ReviewViewDigest(v2),
			Author:           "coord",
			Roles: map[string]ReviewRoleConclusion{
				"PMQA": {RunID: "cy-run-current", PassedAt: targetSHA, Basis: "current cycle"},
			},
		}
		edges2, _, err := ReviewClosureEdges(v2, closeReq2)
		if err != nil {
			return err
		}
		if _, err := tx.CloseReviewBatch(closeReq2, ReviewGitEvidence{
			CWD:        "/repo",
			Head:       targetSHA,
			VerifiedAt: now.Format(time.RFC3339Nano),
			Edges:      edges2,
		}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
}

func TestSQLiteRecoveryObligationBlocksAllNADoneUntilReleasedOrReviewed(t *testing.T) {
	ctx := t.Context()
	store, err := OpenMemory()
	if err != nil {
		t.Fatalf("OpenMemory: %v", err)
	}
	defer store.Close()

	now := time.Date(2026, 12, 15, 16, 30, 0, 0, time.UTC)
	store.WithClock(func() time.Time { return now })

	groupID := "20261215-rec-ob-group"
	taskID := "20261215-rec-ob-task"
	sha := strings.Repeat("e", 40)

	err = store.Write(ctx, func(tx *Tx) error {
		spec := testCardSpec("Recovery Obligation", groupID)
		spec = strings.Replace(spec, "## SUMMARY", "## SUMMARY\n\nDone summary.", 1)
		if err := tx.PutTaskRaw(taskID, "todo", 1, "op-1", true, spec, "null"); err != nil {
			return err
		}
		cp, err := tx.ClaimCoordinator(CoordinatorClaim{
			GroupID: groupID,
			Owner:   "coord",
			Token:   "tok-rec",
			Basis:   "claim",
			Members: []string{taskID},
		})
		if err != nil {
			return err
		}
		_, rec1, err := tx.BeginTaskStart(taskID, TaskStartInput{Owner: "agent-1", Session: "s1", Window: "w1"})
		if err != nil {
			return err
		}
		if _, err := tx.ConfirmTaskStart(taskID, rec1.ID, "w1", nil); err != nil {
			return err
		}
		if _, err := tx.RecordExecutionBranch(taskID, "kander-task/p/rec/g1"); err != nil {
			return err
		}
		sReview, err := tx.MoveTask(taskID, "review", MoveOptions{})
		if err != nil {
			return err
		}
		cp, err = tx.ReconcileCoordinator(ctx, CoordinatorReconcile{
			GroupID:          groupID,
			ExpectedRevision: cp.Revision,
			Authority:        cp.Authority,
			Members:          map[string]CoordinatorObservation{taskID: {Revision: sReview.Revision, DeliveryCommit: sha}},
		}, nil)
		if err != nil {
			return err
		}
		if len(cp.BlockedMembers()) != 1 {
			t.Fatalf("expected member blocked, got %+v", cp.Members[taskID])
		}
		if _, err := tx.RecoverCoordinator(CoordinatorRecover{
			GroupID:          groupID,
			Member:           taskID,
			ExpectedRevision: cp.Revision,
			ExpectedEpoch:    cp.Authority.Epoch,
			Decision:         "user-reset-1",
			Reason:           "reset without plan",
		}, sReview.Revision); err != nil {
			return err
		}

		var storedRec RecoveryReview
		found, err := tx.readGroupJSON(reviewControlGroup, recoveryReviewName(taskID), &storedRec)
		if err != nil || !found || storedRec.Schema != 1 || storedRec.TaskID != taskID || storedRec.PlanID != "" || storedRec.FromBatch != 0 || len(storedRec.Roles) != 0 {
			t.Fatalf("unexpected persisted RecoveryReview: found=%v rec=%+v err=%v", found, storedRec, err)
		}

		plan := ReviewPlan{
			Schema:  1,
			PlanID:  "rec-na-plan",
			Author:  "coord",
			Basis:   "all-na",
			CWD:     "/repo",
			TaskIDs: []string{taskID},
			Sealed:  true,
			Batches: []ReviewPlanBatch{{
				BatchID:      "rec-na-b1",
				TaskIDs:      []string{taskID},
				Base:         sha,
				TargetCommit: sha,
				Requirements: map[string]string{"PMQA": "N/A: docs", "Security": "N/A: repo exception"},
			}},
		}
		if _, err := tx.CreateReviewPlan(plan, nil); err != nil {
			return err
		}
		v, err := tx.AggregateReviewBatch("rec-na-b1")
		if err != nil {
			return err
		}
		closeReq := ReviewCloseRequest{
			BatchID:          "rec-na-b1",
			ExpectedRevision: 1,
			ViewHash:         ReviewViewDigest(v),
			Author:           "coord",
			Roles:            map[string]ReviewRoleConclusion{},
		}
		edges, _, err := ReviewClosureEdges(v, closeReq)
		if err != nil {
			return err
		}
		if _, err := tx.CloseReviewBatch(closeReq, ReviewGitEvidence{
			CWD:        "/repo",
			Head:       sha,
			VerifiedAt: now.Format(time.RFC3339Nano),
			Edges:      edges,
		}); err != nil {
			return err
		}

		prog, err := tx.ValidateTaskReview(taskID, false)
		if err != nil {
			return err
		}
		if !slices.Contains(prog.Pending, "recovery-review:"+taskID) {
			t.Fatalf("expected recovery-review pending for all-NA plan after reset, got %+v", prog)
		}
		if _, err := tx.MoveTask(taskID, "done", MoveOptions{Result: "completed"}); err == nil {
			t.Fatal("expected done refused on all-NA plan after no-plan reset without release decision")
		}

		if _, err := tx.ExtendReviewPlan(ReviewPlanExtension{
			PlanID:           "rec-na-plan",
			ExpectedRevision: 1,
			Author:           "coord",
			Basis:            "release recovery obligation",
			Decision:         "user approved all-NA release",
			ReleaseObligation: &ReviewObligationRelease{
				Kind:    "recovery",
				TaskIDs: []string{taskID},
			},
		}, nil); err != nil {
			return err
		}

		doneSnap, err := tx.MoveTask(taskID, "done", MoveOptions{Result: "completed"})
		if err != nil {
			return err
		}
		if doneSnap.Entry.State != "done" {
			t.Fatalf("expected done after explicit release decision, got %s", doneSnap.Entry.State)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
}

func TestSQLiteCoordinatorConsumesSettledDispatchAndBlocksMismatchedDelivery(t *testing.T) {
	ctx := t.Context()
	store, err := OpenMemory()
	if err != nil {
		t.Fatalf("OpenMemory: %v", err)
	}
	defer store.Close()

	now := time.Date(2026, 12, 15, 17, 0, 0, 0, time.UTC)
	store.WithClock(func() time.Time { return now })

	groupID := "20261215-settled-disp-group"
	taskID := "20261215-settled-disp-task"
	baseSHA := strings.Repeat("a", 40)
	roundSHA := strings.Repeat("b", 40)
	rogueSHA := strings.Repeat("c", 40)

	err = store.Write(ctx, func(tx *Tx) error {
		if err := tx.PutTaskRaw(taskID, "todo", 1, "op-1", true, testCardSpec("Settled Dispatch", groupID), "null"); err != nil {
			return err
		}
		cp, err := tx.ClaimCoordinator(CoordinatorClaim{
			GroupID: groupID,
			Owner:   "coord",
			Token:   "tok-sd",
			Basis:   "claim",
			Members: []string{taskID},
		})
		if err != nil {
			return err
		}
		_, rec, err := tx.BeginTaskStart(taskID, TaskStartInput{Owner: "agent-1", Session: "s1", Window: "w1"})
		if err != nil {
			return err
		}
		if _, err := tx.ConfirmTaskStart(taskID, rec.ID, "w1", nil); err != nil {
			return err
		}
		if _, err := tx.RecordExecutionBranch(taskID, "kander-task/p/sd/g1"); err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskID, "review", MoveOptions{}); err != nil {
			return err
		}
		disp, err := tx.PrepareDispatch(DispatchInput{
			ID:      "disp-settled-1",
			TaskID:  taskID,
			Kind:    "sync",
			Message: "sync round",
			Base:    baseSHA,
		})
		if err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskID, "working", MoveOptions{Authorization: disp.Authorization}); err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskID, "review", MoveOptions{Authorization: disp.Authorization, DeliveryCommit: roundSHA}); err != nil {
			return err
		}
		dDone, err := tx.ReadDispatch(taskID, disp.Input.ID)
		if err != nil {
			return err
		}
		if _, err := tx.SettleDispatch(taskID, disp.Input.ID, dDone.Revision); err != nil {
			return err
		}
		sUnbound, err := tx.Snapshot(taskID)
		if err != nil {
			return err
		}

		cpBlocked, err := tx.ReconcileCoordinator(ctx, CoordinatorReconcile{
			GroupID:          groupID,
			ExpectedRevision: cp.Revision,
			Authority:        cp.Authority,
			Members: map[string]CoordinatorObservation{
				taskID: {Revision: sUnbound.Revision, DeliveryCommit: rogueSHA},
			},
		}, func(context.Context, CoordinatorGitFacts) error { return nil })
		if err != nil {
			return err
		}
		if cpBlocked.Members[taskID].Blocked == nil || cpBlocked.Members[taskID].DeliveryCommit == rogueSHA {
			t.Fatalf("expected rogue unbound SHA blocked after settled dispatch, got %+v", cpBlocked.Members[taskID])
		}

		cpOK, err := tx.ReconcileCoordinator(ctx, CoordinatorReconcile{
			GroupID:          groupID,
			ExpectedRevision: cpBlocked.Revision,
			Authority:        cpBlocked.Authority,
			Members: map[string]CoordinatorObservation{
				taskID: {Revision: sUnbound.Revision},
			},
		}, nil)
		if err != nil {
			return err
		}
		m := cpOK.Members[taskID]
		if m.Blocked != nil || m.DeliveryCommit != roundSHA || m.DispatchSeq != 1 || len(m.ReleasedDispatches) != 1 {
			t.Fatalf("expected settled dispatch consumed with roundSHA, got %+v", m)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
}
