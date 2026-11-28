package remote

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/probe"
)

// worktreesDir is the directory below the project main worktree that holds the
// task worktrees, worktreesDir/<task-id>/g<generation>.
const worktreesDir = "worktrees"

// worktreesExclude is the info/exclude line that keeps the task worktrees out
// of the project main worktree's status.
const worktreesExclude = "/" + worktreesDir + "/"

// MainWorktreeMissingError refuses a new generation in a repository without a
// main worktree (a bare repository): its task worktrees have no project
// directory to live in, and <bare>/worktrees is Git's own administrative
// directory.
type MainWorktreeMissingError struct {
	Repository string
}

func (e *MainWorktreeMissingError) Error() string {
	return config.Text("remote.main_worktree_missing", e.Repository)
}

// MainWorktree returns the project main worktree of the repository of dir: the
// first entry Git lists, as Git prints it (Git resolves symbolic links). A bare
// repository has none and returns *MainWorktreeMissingError.
func MainWorktree(ctx context.Context, dir string) (string, error) {
	listing, err := gitCommand(ctx, dir, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return "", err
	}
	main, bare := "", false
	for field := range strings.SplitSeq(listing, "\x00") {
		if field == "" {
			break
		}
		if path, ok := strings.CutPrefix(field, "worktree "); ok {
			main = path
		}
		if field == "bare" {
			bare = true
		}
	}
	if main == "" || !filepath.IsAbs(main) {
		return "", errors.New(config.Text("remote.main_worktree_unknown", dir))
	}
	if bare {
		return "", &MainWorktreeMissingError{Repository: main}
	}
	return filepath.Clean(main), nil
}

// projectWorktreePath is the task worktree of a generation below the project
// main worktree.
func projectWorktreePath(main, task string, generation uint64) string {
	return filepath.Join(main, worktreesDir, task, fmt.Sprintf("g%d", generation))
}

// legacyWorktreePath is where earlier releases created the task worktree of a
// generation: below the client's project directory. Generations created there
// stay there.
func legacyWorktreePath(root, task string, generation uint64) string {
	return filepath.Join(root, worktreesDir, task, fmt.Sprintf("g%d", generation))
}

// projectWorktreeMain returns the project main worktree a task worktree path
// below <main>/worktrees/<task>/g<generation> names, and false for any other
// path.
func projectWorktreeMain(path, task string, generation uint64) (string, bool) {
	clean := filepath.Clean(path)
	if !filepath.IsAbs(clean) {
		return "", false
	}
	taskDir := filepath.Dir(clean)
	dir := filepath.Dir(taskDir)
	if filepath.Base(clean) != fmt.Sprintf("g%d", generation) || filepath.Base(taskDir) != task || filepath.Base(dir) != worktreesDir {
		return "", false
	}
	main := filepath.Dir(dir)
	if main == dir {
		return "", false
	}
	return main, true
}

// prepareProjectWorktreeDir makes sure the project main worktree ignores its
// task worktrees, appending worktreesExclude to the repository's info/exclude
// when nothing ignores them yet, then creates <main>/worktrees/<task>/ level by
// level from the volume root without following a symbolic link or reparse
// point. Git creates the generation directory itself.
func prepareProjectWorktreeDir(ctx context.Context, main, path string) error {
	rel, err := filepath.Rel(main, path)
	if err != nil {
		return err
	}
	rel = filepath.ToSlash(rel)
	// A symbolic link, reparse point or non-directory on the way is refused
	// before anything is written, so a refusal leaves no exclude line and no
	// directory. The creation below checks the levels again without following
	// links.
	for _, level := range []string{filepath.Join(main, worktreesDir), filepath.Dir(path)} {
		if _, err := fs.DirectoryExists(main, level); err != nil {
			return errors.New(config.Text("remote.worktrees_path_refused", level, err.Error()))
		}
	}
	ignored, err := gitIgnores(ctx, main, rel)
	if err != nil {
		return err
	}
	if !ignored {
		exclude, err := gitCommand(ctx, main, "rev-parse", "--path-format=absolute", "--git-path", "info/exclude")
		if err != nil {
			return err
		}
		if !filepath.IsAbs(exclude) {
			return errors.New(config.Text("remote.worktrees_exclude_unknown", main))
		}
		if err := fs.EnsureInheritedDirectoryPath(filepath.Dir(exclude)); err != nil {
			return err
		}
		if err := fs.AppendUniqueLine(volumeRoot(exclude), exclude, worktreesExclude); err != nil {
			return err
		}
		ignored, err = gitIgnores(ctx, main, rel)
		if err != nil {
			return err
		}
		if !ignored {
			return errors.New(config.Text("remote.worktrees_not_ignored", filepath.Join(main, worktreesDir), exclude))
		}
	}
	return fs.EnsureInheritedDirectoryPath(filepath.Dir(path))
}

// gitIgnores reports whether the ignore rules of the repository at main ignore
// rel, a slash-separated path relative to main that need not exist.
func gitIgnores(ctx context.Context, main, rel string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, GitCommandTimeout)
	defer cancel()
	env := append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never")
	result, err := probe.CaptureWithEnvDirLimit(ctx, "git", gitArgs(runtime.GOOS, []string{"check-ignore", "-q", "--no-index", "--", rel}), env, main, 1<<20)
	if err != nil {
		return false, newGitTransportError(err)
	}
	switch result.Code {
	case 0:
		return true, nil
	case 1:
		return false, nil
	}
	return false, newGitError(result.Stderr)
}

// volumeRoot is the root of the volume of an absolute path: "/" on POSIX, the
// drive or UNC share root on Windows.
func volumeRoot(path string) string {
	return filepath.VolumeName(path) + string(filepath.Separator)
}
