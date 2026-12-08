package server

import (
	"context"
	"errors"
	"net/http"
	"reflect"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/coordinatorevidence"
	"github.com/dualface/kander/v2/internal/workflow"
)

func (p *project) groupWrite(scope receiptScope, operation, group string, request any, h holder, apply func(board.TransactionExtension) (board.CoordinatorCheckpoint, error)) outcome {
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	return p.idempotent(scope, operation, request, func() outcome {
		if _, err := p.requireGroup(group, h); err != nil {
			return outcome{err: err}
		}
		guard := board.TransactionExtension{Groups: []string{serviceGroup}, Published: p.indexPublication, Before: func(*board.Transaction) error { _, err := p.requireGroup(group, h); return err }, After: func(tx *board.Transaction) error {
			c, err := p.groupLease(group, h)
			if err != nil {
				return err
			}
			// The group holder is checked before the member cards, as before.
			var memberErr error
			if c.accepts(requireGroupEvent) {
				memberErr = p.changedMembersHold(tx, h)
			}
			if !c.step(writeAfterEvent(memberErr == nil)) {
				if memberErr != nil {
					return memberErr
				}
				return c.holderError()
			}
			value, ok := tx.OperationResult().(board.CoordinatorCheckpoint)
			if !ok {
				return apiError(api.CodeInternal, "coordinator producer omitted its transaction result")
			}
			return p.stageOperationReceipt(tx, scope, operation, request, value)
		}}
		checkpoint, err := apply(guard)
		if err == nil || len(checkpoint.Members) > 0 {
			_ = p.events.append(api.Event{Kind: api.EventGroupChanged, GroupID: group})
		}
		return result(http.StatusOK, checkpoint, err)
	}, func() (outcome, bool) { return outcome{}, false })
}

// memberUnclaimed refuses a removal of a member the service holds a claim record
// for: the record outlives a release, and a card that was ever claimed has
// started. It runs inside the transaction, under the project lock.
func (p *project) memberUnclaimed(member string) board.TransactionExtension {
	return board.TransactionExtension{Before: func(*board.Transaction) error {
		if _, found, err := p.readClaim(member); err != nil {
			return err
		} else if !workflow.CoordinatorAllows(coordinatorevidence.Unclaimed{Found: found}) {
			return apiError(api.CodeBoardRejected, member+" has a server claim record, so it has started and cannot leave the group; archive or trash it, or use kander coordinator recover for a blocked member")
		}
		return nil
	}}
}

// changedMembersHold checks that h holds every card the transaction changed
// that was in working or review before it.
func (p *project) changedMembersHold(tx *board.Transaction, h holder) error {
	for _, id := range tx.ChangedTaskIDs() {
		snapshot, err := tx.Snapshot(id)
		if err != nil {
			return err
		}
		if claimedState(snapshot.Entry.State) {
			if _, err := p.requireHolder(id, h); err != nil {
				return err
			}
		}
	}
	return nil
}
func (s *Server) groupRoutes(mux *routeTable) {
	const base = "/api/v1/projects/{project}/groups/{group}"
	route := func(pattern string, handler func(*project, *http.Request) outcome) {
		s.projectRoute(mux, pattern, func(p *project, r *http.Request) outcome {
			if !board.ValidTaskGroup(r.PathValue("group")) {
				return outcome{err: apiError(api.CodeInvalidRequest, "invalid task group identity")}
			}
			return handler(p, r)
		})
	}
	route("GET "+base, func(p *project, r *http.Request) outcome {
		value, err := p.groupView(r.Context(), r.PathValue("group"))
		return result(http.StatusOK, value, err)
	})
	route("POST "+base+"/claim", func(p *project, r *http.Request) outcome {
		var input api.GroupClaim
		if err := decode(r, &input); err != nil {
			return outcome{err: err}
		}
		return p.claimGroup(r.Context(), scopeOf(r), r.PathValue("group"), r.Header.Get(api.HeaderClientID), input, holderOf(r))
	})
	route("POST "+base+"/renew", func(p *project, r *http.Request) outcome {
		value, err := p.renewGroup(r.PathValue("group"), holderOf(r))
		return result(http.StatusOK, value, err)
	})
	route("POST "+base+"/observation", func(p *project, r *http.Request) outcome { return p.observeGroup(r) })
	route("POST "+base+"/release", func(p *project, r *http.Request) outcome { return p.releaseGroup(r) })
	route("POST "+base+"/facts", func(p *project, r *http.Request) outcome {
		var request board.CoordinatorReconcile
		if err := decode(r, &request); err != nil {
			return outcome{err: err}
		}
		if request.GroupID != r.PathValue("group") {
			return outcome{err: apiError(api.CodeInvalidRequest, "group mismatch")}
		}
		request.CWD = "project:" + p.info.ID
		if err := p.lockBoard(); err != nil {
			return outcome{err: err}
		}
		defer p.unlockBoard()
		facts, err := board.CollectCoordinatorGitFacts(r.Context(), p.board, request)
		return result(http.StatusOK, facts, err)
	})
	route("POST "+base+"/reconcile", func(p *project, r *http.Request) outcome {
		var input api.GroupReconcile
		if err := decode(r, &input); err != nil {
			return outcome{err: err}
		}
		if input.Request.GroupID != r.PathValue("group") || len(input.Checks) > 10000 {
			return outcome{err: apiError(api.CodeInvalidRequest, "invalid coordinator reconciliation")}
		}
		input.Request.CWD = "project:" + p.info.ID
		checks := map[string]api.CoordinatorGitCheck{}
		for _, check := range input.Checks {
			if len(check.Error) > 4096 {
				return outcome{err: apiError(api.CodeInvalidRequest, "Git verdict exceeds its bound")}
			}
			digest := requestDigest("coordinator-fact", check.Facts)
			if previous, found := checks[digest]; found && previous.Error != check.Error {
				return outcome{err: apiError(api.CodeInvalidRequest, "conflicting Git verdicts")}
			}
			checks[digest] = check
		}
		return p.groupWrite(scopeOf(r), "group-reconcile:"+input.Request.GroupID, input.Request.GroupID, input, holderOf(r), func(extension board.TransactionExtension) (board.CoordinatorCheckpoint, error) {
			return board.ReconcileCoordinatorWithTransaction(r.Context(), p.board, input.Request, func(_ context.Context, facts board.CoordinatorGitFacts) error {
				if check, found := checks[requestDigest("coordinator-fact", facts)]; found && reflect.DeepEqual(check.Facts, facts) {
					if check.Error != "" {
						return errors.New(check.Error)
					}
					return nil
				}
				return apiError(api.CodeEvidenceIncomplete, "coordinator Git facts changed or lack a client verdict")
			}, extension)
		})
	})
	route("POST "+base+"/remove-member", func(p *project, r *http.Request) outcome {
		var input board.CoordinatorRemoveMember
		if err := decode(r, &input); err != nil {
			return outcome{err: err}
		}
		if input.GroupID != r.PathValue("group") {
			return outcome{err: apiError(api.CodeInvalidRequest, "removal group differs from its route")}
		}
		written := p.groupWrite(scopeOf(r), "group-remove-member:"+input.GroupID, input.GroupID, input, holderOf(r), func(extension board.TransactionExtension) (board.CoordinatorCheckpoint, error) {
			return board.RemoveCoordinatorMemberWithTransaction(r.Context(), p.board, input, extension, p.memberUnclaimed(input.Member))
		})
		if written.err == nil && written.status == http.StatusOK {
			// The card left its group: subscribers of the card see the new group.
			p.changed(input.Member, 0)
		}
		return written
	})
	route("POST "+base+"/recover", func(p *project, r *http.Request) outcome {
		var input api.GroupRecover
		if err := decode(r, &input); err != nil {
			return outcome{err: err}
		}
		if input.Request.GroupID != r.PathValue("group") {
			return outcome{err: apiError(api.CodeInvalidRequest, "recovery group differs from its route")}
		}
		h := holderOf(r)
		if input.Lost != nil {
			return p.recoverLostMember(r.Context(), scopeOf(r), input, h)
		}
		if input.Observation.Status != "stopped" {
			return outcome{err: errOwnedRecoveryNotStopped()}
		}
		return p.groupWrite(scopeOf(r), "group-recover:"+input.Request.GroupID, input.Request.GroupID, input, h, func(extension board.TransactionExtension) (board.CoordinatorCheckpoint, error) {
			readiness := board.TransactionExtension{Before: func(tx *board.Transaction) error {
				return p.ownedRecoveryReady(tx, input, h)
			}}
			return board.RecoverCoordinatorWithTransaction(r.Context(), p.board, input.Request, input.ObservedRevision, extension, readiness)
		})
	})
}
