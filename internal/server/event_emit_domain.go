package server

import (
	"cmp"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/issue"
)

type memberPayload struct {
	MemberCount        int      `json:"member_count"`
	MemberIDs          []string `json:"member_ids"`
	MemberIDsTruncated bool     `json:"member_ids_truncated,omitzero"`
}

func makeMemberPayload(ids []string) (memberPayload, []string) {
	count, limited, truncated := compactMemberIDs(ids)
	return memberPayload{MemberCount: count, MemberIDs: limited, MemberIDsTruncated: truncated}, limited
}

func applyMemberScope(ev *api.Event, groupID string, memberIDs []string) {
	ev.GroupID = groupID
	if len(memberIDs) == 1 {
		ev.TaskID = memberIDs[0]
	}
}

func newScopedMemberEvent(info api.Project, evType, subjectKind, subjectID, groupID string, memberIDs []string, generation uint64, origin eventOrigin, actor string, at time.Time) (api.Event, memberPayload) {
	mp, limited := makeMemberPayload(memberIDs)
	ev := baseEvent(info, api.EventTaskChanged, evType, subjectKind, subjectID, origin, actor, at)
	applyMemberScope(&ev, groupID, limited)
	ev.Generation = generation
	return ev, mp
}

func newDeliveryRecordedEvent(info api.Project, input api.DeliveryEvidence, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeDeliveryRecorded, "delivery", input.Commit, origin, actor, at)
	ev.TaskID, ev.Generation, ev.Revision = input.TaskID, input.Generation, input.CardRevision
	return buildEvent(ev, struct {
		Commit string `json:"commit"`
		Branch string `json:"branch"`
		Target string `json:"target"`
	}{input.Commit, boundEventText(input.Ref, maxEventTextBytes), boundEventText(input.Remote, maxEventTextBytes)})
}

func newReviewPlanUpdatedEvent(info api.Project, action, planID, batchID string, sealed bool, groupID string, memberIDs []string, generation uint64, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev, mp := newScopedMemberEvent(info, api.EventTypeReviewPlanUpdated, "review_plan", cmp.Or(planID, batchID), groupID, memberIDs, generation, origin, actor, at)
	return buildEvent(ev, struct {
		Action  string `json:"action"`
		PlanID  string `json:"plan_id,omitempty"`
		BatchID string `json:"batch_id,omitempty"`
		Sealed  bool   `json:"sealed,omitzero"`
		memberPayload
	}{action, planID, batchID, sealed, mp})
}

func newReviewRunChangedEvent(info api.Project, action, runID, role, batchID, groupID string, memberIDs []string, generation uint64, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev, mp := newScopedMemberEvent(info, api.EventTypeReviewRunChanged, "review_run", runID, groupID, memberIDs, generation, origin, actor, at)
	return buildEvent(ev, struct {
		Action  string `json:"action"`
		RunID   string `json:"run_id"`
		Role    string `json:"role,omitempty"`
		BatchID string `json:"batch_id,omitempty"`
		memberPayload
	}{action, runID, role, batchID, mp})
}

func newReviewFindingUpdatedEvent(info api.Project, action, batchID, runID, groupID string, memberIDs []string, count int, generation uint64, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev, mp := newScopedMemberEvent(info, api.EventTypeReviewFindingUpdated, "review_batch", cmp.Or(batchID, runID), groupID, memberIDs, generation, origin, actor, at)
	return buildEvent(ev, struct {
		Action  string `json:"action"`
		BatchID string `json:"batch_id,omitempty"`
		RunID   string `json:"run_id,omitempty"`
		Count   int    `json:"count"`
		memberPayload
	}{action, batchID, runID, count, mp})
}

func newReviewClosedEvent(info api.Project, planID, batchID, groupID string, memberIDs []string, generation uint64, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev, mp := newScopedMemberEvent(info, api.EventTypeReviewClosed, "review_plan", cmp.Or(planID, batchID), groupID, memberIDs, generation, origin, actor, at)
	return buildEvent(ev, struct {
		PlanID  string `json:"plan_id,omitempty"`
		BatchID string `json:"batch_id"`
		memberPayload
	}{planID, batchID, mp})
}

func integrationMemberIDs(val api.Integration) []string {
	ids := make([]string, 0, len(val.Request.Members))
	for _, m := range val.Request.Members {
		if m.TaskID != "" {
			ids = append(ids, m.TaskID)
		}
	}
	return ids
}

func integrationPrevPhase(old *integrationRecord) string {
	if old == nil {
		return ""
	}
	return old.Value.Phase
}

func integrationEventBase(info api.Project, evType, prevPhase string, val api.Integration, limited []string, origin eventOrigin, actor string, at time.Time) api.Event {
	ev := baseEvent(info, api.EventTaskChanged, evType, "integration", val.ID, origin, actor, at)
	applyMemberScope(&ev, val.Request.GroupID, limited)
	ev.Generation, ev.Revision, ev.PrevState, ev.State = val.Generation, val.Revision, prevPhase, val.Phase
	return ev
}

func newIntegrationChangedEvent(info api.Project, action, prevPhase string, val api.Integration, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	mp, limited := makeMemberPayload(integrationMemberIDs(val))
	return buildEvent(integrationEventBase(info, api.EventTypeIntegrationChanged, prevPhase, val, limited, origin, actor, at), struct {
		Action        string `json:"action"`
		IntegrationID string `json:"integration_id"`
		Target        string `json:"target"`
		memberPayload
	}{action, val.ID, val.Request.TargetRef, mp})
}

func newIntegrationConfirmedEvent(info api.Project, prevPhase string, val api.Integration, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	mp, limited := makeMemberPayload(integrationMemberIDs(val))
	return buildEvent(integrationEventBase(info, api.EventTypeIntegrationConfirmed, prevPhase, val, limited, origin, actor, at), struct {
		IntegrationID string `json:"integration_id"`
		Target        string `json:"target"`
		Commit        string `json:"commit"`
		memberPayload
	}{val.ID, val.Request.TargetRef, val.Request.Commit, mp})
}

func newIssueResultSavedEvent(info api.Project, sourceKey, anchorTask string, rev uint64, work issue.ResultWork, store issue.ResultStore, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	var outcomeStatus, decisionID string
	if rec := store.Records[work.EvidenceVersion]; rec != nil {
		outcomeStatus = rec.Status
		if len(rec.Decisions) > 0 {
			last := rec.Decisions[len(rec.Decisions)-1]
			decisionID = cmp.Or(last.UserReference, last.Decision)
		}
	}
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeIssueResultSaved, "issue", sourceKey, origin, actor, at)
	ev.TaskID, ev.Revision = anchorTask, rev
	return buildEvent(ev, struct {
		SourceKey  string `json:"source_key"`
		Outcome    string `json:"outcome,omitempty"`
		DecisionID string `json:"decision_id,omitempty"`
	}{sourceKey, outcomeStatus, boundEventText(decisionID, maxEventTextBytes)})
}

func newResidualRecordedEvent(info api.Project, taskID string, input api.ResidualRecord, itemCount int, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeResidualRecorded, "residual", taskID, origin, actor, at)
	ev.TaskID = taskID
	return buildEvent(ev, struct {
		None       bool   `json:"none,omitzero"`
		ItemCount  int    `json:"item_count"`
		WrapUp     bool   `json:"wrap_up,omitzero"`
		DispatchID string `json:"dispatch_id,omitempty"`
	}{input.None, itemCount, input.Authorization.DispatchID != "", input.Authorization.DispatchID})
}

func residualTriageItemIDs(records []api.ResidualTriage) []string {
	ids := make([]string, 0, len(records))
	for _, r := range records {
		if r.ItemID != "" {
			ids = append(ids, r.ItemID)
		}
	}
	return ids
}

func newResidualTriagedEvent(info api.Project, authorKind string, records []api.ResidualTriage, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	_, limited, truncated := compactMemberIDs(residualTriageItemIDs(records))
	return buildEvent(baseEvent(info, api.EventTaskChanged, api.EventTypeResidualTriaged, "residual", info.ID, origin, actor, at), struct {
		AuthorKind       string   `json:"author_kind"`
		RecordCount      int      `json:"record_count"`
		ItemIDs          []string `json:"item_ids"`
		ItemIDsTruncated bool     `json:"item_ids_truncated,omitzero"`
	}{authorKind, len(records), limited, truncated})
}

func newResidualAcceptedEvent(info api.Project, authorKind string, records []api.ResidualTriage, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	_, limited, truncated := compactMemberIDs(residualTriageItemIDs(records))
	return buildEvent(baseEvent(info, api.EventTaskChanged, api.EventTypeResidualAccepted, "residual", info.ID, origin, actor, at), struct {
		AuthorKind       string   `json:"author_kind"`
		AcceptedCount    int      `json:"accepted_count"`
		ItemIDs          []string `json:"item_ids"`
		ItemIDsTruncated bool     `json:"item_ids_truncated,omitzero"`
	}{authorKind, len(records), limited, truncated})
}

func newGroupClaimedEvent(info api.Project, groupID string, claim claimRecord, policyRev uint64, takeover bool, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev := baseEvent(info, api.EventGroupChanged, api.EventTypeGroupClaimed, "group", groupID, origin, actor, at)
	ev.GroupID, ev.Generation = groupID, claim.Generation
	return buildEvent(ev, struct {
		ClientID       string `json:"client_id"`
		ExecutionID    string `json:"execution_id"`
		PolicyRevision uint64 `json:"policy_revision,omitzero"`
		Takeover       bool   `json:"takeover,omitzero"`
	}{claim.ClientID, claim.ExecutionID, policyRev, takeover})
}

func newGroupReleasedEvent(info api.Project, groupID string, claim claimRecord, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev := baseEvent(info, api.EventGroupChanged, api.EventTypeGroupReleased, "group", groupID, origin, actor, at)
	ev.GroupID, ev.Generation = groupID, claim.Generation
	return buildEvent(ev, struct {
		ClientID    string `json:"client_id"`
		ExecutionID string `json:"execution_id"`
	}{claim.ClientID, claim.ExecutionID})
}

func checkpointWrapUpWitnessed(cp board.CoordinatorCheckpoint) bool {
	for _, m := range cp.Members {
		if m.Confirmed != nil || (m.Dispatch != nil && (m.Dispatch.Kind == "wrap-up" || m.Dispatch.WrapUpAuthority != nil)) {
			return true
		}
	}
	return false
}

func newGroupReconciledEvent(info api.Project, action, groupID string, generation uint64, memberTaskID string, cp board.CoordinatorCheckpoint, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev := baseEvent(info, api.EventGroupChanged, api.EventTypeGroupReconciled, "group", groupID, origin, actor, at)
	ev.GroupID, ev.Generation, ev.Revision = groupID, generation, cp.Revision
	return buildEvent(ev, struct {
		Action          string `json:"action"`
		MemberTaskID    string `json:"member_task_id,omitempty"`
		Checkpoint      uint64 `json:"checkpoint"`
		WrapUpWitnessed bool   `json:"wrap_up_witnessed,omitzero"`
	}{action, memberTaskID, cp.Revision, checkpointWrapUpWitnessed(cp)})
}

func newGroupMemberRemovedEvent(info api.Project, groupID string, generation uint64, memberTaskID, reason string, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev := baseEvent(info, api.EventGroupChanged, api.EventTypeGroupMemberRemoved, "group", groupID, origin, actor, at)
	ev.GroupID, ev.TaskID, ev.Generation = groupID, memberTaskID, generation
	return buildEvent(ev, struct {
		Reason string `json:"reason,omitempty"`
	}{boundEventText(reason, maxEventTextBytes)})
}

func newGroupObservationChangedEvent(info api.Project, groupID string, generation uint64, prev *api.AgentObservation, next api.AgentObservation, origin eventOrigin, actor string, at time.Time) (api.Event, bool, error) {
	return newObservationEvent(info, api.EventGroupChanged, api.EventTypeGroupObservationChanged, "group", groupID, "", groupID, generation, prev, next, origin, actor, at)
}

func newHostOnlineEvent(hb api.HostHeartbeat, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	return buildEvent(baseEvent(api.Project{}, api.EventHostChanged, api.EventTypeHostOnline, "host", hb.ClientID, origin, actor, at), struct {
		HostName string `json:"host_name"`
		ClientID string `json:"client_id"`
		WorkerID string `json:"worker_id"`
	}{hb.Name, hb.ClientID, hb.WorkerID})
}

func newHostOfflineEvent(rec hostRecord, reason string, at time.Time) (api.Event, error) {
	return buildEvent(baseEvent(api.Project{}, api.EventHostChanged, api.EventTypeHostOffline, "host", rec.ClientID, serverEventOrigin, "server", at), struct {
		HostName string `json:"host_name"`
		ClientID string `json:"client_id"`
		Reason   string `json:"reason"`
	}{rec.Name, rec.ClientID, reason})
}

func newStartOrderCreatedEvent(info api.Project, o api.StartOrder, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev := baseEvent(info, api.EventStartOrderChanged, api.EventTypeStartOrderCreated, "start_order", o.ID, origin, actor, at)
	ev.TaskID, ev.OrderID, ev.State = o.TaskID, o.ID, o.State
	return buildEvent(ev, struct {
		HostName       string `json:"host_name"`
		TargetClientID string `json:"target_client_id"`
		Launcher       string `json:"launcher,omitempty"`
	}{o.TargetHost, o.TargetClientID, o.Launcher})
}

func newStartOrderChangedEvent(info api.Project, prevState string, o api.StartOrder, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	reason := ""
	if o.Reason != nil {
		reason = o.Reason.Code
	}
	ev := baseEvent(info, api.EventStartOrderChanged, api.EventTypeStartOrderChanged, "start_order", o.ID, origin, actor, at)
	ev.TaskID, ev.OrderID, ev.PrevState, ev.State, ev.Generation = o.TaskID, o.ID, prevState, o.State, o.Generation
	return buildEvent(ev, struct {
		Reason   string `json:"reason,omitempty"`
		HostName string `json:"host_name"`
	}{boundEventText(reason, maxEventTextBytes), o.TargetHost})
}

type reviewEventMeta struct {
	planID  string
	batchID string
	role    string
}

func (p *project) preloadReviewEventMetaTx(r *board.ReadTx, operation string, request any) reviewEventMeta {
	var meta reviewEventMeta
	loadPlan := func(batchID string) {
		if b, err := r.ReadReviewBatch(batchID); err == nil {
			meta.planID = b.PlanID
		}
	}
	loadRun := func(runID string, withRole bool) {
		if run, err := r.ReadReviewRun(runID); err == nil {
			meta.batchID = run.BatchID
			if withRole {
				meta.role = run.Role
			}
		}
	}
	switch req := request.(type) {
	case board.ReviewBatchAdvance:
		loadPlan(req.BatchID)
	case ReviewClose:
		loadPlan(req.Request.BatchID)
	case board.ReviewInterpretation:
		loadRun(req.RunID, false)
	case board.LegacyFindingMap:
		loadRun(req.RunID, false)
	case board.ReviewAbandonRequest:
		loadRun(req.RunID, true)
	case string:
		if strings.HasPrefix(operation, "review-aggregate:") {
			loadPlan(req)
		} else if strings.HasPrefix(operation, "review-publish:") {
			loadRun(req, true)
		}
	}
	return meta
}

func (p *project) buildReviewTransactionEvent(tx *board.Tx, scope receiptScope, operation string, request any, meta reviewEventMeta, h holder, coordinatorGroup string, ids []string) (api.Event, bool, error) {
	if operation == "review-prepare" {
		return api.Event{}, false, nil
	}
	actor, generation, groupID, now := scope.eventActor(""), h.generation, coordinatorGroup, p.server.now()
	if h.basis != nil {
		generation = 0
	}
	if groupID == "" && len(ids) > 0 {
		if snap, err := tx.Snapshot(ids[0]); err == nil {
			groupID = board.TaskGroupFrom(snap.Text)
		}
	}
	ret := func(ev api.Event, err error) (api.Event, bool, error) { return ev, err == nil, err }
	switch req := request.(type) {
	case board.ReviewPlan:
		batchID := ""
		if len(req.Batches) > 0 {
			batchID = req.Batches[len(req.Batches)-1].BatchID
		}
		return ret(newReviewPlanUpdatedEvent(p.info, "plan", req.PlanID, batchID, req.Sealed, groupID, ids, generation, scope.origin, actor, now))
	case board.ReviewPlanExtension:
		batchID := ""
		if req.Batch != nil {
			batchID = req.Batch.BatchID
		}
		return ret(newReviewPlanUpdatedEvent(p.info, "extend-plan", req.PlanID, batchID, req.Seal, groupID, ids, generation, scope.origin, actor, now))
	case api.ReviewResolution:
		batchID := ""
		if req.Extension.ResolveBatch != nil {
			batchID = req.Extension.ResolveBatch.BatchID
		}
		return ret(newReviewPlanUpdatedEvent(p.info, "resolve-batch", req.Extension.PlanID, batchID, false, groupID, ids, generation, scope.origin, actor, now))
	case board.ReviewBatchAdvance:
		return ret(newReviewPlanUpdatedEvent(p.info, "advance", meta.planID, req.BatchID, false, groupID, ids, generation, scope.origin, actor, now))
	case ReviewClose:
		return ret(newReviewClosedEvent(p.info, meta.planID, req.Request.BatchID, groupID, ids, generation, scope.origin, actor, now))
	case board.ReviewAssignment:
		return ret(newReviewFindingUpdatedEvent(p.info, "assign", req.BatchID, req.RunID, groupID, ids, len(req.Items), generation, scope.origin, actor, now))
	case ReviewDispositionSubmission:
		return ret(newReviewFindingUpdatedEvent(p.info, "disposition", req.Disposition.BatchID, req.Disposition.RunID, groupID, []string{req.Disposition.TaskID}, 1, generation, scope.origin, actor, now))
	case board.ReviewInterpretation:
		return ret(newReviewFindingUpdatedEvent(p.info, "interpret", meta.batchID, req.RunID, groupID, ids, len(req.Findings.Findings)+len(req.Findings.NonBlocking), generation, scope.origin, actor, now))
	case board.LegacyFindingMap:
		return ret(newReviewFindingUpdatedEvent(p.info, "map-legacy", meta.batchID, req.RunID, groupID, ids, len(req.Findings.Findings)+len(req.Findings.NonBlocking), generation, scope.origin, actor, now))
	case board.ReviewAbandonRequest:
		return ret(newReviewRunChangedEvent(p.info, "abandoned", req.RunID, meta.role, meta.batchID, groupID, ids, generation, scope.origin, actor, now))
	case string:
		if strings.HasPrefix(operation, "review-aggregate:") {
			return ret(newReviewPlanUpdatedEvent(p.info, "aggregate", meta.planID, req, false, groupID, ids, generation, scope.origin, actor, now))
		}
		if strings.HasPrefix(operation, "review-publish:") {
			return ret(newReviewRunChangedEvent(p.info, "published", req, meta.role, meta.batchID, groupID, ids, generation, scope.origin, actor, now))
		}
	}
	return api.Event{}, false, nil
}

func sanitizeExecutionReason(u api.ExecutionUpdate) string {
	if u.Action != api.ExecutionRollback {
		return u.Reason
	}
	return issue.SanitizeWithin(issue.RedactText(u.Reason), 300)
}

func (p *project) buildExecutionEvent(task api.Task, prevState string, u api.ExecutionUpdate, sanitizedReason string, claim claimRecord, origin eventOrigin, actor string) (api.Event, error) {
	now := p.server.now()
	switch u.Action {
	case api.ExecutionConfirm, api.ExecutionAdopt:
		return newClaimConfirmedEvent(p.info, task, u.Action, claim, origin, actor, now)
	case api.ExecutionRelease:
		return newClaimReleasedEvent(p.info, task.TaskID, board.TaskGroupFrom(task.Text), prevState, task.State, task.Revision, claim, cmp.Or(u.Reason, u.Decision, "release"), origin, actor, now)
	case api.ExecutionRollback:
		return newClaimReleasedEvent(p.info, task.TaskID, board.TaskGroupFrom(task.Text), prevState, task.State, task.Revision, claim, cmp.Or(sanitizedReason, "rollback"), origin, actor, now)
	default:
		return newClaimUpdatedEvent(p.info, task, u.Action, claim, origin, actor, now)
	}
}

func (p *project) stageIntegrationActionEvent(tx *board.Tx, scope receiptScope, action, prevPhase string, val api.Integration, clientID string) error {
	actor, now := scope.eventActor(validClientID(clientID)), p.server.now()
	var ev api.Event
	var err error
	switch action {
	case "confirm":
		ev, err = newIntegrationConfirmedEvent(p.info, prevPhase, val, scope.origin, actor, now)
	case "pushing":
		ev, err = newIntegrationChangedEvent(p.info, "pushing", prevPhase, val, scope.origin, actor, now)
	case "release":
		ev, err = newIntegrationChangedEvent(p.info, "released", prevPhase, val, scope.origin, actor, now)
	default:
		return nil
	}
	return p.stageSingleEvent(tx, ev, err)
}

func (p *project) stageResidualLedgerEvent(tx *board.Tx, scope receiptScope, operation string, body any, input any) error {
	res, ok := body.(api.ResidualTriageResult)
	if !ok {
		return nil
	}
	var fallbackActor string
	switch in := input.(type) {
	case api.ResidualTriageRequest:
		fallbackActor = in.RecordedBy
	case api.ResidualAcceptRequest:
		fallbackActor = in.RecordedBy
	}
	actor, now := scope.eventActor(fallbackActor), p.server.now()
	if kind, ok := strings.CutPrefix(operation, "residual-triage-"); ok && kind != "" {
		ev, err := newResidualTriagedEvent(p.info, kind, res.Records, scope.origin, actor, now)
		return p.stageSingleEvent(tx, ev, err)
	}
	if kind, ok := strings.CutPrefix(operation, "residual-accept-"); ok && kind != "" && len(res.Records) > 0 {
		ev, err := newResidualAcceptedEvent(p.info, kind, res.Records, scope.origin, actor, now)
		return p.stageSingleEvent(tx, ev, err)
	}
	return nil
}

func (p *project) stageGroupWriteEvent(tx *board.Tx, scope receiptScope, operation, group string, generation uint64, request any, cp board.CoordinatorCheckpoint, clientID string) error {
	actor, now := scope.eventActor(validClientID(clientID)), p.server.now()
	switch req := request.(type) {
	case api.GroupReconcile:
		ev, err := newGroupReconciledEvent(p.info, "reconcile", group, generation, "", cp, scope.origin, actor, now)
		return p.stageSingleEvent(tx, ev, err)
	case api.GroupRecover:
		ev, err := newGroupReconciledEvent(p.info, "recover_owned", group, generation, req.Request.Member, cp, scope.origin, actor, now)
		return p.stageSingleEvent(tx, ev, err)
	case board.CoordinatorRemoveMember:
		var outbox outboxCollector
		remEv, err := newGroupMemberRemovedEvent(p.info, group, generation, req.Member, req.Reason, scope.origin, actor, now)
		if err != nil {
			return err
		}
		outbox.add(remEv)
		if staged, snapErr := tx.Snapshot(req.Member); snapErr == nil {
			docEv, err := newTaskDocumentUpdatedEvent(p.info, staged.Entry.TaskID, board.TaskGroupFrom(staged.Text), staged.Entry.State, staged.Revision, 0, "spec.md", digest(staged.Text), true, scope.origin, actor, now)
			if err != nil {
				return err
			}
			outbox.add(docEv)
		}
		return outbox.stage(p, tx)
	}
	return nil
}
