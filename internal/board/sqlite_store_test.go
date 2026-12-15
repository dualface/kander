package board

import (
	"errors"
	"fmt"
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
	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), ProjectStoreFilename)
	store, err := OpenStore(dbPath)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()

	taskID := "20261215-alpha-task"
	err = store.Write(ctx, func(tx *Tx) error {
		if err := tx.PutTaskRaw(taskID, "backlog", 1, "op-1", false, testCardSpec("Alpha Feature", ""), "null"); err != nil {
			return err
		}
		if err := tx.PutDocumentNoBump(taskID, "notes/design.md", []byte("keep me intact")); err != nil {
			return err
		}
		return tx.PutDocument(taskID, "spec.md", []byte(testCardSpec("Alpha Feature Updated", "")))
	})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}

	err = store.Read(ctx, func(r *ReadTx) error {
		snap, err := r.Snapshot(taskID)
		if err != nil {
			return err
		}
		if snap.Revision != 2 {
			t.Fatalf("want revision 2, got %d", snap.Revision)
		}
		if TitleFrom(snap.Text) != "Alpha Feature Updated" {
			t.Fatalf("unexpected title: %q", TitleFrom(snap.Text))
		}
		doc, found, err := r.ReadDocument(taskID, "notes/design.md")
		if err != nil {
			return err
		}
		if !found || string(doc) != "keep me intact" {
			t.Fatalf("expected attachment preserved across ON CONFLICT DO UPDATE, got found=%v content=%q", found, string(doc))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}

	err = store.Write(ctx, func(tx *Tx) error {
		if err := tx.PutDocument(taskID, "notes/temp.md", []byte("should rollback")); err != nil {
			return err
		}
		return errors.New("abort transaction")
	})
	if err == nil {
		t.Fatal("expected rollback error")
	}

	err = store.Read(ctx, func(r *ReadTx) error {
		_, found, err := r.ReadDocument(taskID, "notes/temp.md")
		if err != nil {
			return err
		}
		if found {
			t.Fatal("rolled-back document must not exist")
		}
		snap, err := r.Snapshot(taskID)
		if err != nil {
			return err
		}
		if snap.Revision != 2 {
			t.Fatalf("expected revision unchanged at 2 after rollback, got %d", snap.Revision)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Read after rollback: %v", err)
	}

	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("second Close should be idempotent: %v", err)
	}

	reopened, err := OpenStore(dbPath)
	if err != nil {
		t.Fatalf("reopen OpenStore: %v", err)
	}
	defer reopened.Close()
	snap, err := reopened.ReadSnapshot(ctx, taskID)
	if err != nil {
		t.Fatalf("ReadSnapshot after reopen: %v", err)
	}
	if snap.Revision != 2 {
		t.Fatalf("want revision 2 after reopen, got %d", snap.Revision)
	}
}

func TestSQLiteOpenMemoryParallelIsolation(t *testing.T) {
	for i := range 4 {
		t.Run(fmt.Sprintf("mem-%d", i), func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			store, err := OpenMemory()
			if err != nil {
				t.Fatalf("OpenMemory: %v", err)
			}
			defer store.Close()

			taskID := fmt.Sprintf("20261215-mem%d-task", i)
			if err := store.Write(ctx, func(tx *Tx) error {
				return tx.PutTaskRaw(taskID, "backlog", 1, "op", false, testCardSpec(fmt.Sprintf("Title %d", i), ""), "null")
			}); err != nil {
				t.Fatalf("Write: %v", err)
			}

			rows, _, err := store.ListTasks(ctx, TaskListQuery{}, nil)
			if err != nil {
				t.Fatalf("ListTasks: %v", err)
			}
			if len(rows) != 1 || rows[0].Summary.TaskID != taskID {
				t.Fatalf("expected isolated memory store with only %s, got %+v", taskID, rows)
			}
		})
	}
}

func TestSQLiteMaxUint64RevisionAndOverflow(t *testing.T) {
	ctx := t.Context()
	store, err := OpenMemory()
	if err != nil {
		t.Fatalf("OpenMemory: %v", err)
	}
	defer store.Close()

	taskID := "20261215-maxrev-task"
	maxRev := uint64(math.MaxUint64)
	err = store.Write(ctx, func(tx *Tx) error {
		if err := tx.PutTaskRaw(taskID, "working", maxRev, "op-max", true, testCardSpec("Max Revision", ""), "null"); err != nil {
			return err
		}
		if err := tx.PutPolicy(StoredPolicy{
			Epoch:      "ep-1",
			Revision:   maxRev,
			ValuesJSON: `{"agent_language":"zh-CN"}`,
			UpdatedAt:  "2026-12-15T10:00:00Z",
			UpdatedBy:  "alice",
		}); err != nil {
			return err
		}
		return tx.PutClaim(StoredClaim{
			TaskID:     taskID,
			Generation: maxRev,
			Status:     "active",
			Payload:    []byte(`{"generation":18446744073709551615}`),
		})
	})
	if err != nil {
		t.Fatalf("Write max uint64: %v", err)
	}

	err = store.Read(ctx, func(r *ReadTx) error {
		snap, err := r.Snapshot(taskID)
		if err != nil {
			return err
		}
		if snap.Revision != maxRev {
			t.Fatalf("want task revision %d, got %d", maxRev, snap.Revision)
		}
		access, found, err := r.TaskAccess(taskID)
		if err != nil || !found || access.Revision != maxRev {
			t.Fatalf("TaskAccess max uint64 mismatch: found=%v rev=%d err=%v", found, access.Revision, err)
		}
		pol, found, err := r.GetPolicy()
		if err != nil || !found || pol.Revision != maxRev {
			t.Fatalf("GetPolicy max uint64 mismatch: found=%v rev=%d err=%v", found, pol.Revision, err)
		}
		claim, found, err := r.GetClaim(taskID)
		if err != nil || !found || claim.Generation != maxRev {
			t.Fatalf("GetClaim max uint64 mismatch: found=%v gen=%d err=%v", found, claim.Generation, err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Read max uint64: %v", err)
	}

	err = store.Write(ctx, func(tx *Tx) error {
		return tx.PutDocument(taskID, "notes.md", []byte("overflow"))
	})
	if err == nil {
		t.Fatal("expected revision overflow error at math.MaxUint64")
	}
}

func TestSQLiteFTS5TrigramShortLikeAndKeysetPagination(t *testing.T) {
	ctx := t.Context()
	store, err := OpenMemory()
	if err != nil {
		t.Fatalf("OpenMemory: %v", err)
	}
	defer store.Close()

	err = store.Write(ctx, func(tx *Tx) error {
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
			if err := tx.PutTaskRaw(c.id, c.state, 1, "op", false, testCardSpec(c.title, c.group), "null"); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed tasks: %v", err)
	}

	rows, more, err := store.ListTasks(ctx, TaskListQuery{Search: `trigram`}, nil)
	if err != nil || more || len(rows) != 1 || rows[0].Summary.TaskID != "20261215-c1-task" {
		t.Fatalf("FTS5 ASCII search mismatch: rows=%+v more=%v err=%v", rows, more, err)
	}

	rows, _, err = store.ListTasks(ctx, TaskListQuery{Search: `"trigram"`}, nil)
	if err != nil || len(rows) != 1 || rows[0].Summary.TaskID != "20261215-c1-task" {
		t.Fatalf("FTS5 quoted search mismatch: rows=%+v err=%v", rows, err)
	}

	rows, _, err = store.ListTasks(ctx, TaskListQuery{Search: `全文检`}, nil)
	if err != nil || len(rows) != 1 || rows[0].Summary.TaskID != "20261215-c3-task" {
		t.Fatalf("FTS5 CJK trigram search mismatch: rows=%+v err=%v", rows, err)
	}

	rows, _, err = store.ListTasks(ctx, TaskListQuery{Search: `AB`}, nil)
	if err != nil || len(rows) != 1 || rows[0].Summary.TaskID != "20261215-c4-task" {
		t.Fatalf("short LIKE search mismatch: rows=%+v err=%v", rows, err)
	}

	rows, _, err = store.ListTasks(ctx, TaskListQuery{Search: `%`}, nil)
	if err != nil || len(rows) != 1 || rows[0].Summary.TaskID != "20261215-c2-task" {
		t.Fatalf("escaped %% LIKE search mismatch: rows=%+v err=%v", rows, err)
	}

	rows, _, err = store.ListTasks(ctx, TaskListQuery{Search: `_`}, nil)
	if err != nil || len(rows) != 1 || rows[0].Summary.TaskID != "20261215-c2-task" {
		t.Fatalf("escaped _ LIKE search mismatch: rows=%+v err=%v", rows, err)
	}

	rows, _, err = store.ListTasks(ctx, TaskListQuery{Search: `\`}, nil)
	if err != nil || len(rows) != 1 || rows[0].Summary.TaskID != "20261215-c2-task" {
		t.Fatalf("escaped backslash LIKE search mismatch: rows=%+v err=%v", rows, err)
	}

	var allIDs []string
	var after *TaskPosition
	for {
		page, hasMore, err := store.ListTasks(ctx, TaskListQuery{Limit: 2}, after)
		if err != nil {
			t.Fatalf("paginated ListTasks: %v", err)
		}
		for _, r := range page {
			allIDs = append(allIDs, r.Summary.TaskID)
		}
		if !hasMore {
			break
		}
		pos := page[len(page)-1].Position()
		after = &pos
	}
	if len(allIDs) != 4 {
		t.Fatalf("expected 4 unique paginated tasks, got %v", allIDs)
	}
}

func TestSQLiteSingleWriterMultiReaderRace(t *testing.T) {
	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), ProjectStoreFilename)
	store, err := OpenStore(dbPath)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()

	taskID := "20261215-race-task"
	if err := store.Write(ctx, func(tx *Tx) error {
		return tx.PutTaskRaw(taskID, "working", 1, "op-0", false, testCardSpec("Race Seed", ""), "null")
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 16)

	for w := range 3 {
		wg.Go(func() {
			for step := range 15 {
				err := store.Write(ctx, func(tx *Tx) error {
					doc := fmt.Sprintf("w%d-s%d", w, step)
					if err := tx.PutDocument(taskID, "notes/"+doc+".md", []byte(doc)); err != nil {
						return err
					}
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
	if err != nil {
		t.Fatalf("final ReadSnapshot: %v", err)
	}
	if snap.Revision != 46 {
		t.Fatalf("want final revision 46, got %d", snap.Revision)
	}
	var outboxCount int
	if err := store.Read(ctx, func(r *ReadTx) error {
		entries, err := r.ListOutbox(0)
		if err != nil {
			return err
		}
		outboxCount = len(entries)
		return nil
	}); err != nil {
		t.Fatalf("ListOutbox: %v", err)
	}
	if outboxCount != 45 {
		t.Fatalf("want 45 atomic outbox rows, got %d", outboxCount)
	}
}

func TestSQLiteSidecarSafetySymlinkAndOrphanRejection(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, ProjectStoreFilename)

	if err := os.WriteFile(dbPath+"-wal", []byte("orphan"), 0o600); err != nil {
		t.Fatalf("write orphan wal: %v", err)
	}
	if _, err := OpenStore(dbPath); !errors.Is(err, ErrStoreCorrupt) {
		t.Fatalf("expected ErrStoreCorrupt for orphan -wal, got %v", err)
	}
	if err := WithReadOnlySnapshot(dbPath, func(*ReadTx) error { return nil }); !errors.Is(err, ErrStoreCorrupt) {
		t.Fatalf("expected ErrStoreCorrupt in snapshot for orphan -wal, got %v", err)
	}
	if err := os.Remove(dbPath + "-wal"); err != nil {
		t.Fatalf("remove orphan wal: %v", err)
	}

	if runtime.GOOS != "windows" {
		store, err := OpenStore(dbPath)
		if err != nil {
			t.Fatalf("OpenStore: %v", err)
		}
		if err := store.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		target := filepath.Join(dir, "other")
		if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
			t.Fatalf("write target: %v", err)
		}
		if err := os.Symlink(target, dbPath+"-wal"); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		if _, err := OpenStore(dbPath); err == nil {
			t.Fatal("expected symlink sidecar rejection in OpenStore")
		}
		if err := WithReadOnlySnapshot(dbPath, func(*ReadTx) error { return nil }); err == nil {
			t.Fatal("expected symlink sidecar rejection in WithReadOnlySnapshot")
		}
	}
}

func TestSQLiteWithReadOnlySnapshotZeroWriteModes(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, ProjectStoreFilename)

	store, err := OpenStore(dbPath)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	taskID := "20261215-snap-task"
	if err := store.Write(ctx, func(tx *Tx) error {
		return tx.PutTaskRaw(taskID, "todo", 1, "op-1", false, testCardSpec("Snapshot Initial", ""), "null")
	}); err != nil {
		t.Fatalf("Write initial: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	entriesBefore, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir before: %v", err)
	}
	statBefore, err := os.Stat(dbPath)
	if err != nil {
		t.Fatalf("Stat before: %v", err)
	}

	if runtime.GOOS != "windows" {
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatalf("Chmod 0500: %v", err)
		}
		defer os.Chmod(dir, 0o700)
	}

	var gotTitle string
	if err := WithReadOnlySnapshot(dbPath, func(r *ReadTx) error {
		snap, err := r.Snapshot(taskID)
		if err != nil {
			return err
		}
		gotTitle = TitleFrom(snap.Text)
		return nil
	}); err != nil {
		t.Fatalf("WithReadOnlySnapshot on cleanly closed 0500 dir: %v", err)
	}
	if gotTitle != "Snapshot Initial" {
		t.Fatalf("unexpected title: %q", gotTitle)
	}

	entriesAfter, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir after: %v", err)
	}
	if len(entriesBefore) != len(entriesAfter) {
		t.Fatalf("expected zero files created on read-only snapshot, before=%d after=%d", len(entriesBefore), len(entriesAfter))
	}
	statAfter, err := os.Stat(dbPath)
	if err != nil {
		t.Fatalf("Stat after: %v", err)
	}
	if !statBefore.ModTime().Equal(statAfter.ModTime()) {
		t.Fatalf("expected db mtime unchanged: before=%v after=%v", statBefore.ModTime(), statAfter.ModTime())
	}

	if runtime.GOOS != "windows" {
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Fatalf("restore chmod: %v", err)
		}
	}

	liveStore, err := OpenStore(dbPath)
	if err != nil {
		t.Fatalf("reopen liveStore: %v", err)
	}
	defer liveStore.Close()
	if err := liveStore.Write(ctx, func(tx *Tx) error {
		return tx.PutDocument(taskID, "spec.md", []byte(testCardSpec("Snapshot Live WAL", "")))
	}); err != nil {
		t.Fatalf("Write live WAL: %v", err)
	}

	var liveTitle string
	if err := WithReadOnlySnapshot(dbPath, func(r *ReadTx) error {
		snap, err := r.Snapshot(taskID)
		if err != nil {
			return err
		}
		liveTitle = TitleFrom(snap.Text)
		return nil
	}); err != nil {
		t.Fatalf("WithReadOnlySnapshot on live WAL: %v", err)
	}
	if liveTitle != "Snapshot Live WAL" {
		t.Fatalf("expected live WAL title, got %q", liveTitle)
	}

	crashDir := t.TempDir()
	crashDB := filepath.Join(crashDir, ProjectStoreFilename)
	mainBytes, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatalf("read main db: %v", err)
	}
	if err := os.WriteFile(crashDB, mainBytes, 0o600); err != nil {
		t.Fatalf("write crash main db: %v", err)
	}
	walBytes, err := os.ReadFile(dbPath + "-wal")
	if err != nil {
		t.Fatalf("read wal: %v", err)
	}
	if len(walBytes) == 0 {
		t.Fatal("expected non-empty live -wal for offline crash copy test")
	}
	if err := os.WriteFile(crashDB+"-wal", walBytes, 0o600); err != nil {
		t.Fatalf("write crash wal: %v", err)
	}

	if runtime.GOOS != "windows" {
		if err := os.Chmod(crashDir, 0o500); err != nil {
			t.Fatalf("chmod crashDir 0500: %v", err)
		}
		defer os.Chmod(crashDir, 0o700)
	}

	var crashTitle string
	if err := WithReadOnlySnapshot(crashDB, func(r *ReadTx) error {
		snap, err := r.Snapshot(taskID)
		if err != nil {
			return err
		}
		crashTitle = TitleFrom(snap.Text)
		return nil
	}); err != nil {
		t.Fatalf("WithReadOnlySnapshot on offline -wal without -shm: %v", err)
	}
	if crashTitle != "Snapshot Live WAL" {
		t.Fatalf("expected offline WAL title, got %q", crashTitle)
	}
	if _, err := os.Stat(crashDB + "-shm"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("WithReadOnlySnapshot must never create -shm, stat err=%v", err)
	}
}

func TestSQLiteOperationalTablesAndRosterQuota(t *testing.T) {
	ctx := t.Context()
	store, err := OpenMemory()
	if err != nil {
		t.Fatalf("OpenMemory: %v", err)
	}
	defer store.Close()

	act1, err := store.EnsureResidualActivation(ctx)
	if err != nil || !act1.Valid() {
		t.Fatalf("EnsureResidualActivation: %+v err=%v", act1, err)
	}
	act2, err := store.EnsureResidualActivation(ctx)
	if err != nil || act2 != act1 {
		t.Fatalf("EnsureResidualActivation must be write-once: first=%+v second=%+v err=%v", act1, act2, err)
	}

	err = store.Write(ctx, func(tx *Tx) error {
		if err := tx.PutRosterPart("integration-rosters", "subj-a", RosterHeadPartIndex, []byte(`{"count":2}`)); err != nil {
			return err
		}
		if err := tx.PutRosterPart("integration-rosters", "subj-a", 0, []byte(`{"members":["a"]}`)); err != nil {
			return err
		}
		if err := tx.PutRosterPart("integration-rosters", "subj-a", 1, []byte(`{"members":["b"]}`)); err != nil {
			return err
		}
		if err := tx.PutRosterPart("publication-rosters", "subj-a", 0, []byte(`{"members":["p"]}`)); err != nil {
			return err
		}
		if err := tx.PutGroupDocument(ServiceControlGroup, "requests/r1.json", []byte(`{"id":"r1"}`)); err != nil {
			return err
		}
		if err := tx.PutGroupDocument(V1IssueResultsGroup, "abc/state.json", []byte(`{"schema_version":1}`)); err != nil {
			return err
		}
		if err := tx.PutReceipt(StoredReceipt{
			ReceiptKey: "k1", IdempotencyKey: "ik1", Operation: "move", Digest: "d1",
			Status: "done", IsLive: false, HTTPStatus: 200, Body: []byte(`{}`), Payload: []byte(`{}`),
		}); err != nil {
			return err
		}
		if err := tx.PutStartOrder(StoredStartOrder{
			OrderID: "ord-1", TaskID: "20261215-a-task", TargetClientID: "c1", Status: "open", Payload: []byte(`{}`),
		}); err != nil {
			return err
		}
		if _, err := tx.AppendPolicyAudit(StoredPolicyAudit{Attempt: "a1", Epoch: "e1", Revision: 1, Payload: []byte(`{}`)}); err != nil {
			return err
		}
		if _, err := tx.AppendBindingAudit(StoredBindingAudit{Attempt: "b1", Revision: 1, Payload: []byte(`{}`)}); err != nil {
			return err
		}
		if err := tx.PutImportRecord(StoredImportRecord{Snapshot: "snap1", Payload: []byte(`{}`)}); err != nil {
			return err
		}
		if _, err := tx.PutPendingControlEvent("evt-1", []byte(`{"type":"policy"}`)); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Write ops: %v", err)
	}

	err = store.Read(ctx, func(r *ReadTx) error {
		usage, err := r.RosterQuotaUsage("integration-rosters", "subj-a")
		if err != nil {
			return err
		}
		if usage.SubjectParts != 2 {
			t.Fatalf("want 2 subject parts (excluding head -1), got %d", usage.SubjectParts)
		}
		if !usage.TargetExists {
			t.Fatal("want TargetExists=true")
		}
		if usage.ProjectDirs != 2 {
			t.Fatalf("want 2 distinct kind:subject_key dirs across kinds, got %d", usage.ProjectDirs)
		}
		wantBytes := int64(len(`{"count":2}`) + len(`{"members":["a"]}`) + len(`{"members":["b"]}`) + len(`{"members":["p"]}`))
		if usage.ProjectBytes != wantBytes {
			t.Fatalf("want ProjectBytes=%d (including head.json at -1), got %d", wantBytes, usage.ProjectBytes)
		}
		orders, err := r.ListStartOrders("open", "c1")
		if err != nil || len(orders) != 1 || orders[0].OrderID != "ord-1" {
			t.Fatalf("ListStartOrders mismatch: %+v err=%v", orders, err)
		}
		pAudits, err := r.ListPolicyAudit()
		if err != nil || len(pAudits) != 1 {
			t.Fatalf("ListPolicyAudit mismatch: %+v err=%v", pAudits, err)
		}
		bAudits, err := r.ListBindingAudit()
		if err != nil || len(bAudits) != 1 {
			t.Fatalf("ListBindingAudit mismatch: %+v err=%v", bAudits, err)
		}
		pEvents, err := r.ListPendingControlEvents()
		if err != nil || len(pEvents) != 1 || pEvents[0].EventKey != "evt-1" {
			t.Fatalf("ListPendingControlEvents mismatch: %+v err=%v", pEvents, err)
		}
		rec, found, err := r.GetReceipt("k1")
		if err != nil || !found || rec.HTTPStatus != 200 {
			t.Fatalf("GetReceipt mismatch: %+v found=%v err=%v", rec, found, err)
		}
		imp, found, err := r.GetImportRecord("snap1")
		if err != nil || !found || imp.Snapshot != "snap1" {
			t.Fatalf("GetImportRecord mismatch: %+v found=%v err=%v", imp, found, err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Read ops: %v", err)
	}

	var count int
	if err := store.Read(ctx, func(r *ReadTx) error {
		ids, err := r.ListGroupIDs()
		if err != nil {
			return err
		}
		count = len(ids)
		if !slices.Contains(ids, ServiceControlGroup) || !slices.Contains(ids, V1IssueResultsGroup) {
			t.Fatalf("unexpected group IDs: %v", ids)
		}
		return nil
	}); err != nil {
		t.Fatalf("ListGroupIDs: %v", err)
	}
	if count != 2 {
		t.Fatalf("want 2 groups, got %d", count)
	}
}
