package board

import (
	"context"
	"encoding/json"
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

func TestSQLiteDispatchCompletionGateAndReconcileReceiptValidation(t *testing.T) {
	ctx := t.Context()
	store, err := OpenMemory()
	if err != nil {
		t.Fatalf("OpenMemory: %v", err)
	}
	defer store.Close()

	now := time.Date(2026, 12, 15, 17, 30, 0, 0, time.UTC)
	store.WithClock(func() time.Time { return now })

	groupID := "20261215-disp-gate-group"
	taskID := "20261215-disp-gate-task"
	baseSHA := strings.Repeat("1", 40)
	validSHA := strings.Repeat("2", 40)

	err = store.Write(ctx, func(tx *Tx) error {
		if err := tx.PutTaskRaw(taskID, "todo", 1, "op-1", true, testCardSpec("Dispatch Gate", groupID), "null"); err != nil {
			return err
		}
		cp, err := tx.ClaimCoordinator(CoordinatorClaim{
			GroupID: groupID,
			Owner:   "coord",
			Token:   "tok-dg",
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
		if _, err := tx.RecordExecutionBranch(taskID, "kander-task/p/dg/g1"); err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskID, "review", MoveOptions{}); err != nil {
			return err
		}
		disp, err := tx.PrepareDispatch(DispatchInput{
			ID:      "disp-gate-1",
			TaskID:  taskID,
			Kind:    "sync",
			Message: "sync gate",
			Base:    baseSHA,
		})
		if err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskID, "working", MoveOptions{Authorization: disp.Authorization}); err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskID, "review", MoveOptions{Authorization: disp.Authorization, DeliveryCommit: "not-a-sha"}); err == nil {
			t.Fatal("expected malformed delivery_commit rejected by MoveTask completion gate")
		}
		if _, err := tx.MoveTask(taskID, "review", MoveOptions{Authorization: disp.Authorization}); err == nil {
			t.Fatal("expected empty delivery_commit rejected by MoveTask completion gate")
		}
		if _, err := tx.MoveTask(taskID, "review", MoveOptions{
			Authorization:  disp.Authorization,
			DeliveryCommit: validSHA,
			Disposition:    &ArtifactReference{TaskID: taskID, Path: "reviews/r1/dispositions/missing.json"},
		}); err == nil {
			t.Fatal("expected missing disposition document rejected by MoveTask completion gate")
		}
		if _, err := tx.MoveTask(taskID, "review", MoveOptions{Authorization: disp.Authorization, DeliveryCommit: validSHA}); err != nil {
			return err
		}
		dDone, err := tx.ReadDispatch(taskID, disp.Input.ID)
		if err != nil {
			return err
		}
		dSettled, err := tx.SettleDispatch(taskID, disp.Input.ID, dDone.Revision)
		if err != nil {
			return err
		}
		sUnbound, err := tx.Snapshot(taskID)
		if err != nil {
			return err
		}

		tampered := dSettled
		badReceipt := *tampered.Completed
		badReceipt.DeliveryCommit = "not-a-sha"
		tampered.Completed = &badReceipt
		badReceiptRaw, _ := json.Marshal(badReceipt)
		if err := tx.PutDocumentNoBump(taskID, dispatchPath(disp.Input.ID, "completed-1"), append(badReceiptRaw, '\n')); err != nil {
			return err
		}
		if err := tx.putDispatchTx(tampered); err != nil {
			return err
		}
		cpTampered, err := tx.ReconcileCoordinator(ctx, CoordinatorReconcile{
			GroupID:          groupID,
			ExpectedRevision: cp.Revision,
			Authority:        cp.Authority,
			Members: map[string]CoordinatorObservation{
				taskID: {Revision: sUnbound.Revision},
			},
		}, nil)
		if err != nil {
			return err
		}
		if cpTampered.Members[taskID].Blocked == nil || cpTampered.Members[taskID].DeliveryCommit != "" || cpTampered.Members[taskID].DispatchSeq != 0 {
			t.Fatalf("expected tampered completed receipt blocked without advancing checkpoint, got %+v", cpTampered.Members[taskID])
		}

		goodReceiptRaw, _ := json.Marshal(*dSettled.Completed)
		if err := tx.PutDocumentNoBump(taskID, dispatchPath(disp.Input.ID, "completed-1"), append(goodReceiptRaw, '\n')); err != nil {
			return err
		}
		if err := tx.putDispatchTx(dSettled); err != nil {
			return err
		}
		if err := tx.PutDocumentNoBump(taskID, dispatchPath(disp.Input.ID, "settlement"), []byte("{\"corrupt\":true}\n")); err != nil {
			return err
		}
		cpBadSettle, err := tx.ReconcileCoordinator(ctx, CoordinatorReconcile{
			GroupID:          groupID,
			ExpectedRevision: cpTampered.Revision,
			Authority:        cpTampered.Authority,
			Members: map[string]CoordinatorObservation{
				taskID: {Revision: sUnbound.Revision},
			},
		}, nil)
		if err != nil {
			return err
		}
		if cpBadSettle.Members[taskID].Blocked == nil || cpBadSettle.Members[taskID].DispatchSeq != 0 {
			t.Fatalf("expected corrupted settlement original blocked, got %+v", cpBadSettle.Members[taskID])
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
}

func TestSQLiteSelfExecutedGroupRedeliveryInSameCycleUsesGitVerifier(t *testing.T) {
	ctx := t.Context()
	store, err := OpenMemory()
	if err != nil {
		t.Fatalf("OpenMemory: %v", err)
	}
	defer store.Close()

	now := time.Date(2026, 12, 15, 18, 0, 0, 0, time.UTC)
	store.WithClock(func() time.Time { return now })

	groupID := "20261215-self-exec-group"
	taskID := "20261215-self-exec-task"
	shaA := strings.Repeat("a", 40)
	shaB := strings.Repeat("b", 40)
	shaC := strings.Repeat("c", 40)

	err = store.Write(ctx, func(tx *Tx) error {
		if err := tx.PutTaskRaw(taskID, "todo", 1, "op-1", true, testCardSpec("Self Executed", groupID), "null"); err != nil {
			return err
		}
		cp, err := tx.ClaimCoordinator(CoordinatorClaim{
			GroupID: groupID,
			Owner:   "self-agent",
			Token:   "tok-se",
			Basis:   "claim",
			Members: []string{taskID},
		})
		if err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskID, "working", MoveOptions{Owner: "self-agent"}); err != nil {
			return err
		}
		if _, err := tx.RecordExecutionBranch(taskID, "kander-task/p/se/g1"); err != nil {
			return err
		}
		sRev1, err := tx.MoveTask(taskID, "review", MoveOptions{})
		if err != nil {
			return err
		}

		var verified []string
		verify := func(_ context.Context, facts CoordinatorGitFacts) error {
			if facts.Delivery == nil {
				return coordinatorError("missing delivery")
			}
			verified = append(verified, facts.Delivery.Commit)
			if facts.Delivery.Commit == shaC {
				return coordinatorError("git rejected shaC")
			}
			return nil
		}

		cp1, err := tx.ReconcileCoordinator(ctx, CoordinatorReconcile{
			GroupID:          groupID,
			ExpectedRevision: cp.Revision,
			Authority:        cp.Authority,
			Members: map[string]CoordinatorObservation{
				taskID: {Revision: sRev1.Revision, DeliveryCommit: shaA},
			},
		}, verify)
		if err != nil {
			return err
		}
		if cp1.Members[taskID].Blocked != nil || cp1.Members[taskID].DeliveryCommit != shaA {
			t.Fatalf("expected first unbound delivery A recorded, got %+v", cp1.Members[taskID])
		}

		if _, err := tx.MoveTask(taskID, "working", MoveOptions{}); err != nil {
			return err
		}
		sRev2, err := tx.MoveTask(taskID, "review", MoveOptions{})
		if err != nil {
			return err
		}
		cp2, err := tx.ReconcileCoordinator(ctx, CoordinatorReconcile{
			GroupID:          groupID,
			ExpectedRevision: cp1.Revision,
			Authority:        cp1.Authority,
			Members: map[string]CoordinatorObservation{
				taskID: {Revision: sRev2.Revision, DeliveryCommit: shaB},
			},
		}, verify)
		if err != nil {
			return err
		}
		if cp2.Members[taskID].Blocked != nil || cp2.Members[taskID].DeliveryCommit != shaB {
			t.Fatalf("expected same-cycle unbound redelivery B verified and recorded, got %+v", cp2.Members[taskID])
		}

		cp3, err := tx.ReconcileCoordinator(ctx, CoordinatorReconcile{
			GroupID:          groupID,
			ExpectedRevision: cp2.Revision,
			Authority:        cp2.Authority,
			Members: map[string]CoordinatorObservation{
				taskID: {Revision: sRev2.Revision, DeliveryCommit: shaC},
			},
		}, verify)
		if err != nil {
			return err
		}
		if cp3.Members[taskID].Blocked == nil || cp3.Members[taskID].DeliveryCommit != shaB {
			t.Fatalf("expected rejected redelivery C blocked while keeping B, got %+v", cp3.Members[taskID])
		}
		if len(verified) != 3 || verified[0] != shaA || verified[1] != shaB || verified[2] != shaC {
			t.Fatalf("expected Git verifier invoked for A, B, C, got %v", verified)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
}
