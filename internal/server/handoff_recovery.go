package server

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/handoffcontract"
)

func (p *project) requireHandoffPeerTx(r *board.ReadTx, taskID string, peerProtocol int) error {
	if peerProtocol == 0 || peerProtocol >= api.FinishProtocolVersion {
		return nil
	}
	participant, err := r.IsHandoffParticipant(taskID)
	if err != nil {
		return err
	}
	if participant {
		return apiError(api.CodeProtocolIncompatible, "handoff task "+taskID+" requires protocol "+strconv.Itoa(api.FinishProtocolVersion))
	}
	return nil
}

func orderNeedsHandoffProtocol(o api.StartOrder) bool {
	return o.StartMode == api.StartModeAutoAdvance || o.AuthorizationID != "" || o.IntentDedupeKey != "" || o.HandoffCheck != nil
}

func orderProtocols(shared, authorized, prerequisites bool) (int, int) {
	switch {
	case shared:
		return api.FinishProtocolVersion, api.FinishOrderProtocol
	case authorized:
		return api.HandoffProtocolVersion, api.HandoffStartOrderProtocol
	case prerequisites:
		return api.MinProtocolVersion, api.PrerequisiteStartOrderProtocol
	default:
		return api.MinProtocolVersion, api.MinStartOrderProtocol
	}
}

func (p *project) sharedOrderLocked(o api.StartOrder) (bool, error) {
	if o.Shared {
		return true, nil
	}
	var shared bool
	err := p.readTx(context.Background(), func(r *board.ReadTx) error {
		var err error
		shared, err = r.IsHandoffParticipant(o.TaskID)
		return err
	})
	return shared, err
}

func (p *project) orderPeerAcceptingLocked(o api.StartOrder, peerProtocol int, requireHostProto bool, clientID string) (bool, error) {
	shared, err := p.sharedOrderLocked(o)
	if err != nil {
		return false, err
	}
	if !shared && !orderNeedsHandoffProtocol(o) && o.ScheduleAttempt == 0 {
		return true, nil
	}
	minimum, orderMinimum := orderProtocols(shared, true, false)
	if o.ScheduleAttempt != 0 {
		if err := scheduleProtocol(peerProtocol); err != nil {
			return false, err
		}
		orderMinimum = max(orderMinimum, api.ScheduleOrderProtocol)
	}
	if peerProtocol > 0 && peerProtocol < minimum {
		return false, apiError(api.CodeProtocolIncompatible, "handoff start order "+o.ID+" requires protocol "+strconv.Itoa(minimum))
	}
	if requireHostProto {
		host, found := p.server.hostByClient(clientID)
		if !found || host.OrderProtocol < orderMinimum {
			return false, apiError(api.CodeHostUnsupported, "host does not support handoff start orders")
		}
		return host.Accepting, nil
	}
	return true, nil
}

func (p *project) checkHandoffRecoveryTx(r *board.ReadTx, taskID string, previous claimRecord, hasPrevious bool, reqClientID string, peerProtocol int, now time.Time) error {
	if err := p.requireHandoffPeerTx(r, taskID, peerProtocol); err != nil {
		return err
	}
	participant, err := r.IsHandoffParticipant(taskID)
	if err != nil || !participant {
		return err
	}
	defaultTarget, err := p.projectDefaultTargetBranch(previous.BranchSnapshot)
	if err != nil {
		return err
	}
	chain, err := board.InspectHandoffChain(r, taskID, p.handoffBindingFact(), defaultTarget)
	if err != nil {
		return err
	}
	if chain.Role == board.HandoffRoleStandalone {
		return nil
	}
	if !chain.Frozen || chain.Freeze == nil {
		return apiError(api.CodeHandoffInvalid, "handoff task "+taskID+" cannot be recovered without a frozen chain")
	}
	if chain.Freeze.WorktreeGeneration != 0 {
		return apiError(api.CodeHandoffConflict, "shared worktree recovery requires the original execution and local writer record")
	}
	if hasPrevious && previous.ClientID != "" && reqClientID != previous.ClientID {
		return apiError(api.CodeHeldByOther, "handoff task "+taskID+" recovery must stay on origin host "+previous.ClientID)
	}
	if chain.IncomingTaskID != "" {
		inRec, found, err := r.GetHandoffRecord(chain.IncomingTaskID)
		if err != nil {
			return err
		}
		if !found || inRec.ToTaskID != taskID {
			return apiError(api.CodeHandoffInvalid, "missing predecessor handoff record for "+taskID)
		}
		if chain.Freeze.WorktreeID != "" && inRec.WorktreeID != chain.Freeze.WorktreeID {
			return apiError(api.CodeHandoffConflict, "handoff worktree mismatch for "+taskID)
		}
		if chain.Freeze.HeadBaseCommit != "" && inRec.HeadBaseCommit != chain.Freeze.HeadBaseCommit {
			return apiError(api.CodeHandoffConflict, "handoff head_base_commit mismatch for "+taskID)
		}
		if err := validatePredecessorStopWrite(chain.IncomingTaskID, taskID, inRec, now); err != nil {
			return err
		}
		if inRec.HostClientID != reqClientID {
			return apiError(api.CodeHeldByOther, "handoff successor "+taskID+" recovery must stay on origin host "+inRec.HostClientID)
		}
	}
	return nil
}

func (p *project) checkAndBindHandoffBaselineTx(tx *board.Tx, taskID, commit string) error {
	participant, err := tx.IsHandoffParticipant(taskID)
	if err != nil || !participant {
		return err
	}
	defaultTarget, err := p.projectDefaultTargetBranch(nil)
	if err != nil {
		return err
	}
	chain, err := board.InspectHandoffChain(&tx.ReadTx, taskID, p.handoffBindingFact(), defaultTarget)
	if err != nil {
		return err
	}
	if !chain.Frozen || chain.Freeze == nil {
		return nil
	}
	if chain.Role == board.HandoffRoleHead {
		if err := checkFrozenHeadBaseCommit(chain, commit); err != nil {
			return err
		}
		if chain.Freeze.HeadBaseCommit == "" {
			return tx.UpdateChainFreezeWorktree(chain.Members, commit, "")
		}
		return nil
	}
	if chain.IncomingTaskID != "" {
		inRec, found, err := tx.GetHandoffRecord(chain.IncomingTaskID)
		if err != nil {
			return err
		}
		if found && inRec.HandoffCommit != "" && inRec.HandoffCommit != commit {
			return apiError(api.CodeHandoffConflict, "baseline commit "+commit+" conflicts with predecessor handoff_commit "+inRec.HandoffCommit)
		}
	}
	return nil
}

func (p *project) settleIntentAfterOrderOrRollbackTx(tx *board.Tx, intent board.SuccessorStartIntent, fromRollback bool, origin eventOrigin, actor string, now time.Time) (api.Event, error) {
	succSnap, err := tx.Snapshot(intent.ToTaskID)
	chainBroken := err != nil
	if !chainBroken {
		defaultTarget, dtErr := p.projectDefaultTargetBranch(nil)
		if dtErr != nil {
			return api.Event{}, dtErr
		}
		if _, cErr := board.InspectHandoffChain(&tx.ReadTx, intent.ToTaskID, p.handoffBindingFact(), defaultTarget); cErr != nil {
			chainBroken = true
		}
	}
	authStatus := handoffcontract.AuthStatusNone
	authContractMatch := false
	blockReason := ""
	if !chainBroken && intent.AuthorizationID != "" {
		auth, found, aErr := tx.GetStartAuthorization(intent.AuthorizationID)
		if aErr != nil {
			return api.Event{}, aErr
		}
		if found {
			authStatus = board.HandoffKernelAuthStatus(auth.Status)
			if auth.Status == board.AuthorizationStatusActive {
				if _, vErr := p.validateAuthorizationForTaskTx(&tx.ReadTx, intent.AuthorizationID, succSnap, intent.IntegrationTarget); vErr == nil {
					authContractMatch = true
				} else {
					blockReason = "contract_drift"
				}
			} else if auth.Status == board.AuthorizationStatusRevoked {
				blockReason = "authorization_revoked"
			}
		}
	} else if chainBroken {
		blockReason = "chain_broken"
	}

	ks := handoffcontract.State{
		PredPhase:         handoffcontract.PhaseHandedOff,
		SuccPhase:         handoffcontract.PhaseTodo,
		HandoffRecorded:   true,
		AuthStatus:        authStatus,
		AuthContractMatch: authContractMatch,
		IntentState:       board.HandoffKernelIntentState(intent.Status),
		ChainBroken:       chainBroken,
	}
	var nextKS handoffcontract.State
	var ok bool
	if fromRollback {
		ks.SuccHeld = true
		ks.SuccPhase = handoffcontract.PhaseWorking
		nextKS, ok = board.StepHandoffContract(ks, handoffcontract.RollbackSuccessor{})
	} else {
		nextKS, ok = board.StepHandoffContract(ks, handoffcontract.ReleaseOrder{})
	}
	if ok {
		switch nextKS.IntentState {
		case handoffcontract.IntentStatePending:
			intent.Status = board.IntentPending
			intent.BlockReason = ""
		case handoffcontract.IntentStateCancelled:
			intent.Status = board.IntentCancelled
			if blockReason == "" {
				blockReason = "authorization_revoked"
			}
			intent.BlockReason = blockReason
		case handoffcontract.IntentStateBlocked:
			intent.Status = board.IntentBlocked
			if blockReason == "" {
				blockReason = "contract_drift"
			}
			intent.BlockReason = blockReason
		}
	} else if blockReason != "" {
		intent.Status = board.IntentBlocked
		intent.BlockReason = blockReason
	} else {
		intent.Status = board.IntentPending
		intent.BlockReason = ""
	}
	intent.StartOrderID = ""
	if fromRollback {
		intent.ClaimGeneration = 0
	}
	intent.UpdatedAt = now
	if err := tx.PutSuccessorStartIntent(intent); err != nil {
		return api.Event{}, err
	}
	return newHandoffIntentEvent(p.info, intent, origin, actor, now)
}

func (p *project) recoverHandoffIntentsForOrdersTx(tx *board.Tx, changes orderChanges, origin eventOrigin, actor string, now time.Time) error {
	var events []api.Event
	for _, ch := range changes {
		o := ch.order
		if o.IntentDedupeKey == "" {
			continue
		}
		if o.State != api.StartOrderFailed && o.State != api.StartOrderCancelled && o.State != api.StartOrderExpired {
			continue
		}
		intent, found, err := tx.GetSuccessorStartIntent(o.IntentDedupeKey)
		if err != nil {
			return err
		}
		if !found || intent.Status != board.IntentOrdered {
			continue
		}
		if intent.StartOrderID != "" && intent.StartOrderID != o.ID {
			continue
		}
		ev, err := p.settleIntentAfterOrderOrRollbackTx(tx, intent, false, origin, actor, now)
		if err != nil {
			return err
		}
		events = append(events, ev)
	}
	if len(events) > 0 {
		return p.stageOutboxBatch(tx, events)
	}
	return nil
}

func (p *project) recoverHandoffIntentOnRollbackTx(tx *board.Tx, taskID, action string, generation uint64, origin eventOrigin, actor string, outbox *outboxCollector, now time.Time) error {
	if action != api.ExecutionRollback {
		return nil
	}
	intents, err := tx.ListSuccessorStartIntents()
	if err != nil {
		return err
	}
	for _, intent := range intents {
		if intent.ToTaskID != taskID || intent.Status != board.IntentClaimed {
			continue
		}
		if intent.ClaimGeneration != 0 && intent.ClaimGeneration != generation {
			continue
		}
		ev, err := p.settleIntentAfterOrderOrRollbackTx(tx, intent, true, origin, actor, now)
		if err != nil {
			return err
		}
		if outbox != nil {
			outbox.add(ev)
		}
	}
	return nil
}

func boundOrderFromChanges(orders orderChanges, id string) *api.StartOrder {
	if id == "" {
		return nil
	}
	for i := range orders {
		if orders[i].order.ID == id {
			cp := orders[i].order
			return &cp
		}
	}
	return nil
}

func launcherMatchesPolicy(policy, actual string) bool {
	if policy == "" {
		return true
	}
	if policy == "auto" {
		return actual != "" && actual != "foreground" && actual != "console"
	}
	return actual == policy
}

func checkBoundAutoOrderLauncher(bound *api.StartOrder, launcher string) error {
	if bound == nil || bound.Launcher == "" {
		return nil
	}
	if launcher == "" {
		return apiError(api.CodeHandoffConflict, "claim launcher is required by start order launcher "+bound.Launcher)
	}
	if !launcherMatchesPolicy(bound.Launcher, launcher) {
		return apiError(api.CodeHandoffConflict, "claim launcher "+launcher+" conflicts with start order launcher "+bound.Launcher)
	}
	return nil
}

func (p *project) checkAndStageClaimHandoffTx(tx *board.Tx, snap board.Snapshot, claim *claimRecord, req api.ClaimRequest, orders orderChanges, scope receiptScope, now time.Time) error {
	peerProtocol := scope.peerProtocol
	if err := p.requireHandoffPeerTx(&tx.ReadTx, snap.Entry.TaskID, peerProtocol); err != nil {
		return err
	}
	if !validStartMode(req.StartMode) {
		return apiError(api.CodeInvalidRequest, "invalid start_mode")
	}
	startMode := req.StartMode
	authID := req.AuthorizationID
	intentKey := req.IntentDedupeKey
	handoffCheck := req.HandoffCheck
	targetHostName := ""
	agentName := req.Owner
	launcherName := req.Launcher
	bound := boundOrderFromChanges(orders, req.StartOrderID)
	if bound != nil {
		targetHostName = bound.TargetHost
		if bound.Agent != "" && req.Owner != bound.Agent {
			return apiError(api.CodeHandoffConflict, "claim owner "+req.Owner+" conflicts with start order agent "+bound.Agent)
		}
		if bound.Launcher != "" && launcherName != "" && !launcherMatchesPolicy(bound.Launcher, launcherName) {
			return apiError(api.CodeHandoffConflict, "claim launcher "+launcherName+" conflicts with start order launcher "+bound.Launcher)
		}
		if bound.StartMode != "" {
			if startMode != "" && startMode != bound.StartMode {
				return apiError(api.CodeHandoffConflict, "start_mode conflicts with bound start order")
			}
			startMode = bound.StartMode
		}
		if bound.AuthorizationID != "" {
			if authID != "" && authID != bound.AuthorizationID {
				return apiError(api.CodeHandoffConflict, "authorization_id conflicts with bound start order")
			}
			authID = bound.AuthorizationID
		}
		if bound.IntentDedupeKey != "" {
			if intentKey != "" && intentKey != bound.IntentDedupeKey {
				return apiError(api.CodeHandoffConflict, "intent_dedupe_key conflicts with bound start order")
			}
			intentKey = bound.IntentDedupeKey
		}
		if bound.HandoffCheck != nil {
			if handoffCheck != nil && *handoffCheck != *bound.HandoffCheck {
				return apiError(api.CodeHandoffConflict, "handoff_check conflicts with bound start order")
			}
			handoffCheck = bound.HandoffCheck
		}
	} else if host, ok := p.server.hostByClient(req.ClientID); ok {
		targetHostName = host.Name
	}
	if authID != "" {
		if bound != nil && bound.ScheduleAttempt != 0 {
			if scope.clientID != req.ClientID || bound.Shared && req.Launcher != "foreground" || req.Start == nil || req.ExpectedRevision == 0 || bound.Shared != (req.SharedWorktreeID != "") || req.Rebuild != nil || req.Launcher == "" || !launcherMatchesPolicy(bound.Launcher, req.Launcher) {
				return apiError(api.CodeStartOrderRefused, "scheduled claim needs a matching versioned launch")
			}
			if err := p.checkScheduledOrderTx(&tx.ReadTx, *bound, peerProtocol, req.ClientID, false); err != nil {
				return err
			}
		} else if auth, ok, err := tx.GetStartAuthorization(authID); err != nil {
			return err
		} else if ok && auth.Schedule != nil {
			return apiError(api.CodeStartOrderRefused, "a scheduled claim requires its accepted order")
		}
	}
	if req.SharedWorktreeID != "" || req.Rebuild != nil {
		if !api.ValidIdentity(req.SharedWorktreeID) || req.Start == nil || req.ExpectedRevision == 0 || p.info.Remote == "" || board.TaskGroupFrom(snap.Text) != "" {
			return apiError(api.CodeHandoffInvalid, "shared worktree requires a bound repository and a versioned handoff launch")
		}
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
	if bound != nil && (orderNeedsHandoffProtocol(*bound) || chain.Role != board.HandoffRoleStandalone) {
		host, found := p.server.hostByClient(req.ClientID)
		_, required := orderProtocols(chain.Role != board.HandoffRoleStandalone, true, false)
		if !found || host.OrderProtocol < required {
			return apiError(api.CodeHostUnsupported, "host does not support handoff start orders")
		}
	}
	if chain.Role == board.HandoffRoleStandalone {
		if req.SharedWorktreeID != "" {
			return apiError(api.CodeHandoffInvalid, "standalone task cannot share a worktree")
		}
		if startMode == api.StartModeManual && (authID != "" || intentKey != "") {
			return apiError(api.CodeHandoffConflict, "manual start mode cannot carry authorization_id or intent_dedupe_key")
		}
		if startMode == api.StartModeAutoAdvance || authID != "" {
			auth, err := p.validateAuthorizationForTaskTx(&tx.ReadTx, authID, snap, chain.IntegrationTarget)
			if err != nil {
				return err
			}
			if err := checkAuthorizationExecutionMatch(auth, targetHostName, req.ClientID, agentName, launcherName); err != nil {
				return err
			}
			if err := checkBoundAutoOrderLauncher(bound, launcherName); err != nil {
				return err
			}
		}
		_, err := p.checkStandalonePrerequisitesTx(&tx.ReadTx, snap, claim.BranchSnapshot, req.PrerequisiteCheck)
		return err
	}
	if chain.Role == board.HandoffRoleHead {
		if startMode == api.StartModeManual && (authID != "" || intentKey != "") {
			return apiError(api.CodeHandoffConflict, "manual start mode cannot carry authorization_id or intent_dedupe_key")
		}
		if startMode == api.StartModeAutoAdvance || authID != "" {
			auth, err := p.validateAuthorizationForTaskTx(&tx.ReadTx, authID, snap, chain.IntegrationTarget)
			if err != nil {
				return err
			}
			if err := checkAuthorizationExecutionMatch(auth, targetHostName, req.ClientID, agentName, launcherName); err != nil {
				return err
			}
			if err := checkBoundAutoOrderLauncher(bound, launcherName); err != nil {
				return err
			}
		}
		_, baseCommit, err := p.checkChainExternalPrerequisitesTx(&tx.ReadTx, snap, chain, claim.BranchSnapshot, req.PrerequisiteCheck)
		if err != nil {
			return err
		}
		branchMode := ""
		if claim.BranchSnapshot != nil {
			branchMode = claim.BranchSnapshot.BranchMode
		}
		if err := tx.FreezeHandoffChain(chain, binding, branchMode, claim.ExecutionID, now); err != nil {
			return err
		}
		if req.SharedWorktreeID != "" {
			if chain.Frozen || req.Rebuild != nil || baseCommit == "" {
				return apiError(api.CodeHandoffConflict, "shared worktree head requires a fresh frozen base")
			}
			return bindSharedWorktree(tx, chain, req.SharedWorktreeID, baseCommit, claim.Generation, claim.ClientID)
		}
		if chain.Freeze != nil && chain.Freeze.WorktreeGeneration != 0 {
			return apiError(api.CodeHandoffConflict, "shared worktree already created")
		}
		if baseCommit != "" {
			return tx.UpdateChainFreezeWorktree(chain.Members, baseCommit, "")
		}
		return nil
	}
	var intent *board.SuccessorStartIntent
	if err := p.checkSharedClaim(&tx.ReadTx, chain, req, handoffCheck); err != nil {
		return err
	}
	if req.Rebuild != nil {
		intent, err = p.rebuildWorktree(tx, chain, req, handoffCheck, claim.Generation)
	} else {
		intent, err = p.validateSuccessorGateTx(&tx.ReadTx, snap, chain, targetHostName, req.ClientID, &agentName, &launcherName, startMode, authID, intentKey, handoffCheck, false, now)
	}
	if err != nil {
		return err
	}
	if startMode == api.StartModeAutoAdvance || authID != "" || intentKey != "" {
		if err := checkBoundAutoOrderLauncher(bound, launcherName); err != nil {
			return err
		}
	}
	if chain.Frozen && chain.Freeze != nil {
		if headClaim, ok, err := p.readClaimTx(&tx.ReadTx, chain.HeadTaskID); err != nil {
			return err
		} else if ok && headClaim.BranchSnapshot != nil {
			cp := *headClaim.BranchSnapshot
			if chain.Freeze.BranchMode != "" {
				cp.BranchMode = chain.Freeze.BranchMode
			}
			claim.BranchSnapshot = &cp
		} else if chain.Freeze.BranchMode != "" {
			claim.BranchSnapshot = &api.BranchSnapshot{BranchMode: chain.Freeze.BranchMode, Scope: api.BranchSnapshotTask}
		}
	}
	if req.SharedWorktreeID != "" {
		f, ok, err := tx.GetHandoffFreeze(snap.Entry.TaskID)
		if err != nil {
			return err
		}
		if !ok {
			return tailRefusal()
		}
		f.StartedAt = now
		if err := tx.PutHandoffFreeze(f); err != nil {
			return err
		}
	}
	if intent != nil && authID == "" && (startMode == api.StartModeAutoAdvance || intentKey != "") {
		if a, found, err := tx.GetStartAuthorization(intent.AuthorizationID); err != nil {
			return err
		} else if found && a.Schedule != nil {
			return apiError(api.CodeStartOrderRefused, "a scheduled successor requires its accepted order")
		}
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

func (p *project) checkStartOrderHandoffTx(r *board.ReadTx, snap board.Snapshot, host hostRecord, req *api.NewStartOrder) (*board.SuccessorStartIntent, bool, bool, error) {
	if !validStartMode(req.StartMode) {
		return nil, false, false, apiError(api.CodeInvalidRequest, "invalid start_mode")
	}
	if req.StartMode == api.StartModeManual && (req.AuthorizationID != "" || req.IntentDedupeKey != "") {
		return nil, false, false, apiError(api.CodeHandoffConflict, "manual start mode cannot carry authorization_id or intent_dedupe_key")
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
			resolveOrderAuthExecutionParams(auth, &req.Agent, &req.Launcher)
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
			resolveOrderAuthExecutionParams(auth, &req.Agent, &req.Launcher)
			if err := checkAuthorizationExecutionMatch(auth, host.Name, host.ClientID, req.Agent, req.Launcher); err != nil {
				return nil, false, true, err
			}
		}
		hasDeliveryPrereqs, _, err := p.checkChainExternalPrerequisitesTx(r, snap, chain, nil, req.PrerequisiteCheck)
		return nil, hasDeliveryPrereqs, true, err
	}
	intent, err := p.validateSuccessorGateTx(r, snap, chain, host.Name, host.ClientID, &req.Agent, &req.Launcher, req.StartMode, req.AuthorizationID, req.IntentDedupeKey, req.HandoffCheck, true, p.server.now())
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
