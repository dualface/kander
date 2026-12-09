package server_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
)

// The small two-page request exposes every transport cut without relying on a
// particular holder being the 256th member. The boundary test uses the typed
// client's actual 256-row split.
func TestIntegrationRosterResumesAfterRestart(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	p := f.project("roster-coordinator")
	const group = "20261209-replay-roster-group"
	one := startGroupMember(t, f, f.project("host-a"), "host-a", "replay-a", group, coordTarget, false)
	two := startGroupMember(t, f, f.project("host-b"), "host-b", "replay-b", group, coordTarget, false)
	ids := []string{one.taskID, two.taskID}
	req, lease := claimGroupCoordinator(t, p, group, ids)
	w := &coordWorld{t: t, f: f, coordinator: p, tasks: ids, lease: lease, request: req}
	plan := w.plan("roster-replay-plan", notApplicable(), coordBase, coordTarget)
	if err := w.writePlan(plan, "", w.proof()); err != nil {
		t.Fatal(err)
	}
	w.closeBatch(plan.Batches[0].BatchID, nil)
	input := groupDeliverInput(t, p, group, req.ExecutionID, "replay-delivery", coordBase, coordTarget, []groupDeliveryMember{one, two})
	digest, err := api.IntegrationRosterDigest(input)
	if err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/projects/" + p.ID() + "/integrations/" + api.IntegrationID(input.TargetRef) + "/rosters/" + digest
	head := input
	head.Members, head.Edges = nil, nil
	first := api.IntegrationRosterPart{GroupID: group, ActorExecutionID: input.ActorExecutionID, ExecutionID: input.ExecutionID, Count: 2, Members: input.Members[:1], Edges: input.Edges}
	last := first
	last.Index, last.Members, last.Edges = 1, input.Members[1:], nil
	type reply struct {
		status int
		code   string
		body   []byte
		err    error
	}
	post := func(route, actor, key string, body any) reply {
		b, err := json.Marshal(body)
		if err != nil {
			return reply{err: err}
		}
		r := httptest.NewRequestWithContext(ctx, http.MethodPost, base+route, bytes.NewReader(b))
		r.Header.Set(api.HeaderProtocol, "8")
		r.Header.Set(api.HeaderClientID, actor)
		r.Header.Set(api.HeaderClaimGen, fmt.Sprint(lease.Claim.Generation))
		r.Header.Set(api.HeaderClaimToken, lease.Token)
		r.Header.Set(api.HeaderIdempotencyKey, key)
		response := httptest.NewRecorder()
		f.srv.Handler().ServeHTTP(response, r)
		answer := reply{status: response.Code, body: response.Body.Bytes()}
		if response.Code >= 400 {
			var rejection api.Error
			if err := json.Unmarshal(answer.body, &rejection); err != nil {
				return reply{status: response.Code, body: answer.body, err: err}
			}
			answer.code = rejection.Code
		}
		return answer
	}
	const actor = "roster-coordinator"
	expect := func(got reply, code string) {
		t.Helper()
		if got.err != nil {
			t.Fatalf("invalid HTTP fixture or response: %v, body %s", got.err, got.body)
		}
		if got.code != code || code == "" && got.status != http.StatusOK {
			t.Fatalf("expected %q, got HTTP %d: %s", code, got.status, got.body)
		}
	}
	expect(post("/claim", actor, "replay-grant", head), api.CodeRosterIncomplete)
	expect(post("/parts", actor, "out-of-order", last), api.CodeInvalidRequest)
	expect(post("/parts", actor, "first-page", first), "")
	expect(post("/claim", actor, "replay-grant", head), api.CodeRosterIncomplete)
	for _, id := range ids {
		_, err := p.TaskIntegration(ctx, id)
		expectCode(t, err, api.CodeNotFound)
	}
	dir, clock := f.dir, f.clock
	f.stop()
	f = start(t, dir, clock)
	p = f.project(actor)
	expect(post("/parts", actor, "first-page-retry", first), "")
	changed := first
	changed.Edges = nil
	expect(post("/parts", actor, "changed-page", changed), api.CodeIdempotencyMismatch)
	duplicate := last
	duplicate.Members = first.Members
	expect(post("/parts", actor, "cross-page-duplicate", duplicate), api.CodeInvalidRequest)
	other := last
	other.ExecutionID = "another-delivery"
	expect(post("/parts", actor, "other-execution", other), api.CodeIdempotencyMismatch)
	expect(post("/parts", actor, "last-page", last), "")
	expect(post("/claim", "different-client", "other-subject", head), api.CodeRosterIncomplete)
	wrong := head
	wrong.Commit = coordBase
	expect(post("/claim", actor, "other-material", wrong), api.CodeEvidenceIncomplete)
	for _, id := range ids {
		_, err := p.TaskIntegration(ctx, id)
		expectCode(t, err, api.CodeNotFound)
	}
	// A response can be lost while a second request for the same key arrives.
	var groupCalls sync.WaitGroup
	answers := make([]reply, 2)
	for i := range answers {
		groupCalls.Go(func() { answers[i] = post("/claim", actor, "replay-grant", head) })
	}
	groupCalls.Wait()
	for _, r := range answers {
		if r.err != nil {
			t.Fatal(r.err)
		}
		if r.status < 200 || r.status >= 300 {
			t.Fatalf("concurrent grant: %d %s", r.status, r.body)
		}
	}
	var a, b api.IntegrationGrant
	if json.Unmarshal(answers[0].body, &a) != nil || json.Unmarshal(answers[1].body, &b) != nil || a.Token == "" || !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a.Integration.Request.Members, input.Members) {
		t.Fatal("concurrent grant did not return one complete authorized execution")
	}
	cmd := groupConfirmCommand(t, f, p, a, coordBase, coordTarget)
	proof := client.Claim{Token: a.Token, Generation: a.Integration.Generation}
	var receipts [2]api.Integration
	var failures [2]error
	for i := range receipts {
		groupCalls.Go(func() {
			receipts[i], failures[i] = p.IntegrationAction(ctx, fmt.Sprintf("confirmation-%d", i), a.Integration.ID, cmd, proof)
		})
	}
	groupCalls.Wait()
	if failures[0] != nil || failures[1] != nil || receipts[0].Phase != "integrated" || !reflect.DeepEqual(receipts[0], receipts[1]) {
		t.Fatalf("concurrent confirmation returned different outcomes: %v", failures)
	}
	f.stop()
	f.clock.advance(31 * time.Second)
	f = start(t, dir, clock)
	p = f.project(actor)
	equivalent := cmd
	equivalent.ObservedAt = cmd.ObservedAt.Add(time.Millisecond)
	equivalent.Edges = append([]api.IntegrationEdge{}, cmd.Edges...)
	equivalent.Edges = append(equivalent.Edges, cmd.Edges...)
	original, err := p.IntegrationAction(ctx, "confirm-after-restart", a.Integration.ID, equivalent, proof)
	if err != nil || !reflect.DeepEqual(original, receipts[0]) {
		t.Fatal("equivalent confirmation lost the original after restart and ticket expiry", err)
	}
	wrongTicket := cmd
	wrongTicket.ObservationTicket = "wrong"
	if _, err := p.IntegrationAction(ctx, "wrong-ticket", a.Integration.ID, wrongTicket, proof); err == nil {
		t.Fatal("replayed a confirmation without a signed observation of that revision")
	}
	changedCmd := cmd
	changedCmd.ObservedTarget = coordBase
	if _, err := p.IntegrationAction(ctx, "changed-target", a.Integration.ID, changedCmd, proof); err == nil {
		t.Fatal("replayed a confirmation of different material")
	}
	badProof := proof
	badProof.Token = "wrong-token"
	if _, err := p.IntegrationAction(ctx, "wrong-authority", a.Integration.ID, cmd, badProof); err == nil {
		t.Fatal("replayed a confirmation for the wrong authority")
	}
	for _, id := range ids {
		got, err := p.TaskIntegration(ctx, id)
		if err != nil || got.Phase != "integrated" || got.Request.ExecutionID != input.ExecutionID || len(got.Request.Members) != 2 {
			t.Fatalf("confirmed receipt for %s: %s, %v", id, got.Phase, err)
		}
	}
}
