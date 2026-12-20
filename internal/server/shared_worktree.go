package server

import (
	"context"
	"crypto/ed25519"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/handoffproof"
)

func (p *project) hostKey(client string) ed25519.PublicKey {
	path := handoffproof.PublicKeyPath(p.server.data, p.info.ID, client)
	data, err := fs.ReadRegularFile(p.server.data, path)
	if err != nil || len(data) != ed25519.PublicKeySize {
		return nil
	}
	return data
}

func (p *project) validateClaimHost(scope receiptScope, id string, req api.ClaimRequest) error {
	if err := validClaimRequest(req); err != nil {
		return err
	}
	if req.SharedWorktreeID == "" && req.Rebuild == nil {
		return nil
	}
	proof := req.SharedHostProof
	req.SharedHostProof = ""
	subject := handoffproof.Subject{Project: p.info.ID, Host: req.ClientID, Task: id, Execution: req.ExecutionID}
	if scope.clientID != req.ClientID || !subject.Verify(p.hostKey(req.ClientID), "claim", scope.key, req, proof) {
		return apiError(api.CodeStopWriteRequired, "shared claim requires a trusted host signature")
	}
	return nil
}

func (p *project) verifySharedProof(id, client string, generation uint64, operation, key string, payload any, proof string) (bool, error) {
	shared := false
	err := p.readTx(context.Background(), func(r *board.ReadTx) error {
		f, found, err := r.GetHandoffFreeze(id)
		if err != nil || !found || f.WorktreeGeneration == 0 {
			return err
		}
		shared = true
		c, ok, err := p.readClaimTx(r, id)
		if err != nil {
			return err
		}
		subject := handoffproof.Subject{Project: p.info.ID, Host: c.ClientID, Task: id, Execution: c.ExecutionID, Generation: c.Generation}
		if !ok || c.ClientID != client || c.Generation != generation || !subject.Verify(p.hostKey(client), operation, key, payload, proof) {
			return apiError(api.CodeStopWriteRequired, "shared handoff requires the origin supervisor proof for this operation and commit")
		}
		return nil
	})
	return shared, err
}

func bindSharedWorktree(tx *board.Tx, chain board.HandoffChainView, id, base string, generation uint64, host string) error {
	for _, task := range chain.Members {
		f, found, err := tx.GetHandoffFreeze(task)
		if err != nil {
			return err
		}
		if !found || f.HeadTaskID != chain.HeadTaskID || f.WorktreeID != "" && f.WorktreeID != id || f.HeadBaseCommit != "" && f.HeadBaseCommit != base {
			return apiError(api.CodeHandoffConflict, "inconsistent worktree origin")
		}
		f.WorktreeGeneration, f.WorktreeClientID = generation, host
		f.WorktreeID, f.HeadBaseCommit = id, base
		if err := tx.PutHandoffFreeze(f); err != nil {
			return err
		}
	}
	return nil
}

func (p *project) checkSharedClaim(r *board.ReadTx, chain board.HandoffChainView, req api.ClaimRequest, check *api.HandoffClaimCheck) error {
	f := chain.Freeze
	if f == nil || f.WorktreeGeneration == 0 {
		if req.SharedWorktreeID != "" {
			return apiError(api.CodeHandoffConflict, "no shared worktree binding")
		}
		return nil
	}
	if req.SharedWorktreeID != f.WorktreeID || check == nil || check.WorktreeID != f.WorktreeID || req.Rebuild == nil && req.ClientID != f.WorktreeClientID {
		return apiError(api.CodeHandoffConflict, "shared worktree requires an exact origin-host attachment")
	}
	for _, id := range chain.Members {
		if id == chain.TaskID {
			break
		}
		prev, ok, err := p.readClaimTx(r, id)
		if err != nil {
			return err
		}
		if !ok || prev.Status != api.ClaimReleased || prev.ExecutionID == req.ExecutionID {
			return apiError(api.CodeHandoffConflict, "shared worktree requires a distinct execution and released predecessors")
		}
	}
	return nil
}

func (p *project) rebuildWorktree(tx *board.Tx, chain board.HandoffChainView, req api.ClaimRequest, check *api.HandoffClaimCheck, generation uint64) (*board.SuccessorStartIntent, error) {
	f, recovery := chain.Freeze, req.Rebuild
	if f == nil || check == nil || req.ClientID == f.WorktreeClientID || api.IsLocalRemote(p.info.Remote) || recovery.PreviousClientID != f.WorktreeClientID ||
		strings.TrimSpace(recovery.Decision) == "" || strings.TrimSpace(recovery.Isolation) == "" || req.StartMode != api.StartModeManual || req.StartOrderID != "" || req.AuthorizationID != "" || req.IntentDedupeKey != "" {
		return nil, apiError(api.CodeHandoffConflict, "rebuilding requires a manual origin recovery decision and previous host isolation")
	}
	pred, err := tx.Snapshot(chain.IncomingTaskID)
	if err != nil {
		return nil, err
	}
	rec, found, err := tx.GetHandoffRecord(chain.IncomingTaskID)
	if err != nil {
		return nil, err
	}
	if !found || pred.Entry.State != "handed_off" || rec.ToTaskID != chain.TaskID || rec.HostClientID != f.WorktreeClientID || rec.WorktreeID != f.WorktreeID || !rec.Stage.Valid() ||
		rec.HeadBaseCommit != f.HeadBaseCommit || rec.FromTaskID != check.FromTaskID || rec.FromGeneration != check.FromGeneration || rec.HandoffCommit != check.HandoffCommit {
		return nil, apiError(api.CodeHandoffConflict, "rebuild does not match committed predecessor evidence")
	}
	if err := bindSharedWorktree(tx, chain, f.WorktreeID, f.HeadBaseCommit, f.WorktreeGeneration, req.ClientID); err != nil {
		return nil, err
	}
	if err := p.putServiceJSON(tx, "handoff-rebuild/"+chain.TaskID+".json", struct {
		Request    api.ClaimRequest `json:"request"`
		Generation uint64           `json:"generation"`
	}{req, generation}); err != nil {
		return nil, err
	}
	intent, found, err := tx.GetSuccessorStartIntent(board.HandoffIntentDedupeKey(p.info.ID, rec.FromTaskID, rec.FromGeneration, chain.TaskID))
	if err != nil || !found {
		return nil, err
	}
	return &intent, nil
}

func (p *project) executionBranchMatches(r *board.ReadTx, id string, claim claimRecord, branch string) (bool, error) {
	f, found, err := r.GetHandoffFreeze(id)
	if err != nil {
		return false, err
	}
	if !found || f.WorktreeGeneration == 0 {
		return api.KnownExecutionBranch(branch, p.info.ID, id, claim.Generation), nil
	}
	return claim.ClientID == f.WorktreeClientID && branch == api.ExecutionBranch(p.info.ID, f.HeadTaskID, f.WorktreeGeneration), nil
}

func checkSharedDocument(r *board.ReadTx, s board.Snapshot, doc api.Document) error {
	if strings.HasPrefix(doc.Path, "handoff/") {
		f, ok, err := r.GetHandoffFreeze(s.Entry.TaskID)
		if err != nil {
			return err
		}
		if ok && f.Role == board.HandoffRoleTail {
			commit := strings.TrimSuffix(strings.TrimPrefix(doc.Path, "handoff/"), ".json")
			if !claimedState(s.Entry.State) || !api.CommitSHA(commit) || doc.Path != board.HandoffResultsPath(commit) {
				return tailRefusal()
			}
			h, err := r.CumulativeReview(f)
			if err != nil {
				return err
			}
			if _, err := h.CheckResults([]byte(doc.Text), commit, false); err != nil {
				return err
			}
			if old, found, err := r.ReadDocument(s.Entry.TaskID, doc.Path); err != nil {
				return err
			} else if found && string(old) != doc.Text {
				if _, err := h.CheckResults(old, commit, true); err == nil {
					return tailRefusal()
				}
				if _, err := h.ForClosedReview().CheckResults(old, commit, true); err == nil {
					progress, err := r.ReviewTaskProgress(h.Tail)
					if err != nil {
						return err
					}
					if progress.Status == "closed" {
						return tailRefusal()
					}
				}
			}
		}
	}
	if doc.Path != "spec.md" || board.MetadataFrom(s.Text, board.FieldTaskBranch) == board.MetadataFrom(doc.Text, board.FieldTaskBranch) {
		return nil
	}
	f, ok, err := r.GetHandoffFreeze(s.Entry.TaskID)
	if err != nil {
		return err
	}
	if ok && f.WorktreeGeneration != 0 {
		return apiError(api.CodeHandoffConflict, "shared branch is managed by the execution workspace")
	}
	return nil
}

func (p *project) checkSharedStage(r *board.ReadTx, s board.Snapshot, f board.HandoffChainFreeze, claim claimRecord, req api.HandoffCommitRequest) error {
	if f.WorktreeGeneration == 0 {
		return nil
	}
	if claim.OriginalText != "" || !req.Stage.Valid() || req.ExpectedRevision == 0 || claim.ClientID != f.WorktreeClientID ||
		board.MetadataFrom(s.Text, board.FieldTaskBranch) != api.ExecutionBranch(p.info.ID, f.HeadTaskID, f.WorktreeGeneration) {
		return apiError(api.CodeHandoffConflict, "handoff requires stage results and the frozen workspace")
	}
	evidence, err := p.readDeliveryTx(r, s.Entry.TaskID, req.HandoffCommit)
	if err != nil {
		return err
	}
	if evidence.ExecutionID != claim.ExecutionID || evidence.Generation != claim.Generation || evidence.CardRevision != s.Revision || evidence.Purpose != board.HandoffPurpose(f.HeadBaseCommit, req.HandoffCommit) {
		return apiError(api.CodeEvidenceIncomplete, "handoff requires a published commit at the current generation and revision")
	}
	return p.validateDeliveryEvidence(s.Entry.TaskID, evidence, req.HandoffCommit != f.HeadBaseCommit)
}
