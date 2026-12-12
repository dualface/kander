package server_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/issue"
)

func testRWReviewRuntimeEvidenceCompactionAndQueries(t *testing.T) {
	ctx := t.Context()
	w := newCoordWorld(t, func(s *worldSpec) { s.working = [2]bool{true, true} })
	for i, id := range w.tasks {
		recordNoResiduals(t, w.hosts[i], id, w.holder(i))
		w.toReview(i)
	}
	boardRoot, err := w.f.srv.BoardRoot(w.coordinator.ID())
	if err != nil {
		t.Fatal(err)
	}

	// GET .../tasks/{task}/deliveries/{commit}.
	card0 := w.show(w.tasks[0])
	deliv, err := w.coordinator.Delivery(ctx, w.tasks[0], card0.Delivery.Commit)
	if err != nil || deliv.Commit != card0.Delivery.Commit || deliv.TaskID != w.tasks[0] {
		t.Fatalf("GET /deliveries/{commit}: %+v %v", deliv, err)
	}

	// POST .../reviews/members (read-only POST query) & GET .../groups/{group}.
	remaining, err := w.coordinator.ReviewRemaining(ctx, w.request.Request.Members)
	if err != nil {
		t.Fatalf("POST /reviews/members: %v", err)
	}
	wantRem := slices.Clone(w.request.Request.Members)
	slices.Sort(remaining)
	slices.Sort(wantRem)
	if !slices.Equal(remaining, wantRem) {
		t.Fatalf("POST /reviews/members = %v, want %v", remaining, wantRem)
	}
	grp, err := w.coordinator.Group(ctx, coordGroup)
	if err != nil || grp.Checkpoint.GroupID != coordGroup || len(grp.Checkpoint.Members) != 2 {
		t.Fatalf("GET /groups/{group}: %+v %v", grp, err)
	}

	// POST .../groups/{group}/facts: exact DeepEqual vs authoritative board.CollectCoordinatorGitFacts!
	recInput := board.CoordinatorReconcile{
		GroupID: coordGroup, CWD: "project:" + w.coordinator.ID(), ExpectedRevision: grp.Checkpoint.Revision,
		Authority: grp.Checkpoint.Authority, Members: map[string]board.CoordinatorObservation{},
	}
	for id := range grp.Checkpoint.Members {
		recInput.Members[id] = board.CoordinatorObservation{Revision: w.show(id).Revision}
	}
	gotFacts, err := w.coordinator.CoordinatorFacts(ctx, coordGroup, recInput)
	if err != nil {
		t.Fatalf("POST /groups/{group}/facts: %v", err)
	}
	wantFacts, err := board.CollectCoordinatorGitFacts(ctx, boardRoot, recInput)
	if err != nil {
		t.Fatalf("authoritative CollectCoordinatorGitFacts: %v", err)
	}
	if !reflect.DeepEqual(gotFacts, wantFacts) {
		t.Fatalf("POST /groups/{group}/facts != authoritative board.CollectCoordinatorGitFacts:\n got: %+v\nwant: %+v", gotFacts, wantFacts)
	}

	// Multi-batch (>= 2 batches) rework plan where BOTH batch 1 AND batch 2
	// undergo genuine rework:
	// - Batch 1: finding PM-01 -> assign member 0 -> fix dispatch -> holder
	//   disposition + commit -> advance -> clean incremental run2 -> close batch 1;
	// - Batch 2: extend plan -> finding PM-02 -> assign member 1 -> fix dispatch ->
	//   holder disposition + commit -> advance -> clean incremental run4 -> close
	//   batch 2 -> seal plan!
	plan := w.plan("rw-rev-plan", required(), coordBase, coordTarget)
	plan.Sealed = false
	if err := w.writePlan(plan, "rw-rev-plan", w.proof()); err != nil {
		t.Fatal(err)
	}
	batch1 := plan.Batches[0].BatchID
	nextPrep := reviewFixAndResubmit(t, w, batch1)
	run2 := w.finalize(w.prepare(nextPrep), cleanReviewReport)
	publishAssigned(t, w, run2, map[string][]string{})
	w.closeBatch(batch1, map[string]board.ReviewRoleConclusion{"PMQA": {RunID: run2.RunID, PassedAt: run2.Commit, Basis: "batch 1 clean post-rework"}})

	// Extend plan with Batch 2 and drive a full rework round on Batch 2 (member 1, PM-02)!
	const batch2Target = "9999999999999999999999999999999999999999"
	const batch2FixTarget = "8888888888888888888888888888888888888888"
	const batch2ID = "rw-rev-plan-b2"
	planAfterB1 := readPlan(t, w.coordinator, plan.PlanID)
	polCur, err := w.coordinator.Policy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	addBatch2 := board.ReviewPlanExtension{
		PlanID:           plan.PlanID,
		ExpectedRevision: planAfterB1.Revision,
		PolicyRevision:   polCur.Revision,
		Author:           "coordinator",
		Basis:            "second batch for multi-batch rework refinement verification",
		Batch: &board.ReviewPlanBatch{
			BatchID:         batch2ID,
			PreviousBatchID: batch1,
			TaskIDs:         w.tasks[:],
			Base:            run2.Commit,
			TargetCommit:    batch2Target,
			Requirements:    required(),
		},
	}
	if _, err := w.coordinator.ReviewAction(ctx, "rw-add-batch-2", "extend-plan", addBatch2, w.proof()); err != nil {
		t.Fatalf("extend-plan add batch 2: %v", err)
	}
	prepB2R1 := w.prepareRequest("rw-run-b2-r1", batch2ID, 2, required())
	prepB2R1.Input.Base = run2.Commit
	prepB2R1.Input.Commit = batch2Target
	prepB2R2 := fixFinding(t, w, prepB2R1, 1, "PM-02", "fix-round-b2", batch2FixTarget, "rw-run-b2-r2")
	run4 := w.finalize(w.prepare(prepB2R2), cleanReviewReport)
	publishAssigned(t, w, run4, map[string][]string{})
	w.closeBatch(batch2ID, map[string]board.ReviewRoleConclusion{"PMQA": {RunID: run4.RunID, PassedAt: batch2FixTarget, Basis: "batch 2 clean post-rework"}})

	// Seal the 2-batch plan!
	sealExt := board.ReviewPlanExtension{
		PlanID: plan.PlanID, ExpectedRevision: readPlan(t, w.coordinator, plan.PlanID).Revision,
		Seal: true, Author: "coordinator", Basis: "both batches complete",
	}
	if _, err := w.coordinator.ReviewAction(ctx, "rw-seal-plan", "extend-plan", sealExt, w.proof()); err != nil {
		t.Fatal(err)
	}

	// Exact DeepEqual against authoritative board.* reads for ALL review GET endpoints!
	// 1. GET /reviews/plans/{plan} vs board.ReadReviewPlan
	rawPlanResp, err := w.coordinator.ReviewResource(ctx, "plans", plan.PlanID)
	if err != nil {
		t.Fatalf("GET /reviews/plans/{plan}: %v", err)
	}
	var gotPlan board.ReviewPlan
	if err := json.Unmarshal(rawPlanResp, &gotPlan); err != nil {
		t.Fatal(err)
	}
	wantPlan, err := board.ReadReviewPlan(boardRoot, plan.PlanID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotPlan, wantPlan) || len(gotPlan.Batches) != 2 || !gotPlan.Sealed {
		t.Fatalf("GET /reviews/plans/{plan} != authoritative board.ReadReviewPlan (batches=%d sealed=%v):\n got: %+v\nwant: %+v",
			len(gotPlan.Batches), gotPlan.Sealed, gotPlan, wantPlan)
	}

	// 2. GET /reviews/batches/{batch} & /batches/{batch}/view for BOTH batch1 & batch2!
	for _, bID := range []string{batch1, batch2ID} {
		rawBatch, err := w.coordinator.ReviewResource(ctx, "batches", bID)
		if err != nil {
			t.Fatalf("GET /reviews/batches/%s: %v", bID, err)
		}
		var gotBatch board.ReviewBatch
		if err := json.Unmarshal(rawBatch, &gotBatch); err != nil {
			t.Fatal(err)
		}
		wantBatch, err := board.ReadReviewBatch(boardRoot, bID)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(gotBatch, wantBatch) {
			t.Fatalf("GET /reviews/batches/%s != board.ReadReviewBatch:\n got: %+v\nwant: %+v", bID, gotBatch, wantBatch)
		}

		rawView, err := w.coordinator.ReviewBatchView(ctx, bID)
		if err != nil {
			t.Fatalf("GET /reviews/batches/%s/view: %v", bID, err)
		}
		var gotView board.ReviewBatchView
		if err := json.Unmarshal(rawView, &gotView); err != nil {
			t.Fatal(err)
		}
		wantView, err := board.ReadReviewBatchView(boardRoot, bID)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(gotView, wantView) {
			t.Fatalf("GET /reviews/batches/%s/view != board.ReadReviewBatchView:\n got: %+v\nwant: %+v", bID, gotView, wantView)
		}
	}

	// 3. GET /reviews/progress/{task} vs board.ReviewTaskProgress
	for _, tid := range w.tasks {
		rawProg, err := w.coordinator.ReviewProgress(ctx, tid)
		if err != nil {
			t.Fatalf("GET /reviews/progress/%s: %v", tid, err)
		}
		var gotProg board.ReviewProgress
		if err := json.Unmarshal(rawProg, &gotProg); err != nil {
			t.Fatal(err)
		}
		wantProg, err := board.ReviewTaskProgress(boardRoot, tid)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(gotProg, wantProg) {
			t.Fatalf("GET /reviews/progress/%s != board.ReviewTaskProgress:\n got: %+v\nwant: %+v", tid, gotProg, wantProg)
		}
	}

	// 4. GET /reviews/evidence/{run}/original/{name}, /input/{name}, /incremental, /status
	//    compared byte-for-byte against authoritative board.ReadReviewOriginal/Input/IncrementalContext!
	gotOrigRaw, err := w.coordinator.ReviewEvidence(ctx, run2.RunID, "original", "task-context.md")
	if err != nil {
		t.Fatalf("GET /reviews/evidence/{run}/original: %v", err)
	}
	var gotOrig []byte
	if err := json.Unmarshal(gotOrigRaw, &gotOrig); err != nil {
		t.Fatalf("unmarshal evidence original bytes: %v (raw=%s)", err, string(gotOrigRaw))
	}
	wantOrig, err := board.ReadReviewOriginal(boardRoot, run2.RunID, "task-context.md")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotOrig, wantOrig) || len(gotOrig) == 0 {
		t.Fatalf("GET /reviews/evidence/original bytes != board.ReadReviewOriginal (len %d vs %d)", len(gotOrig), len(wantOrig))
	}

	gotInpRaw, err := w.coordinator.ReviewEvidence(ctx, run2.RunID, "input", "review-context.md")
	if err != nil {
		t.Fatalf("GET /reviews/evidence/{run}/input: %v", err)
	}
	var gotInp []byte
	if err := json.Unmarshal(gotInpRaw, &gotInp); err != nil {
		t.Fatalf("unmarshal evidence input bytes: %v (raw=%s)", err, string(gotInpRaw))
	}
	wantInp, err := board.ReadReviewInput(boardRoot, run2.RunID, "review-context.md")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotInp, wantInp) || len(gotInp) == 0 {
		t.Fatalf("GET /reviews/evidence/input bytes != board.ReadReviewInput (len %d vs %d)", len(gotInp), len(wantInp))
	}

	incPath := "/api/v1/projects/" + w.coordinator.ID() + "/reviews/evidence/" + run2.RunID + "/incremental"
	incCode, gotIncRaw := rawGET(t, w.f.http.URL, "coordinator", incPath)
	var gotInc []byte
	if incCode != http.StatusOK || json.Unmarshal(gotIncRaw, &gotInc) != nil {
		gotInc = gotIncRaw
	}
	wantInc, err := board.ReviewIncrementalContext(boardRoot, run2.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if incCode != http.StatusOK || !bytes.Equal(gotInc, wantInc) || len(gotInc) == 0 {
		t.Fatalf("GET /reviews/evidence/incremental != board.ReviewIncrementalContext: status=%d len=%d/%d", incCode, len(gotInc), len(wantInc))
	}

	statusPath := "/api/v1/projects/" + w.coordinator.ID() + "/reviews/evidence/" + run2.RunID + "/status"
	stCode, stBody := rawGET(t, w.f.http.URL, "coordinator", statusPath)
	if stCode != http.StatusOK {
		t.Fatalf("GET /reviews/evidence/status: status=%d body=%s", stCode, string(stBody))
	}
	var stDoc map[string]bool
	if err := json.Unmarshal(stBody, &stDoc); err != nil {
		t.Fatalf("unmarshal evidence status: %v", err)
	}
	wantNeeds, err := board.ReviewNeedsInterpretation(boardRoot, run2.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(stDoc, map[string]bool{"needs_interpretation": wantNeeds}) {
		t.Fatalf("GET /reviews/evidence/status != board.ReviewNeedsInterpretation: got=%+v want=%v", stDoc, wantNeeds)
	}

	// 5. GET /reviews/runs/{run}: damaged compaction receipt surfaces CompactionError
	//    without masking run metadata; healthy receipt agrees DeepEqual with board.ReadReviewRun!
	compDir := filepath.Join(boardRoot, ".kander", "groups", "00000000-prune-group", "compactions")
	if err := os.MkdirAll(compDir, 0o700); err != nil {
		t.Fatal(err)
	}
	corruptCompaction := filepath.Join(compDir, run2.RunID+".json")
	if err := os.WriteFile(corruptCompaction, []byte("{corrupt-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	rawRunCorrupt, err := w.coordinator.ReviewResource(ctx, "runs", run2.RunID)
	if err != nil {
		t.Fatalf("GET /reviews/runs/{run} failed when compaction receipt damaged: %v", err)
	}
	var runStateCorrupt api.ReviewRunState
	if err := json.Unmarshal(rawRunCorrupt, &runStateCorrupt); err != nil {
		t.Fatal(err)
	}
	if runStateCorrupt.RunID != run2.RunID || runStateCorrupt.CompactionError == "" {
		t.Fatalf("damaged compaction receipt masked run or omitted error: %+v", runStateCorrupt)
	}
	if err := os.Remove(corruptCompaction); err != nil {
		t.Fatal(err)
	}
	rawRunHealthy, err := w.coordinator.ReviewResource(ctx, "runs", run2.RunID)
	if err != nil {
		t.Fatal(err)
	}
	var gotRunState api.ReviewRunState
	if err := json.Unmarshal(rawRunHealthy, &gotRunState); err != nil {
		t.Fatal(err)
	}
	wantRun, err := board.ReadReviewRun(boardRoot, run2.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotRunState.ReviewRun, wantRun) || gotRunState.CompactionError != "" {
		t.Fatalf("GET /reviews/runs/{run} != board.ReadReviewRun:\n got: %+v\nwant: %+v", gotRunState.ReviewRun, wantRun)
	}

	// 6. GET /tasks/{task}/dispatches/{dispatch}, /review-range, and /{dispatch}/validate
	//    compared DeepEqual against authoritative board.ReadDispatch & board.DispatchReviewRange!
	gotDisp, err := w.hosts[0].Dispatch(ctx, w.tasks[0], "fix-round")
	if err != nil {
		t.Fatalf("GET /dispatches/{dispatch}: %v", err)
	}
	wantDisp, err := board.ReadDispatch(boardRoot, w.tasks[0], "fix-round")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotDisp, wantDisp) {
		t.Fatalf("GET /dispatches/{dispatch} != board.ReadDispatch:\n got: %+v\nwant: %+v", gotDisp, wantDisp)
	}
	gotRange, err := w.hosts[0].DispatchRange(ctx, w.tasks[0])
	if err != nil {
		t.Fatalf("GET /dispatches/review-range: %v", err)
	}
	wantRange, err := board.DispatchReviewRange(boardRoot, w.tasks[0])
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotRange, wantRange) {
		t.Fatalf("GET /dispatches/review-range != board.DispatchReviewRange:\n got: %+v\nwant: %+v", gotRange, wantRange)
	}
	if err := w.hosts[0].ValidateDispatch(ctx, w.tasks[0], "fix-round"); !api.IsCode(err, api.CodeBoardRejected) {
		t.Fatalf("expected GET /dispatches/{dispatch}/validate to reject closed batch fix round, got %v", err)
	}

	// 7. GET /publications/{publication} DeepEqual vs PreparePublication result!
	c0, c1 := w.show(w.tasks[0]), w.show(w.tasks[1])
	rawPlanBytes, err := json.Marshal(gotPlan)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := w.hosts[0].PreparePublication(ctx, api.PublicationPrepare{
		ID:        "rw-pub-1",
		Operation: "review-plan",
		Payload:   rawPlanBytes,
		Members: []api.PublicationMember{
			{TaskID: w.tasks[0], Revision: c0.Revision, Generation: c0.Claim.Generation},
			{TaskID: w.tasks[1], Revision: c1.Revision, Generation: c1.Claim.Generation},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	gotPub, err := w.hosts[0].Publication(ctx, pub.ID)
	if err != nil || !reflect.DeepEqual(gotPub, pub) || gotPub.Status != "prepared" {
		t.Fatalf("GET /publications/{publication} != PreparePublication:\n got: %+v\nwant: %+v (%v)", gotPub, pub, err)
	}
}

func prepareGroupMemberCard(t *testing.T, p *client.Project, card api.Task, group, extraDiscussion, keyPrefix string) (api.Task, api.ClaimGrant, client.Claim) {
	t.Helper()
	ctx := t.Context()
	txt := strings.ReplaceAll(card.Text, "<FILL_IN>", "filled")
	txt = strings.Replace(txt, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
	txt = strings.Replace(txt, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	txt = strings.Replace(txt, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	txt = strings.Replace(txt, "## DISCUSSION\n", "## DISCUSSION\n\n"+extraDiscussion+"CARD_REVIEW: PASS\nSELF_REVIEW: PASS\n", 1)
	var err error
	card, err = p.PutDocument(ctx, keyPrefix+"-spec", card.TaskID, api.Document{Path: "spec.md", Text: txt, ExpectedRevision: card.Revision}, nil)
	if err != nil {
		t.Fatal(err)
	}
	card, err = p.Move(ctx, keyPrefix+"-todo", card.TaskID, api.Move{State: "todo"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	card = withTaskBranch(t, p, card)
	grant, err := claim(t, p, card.TaskID, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	own := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	return card, grant, own
}

func testRWIntegrationCleanupResidualsAndIssueResultViews(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t)
	p := f.project("host-a")
	const (
		group = "20261211-rw-cleanup-group"
		base0 = "0000000000000000000000000000000000000002"
		base1 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		v2    = "2222222222222222222222222222222222222222"
	)

	// Historical gen-1 integration on refs/heads/v2.
	targetID, histExecID := mtSeedHistoricalIntegrationGen1(t, f, base0, base1)

	// Import issue -> anchor card in 2-member group, plus a 2nd sibling card in the SAME group!
	repo := issue.Repository{Host: "github.com", Owner: "test", Name: "repo", URL: "https://github.com/test/repo"}
	snap, err := issue.BuildImportSnapshot(issue.IssueSnapshot{
		Repository: repo, Number: 77, Title: "RW refinement views",
		URL:   "https://github.com/test/repo/issues/77",
		State: "open", CreatedAt: f.clock.now(), UpdatedAt: f.clock.now(), FetchedAt: f.clock.now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	enc, err := issue.MarshalImportSnapshot(snap)
	if err != nil {
		t.Fatal(err)
	}
	rawImp, err := p.ImportIssue(ctx, "rw-imp", api.IssueImport{Snapshot: enc, Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	var imported issue.ImportResult
	if err := json.Unmarshal(rawImp, &imported); err != nil {
		t.Fatal(err)
	}

	// GET .../issues/index exact DeepEqual against authoritative issue.LoadIndex!
	boardRoot, err := f.srv.BoardRoot(p.ID())
	if err != nil {
		t.Fatal(err)
	}
	rawIdx, err := p.IssueIndex(ctx)
	if err != nil {
		t.Fatalf("GET /issues/index: %v", err)
	}
	var gotIdx issue.Index
	if err := json.Unmarshal(rawIdx, &gotIdx); err != nil {
		t.Fatalf("decode GET /issues/index: %v (raw=%s)", err, string(rawIdx))
	}
	wantIdx, err := issue.LoadIndex(boardRoot)
	if err != nil {
		t.Fatalf("authoritative issue.LoadIndex: %v", err)
	}
	// The HTTP handler masks server-local filesystem paths into secret-free
	// `kander-server:<project>/<task>` logical paths; verify every field via DeepEqual.
	for k, entry := range wantIdx {
		entry.Path = "kander-server:demo/" + entry.TaskID
		wantIdx[k] = entry
	}
	if !reflect.DeepEqual(gotIdx, wantIdx) || gotIdx[imported.SourceKey].TaskID != imported.TaskID {
		t.Fatalf("GET /issues/index != authoritative issue.LoadIndex:\n got: %+v\nwant: %+v", gotIdx, wantIdx)
	}

	// Prepare BOTH group members (anchorCard + sibCard) in the same 2-member group!
	ancShow, err := p.Show(ctx, imported.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	anchorCard, ancGrant, ancOwn := prepareGroupMemberCard(t, p, ancShow, group, "", "rw-anc")

	sibCreated, err := p.NewTask(ctx, "rw-sib-new", api.NewTask{Type: "feature", Slug: "rw-sib", Title: "Second group member for cleanup settlement"})
	if err != nil {
		t.Fatal(err)
	}
	sourceBindLine := "SOURCE_ISSUE: " + imported.SourceKey + " (anchor: " + imported.TaskID + ")\n"
	sibCard, sibGrant, sibOwn := prepareGroupMemberCard(t, p, sibCreated, group, sourceBindLine, "rw-sib")
	memberIDs := []string{anchorCard.TaskID, sibCard.TaskID}

	// Record ordinary residual on anchorCard, `--none` on sibCard, AND seed a
	// review-deferred item on anchorCard to verify GET /residuals filtering!
	recRes, err := p.RecordResiduals(ctx, "rw-res-rec", anchorCard.TaskID, residualRecord("ordinary-rw-item"), &ancOwn)
	if err != nil || len(recRes.Items) != 1 {
		t.Fatalf("RecordResiduals(anchor): %+v %v", recRes, err)
	}
	if _, err := p.RecordResiduals(ctx, "rw-res-sib-none", sibCard.TaskID, api.ResidualRecord{None: true}, &sibOwn); err != nil {
		t.Fatalf("RecordResiduals(sib --none): %v", err)
	}
	cardPaths, err := filepath.Glob(filepath.Join(f.dir, "projects", "*", "board", ".kander", "groups", board.ResidualControlGroup, "cards", anchorCard.TaskID+".json"))
	if err != nil || len(cardPaths) != 1 {
		t.Fatalf("residual card path: %v %v", cardPaths, err)
	}
	rawCard, err := os.ReadFile(cardPaths[0])
	if err != nil {
		t.Fatal(err)
	}
	var cardDoc map[string]any
	if err := json.Unmarshal(rawCard, &cardDoc); err != nil {
		t.Fatal(err)
	}
	deferredID := anchorCard.TaskID + ".002"
	items := cardDoc["items"].([]any)
	items = append(items, map[string]any{
		"item_id": deferredID, "task_id": anchorCard.TaskID,
		"source":     map[string]any{"kind": board.ResidualSourceReview, "run_id": "r1", "finding_id": "PM-99"},
		"category":   board.ResidualCategoryReviewDeferred,
		"text":       "deferred-rw-item",
		"superseded": false, "recorded_at": "2026-12-11T12:00:00Z", "seq": 10,
	})
	cardDoc["items"] = items
	cardDoc["next"] = 3
	updCard, err := json.MarshalIndent(cardDoc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cardPaths[0], append(updCard, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}

	// Default GET /residuals hides review-deferred; include_deferred=true returns both;
	// category=review-deferred returns only deferred; GET /residuals/{item} returns full detail.
	// Every query is compared with full DeepEqual against authoritative board.ListResiduals / ReadResidual!
	defList, err := p.Residuals(ctx, client.ResidualFilter{Task: anchorCard.TaskID})
	if err != nil {
		t.Fatalf("default GET /residuals: %v", err)
	}
	wantDef, err := board.ListResiduals(boardRoot, board.ResidualFilter{Task: anchorCard.TaskID})
	if err != nil {
		t.Fatal(err)
	}
	if len(defList.Items) != 1 || !reflect.DeepEqual(defList.Items, wantDef) {
		t.Fatalf("default GET /residuals != board.ListResiduals:\n got: %+v\nwant: %+v", defList.Items, wantDef)
	}
	incList, err := p.Residuals(ctx, client.ResidualFilter{Task: anchorCard.TaskID, IncludeDeferred: true})
	if err != nil {
		t.Fatalf("GET /residuals?include_deferred=true: %v", err)
	}
	wantInc, err := board.ListResiduals(boardRoot, board.ResidualFilter{Task: anchorCard.TaskID, IncludeDeferred: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(incList.Items) != 2 || !reflect.DeepEqual(incList.Items, wantInc) {
		t.Fatalf("GET /residuals?include_deferred=true != board.ListResiduals:\n got: %+v\nwant: %+v", incList.Items, wantInc)
	}
	catList, err := p.Residuals(ctx, client.ResidualFilter{Task: anchorCard.TaskID, Categories: []string{board.ResidualCategoryReviewDeferred}})
	if err != nil {
		t.Fatalf("GET /residuals?category=review-deferred: %v", err)
	}
	wantCat, err := board.ListResiduals(boardRoot, board.ResidualFilter{Task: anchorCard.TaskID, Categories: []string{board.ResidualCategoryReviewDeferred}})
	if err != nil {
		t.Fatal(err)
	}
	if len(catList.Items) != 1 || !reflect.DeepEqual(catList.Items, wantCat) {
		t.Fatalf("GET /residuals?category=review-deferred != board.ListResiduals:\n got: %+v\nwant: %+v", catList.Items, wantCat)
	}
	det, err := p.Residual(ctx, deferredID)
	if err != nil {
		t.Fatalf("GET /residuals/{item}: %v", err)
	}
	wantDet, err := board.ReadResidual(boardRoot, deferredID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(det, wantDet) {
		t.Fatalf("GET /residuals/{item} != board.ReadResidual:\n got: %+v\nwant: %+v", det, wantDet)
	}

	// Standalone no-delivery card with closed N/A plan reports Phase=="not-applicable"
	// on GET .../tasks/{task}/integration!
	naTask := todoTask(t, p, "rw-na-integration")
	naGrant, err := claim(t, p, naTask.TaskID, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	closeNoDeliveryPlan(t, p, naGrant, "")
	naInt, err := p.TaskIntegration(ctx, naTask.TaskID)
	if err != nil || naInt.Phase != "not-applicable" {
		t.Fatalf("GET /tasks/{task}/integration on closed N/A plan = %+v %v, want phase=not-applicable", naInt, err)
	}

	// Before delivery: TaskIntegration returns 404, cleanup Ready=false, IssueResult refuses!
	for _, tid := range memberIDs {
		_, err = p.TaskIntegration(ctx, tid)
		expectCode(t, err, api.CodeNotFound)
		clBefore, err := p.TaskEvidenceCleanup(ctx, tid)
		if err != nil || clBefore.Ready {
			t.Fatalf("TaskEvidenceCleanup(%s) before terminal: %+v %v", tid, clBefore, err)
		}
	}
	gclBefore, err := p.GroupEvidenceCleanup(ctx, group)
	if err != nil || gclBefore.Ready {
		t.Fatalf("GroupEvidenceCleanup before terminal: %+v %v", gclBefore, err)
	}
	_, err = p.IssueResult(ctx, api.IssueResultQuery{SourceKey: imported.SourceKey, TaskID: anchorCard.TaskID})
	expectCode(t, err, api.CodeInvalidRequest)
	if !strings.Contains(err.Error(), "work set incomplete") ||
		!strings.Contains(err.Error(), anchorCard.TaskID) ||
		!strings.Contains(err.Error(), sibCard.TaskID) {
		t.Fatalf("POST /issues/results/view refusal message did not identify pending group cards: %v", err)
	}

	// Deliver BOTH members in ONE group integration (target gen 2)!
	stageDelivery(t, p, ancGrant, v2)
	if _, err := p.Move(ctx, "rw-anc-rev", anchorCard.TaskID, api.Move{State: "review", DeliveryCommit: v2}, &ancOwn); err != nil {
		t.Fatal(err)
	}
	stageDelivery(t, p, sibGrant, v2)
	if _, err := p.Move(ctx, "rw-sib-rev", sibCard.TaskID, api.Move{State: "review", DeliveryCommit: v2}, &sibOwn); err != nil {
		t.Fatal(err)
	}
	cwd := "project:" + p.ID()
	delivPlan := board.ReviewPlan{
		Schema: 1, PlanID: "rw-deliv-plan", Sealed: true, Author: "claude", Basis: "2-member rw cleanup",
		CWD: cwd, ReportLanguage: "en", TaskIDs: memberIDs,
		Batches: []board.ReviewPlanBatch{{
			BatchID: "rw-deliv-batch", TaskIDs: memberIDs, Base: base1, TargetCommit: v2, Requirements: notApplicable(),
		}},
	}
	coordReq, lease := claimGroupCoordinator(t, p, group, memberIDs)
	coordProof := client.Claim{Token: lease.Token, Generation: lease.Claim.Generation}
	if _, err := p.ReviewPlan(ctx, "rw-deliv-plan", delivPlan, mtCoordProof(t, p, lease, memberIDs, "")); err != nil {
		t.Fatal(err)
	}
	closeNABatchOverHTTP(t, p, "rw-deliv-batch", cwd, v2, mtCoordProof(t, p, lease, memberIDs, ""))
	members := []groupDeliveryMember{
		{host: p, hostID: "host-a", taskID: anchorCard.TaskID, grant: ancGrant, delivery: v2},
		{host: p, hostID: "host-a", taskID: sibCard.TaskID, grant: sibGrant, delivery: v2},
	}
	in := groupDeliverInput(t, p, group, coordReq.ExecutionID, "rw-target-gen2", base1, v2, members)
	ig, err := p.ClaimIntegration(ctx, "rw-claim-int", in, coordProof)
	if err != nil || ig.Integration.Generation != 2 {
		t.Fatalf("ClaimIntegration gen 2: %+v %v", ig, err)
	}
	confirmGroupIntegration(t, f, p, ig, base1, v2)

	// GET .../integrations/{id}, /observation, /executions/{hist & latest}, /tasks/{task}/integration
	// compared with full DeepEqual against authoritative persisted service JSON files on disk!
	svcRoot := filepath.Join(boardRoot, ".kander", "groups", "00000000-service-group")
	rawCurInt, err := os.ReadFile(filepath.Join(svcRoot, "integrations", targetID, "current.json"))
	if err != nil {
		t.Fatalf("read persisted current.json: %v", err)
	}
	var diskCurInt struct {
		Value api.Integration `json:"value"`
	}
	if err := json.Unmarshal(rawCurInt, &diskCurInt); err != nil {
		t.Fatalf("decode persisted current.json: %v", err)
	}
	curInt, err := p.Integration(ctx, targetID)
	if err != nil || !reflect.DeepEqual(curInt, diskCurInt.Value) || curInt.Generation != 2 || curInt.Phase != "integrated" {
		t.Fatalf("GET /integrations/{id} != persisted current.json:\n got: %+v\nwant: %+v (err=%v)", curInt, diskCurInt.Value, err)
	}
	obs, err := p.IntegrationObservation(ctx, targetID)
	if err != nil || obs.Ticket == "" || obs.Integration == nil || !reflect.DeepEqual(*obs.Integration, diskCurInt.Value) {
		t.Fatalf("GET /integrations/{id}/observation != persisted current.json:\n got: %+v\nwant: %+v (err=%v)", obs, diskCurInt.Value, err)
	}
	for _, execID := range []string{histExecID, "rw-target-gen2"} {
		rawExec, err := os.ReadFile(filepath.Join(svcRoot, "integrations", targetID, "executions", execID+".json"))
		if err != nil {
			t.Fatalf("read persisted execution %s: %v", execID, err)
		}
		var diskExec api.Integration
		if err := json.Unmarshal(rawExec, &diskExec); err != nil {
			t.Fatalf("decode persisted execution %s: %v", execID, err)
		}
		gotExec, err := p.IntegrationExecution(ctx, targetID, execID)
		if err != nil || !reflect.DeepEqual(gotExec, diskExec) {
			t.Fatalf("GET /integrations/{id}/executions/%s != persisted execution JSON:\n got: %+v\nwant: %+v (err=%v)", execID, gotExec, diskExec, err)
		}
	}
	latestExec, err := p.IntegrationExecution(ctx, targetID, "rw-target-gen2")
	if err != nil || latestExec.Generation != 2 || latestExec.ObservedTarget != v2 || len(latestExec.Request.Members) != 2 {
		t.Fatalf("GET /integrations/{id}/executions/{latest}: %+v %v", latestExec, err)
	}
	byID := make(map[string]api.IntegrationMember, 2)
	for _, im := range latestExec.Request.Members {
		byID[im.TaskID] = im
	}
	for _, tid := range memberIDs {
		rawTaskInt, err := os.ReadFile(filepath.Join(svcRoot, "task-integrations", tid, strconv.FormatUint(byID[tid].Generation, 10)+".json"))
		if err != nil {
			t.Fatalf("read persisted task-integration %s: %v", tid, err)
		}
		var diskTaskInt api.Integration
		if err := json.Unmarshal(rawTaskInt, &diskTaskInt); err != nil {
			t.Fatalf("decode persisted task-integration %s: %v", tid, err)
		}
		ti, err := p.TaskIntegration(ctx, tid)
		if err != nil || !reflect.DeepEqual(ti, diskTaskInt) {
			t.Fatalf("GET /tasks/%s/integration != persisted task-integration JSON:\n got: %+v\nwant: %+v (err=%v)", tid, ti, diskTaskInt, err)
		}
	}

	wrapFinish := func(tid, wrapID string, own client.Claim) board.Dispatch {
		t.Helper()
		ti, err := p.TaskIntegration(ctx, tid)
		if err != nil {
			t.Fatal(err)
		}
		wrap := wrapUpRound(t, p, byID[tid], ti, wrapID)
		prep, err := p.DispatchAction(ctx, "prep-"+wrapID, tid, "prepare", api.DispatchCommand{Input: &wrap, CardRevision: byID[tid].Revision}, own)
		if err != nil {
			t.Fatal(err)
		}
		if err := p.ValidateDispatch(ctx, tid, wrapID); err != nil {
			t.Fatalf("ValidateDispatch(%s, %s): %v", tid, wrapID, err)
		}
		if _, err := p.Move(ctx, "work-"+wrapID, tid, api.Move{State: "working", Authorization: prep.Authorization}, &own); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Move(ctx, "done-"+wrapID, tid, api.Move{State: "done", Result: "completed", DeliveryCommit: v2, Authorization: prep.Authorization}, &own); err != nil {
			t.Fatal(err)
		}
		d, err := p.Dispatch(ctx, tid, wrapID)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}

	reconcileMembers := func(key string, wraps map[string]board.Dispatch) {
		t.Helper()
		grpView, err := p.Group(ctx, group)
		if err != nil {
			t.Fatal(err)
		}
		obsMap := make(map[string]board.CoordinatorObservation, len(memberIDs))
		for _, tid := range memberIDs {
			c, err := p.Show(ctx, tid)
			if err != nil {
				t.Fatal(err)
			}
			o := board.CoordinatorObservation{Revision: c.Revision}
			if d, ok := wraps[tid]; ok {
				o.DispatchID = d.Input.ID
				o.Epoch = d.Authorization.Epoch
				o.Base = d.Input.Base
				o.DeliveryCommit = v2
			}
			obsMap[tid] = o
		}
		rec := board.CoordinatorReconcile{
			GroupID: group, CWD: cwd, ExpectedRevision: grpView.Checkpoint.Revision,
			Authority: grpView.Checkpoint.Authority, Members: obsMap,
		}
		facts, err := p.CoordinatorFacts(ctx, group, rec)
		if err != nil {
			t.Fatal(err)
		}
		checks := make([]api.CoordinatorGitCheck, len(facts))
		for i, fact := range facts {
			checks[i] = api.CoordinatorGitCheck{Facts: fact}
		}
		if _, err := p.CoordinatorAction(ctx, key, group, "reconcile", api.GroupReconcile{
			Request: rec, Checks: checks,
		}, coordProof); err != nil {
			t.Fatal(err)
		}
	}

	// Wrap up member 1 ONLY (1/2 done) + witness: BOTH TaskEvidenceCleanup(anchor)
	// AND GroupEvidenceCleanup MUST STILL be Ready=false because the shared task group
	// is not settled while sibCard is still active!
	ancWrap := wrapFinish(anchorCard.TaskID, "wrap-anc", ancOwn)
	reconcileMembers("rw-reconcile-half", map[string]board.Dispatch{anchorCard.TaskID: ancWrap})
	clAncHalf, err := p.TaskEvidenceCleanup(ctx, anchorCard.TaskID)
	if err != nil || clAncHalf.Ready {
		t.Fatalf("TaskEvidenceCleanup(anchor) MUST remain Ready=false with only 1/2 group members done: %+v %v", clAncHalf, err)
	}
	gclHalf, err := p.GroupEvidenceCleanup(ctx, group)
	if err != nil || gclHalf.Ready {
		t.Fatalf("GroupEvidenceCleanup MUST remain Ready=false with only 1/2 members done: %+v %v", gclHalf, err)
	}

	// Wrap up member 2 (2/2 done): BEFORE witnessing member 2, GroupEvidenceCleanup stays Ready=false!
	sibWrap := wrapFinish(sibCard.TaskID, "wrap-sib", sibOwn)
	if unwit, err := p.GroupEvidenceCleanup(ctx, group); err != nil || unwit.Ready {
		t.Fatalf("GroupEvidenceCleanup MUST remain Ready=false before witnessing 2nd member: %+v %v", unwit, err)
	}

	// Reconcile witness for BOTH members -> BOTH TaskEvidenceCleanup AND GroupEvidenceCleanup
	// flip to Ready=true with BOTH tasks!
	reconcileMembers("rw-reconcile-full", map[string]board.Dispatch{
		anchorCard.TaskID: ancWrap,
		sibCard.TaskID:    sibWrap,
	})
	for _, tid := range memberIDs {
		clAfter, err := p.TaskEvidenceCleanup(ctx, tid)
		if err != nil || !clAfter.Ready || !slices.Contains(clAfter.Tasks, tid) {
			t.Fatalf("TaskEvidenceCleanup(%s) after 2/2 settled: %+v %v", tid, clAfter, err)
		}
	}
	gclAfter, err := p.GroupEvidenceCleanup(ctx, group)
	if err != nil || !gclAfter.Ready {
		t.Fatalf("GroupEvidenceCleanup after 2/2 members settled: %+v %v", gclAfter, err)
	}
	gotCleanupTasks := slices.Clone(gclAfter.Tasks)
	wantCleanupTasks := slices.Clone(memberIDs)
	slices.Sort(gotCleanupTasks)
	slices.Sort(wantCleanupTasks)
	if !slices.Equal(gotCleanupTasks, wantCleanupTasks) {
		t.Fatalf("GroupEvidenceCleanup tasks = %v, want %v", gotCleanupTasks, wantCleanupTasks)
	}

	// POST /issues/results/view now succeeds and contains BOTH anchorCard and sibCard!
	issView, err := p.IssueResult(ctx, api.IssueResultQuery{SourceKey: imported.SourceKey, TaskID: anchorCard.TaskID})
	if err != nil || !strings.Contains(string(issView.Work), anchorCard.TaskID) || !strings.Contains(string(issView.Work), sibCard.TaskID) {
		t.Fatalf("POST /issues/results/view after 2/2 settled: %+v %v", issView, err)
	}
}
