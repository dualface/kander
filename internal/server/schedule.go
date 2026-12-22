package server

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/handoffcontract"
	"github.com/dualface/kander/v2/internal/statemachine/startorder"
)

func (p *project) scheduleEvent(tx *board.Tx, auth *board.StartAuthorization, id string, start board.ScheduledStart) error {
	now := p.server.now()
	start.UpdatedAt = now
	auth.Schedule[id] = start
	auth.UpdatedAt = now
	event := baseEvent(p.info, api.EventStartAuthorizationChanged, api.EventTypeScheduledStartChanged, "start_authorization", auth.ID, serverEventOrigin, "server", now)
	event.TaskID, event.OrderID, event.State = id, start.OrderID, start.State
	ev, err := buildEvent(event, start)
	if err != nil {
		return err
	}
	return p.stageOutboxBatch(tx, []api.Event{ev})
}

func (p *project) isSchedulesIdle() bool {
	return p.scheduleState.Load()&1 != 0
}

func (p *project) markSchedulesActive() {
	for {
		cur := p.scheduleState.Load()
		next := (cur &^ 1) + 2
		if p.scheduleState.CompareAndSwap(cur, next) {
			return
		}
	}
}

func (p *project) markSchedulesIdleIf(state uint64) {
	p.scheduleState.CompareAndSwap(state, state|1)
}

func (p *project) scheduleGate(r *board.ReadTx, a board.StartAuthorization, c board.AuthorizedCardBinding, now time.Time) (string, string) {
	return p.scheduleGateWith(r, nil, a, c, now)
}

func (p *project) scheduleGateWith(r *board.ReadTx, graph *board.ScheduleGraph, a board.StartAuthorization, c board.AuthorizedCardBinding, now time.Time) (string, string) {
	if graph == nil {
		graph = r.NewScheduleGraph()
	}
	id := c.TaskID
	policy := p.policyView()
	if a.Status != board.AuthorizationStatusActive {
		return board.ScheduleBlocked, api.CodeAuthorizationRevoked
	}
	if a.PolicyRevision != policy.Revision || a.PolicyEpoch != policy.Epoch {
		return board.ScheduleBlocked, api.CodePolicyRevisionStale
	}
	if a.Repository == nil || *a.Repository != p.handoffBindingFact() {
		return board.ScheduleBlocked, "repository_changed"
	}
	snap, err := r.Snapshot(id)
	if err != nil {
		return board.ScheduleWaiting, "task_unavailable"
	}
	if snap.Entry.State != "todo" {
		return board.ScheduleBlocked, "task_" + snap.Entry.State
	}
	if snap.Revision != a.Schedule[id].Revision {
		return board.ScheduleBlocked, api.CodeContractDrift
	}
	deps, err := graph.ScheduleDependencies(id)
	if err != nil || !slices.Equal(c.Prerequisites, deps) {
		return board.ScheduleBlocked, api.CodeContractDrift
	}
	ks := handoffcontract.State{SuccPhase: board.HandoffKernelPhase(snap.Entry.State), AuthStatus: board.HandoffKernelAuthStatus(a.Status), AuthContractMatch: board.ContractDigest(snap.Text) == c.ContractDigest}
	if c.Role != board.HandoffRoleStandalone {
		chain, err := graph.InspectHandoffChain(id, *a.Repository, c.IntegrationTarget)
		if err != nil {
			return board.ScheduleBlocked, api.CodeHandoffInvalid
		}
		if chain.IntegrationTarget != c.IntegrationTarget || chain.IncomingTaskID != c.IncomingTaskID || chain.OutgoingTaskID != c.OutgoingTaskID {
			return board.ScheduleBlocked, api.CodeContractDrift
		}
		for _, m := range chain.Members {
			member, err := r.Snapshot(m)
			if err != nil {
				return board.ScheduleWaiting, "member_unavailable"
			}
			if member.Entry.State == "handed_off" || member.Entry.State == "working" {
				if !chain.Frozen || chain.Freeze.WorktreeClientID != a.TargetClientID {
					return board.ScheduleBlocked, api.CodeHeldByOther
				}
				continue
			}
			binding, ok := a.BindingFor(m)
			if !ok || member.Entry.State != "todo" || member.Revision != a.Schedule[m].Revision || board.ContractDigest(member.Text) != binding.ContractDigest {
				return board.ScheduleBlocked, api.CodeContractDrift
			}
			actual, err := graph.ScheduleDependencies(m)
			if err != nil || !slices.Equal(actual, binding.Prerequisites) {
				return board.ScheduleBlocked, api.CodeContractDrift
			}
		}
		deps = chain.ExternalPrerequisites
		if c.IncomingTaskID != "" {
			pred, err := r.Snapshot(c.IncomingTaskID)
			if err != nil || pred.Entry.State != "handed_off" {
				return board.ScheduleWaiting, "awaiting_handoff"
			}
			rec, ok, err := r.GetHandoffRecord(c.IncomingTaskID)
			if err != nil || !ok || rec.ToTaskID != id || rec.HostClientID != a.TargetClientID || !rec.Stage.Valid() {
				return board.ScheduleBlocked, api.CodeHandoffConflict
			}
			intent, ok, err := r.GetSuccessorStartIntent(board.HandoffIntentDedupeKey(p.info.ID, c.IncomingTaskID, rec.FromGeneration, id))
			if err != nil || !ok || intent.AuthorizationID != a.ID {
				return board.ScheduleBlocked, "intent_mismatch"
			}
			ks.PredPhase = board.HandoffKernelPhase(pred.Entry.State)
			ks.HandoffRecorded = true
			ks.IntentState = board.HandoffKernelIntentState(intent.Status)
			if intent.Status == board.IntentOrdered {
				if a.Schedule[id].State != board.ScheduleStarting || intent.StartOrderID != a.Schedule[id].OrderID || !ks.AuthContractMatch {
					return board.ScheduleBlocked, "intent_order_mismatch"
				}
			} else if intent.Status != board.IntentPending {
				return board.ScheduleBlocked, "intent_not_pending"
			}
		}
	} else if participant, err := r.IsHandoffParticipant(id); err != nil || participant {
		return board.ScheduleBlocked, api.CodeContractDrift
	}
	if ks.IntentState != handoffcontract.IntentStateOrdered && !handoffcontract.ScheduleCheck(ks, handoffcontract.Params{}) {
		return board.ScheduleBlocked, api.CodeContractDrift
	}
	for _, dep := range deps {
		d, err := r.Snapshot(dep)
		if err != nil {
			return board.ScheduleWaiting, "dependency_unavailable"
		}
		done, err := r.PrerequisiteComplete(d)
		if err != nil {
			return board.ScheduleWaiting, "completion_unknown"
		}
		if !done {
			if d.Entry.State == "archived" || d.Entry.State == "trash" || d.Entry.State == "handed_off" {
				return board.ScheduleBlocked, "dependency_" + d.Entry.State
			}
			return board.ScheduleWaiting, "awaiting_completion"
		}
		evidence, err := p.taskIntegrationTx(r, dep)
		if err != nil || evidence.Phase != "not-applicable" && (evidence.Phase != "integrated" || !api.CommitSHA(evidence.Request.Commit)) {
			return board.ScheduleBlocked, "dependency_evidence_unknown"
		}
	}
	host, ok := p.server.hostByClient(a.TargetClientID)
	if !ok || host.Name != a.TargetHost {
		return board.ScheduleWaiting, api.CodeHostUnknown
	}
	view := hostView(host, now)
	if !view.Online {
		return board.ScheduleWaiting, api.CodeHostOffline
	}
	if view.Conflict != "" {
		return board.ScheduleWaiting, view.Conflict
	}
	if !host.Accepting || host.OrderProtocol < api.ScheduleOrderProtocol || c.Role != board.HandoffRoleStandalone && host.OrderProtocol < api.FinishOrderProtocol {
		return board.ScheduleWaiting, api.CodeHostUnsupported
	}
	project, ok := findHostProject(host.Projects, p.info.ID, p.currentName())
	if !ok {
		return board.ScheduleWaiting, api.CodeHostProjectMissing
	}
	if a.Agent != "" && !slices.Contains(project.Agents, a.Agent) {
		return board.ScheduleWaiting, api.CodeHostAgentUnavailable
	}
	if a.Launcher == "auto" && c.Role == board.HandoffRoleStandalone {
		if len(project.Launchers) == 0 {
			return board.ScheduleWaiting, api.CodeHostLauncherUnavailable
		}
	} else if a.Launcher != "" && (c.Role == board.HandoffRoleStandalone || a.Launcher != "foreground") && !slices.Contains(project.Launchers, a.Launcher) {
		return board.ScheduleWaiting, api.CodeHostLauncherUnavailable
	}
	return board.ScheduleReady, "host_check_required"
}

func findHostProject(projects []api.HostProject, projectID, projectName string) (api.HostProject, bool) {
	for _, hp := range projects {
		if hp.ProjectID != "" && hp.ProjectID == projectID {
			return hp, true
		}
	}
	for _, hp := range projects {
		if hp.ProjectID == "" && hp.Project == projectName {
			return hp, true
		}
	}
	return api.HostProject{}, false
}

func (p *project) evaluateScheduledCard(r *board.ReadTx, graph *board.ScheduleGraph, a board.StartAuthorization, c board.AuthorizedCardBinding, start board.ScheduledStart, now time.Time) (board.ScheduledStart, bool) {
	before := start
	switch {
	case start.State == board.ScheduleStarting && start.Generation != 0:
		if now.Sub(start.UpdatedAt) >= api.StartOrderAcceptWindow {
			start.Reason = "launch_unconfirmed"
		}
	case a.Status != board.AuthorizationStatusActive:
		start.State, start.Reason = board.ScheduleBlocked, api.CodeAuthorizationRevoked
	case start.State == board.ScheduleStarting:
		if state, reason := p.scheduleGateWith(r, graph, a, c, now); state == board.ScheduleBlocked {
			start.State, start.Reason = state, reason
		}
	case start.State == board.ScheduleRetry && now.Before(start.RetryAt):
		return start, false
	default:
		start.State, start.Reason = p.scheduleGateWith(r, graph, a, c, now)
		start.RetryAt = time.Time{}
	}
	return start, start != before
}

func (p *project) refreshScheduleTx(tx *board.Tx, a *board.StartAuthorization) error {
	return p.refreshScheduleTxWith(tx, tx.NewScheduleGraph(), a)
}

func (p *project) refreshScheduleTxWith(tx *board.Tx, graph *board.ScheduleGraph, a *board.StartAuthorization) error {
	now := p.server.now()
	changed := false
	for _, c := range a.Cards {
		start, ok := a.Schedule[c.TaskID]
		if !ok || start.State == board.ScheduleConfirmed || start.State == board.ScheduleBlocked {
			continue
		}
		next, updated := p.evaluateScheduledCard(&tx.ReadTx, graph, *a, c, start, now)
		if updated {
			if err := p.scheduleEvent(tx, a, c.TaskID, next); err != nil {
				return err
			}
			changed = true
		}
	}
	if changed {
		return tx.PutStartAuthorization(*a)
	}
	return nil
}

func (p *project) refreshSchedulesIf(refresh *bool) {
	if *refresh {
		p.refreshSchedules()
	}
}

func (p *project) refreshSchedules() {
	state := p.scheduleState.Load()
	if state&1 != 0 {
		return
	}
	var changedIDs []string
	otherActive := false
	err := p.readTx(context.Background(), func(r *board.ReadTx) error {
		all, err := r.ListStartAuthorizations()
		if err != nil {
			return err
		}
		graph := r.NewScheduleGraph()
		now := p.server.now()
		for i := range all {
			a := &all[i]
			if len(a.Schedule) == 0 {
				continue
			}
			authChanged := false
			authActive := false
			for _, c := range a.Cards {
				start, ok := a.Schedule[c.TaskID]
				if !ok || start.State == board.ScheduleConfirmed || start.State == board.ScheduleBlocked {
					continue
				}
				authActive = true
				if _, updated := p.evaluateScheduledCard(r, graph, *a, c, start, now); updated {
					authChanged = true
					break
				}
			}
			if !authActive {
				for _, start := range a.Schedule {
					if start.State != board.ScheduleConfirmed && start.State != board.ScheduleBlocked {
						authActive = true
						break
					}
				}
			}
			if authChanged {
				changedIDs = append(changedIDs, a.ID)
			} else if authActive {
				otherActive = true
			}
		}
		return nil
	})
	if err != nil {
		p.log().Warn("scheduled starts will be reconciled on next sweep", "error", err)
		return
	}
	if len(changedIDs) == 0 {
		if !otherActive {
			p.markSchedulesIdleIf(state)
		}
		return
	}
	if err := p.lockBoard(); err != nil {
		return
	}
	changedActive, notify := false, false
	err = func() error {
		defer p.unlockBoard()
		return p.writeTx(context.Background(), func(tx *board.Tx) error {
			graph := tx.NewScheduleGraph()
			for _, id := range changedIDs {
				a, found, err := tx.GetStartAuthorization(id)
				if err != nil {
					return err
				}
				if !found || len(a.Schedule) == 0 {
					continue
				}
				before := a.UpdatedAt
				if err := p.refreshScheduleTxWith(tx, graph, &a); err != nil {
					return err
				}
				notify = notify || !before.Equal(a.UpdatedAt)
				for _, start := range a.Schedule {
					if start.State != board.ScheduleConfirmed && start.State != board.ScheduleBlocked {
						changedActive = true
					}
				}
			}
			return nil
		})
	}()
	if err != nil {
		p.log().Warn("scheduled starts will be reconciled on next sweep", "error", err)
		return
	}
	if !otherActive && !changedActive {
		p.markSchedulesIdleIf(state)
	}
	if notify {
		p.server.hosts.notify()
	}
}

func (p *project) readyChecks(client string, shared bool) ([]api.StartCheck, error) {
	if p.isSchedulesIdle() {
		return nil, nil
	}
	var checks []api.StartCheck
	err := p.readTx(context.Background(), func(r *board.ReadTx) error {
		auths, err := r.ListStartAuthorizations()
		if err != nil {
			return err
		}
		for _, a := range auths {
			if a.Status != board.AuthorizationStatusActive || a.TargetClientID != client {
				continue
			}
			for _, c := range a.Cards {
				start := a.Schedule[c.TaskID]
				if start.State == board.ScheduleReady && (shared || c.Role == board.HandoffRoleStandalone) {
					checks = append(checks, api.StartCheck{ProjectID: a.ProjectID, TaskID: c.TaskID, AuthorizationID: a.ID, Attempt: start.Attempt})
				}
			}
		}
		return nil
	})
	return checks, err
}

func retrySchedule(start *board.ScheduledStart, code string, now time.Time) {
	start.State, start.Reason = board.ScheduleBlocked, code
	if start.Attempt >= 5 {
		return
	}
	start.State = board.ScheduleRetry
	start.RetryAt = now.Add((5 * time.Second) << (start.Attempt - 1))
	start.Attempt++
}

func (p *project) scheduleOrdersTx(tx *board.Tx, changes orderChanges) error {
	for _, change := range changes {
		o := change.order
		if o.ScheduleAttempt == 0 {
			continue
		}
		a, found, err := tx.GetStartAuthorization(o.AuthorizationID)
		if err != nil {
			return err
		}
		start, ok := a.Schedule[o.TaskID]
		if !found || !ok || start.Attempt != o.ScheduleAttempt || change.prevState != "" && start.OrderID != o.ID {
			return apiError(api.CodeStartOrderRefused, "stale scheduled order")
		}
		start.OrderID, start.Generation = o.ID, o.Generation
		start.State, start.Reason = board.ScheduleStarting, o.State
		if o.Generation != 0 {
			claim, ok, err := p.readClaimTx(&tx.ReadTx, o.TaskID)
			if err != nil {
				return err
			}
			if ok && claim.Generation == o.Generation {
				start.ExecutionID = claim.ExecutionID
			}
		}
		switch o.State {
		case api.StartOrderStarted:
			start.State, start.Reason = board.ScheduleConfirmed, ""
		case api.StartOrderFailed, api.StartOrderExpired, api.StartOrderCancelled:
			start.State, start.Reason = board.ScheduleBlocked, "order_ended"
			if o.Reason != nil {
				start.Reason = o.Reason.Code
			}
			if o.Generation > 0 && start.Reason == api.OrderReasonRolledBack && !o.Shared && a.Status == board.AuthorizationStatusActive {
				snap, err := tx.Snapshot(o.TaskID)
				if err != nil {
					return err
				}
				binding, ok := a.BindingFor(o.TaskID)
				if ok && snap.Entry.State == "todo" && board.ContractDigest(snap.Text) == binding.ContractDigest {
					start.Revision = snap.Revision
					start.ExecutionID, start.Generation = "", 0
					retrySchedule(&start, start.Reason, p.server.now())
				}
			} else if startorder.RetryUnclaimed(orderState(o, 0), startOrderParams) && start.Reason != api.OrderReasonAlreadyClaimed && a.Status == board.AuthorizationStatusActive {
				retrySchedule(&start, start.Reason, p.server.now())
			}
		}
		if err := p.scheduleEvent(tx, &a, o.TaskID, start); err != nil {
			return err
		}
		if err := tx.PutStartAuthorization(a); err != nil {
			return err
		}
	}
	return nil
}

func (p *project) reportCheckFailure(scope receiptScope, id string, req api.StartCheckFailure) outcome {
	if err := scheduleProtocol(scope.peerProtocol); err != nil {
		return outcome{err: err}
	}
	if !api.ValidIdentity(id) || !api.ValidIdentity(req.Code) || req.Attempt < 1 {
		return outcome{err: apiError(api.CodeInvalidRequest, "invalid schedule failure")}
	}
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	name := "schedule-check-failure:" + id
	return p.idempotent(scope, name, req, func() outcome {
		var start board.ScheduledStart
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			a, ok, err := tx.GetStartAuthorization(id)
			if err != nil {
				return err
			}
			start = a.Schedule[req.TaskID]
			if !ok || a.Status != board.AuthorizationStatusActive || a.TargetClientID != scope.clientID || start.State != board.ScheduleReady || start.Attempt != req.Attempt {
				return apiError(api.CodeStartOrderRefused, "stale host check")
			}
			retrySchedule(&start, req.Code, p.server.now())
			if err := p.scheduleEvent(tx, &a, req.TaskID, start); err != nil {
				return err
			}
			if err := tx.PutStartAuthorization(a); err != nil {
				return err
			}
			start = a.Schedule[req.TaskID]
			return p.stageOperationReceiptTx(tx, scope, name, req, start)
		})
		return result(http.StatusOK, start, err)
	}, func() (outcome, bool) { return outcome{}, false })
}

func (p *project) checkScheduledOrderTx(r *board.ReadTx, o api.StartOrder, peer int, client string, creating bool) error {
	if o.AuthorizationID == "" && o.ScheduleAttempt == 0 {
		return nil
	}
	a, ok, err := r.GetStartAuthorization(o.AuthorizationID)
	if err != nil {
		return err
	}
	if !ok {
		return apiError(api.CodeAuthorizationRequired, "missing schedule authorization")
	}
	if a.Schedule == nil && o.ScheduleAttempt == 0 {
		return nil
	}
	if c, ok := a.BindingFor(o.TaskID); ok && c.Role != board.HandoffRoleStandalone && peer < api.FinishProtocolVersion {
		return apiError(api.CodeProtocolIncompatible, "shared orders require protocol 15")
	}
	if err := scheduleProtocol(peer); err != nil {
		return err
	}
	c, ok := a.BindingFor(o.TaskID)
	st := a.Schedule[o.TaskID]
	if !ok || o.ScheduleAttempt <= 0 || o.ScheduleAttempt != st.Attempt || o.StartMode != api.StartModeAutoAdvance || client != a.TargetClientID || o.TargetClientID != client || o.TargetHost != a.TargetHost || o.Agent != a.Agent || o.Launcher != a.Launcher ||
		creating && st.State != board.ScheduleReady || !creating && (st.State != board.ScheduleStarting || st.OrderID != o.ID) {
		return apiError(api.CodeStartOrderRefused, "scheduled order mismatch")
	}
	if state, reason := p.scheduleGate(r, a, c, p.server.now()); state != board.ScheduleReady {
		return apiError(api.CodeStartOrderRefused, reason)
	}
	return nil
}
