package board

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func transactionCard(t *testing.T, root, slug string, large bool) Snapshot {
	t.Helper()
	path, err := NewTask(root, "chore", slug, "测试事务", "zh-CN", large)
	testassert.NoErr(t, err)
	return mustReadSnapshot(t, root, strings.TrimSuffix(filepath.Base(path), ".md"))
}
func transactionSnapshot(t *testing.T, root, id string) Snapshot {
	t.Helper()
	return mustReadSnapshot(t, root, id)
}
func readyText(s Snapshot) string {
	text := s.Text
	for _, h := range readySections {
		body, _ := SectionBody(text, h)
		value := "已确定的任务范围"
		if h == SectionAcceptanceCriteria {
			value = "- [ ] 验证任务行为"
		}
		text = strings.Replace(text, body, value, 1)
	}
	text = strings.Replace(text, "## DISCUSSION", "## DISCUSSION\n\nSELF_REVIEW: 通过\nCARD_REVIEW: 通过", 1)
	return text
}
func updateSnapshot(t *testing.T, root string, s Snapshot, text string) {
	t.Helper()
	testassert.NoErr(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision}))
}

func TestControlledSmallLifecycleAndContractDecisions(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "controlled-lifecycle", false)
	updateSnapshot(t, root, s, readyText(s))
	todo := mustMoveEntry(t, root, transactionSnapshot(t, root, s.Entry.TaskID).Entry, "todo")
	s = transactionSnapshot(t, root, todo.TaskID)
	edited := strings.Replace(s.Text, "## GOAL\n\n已确定的任务范围", "## GOAL\n\n用户批准的新目标", 1)
	testassert.Err(t, UpdateDocument(root, todo.TaskID, UpdateOptions{Document: "spec.md", Text: edited, ExpectedRevision: s.Revision}), "frozen contract changed without decision")
	testassert.NoErr(t, UpdateDocument(root, todo.TaskID, UpdateOptions{Document: "spec.md", Text: edited, ExpectedRevision: s.Revision, ContractDecision: "用户在本轮明确批准改为新目标。"}))
	s = transactionSnapshot(t, root, todo.TaskID)
	testassert.False(t, !strings.Contains(s.Text, "CONTRACT_DECISIONS") || !strings.Contains(s.Text, "用户批准的新目标"), "decision or new goal missing")
	working := mustMove(t, root, s.Entry, "working", MoveOptions{Owner: "codex"})
	s = transactionSnapshot(t, root, working.TaskID)
	testassert.False(t, MetadataFrom(s.Text, FieldOwner) != "codex" || MetadataFrom(s.Text, FieldStartedAt) == "", "claim metadata missing")
	updateSnapshot(t, root, s, strings.Replace(s.Text, "## SUMMARY\n\n<FILL_IN>", "## SUMMARY\n\n已实现，验证通过。", 1))
	exemptReviewFixture(t, root, working.TaskID)
	done := mustMove(t, root, transactionSnapshot(t, root, working.TaskID).Entry, "done", MoveOptions{Result: "completed"})
	s = transactionSnapshot(t, root, done.TaskID)
	testassert.False(t, s.Entry.State != "done" || MetadataFrom(s.Text, FieldResult) != "completed" || MetadataFrom(s.Text, FieldFinishedAt) == "", "completion was not atomic")
}
func TestControlledTerminationAndProtectedFields(t *testing.T) {
	root := tempBoard(t)
	for _, result := range []string{"cancelled", "duplicate", "wontfix", "trashed"} {
		s := transactionCard(t, root, "terminate-"+result, false)
		state := "archived"
		if result == "trashed" {
			state = "trash"
		}
		testassert.Err(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, state, MoveOptions{Result: result})), "termination without authorization accepted")
		moved := mustMove(t, root, s.Entry, state, MoveOptions{Result: result, Reason: "用户决定终止此项。", Decision: "本轮用户明确决定", DuplicateOf: "20260907-replacement-task"})
		current := transactionSnapshot(t, root, moved.TaskID)
		testassert.False(t, MetadataFrom(current.Text, FieldResult) != result || !strings.Contains(current.Text, "LIFECYCLE_DECISION"), "termination record missing")
	}
	s := transactionCard(t, root, "protected", true)
	for _, field := range managedFields {
		modified, err := setMetadata(s.Text, field, "forged")
		testassert.NoErr(t, err)
		testassert.Err(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "spec.md", Text: modified, ExpectedRevision: s.Revision}), "managed %s accepted", field)
	}
	for _, name := range []string{"../escape.md", "/tmp/escape", "spec.md/../../escape", "reviews/index.json", "reviews/run/report.md", ".kander/checkpoint.json", "x\\spec.md", "x:stream", "a/../plan.md"} {
		testassert.Err(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: name, Text: "x", ExpectedRevision: s.Revision}), "unsafe %s accepted", name)
	}
	for _, name := range []string{"plan.md", "report.md", "notes.txt"} {
		testassert.NoErr(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: name, Text: "内容", ExpectedRevision: s.Revision}))
		s = transactionSnapshot(t, root, s.Entry.TaskID)
	}
	small := transactionCard(t, root, "no-small-attachment", false)
	testassert.NoErr(t, UpdateDocument(root, small.Entry.TaskID, UpdateOptions{Document: "report.md", Text: "x", ExpectedRevision: small.Revision}))
}
func TestConcurrentNewAndUpdateMove(t *testing.T) {
	root := tempBoard(t)
	const workers = 12
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for range workers {
		wg.Go(func() { results <- testassert.ErrOf(NewTask(root, "chore", "same-id", "same", "en", false)) })
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		}
	}
	testassert.Eq(t, success, 1, "created %d copies", success)
	s := transactionCard(t, root, "move-race", false)
	updateSnapshot(t, root, s, readyText(s))
	mustMoveEntry(t, root, transactionSnapshot(t, root, s.Entry.TaskID).Entry, "todo")
	for range 20 {
		s = transactionSnapshot(t, root, s.Entry.TaskID)
		state := "backlog"
		if s.Entry.State == "backlog" {
			state = "todo"
		}
		start := make(chan struct{})
		results = make(chan error, 2)
		go func(s Snapshot) {
			<-start
			results <- UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "spec.md", Text: s.Text + "\n执行记录\n", ExpectedRevision: s.Revision})
		}(s)
		go func(s Snapshot) { <-start; _, err := MoveEntry(s.Entry, root, state); results <- err }(s)
		close(start)
		a, b := <-results, <-results
		testassert.False(t, a != nil && b != nil, "both failed: %v, %v", a, b)
		testassert.Len(t, mustScan(t, root).Problems, 0, "duplicates")
	}
}
func TestSortedBatchLocksAndConcurrentIndexAppend(t *testing.T) {
	root := tempBoard(t)
	a, b := transactionCard(t, root, "batch-a", true), transactionCard(t, root, "batch-b", true)
	const workers = 16
	errs := make(chan error, workers)
	for i := range workers {
		go func(i int) {
			ids := []string{a.Entry.TaskID, b.Entry.TaskID}
			if i%2 == 1 {
				ids[0], ids[1] = ids[1], ids[0]
			}
			errs <- WithTransaction(root, LockScope{Tasks: ids, Groups: []string{"20260907-batch-group"}}, func(tx *Transaction) error {
				for _, id := range ids {
					s, err := tx.Snapshot(id)
					if err != nil {
						return err
					}
					if err = tx.Put(id, "spec.md", s.Text+fmt.Sprintf("\nrecord-%d\n", i)); err != nil {
						return err
					}
				}
				return nil
			})
		}(i)
	}
	for range workers {
		select {
		case err := <-errs:
			testassert.NoErr(t, err)
		case <-time.After(20 * time.Second):
			t.Fatal("batch lock deadlock")
		}
	}
	for _, id := range []string{a.Entry.TaskID, b.Entry.TaskID} {
		testassert.Eq(t, strings.Count(transactionSnapshot(t, root, id).Text, "record-"), workers, "lost concurrent append")
	}
}
func TestUpdateRejectsReparseAndMissingEntry(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "unsafe-attachment", true)
	outside := filepath.Join(t.TempDir(), "outside.md")
	testkit.WriteFile(t, outside, "outside")
	if err := os.Symlink(outside, filepath.Join(s.Entry.Path, "notes.md")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	testassert.Err(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "notes.md", Text: "overwrite", ExpectedRevision: s.Revision}), "reparse accepted")
	testassert.Eq(t, testkit.ReadFile(t, outside), "outside", "outside overwritten")
	testassert.Err(t, UpdateDocument(root, "20260907-missing-task", UpdateOptions{Document: "spec.md", Text: "recreated"}), "missing card recreated")
}

// The child is killed at persisted protocol boundaries without running deferred
// cleanup. Restart tests cover the exact redo bytes and all visibility gates.
func TestTransactionCrashChild(t *testing.T) {
	root := os.Getenv("KANDER_TEST_CRASH_ROOT")
	if root == "" {
		return
	}
	stage := os.Getenv("KANDER_TEST_CRASH_STAGE")
	id := "20260907-crash-task"
	locks, err := acquire(root, LockScope{Tasks: []string{id}, ExclusiveBoard: true})
	testassert.NoErr(t, err)
	defer locks.close()
	before, after := "before\n", "after\n"

	r := OperationRecord{Schema: 1, ID: "crash-operation", Phase: "prepared", Revisions: map[string]uint64{id: 1},
		Directories: []string{filepath.Join("working", id, "reviews"), filepath.Join("working", id, "reviews", "run-1")},
		Files:       []FileChange{{Path: filepath.Join("working", id, "spec.md"), Before: &before, After: after}, {Path: filepath.Join("working", id, "reviews", "run-1", "report.md"), After: "report\n"}},
		Entries:     []EntryChange{{From: filepath.Join("working", id), To: filepath.Join("review", id), Kind: "large", Text: after}}}
	path := control(root, "operations", r.ID+".json")
	testassert.NoErr(t, writeJSON(root, path, r, false))
	if stage == "prepared" {
		crashBoundary()
	}
	for _, directory := range r.Directories {
		testassert.NoErr(t, fs.CreatePrivateDirectory(root, filepath.Join(root, directory)))
	}
	if stage == "directories" {
		crashBoundary()
	}
	testassert.NoErr(t, fs.WriteTextAtomic(root, filepath.Join(root, r.Files[0].Path), after, true))
	if stage == "first-file" {
		crashBoundary()
	}
	testassert.NoErr(t, fs.WriteTextAtomic(root, filepath.Join(root, r.Files[1].Path), "report\n", false))
	if stage == "files" {
		crashBoundary()
	}
	testassert.NoErr(t, fs.Rename(root, filepath.Join(root, r.Entries[0].From), filepath.Join(root, r.Entries[0].To)))
	if stage == "rename" {
		crashBoundary()
	}
	testassert.NoErr(t, writeJSON(root, control(root, "versions", id+".json"), versionRecord{Revision: 1, OperationID: r.ID, ContractFrozen: true}, true))
	if stage == "revision" {
		crashBoundary()
	}
	testassert.NoErr(t, applyRecord(root, path, &r))
	crashBoundary()
}
func TestCrashRestartRecoveryAndReadVisibility(t *testing.T) {
	for _, stage := range []string{"prepared", "directories", "first-file", "files", "rename", "revision", "committed"} {
		t.Run(stage, func(t *testing.T) {
			root := tempBoard(t)
			id := "20260907-crash-task"
			original := filepath.Join(root, "working", id)
			testassert.NoErr(t, os.Mkdir(original, 0700))
			testassert.NoErr(t, os.WriteFile(filepath.Join(original, "spec.md"), []byte("before\n"), 0600))
			killAtBoundary(t, "TestTransactionCrashChild", "crash-boundary", "KANDER_TEST_CRASH_ROOT="+root, "KANDER_TEST_CRASH_STAGE="+stage)

			if stage != "committed" {
				testassert.Err(t, testassert.ErrOf(ReadSnapshot(root, id)), "uncommitted body visible")
				testassert.Err(t, testassert.ErrOf(Scan(root)), "scan exposed pending move")
			}
			_, _, _, _, err := InitBoardWithOptions("", InitOptions{Maintenance: true})
			testassert.NoErr(t, err)
			testassert.NoErr(t, RecoverTransactions(root), "recovery is not idempotent")
			s := transactionSnapshot(t, root, id)
			testassert.False(t, s.Entry.State != "review" || s.Revision != 2 || s.Text != "- SIZE: large\nafter\n", "bad recovery %+v", s)
			report, err := fs.ReadRegularFile(root, filepath.Join(root, "review", id, "reviews", "run-1", "report.md"))
			testassert.False(t, err != nil || string(report) != "report\n", "report %q %v", report, err)
			requireNotExist(t, filepath.Join(root, "working", id), "source resurrected")
		})
	}
}
func TestRecoveryPreservesConflictingCopies(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "conflicting-recovery", false)
	id := s.Entry.TaskID
	target := filepath.Join(root, "todo", id+".md")
	testassert.NoErr(t, os.WriteFile(target, []byte("new copy"), 0600))
	record := OperationRecord{Schema: 1, ID: "conflict", Phase: "prepared", Revisions: map[string]uint64{id: s.Revision + 1}, Entries: []EntryChange{{From: filepath.Join("backlog", id+".md"), To: filepath.Join("todo", id+".md"), Kind: "small"}}}
	testassert.NoErr(t, writeJSON(root, control(root, "operations", "conflict.json"), record, false))
	testassert.Err(t, RecoverTransactions(root), "duplicate repaired by guessing")
	for _, path := range []string{s.Entry.Path, target} {
		testassert.NoErr(t, testassert.ErrOf(os.Stat(path)), "copy removed")
	}
}
func TestSnapshotAndUpdateRevisionGuard(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "json-update", false)
	read := mustReadSnapshot(t, root, s.Entry.TaskID)
	testassert.False(t, read.Revision != s.Revision || read.Text != s.Text || read.Entry.Path != s.Entry.Path, "inconsistent snapshot")
	options := UpdateOptions{Document: "spec.md", Text: readyText(s), ExpectedRevision: s.Revision}
	testassert.NoErr(t, UpdateDocument(root, s.Entry.TaskID, options))
	testassert.Err(t, UpdateDocument(root, s.Entry.TaskID, options), "stale update accepted")
}

func crashBoundary() { fmt.Println("crash-boundary"); time.Sleep(time.Hour); os.Exit(78) }

func TestContractStaysFrozenAfterWithdrawal(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "withdrawal", false)
	updateSnapshot(t, root, s, readyText(s))
	todo := mustMoveEntry(t, root, transactionSnapshot(t, root, s.Entry.TaskID).Entry, "todo")
	mustMoveEntry(t, root, todo, "backlog")
	s = transactionSnapshot(t, root, s.Entry.TaskID)
	text := strings.Replace(s.Text, "## GOAL\n\n已确定的任务范围", "## GOAL\n\n未经授权的新目标", 1)
	testassert.Err(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision}), "withdrawal unfroze contract")
}
func TestNestedPublicationAndGroupControl(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "nested-publication", true)
	group := "20260907-publication-group"
	err := WithTransaction(root, LockScope{Tasks: []string{s.Entry.TaskID}, Groups: []string{group}}, func(tx *Transaction) error {
		if err := tx.Put(s.Entry.TaskID, "reviews/run-1/report.md", "报告正文"); err != nil {
			return err
		}
		return tx.PutGroup(group, "checkpoint.json", `{"version":1}`)
	})
	testassert.NoErr(t, err)
	err = WithTransaction(root, LockScope{Tasks: []string{s.Entry.TaskID}, Groups: []string{group}, ReadOnly: true}, func(tx *Transaction) error {
		report, err := tx.Read(s.Entry.TaskID, "reviews/run-1/report.md")
		if err != nil {
			return err
		}
		if report != "报告正文" {
			return fmt.Errorf("report mismatch")
		}
		body, exists, err := tx.ReadGroup(group, "checkpoint.json")
		if err != nil {
			return err
		}
		if !exists || string(body) != `{"version":1}` {
			return fmt.Errorf("checkpoint mismatch")
		}
		return nil
	})
	testassert.NoErr(t, err)
}
func TestSpecAliasesAndDuplicateContractRejected(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "alias-spec", true)
	for _, name := range []string{"SPEC.MD", "spec.md.", "spec.md ", "reviews /index.json"} {
		testassert.Err(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: name, Text: "forged", ExpectedRevision: s.Revision}), "alias accepted: %q", name)
	}
	// A repeated metadata field is ambiguous only inside the card header.
	headerDuplicate := strings.Replace(s.Text, "\n## GOAL", "\n- TASK_GROUP: 20260907-forged-group\n- TASK_GROUP: 20260907-other-group\n\n## GOAL", 1)
	for label, text := range map[string]string{"duplicate header field": headerDuplicate, "duplicate section": s.Text + "\n## GOAL\n\nforged\n"} {
		testassert.NotEq(t, text, s.Text, "%s: fixture did not change the card", label)
		testassert.Err(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision}), "%s: ambiguous contract accepted", label)
	}
}
func TestIncompleteLargeCreationRecovers(t *testing.T) {
	root := tempBoard(t)
	id := "20260907-large-crash-task"
	text := "# Recovered\n"
	testassert.NoErr(t, ensureControl(root))
	record := OperationRecord{Schema: 1, ID: "large-crash", Phase: "prepared", Revisions: map[string]uint64{id: 1}, Entries: []EntryChange{{To: filepath.Join("backlog", id), Kind: "large", Text: text}}}
	testassert.NoErr(t, writeJSON(root, control(root, "operations", record.ID+".json"), record, false))
	testassert.NoErr(t, fs.CreatePrivateDirectory(root, filepath.Join(root, "backlog", id)))
	testassert.Err(t, testassert.ErrOf(ReadSnapshot(root, id)), "partial card treated as committed")
	testassert.NoErr(t, RecoverTransactions(root))
	s := transactionSnapshot(t, root, id)
	testassert.False(t, s.Text != text || s.Revision != 1, "incomplete create: %+v", s)
}

func TestStaleRecoveryDoesNotOverwriteNewRevision(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "stale-recovery", false)
	before := s.Text
	stale := OperationRecord{Schema: 1, ID: "stale-operation", Phase: "prepared", Revisions: map[string]uint64{s.Entry.TaskID: s.Revision + 1}, Files: []FileChange{{Path: filepath.Join("backlog", s.Entry.TaskID, "spec.md"), Before: &before, After: "obsolete content"}}}
	updateSnapshot(t, root, s, s.Text+"\nnew record\n")
	testassert.NoErr(t, writeJSON(root, control(root, "operations", "stale-operation.json"), stale, false))
	testassert.Err(t, RecoverTransactions(root), "stale operation took ownership of another commit")
	testassert.Eq(t, testkit.ReadFile(t, s.Entry.Document), s.Text+"\nnew record\n", "new data overwritten")
}

func TestReadAndUpdateRejectIncompleteLayout(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "incomplete-layout", false)
	testassert.NoErr(t, os.Remove(filepath.Join(root, "done")))
	testassert.Err(t, testassert.ErrOf(ReadSnapshot(root, s.Entry.TaskID)), "read accepted incomplete board")
	testassert.Err(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "spec.md", Text: s.Text, ExpectedRevision: s.Revision}), "update accepted incomplete board")
}
func TestTerminationHistoryRemainsOneProtectedSection(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "termination-history", false)
	trash := mustMove(t, root, s.Entry, "trash", MoveOptions{Result: "trashed", Reason: "删除", Decision: "删除决定"})
	s = transactionSnapshot(t, root, trash.TaskID)
	testassert.False(t, strings.Count(s.Text, "## LIFECYCLE_DECISION") != 1 || !strings.Contains(s.Text, "删除决定"), "termination history lost or ambiguous")
	updateSnapshot(t, root, s, s.Text+"\n## NOTES\n\n后续说明\n")
}

func TestTransactionReadOnlyViewKeepsScopeAndCannotPublish(t *testing.T) {
	root := tempBoard(t)
	first, err := NewTask(root, "chore", "read-only-view", "Inspect a transaction without write authority", "en", false)
	testassert.NoErr(t, err)
	other, err := NewTask(root, "chore", "outside-read-scope", "Keep undeclared attachments private to their scope", "en", false)
	testassert.NoErr(t, err)
	id, outside := filepath.Base(first), filepath.Base(other)
	before := mustReadSnapshot(t, root, id)
	group := "20261112-read-only-group"
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}, Groups: []string{group}, ExclusiveBoard: true}, func(tx *Transaction) error {
		reader := tx.ReadOnly()
		testassert.Err(t, reader.Put(id, "spec.md", "forbidden"), "read-only view published a card")
		testassert.Err(t, reader.PutGroup(group, "forbidden.json", "{}"), "read-only view published control state")
		testassert.Err(t, testassert.ErrOf(reader.Snapshot(outside)), "read-only view expanded the declared attachment scope")
		view, err := reader.CommittedView()
		if err != nil {
			return err
		}
		document, err := view.Document(id)
		if err != nil {
			return err
		}
		testassert.False(t, document != before.Text || view.Entries[id].Version != nil, "committed view exposed a mutable cursor or changed text")
		return nil
	}))
	after := mustReadSnapshot(t, root, id)
	testassert.False(t, after.Text != before.Text || after.Revision != before.Revision, "read-only transaction changed card state")
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}, ReadOnly: true}, func(tx *Transaction) error {
		testassert.Err(t, testassert.ErrOf(tx.CommittedView()), "full view bypassed the required board-exclusive lock")
		return nil
	}))
}

func contextTask(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	for _, state := range States {
		testassert.NoErr(t, os.Mkdir(filepath.Join(root, state), 0700))
	}
	testassert.NoErr(t, testassert.ErrOf(NewTask(root, "chore", "context-snapshot", "Context", "en", false)))
	for id := range mustScan(t, root).Entries {
		return root, id
	}
	t.Fatal("no task")
	return "", ""
}

func TestPinnedDocumentContextContention(t *testing.T) {
	root, id := contextTask(t)
	snapshot := mustReadSnapshot(t, root, id)
	var holder lockSet
	testassert.NoErr(t, holder.take(root, control(root, "locks", id+".lock"), false))
	defer func() { _ = holder.close() }()
	for _, write := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
		var err error
		if write {
			_, err = RecordExecutionSession(ctx, root, snapshot.Entry, "before", "after")
		} else {
			_, err = ReadDocumentContext(ctx, snapshot.Entry)
		}
		cancel()
		testassert.ErrIs(t, err, context.DeadlineExceeded, "write=%v", write)
	}
	testassert.NoErr(t, holder.close())
	holder = nil
	text, err := ReadDocument(snapshot.Entry)
	testassert.False(t, err != nil || text != snapshot.Text, "cancelled mutation published: %v", err)
}

func TestSnapshotContextContentionReleasesLocks(t *testing.T) {
	for _, name := range []string{"board", "task", "journal"} {
		t.Run(name, func(t *testing.T) {
			root, id := contextTask(t)
			file := name + ".lock"
			if name == "task" {
				file = id + ".lock"
			}
			var holder lockSet
			testassert.NoErr(t, holder.take(root, control(root, "locks", file), false))
			t.Cleanup(func() { testassert.CheckNoErr(t, holder.close()) })
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
			defer cancel()
			start := time.Now()
			_, err := ScanTargetsContext(ctx, root, []string{id})
			testassert.False(t, !errors.Is(err, context.DeadlineExceeded) || SnapshotReadStatus(err) != "maintenance", "err=%v", err)
			testassert.False(t, time.Since(start) > time.Second, "unbounded lock wait")
			testassert.NoErr(t, holder.close())
			ctx2, cancel2 := context.WithTimeout(t.Context(), time.Second)
			defer cancel2()
			testassert.NoErr(t, testassert.ErrOf(ScanContext(ctx2, root)), "read locks leaked")
			// A subsequent writer must not be blocked by a timed-out reader.
			completed := make(chan error, 1)
			go func() {
				s, e := ReadSnapshot(root, id)
				if e == nil {
					e = UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: s.Text + "\nrecord\n", ExpectedRevision: s.Revision})
				}
				completed <- e
			}()
			select {
			case err := <-completed:
				testassert.NoErr(t, err)
			case <-time.After(time.Second):
				t.Fatal("writer blocked after canceled read")
			}
		})
	}
}

func TestSnapshotPendingFactsFailWithoutRecovery(t *testing.T) {
	for _, creation := range []bool{false, true} {
		t.Run(map[bool]string{false: "document", true: "creation"}[creation], func(t *testing.T) {
			root, id := contextTask(t)
			s := mustReadSnapshot(t, root, id)
			operation, err := operationID()
			testassert.NoErr(t, err)
			before := s.Text
			record := OperationRecord{Schema: 1, ID: operation, Phase: "prepared", Revisions: map[string]uint64{id: s.Revision + 1},
				Files: []FileChange{{Path: filepath.Join(s.Entry.State, id, "spec.md"), Before: &before, After: before + "\nnew text\n"}}}
			if creation {
				newID := "20260908-pending-create-task"
				record.Revisions = map[string]uint64{newID: 1}
				record.Files = nil
				record.Entries = []EntryChange{{To: filepath.Join("backlog", newID), Kind: "large", Text: before}}
			}
			testassert.NoErr(t, writeOperation(root, control(root, "operations", operation+".json"), record, false))
			for _, readErr := range []error{testassert.ErrOf(ScanTargetsContext(t.Context(), root, []string{id})), testassert.ErrOf(ScanContext(t.Context(), root))} {
				testassert.Eq(t, SnapshotReadStatus(readErr), "recoverable", "pending lost: %v", readErr)
			}
			testassert.Eq(t, testkit.ReadFile(t, s.Entry.Document), before, "reader repaired")
			found := false
			for _, r := range mustOpRecords(t, root) {
				if r.ID == operation {
					found = r.Phase == "prepared"
				}
			}
			testassert.True(t, found, "pending record changed")
		})
	}
}

func TestSnapshotRevisionSurvivesMutationCursor(t *testing.T) {
	root, id := contextTask(t)
	captured := mustScan(t, root)
	revision, err := captured.Revision(id)
	testassert.NoErr(t, err)
	text, err := captured.Document(id)
	testassert.NoErr(t, err)
	testassert.NoErr(t, fixtureWrite(root, captured.Entries[id], text+"\nnew\n"))
	previous, err := captured.Revision(id)
	testassert.False(t, err != nil || previous != revision, "captured version changed: %d %v", previous, err)
	latest, err := mustScan(t, root).Revision(id)
	testassert.False(t, err != nil || latest != revision+1, "fresh version %d %v", latest, err)
}

func TestMembershipDependencyRejectsUnknownOwnership(t *testing.T) {
	root, id := contextTask(t)
	s := mustReadSnapshot(t, root, id)
	text := strings.Replace(s.Text, "- TASK_GROUP:", "- TASK_GROUP: 20260908-source-group", 1)
	text = strings.Replace(text, "## DISCUSSION", "## DISCUSSION\n\n```text\nPREREQUISITES: 20260908-external-group\n```", 1)
	testassert.NoErr(t, UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision}))
	testassert.NoErr(t, testassert.ErrOf(NewTask(root, "chore", "membership-target", "Target", "en", false)))
	var target string
	for candidate := range mustScan(t, root).Entries {
		if candidate != id {
			target = candidate
		}
	}
	s = mustReadSnapshot(t, root, target)
	testassert.NoErr(t, UpdateDocument(root, target, UpdateOptions{Document: "spec.md", Text: strings.Replace(s.Text, "- TASK_GROUP:", "- TASK_GROUP: 20260908-external-group", 1), ExpectedRevision: s.Revision}))
	scanned := mustScan(t, root)
	deps, err := TaskDependenciesOf(scanned.Entries[id], scanned, nil)
	testassert.False(t, err != nil || len(deps.ExpandedTaskIDs) != 1 || deps.ExpandedTaskIDs[0] != target, "deps %+v %v", deps, err)
	testassert.NoErr(t, os.WriteFile(s.Entry.Document, []byte{0xff}, 0600))
	scanned = mustScan(t, root)
	testassert.Err(t, testassert.ErrOf(TaskDependenciesOf(scanned.Entries[id], scanned, map[string]string{id: text})), "partial dependency group accepted")
	code, _, _, err := CheckBoard(root, []string{id}, false)
	testassert.False(t, err == nil && code == 0, "check released unknown membership")
}
