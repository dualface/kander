package api

import (
	"strings"
	"time"
)

const (
	EventTypeProjectRegistered    = "project.registered"
	EventTypeProjectRebound       = "project.rebound"
	EventTypeProjectPolicyUpdated = "project.policy_updated"
	EventTypeProjectImported      = "project.imported"

	EventTypeTaskCreated             = "task.created"
	EventTypeTaskMoved               = "task.moved"
	EventTypeTaskConfirmed           = "task.confirmed"
	EventTypeTaskDocumentUpdated     = "task.document_updated"
	EventTypeTaskAssigned            = "task.assigned"
	EventTypeTaskDecisionRecorded    = "task.decision_recorded"
	EventTypeTaskDecisionModeChanged = "task.decision_mode_changed"

	EventTypeClaimAcquired           = "claim.acquired"
	EventTypeClaimTakenOver          = "claim.taken_over"
	EventTypeClaimConfirmed          = "claim.confirmed"
	EventTypeClaimReleased           = "claim.released"
	EventTypeClaimUpdated            = "claim.updated"
	EventTypeClaimObservationChanged = "claim.observation_changed"

	EventTypeRequestCreated    = "request.created"
	EventTypeRequestAnswered   = "request.answered"
	EventTypeRequestSuperseded = "request.superseded"
	EventTypeDispatchChanged   = "dispatch.changed"

	EventTypeDeliveryRecorded     = "delivery.recorded"
	EventTypeReviewPlanUpdated    = "review.plan_updated"
	EventTypeReviewRunChanged     = "review.run_changed"
	EventTypeReviewFindingUpdated = "review.finding_updated"
	EventTypeReviewClosed         = "review.closed"
	EventTypeIntegrationChanged   = "integration.changed"
	EventTypeIntegrationConfirmed = "integration.confirmed"
	EventTypeIssueResultSaved     = "issue.result_saved"

	EventTypeResidualRecorded = "residual.recorded"
	EventTypeResidualTriaged  = "residual.triaged"
	EventTypeResidualAccepted = "residual.accepted"

	EventTypeGroupClaimed            = "group.claimed"
	EventTypeGroupReleased           = "group.released"
	EventTypeGroupReconciled         = "group.reconciled"
	EventTypeGroupMemberRemoved      = "group.member_removed"
	EventTypeGroupObservationChanged = "group.observation_changed"

	EventTypeHostOnline                = "host.online"
	EventTypeHostOffline               = "host.offline"
	EventTypeStartOrderCreated         = "start_order.created"
	EventTypeStartOrderChanged         = "start_order.changed"
	EventTypeHandoffFinished           = "handoff.finish_changed"
	EventTypeHandoffRecorded           = "handoff.recorded"
	EventTypeHandoffStopWriteConfirmed = "handoff.stop_write_confirmed"
	EventTypeHandoffIntentChanged      = "handoff.intent_changed"
	EventTypeScheduledStartChanged     = "start_authorization.scheduled_start_changed"
	EventTypeStartAuthorizationCreated = "start_authorization.created"
	EventTypeStartAuthorizationRevoked = "start_authorization.revoked"
)

var canonicalEventTypes = map[string]struct{}{
	EventTypeProjectRegistered:         {},
	EventTypeProjectRebound:            {},
	EventTypeProjectPolicyUpdated:      {},
	EventTypeProjectImported:           {},
	EventTypeTaskCreated:               {},
	EventTypeTaskMoved:                 {},
	EventTypeTaskConfirmed:             {},
	EventTypeTaskDocumentUpdated:       {},
	EventTypeTaskAssigned:              {},
	EventTypeTaskDecisionRecorded:      {},
	EventTypeTaskDecisionModeChanged:   {},
	EventTypeClaimAcquired:             {},
	EventTypeClaimTakenOver:            {},
	EventTypeClaimConfirmed:            {},
	EventTypeClaimReleased:             {},
	EventTypeClaimUpdated:              {},
	EventTypeClaimObservationChanged:   {},
	EventTypeRequestCreated:            {},
	EventTypeRequestAnswered:           {},
	EventTypeRequestSuperseded:         {},
	EventTypeDispatchChanged:           {},
	EventTypeDeliveryRecorded:          {},
	EventTypeReviewPlanUpdated:         {},
	EventTypeReviewRunChanged:          {},
	EventTypeReviewFindingUpdated:      {},
	EventTypeReviewClosed:              {},
	EventTypeIntegrationChanged:        {},
	EventTypeIntegrationConfirmed:      {},
	EventTypeIssueResultSaved:          {},
	EventTypeResidualRecorded:          {},
	EventTypeResidualTriaged:           {},
	EventTypeResidualAccepted:          {},
	EventTypeGroupClaimed:              {},
	EventTypeGroupReleased:             {},
	EventTypeGroupReconciled:           {},
	EventTypeGroupMemberRemoved:        {},
	EventTypeGroupObservationChanged:   {},
	EventTypeHostOnline:                {},
	EventTypeHostOffline:               {},
	EventTypeStartOrderCreated:         {},
	EventTypeStartOrderChanged:         {},
	EventTypeHandoffFinished:           {},
	EventTypeHandoffRecorded:           {},
	EventTypeHandoffStopWriteConfirmed: {},
	EventTypeHandoffIntentChanged:      {},
	EventTypeScheduledStartChanged:     {},
	EventTypeStartAuthorizationCreated: {},
	EventTypeStartAuthorizationRevoked: {},
}

var canonicalEventDomains = map[string]struct{}{
	"project":             {},
	"task":                {},
	"claim":               {},
	"request":             {},
	"dispatch":            {},
	"delivery":            {},
	"review":              {},
	"integration":         {},
	"issue":               {},
	"residual":            {},
	"group":               {},
	"host":                {},
	"start_order":         {},
	"handoff":             {},
	"start_authorization": {},
}

func ValidEventType(t string) bool {
	_, ok := canonicalEventTypes[t]
	return ok
}

func ValidEventTypeFilter(pattern string) bool {
	if ValidEventType(pattern) {
		return true
	}
	domain, ok := strings.CutSuffix(pattern, ".*")
	if !ok {
		return false
	}
	_, ok = canonicalEventDomains[domain]
	return ok
}

func MatchEventType(eventType string, filters []string) bool {
	if len(filters) == 0 {
		return true
	}
	evDomain, evVerb, hasDot := strings.Cut(eventType, ".")
	for _, filter := range filters {
		if filter == "" {
			continue
		}
		if filter == eventType {
			return true
		}
		if domain, ok := strings.CutSuffix(filter, ".*"); ok {
			if hasDot && evVerb != "" && domain != "" && evDomain == domain {
				return true
			}
		}
	}
	return false
}

type EventHistoryPage struct {
	Epoch         string  `json:"epoch"`
	PrunedThrough uint64  `json:"pruned_through_seq"`
	HeadSeq       uint64  `json:"head_seq"`
	HasMore       bool    `json:"has_more,omitzero"`
	NextAfterSeq  uint64  `json:"next_after_seq,omitzero"`
	NextBeforeSeq uint64  `json:"next_before_seq,omitzero"`
	Events        []Event `json:"events"`
}

type EventStreamOptions struct {
	Cursor   string
	Wait     time.Duration
	Limit    int
	Projects []string
	TaskID   string
	GroupID  string
	Types    []string
}

type EventHistoryOptions struct {
	Projects  []string
	TaskID    string
	GroupID   string
	Types     []string
	Since     *time.Time
	Until     *time.Time
	AfterSeq  uint64
	BeforeSeq uint64
	Order     string
	Limit     int
}
