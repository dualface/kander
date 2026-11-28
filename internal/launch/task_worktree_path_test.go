package launch

import (
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/remote"
)

// taskWorktreePath is where a start from the current directory creates the
// worktree of a generation: below the project main worktree, as Git prints it
// (Git resolves symbolic links such as macOS's /var).
func taskWorktreePath(t *testing.T, task, generation string) string {
	t.Helper()
	main, err := remote.MainWorktree(t.Context(), ".")
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(main, "worktrees", task, generation)
}
