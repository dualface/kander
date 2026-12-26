package server_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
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
	for _, protocol := range []string{"12", "14", "16"} {
		for _, path := range []string{"/tasks", "/tasks/" + head.TaskID, "/tasks/" + tail.TaskID + "/documents/spec.md", "/tasks/" + tail.TaskID + "/evidence-cleanup"} {
			resp, raw := sendRawProtocolRequest(t, http.MethodGet, base+path, "legacy", protocol, nil)
			testassert.Eq(t, resp.StatusCode, http.StatusPreconditionFailed, "path=%s body=%s", path, raw)
		}
		resp, raw := sendRawProtocolRequest(t, http.MethodPost, base+"/snapshot", "legacy", protocol, api.SnapshotQuery{})
		testassert.Eq(t, resp.StatusCode, http.StatusPreconditionFailed, "body=%s", raw)
		resp, raw = sendRawProtocolRequest(t, http.MethodGet, base+"/tasks/"+solo.TaskID, "legacy", protocol, nil)
		testassert.Eq(t, resp.StatusCode, http.StatusPreconditionFailed, "body=%s", raw)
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
	newOrder(t, p, solo.TaskID, "node")
	for _, proto := range []string{"13", "14"} {
		resp, raw = sendRawProtocolRequest(t, http.MethodPost, f.http.URL+api.HostHeartbeatRoute, h.hb.ClientID, proto, h.hb)
		testassert.Eq(t, resp.StatusCode, http.StatusPreconditionFailed, "body=%s", raw)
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
	proto := strconv.Itoa(api.ProtocolVersion)
	base := f.http.URL + "/api/v1/projects/" + p.ID() + "/start-orders"
	request := api.NewStartOrder{TaskID: head.TaskID, Host: "node"}
	resp, raw := sendRawProtocolRequest(t, http.MethodPost, base, "requester", proto, request)
	testassert.Eq(t, resp.StatusCode, http.StatusCreated, "body=%s", raw)
	var o api.StartOrder
	testassert.NoErr(t, json.Unmarshal(raw, &o))
	accept := base + "/" + o.ID + "/accept"
	resp, raw = sendRawProtocolRequest(t, http.MethodPost, accept, h.hb.ClientID, proto, nil)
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
	resp, raw = sendRawProtocolRequest(t, http.MethodPost, accept, h.hb.ClientID, proto, nil)
	testassert.True(t, resp.StatusCode != http.StatusPreconditionFailed, "body=%s", raw)
	h.hb.OrderProtocol = api.FinishOrderProtocol
	h.beat()
	resp, raw = sendRawProtocolRequest(t, http.MethodPost, accept, h.hb.ClientID, proto, nil)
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
		resp, raw := sendRawProtocolRequest(t, http.MethodPost, accept, h.hb.ClientID, proto, nil)
		testassert.Eq(t, resp.StatusCode, http.StatusOK, "body=%s", raw)
		var replay api.StartOrder
		testassert.NoErr(t, json.Unmarshal(raw, &replay))
		testassert.DeepEq(t, replay, accepted)
	})
	resp, raw = sendRawProtocolRequest(t, http.MethodPost, paused, h.hb.ClientID, proto, nil)
	testassert.Eq(t, resp.StatusCode, http.StatusUnprocessableEntity, "body=%s", raw)
	testassert.Contains(t, string(raw), api.CodeHostUnsupported)
	h.hb.Accepting = true
	h.beat()
	t.Run("refused during pause", func(t *testing.T) {
		resp, raw := sendRawProtocolRequest(t, http.MethodPost, paused, h.hb.ClientID, proto, nil)
		testassert.Eq(t, resp.StatusCode, http.StatusUnprocessableEntity, "body=%s", raw)
		testassert.Contains(t, string(raw), api.CodeHostUnsupported)
		got, err := p.StartOrder(t.Context(), pending.ID)
		testassert.NoErr(t, err)
		testassert.Eq(t, got.State, api.StartOrderPending)
	})
}

func TestRetirementRejectsLegacyRequestsWithoutChangingTheCard(t *testing.T) {
	f := newFixture(t)
	p := f.project("current")
	task := backlogTask(t, p, "standalone")
	testassert.NotContains(t, task.Text, "TASK_GROUP")
	base := f.http.URL + "/api/v1/projects/" + p.ID()
	path := "/tasks/" + task.TaskID
	group := "20261219-obsolete-group"
	for i, tc := range []struct {
		method, route string
		body          any
		code          int
	}{
		{"POST", "/groups/" + group + "/claim", map[string]any{}, 404},
		{"GET", "/tasks?group=" + group, nil, 412},
		{"GET", "/events?group_id=" + group, nil, 400},
		{"GET", "/residuals?group=" + group, nil, 400},
		{"POST", "/tasks", map[string]string{"type": "feature", "slug": "retired", "title": "test", "task_group": group}, 400},
		{"POST", path + "/move", map[string]any{"state": "todo", "authorization": map[string]string{"dispatch_id": "old"}}, 400},
		{"POST", "/reviews/runtime/prepare", api.ReviewPrepare{Input: board.ReviewInput{TaskIDs: []string{task.TaskID}, TaskGroup: group}}, 412},
	} {
		resp, raw := sendRawProtocolRequest(t, tc.method, base+tc.route, "obsolete-"+strconv.Itoa(i), strconv.Itoa(api.ProtocolVersion), tc.body)
		testassert.Eq(t, resp.StatusCode, tc.code, "%s: %s", tc.route, raw)
	}
	for _, field := range []string{"TASK_GROUP: " + group, "TASK_GROUP:", "DISPATCH_ID: stale", "EXECUTION_EPOCH: 1"} {
		text := strings.Replace(task.Text, "- LANGUAGE:", "- "+field+"\n- LANGUAGE:", 1)
		_, err := p.PutDocument(t.Context(), "", task.TaskID, api.Document{Text: text, Path: "spec.md", ExpectedRevision: task.Revision}, nil)
		testassert.Err(t, err, "accepted %s", field)
	}
	text := strings.Replace(task.Text, "## DISCUSSION\n", "## DISCUSSION\n\n"+strings.Repeat("`", 3)+"text\nPREREQUISITES: "+group+"\n"+strings.Repeat("`", 3)+"\n", 1)
	_, err := p.PutDocument(t.Context(), "", task.TaskID, api.Document{Text: text, Path: "spec.md", ExpectedRevision: task.Revision}, nil)
	testassert.Err(t, err, "group reference accepted")
	got, err := p.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, got.Revision, task.Revision)
	testassert.Eq(t, got.Text, task.Text)
	t.Setenv("KANDER_COORDINATOR_EXECUTION_ID", "old")
	_, err = p.Show(t.Context(), task.TaskID)
	testassert.True(t, api.IsCode(err, api.CodeProtocolIncompatible), "unexpected coordinator error %v", err)
}
