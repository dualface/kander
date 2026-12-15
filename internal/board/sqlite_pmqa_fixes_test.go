package board

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile %s: %v", path, err)
	}
}

func TestSQLiteReviewClosureDoneGateAndIdempotentPublish(t *testing.T) {
	ctx := t.Context()
	store, err := OpenMemory()
	if err != nil {
		t.Fatalf("OpenMemory: %v", err)
	}
	defer store.Close()

	now := time.Date(2026, 12, 15, 14, 0, 0, 0, time.UTC)
	store.WithClock(func() time.Time { return now })

	taskID := "20261215-review-gate-task"
	baseSHA := strings.Repeat("1", 40)
	targetSHA := strings.Repeat("2", 40)
	cleanReport := []byte("```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```\n")

	err = store.Write(ctx, func(tx *Tx) error {
		spec := testCardSpec("Review Gate", "")
		spec = strings.Replace(spec, "## SUMMARY", "## SUMMARY\n\nReady for done.", 1)
		if err := tx.PutTaskRaw(taskID, "working", 1, "op-1", true, spec, "null"); err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskID, "done", MoveOptions{Result: "completed"}); err == nil {
			t.Fatal("expected done without plan to fail")
		}
		snapAfterRefusal, err := tx.Snapshot(taskID)
		if err != nil || snapAfterRefusal.Entry.State != "working" || snapAfterRefusal.Revision != 1 {
			t.Fatalf("card mutated on done refusal: state=%s rev=%d err=%v", snapAfterRefusal.Entry.State, snapAfterRefusal.Revision, err)
		}

		plan := ReviewPlan{
			Schema:  1,
			PlanID:  "rg-plan-1",
			Author:  "coord",
			Basis:   "gate test",
			CWD:     "/repo",
			TaskIDs: []string{taskID},
			Batches: []ReviewPlanBatch{{
				BatchID:      "rg-b1",
				TaskIDs:      []string{taskID},
				Base:         baseSHA,
				TargetCommit: targetSHA,
				Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"},
			}},
		}
		if _, err := tx.CreateReviewPlan(plan, nil); err != nil {
			return err
		}

		if _, err := tx.CloseReviewBatch(ReviewCloseRequest{
			BatchID:          "rg-b1",
			ExpectedRevision: 1,
			Author:           "coord",
		}, ReviewGitEvidence{CWD: "/repo", Head: targetSHA, VerifiedAt: now.Format(time.RFC3339Nano)}); err == nil {
			t.Fatal("expected CloseReviewBatch without role conclusion and view_hash to fail")
		}

		run, _, err := tx.PrepareReviewRun(ReviewInput{
			RunID:          "rg-run-1",
			BatchID:        "rg-b1",
			TaskIDs:        []string{taskID},
			Role:           "PMQA",
			ReportLanguage: "en",
			Base:           baseSHA,
			Commit:         targetSHA,
		}, map[string][]byte{"prompt.txt": []byte("prompt")}, "2.0.0")
		if err != nil {
			return err
		}
		run.ExecutionStatus = "ok"
		if _, err := tx.FinalizeReviewRun(run, cleanReport, nil); err != nil {
			return err
		}

		if _, err := tx.PublishReviewRun("rg-run-1"); err != nil {
			return err
		}
		snapFirst, err := tx.Snapshot(taskID)
		if err != nil {
			return err
		}
		indexesFirst, err := ParseReviewIndexes(snapFirst.Text)
		if err != nil || len(indexesFirst) != 1 {
			t.Fatalf("expected 1 review index after first publish, got %d err=%v", len(indexesFirst), err)
		}

		if _, err := tx.PublishReviewRun("rg-run-1"); err != nil {
			t.Fatalf("idempotent second PublishReviewRun failed: %v", err)
		}
		snapSecond, err := tx.Snapshot(taskID)
		if err != nil {
			return err
		}
		if snapSecond.Revision != snapFirst.Revision || snapSecond.Text != snapFirst.Text {
			t.Fatalf("second PublishReviewRun mutated card: rev %d->%d", snapFirst.Revision, snapSecond.Revision)
		}

		if _, err := tx.MoveTask(taskID, "done", MoveOptions{Result: "completed"}); err == nil {
			t.Fatal("expected done with open batch to fail")
		}
		snapStillWorking, err := tx.Snapshot(taskID)
		if err != nil || snapStillWorking.Entry.State != "working" || snapStillWorking.Revision != snapFirst.Revision {
			t.Fatalf("card mutated on open-batch done refusal: state=%s rev=%d", snapStillWorking.Entry.State, snapStillWorking.Revision)
		}

		v, err := tx.AggregateReviewBatch("rg-b1")
		if err != nil {
			return err
		}
		closeReq := ReviewCloseRequest{
			BatchID:          "rg-b1",
			ExpectedRevision: 1,
			ViewHash:         ReviewViewDigest(v),
			Author:           "coord",
			Roles: map[string]ReviewRoleConclusion{
				"PMQA": {RunID: "rg-run-1", PassedAt: targetSHA, Basis: "verified"},
			},
		}
		edges, _, err := ReviewClosureEdges(v, closeReq)
		if err != nil {
			return err
		}
		closure, err := tx.CloseReviewBatch(closeReq, ReviewGitEvidence{
			CWD:        "/repo",
			Head:       targetSHA,
			VerifiedAt: now.Format(time.RFC3339Nano),
			Edges:      edges,
		})
		if err != nil {
			return err
		}
		if closure.RoleStatuses["PMQA"] != "PASS" || len(closure.View.Runs) != 1 {
			t.Fatalf("unexpected closure: %+v", closure)
		}
		if _, found, err := tx.ReadDocument(taskID, "reviews/batches/rg-b1/disposition.json"); err != nil || !found {
			t.Fatalf("expected card disposition.json copy, found=%v err=%v", found, err)
		}
		if _, err := tx.MoveTask(taskID, "done", MoveOptions{Result: "completed"}); err == nil {
			t.Fatal("expected done with unsealed plan to fail")
		}
		if _, err := tx.ExtendReviewPlan(ReviewPlanExtension{
			PlanID:           "rg-plan-1",
			ExpectedRevision: 1,
			Author:           "coord",
			Basis:            "seal",
			Seal:             true,
		}, nil); err != nil {
			return err
		}
		doneSnap, err := tx.MoveTask(taskID, "done", MoveOptions{Result: "completed"})
		if err != nil {
			return err
		}
		if doneSnap.Entry.State != "done" {
			t.Fatalf("expected done state, got %s", doneSnap.Entry.State)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
}

func TestSQLiteDispatchEvidenceTakeoverAdoptAndCoordinator(t *testing.T) {
	ctx := t.Context()
	store, err := OpenMemory()
	if err != nil {
		t.Fatalf("OpenMemory: %v", err)
	}
	defer store.Close()

	now := time.Date(2026, 12, 15, 14, 30, 0, 0, time.UTC)
	store.WithClock(func() time.Time { return now })

	groupID := "20261215-strict-coord-group"
	taskID := "20261215-strict-member-task"
	baseSHA := strings.Repeat("a", 40)
	targetSHA := strings.Repeat("b", 40)
	fixSHA := strings.Repeat("c", 40)
	findingReport := []byte("```kander-findings\n{\"FINDINGS\":[{\"id\":\"PMQA-01\",\"tier\":\"blocking\",\"text\":\"Fix bug\",\"evidence\":\"file.go:1\"}],\"NON_BLOCKING\":[]}\n```\n")

	err = store.Write(ctx, func(tx *Tx) error {
		spec := testCardSpec("Strict Member", groupID)
		spec = strings.Replace(spec, "## SUMMARY", "## SUMMARY\n\nSummary ready.", 1)
		if err := tx.PutTaskRaw(taskID, "todo", 1, "op-1", true, spec, "null"); err != nil {
			return err
		}

		cp, err := tx.ClaimCoordinator(CoordinatorClaim{
			GroupID: groupID,
			Owner:   "coord",
			Token:   "tok-strict",
			Basis:   "claim",
			Members: []string{taskID},
		})
		if err != nil {
			return err
		}

		startSnap, startRec, err := tx.BeginTaskStart(taskID, TaskStartInput{
			Owner:   "agent-1",
			Session: "sess-1",
			Window:  "win-1",
		})
		if err != nil {
			return err
		}
		if startRec.Status != ExecutionPending {
			t.Fatalf("expected pending start, got %s", startRec.Status)
		}
		startFence := ExecutionFence{RecordID: startRec.ID, Cycle: startRec.Cycle, launcher: true}

		if _, err := tx.RecordExecutionBranch(taskID, "kander-task/p/m1/g1"); err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskID, "review", MoveOptions{}); err != nil {
			return err
		}
		if _, err := tx.PrepareDispatch(DispatchInput{
			ID:      "disp-unfinished",
			TaskID:  taskID,
			Kind:    "sync",
			Message: "blocked by unfinished start",
			Base:    baseSHA,
		}); err == nil {
			t.Fatal("expected PrepareDispatch on unfinished start to fail")
		}

		if _, _, _, err := tx.BeginTakeover(taskID, TakeoverInput{
			Owner:   "agent-2",
			Session: "sess-2",
			Window:  "win-2",
		}, startFence); err == nil {
			t.Fatal("expected BeginTakeover on unfinished start without decision to fail")
		}

		if _, _, err := tx.AdoptExecution(startSnap, "user approved adoption", ExecutionFence{RecordID: "wrong-fence", Cycle: startRec.Cycle}); err == nil {
			t.Fatal("expected AdoptExecution with wrong fence to fail")
		}

		revBeforeAdopt, err := tx.Snapshot(taskID)
		if err != nil {
			return err
		}
		adoptedSnap, adoptedRec, err := tx.AdoptExecution(revBeforeAdopt, "user approved adoption", startFence)
		if err != nil {
			return err
		}
		if adoptedRec.ID != startRec.ID || adoptedRec.Status != ExecutionRunning || adoptedSnap.Revision != revBeforeAdopt.Revision {
			t.Fatalf("unexpected adopt result: rec=%+v rev %d->%d", adoptedRec, revBeforeAdopt.Revision, adoptedSnap.Revision)
		}

		takenSnap, takenRec, takenFence, err := tx.BeginTakeover(taskID, TakeoverInput{
			Owner:    "agent-2",
			Session:  "sess-2",
			Window:   "win-2",
			Decision: "user takeover",
		}, ExecutionFence{RecordID: adoptedRec.ID, Cycle: adoptedRec.Cycle})
		if err != nil {
			return err
		}
		if takenRec.Kind != ExecutionTakeover || takenRec.Status != ExecutionPending || takenRec.PreviousID != adoptedRec.ID || takenFence.RecordID != takenRec.ID {
			t.Fatalf("unexpected takeover record: rec=%+v fence=%+v", takenRec, takenFence)
		}
		if _, found, err := tx.ReadGroupDocument(taskStartGroup, taskID+"/"+adoptedRec.ID+"/handed-off.json"); err != nil || !found {
			t.Fatalf("expected retired handed-off.json for %s, found=%v err=%v", adoptedRec.ID, found, err)
		}
		if _, err := tx.ConfirmTaskStart(taskID, takenRec.ID, "win-2", nil); err != nil {
			return err
		}

		if _, err := tx.RecordExecutionBranch(taskID, "kander-task/p/m1/g1"); err != nil {
			return err
		}
		curSnap, err := tx.Snapshot(taskID)
		if err != nil {
			return err
		}
		_ = takenSnap

		if cpBlocked, err := tx.ReconcileCoordinator(ctx, CoordinatorReconcile{
			GroupID:          groupID,
			ExpectedRevision: cp.Revision,
			Authority:        cp.Authority,
			Members: map[string]CoordinatorObservation{
				taskID: {Revision: curSnap.Revision, DeliveryCommit: targetSHA},
			},
		}, nil); err != nil {
			return err
		} else if len(cpBlocked.BlockedMembers()) != 1 {
			t.Fatalf("expected member blocked when delivery has no Git verifier, got %+v", cpBlocked.Members[taskID])
		} else {
			cp = cpBlocked
		}

		if _, err := tx.RecoverCoordinator(CoordinatorRecover{
			GroupID:          groupID,
			Member:           taskID,
			ExpectedRevision: cp.Revision,
			ExpectedEpoch:    cp.Authority.Epoch,
			Decision:         "user reset",
			Reason:           "reset active member",
		}, curSnap.Revision+99); err == nil {
			t.Fatal("expected RecoverCoordinator with wrong observed revision to fail")
		}

		cpReset, err := tx.RecoverCoordinator(CoordinatorRecover{
			GroupID:          groupID,
			Member:           taskID,
			ExpectedRevision: cp.Revision,
			ExpectedEpoch:    cp.Authority.Epoch,
			Decision:         "user reset",
			Reason:           "reset active member",
		}, curSnap.Revision)
		if err != nil {
			return err
		}
		if cpReset.Members[taskID].Confirmed != nil || cpReset.Members[taskID].State != "working" || len(cpReset.Recoveries) != 1 || cpReset.Recoveries[0].Mode != RecoverReset {
			t.Fatalf("expected active member recovery to use reset mode, got member=%+v rec=%+v", cpReset.Members[taskID], cpReset.Recoveries)
		}
		cp = cpReset

		if _, err := tx.RecordExecutionBranch(taskID, "kander-task/p/m1/g1"); err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskID, "review", MoveOptions{}); err != nil {
			return err
		}
		plan := ReviewPlan{
			Schema:  1,
			PlanID:  "sc-plan-1",
			Author:  "coord",
			Basis:   "fix dispatch",
			CWD:     "/repo",
			TaskIDs: []string{taskID},
			Batches: []ReviewPlanBatch{{
				BatchID:      "sc-b1",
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
			RunID:          "sc-run-1",
			BatchID:        "sc-b1",
			TaskIDs:        []string{taskID},
			TaskGroup:      groupID,
			Role:           "PMQA",
			ReportLanguage: "en",
			Base:           baseSHA,
			Commit:         targetSHA,
		}, map[string][]byte{"prompt.txt": []byte("p")}, "2.0.0")
		if err != nil {
			return err
		}
		run.ExecutionStatus = "ok"
		if _, err := tx.FinalizeReviewRun(run, findingReport, nil); err != nil {
			return err
		}
		if _, err := tx.PublishReviewRun("sc-run-1"); err != nil {
			return err
		}
		if err := tx.AssignReviewFindings(ReviewAssignment{
			RunID:   "sc-run-1",
			BatchID: "sc-b1",
			Author:  "coord",
			Basis:   "assign",
			Items:   map[string][]string{"PMQA-01": {taskID}},
		}); err != nil {
			return err
		}

		fixIn := DispatchInput{
			ID:      "disp-fix-1",
			TaskID:  taskID,
			Kind:    "fix",
			Message: "Fix PMQA-01",
			Base:    targetSHA,
			Evidence: DispatchEvidence{
				Fix: &DispatchFixBinding{
					BatchID:  "sc-b1",
					Findings: []DispatchFindingReference{{FindingRef: FindingRef{RunID: "sc-run-1", FindingID: "PMQA-01"}}},
				},
			},
		}
		d1, err := tx.PrepareDispatch(fixIn)
		if err != nil {
			return err
		}
		if d1.Input.Evidence.Fix.Findings[0].Section != "FINDINGS" {
			t.Fatalf("expected Section stamped as FINDINGS, got %+v", d1.Input.Evidence.Fix)
		}
		dRetry, err := tx.PrepareDispatch(fixIn)
		if err != nil || dRetry.Input.ID != d1.Input.ID || dRetry.Authorization != d1.Authorization {
			t.Fatalf("expected idempotent retry, got %+v err=%v", dRetry, err)
		}
		if _, err := tx.MoveTask(taskID, "working", MoveOptions{Authorization: d1.Authorization}); err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskID, "review", MoveOptions{Authorization: d1.Authorization, DeliveryCommit: fixSHA}); err != nil {
			return err
		}
		sAfterFix, err := tx.Snapshot(taskID)
		if err != nil {
			return err
		}
		cpOK, err := tx.ReconcileCoordinator(ctx, CoordinatorReconcile{
			GroupID:          groupID,
			ExpectedRevision: cp.Revision,
			Authority:        cp.Authority,
			Members: map[string]CoordinatorObservation{
				taskID: {
					Revision:       sAfterFix.Revision,
					DispatchID:     d1.Input.ID,
					Epoch:          d1.Authorization.Epoch,
					Base:           d1.Input.Base,
					DeliveryCommit: fixSHA,
				},
			},
		}, nil)
		if err != nil {
			return err
		}
		if cpOK.Members[taskID].DeliveryCommit != fixSHA || cpOK.Members[taskID].Blocked != nil {
			t.Fatalf("expected verified bound dispatch reconcile, member=%+v", cpOK.Members[taskID])
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
}

func TestSQLitePrunePreservesActiveGroupReviewEvidence(t *testing.T) {
	ctx := t.Context()
	store, err := OpenMemory()
	if err != nil {
		t.Fatalf("OpenMemory: %v", err)
	}
	defer store.Close()

	groupID := "20261215-prune-group"
	memberA := "20261215-prune-a-task"
	memberB := "20261215-prune-b-task"
	baseSHA := strings.Repeat("a", 40)
	targetSHA := strings.Repeat("b", 40)
	cleanReport := []byte("```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```\n")

	err = store.Write(ctx, func(tx *Tx) error {
		if err := tx.PutTaskRaw(memberA, "working", 1, "op-a", true, testCardSpec("Member A", groupID), "null"); err != nil {
			return err
		}
		if err := tx.PutTaskRaw(memberB, "working", 1, "op-b", true, testCardSpec("Member B", groupID), "null"); err != nil {
			return err
		}
		plan := ReviewPlan{
			Schema:  1,
			PlanID:  "pr-plan-1",
			Author:  "coord",
			Basis:   "shared",
			CWD:     "/repo",
			TaskIDs: []string{memberA, memberB},
			Batches: []ReviewPlanBatch{{
				BatchID:      "pr-b1",
				TaskIDs:      []string{memberA, memberB},
				Base:         baseSHA,
				TargetCommit: targetSHA,
				Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"},
			}},
		}
		if _, err := tx.CreateReviewPlan(plan, nil); err != nil {
			return err
		}
		run, _, err := tx.PrepareReviewRun(ReviewInput{
			RunID:          "pr-run-1",
			BatchID:        "pr-b1",
			TaskIDs:        []string{memberA, memberB},
			Role:           "PMQA",
			ReportLanguage: "en",
			Base:           baseSHA,
			Commit:         targetSHA,
		}, map[string][]byte{"prompt.txt": []byte("p")}, "2.0.0")
		if err != nil {
			return err
		}
		run.ExecutionStatus = "ok"
		if _, err := tx.FinalizeReviewRun(run, cleanReport, nil); err != nil {
			return err
		}
		if _, err := tx.PublishReviewRun("pr-run-1"); err != nil {
			return err
		}
		if _, err := tx.MoveTask(memberA, "archived", MoveOptions{Result: "cancelled", Decision: "user-dec-1", Reason: "member cancelled"}); err != nil {
			return err
		}
		if _, err := tx.PruneArchived(); err != nil {
			return err
		}
		if _, found, err := tx.ReadDocument(memberA, "reviews/pr-run-1/report.md"); err != nil || !found {
			t.Fatalf("expected memberA shared review copy preserved while memberB is active, found=%v err=%v", found, err)
		}
		if _, found, err := tx.ReadDocument(memberA, "reviews/plan.json"); err != nil || !found {
			t.Fatalf("expected memberA plan.json preserved while memberB is active, found=%v err=%v", found, err)
		}
		if _, err := tx.MoveTask(memberB, "archived", MoveOptions{Result: "cancelled", Decision: "user-dec-2", Reason: "member cancelled"}); err != nil {
			return err
		}
		rep, err := tx.PruneArchived()
		if err != nil {
			return err
		}
		if !slices.Contains(rep.Tasks, memberA) || !slices.Contains(rep.Tasks, memberB) {
			t.Fatalf("expected both members pruned once group settled, got %+v", rep)
		}
		if _, found, err := tx.ReadDocument(memberA, "reviews/pr-run-1/report.md"); err != nil || found {
			t.Fatalf("expected memberA review copy deleted after group settled, found=%v err=%v", found, err)
		}
		if _, found, err := tx.ReadGroupDocument(pruneControlGroup, "receipts/"+memberA+".json"); err != nil || !found {
			t.Fatalf("expected prune receipt for %s, found=%v err=%v", memberA, found, err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
}

func TestSQLiteV2BetaControlImportDispatchAndDefaultedSingleFile(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	now := time.Date(2026, 12, 15, 15, 0, 0, 0, time.UTC)

	singleID := "20261215-single-nosize-task"
	singleSpec := "# Single Legacy\n\n- TYPE: Chore\n- LANGUAGE: en\n- CREATED_AT: 2026-12-15 10:00\n\n## GOAL\n\nLegacy single file.\n"
	writeFile(t, filepath.Join(dir, "todo", singleID+".md"), singleSpec)

	dirID := "20261215-v2beta-card-task"
	groupID := "20261215-v2beta-group"
	writeFile(t, filepath.Join(dir, "review", dirID, "spec.md"), testCardSpec("V2 Beta Card", groupID))

	dispIn := DispatchInput{
		ID:        "disp-v1-inflight",
		TaskID:    dirID,
		Kind:      "sync",
		Message:   "in flight",
		Base:      strings.Repeat("d", 40),
		CreatedAt: now,
		ConfirmBy: now.Add(2 * time.Minute),
	}
	acceptedRcpt := DispatchReceipt{At: now.Add(time.Second), CardRevision: 2, State: "working"}
	dispObj := Dispatch{
		Schema:        dispatchSchema,
		Input:         dispIn,
		Cycle:         "cycle-1",
		MessageHash:   messageHash(dispIn.Message),
		Authorization: ExecutionAuthorization{DispatchID: dispIn.ID, Epoch: 1},
		Revision:      2,
		State:         DispatchAccepted,
		Accepted:      &acceptedRcpt,
	}
	regRaw, _ := json.Marshal(dispIn)
	stateRaw, _ := json.Marshal(dispObj)
	acceptedRaw, _ := json.Marshal(acceptedRcpt)
	writeFile(t, filepath.Join(dir, ".kander", "groups", dispatchRegistry, dispIn.ID+".json"), string(regRaw))
	writeFile(t, filepath.Join(dir, "review", dirID, "dispatches", dispIn.ID, "state.json"), string(stateRaw))
	writeFile(t, filepath.Join(dir, "review", dirID, "dispatches", dispIn.ID, "intent.json"), string(stateRaw))
	writeFile(t, filepath.Join(dir, "review", dirID, "dispatches", dispIn.ID, "accepted-1.json"), string(acceptedRaw))

	claimRaw := `{"task_id":"` + dirID + `","client_id":"c-1","execution_id":"x-1","owner":"agent-1","generation":2,"status":"active","expires_at":"2026-12-15T16:00:00Z","renewed_at":"2026-12-15T15:00:00Z"}`
	gClaimRaw := `{"task_id":"` + groupID + `","client_id":"c-1","execution_id":"gx-1","owner":"coord","generation":1,"status":"active","expires_at":"2026-12-15T16:00:00Z","renewed_at":"2026-12-15T15:00:00Z"}`
	orderRaw := `{"id":"ord-1","project_id":"p-1","task_id":"` + dirID + `","target_client_id":"c-2","target_host":"h-2","requester_client_id":"c-1","state":"pending","created_at":"2026-12-15T15:00:00Z","updated_at":"2026-12-15T15:00:00Z"}`
	rcptRaw := `{"schema":1,"key":"idem-1","operation":"move","digest":"abc","status":"done","http":200,"body":{"ok":true},"created_at":"2026-12-15T15:00:00Z"}`
	liveHash := strings.Repeat("f", 64)
	liveRcptRaw := `{"schema":1,"key":"live-k-1","operation":"observe","digest":"def","status":"done","http":200,"body":{"ok":true},"created_at":"2026-12-15T15:00:00Z"}`
	outboxRaw := `{"seq":1,"op_id":"op-ob-1","events":[]}`
	actRaw := `{"schema":1,"activated_at":"2026-12-15 15:00"}`
	reqRaw := `{"id":"req-1","task_id":"` + dirID + `"}`
	pubHash := strings.Repeat("a", 64)
	clientHash := strings.Repeat("b", 64)
	digestHash := strings.Repeat("c", 64)
	targetID := "i-" + strings.Repeat("d", 64)
	pubSubject := pubHash + "/" + clientHash + "/" + digestHash
	intSubject := targetID + "/" + digestHash + "/" + groupID + "/" + clientHash + "/1"

	writeFile(t, filepath.Join(dir, ".kander", "groups", ServiceControlGroup, "claims", dirID+".json"), claimRaw)
	writeFile(t, filepath.Join(dir, ".kander", "groups", ServiceControlGroup, "group-claims", groupID+".json"), gClaimRaw)
	writeFile(t, filepath.Join(dir, ".kander", "groups", ServiceControlGroup, "start-orders", "ord-1.json"), orderRaw)
	writeFile(t, filepath.Join(dir, ".kander", "groups", ServiceControlGroup, "receipts", "idem-1.json"), rcptRaw)
	writeFile(t, filepath.Join(dir, ".kander", "groups", ServiceControlGroup, "receipts", "live", liveHash+".json"), liveRcptRaw)
	writeFile(t, filepath.Join(dir, ".kander", "groups", ServiceControlGroup, "outbox", "000001-op-ob-1.json"), outboxRaw)
	writeFile(t, filepath.Join(dir, ".kander", "groups", ServiceControlGroup, "publication-rosters", pubHash, clientHash, digestHash, "parts", "0.json"), `{"count":1,"index":0}`)
	writeFile(t, filepath.Join(dir, ".kander", "groups", ServiceControlGroup, "integration-rosters", targetID, digestHash, groupID, clientHash, "1", "head.json"), `{"Count":1}`)
	writeFile(t, filepath.Join(dir, ".kander", "groups", ServiceControlGroup, "integration-rosters", targetID, digestHash, groupID, clientHash, "1", "parts", "0.json"), `{"count":1,"index":0}`)
	writeFile(t, filepath.Join(dir, ".kander", "groups", ServiceControlGroup, "requests", dirID, "req-1.json"), reqRaw)
	writeFile(t, filepath.Join(dir, ".kander", "groups", ResidualControlGroup, "activation.json"), actRaw)

	snap, err := ReadV1Directory(ctx, dir, nil)
	if err != nil {
		t.Fatalf("ReadV1Directory with v2-beta control state failed: %v", err)
	}
	if !slices.Contains(snap.DefaultedSize, singleID) {
		t.Fatalf("expected single-file card %s in DefaultedSize, got %+v", singleID, snap.DefaultedSize)
	}

	store, err := OpenMemory()
	if err != nil {
		t.Fatalf("OpenMemory: %v", err)
	}
	defer store.Close()

	if err := store.Write(ctx, func(tx *Tx) error {
		_, err := tx.ApplyV1Snapshot(snap, false)
		return err
	}); err != nil {
		t.Fatalf("ApplyV1Snapshot: %v", err)
	}

	if err := store.Read(ctx, func(r *ReadTx) error {
		d, err := r.ReadDispatch(dirID, dispIn.ID)
		if err != nil || d.State != DispatchAccepted || d.Revision != 2 {
			t.Fatalf("ReadDispatch after import failed: d=%+v err=%v", d, err)
		}
		list, err := r.ListDispatches(dirID)
		if err != nil || len(list) != 1 {
			t.Fatalf("ListDispatches after import failed: %+v err=%v", list, err)
		}
		claim, found, err := r.GetClaim(dirID)
		if err != nil || !found || claim.Owner != "agent-1" || claim.Generation != 2 {
			t.Fatalf("GetClaim after import failed: found=%v claim=%+v err=%v", found, claim, err)
		}
		gc, found, err := r.GetGroupClaim(groupID)
		if err != nil || !found || gc.Owner != "coord" {
			t.Fatalf("GetGroupClaim after import failed: found=%v gc=%+v err=%v", found, gc, err)
		}
		ord, found, err := r.GetStartOrder("ord-1")
		if err != nil || !found || ord.TaskID != dirID || ord.Status != "pending" {
			t.Fatalf("GetStartOrder after import failed: found=%v ord=%+v err=%v", found, ord, err)
		}
		pendingOrders, err := r.ListStartOrders("pending", "")
		if err != nil || len(pendingOrders) != 1 || pendingOrders[0].OrderID != "ord-1" {
			t.Fatalf("ListStartOrders pending failed: %+v err=%v", pendingOrders, err)
		}
		rcpt, found, err := r.GetReceipt("idem-1")
		if err != nil || !found || rcpt.Operation != "move" || rcpt.IsLive {
			t.Fatalf("GetReceipt after import failed: found=%v rcpt=%+v err=%v", found, rcpt, err)
		}
		liveRcpt, found, err := r.GetReceipt("live/" + liveHash)
		if err != nil || !found || !liveRcpt.IsLive || liveRcpt.Operation != "observe" {
			t.Fatalf("GetReceipt live after import failed: found=%v rcpt=%+v err=%v", found, liveRcpt, err)
		}
		ob, err := r.ListOutbox(10)
		if err != nil || len(ob) != 1 || ob[0].OpID != "op-ob-1" {
			t.Fatalf("ListOutbox after import failed: %+v err=%v", ob, err)
		}
		pubParts, err := r.ListRosterParts("publication-rosters", pubSubject)
		if err != nil || len(pubParts) != 1 || pubParts[0].PartIndex != 0 {
			t.Fatalf("ListRosterParts publication-rosters failed: %+v err=%v", pubParts, err)
		}
		intParts, err := r.ListRosterParts("integration-rosters", intSubject)
		if err != nil || len(intParts) != 2 || intParts[0].PartIndex != RosterHeadPartIndex || intParts[1].PartIndex != 0 {
			t.Fatalf("ListRosterParts integration-rosters failed: %+v err=%v", intParts, err)
		}
		act, found, err := r.GetResidualActivation()
		if err != nil || !found || act.ActivatedAt == "" {
			t.Fatalf("GetResidualActivation after import failed: found=%v act=%+v err=%v", found, act, err)
		}
		if _, found, err := r.ReadGroupDocument(ServiceControlGroup, "requests/"+dirID+"/req-1.json"); err != nil || !found {
			t.Fatalf("non-promoted service-group request missing: found=%v err=%v", found, err)
		}
		return nil
	}); err != nil {
		t.Fatalf("Read after import: %v", err)
	}
}

func TestSQLiteExportRetryIsolationAndSpecialFilenameVFS(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "project #1%20v=2 test.sqlite")

	store, err := OpenStore(dbPath)
	if err != nil {
		t.Fatalf("OpenStore special filename: %v", err)
	}
	taskID := "20261215-export-retry-task"
	if err := store.Write(ctx, func(tx *Tx) error {
		return tx.PutTaskRaw(taskID, "todo", 1, "op-1", true, testCardSpec("Export Retry", ""), "null")
	}); err != nil {
		t.Fatalf("seed task: %v", err)
	}

	if err := WithReadOnlySnapshot(dbPath, func(r *ReadTx) error {
		row, found, err := r.GetTaskRow(taskID)
		if err != nil || !found || row.Summary.State != "todo" {
			t.Fatalf("VFS snapshot special filename failed: found=%v row=%+v err=%v", found, row, err)
		}
		return nil
	}); err != nil {
		t.Fatalf("WithReadOnlySnapshot WAL special filename: %v", err)
	}

	var hookCalls atomic.Int32
	prevHook := afterBoardSnapshotCallbackHook
	afterBoardSnapshotCallbackHook = func() {
		if hookCalls.Add(1) == 1 {
			_ = store.Write(ctx, func(tx *Tx) error {
				_, err := tx.MoveTask(taskID, "working", MoveOptions{Owner: "agent-retry"})
				return err
			})
		}
	}
	defer func() { afterBoardSnapshotCallbackHook = prevHook }()

	exported, err := ExportSnapshot(dbPath, nil, true)
	if err != nil {
		t.Fatalf("ExportSnapshot across retry: %v", err)
	}
	if hookCalls.Load() < 2 {
		t.Fatalf("expected export callback to execute at least twice across retry, got %d", hookCalls.Load())
	}
	if exported.Manifest.TaskCount != 1 || len(exported.TaskFiles) != 1 || exported.TaskFiles[0].Path != "working/"+taskID+"/spec.md" {
		t.Fatalf("export mixed attempts or wrong state: manifest=%+v files=%+v", exported.Manifest, exported.TaskFiles)
	}

	exportDir := filepath.Join(dir, "exported")
	if err := WriteExportSnapshot(exportDir, exported); err != nil {
		t.Fatalf("WriteExportSnapshot: %v", err)
	}
	if _, err := ReadV1Directory(ctx, exportDir, nil); err != nil {
		t.Fatalf("round-trip ReadV1Directory after retry export failed: %v", err)
	}

	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := WithReadOnlySnapshot(dbPath, func(r *ReadTx) error {
		row, found, err := r.GetTaskRow(taskID)
		if err != nil || !found || row.Summary.State != "working" {
			t.Fatalf("immutable snapshot special filename failed: found=%v row=%+v err=%v", found, row, err)
		}
		return nil
	}); err != nil {
		t.Fatalf("WithReadOnlySnapshot immutable special filename: %v", err)
	}
}

func TestSQLiteRosterQuotaEqualSizeReplacement(t *testing.T) {
	ctx := t.Context()
	store, err := OpenMemory()
	if err != nil {
		t.Fatalf("OpenMemory: %v", err)
	}
	defer store.Close()

	err = store.Write(ctx, func(tx *Tx) error {
		if err := tx.PutRosterPart("publication-rosters", "pub-a", RosterHeadPartIndex, []byte("1234")); err != nil {
			return err
		}
		if err := tx.PutRosterPart("publication-rosters", "pub-a", 0, []byte("123456")); err != nil {
			return err
		}
		dDeclaredOver, err := tx.CheckRosterWriteQuota("publication-rosters", "pub-new", 0, 5, 4, 1, 2, 20)
		if err != nil || dDeclaredOver.Allowed || dDeclaredOver.PartsInBound {
			t.Fatalf("expected first part declaring count > maxParts refused, got %+v err=%v", dDeclaredOver, err)
		}
		dReplace, err := tx.CheckRosterWriteQuota("publication-rosters", "pub-a", 0, 1, 6, 1, 1, 10)
		if err != nil || !dReplace.Allowed || !dReplace.PartsInBound || !dReplace.DirsInBound || !dReplace.BytesInBound {
			t.Fatalf("expected equal-size replacement at exact quota allowed, got %+v err=%v", dReplace, err)
		}
		if dReplace.Usage.ReplacedBytes != 6 || !dReplace.Usage.PartExists || !dReplace.Usage.TargetExists {
			t.Fatalf("unexpected usage facts: %+v", dReplace.Usage)
		}
		dOverBytes, err := tx.CheckRosterWriteQuota("publication-rosters", "pub-a", 0, 1, 7, 1, 1, 10)
		if err != nil || dOverBytes.Allowed || dOverBytes.BytesInBound {
			t.Fatalf("expected +1 byte replacement refused, got %+v err=%v", dOverBytes, err)
		}
		dOverParts, err := tx.CheckRosterWriteQuota("publication-rosters", "pub-a", 1, 2, 0, 1, 1, 10)
		if err != nil || dOverParts.Allowed || dOverParts.PartsInBound {
			t.Fatalf("expected new part over maxParts refused, got %+v err=%v", dOverParts, err)
		}
		dOverDirs, err := tx.CheckRosterWriteQuota("integration-rosters", "int-b", 0, 1, 0, 2, 1, 20)
		if err != nil || dOverDirs.Allowed || dOverDirs.DirsInBound {
			t.Fatalf("expected new dir over maxDirs refused, got %+v err=%v", dOverDirs, err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
}

const sqliteCrashChildEnv = "KANDER_SQLITE_CRASH_CHILD_DB"

func TestSQLiteSubprocessCrashRollback(t *testing.T) {
	if childDB := os.Getenv(sqliteCrashChildEnv); childDB != "" {
		store, err := OpenStore(childDB)
		if err != nil {
			fmt.Fprintf(os.Stderr, "child OpenStore: %v\n", err)
			os.Exit(2)
		}
		err = store.Write(context.Background(), func(tx *Tx) error {
			if err := tx.PutTaskRaw("20261215-crash-task", "working", 2, "op-uncommitted", true, testCardSpec("Uncommitted", ""), "null"); err != nil {
				return err
			}
			if err := tx.PutDocumentNoBump("20261215-crash-task", "notes/uncommitted.md", []byte("must roll back")); err != nil {
				return err
			}
			if _, err := tx.EnqueueOutbox("op-uncommitted", []byte(`{"uncommitted":true}`)); err != nil {
				return err
			}
			fmt.Println("READY_FOR_KILL")
			time.Sleep(time.Minute)
			return nil
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "child Write: %v\n", err)
			os.Exit(3)
		}
		os.Exit(0)
	}

	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "project.sqlite")
	store, err := OpenStore(dbPath)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	taskID := "20261215-crash-task"
	origSpec := testCardSpec("Original Committed", "")
	if err := store.Write(ctx, func(tx *Tx) error {
		if err := tx.PutTaskRaw(taskID, "todo", 1, "op-init", true, origSpec, "null"); err != nil {
			return err
		}
		_, err := tx.EnqueueOutbox("op-init", []byte(`{"committed":true}`))
		return err
	}); err != nil {
		t.Fatalf("seed committed state: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close before crash child: %v", err)
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestSQLiteSubprocessCrashRollback$")
	cmd.Env = append(os.Environ(), sqliteCrashChildEnv+"="+dbPath)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("Start crash child: %v", err)
	}
	scanner := bufio.NewScanner(stdout)
	ready := false
	for scanner.Scan() {
		if strings.TrimSpace(scanner.Text()) == "READY_FOR_KILL" {
			ready = true
			break
		}
	}
	if !ready {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal("crash child exited before signaling READY_FOR_KILL")
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("Kill crash child: %v", err)
	}
	_ = cmd.Wait()

	reopened, err := OpenStore(dbPath)
	if err != nil {
		t.Fatalf("reopen after crash: %v", err)
	}
	defer reopened.Close()

	if err := reopened.Read(ctx, func(r *ReadTx) error {
		snap, err := r.Snapshot(taskID)
		if err != nil {
			return err
		}
		if snap.Revision != 1 || snap.Entry.State != "todo" || snap.Text != origSpec {
			t.Fatalf("uncommitted task change survived crash: rev=%d state=%s", snap.Revision, snap.Entry.State)
		}
		if _, found, err := r.ReadDocument(taskID, "notes/uncommitted.md"); err != nil || found {
			t.Fatalf("uncommitted document survived crash: found=%v err=%v", found, err)
		}
		ob, err := r.ListOutbox(10)
		if err != nil || len(ob) != 1 || ob[0].OpID != "op-init" {
			t.Fatalf("uncommitted outbox entry survived crash: %+v err=%v", ob, err)
		}
		return nil
	}); err != nil {
		t.Fatalf("Read after crash: %v", err)
	}

	if err := reopened.Write(ctx, func(tx *Tx) error {
		return tx.PutTaskRaw(taskID, "working", 2, "op-after-crash", true, testCardSpec("After Recovery", ""), "null")
	}); err != nil {
		t.Fatalf("post-crash write failed: %v", err)
	}
}
