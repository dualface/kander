package board

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// fixtureWrite publishes card text through a cursor without touching the
// execution ledger. It reproduces a write only tests may make: production code
// changes OWNER, SESSION and WINDOW through the transition entrances.
func fixtureWrite(root string, entry Entry, text string) error {
	if entry.Version == nil {
		return kanbanError("board.transaction_conflict", entry.TaskID)
	}
	entry.Version.mu.Lock()
	defer entry.Version.mu.Unlock()
	err := WithTransaction(root, LockScope{Tasks: []string{entry.TaskID}}, func(tx *Transaction) error {
		s, err := tx.Expect(entry.TaskID, entry.State, entry.Version.revision)
		if err != nil {
			return err
		}
		if err = tx.requireExecution(s, entry.Version.authorization, false); err != nil {
			return err
		}
		if err = tx.requireFullExecution(s); err != nil {
			return err
		}
		if authFrom(text) != authFrom(s.Text) {
			return dispatchError(entry.TaskID)
		}
		return tx.Put(entry.TaskID, "spec.md", text)
	})
	if err == nil {
		entry.Version.revision++
	}
	return err
}

// The board tests drive the card library through these helpers. Each one makes
// the library call a fixture needs against the board of the current test and
// reports a failure on stderr the way a command would, so a test keeps asserting
// the library's behavior and messages without a command front end.

func reportCard(err error) int {
	if err != nil {
		fmt.Fprintf(os.Stderr, "kander: %s\n", err)
		return 1
	}
	return 0
}

// newCard creates a backlog card in the language the test configuration names.
func newCard(kind, slug, title string, large bool) int {
	return newCardIn(kind, slug, title, "", large)
}

// newCardIn is newCard with an explicit card language; empty takes the configured one.
func newCardIn(kind, slug, title, language string, large bool) int {
	root, err := BoardRoot()
	if err != nil {
		return reportCard(err)
	}
	if language == "" {
		cfg, err := config.Load(false)
		if err != nil {
			return reportCard(err)
		}
		language = cfg.AgentLanguage
	}
	language, err = config.ValidateAgentLanguage(language)
	if err != nil {
		return reportCard(err)
	}
	target, err := NewTask(root, kind, slug, title, language, large)
	if err == nil {
		fmt.Println(target)
	}
	return reportCard(err)
}

func moveCard(id, state string) int { return moveCardWith(id, state, MoveOptions{}) }

func moveCardWith(id, state string, options MoveOptions) int {
	root, err := BoardRoot()
	if err != nil {
		return reportCard(err)
	}
	loaded, err := LoadBoard(root)
	if err != nil {
		return reportCard(err)
	}
	entry, err := Locate(loaded, id)
	if err != nil {
		return reportCard(err)
	}
	moved, err := MoveWithOptions(entry, root, state, options)
	if err == nil {
		fmt.Println(moved.Path)
	}
	return reportCard(err)
}

func pickCard(id string) int { return moveCard(id, "todo") }

// checkBoardCmd runs the structural check of the current test board and prints
// its report the way a command would.
func checkBoardCmd(all bool, tasks ...string) int {
	root, err := BoardRoot()
	if err != nil {
		return reportCard(err)
	}
	code, stdout, stderr, err := CheckBoard(root, tasks, all)
	if err != nil {
		return reportCard(err)
	}
	for _, line := range stderr {
		fmt.Fprintln(os.Stderr, line)
	}
	os.Stdout.WriteString(stdout)
	return code
}

// loadBoardCmd loads the current test board, which repairs a missing review
// directory and rejects an unusable state directory.
func loadBoardCmd() int {
	root, err := BoardRoot()
	if err != nil {
		return reportCard(err)
	}
	_, err = LoadBoard(root)
	return reportCard(err)
}

// initBoardCmd initializes the board of project and prints where it landed.
func initBoardCmd(project string) int {
	root, _, rules, _, err := InitBoardWithOptions(project, InitOptions{})
	if err == nil {
		fmt.Println(t("board.initialized", root))
		fmt.Println(t("board.rules", rules))
	}
	return reportCard(err)
}

// endDispatchCmd ends a dispatch as failed or cancelled by verb. A decision
// that is present but blank is refused before any write.
func endDispatchCmd(verb, task, id string, revision uint64, reason, decision string) int {
	root, err := BoardRoot()
	if err != nil {
		return reportCard(err)
	}
	state := DispatchFailed
	if verb == "cancel" {
		state = DispatchCancelled
	}
	var decisions []string
	if decision != "" {
		if strings.TrimSpace(decision) == "" {
			return reportCard(fmt.Errorf("blank decision"))
		}
		decisions = append(decisions, decision)
	}
	return reportCard(EndDispatch(root, task, id, revision, state, reason, decisions...))
}

// IsBoardNotFound reports whether the error means "no board could be located".
func IsBoardNotFound(err error) bool {
	var nf *notFoundError
	return errors.As(err, &nf)
}

func rulesPath() (string, error) {
	paths, err := installPathsFn()
	if err != nil {
		return "", &Error{Message: err.Error()}
	}
	return filepath.Join(paths.RulesDir, "KANDER-KANBAN-RULES.md"), nil
}

func addGitExclude(root string) (string, error) {
	parent := filepath.Dir(root)
	cmd := exec.Command("git", "-C", parent, "rev-parse", "--show-toplevel")
	out, err := cmd.Output()
	if err != nil {
		return "", nil
	}
	gitRoot, err := absoluteUserPath(strings.TrimSpace(string(out)))
	if err != nil {
		return "", err
	}
	boardAbs, err := absoluteUserPath(root)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(gitRoot, boardAbs)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", nil
	}
	pattern := "/" + strings.Trim(filepath.ToSlash(rel), "/") + "/"
	excludeCmd := exec.Command("git", "-C", gitRoot, "rev-parse", "--git-path", "info/exclude")
	excludeOut, err := excludeCmd.Output()
	if err != nil {
		return "", kanbanError("board.cannot_locate_git_info_exclude")
	}
	exclude := strings.TrimSpace(string(excludeOut))
	if exclude == "" {
		return "", kanbanError("board.cannot_locate_git_info_exclude")
	}
	if !filepath.IsAbs(exclude) {
		exclude = filepath.Join(gitRoot, exclude)
	}
	exclude, err = absoluteUserPath(exclude)
	if err != nil {
		return "", err
	}
	if err := fs.EnsureInheritedDirectoryPath(filepath.Dir(exclude)); err != nil {
		return "", wrapFS(err, "board.cannot_locate_git_info_exclude")
	}
	openRoot := gitRoot
	if isWindows() {
		anchor, err := volumeAnchor(exclude)
		if err != nil {
			return "", err
		}
		openRoot = anchor
	}
	if err := fs.AppendUniqueLine(openRoot, exclude, pattern); err != nil {
		return "", wrapFS(err,
			"board.failed_to_update_git_exclude", exclude, err.Error(),
		)
	}
	return exclude, nil
}

func InitBoard(project string) (root string, exclude string, rules string, err error) {
	root, exclude, rules, _, err = InitBoardWithOptions(project, InitOptions{})
	return
}

// PlannedInitRoot returns the board path InitBoard would create for project.
// An empty project uses KANBAN_DIR, the Git main worktree, or the current directory.
func PlannedInitRoot(project string) (string, error) {
	return resolveInitRoot(project)
}

func resolveInitRoot(project string) (string, error) {
	configured := os.Getenv(EnvBoardDir)
	if project != "" && configured != "" {
		return "", kanbanError("board.project_path_and_kanban_dir_cannot_be_used_together")
	}
	var root string
	if project != "" {
		proj, err := absoluteUserPath(project)
		if err != nil {
			return "", err
		}
		if err := ensureWindowsLexicalPathSafe(proj); err != nil {
			return "", err
		}
		info, err := os.Stat(proj)
		if err != nil || !info.IsDir() {
			return "", kanbanError("board.project_directory_does_not_exist", proj)
		}
		root = filepath.Join(proj, "kanban")
	} else if configured != "" {
		var err error
		root, err = absoluteUserPath(configured)
		if err != nil {
			return "", err
		}
	} else {
		cwd, err := os.Getwd()
		if err != nil {
			return "", kanbanError("board.project_directory_does_not_exist", cwd)
		}
		proj := gitMainWorktree(cwd)
		if proj == "" {
			var e error
			proj, e = absoluteUserPath(cwd)
			if e != nil {
				return "", e
			}
		}
		root = filepath.Join(proj, "kanban")
	}
	if err := ensureWindowsLexicalPathSafe(root); err != nil {
		return "", err
	}
	return root, nil
}

// InitBoardWithOptions initializes and explicitly migrates under maintenance access.
func InitBoardWithOptions(project string, options InitOptions) (root string, exclude string, rules string, migrated int, err error) {
	root, err = resolveInitRoot(project)
	if err != nil {
		return "", "", "", migrated, err
	}
	if existsNoFollow(root) && !isDirNoFollow(root) {
		return "", "", "", migrated, kanbanError("board.board_path_is_not_a_directory", root)
	}
	if isWindows() {
		if err := ensurePrivateBoardDirectory(root); err != nil {
			return "", "", "", migrated, err
		}
	} else {
		if err := fs.EnsureInheritedDirectoryPath(root); err != nil {
			return "", "", "", migrated, wrapFS(err, "board.board_path_is_not_a_directory", root)
		}
	}
	for _, state := range States {
		if err := createStateDirectory(filepath.Join(root, state)); err != nil {
			return "", "", "", migrated, err
		}
	}
	if migrated, err = MigrateCards(root, options); err != nil {
		return "", "", "", migrated, err
	}
	report, pruneErr := PruneArchived(root)
	report.Err = pruneErr
	if options.Pruned != nil {
		*options.Pruned = report
	}
	exclude, err = addGitExclude(root)
	if err != nil {
		return "", "", "", migrated, err
	}
	rules, err = rulesPath()
	if err != nil {
		return "", "", "", migrated, err
	}
	return root, exclude, rules, migrated, nil
}

// readCardDocumentForTest reads one document of a card inside a read-only
// transaction for unit tests.
func readCardDocumentForTest(root, id, name string) (Snapshot, string, error) {
	id, err := NormalizeTaskID(id)
	if err != nil {
		return Snapshot{}, "", err
	}
	var (
		s    Snapshot
		text string
	)
	err = WithTransaction(root, LockScope{Tasks: []string{id}, ReadOnly: true}, func(tx *Transaction) error {
		var e error
		if s, e = tx.Snapshot(id); e != nil {
			return e
		}
		if text, e = tx.Read(id, name); e != nil {
			if errors.Is(e, os.ErrNotExist) {
				return kanbanError("board.document_not_found", name)
			}
			return e
		}
		if !utf8.ValidString(text) {
			return kanbanError("board.task_document_is_not_valid_utf_8", name)
		}
		if name == "spec.md" {
			text, _ = normalizeLegacyCard(text)
		}
		return nil
	})
	if err != nil {
		return Snapshot{}, "", err
	}
	return s, text, nil
}

func TestPlannedInitRootMatchesInitBoard(t *testing.T) {
	resetLang(t)
	project := t.TempDir()
	t.Setenv(EnvBoardDir, "")
	rulesDir := filepath.Join(t.TempDir(), "rules")
	testkit.WriteFile(t, filepath.Join(rulesDir, "KANDER-KANBAN-RULES.md"), "# rules\n")
	installPathsFn = func() (config.InstallPaths, error) {
		return config.InstallPaths{RulesDir: rulesDir}, nil
	}
	t.Cleanup(func() { installPathsFn = config.CurrentInstallPaths })

	planned, err := PlannedInitRoot(project)
	testassert.NoErr(t, err)
	testassert.Eq(t, planned, filepath.Join(project, "kanban"), "planned=%s", planned)
	root, _, _, err := InitBoard(project)
	testassert.NoErr(t, err)
	testassert.Eq(t, root, planned, "init=%s planned=%s", root, planned)

	cwd := t.TempDir()
	t.Chdir(cwd)
	planned, err = PlannedInitRoot("")
	testassert.NoErr(t, err)
	testassert.Eq(t, planned, filepath.Join(cwd, "kanban"), "cwd planned=%s", planned)
}

// backupFixture is a board with archived, settled runs whose receipts the
// tests move between compactions/ and compaction-backups/.
type backupFixture struct {
	root  string
	cards []string
}

// compactedRun adds a card with one settled run and compacts it.
func (f *backupFixture) compactedRun(t *testing.T, slug string) ReviewRun {
	t.Helper()
	run := f.settledRun(t, slug)
	compact(t, f.root, false)
	testassert.NoErr(t, testassert.ErrOf(os.Stat(compactionReceiptPath(f.root, run.RunID))), "%s not compacted", run.RunID)
	return run
}

// settledRun adds a done card with one settled run and no compaction receipt.
func (f *backupFixture) settledRun(t *testing.T, slug string) ReviewRun {
	t.Helper()
	id := pruneCard(t, f.root, slug, "")
	run := settledCompactionRun(t, f.root, slug+"-run", id)
	relocateCards(t, f.root, "done", id)
	f.cards = append(f.cards, id)
	return run
}

func (f *backupFixture) archive(t *testing.T) {
	t.Helper()
	relocateCards(t, f.root, "archived", f.cards...)
}

func requireRunPruned(t *testing.T, root string, run ReviewRun, want bool) {
	t.Helper()
	paths := []string{reviewPath(root, "runs", run.RunID), reviewPath(root, "batches", run.BatchID+".json"), reviewPath(root, "plans", "plan-"+run.RunID+".json")}
	for _, path := range paths {
		requireExists(t, path, !want)
	}
}

func requireReceipt(t *testing.T, root string, run ReviewRun) {
	t.Helper()
	requireExists(t, compactionReceiptPath(root, run.RunID), true)
	_, exists, err := readCompactionReceipt(root, run.RunID)
	testassert.False(t, err != nil || !exists, "receipt of %s: exists=%v %v", run.RunID, exists, err)
}

func mustCmd(t *testing.T, fn func() int, label ...string) (string, string) {
	t.Helper()
	code, out, errb := capture(t, fn)
	testassert.Eq(t, code, 0, "%s: stderr=%s out=%s", strings.Join(label, " "), errb, out)
	return out, errb
}

func mustFailCmd(t *testing.T, fn func() int, wantStderr ...string) (int, string, string) {
	t.Helper()
	code, out, errb := capture(t, fn)
	testassert.NotEq(t, code, 0, "expected command failure: out=%q stderr=%q", out, errb)
	for _, want := range wantStderr {
		testassert.Contains(t, errb, want, "stderr=%q", errb)
	}
	return code, out, errb
}

func mustNewCard(t *testing.T, kind, slug, title string, large bool) string {
	t.Helper()
	mustCmd(t, func() int { return newCard(kind, slug, title, large) }, "new", slug)
	return todayID(slug)
}

func requireBoardCode(t *testing.T, err error, code string, msg ...any) *Error {
	t.Helper()
	if len(msg) == 0 {
		msg = []any{"got error %v, want board error code %q", err, code}
	}
	e := testassert.ErrAs[*Error](t, err, msg...)
	testassert.Eq(t, e.Code, code, "got error %v (code %q), want code %q", err, e.Code, code)
	return e
}

func requireBlockedErr(t *testing.T, err error, want ...string) *CoordinatorBlockedError {
	t.Helper()
	b := testassert.ErrAs[*CoordinatorBlockedError](t, err)
	for _, part := range want {
		testassert.Contains(t, err.Error(), part)
	}
	return b
}

func requireNotExist(t *testing.T, path string, msg ...any) {
	t.Helper()
	_, err := os.Stat(path)
	testassert.ErrIs(t, err, os.ErrNotExist, msg...)
}

func requireDir(t *testing.T, path string, msg ...any) {
	t.Helper()
	info, err := os.Stat(path)
	testassert.NoErr(t, err, msg...)
	testassert.True(t, info.IsDir(), msg...)
}

func mustReadSnapshot(t *testing.T, root, id string) Snapshot {
	t.Helper()
	s, err := ReadSnapshot(root, id)
	testassert.NoErr(t, err)
	return s
}

func mustReadPlan(t *testing.T, root, id string) ReviewPlan {
	t.Helper()
	p, err := ReadReviewPlan(root, id)
	testassert.NoErr(t, err)
	return p
}

func mustReadBatch(t *testing.T, root, id string) ReviewBatch {
	t.Helper()
	b, err := ReadReviewBatch(root, id)
	testassert.NoErr(t, err)
	return b
}

func mustReadBatchView(t *testing.T, root, id string) ReviewBatchView {
	t.Helper()
	v, err := ReadReviewBatchView(root, id)
	testassert.NoErr(t, err)
	return v
}

func mustReadDispatch(t *testing.T, root, taskID, id string) Dispatch {
	t.Helper()
	d, err := ReadDispatch(root, taskID, id)
	testassert.NoErr(t, err)
	return d
}

func mustReadCheckpoint(t *testing.T, root, groupID string) CoordinatorCheckpoint {
	t.Helper()
	c, err := ReadCoordinatorCheckpoint(root, groupID)
	testassert.NoErr(t, err)
	return c
}

func mustReadRun(t *testing.T, root, runID string) ReviewRun {
	t.Helper()
	r, err := ReadReviewRun(root, runID)
	testassert.NoErr(t, err)
	return r
}

func mustTaskProgress(t *testing.T, root, id string) ReviewProgress {
	t.Helper()
	p, err := ReviewTaskProgress(root, id)
	testassert.NoErr(t, err)
	return p
}

func mustMoveEntry(t *testing.T, root string, entry Entry, state string) Entry {
	t.Helper()
	moved, err := MoveEntry(entry, root, state)
	testassert.NoErr(t, err)
	return moved
}

func mustMove(t *testing.T, root string, entry Entry, state string, opts MoveOptions) Entry {
	t.Helper()
	moved, err := MoveWithOptions(entry, root, state, opts)
	testassert.NoErr(t, err)
	return moved
}

func mustMoveID(t *testing.T, root, id, state string) Snapshot {
	t.Helper()
	mustMoveEntry(t, root, transactionSnapshot(t, root, id).Entry, state)
	return transactionSnapshot(t, root, id)
}

func mustPutSpec(t *testing.T, root, id, text string) {
	t.Helper()
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error {
		return tx.Put(id, "spec.md", text)
	}))
}

func mustPutGroup(t *testing.T, root, group, name, text string) {
	t.Helper()
	testassert.NoErr(t, WithTransaction(root, LockScope{Groups: []string{group}}, func(tx *Transaction) error {
		return tx.PutGroup(group, name, text)
	}))
}

func mustFinalizeRun(t *testing.T, root string, in ReviewInput, reqs map[string]string, adv *ReviewAdvance, report []byte) ReviewRun {
	t.Helper()
	run, _, err := PrepareReviewRun(root, in, reqs, adv, archiveOriginals(), "test")
	testassert.NoErr(t, err)
	run.LaunchStatus, run.ExecutionStatus = "started", "ok"
	run, err = FinalizeReviewRun(root, run, report)
	testassert.NoErr(t, err)
	return run
}

func findingsWith(blocking []ReviewFinding, nonBlocking ...ReviewFinding) ReviewFindings {
	f := emptyFindings()
	if len(blocking) > 0 {
		f.Findings = blocking
	}
	if len(nonBlocking) > 0 {
		f.NonBlocking = nonBlocking
	}
	return f
}

func mustCloseNA(t *testing.T, root, batch string) {
	t.Helper()
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, batch, map[string]ReviewRoleConclusion{}, nil)))
}

func mustReconcile(t *testing.T, root string, r CoordinatorReconcile, verify func(context.Context, CoordinatorGitFacts) error) CoordinatorCheckpoint {
	t.Helper()
	c, err := ReconcileCoordinator(t.Context(), root, r, verify)
	testassert.NoErr(t, err)
	return c
}

func mustClaim(t *testing.T, root string, claim CoordinatorClaim) CoordinatorCheckpoint {
	t.Helper()
	c, err := ClaimCoordinator(t.Context(), root, claim)
	testassert.NoErr(t, err)
	return c
}

func seedGateBoard(t *testing.T, slug string, reqs map[string]string) (string, string, ReviewPlan) {
	t.Helper()
	root := tempBoard(t)
	id := gateCard(t, root, slug)
	return root, id, gatePlan(t, root, []string{id}, reqs)
}

func seedGateCards(t *testing.T, reqs map[string]string, slugs ...string) (string, []string, ReviewPlan) {
	t.Helper()
	root := tempBoard(t)
	ids := make([]string, len(slugs))
	for i, slug := range slugs {
		ids[i] = gateCard(t, root, slug)
	}
	return root, ids, gatePlan(t, root, ids, reqs)
}

// killAtBoundary spawns a crash-child test subprocess, waits until it prints
// marker on stdout, kills it, and waits for process exit.
func killAtBoundary(t *testing.T, testName, marker string, extraEnv ...string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^"+testName+"$")
	cmd.Env = append(os.Environ(), extraEnv...)
	stdout, err := cmd.StdoutPipe()
	testassert.NoErr(t, err)
	cmd.Stderr = os.Stderr
	testassert.NoErr(t, cmd.Start())
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	reached := make(chan bool, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		reached <- scanner.Scan() && scanner.Text() == marker
	}()
	select {
	case ok := <-reached:
		testassert.True(t, ok, "child failed before %s", marker)
	case <-time.After(15 * time.Second):
		t.Fatalf("child %s timeout", marker)
	}
	testassert.NoErr(t, cmd.Process.Kill())
	testassert.Err(t, cmd.Wait(), "child was not killed")
}

func mustRegularExists(t *testing.T, root, path string) bool {
	t.Helper()
	ok, err := fs.RegularFileExists(root, path)
	testassert.NoErr(t, err)
	return ok
}

func mustListDir(t *testing.T, root, path string) []fs.DirEntry {
	t.Helper()
	entries, err := fs.ListDirectory(root, path)
	testassert.NoErr(t, err)
	return entries
}

func mustOpRecords(t *testing.T, root string) []OperationRecord {
	t.Helper()
	records, err := operationRecords(root)
	testassert.NoErr(t, err)
	return records
}

func mustReadVersion(t *testing.T, root, id string) versionRecord {
	t.Helper()
	v, err := readVersion(root, id)
	testassert.NoErr(t, err)
	return v
}

func mustReauthorize(t *testing.T, root, taskID, id string, rev uint64, evidence ...WrapUpExitEvidence) Dispatch {
	t.Helper()
	d, err := ReauthorizeDispatch(root, taskID, id, rev, evidence...)
	testassert.NoErr(t, err)
	return d
}

func mustPublishDisposition(t *testing.T, root, batch string) ReviewBatchView {
	t.Helper()
	v, err := PublishReviewDisposition(root, batch)
	testassert.NoErr(t, err)
	return v
}
