package server

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/server/eventstore"
)

func baseEvent(info api.Project, kind, evType, subjectKind, subjectID string, origin eventOrigin, actor string, at time.Time) api.Event {
	src := origin.source
	if src == "" {
		src = "api"
	}
	return api.Event{
		At:          at.UTC(),
		ProjectID:   info.ID,
		ProjectName: info.Name,
		Kind:        kind,
		Type:        evType,
		SubjectKind: subjectKind,
		SubjectID:   subjectID,
		Actor:       actor,
		Source:      src,
		Hop:         origin.hop,
	}
}

func bindingKindAndHost(remote string) (kind, hostID string) {
	if remote == "" {
		return "none", ""
	}
	if clientID, _, ok := api.ParseLocalRemote(remote); ok {
		return "local", clientID
	}
	return "origin", ""
}

// 1. Project & Policy (4)

func newProjectRegisteredEvent(info api.Project, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	kind, hostID := bindingKindAndHost(info.Remote)
	data, err := marshalEventData(struct {
		BindingKind string `json:"binding_kind"`
		Remote      string `json:"remote"`
		HostID      string `json:"host_id,omitempty"`
	}{
		BindingKind: kind,
		Remote:      info.Remote,
		HostID:      hostID,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventProjectChanged, api.EventTypeProjectRegistered, "project", info.ID, origin, actor, at)
	ev.Data = data
	return ev, nil
}

func newProjectReboundEvent(info api.Project, bindingRev uint64, prevRemote, nextRemote string, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	prevKind, _ := bindingKindAndHost(prevRemote)
	nextKind, nextHost := bindingKindAndHost(nextRemote)
	data, err := marshalEventData(struct {
		BindingRevision uint64 `json:"binding_revision"`
		PrevKind        string `json:"prev_kind"`
		Kind            string `json:"kind"`
		PrevRemote      string `json:"prev_remote"`
		Remote          string `json:"remote"`
		HostID          string `json:"host_id,omitempty"`
	}{
		BindingRevision: bindingRev,
		PrevKind:        prevKind,
		Kind:            nextKind,
		PrevRemote:      prevRemote,
		Remote:          nextRemote,
		HostID:          nextHost,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventProjectChanged, api.EventTypeProjectRebound, "project", info.ID, origin, actor, at)
	ev.Data = data
	return ev, nil
}

func diffPolicyFields(prevRaw, nextRaw json.RawMessage) []string {
	var prevMap, nextMap map[string]json.RawMessage
	if len(prevRaw) > 0 {
		_ = json.Unmarshal(prevRaw, &prevMap)
	}
	if len(nextRaw) > 0 {
		_ = json.Unmarshal(nextRaw, &nextMap)
	}
	keys := map[string]struct{}{}
	for k := range prevMap {
		keys[k] = struct{}{}
	}
	for k := range nextMap {
		keys[k] = struct{}{}
	}
	var changed []string
	for _, k := range slices.Sorted(maps.Keys(keys)) {
		if string(prevMap[k]) != string(nextMap[k]) {
			changed = append(changed, k)
		}
	}
	if changed == nil {
		changed = []string{}
	}
	return changed
}

func newProjectPolicyUpdatedEvent(info api.Project, prevValues json.RawMessage, next api.ProjectPolicy, origin eventOrigin, actor string) (api.Event, error) {
	data, err := marshalEventData(struct {
		PolicyEpoch    string   `json:"policy_epoch"`
		PolicyRevision uint64   `json:"policy_revision"`
		ChangedFields  []string `json:"changed_fields"`
	}{
		PolicyEpoch:    next.Epoch,
		PolicyRevision: next.Revision,
		ChangedFields:  diffPolicyFields(prevValues, next.Values),
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventProjectPolicyChanged, api.EventTypeProjectPolicyUpdated, "policy", info.ID, origin, actor, next.UpdatedAt)
	ev.Revision = next.Revision
	ev.Data = data
	return ev, nil
}

func importEventDetails(rec importRecord) (mode string, importedTasks, skippedTasks int) {
	if rec.AddedTasks > 0 || len(rec.ExistingTasks) > 0 || len(rec.SkippedConflicts) > 0 {
		return "merge", rec.AddedTasks, len(rec.SkippedConflicts)
	}
	return "replace", rec.Tasks, 0
}

func newProjectImportedEvent(info api.Project, rec importRecord, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	mode, importedTasks, skippedTasks := importEventDetails(rec)
	data, err := marshalEventData(struct {
		Mode          string `json:"mode"`
		ImportedTasks int    `json:"imported_tasks"`
		SkippedTasks  int    `json:"skipped_tasks"`
	}{
		Mode:          mode,
		ImportedTasks: importedTasks,
		SkippedTasks:  skippedTasks,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventProjectChanged, api.EventTypeProjectImported, "project", info.ID, origin, actor, at)
	ev.Data = data
	return ev, nil
}

// 2. Task Lifecycle & Card Metadata (7)

func newTaskCreatedEvent(info api.Project, snap board.Snapshot, sourceIssue string, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	summary := board.TaskSummaryOf(snap.Entry, snap.Text)
	data, err := marshalEventData(struct {
		Title       string `json:"title"`
		TaskType    string `json:"task_type"`
		Size        string `json:"size"`
		Difficulty  string `json:"difficulty,omitempty"`
		Risk        string `json:"risk,omitempty"`
		Scale       string `json:"scale,omitempty"`
		Request     bool   `json:"request,omitzero"`
		TaskGroup   string `json:"task_group,omitempty"`
		Submitter   string `json:"submitter,omitempty"`
		Assignee    string `json:"assignee,omitempty"`
		SourceIssue string `json:"source_issue,omitempty"`
	}{
		Title:       boundEventText(summary.Title, maxEventTextBytes),
		TaskType:    summary.Type,
		Size:        summary.Kind,
		Difficulty:  summary.Difficulty,
		Risk:        summary.Risk,
		Scale:       summary.Scale,
		Request:     summary.Request,
		TaskGroup:   summary.TaskGroup,
		Submitter:   summary.Submitter,
		Assignee:    summary.Assignee,
		SourceIssue: boundEventText(sourceIssue, maxEventTextBytes),
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeTaskCreated, "task", snap.Entry.TaskID, origin, actor, at)
	ev.TaskID = snap.Entry.TaskID
	ev.GroupID = summary.TaskGroup
	ev.State = snap.Entry.State
	ev.Revision = snap.Revision
	ev.Data = data
	return ev, nil
}

func newTaskMovedEvent(info api.Project, task api.Task, prevState string, generation uint64, moveResult, reason, dispatchID string, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	data, err := marshalEventData(struct {
		Result     string `json:"result,omitempty"`
		Reason     string `json:"reason,omitempty"`
		DispatchID string `json:"dispatch_id,omitempty"`
	}{
		Result:     boundEventText(moveResult, maxEventTextBytes),
		Reason:     boundEventText(reason, maxEventTextBytes),
		DispatchID: dispatchID,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeTaskMoved, "task", task.TaskID, origin, actor, at)
	ev.TaskID = task.TaskID
	ev.GroupID = board.TaskGroupFrom(task.Text)
	ev.PrevState = prevState
	ev.State = task.State
	ev.Revision = task.Revision
	ev.Generation = generation
	ev.Data = data
	return ev, nil
}

func newTaskConfirmedEvent(info api.Project, task api.Task, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeTaskConfirmed, "task", task.TaskID, origin, actor, at)
	ev.TaskID = task.TaskID
	ev.GroupID = board.TaskGroupFrom(task.Text)
	ev.PrevState = "backlog"
	ev.State = task.State
	ev.Revision = task.Revision
	ev.Data = json.RawMessage("{}")
	return ev, nil
}

func newTaskDocumentUpdatedEvent(info api.Project, taskID, groupID, state string, rev, generation uint64, path, sum string, taskGroupChanged bool, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	data, err := marshalEventData(struct {
		Path             string `json:"path"`
		Digest           string `json:"digest"`
		TaskGroupChanged bool   `json:"task_group_changed,omitzero"`
	}{
		Path:             path,
		Digest:           sum,
		TaskGroupChanged: taskGroupChanged,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeTaskDocumentUpdated, "task", taskID, origin, actor, at)
	ev.TaskID = taskID
	ev.GroupID = groupID
	ev.State = state
	ev.Revision = rev
	ev.Generation = generation
	ev.Data = data
	return ev, nil
}

func newTaskAssignedEvent(info api.Project, task api.Task, prevAssignee, assignee string, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	data, err := marshalEventData(struct {
		PrevAssignee string `json:"prev_assignee"`
		Assignee     string `json:"assignee"`
	}{
		PrevAssignee: prevAssignee,
		Assignee:     assignee,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeTaskAssigned, "task", task.TaskID, origin, actor, at)
	ev.TaskID = task.TaskID
	ev.GroupID = board.TaskGroupFrom(task.Text)
	ev.State = task.State
	ev.Revision = task.Revision
	if task.Claim != nil {
		ev.Generation = task.Claim.Generation
	}
	ev.Data = data
	return ev, nil
}

func newTaskDecisionRecordedEvent(info api.Project, snap board.Snapshot, generation uint64, rec api.DecisionRecord, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ref := ""
	if rec.Authorization != nil {
		ref = rec.Authorization.Wording
	}
	data, err := marshalEventData(struct {
		DecisionID string           `json:"decision_id"`
		Kind       api.DecisionKind `json:"kind"`
		QuestionID string           `json:"question_id,omitempty"`
		Reference  string           `json:"reference,omitempty"`
	}{
		DecisionID: rec.ID,
		Kind:       rec.Kind,
		Reference:  boundEventText(ref, maxEventTextBytes),
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeTaskDecisionRecorded, "decision", rec.ID, origin, actor, at)
	ev.TaskID = snap.Entry.TaskID
	ev.GroupID = board.TaskGroupFrom(snap.Text)
	ev.State = snap.Entry.State
	ev.Revision = snap.Revision
	ev.Generation = generation
	ev.Data = data
	return ev, nil
}

func newTaskDecisionModeChangedEvent(info api.Project, snap board.Snapshot, generation uint64, prevMode, mode api.DecisionMode, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	data, err := marshalEventData(struct {
		PrevMode api.DecisionMode `json:"prev_mode"`
		Mode     api.DecisionMode `json:"mode"`
	}{
		PrevMode: prevMode,
		Mode:     mode,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeTaskDecisionModeChanged, "task", snap.Entry.TaskID, origin, actor, at)
	ev.TaskID = snap.Entry.TaskID
	ev.GroupID = board.TaskGroupFrom(snap.Text)
	ev.State = snap.Entry.State
	ev.Revision = snap.Revision
	ev.Generation = generation
	ev.Data = data
	return ev, nil
}

// 3. Claim & Execution Lifecycle (6)

func newClaimAcquiredEvent(info api.Project, task api.Task, r claimRecord, launcher string, policyRev uint64, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	data, err := marshalEventData(struct {
		Owner          string `json:"owner"`
		ClientID       string `json:"client_id"`
		ExecutionID    string `json:"execution_id"`
		Launcher       string `json:"launcher,omitempty"`
		PolicyRevision uint64 `json:"policy_revision,omitzero"`
	}{
		Owner:          r.Owner,
		ClientID:       r.ClientID,
		ExecutionID:    r.ExecutionID,
		Launcher:       launcher,
		PolicyRevision: policyRev,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventClaimChanged, api.EventTypeClaimAcquired, "claim", r.TaskID, origin, actor, at)
	ev.TaskID = r.TaskID
	ev.GroupID = board.TaskGroupFrom(task.Text)
	ev.PrevState = "todo"
	ev.State = task.State
	ev.Revision = task.Revision
	ev.Generation = r.Generation
	ev.Data = data
	return ev, nil
}

func newClaimTakenOverEvent(info api.Project, task api.Task, mode string, prev, next claimRecord, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	data, err := marshalEventData(struct {
		Mode           string `json:"mode"`
		PrevGeneration uint64 `json:"prev_generation"`
		PrevOwner      string `json:"prev_owner,omitempty"`
		Owner          string `json:"owner"`
		ClientID       string `json:"client_id"`
		ExecutionID    string `json:"execution_id"`
	}{
		Mode:           mode,
		PrevGeneration: prev.Generation,
		PrevOwner:      prev.Owner,
		Owner:          next.Owner,
		ClientID:       next.ClientID,
		ExecutionID:    next.ExecutionID,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventClaimChanged, api.EventTypeClaimTakenOver, "claim", next.TaskID, origin, actor, at)
	ev.TaskID = next.TaskID
	ev.GroupID = board.TaskGroupFrom(task.Text)
	ev.State = task.State
	ev.Revision = task.Revision
	ev.Generation = next.Generation
	ev.Data = data
	return ev, nil
}

func newClaimConfirmedEvent(info api.Project, task api.Task, action string, claim claimRecord, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	data, err := marshalEventData(struct {
		Action      string `json:"action"`
		ExecutionID string `json:"execution_id"`
		Session     string `json:"session,omitempty"`
		Window      string `json:"window,omitempty"`
	}{
		Action:      action,
		ExecutionID: claim.ExecutionID,
		Session:     board.MetadataFrom(task.Text, board.FieldSession),
		Window:      board.MetadataFrom(task.Text, board.FieldWindow),
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventClaimChanged, api.EventTypeClaimConfirmed, "claim", claim.TaskID, origin, actor, at)
	ev.TaskID = claim.TaskID
	ev.GroupID = board.TaskGroupFrom(task.Text)
	ev.State = task.State
	ev.Revision = task.Revision
	ev.Generation = claim.Generation
	ev.Data = data
	return ev, nil
}

func newClaimReleasedEvent(info api.Project, taskID, groupID, prevState, state string, rev uint64, claim claimRecord, reason string, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	data, err := marshalEventData(struct {
		Reason      string `json:"reason,omitempty"`
		ExecutionID string `json:"execution_id"`
	}{
		Reason:      boundEventText(reason, maxEventTextBytes),
		ExecutionID: claim.ExecutionID,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventClaimChanged, api.EventTypeClaimReleased, "claim", taskID, origin, actor, at)
	ev.TaskID = taskID
	ev.GroupID = groupID
	ev.PrevState = prevState
	ev.State = state
	ev.Revision = rev
	ev.Generation = claim.Generation
	ev.Data = data
	return ev, nil
}

func newClaimUpdatedEvent(info api.Project, task api.Task, action string, claim claimRecord, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	data, err := marshalEventData(struct {
		Action      string `json:"action"`
		ExecutionID string `json:"execution_id"`
	}{
		Action:      action,
		ExecutionID: claim.ExecutionID,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventClaimChanged, api.EventTypeClaimUpdated, "claim", claim.TaskID, origin, actor, at)
	ev.TaskID = claim.TaskID
	ev.GroupID = board.TaskGroupFrom(task.Text)
	ev.State = task.State
	ev.Revision = task.Revision
	ev.Generation = claim.Generation
	ev.Data = data
	return ev, nil
}

func observationChanged(prev *api.AgentObservation, next api.AgentObservation) bool {
	if prev == nil {
		return true
	}
	return prev.Status != next.Status || prev.RuntimeState != next.RuntimeState || prev.Reason != next.Reason
}

func newClaimObservationChangedEvent(info api.Project, taskID, groupID string, generation uint64, prev *api.AgentObservation, next api.AgentObservation, origin eventOrigin, actor string, at time.Time) (api.Event, bool, error) {
	if !observationChanged(prev, next) {
		return api.Event{}, false, nil
	}
	var prevStatus, prevRuntime string
	if prev != nil {
		prevStatus, prevRuntime = prev.Status, prev.RuntimeState
	}
	data, err := marshalEventData(struct {
		PrevStatus       string `json:"prev_status"`
		Status           string `json:"status"`
		PrevRuntimeState string `json:"prev_runtime_state"`
		RuntimeState     string `json:"runtime_state"`
		Reason           string `json:"reason,omitempty"`
	}{
		PrevStatus:       prevStatus,
		Status:           next.Status,
		PrevRuntimeState: prevRuntime,
		RuntimeState:     next.RuntimeState,
		Reason:           boundEventText(next.Reason, maxEventTextBytes),
	})
	if err != nil {
		return api.Event{}, false, err
	}
	ev := baseEvent(info, api.EventClaimChanged, api.EventTypeClaimObservationChanged, "claim", taskID, origin, actor, at)
	ev.TaskID = taskID
	ev.GroupID = groupID
	ev.Generation = generation
	ev.Data = data
	return ev, true, nil
}

// 4. Collaboration Requests & Dispatches (4)

func newRequestCreatedEvent(info api.Project, req api.CollabRequest, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	var dispatchID, expiresAt string
	if req.Dispatch != nil {
		dispatchID = req.Dispatch.ID
		if !req.Dispatch.ConfirmBy.IsZero() {
			expiresAt = req.Dispatch.ConfirmBy.UTC().Format(time.RFC3339Nano)
		}
	}
	data, err := marshalEventData(struct {
		Kind       string `json:"kind"`
		DispatchID string `json:"dispatch_id,omitempty"`
		ExpiresAt  string `json:"expires_at,omitempty"`
	}{
		Kind:       req.Kind,
		DispatchID: dispatchID,
		ExpiresAt:  expiresAt,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventRequest, api.EventTypeRequestCreated, "request", req.ID, origin, actor, at)
	ev.TaskID = req.TaskID
	ev.RequestID = req.ID
	ev.Generation = req.TargetGeneration
	ev.Revision = req.Revision
	ev.State = req.Status
	ev.Data = data
	return ev, nil
}

func newRequestAnsweredEvent(info api.Project, req api.CollabRequest, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	dispatchID := ""
	if req.Dispatch != nil {
		dispatchID = req.Dispatch.ID
	}
	data, err := marshalEventData(struct {
		Status     string `json:"status"`
		DispatchID string `json:"dispatch_id,omitempty"`
	}{
		Status:     req.Status,
		DispatchID: dispatchID,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventRequest, api.EventTypeRequestAnswered, "request", req.ID, origin, actor, at)
	ev.TaskID = req.TaskID
	ev.RequestID = req.ID
	ev.Generation = req.TargetGeneration
	ev.Revision = req.Revision
	ev.State = req.Status
	ev.Data = data
	return ev, nil
}

func newRequestSupersededEvent(info api.Project, req api.CollabRequest, supersededByGen uint64, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	data, err := marshalEventData(struct {
		SupersededByGeneration uint64 `json:"superseded_by_generation"`
	}{
		SupersededByGeneration: supersededByGen,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventRequest, api.EventTypeRequestSuperseded, "request", req.ID, origin, actor, at)
	ev.TaskID = req.TaskID
	ev.RequestID = req.ID
	ev.Generation = req.TargetGeneration
	ev.Revision = req.Revision
	ev.State = req.Status
	ev.Data = data
	return ev, nil
}

func newDispatchChangedEvent(info api.Project, action, taskID string, generation uint64, d board.Dispatch, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	data, err := marshalEventData(struct {
		Action     string              `json:"action"`
		DispatchID string              `json:"dispatch_id"`
		Round      uint64              `json:"round,omitzero"`
		Phase      board.DispatchState `json:"phase"`
		Kind       string              `json:"kind,omitempty"`
	}{
		Action:     action,
		DispatchID: d.Input.ID,
		Round:      d.Authorization.Epoch,
		Phase:      d.State,
		Kind:       d.Input.Kind,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeDispatchChanged, "dispatch", d.Input.ID, origin, actor, at)
	ev.TaskID = taskID
	ev.Generation = generation
	ev.Revision = d.Revision
	ev.State = string(d.State)
	ev.Data = data
	return ev, nil
}

func (p *project) moveOutboxDecorator(outbox *outboxCollector, orders orderChanges, scope receiptScope, actor string) func(*board.Transaction, *api.Task) error {
	stageOrders := p.orderDecorator(orders, outbox, scope.origin, actor)
	return func(tx *board.Transaction, task *api.Task) error {
		if err := stageOrders(tx, task); err != nil {
			return err
		}
		return outbox.stage(p, tx)
	}
}

func (p *project) stageNewTaskEvent(tx *board.Transaction, snap board.Snapshot, scope receiptScope, submitter string, now time.Time) error {
	ev, err := newTaskCreatedEvent(p.info, snap, "", scope.origin, scope.eventActor(submitter), now)
	if err != nil {
		return err
	}
	return p.stageOutboxBatch(tx, []api.Event{ev})
}

func (p *project) stagePutDocEvent(tx *board.Transaction, task *api.Task, prevGroup string, generation uint64, doc api.Document, scope receiptScope, owner, clientID string) error {
	nextGroup := board.TaskGroupFrom(task.Text)
	ev, err := newTaskDocumentUpdatedEvent(p.info, task.TaskID, nextGroup, task.State, task.Revision, generation, doc.Path, doc.SHA256, doc.Path == "spec.md" && prevGroup != nextGroup, scope.origin, scope.eventActor(cmp.Or(owner, validClientID(clientID))), p.server.now())
	if err != nil {
		return err
	}
	return p.stageOutboxBatch(tx, []api.Event{ev})
}

func (p *project) collectMoveEvents(outbox *outboxCollector, task *api.Task, from string, req api.Move, claimed bool, claim claimRecord, stagedDispatch *board.Dispatch, scope receiptScope, actor string) error {
	now := p.server.now()
	ev, err := newTaskMovedEvent(p.info, *task, from, claim.Generation, req.Result, req.Reason, req.Authorization.DispatchID, scope.origin, actor, now)
	if err != nil {
		return err
	}
	outbox.add(ev)
	if claimed && !claimedState(req.State) {
		relEv, err := newClaimReleasedEvent(p.info, task.TaskID, board.TaskGroupFrom(task.Text), from, task.State, task.Revision, claim, "move:"+req.State, scope.origin, actor, now)
		if err != nil {
			return err
		}
		outbox.add(relEv)
	}
	if stagedDispatch != nil {
		action := "complete"
		if req.State == "working" {
			action = "accept"
		}
		dispEv, err := newDispatchChangedEvent(p.info, action, task.TaskID, claim.Generation, *stagedDispatch, scope.origin, actor, now)
		if err != nil {
			return err
		}
		outbox.add(dispEv)
	}
	return nil
}

func (p *project) stageClaimOutbox(tx *board.Transaction, task *api.Task, r claimRecord, start *api.StartInput, scope receiptScope, actor string, now time.Time, outbox *outboxCollector) error {
	launcher := ""
	if start != nil {
		launcher = cmp.Or(start.Window, "start")
	}
	ev, err := newClaimAcquiredEvent(p.info, *task, r, launcher, p.policyView().Revision, scope.origin, actor, now)
	if err != nil {
		return err
	}
	outbox.add(ev)
	return outbox.stage(p, tx)
}

func (p *project) emitLegacyActivatedClaim(r claimRecord, now time.Time) {
	if p.server.events == nil {
		return
	}
	if t, err := p.show(r.TaskID); err == nil {
		if ev, evErr := newClaimAcquiredEvent(p.info, t, r, "", p.policyView().Revision, serverEventOrigin, r.Owner, now); evErr == nil {
			_, _ = p.server.events.appendBatch(p.server.shutdown, []eventstore.Record{{
				OutboxID: p.info.ID + ":activate:" + r.TaskID + ":" + strconv.FormatUint(r.Generation, 10),
				Event:    ev,
			}})
		}
	}
}

func (p *project) stageTakeoverOutbox(tx *board.Transaction, task *api.Task, prev, next claimRecord, scope receiptScope, actor string, now time.Time, outbox *outboxCollector) error {
	ev, err := newClaimTakenOverEvent(p.info, *task, "takeover", prev, next, scope.origin, actor, now)
	if err != nil {
		return err
	}
	outbox.add(ev)
	return outbox.stage(p, tx)
}

func (p *project) stageReclaimOutbox(tx *board.Transaction, task *api.Task, prev, next claimRecord, decision string, scope receiptScope, actor string, now time.Time, outbox *outboxCollector) error {
	if err := p.stageSupersedeRequestsWithOutbox(tx, next.TaskID, next.Generation, scope.origin, actor, outbox); err != nil {
		return err
	}
	claimEv, err := newClaimTakenOverEvent(p.info, *task, "reclaim", prev, next, scope.origin, actor, now)
	if err != nil {
		return err
	}
	moveEv, err := newTaskMovedEvent(p.info, *task, "review", next.Generation, "", decision, "", scope.origin, actor, now)
	if err != nil {
		return err
	}
	outbox.add(claimEv, moveEv)
	return outbox.stage(p, tx)
}
