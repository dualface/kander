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
	return api.Event{
		At: at.UTC(), ProjectID: info.ID, ProjectName: info.Name, Kind: kind, Type: evType,
		SubjectKind: subjectKind, SubjectID: subjectID, Actor: actor, Source: cmp.Or(origin.source, "api"), Hop: origin.hop,
	}
}

func buildEvent(ev api.Event, payload any) (api.Event, error) {
	data, err := marshalEventData(payload)
	if err != nil {
		return api.Event{}, err
	}
	ev.Data = data
	return ev, nil
}

func (p *project) stageSingleEvent(tx *board.Tx, ev api.Event, err error) error {
	if err != nil {
		return err
	}
	return p.stageOutboxBatch(tx, []api.Event{ev})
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

func newProjectRegisteredEvent(info api.Project, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	kind, hostID := bindingKindAndHost(info.Remote)
	return buildEvent(baseEvent(info, api.EventProjectChanged, api.EventTypeProjectRegistered, "project", info.ID, origin, actor, at), struct {
		BindingKind string `json:"binding_kind"`
		Remote      string `json:"remote"`
		HostID      string `json:"host_id,omitempty"`
	}{kind, info.Remote, hostID})
}

func newProjectReboundEvent(info api.Project, bindingRev uint64, prevRemote, nextRemote string, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	prevKind, _ := bindingKindAndHost(prevRemote)
	nextKind, nextHost := bindingKindAndHost(nextRemote)
	return buildEvent(baseEvent(info, api.EventProjectChanged, api.EventTypeProjectRebound, "project", info.ID, origin, actor, at), struct {
		BindingRevision uint64 `json:"binding_revision"`
		PrevKind        string `json:"prev_kind"`
		Kind            string `json:"kind"`
		PrevRemote      string `json:"prev_remote"`
		Remote          string `json:"remote"`
		HostID          string `json:"host_id,omitempty"`
	}{bindingRev, prevKind, nextKind, prevRemote, nextRemote, nextHost})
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
	changed := []string{}
	for _, k := range slices.Sorted(maps.Keys(keys)) {
		if string(prevMap[k]) != string(nextMap[k]) {
			changed = append(changed, k)
		}
	}
	return changed
}

func newProjectPolicyUpdatedEvent(info api.Project, prevValues json.RawMessage, next api.ProjectPolicy, origin eventOrigin, actor string) (api.Event, error) {
	ev := baseEvent(info, api.EventProjectPolicyChanged, api.EventTypeProjectPolicyUpdated, "policy", info.ID, origin, actor, next.UpdatedAt)
	ev.Revision = next.Revision
	return buildEvent(ev, struct {
		PolicyEpoch    string   `json:"policy_epoch"`
		PolicyRevision uint64   `json:"policy_revision"`
		ChangedFields  []string `json:"changed_fields"`
	}{next.Epoch, next.Revision, diffPolicyFields(prevValues, next.Values)})
}

func importEventDetails(rec importRecord) (mode string, importedTasks, skippedTasks int) {
	if rec.AddedTasks > 0 || len(rec.ExistingTasks) > 0 || len(rec.SkippedConflicts) > 0 {
		return "merge", rec.AddedTasks, len(rec.SkippedConflicts)
	}
	return "replace", rec.Tasks, 0
}

func newProjectImportedEvent(info api.Project, rec importRecord, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	mode, importedTasks, skippedTasks := importEventDetails(rec)
	return buildEvent(baseEvent(info, api.EventProjectChanged, api.EventTypeProjectImported, "project", info.ID, origin, actor, at), struct {
		Mode          string `json:"mode"`
		ImportedTasks int    `json:"imported_tasks"`
		SkippedTasks  int    `json:"skipped_tasks"`
	}{mode, importedTasks, skippedTasks})
}

func newTaskCreatedEvent(info api.Project, snap board.Snapshot, sourceIssue string, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	s := board.TaskSummaryOf(snap.Entry, snap.Text)
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeTaskCreated, "task", snap.Entry.TaskID, origin, actor, at)
	ev.TaskID, ev.GroupID, ev.State, ev.Revision = snap.Entry.TaskID, s.TaskGroup, snap.Entry.State, snap.Revision
	return buildEvent(ev, struct {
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
		boundEventText(s.Title, maxEventTextBytes), s.Type, s.Kind, s.Difficulty, s.Risk, s.Scale,
		s.Request, s.TaskGroup, s.Submitter, s.Assignee, boundEventText(sourceIssue, maxEventTextBytes),
	})
}

func newTaskMovedEvent(info api.Project, task api.Task, prevState string, generation uint64, moveResult, reason, dispatchID string, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeTaskMoved, "task", task.TaskID, origin, actor, at)
	ev.TaskID, ev.GroupID, ev.PrevState, ev.State, ev.Revision, ev.Generation = task.TaskID, board.TaskGroupFrom(task.Text), prevState, task.State, task.Revision, generation
	return buildEvent(ev, struct {
		Result     string `json:"result,omitempty"`
		Reason     string `json:"reason,omitempty"`
		DispatchID string `json:"dispatch_id,omitempty"`
	}{boundEventText(moveResult, maxEventTextBytes), boundEventText(reason, maxEventTextBytes), dispatchID})
}

func newTaskConfirmedEvent(info api.Project, task api.Task, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeTaskConfirmed, "task", task.TaskID, origin, actor, at)
	ev.TaskID, ev.GroupID, ev.PrevState, ev.State, ev.Revision, ev.Data = task.TaskID, board.TaskGroupFrom(task.Text), "backlog", task.State, task.Revision, json.RawMessage("{}")
	return ev, nil
}

func newTaskDocumentUpdatedEvent(info api.Project, taskID, groupID, state string, rev, generation uint64, path, sum string, taskGroupChanged bool, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeTaskDocumentUpdated, "task", taskID, origin, actor, at)
	ev.TaskID, ev.GroupID, ev.State, ev.Revision, ev.Generation = taskID, groupID, state, rev, generation
	return buildEvent(ev, struct {
		Path             string `json:"path"`
		Digest           string `json:"digest"`
		TaskGroupChanged bool   `json:"task_group_changed,omitzero"`
	}{path, sum, taskGroupChanged})
}

func newTaskAssignedEvent(info api.Project, task api.Task, prevAssignee, assignee string, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeTaskAssigned, "task", task.TaskID, origin, actor, at)
	ev.TaskID, ev.GroupID, ev.State, ev.Revision = task.TaskID, board.TaskGroupFrom(task.Text), task.State, task.Revision
	if task.Claim != nil {
		ev.Generation = task.Claim.Generation
	}
	return buildEvent(ev, struct {
		PrevAssignee string `json:"prev_assignee"`
		Assignee     string `json:"assignee"`
	}{prevAssignee, assignee})
}

func newTaskDecisionRecordedEvent(info api.Project, snap board.Snapshot, generation uint64, rec api.DecisionRecord, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ref := ""
	if rec.Authorization != nil {
		ref = rec.Authorization.Wording
	}
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeTaskDecisionRecorded, "decision", rec.ID, origin, actor, at)
	ev.TaskID, ev.GroupID, ev.State, ev.Revision, ev.Generation = snap.Entry.TaskID, board.TaskGroupFrom(snap.Text), snap.Entry.State, snap.Revision, generation
	return buildEvent(ev, struct {
		DecisionID string           `json:"decision_id"`
		Kind       api.DecisionKind `json:"kind"`
		QuestionID string           `json:"question_id,omitempty"`
		Reference  string           `json:"reference,omitempty"`
	}{rec.ID, rec.Kind, "", boundEventText(ref, maxEventTextBytes)})
}

func newTaskDecisionModeChangedEvent(info api.Project, snap board.Snapshot, generation uint64, prevMode, mode api.DecisionMode, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeTaskDecisionModeChanged, "task", snap.Entry.TaskID, origin, actor, at)
	ev.TaskID, ev.GroupID, ev.State, ev.Revision, ev.Generation = snap.Entry.TaskID, board.TaskGroupFrom(snap.Text), snap.Entry.State, snap.Revision, generation
	return buildEvent(ev, struct {
		PrevMode api.DecisionMode `json:"prev_mode"`
		Mode     api.DecisionMode `json:"mode"`
	}{prevMode, mode})
}

func claimTaskEvent(info api.Project, evType string, task api.Task, r claimRecord, origin eventOrigin, actor string, at time.Time) api.Event {
	ev := baseEvent(info, api.EventClaimChanged, evType, "claim", r.TaskID, origin, actor, at)
	ev.TaskID, ev.GroupID, ev.State, ev.Revision, ev.Generation = r.TaskID, board.TaskGroupFrom(task.Text), task.State, task.Revision, r.Generation
	return ev
}

func newClaimAcquiredEvent(info api.Project, task api.Task, r claimRecord, launcher string, policyRev uint64, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev := claimTaskEvent(info, api.EventTypeClaimAcquired, task, r, origin, actor, at)
	ev.PrevState = "todo"
	return buildEvent(ev, struct {
		Owner          string `json:"owner"`
		ClientID       string `json:"client_id"`
		ExecutionID    string `json:"execution_id"`
		Launcher       string `json:"launcher,omitempty"`
		PolicyRevision uint64 `json:"policy_revision,omitzero"`
	}{r.Owner, r.ClientID, r.ExecutionID, launcher, policyRev})
}

func newClaimTakenOverEvent(info api.Project, task api.Task, mode string, prev, next claimRecord, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	return buildEvent(claimTaskEvent(info, api.EventTypeClaimTakenOver, task, next, origin, actor, at), struct {
		Mode           string `json:"mode"`
		PrevGeneration uint64 `json:"prev_generation"`
		PrevOwner      string `json:"prev_owner,omitempty"`
		Owner          string `json:"owner"`
		ClientID       string `json:"client_id"`
		ExecutionID    string `json:"execution_id"`
	}{mode, prev.Generation, prev.Owner, next.Owner, next.ClientID, next.ExecutionID})
}

func newClaimConfirmedEvent(info api.Project, task api.Task, action string, claim claimRecord, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	return buildEvent(claimTaskEvent(info, api.EventTypeClaimConfirmed, task, claim, origin, actor, at), struct {
		Action      string `json:"action"`
		ExecutionID string `json:"execution_id"`
		Session     string `json:"session,omitempty"`
		Window      string `json:"window,omitempty"`
	}{action, claim.ExecutionID, board.MetadataFrom(task.Text, board.FieldSession), board.MetadataFrom(task.Text, board.FieldWindow)})
}

func newClaimReleasedEvent(info api.Project, taskID, groupID, prevState, state string, rev uint64, claim claimRecord, reason string, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev := baseEvent(info, api.EventClaimChanged, api.EventTypeClaimReleased, "claim", taskID, origin, actor, at)
	ev.TaskID, ev.GroupID, ev.PrevState, ev.State, ev.Revision, ev.Generation = taskID, groupID, prevState, state, rev, claim.Generation
	return buildEvent(ev, struct {
		Reason      string `json:"reason,omitempty"`
		ExecutionID string `json:"execution_id"`
	}{boundEventText(reason, maxEventTextBytes), claim.ExecutionID})
}

func newClaimUpdatedEvent(info api.Project, task api.Task, action string, claim claimRecord, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	return buildEvent(claimTaskEvent(info, api.EventTypeClaimUpdated, task, claim, origin, actor, at), struct {
		Action      string `json:"action"`
		ExecutionID string `json:"execution_id"`
	}{action, claim.ExecutionID})
}

func observationChanged(prev *api.AgentObservation, next api.AgentObservation) bool {
	return prev == nil || prev.Status != next.Status || prev.RuntimeState != next.RuntimeState || prev.Reason != next.Reason
}

func newObservationEvent(info api.Project, kind, evType, subjectKind, subjectID, taskID, groupID string, generation uint64, prev *api.AgentObservation, next api.AgentObservation, origin eventOrigin, actor string, at time.Time) (api.Event, bool, error) {
	if !observationChanged(prev, next) {
		return api.Event{}, false, nil
	}
	var prevStatus, prevRuntime string
	if prev != nil {
		prevStatus, prevRuntime = prev.Status, prev.RuntimeState
	}
	ev := baseEvent(info, kind, evType, subjectKind, subjectID, origin, actor, at)
	ev.TaskID, ev.GroupID, ev.Generation = taskID, groupID, generation
	ev, err := buildEvent(ev, struct {
		PrevStatus       string `json:"prev_status"`
		Status           string `json:"status"`
		PrevRuntimeState string `json:"prev_runtime_state"`
		RuntimeState     string `json:"runtime_state"`
		Reason           string `json:"reason,omitempty"`
	}{prevStatus, next.Status, prevRuntime, next.RuntimeState, boundEventText(next.Reason, maxEventTextBytes)})
	return ev, err == nil, err
}

func newClaimObservationChangedEvent(info api.Project, taskID, groupID string, generation uint64, prev *api.AgentObservation, next api.AgentObservation, origin eventOrigin, actor string, at time.Time) (api.Event, bool, error) {
	return newObservationEvent(info, api.EventClaimChanged, api.EventTypeClaimObservationChanged, "claim", taskID, taskID, groupID, generation, prev, next, origin, actor, at)
}

func requestEventBase(info api.Project, evType string, req api.CollabRequest, origin eventOrigin, actor string, at time.Time) api.Event {
	ev := baseEvent(info, api.EventRequest, evType, "request", req.ID, origin, actor, at)
	ev.TaskID, ev.RequestID, ev.Generation, ev.Revision, ev.State = req.TaskID, req.ID, req.TargetGeneration, req.Revision, req.Status
	return ev
}

func newRequestCreatedEvent(info api.Project, req api.CollabRequest, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	var dispatchID, expiresAt string
	if req.Dispatch != nil {
		dispatchID = req.Dispatch.ID
		if !req.Dispatch.ConfirmBy.IsZero() {
			expiresAt = req.Dispatch.ConfirmBy.UTC().Format(time.RFC3339Nano)
		}
	}
	return buildEvent(requestEventBase(info, api.EventTypeRequestCreated, req, origin, actor, at), struct {
		Kind       string `json:"kind"`
		DispatchID string `json:"dispatch_id,omitempty"`
		ExpiresAt  string `json:"expires_at,omitempty"`
	}{req.Kind, dispatchID, expiresAt})
}

func newRequestAnsweredEvent(info api.Project, req api.CollabRequest, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	dispatchID := ""
	if req.Dispatch != nil {
		dispatchID = req.Dispatch.ID
	}
	return buildEvent(requestEventBase(info, api.EventTypeRequestAnswered, req, origin, actor, at), struct {
		Status     string `json:"status"`
		DispatchID string `json:"dispatch_id,omitempty"`
	}{req.Status, dispatchID})
}

func newRequestSupersededEvent(info api.Project, req api.CollabRequest, supersededByGen uint64, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	return buildEvent(requestEventBase(info, api.EventTypeRequestSuperseded, req, origin, actor, at), struct {
		SupersededByGeneration uint64 `json:"superseded_by_generation"`
	}{supersededByGen})
}

func newDispatchChangedEvent(info api.Project, action, taskID string, generation uint64, d board.Dispatch, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeDispatchChanged, "dispatch", d.Input.ID, origin, actor, at)
	ev.TaskID, ev.Generation, ev.Revision, ev.State = taskID, generation, d.Revision, string(d.State)
	return buildEvent(ev, struct {
		Action     string              `json:"action"`
		DispatchID string              `json:"dispatch_id"`
		Round      uint64              `json:"round,omitzero"`
		Phase      board.DispatchState `json:"phase"`
		Kind       string              `json:"kind,omitempty"`
	}{action, d.Input.ID, d.Authorization.Epoch, d.State, d.Input.Kind})
}

func (p *project) moveOutboxDecorator(outbox *outboxCollector, orders orderChanges, scope receiptScope, actor string) func(*board.Tx, *api.Task) error {
	stageOrders := p.orderDecorator(orders, outbox, scope.origin, actor)
	return func(tx *board.Tx, task *api.Task) error {
		if err := stageOrders(tx, task); err != nil {
			return err
		}
		return outbox.stage(p, tx)
	}
}

func (p *project) stageNewTaskEvent(tx *board.Tx, snap board.Snapshot, scope receiptScope, submitter string, now time.Time) error {
	ev, err := newTaskCreatedEvent(p.info, snap, "", scope.origin, scope.eventActor(submitter), now)
	return p.stageSingleEvent(tx, ev, err)
}

func (p *project) stagePutDocEvent(tx *board.Tx, task *api.Task, prevGroup string, generation uint64, doc api.Document, scope receiptScope, owner, clientID string) error {
	nextGroup := board.TaskGroupFrom(task.Text)
	ev, err := newTaskDocumentUpdatedEvent(p.info, task.TaskID, nextGroup, task.State, task.Revision, generation, doc.Path, doc.SHA256, doc.Path == "spec.md" && prevGroup != nextGroup, scope.origin, scope.eventActor(cmp.Or(owner, validClientID(clientID))), p.server.now())
	return p.stageSingleEvent(tx, ev, err)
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

func (p *project) stageClaimOutbox(tx *board.Tx, task *api.Task, r claimRecord, start *api.StartInput, scope receiptScope, actor string, now time.Time, outbox *outboxCollector) error {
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

func (p *project) stageTakeoverOutbox(tx *board.Tx, task *api.Task, prev, next claimRecord, scope receiptScope, actor string, now time.Time, outbox *outboxCollector) error {
	ev, err := newClaimTakenOverEvent(p.info, *task, "takeover", prev, next, scope.origin, actor, now)
	if err != nil {
		return err
	}
	outbox.add(ev)
	return outbox.stage(p, tx)
}

func (p *project) stageReclaimOutbox(tx *board.Tx, task *api.Task, prev, next claimRecord, decision string, scope receiptScope, actor string, now time.Time, outbox *outboxCollector) error {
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
