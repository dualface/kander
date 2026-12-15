package server

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/serverclaim"
	"github.com/dualface/kander/v2/internal/statemachine/servergrouplease"
)

func errOwnedRecoveryNotStopped() error {
	return apiError(api.CodeEvidenceIncomplete, "owned recovery needs a confirmed stopped execution")
}

func (p *project) ownedRecoveryReady(tx *board.Tx, input api.GroupRecover, h holder) error {
	snapshot, err := tx.Snapshot(input.Request.Member)
	if err != nil {
		return err
	}
	c, err := p.groupLeaseTx(&tx.ReadTx, input.Request.GroupID, h)
	if err != nil {
		return err
	}
	facts := servergrouplease.RecoverOwned{Stopped: input.Observation.Status == "stopped", Claimed: claimedState(snapshot.Entry.State), Member: true, Ticket: true}
	var failure error
	if c.accepts(requireGroupEvent) {
		if facts.Claimed {
			claim, err := p.requireHolderTx(&tx.ReadTx, snapshot.Entry.TaskID, h)
			if err != nil {
				failure, facts.Member = err, false
			} else if !p.validObservationTicket(snapshot.Entry.TaskID, input.ObservedRevision, claim.Generation, input.ObservationTicket) {
				failure, facts.Ticket = apiError(api.CodeEvidenceIncomplete, "owned recovery needs a fresh stopped observation ticket"), false
			}
		}
		if failure == nil {
			record, exists, err := tx.CurrentExecutionFull(input.Request.Member)
			if err != nil {
				return err
			}
			if facts.Pending = exists && record.Status == board.ExecutionPending; facts.Pending {
				failure = apiError(api.CodeEvidenceIncomplete, "a pending start must be reconciled before coordinator recovery")
			}
		}
	}
	if c.step(func(hdr bool, g, tg uint64) servergrouplease.Event {
		facts.Hdr, facts.G, facts.Tg = hdr, g, tg
		return facts
	}) {
		return nil
	}
	switch {
	case failure != nil:
		return failure
	case !facts.Stopped:
		return errOwnedRecoveryNotStopped()
	}
	return c.holderError()
}

func (p *project) auditMemberClaim(current claimRecord, found bool, lost *api.RecoveryLease) error {
	projected := current
	if _, known := claimStatuses[current.Status]; !known {
		projected.Status = claimPending
	}
	k, err := p.projectClaim(projected, found, true)
	if err != nil {
		return err
	}
	if k.step(k.auditEvent(current, *lost)) {
		return nil
	}
	switch {
	case current.Generation != lost.ExpectedGeneration:
		return apiError(api.CodeLeaseInvalid, "lost recovery generation changed")
	case serverclaim.Valid(k.state, k.params):
		return apiError(api.CodeLeaseActive, "a live member requires its private holder proof and a fresh stopped observation")
	case found && current.Status != api.ClaimActive && current.Status != api.ClaimLost && current.Status != api.ClaimReleased:
		return apiError(api.CodeLeaseInvalid, "member claim must be reconciled before recovery")
	}
	return apiError(api.CodeLeaseInvalid, "lost recovery requires a fresh generation and execution identity")
}

func (p *project) recoverLostMember(ctx context.Context, scope receiptScope, input api.GroupRecover, h holder) outcome {
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	operation := "group-recover:" + input.Request.GroupID
	return p.idempotentChecked(scope, operation, input, p.requireRecoveryLeasesReady, func() outcome {
		var checkpoint board.CoordinatorCheckpoint
		var orders orderChanges
		err := p.writeTx(ctx, func(tx *board.Tx) error {
			c, err := p.groupLeaseTx(&tx.ReadTx, input.Request.GroupID, h)
			if err != nil {
				return err
			}
			request := servergrouplease.RecoverLost{
				Decision: strings.TrimSpace(input.Request.Decision) != "", Unknown: input.Observation.Status == "unknown",
				ExecOk: input.Lost != nil && api.ValidIdentity(input.Lost.ExecutionID),
			}
			if !c.step(func(hdr bool, g, tg uint64) servergrouplease.Event {
				request.Hdr, request.G, request.Tg = hdr, g, tg
				return request
			}) {
				if !request.Decision || !request.Unknown || !request.ExecOk {
					return apiError(api.CodeInvalidRequest, "lost recovery needs a fresh audit execution, explicit decision and an honest unknown predecessor observation")
				}
				return c.holderError()
			}
			snapshot, err := tx.Snapshot(input.Request.Member)
			if err != nil {
				return err
			}
			if !claimedState(snapshot.Entry.State) || snapshot.Revision != input.ObservedRevision {
				return apiError(api.CodeRevisionConflict, "lost recovery member state or version changed")
			}
			previous, previousFound, err := p.readClaimTx(&tx.ReadTx, snapshot.Entry.TaskID)
			if err != nil {
				return err
			}
			if err := p.auditMemberClaim(previous, previousFound, input.Lost); err != nil {
				return err
			}
			if _, err := tx.Expect(snapshot.Entry.TaskID, snapshot.Entry.State, input.ObservedRevision); err != nil {
				return err
			}
			record, exists, err := tx.CurrentExecutionFull(snapshot.Entry.TaskID)
			if err != nil {
				return err
			}
			if exists && record.Status == board.ExecutionPending {
				return apiError(api.CodeEvidenceIncomplete, "a pending start must be reconciled before recovery")
			}
			now := p.server.now()
			next := claimRecord{TaskID: snapshot.Entry.TaskID, ClientID: h.clientID, ExecutionID: input.Lost.ExecutionID, Owner: cmp.Or(previous.Owner, board.MetadataFrom(snapshot.Text, board.FieldOwner), "recovery"), Generation: previous.Generation + 1, Status: api.ClaimReleased, RenewedAt: now, ExpiresAt: now, Handoffs: slices.Clone(previous.Handoffs), BranchSnapshot: previous.BranchSnapshot}
			next.Handoffs = append(next.Handoffs, api.Handoff{At: now, FromGeneration: previous.Generation, ToGeneration: next.Generation, FromClient: previous.ClientID, ToClient: h.clientID, Owner: next.Owner, Decision: input.Request.Decision})
			next.TokenHash = tokenHash(p.server.token(p.info.ID, next.TaskID, next.ExecutionID, next.Generation))
			orders, err = p.supersedeOrdersTx(&tx.ReadTx, previous, "a coordinator recovery")
			if err != nil {
				return err
			}
			checkpoint, err = tx.RecoverCoordinatorFull(input.Request, input.ObservedRevision)
			if err != nil {
				return err
			}
			after, err := tx.Snapshot(next.TaskID)
			if err != nil {
				return err
			}
			if after.Entry.State != "working" || after.Revision <= snapshot.Revision {
				return apiError(api.CodeInternal, "lost recovery did not reset its member")
			}
			next.LaunchRevision = after.Revision
			if err := p.writeClaimTx(tx, next); err != nil {
				return err
			}
			recoverActor := scope.eventActor("")
			var outbox outboxCollector
			if err := p.stageSupersedeRequestsWithOutbox(tx, next.TaskID, next.Generation, scope.origin, recoverActor, &outbox); err != nil {
				return err
			}
			if err := orders.stage(tx); err != nil {
				return err
			}
			if orderEvents, err := orders.events(p.info, scope.origin, recoverActor, now); err != nil {
				return err
			} else {
				outbox.add(orderEvents...)
			}
			relEv, err := newClaimReleasedEvent(p.info, next.TaskID, input.Request.GroupID, snapshot.Entry.State, after.Entry.State, after.Revision, next, "recover_lost", scope.origin, recoverActor, now)
			if err != nil {
				return err
			}
			outbox.add(relEv)
			if after.Entry.State != snapshot.Entry.State {
				moveTask := api.Task{TaskID: next.TaskID, State: after.Entry.State, Revision: after.Revision, Text: after.Text}
				moveEv, err := newTaskMovedEvent(p.info, moveTask, snapshot.Entry.State, next.Generation, "", input.Request.Decision, "", scope.origin, recoverActor, now)
				if err != nil {
					return err
				}
				outbox.add(moveEv)
			}
			recEv, err := newGroupReconciledEvent(p.info, "recover_lost", input.Request.GroupID, h.generation, next.TaskID, checkpoint, scope.origin, recoverActor, now)
			if err != nil {
				return err
			}
			outbox.add(recEv)
			if err := outbox.stage(p, tx); err != nil {
				return err
			}
			return p.stageOperationReceiptTx(tx, scope, operation, input, checkpoint)
		})
		if err == nil {
			p.orderPublished(orders)
		}
		return result(http.StatusOK, checkpoint, err)
	}, func() (outcome, bool) { return outcome{}, false })
}
