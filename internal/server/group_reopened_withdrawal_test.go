package server_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

func TestGroupCanDeliverAfterReopeningPrunedWithdrawal(t *testing.T) {
	for _, cut := range []string{"unplanned", "retired plan pointer and marker", "retired marker only", "legacy partial cleanup", "reuse retired plan ID", "reuse with retired pointer", "parallel after reuse"} {
		t.Run(cut, func(t *testing.T) { checkReopenedGroupDelivery(t, cut) })
	}
}

func checkReopenedGroupDelivery(t *testing.T, cut string) {
	t.Helper()
	parallel := cut == "parallel after reuse"
	f := newFixture(t)
	p, ctx := f.project("member"), t.Context()
	const group = "20261209-reopened-group"
	var oldID string
	var claim *client.Claim
	interruptedFiles := map[string][]byte{}
	if cut == "unplanned" {
		oldID = backlogTask(t, p, "old-member", group).TaskID
	} else {
		first := startGroupMember(t, f, p, "member", "former-member", group, coordTarget, false)
		oldID = first.taskID
		c := first.claim()
		claim = &c
		ids := []string{oldID}
		plan := board.ReviewPlan{Schema: 1, PlanID: "retired-plan", Author: "member", Basis: "prior review",
			CWD: "project:" + p.ID(), ReportLanguage: "en", TaskIDs: ids, Batches: []board.ReviewPlanBatch{{BatchID: "retired-batch", TaskIDs: ids, Base: coordBase, TargetCommit: coordTarget, Requirements: notApplicable()}}}
		if _, err := p.ReviewPlan(ctx, "", plan, claim); err != nil {
			t.Fatal(err)
		}
		root, err := f.srv.BoardRoot(p.ID())
		if err != nil {
			t.Fatal(err)
		}
		dirs := []string{"tracked-cycles"}
		if cut == "reuse retired plan ID" {
			dirs = nil
		}
		if cut == "retired plan pointer and marker" || cut == "legacy partial cleanup" || cut == "reuse with retired pointer" || parallel {
			dirs = append(dirs, "task-plans")
		}
		for _, dir := range dirs {
			path := filepath.Join(root, ".kander", "groups", "00000000-review-archive-group", dir, oldID+".json")
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			interruptedFiles[path] = data
		}
	}
	exit, err := p.Move(ctx, "", oldID, api.Move{State: "archived", Result: "cancelled", Reason: "withdraw scope", Decision: "withdraw-old"}, claim)
	if err != nil || exit.State != "archived" || board.MetadataFrom(exit.Text, board.FieldResult) != "cancelled" {
		t.Fatalf("authorized withdrawal: %+v %v", exit, err)
	}
	peer := startGroupMember(t, f, p, "member", "new-member", group, coordTarget, false)
	root, err := f.srv.BoardRoot(p.ID())
	if err != nil {
		t.Fatal(err)
	}
	f.stop()
	if cut == "legacy partial cleanup" {
		// An older release wrote the removed plan names before unlinking
		// the pointer, marker and exclusion. Restore that exact disk shape.
		groups := filepath.Join(root, ".kander", "groups")
		path := filepath.Join(groups, "00000000-prune-group", "receipts", oldID+".json")
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var receipt map[string]json.RawMessage
		if err = json.Unmarshal(raw, &receipt); err != nil {
			t.Fatal(err)
		}
		withdrawal, ok := receipt["withdrawal"]
		if !ok {
			t.Fatal("fixture has no original withdrawal")
		}
		delete(receipt, "withdrawal")
		legacy, err := json.Marshal(receipt)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, legacy, 0600); err != nil {
			t.Fatal(err)
		}
		interruptedFiles[filepath.Join(groups, "00000000-review-archive-group", "exclusions", oldID+".json")] = withdrawal
	}
	for path, data := range interruptedFiles {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("file survived ordinary cleanup: %s %v", path, err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	f = start(t, f.dir, f.clock)
	p = f.project("member")
	raw, err := p.ReviewProgress(ctx, oldID)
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
	remaining, err := p.ReviewRemaining(ctx, []string{oldID, peer.taskID})
	if err != nil || !slices.Equal(remaining, []string{peer.taskID}) {
		t.Fatalf("remaining: %v %v", remaining, err)
	}
	members := []string{peer.taskID}
	cwd, holder := "project:"+p.ID(), peer.claim()
	plan := board.ReviewPlan{Schema: 1, PlanID: "reopened-plan", Sealed: !parallel, Author: "codex", Basis: "review contributor", CWD: cwd, ReportLanguage: "en", TaskIDs: members, Batches: []board.ReviewPlanBatch{{BatchID: "reopened-batch", TaskIDs: members, Base: coordBase, TargetCommit: coordTarget, Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: repository"}}}}
	if cut == "reuse retired plan ID" || cut == "reuse with retired pointer" || parallel {
		plan.PlanID = "retired-plan"
	}
	if _, err = p.ReviewPlan(ctx, "", plan, &holder); err != nil {
		t.Fatal(err)
	}
	if parallel {
		if oldID >= peer.taskID {
			t.Fatal("the retired pointer must be visited before the live plan")
		}
		next := startGroupMember(t, f, p, "member", "third-member", group, coordTarget, false)
		c := next.claim()
		plan.PlanID = "parallel-plan"
		plan.TaskIDs = []string{next.taskID}
		plan.Batches[0].TaskIDs = plan.TaskIDs
		plan.Batches[0].BatchID = "parallel-batch"
		if _, err = p.ReviewPlan(ctx, "", plan, &c); err == nil || !strings.Contains(err.Error(), "retired-plan") {
			t.Fatalf("expected refusal naming the live unsealed plan, got %v", err)
		}
		for _, name := range []string{"plans/parallel-plan", "batches/parallel-batch", "task-plans/" + next.taskID} {
			path := filepath.Join(root, ".kander", "groups", "00000000-review-archive-group", name+".json")
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("refused plan left %s: %v", name, err)
			}
		}
		return
	}
	closeNABatchOverHTTP(t, p, "reopened-batch", cwd, coordTarget, &holder)
	req, lease := claimGroupCoordinator(t, p, group, []string{oldID, peer.taskID})
	in := groupDeliverInput(t, p, group, req.ExecutionID, "reopen-delivery", coordBase, coordTarget, []groupDeliveryMember{{taskID: oldID, done: true}, peer})
	contributor := in.Members[1]
	if cut == "reuse with retired pointer" {
		slices.Reverse(in.Members)
	}
	grant, err := p.ClaimIntegration(ctx, "reopen", in, client.Claim{Generation: lease.Claim.Generation, Token: lease.Token})
	if err != nil {
		t.Fatalf("cannot deliver reopened group: %v", err)
	}
	confirmGroupIntegration(t, f, p, grant, coordBase, coordTarget)
	receipt, err := p.TaskIntegration(ctx, peer.taskID)
	if err != nil || receipt.Phase != "integrated" {
		t.Fatalf("missing receipt: %s %v", receipt.Phase, err)
	}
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
	original, err := p.Show(ctx, oldID)
	if err != nil || original.State != "archived" || original.Revision != exit.Revision || original.Text != exit.Text {
		t.Fatal("group delivery changed the cancelled card", err)
	}
}
