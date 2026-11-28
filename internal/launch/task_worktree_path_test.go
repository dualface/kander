package launch

import (
	"path/filepath"
	"strings"
	"testing"
)

// taskWorktreePath is where a start from the current directory creates the
// worktree of a generation: below the project main worktree, read here from
// Git's own listing rather than through the code under test (Git resolves
// symbolic links such as macOS's /var).
func taskWorktreePath(t *testing.T, task, generation string) string {
	t.Helper()
	listing := lifecycleGit(t, ".", "worktree", "list", "--porcelain")
	first, _, _ := strings.Cut(listing, "\n")
	main, ok := strings.CutPrefix(first, "worktree ")
	if !ok || main == "" {
		t.Fatalf("Git names no main worktree: %q", listing)
	}
	return filepath.Join(main, "worktrees", task, generation)
}
