//go:build kander_large_roster

package server_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

// Exercise the automatic client selection for a real two-page proposal. Every
// member holds a distinct execution and must confirm the same review material.
func TestLargeReviewRosterRequiresEveryHolder(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	raw := httptest.NewServer(f.srv.Handler())
	defer raw.Close()
	c, err := client.New(raw.URL, "roster-host")
	if err != nil {
		t.Fatal(err)
	}
	info, err := c.Register(ctx, "demo", "git@example.invalid:demo.git")
	if err != nil {
		t.Fatal(err)
	}
	p := c.Project(info.ID)
	const group = "20261209-joint-roster-group"
	const size = api.RosterPartLimit + 1
	ids := make([]string, size)
	basis := make(api.CoordinatorBasis, size)
	members := make([]groupDeliveryMember, size)
	grants := make(map[string]api.ClaimGrant, size)
	for i := range size {
		m := startGroupMember(t, f, p, "roster-host", fmt.Sprintf("joint-%03d", i), group, coordTarget, false)
		members[i], ids[i], grants[m.taskID] = m, m.taskID, m.grant
		card, err := p.Show(ctx, m.taskID)
		if err != nil {
			t.Fatal(err)
		}
		basis[i] = api.PublicationMember{TaskID: m.taskID, Revision: card.Revision, Generation: m.grant.Claim.Generation}
	}
	req, lease := claimGroupCoordinator(t, p, group, ids)
	w := &coordWorld{t: t, f: f, coordinator: p, tasks: ids, lease: lease, request: req}
	plan := w.plan("large-joint-plan", required(), coordBase, coordTarget, ids...)
	payload, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	proposal := api.PublicationPrepare{ID: "large-joint", Operation: "review-plan", Payload: payload, Members: basis}
	differential := f.project("roster-host")
	pub, err := differential.PreparePublication(ctx, proposal)
	if err != nil || len(pub.Approvals) != 0 || !slices.Equal(pub.Members, basis) {
		t.Fatalf("large proposal: members %d, approvals %d, %v", len(pub.Members), len(pub.Approvals), err)
	}
	auth := &client.Claim{PublicationID: pub.ID}
	for i, member := range pub.Members {
		if i == size-1 {
			_, err := p.ReviewPlan(ctx, "", plan, auth)
			if !api.IsCode(err, api.CodeEvidenceIncomplete) || !strings.Contains(err.Error(), member.TaskID) {
				t.Fatalf("publication with last holder missing: %v", err)
			}
		}
		g := grants[member.TaskID]
		ack, err := p.ConfirmPublication(ctx, pub.ID, api.PublicationApproval{TaskID: member.TaskID, Revision: member.Revision, Generation: member.Generation, Digest: pub.Digest}, client.Claim{Token: g.Token, Generation: g.Claim.Generation})
		if err != nil || len(ack.Approvals) != i+1 {
			t.Fatalf("confirm holder %d: approvals %d, %v", i, len(ack.Approvals), err)
		}
	}
	if _, err := p.ReviewPlan(ctx, "large-reviewed-plan", plan, auth); err != nil {
		t.Fatal(err)
	}
	for _, member := range basis {
		card, err := p.Show(ctx, member.TaskID)
		if err != nil || card.Revision != member.Revision+1 {
			t.Fatalf("joint publication on %s: revision %d, %v", member.TaskID, card.Revision, err)
		}
	}
	batch := plan.Batches[0].BatchID
	run := w.finalize(w.prepareRun("roster-pmqa", batch, 0, required()), cleanReviewReport)
	publishAssigned(t, w, run, map[string][]string{})
	w.closeBatch(batch, map[string]board.ReviewRoleConclusion{"PMQA": {RunID: run.RunID, PassedAt: coordTarget, Basis: "reviewed joint roster"}})
	retry, err := differential.PreparePublication(ctx, proposal)
	if err != nil || retry.Status != "published" || len(retry.Approvals) != size || !slices.Equal(retry.Members, pub.Members) {
		t.Fatalf("completed proposal retry: status %s, approvals %d, %v", retry.Status, len(retry.Approvals), err)
	}
	in := groupDeliverInput(t, p, group, req.ExecutionID, "roster-live-delivery", coordBase, coordTarget, members)
	final := integrate(t, p, in, "all-contributors", client.Claim{Token: lease.Token, Generation: lease.Claim.Generation})
	if len(final.Request.Members) != size {
		t.Fatalf("integration lost contributing members: %d", len(final.Request.Members))
	}
	for i, member := range final.Request.Members {
		holder := client.Claim{Token: grants[member.TaskID].Token, Generation: member.Generation}
		round := wrapUpRound(t, p, member, final, fmt.Sprintf("wrap-contributor-%03d", i))
		dispatch, err := p.DispatchAction(ctx, "", member.TaskID, "prepare", api.DispatchCommand{Input: &round, CardRevision: member.Revision}, holder)
		if err != nil {
			t.Fatalf("wrap-up %d: %v", i, err)
		}
		if _, err := p.Move(ctx, "", member.TaskID, api.Move{State: "working", Authorization: dispatch.Authorization}, &holder); err != nil {
			t.Fatal(err)
		}
		card, err := p.Move(ctx, "", member.TaskID, api.Move{State: "done", Result: "completed", DeliveryCommit: coordTarget, Authorization: dispatch.Authorization}, &holder)
		if err != nil || card.State != "done" {
			t.Fatalf("member %d finished in %s: %v", i, card.State, err)
		}
	}
}
