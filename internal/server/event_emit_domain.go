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

func applyMemberScope(ev *api.Event, memberIDs []string) {
	if len(memberIDs) == 1 {
		ev.TaskID = memberIDs[0]
	}
}

func newScopedMemberEvent(info api.Project, evType, subjectKind, subjectID string, memberIDs []string, generation uint64, origin eventOrigin, actor string, at time.Time) (api.Event, memberPayload) {
	mp, limited := makeMemberPayload(memberIDs)
	ev := baseEvent(info, api.EventTaskChanged, evType, subjectKind, subjectID, origin, actor, at)
	applyMemberScope(&ev, limited)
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

func newReviewPlanUpdatedEvent(info api.Project, action, planID, batchID string, sealed bool, memberIDs []string, generation uint64, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev, mp := newScopedMemberEvent(info, api.EventTypeReviewPlanUpdated, "review_plan", cmp.Or(planID, batchID), memberIDs, generation, origin, actor, at)
	return buildEvent(ev, struct {
		Action  string `json:"action"`
		PlanID  string `json:"plan_id,omitempty"`
		BatchID string `json:"batch_id,omitempty"`
		Sealed  bool   `json:"sealed,omitzero"`
		memberPayload
	}{action, planID, batchID, sealed, mp})
}

func newReviewRunChangedEvent(info api.Project, action, runID, role, batchID string, memberIDs []string, generation uint64, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev, mp := newScopedMemberEvent(info, api.EventTypeReviewRunChanged, "review_run", runID, memberIDs, generation, origin, actor, at)
	return buildEvent(ev, struct {
		Action  string `json:"action"`
		RunID   string `json:"run_id"`
		Role    string `json:"role,omitempty"`
		BatchID string `json:"batch_id,omitempty"`
		memberPayload
	}{action, runID, role, batchID, mp})
}

func newReviewFindingUpdatedEvent(info api.Project, action, batchID, runID string, memberIDs []string, count int, generation uint64, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev, mp := newScopedMemberEvent(info, api.EventTypeReviewFindingUpdated, "review_batch", cmp.Or(batchID, runID), memberIDs, generation, origin, actor, at)
	return buildEvent(ev, struct {
		Action  string `json:"action"`
		BatchID string `json:"batch_id,omitempty"`
		RunID   string `json:"run_id,omitempty"`
		Count   int    `json:"count"`
		memberPayload
	}{action, batchID, runID, count, mp})
}

func newReviewClosedEvent(info api.Project, planID, batchID string, memberIDs []string, generation uint64, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	ev, mp := newScopedMemberEvent(info, api.EventTypeReviewClosed, "review_plan", cmp.Or(planID, batchID), memberIDs, generation, origin, actor, at)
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
	applyMemberScope(&ev, limited)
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
		None      bool `json:"none,omitzero"`
		ItemCount int  `json:"item_count"`
	}{input.None, itemCount})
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

func newResidualLedgerEvent(info api.Project, evType, authorKind string, records []api.ResidualTriage, accepted bool, origin eventOrigin, actor string, at time.Time) (api.Event, error) {
	_, limited, truncated := compactMemberIDs(residualTriageItemIDs(records))
	ev := baseEvent(info, api.EventTaskChanged, evType, "residual", info.ID, origin, actor, at)
	if accepted {
		return buildEvent(ev, struct {
			AuthorKind       string   `json:"author_kind"`
			AcceptedCount    int      `json:"accepted_count"`
			ItemIDs          []string `json:"item_ids"`
			ItemIDsTruncated bool     `json:"item_ids_truncated,omitzero"`
		}{authorKind, len(records), limited, truncated})
	}
	return buildEvent(ev, struct {
		AuthorKind       string   `json:"author_kind"`
		RecordCount      int      `json:"record_count"`
		ItemIDs          []string `json:"item_ids"`
		ItemIDsTruncated bool     `json:"item_ids_truncated,omitzero"`
	}{authorKind, len(records), limited, truncated})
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

func (p *project) buildReviewTransactionEvent(tx *board.Tx, scope receiptScope, operation string, request any, meta reviewEventMeta, h holder, ids []string) (api.Event, bool, error) {
	if operation == "review-prepare" {
		return api.Event{}, false, nil
	}
	actor, generation, now := scope.eventActor(""), h.generation, p.server.now()
	ret := func(ev api.Event, err error) (api.Event, bool, error) { return ev, err == nil, err }
	switch req := request.(type) {
	case board.ReviewPlan:
		batchID := ""
		if len(req.Batches) > 0 {
			batchID = req.Batches[len(req.Batches)-1].BatchID
		}
		return ret(newReviewPlanUpdatedEvent(p.info, "plan", req.PlanID, batchID, req.Sealed, ids, generation, scope.origin, actor, now))
	case board.ReviewPlanExtension:
		batchID := ""
		if req.Batch != nil {
			batchID = req.Batch.BatchID
		}
		return ret(newReviewPlanUpdatedEvent(p.info, "extend-plan", req.PlanID, batchID, req.Seal, ids, generation, scope.origin, actor, now))
	case api.ReviewResolution:
		batchID := ""
		if req.Extension.ResolveBatch != nil {
			batchID = req.Extension.ResolveBatch.BatchID
		}
		return ret(newReviewPlanUpdatedEvent(p.info, "resolve-batch", req.Extension.PlanID, batchID, false, ids, generation, scope.origin, actor, now))
	case board.ReviewBatchAdvance:
		return ret(newReviewPlanUpdatedEvent(p.info, "advance", meta.planID, req.BatchID, false, ids, generation, scope.origin, actor, now))
	case ReviewClose:
		return ret(newReviewClosedEvent(p.info, meta.planID, req.Request.BatchID, ids, generation, scope.origin, actor, now))
	case board.ReviewAssignment:
		return ret(newReviewFindingUpdatedEvent(p.info, "assign", req.BatchID, req.RunID, ids, len(req.Items), generation, scope.origin, actor, now))
	case ReviewDispositionSubmission:
		return ret(newReviewFindingUpdatedEvent(p.info, "disposition", req.Disposition.BatchID, req.Disposition.RunID, []string{req.Disposition.TaskID}, 1, generation, scope.origin, actor, now))
	case board.ReviewInterpretation:
		return ret(newReviewFindingUpdatedEvent(p.info, "interpret", meta.batchID, req.RunID, ids, len(req.Findings.Findings)+len(req.Findings.NonBlocking), generation, scope.origin, actor, now))
	case board.LegacyFindingMap:
		return ret(newReviewFindingUpdatedEvent(p.info, "map-legacy", meta.batchID, req.RunID, ids, len(req.Findings.Findings)+len(req.Findings.NonBlocking), generation, scope.origin, actor, now))
	case board.ReviewAbandonRequest:
		return ret(newReviewRunChangedEvent(p.info, "abandoned", req.RunID, meta.role, meta.batchID, ids, generation, scope.origin, actor, now))
	case string:
		if strings.HasPrefix(operation, "review-aggregate:") {
			return ret(newReviewPlanUpdatedEvent(p.info, "aggregate", meta.planID, req, false, ids, generation, scope.origin, actor, now))
		}
		if strings.HasPrefix(operation, "review-publish:") {
			return ret(newReviewRunChangedEvent(p.info, "published", req, meta.role, meta.batchID, ids, generation, scope.origin, actor, now))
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
		return newClaimReleasedEvent(p.info, task.TaskID, prevState, task.State, task.Revision, claim, cmp.Or(u.Reason, u.Decision, "release"), origin, actor, now)
	case api.ExecutionRollback:
		return newClaimReleasedEvent(p.info, task.TaskID, prevState, task.State, task.Revision, claim, cmp.Or(sanitizedReason, "rollback"), origin, actor, now)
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
		ev, err := newResidualLedgerEvent(p.info, api.EventTypeResidualTriaged, kind, res.Records, false, scope.origin, actor, now)
		return p.stageSingleEvent(tx, ev, err)
	}
	if kind, ok := strings.CutPrefix(operation, "residual-accept-"); ok && kind != "" && len(res.Records) > 0 {
		ev, err := newResidualLedgerEvent(p.info, api.EventTypeResidualAccepted, kind, res.Records, true, scope.origin, actor, now)
		return p.stageSingleEvent(tx, ev, err)
	}
	return nil
}
