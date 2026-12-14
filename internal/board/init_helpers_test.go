package board

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/fs"
)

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
