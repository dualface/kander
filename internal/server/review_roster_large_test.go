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
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestLargeReviewRosterRequiresEveryHolder(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	raw := httptest.NewServer(f.srv.Handler())
	defer raw.Close()
	c, err := client.New(raw.URL, "roster-host")
	testassert.NoErr(t, err)

	info, err := c.Register(ctx, "demo", "git@example.invalid:demo.git")
	testassert.NoErr(t, err)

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
		testassert.NoErr(t, err)

		basis[i] = api.PublicationMember{TaskID: m.taskID, Revision: card.Revision, Generation: m.grant.Claim.Generation}
	}
	req, lease := claimGroupCoordinator(t, p, group, ids)
	w := &coordWorld{t: t, f: f, coordinator: p, tasks: ids, lease: lease, request: req}
	plan := w.plan("large-joint-plan", required(), coordBase, coordTarget, ids...)
	payload, err := json.Marshal(plan)
	testassert.NoErr(t, err)

	proposal := api.PublicationPrepare{ID: "large-joint", Operation: "review-plan", Payload: payload, Members: basis}
	differential := f.project("roster-host")
	pub, err := differential.PreparePublication(ctx, proposal)
	testassert.False(t, err != nil || len(pub.Approvals) != 0 || !slices.Equal(pub.Members, basis), "large proposal: members %d, approvals %d, %v", len(pub.Members), len(pub.Approvals), err)

	auth := &client.Claim{PublicationID: pub.ID}
	for i, member := range pub.Members {
		if i == size-1 {
			_, err := p.ReviewPlan(ctx, "", plan, auth)
			testassert.False(t, !api.IsCode(err, api.CodeEvidenceIncomplete) || !strings.Contains(err.Error(), member.TaskID), "publication with last holder missing: %v", err)
		}
		g := grants[member.TaskID]
		ack, err := p.ConfirmPublication(ctx, pub.ID, api.PublicationApproval{TaskID: member.TaskID, Revision: member.Revision, Generation: member.Generation, Digest: pub.Digest}, client.Claim{Token: g.Token, Generation: g.Claim.Generation})
		testassert.False(t, err != nil || len(ack.Approvals) != i+1, "confirm holder %d: approvals %d, %v", i, len(ack.Approvals), err)
	}
	testassert.NoErr(t, testassert.ErrOf(p.ReviewPlan(ctx, "large-reviewed-plan", plan, auth)))

	for _, member := range basis {
		card, err := p.Show(ctx, member.TaskID)
		testassert.False(t, err != nil || card.Revision != member.Revision+1, "joint publication on %s: revision %d, %v", member.TaskID, card.Revision, err)
	}
	batch := plan.Batches[0].BatchID
	run := w.finalize(w.prepareRun("roster-pmqa", batch, 0, required()), cleanReviewReport)
	publishAssigned(t, w, run, map[string][]string{})
	w.closeBatch(batch, map[string]board.ReviewRoleConclusion{"PMQA": {RunID: run.RunID, PassedAt: coordTarget, Basis: "reviewed joint roster"}})
	retry, err := differential.PreparePublication(ctx, proposal)
	testassert.False(t, err != nil || retry.Status != "published" || len(retry.Approvals) != size || !slices.Equal(retry.Members, pub.Members), "completed proposal retry: status %s, approvals %d, %v", retry.Status, len(retry.Approvals), err)

	in := groupDeliverInput(t, p, group, req.ExecutionID, "roster-live-delivery", coordBase, coordTarget, members)
	final := integrate(t, p, in, "all-contributors", client.Claim{Token: lease.Token, Generation: lease.Claim.Generation})
	testassert.Eq(t, len(final.Request.Members), size, "integration lost contributing members: %d", len(final.Request.Members))

	for i, member := range final.Request.Members {
		holder := client.Claim{Token: grants[member.TaskID].Token, Generation: member.Generation}
		round := wrapUpRound(t, p, member, final, fmt.Sprintf("wrap-contributor-%03d", i))
		dispatch, err := p.DispatchAction(ctx, "", member.TaskID, "prepare", api.DispatchCommand{Input: &round, CardRevision: member.Revision}, holder)
		testassert.NoErr(t, err, "wrap-up %d: %v", i, err)
		testassert.NoErr(t, testassert.ErrOf(p.Move(ctx, "", member.TaskID, api.Move{State: "working", Authorization: dispatch.Authorization}, &holder)))

		card, err := p.Move(ctx, "", member.TaskID, api.Move{State: "done", Result: "completed", DeliveryCommit: coordTarget, Authorization: dispatch.Authorization}, &holder)
		testassert.False(t, err != nil || card.State != "done", "member %d finished in %s: %v", i, card.State, err)
	}
}
