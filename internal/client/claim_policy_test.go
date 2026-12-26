package client

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dualface/kander/v2/api"
)

// recordReviewBody sends one review write with the claim and returns the body
// the server received.
func recordReviewBody(t *testing.T, claim *Claim) []byte {
	t.Helper()
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c, err := New(srv.URL, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	request := map[string]any{"plan_id": "client-side", "policy_revision": 7}
	if _, err := c.Project("p-1").ReviewPlan(context.Background(), NewKey(), request, claim); err != nil {
		t.Fatal(err)
	}
	return body
}

func TestWithPolicyRevisionSetsOnlyTheRevisionOnTheFrozenPayload(t *testing.T) {
	frozen := json.RawMessage(`{"plan_id":"confirmed","batches":[{"batch_id":"b1","requirements":{"PMQA":"required"}}],"author":"orchestrator"}`)
	claim := &Claim{PublicationID: "review-1", PublicationPayload: frozen, ReviewWriter: "writer", Token: "token", Generation: 3, Members: map[string]api.ClaimProof{"task": {Token: "member", Generation: 2}}}
	original := *claim
	original.PublicationPayload = bytes.Clone(frozen)

	sent, err := claim.WithPolicyRevision(4)
	if err != nil {
		t.Fatal(err)
	}
	if sent == claim {
		t.Fatal("the receiver was returned for a non-zero revision")
	}
	if !bytes.Equal(claim.PublicationPayload, original.PublicationPayload) || claim.ReviewWriter != original.ReviewWriter || claim.PublicationID != original.PublicationID {
		t.Fatalf("the receiver changed: %+v", claim)
	}
	if sent.PublicationID != claim.PublicationID || sent.ReviewWriter != claim.ReviewWriter || sent.Token != claim.Token || sent.Generation != claim.Generation || !maps.Equal(sent.Members, claim.Members) {
		t.Fatalf("the copy lost claim fields: %+v", sent)
	}

	var got, want map[string]json.RawMessage
	if err := json.Unmarshal(recordReviewBody(t, sent), &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(frozen, &want); err != nil {
		t.Fatal(err)
	}
	if string(got["policy_revision"]) != "4" {
		t.Fatalf("wire revision: %s", got["policy_revision"])
	}
	delete(got, "policy_revision")
	if !maps.EqualFunc(got, want, func(a, b json.RawMessage) bool { return bytes.Equal(a, b) }) {
		t.Fatalf("body beside the revision differs from the frozen payload:\n%v\n%v", got, want)
	}
}

func TestWithPolicyRevisionReplacesARevisionAlreadyOnThePayload(t *testing.T) {
	claim := &Claim{PublicationID: "review-1", PublicationPayload: json.RawMessage(`{"plan_id":"confirmed","policy_revision":2}`)}
	sent, err := claim.WithPolicyRevision(5)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(sent.PublicationPayload, &got); err != nil || string(got["policy_revision"]) != "5" || len(got) != 2 {
		t.Fatalf("payload: %s %v", sent.PublicationPayload, err)
	}
}

func TestWithPolicyRevisionKeepsTheRequestWithoutARevision(t *testing.T) {
	frozen := json.RawMessage(`{"plan_id":"confirmed","author":"orchestrator"}`)
	joint := &Claim{PublicationID: "review-1", PublicationPayload: frozen}
	single := &Claim{Token: "token", Generation: 1}
	for name, tc := range map[string]struct {
		claim    *Claim
		revision uint64
	}{
		"revision zero": {joint, 0},
		"no payload":    {single, 3},
		"nil claim":     {nil, 3},
	} {
		t.Run(name, func(t *testing.T) {
			sent, err := tc.claim.WithPolicyRevision(tc.revision)
			if err != nil || sent != tc.claim {
				t.Fatalf("claim was not returned as it is: %+v %v", sent, err)
			}
		})
	}
	// A policy that is not set sends the frozen payload byte for byte.
	sent, err := joint.WithPolicyRevision(0)
	if err != nil {
		t.Fatal(err)
	}
	if body := recordReviewBody(t, sent); !bytes.Equal(body, frozen) {
		t.Fatalf("body %s, frozen %s", body, frozen)
	}
}

func TestWithPolicyRevisionRefusesAPayloadThatIsNotAnObject(t *testing.T) {
	for _, payload := range []string{`"batch-1"`, `null`, `[1]`} {
		claim := &Claim{PublicationID: "review-1", PublicationPayload: json.RawMessage(payload)}
		if sent, err := claim.WithPolicyRevision(1); err == nil {
			t.Fatalf("%s accepted: %s", payload, sent.PublicationPayload)
		}
	}
}
