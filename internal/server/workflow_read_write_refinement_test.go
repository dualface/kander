package server_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/issue"
	pubsrv "github.com/dualface/kander/v2/server"
)

func rawGET(t *testing.T, baseURL, clientID, path string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, baseURL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(api.HeaderProtocol, "8")
	req.Header.Set(api.HeaderClientID, clientID)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, body
}

// TestWorkflowReadWriteRefinement verifies read-write refinement agreement
// across all 36 state-sensitive GET routes, all 5 read-only POST queries,
// embedded server.Subscribe, refusal read-view preservation, and stale-GET
// fencing (with fresh-GET recovery).
func TestWorkflowReadWriteRefinement(t *testing.T) {
	t.Run("ProjectPolicyHostsStartOrdersAndSubscribe", testRWProjectPolicyHostsStartOrdersAndSubscribe)
	t.Run("TaskClaimViewVsVisibleClaimAndExecutionState", testRWTaskClaimViewVsVisibleClaimAndExecutionState)
	t.Run("ReviewRuntimeEvidenceCompactionAndQueries", testRWReviewRuntimeEvidenceCompactionAndQueries)
	t.Run("IntegrationCleanupResidualsAndIssueResultViews", testRWIntegrationCleanupResidualsAndIssueResultViews)
}

func testRWProjectPolicyHostsStartOrdersAndSubscribe(t *testing.T) {
	ctx := t.Context()
	// Use public server.Server to exercise embedded server.Subscribe on the same
	// event log that GET /api/v1/projects/{project}/events serves.
	dir := t.TempDir()
	pub, err := pubsrv.Open(pubsrv.Options{
		DataDir: dir, TTL: 90 * time.Second, RenewInterval: 15 * time.Second,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Version: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pub.Close() })
	httpSrv := httptest.NewServer(pub.Handler())
	t.Cleanup(httpSrv.Close)

	cli, err := client.New(httpSrv.URL, "rw-host-a")
	if err != nil {
		t.Fatal(err)
	}
	proj, err := cli.Register(ctx, "demo", "git@example.invalid:demo.git")
	if err != nil {
		t.Fatal(err)
	}
	p := cli.Project(proj.ID)

	// 1-2. GET /api/v1/projects and GET /api/v1/projects/{project}.
	byName, err := cli.ProjectByName(ctx, "demo")
	if err != nil || byName.ID != proj.ID {
		t.Fatalf("GET /projects?name=demo: %+v %v", byName, err)
	}
	info, err := p.Info(ctx)
	if err != nil || info.ID != proj.ID || info.Name != "demo" {
		t.Fatalf("GET /projects/{project}: %+v %v", info, err)
	}

	// 3. GET /api/v1/projects/{project}/policy: immediate post-write agreement,
	// zero lag, and refused stale-revision write leaves policy view unchanged.
	pol0, err := p.Policy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rev1 := putPolicy(t, p, branchPolicy("main-only"))
	pol1, err := p.Policy(ctx)
	if err != nil || pol1.Revision != rev1 || !strings.Contains(string(pol1.Values), `"main-only"`) {
		t.Fatalf("GET /policy after PUT: %+v %v", pol1, err)
	}
	altValues := json.RawMessage(`{"git":{"branch_mode":"main-develop"},"review_stages":{"small":{"PMQA":"auto","Security":"auto"},"large":{"PMQA":"auto","Security":"auto"}},"agent_language":"en","issue":{"result_on_done":"auto"}}`)
	_, err = p.PutPolicy(ctx, "stale-policy-put", api.PolicyWrite{
		ExpectedRevision: pol0.Revision,
		Values:           altValues,
		Submitter:        "rw-test",
	})
	expectCode(t, err, api.CodePolicyRevisionConflict)
	polAfterRefusal, err := p.Policy(ctx)
	if err != nil || polAfterRefusal.Revision != pol1.Revision || !strings.Contains(string(polAfterRefusal.Values), `"main-only"`) {
		t.Fatalf("refused PUT /policy mutated GET /policy: %+v %v", polAfterRefusal, err)
	}

	// 4. GET /api/v1/hosts reflects POST /api/v1/hosts/heartbeat.
	if _, err := cli.Heartbeat(ctx, api.HostHeartbeat{
		ClientID:      "rw-host-a",
		Name:          "rw-box",
		WorkerID:      "worker-rw-1",
		Version:       "test",
		Accepting:     true,
		OrderProtocol: api.StartOrderProtocol,
		Projects:      []api.HostProject{{Project: "demo", Agents: []string{"claude"}, Launchers: []string{"tmux"}}},
	}, 0); err != nil {
		t.Fatal(err)
	}
	hosts, err := cli.Hosts(ctx)
	if err != nil || len(hosts.Hosts) != 1 || hosts.Hosts[0].Name != "rw-box" {
		t.Fatalf("GET /hosts: %+v %v", hosts, err)
	}

	// 5. GET /api/v1/projects/{project}/start-orders/{order} reflects create & cancel.
	orderTask := todoTask(t, p, "rw-order-task")
	ord, err := p.CreateStartOrder(ctx, "rw-create-order", api.NewStartOrder{
		TaskID: orderTask.TaskID,
		Host:   "rw-box",
		Agent:  "claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	readOrd, err := p.StartOrder(ctx, ord.ID)
	if err != nil || readOrd.ID != ord.ID || readOrd.State != api.StartOrderPending {
		t.Fatalf("GET /start-orders/{order} after create: %+v %v", readOrd, err)
	}
	if _, err := p.CancelStartOrder(ctx, "rw-cancel-order", ord.ID); err != nil {
		t.Fatal(err)
	}
	canceledOrd, err := p.StartOrder(ctx, ord.ID)
	if err != nil || canceledOrd.State != api.StartOrderCancelled {
		t.Fatalf("GET /start-orders/{order} after cancel: %+v %v", canceledOrd, err)
	}

	// 6. GET /api/v1/projects/{project}/events and embedded server.Subscribe share
	// the exact eventLog and both surface Reset: true on aged cursors.
	page0, err := p.Events(ctx, "", 0)
	if err != nil || page0.Cursor == "" {
		t.Fatalf("initial GET /events: %+v %v", page0, err)
	}
	subCh, err := pub.Subscribe(ctx, proj.ID, page0.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	_ = todoTask(t, p, "rw-sub-event")
	select {
	case notif := <-subCh:
		if notif.Reset || notif.Event.Kind == "" {
			t.Fatalf("unexpected live subscribe notification: %+v", notif)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("embedded server.Subscribe missed live event")
	}
	page1, err := p.Events(ctx, page0.Cursor, 0)
	if err != nil || len(page1.Events) == 0 || page1.Reset {
		t.Fatalf("GET /events missed live event: %+v %v", page1, err)
	}
	// Overflow the bounded 256-event log to verify aged cursor reset on BOTH
	// HTTP GET /events AND embedded server.Subscribe!
	for i := range 270 {
		if _, err := p.PutPolicy(ctx, "", api.PolicyWrite{
			ExpectedRevision: rev1 + uint64(i),
			Values:           pol1.Values,
			Submitter:        "rw-overflow",
		}); err != nil {
			t.Fatal(err)
		}
	}
	agedPage, err := p.Events(ctx, "1", 0)
	if err != nil || !agedPage.Reset {
		t.Fatalf("expected Reset=true for aged HTTP cursor, got %+v %v", agedPage, err)
	}
	agedSub, err := pub.Subscribe(ctx, proj.ID, "1")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case notif := <-agedSub:
		if !notif.Reset {
			t.Fatalf("expected Reset=true for aged Subscribe cursor, got %+v", notif)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("aged embedded Subscribe did not emit reset notification")
	}
}

func testRWTaskClaimViewVsVisibleClaimAndExecutionState(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t)
	p := f.project("host-a")
	other := f.project("host-b")

	// Set policy and create a task group so group BranchSnapshot is fixed on the group.
	polRev := putPolicy(t, p, branchPolicy("main-develop"))
	req := groupRequest(t, p)
	req.PolicyRevision, req.BranchMode = polRev, "main-only"
	if _, err := p.ClaimGroup(ctx, "rw-claim-group", req.Request.GroupID, req, nil); err != nil {
		t.Fatal(err)
	}
	memberID := req.Request.Members[0]
	// Change project policy AFTER group claim to prove claimView resolves the group's frozen snapshot.
	_ = putPolicy(t, p, branchPolicy("main-only"))
	grant, err := p.Claim(ctx, "rw-claim-member", memberID, api.ClaimRequest{
		BranchMode:     "main-only",
		PolicyRevision: polRev,
		ClientID:       "host-a",
		ExecutionID:    "rw-exec-1",
		Owner:          "claude",
		Start:          &api.StartInput{Session: "claude rw-session", Window: "tmux:$1:@1:%1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	own := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}

	// Contrast GET .../tasks/{task} (claimView) vs GET .../tasks (visibleClaim):
	// claimView resolves group BranchSnapshot; visibleClaim omits claimPending and
	// does NOT inherit group BranchSnapshot!
	shown, err := p.Show(ctx, memberID)
	if err != nil || shown.Claim == nil || shown.Claim.BranchSnapshot == nil ||
		shown.Claim.BranchSnapshot.Scope != api.BranchSnapshotGroup ||
		shown.Claim.BranchSnapshot.BranchMode != "main-develop" {
		t.Fatalf("GET /tasks/{task} claimView did not resolve group BranchSnapshot: %+v %v", shown.Claim, err)
	}
	listed, err := p.ListWithOptions(ctx, api.TaskListOptions{Group: req.Request.GroupID})
	if err != nil {
		t.Fatal(err)
	}
	var listedMember *api.TaskSummary
	for i := range listed.Tasks {
		if listed.Tasks[i].TaskID == memberID {
			listedMember = &listed.Tasks[i]
			break
		}
	}
	if listedMember == nil || listedMember.Claim == nil || listedMember.Claim.BranchSnapshot != nil {
		t.Fatalf("GET /tasks visibleClaim unexpectedly inherited group BranchSnapshot: %+v", listedMember)
	}

	// GET .../tasks/{task}/execution/record & GET .../tasks/{task}/execution:
	// monotonic Standing.Evidence & 30s ObservationTicket (forged/expired refused, fresh accepted!).
	execRec, err := p.ExecutionRecord(ctx, memberID)
	if err != nil || execRec.TaskID != memberID || execRec.Session != "claude rw-session" || execRec.Status != board.ExecutionPending {
		t.Fatalf("GET /execution/record: %+v %v", execRec, err)
	}
	execState, err := p.ExecutionState(ctx, memberID, own)
	if err != nil || execState.ObservationTicket == "" {
		t.Fatalf("GET /execution: %+v %v", execState, err)
	}
	// Forged ticket refused; fresh ticket accepted for ExecutionAdopt.
	_, err = p.Execution(ctx, "rw-forged-adopt", memberID, api.ExecutionUpdate{
		Action: api.ExecutionAdopt, Decision: "forged-ticket",
		ExpectedRevision: execState.Task.Revision, ObservationTicket: execState.ObservationTicket + "-bad",
		Presence: &api.AgentObservation{Status: "alive", ObservedAt: f.clock.now()},
	}, own)
	if err == nil {
		t.Fatal("forged observation ticket was accepted")
	}
	// Advance 31s (past 30s observation window) -> old ticket expired -> refused!
	f.clock.advance(31 * time.Second)
	_, err = p.Execution(ctx, "rw-expired-adopt", memberID, api.ExecutionUpdate{
		Action: api.ExecutionAdopt, Decision: "expired-ticket",
		ExpectedRevision: execState.Task.Revision, ObservationTicket: execState.ObservationTicket,
		Presence: &api.AgentObservation{Status: "alive", ObservedAt: f.clock.now()},
	}, own)
	if err == nil {
		t.Fatal("expired observation ticket (>30s) was accepted")
	}
	// Refresh GET .../execution and adopt cleanly!
	freshExec, err := p.ExecutionState(ctx, memberID, own)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Execution(ctx, "rw-fresh-adopt", memberID, api.ExecutionUpdate{
		Action: api.ExecutionAdopt, Decision: "fresh-ticket",
		ExpectedRevision: freshExec.Task.Revision, ObservationTicket: freshExec.ObservationTicket,
		Presence: &api.AgentObservation{Status: "alive", ObservedAt: f.clock.now()},
	}, own); err != nil {
		t.Fatalf("fresh observation ticket refused: %v", err)
	}

	// GET .../tasks/{task}/documents/{path...}, stale-GET write refusal, and fresh-GET recovery.
	shownBefore, err := p.Show(ctx, memberID)
	if err != nil {
		t.Fatal(err)
	}
	docBefore, err := p.Document(ctx, memberID, "spec.md")
	if err != nil {
		t.Fatal(err)
	}
	staleRev := shownBefore.Revision - 1
	_, err = p.PutDocument(ctx, "rw-stale-doc", memberID, api.Document{
		Path: "spec.md", Text: docBefore.Text + "\nstale\n", ExpectedRevision: staleRev,
	}, &own)
	expectCode(t, err, api.CodeRevisionConflict)
	shownAfterRefusal, err := p.Show(ctx, memberID)
	if err != nil || shownAfterRefusal.Revision != shownBefore.Revision {
		t.Fatalf("refused PutDocument mutated GET /tasks/{task}: rev %d->%d", shownBefore.Revision, shownAfterRefusal.Revision)
	}
	docAfterRefusal, err := p.Document(ctx, memberID, "spec.md")
	if err != nil || docAfterRefusal.Text != docBefore.Text {
		t.Fatalf("refused PutDocument mutated GET /documents")
	}
	// Refresh from GET and succeed!
	if _, err := p.PutDocument(ctx, "rw-fresh-doc", memberID, api.Document{
		Path: "spec.md", Text: docAfterRefusal.Text + "\n<!-- rw-refreshed -->\n", ExpectedRevision: shownAfterRefusal.Revision,
	}, &own); err != nil {
		t.Fatal(err)
	}
	shownUpdated, err := p.Show(ctx, memberID)
	if err != nil || shownUpdated.Revision != shownAfterRefusal.Revision+1 {
		t.Fatalf("GET /tasks/{task} after fresh PUT: rev=%d err=%v", shownUpdated.Revision, err)
	}
	docUpdated, err := p.Document(ctx, memberID, "spec.md")
	if err != nil || !strings.Contains(docUpdated.Text, "rw-refreshed") {
		t.Fatalf("GET /documents after fresh PUT: err=%v", err)
	}
	// Verify GET .../tasks/{task}/execution preserves monotonic Standing.Evidence across server restart.
	esBeforeRestart, err := p.ExecutionState(ctx, memberID, own)
	if err != nil || !esBeforeRestart.Standing.Evidence {
		t.Fatalf("expected Standing.Evidence=true after document write before restart: %+v %v", esBeforeRestart.Standing, err)
	}
	restartDir, restartClock := f.dir, f.clock
	f.stop()
	f = start(t, restartDir, restartClock)
	p, other = f.project("host-a"), f.project("host-b")
	esAfterRestart, err := p.ExecutionState(ctx, memberID, own)
	if err != nil || !esAfterRestart.Standing.Evidence {
		t.Fatalf("Standing.Evidence regressed across server restart: %+v %v", esAfterRestart.Standing, err)
	}

	// GET .../tasks/{task}/decisions reflects RecordDecision & SetDecisionMode.
	if _, err := p.RecordDecision(ctx, "rw-dec-1", memberID, api.DecisionHuman, api.DecisionInput{
		Question:   "Proceed with refinement check?",
		Options:    []api.DecisionOption{{Key: "A", Label: "proceed"}},
		Answer:     "A",
		RecordedBy: "user",
		Channel:    "cli",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.SetDecisionMode(ctx, "rw-dec-mode", memberID, api.SetDecisionMode{
		Mode: api.DecisionModeLeader,
	}); err != nil {
		t.Fatal(err)
	}
	decs, err := p.Decisions(ctx, memberID)
	if err != nil || len(decs.Decisions) != 1 || decs.Decisions[0].Answer != "A" {
		t.Fatalf("GET /decisions: %+v %v", decs, err)
	}

	// GET .../tasks/{task}/requests reflects CreateRequest & AnswerRequest.
	cr, err := other.CreateRequest(ctx, "rw-req-1", memberID, api.NewCollabRequest{
		Kind: "note", Message: "please confirm refinement", TargetGeneration: grant.Claim.Generation,
	})
	if err != nil {
		t.Fatal(err)
	}
	reqs, err := p.Requests(ctx, memberID)
	if err != nil || len(reqs) != 1 || reqs[0].ID != cr.ID {
		t.Fatalf("GET /requests: %+v %v", reqs, err)
	}
	if _, err := p.AnswerRequest(ctx, "rw-ans-1", memberID, cr.ID, api.CollabAnswer{
		Status: "done", Note: "confirmed",
	}, own); err != nil {
		t.Fatal(err)
	}

	// Read-only POST queries: POST .../check and POST .../snapshot.
	chk, err := p.Check(ctx, api.CheckQuery{})
	if err != nil {
		t.Fatalf("POST /check: %v", err)
	}
	_ = chk
	snap, err := p.Snapshot(ctx, api.SnapshotQuery{})
	if err != nil || len(snap.View.Cards) == 0 {
		t.Fatalf("POST /snapshot: len=%d err=%v", len(snap.View.Cards), err)
	}
}

func testRWReviewRuntimeEvidenceCompactionAndQueries(t *testing.T) {
	ctx := t.Context()
	w := newCoordWorld(t, func(s *worldSpec) { s.working = [2]bool{true, true} })
	for i, id := range w.tasks {
		recordNoResiduals(t, w.hosts[i], id, w.holder(i))
		w.toReview(i)
	}

	// GET .../tasks/{task}/deliveries/{commit}.
	card0 := w.show(w.tasks[0])
	deliv, err := w.coordinator.Delivery(ctx, w.tasks[0], card0.Delivery.Commit)
	if err != nil || deliv.Commit != card0.Delivery.Commit {
		t.Fatalf("GET /deliveries/{commit}: %+v %v", deliv, err)
	}

	// POST .../reviews/members (read-only POST query) and GET .../groups/{group}.
	remaining, err := w.coordinator.ReviewRemaining(ctx, w.request.Request.Members)
	if err != nil || len(remaining) != 2 {
		t.Fatalf("POST /reviews/members: %v %v", remaining, err)
	}
	grp, err := w.coordinator.Group(ctx, coordGroup)
	if err != nil || grp.Checkpoint.GroupID != coordGroup {
		t.Fatalf("GET /groups/{group}: %+v %v", grp, err)
	}

	// POST .../groups/{group}/facts (read-only POST query).
	recInput := board.CoordinatorReconcile{
		GroupID: coordGroup, CWD: "/rw/clone", ExpectedRevision: grp.Checkpoint.Revision,
		Authority: grp.Checkpoint.Authority, Members: map[string]board.CoordinatorObservation{},
	}
	for id := range grp.Checkpoint.Members {
		recInput.Members[id] = board.CoordinatorObservation{Revision: w.show(id).Revision}
	}
	if _, err := w.coordinator.CoordinatorFacts(ctx, coordGroup, recInput); err != nil {
		t.Fatalf("POST /groups/{group}/facts: %v", err)
	}

	// Open plan, run rework review so incremental evidence, dispatch validate, and
	// review-range all have real authoritative artifacts!
	plan := w.plan("rw-rev-plan", required(), coordBase, coordTarget)
	plan.Sealed = false
	if err := w.writePlan(plan, "rw-rev-plan", w.proof()); err != nil {
		t.Fatal(err)
	}
	batch := plan.Batches[0].BatchID
	nextPrep := reviewFixAndResubmit(t, w, batch)
	run2 := w.finalize(w.prepare(nextPrep), cleanReviewReport)
	publishAssigned(t, w, run2, map[string][]string{})

	// GET .../reviews/plans/{plan}, /batches/{batch}, /batches/{batch}/view, /progress/{task}.
	if _, err := w.coordinator.ReviewResource(ctx, "plans", plan.PlanID); err != nil {
		t.Fatalf("GET /reviews/plans/{plan}: %v", err)
	}
	if _, err := w.coordinator.ReviewResource(ctx, "batches", batch); err != nil {
		t.Fatalf("GET /reviews/batches/{batch}: %v", err)
	}
	if _, err := w.coordinator.ReviewBatchView(ctx, batch); err != nil {
		t.Fatalf("GET /reviews/batches/{batch}/view: %v", err)
	}
	if _, err := w.coordinator.ReviewProgress(ctx, w.tasks[0]); err != nil {
		t.Fatalf("GET /reviews/progress/{task}: %v", err)
	}

	// GET .../reviews/evidence/{run}/original/{name} AND /input/{name} AND /incremental AND /status.
	if _, err := w.coordinator.ReviewEvidence(ctx, run2.RunID, "original", "task-context.md"); err != nil {
		t.Fatalf("GET /reviews/evidence/{run}/original/{name}: %v", err)
	}
	if _, err := w.coordinator.ReviewEvidence(ctx, run2.RunID, "input", "review-context.md"); err != nil {
		t.Fatalf("GET /reviews/evidence/{run}/input/{name}: %v", err)
	}
	incPath := "/api/v1/projects/" + w.coordinator.ID() + "/reviews/evidence/" + run2.RunID + "/incremental"
	if code, body := rawGET(t, w.f.http.URL, "coordinator", incPath); code != http.StatusOK {
		t.Fatalf("GET /reviews/evidence/{run}/incremental: status=%d body=%s", code, string(body))
	}
	statusPath := "/api/v1/projects/" + w.coordinator.ID() + "/reviews/evidence/" + run2.RunID + "/status"
	if code, body := rawGET(t, w.f.http.URL, "coordinator", statusPath); code != http.StatusOK || !strings.Contains(string(body), "needs_interpretation") {
		t.Fatalf("GET /reviews/evidence/{run}/status: status=%d body=%s", code, string(body))
	}

	// GET .../reviews/runs/{run}: inject damaged compaction receipt and verify
	// CompactionError is surfaced WITHOUT hiding the run's own metadata!
	boardRoot, err := w.f.srv.BoardRoot(w.coordinator.ID())
	if err != nil {
		t.Fatal(err)
	}
	compDir := filepath.Join(boardRoot, ".kander", "groups", "00000000-prune-group", "compactions")
	if err := os.MkdirAll(compDir, 0o700); err != nil {
		t.Fatal(err)
	}
	corruptCompaction := filepath.Join(compDir, run2.RunID+".json")
	if err := os.WriteFile(corruptCompaction, []byte("{corrupt-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	rawRun, err := w.coordinator.ReviewResource(ctx, "runs", run2.RunID)
	if err != nil {
		t.Fatalf("GET /reviews/runs/{run} failed when compaction receipt damaged: %v", err)
	}
	var runState api.ReviewRunState
	if err := json.Unmarshal(rawRun, &runState); err != nil {
		t.Fatal(err)
	}
	if runState.RunID != run2.RunID || runState.CompactionError == "" {
		t.Fatalf("damaged compaction receipt masked run or omitted error: %+v", runState)
	}
	// Remove corrupt receipt before exercising dispatch review-range (which fail-closes on corrupt receipts).
	if err := os.Remove(corruptCompaction); err != nil {
		t.Fatal(err)
	}

	// Close the review batch and seal the plan so GET /dispatches/review-range has closed review evidence.
	w.closeBatch(batch, map[string]board.ReviewRoleConclusion{"PMQA": {RunID: run2.RunID, PassedAt: run2.Commit, Basis: "rw refinement"}})
	sealExt := board.ReviewPlanExtension{
		PlanID: plan.PlanID, ExpectedRevision: readPlan(t, w.coordinator, plan.PlanID).Revision,
		Seal: true, Author: "coordinator", Basis: "review complete",
	}
	if _, err := w.coordinator.ReviewAction(ctx, "rw-seal-plan", "extend-plan", sealExt, w.proof()); err != nil {
		t.Fatal(err)
	}
	// GET .../tasks/{task}/dispatches/{dispatch}, /review-range, and /{dispatch}/validate
	// (validating the superseded fix round after batch closure MUST fail-close!).
	if _, err := w.hosts[0].Dispatch(ctx, w.tasks[0], "fix-round"); err != nil {
		t.Fatalf("GET /dispatches/{dispatch}: %v", err)
	}
	if _, err := w.hosts[0].DispatchRange(ctx, w.tasks[0]); err != nil {
		t.Fatalf("GET /dispatches/review-range: %v", err)
	}
	if err := w.hosts[0].ValidateDispatch(ctx, w.tasks[0], "fix-round"); !api.IsCode(err, api.CodeBoardRejected) {
		t.Fatalf("expected GET /dispatches/{dispatch}/validate to reject closed batch fix round, got %v", err)
	}

	// GET .../publications/{publication} reflects PreparePublication!
	c0, c1 := w.show(w.tasks[0]), w.show(w.tasks[1])
	rawPlan, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := w.hosts[0].PreparePublication(ctx, api.PublicationPrepare{
		ID:        "rw-pub-1",
		Operation: "review-plan",
		Payload:   rawPlan,
		Members: []api.PublicationMember{
			{TaskID: w.tasks[0], Revision: c0.Revision, Generation: c0.Claim.Generation},
			{TaskID: w.tasks[1], Revision: c1.Revision, Generation: c1.Claim.Generation},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	gotPub, err := w.hosts[0].Publication(ctx, pub.ID)
	if err != nil || gotPub.ID != pub.ID || gotPub.Status != "prepared" {
		t.Fatalf("GET /publications/{publication}: %+v %v", gotPub, err)
	}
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

	// Import issue -> anchor card in group, plus one sibling card.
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

	// GET .../issues/index reflects ImportIssue.
	rawIdx, err := p.IssueIndex(ctx)
	if err != nil || !strings.Contains(string(rawIdx), imported.TaskID) {
		t.Fatalf("GET /issues/index: %s %v", string(rawIdx), err)
	}

	// Prepare anchor card (in group) & claim it.
	card, err := p.Show(ctx, imported.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	txt := strings.ReplaceAll(card.Text, "<FILL_IN>", "filled")
	txt = strings.Replace(txt, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
	txt = strings.Replace(txt, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	txt = strings.Replace(txt, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	txt = strings.Replace(txt, "## DISCUSSION\n", "## DISCUSSION\n\nCARD_REVIEW: PASS\nSELF_REVIEW: PASS\n", 1)
	card, err = p.PutDocument(ctx, "rw-prep-anc", imported.TaskID, api.Document{Path: "spec.md", Text: txt, ExpectedRevision: card.Revision}, nil)
	if err != nil {
		t.Fatal(err)
	}
	card, err = p.Move(ctx, "rw-anc-todo", imported.TaskID, api.Move{State: "todo"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	card = withTaskBranch(t, p, card)
	grant, err := claim(t, p, card.TaskID, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	own := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}

	// Record ordinary residual AND seed a review-deferred item to test GET /residuals
	// default hiding vs include_deferred=true & category=review-deferred!
	recRes, err := p.RecordResiduals(ctx, "rw-res-rec", card.TaskID, residualRecord("ordinary-rw-item"), &own)
	if err != nil || len(recRes.Items) != 1 {
		t.Fatalf("RecordResiduals: %+v %v", recRes, err)
	}
	cardPaths, err := filepath.Glob(filepath.Join(f.dir, "projects", "*", "board", ".kander", "groups", board.ResidualControlGroup, "cards", card.TaskID+".json"))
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
	deferredID := card.TaskID + ".002"
	items := cardDoc["items"].([]any)
	items = append(items, map[string]any{
		"item_id": deferredID, "task_id": card.TaskID,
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

	// Default GET /residuals hides review-deferred!
	defList, err := p.Residuals(ctx, client.ResidualFilter{Task: card.TaskID})
	if err != nil || len(defList.Items) != 1 || defList.Items[0].ItemID != recRes.Items[0].ItemID {
		t.Fatalf("default GET /residuals should hide review-deferred: %+v %v", defList, err)
	}
	// include_deferred=true surfaces BOTH!
	incList, err := p.Residuals(ctx, client.ResidualFilter{Task: card.TaskID, IncludeDeferred: true})
	if err != nil || len(incList.Items) != 2 {
		t.Fatalf("GET /residuals?include_deferred=true: %+v %v", incList, err)
	}
	// explicit category=review-deferred surfaces ONLY the deferred item!
	catList, err := p.Residuals(ctx, client.ResidualFilter{Task: card.TaskID, Categories: []string{board.ResidualCategoryReviewDeferred}})
	if err != nil || len(catList.Items) != 1 || catList.Items[0].ItemID != deferredID {
		t.Fatalf("GET /residuals?category=review-deferred: %+v %v", catList, err)
	}
	// GET /residuals/{item} works for both.
	det, err := p.Residual(ctx, deferredID)
	if err != nil || det.Item.ItemID != deferredID {
		t.Fatalf("GET /residuals/{item}: %+v %v", det, err)
	}

	// Standalone no-delivery card with a closed N/A plan must report Phase=="not-applicable"
	// on GET .../tasks/{task}/integration!
	naTask := todoTask(t, p, "rw-na-integration")
	naGrant, err := claim(t, p, naTask.TaskID, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	closeNoDeliveryPlan(t, p, naGrant, "")
	naInt, err := p.TaskIntegration(ctx, naTask.TaskID)
	if err != nil || naInt.Phase != "not-applicable" {
		t.Fatalf("GET /tasks/{task}/integration on closed N/A no-delivery plan = %+v %v, want phase=not-applicable", naInt, err)
	}

	// Before delivery: GET .../tasks/{task}/integration returns 404, cleanup Ready=false,
	// and POST .../issues/results/view refuses!
	_, err = p.TaskIntegration(ctx, card.TaskID)
	expectCode(t, err, api.CodeNotFound)
	clBefore, err := p.TaskEvidenceCleanup(ctx, card.TaskID)
	if err != nil || clBefore.Ready {
		t.Fatalf("TaskEvidenceCleanup before terminal: %+v %v", clBefore, err)
	}
	gclBefore, err := p.GroupEvidenceCleanup(ctx, group)
	if err != nil || gclBefore.Ready {
		t.Fatalf("GroupEvidenceCleanup before terminal: %+v %v", gclBefore, err)
	}
	if _, err := p.IssueResult(ctx, api.IssueResultQuery{SourceKey: imported.SourceKey, TaskID: card.TaskID}); err == nil {
		t.Fatal("POST /issues/results/view admitted non-done card")
	}

	// Deliver card through group integration (target gen 2) and finish wrap-up -> done.
	stageDelivery(t, p, grant, v2)
	if _, err := p.Move(ctx, "rw-to-rev", card.TaskID, api.Move{State: "review", DeliveryCommit: v2}, &own); err != nil {
		t.Fatal(err)
	}
	cwd := "project:" + p.ID()
	plan := board.ReviewPlan{
		Schema: 1, PlanID: "rw-deliv-plan", Sealed: true, Author: "claude", Basis: "rw cleanup",
		CWD: cwd, ReportLanguage: "en", TaskIDs: []string{card.TaskID},
		Batches: []board.ReviewPlanBatch{{
			BatchID: "rw-deliv-batch", TaskIDs: []string{card.TaskID}, Base: base1, TargetCommit: v2, Requirements: notApplicable(),
		}},
	}
	if _, err := p.ReviewPlan(ctx, "rw-deliv-plan", plan, &own); err != nil {
		t.Fatal(err)
	}
	closeNABatchOverHTTP(t, p, "rw-deliv-batch", cwd, v2, &own)
	coordReq, lease := claimGroupCoordinator(t, p, group, []string{card.TaskID})
	member := groupDeliveryMember{host: p, hostID: "host-a", taskID: card.TaskID, grant: grant, delivery: v2}
	in := groupDeliverInput(t, p, group, coordReq.ExecutionID, "rw-target-gen2", base1, v2, []groupDeliveryMember{member})
	ig, err := p.ClaimIntegration(ctx, "rw-claim-int", in, client.Claim{Token: lease.Token, Generation: lease.Claim.Generation})
	if err != nil || ig.Integration.Generation != 2 {
		t.Fatalf("ClaimIntegration gen 2: %+v %v", ig, err)
	}
	confirmGroupIntegration(t, f, p, ig, base1, v2)

	// GET .../integrations/{id}, /observation, /executions/{exec} (BOTH gen 1 and gen 2!), /tasks/{task}/integration.
	curInt, err := p.Integration(ctx, targetID)
	if err != nil || curInt.Generation != 2 || curInt.Phase != "integrated" {
		t.Fatalf("GET /integrations/{id}: %+v %v", curInt, err)
	}
	obs, err := p.IntegrationObservation(ctx, targetID)
	if err != nil || obs.Ticket == "" || obs.Integration == nil {
		t.Fatalf("GET /integrations/{id}/observation: %+v %v", obs, err)
	}
	if hist, err := p.IntegrationExecution(ctx, targetID, histExecID); err != nil || hist.Generation != 1 {
		t.Fatalf("GET /integrations/{id}/executions/{hist}: %+v %v", hist, err)
	}
	if latest, err := p.IntegrationExecution(ctx, targetID, "rw-target-gen2"); err != nil || latest.Generation != 2 {
		t.Fatalf("GET /integrations/{id}/executions/{latest}: %+v %v", latest, err)
	}
	taskInt, err := p.TaskIntegration(ctx, card.TaskID)
	if err != nil || taskInt.Phase != "integrated" || taskInt.Generation != 2 {
		t.Fatalf("GET /tasks/{task}/integration: %+v %v", taskInt, err)
	}

	// Wrap up into done -> evidence-cleanup Ready=true AND POST /issues/results/view succeeds!
	wrap := wrapUpRound(t, p, taskInt.Request.Members[0], taskInt, "wrap-rw")
	prepWrap, err := p.DispatchAction(ctx, "rw-prep-wrap", card.TaskID, "prepare", api.DispatchCommand{Input: &wrap, CardRevision: taskInt.Request.Members[0].Revision}, own)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.ValidateDispatch(ctx, card.TaskID, "wrap-rw"); err != nil {
		t.Fatalf("GET /dispatches/{dispatch}/validate on live prepared wrap-up: %v", err)
	}
	if _, err := p.Move(ctx, "rw-wrap-work", card.TaskID, api.Move{State: "working", Authorization: prepWrap.Authorization}, &own); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Move(ctx, "rw-wrap-done", card.TaskID, api.Move{State: "done", Result: "completed", DeliveryCommit: v2, Authorization: prepWrap.Authorization}, &own); err != nil {
		t.Fatal(err)
	}
	// Before coordinator reconcile witnesses the completed wrap-up, group cleanup stays Ready=false!
	if unwit, err := p.GroupEvidenceCleanup(ctx, group); err != nil || unwit.Ready {
		t.Fatalf("expected GroupEvidenceCleanup Ready=false before wrap-up witness: %+v %v", unwit, err)
	}
	grpView, err := p.Group(ctx, group)
	if err != nil {
		t.Fatal(err)
	}
	doneCard, err := p.Show(ctx, card.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	doneWrap, err := p.Dispatch(ctx, card.TaskID, "wrap-rw")
	if err != nil {
		t.Fatal(err)
	}
	reconcile := board.CoordinatorReconcile{
		GroupID: group, CWD: cwd, ExpectedRevision: grpView.Checkpoint.Revision,
		Authority: grpView.Checkpoint.Authority,
		Members: map[string]board.CoordinatorObservation{
			card.TaskID: {
				Revision:       doneCard.Revision,
				DispatchID:     doneWrap.Input.ID,
				Epoch:          doneWrap.Authorization.Epoch,
				Base:           doneWrap.Input.Base,
				DeliveryCommit: v2,
			},
		},
	}
	facts, err := p.CoordinatorFacts(ctx, group, reconcile)
	if err != nil {
		t.Fatal(err)
	}
	checks := make([]api.CoordinatorGitCheck, len(facts))
	for i, fact := range facts {
		checks[i] = api.CoordinatorGitCheck{Facts: fact}
	}
	if _, err := p.CoordinatorAction(ctx, "rw-reconcile-witness", group, "reconcile", api.GroupReconcile{
		Request: reconcile, Checks: checks,
	}, client.Claim{Token: lease.Token, Generation: lease.Claim.Generation}); err != nil {
		t.Fatal(err)
	}
	clAfter, err := p.TaskEvidenceCleanup(ctx, card.TaskID)
	if err != nil || !clAfter.Ready || !slices.Contains(clAfter.Tasks, card.TaskID) {
		t.Fatalf("GET /tasks/{task}/evidence-cleanup after done: %+v %v", clAfter, err)
	}
	gclAfter, err := p.GroupEvidenceCleanup(ctx, group)
	if err != nil || !gclAfter.Ready || !slices.Contains(gclAfter.Tasks, card.TaskID) {
		t.Fatalf("GET /groups/{group}/evidence-cleanup after done: %+v %v", gclAfter, err)
	}
	issView, err := p.IssueResult(ctx, api.IssueResultQuery{SourceKey: imported.SourceKey, TaskID: card.TaskID})
	if err != nil || !strings.Contains(string(issView.Work), card.TaskID) {
		t.Fatalf("POST /issues/results/view after done: %+v %v", issView, err)
	}
}
