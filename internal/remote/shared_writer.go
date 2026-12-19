package remote

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/statemachine/clientworktree"
)

func (s *Session) RunSharedWriter(ctx context.Context, execution SharedExecution, previousAttempt string, inv process.ProcessInvocation) (attempt string, err error) {
	if os.Getenv(EnvExecutionID) != "" || len(inv.Argv) == 0 || !filepath.IsAbs(inv.Argv[0]) || len(inv.ShellEnv) > 0 {
		return "", sharedConflict()
	}
	err = s.withSharedLock(ctx, execution.TaskID, func(view api.TaskHandoffView, dir string) error {
		run, ok, err := s.loadShared(dir, execution.TaskID)
		if err != nil || !ok || run.SharedExecution != execution || run.Submit != nil || run.Attempt != previousAttempt {
			return errors.Join(err, sharedConflict())
		}
		if !(run.Phase == "attached" && previousAttempt == "" || run.Phase == "drained" && previousAttempt != "") {
			return writerUnconfirmed()
		}
		if err := s.verifySharedPath(ctx, run, view.Freeze, run.Tip); err != nil {
			return err
		}
		c, err := s.verifySharedOwner(ctx, run, view)
		if err != nil {
			return err
		}
		phase := clientworktree.PhaseAttached
		if run.Phase == "drained" {
			phase = clientworktree.PhaseDrained
		}
		if err := sharedStep(phase, clientworktree.BeginWriter{Locked: true, Owner: true, Exact: true}); err != nil {
			return err
		}
		cmd := exec.CommandContext(ctx, inv.Argv[0], inv.Argv[1:]...)
		cmd.Dir = run.Path
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		cmd.Env = process.Environ()
		for key, value := range inv.Env {
			if key == "" || strings.Contains(key, "=") || strings.HasPrefix(key, "GIT_") || key == "KANDER_CLIENT_HOME" {
				return sharedConflict()
			}
			cmd.Env = append(cmd.Env, key+"="+value)
		}
		cmd.Env = process.DaemonEnvironmentOf(cmd.Env, EnvExecutionID+"="+c.ExecutionID, "KANDER_CLIENT_HOME="+s.Home, "PWD="+run.Path)
		before := run
		attempt = client.NewKey()
		run.Phase, run.Attempt = "writing", attempt
		if err := s.storeShared(dir, run); err != nil {
			return err
		}
		launched, drained, runErr := process.SuperviseWriter(ctx, cmd, func() error { return s.confirmSharedLaunch(ctx, c) })
		if !launched {
			attempt = previousAttempt
			return errors.Join(runErr, s.storeShared(dir, before))
		}
		if err := sharedStep(clientworktree.PhaseWriting, clientworktree.Drain{Locked: true, TreeExited: drained}); err != nil {
			return errors.Join(runErr, writerUnconfirmed())
		}
		tip, err := LocalCommit(context.WithoutCancel(ctx), run.Path)
		if err != nil {
			return errors.Join(runErr, err)
		}
		run.Phase, run.Tip = "drained", tip
		return errors.Join(runErr, s.storeShared(dir, run))
	})
	return attempt, err
}

type SharedWorktreeStatus struct {
	SharedExecution
	Phase   string
	Attempt string
	Tip     string
	Pending *board.HandoffStage
}

func (s *Session) InspectSharedWorktree(ctx context.Context, task string) (out SharedWorktreeStatus, err error) {
	if os.Getenv(EnvExecutionID) != "" {
		return out, sharedConflict()
	}
	err = s.withSharedLock(ctx, task, func(view api.TaskHandoffView, dir string) error {
		run, ok, err := s.loadShared(dir, task)
		if err != nil || !ok {
			return errors.Join(err, sharedConflict())
		}
		out = SharedWorktreeStatus{SharedExecution: run.SharedExecution, Phase: run.Phase, Attempt: run.Attempt, Tip: run.Tip}
		if run.Submit != nil {
			out.Pending = &run.Submit.Stage
		}
		return nil
	})
	return out, err
}

func (s *Session) RecoverHandoff(ctx context.Context, task string) (api.HandoffCommitResult, error) {
	status, err := s.InspectSharedWorktree(ctx, task)
	if err != nil || status.Pending == nil {
		return api.HandoffCommitResult{}, errors.Join(err, sharedConflict())
	}
	return s.SubmitHandoff(ctx, status.SharedExecution, *status.Pending)
}

func (s *Session) SubmitHandoff(ctx context.Context, execution SharedExecution, stage board.HandoffStage) (out api.HandoffCommitResult, err error) {
	if !stage.Valid() || os.Getenv(EnvExecutionID) != "" && os.Getenv(EnvExecutionID) != execution.ExecutionID {
		return out, sharedConflict()
	}
	err = s.withSharedLock(ctx, execution.TaskID, func(view api.TaskHandoffView, dir string) error {
		run, ok, err := s.loadShared(dir, execution.TaskID)
		if err != nil || !ok || run.SharedExecution != execution || view.OutgoingTaskID == "" || view.Freeze == nil {
			return errors.Join(err, sharedConflict())
		}
		if run.Phase != "drained" || run.Attempt == "" {
			return writerUnconfirmed()
		}
		if run.Submit != nil && run.Submit.Stage != stage {
			return sharedConflict()
		}
		if view.Record != nil {
			if run.Submit == nil || !s.matchingStage(*view.Record, run) {
				return sharedConflict()
			}
			card, err := s.Project.Show(ctx, run.TaskID)
			if err != nil {
				return err
			}
			next, err := s.Project.TaskHandoff(ctx, view.OutgoingTaskID)
			if err != nil {
				return err
			}
			out = api.HandoffCommitResult{Task: card, Record: *view.Record, Intent: next.Intent, Replayed: true}
			return nil
		}
		c, err := s.verifySharedOwner(ctx, run, view)
		if err != nil {
			return err
		}
		if err := s.verifySharedPath(ctx, run, view.Freeze, run.Tip); err != nil {
			return err
		}
		if err := s.confirmSharedLaunch(ctx, c); err != nil {
			return err
		}
		if run.Submit == nil {
			run.Submit = &api.HandoffCommitRequest{Stage: stage, ToTaskID: view.OutgoingTaskID, HeadBaseCommit: view.Freeze.HeadBaseCommit, HandoffCommit: run.Tip, WorktreeID: run.WorktreeID, HostClientID: c.ClientID}
			run.SubmitKey = client.NewKey()
			proof, err := s.sharedProof(run)
			if err != nil {
				return err
			}
			proof.HandoffCommit = run.Tip
			if err := WriteHandoffStopWriteProof(s.Home, proof); err != nil {
				return err
			}
			if err := s.storeShared(dir, run); err != nil {
				return err
			}
		}
		evidence, err := s.PublishCommit(ctx, run.Path, run.TaskID, run.Tip, c)
		if err != nil {
			return err
		}
		if run.Submit.ExpectedRevision != evidence.CardRevision {
			run.Submit.ExpectedRevision = evidence.CardRevision
			run.SubmitKey = client.NewKey()
			if err := s.storeShared(dir, run); err != nil {
				return err
			}
		}
		if err := s.verifySharedPath(ctx, run, view.Freeze, run.Tip); err != nil {
			return err
		}
		result, err := s.Project.CommitHandoff(ctx, run.SubmitKey, run.TaskID, *run.Submit, *c.Claim())
		if err != nil {
			return err
		}
		if !s.matchingStage(result.Record, run) {
			return sharedConflict()
		}
		result.StopWriteToken = ""
		out = result
		return nil
	})
	return out, err
}

func (s *Session) matchingStage(rec board.HandoffRecord, run sharedRun) bool {
	req := run.Submit
	return req != nil && rec.SameCore(board.HandoffRecord{ProjectID: s.Info.ID, FromTaskID: run.TaskID, FromExecutionID: run.ExecutionID, FromGeneration: run.Generation, ToTaskID: req.ToTaskID, HostClientID: run.Request.ClientID, WorktreeID: run.WorktreeID, HeadBaseCommit: req.HeadBaseCommit, HandoffCommit: run.Tip, Stage: req.Stage})
}

func (s *Session) sharedProof(run sharedRun) (HandoffStopWriteProof, error) {
	proof, ok, err := ReadHandoffStopWriteProof(s.Home, s.ServerURL, s.Info.ID, run.TaskID)
	if err != nil || !ok || proof.ServerURL != s.ServerURL || proof.ProjectID != s.Info.ID || proof.TaskID != run.TaskID || proof.HostClientID != s.Client.ClientID() ||
		proof.FromGeneration != run.Generation || proof.Token == "" || proof.ToTaskID != run.Submit.ToTaskID || proof.WorktreeID != run.WorktreeID {
		return proof, errors.Join(err, writerUnconfirmed())
	}
	return proof, nil
}

func (s *Session) ConfirmSharedStop(ctx context.Context, checkout, successor string) (out api.HandoffStopWriteResult, err error) {
	if os.Getenv(EnvExecutionID) != "" {
		return out, writerUnconfirmed()
	}
	err = s.withSharedLock(ctx, successor, func(view api.TaskHandoffView, dir string) error {
		if view.State != "todo" || view.IncomingRecord == nil {
			return sharedConflict()
		}
		main, err := MainWorktree(ctx, checkout)
		if err != nil {
			return err
		}
		prev, err := s.sharedOrigin(ctx, dir, view, main)
		if err != nil {
			return err
		}
		rec := view.IncomingRecord
		proof, err := s.sharedProof(prev)
		if err != nil || proof.HandoffCommit != prev.Tip {
			return errors.Join(err, writerUnconfirmed())
		}
		req := api.HandoffStopWriteRequest{FromGeneration: prev.Generation, ToTaskID: successor, WorktreeID: prev.WorktreeID, HandoffCommit: prev.Tip, ConfirmationID: prev.SubmitKey}
		result, err := s.Project.ConfirmHandoffStopWriteWithToken(ctx, client.NewKey(), prev.TaskID, req, proof.Token)
		if err != nil {
			return err
		}
		if !result.Record.SameCore(*rec) || result.Confirmation.ConfirmationID != req.ConfirmationID {
			return sharedConflict()
		}
		out = result
		return nil
	})
	return out, err
}
