package server_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

func fetchProjectEvents(t *testing.T, baseURL, projectID, after string) api.EventPage {
	t.Helper()
	endpoint := baseURL + "/api/v1/projects/" + projectID + "/events?wait=0"
	if after != "" {
		endpoint += "&cursor=" + after
	}
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s status = %d, want 200", endpoint, resp.StatusCode)
	}
	var page api.EventPage
	if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
		t.Fatal(err)
	}
	return page
}

func TestPMQA008MultiMemberReviewFindingUpdatedHasMemberScope(t *testing.T) {
	required := func() map[string]string { return map[string]string{"PMQA": "required", "Security": "required"} }

	assertFindingEvent := func(t *testing.T, page api.EventPage, wantAction string, wantTasks []string) {
		t.Helper()
		sortedWant := slices.Clone(wantTasks)
		slices.Sort(sortedWant)
		var found *api.Event
		for i := range page.Events {
			if page.Events[i].Type == api.EventTypeReviewFindingUpdated {
				found = &page.Events[i]
			}
		}
		if found == nil {
			t.Fatalf("missing %s event for action %q in %+v", api.EventTypeReviewFindingUpdated, wantAction, page.Events)
		}
		if found.GroupID != coordGroup {
			t.Fatalf("event GroupID = %q, want %q", found.GroupID, coordGroup)
		}
		if found.TaskID != "" {
			t.Fatalf("multi-member event TaskID = %q, want empty", found.TaskID)
		}
		var data struct {
			Action             string   `json:"action"`
			MemberCount        int      `json:"member_count"`
			MemberIDs          []string `json:"member_ids"`
			MemberIDsTruncated bool     `json:"member_ids_truncated"`
		}
		if err := json.Unmarshal(found.Data, &data); err != nil {
			t.Fatal(err)
		}
		if data.Action != wantAction {
			t.Fatalf("event action = %q, want %q", data.Action, wantAction)
		}
		if data.MemberCount != len(sortedWant) || !slices.Equal(data.MemberIDs, sortedWant) || data.MemberIDsTruncated {
			t.Fatalf("event member scope = %+v, want count=%d ids=%v truncated=false", data, len(sortedWant), sortedWant)
		}
	}

	t.Run("assign", func(t *testing.T) {
		w := newCoordWorld(t)
		plan := w.plan("pmqa008-assign-plan", required(), coordBase, coordTarget)
		batch := plan.PlanID + "-batch"
		if err := w.writePlan(plan, "pmqa008-assign-plan", w.proof()); err != nil {
			t.Fatal(err)
		}
		run := w.finalize(w.prepareRun("pmqa008-assign-run", batch, 0, required()), "PASS\n```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```\n")
		if err := w.publish(run); err != nil {
			t.Fatal(err)
		}
		cursor := fetchProjectEvents(t, w.f.http.URL, w.coordinator.ID(), "").Cursor
		req := board.ReviewAssignment{RunID: run.RunID, BatchID: batch, Author: "coordinator", Basis: "no findings", Items: map[string][]string{}}
		if _, err := w.coordinator.ReviewAction(t.Context(), "pmqa008-assign", "assign", req, w.proof()); err != nil {
			t.Fatal(err)
		}
		page := fetchProjectEvents(t, w.f.http.URL, w.coordinator.ID(), cursor)
		assertFindingEvent(t, page, "assign", w.tasks)
	})

	t.Run("interpret", func(t *testing.T) {
		w := newCoordWorld(t)
		report := "PASS\n"
		run := w.finalize(w.prepareRun("pmqa008-interp-run", "pmqa008-interp-batch", board.FindingsSchemaReceiver, required()), report)
		if err := w.publish(run); err != nil {
			t.Fatal(err)
		}
		cursor := fetchProjectEvents(t, w.f.http.URL, w.coordinator.ID(), "").Cursor
		req := board.ReviewInterpretation{
			RunID: run.RunID, ReportHash: board.ReviewDigest([]byte(report)),
			Author: "coordinator", Basis: "report states no findings", Complete: true,
			Findings:   board.ReviewFindings{Findings: []board.ReviewFinding{}, NonBlocking: []board.ReviewFinding{}},
			Locations:  []board.LegacyFindingLocation{},
			NoFindings: &board.ReviewReportQuote{StartLine: 1, EndLine: 1, Quote: "PASS"},
		}
		if _, err := w.coordinator.ReviewAction(t.Context(), "pmqa008-interpret", "interpret", req, w.proof()); err != nil {
			t.Fatal(err)
		}
		page := fetchProjectEvents(t, w.f.http.URL, w.coordinator.ID(), cursor)
		assertFindingEvent(t, page, "interpret", w.tasks)
	})

	t.Run("map-legacy", func(t *testing.T) {
		w := newCoordWorld(t)
		report := "FAIL\nfirst finding\n"
		run := w.finalize(w.prepareRun("pmqa008-legacy-run", "pmqa008-legacy-batch", 0, required()), report)
		if err := w.publish(run); err != nil {
			t.Fatal(err)
		}
		cursor := fetchProjectEvents(t, w.f.http.URL, w.coordinator.ID(), "").Cursor
		req := board.LegacyFindingMap{
			RunID: run.RunID, ReportHash: board.ReviewDigest([]byte(report)),
			Author: "coordinator", Basis: "mapped by hand", Complete: true,
			Findings:  board.ReviewFindings{Findings: []board.ReviewFinding{{ID: "F1", Tier: "high", Text: "first finding", Evidence: "report line 2"}}, NonBlocking: []board.ReviewFinding{}},
			Locations: []board.LegacyFindingLocation{{FindingID: "F1", StartLine: 2, EndLine: 2, Quote: "first finding"}},
		}
		if _, err := w.coordinator.ReviewAction(t.Context(), "pmqa008-map-legacy", "map-legacy", req, w.proof()); err != nil {
			t.Fatal(err)
		}
		page := fetchProjectEvents(t, w.f.http.URL, w.coordinator.ID(), cursor)
		assertFindingEvent(t, page, "map-legacy", w.tasks)
	})
}

func TestPMQA010IntegrationEventsPopulatePrevState(t *testing.T) {
	t.Run("claim pushing confirm emits prev_state transitions", func(t *testing.T) {
		f := newFixture(t)
		p := f.project("host-a")
		member, taskGrant := integrationTask(t, f, p, "host-a", "int-confirm-prev")
		owner := client.Claim{Token: taskGrant.Token, Generation: taskGrant.Claim.Generation}
		input := integrationInput(t, p, member, taskGrant.Claim.ExecutionID, "int-confirm-run")
		cursor := fetchProjectEvents(t, f.http.URL, p.ID(), "").Cursor

		grant, err := p.ClaimIntegration(t.Context(), "claim-int-1", input, owner)
		if err != nil {
			t.Fatal(err)
		}
		proof := client.Claim{Token: grant.Token, Generation: grant.Integration.Generation}

		obs, err := p.IntegrationObservation(t.Context(), grant.Integration.ID)
		if err != nil {
			t.Fatal(err)
		}
		pushing, err := p.IntegrationAction(t.Context(), "push-int-1", grant.Integration.ID, api.IntegrationCommand{
			Action:            "pushing",
			ExpectedRevision:  grant.Integration.Revision,
			ObservedTarget:    input.ExpectedTarget,
			ObservationTicket: obs.Ticket,
		}, proof)
		if err != nil {
			t.Fatal(err)
		}

		obs, err = p.IntegrationObservation(t.Context(), grant.Integration.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.IntegrationAction(t.Context(), "confirm-int-1", grant.Integration.ID, api.IntegrationCommand{
			Action:            "confirm",
			ExpectedRevision:  pushing.Revision,
			ObservedTarget:    input.Commit,
			ObservedAt:        time.Now().UTC(),
			ObservationTicket: obs.Ticket,
			Edges:             []api.IntegrationEdge{{Ancestor: input.Commit, Descendant: input.Commit}},
		}, proof); err != nil {
			t.Fatal(err)
		}

		page := fetchProjectEvents(t, f.http.URL, p.ID(), cursor)
		type step struct {
			evType    string
			prevState string
			state     string
		}
		var got []step
		for _, ev := range page.Events {
			if ev.SubjectKind == "integration" && ev.SubjectID == grant.Integration.ID {
				got = append(got, step{evType: ev.Type, prevState: ev.PrevState, state: ev.State})
			}
		}
		want := []step{
			{evType: api.EventTypeIntegrationChanged, prevState: "", state: "reserved"},
			{evType: api.EventTypeIntegrationChanged, prevState: "reserved", state: "pushing"},
			{evType: api.EventTypeIntegrationConfirmed, prevState: "pushing", state: "integrated"},
		}
		if !slices.Equal(got, want) {
			t.Fatalf("integration transitions = %+v, want %+v", got, want)
		}
	})

	t.Run("release after pushing records prev_state pushing and state uncertain", func(t *testing.T) {
		f := newFixture(t)
		p := f.project("host-a")
		member, taskGrant := integrationTask(t, f, p, "host-a", "int-release-prev")
		owner := client.Claim{Token: taskGrant.Token, Generation: taskGrant.Claim.Generation}
		input := integrationInput(t, p, member, taskGrant.Claim.ExecutionID, "int-release-run")
		cursor := fetchProjectEvents(t, f.http.URL, p.ID(), "").Cursor

		grant, err := p.ClaimIntegration(t.Context(), "claim-int-2", input, owner)
		if err != nil {
			t.Fatal(err)
		}
		proof := client.Claim{Token: grant.Token, Generation: grant.Integration.Generation}

		obs, err := p.IntegrationObservation(t.Context(), grant.Integration.ID)
		if err != nil {
			t.Fatal(err)
		}
		pushing, err := p.IntegrationAction(t.Context(), "push-int-2", grant.Integration.ID, api.IntegrationCommand{
			Action:            "pushing",
			ExpectedRevision:  grant.Integration.Revision,
			ObservedTarget:    input.ExpectedTarget,
			ObservationTicket: obs.Ticket,
		}, proof)
		if err != nil {
			t.Fatal(err)
		}

		obs, err = p.IntegrationObservation(t.Context(), grant.Integration.ID)
		if err != nil {
			t.Fatal(err)
		}
		released, err := p.IntegrationAction(t.Context(), "release-int-2", grant.Integration.ID, api.IntegrationCommand{
			Action:            "release",
			ExpectedRevision:  pushing.Revision,
			ObservedTarget:    input.ExpectedTarget,
			ObservationTicket: obs.Ticket,
			Decision:          "release uncertain push after inspecting remote",
		}, proof)
		if err != nil || released.Phase != "uncertain" {
			t.Fatalf("release after pushing = %+v, err=%v", released, err)
		}

		page := fetchProjectEvents(t, f.http.URL, p.ID(), cursor)
		type step struct {
			evType    string
			prevState string
			state     string
		}
		var got []step
		for _, ev := range page.Events {
			if ev.SubjectKind == "integration" && ev.SubjectID == grant.Integration.ID {
				got = append(got, step{evType: ev.Type, prevState: ev.PrevState, state: ev.State})
			}
		}
		want := []step{
			{evType: api.EventTypeIntegrationChanged, prevState: "", state: "reserved"},
			{evType: api.EventTypeIntegrationChanged, prevState: "reserved", state: "pushing"},
			{evType: api.EventTypeIntegrationChanged, prevState: "pushing", state: "uncertain"},
		}
		if !slices.Equal(got, want) {
			t.Fatalf("integration release transitions = %+v, want %+v", got, want)
		}
	})
}
