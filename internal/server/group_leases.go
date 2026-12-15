package server

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

func (p *project) requireGroupTx(r *board.ReadTx, group string, h holder) (claimRecord, error) {
	c, err := p.groupLeaseTx(r, group, h)
	if err != nil {
		return claimRecord{}, err
	}
	if !c.step(requireGroupEvent) {
		return c.record, c.holderError()
	}
	return c.record, nil
}

func (p *project) requireGroup(group string, h holder) (claimRecord, error) {
	c, err := p.groupLease(group, h)
	if err != nil {
		return claimRecord{}, err
	}
	if !c.step(requireGroupEvent) {
		return c.record, c.holderError()
	}
	return c.record, nil
}

func (p *project) groupViewTx(r *board.ReadTx, group string) (api.GroupView, error) {
	value := api.GroupView{GroupID: group}
	checkpoint, found, err := r.LookupCoordinatorCheckpoint(group)
	if err != nil {
		return value, err
	}
	if found {
		value.Checkpoint = &checkpoint
	}
	claim, found, err := p.readGroupClaimTx(r, group)
	if err == nil && found {
		value.Claim = p.groupClaimView(claim)
	}
	return value, err
}

func (p *project) groupView(ctx context.Context, group string) (api.GroupView, error) {
	var value api.GroupView
	err := p.readTx(ctx, func(r *board.ReadTx) error {
		var e error
		value, e = p.groupViewTx(r, group)
		return e
	})
	return value, err
}

func (p *project) claimGroup(ctx context.Context, scope receiptScope, group, client string, input api.GroupClaim, h holder) outcome {
	if !api.ValidIdentity(input.ExecutionID) || !api.ValidIdentity(client) || input.Request.GroupID != group {
		return outcome{err: apiError(api.CodeInvalidRequest, "invalid coordinator execution identity")}
	}
	revision, branchMode := input.PolicyRevision, input.BranchMode
	input.PolicyRevision, input.BranchMode = 0, ""
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	operation := "group-claim:" + group
	check := func() error {
		if err := p.requireRecoveryLeasesReady(); err != nil {
			return err
		}
		return p.checkSnapshotClaim(p.groupClaimCreatesSnapshot(group), revision, branchMode)
	}
	out := p.idempotentChecked(scope, operation, input, check, func() outcome {
		var grant api.GroupGrant
		err := p.writeTx(ctx, func(tx *board.Tx) error {
			previous, found, err := p.readGroupClaimTx(&tx.ReadTx, group)
			if err != nil {
				return err
			}
			snapshot := previous.BranchSnapshot
			if !found {
				if snapshot, err = p.newBranchSnapshot(api.BranchSnapshotGroup, branchMode); err != nil {
					return err
				}
			}
			reuse, err := p.groupClaim(previous, found, client, input, h, "the coordinator lease is still active")
			if err != nil {
				return err
			}
			now := p.server.now()
			claim := previous
			if !reuse {
				claim = claimRecord{TaskID: group, ClientID: client, ExecutionID: input.ExecutionID, Owner: input.Request.Owner, Generation: previous.Generation + 1, Status: api.ClaimActive, RenewedAt: now, ExpiresAt: now.Add(p.server.ttl), Handoffs: previous.Handoffs, BranchSnapshot: snapshot}
				if found {
					claim.Handoffs = append(claim.Handoffs, api.Handoff{At: now, FromGeneration: previous.Generation, ToGeneration: claim.Generation, FromClient: previous.ClientID, ToClient: client, Owner: claim.Owner, Decision: input.Decision})
				}
				claim.TokenHash = tokenHash(p.server.token(p.info.ID, "group:"+group, claim.ExecutionID, claim.Generation))
			} else {
				claim.RenewedAt, claim.ExpiresAt = now, now.Add(p.server.ttl)
			}
			request := input.Request
			request.Token = "coordinator-" + tokenHash(claim.ExecutionID+":"+strconv.FormatUint(claim.Generation, 10))
			checkpoint, err := tx.ClaimCoordinatorFull(request)
			if err != nil {
				return err
			}
			if err := p.writeGroupClaimTx(tx, group, claim); err != nil {
				return err
			}
			if !reuse {
				ev, err := newGroupClaimedEvent(p.info, group, claim, p.policyView().Revision, found, scope.origin, scope.eventActor(cmp.Or(claim.Owner, client)), now)
				if err != nil {
					return err
				}
				if err := p.stageOutboxBatch(tx, []api.Event{ev}); err != nil {
					return err
				}
			}
			grant = api.GroupGrant{GroupID: group, Checkpoint: checkpoint, Claim: *p.groupClaimView(claim), RenewInterval: api.DurationOf(p.server.renew), TTL: api.DurationOf(p.server.ttl)}
			return p.stageOperationReceiptTx(tx, scope, operation, input, grant)
		})
		if err != nil {
			return outcome{err: err}
		}
		return outcome{status: http.StatusOK, body: grant}
	}, func() (outcome, bool) { return outcome{}, false })
	if out.err == nil && out.status == http.StatusOK {
		raw, err := json.Marshal(out.body)
		if err != nil {
			return outcome{err: err}
		}
		var grant api.GroupGrant
		if err := json.Unmarshal(raw, &grant); err != nil {
			return outcome{err: err}
		}
		grant.Token = p.server.token(p.info.ID, "group:"+group, grant.Claim.ExecutionID, grant.Claim.Generation)
		out.body = grant
	}
	return out
}

func (p *project) renewGroup(group string, h holder) (api.Renewal, error) {
	if err := p.lockBoard(); err != nil {
		return api.Renewal{}, err
	}
	defer p.unlockBoard()
	var claim claimRecord
	err := p.writeTx(context.Background(), func(tx *board.Tx) error {
		c, err := p.groupLeaseTx(&tx.ReadTx, group, h)
		if err != nil {
			return err
		}
		if !c.step(renewGroupEvent) {
			return c.holderError()
		}
		claim = c.record
		claim.RenewedAt = p.server.now()
		claim.ExpiresAt = claim.RenewedAt.Add(p.server.ttl)
		return p.writeGroupClaimTx(tx, group, claim)
	})
	if err != nil {
		return api.Renewal{}, err
	}
	return p.policyRenewal(api.Renewal{Claim: *p.groupClaimView(claim)}), nil
}
