package server

import (
	"net/http"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

func scheduleProtocol(peer int) error {
	if peer < api.ScheduleProtocolVersion {
		return apiError(api.CodeProtocolIncompatible, "scheduled starts require protocol 14")
	}
	return nil
}

func (s *Server) authorizeSchedule(r *http.Request, req api.NewStartAuthorization) error {
	if err := scheduleProtocol(peerProtocolOf(r)); err != nil {
		return err
	}
	if s.hooks.Authorize == nil {
		return nil
	}
	scope := s.requestScope(r)
	for _, c := range req.Cards {
		scope.Task = c.TaskID
		for _, op := range []string{"move", "claim"} {
			scope.Pattern = "POST /api/v1/projects/{project}/tasks/{task}/" + op
			if err := s.hooks.Authorize(r.Context(), scope); err != nil {
				return apiError(api.CodeForbidden, requestForbidden)
			}
		}
	}
	return nil
}

func (p *project) admitSchedule(tx *board.Tx, req api.NewStartAuthorization, actor string, scope receiptScope) error {
	if req.TargetHost == "" || req.TargetClientID == "" || strings.TrimSpace(actor) == "" || req.PolicyEpoch != p.policyView().Epoch || req.PolicyRevision != p.policyView().Revision {
		return apiError(api.CodeAuthorizationRequired, "scheduled starts require a named actor, host, client and current policy")
	}
	if err := p.requireBoundForStartOrder(); err != nil {
		return err
	}
	if req.ExpectedRepository == nil || *req.ExpectedRepository != p.handoffBindingFact() {
		return apiError(api.CodeRevisionConflict, "reviewed repository binding required")
	}
	if p.bindingIsLocal() {
		if err := p.decideAllowStartHost(hostRecord{HostHeartbeat: api.HostHeartbeat{ClientID: req.TargetClientID}}); err != nil {
			return err
		}
	}
	for _, c := range req.Cards {
		if c.Role != board.HandoffRoleStandalone && scope.peerProtocol < api.FinishProtocolVersion {
			return apiError(api.CodeProtocolIncompatible, "shared schedules require protocol 15")
		}
		id, err := board.NormalizeTaskID(c.TaskID)
		if err != nil || id != c.TaskID {
			return apiError(api.CodeInvalidRequest, "noncanonical scheduled task")
		}
		snap, err := tx.Snapshot(id)
		if err != nil {
			return err
		}
		if snap.Revision != c.ExpectedRevision || board.ContractDigest(snap.Text) != c.ContractDigest {
			return apiError(api.CodeContractDrift, "scheduled revision or contract changed for "+id)
		}
		if snap.Entry.State != "backlog" && snap.Entry.State != "todo" {
			return apiError(api.CodeTaskNotTodo, "cannot schedule "+id+" in "+snap.Entry.State)
		}
		if err := board.ValidateTodoContract(snap.Entry.Kind, snap.Text); err != nil {
			return err
		}
		pins, err := board.ParseCardPins(snap.Text)
		if err != nil {
			return err
		}
		if pins.Exec.Agent != "" && req.Agent != "" && pins.Exec.Agent != req.Agent {
			return apiError(api.CodeContractDrift, "scheduled agent conflicts with card pin")
		}
		mode := board.DecisionModeOf(snap.Text)
		if !mode.Valid() || mode == board.DecisionModeAssignee && (req.Source != board.AuthorizationSourceUser || actor != board.MetadataFrom(snap.Text, board.FieldAssignee)) {
			return apiError(api.CodeAuthorizationRequired, "assignee decision required for "+id)
		}
		if board.IsRequestCard(snap.Text) {
			if _, ok := board.LastConfirmer(snap.Text); !ok || snap.Entry.State != "todo" {
				return apiError(api.CodeAuthorizationRequired, "request requires submitter confirmation for "+id)
			}
		}
		active, err := tx.ActiveAuthorizationsForTask(id)
		if err != nil {
			return err
		}
		if len(active) > 0 {
			return apiError(api.CodeHandoffConflict, "revoke the previous authorization before scheduling "+id)
		}
		if snap.Entry.State == "backlog" {
			moved, err := tx.MoveTask(id, "todo", board.MoveOptions{ExpectedRevision: &c.ExpectedRevision})
			if err != nil {
				return err
			}
			event, err := newTaskMovedEvent(p.info, api.Task{TaskID: id, Text: moved.Text, Revision: moved.Revision, State: "todo"}, "backlog", 0, "", "", "", scope.origin, actor, p.server.now())
			if err != nil {
				return err
			}
			if err := p.stageOutboxBatch(tx, []api.Event{event}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *project) bindSchedule(tx *board.Tx, auth *board.StartAuthorization, req api.NewStartAuthorization, snaps map[string]board.Snapshot) error {
	binding := p.handoffBindingFact()
	auth.Repository = &binding
	auth.Schedule = make(map[string]board.ScheduledStart, len(auth.Cards))
	for i, c := range auth.Cards {
		input := req.Cards[i]
		deps, err := tx.ScheduleDependencies(c.TaskID)
		if err != nil {
			return err
		}
		if input.Role != c.Role || input.IncomingTaskID != c.IncomingTaskID || input.OutgoingTaskID != c.OutgoingTaskID || !slices.Equal(input.Prerequisites, deps) {
			return apiError(api.CodeContractDrift, "scheduled edges changed for "+c.TaskID)
		}
		target, err := p.resolveExpectedTargetBranch(snaps[c.TaskID].Text, nil)
		if err != nil {
			return err
		}
		if target == "" && c.IntegrationTarget != "main" && c.IntegrationTarget != "develop" {
			return apiError(api.CodeContractDrift, "scheduled default target is not a mainline")
		}
		if c.Role == board.HandoffRoleStandalone && (req.Launcher == "foreground" || req.Launcher == "console") {
			return apiError(api.CodeHostLauncherUnavailable, "ordinary orders require a container launcher")
		}
		if c.Role != board.HandoffRoleStandalone {
			chain, err := board.InspectHandoffChain(&tx.ReadTx, c.TaskID, binding, target)
			if err != nil {
				return err
			}
			if chain.Frozen && (chain.Freeze.WorktreeGeneration == 0 || chain.Freeze.WorktreeClientID != auth.TargetClientID) {
				return apiError(api.CodeHeldByOther, "schedule requires the original shared host")
			}
			for _, member := range chain.Members {
				if _, ok := snaps[member]; ok {
					continue
				}
				prev, err := tx.Snapshot(member)
				if err != nil {
					return err
				}
				if !chain.Frozen || prev.Entry.State != "handed_off" && prev.Entry.State != "working" {
					return apiError(api.CodeAuthorizationRequired, "authorize the full unstarted handoff chain")
				}
			}
			if req.Launcher != "" && req.Launcher != "foreground" {
				return apiError(api.CodeHostLauncherUnavailable, "shared execution requires foreground supervision")
			}
		}
		auth.Cards[i].ExpectedRevision = input.ExpectedRevision
		auth.Cards[i].Prerequisites = deps
		auth.Schedule[c.TaskID] = board.ScheduledStart{Revision: snaps[c.TaskID].Revision, Attempt: 1}
	}
	return nil
}
