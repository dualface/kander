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

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestSQLiteDomainWorkflowAndSingleTxCompaction(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := openMemStore(t)

	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	store.WithClock(func() time.Time { return now })

	var taskID string
	testassert.NoErr(t, store.Write(ctx, func(tx *Tx) error {
		snap, err := tx.NewTask(NewTaskInput{Kind: "feature", Slug: "sqlite-flow", Title: "SQLite Domain Flow", Language: "en", Submitter: "alice", Assessment: &Assessment{Difficulty: "standard", Risk: "low", Scale: "S", Present: true}})

		testassert.NoErr(t, err)
		taskID = snap.Entry.TaskID

		testassert.NoErr(t, testassert.ErrOf(tx.Assign(taskID, "bob", &snap.Revision)))
		testassert.NoErr(t, testassert.ErrOf(tx.SetDecisionMode(taskID, DecisionModeLeader)))
		dec, err := tx.RecordDecision(taskID, DecisionHuman, DecisionInput{Question: "Proceed?", Options: []DecisionOption{{Key: "yes", Label: "Yes"}}, Answer: "yes", RecordedBy: "alice", Channel: "cli"}, now)

		testassert.NoErr(t, err)
		testassert.NotEq(t, dec.ID, "", "expected decision ID")

		cur, err := tx.Snapshot(taskID)
		testassert.NoErr(t, err)
		readySpec := strings.ReplaceAll(cur.Text, Placeholder, "Ready content")
		readySpec = strings.Replace(readySpec, "## DISCUSSION", "## DISCUSSION\n\n- SELF_REVIEW: PASS", 1)
		testassert.NoErr(t, testassert.ErrOf(tx.UpdateDocument(taskID, UpdateOptions{Document: "spec.md", Text: readySpec, ExpectedRevision: cur.Revision})))

		testassert.NoErr(t, testassert.ErrOf(tx.MoveTask(taskID, "todo", MoveOptions{})))
		testassert.NoErr(t, testassert.ErrOf(tx.MoveTask(taskID, "working", MoveOptions{Owner: "agent-1"})))
		testassert.NoErr(t, testassert.ErrOf(tx.RecordResiduals(taskID, ResidualRecordInput{Items: []ResidualInput{{Category: "follow-up", Text: "Cleanup legacy docs"}}, RecordedBy: "agent-1"}, now)))
		return nil
	}))

	testassert.NoErr(t, store.Read(ctx, func(r *ReadTx) error {
		decs, err := r.Decisions(taskID)
		testassert.False(t, err != nil || len(decs) != 1 || decs[0].Answer != "yes", "Decisions mismatch: %+v err=%v", decs, err)

		items, err := r.ListResiduals(ResidualFilter{Task: taskID})
		testassert.False(t, err != nil || len(items) != 1 || items[0].Category != "follow-up", "ListResiduals mismatch: %+v err=%v", items, err)

		detail, err := r.ReadResidual(items[0].ItemID)
		testassert.False(t, err != nil || detail.Item.Text != "Cleanup legacy docs", "ReadResidual mismatch: %+v err=%v", detail, err)

		return nil
	}))

	runOld := "run-old-1"
	runNew := "run-new-2"
	batchClosed := "batch-closed-1"
	oldTime := now.Add(-48 * time.Hour)

	testassert.NoErr(t, store.Write(ctx, func(tx *Tx) error {
		cur, err := tx.Snapshot(taskID)
		testassert.NoErr(t, err)
		doneSpec := strings.Replace(cur.Text, "## SUMMARY", "## SUMMARY\n\nCompleted cleanly.", 1)
		testassert.NoErr(t, testassert.ErrOf(tx.UpdateDocument(taskID, UpdateOptions{Document: "spec.md", Text: doneSpec, ExpectedRevision: cur.Revision})))
		testassert.Err(t, testassert.ErrOf(tx.MoveTask(taskID, "done", MoveOptions{Result: "completed"})), "expected MoveTask done without review plan to fail")

		plan := ReviewPlan{
			Schema:  1,
			PlanID:  "plan-1",
			Author:  "agent-1",
			Basis:   "test",
			CWD:     "/repo",
			TaskIDs: []string{taskID},
			Batches: []ReviewPlanBatch{{BatchID: batchClosed, TaskIDs: []string{taskID}, Base: strings.Repeat("a", 40), TargetCommit: strings.Repeat("b", 40), Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"}}},
		}
		testassert.NoErr(t, testassert.ErrOf(tx.CreateReviewPlan(plan, nil)))

		cleanReport := []byte("```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```\n")
		r1, _, err := tx.PrepareReviewRun(ReviewInput{RunID: runOld, BatchID: batchClosed, TaskIDs: []string{taskID}, Role: "PMQA", ReportLanguage: "en", Base: strings.Repeat("a", 40), Commit: strings.Repeat("b", 40)}, map[string][]byte{"prompt.txt": []byte("big prompt 1")}, "2.0.0")
		testassert.NoErr(t, err)
		r1.ExecutionStatus = "ok"
		r1.FinishedAt = oldTime.Format(time.RFC3339Nano)
		r1, err = tx.FinalizeReviewRun(r1, cleanReport, map[string][]byte{"evidence.txt": []byte("large evidence 1")})
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(tx.PublishReviewRun(runOld)))

		r2, _, err := tx.PrepareReviewRun(ReviewInput{RunID: runNew, BatchID: batchClosed, PreviousRunID: runOld, TaskIDs: []string{taskID}, Role: "PMQA", ReportLanguage: "en", Base: strings.Repeat("a", 40), Commit: strings.Repeat("b", 40)}, map[string][]byte{"prompt.txt": []byte("big prompt 2")}, "2.0.0")
		testassert.NoErr(t, err)
		r2.ExecutionStatus = "ok"
		r2.FinishedAt = now.Format(time.RFC3339Nano)
		_, err = tx.FinalizeReviewRun(r2, cleanReport, map[string][]byte{"evidence.txt": []byte("large evidence 2")})
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(tx.PublishReviewRun(runNew)))
		v1, err := tx.AggregateReviewBatch(batchClosed)
		testassert.NoErr(t, err)
		req1 := ReviewCloseRequest{BatchID: batchClosed, ExpectedRevision: 1, ViewHash: ReviewViewDigest(v1), Author: "agent-1", Roles: map[string]ReviewRoleConclusion{"PMQA": {RunID: runNew, PassedAt: strings.Repeat("b", 40), Basis: "zero findings"}}}

		edges1, _, err := ReviewClosureEdges(v1, req1)
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(tx.CloseReviewBatch(req1, ReviewGitEvidence{CWD: "/repo", Head: strings.Repeat("b", 40), VerifiedAt: now.Format(time.RFC3339Nano), Edges: edges1})))
		testassert.NoErr(t, testassert.ErrOf(tx.ExtendReviewPlan(ReviewPlanExtension{PlanID: "plan-1", ExpectedRevision: 1, Author: "agent-1", Basis: "seal plan", Seal: true}, nil)))
		_, err = tx.MoveTask(taskID, "done", MoveOptions{Result: "completed"})
		return err
	}))

	dryReport, err := store.CompactReviewRuns(ctx, CompactionOptions{OlderThan: 24 * time.Hour, Now: now, DryRun: true})
	testassert.NoErr(t, err, "CompactReviewRuns dry-run")
	testassert.Eq(t, len(dryReport.Runs), 0, "expected predecessor %s blocked by unsettled successor %s, got compacted=%+v", runOld, runNew, dryReport.Runs)

	var oldSkipped *SkippedRun
	for i := range dryReport.Skipped {
		if dryReport.Skipped[i].RunID == runOld {
			oldSkipped = &dryReport.Skipped[i]
		}
	}
	testassert.False(t, oldSkipped == nil || !slices.Contains(oldSkipped.Conditions, CompactionSuccessor), "expected CompactionSuccessor skip for %s, got %+v", runOld, dryReport.Skipped)

	now = now.Add(48 * time.Hour)
	err = nil
	testassert.NoErr(t, err, "close second batch")

	applied, err := store.CompactReviewRuns(ctx, CompactionOptions{OlderThan: 24 * time.Hour, Now: now, KanderVersion: "2.0.0"})
	testassert.NoErr(t, err, "CompactReviewRuns apply")
	testassert.False(t, len(applied.Runs) != 2 || applied.Files == 0, "expected 2 compacted runs, got %+v", applied)

	testassert.NoErr(t, store.Read(ctx, func(r *ReadTx) error {
		compacted, err := r.ReviewRunCompacted(runOld)
		testassert.False(t, err != nil || !compacted, "expected %s compacted=true, got %v err=%v", runOld, compacted, err)

		if _, found, err := r.ReadDocument(taskID, "reviews/"+runOld+"/evidence.txt"); err != nil || found {
			t.Fatalf("expected evidence.txt removed, found=%v err=%v", found, err)
		}
		if data, found, err := r.ReadDocument(taskID, "reviews/"+runOld+"/report.md"); err != nil || !found || !strings.Contains(string(data), "FINDINGS") {
			t.Fatalf("expected report.md preserved, found=%v data=%q err=%v", found, string(data), err)
		}
		return nil
	}))
}

func TestV1DirectoryReaderAndExportRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	v1Root := t.TempDir()
	for _, st := range States {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(v1Root, st), 0o700), "mkdir state")
	}

	dirTask := "20261215-dir-card-task"
	dirSpecNoSize := strings.Replace(testCardSpec("Directory Card", "20261215-grp-group"), "- SIZE: small\n", "", 1)
	testassert.NoErr(t, os.MkdirAll(filepath.Join(v1Root, "todo", dirTask, "notes"), 0o700), "mkdir card")
	testassert.NoErr(t, os.WriteFile(filepath.Join(v1Root, "todo", dirTask, "spec.md"), []byte(dirSpecNoSize), 0o600), "write dir spec")
	testassert.NoErr(t, os.WriteFile(filepath.Join(v1Root, "todo", dirTask, "notes", "info.md"), []byte("attachment"), 0o600), "write attachment")
	testassert.NoErr(t, os.WriteFile(filepath.Join(v1Root, "todo", dirTask, ".spec.md.12345.999999999.tmp"), []byte("remnant"), 0o600), "write remnant")

	legacyTask := "20261215-legacy-file-task"
	testassert.NoErr(t, os.WriteFile(filepath.Join(v1Root, "backlog", legacyTask+".md"), []byte(testCardSpec("Legacy File Card", "")), 0o600), "write legacy card")
	testassert.NoErr(t, os.MkdirAll(filepath.Join(v1Root, ".kander", "versions"), 0o700), "mkdir versions")

	verBytes, _ := json.Marshal(versionRecord{Revision: 7, OperationID: "op-v1", ContractFrozen: true})
	testassert.NoErr(t, os.WriteFile(filepath.Join(v1Root, ".kander", "versions", dirTask+".json"), verBytes, 0o600), "write version")

	sum := sha256.Sum256([]byte("github://github.com/org/repo/issues/42"))
	issueHash := hex.EncodeToString(sum[:])
	issueDir := filepath.Join(v1Root, ".kander", "issue-results", "v1", issueHash)
	testassert.NoErr(t, os.MkdirAll(issueDir, 0o700), "mkdir issue-results")

	issuePayload := `{"schema_version":1,"source_key":"github://github.com/org/repo/issues/42","task_id":"` + dirTask + `","issue_id":100,"records":{}}`
	testassert.NoErr(t, os.WriteFile(filepath.Join(issueDir, "state.json"), []byte(issuePayload), 0o600), "write issue result state")
	testassert.NoErr(t, os.MkdirAll(filepath.Join(v1Root, "meta"), 0o700), "mkdir meta")
	testassert.NoErr(t, os.WriteFile(filepath.Join(v1Root, "meta", "ignored.json"), []byte(`{}`), 0o600), "write meta")
	testassert.NoErr(t, os.WriteFile(filepath.Join(v1Root, "export-manifest.json"), []byte(`{}`), 0o600), "write manifest")

	snap, err := ReadV1Directory(ctx, v1Root, nil)
	testassert.NoErr(t, err, "ReadV1Directory")
	testassert.Eq(t, len(snap.Cards), 2, "expected 2 cards, got %d", len(snap.Cards))
	testassert.False(t, len(snap.Remnants) != 1 || snap.Remnants[0].Target != "todo/"+dirTask+"/spec.md", "expected 1 atomic remnant, got %+v", snap.Remnants)
	testassert.True(t, slices.Contains(snap.DefaultedSize, dirTask), "expected %s in DefaultedSize, got %v", dirTask, snap.DefaultedSize)
	testassert.False(t, snap.Cards[dirTask].Revision != 7 || !snap.Cards[dirTask].ContractFrozen, "expected revision 7 frozen, got %+v", snap.Cards[dirTask])
	testassert.True(t, snap.Cards[legacyTask].LegacyFile, "expected legacy file card flagged")

	issueKey := ImportRecordKey{Kind: "issue-result", ID: issueHash}
	testassert.True(t, slices.Equal(snap.RecordOwners[issueKey], []string{dirTask}), "unexpected issue-result owners: %v", snap.RecordOwners[issueKey])

	dbPath := filepath.Join(t.TempDir(), ProjectStoreFilename)
	store, err := OpenStore(dbPath)
	testassert.NoErr(t, err, "OpenStore")

	testassert.NoErr(t, store.Write(ctx, func(tx *Tx) error {
		res, err := tx.ApplyV1Snapshot(snap, false)
		testassert.NoErr(t, err)
		testassert.Eq(t, res.AddedTasks, 2, "expected 2 added tasks, got %+v", res)

		return nil
	}))

	testassert.NoErr(t, store.Read(ctx, func(r *ReadTx) error {
		raw, found, err := r.ReadGroupDocument(V1IssueResultsGroup, issueHash+"/state.json")
		testassert.False(t, err != nil || !found || !strings.Contains(string(raw), dirTask), "expected v1 issue-result stored in %s, found=%v err=%v", V1IssueResultsGroup, found, err)

		return nil
	}))
	testassert.NoErr(t, store.Close(), "Close")

	exported, err := ExportSnapshot(dbPath, nil, true)
	testassert.NoErr(t, err, "ExportSnapshot")
	testassert.False(t, exported.Manifest.TaskCount != 2 || exported.Manifest.Digest == "", "unexpected export manifest: %+v", exported.Manifest)

	exportDir := filepath.Join(t.TempDir(), "exported")
	testassert.NoErr(t, WriteExportSnapshot(exportDir, exported), "WriteExportSnapshot")

	roundTrip, err := ReadV1Directory(ctx, exportDir, nil)
	testassert.NoErr(t, err, "round-trip ReadV1Directory on export output")
	testassert.Eq(t, len(roundTrip.Cards), 2, "expected 2 round-trip cards, got %d", len(roundTrip.Cards))
	testassert.Eq(t, string(roundTrip.Cards[dirTask].Documents["notes/info.md"]), "attachment", "expected attachment preserved in export->import round-trip")

	pendingDir := filepath.Join(v1Root, ".kander", "operations", "pending")
	testassert.NoErr(t, os.MkdirAll(pendingDir, 0o700), "mkdir pending")
	testassert.NoErr(t, os.WriteFile(filepath.Join(pendingDir, "op-1.json"), []byte(`{"phase":"prepared"}`), 0o600), "write pending op")
	testassert.Err(t, testassert.ErrOf(ReadV1Directory(ctx, v1Root, nil)), "expected ReadV1Directory to refuse pending operations")
	testassert.NoErr(t, os.RemoveAll(pendingDir), "remove pending")

	if runtime.GOOS != "windows" {
		testassert.NoErr(t, os.Symlink(filepath.Join(v1Root, "export-manifest.json"), filepath.Join(v1Root, "todo", "bad-link")), "symlink")
		testassert.Err(t, testassert.ErrOf(ReadV1Directory(ctx, v1Root, nil)), "expected ReadV1Directory to refuse symlinks")
	}
}
