package remote

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

type VerifyCandidate func(ctx context.Context, dir, reviewed, candidate string) (string, error)

type tailAuthority struct {
	host          *SharedHost
	run           sharedRun
	view          api.TaskHandoffView
	verify        VerifyCandidate
	resultsDigest string
}

func (s *SharedHost) checkTail(ctx context.Context, run sharedRun, view api.TaskHandoffView) error {
	if view.Freeze == nil || view.Review == nil || view.Role != board.HandoffRoleTail || view.IncomingRecord == nil || run.Base != view.IncomingRecord.HandoffCommit || view.Freeze.WorktreeClientID != s.Client.ClientID() || view.State != "working" && view.State != "review" {
		return sharedConflict()
	}
	if run.Phase != "drained" || run.Attempt == "" {
		return writerUnconfirmed()
	}
	c, ok, err := s.credentialFor(run.TaskID, run.ExecutionID)
	if err != nil || !ok || c.Lost || c.Generation != run.Generation || c.Worktree != run.Path || c.Branch != run.Branch || c.BaseCommit != run.Base || c.SharedWorktreeID != run.WorktreeID {
		return errors.Join(err, sharedConflict())
	}
	if err := s.renewShared(ctx, c); err != nil {
		return err
	}
	if err := s.verifySharedPath(ctx, run, view.Freeze, run.Tip); err != nil {
		return err
	}
	prev := view.Freeze.HeadBaseCommit
	for _, card := range view.Review.Cards {
		rec := card.Record
		if rec == nil {
			break
		}
		if err := s.verifyStageRef(ctx, run.Path, rec); err != nil {
			return err
		}
		if err := gitCommandAncestor(ctx, run.Path, prev, rec.HandoffCommit); err != nil {
			return err
		}
		prev = rec.HandoffCommit
	}
	if prev != run.Base {
		return sharedConflict()
	}
	if err := gitCommandAncestor(ctx, run.Path, prev, run.Tip); err != nil {
		return err
	}
	return s.verifySharedPath(ctx, run, view.Freeze, run.Tip)
}

func (t *tailAuthority) checkResults(ctx context.Context) error {
	run := t.run
	doc, err := t.host.Project.Document(ctx, run.TaskID, board.HandoffResultsPath(run.Tip))
	if err != nil {
		return err
	}
	h := t.view.Review
	results, err := h.CheckResults([]byte(doc.Text), run.Tip, true)
	if err != nil && board.HandoffReportLocale(h.ReportLanguage) == "" {
		progress, checkErr := t.reviewProgress(ctx)
		if checkErr != nil || progress.Status != "closed" || progress.PlanID == "" {
			return errors.Join(err, checkErr)
		}
		results, err = h.ForClosedReview().CheckResults([]byte(doc.Text), run.Tip, true)
	}
	if err != nil {
		return err
	}
	t.resultsDigest = results.Digest()
	return nil
}

func (s *SharedHost) WithTailDelivery(ctx context.Context, execution SharedExecution, verify VerifyCandidate, deliver func(*Session, string) error) error {
	if os.Getenv(EnvExecutionID) != "" || deliver == nil {
		return sharedConflict()
	}
	return s.withSharedLock(ctx, execution.TaskID, func(view api.TaskHandoffView, dir string) error {
		run, ok, err := s.loadShared(dir, execution.TaskID)
		if err != nil || !ok || run.SharedExecution != execution {
			return errors.Join(err, sharedConflict())
		}
		if err := s.checkTail(ctx, run, view); err != nil {
			return err
		}
		session := *s.Session
		session.tail = &tailAuthority{host: s, run: run, view: view, verify: verify}
		defer func() { session.tail = nil }()
		if err := session.tail.checkResults(ctx); err != nil {
			return err
		}
		return deliver(&session, run.Tip)
	})
}

func (t *tailAuthority) signPublication(ctx context.Context, dir string, d *api.DeliveryEvidence) error {
	if t == nil || t.run.TaskID != d.TaskID || t.run.Tip != d.Commit || dir != t.run.Path || t.run.Tip == t.view.Review.Base {
		return sharedConflict()
	}
	if err := t.host.verifySharedPath(ctx, t.run, t.view.Freeze, t.run.Tip); err != nil {
		return err
	}
	payload := *d
	payload.ObservedAt = time.Time{}
	d.HandoffProof = t.host.subject(t.run).Sign(t.host.key, "delivery", t.run.WorktreeID, payload)
	return nil
}

func (t *tailAuthority) reverify(ctx context.Context, candidate string) (string, error) {
	if t.verify == nil || !api.CommitSHA(candidate) {
		return "", sharedConflict()
	}
	result, err := t.verify(ctx, t.run.Path, t.run.Tip, candidate)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(result) == "" || len(result) > 16384 {
		return "", sharedConflict()
	}
	return result, t.host.verifySharedPath(ctx, t.run, t.view.Freeze, t.run.Tip)
}

func (t *tailAuthority) signIntegration(ctx context.Context, dir string, r *api.IntegrationRequest) error {
	if t == nil || dir != t.run.Path || r.Commit != t.run.Tip || r.TargetRef != "refs/heads/"+t.view.Review.Target || r.ActorExecutionID != t.run.ExecutionID || r.EffectiveContainment() == api.IntegrationReplayed || r.Purpose != "deliver" {
		return sharedConflict()
	}
	candidate := r.FinalCommit()
	if r.AlreadyContained {
		candidate = r.ExpectedTarget
	}
	if err := gitCommandAncestor(ctx, dir, t.run.Tip, candidate); err != nil {
		return err
	}
	if r.ExpectedTarget != t.view.Review.Base && r.ExpectedTarget != r.Commit || candidate != r.Commit {
		text, err := t.reverify(ctx, candidate)
		if err != nil {
			return err
		}
		r.HandoffVerification = text
	}
	if err := t.host.verifySharedPath(ctx, t.run, t.view.Freeze, t.run.Tip); err != nil {
		return err
	}
	r.HandoffProof = t.host.subject(t.run).Sign(t.host.key, "integrate", t.run.WorktreeID, *r)
	return nil
}

func (t *tailAuthority) reviewProgress(ctx context.Context) (board.ReviewProgress, error) {
	var progress board.ReviewProgress
	raw, err := t.host.Project.ReviewProgress(ctx, t.run.TaskID)
	if err != nil {
		return progress, err
	}
	err = json.Unmarshal(raw, &progress)
	return progress, err
}

func (t *tailAuthority) confirmation(ctx context.Context, task api.Task) (board.HandoffConfirmation, error) {
	s, run, h := t.host, t.run, t.view.Review
	result := board.HandoffConfirmation{Head: run.Tip, Branch: run.Branch, Revision: task.Revision, Context: board.ReviewDigest(h.Context()), ResultsDigest: t.resultsDigest}
	progress, err := t.reviewProgress(ctx)
	if err != nil {
		return result, err
	}
	if progress.Status != "closed" || progress.PlanID == "" || task.Claim == nil || task.Claim.ExecutionID != run.ExecutionID || task.Claim.Generation != run.Generation || task.SharedWorktreeID != run.WorktreeID {
		return result, sharedConflict()
	}
	result.PlanID = progress.PlanID
	if run.Tip == h.Base {
		if !h.Unchanged(run.Tip) || task.State != "working" || task.Delivery == nil || task.Delivery.Purpose != "baseline" || task.Delivery.Commit != h.Base || task.Delivery.Generation != run.Generation || task.Delivery.ExecutionID != run.ExecutionID {
			return result, sharedConflict()
		}
		if _, err := s.FetchDelivery(ctx, run.Path, run.TaskID, h.Base); err != nil {
			return result, err
		}
		return result, nil
	}
	receipt, err := s.Project.TaskIntegration(ctx, run.TaskID)
	if err != nil {
		return result, err
	}
	req := receipt.Request
	if task.State != "review" || req.Commit != run.Tip || req.TargetRef != "refs/heads/"+h.Target || req.ActorExecutionID != run.ExecutionID || req.EffectiveContainment() == api.IntegrationReplayed || receipt.AuthorityGeneration != run.Generation || len(req.Members) != 1 || req.Members[0].TaskID != run.TaskID || req.Members[0].DeliveryCommit != run.Tip {
		return result, sharedConflict()
	}
	witness, err := s.verifyIntegration(ctx, run.Path, receipt)
	if err != nil {
		return result, err
	}
	if err := gitCommandAncestor(ctx, run.Path, run.Tip, witness.head); err != nil {
		return result, err
	}
	result.Integration, result.ObservedTarget = req.ExecutionID, witness.head
	if witness.head != req.FinalCommit() {
		result.Verification, err = t.reverify(ctx, witness.head)
		if err != nil {
			return result, err
		}
	}
	target, err := s.integrationTarget(ctx, run.Path, req.TargetRef)
	if err != nil || target != witness.head {
		return result, errors.Join(err, sharedConflict())
	}
	local, err := gitCommand(ctx, run.Path, "rev-parse", "--verify", req.TargetRef+"^{commit}")
	if err != nil || local != target {
		return result, errors.Join(err, sharedConflict())
	}
	return result, nil
}

func (s *SharedHost) CompleteTail(ctx context.Context, execution SharedExecution, verify VerifyCandidate) (out board.HandoffCompletion, err error) {
	if os.Getenv(EnvExecutionID) != "" {
		return out, sharedConflict()
	}
	replay := func(view api.TaskHandoffView) error {
		c := view.Completion
		if c == nil || c.Review.Tail != execution.TaskID || c.ExecutionID != execution.ExecutionID || c.Generation != execution.Generation || c.Review.Worktree != execution.WorktreeID || c.Confirmation.Branch != execution.Branch {
			return sharedConflict()
		}
		out = *c
		return nil
	}
	initial, err := s.Project.TaskHandoff(ctx, execution.TaskID)
	if err != nil {
		return out, err
	}
	if initial.Completion != nil {
		err = replay(initial)
		return out, err
	}
	err = s.WithTailDelivery(ctx, execution, verify, func(session *Session, _ string) error {
		task, err := s.Project.Show(ctx, execution.TaskID)
		if err != nil {
			return err
		}
		t := session.tail
		confirmation, err := t.confirmation(ctx, task)
		if err != nil {
			return err
		}
		c, ok, err := s.MutationCredential(execution.TaskID)
		if err != nil || !ok || c.ExecutionID != execution.ExecutionID {
			return errors.Join(err, sharedConflict())
		}
		if err := s.verifySharedPath(ctx, t.run, t.view.Freeze, t.run.Tip); err != nil {
			return err
		}
		confirmation.Proof = s.subject(t.run).Sign(s.key, "complete", t.run.WorktreeID, confirmation)
		move := api.Move{State: "done", Result: "completed", ExpectedRevision: &task.Revision, Handoff: &confirmation}
		if _, err := s.Project.Move(ctx, client.NewKey(), task.TaskID, move, c.Claim()); err != nil {
			return err
		}
		view, err := s.Project.TaskHandoff(ctx, task.TaskID)
		if err != nil {
			return err
		}
		return replay(view)
	})
	return out, err
}
