package server

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/handoffcontract"
)

func validAuthorizationScope(scope string) bool {
	return scope == board.AuthorizationScopeSingleCard ||
		scope == board.AuthorizationScopeChain ||
		scope == board.AuthorizationScopeTaskSet
}

func validAuthorizationSource(source string) bool {
	return source == board.AuthorizationSourceUser || source == board.AuthorizationSourceLeader
}

func validStartMode(mode string) bool {
	return mode == "" || mode == api.StartModeManual || mode == api.StartModeAutoAdvance
}

func (p *project) listStartAuthorizations(ctx context.Context, taskFilter, statusFilter string) (api.StartAuthorizationList, error) {
	var out []board.StartAuthorization
	err := p.readTx(ctx, func(r *board.ReadTx) error {
		all, err := r.ListStartAuthorizations()
		if err != nil {
			return err
		}
		for _, auth := range all {
			if statusFilter != "" && auth.Status != statusFilter {
				continue
			}
			if taskFilter != "" {
				if _, ok := auth.BindingFor(taskFilter); !ok {
					continue
				}
			}
			out = append(out, auth)
		}
		return nil
	})
	if out == nil {
		out = []board.StartAuthorization{}
	}
	return api.StartAuthorizationList{Authorizations: out}, err
}

func (p *project) listHandoffIntents(ctx context.Context, taskFilter, statusFilter string) (api.HandoffIntentList, error) {
	var out []board.SuccessorStartIntent
	err := p.readTx(ctx, func(r *board.ReadTx) error {
		all, err := r.ListSuccessorStartIntents()
		if err != nil {
			return err
		}
		for _, intent := range all {
			if statusFilter != "" && intent.Status != statusFilter {
				continue
			}
			if taskFilter != "" && intent.ToTaskID != taskFilter && intent.FromTaskID != taskFilter {
				continue
			}
			out = append(out, intent)
		}
		return nil
	})
	if out == nil {
		out = []board.SuccessorStartIntent{}
	}
	return api.HandoffIntentList{Intents: out}, err
}

func (p *project) createStartAuthorization(scope receiptScope, req api.NewStartAuthorization, actor string) outcome {
	if !validAuthorizationScope(req.Scope) {
		return outcome{err: apiError(api.CodeInvalidRequest, "invalid start authorization scope")}
	}
	if !validAuthorizationSource(req.Source) {
		return outcome{err: apiError(api.CodeInvalidRequest, "invalid start authorization source")}
	}
	if strings.TrimSpace(req.DecisionRef) == "" {
		return outcome{err: apiError(api.CodeInvalidRequest, "start authorization requires decision_ref")}
	}
	if len(req.Cards) == 0 {
		return outcome{err: apiError(api.CodeInvalidRequest, "start authorization requires at least one card binding")}
	}
	if req.Scope == board.AuthorizationScopeSingleCard && len(req.Cards) != 1 {
		return outcome{err: apiError(api.CodeInvalidRequest, "single_card authorization must name exactly one card")}
	}
	if req.TargetHost != "" && !api.ValidHostName(req.TargetHost) {
		return outcome{err: apiError(api.CodeInvalidRequest, "invalid target_host")}
	}
	if req.TargetClientID != "" && !api.ValidIdentity(req.TargetClientID) {
		return outcome{err: apiError(api.CodeInvalidRequest, "invalid target_client_id")}
	}
	if (req.Agent != "" && !api.ValidIdentity(req.Agent)) || (req.Launcher != "" && !api.ValidIdentity(req.Launcher)) {
		return outcome{err: apiError(api.CodeInvalidRequest, "invalid agent or launcher")}
	}
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	if err := p.requireCurrentPolicy(req.PolicyRevision); err != nil {
		return outcome{err: err}
	}
	run := func() outcome {
		var created board.StartAuthorization
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			now := p.server.now()
			policy := p.policyView()
			seen := map[string]bool{}
			cards := make([]board.AuthorizedCardBinding, 0, len(req.Cards))
			snaps := make(map[string]board.Snapshot, len(req.Cards))
			targets := make(map[string]string, len(req.Cards))
			for _, c := range req.Cards {
				id, err := board.NormalizeTaskID(c.TaskID)
				if err != nil {
					return err
				}
				if seen[id] {
					return apiError(api.CodeInvalidRequest, "duplicate card "+id+" in start authorization")
				}
				seen[id] = true
				snap, err := tx.Snapshot(id)
				if err != nil {
					return err
				}
				if snap.Entry.State == "backlog" {
					return apiError(api.CodeAuthorizationRequired, "cannot authorize draft card "+id+" in backlog")
				}
				if snap.Entry.State == "done" || snap.Entry.State == "archived" || snap.Entry.State == "trash" {
					return apiError(api.CodeInvalidRequest, "cannot authorize terminal card "+id+" in "+snap.Entry.State)
				}
				if board.TaskGroupFrom(snap.Text) != "" {
					return apiError(api.CodeHandoffInvalid, "legacy group member "+id+" cannot use start authorization")
				}
				actualDigest := board.ContractDigest(snap.Text)
				if c.ContractDigest == "" || c.ContractDigest != actualDigest {
					return apiError(api.CodeContractDrift, "contract_digest mismatch for "+id)
				}
				effTarget, err := p.resolveExpectedTargetBranch(snap.Text, nil)
				if err != nil {
					return err
				}
				if c.IntegrationTarget == "" {
					return apiError(api.CodeInvalidRequest, "integration_target is required for "+id)
				}
				if effTarget != "" && c.IntegrationTarget != effTarget {
					return apiError(api.CodeContractDrift, "integration_target mismatch for "+id)
				}
				if _, ok := board.StepHandoffContract(handoffcontract.State{}, handoffcontract.GrantAuth{
					IsDraft:       snap.Entry.State == "backlog",
					ContractMatch: true,
					TargetMatch:   true,
					PolicyMatch:   true,
				}); !ok {
					return apiError(api.CodeAuthorizationRequired, "start authorization refused for "+id)
				}
				snaps[id] = snap
				targets[id] = c.IntegrationTarget
				cards = append(cards, board.AuthorizedCardBinding{
					TaskID:            id,
					ContractDigest:    actualDigest,
					IntegrationTarget: c.IntegrationTarget,
				})
			}

			if req.Scope == board.AuthorizationScopeChain {
				firstID := cards[0].TaskID
				defaultTarget, err := p.projectDefaultTargetBranch(nil)
				if err != nil {
					return err
				}
				chain, err := board.InspectHandoffChain(&tx.ReadTx, firstID, p.handoffBindingFact(), defaultTarget)
				if err != nil {
					return err
				}
				if chain.Role == board.HandoffRoleStandalone {
					return apiError(api.CodeHandoffInvalid, "handoff_chain authorization requires a handoff chain")
				}
				for _, c := range cards {
					if !slices.Contains(chain.Members, c.TaskID) {
						return apiError(api.CodeHandoffInvalid, "card "+c.TaskID+" is not a member of handoff chain "+chain.HeadTaskID)
					}
					if chain.IntegrationTarget != "" && c.IntegrationTarget != chain.IntegrationTarget {
						return apiError(api.CodeContractDrift, "integration_target mismatch in chain authorization for "+c.TaskID)
					}
				}
			}

			authID, err := newHandoffID("sa")
			if err != nil {
				return err
			}
			grantedBy := strings.TrimSpace(actor)
			if grantedBy == "" {
				grantedBy = strings.TrimSpace(req.GrantedBy)
			}
			created = board.StartAuthorization{
				SchemaVersion:  1,
				ID:             authID,
				ProjectID:      p.info.ID,
				Scope:          req.Scope,
				Source:         req.Source,
				DecisionRef:    strings.TrimSpace(req.DecisionRef),
				GrantedBy:      grantedBy,
				TargetHost:     req.TargetHost,
				TargetClientID: req.TargetClientID,
				Agent:          req.Agent,
				Launcher:       req.Launcher,
				PolicyEpoch:    policy.Epoch,
				PolicyRevision: policy.Revision,
				Cards:          cards,
				Status:         board.AuthorizationStatusActive,
				CreatedAt:      now,
				UpdatedAt:      now,
			}
			if err := tx.PutStartAuthorization(created); err != nil {
				return err
			}

			var events []api.Event
			ev, err := newStartAuthorizationEvent(p.info, api.EventTypeStartAuthorizationCreated, created, scope.origin, scope.eventActor(grantedBy), now)
			if err != nil {
				return err
			}
			events = append(events, ev)

			for _, c := range cards {
				in, err := tx.IncomingHandoffs(c.TaskID)
				if err != nil || len(in) != 1 {
					if err != nil {
						return err
					}
					continue
				}
				predID := in[0]
				predRow, predFound, err := tx.GetTaskRow(predID)
				if err != nil || !predFound || predRow.Summary.State != "handed_off" {
					if err != nil {
						return err
					}
					continue
				}
				rec, recFound, err := tx.GetHandoffRecord(predID)
				if err != nil || !recFound || rec.ToTaskID != c.TaskID {
					if err != nil {
						return err
					}
					continue
				}
				if snaps[c.TaskID].Entry.State != "todo" {
					continue
				}
				intent, replayed, err := p.ensureIntentTx(tx, rec, snaps[c.TaskID], created, c.IntegrationTarget, now)
				if err != nil {
					return err
				}
				if !replayed {
					iev, err := newHandoffIntentEvent(p.info, intent, scope.origin, scope.eventActor(grantedBy), now)
					if err != nil {
						return err
					}
					events = append(events, iev)
				}
			}

			if err := p.stageOutboxBatch(tx, events); err != nil {
				return err
			}
			return p.stageOperationReceiptStatusTx(tx, scope, "start-authorization-create", req, http.StatusCreated, created)
		})
		return result(http.StatusCreated, created, err)
	}
	return p.idempotent(scope, "start-authorization-create", req, run, func() (outcome, bool) { return outcome{}, false })
}

func (p *project) revokeStartAuthorization(scope receiptScope, authID string, req api.RevokeStartAuthorization, actor string) outcome {
	if !api.ValidIdentity(authID) {
		return outcome{err: apiError(api.CodeInvalidRequest, "invalid authorization id")}
	}
	if strings.TrimSpace(req.Reason) == "" {
		return outcome{err: apiError(api.CodeInvalidRequest, "revoking a start authorization requires reason")}
	}
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	run := func() outcome {
		var updated board.StartAuthorization
		var orders orderChanges
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			auth, found, err := tx.GetStartAuthorization(authID)
			if err != nil {
				return err
			}
			if !found {
				return apiError(api.CodeNotFound, "start authorization "+authID+" does not exist")
			}
			if auth.Status == board.AuthorizationStatusRevoked {
				updated = auth
				return p.stageOperationReceiptTx(tx, scope, "start-authorization-revoke:"+authID, req, updated)
			}
			now := p.server.now()
			revokedBy := strings.TrimSpace(actor)
			if revokedBy == "" {
				revokedBy = strings.TrimSpace(req.RevokedBy)
			}
			auth.Status = board.AuthorizationStatusRevoked
			auth.RevokedReason = strings.TrimSpace(req.Reason)
			auth.RevokedBy = revokedBy
			auth.RevokedAt = &now
			auth.UpdatedAt = now
			if err := tx.PutStartAuthorization(auth); err != nil {
				return err
			}
			updated = auth

			var events []api.Event
			ev, err := newStartAuthorizationEvent(p.info, api.EventTypeStartAuthorizationRevoked, auth, scope.origin, scope.eventActor(revokedBy), now)
			if err != nil {
				return err
			}
			events = append(events, ev)

			intents, err := tx.ListSuccessorStartIntents()
			if err != nil {
				return err
			}
			for _, intent := range intents {
				if intent.AuthorizationID != authID {
					continue
				}
				if intent.Status == board.IntentPending || intent.Status == board.IntentOrdered {
					intent.Status = board.IntentCancelled
					intent.BlockReason = "authorization_revoked"
					intent.UpdatedAt = now
					if err := tx.PutSuccessorStartIntent(intent); err != nil {
						return err
					}
					iev, err := newHandoffIntentEvent(p.info, intent, scope.origin, scope.eventActor(revokedBy), now)
					if err != nil {
						return err
					}
					events = append(events, iev)
				}
			}

			open, err := p.openOrdersTx(&tx.ReadTx)
			if err != nil {
				return err
			}
			for _, o := range open {
				if o.AuthorizationID != authID {
					continue
				}
				if orderCancellable(o) {
					before := o
					o.Reason = &api.OrderReason{Code: api.OrderReasonCancelled, Message: "start authorization " + authID + " revoked"}
					if stepOrder(&o, cancelOrderEvent(), 0) {
						o.UpdatedAt = now
						orders = append(orders, orderChange{prevState: before.State, order: o})
					}
				}
			}
			if err := orders.stage(tx); err != nil {
				return err
			}
			if orderEvents, err := orders.events(p.info, scope.origin, scope.eventActor(revokedBy), now); err != nil {
				return err
			} else {
				events = append(events, orderEvents...)
			}
			if err := p.stageOutboxBatch(tx, events); err != nil {
				return err
			}
			return p.stageOperationReceiptTx(tx, scope, "start-authorization-revoke:"+authID, req, updated)
		})
		if err != nil {
			return outcome{err: err}
		}
		p.orderPublished(orders)
		return outcome{status: http.StatusOK, body: updated}
	}
	return p.idempotent(scope, "start-authorization-revoke:"+authID, req, run, func() (outcome, bool) { return outcome{}, false })
}

func (p *project) ensureHandoffIntent(scope receiptScope, req api.EnsureHandoffIntentRequest, clientID string) outcome {
	fromID, err := board.NormalizeTaskID(req.FromTaskID)
	if err != nil {
		return outcome{err: err}
	}
	toID, err := board.NormalizeTaskID(req.ToTaskID)
	if err != nil {
		return outcome{err: err}
	}
	if !api.ValidIdentity(req.AuthorizationID) {
		return outcome{err: apiError(api.CodeInvalidRequest, "authorization_id must be a valid identity")}
	}
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	run := func() outcome {
		var res api.EnsureHandoffIntentResult
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			now := p.server.now()
			fromSnap, err := tx.Snapshot(fromID)
			if err != nil {
				return err
			}
			if fromSnap.Entry.State != "handed_off" {
				return apiError(api.CodeHandoffInvalid, "predecessor "+fromID+" is not in handed_off state")
			}
			rec, found, err := tx.GetHandoffRecord(fromID)
			if err != nil {
				return err
			}
			if !found || rec.ToTaskID != toID {
				return apiError(api.CodeHandoffInvalid, "no matching handoff record from "+fromID+" to "+toID)
			}
			toSnap, err := tx.Snapshot(toID)
			if err != nil {
				return err
			}
			defaultTarget, err := p.projectDefaultTargetBranch(nil)
			if err != nil {
				return err
			}
			chain, err := board.InspectHandoffChain(&tx.ReadTx, toID, p.handoffBindingFact(), defaultTarget)
			if err != nil {
				return err
			}
			auth, err := p.validateAuthorizationForTaskTx(&tx.ReadTx, req.AuthorizationID, toSnap, chain.IntegrationTarget)
			if err != nil {
				return err
			}
			intent, replayed, err := p.ensureIntentTx(tx, rec, toSnap, auth, chain.IntegrationTarget, now)
			if err != nil {
				return err
			}
			if !replayed {
				ev, err := newHandoffIntentEvent(p.info, intent, scope.origin, scope.eventActor(clientID), now)
				if err != nil {
					return err
				}
				if err := p.stageOutboxBatch(tx, []api.Event{ev}); err != nil {
					return err
				}
			}
			res = api.EnsureHandoffIntentResult{Intent: intent, Replayed: replayed}
			return p.stageOperationReceiptTx(tx, scope, "handoff-intent:"+intent.DedupeKey, req, res)
		})
		return result(http.StatusOK, res, err)
	}
	return p.idempotent(scope, "handoff-intent:"+fromID+":"+toID+":"+req.AuthorizationID, req, run, func() (outcome, bool) { return outcome{}, false })
}

func (p *project) ensureIntentTx(tx *board.Tx, rec board.HandoffRecord, succSnap board.Snapshot, auth board.StartAuthorization, integrationTarget string, now time.Time) (board.SuccessorStartIntent, bool, error) {
	dedupeKey := board.HandoffIntentDedupeKey(p.info.ID, rec.FromTaskID, rec.FromGeneration, rec.ToTaskID)
	existing, found, err := tx.GetSuccessorStartIntent(dedupeKey)
	if err != nil {
		return board.SuccessorStartIntent{}, false, err
	}
	if found {
		if existing.FromTaskID != rec.FromTaskID || existing.ToTaskID != rec.ToTaskID || existing.WorktreeID != rec.WorktreeID || existing.HandoffCommit != rec.HandoffCommit {
			return board.SuccessorStartIntent{}, false, apiError(api.CodeHandoffConflict, "existing successor start intent conflicts with handoff record")
		}
		currentDigest := board.ContractDigest(succSnap.Text)
		rebindable := existing.Status == board.IntentCancelled ||
			((existing.Status == board.IntentPending || existing.Status == board.IntentBlocked) &&
				(existing.ContractDigest != currentDigest || (integrationTarget != "" && existing.IntegrationTarget != integrationTarget)))
		if rebindable && auth.Status == board.AuthorizationStatusActive && existing.AuthorizationID != auth.ID {
			existing.AuthorizationID = auth.ID
			existing.ContractDigest = currentDigest
			existing.IntegrationTarget = integrationTarget
			existing.Status = board.IntentPending
			existing.BlockReason = ""
			existing.UpdatedAt = now
			if err := tx.PutSuccessorStartIntent(existing); err != nil {
				return board.SuccessorStartIntent{}, false, err
			}
			return existing, false, nil
		}
		return existing, true, nil
	}
	intent := board.SuccessorStartIntent{
		SchemaVersion:     1,
		DedupeKey:         dedupeKey,
		ProjectID:         p.info.ID,
		FromTaskID:        rec.FromTaskID,
		FromGeneration:    rec.FromGeneration,
		ToTaskID:          rec.ToTaskID,
		AuthorizationID:   auth.ID,
		ContractDigest:    board.ContractDigest(succSnap.Text),
		IntegrationTarget: integrationTarget,
		HeadBaseCommit:    rec.HeadBaseCommit,
		HandoffCommit:     rec.HandoffCommit,
		WorktreeID:        rec.WorktreeID,
		HostClientID:      rec.HostClientID,
		Status:            board.IntentPending,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	if err := tx.PutSuccessorStartIntent(intent); err != nil {
		return board.SuccessorStartIntent{}, false, err
	}
	return intent, false, nil
}

func (p *project) matchingAuthorizationForSuccessorTx(r *board.ReadTx, succSnap board.Snapshot, integrationTarget string) (*board.StartAuthorization, bool, error) {
	auths, err := r.ActiveAuthorizationsForTask(succSnap.Entry.TaskID)
	if err != nil || len(auths) == 0 {
		return nil, false, err
	}
	digest := board.ContractDigest(succSnap.Text)
	for _, auth := range auths {
		if auth.ProjectID != p.info.ID || auth.Status != board.AuthorizationStatusActive {
			continue
		}
		binding, ok := auth.BindingFor(succSnap.Entry.TaskID)
		if !ok {
			continue
		}
		if binding.ContractDigest == digest && (integrationTarget == "" || binding.IntegrationTarget == integrationTarget) {
			cp := auth
			return &cp, true, nil
		}
	}
	return nil, false, nil
}

func (p *project) validateAuthorizationForTaskTx(r *board.ReadTx, authID string, snap board.Snapshot, integrationTarget string) (board.StartAuthorization, error) {
	if strings.TrimSpace(authID) == "" {
		return board.StartAuthorization{}, apiError(api.CodeAuthorizationRequired, "auto-advance requires an explicit start authorization")
	}
	auth, found, err := r.GetStartAuthorization(authID)
	if err != nil {
		return board.StartAuthorization{}, err
	}
	if !found {
		return board.StartAuthorization{}, apiError(api.CodeAuthorizationRequired, "start authorization "+authID+" does not exist")
	}
	if auth.ProjectID != p.info.ID {
		return board.StartAuthorization{}, apiError(api.CodeProjectMismatch, "start authorization belongs to another project")
	}
	if auth.Status == board.AuthorizationStatusRevoked {
		return board.StartAuthorization{}, apiError(api.CodeAuthorizationRevoked, "start authorization "+authID+" has been revoked")
	}
	if auth.Status != board.AuthorizationStatusActive {
		return board.StartAuthorization{}, apiError(api.CodeAuthorizationRequired, "start authorization "+authID+" is not active")
	}
	binding, ok := auth.BindingFor(snap.Entry.TaskID)
	if !ok {
		return board.StartAuthorization{}, apiError(api.CodeAuthorizationRequired, "start authorization "+authID+" does not authorize "+snap.Entry.TaskID)
	}
	actualDigest := board.ContractDigest(snap.Text)
	if binding.ContractDigest != actualDigest {
		return board.StartAuthorization{}, apiError(api.CodeContractDrift, "card "+snap.Entry.TaskID+" contract changed since authorization "+authID)
	}
	if integrationTarget != "" && binding.IntegrationTarget != integrationTarget {
		return board.StartAuthorization{}, apiError(api.CodeContractDrift, "card "+snap.Entry.TaskID+" integration target changed since authorization "+authID)
	}
	return auth, nil
}

func (p *project) checkChainExternalPrerequisitesTx(r *board.ReadTx, snap board.Snapshot, chain board.HandoffChainView, snapshot *api.BranchSnapshot, attest *api.PrerequisiteAttestation) (bool, error) {
	if len(chain.ExternalPrerequisites) == 0 {
		return false, nil
	}
	var deliveryPrereqs []string
	for _, prereqID := range chain.ExternalPrerequisites {
		prereqSnap, err := r.Snapshot(prereqID)
		if err != nil {
			return false, err
		}
		if !board.TaskSatisfiesPrerequisite(prereqSnap.Entry.State, prereqSnap.Text) {
			res := strings.TrimSpace(board.MetadataFrom(prereqSnap.Text, board.FieldResult))
			if res == "" {
				res = "-"
			}
			return false, apiError(api.CodeBoardRejected, config.Text("board.task_prerequisite_not_completed", snap.Entry.TaskID, prereqID, prereqSnap.Entry.State, res))
		}
		if p.info.Remote != "" {
			hasDelivery, err := p.prereqHasDeliveryTx(r, prereqID)
			if err != nil {
				return false, err
			}
			if hasDelivery {
				deliveryPrereqs = append(deliveryPrereqs, prereqID)
			}
		}
	}
	if len(deliveryPrereqs) == 0 {
		return false, nil
	}
	expectedTarget := chain.IntegrationTarget
	if expectedTarget == "" {
		var err error
		expectedTarget, err = p.resolveExpectedTargetBranch(snap.Text, snapshot)
		if err != nil {
			return true, err
		}
	}
	if !validPrerequisiteAttestation(attest, snap.Revision, expectedTarget, deliveryPrereqs) {
		targetLabel := expectedTarget
		if targetLabel == "" {
			targetLabel = "mainline"
		}
		return true, apiError(api.CodeBoardRejected, config.Text("board.task_prerequisite_attestation_required", snap.Entry.TaskID, targetLabel, snap.Revision))
	}
	return true, nil
}

func checkAuthorizationExecutionMatch(auth board.StartAuthorization, hostName, clientID, agent, launcher string) error {
	if auth.TargetHost != "" && hostName != "" && auth.TargetHost != hostName {
		return apiError(api.CodeForbidden, "target host does not match start authorization")
	}
	if auth.TargetClientID != "" && clientID != "" && auth.TargetClientID != clientID {
		return apiError(api.CodeForbidden, "target host client_id does not match start authorization")
	}
	if auth.Agent != "" && agent != "" && auth.Agent != agent {
		return apiError(api.CodeForbidden, "agent does not match start authorization")
	}
	if auth.Launcher != "" && launcher != "" && auth.Launcher != launcher {
		return apiError(api.CodeForbidden, "launcher does not match start authorization")
	}
	return nil
}

func (p *project) validateSuccessorGateTx(r *board.ReadTx, snap board.Snapshot, chain board.HandoffChainView, targetHostName, targetClientID, agent, launcher, startMode, authID, intentKey string, check *api.HandoffClaimCheck, requirePendingIntent bool, now time.Time) (*board.SuccessorStartIntent, error) {
	predID := chain.IncomingTaskID
	predSnap, err := r.Snapshot(predID)
	if err != nil {
		return nil, err
	}
	if predSnap.Entry.State != "handed_off" {
		return nil, apiError(api.CodeHandoffInvalid, "cannot claim "+snap.Entry.TaskID+": predecessor "+predID+" is in "+predSnap.Entry.State+", not handed_off")
	}
	rec, found, err := r.GetHandoffRecord(predID)
	if err != nil {
		return nil, err
	}
	if !found || rec.ToTaskID != snap.Entry.TaskID {
		return nil, apiError(api.CodeHandoffInvalid, "cannot claim "+snap.Entry.TaskID+": missing valid handoff record from "+predID)
	}
	if chain.Freeze != nil {
		if chain.Freeze.WorktreeID != "" && rec.WorktreeID != chain.Freeze.WorktreeID {
			return nil, apiError(api.CodeHandoffConflict, "handoff worktree mismatch for "+snap.Entry.TaskID)
		}
		if chain.Freeze.HeadBaseCommit != "" && rec.HeadBaseCommit != chain.Freeze.HeadBaseCommit {
			return nil, apiError(api.CodeHandoffConflict, "handoff head_base_commit mismatch for "+snap.Entry.TaskID)
		}
	}
	if rec.StopWrite == nil {
		return nil, apiError(api.CodeStopWriteRequired, "cannot claim "+snap.Entry.TaskID+": predecessor "+predID+" lacks origin-host stop-write confirmation")
	}
	if rec.StopWrite.HostClientID != rec.HostClientID ||
		rec.StopWrite.WorktreeID != rec.WorktreeID ||
		rec.StopWrite.HandoffCommit != rec.HandoffCommit ||
		rec.StopWrite.FromGeneration != rec.FromGeneration {
		return nil, apiError(api.CodeHandoffConflict, "stop-write confirmation does not match handoff record for "+predID)
	}
	if !now.Before(rec.StopWrite.ExpiresAt) {
		return nil, apiError(api.CodeStopWriteExpired, "origin-host stop-write confirmation for "+predID+" has expired")
	}
	sameHost := targetClientID == rec.HostClientID
	if !sameHost {
		return nil, apiError(api.CodeHeldByOther, "successor "+snap.Entry.TaskID+" must be claimed on origin host "+rec.HostClientID)
	}
	if check != nil {
		if check.FromTaskID != rec.FromTaskID ||
			check.FromGeneration != rec.FromGeneration ||
			check.HandoffCommit != rec.HandoffCommit ||
			check.WorktreeID != rec.WorktreeID ||
			check.ConfirmationID != rec.StopWrite.ConfirmationID {
			return nil, apiError(api.CodeHandoffConflict, "handoff_check does not match server handoff and stop-write evidence")
		}
	}

	autoAdvance := startMode == api.StartModeAutoAdvance || authID != "" || intentKey != ""
	var matchedIntent *board.SuccessorStartIntent
	ks := handoffcontract.State{
		PredPhase:          board.HandoffKernelPhase(predSnap.Entry.State),
		SuccPhase:          board.HandoffKernelPhase(snap.Entry.State),
		Frozen:             chain.Frozen,
		PredHeld:           false,
		SuccHeld:           false,
		HandoffRecorded:    true,
		HandoffGen:         rec.FromGeneration,
		StopWriteConfirmed: true,
		StopWriteFresh:     now.Before(rec.StopWrite.ExpiresAt),
		AuthStatus:         handoffcontract.AuthStatusNone,
		AuthContractMatch:  false,
		IntentState:        handoffcontract.IntentStateNone,
		ChainBroken:        false,
	}

	dedupeKey := board.HandoffIntentDedupeKey(p.info.ID, rec.FromTaskID, rec.FromGeneration, snap.Entry.TaskID)
	if intentKey != "" && intentKey != dedupeKey {
		return nil, apiError(api.CodeHandoffConflict, "intent_dedupe_key does not match predecessor handoff")
	}
	existingIntent, hasIntent, err := r.GetSuccessorStartIntent(dedupeKey)
	if err != nil {
		return nil, err
	}
	if hasIntent {
		cp := existingIntent
		matchedIntent = &cp
		ks.IntentState = board.HandoffKernelIntentState(existingIntent.Status)
	}

	if autoAdvance {
		if !hasIntent {
			return nil, apiError(api.CodeAuthorizationRequired, "auto-advance requires a durable successor start intent for "+snap.Entry.TaskID)
		}
		if authID == "" {
			authID = existingIntent.AuthorizationID
		} else if existingIntent.AuthorizationID != authID {
			return nil, apiError(api.CodeHandoffConflict, "authorization_id does not match successor start intent")
		}
		auth, err := p.validateAuthorizationForTaskTx(r, authID, snap, chain.IntegrationTarget)
		if err != nil {
			return nil, err
		}
		if err := checkAuthorizationExecutionMatch(auth, targetHostName, targetClientID, agent, launcher); err != nil {
			return nil, err
		}
		if existingIntent.ContractDigest != board.ContractDigest(snap.Text) || (chain.IntegrationTarget != "" && existingIntent.IntegrationTarget != chain.IntegrationTarget) {
			return nil, apiError(api.CodeContractDrift, "successor start intent contract drifted for "+snap.Entry.TaskID)
		}
		ks.AuthStatus = board.HandoffKernelAuthStatus(auth.Status)
		ks.AuthContractMatch = true
	}

	var accepted bool
	if requirePendingIntent {
		_, accepted = board.StepHandoffContract(ks, handoffcontract.OrderSuccessor{SameHost: sameHost, AutoAdvance: autoAdvance})
	} else {
		_, accepted = board.StepHandoffContract(ks, handoffcontract.ClaimSuccessor{SameHost: sameHost, AutoAdvance: autoAdvance})
	}
	if !accepted {
		if autoAdvance {
			return nil, apiError(api.CodeAuthorizationRequired, "auto-advance gate refused successor "+snap.Entry.TaskID)
		}
		return nil, apiError(api.CodeHandoffInvalid, "handoff contract refused successor "+snap.Entry.TaskID)
	}
	return matchedIntent, nil
}

func (p *project) checkAndStageClaimHandoffTx(tx *board.Tx, snap board.Snapshot, claim claimRecord, req api.ClaimRequest, now time.Time) error {
	if !validStartMode(req.StartMode) {
		return apiError(api.CodeInvalidRequest, "invalid start_mode")
	}
	if board.TaskGroupFrom(snap.Text) != "" {
		if board.HandoffToFrom(snap.Text) != "" {
			return apiError(api.CodeHandoffInvalid, "legacy group member "+snap.Entry.TaskID+" cannot participate in handoff")
		}
		return nil
	}
	defaultTarget, err := p.projectDefaultTargetBranch(claim.BranchSnapshot)
	if err != nil {
		return err
	}
	binding := p.handoffBindingFact()
	chain, err := board.InspectHandoffChain(&tx.ReadTx, snap.Entry.TaskID, binding, defaultTarget)
	if err != nil {
		return err
	}
	if chain.Role == board.HandoffRoleStandalone {
		if req.StartMode == api.StartModeAutoAdvance || req.AuthorizationID != "" {
			auth, err := p.validateAuthorizationForTaskTx(&tx.ReadTx, req.AuthorizationID, snap, chain.IntegrationTarget)
			if err != nil {
				return err
			}
			if err := checkAuthorizationExecutionMatch(auth, "", req.ClientID, "", ""); err != nil {
				return err
			}
		}
		_, err := p.checkStandalonePrerequisitesTx(&tx.ReadTx, snap, claim.BranchSnapshot, req.PrerequisiteCheck)
		return err
	}
	if chain.Role == board.HandoffRoleHead {
		if req.StartMode == api.StartModeAutoAdvance || req.AuthorizationID != "" {
			auth, err := p.validateAuthorizationForTaskTx(&tx.ReadTx, req.AuthorizationID, snap, chain.IntegrationTarget)
			if err != nil {
				return err
			}
			if err := checkAuthorizationExecutionMatch(auth, "", req.ClientID, "", ""); err != nil {
				return err
			}
		}
		if _, err := p.checkChainExternalPrerequisitesTx(&tx.ReadTx, snap, chain, claim.BranchSnapshot, req.PrerequisiteCheck); err != nil {
			return err
		}
		branchMode := ""
		if claim.BranchSnapshot != nil {
			branchMode = claim.BranchSnapshot.BranchMode
		}
		return tx.FreezeHandoffChain(chain, binding, branchMode, claim.ExecutionID, now)
	}
	intent, err := p.validateSuccessorGateTx(&tx.ReadTx, snap, chain, "", req.ClientID, "", "", req.StartMode, req.AuthorizationID, req.IntentDedupeKey, req.HandoffCheck, false, now)
	if err != nil {
		return err
	}
	if intent != nil && (intent.Status == board.IntentPending || intent.Status == board.IntentOrdered) {
		intent.Status = board.IntentClaimed
		intent.ClaimGeneration = claim.Generation
		if req.StartOrderID != "" {
			intent.StartOrderID = req.StartOrderID
		}
		intent.UpdatedAt = now
		if err := tx.PutSuccessorStartIntent(*intent); err != nil {
			return err
		}
	}
	return nil
}

func (p *project) checkStartOrderHandoffTx(r *board.ReadTx, snap board.Snapshot, host hostRecord, req api.NewStartOrder) (*board.SuccessorStartIntent, bool, bool, error) {
	if !validStartMode(req.StartMode) {
		return nil, false, false, apiError(api.CodeInvalidRequest, "invalid start_mode")
	}
	if board.TaskGroupFrom(snap.Text) != "" {
		return nil, false, false, nil
	}
	defaultTarget, err := p.projectDefaultTargetBranch(nil)
	if err != nil {
		return nil, false, false, err
	}
	chain, err := board.InspectHandoffChain(r, snap.Entry.TaskID, p.handoffBindingFact(), defaultTarget)
	if err != nil {
		return nil, false, false, err
	}
	if chain.Role == board.HandoffRoleStandalone {
		needsHandoffProto := req.StartMode == api.StartModeAutoAdvance || req.AuthorizationID != "" || req.IntentDedupeKey != "" || req.HandoffCheck != nil
		if req.StartMode == api.StartModeAutoAdvance || req.AuthorizationID != "" {
			auth, err := p.validateAuthorizationForTaskTx(r, req.AuthorizationID, snap, chain.IntegrationTarget)
			if err != nil {
				return nil, false, needsHandoffProto, err
			}
			if err := checkAuthorizationExecutionMatch(auth, host.Name, host.ClientID, req.Agent, req.Launcher); err != nil {
				return nil, false, needsHandoffProto, err
			}
		}
		hasDeliveryPrereqs, err := p.checkStandalonePrerequisitesTx(r, snap, nil, req.PrerequisiteCheck)
		return nil, hasDeliveryPrereqs, needsHandoffProto, err
	}
	if chain.Role == board.HandoffRoleHead {
		if req.StartMode == api.StartModeAutoAdvance || req.AuthorizationID != "" {
			auth, err := p.validateAuthorizationForTaskTx(r, req.AuthorizationID, snap, chain.IntegrationTarget)
			if err != nil {
				return nil, false, true, err
			}
			if err := checkAuthorizationExecutionMatch(auth, host.Name, host.ClientID, req.Agent, req.Launcher); err != nil {
				return nil, false, true, err
			}
		}
		hasDeliveryPrereqs, err := p.checkChainExternalPrerequisitesTx(r, snap, chain, nil, req.PrerequisiteCheck)
		return nil, hasDeliveryPrereqs, true, err
	}
	intent, err := p.validateSuccessorGateTx(r, snap, chain, host.Name, host.ClientID, req.Agent, req.Launcher, req.StartMode, req.AuthorizationID, req.IntentDedupeKey, req.HandoffCheck, true, p.server.now())
	if err != nil {
		return nil, false, true, err
	}
	return intent, false, true, nil
}

func (p *project) cancelHandoffIntentsOnTerminalTx(tx *board.Tx, taskID, targetState string, origin eventOrigin, actor string, outbox *outboxCollector, orders *orderChanges, now time.Time) error {
	if targetState != "archived" && targetState != "trash" {
		return nil
	}
	intents, err := tx.ListSuccessorStartIntents()
	if err != nil {
		return err
	}
	freeze, frozen, err := tx.GetHandoffFreeze(taskID)
	if err != nil {
		return err
	}
	cancelledKeys := map[string]bool{}
	for _, intent := range intents {
		if intent.Status != board.IntentPending && intent.Status != board.IntentOrdered {
			continue
		}
		affected := intent.ToTaskID == taskID || intent.FromTaskID == taskID
		if !affected && frozen {
			affected = slices.Contains(freeze.ChainMembers, intent.ToTaskID) || slices.Contains(freeze.ChainMembers, intent.FromTaskID)
		}
		if !affected {
			continue
		}
		intent.Status = board.IntentCancelled
		intent.BlockReason = "chain_member_" + targetState
		intent.UpdatedAt = now
		if err := tx.PutSuccessorStartIntent(intent); err != nil {
			return err
		}
		cancelledKeys[intent.DedupeKey] = true
		if outbox != nil {
			ev, err := newHandoffIntentEvent(p.info, intent, origin, actor, now)
			if err != nil {
				return err
			}
			outbox.add(ev)
		}
	}
	if len(cancelledKeys) > 0 {
		open, err := p.openOrdersTx(&tx.ReadTx)
		if err != nil {
			return err
		}
		var extra orderChanges
		for _, o := range open {
			if !cancelledKeys[o.IntentDedupeKey] || !orderCancellable(o) {
				continue
			}
			before := o
			o.Reason = &api.OrderReason{Code: api.OrderReasonCancelled, Message: "handoff chain member " + taskID + " moved to " + targetState}
			if stepOrder(&o, cancelOrderEvent(), 0) {
				o.UpdatedAt = now
				extra = append(extra, orderChange{prevState: before.State, order: o})
			}
		}
		if err := extra.stage(tx); err != nil {
			return err
		}
		if outbox != nil {
			if orderEvents, err := extra.events(p.info, origin, actor, now); err != nil {
				return err
			} else {
				outbox.add(orderEvents...)
			}
		}
		if orders != nil {
			*orders = append(*orders, extra...)
		}
	}
	return nil
}
