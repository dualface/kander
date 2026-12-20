package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestProtocol11EventConstants(t *testing.T) {
	if ProtocolVersion != 16 || ScheduleProtocolVersion != 14 || MinProtocolVersion != 5 || EventProtocolVersion != 11 || PrerequisiteProtocolVersion != 12 || HandoffProtocolVersion != 13 {
		t.Fatalf("protocol versions = (%d, min=%d, event=%d, prereq=%d, handoff=%d); want (16, min=5, event=11, prereq=12, handoff=13)",
			ProtocolVersion, MinProtocolVersion, EventProtocolVersion, PrerequisiteProtocolVersion, HandoffProtocolVersion)
	}
	if HeaderEventSource != "Kander-Event-Source" || HeaderEventHop != "Kander-Event-Hop" {
		t.Fatalf("event headers = (%q, %q)", HeaderEventSource, HeaderEventHop)
	}
	if CodeEventHopLimit != "event_hop_limit" {
		t.Fatalf("CodeEventHopLimit = %q", CodeEventHopLimit)
	}
	if MaxEventHop != 16 || MaxEventDataBytes != 16384 || MaxEventMemberIDs != 64 {
		t.Fatalf("event limits = (hop=%d, data=%d, members=%d)", MaxEventHop, MaxEventDataBytes, MaxEventMemberIDs)
	}
	if DefaultEventLimit != 256 || DefaultEventHistoryLimit != 100 || MaxEventLimit != 1000 ||
		MaxEventTypeFilters != 64 || MaxEventProjectFilters != 64 {
		t.Fatalf("event paging/filter limits mismatch")
	}

	kinds := []string{
		EventGroupChanged,
		EventTaskChanged,
		EventClaimChanged,
		EventRequest,
		EventProjectPolicyChanged,
		EventStartOrderChanged,
		EventProjectChanged,
		EventHostChanged,
	}
	wantKinds := []string{
		"group_changed",
		"task_changed",
		"claim_changed",
		"request_changed",
		"project_policy_changed",
		"start_order_changed",
		"project_changed",
		"host_changed",
	}
	for i := range kinds {
		if kinds[i] != wantKinds[i] {
			t.Fatalf("kind[%d] = %q; want %q", i, kinds[i], wantKinds[i])
		}
	}
}

func TestCanonicalEventTypesAndFilters(t *testing.T) {
	allTypes := []string{
		EventTypeProjectRegistered,
		EventTypeProjectRebound,
		EventTypeProjectPolicyUpdated,
		EventTypeProjectImported,
		EventTypeTaskCreated,
		EventTypeTaskMoved,
		EventTypeTaskConfirmed,
		EventTypeTaskDocumentUpdated,
		EventTypeTaskAssigned,
		EventTypeTaskDecisionRecorded,
		EventTypeTaskDecisionModeChanged,
		EventTypeClaimAcquired,
		EventTypeClaimTakenOver,
		EventTypeClaimConfirmed,
		EventTypeClaimReleased,
		EventTypeClaimUpdated,
		EventTypeClaimObservationChanged,
		EventTypeRequestCreated,
		EventTypeRequestAnswered,
		EventTypeRequestSuperseded,
		EventTypeDispatchChanged,
		EventTypeDeliveryRecorded,
		EventTypeReviewPlanUpdated,
		EventTypeReviewRunChanged,
		EventTypeReviewFindingUpdated,
		EventTypeReviewClosed,
		EventTypeIntegrationChanged,
		EventTypeIntegrationConfirmed,
		EventTypeIssueResultSaved,
		EventTypeResidualRecorded,
		EventTypeResidualTriaged,
		EventTypeResidualAccepted,
		EventTypeGroupClaimed,
		EventTypeGroupReleased,
		EventTypeGroupReconciled,
		EventTypeGroupMemberRemoved,
		EventTypeGroupObservationChanged,
		EventTypeHostOnline,
		EventTypeHostOffline,
		EventTypeStartOrderCreated,
		EventTypeStartOrderChanged,
		EventTypeHandoffFinished, EventTypeHandoffRecorded,
		EventTypeHandoffStopWriteConfirmed,
		EventTypeHandoffIntentChanged,
		EventTypeScheduledStartChanged,
		EventTypeStartAuthorizationCreated,
		EventTypeStartAuthorizationRevoked,
	}
	if len(allTypes) != 48 {
		t.Fatalf("expected 48 canonical event types, got %d", len(allTypes))
	}
	if len(canonicalEventTypes) != 48 {
		t.Fatalf("canonicalEventTypes map has %d entries; want 48", len(canonicalEventTypes))
	}
	if len(canonicalEventDomains) != 15 {
		t.Fatalf("canonicalEventDomains map has %d entries; want 15", len(canonicalEventDomains))
	}

	seen := make(map[string]struct{}, len(allTypes))
	for _, et := range allTypes {
		if _, dup := seen[et]; dup {
			t.Fatalf("duplicate event type constant %q", et)
		}
		seen[et] = struct{}{}
		if !ValidEventType(et) {
			t.Fatalf("ValidEventType(%q) = false; want true", et)
		}
		if !ValidEventTypeFilter(et) {
			t.Fatalf("ValidEventTypeFilter(%q) = false; want true", et)
		}
		domain, verb, ok := strings.Cut(et, ".")
		if !ok || domain == "" || verb == "" {
			t.Fatalf("event type %q does not follow <domain>.<verb>", et)
		}
		if _, ok := canonicalEventDomains[domain]; !ok {
			t.Fatalf("domain %q of %q missing from canonicalEventDomains", domain, et)
		}
	}

	domains := []string{
		"project", "task", "claim", "request", "dispatch",
		"delivery", "review", "integration", "issue", "residual",
		"group", "host", "start_order", "handoff", "start_authorization",
	}
	for _, d := range domains {
		pattern := d + ".*"
		if ValidEventType(pattern) {
			t.Fatalf("ValidEventType(%q) = true; want false", pattern)
		}
		if !ValidEventTypeFilter(pattern) {
			t.Fatalf("ValidEventTypeFilter(%q) = false; want true", pattern)
		}
	}

	invalidFilters := []string{
		"",
		"*",
		".*",
		"unknown.*",
		"task.",
		"task.unknown",
		"task.created.*",
	}
	for _, f := range invalidFilters {
		if ValidEventType(f) {
			t.Fatalf("ValidEventType(%q) = true; want false", f)
		}
		if ValidEventTypeFilter(f) {
			t.Fatalf("ValidEventTypeFilter(%q) = true; want false", f)
		}
	}

	if !MatchEventType(EventTypeTaskCreated, nil) {
		t.Fatal("nil filters should match")
	}
	if !MatchEventType(EventTypeTaskCreated, []string{}) {
		t.Fatal("empty filters should match")
	}
	if !MatchEventType(EventTypeTaskCreated, []string{EventTypeTaskCreated}) {
		t.Fatal("exact filter should match")
	}
	if MatchEventType(EventTypeTaskCreated, []string{EventTypeTaskMoved}) {
		t.Fatal("mismatched exact filter should not match")
	}
	if !MatchEventType(EventTypeStartOrderCreated, []string{"claim.*", "start_order.*"}) {
		t.Fatal("domain wildcard should match start_order.created")
	}
	if MatchEventType(EventTypeTaskCreated, []string{"task.created.*"}) {
		t.Fatal("nested wildcard task.created.* should not match task.created")
	}
	if MatchEventType("task.", []string{"task.*"}) {
		t.Fatal("wildcard should not match empty verb")
	}
	if MatchEventType("", []string{""}) {
		t.Fatal("empty filter should not match empty event type")
	}
}

func TestEventProtocolBackwardCompatibleJSON(t *testing.T) {
	ts := time.Date(2026, 12, 14, 14, 0, 0, 123456789, time.UTC)

	legacy := Event{
		Seq:    7,
		Kind:   EventTaskChanged,
		TaskID: "20261214-sample-task",
		State:  "working",
		At:     ts,
	}
	rawLegacy, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	var legacyMap map[string]any
	if err := json.Unmarshal(rawLegacy, &legacyMap); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{
		"event_id", "type", "project_id", "project_name",
		"subject_kind", "subject_id", "prev_state",
		"actor", "source", "hop", "data",
	} {
		if _, present := legacyMap[forbidden]; present {
			t.Fatalf("legacy event JSON unexpectedly contains %q: %s", forbidden, rawLegacy)
		}
	}

	legacyPage := EventPage{
		Cursor: "e:7",
		Events: []Event{legacy},
	}
	rawPage, err := json.Marshal(legacyPage)
	if err != nil {
		t.Fatal(err)
	}
	var pageMap map[string]any
	if err := json.Unmarshal(rawPage, &pageMap); err != nil {
		t.Fatal(err)
	}
	if _, present := pageMap["has_more"]; present {
		t.Fatalf("EventPage JSON unexpectedly contains has_more when false: %s", rawPage)
	}

	p11 := Event{
		Seq:         8,
		Kind:        EventGroupChanged,
		GroupID:     "20261214-g-group",
		At:          ts,
		EventID:     "abcd:8",
		Type:        EventTypeGroupReconciled,
		ProjectID:   "p-0123456789abcdef",
		ProjectName: "kander",
		SubjectKind: "group",
		SubjectID:   "20261214-g-group",
		PrevState:   "working",
		State:       "review",
		Actor:       "dualface",
		Source:      "api",
		Hop:         2,
		Data:        json.RawMessage(`{"member_count":2,"member_ids":["a","b"]}`),
	}
	rawP11, err := json.Marshal(p11)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Event
	if err := json.Unmarshal(rawP11, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.EventID != p11.EventID || decoded.Type != p11.Type || decoded.Hop != 2 ||
		string(decoded.Data) != string(p11.Data) || decoded.ProjectID != p11.ProjectID ||
		decoded.Actor != p11.Actor || decoded.Source != p11.Source || decoded.PrevState != p11.PrevState {
		t.Fatalf("decoded Protocol 11 event mismatch: got %+v, want %+v", decoded, p11)
	}

	hist := EventHistoryPage{
		Epoch:         "abcd",
		PrunedThrough: 3,
		HeadSeq:       10,
		HasMore:       true,
		NextBeforeSeq: 8,
		Events:        []Event{p11},
	}
	rawHist, err := json.Marshal(hist)
	if err != nil {
		t.Fatal(err)
	}
	var histMap map[string]any
	if err := json.Unmarshal(rawHist, &histMap); err != nil {
		t.Fatal(err)
	}
	if _, present := histMap["next_after_seq"]; present {
		t.Fatalf("EventHistoryPage unexpectedly contains next_after_seq: %s", rawHist)
	}
	if histMap["next_before_seq"] != float64(8) || histMap["has_more"] != true {
		t.Fatalf("EventHistoryPage JSON fields unexpected: %s", rawHist)
	}
}

func TestServerGCReportIncompleteIncludesEventsKept(t *testing.T) {
	base := ServerGCReport{
		DryRun:   true,
		Projects: []ServerGCProject{},
	}
	if base.Incomplete() {
		t.Fatal("empty report should not be incomplete")
	}

	raw, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if _, present := m["events"]; present {
		t.Fatalf("nil Events should be omitted from JSON: %s", raw)
	}

	withCleanEvents := base
	withCleanEvents.Events = &ServerGCEvents{Pruned: 5, PrunedThrough: 10}
	if withCleanEvents.Incomplete() {
		t.Fatal("report with Events.Kept empty should not be incomplete")
	}

	withKeptEvents := base
	withKeptEvents.Events = &ServerGCEvents{
		Pruned:        0,
		PrunedThrough: 10,
		Kept:          []ServerGCKept{{ID: "events.sqlite", Reason: "pinned"}},
	}
	if !withKeptEvents.Incomplete() {
		t.Fatal("report with non-empty Events.Kept must be incomplete")
	}
}
