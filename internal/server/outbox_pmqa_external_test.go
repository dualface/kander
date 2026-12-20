package server_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

func fetchProjectEvents(t *testing.T, baseURL, projectID, after string) api.EventPage {
	t.Helper()
	endpoint := baseURL + "/api/v1/projects/" + projectID + "/events?wait=0"
	if after != "" {
		endpoint += "&cursor=" + after
	}
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	testassert.NoErr(t, err)

	req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	resp, err := http.DefaultClient.Do(req)
	testassert.NoErr(t, err)

	defer func() { _ = resp.Body.Close() }()
	testassert.Eq(t, resp.StatusCode, http.StatusOK, "GET %s status = %d, want 200", endpoint, resp.StatusCode)

	var page api.EventPage
	testassert.NoErr(t, json.NewDecoder(resp.Body).Decode(&page))

	return page
}

func TestPMQA010IntegrationEventsPopulatePrevState(t *testing.T) {
	t.Parallel()
	t.Run("claim pushing confirm emits prev_state transitions", func(t *testing.T) {
		f := newFixture(t)
		p := f.project("host-a")
		member, taskGrant := integrationTask(t, f, p, "host-a", "int-confirm-prev")
		owner := client.Claim{Token: taskGrant.Token, Generation: taskGrant.Claim.Generation}
		input := integrationInput(t, p, member, taskGrant.Claim.ExecutionID, "int-confirm-run")
		cursor := fetchProjectEvents(t, f.http.URL, p.ID(), "").Cursor

		grant, err := p.ClaimIntegration(t.Context(), "claim-int-1", input, owner)
		testassert.NoErr(t, err)

		proof := client.Claim{Token: grant.Token, Generation: grant.Integration.Generation}

		obs, err := p.IntegrationObservation(t.Context(), grant.Integration.ID)
		testassert.NoErr(t, err)

		pushing, err := p.IntegrationAction(t.Context(), "push-int-1", grant.Integration.ID, api.IntegrationCommand{Action: "pushing", ExpectedRevision: grant.Integration.Revision, ObservedTarget: input.ExpectedTarget, ObservationTicket: obs.Ticket}, proof)
		testassert.NoErr(t, err)

		obs, err = p.IntegrationObservation(t.Context(), grant.Integration.ID)
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(p.IntegrationAction(t.Context(), "confirm-int-1", grant.Integration.ID, api.IntegrationCommand{Action: "confirm", ExpectedRevision: pushing.Revision, ObservedTarget: input.Commit, ObservedAt: time.Now().UTC(), ObservationTicket: obs.Ticket, Edges: []api.IntegrationEdge{{Ancestor: input.Commit, Descendant: input.Commit}}}, proof)))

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
		want := []step{{evType: api.EventTypeIntegrationChanged, prevState: "", state: "reserved"}, {evType: api.EventTypeIntegrationChanged, prevState: "reserved", state: "pushing"}, {evType: api.EventTypeIntegrationConfirmed, prevState: "pushing", state: "integrated"}}
		testassert.True(t, slices.Equal(got, want), "integration transitions = %+v, want %+v", got, want)
	})

	t.Run("release after pushing records prev_state pushing and state uncertain", func(t *testing.T) {
		f := newFixture(t)
		p := f.project("host-a")
		member, taskGrant := integrationTask(t, f, p, "host-a", "int-release-prev")
		owner := client.Claim{Token: taskGrant.Token, Generation: taskGrant.Claim.Generation}
		input := integrationInput(t, p, member, taskGrant.Claim.ExecutionID, "int-release-run")
		cursor := fetchProjectEvents(t, f.http.URL, p.ID(), "").Cursor

		grant, err := p.ClaimIntegration(t.Context(), "claim-int-2", input, owner)
		testassert.NoErr(t, err)

		proof := client.Claim{Token: grant.Token, Generation: grant.Integration.Generation}

		obs, err := p.IntegrationObservation(t.Context(), grant.Integration.ID)
		testassert.NoErr(t, err)

		pushing, err := p.IntegrationAction(t.Context(), "push-int-2", grant.Integration.ID, api.IntegrationCommand{Action: "pushing", ExpectedRevision: grant.Integration.Revision, ObservedTarget: input.ExpectedTarget, ObservationTicket: obs.Ticket}, proof)
		testassert.NoErr(t, err)

		obs, err = p.IntegrationObservation(t.Context(), grant.Integration.ID)
		testassert.NoErr(t, err)

		released, err := p.IntegrationAction(t.Context(), "release-int-2", grant.Integration.ID, api.IntegrationCommand{Action: "release", ExpectedRevision: pushing.Revision, ObservedTarget: input.ExpectedTarget, ObservationTicket: obs.Ticket, Decision: "release uncertain push after inspecting remote"}, proof)
		testassert.False(t, err != nil || released.Phase != "uncertain", "release after pushing = %+v, err=%v", released, err)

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
		want := []step{{evType: api.EventTypeIntegrationChanged, prevState: "", state: "reserved"}, {evType: api.EventTypeIntegrationChanged, prevState: "reserved", state: "pushing"}, {evType: api.EventTypeIntegrationChanged, prevState: "pushing", state: "uncertain"}}
		testassert.True(t, slices.Equal(got, want), "integration release transitions = %+v, want %+v", got, want)
	})
}
