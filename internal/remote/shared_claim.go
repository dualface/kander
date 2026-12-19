package remote

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/clientworktree"
)

type SharedStart struct {
	Owner           string
	Launcher        string
	Start           api.StartInput
	AuthorizationID string
	OrderID         string
	Rebuild         *api.WorktreeRebuild
}

func (s *SharedHost) ClaimSharedWorktree(ctx context.Context, checkout, task string, start SharedStart) (out SharedExecution, err error) {
	if os.Getenv(EnvExecutionID) != "" || !api.ValidIdentity(start.Owner) {
		return out, sharedConflict()
	}
	err = s.withSharedLock(ctx, task, func(view api.TaskHandoffView, dir string) error {
		if view.State != "todo" {
			return sharedConflict()
		}
		if prior, exists, err := s.loadShared(dir, task); err != nil || exists && prior.Phase != "refused" {
			return errors.Join(err, sharedConflict())
		}
		if err := s.transport().Verify(ctx, checkout); err != nil {
			return err
		}
		main, err := MainWorktree(ctx, checkout)
		if err != nil {
			return err
		}
		card, err := s.Project.Show(ctx, task)
		if err != nil {
			return err
		}
		if card.State != "todo" {
			return sharedConflict()
		}
		req := api.ClaimRequest{ClientID: s.Client.ClientID(), ExecutionID: NewExecutionID(), Owner: start.Owner, Launcher: start.Launcher, Start: &start.Start,
			ExpectedRevision: card.Revision, PolicyRevision: s.PolicyRevision(), BranchMode: s.BranchMode(), StartMode: api.StartModeManual, StartOrderID: start.OrderID, Rebuild: start.Rebuild}
		if start.AuthorizationID != "" {
			req.StartMode, req.AuthorizationID = api.StartModeAutoAdvance, start.AuthorizationID
			if view.IncomingTaskID != "" {
				if view.Intent == nil || view.Intent.AuthorizationID != start.AuthorizationID {
					return sharedConflict()
				}
				req.IntentDedupeKey = view.Intent.DedupeKey
			}
		}
		run := sharedRun{Head: view.HeadTaskID, Main: main, ClaimKey: client.NewKey(), Phase: "claiming", Request: req}
		run.TaskID, run.ExecutionID = task, req.ExecutionID
		run.MainIdentity, err = fs.DirectoryIdentity(volumeRoot(main), main)
		if err != nil {
			return err
		}
		if view.Role == board.HandoffRoleHead {
			if view.Freeze != nil || start.Rebuild != nil {
				return sharedConflict()
			}
			check, err := s.sharedBase(ctx, main, card, view.Members, start.OrderID != "" && start.AuthorizationID != "")
			if err != nil {
				return err
			}
			run.Request.PrerequisiteCheck = check
			run.Base, run.WorktreeID = check.BaseCommit, NewExecutionID()
		} else {
			if err := s.prepareSharedSuccessor(ctx, dir, view, &run); err != nil {
				return err
			}
		}
		run.Request.SharedWorktreeID = run.WorktreeID
		if err := s.storeShared(dir, run); err != nil {
			return err
		}
		out = run.SharedExecution
		return s.finishSharedClaim(ctx, dir, &run, &out)
	})
	return out, err
}

func (s *SharedHost) sharedBase(ctx context.Context, main string, head api.Task, members []string, scheduled bool) (*api.PrerequisiteAttestation, error) {
	cfg := &config.Config{}
	cfg.Git.BranchMode = s.BranchMode()
	target, err := ResolveTaskIntegrationTarget(head.Text, nil, cfg)
	if err != nil {
		return nil, err
	}
	base, err := s.ResolveStartBase(ctx, main, target)
	if err != nil {
		return nil, err
	}
	check := &api.PrerequisiteAttestation{TaskRevision: head.Revision, TargetBranch: target, BaseCommit: base}
	for _, task := range members {
		card, err := s.Project.Show(ctx, task)
		if err != nil {
			return nil, err
		}
		verified, err := s.verifyPrerequisites(ctx, main, cfg, card, nil, scheduled)
		if err != nil {
			return nil, err
		}
		if verified != nil {
			if verified.BaseCommit != base || verified.TargetBranch != target {
				return nil, sharedConflict()
			}
			check.VerifiedIDs = append(check.VerifiedIDs, verified.VerifiedIDs...)
		}
	}
	slices.Sort(check.VerifiedIDs)
	check.VerifiedIDs = slices.Compact(check.VerifiedIDs)
	return check, nil
}

func (s *SharedHost) prepareSharedSuccessor(ctx context.Context, dir string, view api.TaskHandoffView, run *sharedRun) error {
	f, rec := view.Freeze, view.IncomingRecord
	if rec == nil || f == nil || f.WorktreeGeneration == 0 || f.WorktreeID != rec.WorktreeID || f.WorktreeClientID != rec.HostClientID || rec.ToTaskID != run.TaskID || !rec.Stage.Valid() {
		return sharedConflict()
	}
	run.WorktreeID, run.Base = rec.WorktreeID, rec.HandoffCommit
	run.Branch = api.ExecutionBranch(s.Info.ID, run.Head, f.WorktreeGeneration)
	run.Path = projectWorktreePath(run.Main, run.Head, f.WorktreeGeneration)
	check := &api.HandoffClaimCheck{FromTaskID: rec.FromTaskID, FromGeneration: rec.FromGeneration, HandoffCommit: rec.HandoffCommit, WorktreeID: rec.WorktreeID}
	run.Request.HandoffCheck = check
	if rebuild := run.Request.Rebuild; rebuild != nil {
		if api.IsLocalRemote(s.Info.Remote) || rec.HostClientID == s.Client.ClientID() || run.Request.StartMode != api.StartModeManual || run.Request.StartOrderID != "" {
			return sharedConflict()
		}
		if err := s.verifyStageRef(ctx, run.Main, rec); err != nil {
			return err
		}
		ready, conflict, err := inspectExecutionWorktree(ctx, run.Main, ExecutionWorktree{Path: run.Path, Branch: run.Branch, Base: run.Base})
		if err != nil {
			return err
		}
		return sharedStep(clientworktree.PhaseEmpty, clientworktree.Rebuild{Authorized: strings.TrimSpace(rebuild.Decision) != "", Isolated: strings.TrimSpace(rebuild.Isolation) != "" && rebuild.PreviousClientID == rec.HostClientID, Published: true, Vacant: !ready && !conflict})
	}
	prev, err := s.sharedOrigin(ctx, dir, view, run.Main)
	if err != nil {
		return err
	}
	if rec.StopWrite == nil {
		return writerUnconfirmed()
	}
	if rec.StopWrite.ConfirmationID != prev.SubmitKey {
		return writerUnconfirmed()
	}
	run.PathIdentity = prev.PathIdentity
	check.ConfirmationID = rec.StopWrite.ConfirmationID
	return sharedStep(clientworktree.PhaseDrained, clientworktree.Transfer{Locked: true, Record: prev.Submit != nil, Successor: prev.Submit.ToTaskID == run.TaskID, Exact: prev.Branch == run.Branch && prev.Path == run.Path && prev.Tip == run.Base})
}

func (s *SharedHost) RecoverSharedWorktree(ctx context.Context, task, execution string) (out SharedExecution, err error) {
	if os.Getenv(EnvExecutionID) != "" || !api.ValidIdentity(execution) {
		return out, sharedConflict()
	}
	err = s.withSharedLock(ctx, task, func(view api.TaskHandoffView, dir string) error {
		run, ok, err := s.loadShared(dir, task)
		if err != nil || !ok || run.ExecutionID != execution || run.Submit != nil {
			return errors.Join(err, sharedConflict())
		}
		switch run.Phase {
		case "claiming":
			if view.State == "todo" && view.Role != board.HandoffRoleHead {
				before := run.Request
				if err := s.prepareSharedSuccessor(ctx, dir, view, &run); err != nil {
					return err
				}
				if before.HandoffCheck == nil || *before.HandoffCheck != *run.Request.HandoffCheck {
					run.ClaimKey = client.NewKey()
				}
				if err := s.storeShared(dir, run); err != nil {
					return err
				}
			}
			return s.finishSharedClaim(ctx, dir, &run, &out)
		case "attached", "drained":
			c, err := s.verifySharedOwner(ctx, run, view)
			if err != nil {
				return err
			}
			if err := s.verifySharedCheckout(ctx, run, view.Freeze, run.Tip, run.Phase == "drained"); err != nil {
				return err
			}
			if run.Phase == "drained" {
				if err := s.confirmSharedLaunch(ctx, c); err != nil {
					return err
				}
			}
			out = run.SharedExecution
			return nil
		default:
			return writerUnconfirmed()
		}
	})
	return out, err
}

func (s *SharedHost) finishSharedClaim(ctx context.Context, dir string, run *sharedRun, out *SharedExecution) error {
	if id, err := fs.DirectoryIdentity(volumeRoot(run.Main), run.Main); err != nil || id != run.MainIdentity {
		return errors.Join(err, sharedConflict())
	}
	if err := s.transport().Verify(ctx, run.Main); err != nil {
		return err
	}
	req := run.Request
	subject := s.subject(*run)
	subject.Generation = 0
	req.SharedHostProof = subject.Sign(s.key, "claim", run.ClaimKey, req)
	grant, err := s.Project.Claim(ctx, run.ClaimKey, run.TaskID, req)
	if err != nil {
		var refusal *api.Error
		if run.Generation == 0 && errors.As(err, &refusal) {
			switch refusal.Code {
			case api.CodeInvalidRequest, api.CodeRevisionConflict, api.CodePolicyRevisionStale, api.CodeAuthorizationRequired, api.CodeAuthorizationRevoked, api.CodeContractDrift, api.CodeHandoffConflict, api.CodeHandoffInvalid, api.CodeStopWriteRequired, api.CodeStopWriteExpired:
				current, checkErr := s.Project.Show(ctx, run.TaskID)
				if checkErr != nil || current.State != "todo" {
					return errors.Join(err, checkErr)
				}
				run.Phase = "refused"
				return errors.Join(err, s.storeShared(dir, *run))
			}
		}
		return err
	}
	if grant.Claim.ExecutionID != run.ExecutionID || grant.Claim.ClientID != s.Client.ClientID() || grant.Task.SharedWorktreeID != run.WorktreeID || grant.Claim.Generation == 0 || grant.Token == "" {
		return sharedConflict()
	}
	if run.Generation != 0 && run.Generation != grant.Claim.Generation {
		return sharedConflict()
	}
	run.Generation = grant.Claim.Generation
	c := Credential{ServerURL: s.ServerURL, ProjectID: s.Info.ID, ClientID: grant.Claim.ClientID, TaskID: run.TaskID, ExecutionID: run.ExecutionID,
		Generation: run.Generation, Token: grant.Token, TTL: grant.TTL, RenewInterval: grant.RenewInterval, RenewedAt: time.Now().UTC(),
		Window: run.Request.Start.Window, Session: run.Request.Start.Session, SharedWorktreeID: run.WorktreeID, ProjectDir: run.Main}
	if err := s.renewShared(ctx, c); err != nil {
		return err
	}
	view, err := s.Project.TaskHandoff(ctx, run.TaskID)
	if err != nil {
		return err
	}
	f := view.Freeze
	if view.State != "working" || f == nil || f.WorktreeClientID != c.ClientID || f.WorktreeID != run.WorktreeID || f.WorktreeGeneration == 0 {
		return sharedConflict()
	}
	if err := s.SaveCredential(c); err != nil {
		return err
	}
	starter := s.WorkerStarter
	if starter == nil {
		starter = EnsureWorker
	}
	if err := starter(s.Home); err != nil {
		return err
	}
	if _, err := s.PublishBaseline(ctx, run.Main, c.TaskID, run.Base, c); err != nil {
		return err
	}
	if view.Role == board.HandoffRoleHead {
		if f.WorktreeGeneration != run.Generation || run.Base != f.HeadBaseCommit {
			return sharedConflict()
		}
		wt, err := s.prepareWorktree(ctx, run.Main, run.Base, c)
		if err != nil {
			return err
		}
		run.Path, run.Branch = wt.Path, wt.Branch
	} else if run.Request.Rebuild != nil {
		if err := s.rebuildSharedPath(ctx, *run); err != nil {
			return err
		}
	} else if _, err := s.sharedOrigin(ctx, dir, view, run.Main); err != nil {
		return err
	}
	if run.PathIdentity == (fs.Identity{}) {
		run.PathIdentity, err = fs.DirectoryIdentity(volumeRoot(run.Path), run.Path)
		if err != nil {
			return err
		}
		if err := s.storeShared(dir, *run); err != nil {
			return err
		}
	}
	if err := s.verifySharedPath(ctx, *run, f, run.Base); err != nil {
		return err
	}
	c.Worktree, c.BaseCommit, c.Branch = run.Path, run.Base, run.Branch
	if err := WriteCredential(s.Home, c); err != nil {
		return err
	}
	update := api.ExecutionUpdate{Action: api.ExecutionWorkspace, ExpectedRevision: grant.Task.Revision, Branch: run.Branch}
	if _, err := s.Project.Execution(ctx, run.ClaimKey+"-workspace", run.TaskID, update, *c.Claim()); err != nil {
		return err
	}
	if _, err := s.verifySharedOwner(ctx, *run, view); err != nil {
		return err
	}
	run.Phase, run.Tip = "attached", run.Base
	if err := s.storeShared(dir, *run); err != nil {
		return err
	}
	*out = run.SharedExecution
	return nil
}

func (s *SharedHost) confirmSharedLaunch(ctx context.Context, c Credential) error {
	_, err := s.Project.Execution(ctx, "confirm-"+c.ExecutionID, c.TaskID, api.ExecutionUpdate{Action: api.ExecutionConfirm}, *c.Claim())
	return err
}
