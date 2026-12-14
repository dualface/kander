package board

import (
	"bufio"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

func legacyMigrationCard(t *testing.T, root, state, id string, directory bool, text string) string {
	t.Helper()
	path := filepath.Join(root, state, id+".md")
	if directory {
		path = filepath.Join(root, state, id, "spec.md")
		testassert.NoErr(t, os.Mkdir(filepath.Dir(path), 0700))
	}
	testassert.NoErr(t, os.WriteFile(path, []byte(text), 0600))
	return path
}

func TestDirectorySizeAndCompletionContract(t *testing.T) {
	root := tempBoard(t)
	for _, large := range []bool{false, true} {
		s := transactionCard(t, root, fmt.Sprintf("size-%v", large), large)
		want := "small"
		if large {
			want = "large"
		}
		testassert.False(t, !s.Entry.IsDirectory() || s.Entry.Kind != want || !strings.Contains(s.Text, "- TYPE: Chore\n- SIZE: "+want+"\n"), "wrong form/size: %+v", s)
		if _, ok := SectionBody(s.Text, SectionSummary); ok == large {
			t.Fatal("template completion sections disagree with SIZE")
		}
		text := strings.Replace(readyText(s), "CARD_REVIEW: 通过\n", "", 1)
		err := validateTarget(s.Entry, "todo", text)
		testassert.Eq(t, (err != nil), large, "independent card review size=%s err=%v", want, err)
		text = strings.Replace(text, "- TASK_GROUP:\n", "- TASK_GROUP: 20260907-size-group\n", 1)
		testassert.Err(t, validateTarget(s.Entry, "todo", text), "group card omitted independent review")
		text = strings.Replace(readyText(s), "- RESULT:\n", "- RESULT: completed\n", 1)
		text = strings.ReplaceAll(text, Placeholder, "完成")
		err = validateTarget(s.Entry, "done", text)
		testassert.Eq(t, (err != nil), large, "completion size=%s err=%v", want, err)
		if large {
			updateSnapshot(t, root, s, readyText(s))
			s = transactionSnapshot(t, root, s.Entry.TaskID)
			testassert.NoErr(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "report.md", Text: "完成报告", ExpectedRevision: s.Revision}))
			testassert.NoErr(t, validateTarget(s.Entry, "done", text))
		}
	}
	s := transactionCard(t, root, "freeze-size", false)
	updateSnapshot(t, root, s, readyText(s))
	s = transactionSnapshot(t, root, s.Entry.TaskID)
	e, err := MoveEntry(s.Entry, root, "todo")
	testassert.NoErr(t, err)
	s = transactionSnapshot(t, root, e.TaskID)
	testassert.Err(t, UpdateDocument(root, e.TaskID, UpdateOptions{Document: "spec.md", Text: strings.Replace(s.Text, "SIZE: small", "SIZE: large", 1), ExpectedRevision: s.Revision}), "SIZE changed after todo")
}

func TestMigrationAllStatesAndIdempotence(t *testing.T) {
	root := tempBoard(t)
	original := map[string]string{}
	for i, state := range States {
		id := fmt.Sprintf("20260907-legacy-%d-task", i)
		text := "# 原文\r\n\r\n- 类型: Chore\r\n- 任务组:\r\n\r\n## 讨论与决策\r\n\r\n[附件](notes.txt)\r\n"
		legacyMigrationCard(t, root, state, id, false, text)
		original[id] = text
	}
	dirID := "20260907-legacy-directory-task"
	path := legacyMigrationCard(t, root, "done", dirID, true, "# Directory\n- TYPE: Feature\n[notes](notes.txt)\n")
	attachment := filepath.Join(filepath.Dir(path), "notes.txt")
	testassert.NoErr(t, os.WriteFile(attachment, []byte("附件不可丢失"), 0600))
	testassert.Err(t, testassert.ErrOf(MigrateCards(root, InitOptions{})), "active execution silently migrated")
	for id, text := range original {
		s := transactionSnapshot(t, root, id)
		testassert.False(t, s.Text != text || s.Entry.IsDirectory() || s.Entry.Kind != "small", "preflight changed original")
	}
	n, err := MigrateCards(root, InitOptions{Maintenance: true})
	testassert.False(t, err != nil || n != 8, "count=%d err=%v", n, err)
	mtimes := map[string]time.Time{}
	for id, text := range original {
		s := transactionSnapshot(t, root, id)
		testassert.False(t, !s.Entry.IsDirectory() || s.Entry.Kind != "small" || s.Text != addSize(strings.ReplaceAll(text, "(notes.txt)", "(../notes.txt)"), "small"), "lost content %+v", s)
		testassert.Eq(t, strings.Replace(strings.Replace(s.Text, "- SIZE: small\r\n", "", 1), "(../notes.txt)", "(notes.txt)", 1), text, "migration changed bytes outside SIZE and destination")
		info, err := os.Stat(s.Entry.Document)
		testassert.NoErr(t, err)
		mtimes[s.Entry.Document] = info.ModTime()
	}
	d := transactionSnapshot(t, root, dirID)
	testassert.Eq(t, d.Entry.Kind, "large", "legacy directory size")
	data, err := os.ReadFile(attachment)
	testassert.False(t, err != nil || string(data) != "附件不可丢失", "attachment lost")
	info, _ := os.Stat(path)
	mtimes[path] = info.ModTime()
	n, err = MigrateCards(root, InitOptions{})
	testassert.False(t, err != nil || n != 0, "second init %d %v", n, err)
	for path, mtime := range mtimes {
		info, err := os.Stat(path)
		testassert.False(t, err != nil || !info.ModTime().Equal(mtime), "mtime changed: %s", path)
	}
}

func TestLegacyReadOnlyAndSizeDiagnostics(t *testing.T) {
	root := tempBoard(t)
	fileID := "20260907-read-legacy-task"
	legacyMigrationCard(t, root, "backlog", fileID, false, "# Legacy\n- TYPE: Feature\n")
	s := transactionSnapshot(t, root, fileID)
	if err := UpdateDocument(root, fileID, UpdateOptions{Document: "spec.md", Text: s.Text + "edit", ExpectedRevision: s.Revision}); err == nil || !strings.Contains(err.Error(), "kander server maintain --project NAME") {
		t.Fatalf("legacy update %v", err)
	}
	if _, err := MoveWithOptions(s.Entry, root, "trash", MoveOptions{Result: "trashed", Reason: "test", Decision: "test"}); err == nil || !strings.Contains(err.Error(), "kander server maintain --project NAME") {
		t.Fatalf("legacy move %v", err)
	}
	if code, _, _, err := CheckBoard(root, []string{fileID}, false); err != nil || code != 0 {
		t.Fatalf("legacy read check %d %v", code, err)
	}
	dirID := "20260907-missing-size-task"
	legacyMigrationCard(t, root, "done", dirID, true, "# Legacy directory\n")
	if code, _, _, err := CheckBoard(root, nil, false); err != nil || code != 0 {
		t.Fatalf("default scope expanded %d %v", code, err)
	}
	if code, _, messages, err := CheckBoard(root, []string{dirID}, false); err != nil || code != 1 || !strings.Contains(strings.Join(messages, ""), "SIZE") {
		t.Fatalf("missing diagnostic %d %v %v", code, messages, err)
	}
	for i, size := range []string{"", "medium", "Small", "small\n- SIZE: large"} {
		id := fmt.Sprintf("20260907-invalid-%d-task", i)
		legacyMigrationCard(t, root, "backlog", id, true, "# Invalid\n- SIZE: "+size+"\n")
		s := transactionSnapshot(t, root, id)
		testassert.Eq(t, s.Entry.Kind, "invalid", "invalid accepted %+v", s)
		testassert.Err(t, ValidateMutable(s.Entry, s.Text), "invalid mutable")
		testassert.Err(t, UpdateDocument(root, id, UpdateOptions{Document: "plan.md", Text: "x", ExpectedRevision: s.Revision}), "invalid attachment mutation")
	}
	testassert.Err(t, testassert.ErrOf(MigrateCards(root, InitOptions{})), "invalid SIZE migrated")
}
func mustScan(t *testing.T, root string) Board {
	t.Helper()
	b, err := Scan(root)
	testassert.NoErr(t, err)
	return b
}

var migrationStages = []string{"prepared", "migration-stage", "migration-source", "migration-write-created", "migration-write-synced", "migration-original-saved", "migration-write-published", "migration-original-removed", "migration-size", "migration-publish", "revision", "committed"}

func migrationRecord(t *testing.T, root string) OperationRecord {
	t.Helper()
	id := "20260907-migration-crash-task"
	before := "# Crash\n- TYPE: Chore\nbody\n"
	legacyMigrationCard(t, root, "backlog", id, false, before)
	testassert.NoErr(t, ensureControl(root))
	r := OperationRecord{Schema: 1, Purpose: "migration", ID: "migration-crash", Phase: "prepared", Revisions: map[string]uint64{id: 1}, Migrations: []FormMigration{{From: filepath.Join("backlog", id+".md"), To: filepath.Join("backlog", id), Before: before, After: addSize(before, "small"), Rewrite: "spec.write-migration-crash", Original: "spec.original-migration-crash"}}}
	testassert.NoErr(t, writeOperation(root, control(root, "operations", r.ID+".json"), r, false))
	return r
}

func TestMigrationFailureRecovery(t *testing.T) {
	for _, stage := range migrationStages {
		t.Run(stage, func(t *testing.T) {
			root := tempBoard(t)
			r := migrationRecord(t, root)
			injected := errors.New("injected migration failure")
			err := applyRecordWithCheckpoint(root, control(root, "operations", r.ID+".json"), &r, func(at string) error {
				if at == stage {
					return injected
				}
				return nil
			})
			testassert.ErrIs(t, err, injected, "checkpoint %s", stage)
			assertMigrationRecovery(t, root, stage)
		})
	}
}
func assertMigrationRecovery(t *testing.T, root, stage string) {
	t.Helper()
	id := "20260907-migration-crash-task"
	if stage != "committed" {
		checkPending := func(view string, err error) {
			t.Helper()
			var pending *Error
			testassert.False(t, !errors.As(err, &pending) || pending.Code != "board.transaction_pending" || !strings.Contains(pending.Message, "migration-crash"), "%s did not identify the prepared migration operation: %v", view, err)
		}
		_, err := Scan(root)
		checkPending("scan", err)
		_, err = ScanTargets(root, []string{id})
		checkPending("targeted scan", err)
	}
	testassert.NoErr(t, testassert.ErrOf(MigrateCards(root, InitOptions{})))
	s := transactionSnapshot(t, root, id)
	testassert.False(t, !s.Entry.IsDirectory() || s.Entry.Kind != "small" || s.Text != "# Crash\n- TYPE: Chore\n- SIZE: small\nbody\n" || s.Revision != 1, "bad recovered snapshot %+v", s)
	b := mustScan(t, root)
	testassert.False(t, len(b.Entries) != 1 || len(b.Problems) != 0, "duplicate or incomplete recovery")
	if n, err := MigrateCards(root, InitOptions{}); err != nil || n != 0 {
		t.Fatalf("non-idempotent %d %v", n, err)
	}
}

func TestMigrationCrashChild(t *testing.T) {
	root := os.Getenv("KANDER_TEST_MIGRATION_ROOT")
	if root == "" {
		return
	}
	stage := os.Getenv("KANDER_TEST_MIGRATION_STAGE")
	locks, err := acquire(root, LockScope{ExclusiveBoard: true})
	testassert.NoErr(t, err)
	defer locks.close()
	records, err := operationRecords(root)
	testassert.NoErr(t, err)
	r := records[0]
	testassert.NoErr(t, applyRecordWithCheckpoint(root, control(root, "operations", r.ID+".json"), &r, func(at string) error {
		if at == stage {
			crashBoundary()
		}
		return nil
	}))
}
func TestMigrationKillRestart(t *testing.T) {
	for _, stage := range migrationStages {
		t.Run(stage, func(t *testing.T) {
			root := tempBoard(t)
			migrationRecord(t, root)
			cmd := exec.Command(os.Args[0], "-test.run=^TestMigrationCrashChild$")
			cmd.Env = append(os.Environ(), "KANDER_TEST_MIGRATION_ROOT="+root, "KANDER_TEST_MIGRATION_STAGE="+stage)
			stdout, err := cmd.StdoutPipe()
			testassert.NoErr(t, err)
			cmd.Stderr = os.Stderr
			testassert.NoErr(t, cmd.Start())
			t.Cleanup(func() { _ = cmd.Process.Kill() })
			ready := make(chan bool, 1)
			go func() {
				scanner := bufio.NewScanner(stdout)
				ready <- scanner.Scan() && scanner.Text() == "crash-boundary"
			}()
			select {
			case ok := <-ready:
				testassert.True(t, ok, "child failed before checkpoint")
			case <-time.After(10 * time.Second):
				t.Fatal("child checkpoint timeout")
			}
			testassert.NoErr(t, cmd.Process.Kill())
			_ = cmd.Wait()
			assertMigrationRecovery(t, root, stage)
		})
	}
}

func TestMigrationUnknownAndConflictingArtifactsPreserved(t *testing.T) {
	root := tempBoard(t)
	r := migrationRecord(t, root)
	target := filepath.Join(root, r.Migrations[0].To)
	testassert.NoErr(t, os.Mkdir(target, 0700))
	testassert.Err(t, testassert.ErrOf(MigrateCards(root, InitOptions{})), "true duplicate recovered")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, r.Migrations[0].From))), "source lost")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(target)), "conflict removed")
	root = tempBoard(t)
	testassert.NoErr(t, ensureControl(root))
	unknown := control(root, "migrations", "unrecorded")
	testassert.NoErr(t, os.Mkdir(unknown, 0700))
	testassert.Err(t, testassert.ErrOf(MigrateCards(root, InitOptions{})), "unknown stage ignored")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(unknown)), "unknown stage removed")
}

func TestMigrationSerializesReadersAndWriters(t *testing.T) {
	root := tempBoard(t)
	legacyMigrationCard(t, root, "backlog", "20260907-concurrent-legacy-task", false, "# Legacy\n")
	current := transactionCard(t, root, "concurrent-current", false)
	locks, err := acquire(root, LockScope{ExclusiveBoard: true})
	testassert.NoErr(t, err)
	var wg sync.WaitGroup
	started := make(chan struct{}, 5)
	results := make(chan error, 5)
	actions := []func() error{
		func() error { _, e := MigrateCards(root, InitOptions{}); return e },
		func() error { _, e := MigrateCards(root, InitOptions{}); return e },
		func() error { _, e := Scan(root); return e },
		func() error {
			return UpdateDocument(root, current.Entry.TaskID, UpdateOptions{Document: "plan.md", Text: "记录", ExpectedRevision: current.Revision})
		},
		func() error {
			_, e := MoveWithOptions(current.Entry, root, "archived", MoveOptions{Result: "cancelled", Reason: "测试", Decision: "测试明确终止"})
			return e
		},
	}
	for _, action := range actions {
		wg.Add(1)
		go func(action func() error) { defer wg.Done(); started <- struct{}{}; results <- action() }(action)
	}
	for range actions {
		<-started
	}
	select {
	case e := <-results:
		t.Fatalf("maintenance lock bypass: %v", e)
	case <-time.After(50 * time.Millisecond):
	}
	testassert.NoErr(t, locks.close())
	wg.Wait()
	close(results)
	failures := 0
	for err := range results {
		if err != nil {
			failures++
			testassert.False(t, !strings.Contains(err.Error(), "revision") && !strings.Contains(err.Error(), "版本"), err)
		}
	}
	testassert.False(t, failures > 1, "unexpected failures %d", failures)
	b := mustScan(t, root)
	testassert.False(t, len(b.Entries) != 2 || len(b.Problems) != 0, "bad concurrent result %+v", b)
}

func TestMigrationStagingRejectsSymlink(t *testing.T) {
	root := tempBoard(t)
	r := migrationRecord(t, root)
	stageParent := control(root, "migrations", r.ID)
	testassert.NoErr(t, os.Mkdir(stageParent, 0700))
	outside := t.TempDir()
	marker := filepath.Join(outside, "spec.md")
	testassert.NoErr(t, os.WriteFile(marker, []byte("outside"), 0600))
	stage := filepath.Join(stageParent, filepath.Base(r.Migrations[0].To))
	if err := os.Symlink(outside, stage); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	testassert.Err(t, testassert.ErrOf(MigrateCards(root, InitOptions{})), "staging symlink followed")
	data, err := os.ReadFile(marker)
	testassert.False(t, err != nil || string(data) != "outside", "outside changed")
	testassert.NoErr(t, testassert.ErrOf(os.Lstat(stage)), "symlink removed")
}

func TestOldWindowSnapshotCannotResurrectAfterFormMigration(t *testing.T) {
	root := tempBoard(t)
	id := "20260907-old-form-cursor-task"
	old := legacyMigrationCard(t, root, "working", id, false, "# Old\n- WINDOW: old\n")
	s := transactionSnapshot(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(MigrateCards(root, InitOptions{Maintenance: true})))
	testassert.Err(t, RollbackDocument(root, s.Entry, s.Text, ""), "old file snapshot rollback succeeded")
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old file resurrected: %v", err)
	}
	current := transactionSnapshot(t, root, id)
	testassert.False(t, !current.Entry.IsDirectory() || current.Text != addSize(s.Text, "small"), "migration overwritten")
}

func TestDisplaySnapshotRemainsReadableAcrossMigration(t *testing.T) {
	root := tempBoard(t)
	id := "20260907-snapshot-migration-task"
	text := "# Original\n- TYPE: Chore\n"
	legacyMigrationCard(t, root, "backlog", id, false, text)
	scanned := mustScan(t, root)
	if n, err := MigrateCards(root, InitOptions{}); err != nil || n != 1 {
		t.Fatalf("migrate %d %v", n, err)
	}
	body, err := scanned.Document(id)
	testassert.False(t, err != nil || body != text, "captured body %q %v", body, err)
	testassert.Err(t, testassert.ErrOf(ReadDocument(scanned.Entries[id])), "stale mutation cursor accepted")
	fresh, err := ReadSnapshot(root, id)
	if err != nil {
		t.Fatalf("fresh snapshot %v", err)
	}
	payload := TaskSummaryOf(fresh.Entry, fresh.Text)
	testassert.False(t, payload.Kind != "small" || !strings.Contains(fresh.Text, "SIZE: small"), "fresh payload %+v", payload)
	if summary := TaskSummaryOf(Entry{Kind: "large"}, "- SIZE: small\n"); summary.Kind != "small" {
		t.Fatal("summary inferred size from entry form")
	}
}

func TestInitMaintenanceAndMigrationCount(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)
	id := "20260907-init-maintenance-task"
	legacyMigrationCard(t, root, "review", id, false, "# Legacy\n")
	if _, _, _, _, err := InitBoardWithOptions("", InitOptions{}); err == nil || !strings.Contains(err.Error(), "--maintenance") {
		t.Fatalf("default init %v", err)
	}
	if _, _, _, migrated, err := InitBoardWithOptions("", InitOptions{Maintenance: true}); err != nil || migrated != 1 {
		t.Fatalf("maintenance init migrated=%d %v", migrated, err)
	}
	if _, _, _, migrated, err := InitBoardWithOptions("", InitOptions{}); err != nil || migrated != 0 {
		t.Fatalf("repeat init migrated=%d %v", migrated, err)
	}
}

func TestSizeScanDoesNotExpandCheckScopeForUnreadableHistory(t *testing.T) {
	root := tempBoard(t)
	for _, state := range []string{"done", "archived"} {
		id := "20260907-" + state + "-invalid-utf8-task"
		legacyMigrationCard(t, root, state, id, true, string([]byte{0xff}))
	}
	if code, _, _, err := CheckBoard(root, nil, false); err != nil || code != 0 {
		t.Fatalf("historical UTF-8 expanded default check: %d %v", code, err)
	}
	if code, _, _, err := CheckBoard(root, nil, true); err == nil && code == 0 {
		t.Fatal("--all ignored unreadable history")
	}
}

func TestRelocateMarkdownDestinationsOnly(t *testing.T) {
	root := t.TempDir()
	from := filepath.Join(root, "backlog", "20260907-a-task.md")
	to := filepath.Join(root, "backlog", "20260907-a-task", "spec.md")
	mapping := map[string]string{from: to, filepath.Join(root, "done", "20260907-b-task.md"): filepath.Join(root, "done", "20260907-b-task", "spec.md")}
	for key, value := range mapping {
		delete(mapping, key)
		mapping[migrationPathKey(key)] = value
	}
	cases := []struct{ name, before, after string }{
		{"inline", `[文字](../done/20260907-b-task.md?q=1&amp;x=2#标题 "title")`, `[文字](../../done/20260907-b-task/spec.md?q=1&amp;x=2#标题 "title")`},
		{"image", `![图](<图 片.png> '图题')`, `![图](<../%E5%9B%BE%20%E7%89%87.png> '图题')`},
		{"escaped", `[x](a\(b\).txt)`, `[x](../a%28b%29.txt)`},
		{"encoded", `[x](a%23b.txt?raw=%23#f)`, `[x](../a%23b.txt?raw=%23#f)`},
		{"entity", `[x](a&amp;b.txt&#35;f)`, `[x](../a%26b.txt#f)`},
		{"reference", "[label][ref]\r\n\r\n[ref]: ../done/20260907-b-task.md \"title\"\r\n", "[label][ref]\r\n\r\n[ref]: ../../done/20260907-b-task/spec.md \"title\"\r\n"},
		{"unused definitions", "[unused]: foo.txt\n[unused]: bar.txt\n", "[unused]: ../foo.txt\n[unused]: ../bar.txt\n"},
		{"multiline", "[label](\n  target.md\n  \"title\"\n)", "[label](\n  ../target.md\n  \"title\"\n)"},
		{"nested", "> - [x](target.md)", "> - [x](../target.md)"},
		{"skip", "`[x](a.md)`\n\n```md\n[x](b.md)\n```\n\n    [x](c.md)\n\n[web](https://example.com/a?q#f) [mail](mailto:x@y.com) [root](/a) [anchor](#a) [query](?x=1)\n", "`[x](a.md)`\n\n```md\n[x](b.md)\n```\n\n    [x](c.md)\n\n[web](https://example.com/a?q#f) [mail](mailto:x@y.com) [root](/a) [anchor](#a) [query](?x=1)\n"},
		{"same spelling in code", "`[x](a.md)` [x](a.md)", "`[x](a.md)` [x](../a.md)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := relocateMarkdown(c.before, from, to, mapping)
			testassert.False(t, err != nil || got != c.after, "got %q err %v want %q", got, err, c.after)
		})
	}
}

const linkA = "20260907-link-a-task"
const linkB = "20260907-link-b-task"
const linkD = "20260907-link-dir-task"

func linkMigrationFixture(t *testing.T) string {
	t.Helper()
	project := t.TempDir()
	root := filepath.Join(project, "kanban")
	for _, state := range States {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(root, state), 0700))
	}
	write := func(path, body string) {
		t.Helper()
		testassert.NoErr(t, os.WriteFile(path, []byte(body), 0600))
	}
	write(filepath.Join(project, "README.md"), "project target")
	write(filepath.Join(filepath.Dir(root), "图 片.png"), "image target")
	legacyMigrationCard(t, root, "backlog", linkA, false, "# A\n- TYPE: Chore\n[说明](../../README.md?q=1#intro)\n[other](../done/"+linkB+".md#b)\n![图](<../../图 片.png>)\n[参考](../done/"+linkD+"/spec.md)\n")
	legacyMigrationCard(t, root, "done", linkB, false, "# B\n- TYPE: Chore\n[back](../backlog/"+linkA+".md)\n")
	directory := legacyMigrationCard(t, root, "done", linkD, true, "# D\n- TYPE: Chore\n- SIZE: large\n[old](../"+linkB+".md)\n[asset](notes.txt)\n")
	write(filepath.Join(filepath.Dir(directory), "notes.txt"), "attachment")
	write(filepath.Join(filepath.Dir(directory), "report.md"), "[旧卡][ref]\n\n[ref]: ../../backlog/"+linkA+".md#intro\n")
	// Repository files outside the board are never scanned or changed.
	write(filepath.Join(project, "outside.md"), "[old](kanban/done/"+linkB+".md)")
	return root
}

func assertLinkTargets(t *testing.T, root string) {
	t.Helper()
	docs := []string{filepath.Join(root, "backlog", linkA, "spec.md"), filepath.Join(root, "done", linkB, "spec.md"), filepath.Join(root, "done", linkD, "spec.md"), filepath.Join(root, "done", linkD, "report.md")}
	wants := [][]string{{filepath.Join(filepath.Dir(root), "README.md"), docs[1], filepath.Join(filepath.Dir(root), "图 片.png"), docs[2]}, {docs[0]}, {docs[1], filepath.Join(root, "done", linkD, "notes.txt")}, {docs[0]}}
	for i, doc := range docs {
		data, err := os.ReadFile(doc)
		testassert.NoErr(t, err)
		parsed := goldmark.DefaultParser().Parse(text.NewReader(data))
		index := 0
		_ = ast.Walk(parsed, func(n ast.Node, enter bool) (ast.WalkStatus, error) {
			if !enter {
				return ast.WalkContinue, nil
			}
			var dest []byte
			switch x := n.(type) {
			case *ast.Link:
				dest = x.Destination
			case *ast.Image:
				dest = x.Destination
			default:
				return ast.WalkContinue, nil
			}
			u, err := url.Parse(markdownURL(dest))
			testassert.NoErr(t, err)
			target := filepath.Clean(filepath.Join(filepath.Dir(doc), filepath.FromSlash(u.Path)))
			testassert.False(t, index >= len(wants[i]) || migrationPathKey(target) != migrationPathKey(wants[i][index]), "%s destination %d = %s", doc, index, target)
			testassert.NoErr(t, testassert.ErrOf(os.ReadFile(target)))
			index++
			return ast.WalkContinue, nil
		})
		testassert.Eq(t, index, len(wants[i]), "lost link in %s", doc)
	}
	original, err := os.ReadFile(filepath.Join(filepath.Dir(root), "outside.md"))
	testassert.False(t, err != nil || string(original) != "[old](kanban/done/"+linkB+".md)", "outside file changed")
	before := map[string]time.Time{}
	contents := map[string]string{}
	for _, doc := range docs {
		info, _ := os.Stat(doc)
		before[doc] = info.ModTime()
		data, _ := os.ReadFile(doc)
		contents[doc] = string(data)
	}
	if n, err := MigrateCards(root, InitOptions{}); err != nil || n != 0 {
		t.Fatalf("repeat: %d %v", n, err)
	}
	for _, doc := range docs {
		info, _ := os.Stat(doc)
		data, _ := os.ReadFile(doc)
		testassert.False(t, !info.ModTime().Equal(before[doc]) || string(data) != contents[doc], "repeat changed content/mtime")
	}
}

func TestMigrationPreservesActualLinkTargets(t *testing.T) {
	root := linkMigrationFixture(t)
	if n, err := MigrateCards(root, InitOptions{}); err != nil || n != 3 {
		t.Fatalf("migration %d %v", n, err)
	}
	assertLinkTargets(t, root)
}

func prepareLinkMigration(t *testing.T, root string) OperationRecord {
	t.Helper()
	testassert.NoErr(t, ensureControl(root))
	b, err := scan(root)
	testassert.NoErr(t, err)
	r, err := planMigration(root, b)
	testassert.NoErr(t, err)
	testassert.NoErr(t, writeOperation(root, control(root, "operations", r.ID+".json"), r, false))
	return r
}

func TestMigrationLinkRecovery(t *testing.T) {
	stages := append([]string{"migration-link-file", "migration-links"}, migrationStages...)
	for _, stage := range stages {
		t.Run(stage, func(t *testing.T) {
			root := linkMigrationFixture(t)
			r := prepareLinkMigration(t, root)
			stop := errors.New("stop")
			err := applyRecordWithCheckpoint(root, control(root, "operations", r.ID+".json"), &r, func(at string) error {
				if at == stage {
					return stop
				}
				return nil
			})
			testassert.ErrIs(t, err, stop)
			testassert.NoErr(t, testassert.ErrOf(MigrateCards(root, InitOptions{})))
			assertLinkTargets(t, root)
		})
	}
}

func TestMigrationLinkKillRestart(t *testing.T) {
	for _, stage := range append([]string{"migration-link-file", "migration-links"}, migrationStages...) {
		t.Run(stage, func(t *testing.T) {
			root := linkMigrationFixture(t)
			prepareLinkMigration(t, root)
			cmd := exec.Command(os.Args[0], "-test.run=^TestMigrationCrashChild$")
			cmd.Env = append(os.Environ(), "KANDER_TEST_MIGRATION_ROOT="+root, "KANDER_TEST_MIGRATION_STAGE="+stage)
			stdout, err := cmd.StdoutPipe()
			testassert.NoErr(t, err)
			cmd.Stderr = os.Stderr
			testassert.NoErr(t, cmd.Start())
			t.Cleanup(func() { _ = cmd.Process.Kill() })
			ready := make(chan bool, 1)
			go func() { s := bufio.NewScanner(stdout); ready <- s.Scan() && s.Text() == "crash-boundary" }()
			select {
			case ok := <-ready:
				testassert.True(t, ok, "child did not reach checkpoint")
			case <-time.After(10 * time.Second):
				t.Fatal("checkpoint timeout")
			}
			testassert.NoErr(t, cmd.Process.Kill())
			_ = cmd.Wait()
			testassert.NoErr(t, testassert.ErrOf(MigrateCards(root, InitOptions{})))
			assertLinkTargets(t, root)
		})
	}
}

func TestMigrationRejectsUnsupportedLinksBeforeWriting(t *testing.T) {
	for _, syntax := range []string{`<img src="relative.png">`, `<img srcset="https://example.com/a.png 1x, local.png 2x">`, `[x](bad%ZZ.md)`, `[x](dir\file.md)`, `[[relative.md]]`} {
		t.Run(syntax, func(t *testing.T) {
			root := tempBoard(t)
			body := "# Card\n- TYPE: Chore\n" + syntax + "\n"
			path := legacyMigrationCard(t, root, "backlog", linkA, false, body)
			testassert.Err(t, testassert.ErrOf(MigrateCards(root, InitOptions{})), "unsupported syntax silently migrated")
			data, err := os.ReadFile(path)
			testassert.False(t, err != nil || string(data) != body, "preflight changed source")
			records, err := operationRecords(root)
			testassert.False(t, err != nil || len(records) != 0, "preflight published a partial plan")
		})
	}
}

func TestMigrationRejectsTamperedLinkAfterImage(t *testing.T) {
	root := linkMigrationFixture(t)
	r := prepareLinkMigration(t, root)
	r.Migrations[0].After = strings.Replace(r.Migrations[0].After, "README.md", "other.md", 1)
	testassert.Err(t, validateRecord(root, &r), "arbitrary link edit accepted")
	r = prepareLinkMigration(t, root)
	r.Files[0].After += "unauthorized body change"
	testassert.Err(t, validateRecord(root, &r), "arbitrary directory body edit accepted")
}

func TestMigrationRecoveryAfterSecondCardPublishes(t *testing.T) {
	root := linkMigrationFixture(t)
	r := prepareLinkMigration(t, root)
	stop := errors.New("second card published")
	published := 0
	err := applyRecordWithCheckpoint(root, control(root, "operations", r.ID+".json"), &r, func(at string) error {
		if at == "migration-publish" {
			published++
			if published == 2 {
				return stop
			}
		}
		return nil
	})
	testassert.False(t, !errors.Is(err, stop) || published != 2, err)
	testassert.NoErr(t, testassert.ErrOf(MigrateCards(root, InitOptions{})))
	assertLinkTargets(t, root)
}

func TestMigrationStationaryHistoricalUnsupportedLinks(t *testing.T) {
	root := linkMigrationFixture(t)
	dir := filepath.Join(root, "archived", "20260701-history-task")
	legacyMigrationCard(t, root, "archived", filepath.Base(dir), true, "# History\n- TYPE: Chore\n- SIZE: large\n")
	body := "见 [构建日志](logs\\build.txt)，[old malformed](logs%ZZ.txt)；依据 [[RFC-7]] 定义\n<img srcset=\"https://example.com/a.png 1x, https://example.com/b.png 2x\">\n<img srcset=\"data:image/png;base64,AAAA 1x, https://example.com/b.png 2x\">\n"
	report := filepath.Join(dir, "report.md")
	testassert.NoErr(t, os.WriteFile(report, []byte(body), 0600))
	info, _ := os.Stat(report)
	testassert.NoErr(t, testassert.ErrOf(MigrateCards(root, InitOptions{})))
	after, _ := os.ReadFile(report)
	afterInfo, _ := os.Stat(report)
	testassert.False(t, string(after) != body || !afterInfo.ModTime().Equal(info.ModTime()), "unrelated history changed")
	assertLinkTargets(t, root)
}

func TestMigrationAffectedUnsupportedReferencesStillFail(t *testing.T) {
	for _, body := range []string{
		`[old](..\` + linkB + `.md)`,
		`[[../` + linkB + `.md]]`,
		`<img srcset="https://example.com/a.png 1x, ../` + linkB + `.md 2x">`,
	} {
		t.Run(body, func(t *testing.T) {
			root := linkMigrationFixture(t)
			from := filepath.Join(root, "done", linkD, "spec.md")
			data, err := os.ReadFile(from)
			testassert.NoErr(t, err)
			testassert.NoErr(t, os.WriteFile(from, append(data, []byte(body)...), 0600))
			testassert.Err(t, testassert.ErrOf(MigrateCards(root, InitOptions{})), "affected unsupported reference silently retained")
			testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "done", linkB+".md"))), "preflight changed legacy card")
		})
	}
}

func TestMigrationDoesNotRewriteProducerEvidence(t *testing.T) {
	root := linkMigrationFixture(t)
	body := "[original reviewed path](../../../../backlog/" + linkA + ".md)\n"
	var paths []string
	for _, kind := range []string{"reviews", "dispatches"} {
		dir := filepath.Join(root, "done", linkD, kind, "run")
		testassert.NoErr(t, os.MkdirAll(dir, 0700))
		path := filepath.Join(dir, "report.md")
		paths = append(paths, path)
		testassert.NoErr(t, os.WriteFile(path, []byte(body), 0600))
	}
	r := prepareLinkMigration(t, root)
	for _, file := range r.Files {
		testassert.False(t, strings.Contains(file.Path, "reviews") || strings.Contains(file.Path, "dispatches"), "producer included")
	}
	testassert.NoErr(t, testassert.ErrOf(MigrateCards(root, InitOptions{})))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		testassert.False(t, err != nil || string(data) != body, "producer original changed")
	}
	root = linkMigrationFixture(t)
	r = prepareLinkMigration(t, root)
	r.Files[0].Path = filepath.Join("done", linkD, "reviews", "original.md")
	testassert.Err(t, validateRecord(root, &r), "replay accepted producer write")
}

func TestMigrationIdleStrayFileDoesNotBlockInit(t *testing.T) {
	root := tempBoard(t)
	legacyMigrationCard(t, root, "backlog", linkD, true, "# Ready\n- TYPE: Chore\n- SIZE: small\n")
	path := filepath.Join(root, "backlog", "notes.md")
	testassert.NoErr(t, os.WriteFile(path, []byte("ordinary notes"), 0600))
	if n, err := MigrateCards(root, InitOptions{}); err != nil || n != 0 {
		t.Fatalf("idle init: %d %v", n, err)
	}
	data, err := os.ReadFile(path)
	testassert.False(t, err != nil || string(data) != "ordinary notes", "stray changed")
	legacyMigrationCard(t, root, "backlog", linkA, false, "# Needs migration\n")
	testassert.ErrContains(t, testassert.ErrOf(MigrateCards(root, InitOptions{})), "kander check", "migration should report structure")
}

func TestMigrationRecoveryPrecedesUnrelatedStructureFailure(t *testing.T) {
	root := tempBoard(t)
	r := migrationRecord(t, root)
	missing := filepath.Join(root, "done", "20260907-missing-spec-task")
	testassert.NoErr(t, os.Mkdir(missing, 0700))
	testassert.Err(t, testassert.ErrOf(MigrateCards(root, InitOptions{})), "missing spec silently accepted")
	data, err := os.ReadFile(filepath.Join(root, r.Migrations[0].To, "spec.md"))
	testassert.False(t, err != nil || string(data) != r.Migrations[0].After, "recovery did not precede structural failure: %v", err)
	records, err := operationRecords(root)
	testassert.False(t, err != nil || records[0].Phase != "committed", "recovery not committed")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(missing)), "unknown directory removed")
}

func TestCheckAggregatesUnreadableDocuments(t *testing.T) {
	root := tempBoard(t)
	for _, id := range []string{linkA, linkB} {
		path := legacyMigrationCard(t, root, "backlog", id, true, "# Placeholder\n")
		testassert.NoErr(t, os.WriteFile(path, []byte{0xff}, 0600))
	}
	code, summary, problems, err := CheckBoard(root, nil, true)
	testassert.False(t, err != nil || code != 1 || summary == "" || len(problems) != 2, "lost diagnostics: %d %q %v %v", code, summary, problems, err)
}

func TestStructuralScanDoesNotMislabelSize(t *testing.T) {
	root := tempBoard(t)
	legacyMigrationCard(t, root, "backlog", linkA, true, "# Small\n- TYPE: Chore\n- SIZE: small\n")
	b, err := scan(root)
	testassert.False(t, err != nil || b.Entries[linkA].Kind != "", "structural scan pretends to know size")
	targeted, _ := scanTargetsOnce(root, []string{linkA})
	testassert.Eq(t, targeted.Entries[linkA].Kind, "", "target scan mislabeled size")
	published, err := Scan(root)
	testassert.False(t, err != nil || published.Entries[linkA].Kind != "small", "public snapshot lost size")
}

func TestMigrationUnknownArtifactsStillBlockIdleInit(t *testing.T) {
	root := tempBoard(t)
	testassert.NoErr(t, ensureControl(root))
	path := control(root, "migrations", "unknown")
	testassert.NoErr(t, fs.CreatePrivateDirectory(root, path))
	testassert.Err(t, testassert.ErrOf(MigrateCards(root, InitOptions{})), "unknown artifact silently allowed")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(path)), "unknown artifact removed")
}

func TestMissingTypeSizeSkipsCodeAndKeepsExactPlacement(t *testing.T) {
	cases := []struct{ before, after string }{
		{"# Title\nbody\n", "# Title\n- SIZE: small\nbody\n"},
		{"# Title\r\nbody\r\n", "# Title\r\n- SIZE: small\r\nbody\r\n"},
		{"# Title", "# Title\n- SIZE: small\n"},
		{"```\n# sample\n```\n\n# Title\n", "```\n# sample\n```\n\n# Title\n- SIZE: small\n"},
		{"~~~md\r\n# sample\r\n~~~\r\n\r\n# Title\r\n", "~~~md\r\n# sample\r\n~~~\r\n\r\n# Title\r\n- SIZE: small\r\n"},
		{"    # sample\n\n# Title\n", "    # sample\n\n# Title\n- SIZE: small\n"},
		{"> # quoted\n\n# Title\n", "> # quoted\n\n# Title\n- SIZE: small\n"},
		{"```\n# sample\n```\n", "- SIZE: small\n```\n# sample\n```\n"},
	}
	for _, c := range cases {
		testassert.Eq(t, addSize(c.before, "small"), c.after)
	}
}

func TestMigrationPreservesUnregisteredAtomicTemporary(t *testing.T) {
	root := tempBoard(t)
	r := migrationRecord(t, root)
	interrupted := errors.New("interrupted inside unrecorded atomic replacement")
	stage := control(root, "migrations", r.ID, filepath.Base(r.Migrations[0].To))
	err := applyRecordWithCheckpoint(root, control(root, "operations", r.ID+".json"), &r, func(at string) error {
		if at != "migration-source" {
			return nil
		}
		f, e := fs.OpenAppendFile(root, filepath.Join(stage, ".spec.md.123.456.tmp"))
		if e != nil {
			return e
		}
		if _, e = f.WriteString("partial"); e != nil {
			return e
		}
		if e = f.Close(); e != nil {
			return e
		}
		return interrupted
	})
	testassert.ErrIs(t, err, interrupted)
	for i := 0; i < 2; i++ {
		if _, err = MigrateCards(root, InitOptions{}); err == nil {
			t.Fatal("unknown temporary unexpectedly recovered")
		}
	}
	if _, err = os.Stat(filepath.Join(root, r.Migrations[0].From)); !os.IsNotExist(err) {
		t.Fatal("expected source already removed")
	}
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(stage, ".spec.md.123.456.tmp"))), "unknown artifact was deleted")
	t.Log("Unregistered leftovers from older atomic writes remain conflicts; only journal-bound scratch files can be recovered")
}

func TestMigrationResumesOnlyMatchingPartialRewrite(t *testing.T) {
	for _, corrupt := range []bool{false, true} {
		root := tempBoard(t)
		r := migrationRecord(t, root)
		stopped := errors.New("stop before writing replacement")
		testassert.ErrIs(t, applyRecordWithCheckpoint(root, control(root, "operations", r.ID+".json"), &r, func(at string) error {
			if at == "migration-write-created" {
				return stopped
			}
			return nil
		}), stopped)
		stage := control(root, "migrations", r.ID, filepath.Base(r.Migrations[0].To))
		rewrite, _ := migrationWriteNames(r.ID, r.Migrations[0])
		partial := r.Migrations[0].After[:15]
		if corrupt {
			partial = "unrelated bytes"
		}
		file, err := fs.OpenAppendFile(root, filepath.Join(stage, rewrite))
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(file.WriteString(partial)))
		if err = file.Close(); err != nil {
			t.Fatal(err)
		}
		if corrupt {
			testassert.Err(t, testassert.ErrOf(MigrateCards(root, InitOptions{})), "unrelated content adopted")
			data, err := fs.ReadRegularFile(root, filepath.Join(stage, rewrite))
			testassert.False(t, err != nil || string(data) != partial, "conflicting bytes removed")
		} else {
			assertMigrationRecovery(t, root, "migration-write-created")
		}
	}
}

func TestMigrationLegacyRecordUsesOperationBoundScratchNames(t *testing.T) {
	root := tempBoard(t)
	r := migrationRecord(t, root)
	r.Migrations[0].Rewrite = ""
	r.Migrations[0].Original = ""
	path := control(root, "operations", r.ID+".json")
	testassert.NoErr(t, writeOperation(root, path, r, true))
	stop := errors.New("legacy record interrupted with named scratch")
	testassert.ErrIs(t, applyRecordWithCheckpoint(root, path, &r, func(at string) error {
		if at == "migration-write-created" {
			return stop
		}
		return nil
	}), stop)
	assertMigrationRecovery(t, root, "migration-write-created")
}
