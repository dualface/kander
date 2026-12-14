package remote

import (
	"context"
	"os"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

// reclaimTaskWorktrees is the reclaim of a card's task worktrees; tests replace it.
var reclaimTaskWorktrees = (*Session).ReclaimTaskWorktrees

// cleanTaskEvidence is the completion cleanup of a card's Git evidence; tests replace it.
var cleanTaskEvidence = (*Session).CleanTaskEvidence

// reclaimsAfterMove reports the completion that reclaims worktrees at once. A
// dispatch-bound completion leaves them to dismiss and the worker, and a
// replayed one already ran.
func reclaimsAfterMove(state, dispatchID string, replayed bool) bool {
	return state == "done" && dispatchID == "" && !replayed
}

// reclaimAfterDone removes the task worktrees of a card `kander move` just
// completed, when the command runs in a checkout of their repository. The kept
// worktrees that only wait for the executor are one notice, every other one its
// own; nothing changes the outcome of the move.
func reclaimAfterDone(ctx context.Context, s *Session, cfg *config.Config, task api.Task) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), TaskWorktreeTimeout)
	defer cancel()
	cwd, err := os.Getwd()
	if err != nil {
		return
	}
	checkout, ok := s.TaskCheckout(ctx, task.TaskID, cwd)
	if !ok {
		return
	}
	failed := func(text string) {
		remark("worktree_reclaim_failed", config.Text("remote.worktree_reclaim_failed", task.TaskID, command.Escape(text)))
	}
	if err := s.ForgetReleasedCredential(task); err != nil {
		failed(err.Error())
	}
	report := reclaimTaskWorktrees(s, ctx, task.TaskID, TaskWorktreeOptions{Checkout: checkout, Mainline: config.MainlineBranch(cfg)})
	var waiting []string
	for _, kept := range report.Kept {
		if kept.Wait != "" {
			waiting = append(waiting, kept.ID)
			continue
		}
		remark("worktree_kept", config.Text("remote.worktree_kept", kept.ID, command.Escape(kept.Reason)))
	}
	if len(waiting) > 0 {
		remark("worktree_reclaim_pending", config.Text("remote.worktree_reclaim_pending", strings.Join(waiting, ", ")))
	}
	for _, failure := range report.Errors {
		failed(failure)
	}
}
