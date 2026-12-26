package issue

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/board"
)

func TestIssueStoreEntrypoints(t *testing.T) {
	ctx := t.Context()
	store, err := board.OpenMemory()
	if err != nil {
		t.Fatalf("OpenMemory: %v", err)
	}
	defer store.Close()

	repo := Repository{
		Host:  "github.com",
		Owner: "dualface",
		Name:  "kander",
		URL:   "https://github.com/dualface/kander",
	}
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	snap, err := BuildImportSnapshot(IssueSnapshot{
		Repository:     repo,
		Number:         77,
		Title:          "Store entrypoint test",
		State:          "open",
		Author:         "alice",
		Labels:         []string{"bug"},
		CreatedAt:      now,
		UpdatedAt:      now,
		FetchedAt:      now,
		Body:           "Issue body",
		CommentsLoaded: false,
	})
	if err != nil {
		t.Fatalf("BuildImportSnapshot: %v", err)
	}

	hookRan := false
	imported, err := PublishImportStore(ctx, store, snap, ImportOptions{
		Language:  "en",
		Submitter: "alice",
		Assessment: &board.Assessment{
			Difficulty: "standard",
			Risk:       "low",
			Scale:      "S",
			Present:    true,
		},
	}, func(tx *board.Tx, res ImportResult) error {
		hookRan = true
		_, err := tx.EnqueueOutbox("", []byte(`{"task":"`+res.TaskID+`"}`))
		return err
	})
	if err != nil {
		t.Fatalf("PublishImportStore: %v", err)
	}
	if imported.Existing || !hookRan {
		t.Fatalf("expected fresh import with hook, got %+v hookRan=%v", imported, hookRan)
	}

	again, err := PublishImportStore(ctx, store, snap, ImportOptions{
		Language:  "en",
		Submitter: "alice",
	})
	if err != nil {
		t.Fatalf("second PublishImportStore: %v", err)
	}
	if !again.Existing || again.TaskID != imported.TaskID {
		t.Fatalf("expected idempotent reuse of %s, got %+v", imported.TaskID, again)
	}

	idx, err := LoadIndexStore(ctx, store)
	if err != nil {
		t.Fatalf("LoadIndexStore: %v", err)
	}
	card, ok := idx[snap.SourceKey]
	if !ok || card.TaskID != imported.TaskID || card.WorkReady {
		t.Fatalf("unexpected initial index entry: ok=%v card=%+v", ok, card)
	}

	err = store.Write(ctx, func(tx *board.Tx) error {
		cur, err := tx.Snapshot(imported.TaskID)
		if err != nil {
			return err
		}
		readySpec := strings.Replace(cur.Text, "## DISCUSSION", "## DISCUSSION\n\n- SELF_REVIEW: PASS", 1)
		readySpec = strings.ReplaceAll(readySpec, board.Placeholder, "Completed.")
		readySpec = strings.Replace(readySpec, "## SUMMARY", "## SUMMARY\n\nFixed in commit "+strings.Repeat("a", 40)+".", 1)
		if err := tx.UpdateDocumentFull(imported.TaskID, board.UpdateOptions{
			Document:         "spec.md",
			Text:             readySpec,
			ExpectedRevision: cur.Revision,
		}); err != nil {
			return err
		}
		if _, err := tx.MoveTask(imported.TaskID, "todo", board.MoveOptions{}); err != nil {
			return err
		}
		if _, err := tx.MoveTask(imported.TaskID, "working", board.MoveOptions{Owner: "agent-1"}); err != nil {
			return err
		}
		if _, err := tx.MoveTask(imported.TaskID, "done", board.MoveOptions{Result: "completed"}); err == nil {
			t.Fatal("expected move done without sealed closed review plan to fail")
		}
		plan := board.ReviewPlan{
			Schema:  1,
			PlanID:  "issue-plan-1",
			Author:  "agent-1",
			Basis:   "all-na",
			CWD:     "/repo",
			TaskIDs: []string{imported.TaskID},
			Sealed:  true,
			Batches: []board.ReviewPlanBatch{{
				BatchID:      "issue-batch-1",
				TaskIDs:      []string{imported.TaskID},
				Base:         strings.Repeat("a", 40),
				TargetCommit: strings.Repeat("a", 40),
				Requirements: map[string]string{"PMQA": "N/A: test", "Security": "N/A: test"},
			}},
		}
		if err := tx.CreateReviewPlanFull(plan, nil); err != nil {
			return err
		}
		v, err := tx.ReadReviewBatchView("issue-batch-1")
		if err != nil {
			return err
		}
		closeReq := board.ReviewCloseRequest{
			BatchID:          "issue-batch-1",
			ExpectedRevision: 1,
			ViewHash:         board.ReviewViewDigest(v),
			Author:           "agent-1",
			Roles:            map[string]board.ReviewRoleConclusion{},
		}
		edges, _, err := board.ReviewClosureEdges(v, closeReq)
		if err != nil {
			return err
		}
		if _, err := tx.CloseReviewBatchFull(closeReq, board.ReviewGitEvidence{
			CWD:        "/repo",
			Head:       strings.Repeat("a", 40),
			Edges:      edges,
			VerifiedAt: now.Format(time.RFC3339Nano),
		}); err != nil {
			return err
		}
		if _, err := tx.MoveTask(imported.TaskID, "done", board.MoveOptions{Result: "completed"}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatalf("complete imported card: %v", err)
	}

	work, err := ReadResultWorkStore(ctx, store, repo, 77, imported.TaskID)
	if err != nil {
		t.Fatalf("ReadResultWorkStore: %v", err)
	}
	if work.TaskKey != imported.TaskID || len(work.Commits) != 1 {
		t.Fatalf("unexpected ReadResultWorkStore: %+v", work)
	}

	err = store.Write(ctx, func(tx *board.Tx) error {
		txWork, err := ReadResultWorkInTx(tx, repo, 77, imported.TaskID)
		if err != nil {
			return err
		}
		if txWork.Digest != work.Digest {
			t.Fatalf("ReadResultWorkInTx digest mismatch: %s != %s", txWork.Digest, work.Digest)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("ReadResultWorkInTx: %v", err)
	}

	emptyResultStore, err := ReadResultStoreFromStore(ctx, store, repo, 77, imported.TaskID)
	if err != nil {
		t.Fatalf("ReadResultStoreFromStore empty: %v", err)
	}
	if emptyResultStore.SourceKey != snap.SourceKey || emptyResultStore.TaskID != imported.TaskID || len(emptyResultStore.Records) != 0 {
		t.Fatalf("unexpected empty result store: %+v", emptyResultStore)
	}

	v1Record := ResultStore{
		Schema:    1,
		SourceKey: snap.SourceKey,
		TaskID:    imported.TaskID,
		IssueID:   9001,
		Records:   map[string]*ResultRecord{},
	}
	rawV1, err := json.Marshal(v1Record)
	if err != nil {
		t.Fatalf("marshal v1 result: %v", err)
	}
	if err := store.Write(ctx, func(tx *board.Tx) error {
		return tx.PutGroupDocument(board.V1IssueResultsGroup, resultHash(snap.SourceKey)+"/state.json", rawV1)
	}); err != nil {
		t.Fatalf("seed v1 issue result: %v", err)
	}

	loadedV1, err := ReadResultStoreFromStore(ctx, store, repo, 77, imported.TaskID)
	if err != nil {
		t.Fatalf("ReadResultStoreFromStore v1: %v", err)
	}
	if loadedV1.IssueID != 9001 {
		t.Fatalf("expected v1 IssueID=9001, got %+v", loadedV1)
	}

	idxAfter, err := LoadIndexStore(ctx, store)
	if err != nil {
		t.Fatalf("LoadIndexStore after done: %v", err)
	}
	if !idxAfter[snap.SourceKey].WorkReady || !idxAfter[snap.SourceKey].ResultPending {
		t.Fatalf("expected WorkReady=true ResultPending=true, got %+v", idxAfter[snap.SourceKey])
	}
}
