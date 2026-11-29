package remote_test

import (
	"encoding/json"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/remote"
)

// The policy revision a joint plan sends on the wire is no part of the
// confirmed material: the publication keeps the ID of the payload without it,
// and the server stores that payload.
func TestJointPublicationKeepsItsIdentityWithoutThePolicyRevision(t *testing.T) {
	t.Setenv(remote.EnvExecutionID, "")
	a, b, ids := publicationSessions(t)
	values := json.RawMessage(`{"git":{"branch_mode":"main-develop"},"review_stages":{"large":{"PMQA":"auto","Security":"auto"},"small":{"PMQA":"auto","Security":"auto"}},"agent_language":"en","issue":{"result_on_done":"auto"}}`)
	if _, err := a.Project.PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{Values: values, Submitter: "Dev"}); err != nil {
		t.Fatal(err)
	}
	if err := a.RefreshPolicy(t.Context()); err != nil {
		t.Fatal(err)
	}
	revision := a.PolicyRevision()
	if revision == 0 {
		t.Fatal("the policy has no revision")
	}
	plan := board.ReviewPlan{Schema: 1, PlanID: "policy-plan", Author: "coordinator", Basis: "wire revision", CWD: "/host-a/clone", ReportLanguage: "en", TaskIDs: ids, Batches: []board.ReviewPlanBatch{{BatchID: "policy-batch", TaskIDs: ids, Base: "N/A", TargetCommit: "N/A", Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"}}}}
	want, err := remote.PublicationID(t.Context(), a, "review-plan", plan, ids)
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.ReviewAuthority(t.Context(), "review-plan", plan, ids)
	if id := pendingPublicationID(t, err); id != want {
		t.Fatalf("pending publication %s, want %s", id, want)
	}
	if _, err := b.ConfirmReviewPublication(t.Context(), want, ids[1]); err != nil {
		t.Fatal(err)
	}
	proof, err := a.ReviewAuthority(t.Context(), "review-plan", plan, ids)
	if err != nil {
		t.Fatal(err)
	}
	if proof.PublicationID != want {
		t.Fatalf("proof publication %s, want %s", proof.PublicationID, want)
	}
	sent, err := proof.WithPolicyRevision(revision)
	if err != nil {
		t.Fatal(err)
	}
	plan.PolicyRevision = revision
	if _, err := a.Project.ReviewPlan(t.Context(), client.NewKey(), plan, sent); err != nil {
		t.Fatalf("the joint plan with the wire revision was refused: %v", err)
	}
	published, err := a.Project.Publication(t.Context(), want)
	if err != nil || published.Status != "published" {
		t.Fatalf("publication: %+v %v", published, err)
	}
	var stored map[string]json.RawMessage
	if err := json.Unmarshal(published.Payload, &stored); err != nil {
		t.Fatal(err)
	}
	if _, found := stored["policy_revision"]; found {
		t.Fatalf("the stored payload carries the wire revision: %s", published.Payload)
	}
}
