package server_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestCompletionSkipsVoidPredecessorInNoDeliverySpan(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	const group = "20261208-void-predecessor-group"
	peer := todoTask(t, p, "void-predecessor", group)
	live := todoTask(t, p, "live-no-delivery", group)
	one, err := claim(t, p, peer.TaskID, "host-a")
	testassert.NoErr(t, err)

	two, err := claim(t, p, live.TaskID, "host-a")
	testassert.NoErr(t, err)

	old := &client.Claim{Token: one.Token, Generation: one.Claim.Generation}
	own := &client.Claim{Token: two.Token, Generation: two.Claim.Generation}
	anchor := strings.Repeat("b", 40)
	sha := strings.Repeat("a", 40)
	cwd := "project:" + p.ID()
	plan := board.ReviewPlan{
		Schema: 1, Sealed: true, PlanID: "void-before-empty", Author: "codex",
		Basis: "test", CWD: cwd, ReportLanguage: "en", TaskIDs: []string{peer.TaskID, live.TaskID},
		Batches: []board.ReviewPlanBatch{{BatchID: "void-first", TaskIDs: []string{peer.TaskID}, Base: anchor, TargetCommit: sha, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: test"}}, {BatchID: "empty-second", PreviousBatchID: "void-first", TaskIDs: []string{live.TaskID}, Base: sha, TargetCommit: sha, Requirements: map[string]string{"PMQA": "N/A: test", "Security": "N/A: test"}}},
	}
	ctx := t.Context()
	payload, err := json.Marshal(plan)
	testassert.NoErr(t, err)

	pub, err := p.PreparePublication(ctx, api.PublicationPrepare{
		ID: "void-plan-publication", Operation: "review-plan", Payload: payload,
		Members: []api.PublicationMember{{TaskID: peer.TaskID, Revision: one.Task.Revision, Generation: old.Generation}, {TaskID: live.TaskID, Revision: two.Task.Revision, Generation: own.Generation}},
	})
	testassert.NoErr(t, err)

	holders := map[string]*client.Claim{peer.TaskID: old, live.TaskID: own}
	for _, m := range pub.Members {
		approval := api.PublicationApproval{TaskID: m.TaskID, Revision: m.Revision, Generation: m.Generation, Digest: pub.Digest}
		testassert.NoErr(t, testassert.ErrOf(p.ConfirmPublication(ctx, pub.ID, approval, *holders[m.TaskID])))
	}
	testassert.NoErr(t, testassert.ErrOf(p.ReviewPlan(ctx, "", plan, &client.Claim{PublicationID: pub.ID})))
	testassert.NoErr(t, testassert.ErrOf(p.Move(ctx, "", peer.TaskID, api.Move{State: "archived", Result: "cancelled", Reason: "scope withdrawn", Decision: "fixture"}, old)))

	if got, err := f.srv.CompletionEvidence(p.ID(), live.TaskID, two.Claim.Generation); err == nil {
		t.Fatalf("open surviving batch permitted completion: %+v", got)
	}
	raw, err := p.ReviewAggregate(ctx, "", "empty-second", own)
	testassert.NoErr(t, err)

	var view board.ReviewBatchView
	testassert.NoErr(t, json.Unmarshal(raw, &view))

	request := board.ReviewCloseRequest{BatchID: "empty-second", ExpectedRevision: view.Batch.Revision, ViewHash: board.ReviewViewDigest(view), Author: "codex", Roles: map[string]board.ReviewRoleConclusion{}}
	edges, _, err := board.ReviewClosureEdges(view, request)
	testassert.NoErr(t, err)

	evidence := board.ReviewGitEvidence{CWD: cwd, Head: sha, NoDelivery: true, ObservedHead: sha, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}
	testassert.NoErr(t, testassert.ErrOf(p.ReviewClose(ctx, "", map[string]any{"request": request, "evidence": evidence}, own)))

	got, err := f.srv.CompletionEvidence(p.ID(), live.TaskID, two.Claim.Generation)
	testassert.False(t, err != nil || got.Phase != "not-applicable", "void predecessor blocked receipt exemption: %+v, %v", got, err)

	viewReceipt, err := p.TaskIntegration(ctx, live.TaskID)
	testassert.False(t, err != nil || viewReceipt.Phase != "not-applicable" || len(viewReceipt.Request.Members) != 1 || viewReceipt.Request.Members[0].Generation != two.Claim.Generation, "receipt view: %+v, %v", viewReceipt, err)

	dbPath := filepath.Join(f.dir, "projects", api.ProjectDirName("demo"), board.ProjectStoreFilename)
	var reviewRange board.ReviewGitEdge
	err = board.WithReadOnlySnapshot(dbPath, func(r *board.ReadTx) error {
		var e error
		reviewRange, e = r.DispatchReviewRange(live.TaskID)
		return e
	})
	testassert.False(t, err != nil || reviewRange.Ancestor != anchor || reviewRange.Descendant != sha, "review range lost the original Git anchor: %+v, %v", reviewRange, err)

	recordNoResiduals(t, p, live.TaskID, *own)
	testassert.NoErr(t, testassert.ErrOf(p.Move(ctx, "", live.TaskID, api.Move{State: "done", Result: "completed"}, own)), "complete the surviving member")
}
