package server

import (
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/handoffproof"
	"github.com/dualface/kander/v2/internal/statemachine/handoffcontract"
)

func tailRefusal() error {
	return apiError(api.CodeEvidenceIncomplete, "cumulative handoff evidence does not match the closed review, current execution and verified Git state")
}

func (p *project) tailSignature(c claimRecord, operation, key string, payload any, proof string) bool {
	subject := handoffproof.Subject{Project: p.info.ID, Host: c.ClientID, Task: c.TaskID, Execution: c.ExecutionID, Generation: c.Generation}
	return subject.Verify(p.hostKey(c.ClientID), operation, key, payload, proof)
}

func (p *project) tailFacts(r *board.ReadTx, f board.HandoffChainFreeze, c claimRecord, head string) (board.HandoffCompletion, error) {
	var out board.HandoffCompletion
	if f.Role != board.HandoffRoleTail || f.Binding != p.handoffBindingFact() || f.WorktreeClientID != c.ClientID || f.TaskID != c.TaskID || c.OriginalText != "" || !api.CommitSHA(head) {
		return out, tailRefusal()
	}
	h, err := r.CumulativeReview(f)
	if err != nil {
		return out, err
	}
	branch := api.ExecutionBranch(p.info.ID, h.Head, f.WorktreeGeneration)
	base := h.Base
	for _, member := range h.Cards {
		snap, err := r.Snapshot(member.TaskID)
		if err != nil {
			return out, err
		}
		if board.MetadataFrom(snap.Text, board.FieldTaskBranch) != branch {
			return out, tailRefusal()
		}
		rec := member.Record
		if rec == nil {
			break
		}
		pred, ok, err := p.readClaimTx(r, member.TaskID)
		if err != nil {
			return out, err
		}
		if !ok || pred.Status != api.ClaimReleased || pred.Generation != rec.FromGeneration || pred.ExecutionID != rec.FromExecutionID || pred.ClientID != rec.HostClientID || pred.ExecutionID == c.ExecutionID {
			return out, tailRefusal()
		}
		published, err := p.readDeliveryTx(r, member.TaskID, rec.HandoffCommit)
		if err != nil {
			return out, err
		}
		if published.Purpose != board.HandoffPurpose(h.Base, rec.HandoffCommit) || published.Commit != rec.HandoffCommit || published.Generation != pred.Generation || published.ExecutionID != pred.ExecutionID || published.CardRevision == 0 || published.CardRevision >= snap.Revision {
			return out, tailRefusal()
		}
		if err := p.validateDeliveryEvidence(member.TaskID, published, false); err != nil {
			return out, err
		}
		base = rec.HandoffCommit
	}
	baseline, found, err := p.readDeliveryEvidenceTx(r, tailBaselineName(c))
	if err != nil {
		return out, err
	}
	if !found || baseline.Commit != base || baseline.Purpose != "baseline" || baseline.Generation != c.Generation || baseline.ExecutionID != c.ExecutionID {
		return out, tailRefusal()
	}
	if err := p.validateDeliveryEvidence(c.TaskID, baseline, false); err != nil {
		return out, err
	}
	progress, err := r.IntegrationReview(c.TaskID)
	if err != nil {
		return out, err
	}
	if progress.Status != "closed" || progress.PlanTarget != head {
		return out, tailRefusal()
	}
	plan, err := r.ReadReviewPlan(progress.PlanID)
	if err != nil {
		return out, err
	}
	if !plan.Sealed {
		return out, tailRefusal()
	}
	archived := h.ForClosedReview()
	out.ReviewDigest, err = r.HandoffReviewDigest(plan, archived)
	if err != nil {
		return out, err
	}
	out.Results, err = r.HandoffResults(archived, head, true)
	if err != nil {
		return out, err
	}
	out.Review = h
	out.Generation, out.ExecutionID = c.Generation, c.ExecutionID
	out.Confirmation = board.HandoffConfirmation{Head: head, PlanID: plan.PlanID, Context: board.ReviewDigest(h.Context()), ResultsDigest: out.Results.Digest(), Branch: branch}
	return out, nil
}

func tailBaselineName(c claimRecord) string {
	return "handoff-baselines/" + c.TaskID + "/" + c.ExecutionID + ".json"
}

func (p *project) checkHandoffPublication(tx *board.Tx, c claimRecord, d api.DeliveryEvidence) error {
	f, found, err := tx.GetHandoffFreeze(c.TaskID)
	if err != nil || !found || f.Role != board.HandoffRoleTail {
		return err
	}
	if d.Purpose == "baseline" {
		if f.WorktreeGeneration == 0 {
			return nil
		}
		if published, err := p.hasPublishedDeliveryTx(&tx.ReadTx, c.TaskID); err != nil {
			return err
		} else if published {
			return tailRefusal()
		}
		return p.putServiceJSON(tx, tailBaselineName(c), d)
	}
	if d.Purpose != "delivery" || d.Commit == f.HeadBaseCommit {
		return tailRefusal()
	}
	signature := d.HandoffProof
	d.HandoffProof = ""
	d.ObservedAt = time.Time{}
	if !p.tailSignature(c, "delivery", f.WorktreeID, d, signature) {
		return tailRefusal()
	}
	_, err = p.tailFacts(&tx.ReadTx, f, c, d.Commit)
	return err
}

func (p *project) checkHandoffIntegration(r *board.ReadTx, c claimRecord, input api.IntegrationRequest) error {
	f, found, err := r.GetHandoffFreeze(c.TaskID)
	if err != nil || !found {
		return err
	}
	if err := p.checkTailRequest(f, c, input); err != nil {
		return err
	}
	_, err = p.tailFacts(r, f, c, input.Commit)
	return err
}

func (p *project) checkTailRequest(f board.HandoffChainFreeze, c claimRecord, input api.IntegrationRequest) error {
	if input.Purpose != "deliver" || len(input.Members) != 1 || input.Members[0].TaskID != c.TaskID || input.ActorExecutionID != c.ExecutionID || input.Members[0].Generation != c.Generation || input.Members[0].DeliveryCommit != input.Commit || input.Commit == f.HeadBaseCommit || input.TargetRef != "refs/heads/"+f.IntegrationTarget || input.EffectiveContainment() == api.IntegrationReplayed {
		return tailRefusal()
	}
	sig := input.HandoffProof
	input.HandoffProof = ""
	candidate := input.FinalCommit()
	if input.AlreadyContained {
		candidate = input.ExpectedTarget
	}
	changed := input.ExpectedTarget != f.HeadBaseCommit && input.ExpectedTarget != input.Commit || candidate != input.Commit
	if !p.tailSignature(c, "integrate", f.WorktreeID, input, sig) || changed && strings.TrimSpace(input.HandoffVerification) == "" {
		return tailRefusal()
	}
	return nil
}

func (p *project) stageHandoffCompletion(tx *board.Tx, s board.Snapshot, claim claimRecord, req api.Move, receipt api.Integration) error {
	f, found, err := tx.GetHandoffFreeze(s.Entry.TaskID)
	if err != nil {
		return err
	}
	if !found {
		if req.Handoff != nil {
			return tailRefusal()
		}
		return nil
	}
	if req.Handoff == nil || req.ExpectedRevision == nil || *req.ExpectedRevision != s.Revision {
		return tailRefusal()
	}
	confirmation := *req.Handoff
	proof := confirmation.Proof
	confirmation.Proof = ""
	if confirmation.Revision != s.Revision || !p.tailSignature(claim, "complete", f.WorktreeID, confirmation, proof) {
		return tailRefusal()
	}
	completion, err := p.tailFacts(&tx.ReadTx, f, claim, confirmation.Head)
	if err != nil {
		return err
	}
	expected := completion.Confirmation
	if confirmation.ResultsDigest != expected.ResultsDigest || confirmation.PlanID != expected.PlanID || confirmation.Context != expected.Context || confirmation.Branch != expected.Branch {
		return tailRefusal()
	}
	integrated := receipt.Phase == "integrated"
	unpublished := false
	if integrated {
		if s.Entry.State != "review" || receipt.Status != api.ClaimReleased || receipt.Request.ExecutionID != confirmation.Integration || receipt.Request.Commit != confirmation.Head || !api.CommitSHA(confirmation.ObservedTarget) || receipt.AuthorityGeneration != claim.Generation || receipt.ClientID != claim.ClientID || confirmation.ObservedTarget != receipt.Request.FinalCommit() && strings.TrimSpace(confirmation.Verification) == "" {
			return tailRefusal()
		}
		if err := p.checkTailRequest(f, claim, receipt.Request); err != nil {
			return err
		}
	} else {
		if receipt.Phase != "not-applicable" || s.Entry.State != "working" || confirmation.Integration != "" || confirmation.ObservedTarget != "" {
			return tailRefusal()
		}
		if _, found, err := p.readMemberReceiptTx(&tx.ReadTx, claim.TaskID, claim.Generation); err != nil {
			return err
		} else if found {
			return tailRefusal()
		}
		for _, member := range completion.Review.Cards {
			if published, err := p.hasPublishedDeliveryTx(&tx.ReadTx, member.TaskID); err != nil {
				return err
			} else if published {
				return tailRefusal()
			}
		}
		unpublished = true
	}
	state := handoffcontract.State{SuccPhase: board.HandoffKernelPhase(s.Entry.State), SuccHeld: true, Frozen: true, PredPhase: handoffcontract.PhaseHandedOff, HandoffRecorded: true, StopWriteConfirmed: true}
	next, ok := board.StepHandoffContract(state, handoffcontract.CompleteTail{HasOutgoing: f.OutgoingTaskID != "", Integrated: integrated, Closed: completion.ReviewDigest != "", Verified: true, AllEqual: completion.Review.Unchanged(confirmation.Head), Unpublished: unpublished})
	if !ok || !handoffcontract.ChainComplete(next, handoffcontract.Params{}) {
		return tailRefusal()
	}
	completion.Confirmation = *req.Handoff
	completion.CompletedAt = p.server.now()
	if err := tx.PutHandoffCompletion(completion); err != nil {
		return err
	}
	return p.pendingFinish(tx, f, completion)
}

func (p *project) guardDeliveryMove(tx *board.Tx, snap board.Snapshot, claim claimRecord, req api.Move, h holder) error {
	id, from := snap.Entry.TaskID, snap.Entry.State
	if p.info.Remote == "" && (req.State == "done" || req.State == "review") {
		if _, frozen, err := tx.GetHandoffFreeze(id); err != nil {
			return err
		} else if frozen || req.Handoff != nil {
			return tailRefusal()
		}
	}
	if p.info.Remote != "" && from == "working" && req.State == "review" {
		if err := p.deliveryGuard(tx, id, req.DeliveryCommit, h); err != nil {
			return err
		}
	}
	if p.info.Remote != "" && req.State == "done" && from != "done" {
		receipt, err := p.completionIntegration(tx, id, h.generation)
		if err != nil {
			return err
		}
		if err := p.stageHandoffCompletion(tx, snap, claim, req, receipt); err != nil {
			return err
		}
	}
	return nil
}
