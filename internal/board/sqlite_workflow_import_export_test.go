package board

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSQLiteDomainWorkflowAndSingleTxCompaction(t *testing.T) {
	ctx := t.Context()
	store, err := OpenMemory()
	if err != nil {
		t.Fatalf("OpenMemory: %v", err)
	}
	defer store.Close()

	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	store.WithClock(func() time.Time { return now })

	var taskID string
	err = store.Write(ctx, func(tx *Tx) error {
		snap, err := tx.NewTask(NewTaskInput{
			Kind:      "feature",
			Slug:      "sqlite-flow",
			Title:     "SQLite Domain Flow",
			Language:  "en",
			Submitter: "alice",
			Assessment: &Assessment{
				Difficulty: "standard",
				Risk:       "low",
				Scale:      "S",
				Present:    true,
			},
		})
		if err != nil {
			return err
		}
		taskID = snap.Entry.TaskID

		if _, err := tx.Assign(taskID, "bob", &snap.Revision); err != nil {
			return err
		}
		if _, err := tx.SetDecisionMode(taskID, DecisionModeLeader); err != nil {
			return err
		}
		dec, err := tx.RecordDecision(taskID, DecisionHuman, DecisionInput{
			Question:   "Proceed?",
			Options:    []DecisionOption{{Key: "yes", Label: "Yes"}},
			Answer:     "yes",
			RecordedBy: "alice",
			Channel:    "cli",
		}, now)
		if err != nil {
			return err
		}
		if dec.ID == "" {
			t.Fatal("expected decision ID")
		}

		cur, err := tx.Snapshot(taskID)
		if err != nil {
			return err
		}
		readySpec := strings.ReplaceAll(cur.Text, Placeholder, "Ready content")
		readySpec = strings.Replace(readySpec, "## DISCUSSION", "## DISCUSSION\n\n- SELF_REVIEW: PASS", 1)
		if _, err := tx.UpdateDocument(taskID, UpdateOptions{
			Document:         "spec.md",
			Text:             readySpec,
			ExpectedRevision: cur.Revision,
		}); err != nil {
			return err
		}

		if _, err := tx.MoveTask(taskID, "todo", MoveOptions{}); err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskID, "working", MoveOptions{Owner: "agent-1"}); err != nil {
			return err
		}
		if _, err := tx.RecordResiduals(taskID, ResidualRecordInput{
			Items:      []ResidualInput{{Category: "follow-up", Text: "Cleanup legacy docs"}},
			RecordedBy: "agent-1",
		}, now); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatalf("workflow Write: %v", err)
	}

	err = store.Read(ctx, func(r *ReadTx) error {
		decs, err := r.Decisions(taskID)
		if err != nil || len(decs) != 1 || decs[0].Answer != "yes" {
			t.Fatalf("Decisions mismatch: %+v err=%v", decs, err)
		}
		items, err := r.ListResiduals(ResidualFilter{Task: taskID})
		if err != nil || len(items) != 1 || items[0].Category != "follow-up" {
			t.Fatalf("ListResiduals mismatch: %+v err=%v", items, err)
		}
		detail, err := r.ReadResidual(items[0].ItemID)
		if err != nil || detail.Item.Text != "Cleanup legacy docs" {
			t.Fatalf("ReadResidual mismatch: %+v err=%v", detail, err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("workflow Read: %v", err)
	}

	runOld := "run-old-1"
	runNew := "run-new-2"
	batchClosed := "batch-closed-1"
	oldTime := now.Add(-48 * time.Hour)

	err = store.Write(ctx, func(tx *Tx) error {
		cur, err := tx.Snapshot(taskID)
		if err != nil {
			return err
		}
		doneSpec := strings.Replace(cur.Text, "## SUMMARY", "## SUMMARY\n\nCompleted cleanly.", 1)
		if _, err := tx.UpdateDocument(taskID, UpdateOptions{
			Document:         "spec.md",
			Text:             doneSpec,
			ExpectedRevision: cur.Revision,
		}); err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskID, "done", MoveOptions{Result: "completed"}); err == nil {
			t.Fatal("expected MoveTask done without review plan to fail")
		}

		plan := ReviewPlan{
			Schema:  1,
			PlanID:  "plan-1",
			Author:  "agent-1",
			Basis:   "test",
			CWD:     "/repo",
			TaskIDs: []string{taskID},
			Batches: []ReviewPlanBatch{
				{
					BatchID:      batchClosed,
					TaskIDs:      []string{taskID},
					Base:         strings.Repeat("a", 40),
					TargetCommit: strings.Repeat("b", 40),
					Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"},
				},
			},
		}
		if _, err := tx.CreateReviewPlan(plan, nil); err != nil {
			return err
		}

		cleanReport := []byte("```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```\n")
		r1, _, err := tx.PrepareReviewRun(ReviewInput{
			RunID:          runOld,
			BatchID:        batchClosed,
			TaskIDs:        []string{taskID},
			Role:           "PMQA",
			ReportLanguage: "en",
			Base:           strings.Repeat("a", 40),
			Commit:         strings.Repeat("b", 40),
		}, map[string][]byte{"prompt.txt": []byte("big prompt 1")}, "2.0.0")
		if err != nil {
			return err
		}
		r1.ExecutionStatus = "ok"
		r1.FinishedAt = oldTime.Format(time.RFC3339Nano)
		r1, err = tx.FinalizeReviewRun(r1, cleanReport, map[string][]byte{"evidence.txt": []byte("large evidence 1")})
		if err != nil {
			return err
		}
		if _, err := tx.PublishReviewRun(runOld); err != nil {
			return err
		}

		r2, _, err := tx.PrepareReviewRun(ReviewInput{
			RunID:          runNew,
			BatchID:        batchClosed,
			PreviousRunID:  runOld,
			TaskIDs:        []string{taskID},
			Role:           "PMQA",
			ReportLanguage: "en",
			Base:           strings.Repeat("a", 40),
			Commit:         strings.Repeat("b", 40),
		}, map[string][]byte{"prompt.txt": []byte("big prompt 2")}, "2.0.0")
		if err != nil {
			return err
		}
		r2.ExecutionStatus = "ok"
		r2.FinishedAt = now.Format(time.RFC3339Nano)
		_, err = tx.FinalizeReviewRun(r2, cleanReport, map[string][]byte{"evidence.txt": []byte("large evidence 2")})
		if err != nil {
			return err
		}
		if _, err := tx.PublishReviewRun(runNew); err != nil {
			return err
		}
		v1, err := tx.AggregateReviewBatch(batchClosed)
		if err != nil {
			return err
		}
		req1 := ReviewCloseRequest{
			BatchID:          batchClosed,
			ExpectedRevision: 1,
			ViewHash:         ReviewViewDigest(v1),
			Author:           "agent-1",
			Roles: map[string]ReviewRoleConclusion{
				"PMQA": {RunID: runNew, PassedAt: strings.Repeat("b", 40), Basis: "zero findings"},
			},
		}
		edges1, _, err := ReviewClosureEdges(v1, req1)
		if err != nil {
			return err
		}
		if _, err := tx.CloseReviewBatch(req1, ReviewGitEvidence{
			CWD:        "/repo",
			Head:       strings.Repeat("b", 40),
			VerifiedAt: now.Format(time.RFC3339Nano),
			Edges:      edges1,
		}); err != nil {
			return err
		}
		if _, err := tx.ExtendReviewPlan(ReviewPlanExtension{
			PlanID:           "plan-1",
			ExpectedRevision: 1,
			Author:           "agent-1",
			Basis:            "seal plan",
			Seal:             true,
		}, nil); err != nil {
			return err
		}
		_, err = tx.MoveTask(taskID, "done", MoveOptions{Result: "completed"})
		return err
	})
	if err != nil {
		t.Fatalf("setup review compaction test: %v", err)
	}

	dryReport, err := store.CompactReviewRuns(ctx, CompactionOptions{
		OlderThan: 24 * time.Hour,
		Now:       now,
		DryRun:    true,
	})
	if err != nil {
		t.Fatalf("CompactReviewRuns dry-run: %v", err)
	}
	if len(dryReport.Runs) != 0 {
		t.Fatalf("expected predecessor %s blocked by unsettled successor %s, got compacted=%+v", runOld, runNew, dryReport.Runs)
	}
	var oldSkipped *SkippedRun
	for i := range dryReport.Skipped {
		if dryReport.Skipped[i].RunID == runOld {
			oldSkipped = &dryReport.Skipped[i]
		}
	}
	if oldSkipped == nil || !slices.Contains(oldSkipped.Conditions, CompactionSuccessor) {
		t.Fatalf("expected CompactionSuccessor skip for %s, got %+v", runOld, dryReport.Skipped)
	}

	now = now.Add(48 * time.Hour)
	err = nil
	if err != nil {
		t.Fatalf("close second batch: %v", err)
	}

	applied, err := store.CompactReviewRuns(ctx, CompactionOptions{
		OlderThan:     24 * time.Hour,
		Now:           now,
		KanderVersion: "2.0.0",
	})
	if err != nil {
		t.Fatalf("CompactReviewRuns apply: %v", err)
	}
	if len(applied.Runs) != 2 || applied.Files == 0 {
		t.Fatalf("expected 2 compacted runs, got %+v", applied)
	}

	err = store.Read(ctx, func(r *ReadTx) error {
		compacted, err := r.ReviewRunCompacted(runOld)
		if err != nil || !compacted {
			t.Fatalf("expected %s compacted=true, got %v err=%v", runOld, compacted, err)
		}
		if _, found, err := r.ReadDocument(taskID, "reviews/"+runOld+"/evidence.txt"); err != nil || found {
			t.Fatalf("expected evidence.txt removed, found=%v err=%v", found, err)
		}
		if data, found, err := r.ReadDocument(taskID, "reviews/"+runOld+"/report.md"); err != nil || !found || !strings.Contains(string(data), "FINDINGS") {
			t.Fatalf("expected report.md preserved, found=%v data=%q err=%v", found, string(data), err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("verify compacted state: %v", err)
	}
}

func TestV1DirectoryReaderAndExportRoundTrip(t *testing.T) {
	ctx := t.Context()
	v1Root := t.TempDir()
	for _, st := range States {
		if err := os.MkdirAll(filepath.Join(v1Root, st), 0o700); err != nil {
			t.Fatalf("mkdir state: %v", err)
		}
	}

	dirTask := "20261215-dir-card-task"
	dirSpecNoSize := strings.Replace(testCardSpec("Directory Card", "20261215-grp-group"), "- SIZE: small\n", "", 1)
	if err := os.MkdirAll(filepath.Join(v1Root, "todo", dirTask, "notes"), 0o700); err != nil {
		t.Fatalf("mkdir card: %v", err)
	}
	if err := os.WriteFile(filepath.Join(v1Root, "todo", dirTask, "spec.md"), []byte(dirSpecNoSize), 0o600); err != nil {
		t.Fatalf("write dir spec: %v", err)
	}
	if err := os.WriteFile(filepath.Join(v1Root, "todo", dirTask, "notes", "info.md"), []byte("attachment"), 0o600); err != nil {
		t.Fatalf("write attachment: %v", err)
	}
	if err := os.WriteFile(filepath.Join(v1Root, "todo", dirTask, ".spec.md.12345.999999999.tmp"), []byte("remnant"), 0o600); err != nil {
		t.Fatalf("write remnant: %v", err)
	}

	legacyTask := "20261215-legacy-file-task"
	if err := os.WriteFile(filepath.Join(v1Root, "backlog", legacyTask+".md"), []byte(testCardSpec("Legacy File Card", "")), 0o600); err != nil {
		t.Fatalf("write legacy card: %v", err)
	}

	if err := os.MkdirAll(filepath.Join(v1Root, ".kander", "versions"), 0o700); err != nil {
		t.Fatalf("mkdir versions: %v", err)
	}
	verBytes, _ := json.Marshal(versionRecord{Revision: 7, OperationID: "op-v1", ContractFrozen: true})
	if err := os.WriteFile(filepath.Join(v1Root, ".kander", "versions", dirTask+".json"), verBytes, 0o600); err != nil {
		t.Fatalf("write version: %v", err)
	}

	sum := sha256.Sum256([]byte("github://github.com/org/repo/issues/42"))
	issueHash := hex.EncodeToString(sum[:])
	issueDir := filepath.Join(v1Root, ".kander", "issue-results", "v1", issueHash)
	if err := os.MkdirAll(issueDir, 0o700); err != nil {
		t.Fatalf("mkdir issue-results: %v", err)
	}
	issuePayload := `{"schema_version":1,"source_key":"github://github.com/org/repo/issues/42","task_id":"` + dirTask + `","issue_id":100,"records":{}}`
	if err := os.WriteFile(filepath.Join(issueDir, "state.json"), []byte(issuePayload), 0o600); err != nil {
		t.Fatalf("write issue result state: %v", err)
	}

	if err := os.MkdirAll(filepath.Join(v1Root, "meta"), 0o700); err != nil {
		t.Fatalf("mkdir meta: %v", err)
	}
	if err := os.WriteFile(filepath.Join(v1Root, "meta", "ignored.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatalf("write meta: %v", err)
	}
	if err := os.WriteFile(filepath.Join(v1Root, "export-manifest.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	snap, err := ReadV1Directory(ctx, v1Root, nil)
	if err != nil {
		t.Fatalf("ReadV1Directory: %v", err)
	}
	if len(snap.Cards) != 2 {
		t.Fatalf("expected 2 cards, got %d", len(snap.Cards))
	}
	if len(snap.Remnants) != 1 || snap.Remnants[0].Target != "todo/"+dirTask+"/spec.md" {
		t.Fatalf("expected 1 atomic remnant, got %+v", snap.Remnants)
	}
	if !slices.Contains(snap.DefaultedSize, dirTask) {
		t.Fatalf("expected %s in DefaultedSize, got %v", dirTask, snap.DefaultedSize)
	}
	if snap.Cards[dirTask].Revision != 7 || !snap.Cards[dirTask].ContractFrozen {
		t.Fatalf("expected revision 7 frozen, got %+v", snap.Cards[dirTask])
	}
	if !snap.Cards[legacyTask].LegacyFile {
		t.Fatal("expected legacy file card flagged")
	}
	issueKey := ImportRecordKey{Kind: "issue-result", ID: issueHash}
	if !slices.Equal(snap.RecordOwners[issueKey], []string{dirTask}) {
		t.Fatalf("unexpected issue-result owners: %v", snap.RecordOwners[issueKey])
	}

	dbPath := filepath.Join(t.TempDir(), ProjectStoreFilename)
	store, err := OpenStore(dbPath)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	err = store.Write(ctx, func(tx *Tx) error {
		res, err := tx.ApplyV1Snapshot(snap, false)
		if err != nil {
			return err
		}
		if res.AddedTasks != 2 {
			t.Fatalf("expected 2 added tasks, got %+v", res)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("ApplyV1Snapshot: %v", err)
	}

	err = store.Read(ctx, func(r *ReadTx) error {
		raw, found, err := r.ReadGroupDocument(V1IssueResultsGroup, issueHash+"/state.json")
		if err != nil || !found || !strings.Contains(string(raw), dirTask) {
			t.Fatalf("expected v1 issue-result stored in %s, found=%v err=%v", V1IssueResultsGroup, found, err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("verify v1 issue-result: %v", err)
	}

	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	exported, err := ExportSnapshot(dbPath, nil, true)
	if err != nil {
		t.Fatalf("ExportSnapshot: %v", err)
	}
	if exported.Manifest.TaskCount != 2 || exported.Manifest.Digest == "" {
		t.Fatalf("unexpected export manifest: %+v", exported.Manifest)
	}
	exportDir := filepath.Join(t.TempDir(), "exported")
	if err := WriteExportSnapshot(exportDir, exported); err != nil {
		t.Fatalf("WriteExportSnapshot: %v", err)
	}
	roundTrip, err := ReadV1Directory(ctx, exportDir, nil)
	if err != nil {
		t.Fatalf("round-trip ReadV1Directory on export output: %v", err)
	}
	if len(roundTrip.Cards) != 2 {
		t.Fatalf("expected 2 round-trip cards, got %d", len(roundTrip.Cards))
	}
	if string(roundTrip.Cards[dirTask].Documents["notes/info.md"]) != "attachment" {
		t.Fatalf("expected attachment preserved in export->import round-trip")
	}

	pendingDir := filepath.Join(v1Root, ".kander", "operations", "pending")
	if err := os.MkdirAll(pendingDir, 0o700); err != nil {
		t.Fatalf("mkdir pending: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pendingDir, "op-1.json"), []byte(`{"phase":"prepared"}`), 0o600); err != nil {
		t.Fatalf("write pending op: %v", err)
	}
	if _, err := ReadV1Directory(ctx, v1Root, nil); err == nil {
		t.Fatal("expected ReadV1Directory to refuse pending operations")
	}
	if err := os.RemoveAll(pendingDir); err != nil {
		t.Fatalf("remove pending: %v", err)
	}

	if runtime.GOOS != "windows" {
		if err := os.Symlink(filepath.Join(v1Root, "export-manifest.json"), filepath.Join(v1Root, "todo", "bad-link")); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		if _, err := ReadV1Directory(ctx, v1Root, nil); err == nil {
			t.Fatal("expected ReadV1Directory to refuse symlinks")
		}
	}
}

func TestSQLiteExecutionDispatchAndCoordinatorFlow(t *testing.T) {
	ctx := t.Context()
	store, err := OpenMemory()
	if err != nil {
		t.Fatalf("OpenMemory: %v", err)
	}
	defer store.Close()

	groupID := "20261215-coord-group"
	taskA := "20261215-member-a-task"
	taskB := "20261215-member-b-task"

	err = store.Write(ctx, func(tx *Tx) error {
		if err := tx.PutTaskRaw(taskA, "todo", 1, "op-a", true, testCardSpec("Member A", groupID), "null"); err != nil {
			return err
		}
		if err := tx.PutTaskRaw(taskB, "backlog", 1, "op-b", false, testCardSpec("Member B", groupID), "null"); err != nil {
			return err
		}

		cp, err := tx.ClaimCoordinator(CoordinatorClaim{
			GroupID: groupID,
			Owner:   "coord-1",
			Token:   "tok-1",
			Basis:   "start group",
			Members: []string{taskA, taskB},
		})
		if err != nil {
			return err
		}
		if cp.Revision != 1 || cp.Authority.Epoch != 1 {
			t.Fatalf("unexpected checkpoint: %+v", cp)
		}

		if _, rec, err := tx.BeginTaskStart(taskA, TaskStartInput{Owner: "agent-a", Session: "sess-a", Window: "win-1"}); err != nil {
			return err
		} else if _, err := tx.ConfirmTaskStart(taskA, rec.ID, "win-1", nil); err != nil {
			return err
		}

		if _, err := tx.RecordExecutionBranch(taskA, "kander-task/p/a/g1"); err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskA, "review", MoveOptions{}); err != nil {
			return err
		}

		if _, err := tx.PrepareDispatch(DispatchInput{
			ID:      "disp-invalid",
			TaskID:  taskA,
			Kind:    "fix",
			Message: "Missing fix evidence",
			Base:    strings.Repeat("a", 40),
		}); err == nil {
			t.Fatal("expected PrepareDispatch fix without evidence.fix to fail")
		}

		disp, err := tx.PrepareDispatch(DispatchInput{
			ID:      "disp-1",
			TaskID:  taskA,
			Kind:    "sync",
			Message: "Sync review state",
			Base:    strings.Repeat("a", 40),
		})
		if err != nil {
			return err
		}
		disp, err = tx.BeginDispatchAttempt(taskA, disp.Input.ID, disp.Revision)
		if err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskA, "working", MoveOptions{Authorization: disp.Authorization}); err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskA, "review", MoveOptions{
			Authorization:  disp.Authorization,
			DeliveryCommit: strings.Repeat("b", 40),
		}); err != nil {
			return err
		}

		cp, err = tx.RemoveCoordinatorMember(CoordinatorRemoveMember{
			GroupID:          groupID,
			Member:           taskB,
			ExpectedRevision: cp.Revision,
			ExpectedEpoch:    cp.Authority.Epoch,
			Decision:         "user-dec-1",
			Reason:           "dropped from group",
		})
		if err != nil {
			return err
		}
		if _, stillThere := cp.Members[taskB]; stillThere {
			t.Fatal("expected removed member absent from checkpoint")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("execution/dispatch/coordinator Write: %v", err)
	}

	err = store.Read(ctx, func(r *ReadTx) error {
		d, err := r.ReadDispatch(taskA, "disp-1")
		if err != nil || d.State != DispatchCompleted {
			t.Fatalf("ReadDispatch mismatch: %+v err=%v", d, err)
		}
		cp, found, err := r.LookupCoordinatorCheckpoint(groupID)
		if err != nil || !found || len(cp.Removals) != 1 {
			t.Fatalf("LookupCoordinatorCheckpoint mismatch: found=%v cp=%+v err=%v", found, cp, err)
		}
		settled, err := r.GroupEvidenceSettled(groupID)
		if err != nil || settled {
			t.Fatalf("expected group not settled while member A is in review, settled=%v err=%v", settled, err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("execution/dispatch/coordinator Read: %v", err)
	}
}

func TestSQLiteReauthorizeAcceptedDispatchRequiresFreshStoppedExit(t *testing.T) {
	ctx := t.Context()
	store, err := OpenMemory()
	if err != nil {
		t.Fatalf("OpenMemory: %v", err)
	}
	defer store.Close()

	now := time.Now().UTC()

	groupID := "20261215-reauth-exit-group"
	taskID := "20261215-reauth-exit-task"
	baseSHA := strings.Repeat("9", 40)

	var dispID string
	var acceptedRev uint64
	var acceptedSnap Snapshot

	err = store.Write(ctx, func(tx *Tx) error {
		if err := tx.PutTaskRaw(taskID, "todo", 1, "op-1", true, testCardSpec("Reauthorize Exit Gate", groupID), "null"); err != nil {
			return err
		}
		_, rec, err := tx.BeginTaskStart(taskID, TaskStartInput{Owner: "agent-1", Session: "sess-1", Window: "win-1"})
		if err != nil {
			return err
		}
		if _, err := tx.ConfirmTaskStart(taskID, rec.ID, "win-1", nil); err != nil {
			return err
		}
		if _, err := tx.RecordExecutionBranch(taskID, "kander-task/p/re/g1"); err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskID, "review", MoveOptions{}); err != nil {
			return err
		}
		d1, err := tx.PrepareDispatch(DispatchInput{
			ID:      "disp-exit-gate-1",
			TaskID:  taskID,
			Kind:    "sync",
			Message: "sync exit gate",
			Base:    baseSHA,
		})
		if err != nil {
			return err
		}
		dispID = d1.Input.ID
		if _, err := tx.MoveTask(taskID, "working", MoveOptions{Authorization: d1.Authorization}); err != nil {
			return err
		}
		dAcc, err := tx.ReadDispatch(taskID, dispID)
		if err != nil {
			return err
		}
		acceptedRev = dAcc.Revision
		acceptedSnap, err = tx.Snapshot(taskID)
		return err
	})
	if err != nil {
		t.Fatalf("setup Write: %v", err)
	}

	now = time.Now().UTC()

	validExit := WrapUpExitEvidence{
		CardRevision: acceptedSnap.Revision,
		Owner:        MetadataFrom(acceptedSnap.Text, FieldOwner),
		Session:      MetadataFrom(acceptedSnap.Text, FieldSession),
		Window:       MetadataFrom(acceptedSnap.Text, FieldWindow),
		StartedAt:    MetadataFrom(acceptedSnap.Text, FieldStartedAt),
		Outcome:      "stopped",
		ObservedAt:   now.Add(-5 * time.Second),
	}

	err = store.Write(ctx, func(tx *Tx) error {
		if _, err := tx.ReauthorizeDispatch(taskID, dispID, acceptedRev); err == nil {
			t.Fatal("expected accepted reauthorize without stopped exit observation refused")
		}
		badCases := []struct {
			name string
			mod  func(WrapUpExitEvidence) WrapUpExitEvidence
		}{
			{"outcome", func(e WrapUpExitEvidence) WrapUpExitEvidence { e.Outcome = "running"; return e }},
			{"session", func(e WrapUpExitEvidence) WrapUpExitEvidence { e.Session = "other-sess"; return e }},
			{"window", func(e WrapUpExitEvidence) WrapUpExitEvidence { e.Window = "other-win"; return e }},
			{"owner", func(e WrapUpExitEvidence) WrapUpExitEvidence { e.Owner = "other-agent"; return e }},
			{"revision", func(e WrapUpExitEvidence) WrapUpExitEvidence { e.CardRevision = acceptedSnap.Revision - 1; return e }},
			{"stale", func(e WrapUpExitEvidence) WrapUpExitEvidence { e.ObservedAt = now.Add(-31 * time.Second); return e }},
			{"future", func(e WrapUpExitEvidence) WrapUpExitEvidence { e.ObservedAt = now.Add(10 * time.Second); return e }},
		}
		for _, tc := range badCases {
			if _, err := tx.ReauthorizeDispatch(taskID, dispID, acceptedRev, tc.mod(validExit)); err == nil {
				t.Fatalf("expected invalid stopped observation (%s) refused", tc.name)
			}
		}

		beforeReauth := time.Now().UTC()
		d2, err := tx.ReauthorizeDispatch(taskID, dispID, acceptedRev, validExit)
		if err != nil {
			return err
		}
		afterReauth := time.Now().UTC()
		if d2.Authorization.Epoch != 2 || d2.Execution == nil || d2.Execution.Epoch != 2 || d2.Execution.Exit == nil || *d2.Execution.Exit != validExit {
			t.Fatalf("expected epoch 2 with persisted stopped exit, got %+v", d2)
		}
		if d2.Execution.ConfirmBy.Before(beforeReauth.Add(120*time.Second)) || d2.Execution.ConfirmBy.After(afterReauth.Add(120*time.Second)) {
			t.Fatalf("expected 120s fresh acceptance window, got %v outside [%v, %v]", d2.Execution.ConfirmBy, beforeReauth.Add(120*time.Second), afterReauth.Add(120*time.Second))
		}
		reloaded, err := tx.ReadDispatch(taskID, dispID)
		if err != nil {
			return err
		}
		if reloaded.Execution == nil || reloaded.Execution.Exit == nil || *reloaded.Execution.Exit != validExit {
			t.Fatalf("expected reloaded dispatch to retain persisted Exit, got %+v", reloaded.Execution)
		}
		if _, err := tx.MoveTask(taskID, "working", MoveOptions{Authorization: d2.Authorization}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatalf("reauthorize Write: %v", err)
	}
}
