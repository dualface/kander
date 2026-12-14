package api

import (
	"strings"
	"time"
)

// Canonical Protocol 11 <domain>.<verb> event types (41 types across 13 domains).
const (
	// Project & Policy (4)
	EventTypeProjectRegistered    = "project.registered"
	EventTypeProjectRebound       = "project.rebound"
	EventTypeProjectPolicyUpdated = "project.policy_updated"
	EventTypeProjectImported      = "project.imported"

	// Task (7)
	EventTypeTaskCreated             = "task.created"
	EventTypeTaskMoved               = "task.moved"
	EventTypeTaskConfirmed           = "task.confirmed"
	EventTypeTaskDocumentUpdated     = "task.document_updated"
	EventTypeTaskAssigned            = "task.assigned"
	EventTypeTaskDecisionRecorded    = "task.decision_recorded"
	EventTypeTaskDecisionModeChanged = "task.decision_mode_changed"

	// Claim & Execution (6)
	EventTypeClaimAcquired           = "claim.acquired"
	EventTypeClaimTakenOver          = "claim.taken_over"
	EventTypeClaimConfirmed          = "claim.confirmed"
	EventTypeClaimReleased           = "claim.released"
	EventTypeClaimUpdated            = "claim.updated"
	EventTypeClaimObservationChanged = "claim.observation_changed"

	// Request & Dispatch (4)
	EventTypeRequestCreated    = "request.created"
	EventTypeRequestAnswered   = "request.answered"
	EventTypeRequestSuperseded = "request.superseded"
	EventTypeDispatchChanged   = "dispatch.changed"

	// Delivery, Review, Integration & Issue (8)
	EventTypeDeliveryRecorded     = "delivery.recorded"
	EventTypeReviewPlanUpdated    = "review.plan_updated"
	EventTypeReviewRunChanged     = "review.run_changed"
	EventTypeReviewFindingUpdated = "review.finding_updated"
	EventTypeReviewClosed         = "review.closed"
	EventTypeIntegrationChanged   = "integration.changed"
	EventTypeIntegrationConfirmed = "integration.confirmed"
	EventTypeIssueResultSaved     = "issue.result_saved"

	// Residual (3)
	EventTypeResidualRecorded = "residual.recorded"
	EventTypeResidualTriaged  = "residual.triaged"
	EventTypeResidualAccepted = "residual.accepted"

	// Group (5)
	EventTypeGroupClaimed            = "group.claimed"
	EventTypeGroupReleased           = "group.released"
	EventTypeGroupReconciled         = "group.reconciled"
	EventTypeGroupMemberRemoved      = "group.member_removed"
	EventTypeGroupObservationChanged = "group.observation_changed"

	// Host & Start Order (4)
	EventTypeHostOnline        = "host.online"
	EventTypeHostOffline       = "host.offline"
	EventTypeStartOrderCreated = "start_order.created"
	EventTypeStartOrderChanged = "start_order.changed"
)

var canonicalEventTypes = map[string]struct{}{
	EventTypeProjectRegistered:       {},
	EventTypeProjectRebound:          {},
	EventTypeProjectPolicyUpdated:    {},
	EventTypeProjectImported:         {},
	EventTypeTaskCreated:             {},
	EventTypeTaskMoved:               {},
	EventTypeTaskConfirmed:           {},
	EventTypeTaskDocumentUpdated:     {},
	EventTypeTaskAssigned:            {},
	EventTypeTaskDecisionRecorded:    {},
	EventTypeTaskDecisionModeChanged: {},
	EventTypeClaimAcquired:           {},
	EventTypeClaimTakenOver:          {},
	EventTypeClaimConfirmed:          {},
	EventTypeClaimReleased:           {},
	EventTypeClaimUpdated:            {},
	EventTypeClaimObservationChanged: {},
	EventTypeRequestCreated:          {},
	EventTypeRequestAnswered:         {},
	EventTypeRequestSuperseded:       {},
	EventTypeDispatchChanged:         {},
	EventTypeDeliveryRecorded:        {},
	EventTypeReviewPlanUpdated:       {},
	EventTypeReviewRunChanged:        {},
	EventTypeReviewFindingUpdated:    {},
	EventTypeReviewClosed:            {},
	EventTypeIntegrationChanged:      {},
	EventTypeIntegrationConfirmed:    {},
	EventTypeIssueResultSaved:        {},
	EventTypeResidualRecorded:        {},
	EventTypeResidualTriaged:         {},
	EventTypeResidualAccepted:        {},
	EventTypeGroupClaimed:            {},
	EventTypeGroupReleased:           {},
	EventTypeGroupReconciled:         {},
	EventTypeGroupMemberRemoved:      {},
	EventTypeGroupObservationChanged: {},
	EventTypeHostOnline:              {},
	EventTypeHostOffline:             {},
	EventTypeStartOrderCreated:       {},
	EventTypeStartOrderChanged:       {},
}

var canonicalEventDomains = map[string]struct{}{
	"project":     {},
	"task":        {},
	"claim":       {},
	"request":     {},
	"dispatch":    {},
	"delivery":    {},
	"review":      {},
	"integration": {},
	"issue":       {},
	"residual":    {},
	"group":       {},
	"host":        {},
	"start_order": {},
}

// ValidEventType reports whether t is one of the 41 canonical Protocol 11
// <domain>.<verb> event types.
func ValidEventType(t string) bool {
	_, ok := canonicalEventTypes[t]
	return ok
}

// ValidEventTypeFilter reports whether pattern is either a canonical event type
// or a domain wildcard <domain>.* for one of the 13 canonical domains.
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

// MatchEventType reports whether eventType matches filters. An empty filter
// slice matches every event type; otherwise any exact type or <domain>.*
// prefix match succeeds.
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

// EventHistoryPage is the keyset-paginated response of GET .../events/history.
type EventHistoryPage struct {
	Epoch         string  `json:"epoch"`
	PrunedThrough uint64  `json:"pruned_through_seq"`
	HeadSeq       uint64  `json:"head_seq"`
	HasMore       bool    `json:"has_more,omitzero"`
	NextAfterSeq  uint64  `json:"next_after_seq,omitzero"`
	NextBeforeSeq uint64  `json:"next_before_seq,omitzero"`
	Events        []Event `json:"events"`
}

// EventStreamOptions selects incremental cursor-based event reads.
type EventStreamOptions struct {
	Cursor   string
	Wait     time.Duration
	Limit    int
	Projects []string
	Types    []string
}

// EventHistoryOptions selects keyset-paginated historical event reads.
type EventHistoryOptions struct {
	Projects  []string
	TaskID    string
	GroupID   string
	Types     []string
	Since     *time.Time
	Until     *time.Time
	AfterSeq  uint64
	BeforeSeq uint64
	Order     string // "asc" or "desc"
	Limit     int
}
