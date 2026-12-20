package server_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/testassert"
)

func testRWReviewRuntimeEvidenceCompactionAndQueries(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t)
	p := f.project("host-a")
	_, run2, proof := prepareRuntime(t, f, p)
	finalization := runtimeFinalization(run2)
	finalization.Report = []byte("```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```\n")
	testassert.NoErr(t, testassert.ErrOf(p.ReviewRuntime(ctx, "rw-finalize", run2.RunID, "finalize", finalization, &proof)))
	testassert.NoErr(t, testassert.ErrOf(p.ReviewRuntime(ctx, "rw-publish", run2.RunID, "publish", map[string]string{}, &proof)))
	_, err := p.ReviewAction(ctx, "rw-assign", "assign", board.ReviewAssignment{RunID: run2.RunID, BatchID: run2.BatchID, Author: "owner", Basis: "no findings", Items: map[string][]string{}}, &proof)
	testassert.NoErr(t, err)
	member, _ := integrationTask(t, f, p, "host-a", "rw-view")
	tasks := []string{member.TaskID}
	plan := readPlan(t, p, "integration-plan-rw-view")
	batch1 := plan.Batches[0].BatchID
	boardRoot, err := f.srv.BoardRoot(p.ID())
	testassert.NoErr(t, err)

	card0, err := p.Show(ctx, tasks[0])
	testassert.NoErr(t, err)
	deliv, err := p.Delivery(ctx, tasks[0], card0.Delivery.Commit)
	testassert.False(t, err != nil || deliv.Commit != card0.Delivery.Commit || deliv.TaskID != tasks[0], "GET /deliveries/{commit}: %+v %v", deliv, err)

	remaining, err := p.ReviewRemaining(ctx, tasks)
	testassert.NoErr(t, err, "POST /reviews/members")

	wantRem := slices.Clone(tasks)
	slices.Sort(remaining)
	slices.Sort(wantRem)
	testassert.True(t, slices.Equal(remaining, wantRem), "POST /reviews/members = %v, want %v", remaining, wantRem)

	st, err := board.OpenStore(boardRoot)
	testassert.NoErr(t, err)

	defer st.Close()
	rawPlanResp, err := p.ReviewResource(ctx, "plans", plan.PlanID)
	testassert.NoErr(t, err, "GET /reviews/plans/{plan}")

	var gotPlan board.ReviewPlan
	testassert.NoErr(t, json.Unmarshal(rawPlanResp, &gotPlan))

	var wantPlan board.ReviewPlan
	testassert.NoErr(t, st.Read(ctx, func(r *board.ReadTx) error {
		var e error
		wantPlan, e = r.ReadReviewPlan(plan.PlanID)
		return e
	}))
	testassert.False(t, !reflect.DeepEqual(gotPlan, wantPlan) || len(gotPlan.Batches) != 1 || !gotPlan.Sealed, "GET /reviews/plans/{plan} != authoritative board.ReadReviewPlan (batches=%d sealed=%v):\n got: %+v\nwant: %+v", len(gotPlan.Batches), gotPlan.Sealed, gotPlan, wantPlan)

	for _, bID := range []string{batch1} {
		rawBatch, err := p.ReviewResource(ctx, "batches", bID)
		testassert.NoErr(t, err, "GET /reviews/batches/%s: %v", bID, err)

		var gotBatch board.ReviewBatch
		testassert.NoErr(t, json.Unmarshal(rawBatch, &gotBatch))

		var wantBatch board.ReviewBatch
		testassert.NoErr(t, st.Read(ctx, func(r *board.ReadTx) error {
			var e error
			wantBatch, e = r.ReadReviewBatch(bID)
			return e
		}))
		testassert.DeepEq(t, gotBatch, wantBatch, "GET /reviews/batches/%s != board.ReadReviewBatch:\n got: %+v\nwant: %+v", bID, gotBatch, wantBatch)

		rawView, err := p.ReviewBatchView(ctx, bID)
		testassert.NoErr(t, err, "GET /reviews/batches/%s/view: %v", bID, err)

		var gotView board.ReviewBatchView
		testassert.NoErr(t, json.Unmarshal(rawView, &gotView))

		var wantView board.ReviewBatchView
		testassert.NoErr(t, st.Read(ctx, func(r *board.ReadTx) error {
			var e error
			wantView, e = r.ReadReviewBatchView(bID)
			return e
		}))
		testassert.DeepEq(t, gotView, wantView, "GET /reviews/batches/%s/view != board.ReadReviewBatchView:\n got: %+v\nwant: %+v", bID, gotView, wantView)
	}

	for _, tid := range tasks {
		rawProg, err := p.ReviewProgress(ctx, tid)
		testassert.NoErr(t, err, "GET /reviews/progress/%s: %v", tid, err)

		var gotProg board.ReviewProgress
		testassert.NoErr(t, json.Unmarshal(rawProg, &gotProg))

		var wantProg board.ReviewProgress
		testassert.NoErr(t, st.Read(ctx, func(r *board.ReadTx) error {
			var e error
			wantProg, e = r.ReviewTaskProgress(tid)
			return e
		}))
		testassert.DeepEq(t, gotProg, wantProg, "GET /reviews/progress/%s != board.ReviewTaskProgress:\n got: %+v\nwant: %+v", tid, gotProg, wantProg)
	}

	gotOrigRaw, err := p.ReviewEvidence(ctx, run2.RunID, "original", "task-context.md")
	testassert.NoErr(t, err, "GET /reviews/evidence/{run}/original")

	var gotOrig []byte
	if err := json.Unmarshal(gotOrigRaw, &gotOrig); err != nil {
		t.Fatalf("unmarshal evidence original bytes: %v (raw=%s)", err, string(gotOrigRaw))
	}
	var wantOrig []byte
	testassert.NoErr(t, st.Read(ctx, func(r *board.ReadTx) error {
		var ok bool
		var e error
		wantOrig, ok, e = r.ReadGroupDocument("00000000-review-archive-group", "runs/"+run2.RunID+"/originals/task-context.md")
		if e == nil && !ok {
			t.Fatal("missing review evidence document")
		}
		return e
	}))
	testassert.False(t, !bytes.Equal(gotOrig, wantOrig) || len(gotOrig) == 0, "GET /reviews/evidence/original bytes != board.ReadReviewOriginal (len %d vs %d)", len(gotOrig), len(wantOrig))

	gotInpRaw, err := p.ReviewEvidence(ctx, run2.RunID, "input", "review-context.md")
	testassert.NoErr(t, err, "GET /reviews/evidence/{run}/input")

	var gotInp []byte
	if err := json.Unmarshal(gotInpRaw, &gotInp); err != nil {
		t.Fatalf("unmarshal evidence input bytes: %v (raw=%s)", err, string(gotInpRaw))
	}
	var wantInp []byte
	testassert.NoErr(t, st.Read(ctx, func(r *board.ReadTx) error {
		var ok bool
		var e error
		wantInp, ok, e = r.ReadGroupDocument("00000000-review-archive-group", "runs/"+run2.RunID+"/inputs/review-context.md")
		if e == nil && !ok {
			t.Fatal("missing review evidence document")
		}
		return e
	}))
	testassert.False(t, !bytes.Equal(gotInp, wantInp) || len(gotInp) == 0, "GET /reviews/evidence/input bytes != board.ReadReviewInput (len %d vs %d)", len(gotInp), len(wantInp))

	incPath := "/api/v1/projects/" + p.ID() + "/reviews/evidence/" + run2.RunID + "/incremental"
	incCode, gotIncRaw := rawGET(t, f.http.URL, "host-a", incPath)
	var gotInc []byte
	if incCode != http.StatusOK || json.Unmarshal(gotIncRaw, &gotInc) != nil {
		gotInc = gotIncRaw
	}
	var wantInc []byte
	testassert.NoErr(t, st.Read(ctx, func(r *board.ReadTx) error {
		var e error
		wantInc, e = r.ReviewIncrementalContext(run2.RunID)
		return e
	}))
	testassert.False(t, incCode != http.StatusOK || !bytes.Equal(gotInc, wantInc) || len(gotInc) == 0, "GET /reviews/evidence/incremental != board.ReviewIncrementalContext: status=%d len=%d/%d", incCode, len(gotInc), len(wantInc))

	statusPath := "/api/v1/projects/" + p.ID() + "/reviews/evidence/" + run2.RunID + "/status"
	stCode, stBody := rawGET(t, f.http.URL, "host-a", statusPath)
	testassert.Eq(t, stCode, http.StatusOK, "GET /reviews/evidence/status: status=%d body=%s", stCode, string(stBody))

	var stDoc map[string]bool
	testassert.NoErr(t, json.Unmarshal(stBody, &stDoc), "unmarshal evidence status")

	var wantNeeds bool
	testassert.NoErr(t, st.Read(ctx, func(r *board.ReadTx) error {
		var e error
		wantNeeds, e = r.ReviewNeedsInterpretation(run2.RunID)
		return e
	}))
	testassert.DeepEq(t, stDoc, map[string]bool{"needs_interpretation": wantNeeds}, "GET /reviews/evidence/status != board.ReviewNeedsInterpretation: got=%+v want=%v", stDoc, wantNeeds)
	testassert.NoErr(t, st.Write(ctx, func(tx *board.Tx) error {
		return tx.PutGroupDocument("00000000-prune-group", "compactions/"+run2.RunID+".json", []byte("{corrupt-json"))
	}))

	rawRunCorrupt, err := p.ReviewResource(ctx, "runs", run2.RunID)
	testassert.NoErr(t, err, "GET /reviews/runs/{run} failed when compaction receipt damaged")

	var runStateCorrupt api.ReviewRunState
	testassert.NoErr(t, json.Unmarshal(rawRunCorrupt, &runStateCorrupt))
	testassert.False(t, runStateCorrupt.RunID != run2.RunID || runStateCorrupt.CompactionError == "", "damaged compaction receipt masked run or omitted error: %+v", runStateCorrupt)
	testassert.NoErr(t, st.Write(ctx, func(tx *board.Tx) error {
		_, err := tx.DeleteGroupDocument("00000000-prune-group", "compactions/"+run2.RunID+".json")
		return err
	}))

	rawRunHealthy, err := p.ReviewResource(ctx, "runs", run2.RunID)
	testassert.NoErr(t, err)

	var gotRunState api.ReviewRunState
	testassert.NoErr(t, json.Unmarshal(rawRunHealthy, &gotRunState))

	var wantRun board.ReviewRun
	testassert.NoErr(t, st.Read(ctx, func(r *board.ReadTx) error {
		var e error
		wantRun, e = r.ReadReviewRun(run2.RunID)
		return e
	}))
	testassert.False(t, !reflect.DeepEqual(gotRunState.ReviewRun, wantRun) || gotRunState.CompactionError != "", "GET /reviews/runs/{run} != board.ReadReviewRun:\n got: %+v\nwant: %+v", gotRunState.ReviewRun, wantRun)

	gotRange, err := p.ReviewRange(ctx, tasks[0])
	testassert.NoErr(t, err, "GET /review-range")

	var wantRange board.ReviewGitEdge
	testassert.NoErr(t, st.Read(ctx, func(r *board.ReadTx) error {
		var e error
		wantRange, e = r.ReviewRange(tasks[0])
		return e
	}))
	testassert.DeepEq(t, gotRange, wantRange, "GET /review-range != board.ReviewRange:\n got: %+v\nwant: %+v", gotRange, wantRange)

	c0, err := p.Show(ctx, tasks[0])
	testassert.NoErr(t, err)
	rawPlanBytes, err := json.Marshal(gotPlan)
	testassert.NoErr(t, err)

	pub, err := p.PreparePublication(ctx, api.PublicationPrepare{
		ID:        "rw-pub-1",
		Operation: "review-plan",
		Payload:   rawPlanBytes,
		Members:   []api.PublicationMember{{TaskID: tasks[0], Revision: c0.Revision, Generation: c0.Claim.Generation}},
	})
	testassert.NoErr(t, err)

	gotPub, err := p.Publication(ctx, pub.ID)
	testassert.False(t, err != nil || !reflect.DeepEqual(gotPub, pub) || gotPub.Status != "prepared", "GET /publications/{publication} != PreparePublication:\n got: %+v\nwant: %+v (%v)", gotPub, pub, err)
}

func prepareIssueCard(t *testing.T, p *client.Project, card api.Task, extraDiscussion, keyPrefix string) (api.Task, api.ClaimGrant, client.Claim) {
	t.Helper()
	ctx := t.Context()
	txt := strings.ReplaceAll(card.Text, "<FILL_IN>", "filled")
	txt = strings.Replace(txt, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	txt = strings.Replace(txt, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	txt = strings.Replace(txt, "## DISCUSSION\n", "## DISCUSSION\n\n"+extraDiscussion+"CARD_REVIEW: PASS\nSELF_REVIEW: PASS\n", 1)
	var err error
	card, err = p.PutDocument(ctx, keyPrefix+"-spec", card.TaskID, api.Document{Path: "spec.md", Text: txt, ExpectedRevision: card.Revision}, nil)
	testassert.NoErr(t, err)

	card, err = p.Move(ctx, keyPrefix+"-todo", card.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(t, err)

	card = withTaskBranch(t, p, card)
	grant, err := claim(t, p, card.TaskID, "host-a")
	testassert.NoErr(t, err)

	own := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	return card, grant, own
}

func testRWIntegrationCleanupResidualsAndIssueResultViews(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t)
	p := f.project("host-a")
	const (
		base0 = "0000000000000000000000000000000000000002"
		base1 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		v2    = "2222222222222222222222222222222222222222"
	)

	targetID, histExecID := seedHistoricalIntegration(t, f, base0, base1)

	repo := issue.Repository{Host: "github.com", Owner: "test", Name: "repo", URL: "https://github.com/test/repo"}
	snap, err := issue.BuildImportSnapshot(issue.IssueSnapshot{Repository: repo, Number: 77, Title: "RW refinement views", URL: "https://github.com/test/repo/issues/77", State: "open", CreatedAt: f.clock.now(), UpdatedAt: f.clock.now(), FetchedAt: f.clock.now()})
	testassert.NoErr(t, err)

	enc, err := issue.MarshalImportSnapshot(snap)
	testassert.NoErr(t, err)

	rawImp, err := p.ImportIssue(ctx, "rw-imp", api.IssueImport{Snapshot: enc, Language: "en"})
	testassert.NoErr(t, err)

	var imported issue.ImportResult
	testassert.NoErr(t, json.Unmarshal(rawImp, &imported))

	boardRoot, err := f.srv.BoardRoot(p.ID())
	testassert.NoErr(t, err)

	rawIdx, err := p.IssueIndex(ctx)
	testassert.NoErr(t, err, "GET /issues/index")

	var gotIdx issue.Index
	if err := json.Unmarshal(rawIdx, &gotIdx); err != nil {
		t.Fatalf("decode GET /issues/index: %v (raw=%s)", err, string(rawIdx))
	}
	st2, err := board.OpenStore(boardRoot)
	testassert.NoErr(t, err)

	defer st2.Close()
	wantIdx, err := issue.LoadIndexStore(ctx, st2)
	testassert.NoErr(t, err, "authoritative issue.LoadIndexStore")

	for k, entry := range wantIdx {
		entry.Path = "kander-server:demo/" + entry.TaskID
		wantIdx[k] = entry
	}
	testassert.False(t, !reflect.DeepEqual(gotIdx, wantIdx) || gotIdx[imported.SourceKey].TaskID != imported.TaskID, "GET /issues/index != authoritative issue.LoadIndex:\n got: %+v\nwant: %+v", gotIdx, wantIdx)

	ancShow, err := p.Show(ctx, imported.TaskID)
	testassert.NoErr(t, err)

	anchorCard, ancGrant, ancOwn := prepareIssueCard(t, p, ancShow, "", "rw-anc")

	memberIDs := []string{anchorCard.TaskID}

	recRes, err := p.RecordResiduals(ctx, "rw-res-rec", anchorCard.TaskID, residualRecord("ordinary-rw-item"), &ancOwn)
	testassert.False(t, err != nil || len(recRes.Items) != 1, "RecordResiduals(anchor): %+v %v", recRes, err)

	deferredID := anchorCard.TaskID + ".002"
	testassert.NoErr(t, st2.Write(ctx, func(tx *board.Tx) error {
		rawCard, found, err := tx.ReadGroupDocument(board.ResidualControlGroup, "cards/"+anchorCard.TaskID+".json")
		if err != nil || !found {
			t.Fatalf("residual card doc: found=%v err=%v", found, err)
		}
		var cardDoc map[string]any
		if err := json.Unmarshal(rawCard, &cardDoc); err != nil {
			return err
		}
		items := cardDoc["items"].([]any)
		items = append(items, map[string]any{"item_id": deferredID, "task_id": anchorCard.TaskID, "source": map[string]any{"kind": board.ResidualSourceReview, "run_id": "r1", "finding_id": "PM-99"}, "category": board.ResidualCategoryReviewDeferred, "text": "deferred-rw-item", "superseded": false, "recorded_at": "2026-12-11T12:00:00Z", "seq": 10})
		cardDoc["items"] = items
		cardDoc["next"] = 3
		updCard, err := json.MarshalIndent(cardDoc, "", "  ")
		if err != nil {
			return err
		}
		return tx.PutGroupDocument(board.ResidualControlGroup, "cards/"+anchorCard.TaskID+".json", append(updCard, '\n'))
	}))

	var wantDef, wantInc, wantCat []board.ResidualView
	var wantDet board.ResidualDetail
	testassert.NoErr(t, st2.Read(ctx, func(r *board.ReadTx) error {
		var e error
		if wantDef, e = r.ListResiduals(board.ResidualFilter{Task: anchorCard.TaskID}); e != nil {
			return e
		}
		if wantInc, e = r.ListResiduals(board.ResidualFilter{Task: anchorCard.TaskID, IncludeDeferred: true}); e != nil {
			return e
		}
		if wantCat, e = r.ListResiduals(board.ResidualFilter{Task: anchorCard.TaskID, Categories: []string{board.ResidualCategoryReviewDeferred}}); e != nil {
			return e
		}
		wantDet, e = r.ReadResidual(deferredID)
		return e
	}))

	defList, err := p.Residuals(ctx, client.ResidualFilter{Task: anchorCard.TaskID})
	testassert.NoErr(t, err, "default GET /residuals")
	testassert.False(t, len(defList.Items) != 1 || !reflect.DeepEqual(defList.Items, wantDef), "default GET /residuals != board.ListResiduals:\n got: %+v\nwant: %+v", defList.Items, wantDef)

	incList, err := p.Residuals(ctx, client.ResidualFilter{Task: anchorCard.TaskID, IncludeDeferred: true})
	testassert.NoErr(t, err, "GET /residuals?include_deferred=true")
	testassert.False(t, len(incList.Items) != 2 || !reflect.DeepEqual(incList.Items, wantInc), "GET /residuals?include_deferred=true != board.ListResiduals:\n got: %+v\nwant: %+v", incList.Items, wantInc)

	catList, err := p.Residuals(ctx, client.ResidualFilter{Task: anchorCard.TaskID, Categories: []string{board.ResidualCategoryReviewDeferred}})
	testassert.NoErr(t, err, "GET /residuals?category=review-deferred")
	testassert.False(t, len(catList.Items) != 1 || !reflect.DeepEqual(catList.Items, wantCat), "GET /residuals?category=review-deferred != board.ListResiduals:\n got: %+v\nwant: %+v", catList.Items, wantCat)

	det, err := p.Residual(ctx, deferredID)
	testassert.NoErr(t, err, "GET /residuals/{item}")
	testassert.DeepEq(t, det, wantDet, "GET /residuals/{item} != board.ReadResidual:\n got: %+v\nwant: %+v", det, wantDet)

	naTask := todoTask(t, p, "rw-na-integration")
	naGrant, err := claim(t, p, naTask.TaskID, "host-a")
	testassert.NoErr(t, err)

	closeNoDeliveryPlan(t, p, naGrant, "")
	naInt, err := p.TaskIntegration(ctx, naTask.TaskID)
	testassert.False(t, err != nil || naInt.Phase != "not-applicable", "GET /tasks/{task}/integration on closed N/A plan = %+v %v, want phase=not-applicable", naInt, err)

	for _, tid := range memberIDs {
		_, err = p.TaskIntegration(ctx, tid)
		expectCode(t, err, api.CodeNotFound)
		clBefore, err := p.TaskEvidenceCleanup(ctx, tid)
		testassert.False(t, err != nil || clBefore.Ready, "TaskEvidenceCleanup(%s) before terminal: %+v %v", tid, clBefore, err)
	}
	_, err = p.IssueResult(ctx, api.IssueResultQuery{SourceKey: imported.SourceKey, TaskID: anchorCard.TaskID})
	expectCode(t, err, api.CodeInvalidRequest)
	testassert.False(t, !strings.Contains(err.Error(), "work set incomplete") || !strings.Contains(err.Error(), anchorCard.TaskID), "POST /issues/results/view refusal message did not identify pending card: %v", err)

	stageDelivery(t, p, ancGrant, v2)
	testassert.NoErr(t, testassert.ErrOf(p.Move(ctx, "rw-anc-rev", anchorCard.TaskID, api.Move{State: "review", DeliveryCommit: v2}, &ancOwn)))

	cwd := "project:" + p.ID()
	delivPlan := board.ReviewPlan{
		Schema: 1, PlanID: "rw-deliv-plan", Sealed: true, Author: "claude", Basis: "rw cleanup",
		CWD: cwd, ReportLanguage: "en", TaskIDs: memberIDs,
		Batches: []board.ReviewPlanBatch{{BatchID: "rw-deliv-batch", TaskIDs: memberIDs, Base: base1, TargetCommit: v2, Requirements: notApplicable()}},
	}

	testassert.NoErr(t, testassert.ErrOf(p.ReviewPlan(ctx, "rw-deliv-plan", delivPlan, &ancOwn)))
	closeNABatchOverHTTP(t, p, "rw-deliv-batch", cwd, v2, &ancOwn)
	shown, err := p.Show(ctx, anchorCard.TaskID)
	testassert.NoErr(t, err)
	input := integrationInput(t, p, api.IntegrationMember{TaskID: anchorCard.TaskID, Revision: shown.Revision, Generation: ancGrant.Claim.Generation, DeliveryCommit: v2}, ancGrant.Claim.ExecutionID, "rw-target-gen2")
	integrate(t, p, input, "rw-claim-int", ancOwn)
	readSvcDoc := func(name string) []byte {
		t.Helper()
		var data []byte
		testassert.NoErr(t, st2.Read(ctx, func(r *board.ReadTx) error {
			var found bool
			var e error
			data, found, e = r.ReadGroupDocument("00000000-service-group", name)
			if e == nil && !found {
				t.Fatalf("service doc %s missing", name)
			}
			return e
		}))

		return data
	}
	rawCurInt := readSvcDoc("integrations/" + targetID + "/current.json")
	var diskCurInt struct {
		Value api.Integration `json:"value"`
	}
	testassert.NoErr(t, json.Unmarshal(rawCurInt, &diskCurInt), "decode persisted current.json")

	curInt, err := p.Integration(ctx, targetID)
	testassert.False(t, err != nil || !reflect.DeepEqual(curInt, diskCurInt.Value) || curInt.Generation != 2 || curInt.Phase != "integrated", "GET /integrations/{id} != persisted current.json:\n got: %+v\nwant: %+v (err=%v)", curInt, diskCurInt.Value, err)

	obs, err := p.IntegrationObservation(ctx, targetID)
	testassert.False(t, err != nil || obs.Ticket == "" || obs.Integration == nil || !reflect.DeepEqual(*obs.Integration, diskCurInt.Value), "GET /integrations/{id}/observation != persisted current.json:\n got: %+v\nwant: %+v (err=%v)", obs, diskCurInt.Value, err)

	for _, execID := range []string{histExecID, "rw-target-gen2"} {
		rawExec := readSvcDoc("integrations/" + targetID + "/executions/" + execID + ".json")
		var diskExec api.Integration
		if err := json.Unmarshal(rawExec, &diskExec); err != nil {
			t.Fatalf("decode persisted execution %s: %v", execID, err)
		}
		gotExec, err := p.IntegrationExecution(ctx, targetID, execID)
		testassert.False(t, err != nil || !reflect.DeepEqual(gotExec, diskExec), "GET /integrations/{id}/executions/%s != persisted execution JSON:\n got: %+v\nwant: %+v (err=%v)", execID, gotExec, diskExec, err)
	}
	latestExec, err := p.IntegrationExecution(ctx, targetID, "rw-target-gen2")
	testassert.False(t, err != nil || latestExec.Generation != 2 || latestExec.ObservedTarget != v2 || len(latestExec.Request.Members) != 1, "GET /integrations/{id}/executions/{latest}: %+v %v", latestExec, err)

	byID := make(map[string]api.IntegrationMember, 2)
	for _, im := range latestExec.Request.Members {
		byID[im.TaskID] = im
	}
	for _, tid := range memberIDs {
		rawTaskInt := readSvcDoc("task-integrations/" + tid + "/" + strconv.FormatUint(byID[tid].Generation, 10) + ".json")
		var diskTaskInt api.Integration
		if err := json.Unmarshal(rawTaskInt, &diskTaskInt); err != nil {
			t.Fatalf("decode persisted task-integration %s: %v", tid, err)
		}
		ti, err := p.TaskIntegration(ctx, tid)
		testassert.False(t, err != nil || !reflect.DeepEqual(ti, diskTaskInt), "GET /tasks/%s/integration != persisted task-integration JSON:\n got: %+v\nwant: %+v (err=%v)", tid, ti, diskTaskInt, err)
	}

	testassert.NoErr(t, testassert.ErrOf(p.Move(ctx, "rw-done", anchorCard.TaskID, api.Move{State: "done", Result: "completed", DeliveryCommit: v2}, &ancOwn)))
	cleanup, err := p.TaskEvidenceCleanup(ctx, anchorCard.TaskID)
	testassert.NoErr(t, err)
	testassert.True(t, cleanup.Ready)
	issView, err := p.IssueResult(ctx, api.IssueResultQuery{SourceKey: imported.SourceKey, TaskID: anchorCard.TaskID})
	testassert.False(t, err != nil || !strings.Contains(string(issView.Work), anchorCard.TaskID), "POST /issues/results/view after settlement: %+v %v", issView, err)
}

func seedHistoricalIntegration(t *testing.T, f *fixture, base0, base1 string) (string, string) {
	t.Helper()
	ctx := t.Context()
	p := f.project("hist-host")
	task := withTaskBranch(t, p, todoTask(t, p, "hist-seed"))
	grant, err := claim(t, p, task.TaskID, "hist-host")
	testassert.NoErr(t, err)

	own := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	recordNoResiduals(t, p, task.TaskID, own)
	stageDelivery(t, p, grant, base1)
	testassert.NoErr(t, testassert.ErrOf(p.Move(ctx, "", task.TaskID, api.Move{State: "review", DeliveryCommit: base1}, &own)))

	cwd := "project:" + p.ID()
	plan := board.ReviewPlan{
		Schema: 1, PlanID: "hist-seed-plan", Sealed: true, Author: "claude", Basis: "seed target gen 1",
		CWD: cwd, ReportLanguage: "en", TaskIDs: []string{task.TaskID},
		Batches: []board.ReviewPlanBatch{{BatchID: "hist-seed-batch", TaskIDs: []string{task.TaskID}, Base: base0, TargetCommit: base1, Requirements: notApplicable()}},
	}
	testassert.NoErr(t, testassert.ErrOf(p.ReviewPlan(ctx, "", plan, &own)))

	closeNABatchOverHTTP(t, p, "hist-seed-batch", cwd, base1, &own)
	shown, err := p.Show(ctx, task.TaskID)
	testassert.NoErr(t, err)

	obs, err := p.IntegrationObservation(ctx, api.IntegrationID("refs/heads/v2"))
	testassert.NoErr(t, err)

	const histExecID = "exec-target-hist-gen1"
	req := api.IntegrationRequest{
		Purpose: "deliver", TargetRef: "refs/heads/v2", BaseCommit: base0, ExpectedTarget: base0, Commit: base1,
		ExecutionID: histExecID, ActorExecutionID: grant.Claim.ExecutionID,
		Decision: "confirm historical target gen 1", ObservationTicket: obs.Ticket,
		Members: []api.IntegrationMember{{TaskID: task.TaskID, Revision: shown.Revision, Generation: grant.Claim.Generation, DeliveryCommit: base1}},
		Edges:   []api.IntegrationEdge{{Ancestor: base0, Descendant: base1}, {Ancestor: base1, Descendant: base1}},
	}
	done := integrate(t, p, req, "hist", own)
	testassert.Eq(t, done.Generation, 1)
	return done.ID, histExecID
}
