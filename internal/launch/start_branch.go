package launch

import (
	"context"
	"errors"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

const CodeMainWorktreeMissing = "main_worktree_missing"

func checkMainWorktree(ctx context.Context, dir string) error {
	_, err := remote.MainWorktree(ctx, dir)
	return codeMainWorktree(err)
}

func codeMainWorktree(err error) error {
	var missing *remote.MainWorktreeMissingError
	if errors.As(err, &missing) {
		return command.Coded(CodeMainWorktreeMissing, err)
	}
	return err
}

func startBranch(cfg *config.Config, text string, snapshot *api.BranchSnapshot) (string, error) {
	target, err := board.IntegrationTargetOf(text)
	if err != nil {
		return "", err
	}
	mainline := mainlineFor(cfg, snapshot)
	if target == "main" && mainline == "develop" {
		return "", launchError("launch.start_base_main_in_develop_mode")
	}
	if board.TaskGroupFrom(text) != "" || strings.HasPrefix(target, "group/") {
		return "", launchError("retirement.closed")
	}
	if target == "" {
		return mainline, nil
	}
	return target, nil
}

func mainlineFor(cfg *config.Config, snapshot *api.BranchSnapshot) string {
	if snapshot != nil {
		return config.MainlineBranchFor(snapshot.BranchMode)
	}
	return config.MainlineBranch(cfg)
}

func branchSnapshotOf(ctx context.Context, session *remote.Session, task api.Task) (*api.BranchSnapshot, error) {
	if task.Claim != nil && task.Claim.BranchSnapshot != nil {
		return task.Claim.BranchSnapshot, nil
	}
	return nil, nil
}
