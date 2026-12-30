package board

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
)

type notFoundError struct{ inner *Error }

func (e *notFoundError) Error() string { return e.inner.Error() }

func boardNotFound() error {
	return &notFoundError{inner: kanbanError("board.board_directory_not_found_run_inside_a_project_or")}
}

func expandUser(path string) string {
	if path == "" || path[0] != '~' {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	if path == "~" {
		return home
	}
	if strings.HasPrefix(path, "~/") || (runtime.GOOS == "windows" && strings.HasPrefix(path, `~\`)) {
		return filepath.Join(home, path[2:])
	}
	return path
}

func absoluteUserPath(path string) (string, error) {
	expanded := expandUser(path)
	abs, err := filepath.Abs(expanded)
	if err != nil {
		return "", kanbanError("board.invalid_board_path", path)
	}
	return abs, nil
}

func ensureWindowsLexicalPathSafe(path string) error {
	if !isWindows() {
		return nil
	}
	absolute, err := absoluteUserPath(path)
	if err != nil {
		return err
	}
	vol := filepath.VolumeName(absolute)
	if vol == "" {
		return kanbanError("board.invalid_board_path", path)
	}
	current := vol
	if !strings.HasSuffix(current, string(os.PathSeparator)) {
		current += string(os.PathSeparator)
	}
	rest := strings.TrimPrefix(absolute, current)
	if rest == absolute {
		rest = strings.TrimPrefix(absolute, vol)
		rest = strings.TrimPrefix(rest, string(os.PathSeparator))
	}
	candidates := []string{strings.TrimRight(current, `/\`)}
	if rest != "" {
		for part := range strings.SplitSeq(rest, string(os.PathSeparator)) {
			if part == "" {
				continue
			}
			current = filepath.Join(current, part)
			candidates = append(candidates, current)
		}
	}
	for _, candidate := range candidates {
		if _, err := os.Lstat(candidate); err != nil {
			if os.IsNotExist(err) {
				break
			}
			return kanbanError("board.invalid_board_path", candidate)
		}
		if fs.IsReparsePoint(candidate) {
			return kanbanError("board.board_path_component_must_not_be_a_symlink_reparse", candidate)
		}
	}
	return nil
}

func gitMainWorktree(directory string) string {
	abs, err := absoluteUserPath(directory)
	if err != nil {
		return ""
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return ""
	}
	cmd := exec.Command("git", "-C", abs, "worktree", "list", "--porcelain")
	process.HideWindow(cmd)
	output, err := cmd.Output()
	if err != nil {
		return ""
	}
	for line := range strings.SplitSeq(string(output), "\n") {
		if worktree, ok := strings.CutPrefix(line, "worktree "); ok {
			resolved, err := absoluteUserPath(worktree)
			if err != nil {
				return ""
			}
			return resolved
		}
	}
	return ""
}

func existsNoFollow(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func boardRootReparseError(path string) error {
	return kanbanError("board.board_directory_does_not_exist_or_is_a_symlink", path)
}

func inspectBoardCandidate(candidate string) (abs string, hit bool, err error) {
	if err := ensureWindowsLexicalPathSafe(candidate); err != nil {
		return "", false, err
	}
	if !existsNoFollow(candidate) {
		return "", false, nil
	}
	if fs.IsReparsePoint(candidate) {
		return "", false, boardRootReparseError(candidate)
	}
	info, err := os.Lstat(candidate)
	if err != nil {
		return "", false, kanbanError("board.invalid_board_path", candidate)
	}
	if !info.IsDir() {
		return "", false, kanbanError("board.board_path_is_not_a_directory", candidate)
	}
	abs, err = absoluteUserPath(candidate)
	if err != nil {
		return "", false, err
	}
	return abs, true, nil
}

func BoardRoot() (string, error) {
	if os.Getenv(EnvBoardDir) != "" {
		return BoardRootAt("")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", boardNotFound()
	}
	return BoardRootAt(cwd)
}

func BoardRootAt(cwd string) (string, error) {
	if configured := os.Getenv(EnvBoardDir); configured != "" {
		root, err := absoluteUserPath(configured)
		if err != nil {
			return "", err
		}
		if err := ensureWindowsLexicalPathSafe(root); err != nil {
			return "", err
		}
		return root, nil
	}
	if main := gitMainWorktree(cwd); main != "" {
		abs, hit, err := inspectBoardCandidate(filepath.Join(main, "kanban"))
		if err != nil {
			return "", err
		}
		if hit {
			return abs, nil
		}
	}
	current, err := absoluteUserPath(cwd)
	if err != nil {
		return "", err
	}
	if err := ensureWindowsLexicalPathSafe(current); err != nil {
		return "", err
	}
	for {
		abs, hit, err := inspectBoardCandidate(filepath.Join(current, "kanban"))
		if err != nil {
			return "", err
		}
		if hit {
			return abs, nil
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	return "", boardNotFound()
}
