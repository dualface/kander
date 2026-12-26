package server_test

import (
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestIntegrationFactsRefuseADoneStandaloneCardWithoutDelivery(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	ctx := t.Context()
	member, grant := integrationTask(t, f, p, "host-a", "done-standalone")
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	integrate(t, p, integrationInput(t, p, member, grant.Claim.ExecutionID, "done-standalone-integration"), "done-standalone", proof)
	done, err := p.Move(ctx, "complete-done-standalone", member.TaskID, api.Move{State: "done", Result: "completed", DeliveryCommit: member.DeliveryCommit}, &proof)
	testassert.False(t, err != nil || done.State != "done", "completion: %+v %v", done, err)

	request := integrationInput(t, p, member, grant.Claim.ExecutionID, "done-standalone-again")
	request.Members = []api.IntegrationMember{{TaskID: member.TaskID, Revision: done.Revision, Generation: member.Generation}}
	err = f.srv.IntegrationFacts(p.ID(), request)
	testassert.False(t, !api.IsCode(err, api.CodeEvidenceIncomplete) || !strings.Contains(err.Error(), "a remaining member has no frozen delivery"), "service refusal: %v", err)
}

func integrate(t *testing.T, p *client.Project, input api.IntegrationRequest, key string, owner client.Claim) api.Integration {
	t.Helper()
	grant, err := p.ClaimIntegration(t.Context(), key+"-claim", input, owner)
	testassert.NoErr(t, err)

	proof := client.Claim{Token: grant.Token, Generation: grant.Integration.Generation}
	observation, err := p.IntegrationObservation(t.Context(), grant.Integration.ID)
	testassert.NoErr(t, err)

	pushing, err := p.IntegrationAction(t.Context(), key+"-pushing", grant.Integration.ID, api.IntegrationCommand{Action: "pushing", ExpectedRevision: grant.Integration.Revision, ObservedTarget: input.ExpectedTarget, ObservationTicket: observation.Ticket}, proof)
	testassert.NoErr(t, err)

	if observation, err = p.IntegrationObservation(t.Context(), grant.Integration.ID); err != nil {
		t.Fatal(err)
	}
	done, err := p.IntegrationAction(t.Context(), key+"-confirm", grant.Integration.ID, api.IntegrationCommand{Action: "confirm", ExpectedRevision: pushing.Revision, ObservedTarget: input.Commit, ObservedAt: time.Now().UTC(), ObservationTicket: observation.Ticket, Edges: []api.IntegrationEdge{{Ancestor: input.Commit, Descendant: input.Commit}}}, proof)
	testassert.False(t, err != nil || done.Phase != "integrated", "integration: %+v %v", done, err)

	return done
}
