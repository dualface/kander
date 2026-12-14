package server

import (
	"cmp"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/issue"
)

// 5. Delivery, Review, Integration & Issue Result (8)

func newDeliveryRecordedEvent(info api.Project, input api.DeliveryEvidence, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	data, err := marshalEventData(struct {
		Commit string `json:"commit"`
		Branch string `json:"branch"`
		Target string `json:"target"`
	}{
		Commit: input.Commit,
		Branch: boundEventText(input.Ref, maxEventTextBytes),
		Target: boundEventText(input.Remote, maxEventTextBytes),
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeDeliveryRecorded, "delivery", input.Commit, origin, actor, at)
	ev.TaskID = input.TaskID
	ev.Generation = input.Generation
	ev.Revision = input.CardRevision
	ev.Data = data
	return ev, nil
}

func applyMemberScope(ev *api.Event, groupID string, memberIDs []string) {
	ev.GroupID = groupID
	if len(memberIDs) == 1 {
		ev.TaskID = memberIDs[0]
	}
}

func newReviewPlanUpdatedEvent(info api.Project, action, planID, batchID string, sealed bool, groupID string, memberIDs []string, generation uint64, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	count, limited, truncated := compactMemberIDs(memberIDs)
	data, err := marshalEventData(struct {
		Action             string   `json:"action"`
		PlanID             string   `json:"plan_id,omitempty"`
		BatchID            string   `json:"batch_id,omitempty"`
		Sealed             bool     `json:"sealed,omitzero"`
		MemberCount        int      `json:"member_count"`
		MemberIDs          []string `json:"member_ids"`
		MemberIDsTruncated bool     `json:"member_ids_truncated,omitzero"`
	}{
		Action:             action,
		PlanID:             planID,
		BatchID:            batchID,
		Sealed:             sealed,
		MemberCount:        count,
		MemberIDs:          limited,
		MemberIDsTruncated: truncated,
	})
	if err != nil {
		return api.Event{}, err
	}
	subjectID := cmp.Or(planID, batchID)
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeReviewPlanUpdated, "review_plan", subjectID, origin, actor, at)
	applyMemberScope(&ev, groupID, limited)
	ev.Generation = generation
	ev.Data = data
	return ev, nil
}

func newReviewRunChangedEvent(info api.Project, action, runID, role, batchID, groupID string, memberIDs []string, generation uint64, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	count, limited, truncated := compactMemberIDs(memberIDs)
	data, err := marshalEventData(struct {
		Action             string   `json:"action"`
		RunID              string   `json:"run_id"`
		Role               string   `json:"role,omitempty"`
		BatchID            string   `json:"batch_id,omitempty"`
		MemberCount        int      `json:"member_count"`
		MemberIDs          []string `json:"member_ids"`
		MemberIDsTruncated bool     `json:"member_ids_truncated,omitzero"`
	}{
		Action:             action,
		RunID:              runID,
		Role:               role,
		BatchID:            batchID,
		MemberCount:        count,
		MemberIDs:          limited,
		MemberIDsTruncated: truncated,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeReviewRunChanged, "review_run", runID, origin, actor, at)
	applyMemberScope(&ev, groupID, limited)
	ev.Generation = generation
	ev.Data = data
	return ev, nil
}

func newReviewFindingUpdatedEvent(info api.Project, action, batchID, runID, groupID string, memberIDs []string, count int, generation uint64, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	memberCount, limited, truncated := compactMemberIDs(memberIDs)
	data, err := marshalEventData(struct {
		Action             string   `json:"action"`
		BatchID            string   `json:"batch_id,omitempty"`
		RunID              string   `json:"run_id,omitempty"`
		Count              int      `json:"count"`
		MemberCount        int      `json:"member_count"`
		MemberIDs          []string `json:"member_ids"`
		MemberIDsTruncated bool     `json:"member_ids_truncated,omitzero"`
	}{
		Action:             action,
		BatchID:            batchID,
		RunID:              runID,
		Count:              count,
		MemberCount:        memberCount,
		MemberIDs:          limited,
		MemberIDsTruncated: truncated,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeReviewFindingUpdated, "review_batch", cmp.Or(batchID, runID), origin, actor, at)
	applyMemberScope(&ev, groupID, limited)
	ev.Generation = generation
	ev.Data = data
	return ev, nil
}

func newReviewClosedEvent(info api.Project, planID, batchID, groupID string, memberIDs []string, generation uint64, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	count, limited, truncated := compactMemberIDs(memberIDs)
	data, err := marshalEventData(struct {
		PlanID             string   `json:"plan_id,omitempty"`
		BatchID            string   `json:"batch_id"`
		MemberCount        int      `json:"member_count"`
		MemberIDs          []string `json:"member_ids"`
		MemberIDsTruncated bool     `json:"member_ids_truncated,omitzero"`
	}{
		PlanID:             planID,
		BatchID:            batchID,
		MemberCount:        count,
		MemberIDs:          limited,
		MemberIDsTruncated: truncated,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeReviewClosed, "review_plan", cmp.Or(planID, batchID), origin, actor, at)
	applyMemberScope(&ev, groupID, limited)
	ev.Generation = generation
	ev.Data = data
	return ev, nil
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

func newIntegrationChangedEvent(info api.Project, action, prevPhase string, val api.Integration, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	count, limited, truncated := compactMemberIDs(integrationMemberIDs(val))
	data, err := marshalEventData(struct {
		Action             string   `json:"action"`
		IntegrationID      string   `json:"integration_id"`
		Target             string   `json:"target"`
		MemberCount        int      `json:"member_count"`
		MemberIDs          []string `json:"member_ids"`
		MemberIDsTruncated bool     `json:"member_ids_truncated,omitzero"`
	}{
		Action:             action,
		IntegrationID:      val.ID,
		Target:             val.Request.TargetRef,
		MemberCount:        count,
		MemberIDs:          limited,
		MemberIDsTruncated: truncated,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeIntegrationChanged, "integration", val.ID, origin, actor, at)
	applyMemberScope(&ev, val.Request.GroupID, limited)
	ev.Generation = val.Generation
	ev.Revision = val.Revision
	ev.PrevState = prevPhase
	ev.State = val.Phase
	ev.Data = data
	return ev, nil
}

func newIntegrationConfirmedEvent(info api.Project, prevPhase string, val api.Integration, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	count, limited, truncated := compactMemberIDs(integrationMemberIDs(val))
	data, err := marshalEventData(struct {
		IntegrationID      string   `json:"integration_id"`
		Target             string   `json:"target"`
		Commit             string   `json:"commit"`
		MemberCount        int      `json:"member_count"`
		MemberIDs          []string `json:"member_ids"`
		MemberIDsTruncated bool     `json:"member_ids_truncated,omitzero"`
	}{
		IntegrationID:      val.ID,
		Target:             val.Request.TargetRef,
		Commit:             val.Request.Commit,
		MemberCount:        count,
		MemberIDs:          limited,
		MemberIDsTruncated: truncated,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeIntegrationConfirmed, "integration", val.ID, origin, actor, at)
	applyMemberScope(&ev, val.Request.GroupID, limited)
	ev.Generation = val.Generation
	ev.Revision = val.Revision
	ev.PrevState = prevPhase
	ev.State = val.Phase
	ev.Data = data
	return ev, nil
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
	data, err := marshalEventData(struct {
		SourceKey  string `json:"source_key"`
		Outcome    string `json:"outcome,omitempty"`
		DecisionID string `json:"decision_id,omitempty"`
	}{
		SourceKey:  sourceKey,
		Outcome:    outcomeStatus,
		DecisionID: boundEventText(decisionID, maxEventTextBytes),
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeIssueResultSaved, "issue", sourceKey, origin, actor, at)
	ev.TaskID = anchorTask
	ev.Revision = rev
	ev.Data = data
	return ev, nil
}

// 6. Residual Ledger (3)

func newResidualRecordedEvent(info api.Project, taskID string, input api.ResidualRecord, itemCount int, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	data, err := marshalEventData(struct {
		None       bool   `json:"none,omitzero"`
		ItemCount  int    `json:"item_count"`
		WrapUp     bool   `json:"wrap_up,omitzero"`
		DispatchID string `json:"dispatch_id,omitempty"`
	}{
		None:       input.None,
		ItemCount:  itemCount,
		WrapUp:     input.Authorization.DispatchID != "",
		DispatchID: input.Authorization.DispatchID,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeResidualRecorded, "residual", taskID, origin, actor, at)
	ev.TaskID = taskID
	ev.Data = data
	return ev, nil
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
	data, err := marshalEventData(struct {
		AuthorKind       string   `json:"author_kind"`
		RecordCount      int      `json:"record_count"`
		ItemIDs          []string `json:"item_ids"`
		ItemIDsTruncated bool     `json:"item_ids_truncated,omitzero"`
	}{
		AuthorKind:       authorKind,
		RecordCount:      len(records),
		ItemIDs:          limited,
		ItemIDsTruncated: truncated,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeResidualTriaged, "residual", info.ID, origin, actor, at)
	ev.Data = data
	return ev, nil
}

func newResidualAcceptedEvent(info api.Project, authorKind string, records []api.ResidualTriage, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	_, limited, truncated := compactMemberIDs(residualTriageItemIDs(records))
	data, err := marshalEventData(struct {
		AuthorKind       string   `json:"author_kind"`
		AcceptedCount    int      `json:"accepted_count"`
		ItemIDs          []string `json:"item_ids"`
		ItemIDsTruncated bool     `json:"item_ids_truncated,omitzero"`
	}{
		AuthorKind:       authorKind,
		AcceptedCount:    len(records),
		ItemIDs:          limited,
		ItemIDsTruncated: truncated,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventTaskChanged, api.EventTypeResidualAccepted, "residual", info.ID, origin, actor, at)
	ev.Data = data
	return ev, nil
}

// 7. Task Group & Coordinator (5)

func newGroupClaimedEvent(info api.Project, groupID string, claim claimRecord, policyRev uint64, takeover bool, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	data, err := marshalEventData(struct {
		ClientID       string `json:"client_id"`
		ExecutionID    string `json:"execution_id"`
		PolicyRevision uint64 `json:"policy_revision,omitzero"`
		Takeover       bool   `json:"takeover,omitzero"`
	}{
		ClientID:       claim.ClientID,
		ExecutionID:    claim.ExecutionID,
		PolicyRevision: policyRev,
		Takeover:       takeover,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventGroupChanged, api.EventTypeGroupClaimed, "group", groupID, origin, actor, at)
	ev.GroupID = groupID
	ev.Generation = claim.Generation
	ev.Data = data
	return ev, nil
}

func newGroupReleasedEvent(info api.Project, groupID string, claim claimRecord, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	data, err := marshalEventData(struct {
		ClientID    string `json:"client_id"`
		ExecutionID string `json:"execution_id"`
	}{
		ClientID:    claim.ClientID,
		ExecutionID: claim.ExecutionID,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventGroupChanged, api.EventTypeGroupReleased, "group", groupID, origin, actor, at)
	ev.GroupID = groupID
	ev.Generation = claim.Generation
	ev.Data = data
	return ev, nil
}

func checkpointWrapUpWitnessed(cp board.CoordinatorCheckpoint) bool {
	for _, m := range cp.Members {
		if m.Dispatch != nil && (m.Dispatch.Kind == "wrap-up" || m.Dispatch.WrapUpAuthority != nil) {
			return true
		}
		if m.Confirmed != nil {
			return true
		}
	}
	return false
}

func newGroupReconciledEvent(info api.Project, action, groupID string, generation uint64, memberTaskID string, cp board.CoordinatorCheckpoint, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	data, err := marshalEventData(struct {
		Action          string `json:"action"`
		MemberTaskID    string `json:"member_task_id,omitempty"`
		Checkpoint      uint64 `json:"checkpoint"`
		WrapUpWitnessed bool   `json:"wrap_up_witnessed,omitzero"`
	}{
		Action:          action,
		MemberTaskID:    memberTaskID,
		Checkpoint:      cp.Revision,
		WrapUpWitnessed: checkpointWrapUpWitnessed(cp),
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventGroupChanged, api.EventTypeGroupReconciled, "group", groupID, origin, actor, at)
	ev.GroupID = groupID
	ev.Generation = generation
	ev.Revision = cp.Revision
	ev.Data = data
	return ev, nil
}

func newGroupMemberRemovedEvent(info api.Project, groupID string, generation uint64, memberTaskID, reason string, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	data, err := marshalEventData(struct {
		Reason string `json:"reason,omitempty"`
	}{
		Reason: boundEventText(reason, maxEventTextBytes),
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventGroupChanged, api.EventTypeGroupMemberRemoved, "group", groupID, origin, actor, at)
	ev.GroupID = groupID
	ev.TaskID = memberTaskID
	ev.Generation = generation
	ev.Data = data
	return ev, nil
}

func newGroupObservationChangedEvent(info api.Project, groupID string, generation uint64, prev *api.AgentObservation, next api.AgentObservation, origin eventOrigin, actor string, at time.Time) (api.Event, bool, error) {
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
	ev := baseEvent(info, api.EventGroupChanged, api.EventTypeGroupObservationChanged, "group", groupID, origin, actor, at)
	ev.GroupID = groupID
	ev.Generation = generation
	ev.Data = data
	return ev, true, nil
}

// 8. Host & Start Orders (4)

func newHostOnlineEvent(hb api.HostHeartbeat, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	data, err := marshalEventData(struct {
		HostName string `json:"host_name"`
		ClientID string `json:"client_id"`
		WorkerID string `json:"worker_id"`
	}{
		HostName: hb.Name,
		ClientID: hb.ClientID,
		WorkerID: hb.WorkerID,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(api.Project{}, api.EventHostChanged, api.EventTypeHostOnline, "host", hb.ClientID, origin, actor, at)
	ev.Data = data
	return ev, nil
}

func newHostOfflineEvent(rec hostRecord, reason string, at time.Time) (api.Event, error) {
	data, err := marshalEventData(struct {
		HostName string `json:"host_name"`
		ClientID string `json:"client_id"`
		Reason   string `json:"reason"`
	}{
		HostName: rec.Name,
		ClientID: rec.ClientID,
		Reason:   reason,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(api.Project{}, api.EventHostChanged, api.EventTypeHostOffline, "host", rec.ClientID, serverEventOrigin, "server", at)
	ev.Data = data
	return ev, nil
}

func newStartOrderCreatedEvent(info api.Project, o api.StartOrder, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	data, err := marshalEventData(struct {
		HostName       string `json:"host_name"`
		TargetClientID string `json:"target_client_id"`
		Launcher       string `json:"launcher,omitempty"`
	}{
		HostName:       o.TargetHost,
		TargetClientID: o.TargetClientID,
		Launcher:       o.Launcher,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventStartOrderChanged, api.EventTypeStartOrderCreated, "start_order", o.ID, origin, actor, at)
	ev.TaskID = o.TaskID
	ev.OrderID = o.ID
	ev.State = o.State
	ev.Data = data
	return ev, nil
}

func newStartOrderChangedEvent(info api.Project, prevState string, o api.StartOrder, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	reason := ""
	if o.Reason != nil {
		reason = o.Reason.Code
	}
	data, err := marshalEventData(struct {
		Reason   string `json:"reason,omitempty"`
		HostName string `json:"host_name"`
	}{
		Reason:   boundEventText(reason, maxEventTextBytes),
		HostName: o.TargetHost,
	})
	if err != nil {
		return api.Event{}, err
	}
	ev := baseEvent(info, api.EventStartOrderChanged, api.EventTypeStartOrderChanged, "start_order", o.ID, origin, actor, at)
	ev.TaskID = o.TaskID
	ev.OrderID = o.ID
	ev.PrevState = prevState
	ev.State = o.State
	ev.Generation = o.Generation
	ev.Data = data
	return ev, nil
}

type reviewEventMeta struct {
	planID  string
	batchID string
	role    string
}

// preloadReviewEventMeta reads immutable plan/batch/role identifiers before
// entering a board write transaction so buildReviewTransactionEvent never calls
// a locking board API inside TransactionExtension.After.
func (p *project) preloadReviewEventMeta(operation string, request any) reviewEventMeta {
	var meta reviewEventMeta
	switch req := request.(type) {
	case board.ReviewBatchAdvance:
		if b, err := board.ReadReviewBatch(p.board, req.BatchID); err == nil {
			meta.planID = b.PlanID
		}
	case ReviewClose:
		if b, err := board.ReadReviewBatch(p.board, req.Request.BatchID); err == nil {
			meta.planID = b.PlanID
		}
	case board.ReviewInterpretation:
		if run, err := board.ReadReviewRun(p.board, req.RunID); err == nil {
			meta.batchID = run.BatchID
		}
	case board.LegacyFindingMap:
		if run, err := board.ReadReviewRun(p.board, req.RunID); err == nil {
			meta.batchID = run.BatchID
		}
	case board.ReviewAbandonRequest:
		if run, err := board.ReadReviewRun(p.board, req.RunID); err == nil {
			meta.role, meta.batchID = run.Role, run.BatchID
		}
	case string:
		if len(operation) > len("review-aggregate:") && operation[:len("review-aggregate:")] == "review-aggregate:" {
			if b, err := board.ReadReviewBatch(p.board, req); err == nil {
				meta.planID = b.PlanID
			}
		} else if len(operation) > len("review-publish:") && operation[:len("review-publish:")] == "review-publish:" {
			if run, err := board.ReadReviewRun(p.board, req); err == nil {
				meta.role, meta.batchID = run.Role, run.BatchID
			}
		}
	}
	return meta
}

// buildReviewTransactionEvent constructs the single canonical domain event for
// a committed reviewWrite operation inside tx. Returns (ev, false, nil) for
// silent review operations such as review-prepare.
func (p *project) buildReviewTransactionEvent(tx *board.Transaction, scope receiptScope, operation string, request any, meta reviewEventMeta, h holder, coordinatorGroup string, ids []string) (api.Event, bool, error) {
	if operation == "review-prepare" {
		return api.Event{}, false, nil
	}
	actor := scope.eventActor("")
	generation := h.generation
	if h.basis != nil {
		generation = 0
	}
	groupID := coordinatorGroup
	if groupID == "" && len(ids) > 0 {
		if snap, err := tx.StagedSnapshot(ids[0]); err == nil {
			groupID = board.TaskGroupFrom(snap.Text)
		} else if snap, err := tx.Snapshot(ids[0]); err == nil {
			groupID = board.TaskGroupFrom(snap.Text)
		}
	}
	now := p.server.now()
	switch req := request.(type) {
	case board.ReviewPlan:
		batchID := ""
		if len(req.Batches) > 0 {
			batchID = req.Batches[len(req.Batches)-1].BatchID
		}
		ev, err := newReviewPlanUpdatedEvent(p.info, "plan", req.PlanID, batchID, req.Sealed, groupID, ids, generation, scope.origin, actor, now)
		return ev, err == nil, err
	case board.ReviewPlanExtension:
		batchID := ""
		if req.Batch != nil {
			batchID = req.Batch.BatchID
		}
		ev, err := newReviewPlanUpdatedEvent(p.info, "extend-plan", req.PlanID, batchID, req.Seal, groupID, ids, generation, scope.origin, actor, now)
		return ev, err == nil, err
	case api.ReviewResolution:
		batchID := ""
		if req.Extension.ResolveBatch != nil {
			batchID = req.Extension.ResolveBatch.BatchID
		}
		ev, err := newReviewPlanUpdatedEvent(p.info, "resolve-batch", req.Extension.PlanID, batchID, false, groupID, ids, generation, scope.origin, actor, now)
		return ev, err == nil, err
	case board.ReviewBatchAdvance:
		ev, err := newReviewPlanUpdatedEvent(p.info, "advance", meta.planID, req.BatchID, false, groupID, ids, generation, scope.origin, actor, now)
		return ev, err == nil, err
	case ReviewClose:
		ev, err := newReviewClosedEvent(p.info, meta.planID, req.Request.BatchID, groupID, ids, generation, scope.origin, actor, now)
		return ev, err == nil, err
	case board.ReviewAssignment:
		ev, err := newReviewFindingUpdatedEvent(p.info, "assign", req.BatchID, req.RunID, groupID, ids, len(req.Items), generation, scope.origin, actor, now)
		return ev, err == nil, err
	case ReviewDispositionSubmission:
		ev, err := newReviewFindingUpdatedEvent(p.info, "disposition", req.Disposition.BatchID, req.Disposition.RunID, groupID, []string{req.Disposition.TaskID}, 1, generation, scope.origin, actor, now)
		return ev, err == nil, err
	case board.ReviewInterpretation:
		count := len(req.Findings.Findings) + len(req.Findings.NonBlocking)
		ev, err := newReviewFindingUpdatedEvent(p.info, "interpret", meta.batchID, req.RunID, groupID, ids, count, generation, scope.origin, actor, now)
		return ev, err == nil, err
	case board.LegacyFindingMap:
		count := len(req.Findings.Findings) + len(req.Findings.NonBlocking)
		ev, err := newReviewFindingUpdatedEvent(p.info, "map-legacy", meta.batchID, req.RunID, groupID, ids, count, generation, scope.origin, actor, now)
		return ev, err == nil, err
	case board.ReviewAbandonRequest:
		ev, err := newReviewRunChangedEvent(p.info, "abandoned", req.RunID, meta.role, meta.batchID, groupID, ids, generation, scope.origin, actor, now)
		return ev, err == nil, err
	case string:
		if len(operation) > len("review-aggregate:") && operation[:len("review-aggregate:")] == "review-aggregate:" {
			ev, err := newReviewPlanUpdatedEvent(p.info, "aggregate", meta.planID, req, false, groupID, ids, generation, scope.origin, actor, now)
			return ev, err == nil, err
		}
		if len(operation) > len("review-publish:") && operation[:len("review-publish:")] == "review-publish:" {
			ev, err := newReviewRunChangedEvent(p.info, "published", req, meta.role, meta.batchID, groupID, ids, generation, scope.origin, actor, now)
			return ev, err == nil, err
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

func (p *project) stageIntegrationActionEvent(tx *board.Transaction, scope receiptScope, action, prevPhase string, val api.Integration, clientID string) error {
	var (
		ev  api.Event
		err error
	)
	actor := scope.eventActor(validClientID(clientID))
	now := p.server.now()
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
	if err != nil {
		return err
	}
	return p.stageOutboxBatch(tx, []api.Event{ev})
}

func (p *project) stageResidualLedgerEvent(tx *board.Transaction, scope receiptScope, operation string, body any, input any) error {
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
	actor := scope.eventActor(fallbackActor)
	now := p.server.now()
	if len(operation) > len("residual-triage-") && operation[:len("residual-triage-")] == "residual-triage-" {
		kind := operation[len("residual-triage-"):]
		ev, err := newResidualTriagedEvent(p.info, kind, res.Records, scope.origin, actor, now)
		if err != nil {
			return err
		}
		return p.stageOutboxBatch(tx, []api.Event{ev})
	}
	if len(operation) > len("residual-accept-") && operation[:len("residual-accept-")] == "residual-accept-" {
		if len(res.Records) == 0 {
			return nil
		}
		kind := operation[len("residual-accept-"):]
		ev, err := newResidualAcceptedEvent(p.info, kind, res.Records, scope.origin, actor, now)
		if err != nil {
			return err
		}
		return p.stageOutboxBatch(tx, []api.Event{ev})
	}
	return nil
}

func (p *project) stageGroupWriteEvent(tx *board.Transaction, scope receiptScope, operation, group string, generation uint64, request any, cp board.CoordinatorCheckpoint, clientID string) error {
	actor := scope.eventActor(validClientID(clientID))
	now := p.server.now()
	switch req := request.(type) {
	case api.GroupReconcile:
		ev, err := newGroupReconciledEvent(p.info, "reconcile", group, generation, "", cp, scope.origin, actor, now)
		if err != nil {
			return err
		}
		return p.stageOutboxBatch(tx, []api.Event{ev})
	case api.GroupRecover:
		ev, err := newGroupReconciledEvent(p.info, "recover_owned", group, generation, req.Request.Member, cp, scope.origin, actor, now)
		if err != nil {
			return err
		}
		return p.stageOutboxBatch(tx, []api.Event{ev})
	case board.CoordinatorRemoveMember:
		var outbox outboxCollector
		remEv, err := newGroupMemberRemovedEvent(p.info, group, generation, req.Member, req.Reason, scope.origin, actor, now)
		if err != nil {
			return err
		}
		outbox.add(remEv)
		if staged, snapErr := tx.StagedSnapshot(req.Member); snapErr == nil {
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
