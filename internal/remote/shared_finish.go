package remote

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/clientlocalguards"
)

func (s *SharedHost) FinishHandoff(ctx context.Context, tail string) (out api.HandoffFinish, err error) {
	if os.Getenv(EnvExecutionID) != "" || os.Getenv(EnvCoordinatorExecutionID) != "" || s.Client.Protocol() < api.FinishProtocolVersion {
		return out, sharedConflict()
	}
	err = s.withSharedLock(ctx, tail, func(view api.TaskHandoffView, dir string) error {
		c, f := view.Completion, view.Freeze
		if view.Role != board.HandoffRoleTail || c == nil || f == nil || view.Repository == nil || f.Binding != *view.Repository || f.WorktreeClientID != s.Client.ClientID() || c.Review.Tail != tail || c.Review.Head != view.HeadTaskID || c.Review.Worktree != f.WorktreeID || c.Review.Base != f.HeadBaseCommit || len(view.Members) < 2 || len(c.Review.Cards) != len(view.Members) || view.Outcome != "delivered" && view.Outcome != "no_delivery" {
			return sharedConflict()
		}
		if view.Finish != nil {
			out = *view.Finish
		}
		if out.State == "complete" {
			return nil
		}
		run, ok, err := s.loadShared(dir, tail)
		if err != nil || !ok || run.Phase != "drained" || run.Tip != c.Confirmation.Head || run.WorktreeID != f.WorktreeID || run.Generation != c.Generation || run.ExecutionID != c.ExecutionID || run.Branch != c.Confirmation.Branch || run.Head != f.HeadTaskID || run.Branch != api.ExecutionBranch(s.Info.ID, run.Head, f.WorktreeGeneration) || run.Path != projectWorktreePath(run.Main, run.Head, f.WorktreeGeneration) {
			return errors.Join(err, sharedConflict())
		}
		confirmation := c.Confirmation
		proof := confirmation.Proof
		confirmation.Proof = ""
		if !s.subject(run).Verify(s.key.Public().(ed25519.PublicKey), "complete", f.WorktreeID, confirmation, proof) || confirmation.Context != board.ReviewDigest(c.Review.Context()) || c.Results.Digest() != confirmation.ResultsDigest || c.Results.Commit != run.Tip || c.ReviewDigest == "" || c.Confirmation.Integration == "" && !c.Review.Unchanged(run.Tip) {
			return sharedConflict()
		}
		tailCard, err := s.Project.Show(ctx, tail)
		if err != nil || !releasedShared(tailCard, run) || !board.TaskSatisfiesPrerequisite(tailCard.State, tailCard.Text) {
			return errors.Join(err, sharedConflict())
		}
		req := api.HandoffFinishRequest{ExecutionID: run.ExecutionID, Generation: run.Generation, Completion: proof, Worktree: "retained", Branch: "retained", Evidence: "retained"}
		save := func(state, reason string) error {
			req.State, req.Reason, req.ExpectedRevision = state, reason, out.Revision
			key := client.NewKey()
			payload := req
			payload.Proof = s.subject(run).Sign(s.key, "finish", key, req)
			updated, err := s.Project.FinishHandoff(ctx, key, tail, payload)
			if err != nil {
				return err
			}
			if updated.Revision != out.Revision+1 || updated.State != state || !slices.Equal(updated.Dismissals, req.Dismissals) {
				return sharedConflict()
			}
			out = updated
			return nil
		}
		sessions := map[string]bool{run.Request.Start.Session: true}
		executions := map[string]bool{run.ExecutionID: true}
		safe := true
		var head sharedRun
		for i, card := range c.Review.Cards[:len(c.Review.Cards)-1] {
			rec := card.Record
			if rec == nil || card.TaskID != view.Members[i] || rec.FromTaskID != card.TaskID || rec.ToTaskID != view.Members[i+1] || executions[rec.FromExecutionID] {
				return sharedConflict()
			}
			executions[rec.FromExecutionID] = true
			d := api.HandoffDismissal{TaskID: card.TaskID, ExecutionID: rec.FromExecutionID, Generation: rec.FromGeneration, Result: "unconfirmed"}
			prev, ok, readErr := s.loadShared(dir, d.TaskID)
			if readErr == nil && ok && prev.Phase == "drained" && prev.WorktreeID == run.WorktreeID && prev.Path == run.Path && prev.Main == run.Main && prev.PathIdentity == run.PathIdentity && prev.MainIdentity == run.MainIdentity && prev.Branch == run.Branch && prev.Head == run.Head && s.matchingStage(*rec, prev) {
				if i == 0 {
					head = prev
				}
				d.Result = s.dismissDrained(ctx, prev, sessions)
			}
			safe = safe && d.Safe()
			req.Dismissals = append(req.Dismissals, d)
		}
		if out.State == "cleaning" {
			if !safe || len(out.Dismissals) != len(req.Dismissals) {
				return sharedConflict()
			}
			req.Dismissals = out.Dismissals
			req.Worktree, req.Branch = out.Worktree, out.Branch
		} else {
			if !safe {
				if out.State == "retained" && slices.Equal(out.Dismissals, req.Dismissals) {
					return writerUnconfirmed()
				}
				return errors.Join(writerUnconfirmed(), save("retained", "dismissal_unconfirmed"))
			}
			if err := save("cleaning", ""); err != nil {
				return err
			}
		}
		if err := s.removeShared(ctx, head, run, f, &req); err != nil {
			if out.Reason == "cleanup_unconfirmed" && out.Worktree == req.Worktree && out.Branch == req.Branch {
				return err
			}
			return errors.Join(err, save("cleaning", "cleanup_unconfirmed"))
		}
		if out.Worktree != req.Worktree || out.Branch != req.Branch {
			if err := save("cleaning", ""); err != nil {
				return err
			}
		}
		if err := s.removeChainEvidence(ctx, head.Main, c, &req); err != nil {
			if out.Reason == "cleanup_unconfirmed" {
				return err
			}
			return errors.Join(err, save("cleaning", "cleanup_unconfirmed"))
		}
		return save("complete", "")
	})
	return out, err
}

func releasedShared(card api.Task, run sharedRun) bool {
	c := card.Claim
	return card.TaskID == run.TaskID && card.SharedWorktreeID == run.WorktreeID && c != nil && c.Status == api.ClaimReleased && c.ClientID == run.Request.ClientID && c.ExecutionID == run.ExecutionID && c.Generation == run.Generation && c.Owner == run.Request.Owner && board.MetadataFrom(card.Text, board.FieldTaskBranch) == run.Branch && board.MetadataFrom(card.Text, board.FieldSession) == run.Request.Start.Session && board.MetadataFrom(card.Text, board.FieldWindow) == run.Request.Start.Window
}

func (s *SharedHost) dismissDrained(ctx context.Context, run sharedRun, sessions map[string]bool) string {
	if _, err := s.sharedProof(run); err != nil {
		return "unconfirmed"
	}
	card, err := s.Project.Show(ctx, run.TaskID)
	if err != nil {
		return "failed"
	}
	if !releasedShared(card, run) || card.State != "handed_off" {
		return "unconfirmed"
	}
	local, err := s.Retained(card)
	if err != nil || local.Worktree != run.Path || local.Branch != run.Branch || local.Session != run.Request.Start.Session || local.Window != run.Request.Start.Window {
		return "unconfirmed"
	}
	if local.Session == "" && local.Window == "" && run.Request.StartMode == api.StartModeManual {
		return "no_session"
	}
	if run.Request.Launcher != "foreground" || local.Window != "foreground:managed" && local.Window != "foreground:task" || local.Session == "" || local.Session != run.Request.Owner && sessions[local.Session] {
		return "unconfirmed"
	}
	sessions[local.Session] = true
	record, err := s.Project.ExecutionRecord(ctx, run.TaskID)
	if err != nil || record.Owner != run.Request.Owner || record.Session != local.Session || record.Window != local.Window || record.SelfClaimed() {
		return "unconfirmed"
	}
	if local.Session == run.Request.Owner {
		return "no_session"
	}
	journal, _, err := s.BeginAction("dismiss", local)
	if err != nil {
		return "failed"
	}
	defer journal.Close()
	if journal.Value.Phase == "complete" {
		return "dismissed"
	}
	params := clientlocalguards.Params{}
	_, ok := clientlocalguards.Step(clientlocalguards.Initial(params), clientlocalguards.DismissWrite{Prepared: journal.Value.Phase == "prepared", Exiting: journal.Value.Phase == "exiting", Gone: true}, params)
	if !ok {
		return "unconfirmed"
	}
	journal.Value.Phase = "complete"
	if err := journal.SaveDurable(); err != nil {
		return "failed"
	}
	return "exited"
}

func (s *SharedHost) removeShared(ctx context.Context, head, tail sharedRun, f *board.HandoffChainFreeze, req *api.HandoffFinishRequest) error {
	if head.TaskID != f.HeadTaskID || head.Generation != f.WorktreeGeneration || head.ExecutionID != f.FrozenByExecution || head.Base != f.HeadBaseCommit {
		return sharedConflict()
	}
	main, path, branch := head.Main, head.Path, "refs/heads/"+head.Branch
	root, err := s.LocalDataRoot()
	if err != nil {
		return err
	}
	intent := filepath.Join(root, "worktree-intents", head.TaskID, fmt.Sprintf("g%d.json", head.Generation))
	tree, found, err := readJSONIfExists[ExecutionWorktree](s.Home, intent)
	if err != nil || found && (tree.Phase != "ready" || tree.Path != path || tree.Branch != head.Branch || tree.ExecutionID != head.ExecutionID || tree.Generation != head.Generation || tree.Base != head.Base) {
		return errors.Join(err, sharedConflict())
	}
	if id, err := fs.DirectoryIdentity(volumeRoot(main), main); err != nil || id != head.MainIdentity {
		return errors.Join(err, sharedConflict())
	}
	if err := s.transport().Verify(ctx, main); err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	if rel, err := filepath.Rel(path, cwd); err != nil || filepath.IsLocal(rel) {
		return sharedConflict()
	}
	if _, err := os.Lstat(path); err == nil {
		if !found || req.Worktree == "removed" {
			return sharedConflict()
		}
		if err := s.verifySharedPath(ctx, tail, f, tail.Tip); err != nil {
			return err
		}
		ignored, err := gitCommand(ctx, path, "--no-optional-locks", "-c", "core.fsmonitor=false", "status", "--porcelain=v1", "--ignored", "--untracked-files=all", "--ignore-submodules=none")
		if err != nil || ignored != "" {
			return errors.Join(err, sharedConflict())
		}
		if _, err := gitCommand(ctx, main, "worktree", "remove", path); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return sharedConflict()
	}
	listing, err := gitCommand(ctx, main, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return err
	}
	for field := range strings.SplitSeq(listing, "\x00") {
		if field == "worktree "+path || field == "branch "+branch {
			return sharedConflict()
		}
	}
	req.Worktree = "removed"
	ref, err := gitCommand(ctx, main, "for-each-ref", "--format=%(refname) %(objectname) %(symref)", branch)
	if err != nil {
		return err
	}
	if ref != "" {
		if !found || req.Branch == "removed" || strings.TrimSpace(ref) != branch+" "+tail.Tip {
			return sharedConflict()
		}
		if _, err := gitCommand(ctx, main, "update-ref", "--no-deref", "-d", branch, tail.Tip); err != nil {
			return err
		}
	}
	req.Branch = "removed"
	if _, err := fs.RemoveRegularFileIfExists(s.Home, intent); err != nil {
		return err
	}
	return nil
}
func (s *SharedHost) removeChainEvidence(ctx context.Context, main string, c *board.HandoffCompletion, req *api.HandoffFinishRequest) error {
	scope, err := s.Project.TaskEvidenceCleanup(ctx, c.Review.Tail)
	if err != nil || !scope.Ready || len(scope.Tasks)+len(scope.Terminated) != 0 || len(scope.HandoffGenerations) != len(c.Review.Cards) || scope.HandoffGenerations[c.Review.Tail] != c.Generation {
		return errors.Join(err, sharedConflict())
	}
	for _, d := range req.Dismissals {
		if scope.HandoffGenerations[d.TaskID] != d.Generation {
			return sharedConflict()
		}
	}
	for _, src := range scope.Sources {
		if src.ExecutionID != c.Confirmation.Integration || src.Commit != c.Confirmation.Head {
			return sharedConflict()
		}
	}
	report := s.cleanEvidence(ctx, scope, main, evidenceCleanupOptions{})
	if report.Err != nil || len(report.Kept) > 0 {
		return errors.Join(report.Err, sharedConflict())
	}
	req.Evidence = "removed"
	return nil
}
