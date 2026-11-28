package launch

import (
	"context"
	"errors"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/remote"
)

// CodeMainWorktreeMissing is the error code of a start refused because the
// repository it starts from has no main worktree (a bare repository): a new
// generation's task worktree lives below the project main worktree.
const CodeMainWorktreeMissing = "main_worktree_missing"

// checkMainWorktree refuses, before the claim, a new generation from a
// repository without a main worktree, so the card keeps its state with no
// generation, intent, task branch or worktree.
func checkMainWorktree(ctx context.Context, dir string) error {
	_, err := remote.MainWorktree(ctx, dir)
	return codeMainWorktree(err)
}

// codeMainWorktree gives a missing main worktree its error code and leaves any
// other error as it is.
func codeMainWorktree(err error) error {
	var missing *remote.MainWorktreeMissingError
	if errors.As(err, &missing) {
		return command.Coded(CodeMainWorktreeMissing, err)
	}
	return err
}
