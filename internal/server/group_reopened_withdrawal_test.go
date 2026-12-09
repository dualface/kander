package server_test

import (
	"encoding/json"
	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"slices"
	"testing"
)

func TestGroupCanDeliverAfterReopeningPrunedWithdrawal(t *testing.T) {
	f := newFixture(t)
	p, ctx := f.project("member"), t.Context()
	const group = "20261209-reopened-group"
	old := backlogTask(t, p, "old-member", group)
	exit, err := p.Move(ctx, "", old.TaskID, api.Move{State: "archived", Result: "cancelled", Reason: "withdraw scope", Decision: "withdraw-old"}, nil)
	if err != nil || exit.State != "archived" || board.MetadataFrom(exit.Text, board.FieldResult) != "cancelled" {
		t.Fatalf("authorized withdrawal: %+v %v", exit, err)
	}
	f.stop()
	f = start(t, f.dir, f.clock)
	p = f.project("member")
	peer := startGroupMember(t, f, p, "member", "new-member", group, coordTarget, false)
	raw, err := p.ReviewProgress(ctx, old.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	var progress board.ReviewProgress
	if err = json.Unmarshal(raw, &progress); err != nil {
		t.Fatal(err)
	}
	if progress.Status != "excluded" || progress.Exclusion == nil || progress.Exclusion.Decision != "withdraw-old" {
		t.Fatalf("lost authorized withdrawal: %+v", progress)
	}
	remaining, err := p.ReviewRemaining(ctx, []string{old.TaskID, peer.taskID})
	if err != nil || !slices.Equal(remaining, []string{peer.taskID}) {
		t.Fatalf("remaining: %v %v", remaining, err)
	}
	members := []string{peer.taskID}
	cwd, holder := "project:"+p.ID(), peer.claim()
	plan := board.ReviewPlan{Schema: 1, PlanID: "reopened-plan", Sealed: true, Author: "codex", Basis: "review contributor", CWD: cwd, ReportLanguage: "en", TaskIDs: members, Batches: []board.ReviewPlanBatch{{BatchID: "reopened-batch", TaskIDs: members, Base: coordBase, TargetCommit: coordTarget, Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: repository"}}}}
	if _, err = p.ReviewPlan(ctx, "", plan, &holder); err != nil {
		t.Fatal(err)
	}
	closeNABatchOverHTTP(t, p, "reopened-batch", cwd, coordTarget, &holder)
	req, lease := claimGroupCoordinator(t, p, group, []string{old.TaskID, peer.taskID})
	in := groupDeliverInput(t, p, group, req.ExecutionID, "reopen-delivery", coordBase, coordTarget, []groupDeliveryMember{{taskID: old.TaskID, done: true}, peer})
	grant, err := p.ClaimIntegration(ctx, "reopen", in, client.Claim{Generation: lease.Claim.Generation, Token: lease.Token})
	if err != nil {
		t.Fatalf("cannot deliver reopened group: %v", err)
	}
	confirmGroupIntegration(t, f, p, grant, coordBase, coordTarget)
	receipt, err := p.TaskIntegration(ctx, peer.taskID)
	if err != nil || receipt.Phase != "integrated" {
		t.Fatalf("missing receipt: %s %v", receipt.Phase, err)
	}
	contributor := in.Members[1]
	wrap := wrapUpRound(t, p, contributor, receipt, "reopened-wrap")
	prepared, err := p.DispatchAction(ctx, "", peer.taskID, "prepare", api.DispatchCommand{Input: &wrap, CardRevision: contributor.Revision}, holder)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.Move(ctx, "", peer.taskID, api.Move{State: "working", Authorization: prepared.Authorization}, &holder); err != nil {
		t.Fatal(err)
	}
	done, err := p.Move(ctx, "", peer.taskID, api.Move{State: "done", Result: "completed", DeliveryCommit: coordTarget, Authorization: prepared.Authorization}, &holder)
	if err != nil || done.State != "done" {
		t.Fatalf("completion: %s %v", done.State, err)
	}
	original, err := p.Show(ctx, old.TaskID)
	if err != nil || original.State != "archived" || original.Revision != exit.Revision || original.Text != exit.Text {
		t.Fatal("group delivery changed the cancelled card", err)
	}
}
