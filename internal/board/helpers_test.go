package board

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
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
	testassert.NoErr(t, os.MkdirAll(rulesDir, 0o755))
	testassert.NoErr(t, os.WriteFile(filepath.Join(rulesDir, "KANDER-KANBAN-RULES.md"), []byte("# rules\n"), 0o644))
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
	if _, exists, err := readCompactionReceipt(root, run.RunID); err != nil || !exists {
		t.Fatalf("receipt of %s: exists=%v %v", run.RunID, exists, err)
	}
}
