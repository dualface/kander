package remote

import (
	"context"
	"crypto/ed25519"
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

func (s *SharedHost) RunSharedWriter(ctx context.Context, execution SharedExecution, previousAttempt string, inv process.ProcessInvocation) (attempt string, err error) {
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
		if err := s.verifySharedCheckout(ctx, run, view.Freeze, run.Tip, run.Phase == "drained"); err != nil {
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
		if previousAttempt != "" && run.Request.StartOrderID != "" {
			cmd.Stdout = os.Stderr
		}
		cmd.Env = process.Environ()
		for key, value := range inv.Env {
			if key == "KANDER_CLIENT_HOME" || strings.HasPrefix(key, "GIT_") && value == process.Getenv(key) {
				continue
			}
			if key == "" || strings.Contains(key, "=") || strings.HasPrefix(key, "GIT_") {
				return sharedConflict()
			}
			cmd.Env = append(cmd.Env, key+"="+value)
		}
		cmd.Env = process.DaemonEnvironmentOf(cmd.Env, EnvExecutionID+"="+c.ExecutionID, "KANDER_CLIENT_HOME="+s.Home, "PWD="+run.Path)
		if previousAttempt != "" && run.Request.StartOrderID != "" {
			if err := s.RecordSharedBlock(ctx, run.SharedExecution, ""); err != nil {
				return err
			}
		}
		before := run
		attempt = client.NewKey()
		run.Phase, run.Attempt = "writing", attempt
		sink := s.writerSink(dir, run)
		if err := s.storeShared(dir, run); err != nil {
			return err
		}
		launched, drained, runErr := process.SuperviseWriter(ctx, cmd, sink, func() error { return s.confirmSharedLaunch(ctx, c) })
		if !launched {
			attempt = previousAttempt
			return errors.Join(runErr, s.storeShared(dir, before))
		}
		if err := sharedStep(clientworktree.PhaseWriting, clientworktree.Drain{Locked: true, TreeExited: drained}); err != nil {
			return errors.Join(runErr, writerUnconfirmed())
		}
		if err := errors.Join(runErr, s.acceptWriterReceipt(dir, &run)); err != nil {
			return err
		}
		if inv.Env["KANDER_HANDOFF_TAIL"] == execution.TaskID && view.Role == board.HandoffRoleTail {
			return s.queueTail(run)
		}
		if path := inv.Env["KANDER_HANDOFF_STAGE"]; path != "" {
			return s.queueHandoff(run, view.OutgoingTaskID, path)
		}
		return nil
	})
	return attempt, err
}

func (s *SharedHost) writerSink(dir string, run sharedRun) process.WriterSink {
	return process.WriterSink{Home: s.Home, Path: filepath.Join(dir, run.TaskID+".drain.json"), Key: s.key, Receipt: process.WriterReceipt{Subject: s.subject(run), Worktree: run.WorktreeID, Attempt: run.Attempt}}
}

func (s *SharedHost) acceptWriterReceipt(dir string, run *sharedRun) error {
	sink := s.writerSink(dir, *run)
	receipt, found, err := readJSONIfExists[process.WriterReceipt](s.Home, sink.Path)
	sink.Receipt.Tip = receipt.Tip
	proof := receipt.Proof
	receipt.Proof = ""
	if err != nil || !found || receipt != sink.Receipt || !api.CommitSHA(receipt.Tip) || run.Attempt == "" || !receipt.Subject.Verify(s.key.Public().(ed25519.PublicKey), "drain", run.Attempt, receipt, proof) {
		return errors.Join(err, writerUnconfirmed())
	}
	run.DrainProof = proof
	if run.Phase == "drained" {
		if run.Tip != receipt.Tip {
			return writerUnconfirmed()
		}
		return nil
	}
	if err := sharedStep(clientworktree.PhaseWriting, clientworktree.Drain{Locked: true, TreeExited: true}); err != nil {
		return err
	}
	run.Phase, run.Tip = "drained", receipt.Tip
	return s.storeShared(dir, *run)
}

type SharedWorktreeStatus struct {
	SharedExecution
	Phase   string
	Attempt string
	Tip     string
	Pending *board.HandoffStage
}

func (s *SharedHost) InspectSharedWorktree(ctx context.Context, task string) (out SharedWorktreeStatus, err error) {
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

func (s *SharedHost) RecoverHandoff(ctx context.Context, task string) (api.HandoffCommitResult, error) {
	status, err := s.InspectSharedWorktree(ctx, task)
	if err != nil || status.Pending == nil {
		return api.HandoffCommitResult{}, errors.Join(err, sharedConflict())
	}
	return s.SubmitHandoff(ctx, status.SharedExecution, *status.Pending)
}

func gitCommandAncestor(ctx context.Context, dir, base, head string) error {
	if !api.CommitSHA(base) || !api.CommitSHA(head) {
		return sharedConflict()
	}
	_, err := gitCommand(ctx, dir, "--no-replace-objects", "merge-base", "--is-ancestor", base, head)
	return err
}

func (s *SharedHost) SubmitHandoff(ctx context.Context, execution SharedExecution, stage board.HandoffStage) (api.HandoffCommitResult, error) {
	return s.submitHandoff(ctx, execution, stage, nil)
}

func (s *SharedHost) submitHandoff(ctx context.Context, execution SharedExecution, stage board.HandoffStage, pending *scheduledHandoff) (out api.HandoffCommitResult, err error) {
	if !stage.Valid() || os.Getenv(EnvExecutionID) != "" {
		return out, sharedConflict()
	}
	err = s.withSharedLock(ctx, execution.TaskID, func(view api.TaskHandoffView, dir string) error {
		run, ok, err := s.loadShared(dir, execution.TaskID)
		if err != nil || !ok || run.SharedExecution != execution || view.OutgoingTaskID == "" || view.Freeze == nil {
			return errors.Join(err, sharedConflict())
		}
		if pending != nil && (pending.Attempt != run.Attempt || pending.Tip != run.Tip || pending.To != view.OutgoingTaskID || pending.Order != run.Request.StartOrderID || pending.Authorization != run.Request.AuthorizationID) {
			return sharedConflict()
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
			proof := HandoffStopWriteProof{ServerURL: s.ServerURL, ProjectID: s.Info.ID, HostClientID: c.ClientID, TaskID: run.TaskID, ToTaskID: view.OutgoingTaskID, WorktreeID: run.WorktreeID, FromGeneration: run.Generation, HandoffCommit: run.Tip, Token: run.DrainProof}
			if err := WriteHandoffStopWriteProof(s.Home, proof); err != nil {
				return err
			}
			if err := s.storeShared(dir, run); err != nil {
				return err
			}
		}
		if err := gitCommandAncestor(ctx, run.Path, run.Base, run.Tip); err != nil {
			return err
		}
		publish := s.PublishCommit
		if run.Tip == view.Freeze.HeadBaseCommit {
			publish = s.PublishBaseline
		}
		evidence, err := publish(ctx, run.Path, run.TaskID, run.Tip, c)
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
		proof, err := s.sharedProof(run)
		if err != nil || proof.HandoffCommit != run.Tip {
			return errors.Join(err, writerUnconfirmed())
		}
		req := *run.Submit
		req.StopWriteProof = s.subject(run).Sign(s.key, "commit", run.SubmitKey, req)
		result, err := s.Project.CommitHandoff(ctx, run.SubmitKey, run.TaskID, req, *c.Claim())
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

func (s *SharedHost) matchingStage(rec board.HandoffRecord, run sharedRun) bool {
	req := run.Submit
	return req != nil && rec.SameCore(board.HandoffRecord{ProjectID: s.Info.ID, FromTaskID: run.TaskID, FromExecutionID: run.ExecutionID, FromGeneration: run.Generation, ToTaskID: req.ToTaskID, HostClientID: run.Request.ClientID, WorktreeID: run.WorktreeID, HeadBaseCommit: req.HeadBaseCommit, HandoffCommit: run.Tip, Stage: req.Stage})
}

func (s *SharedHost) sharedProof(run sharedRun) (HandoffStopWriteProof, error) {
	proof, ok, err := ReadHandoffStopWriteProof(s.Home, s.ServerURL, s.Info.ID, run.TaskID)
	if err != nil || !ok || proof.ServerURL != s.ServerURL || proof.ProjectID != s.Info.ID || proof.TaskID != run.TaskID || proof.HostClientID != s.Client.ClientID() ||
		proof.FromGeneration != run.Generation || proof.Token == "" || proof.Token != run.DrainProof || (run.Submit != nil && proof.ToTaskID != run.Submit.ToTaskID) || proof.WorktreeID != run.WorktreeID {
		return proof, errors.Join(err, writerUnconfirmed())
	}
	return proof, nil
}

func (s *SharedHost) ConfirmSharedStop(ctx context.Context, checkout, successor string) (out api.HandoffStopWriteResult, err error) {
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
		req := api.HandoffStopWriteRequest{FromGeneration: prev.Generation, ToTaskID: successor, WorktreeID: prev.WorktreeID, HandoffCommit: prev.Tip, ConfirmationID: prev.SubmitKey}
		key := client.NewKey()
		token := s.subject(prev).Sign(s.key, "confirm", key, req)
		result, err := s.Project.ConfirmHandoffStopWriteWithToken(ctx, key, prev.TaskID, req, token)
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
