package launch

import (
	"context"
	"errors"
	"os"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/review"
)

var ensureRemoteWorker = remote.EnsureWorkerChecked

func startRemoteWorker(home string) error {
	_, err := ensureRemoteWorker(home)
	return err
}

func openRemoteOperation(ctx context.Context, cfg *config.Config) (context.Context, *remote.Session, string, func(), error) {
	cwd, err := os.Getwd()
	if err != nil {
		return ctx, nil, "", func() {}, err
	}
	session, err := remote.Open(ctx, cfg, cwd)
	if err != nil {
		return ctx, nil, "", func() {}, err
	}
	operationCtx, finish := session.OperationContext(ctx)
	return operationCtx, session, cwd, finish, nil
}

func runRemoteCoordinator(parent context.Context, cfg *config.Config, args []string) int {
	if args[0] != "show" && command.IsStdinPath(args[1]) {
		if _, err := command.ReadInput(args[1], command.MaxJSONInputBytes); err != nil {
			return fail(err)
		}
	}
	ctx, cancel := context.WithTimeout(parent, coordinatorTimeout)
	defer cancel()
	ctx, session, cwd, finishOperation, err := openRemoteOperation(ctx, cfg)
	if err != nil {
		return fail(err)
	}
	defer finishOperation()
	if args[0] == "show" {
		view, err := session.Project.Group(ctx, args[1])
		if err != nil {
			return fail(err)
		}
		if view.Checkpoint == nil {
			return fail(errors.New(config.Text("remote.coordinator_checkpoint_missing")))
		}
		return command.Object(coordinatorShowResult{CoordinatorCheckpoint: *view.Checkpoint, BranchSnapshot: groupSnapshot(view)})
	}
	data, err := command.ReadInput(args[1], command.MaxJSONInputBytes)
	if err != nil {
		return fail(err)
	}
	var checkpoint board.CoordinatorCheckpoint
	switch args[0] {
	case "claim":
		var request board.CoordinatorClaim
		if err := board.DecodeReviewJSON(data, &request); err != nil {
			return fail(err)
		}
		grant, err := session.AcquireCoordinator(ctx, request, request.Basis)
		if err != nil {
			return fail(err)
		}
		if notice, err := ensureRemoteWorker(session.Home); err != nil {
			command.Notify("worker_start_failed", config.Text("remote.worker_start_failed", err.Error()))
		} else if notice != "" {
			command.Notify("worker_version_warning", notice)
		}
		checkpoint = grant.Checkpoint
	case "reconcile":
		var request board.CoordinatorReconcile
		if err := board.DecodeReviewJSON(data, &request); err != nil {
			return fail(err)
		}
		return finishReconcile(remoteReconcile(parent, ctx, session, cwd, args[1], request))
	case "recover":
		var request board.CoordinatorRecover
		if err := board.DecodeReviewJSON(data, &request); err != nil {
			return fail(err)
		}
		checkpoint, err = recoverRemoteCoordinatorMember(ctx, session, request)
		if err != nil {
			return fail(err)
		}
	case "remove-member":
		var request board.CoordinatorRemoveMember
		if err := board.DecodeReviewJSON(data, &request); err != nil {
			return fail(err)
		}
		proof, err := session.CoordinatorAuthority(request.GroupID, nil)
		if err != nil {
			return fail(err)
		}
		checkpoint, err = session.Project.CoordinatorAction(ctx, client.NewKey(), request.GroupID, "remove-member", request, proof)
		if err != nil {
			return fail(err)
		}
	case "release":
		var request api.GroupRelease
		if err := board.DecodeReviewJSON(data, &request); err != nil {
			return fail(err)
		}
		proof, err := session.CoordinatorAuthority(request.GroupID, nil)
		if err != nil {
			return fail(err)
		}
		value, err := session.Project.ReleaseGroup(ctx, client.NewKey(), request.GroupID, request, proof)
		if err != nil {
			return fail(err)
		}
		if code := command.Object(value); code != 0 {
			return code
		}
		command.Notify("coordinator_release_final", config.Text("remote.coordinator_release_final", value.Claim.ExecutionID, request.GroupID, value.Claim.Generation))
		return 0
	}
	return command.Object(checkpoint)
}

type coordinatorShowResult struct {
	board.CoordinatorCheckpoint
	BranchSnapshot *api.BranchSnapshot `json:"branch_snapshot,omitempty"`
}

func groupSnapshot(view api.GroupView) *api.BranchSnapshot {
	if view.Claim == nil {
		return nil
	}
	return view.Claim.BranchSnapshot
}

func verifyRemoteCoordinatorGitFacts(ctx context.Context, s *remote.Session, cwd string, facts board.CoordinatorGitFacts) error {
	if d := facts.Delivery; d != nil {
		task, err := s.Project.Show(ctx, d.TaskID)
		if err != nil {
			return err
		}
		if task.Claim == nil || !api.ClaimStands(task.Claim.Status) || task.Delivery == nil || task.Delivery.Purpose == "baseline" || task.Delivery.Commit != d.Commit || task.Delivery.Generation != task.Claim.Generation || task.Delivery.ExecutionID != task.Claim.ExecutionID || board.MetadataFrom(task.Text, board.FieldTaskBranch) != d.Branch {
			return launchError("board.coordinator_conflict", "delivery differs from the service execution")
		}
		_, err = s.FetchDelivery(ctx, cwd, d.TaskID, d.Commit)
		return err
	}
	var snapshot *api.BranchSnapshot
	if portableTargetNeedsSnapshot(facts.IntegrationTarget) {
		task, err := s.Project.Show(ctx, facts.Integration.TaskID)
		if err != nil {
			return err
		}
		if snapshot, err = branchSnapshotOf(ctx, s, task); err != nil {
			return err
		}
	}
	if err := verifyPortableWrapUpTarget(cwd, facts.IntegrationTarget, facts.Integration.TargetRef, snapshot); err != nil {
		return err
	}
	witness, err := s.VerifyWrapUpIntegrationWitness(ctx, cwd, facts.Integration)
	if err != nil {
		return err
	}
	for _, closure := range facts.Closures {
		if err := review.VerifyClosedReviewGit(ctx, cwd, closure); err != nil {
			return err
		}
	}
	return s.RecheckWrapUpTarget(ctx, cwd, witness)
}

func coordinatorGitCheck(facts board.CoordinatorGitFacts, err error) api.CoordinatorGitCheck {
	check := api.CoordinatorGitCheck{Facts: facts}
	if err != nil {
		check.Error = remote.ServerText(err)
	}
	return check
}
