package board

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dualface/kander/v2/internal/testassert"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

func testCardSpec(title, group string) string {
	var b strings.Builder
	b.WriteString("# " + title + "\n\n")
	b.WriteString("- TYPE: Feature\n")
	b.WriteString("- SIZE: small\n")
	b.WriteString("- DIFFICULTY: standard\n")
	b.WriteString("- RISK: low\n")
	b.WriteString("- SCALE: S\n")
	if group != "" {
		b.WriteString("- TASK_GROUP: " + group + "\n")
	} else {
		b.WriteString("- TASK_GROUP:\n")
	}
	b.WriteString("- LANGUAGE: en\n")
	b.WriteString("- CREATED_AT: 2026-12-15 10:00\n")
	b.WriteString("- SUBMITTER: alice\n")
	b.WriteString("- ASSIGNEE: bob\n")
	b.WriteString("- DECISION_MODE: leader\n")
	b.WriteString("- OWNER:\n")
	b.WriteString("- SESSION:\n")
	b.WriteString("- WINDOW:\n")
	b.WriteString("- STARTED_AT:\n")
	b.WriteString("- FINISHED_AT:\n")
	b.WriteString("- TASK_BRANCH:\n")
	b.WriteString("- RESULT:\n\n")
	b.WriteString("## GOAL\n\nBuild feature.\n\n")
	b.WriteString("## USER_DECISIONS\n\nN/A\n\n")
	b.WriteString("## EXPECTED_OUTCOME\n\nWorks.\n\n")
	b.WriteString("## ACCEPTANCE_CRITERIA\n\n- [ ] Passes tests\n\n")
	b.WriteString("## THREAT_MODEL\n\nN/A\n\n")
	b.WriteString("## OUT_OF_SCOPE\n\nNothing else.\n\n")
	b.WriteString("## DISCUSSION\n\n- SELF_REVIEW: PASS\n\n")
	b.WriteString("## IMPLEMENTATION\n\nPending.\n\n")
	b.WriteString("## SUMMARY\n\n")
	return b.String()
}

func TestSQLiteOpenCloseSchemaAndOnConflictPreservesDocuments(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), ProjectStoreFilename)
	store, err := OpenStore(dbPath)
	testassert.NoErr(t, err, "OpenStore")

	defer store.Close()

	taskID := "20261215-alpha-task"
	testassert.NoErr(t, store.Write(ctx, func(tx *Tx) error {
		testassert.NoErr(t, tx.PutTaskRaw(taskID, "backlog", 1, "op-1", false, testCardSpec("Alpha Feature", ""), "null"))
		testassert.NoErr(t, tx.PutDocumentNoBump(taskID, "notes/design.md", []byte("keep me intact")))
		return tx.PutDocument(taskID, "spec.md", []byte(testCardSpec("Alpha Feature Updated", "")))
	}))

	testassert.NoErr(t, store.Read(ctx, func(r *ReadTx) error {
		snap, err := r.Snapshot(taskID)
		testassert.NoErr(t, err)
		testassert.Eq(t, snap.Revision, 2, "want revision 2, got %d", snap.Revision)
		testassert.Eq(t, TitleFrom(snap.Text), "Alpha Feature Updated", "unexpected title: %q", TitleFrom(snap.Text))

		doc, found, err := r.ReadDocument(taskID, "notes/design.md")
		testassert.NoErr(t, err)
		testassert.False(t, !found || string(doc) != "keep me intact", "expected attachment preserved across ON CONFLICT DO UPDATE, got found=%v content=%q", found, string(doc))

		return nil
	}))

	testassert.Err(t, store.Write(ctx, func(tx *Tx) error {
		testassert.NoErr(t, tx.PutDocument(taskID, "notes/temp.md", []byte("should rollback")))
		return errors.New("abort transaction")
	}), "expected rollback error")

	testassert.NoErr(t, store.Read(ctx, func(r *ReadTx) error {
		_, found, err := r.ReadDocument(taskID, "notes/temp.md")
		testassert.NoErr(t, err)
		testassert.False(t, found, "rolled-back document must not exist")

		snap, err := r.Snapshot(taskID)
		testassert.NoErr(t, err)
		testassert.Eq(t, snap.Revision, 2, "expected revision unchanged at 2 after rollback, got %d", snap.Revision)

		return nil
	}))
	testassert.NoErr(t, store.Close(), "Close")
	testassert.NoErr(t, store.Close(), "second Close should be idempotent")

	reopened, err := OpenStore(dbPath)
	testassert.NoErr(t, err, "reopen OpenStore")

	defer reopened.Close()
	snap, err := reopened.ReadSnapshot(ctx, taskID)
	testassert.NoErr(t, err, "ReadSnapshot after reopen")
	testassert.Eq(t, snap.Revision, 2, "want revision 2 after reopen, got %d", snap.Revision)
}

func TestSQLiteOpenMemoryParallelIsolation(t *testing.T) {
	for i := range 4 {
		t.Run(fmt.Sprintf("mem-%d", i), func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			store := openMemStore(t)

			taskID := fmt.Sprintf("20261215-mem%d-task", i)
			testassert.NoErr(t, store.Write(ctx, func(tx *Tx) error {
				return tx.PutTaskRaw(taskID, "backlog", 1, "op", false, testCardSpec(fmt.Sprintf("Title %d", i), ""), "null")
			}), "Write")

			rows, _, err := store.ListTasks(ctx, TaskListQuery{}, nil)
			testassert.NoErr(t, err, "ListTasks")
			testassert.False(t, len(rows) != 1 || rows[0].Summary.TaskID != taskID, "expected isolated memory store with only %s, got %+v", taskID, rows)
		})
	}
}

func TestSQLiteMaxUint64RevisionAndOverflow(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := openMemStore(t)

	taskID := "20261215-maxrev-task"
	maxRev := uint64(math.MaxUint64)
	testassert.NoErr(t, store.Write(ctx, func(tx *Tx) error {
		testassert.NoErr(t, tx.PutTaskRaw(taskID, "working", maxRev, "op-max", true, testCardSpec("Max Revision", ""), "null"))
		testassert.NoErr(t, tx.PutPolicy(StoredPolicy{Epoch: "ep-1", Revision: maxRev, ValuesJSON: `{"agent_language":"zh-CN"}`, UpdatedAt: "2026-12-15T10:00:00Z", UpdatedBy: "alice"}))
		return tx.PutClaim(StoredClaim{TaskID: taskID, Generation: maxRev, Status: "active", Payload: []byte(`{"generation":18446744073709551615}`)})
	}))

	testassert.NoErr(t, store.Read(ctx, func(r *ReadTx) error {
		snap, err := r.Snapshot(taskID)
		testassert.NoErr(t, err)
		testassert.Eq(t, snap.Revision, maxRev, "want task revision %d, got %d", maxRev, snap.Revision)

		access, found, err := r.TaskAccess(taskID)
		testassert.False(t, err != nil || !found || access.Revision != maxRev, "TaskAccess max uint64 mismatch: found=%v rev=%d err=%v", found, access.Revision, err)

		pol, found, err := r.GetPolicy()
		testassert.False(t, err != nil || !found || pol.Revision != maxRev, "GetPolicy max uint64 mismatch: found=%v rev=%d err=%v", found, pol.Revision, err)

		claim, found, err := r.GetClaim(taskID)
		testassert.False(t, err != nil || !found || claim.Generation != maxRev, "GetClaim max uint64 mismatch: found=%v gen=%d err=%v", found, claim.Generation, err)

		return nil
	}))

	testassert.Err(t, store.Write(ctx, func(tx *Tx) error {
		return tx.PutDocument(taskID, "notes.md", []byte("overflow"))
	}), "expected revision overflow error at math.MaxUint64")
}

func TestSQLiteFTS5TrigramShortLikeAndKeysetPagination(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := openMemStore(t)

	testassert.NoErr(t, store.Write(ctx, func(tx *Tx) error {
		cards := []struct {
			id    string
			state string
			title string
			group string
		}{
			{"20261215-c1-task", "backlog", `SQLite "trigram" engine`, "20261215-g1-group"},
			{"20261215-c2-task", "todo", `100% pure_go \path`, "20261215-g1-group"},
			{"20261215-c3-task", "working", `中文全文检索测试`, "20261215-g2-group"},
			{"20261215-c4-task", "working", `AB short match`, ""},
		}
		for _, c := range cards {
			testassert.NoErr(t, tx.PutTaskRaw(c.id, c.state, 1, "op", false, testCardSpec(c.title, c.group), "null"))
		}
		return nil
	}))

	rows, more, err := store.ListTasks(ctx, TaskListQuery{Search: `trigram`}, nil)
	testassert.False(t, err != nil || more || len(rows) != 1 || rows[0].Summary.TaskID != "20261215-c1-task", "FTS5 ASCII search mismatch: rows=%+v more=%v err=%v", rows, more, err)

	rows, _, err = store.ListTasks(ctx, TaskListQuery{Search: `"trigram"`}, nil)
	testassert.False(t, err != nil || len(rows) != 1 || rows[0].Summary.TaskID != "20261215-c1-task", "FTS5 quoted search mismatch: rows=%+v err=%v", rows, err)

	rows, _, err = store.ListTasks(ctx, TaskListQuery{Search: `全文检`}, nil)
	testassert.False(t, err != nil || len(rows) != 1 || rows[0].Summary.TaskID != "20261215-c3-task", "FTS5 CJK trigram search mismatch: rows=%+v err=%v", rows, err)

	rows, _, err = store.ListTasks(ctx, TaskListQuery{Search: `AB`}, nil)
	testassert.False(t, err != nil || len(rows) != 1 || rows[0].Summary.TaskID != "20261215-c4-task", "short LIKE search mismatch: rows=%+v err=%v", rows, err)

	rows, _, err = store.ListTasks(ctx, TaskListQuery{Search: `%`}, nil)
	testassert.False(t, err != nil || len(rows) != 1 || rows[0].Summary.TaskID != "20261215-c2-task", "escaped %% LIKE search mismatch: rows=%+v err=%v", rows, err)

	rows, _, err = store.ListTasks(ctx, TaskListQuery{Search: `_`}, nil)
	testassert.False(t, err != nil || len(rows) != 1 || rows[0].Summary.TaskID != "20261215-c2-task", "escaped _ LIKE search mismatch: rows=%+v err=%v", rows, err)

	rows, _, err = store.ListTasks(ctx, TaskListQuery{Search: `\`}, nil)
	testassert.False(t, err != nil || len(rows) != 1 || rows[0].Summary.TaskID != "20261215-c2-task", "escaped backslash LIKE search mismatch: rows=%+v err=%v", rows, err)

	var allIDs []string
	var after *TaskPosition
	for {
		page, hasMore, err := store.ListTasks(ctx, TaskListQuery{Limit: 2}, after)
		testassert.NoErr(t, err, "paginated ListTasks")

		for _, r := range page {
			allIDs = append(allIDs, r.Summary.TaskID)
		}
		if !hasMore {
			break
		}
		pos := page[len(page)-1].Position()
		after = &pos
	}
	testassert.Eq(t, len(allIDs), 4, "expected 4 unique paginated tasks, got %v", allIDs)
}

func TestSQLiteSingleWriterMultiReaderRace(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), ProjectStoreFilename)
	store, err := OpenStore(dbPath)
	testassert.NoErr(t, err, "OpenStore")

	defer store.Close()

	taskID := "20261215-race-task"
	testassert.NoErr(t, store.Write(ctx, func(tx *Tx) error {
		return tx.PutTaskRaw(taskID, "working", 1, "op-0", false, testCardSpec("Race Seed", ""), "null")
	}), "seed")

	var wg sync.WaitGroup
	errCh := make(chan error, 16)

	for w := range 3 {
		wg.Go(func() {
			for step := range 15 {
				err := store.Write(ctx, func(tx *Tx) error {
					doc := fmt.Sprintf("w%d-s%d", w, step)
					testassert.NoErr(t, tx.PutDocument(taskID, "notes/"+doc+".md", []byte(doc)))
					_, err := tx.EnqueueOutbox("", []byte(`{"event":"`+doc+`"}`))
					return err
				})
				if err != nil {
					errCh <- err
					return
				}
			}
		})
	}

	for range 4 {
		wg.Go(func() {
			for range 25 {
				if _, err := store.ReadSnapshot(ctx, taskID); err != nil {
					errCh <- err
					return
				}
				if _, _, err := store.ListTasks(ctx, TaskListQuery{State: "working"}, nil); err != nil {
					errCh <- err
					return
				}
			}
		})
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent error: %v", err)
	}

	snap, err := store.ReadSnapshot(ctx, taskID)
	testassert.NoErr(t, err, "final ReadSnapshot")
	testassert.Eq(t, snap.Revision, 46, "want final revision 46, got %d", snap.Revision)

	var outboxCount int
	testassert.NoErr(t, store.Read(ctx, func(r *ReadTx) error {
		entries, err := r.ListOutbox(0)
		testassert.NoErr(t, err)
		outboxCount = len(entries)
		return nil
	}), "ListOutbox")
	testassert.Eq(t, outboxCount, 45, "want 45 atomic outbox rows, got %d", outboxCount)
}

func TestSQLiteSidecarSafetySymlinkAndOrphanRejection(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, ProjectStoreFilename)
	testassert.NoErr(t, os.WriteFile(dbPath+"-wal", []byte("orphan"), 0o600), "write orphan wal")

	if _, err := OpenStore(dbPath); !errors.Is(err, ErrStoreCorrupt) {
		t.Fatalf("expected ErrStoreCorrupt for orphan -wal, got %v", err)
	}
	if err := WithReadOnlySnapshot(dbPath, func(*ReadTx) error { return nil }); !errors.Is(err, ErrStoreCorrupt) {
		t.Fatalf("expected ErrStoreCorrupt in snapshot for orphan -wal, got %v", err)
	}
	testassert.NoErr(t, os.Remove(dbPath+"-wal"), "remove orphan wal")

	if runtime.GOOS != "windows" {
		store, err := OpenStore(dbPath)
		testassert.NoErr(t, err, "OpenStore")
		testassert.NoErr(t, store.Close(), "Close")

		target := filepath.Join(dir, "other")
		testassert.NoErr(t, os.WriteFile(target, []byte("x"), 0o600), "write target")
		testassert.NoErr(t, os.Symlink(target, dbPath+"-wal"), "symlink")
		testassert.Err(t, testassert.ErrOf(OpenStore(dbPath)), "expected symlink sidecar rejection in OpenStore")
		testassert.Err(t, WithReadOnlySnapshot(dbPath, func(*ReadTx) error {
			return nil
		}), "expected symlink sidecar rejection in WithReadOnlySnapshot")
	}
}

func TestSQLiteWithReadOnlySnapshotZeroWriteModes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, ProjectStoreFilename)

	store, err := OpenStore(dbPath)
	testassert.NoErr(t, err, "OpenStore")

	taskID := "20261215-snap-task"
	testassert.NoErr(t, store.Write(ctx, func(tx *Tx) error {
		return tx.PutTaskRaw(taskID, "todo", 1, "op-1", false, testCardSpec("Snapshot Initial", ""), "null")
	}), "Write initial")
	testassert.NoErr(t, store.Close(), "Close")

	entriesBefore, err := os.ReadDir(dir)
	testassert.NoErr(t, err, "ReadDir before")

	statBefore, err := os.Stat(dbPath)
	testassert.NoErr(t, err, "Stat before")

	if runtime.GOOS != "windows" {
		testassert.NoErr(t, os.Chmod(dir, 0o500), "Chmod 0500")

		defer os.Chmod(dir, 0o700)
	}

	var gotTitle string
	testassert.NoErr(t, WithReadOnlySnapshot(dbPath, func(r *ReadTx) error {
		snap, err := r.Snapshot(taskID)
		testassert.NoErr(t, err)
		gotTitle = TitleFrom(snap.Text)
		return nil
	}), "WithReadOnlySnapshot on cleanly closed 0500 dir")
	testassert.Eq(t, gotTitle, "Snapshot Initial", "unexpected title: %q", gotTitle)

	entriesAfter, err := os.ReadDir(dir)
	testassert.NoErr(t, err, "ReadDir after")
	testassert.Eq(t, len(entriesBefore), len(entriesAfter), "expected zero files created on read-only snapshot, before=%d after=%d", len(entriesBefore), len(entriesAfter))

	statAfter, err := os.Stat(dbPath)
	testassert.NoErr(t, err, "Stat after")
	testassert.True(t, statBefore.ModTime().Equal(statAfter.ModTime()), "expected db mtime unchanged: before=%v after=%v", statBefore.ModTime(), statAfter.ModTime())

	if runtime.GOOS != "windows" {
		testassert.NoErr(t, os.Chmod(dir, 0o700), "restore chmod")
	}

	liveStore, err := OpenStore(dbPath)
	testassert.NoErr(t, err, "reopen liveStore")

	defer liveStore.Close()
	testassert.NoErr(t, liveStore.Write(ctx, func(tx *Tx) error {
		return tx.PutDocument(taskID, "spec.md", []byte(testCardSpec("Snapshot Live WAL", "")))
	}), "Write live WAL")

	var liveTitle string
	testassert.NoErr(t, WithReadOnlySnapshot(dbPath, func(r *ReadTx) error {
		snap, err := r.Snapshot(taskID)
		testassert.NoErr(t, err)
		liveTitle = TitleFrom(snap.Text)
		return nil
	}), "WithReadOnlySnapshot on live WAL")
	testassert.Eq(t, liveTitle, "Snapshot Live WAL", "expected live WAL title, got %q", liveTitle)

	crashDir := t.TempDir()
	crashDB := filepath.Join(crashDir, ProjectStoreFilename)
	mainBytes, err := os.ReadFile(dbPath)
	testassert.NoErr(t, err, "read main db")
	testassert.NoErr(t, os.WriteFile(crashDB, mainBytes, 0o600), "write crash main db")

	walBytes, err := os.ReadFile(dbPath + "-wal")
	testassert.NoErr(t, err, "read wal")
	testassert.NotEq(t, len(walBytes), 0, "expected non-empty live -wal for offline crash copy test")
	testassert.NoErr(t, os.WriteFile(crashDB+"-wal", walBytes, 0o600), "write crash wal")

	if runtime.GOOS != "windows" {
		testassert.NoErr(t, os.Chmod(crashDir, 0o500), "chmod crashDir 0500")

		defer os.Chmod(crashDir, 0o700)
	}

	var crashTitle string
	testassert.NoErr(t, WithReadOnlySnapshot(crashDB, func(r *ReadTx) error {
		snap, err := r.Snapshot(taskID)
		testassert.NoErr(t, err)
		crashTitle = TitleFrom(snap.Text)
		return nil
	}), "WithReadOnlySnapshot on offline -wal without -shm")
	testassert.Eq(t, crashTitle, "Snapshot Live WAL", "expected offline WAL title, got %q", crashTitle)

	if _, err := os.Stat(crashDB + "-shm"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("WithReadOnlySnapshot must never create -shm, stat err=%v", err)
	}
}

func TestSQLiteOperationalTablesAndRosterQuota(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := openMemStore(t)

	act1, err := store.EnsureResidualActivation(ctx)
	testassert.False(t, err != nil || !act1.Valid(), "EnsureResidualActivation: %+v err=%v", act1, err)

	act2, err := store.EnsureResidualActivation(ctx)
	testassert.False(t, err != nil || act2 != act1, "EnsureResidualActivation must be write-once: first=%+v second=%+v err=%v", act1, act2, err)

	testassert.NoErr(t, store.Write(ctx, func(tx *Tx) error {
		testassert.NoErr(t, tx.PutRosterPart("integration-rosters", "subj-a", RosterHeadPartIndex, []byte(`{"count":2}`)))
		testassert.NoErr(t, tx.PutRosterPart("integration-rosters", "subj-a", 0, []byte(`{"members":["a"]}`)))
		testassert.NoErr(t, tx.PutRosterPart("integration-rosters", "subj-a", 1, []byte(`{"members":["b"]}`)))
		testassert.NoErr(t, tx.PutRosterPart("publication-rosters", "subj-a", 0, []byte(`{"members":["p"]}`)))
		testassert.NoErr(t, tx.PutGroupDocument(ServiceControlGroup, "requests/r1.json", []byte(`{"id":"r1"}`)))
		testassert.NoErr(t, tx.PutGroupDocument(V1IssueResultsGroup, "abc/state.json", []byte(`{"schema_version":1}`)))
		testassert.NoErr(t, tx.PutReceipt(StoredReceipt{ReceiptKey: "k1", IdempotencyKey: "ik1", Operation: "move", Digest: "d1", Status: "done", IsLive: false, HTTPStatus: 200, Body: []byte(`{}`), Payload: []byte(`{}`)}))
		testassert.NoErr(t, tx.PutStartOrder(StoredStartOrder{OrderID: "ord-1", TaskID: "20261215-a-task", TargetClientID: "c1", Status: "open", Payload: []byte(`{}`)}))
		testassert.NoErr(t, testassert.ErrOf(tx.AppendPolicyAudit(StoredPolicyAudit{Attempt: "a1", Epoch: "e1", Revision: 1, Payload: []byte(`{}`)})))
		testassert.NoErr(t, testassert.ErrOf(tx.AppendBindingAudit(StoredBindingAudit{Attempt: "b1", Revision: 1, Payload: []byte(`{}`)})))
		testassert.NoErr(t, tx.PutImportRecord(StoredImportRecord{Snapshot: "snap1", Payload: []byte(`{}`)}))
		testassert.NoErr(t, testassert.ErrOf(tx.PutPendingControlEvent("evt-1", []byte(`{"type":"policy"}`))))
		return nil
	}))

	testassert.NoErr(t, store.Read(ctx, func(r *ReadTx) error {
		usage, err := r.RosterQuotaUsage("integration-rosters", "subj-a")
		testassert.NoErr(t, err)
		testassert.Eq(t, usage.SubjectParts, 2, "want 2 subject parts (excluding head -1), got %d", usage.SubjectParts)
		testassert.True(t, usage.TargetExists, "want TargetExists=true")
		testassert.Eq(t, usage.ProjectDirs, 2, "want 2 distinct kind:subject_key dirs across kinds, got %d", usage.ProjectDirs)

		wantBytes := int64(len(`{"count":2}`) + len(`{"members":["a"]}`) + len(`{"members":["b"]}`) + len(`{"members":["p"]}`))
		testassert.Eq(t, usage.ProjectBytes, wantBytes, "want ProjectBytes=%d (including head.json at -1), got %d", wantBytes, usage.ProjectBytes)

		orders, err := r.ListStartOrders("open", "c1")
		testassert.False(t, err != nil || len(orders) != 1 || orders[0].OrderID != "ord-1", "ListStartOrders mismatch: %+v err=%v", orders, err)

		pAudits, err := r.ListPolicyAudit()
		testassert.False(t, err != nil || len(pAudits) != 1, "ListPolicyAudit mismatch: %+v err=%v", pAudits, err)

		bAudits, err := r.ListBindingAudit()
		testassert.False(t, err != nil || len(bAudits) != 1, "ListBindingAudit mismatch: %+v err=%v", bAudits, err)

		pEvents, err := r.ListPendingControlEvents()
		testassert.False(t, err != nil || len(pEvents) != 1 || pEvents[0].EventKey != "evt-1", "ListPendingControlEvents mismatch: %+v err=%v", pEvents, err)

		rec, found, err := r.GetReceipt("k1")
		testassert.False(t, err != nil || !found || rec.HTTPStatus != 200, "GetReceipt mismatch: %+v found=%v err=%v", rec, found, err)

		imp, found, err := r.GetImportRecord("snap1")
		testassert.False(t, err != nil || !found || imp.Snapshot != "snap1", "GetImportRecord mismatch: %+v found=%v err=%v", imp, found, err)

		return nil
	}))

	var count int
	testassert.NoErr(t, store.Read(ctx, func(r *ReadTx) error {
		ids, err := r.ListGroupIDs()
		testassert.NoErr(t, err)
		count = len(ids)
		if !slices.Contains(ids, ServiceControlGroup) || !slices.Contains(ids, V1IssueResultsGroup) {
			t.Fatalf("unexpected group IDs: %v", ids)
		}
		return nil
	}), "ListGroupIDs")
	testassert.Eq(t, count, 2, "want 2 groups, got %d", count)
}

func TestSQLiteOpenStoreWhileAnotherStoreHoldsLiveHandle(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, ProjectStoreFilename)

	first, err := OpenStore(dbPath)
	testassert.NoErr(t, err, "OpenStore first")
	defer first.Close()

	taskID := "20261218-live-open-task"
	testassert.NoErr(t, first.Write(ctx, func(tx *Tx) error {
		return tx.PutTaskRaw(taskID, "todo", 1, "op-live-1", false, testCardSpec("Live Handle Task", ""), "null")
	}), "Write via first")

	second, err := OpenStore(dbPath)
	testassert.NoErr(t, err, "OpenStore second while first is active")
	defer second.Close()

	var gotTitle string
	testassert.NoErr(t, second.Read(ctx, func(r *ReadTx) error {
		snap, err := r.Snapshot(taskID)
		if err != nil {
			return err
		}
		gotTitle = TitleFrom(snap.Text)
		return nil
	}), "Read via second")
	testassert.Eq(t, gotTitle, "Live Handle Task")

	var snapTitle string
	testassert.NoErr(t, WithReadOnlySnapshotContext(ctx, dbPath, func(r *ReadTx) error {
		snap, err := r.Snapshot(taskID)
		if err != nil {
			return err
		}
		snapTitle = TitleFrom(snap.Text)
		return nil
	}), "WithReadOnlySnapshotContext while two stores are active")
	testassert.Eq(t, snapTitle, "Live Handle Task")
}

func TestSQLiteOpenStoreFastValidationAndIntegrityCheck(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	t.Run("garbage_bytes_rejected_without_writes", func(t *testing.T) {
		dir := t.TempDir()
		dbPath := filepath.Join(dir, ProjectStoreFilename)
		payload := []byte("not a valid sqlite database")
		testassert.NoErr(t, os.WriteFile(dbPath, payload, 0o600))

		_, err := OpenStore(dbPath)
		testassert.ErrIs(t, err, ErrStoreCorrupt)
		after, readErr := os.ReadFile(dbPath)
		testassert.NoErr(t, readErr)
		testassert.True(t, bytes.Equal(after, payload), "corrupt file bytes were modified")
		_, walErr := os.Stat(dbPath + "-wal")
		testassert.ErrIs(t, walErr, os.ErrNotExist)
	})

	t.Run("unsupported_schema_in_clean_and_wal_rejected_without_writes", func(t *testing.T) {
		dir := t.TempDir()
		dbPath := filepath.Join(dir, ProjectStoreFilename)
		store, err := OpenStore(dbPath)
		testassert.NoErr(t, err)
		_, err = store.writer.ExecContext(ctx, `UPDATE project_meta SET value = '99' WHERE key = ?`, metaKeySchemaVersion)
		testassert.NoErr(t, err)
		testassert.NoErr(t, store.Close())

		before, err := os.ReadFile(dbPath)
		testassert.NoErr(t, err)
		_, err = OpenStore(dbPath)
		testassert.ErrIs(t, err, ErrUnsupportedStoreSchema)
		after, err := os.ReadFile(dbPath)
		testassert.NoErr(t, err)
		testassert.True(t, bytes.Equal(after, before), "unsupported schema file bytes were modified")

		walSrcDir := t.TempDir()
		walSrcPath := filepath.Join(walSrcDir, ProjectStoreFilename)
		live, err := OpenStore(walSrcPath)
		testassert.NoErr(t, err)
		_, err = live.writer.ExecContext(ctx, `PRAGMA wal_autocheckpoint = 0`)
		testassert.NoErr(t, err)
		_, err = live.writer.ExecContext(ctx, `UPDATE project_meta SET value = '99' WHERE key = ?`, metaKeySchemaVersion)
		testassert.NoErr(t, err)

		crashDir := t.TempDir()
		crashPath := filepath.Join(crashDir, ProjectStoreFilename)
		mainBytes, err := os.ReadFile(walSrcPath)
		testassert.NoErr(t, err)
		walBytes, err := os.ReadFile(walSrcPath + "-wal")
		testassert.NoErr(t, err)
		testassert.NotEq(t, len(walBytes), 0)
		testassert.NoErr(t, os.WriteFile(crashPath, mainBytes, 0o600))
		testassert.NoErr(t, os.WriteFile(crashPath+"-wal", walBytes, 0o600))
		testassert.NoErr(t, live.Close())

		_, err = OpenStore(crashPath)
		testassert.ErrIs(t, err, ErrUnsupportedStoreSchema)
		_, shmErr := os.Stat(crashPath + "-shm")
		testassert.ErrIs(t, shmErr, os.ErrNotExist)
	})

	t.Run("missing_rename_audit_created_once_and_missing_required_table_rejected", func(t *testing.T) {
		dir := t.TempDir()
		dbPath := filepath.Join(dir, ProjectStoreFilename)
		store, err := OpenStore(dbPath)
		testassert.NoErr(t, err)
		_, err = store.writer.ExecContext(ctx, `DROP TABLE rename_audit`)
		testassert.NoErr(t, err)
		testassert.NoErr(t, store.Close())

		reopened, err := OpenStore(dbPath)
		testassert.NoErr(t, err)
		testassert.NoErr(t, reopened.IntegrityCheck(ctx))
		var tableName string
		testassert.NoErr(t, reopened.writer.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'rename_audit'`).Scan(&tableName))
		testassert.Eq(t, tableName, "rename_audit")
		_, err = reopened.writer.ExecContext(ctx, `DROP TABLE tasks_fts`)
		testassert.NoErr(t, err)
		testassert.NoErr(t, reopened.Close())

		_, err = OpenStore(dbPath)
		testassert.ErrIs(t, err, ErrStoreCorrupt)
	})

	t.Run("integrity_check_detects_fts_drift", func(t *testing.T) {
		dir := t.TempDir()
		dbPath := filepath.Join(dir, ProjectStoreFilename)
		store, err := OpenStore(dbPath)
		testassert.NoErr(t, err)
		testassert.NoErr(t, store.Write(ctx, func(tx *Tx) error {
			return tx.PutTaskRaw("20261228-fts-check-task", "todo", 1, "op-1", false, testCardSpec("FTS Drift Title", ""), "null")
		}))
		testassert.NoErr(t, store.IntegrityCheck(ctx))
		_, err = store.writer.ExecContext(ctx, `DROP TRIGGER tasks_update`)
		testassert.NoErr(t, err)
		_, err = store.writer.ExecContext(ctx, `UPDATE tasks SET title = 'Tampered Without Trigger' WHERE task_id = '20261228-fts-check-task'`)
		testassert.NoErr(t, err)
		testassert.ErrIs(t, store.IntegrityCheck(ctx), ErrStoreCorrupt)
		testassert.NoErr(t, store.Close())
	})
}

func TestSQLitePrefixRangeQueriesAndGroupContents(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := openMemStore(t)

	taskID := "20261228-prefix-range-task"
	testassert.NoErr(t, store.Write(ctx, func(tx *Tx) error {
		testassert.NoErr(t, tx.PutTaskRaw(taskID, "working", 1, "op-1", false, testCardSpec("Prefix Range", ""), "null"))
		for _, p := range []string{
			"notes/a_1.md",
			"notes/a%2.md",
			"notes/ab.md",
			"notes/B.md",
			"notes0/outside.md",
		} {
			testassert.NoErr(t, tx.PutDocumentNoBump(taskID, p, []byte(p)))
		}
		for _, p := range []string{
			"runs/r1/run.json",
			"runs/r1/report.md",
			"runs/r2/run.json",
			"runs0/other/run.json",
			"Runs/upper/run.json",
			"plans/p_1.json",
			"plans/p%2.json",
			"plans/中文.json",
		} {
			testassert.NoErr(t, tx.PutGroupDocument(ReviewControlGroup, p, []byte("body:"+p)))
		}
		return nil
	}))

	testassert.NoErr(t, store.Read(ctx, func(r *ReadTx) error {
		taskDocs, err := r.ListDocumentsWithPrefix(taskID, "notes/a_")
		testassert.NoErr(t, err)
		testassert.DeepEq(t, taskDocs, []string{"notes/a_1.md"})

		pctDocs, err := r.ListDocumentsWithPrefix(taskID, "notes/a%")
		testassert.NoErr(t, err)
		testassert.DeepEq(t, pctDocs, []string{"notes/a%2.md"})

		notesDocs, err := r.ListDocumentsWithPrefix(taskID, "notes/")
		testassert.NoErr(t, err)
		testassert.DeepEq(t, notesDocs, []string{"notes/B.md", "notes/a%2.md", "notes/a_1.md", "notes/ab.md"})

		runJSONs, err := r.ListGroupDocumentContents(ReviewControlGroup, "runs/", "/run.json")
		testassert.NoErr(t, err)
		testassert.Eq(t, len(runJSONs), 2)
		testassert.Eq(t, runJSONs[0].Path, "runs/r1/run.json")
		testassert.Eq(t, string(runJSONs[0].Content), "body:runs/r1/run.json")
		testassert.Eq(t, runJSONs[1].Path, "runs/r2/run.json")

		utf8Docs, err := r.ListGroupDocumentContents(ReviewControlGroup, "plans/", "中文.json")
		testassert.NoErr(t, err)
		testassert.Eq(t, len(utf8Docs), 1)
		testassert.Eq(t, utf8Docs[0].Path, "plans/中文.json")

		hasRuns, err := r.HasGroupDocumentPrefix(ReviewControlGroup, "runs/")
		testassert.NoErr(t, err)
		testassert.True(t, hasRuns)

		hasExcl, err := r.HasGroupDocumentPrefix(ReviewControlGroup, "exclusions/")
		testassert.NoErr(t, err)
		testassert.False(t, hasExcl)
		return nil
	}))

	testassert.NoErr(t, store.Write(ctx, func(tx *Tx) error {
		n, _, err := tx.DeleteDocumentsWithPrefix(taskID, "notes/")
		testassert.NoErr(t, err)
		testassert.Eq(t, n, 4)

		gn, _, err := tx.DeleteGroupPrefix(ReviewControlGroup, "runs/")
		testassert.NoErr(t, err)
		testassert.Eq(t, gn, 3)
		return nil
	}))

	testassert.NoErr(t, store.Read(ctx, func(r *ReadTx) error {
		leftTaskDocs, err := r.ListDocuments(taskID)
		testassert.NoErr(t, err)
		testassert.DeepEq(t, leftTaskDocs, []string{"notes0/outside.md", "spec.md"})

		hasRuns, err := r.HasGroupDocumentPrefix(ReviewControlGroup, "runs/")
		testassert.NoErr(t, err)
		testassert.False(t, hasRuns)

		leftRuns0, err := r.ListGroupDocuments(ReviewControlGroup, "runs0/")
		testassert.NoErr(t, err)
		testassert.DeepEq(t, leftRuns0, []string{"runs0/other/run.json"})

		leftUpper, err := r.ListGroupDocuments(ReviewControlGroup, "Runs/")
		testassert.NoErr(t, err)
		testassert.DeepEq(t, leftUpper, []string{"Runs/upper/run.json"})
		return nil
	}))
}

func TestSQLitePruneArchivedFastPathsAndTargetedChecks(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := openMemStore(t)

	doneID := "20261228-done-keep-task"
	archID := "20261228-arch-prune-task"
	testassert.NoErr(t, store.Write(ctx, func(tx *Tx) error {
		testassert.NoErr(t, tx.PutTaskRaw(doneID, "done", 1, "op-1", true, testCardSpec("Done Task", ""), "null"))
		doneRun, err := json.Marshal(ReviewRun{Schema: 1, ReviewInput: ReviewInput{RunID: "done-run", BatchID: "done-batch", TaskIDs: []string{doneID}}})
		testassert.NoErr(t, err)
		return tx.PutGroupDocument(ReviewControlGroup, "runs/done-run/run.json", doneRun)
	}))

	testassert.NoErr(t, store.Read(ctx, func(r *ReadTx) error {
		needs, err := r.NeedsArchivePrune()
		testassert.NoErr(t, err)
		testassert.False(t, needs, "no archived tasks should report NeedsArchivePrune=false")
		return nil
	}))

	testassert.NoErr(t, store.Write(ctx, func(tx *Tx) error {
		testassert.NoErr(t, tx.PutTaskRaw(archID, "archived", 1, "op-2", true, testCardSpec("Archived Task", ""), "null"))
		archRun, err := json.Marshal(ReviewRun{Schema: 1, ReviewInput: ReviewInput{RunID: "arch-run", BatchID: "arch-batch", TaskIDs: []string{archID}}})
		testassert.NoErr(t, err)
		testassert.NoErr(t, tx.PutGroupDocument(ReviewControlGroup, "runs/arch-run/run.json", archRun))
		testassert.NoErr(t, tx.PutDocumentNoBump(archID, "reviews/arch-run/report.md", []byte("report")))
		testassert.NoErr(t, tx.PutGroupDocument(TaskStartControlGroup, archID+"/start.json", []byte(`{}`)))
		testassert.NoErr(t, tx.PutGroupDocument(PruneControlGroup, "pending/"+archID+".json", []byte(`{"schema":1,"task_id":"`+archID+`","at":"2026-12-28 00:00"}`)))
		return nil
	}))

	testassert.NoErr(t, store.Read(ctx, func(r *ReadTx) error {
		needs, err := r.NeedsArchivePrune()
		testassert.NoErr(t, err)
		testassert.True(t, needs, "unpruned archived task should report NeedsArchivePrune=true")
		return nil
	}))

	var report PruneReport
	testassert.NoErr(t, store.Write(ctx, func(tx *Tx) error {
		var err error
		report, err = tx.PruneArchived()
		return err
	}))
	testassert.DeepEq(t, report.Runs, []string{"arch-run"})
	testassert.DeepEq(t, report.Tasks, []string{archID})

	testassert.NoErr(t, store.Read(ctx, func(r *ReadTx) error {
		needs, err := r.NeedsArchivePrune()
		testassert.NoErr(t, err)
		testassert.False(t, needs, "already-pruned archived task should report NeedsArchivePrune=false")

		_, doneRunExists, err := r.ReadGroupDocument(ReviewControlGroup, "runs/done-run/run.json")
		testassert.NoErr(t, err)
		testassert.True(t, doneRunExists, "done task run must remain intact")
		return nil
	}))
}

func testCardSpecWithTimes(title, createdAt, startedAt, finishedAt string) string {
	spec := testCardSpec(title, "")
	spec = strings.Replace(spec, "- CREATED_AT: 2026-12-15 10:00\n", "- CREATED_AT: "+createdAt+"\n", 1)
	if startedAt != "" {
		spec = strings.Replace(spec, "- STARTED_AT:\n", "- STARTED_AT: "+startedAt+"\n", 1)
	}
	if finishedAt != "" {
		spec = strings.Replace(spec, "- FINISHED_AT:\n", "- FINISHED_AT: "+finishedAt+"\n", 1)
	}
	return spec
}

func TestSQLiteRepairStaleStateRanksOnOpen(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), ProjectStoreFilename)
	store, err := OpenStore(dbPath)
	testassert.NoErr(t, err)

	type seedTask struct {
		id, state, stamp string
	}
	seeds := []seedTask{
		{"20261201-backlog-task", "backlog", "2026-12-01 09:00"},
		{"20261201-todo-task", "todo", "2026-12-01 10:00"},
		{"20261201-working-task", "working", "2026-12-01 11:00"},
		{"20261201-handed-off-task", "handed_off", "2026-12-01 12:00"},
		{"20261201-review-task", "review", "2026-12-01 13:00"},
		{"20261201-done-old-a-task", "done", "2026-12-01 10:00"},
		{"20261202-done-old-b-task", "done", "2026-12-02 10:00"},
		{"20261203-done-tie-a-task", "done", "2026-12-03 10:00"},
		{"20261203-done-tie-b-task", "done", "2026-12-03 10:00"},
		{"20261204-done-new-task", "done", "2026-12-04 10:00"},
		{"20261201-archived-task", "archived", "2026-12-01 14:00"},
		{"20261201-trash-task", "trash", "2026-12-01 15:00"},
	}
	testassert.NoErr(t, store.Write(ctx, func(tx *Tx) error {
		for i, s := range seeds {
			spec := testCardSpecWithTimes("Title "+s.id, s.stamp, s.stamp, s.stamp)
			if err := tx.PutTaskRaw(s.id, s.state, uint64(i+1), fmt.Sprintf("op-%d", i+1), false, spec, "null"); err != nil {
				return err
			}
		}
		return tx.PutDocumentNoBump("20261201-done-old-a-task", "plan.md", []byte("plan body"))
	}))

	staleUpdates := []struct {
		query string
		args  []any
	}{
		{`UPDATE tasks SET state_rank = 3 WHERE state = 'review'`, nil},
		{`UPDATE tasks SET state_rank = 4 WHERE task_id IN (?, ?, ?)`, []any{"20261201-done-old-a-task", "20261202-done-old-b-task", "20261203-done-tie-a-task"}},
		{`UPDATE tasks SET state_rank = 5 WHERE state = 'archived'`, nil},
		{`UPDATE tasks SET state_rank = 6 WHERE state = 'trash'`, nil},
	}
	for _, u := range staleUpdates {
		_, err = store.writer.ExecContext(ctx, u.query, u.args...)
		testassert.NoErr(t, err)
	}

	readTaskSnapshot := func(s *Store) ([]string, []string) {
		var taskRows []string
		rows, err := s.writer.QueryContext(ctx, `SELECT task_id, state, kind, revision, operation_id, contract_frozen, title, type, difficulty, risk, scale, task_group, submitter, request, assignee, decision_mode, owner, session, window, created_at, started_at, completed_at, display_time, result, claim_json FROM tasks ORDER BY task_id`)
		testassert.NoErr(t, err)
		defer rows.Close()
		for rows.Next() {
			var cols [25]string
			ptrs := make([]any, len(cols))
			for i := range cols {
				ptrs[i] = &cols[i]
			}
			testassert.NoErr(t, rows.Scan(ptrs...))
			taskRows = append(taskRows, strings.Join(cols[:], "\x00"))
		}
		testassert.NoErr(t, rows.Err())

		var docRows []string
		dRows, err := s.writer.QueryContext(ctx, `SELECT task_id, path, content, updated_at FROM task_documents ORDER BY task_id, path`)
		testassert.NoErr(t, err)
		defer dRows.Close()
		for dRows.Next() {
			var id, p, updated string
			var content []byte
			testassert.NoErr(t, dRows.Scan(&id, &p, &content, &updated))
			docRows = append(docRows, id+"\x00"+p+"\x00"+string(content)+"\x00"+updated)
		}
		testassert.NoErr(t, dRows.Err())
		return taskRows, docRows
	}

	beforeTasks, beforeDocs := readTaskSnapshot(store)
	testassert.NoErr(t, store.Close())

	reopened, err := OpenStore(dbPath)
	testassert.NoErr(t, err)
	testassert.NoErr(t, reopened.IntegrityCheck(ctx))

	rankRows, err := reopened.writer.QueryContext(ctx, `SELECT task_id, state, state_rank FROM tasks`)
	testassert.NoErr(t, err)
	seenRanks := 0
	for rankRows.Next() {
		var id, state string
		var rank int
		testassert.NoErr(t, rankRows.Scan(&id, &state, &rank))
		testassert.Eq(t, rank, slices.Index(States, state), "state_rank for "+id)
		seenRanks++
	}
	testassert.NoErr(t, rankRows.Err())
	testassert.NoErr(t, rankRows.Close())
	testassert.Eq(t, seenRanks, len(seeds))

	doneRows, _, err := reopened.ListTasks(ctx, TaskListQuery{State: "done"}, nil)
	testassert.NoErr(t, err)
	doneIDs := make([]string, len(doneRows))
	for i, r := range doneRows {
		doneIDs[i] = r.Summary.TaskID
	}
	testassert.DeepEq(t, doneIDs, []string{
		"20261204-done-new-task",
		"20261203-done-tie-b-task",
		"20261203-done-tie-a-task",
		"20261202-done-old-b-task",
		"20261201-done-old-a-task",
	})

	allRows, _, err := reopened.ListTasks(ctx, TaskListQuery{}, nil)
	testassert.NoErr(t, err)
	allIDs := make([]string, len(allRows))
	for i, r := range allRows {
		allIDs[i] = r.Summary.TaskID
	}
	testassert.DeepEq(t, allIDs, []string{
		"20261201-backlog-task",
		"20261201-todo-task",
		"20261201-working-task",
		"20261201-handed-off-task",
		"20261201-review-task",
		"20261204-done-new-task",
		"20261203-done-tie-b-task",
		"20261203-done-tie-a-task",
		"20261202-done-old-b-task",
		"20261201-done-old-a-task",
		"20261201-archived-task",
		"20261201-trash-task",
	})

	var paged []TaskRow
	var after *TaskPosition
	for {
		page, hasMore, err := reopened.ListTasks(ctx, TaskListQuery{Limit: 3}, after)
		testassert.NoErr(t, err)
		paged = append(paged, page...)
		if !hasMore {
			break
		}
		pos := page[len(page)-1].Position()
		after = &pos
	}
	testassert.DeepEq(t, paged, allRows)

	afterTasks, afterDocs := readTaskSnapshot(reopened)
	testassert.DeepEq(t, afterTasks, beforeTasks)
	testassert.DeepEq(t, afterDocs, beforeDocs)

	_, err = reopened.writer.ExecContext(ctx, `CREATE TRIGGER deny_tasks_update BEFORE UPDATE ON tasks BEGIN SELECT RAISE(ABORT, 'unexpected update'); END`)
	testassert.NoErr(t, err)
	testassert.NoErr(t, reopened.Close())

	third, err := OpenStore(dbPath)
	testassert.NoErr(t, err)
	testassert.NoErr(t, third.Close())
}
