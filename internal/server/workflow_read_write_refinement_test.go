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
	"github.com/dualface/kander/v2/internal/testassert"
	pubsrv "github.com/dualface/kander/v2/server"
)

func rawGET(t *testing.T, baseURL, clientID, path string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, baseURL+path, nil)
	testassert.NoErr(t, err)

	req.Header.Set(api.HeaderProtocol, "8")
	req.Header.Set(api.HeaderClientID, clientID)
	resp, err := http.DefaultClient.Do(req)
	testassert.NoErr(t, err)

	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	testassert.NoErr(t, err)

	return resp.StatusCode, body
}

func TestWorkflowReadWriteRefinement(t *testing.T) {
	t.Parallel()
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
	testassert.NoErr(t, err, "snapshot Info")

	pol, err := p.Policy(ctx)
	testassert.NoErr(t, err, "snapshot Policy")

	hosts, err := cli.Hosts(ctx)
	testassert.NoErr(t, err, "snapshot Hosts")

	list, err := p.ListWithOptions(ctx, api.TaskListOptions{})
	testassert.NoErr(t, err, "snapshot List")

	ev, err := p.Events(ctx, "", 0)
	testassert.NoErr(t, err, "snapshot Events")

	return projectPolicySnapshot{info: info, policy: pol, hosts: hosts, tasks: list.Tasks, eventCursor: ev.Cursor}
}

func testRWProjectPolicyHostsStartOrdersAndSubscribe(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	pub, err := pubsrv.Open(pubsrv.Options{DataDir: dir, TTL: 90 * time.Second, RenewInterval: 15 * time.Second, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Version: "test"})
	testassert.NoErr(t, err)

	t.Cleanup(func() { _ = pub.Close() })
	httpSrv := httptest.NewServer(pub.Handler())
	t.Cleanup(httpSrv.Close)

	cli, err := client.New(httpSrv.URL, "rw-host-a")
	testassert.NoErr(t, err)

	proj, err := cli.Register(ctx, "demo", "git@example.invalid:demo.git")
	testassert.NoErr(t, err)

	p := cli.Project(proj.ID)

	byName, err := cli.ProjectByName(ctx, "demo")
	testassert.False(t, err != nil || byName.ID != proj.ID || byName.Name != "demo", "GET /projects?name=demo: %+v %v", byName, err)

	info, err := p.Info(ctx)
	testassert.False(t, err != nil || !reflect.DeepEqual(info, byName), "GET /projects/{project} != GET /projects?name=demo: %+v vs %+v (%v)", info, byName, err)

	pol0, err := p.Policy(ctx)
	testassert.NoErr(t, err)

	rev1 := putPolicy(t, p, branchPolicy("main-only"))
	pol1, err := p.Policy(ctx)
	testassert.False(t, err != nil || pol1.Revision != rev1 || !strings.Contains(string(pol1.Values), `"main-only"`), "GET /policy after PUT: %+v %v", pol1, err)

	snapBeforeRefusal := captureProjectPolicySnapshot(t, cli, p)
	altValues := json.RawMessage(`{"git":{"branch_mode":"main-develop"},"review_stages":{"small":{"PMQA":"auto","Security":"auto"},"large":{"PMQA":"auto","Security":"auto"}},"agent_language":"en","issue":{"result_on_done":"auto"}}`)
	_, err = p.PutPolicy(ctx, "stale-policy-put", api.PolicyWrite{ExpectedRevision: pol0.Revision, Values: altValues, Submitter: "rw-test"})

	expectCode(t, err, api.CodePolicyRevisionConflict)
	snapAfterRefusal := captureProjectPolicySnapshot(t, cli, p)
	testassert.DeepEq(t, snapAfterRefusal, snapBeforeRefusal, "refused PUT /policy mutated project views:\nbefore: %+v\nafter:  %+v", snapBeforeRefusal, snapAfterRefusal)
	testassert.NoErr(t, testassert.ErrOf(cli.Heartbeat(ctx, api.HostHeartbeat{ClientID: "rw-host-a", Name: "rw-box", WorkerID: "worker-rw-1", Version: "test", Accepting: true, OrderProtocol: api.StartOrderProtocol, Projects: []api.HostProject{{Project: "demo", Agents: []string{"claude"}, Launchers: []string{"tmux"}}}}, 0)))

	hosts, err := cli.Hosts(ctx)
	testassert.NoErr(t, err, "GET /hosts")

	rawHosts, err := os.ReadFile(filepath.Join(dir, "hosts.json"))
	testassert.NoErr(t, err, "read persisted hosts.json")

	var diskHosts struct {
		Hosts []struct {
			api.HostHeartbeat
			LastHeartbeat time.Time `json:"last_heartbeat"`
		} `json:"hosts"`
	}
	testassert.NoErr(t, json.Unmarshal(rawHosts, &diskHosts), "decode persisted hosts.json")
	testassert.Eq(t, len(diskHosts.Hosts), 1, "persisted hosts.json count = %d, want 1", len(diskHosts.Hosts))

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
	testassert.DeepEq(t, hosts, api.HostList{Hosts: []api.Host{wantHost}}, "GET /hosts != persisted hosts.json projection:\n got: %+v\nwant: %+v", hosts, api.HostList{Hosts: []api.Host{wantHost}})

	orderTask := todoTask(t, p, "rw-order-task")
	ord, err := p.CreateStartOrder(ctx, "rw-create-order", api.NewStartOrder{TaskID: orderTask.TaskID, Host: "rw-box", Agent: "claude"})
	testassert.NoErr(t, err)

	readOrd, err := p.StartOrder(ctx, ord.ID)
	testassert.False(t, err != nil || !reflect.DeepEqual(readOrd, ord) || readOrd.State != api.StartOrderPending, "GET /start-orders/{order} after create: %+v vs %+v (%v)", readOrd, ord, err)

	canceledResp, err := p.CancelStartOrder(ctx, "rw-cancel-order", ord.ID)
	testassert.NoErr(t, err)

	canceledOrd, err := p.StartOrder(ctx, ord.ID)
	testassert.False(t, err != nil || !reflect.DeepEqual(canceledOrd, canceledResp) || canceledOrd.State != api.StartOrderCancelled, "GET /start-orders/{order} after cancel: %+v vs %+v (%v)", canceledOrd, canceledResp, err)

	page0, err := p.Events(ctx, "", 0)
	testassert.False(t, err != nil || !strings.Contains(page0.Cursor, ":"), "initial GET /events did not return valid epoch:seq cursor: %+v %v", page0, err)

	validBeforeOverflow := page0.Cursor

	subLive, err := pub.Subscribe(ctx, proj.ID, validBeforeOverflow)
	testassert.NoErr(t, err)

	subTask := todoTask(t, p, "rw-sub-event")
	var liveSubEvents []api.Event
	deadline := time.After(3 * time.Second)
	for len(liveSubEvents) < 2 {
		select {
		case notif := <-subLive:
			testassert.False(t, notif.Reset, "unexpected Reset on live subscribe: %+v", notif)

			liveSubEvents = append(liveSubEvents, notif.Event)
		case <-deadline:
			t.Fatalf("timed out waiting for live subscribe events (got %d)", len(liveSubEvents))
		}
	}
	pageLive, err := p.Events(ctx, validBeforeOverflow, 0)
	testassert.False(t, err != nil || pageLive.Reset, "HTTP GET /events after live task creation: %+v %v", pageLive, err)
	testassert.False(t, len(pageLive.Events) < len(liveSubEvents), "HTTP GET /events returned fewer events (%d) than Subscribe (%d)", len(pageLive.Events), len(liveSubEvents))
	testassert.DeepEq(t, liveSubEvents, pageLive.Events[:len(liveSubEvents)], "live Subscribe events != HTTP GET /events:\n sub: %+v\nhttp: %+v", liveSubEvents, pageLive.Events[:len(liveSubEvents)])

	sawSubTask := false
	for _, ev := range pageLive.Events {
		if ev.TaskID == subTask.TaskID {
			sawSubTask = true
			break
		}
	}
	testassert.True(t, sawSubTask, "live events did not include created task %s: %+v", subTask.TaskID, pageLive.Events)

	curBefore3 := pageLive.Cursor
	testassert.Contains(t, curBefore3, ":", "expected valid epoch:seq cursor, got %q", curBefore3)

	curRev := rev1
	for range 3 {
		next, err := p.PutPolicy(ctx, "", api.PolicyWrite{ExpectedRevision: curRev, Values: pol1.Values, Submitter: "rw-seq-check"})
		testassert.NoErr(t, err)

		curRev = next.Revision
	}
	page3, err := p.Events(ctx, curBefore3, 0)
	testassert.False(t, err != nil || page3.Reset || len(page3.Events) != 3 || page3.PolicyRevision != curRev, "un-aged HTTP GET /events across 3 PutPolicy writes: %+v (want 3 events, policyRev=%d) err=%v", page3, curRev, err)

	sub3, err := pub.Subscribe(ctx, proj.ID, curBefore3)
	testassert.NoErr(t, err)

	sub3Events := make([]api.Event, 0, 3)
	var sub3LastCursor string
	for range 3 {
		select {
		case notif := <-sub3:
			testassert.False(t, notif.Reset, "un-aged Subscribe unexpectedly reset: %+v", notif)

			sub3Events = append(sub3Events, notif.Event)
			sub3LastCursor = notif.Cursor
		case <-time.After(3 * time.Second):
			t.Fatalf("un-aged Subscribe timed out after %d events", len(sub3Events))
		}
	}
	testassert.DeepEq(t, sub3Events, page3.Events, "un-aged Subscribe events != HTTP GET /events:\n sub: %+v\nhttp: %+v", sub3Events, page3.Events)
	testassert.Eq(t, sub3LastCursor, page3.Cursor, "un-aged Subscribe last cursor %q != HTTP cursor %q", sub3LastCursor, page3.Cursor)

	for i, ev := range page3.Events {
		wantRev := rev1 + uint64(i+1)
		testassert.Eq(t, ev.Revision, wantRev, "policy event[%d] revision = %d, want %d (event=%+v)", i, ev.Revision, wantRev, ev)
		testassert.False(t, i > 0 && ev.Seq <= page3.Events[i-1].Seq, "policy event seq not strictly increasing: %+v", page3.Events)
	}

	validBeforeRestart := page3.Cursor
	httpSrv.Close()
	testassert.NoErr(t, pub.Close())

	pub2, err := pubsrv.Open(pubsrv.Options{DataDir: dir, TTL: 90 * time.Second, RenewInterval: 15 * time.Second, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Version: "test"})
	testassert.NoErr(t, err)

	t.Cleanup(func() { _ = pub2.Close() })
	httpSrv2 := httptest.NewServer(pub2.Handler())
	t.Cleanup(httpSrv2.Close)
	cli2, err := client.New(httpSrv2.URL, "rw-host-a")
	testassert.NoErr(t, err)

	p2 := cli2.Project(proj.ID)

	resumedPage, err := p2.Events(ctx, validBeforeRestart, 0)
	testassert.False(t, err != nil || resumedPage.Reset || resumedPage.Cursor != validBeforeRestart || len(resumedPage.Events) != 0 || resumedPage.PolicyRevision != curRev, "pre-restart cursor %q HTTP GET /events = %+v (want Reset=false, cursor=%q, policyRev=%d) err=%v", validBeforeRestart, resumedPage, validBeforeRestart, curRev, err)

	const staleEpochCursor = "00000000000000000000000000000000:1"
	agedPage, err := p2.Events(ctx, staleEpochCursor, 0)
	testassert.False(t, err != nil || !agedPage.Reset || agedPage.Cursor != validBeforeRestart || agedPage.PolicyRevision != curRev, "stale-epoch cursor %q HTTP GET /events = %+v (want Reset=true, cursor=%q, policyRev=%d) err=%v", staleEpochCursor, agedPage, validBeforeRestart, curRev, err)

	agedSub, err := pub2.Subscribe(ctx, proj.ID, staleEpochCursor)
	testassert.NoErr(t, err)

	select {
	case notif := <-agedSub:
		testassert.False(t, !notif.Reset || notif.Cursor != agedPage.Cursor, "stale-epoch cursor %q Subscribe = %+v, want Reset=true and Cursor=%q", staleEpochCursor, notif, agedPage.Cursor)

	case <-time.After(3 * time.Second):
		t.Fatal("stale-epoch embedded Subscribe did not emit reset notification")
	}

	freshCursor := validBeforeRestart
	nextPol, err := p2.PutPolicy(ctx, "rw-post-restart-pol", api.PolicyWrite{ExpectedRevision: curRev, Values: pol1.Values, Submitter: "rw-post-restart"})
	testassert.NoErr(t, err)

	tailPage, err := p2.Events(ctx, freshCursor, 0)
	testassert.False(t, err != nil || tailPage.Reset || len(tailPage.Events) != 1 || tailPage.PolicyRevision != nextPol.Revision, "fresh post-restart cursor %q HTTP GET /events = %+v (want Reset=false, 1 event, rev=%d) err=%v", freshCursor, tailPage, nextPol.Revision, err)

	tailSub, err := pub2.Subscribe(ctx, proj.ID, freshCursor)
	testassert.NoErr(t, err)

	select {
	case notif := <-tailSub:
		testassert.False(t, notif.Reset || !reflect.DeepEqual(notif.Event, tailPage.Events[0]) || notif.Cursor != tailPage.Cursor, "post-restart Subscribe = %+v, want event=%+v cursor=%q", notif, tailPage.Events[0], tailPage.Cursor)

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
	testassert.NoErr(t, err, "snap Info")

	pol, err := p.Policy(ctx)
	testassert.NoErr(t, err, "snap Policy")

	list, err := p.ListWithOptions(ctx, api.TaskListOptions{})
	testassert.NoErr(t, err, "snap List")

	show, err := p.Show(ctx, taskID)
	testassert.NoErr(t, err, "snap Show")

	doc, err := p.Document(ctx, taskID, "spec.md")
	testassert.NoErr(t, err, "snap Document")

	decs, err := p.Decisions(ctx, taskID)
	testassert.NoErr(t, err, "snap Decisions")

	execRec, err := p.ExecutionRecord(ctx, taskID)
	testassert.NoErr(t, err, "snap ExecutionRecord")

	execState, err := p.ExecutionState(ctx, taskID, own)
	testassert.NoErr(t, err, "snap ExecutionState")

	reqs, err := p.Requests(ctx, taskID)
	testassert.NoErr(t, err, "snap Requests")

	grp, err := p.Group(ctx, groupID)
	testassert.NoErr(t, err, "snap Group")

	chk, err := p.Check(ctx, api.CheckQuery{})
	testassert.NoErr(t, err, "snap Check")

	snap, err := p.Snapshot(ctx, api.SnapshotQuery{})
	testassert.NoErr(t, err, "snap Snapshot")

	return taskFullViewSnapshot{info: info, policy: pol, list: list.Tasks, show: show, doc: doc, decisions: decs, execRec: execRec, standing: execState.Standing, requests: reqs, group: grp, checkResult: chk, snapshot: snap}
}

func testRWTaskClaimViewVsVisibleClaimAndExecutionState(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t)
	p := f.project("host-a")
	other := f.project("host-b")

	polRev := putPolicy(t, p, branchPolicy("main-develop"))
	req := groupRequest(t, p)
	req.PolicyRevision, req.BranchMode = polRev, "main-only"
	testassert.NoErr(t, testassert.ErrOf(p.ClaimGroup(ctx, "rw-claim-group", req.Request.GroupID, req, nil)))

	memberID := req.Request.Members[0]

	_ = putPolicy(t, p, branchPolicy("main-only"))
	grant, err := p.Claim(ctx, "rw-claim-member", memberID, api.ClaimRequest{BranchMode: "main-only", PolicyRevision: polRev, ClientID: "host-a", ExecutionID: "rw-exec-1", Owner: "claude", Start: &api.StartInput{Session: "claude rw-session", Window: "tmux:$1:@1:%1"}})
	testassert.NoErr(t, err)

	own := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}

	shown, err := p.Show(ctx, memberID)
	testassert.False(t, err != nil || shown.Claim == nil || shown.Claim.BranchSnapshot == nil || shown.Claim.BranchSnapshot.Scope != api.BranchSnapshotGroup || shown.Claim.BranchSnapshot.BranchMode != "main-develop", "GET /tasks/{task} claimView did not resolve group BranchSnapshot: %+v %v", shown.Claim, err)

	listed, err := p.ListWithOptions(ctx, api.TaskListOptions{Group: req.Request.GroupID})
	testassert.NoErr(t, err)

	var listedMember *api.TaskSummary
	for i := range listed.Tasks {
		if listed.Tasks[i].TaskID == memberID {
			listedMember = &listed.Tasks[i]
			break
		}
	}
	testassert.False(t, listedMember == nil || listedMember.Claim == nil || listedMember.Claim.BranchSnapshot != nil, "GET /tasks visibleClaim unexpectedly inherited group BranchSnapshot: %+v", listedMember)

	execRec, err := p.ExecutionRecord(ctx, memberID)
	testassert.False(t, err != nil || execRec.TaskID != memberID || execRec.Session != "claude rw-session" || execRec.Status != board.ExecutionPending, "GET /execution/record: %+v %v", execRec, err)

	execState, err := p.ExecutionState(ctx, memberID, own)
	testassert.False(t, err != nil || execState.ObservationTicket == "", "GET /execution: %+v %v", execState, err)

	_, err = p.Execution(ctx, "rw-forged-adopt", memberID, api.ExecutionUpdate{Action: api.ExecutionAdopt, Decision: "forged-ticket", ExpectedRevision: execState.Task.Revision, ObservationTicket: execState.ObservationTicket + "-bad", Presence: &api.AgentObservation{Status: "alive", ObservedAt: f.clock.now()}}, own)
	expectCode(t, err, api.CodeEvidenceIncomplete)

	f.clock.advance(31 * time.Second)
	_, err = p.Execution(ctx, "rw-expired-adopt", memberID, api.ExecutionUpdate{Action: api.ExecutionAdopt, Decision: "expired-ticket", ExpectedRevision: execState.Task.Revision, ObservationTicket: execState.ObservationTicket, Presence: &api.AgentObservation{Status: "alive", ObservedAt: f.clock.now()}}, own)
	expectCode(t, err, api.CodeEvidenceIncomplete)

	freshExec, err := p.ExecutionState(ctx, memberID, own)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(p.Execution(ctx, "rw-fresh-adopt", memberID, api.ExecutionUpdate{Action: api.ExecutionAdopt, Decision: "fresh-ticket", ExpectedRevision: freshExec.Task.Revision, ObservationTicket: freshExec.ObservationTicket, Presence: &api.AgentObservation{Status: "alive", ObservedAt: f.clock.now()}}, own)), "fresh observation ticket refused")

	staleShow, err := p.Show(ctx, memberID)
	testassert.NoErr(t, err)

	staleDoc, err := p.Document(ctx, memberID, "spec.md")
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(p.PutDocument(ctx, "rw-intervening-doc", memberID, api.Document{Path: "spec.md", Text: staleDoc.Text + "\n<!-- intervening-write -->\n", ExpectedRevision: staleShow.Revision}, &own)), "intervening PutDocument failed")

	fullBeforeRefusal := captureTaskFullViewSnapshot(t, p, req.Request.GroupID, memberID, own)
	_, err = p.PutDocument(ctx, "rw-stale-doc", memberID, api.Document{Path: "spec.md", Text: staleDoc.Text + "\n<!-- stale-attempt -->\n", ExpectedRevision: staleShow.Revision}, &own)

	expectCode(t, err, api.CodeRevisionConflict)
	fullAfterRefusal := captureTaskFullViewSnapshot(t, p, req.Request.GroupID, memberID, own)
	testassert.DeepEq(t, fullAfterRefusal, fullBeforeRefusal, "refused stale PutDocument mutated one or more read views:\nbefore: %+v\nafter:  %+v", fullBeforeRefusal, fullAfterRefusal)
	testassert.NoErr(t, testassert.ErrOf(p.PutDocument(ctx, "rw-fresh-doc", memberID, api.Document{Path: "spec.md", Text: fullAfterRefusal.doc.Text + "\n<!-- rw-refreshed -->\n", ExpectedRevision: fullAfterRefusal.show.Revision}, &own)))

	shownUpdated, err := p.Show(ctx, memberID)
	testassert.False(t, err != nil || shownUpdated.Revision != fullAfterRefusal.show.Revision+1, "GET /tasks/{task} after fresh PUT: rev=%d err=%v", shownUpdated.Revision, err)

	docUpdated, err := p.Document(ctx, memberID, "spec.md")
	testassert.False(t, err != nil || !strings.Contains(docUpdated.Text, "rw-refreshed"), "GET /documents after fresh PUT: err=%v", err)

	esBeforeRestart, err := p.ExecutionState(ctx, memberID, own)
	testassert.False(t, err != nil || !esBeforeRestart.Standing.Evidence, "expected Standing.Evidence=true after document write before restart: %+v %v", esBeforeRestart.Standing, err)

	restartDir, restartClock := f.dir, f.clock
	f.stop()
	f = start(t, restartDir, restartClock)
	p, other = f.project("host-a"), f.project("host-b")
	esAfterRestart, err := p.ExecutionState(ctx, memberID, own)
	testassert.False(t, err != nil || !esAfterRestart.Standing.Evidence, "Standing.Evidence regressed across server restart: %+v %v", esAfterRestart.Standing, err)
	testassert.NoErr(t, testassert.ErrOf(p.RecordDecision(ctx, "rw-dec-1", memberID, api.DecisionHuman, api.DecisionInput{Question: "Proceed with refinement check?", Options: []api.DecisionOption{{Key: "A", Label: "proceed"}}, Answer: "A", RecordedBy: "user", Channel: "cli"})))
	testassert.NoErr(t, testassert.ErrOf(p.SetDecisionMode(ctx, "rw-dec-mode", memberID, api.SetDecisionMode{Mode: api.DecisionModeLeader})))

	boardRoot, err := f.srv.BoardRoot(p.ID())
	testassert.NoErr(t, err)

	decs, err := p.Decisions(ctx, memberID)
	testassert.NoErr(t, err, "GET /decisions")

	st, err := board.OpenStore(boardRoot)
	testassert.NoErr(t, err)

	defer st.Close()
	var wantDecs []board.DecisionRecord
	testassert.NoErr(t, st.Read(ctx, func(r *board.ReadTx) error {
		var e error
		wantDecs, e = r.Decisions(memberID)
		return e
	}), "authoritative board.Decisions")
	testassert.False(t, len(wantDecs) != 1 || !reflect.DeepEqual(decs.Decisions, wantDecs), "GET /decisions != authoritative board.Decisions:\n got: %+v\nwant: %+v", decs.Decisions, wantDecs)

	cr, err := other.CreateRequest(ctx, "rw-req-1", memberID, api.NewCollabRequest{Kind: "note", Message: "please confirm refinement", TargetGeneration: grant.Claim.Generation})
	testassert.NoErr(t, err)

	reqs, err := p.Requests(ctx, memberID)
	testassert.False(t, err != nil || len(reqs) != 1 || !reflect.DeepEqual(reqs[0], cr), "GET /requests: %+v vs %+v (%v)", reqs, cr, err)
	testassert.NoErr(t, testassert.ErrOf(p.AnswerRequest(ctx, "rw-ans-1", memberID, cr.ID, api.CollabAnswer{Status: "done", Note: "confirmed"}, own)))

	reqsAfter, err := p.Requests(ctx, memberID)
	testassert.False(t, err != nil || len(reqsAfter) != 1 || reqsAfter[0].Status != "done" || reqsAfter[0].Note != "confirmed", "GET /requests after answer: %+v %v", reqsAfter, err)

	chk, err := p.Check(ctx, api.CheckQuery{})
	testassert.NoErr(t, err, "POST /check")

	var wantCode int
	var wantOut string
	var wantErrs []string
	var scannedAuth board.Board
	var storedClaims []board.StoredClaim
	testassert.NoErr(t, st.Read(ctx, func(r *board.ReadTx) error {
		var e error
		wantCode, wantOut, wantErrs, e = r.CheckBoard(nil, false)
		if e != nil {
			return e
		}
		scannedAuth, e = r.ScanDispatches(nil)
		if e != nil {
			return e
		}
		storedClaims, e = r.ListClaims()
		return e
	}), "authoritative sqlite read")
	testassert.False(t, chk.Code != wantCode || chk.Output != wantOut || !slices.Equal(chk.Diagnostics, wantErrs), "POST /check != authoritative board.CheckBoard:\n got: code=%d output=%q diagnostics=%v\nwant: code=%d output=%q diagnostics=%v", chk.Code, chk.Output, chk.Diagnostics, wantCode, wantOut, wantErrs)

	snap, err := p.Snapshot(ctx, api.SnapshotQuery{Groups: []string{req.Request.GroupID}})
	testassert.NoErr(t, err, "POST /snapshot")

	wantView, err := board.CaptureView(scannedAuth, "project:"+p.ID())
	testassert.NoErr(t, err, "authoritative board.CaptureView")
	testassert.DeepEq(t, snap.View, wantView, "POST /snapshot View != authoritative board.CaptureView:\n got: %+v\nwant: %+v", snap.View, wantView)

	wantClaims := map[string]*api.ClaimView{}
	for _, sc := range storedClaims {
		if _, ok := scannedAuth.Entries[sc.TaskID]; !ok {
			continue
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
		if err := json.Unmarshal(sc.Payload, &diskClaim); err != nil {
			t.Fatalf("decode persisted claim %s: %v", sc.TaskID, err)
		}
		status := diskClaim.Status
		if status == "active" && !f.clock.now().Before(diskClaim.ExpiresAt) {
			status = "lapsed"
		}
		wantClaims[sc.TaskID] = &api.ClaimView{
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
	testassert.DeepEq(t, snap.Claims, wantClaims, "POST /snapshot Claims != persisted claim files:\n got: %+v\nwant: %+v", snap.Claims, wantClaims)

	grpView, err := p.Group(ctx, req.Request.GroupID)
	testassert.NoErr(t, err, "GET /groups/{group} for snapshot comparison")

	wantCoord := map[string]api.CoordinatorSummary{req.Request.GroupID: {GroupID: req.Request.GroupID, Claim: grpView.Claim, Revision: grpView.Checkpoint.Revision, Epoch: grpView.Checkpoint.Authority.Epoch, ContentHash: grpView.Checkpoint.ContentHash}}
	testassert.DeepEq(t, snap.Coordinators, wantCoord, "POST /snapshot Coordinators != GET /groups projection:\n got: %+v\nwant: %+v", snap.Coordinators, wantCoord)
}
