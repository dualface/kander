package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
)

func retirementCLI(t *testing.T, dir string, seal, ready bool) string {
	t.Helper()
	args := []string{"--data", dir}
	if seal {
		args = append(args, "--seal", "--hosts-confirmed")
	}
	code, stdout, stderr := commandtest.Capture(func() int { return commandtest.Run(server.NewRetirementCommand(), args...) })
	var report struct {
		ServerReady bool `json:"server_ready"`
		Sealed      bool `json:"sealed"`
	}
	if err := json.Unmarshal([]byte(stdout), &report); err != nil || report.ServerReady != ready || (code == 0) != ready || seal && report.Sealed != ready {
		t.Fatalf("retirement result %d %s %s (%v)", code, stdout, stderr, err)
	}
	return stdout
}

func TestRetirementHistoryAfterGroupDelivery(t *testing.T) {
	w := newCoordWorld(t, func(spec *worldSpec) { spec.working = [2]bool{true, true} })
	for i, id := range w.tasks {
		recordNoResiduals(t, w.hosts[i], id, w.holder(i))
		w.toReview(i)
	}
	plan := w.plan("retirement", required(), coordBase, coordTarget)
	testassert.NoErr(t, w.writePlan(plan, "", w.proof()))
	pass := w.finalize(w.prepareRun("retirement-run", plan.Batches[0].BatchID, 0, required()), cleanReviewReport)
	publishAssigned(t, w, pass, map[string][]string{})
	w.closeBatch(pass.BatchID, map[string]board.ReviewRoleConclusion{"PMQA": {RunID: pass.RunID, PassedAt: pass.Commit, Basis: "reviewed"}})
	final := integrate(t, w.coordinator, reviewDelivery(t, w, pass.Commit), "retirement", *w.proof())
	finishGroupMembers(t, w, final)
	_, err := w.coordinator.ReleaseGroup(t.Context(), "", coordGroup, api.GroupRelease{GroupID: coordGroup, Reason: "finished", Decision: "test"}, client.Claim{Token: w.lease.Token, Generation: w.lease.Claim.Generation})
	testassert.NoErr(t, err)
	before := w.show(w.tasks[0])
	w.f.stop()
	raw := retirementCLI(t, w.f.dir, true, true)
	for _, part := range []string{pass.RunID, coordGroup, final.ObservedTarget, final.Request.ExecutionID, w.tasks[0], w.tasks[1]} {
		testassert.Contains(t, raw, part)
	}
	testassert.NotContains(t, raw, w.lease.Token)
	f := start(t, w.f.dir, w.f.clock)
	p := f.project("reader")
	after, err := p.Show(t.Context(), w.tasks[0])
	testassert.NoErr(t, err)
	testassert.Eq(t, after.Text, before.Text)
	receipt, err := p.TaskIntegration(t.Context(), w.tasks[0])
	testassert.NoErr(t, err)
	testassert.Eq(t, receipt.Request.ExecutionID, final.Request.ExecutionID)
	_, err = p.ClaimGroup(t.Context(), "", coordGroup, w.request, nil)
	expectCode(t, err, api.CodeProtocolIncompatible)
}

func TestRetirementBlocksThenSealsAndFencesReconnections(t *testing.T) {
	f := newFixture(t)
	p := f.project("old")
	a := backlogTask(t, p, "draft", coordGroup)
	b := todoTask(t, p, "waiting", coordGroup)
	c := backlogTask(t, p, "dependency")
	_, err := p.PutDocument(t.Context(), "", c.TaskID, api.Document{Path: "spec.md", Text: setSpecPrereqs(c.Text, coordGroup), ExpectedRevision: c.Revision}, nil)
	testassert.NoErr(t, err)
	f.stop()
	raw := retirementCLI(t, f.dir, true, false)
	for _, part := range []string{a.TaskID, b.TaskID, c.TaskID, coordGroup, "group_member", "group_dependency"} {
		testassert.Contains(t, raw, part)
	}
	f = start(t, f.dir, f.clock)
	p = f.project("old")
	for _, id := range []string{a.TaskID, b.TaskID, c.TaskID} {
		_, err := p.Move(t.Context(), "", id, api.Move{State: "archived", Result: "cancelled", Reason: "approved retirement", Decision: "test decision"}, nil)
		testassert.NoErr(t, err)
	}
	f.stop()
	retirementCLI(t, f.dir, true, true)
	f = start(t, f.dir, f.clock)
	p = f.project("current")
	base := f.http.URL + "/api/v1/projects/" + p.ID()
	for _, url := range []string{base + "/tasks/" + a.TaskID, base + "/tasks/" + b.TaskID + "/evidence-cleanup"} {
		resp, _ := sendRawProtocolRequest(t, http.MethodGet, url, "legacy", "15", nil)
		testassert.Eq(t, resp.StatusCode, http.StatusPreconditionFailed)
	}
	resp, _ := sendRawProtocolRequest(t, http.MethodPost, f.http.URL+api.HostHeartbeatRoute, "legacy", "15", api.HostHeartbeat{})
	testassert.Eq(t, resp.StatusCode, http.StatusPreconditionFailed)
	c16, err := client.New(f.http.URL, "new")
	testassert.NoErr(t, err)
	version, err := c16.CheckCompatible(t.Context())
	testassert.NoErr(t, err)
	testassert.Eq(t, version.MinProtocol, api.RetirementProtocolVersion)
	testassert.True(t, c16.GroupsRetired())
	t.Setenv("KANDER_COORDINATOR_EXECUTION_ID", "retained-session")
	_, err = c16.Register(t.Context(), "accidental", "")
	expectCode(t, err, api.CodeProtocolIncompatible)
	t.Setenv("KANDER_COORDINATOR_EXECUTION_ID", "")
	card := backlogTask(t, p, "new")
	for _, spec := range []string{setSpecField(card.Text, board.FieldTaskGroup, coordGroup), setSpecPrereqs(card.Text, "20261101-absent-group")} {
		for range 2 {
			_, err := p.PutDocument(t.Context(), "refused-"+board.ReviewDigest([]byte(spec)), card.TaskID, api.Document{Path: "spec.md", Text: spec, ExpectedRevision: card.Revision}, nil)
			expectCode(t, err, api.CodeBoardRejected)
		}
	}
	after, err := p.Show(t.Context(), card.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, after.Text, card.Text)
	old, err := p.Show(t.Context(), c.TaskID)
	testassert.NoErr(t, err)
	testassert.Contains(t, old.Text, "PREREQUISITES: "+coordGroup)
	_, err = c16.Register(t.Context(), "fresh", "")
	testassert.NoErr(t, err)
	f.stop()
	raw = retirementCLI(t, f.dir, true, true)
	testassert.Contains(t, raw, "fresh")
	testassert.NotContains(t, raw, "accidental")
}

func TestRetirementPreservesStandaloneAndHandoff(t *testing.T) {
	f := newFixture(t)
	f.project("client")
	f.stop()
	retirementCLI(t, f.dir, true, true)
	f = start(t, f.dir, f.clock)
	p := f.project("client")
	card := readyStandaloneWithPrereq(t, p, "ordinary", "")
	grant, err := claim(t, p, card.TaskID, "client")
	testassert.NoErr(t, err)
	proof := claimOfGrant(grant)
	completeNoDeliveryTask(t, p, grant.Task, &proof)
	tail := makeHandoffTodo(t, p, "tail", nil)
	head := makeHandoffTodo(t, p, "head", func(text string) string { return setSpecField(text, board.FieldHandoffTo, tail.TaskID) })
	grant, err = claim(t, p, head.TaskID, "client")
	testassert.NoErr(t, err)
	proof = claimOfGrant(grant)
	_, err = p.CommitHandoff(t.Context(), "", head.TaskID, api.HandoffCommitRequest{ToTaskID: tail.TaskID, HeadBaseCommit: handoffBaseSHA1, HandoffCommit: handoffHeadSHA1, WorktreeID: "shared", HostClientID: "client"}, proof)
	testassert.NoErr(t, err)
	f.stop()
	f = start(t, f.dir, f.clock)
	p = f.project("client")
	_, err = p.ConfirmHandoffStopWrite(t.Context(), "", head.TaskID, api.HandoffStopWriteRequest{ToTaskID: tail.TaskID, FromGeneration: grant.Claim.Generation, HandoffCommit: handoffHeadSHA1, WorktreeID: "shared"}, proof)
	testassert.NoErr(t, err)
	grant, err = claim(t, p, tail.TaskID, "client")
	testassert.NoErr(t, err)
	testassert.Eq(t, grant.Task.State, "working")
}

func TestRetirementCompatibleServerProtectsHandoffReads(t *testing.T) {
	f := newFixture(t)
	p := f.project("client")
	solo := makeHandoffTodo(t, p, "ordinary", nil)
	tail := makeHandoffTodo(t, p, "tail", nil)
	head := makeHandoffTodo(t, p, "head", func(text string) string { return setSpecField(text, board.FieldHandoffTo, tail.TaskID) })
	base := f.http.URL + "/api/v1/projects/" + p.ID()
	for _, protocol := range []string{"12", "14"} {
		for _, path := range []string{"/tasks", "/tasks/" + head.TaskID, "/tasks/" + tail.TaskID + "/documents/spec.md", "/tasks/" + tail.TaskID + "/evidence-cleanup"} {
			resp, raw := sendRawProtocolRequest(t, http.MethodGet, base+path, "legacy", protocol, nil)
			testassert.Eq(t, resp.StatusCode, http.StatusPreconditionFailed, "path=%s body=%s", path, raw)
		}
		resp, raw := sendRawProtocolRequest(t, http.MethodPost, base+"/snapshot", "legacy", protocol, api.SnapshotQuery{})
		testassert.Eq(t, resp.StatusCode, http.StatusPreconditionFailed, "body=%s", raw)
		resp, raw = sendRawProtocolRequest(t, http.MethodGet, base+"/tasks/"+solo.TaskID, "legacy", protocol, nil)
		testassert.Eq(t, resp.StatusCode, http.StatusOK, "body=%s", raw)
	}
}

func TestRetirementActiveGroupAndDispatch(t *testing.T) {
	w := newCoordWorld(t, func(spec *worldSpec) { spec.working[0] = true })
	w.dispatchTo(1, board.DispatchUnknown)
	w.f.stop()
	raw := retirementCLI(t, w.f.dir, false, false)
	for _, part := range []string{w.tasks[0], w.tasks[1], "working", "review", "dispatch", "coord-round", "delivery-unknown", "group_lease", "task_lease"} {
		testassert.Contains(t, raw, part)
	}
}

func TestRetirementUnpublishedReview(t *testing.T) {
	w := newCoordWorld(t)
	plan := w.plan("retiring", required(), coordBase, coordTarget)
	testassert.NoErr(t, w.writePlan(plan, "", w.proof()))
	run := w.prepareRun("unfinished-retirement-run", plan.Batches[0].BatchID, 0, required())
	w.f.stop()
	raw := retirementCLI(t, w.f.dir, true, false)
	for _, part := range []string{run.RunID, plan.PlanID, "review_run", coordGroup} {
		testassert.Contains(t, raw, part)
	}
}

func TestRetirementSharedWorker(t *testing.T) {
	f := newFixture(t)
	p := f.project("requester")
	h := f.host("worker", "node")
	h.beat()
	solo := makeHandoffTodo(t, p, "ordinary", nil)
	tail := makeHandoffTodo(t, p, "tail", nil)
	head := makeHandoffTodo(t, p, "head", func(text string) string { return setSpecField(text, board.FieldHandoffTo, tail.TaskID) })
	base := f.http.URL + "/api/v1/projects/" + p.ID() + "/start-orders"
	request := api.NewStartOrder{TaskID: head.TaskID, Host: "node"}
	resp, raw := sendRawProtocolRequest(t, http.MethodPost, base, "legacy", "14", request)
	testassert.Eq(t, resp.StatusCode, http.StatusPreconditionFailed, "body=%s", raw)
	o := newOrder(t, p, head.TaskID, "node")
	ordinary := newOrder(t, p, solo.TaskID, "node")
	for _, proto := range []string{"13", "14"} {
		resp, raw = sendRawProtocolRequest(t, http.MethodPost, f.http.URL+api.HostHeartbeatRoute, h.hb.ClientID, proto, h.hb)
		testassert.Eq(t, resp.StatusCode, http.StatusOK, "body=%s", raw)
		var result api.HostHeartbeatResult
		testassert.NoErr(t, json.Unmarshal(raw, &result))
		testassert.Eq(t, len(result.Orders), 1)
		testassert.Eq(t, result.Orders[0].ID, ordinary.ID)
		resp, raw = sendRawProtocolRequest(t, http.MethodPost, base+"/"+o.ID+"/accept", h.hb.ClientID, proto, nil)
		testassert.Eq(t, resp.StatusCode, http.StatusPreconditionFailed, "body=%s", raw)
	}
	h.hb.OrderProtocol = api.ScheduleOrderProtocol
	testassert.Eq(t, len(h.beat().Orders), 1)
	_, err := h.project(p.ID()).AcceptStartOrder(t.Context(), "", o.ID)
	expectCode(t, err, api.CodeHostUnsupported)
	h.hb.OrderProtocol = api.FinishOrderProtocol
	testassert.Eq(t, len(h.beat().Orders), 2)
	_, err = h.project(p.ID()).AcceptStartOrder(t.Context(), "", o.ID)
	testassert.NoErr(t, err)
}

func TestRetirementSharedOrderReplay(t *testing.T) {
	f := newFixture(t)
	p := f.project("requester")
	h := f.host("worker", "node")
	h.beat()
	tail := makeHandoffTodo(t, p, "tail", nil)
	head := makeHandoffTodo(t, p, "head", func(text string) string { return setSpecField(text, board.FieldHandoffTo, tail.TaskID) })
	base := f.http.URL + "/api/v1/projects/" + p.ID() + "/start-orders"
	request := api.NewStartOrder{TaskID: head.TaskID, Host: "node"}
	resp, raw := sendRawProtocolRequest(t, http.MethodPost, base, "requester", "15", request)
	testassert.Eq(t, resp.StatusCode, http.StatusCreated, "body=%s", raw)
	var o api.StartOrder
	testassert.NoErr(t, json.Unmarshal(raw, &o))
	accept := base + "/" + o.ID + "/accept"
	resp, raw = sendRawProtocolRequest(t, http.MethodPost, accept, h.hb.ClientID, "15", nil)
	testassert.Eq(t, resp.StatusCode, http.StatusOK, "body=%s", raw)
	for _, tc := range []struct {
		method, url, client string
		body                any
	}{
		{http.MethodPost, base, "requester", request},
		{http.MethodGet, base + "/" + o.ID, "requester", nil},
		{http.MethodPost, accept, h.hb.ClientID, nil},
	} {
		t.Run(tc.method+tc.url, func(t *testing.T) {
			resp, raw := sendRawProtocolRequest(t, tc.method, tc.url, tc.client, "14", tc.body)
			testassert.Eq(t, resp.StatusCode, http.StatusPreconditionFailed, "body=%s", raw)
		})
	}
	h.hb.OrderProtocol = api.ScheduleOrderProtocol
	h.beat()
	resp, raw = sendRawProtocolRequest(t, http.MethodPost, accept, h.hb.ClientID, "15", nil)
	testassert.True(t, resp.StatusCode != http.StatusOK, "body=%s", raw)
	h.hb.OrderProtocol = api.FinishOrderProtocol
	h.beat()
	resp, raw = sendRawProtocolRequest(t, http.MethodPost, accept, h.hb.ClientID, "15", nil)
	testassert.Eq(t, resp.StatusCode, http.StatusOK, "body=%s", raw)
	var accepted api.StartOrder
	testassert.NoErr(t, json.Unmarshal(raw, &accepted))
	next := makeHandoffTodo(t, p, "next", nil)
	other := makeHandoffTodo(t, p, "other", func(text string) string { return setSpecField(text, board.FieldHandoffTo, next.TaskID) })
	pending := newOrder(t, p, other.TaskID, "node")
	paused := base + "/" + pending.ID + "/accept"
	h.hb.Accepting = false
	h.beat()
	t.Run("accepted before pause", func(t *testing.T) {
		resp, raw := sendRawProtocolRequest(t, http.MethodPost, accept, h.hb.ClientID, "15", nil)
		testassert.Eq(t, resp.StatusCode, http.StatusOK, "body=%s", raw)
		var replay api.StartOrder
		testassert.NoErr(t, json.Unmarshal(raw, &replay))
		testassert.DeepEq(t, replay, accepted)
	})
	resp, raw = sendRawProtocolRequest(t, http.MethodPost, paused, h.hb.ClientID, "15", nil)
	testassert.Eq(t, resp.StatusCode, http.StatusUnprocessableEntity, "body=%s", raw)
	testassert.Contains(t, string(raw), api.CodeHostUnsupported)
	h.hb.Accepting = true
	h.beat()
	t.Run("refused during pause", func(t *testing.T) {
		resp, raw := sendRawProtocolRequest(t, http.MethodPost, paused, h.hb.ClientID, "15", nil)
		testassert.Eq(t, resp.StatusCode, http.StatusUnprocessableEntity, "body=%s", raw)
		testassert.Contains(t, string(raw), api.CodeHostUnsupported)
		got, err := p.StartOrder(t.Context(), pending.ID)
		testassert.NoErr(t, err)
		testassert.Eq(t, got.State, api.StartOrderPending)
	})
}
