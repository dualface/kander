package takeover

import (
	"context"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

// reclaimTaskWorktrees is the reclaim of a card's task worktrees; tests replace it.
var reclaimTaskWorktrees = (*remote.Session).ReclaimTaskWorktrees

// reclaimDismissed removes the task worktrees of a dismissed card. It runs on a
// budget of its own, because the wait for the executor may have spent ctx, and
// only adds notices: the outcome of the dismiss stands.
func reclaimDismissed(ctx context.Context, cfg *config.Config, service *remote.Session, card api.Task, cwd string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), remote.TaskWorktreeTimeout)
	defer cancel()
	if err := service.ForgetReleasedCredential(card); err != nil {
		command.Notify("worktree_reclaim_failed", t("remote.worktree_reclaim_failed", card.TaskID, err.Error()))
	}
	checkout, _ := service.TaskCheckout(ctx, card.TaskID, cwd)
	report := reclaimTaskWorktrees(service, ctx, card.TaskID, remote.TaskWorktreeOptions{
		Checkout: checkout, Probe: remote.RegisteredExecutorProbe(), Mainline: config.MainlineBranch(cfg),
	})
	for _, kept := range report.Kept {
		command.Notify("worktree_kept", t("remote.worktree_kept", kept.ID, command.Escape(kept.Reason)))
	}
	for _, failure := range report.Errors {
		command.Notify("worktree_reclaim_failed", t("remote.worktree_reclaim_failed", card.TaskID, command.Escape(failure)))
	}
}
