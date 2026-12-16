package server_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestGroupCanDeliverAfterReopeningPrunedWithdrawal(t *testing.T) {
	t.Parallel()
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
	interruptedDocs := map[string][]byte{}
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
		testassert.NoErr(t, testassert.ErrOf(p.ReviewPlan(ctx, "", plan, claim)))

		root, err := f.srv.BoardRoot(p.ID())
		testassert.NoErr(t, err)

		dirs := []string{"tracked-cycles"}
		if cut == "reuse retired plan ID" {
			dirs = nil
		}
		if cut == "retired plan pointer and marker" || cut == "legacy partial cleanup" || cut == "reuse with retired pointer" || parallel {
			dirs = append(dirs, "task-plans")
		}
		if len(dirs) > 0 {
			testassert.NoErr(t, board.WithReadOnlySnapshot(root, func(r *board.ReadTx) error {
				for _, dir := range dirs {
					docPath := dir + "/" + oldID + ".json"
					data, ok, err := r.ReadGroupDocument("00000000-review-archive-group", docPath)
					if err != nil {
						return err
					}
					if !ok {
						t.Fatalf("missing group doc %s", docPath)
					}
					interruptedDocs[docPath] = data
				}
				return nil
			}))
		}
	}
	exit, err := p.Move(ctx, "", oldID, api.Move{State: "archived", Result: "cancelled", Reason: "withdraw scope", Decision: "withdraw-old"}, claim)
	testassert.False(t, err != nil || exit.State != "archived" || board.MetadataFrom(exit.Text, board.FieldResult) != "cancelled", "authorized withdrawal: %+v %v", exit, err)

	peer := startGroupMember(t, f, p, "member", "new-member", group, coordTarget, false)
	root, err := f.srv.BoardRoot(p.ID())
	testassert.NoErr(t, err)

	f.stop()
	if cut == "legacy partial cleanup" || len(interruptedDocs) > 0 {
		store, err := board.OpenStore(root)
		testassert.NoErr(t, err)

		if err := store.Write(ctx, func(tx *board.Tx) error {
			if cut == "legacy partial cleanup" {
				raw, ok, err := tx.ReadGroupDocument("00000000-prune-group", "receipts/"+oldID+".json")
				if err != nil || !ok {
					t.Fatalf("read prune receipt: %v %v", ok, err)
				}
				var receipt map[string]json.RawMessage
				if err := json.Unmarshal(raw, &receipt); err != nil {
					return err
				}
				withdrawal, ok := receipt["withdrawal"]
				if !ok {
					t.Fatal("fixture has no original withdrawal")
				}
				delete(receipt, "withdrawal")
				legacy, err := json.Marshal(receipt)
				if err != nil {
					return err
				}
				if err := tx.PutGroupDocument("00000000-prune-group", "receipts/"+oldID+".json", legacy); err != nil {
					return err
				}
				interruptedDocs["exclusions/"+oldID+".json"] = withdrawal
			}
			for docPath, data := range interruptedDocs {
				if _, exists, err := tx.ReadGroupDocument("00000000-review-archive-group", docPath); err != nil || exists {
					t.Fatalf("doc survived ordinary cleanup: %s exists=%v err=%v", docPath, exists, err)
				}
				if err := tx.PutGroupDocument("00000000-review-archive-group", docPath, data); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			_ = store.Close()
			t.Fatal(err)
		}
		testassert.NoErr(t, store.Close())
	}
	f = start(t, f.dir, f.clock)
	p = f.project("member")
	raw, err := p.ReviewProgress(ctx, oldID)
	testassert.NoErr(t, err)

	var progress board.ReviewProgress
	testassert.NoErr(t, json.Unmarshal(raw, &progress))
	testassert.False(t, progress.Status != "excluded" || progress.Exclusion == nil || progress.Exclusion.Decision != "withdraw-old", "lost authorized withdrawal: %+v", progress)

	remaining, err := p.ReviewRemaining(ctx, []string{oldID, peer.taskID})
	testassert.False(t, err != nil || !slices.Equal(remaining, []string{peer.taskID}), "remaining: %v %v", remaining, err)

	members := []string{peer.taskID}
	cwd, holder := "project:"+p.ID(), peer.claim()
	plan := board.ReviewPlan{Schema: 1, PlanID: "reopened-plan", Sealed: !parallel, Author: "codex", Basis: "review contributor", CWD: cwd, ReportLanguage: "en", TaskIDs: members, Batches: []board.ReviewPlanBatch{{BatchID: "reopened-batch", TaskIDs: members, Base: coordBase, TargetCommit: coordTarget, Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: repository"}}}}
	if cut == "reuse retired plan ID" || cut == "reuse with retired pointer" || parallel {
		plan.PlanID = "retired-plan"
	}
	testassert.NoErr(t, testassert.ErrOf(p.ReviewPlan(ctx, "", plan, &holder)))

	if parallel {
		testassert.False(t, oldID >= peer.taskID, "the retired pointer must be visited before the live plan")

		next := startGroupMember(t, f, p, "member", "third-member", group, coordTarget, false)
		c := next.claim()
		plan.PlanID = "parallel-plan"
		plan.TaskIDs = []string{next.taskID}
		plan.Batches[0].TaskIDs = plan.TaskIDs
		plan.Batches[0].BatchID = "parallel-batch"
		if _, err = p.ReviewPlan(ctx, "", plan, &c); err == nil || !strings.Contains(err.Error(), "retired-plan") {
			t.Fatalf("expected refusal naming the live unsealed plan, got %v", err)
		}
		testassert.NoErr(t, board.WithReadOnlySnapshot(root, func(r *board.ReadTx) error {
			for _, name := range []string{"plans/parallel-plan", "batches/parallel-batch", "task-plans/" + next.taskID} {
				if _, exists, err := r.ReadGroupDocument("00000000-review-archive-group", name+".json"); err != nil || exists {
					t.Fatalf("refused plan left %s: exists=%v err=%v", name, exists, err)
				}
			}
			return nil
		}))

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
	testassert.NoErr(t, err, "cannot deliver reopened group")

	confirmGroupIntegration(t, f, p, grant, coordBase, coordTarget)
	receipt, err := p.TaskIntegration(ctx, peer.taskID)
	testassert.False(t, err != nil || receipt.Phase != "integrated", "missing receipt: %s %v", receipt.Phase, err)

	wrap := wrapUpRound(t, p, contributor, receipt, "reopened-wrap")
	prepared, err := p.DispatchAction(ctx, "", peer.taskID, "prepare", api.DispatchCommand{Input: &wrap, CardRevision: contributor.Revision}, holder)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(p.Move(ctx, "", peer.taskID, api.Move{State: "working", Authorization: prepared.Authorization}, &holder)))

	done, err := p.Move(ctx, "", peer.taskID, api.Move{State: "done", Result: "completed", DeliveryCommit: coordTarget, Authorization: prepared.Authorization}, &holder)
	testassert.False(t, err != nil || done.State != "done", "completion: %s %v", done.State, err)

	original, err := p.Show(ctx, oldID)
	if err != nil || original.State != "archived" || original.Revision != exit.Revision || original.Text != exit.Text {
		t.Fatal("group delivery changed the cancelled card", err)
	}
}
