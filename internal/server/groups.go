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

func (p *project) groupWrite(ctx context.Context, scope receiptScope, operation, group string, request any, h holder, apply func(*board.Tx) (board.CoordinatorCheckpoint, error)) outcome {
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	return p.idempotent(scope, operation, request, func() outcome {
		var checkpoint board.CoordinatorCheckpoint
		err := p.writeTx(ctx, func(tx *board.Tx) error {
			if _, err := p.requireGroupTx(&tx.ReadTx, group, h); err != nil {
				return err
			}
			preView, err := tx.BoardView()
			if err != nil {
				return err
			}
			preClaimed := map[string]bool{}
			for id, e := range preView.Entries {
				if claimedState(e.State) {
					preClaimed[id] = true
				}
			}
			checkpoint, err = apply(tx)
			if err != nil {
				return err
			}
			c, err := p.groupLeaseTx(&tx.ReadTx, group, h)
			if err != nil {
				return err
			}
			var memberErr error
			if c.accepts(requireGroupEvent) {
				memberErr = p.changedMembersHold(tx, preClaimed, h)
			}
			if !c.step(writeAfterEvent(memberErr == nil)) {
				if memberErr != nil {
					return memberErr
				}
				return c.holderError()
			}
			if err := p.stageGroupWriteEvent(tx, scope, operation, group, h.generation, request, checkpoint, h.clientID); err != nil {
				return err
			}
			return p.stageOperationReceiptTx(tx, scope, operation, request, checkpoint)
		})
		return result(http.StatusOK, checkpoint, err)
	}, func() (outcome, bool) { return outcome{}, false })
}

func (p *project) memberUnclaimedTx(r *board.ReadTx, member string) error {
	if _, found, err := p.readClaimTx(r, member); err != nil {
		return err
	} else if !workflow.CoordinatorAllows(coordinatorevidence.Unclaimed{Found: found}) {
		return apiError(api.CodeBoardRejected, member+" has a server claim record, so it has started and cannot leave the group; archive or trash it, or use kander coordinator recover for a blocked member")
	}
	return nil
}

func (p *project) changedMembersHold(tx *board.Tx, preClaimed map[string]bool, h holder) error {
	for _, id := range tx.ChangedTaskIDs() {
		snapshot, err := tx.Snapshot(id)
		if err != nil {
			return err
		}
		if preClaimed[id] || claimedState(snapshot.Entry.State) {
			if _, err := p.requireHolderTx(&tx.ReadTx, id, h); err != nil {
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
		var facts []board.CoordinatorGitFacts
		err := p.readTx(r.Context(), func(rd *board.ReadTx) error {
			var e error
			facts, e = rd.CollectCoordinatorGitFacts(request)
			return e
		})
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
		return p.groupWrite(r.Context(), scopeOf(r), "group-reconcile:"+input.Request.GroupID, input.Request.GroupID, input, holderOf(r), func(tx *board.Tx) (board.CoordinatorCheckpoint, error) {
			return tx.ReconcileCoordinatorFull(input.Request, func(_ context.Context, facts board.CoordinatorGitFacts) error {
				if check, found := checks[requestDigest("coordinator-fact", facts)]; found && reflect.DeepEqual(check.Facts, facts) {
					if check.Error != "" {
						return errors.New(check.Error)
					}
					return nil
				}
				return apiError(api.CodeEvidenceIncomplete, "coordinator Git facts changed or lack a client verdict")
			})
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
		return p.groupWrite(r.Context(), scopeOf(r), "group-remove-member:"+input.GroupID, input.GroupID, input, holderOf(r), func(tx *board.Tx) (board.CoordinatorCheckpoint, error) {
			if err := p.memberUnclaimedTx(&tx.ReadTx, input.Member); err != nil {
				return board.CoordinatorCheckpoint{}, err
			}
			return tx.RemoveCoordinatorMemberFull(input)
		})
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
		return p.groupWrite(r.Context(), scopeOf(r), "group-recover:"+input.Request.GroupID, input.Request.GroupID, input, h, func(tx *board.Tx) (board.CoordinatorCheckpoint, error) {
			if err := p.ownedRecoveryReady(tx, input, h); err != nil {
				return board.CoordinatorCheckpoint{}, err
			}
			return tx.RecoverCoordinatorFull(input.Request, input.ObservedRevision)
		})
	})
}
