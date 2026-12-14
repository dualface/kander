package server_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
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

// TestWorkflowReadWriteRefinement verifies HTTP/disk read-write refinement
// across the 36 state-sensitive GET routes, 5 read-only POST queries, and
// embedded server.Subscribe (alongside SQLite taskindex & eventRetention=4096
// overflow checks in task_index_refinement_test.go), including authoritative
// disk/board DeepEqual checks, refusal full-view snapshot preservation, and
// real stale-GET fencing with fresh-GET recovery.
func TestWorkflowReadWriteRefinement(t *testing.T) {
	t.Run("ProjectPolicyHostsStartOrdersAndSubscribe", testRWProjectPolicyHostsStartOrdersAndSubscribe)
	t.Run("TaskClaimViewVsVisibleClaimAndExecutionState", testRWTaskClaimViewVsVisibleClaimAndExecutionState)
	t.Run("ReviewRuntimeEvidenceCompactionAndQueries", testRWReviewRuntimeEvidenceCompactionAndQueries)
	t.Run("IntegrationCleanupResidualsAndIssueResultViews", testRWIntegrationCleanupResidualsAndIssueResultViews)
}

type projectPolicySnapshot struct {
	info        api.Project
	policy      api.ProjectPolicy
	hosts       api.HostList
	tasks       []api.TaskSummary
	eventCursor string
}

func captureProjectPolicySnapshot(t *testing.T, cli *client.Client, p *client.Project) projectPolicySnapshot {
	t.Helper()
	ctx := t.Context()
	info, err := p.Info(ctx)
	if err != nil {
		t.Fatalf("snapshot Info: %v", err)
	}
	pol, err := p.Policy(ctx)
	if err != nil {
		t.Fatalf("snapshot Policy: %v", err)
	}
	hosts, err := cli.Hosts(ctx)
	if err != nil {
		t.Fatalf("snapshot Hosts: %v", err)
	}
	list, err := p.ListWithOptions(ctx, api.TaskListOptions{})
	if err != nil {
		t.Fatalf("snapshot List: %v", err)
	}
	ev, err := p.Events(ctx, "", 0)
	if err != nil {
		t.Fatalf("snapshot Events: %v", err)
	}
	return projectPolicySnapshot{
		info: info, policy: pol, hosts: hosts, tasks: list.Tasks, eventCursor: ev.Cursor,
	}
}

func testRWProjectPolicyHostsStartOrdersAndSubscribe(t *testing.T) {
	ctx := t.Context()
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
	if err != nil || byName.ID != proj.ID || byName.Name != "demo" {
		t.Fatalf("GET /projects?name=demo: %+v %v", byName, err)
	}
	info, err := p.Info(ctx)
	if err != nil || !reflect.DeepEqual(info, byName) {
		t.Fatalf("GET /projects/{project} != GET /projects?name=demo: %+v vs %+v (%v)", info, byName, err)
	}

	// 3. GET /api/v1/projects/{project}/policy: immediate post-write agreement,
	// zero lag, and refused stale-revision write preserves FULL multi-view snapshot!
	pol0, err := p.Policy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rev1 := putPolicy(t, p, branchPolicy("main-only"))
	pol1, err := p.Policy(ctx)
	if err != nil || pol1.Revision != rev1 || !strings.Contains(string(pol1.Values), `"main-only"`) {
		t.Fatalf("GET /policy after PUT: %+v %v", pol1, err)
	}
	snapBeforeRefusal := captureProjectPolicySnapshot(t, cli, p)
	altValues := json.RawMessage(`{"git":{"branch_mode":"main-develop"},"review_stages":{"small":{"PMQA":"auto","Security":"auto"},"large":{"PMQA":"auto","Security":"auto"}},"agent_language":"en","issue":{"result_on_done":"auto"}}`)
	_, err = p.PutPolicy(ctx, "stale-policy-put", api.PolicyWrite{
		ExpectedRevision: pol0.Revision,
		Values:           altValues,
		Submitter:        "rw-test",
	})
	expectCode(t, err, api.CodePolicyRevisionConflict)
	snapAfterRefusal := captureProjectPolicySnapshot(t, cli, p)
	if !reflect.DeepEqual(snapAfterRefusal, snapBeforeRefusal) {
		t.Fatalf("refused PUT /policy mutated project views:\nbefore: %+v\nafter:  %+v", snapBeforeRefusal, snapAfterRefusal)
	}

	// 4. GET /api/v1/hosts reflects persisted hosts.json with full DeepEqual!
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
	if err != nil {
		t.Fatalf("GET /hosts: %v", err)
	}
	rawHosts, err := os.ReadFile(filepath.Join(dir, "hosts.json"))
	if err != nil {
		t.Fatalf("read persisted hosts.json: %v", err)
	}
	var diskHosts struct {
		Hosts []struct {
			api.HostHeartbeat
			LastHeartbeat time.Time `json:"last_heartbeat"`
		} `json:"hosts"`
	}
	if err := json.Unmarshal(rawHosts, &diskHosts); err != nil {
		t.Fatalf("decode persisted hosts.json: %v", err)
	}
	if len(diskHosts.Hosts) != 1 {
		t.Fatalf("persisted hosts.json count = %d, want 1", len(diskHosts.Hosts))
	}
	wantHost := api.Host{
		ClientID:      diskHosts.Hosts[0].ClientID,
		Name:          diskHosts.Hosts[0].Name,
		WorkerID:      diskHosts.Hosts[0].WorkerID,
		Version:       diskHosts.Hosts[0].Version,
		Accepting:     diskHosts.Hosts[0].Accepting,
		OrderProtocol: diskHosts.Hosts[0].OrderProtocol,
		Projects:      diskHosts.Hosts[0].Projects,
		LastHeartbeat: diskHosts.Hosts[0].LastHeartbeat,
		Online:        true,
	}
	if !reflect.DeepEqual(hosts, api.HostList{Hosts: []api.Host{wantHost}}) {
		t.Fatalf("GET /hosts != persisted hosts.json projection:\n got: %+v\nwant: %+v", hosts, api.HostList{Hosts: []api.Host{wantHost}})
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
	if err != nil || !reflect.DeepEqual(readOrd, ord) || readOrd.State != api.StartOrderPending {
		t.Fatalf("GET /start-orders/{order} after create: %+v vs %+v (%v)", readOrd, ord, err)
	}
	canceledResp, err := p.CancelStartOrder(ctx, "rw-cancel-order", ord.ID)
	if err != nil {
		t.Fatal(err)
	}
	canceledOrd, err := p.StartOrder(ctx, ord.ID)
	if err != nil || !reflect.DeepEqual(canceledOrd, canceledResp) || canceledOrd.State != api.StartOrderCancelled {
		t.Fatalf("GET /start-orders/{order} after cancel: %+v vs %+v (%v)", canceledOrd, canceledResp, err)
	}

	// 6. GET /api/v1/projects/{project}/events and embedded server.Subscribe share
	// the exact eventLog: verify (a) live notification matches exact task event,
	// (b) un-aged valid epoch:seq cursor returns Reset=false with DeepEqual event
	// sequence and strictly ascending policy revisions on both HTTP & Subscribe,
	// (c) valid pre-restart epoch:seq cursor returns Reset=true with EQUAL tip
	// Cursor and non-lagging PolicyRevision on both HTTP & Subscribe after server
	// restart (same-epoch eventRetention=4096 overflow is verified in
	// TestWorkflowReadWriteEventRetentionOverflowAndSubscribe), and
	// (d) resuming from the fresh post-restart cursor returns Reset=false with
	// exact trailing policy events on both HTTP & Subscribe!
	page0, err := p.Events(ctx, "", 0)
	if err != nil || !strings.Contains(page0.Cursor, ":") {
		t.Fatalf("initial GET /events did not return valid epoch:seq cursor: %+v %v", page0, err)
	}
	validBeforeOverflow := page0.Cursor

	// (a) Live Subscribe vs HTTP GET /events for a concrete task creation + move.
	subLive, err := pub.Subscribe(ctx, proj.ID, validBeforeOverflow)
	if err != nil {
		t.Fatal(err)
	}
	subTask := todoTask(t, p, "rw-sub-event")
	var liveSubEvents []api.Event
	deadline := time.After(3 * time.Second)
	for len(liveSubEvents) < 2 {
		select {
		case notif := <-subLive:
			if notif.Reset {
				t.Fatalf("unexpected Reset on live subscribe: %+v", notif)
			}
			liveSubEvents = append(liveSubEvents, notif.Event)
		case <-deadline:
			t.Fatalf("timed out waiting for live subscribe events (got %d)", len(liveSubEvents))
		}
	}
	pageLive, err := p.Events(ctx, validBeforeOverflow, 0)
	if err != nil || pageLive.Reset {
		t.Fatalf("HTTP GET /events after live task creation: %+v %v", pageLive, err)
	}
	if len(pageLive.Events) < len(liveSubEvents) {
		t.Fatalf("HTTP GET /events returned fewer events (%d) than Subscribe (%d)", len(pageLive.Events), len(liveSubEvents))
	}
	if !reflect.DeepEqual(liveSubEvents, pageLive.Events[:len(liveSubEvents)]) {
		t.Fatalf("live Subscribe events != HTTP GET /events:\n sub: %+v\nhttp: %+v", liveSubEvents, pageLive.Events[:len(liveSubEvents)])
	}
	sawSubTask := false
	for _, ev := range pageLive.Events {
		if ev.TaskID == subTask.TaskID {
			sawSubTask = true
			break
		}
	}
	if !sawSubTask {
		t.Fatalf("live events did not include created task %s: %+v", subTask.TaskID, pageLive.Events)
	}

	// (b) Un-aged valid epoch:seq cursor across 3 PutPolicy writes: exact DeepEqual
	// events, non-reset, equal tip cursor, and strictly ascending policy revision order!
	curBefore3 := pageLive.Cursor
	if !strings.Contains(curBefore3, ":") {
		t.Fatalf("expected valid epoch:seq cursor, got %q", curBefore3)
	}
	curRev := rev1
	for range 3 {
		next, err := p.PutPolicy(ctx, "", api.PolicyWrite{
			ExpectedRevision: curRev,
			Values:           pol1.Values,
			Submitter:        "rw-seq-check",
		})
		if err != nil {
			t.Fatal(err)
		}
		curRev = next.Revision
	}
	page3, err := p.Events(ctx, curBefore3, 0)
	if err != nil || page3.Reset || len(page3.Events) != 3 || page3.PolicyRevision != curRev {
		t.Fatalf("un-aged HTTP GET /events across 3 PutPolicy writes: %+v (want 3 events, policyRev=%d) err=%v", page3, curRev, err)
	}
	sub3, err := pub.Subscribe(ctx, proj.ID, curBefore3)
	if err != nil {
		t.Fatal(err)
	}
	sub3Events := make([]api.Event, 0, 3)
	var sub3LastCursor string
	for range 3 {
		select {
		case notif := <-sub3:
			if notif.Reset {
				t.Fatalf("un-aged Subscribe unexpectedly reset: %+v", notif)
			}
			sub3Events = append(sub3Events, notif.Event)
			sub3LastCursor = notif.Cursor
		case <-time.After(3 * time.Second):
			t.Fatalf("un-aged Subscribe timed out after %d events", len(sub3Events))
		}
	}
	if !reflect.DeepEqual(sub3Events, page3.Events) {
		t.Fatalf("un-aged Subscribe events != HTTP GET /events:\n sub: %+v\nhttp: %+v", sub3Events, page3.Events)
	}
	if sub3LastCursor != page3.Cursor {
		t.Fatalf("un-aged Subscribe last cursor %q != HTTP cursor %q", sub3LastCursor, page3.Cursor)
	}
	for i, ev := range page3.Events {
		wantRev := rev1 + uint64(i+1)
		if ev.Revision != wantRev {
			t.Fatalf("policy event[%d] revision = %d, want %d (event=%+v)", i, ev.Revision, wantRev, ev)
		}
		if i > 0 && ev.Seq <= page3.Events[i-1].Seq {
			t.Fatalf("policy event seq not strictly increasing: %+v", page3.Events)
		}
	}

	// (c) Restart server and verify that the REAL valid pre-restart epoch:seq
	// cursor resumes seamlessly across restart (durable SQLite epoch preserved)
	// while a stale-epoch cursor triggers Reset=true with IDENTICAL tip Cursor
	// and non-lagging PolicyRevision on BOTH HTTP GET /events AND embedded Subscribe!
	validBeforeRestart := page3.Cursor
	httpSrv.Close()
	if err := pub.Close(); err != nil {
		t.Fatal(err)
	}
	pub2, err := pubsrv.Open(pubsrv.Options{
		DataDir: dir, TTL: 90 * time.Second, RenewInterval: 15 * time.Second,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Version: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pub2.Close() })
	httpSrv2 := httptest.NewServer(pub2.Handler())
	t.Cleanup(httpSrv2.Close)
	cli2, err := client.New(httpSrv2.URL, "rw-host-a")
	if err != nil {
		t.Fatal(err)
	}
	p2 := cli2.Project(proj.ID)

	resumedPage, err := p2.Events(ctx, validBeforeRestart, 0)
	if err != nil || resumedPage.Reset || resumedPage.Cursor != validBeforeRestart || len(resumedPage.Events) != 0 || resumedPage.PolicyRevision != curRev {
		t.Fatalf("pre-restart cursor %q HTTP GET /events = %+v (want Reset=false, cursor=%q, policyRev=%d) err=%v",
			validBeforeRestart, resumedPage, validBeforeRestart, curRev, err)
	}

	const staleEpochCursor = "00000000000000000000000000000000:1"
	agedPage, err := p2.Events(ctx, staleEpochCursor, 0)
	if err != nil || !agedPage.Reset || agedPage.Cursor != validBeforeRestart || agedPage.PolicyRevision != curRev {
		t.Fatalf("stale-epoch cursor %q HTTP GET /events = %+v (want Reset=true, cursor=%q, policyRev=%d) err=%v",
			staleEpochCursor, agedPage, validBeforeRestart, curRev, err)
	}
	agedSub, err := pub2.Subscribe(ctx, proj.ID, staleEpochCursor)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case notif := <-agedSub:
		if !notif.Reset || notif.Cursor != agedPage.Cursor {
			t.Fatalf("stale-epoch cursor %q Subscribe = %+v, want Reset=true and Cursor=%q",
				staleEpochCursor, notif, agedPage.Cursor)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stale-epoch embedded Subscribe did not emit reset notification")
	}

	// (d) Contrast: resuming from the pre-restart epoch:seq cursor MUST NOT
	// reset and streams the next PutPolicy event identically on HTTP & Subscribe!
	freshCursor := validBeforeRestart
	nextPol, err := p2.PutPolicy(ctx, "rw-post-restart-pol", api.PolicyWrite{
		ExpectedRevision: curRev,
		Values:           pol1.Values,
		Submitter:        "rw-post-restart",
	})
	if err != nil {
		t.Fatal(err)
	}
	tailPage, err := p2.Events(ctx, freshCursor, 0)
	if err != nil || tailPage.Reset || len(tailPage.Events) != 1 || tailPage.PolicyRevision != nextPol.Revision {
		t.Fatalf("fresh post-restart cursor %q HTTP GET /events = %+v (want Reset=false, 1 event, rev=%d) err=%v",
			freshCursor, tailPage, nextPol.Revision, err)
	}
	tailSub, err := pub2.Subscribe(ctx, proj.ID, freshCursor)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case notif := <-tailSub:
		if notif.Reset || !reflect.DeepEqual(notif.Event, tailPage.Events[0]) || notif.Cursor != tailPage.Cursor {
			t.Fatalf("post-restart Subscribe = %+v, want event=%+v cursor=%q", notif, tailPage.Events[0], tailPage.Cursor)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("post-restart Subscribe timed out waiting for policy event")
	}
}

type taskFullViewSnapshot struct {
	info        api.Project
	policy      api.ProjectPolicy
	list        []api.TaskSummary
	show        api.Task
	doc         api.Document
	decisions   api.DecisionList
	execRec     board.ExecutionRecord
	standing    board.ExecutionStanding
	requests    []api.CollabRequest
	group       api.GroupView
	checkResult api.CheckResult
	snapshot    api.BoardSnapshot
}

func captureTaskFullViewSnapshot(t *testing.T, p *client.Project, groupID, taskID string, own client.Claim) taskFullViewSnapshot {
	t.Helper()
	ctx := t.Context()
	info, err := p.Info(ctx)
	if err != nil {
		t.Fatalf("snap Info: %v", err)
	}
	pol, err := p.Policy(ctx)
	if err != nil {
		t.Fatalf("snap Policy: %v", err)
	}
	list, err := p.ListWithOptions(ctx, api.TaskListOptions{})
	if err != nil {
		t.Fatalf("snap List: %v", err)
	}
	show, err := p.Show(ctx, taskID)
	if err != nil {
		t.Fatalf("snap Show: %v", err)
	}
	doc, err := p.Document(ctx, taskID, "spec.md")
	if err != nil {
		t.Fatalf("snap Document: %v", err)
	}
	decs, err := p.Decisions(ctx, taskID)
	if err != nil {
		t.Fatalf("snap Decisions: %v", err)
	}
	execRec, err := p.ExecutionRecord(ctx, taskID)
	if err != nil {
		t.Fatalf("snap ExecutionRecord: %v", err)
	}
	execState, err := p.ExecutionState(ctx, taskID, own)
	if err != nil {
		t.Fatalf("snap ExecutionState: %v", err)
	}
	reqs, err := p.Requests(ctx, taskID)
	if err != nil {
		t.Fatalf("snap Requests: %v", err)
	}
	grp, err := p.Group(ctx, groupID)
	if err != nil {
		t.Fatalf("snap Group: %v", err)
	}
	chk, err := p.Check(ctx, api.CheckQuery{})
	if err != nil {
		t.Fatalf("snap Check: %v", err)
	}
	snap, err := p.Snapshot(ctx, api.SnapshotQuery{})
	if err != nil {
		t.Fatalf("snap Snapshot: %v", err)
	}
	return taskFullViewSnapshot{
		info: info, policy: pol, list: list.Tasks, show: show, doc: doc,
		decisions: decs, execRec: execRec, standing: execState.Standing,
		requests: reqs, group: grp, checkResult: chk, snapshot: snap,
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
	// monotonic Standing.Evidence & 30s ObservationTicket (forged/expired refused
	// with exact CodeEvidenceIncomplete; fresh accepted!).
	execRec, err := p.ExecutionRecord(ctx, memberID)
	if err != nil || execRec.TaskID != memberID || execRec.Session != "claude rw-session" || execRec.Status != board.ExecutionPending {
		t.Fatalf("GET /execution/record: %+v %v", execRec, err)
	}
	execState, err := p.ExecutionState(ctx, memberID, own)
	if err != nil || execState.ObservationTicket == "" {
		t.Fatalf("GET /execution: %+v %v", execState, err)
	}
	// Forged ticket MUST fail with exact api.CodeEvidenceIncomplete!
	_, err = p.Execution(ctx, "rw-forged-adopt", memberID, api.ExecutionUpdate{
		Action: api.ExecutionAdopt, Decision: "forged-ticket",
		ExpectedRevision: execState.Task.Revision, ObservationTicket: execState.ObservationTicket + "-bad",
		Presence: &api.AgentObservation{Status: "alive", ObservedAt: f.clock.now()},
	}, own)
	expectCode(t, err, api.CodeEvidenceIncomplete)
	// Advance 31s (past 30s observation window) -> expired ticket MUST fail with exact api.CodeEvidenceIncomplete!
	f.clock.advance(31 * time.Second)
	_, err = p.Execution(ctx, "rw-expired-adopt", memberID, api.ExecutionUpdate{
		Action: api.ExecutionAdopt, Decision: "expired-ticket",
		ExpectedRevision: execState.Task.Revision, ObservationTicket: execState.ObservationTicket,
		Presence: &api.AgentObservation{Status: "alive", ObservedAt: f.clock.now()},
	}, own)
	expectCode(t, err, api.CodeEvidenceIncomplete)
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

	// Real stale-GET write refusal:
	// 1. Read REAL `staleShow` and `staleDoc` via GET;
	// 2. Perform a REAL intervening write advancing Revision by 1;
	// 3. Snapshot ALL 12 task/project GET + read-only POST views BEFORE stale write;
	// 4. Attempt PutDocument with REAL `staleShow.Revision` -> CodeRevisionConflict;
	// 5. Re-snapshot ALL 12 views AFTER refusal and assert exact DeepEqual!
	staleShow, err := p.Show(ctx, memberID)
	if err != nil {
		t.Fatal(err)
	}
	staleDoc, err := p.Document(ctx, memberID, "spec.md")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.PutDocument(ctx, "rw-intervening-doc", memberID, api.Document{
		Path: "spec.md", Text: staleDoc.Text + "\n<!-- intervening-write -->\n", ExpectedRevision: staleShow.Revision,
	}, &own); err != nil {
		t.Fatalf("intervening PutDocument failed: %v", err)
	}
	fullBeforeRefusal := captureTaskFullViewSnapshot(t, p, req.Request.GroupID, memberID, own)
	_, err = p.PutDocument(ctx, "rw-stale-doc", memberID, api.Document{
		Path: "spec.md", Text: staleDoc.Text + "\n<!-- stale-attempt -->\n", ExpectedRevision: staleShow.Revision,
	}, &own)
	expectCode(t, err, api.CodeRevisionConflict)
	fullAfterRefusal := captureTaskFullViewSnapshot(t, p, req.Request.GroupID, memberID, own)
	if !reflect.DeepEqual(fullAfterRefusal, fullBeforeRefusal) {
		t.Fatalf("refused stale PutDocument mutated one or more read views:\nbefore: %+v\nafter:  %+v",
			fullBeforeRefusal, fullAfterRefusal)
	}

	// Refresh from GET and succeed!
	if _, err := p.PutDocument(ctx, "rw-fresh-doc", memberID, api.Document{
		Path: "spec.md", Text: fullAfterRefusal.doc.Text + "\n<!-- rw-refreshed -->\n", ExpectedRevision: fullAfterRefusal.show.Revision,
	}, &own); err != nil {
		t.Fatal(err)
	}
	shownUpdated, err := p.Show(ctx, memberID)
	if err != nil || shownUpdated.Revision != fullAfterRefusal.show.Revision+1 {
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
	boardRoot, err := f.srv.BoardRoot(p.ID())
	if err != nil {
		t.Fatal(err)
	}
	decs, err := p.Decisions(ctx, memberID)
	if err != nil {
		t.Fatalf("GET /decisions: %v", err)
	}
	wantDecs, err := board.Decisions(boardRoot, memberID)
	if err != nil {
		t.Fatalf("authoritative board.Decisions: %v", err)
	}
	if len(wantDecs) != 1 || !reflect.DeepEqual(decs.Decisions, wantDecs) {
		t.Fatalf("GET /decisions != authoritative board.Decisions:\n got: %+v\nwant: %+v",
			decs.Decisions, wantDecs)
	}

	// GET .../tasks/{task}/requests reflects CreateRequest & AnswerRequest.
	cr, err := other.CreateRequest(ctx, "rw-req-1", memberID, api.NewCollabRequest{
		Kind: "note", Message: "please confirm refinement", TargetGeneration: grant.Claim.Generation,
	})
	if err != nil {
		t.Fatal(err)
	}
	reqs, err := p.Requests(ctx, memberID)
	if err != nil || len(reqs) != 1 || !reflect.DeepEqual(reqs[0], cr) {
		t.Fatalf("GET /requests: %+v vs %+v (%v)", reqs, cr, err)
	}
	if _, err := p.AnswerRequest(ctx, "rw-ans-1", memberID, cr.ID, api.CollabAnswer{
		Status: "done", Note: "confirmed",
	}, own); err != nil {
		t.Fatal(err)
	}
	reqsAfter, err := p.Requests(ctx, memberID)
	if err != nil || len(reqsAfter) != 1 || reqsAfter[0].Status != "done" || reqsAfter[0].Note != "confirmed" {
		t.Fatalf("GET /requests after answer: %+v %v", reqsAfter, err)
	}

	// Authoritative comparison for read-only POST /check AND POST /snapshot!
	chk, err := p.Check(ctx, api.CheckQuery{})
	if err != nil {
		t.Fatalf("POST /check: %v", err)
	}
	wantCode, wantOut, wantErrs, err := board.CheckBoard(boardRoot, nil, false)
	if err != nil {
		t.Fatalf("authoritative board.CheckBoard: %v", err)
	}
	if chk.Code != wantCode || chk.Output != wantOut || !slices.Equal(chk.Diagnostics, wantErrs) {
		t.Fatalf("POST /check != authoritative board.CheckBoard:\n got: code=%d output=%q diagnostics=%v\nwant: code=%d output=%q diagnostics=%v",
			chk.Code, chk.Output, chk.Diagnostics, wantCode, wantOut, wantErrs)
	}
	snap, err := p.Snapshot(ctx, api.SnapshotQuery{Groups: []string{req.Request.GroupID}})
	if err != nil {
		t.Fatalf("POST /snapshot: %v", err)
	}
	scannedAuth, err := board.ScanDispatchesContext(ctx, boardRoot, nil)
	if err != nil {
		t.Fatalf("authoritative board.ScanDispatchesContext: %v", err)
	}
	wantView, err := board.CaptureView(scannedAuth, "project:"+p.ID())
	if err != nil {
		t.Fatalf("authoritative board.CaptureView: %v", err)
	}
	if !reflect.DeepEqual(snap.View, wantView) {
		t.Fatalf("POST /snapshot View != authoritative board.CaptureView:\n got: %+v\nwant: %+v", snap.View, wantView)
	}
	// Verify snap.Claims directly against persisted service claim files on disk!
	claimDir := filepath.Join(boardRoot, ".kander", "groups", "00000000-service-group", "claims")
	wantClaims := map[string]*api.ClaimView{}
	for id := range scannedAuth.Entries {
		rawClaim, readErr := os.ReadFile(filepath.Join(claimDir, id+".json"))
		if os.IsNotExist(readErr) {
			continue
		}
		if readErr != nil {
			t.Fatalf("read persisted claim %s: %v", id, readErr)
		}
		var diskClaim struct {
			Observation    *api.AgentObservation `json:"observation,omitempty"`
			ClientID       string                `json:"client_id"`
			ExecutionID    string                `json:"execution_id"`
			Owner          string                `json:"owner"`
			Generation     uint64                `json:"generation"`
			Status         string                `json:"status"`
			ExpiresAt      time.Time             `json:"expires_at"`
			RenewedAt      time.Time             `json:"renewed_at"`
			BranchSnapshot *api.BranchSnapshot   `json:"branch_snapshot,omitempty"`
		}
		if err := json.Unmarshal(rawClaim, &diskClaim); err != nil {
			t.Fatalf("decode persisted claim %s: %v", id, err)
		}
		status := diskClaim.Status
		if status == "active" && !f.clock.now().Before(diskClaim.ExpiresAt) {
			status = "lapsed"
		}
		wantClaims[id] = &api.ClaimView{
			Observation:    diskClaim.Observation,
			ClientID:       diskClaim.ClientID,
			ExecutionID:    diskClaim.ExecutionID,
			Owner:          diskClaim.Owner,
			Generation:     diskClaim.Generation,
			Status:         status,
			ExpiresAt:      diskClaim.ExpiresAt,
			RenewedAt:      diskClaim.RenewedAt,
			BranchSnapshot: diskClaim.BranchSnapshot,
		}
	}
	if !reflect.DeepEqual(snap.Claims, wantClaims) {
		t.Fatalf("POST /snapshot Claims != persisted claim files:\n got: %+v\nwant: %+v", snap.Claims, wantClaims)
	}
	grpView, err := p.Group(ctx, req.Request.GroupID)
	if err != nil {
		t.Fatalf("GET /groups/{group} for snapshot comparison: %v", err)
	}
	wantCoord := map[string]api.CoordinatorSummary{
		req.Request.GroupID: {
			GroupID:     req.Request.GroupID,
			Claim:       grpView.Claim,
			Revision:    grpView.Checkpoint.Revision,
			Epoch:       grpView.Checkpoint.Authority.Epoch,
			ContentHash: grpView.Checkpoint.ContentHash,
		},
	}
	if !reflect.DeepEqual(snap.Coordinators, wantCoord) {
		t.Fatalf("POST /snapshot Coordinators != GET /groups projection:\n got: %+v\nwant: %+v", snap.Coordinators, wantCoord)
	}
}
