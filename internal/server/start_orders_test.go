package server_test

import (
	"slices"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

type orderHost struct {
	t  *testing.T
	c  *client.Client
	hb api.HostHeartbeat
}

func (f *fixture) host(clientID, name string, projects ...api.HostProject) *orderHost {
	f.t.Helper()
	c, err := client.New(f.http.URL, clientID)
	if err != nil {
		f.t.Fatal(err)
	}
	c.Backoff = time.Millisecond
	if projects == nil {
		projects = []api.HostProject{{Project: "demo", ProjectID: api.ProjectID("demo"), Agents: []string{"claude", "codex"}, Launchers: []string{"tmux-session"}}}
	}
	return &orderHost{t: f.t, c: c, hb: api.HostHeartbeat{ClientID: clientID, Name: name, WorkerID: "w-" + clientID, Version: "test", Accepting: true, OrderProtocol: api.StartOrderProtocol, Projects: projects}}
}

func (h *orderHost) beat() api.HostHeartbeatResult {
	h.t.Helper()
	result, err := h.c.Heartbeat(h.t.Context(), h.hb, 0)
	if err != nil {
		h.t.Fatal(err)
	}
	return result
}

func (h *orderHost) project(id string) *client.Project { return h.c.Project(id) }

func newOrder(t *testing.T, p *client.Project, task, host string) api.StartOrder {
	t.Helper()
	o, err := p.CreateStartOrder(t.Context(), "", api.NewStartOrder{TaskID: task, Host: host})
	testassert.NoErr(t, err)
	testassert.False(t, o.State != api.StartOrderPending || o.TargetHost != host || o.TaskID != task, "new order = %+v", o)

	return o
}

func orderClaim(t *testing.T, p *client.Project, task, clientID, order string) (api.ClaimGrant, error) {
	t.Helper()
	return p.Claim(t.Context(), "", task, api.ClaimRequest{BranchMode: "main-develop", ClientID: clientID, ExecutionID: "exec-" + clientID + "-" + task, Owner: "claude", StartOrderID: order, Start: &api.StartInput{Session: "claude pending"}})
}

func orderState(t *testing.T, p *client.Project, id string) api.StartOrder {
	t.Helper()
	o, err := p.StartOrder(t.Context(), id)
	testassert.NoErr(t, err)

	return o
}

func TestHostHeartbeatListsOnlineHostsAndConflicts(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	b := f.host("c-000000000001-hostb", "hostb")
	result := b.beat()
	testassert.False(t, !result.Host.Online || result.Host.Name != "hostb" || len(result.Orders) != 0, "heartbeat = %+v", result)

	list, err := b.c.Hosts(t.Context())
	testassert.False(t, err != nil || len(list.Hosts) != 1 || !list.Hosts[0].Online || list.Hosts[0].Projects[0].Project != "demo", "hosts = %+v %v", list, err)

	other := f.host("c-000000000002-hostb", "hostb")
	_, err = other.c.Heartbeat(t.Context(), other.hb, 0)
	expectCode(t, err, api.CodeHostNameConflict)

	second := *b
	second.hb.WorkerID = "w-second"
	second.beat()
	list, _ = b.c.Hosts(t.Context())
	testassert.Eq(t, list.Hosts[0].Conflict, "", "a replacing worker reported as a conflict: %+v", list.Hosts[0])

	b.beat()
	list, _ = b.c.Hosts(t.Context())
	testassert.Eq(t, list.Hosts[0].Conflict, api.ConflictClientID, "conflict not reported: %+v", list.Hosts[0])

	f.clock.advance(api.HostOnlineWindow + time.Second)
	list, _ = b.c.Hosts(t.Context())
	testassert.False(t, list.Hosts[0].Online || list.Hosts[0].Conflict != "", "host after the window = %+v", list.Hosts[0])

	dir, clock := f.dir, f.clock
	f.stop()
	f = start(t, dir, clock)
	again := f.host("c-000000000001-hostb", "hostb")
	list, err = again.c.Hosts(t.Context())
	testassert.False(t, err != nil || len(list.Hosts) != 1 || list.Hosts[0].Name != "hostb", "hosts after restart = %+v %v", list, err)
}

func TestStartOrderCreationRefusals(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a := f.project("c-00000000000a-hosta")
	task := todoTask(t, a, "refusals")
	b := f.host("c-00000000000b-hostb", "hostb")
	b.beat()
	refuse := func(req api.NewStartOrder, code string) {
		t.Helper()
		_, err := a.CreateStartOrder(t.Context(), "", req)
		expectCode(t, err, code)
	}
	refuse(api.NewStartOrder{TaskID: task.TaskID, Host: "nohost"}, api.CodeHostUnknown)
	refuse(api.NewStartOrder{TaskID: task.TaskID, Host: "hostb", Agent: "grok"}, api.CodeHostAgentUnavailable)
	refuse(api.NewStartOrder{TaskID: task.TaskID, Host: "hostb", Launcher: "herdr"}, api.CodeHostLauncherUnavailable)

	emptyLaunchers := f.host("c-00000000000f-hostf", "hostf", api.HostProject{Project: "demo", ProjectID: api.ProjectID("demo"), Agents: []string{"codex"}, Launchers: []string{}})
	emptyLaunchers.beat()
	refuse(api.NewStartOrder{TaskID: task.TaskID, Host: "hostf", Launcher: "auto"}, api.CodeHostLauncherUnavailable)

	hcHost := f.host("c-000000000010-hostg", "hostg", api.HostProject{Project: "demo", ProjectID: api.ProjectID("demo"), Agents: []string{"codex"}, Launchers: []string{"herdr-core"}})
	hcHost.beat()
	autoTask := todoTask(t, a, "auto-hc")
	autoOrder, err := a.CreateStartOrder(t.Context(), "", api.NewStartOrder{TaskID: autoTask.TaskID, Host: "hostg", Launcher: "auto"})
	testassert.NoErr(t, err)
	testassert.Eq(t, autoOrder.Launcher, "auto")
	testassert.Eq(t, autoOrder.TargetHost, "hostg")
	testassert.Eq(t, autoOrder.State, api.StartOrderPending)

	schedAuto := todoTask(t, a, "sched-auto")
	reqReady := scheduleRequest(t, a, schedAuto)
	reqReady.TargetHost = "hostg"
	reqReady.TargetClientID = "c-000000000010-hostg"
	reqReady.Launcher = "auto"
	authReady, err := a.CreateStartAuthorization(t.Context(), "", reqReady)
	testassert.NoErr(t, err)
	testassert.Eq(t, authReady.Schedule[schedAuto.TaskID].State, "ready")

	schedWait := todoTask(t, a, "sched-wait")
	reqWait := scheduleRequest(t, a, schedWait)
	reqWait.TargetHost = "hostf"
	reqWait.TargetClientID = "c-00000000000f-hostf"
	reqWait.Launcher = "auto"
	authWait, err := a.CreateStartAuthorization(t.Context(), "", reqWait)
	testassert.NoErr(t, err)
	testassert.Eq(t, authWait.Schedule[schedWait.TaskID].State, "waiting")
	testassert.Eq(t, authWait.Schedule[schedWait.TaskID].Reason, api.CodeHostLauncherUnavailable)

	missing := f.host("c-00000000000c-hostc", "hostc", api.HostProject{Project: "other", ProjectID: api.ProjectID("other"), Agents: []string{}, Launchers: []string{}})
	missing.beat()
	refuse(api.NewStartOrder{TaskID: task.TaskID, Host: "hostc"}, api.CodeHostProjectMissing)

	closed := f.host("c-00000000000d-hostd", "hostd")
	closed.hb.Accepting = false
	closed.beat()
	refuse(api.NewStartOrder{TaskID: task.TaskID, Host: "hostd"}, api.CodeHostUnsupported)
	old := f.host("c-00000000000e-hoste", "hoste")
	old.hb.OrderProtocol = 0
	old.beat()
	refuse(api.NewStartOrder{TaskID: task.TaskID, Host: "hoste"}, api.CodeHostUnsupported)

	const key = "order-key-1"
	first, err := a.CreateStartOrder(t.Context(), key, api.NewStartOrder{TaskID: task.TaskID, Host: "hostb", Agent: "codex"})
	testassert.NoErr(t, err)

	again, err := a.CreateStartOrder(t.Context(), key, api.NewStartOrder{TaskID: task.TaskID, Host: "hostb", Agent: "codex"})
	testassert.False(t, err != nil || again.ID != first.ID, "retry = %+v %v, want %s", again, err, first.ID)

	refuse(api.NewStartOrder{TaskID: task.TaskID, Host: "hostb"}, api.CodeStartOrderOpen)

	backlog, err := a.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "backlog", Title: "Backlog", Language: "en"})
	testassert.NoErr(t, err)

	refuse(api.NewStartOrder{TaskID: backlog.TaskID, Host: "hostb"}, api.CodeTaskNotTodo)

	f.clock.advance(api.HostOnlineWindow)
	refuse(api.NewStartOrder{TaskID: todoTask(t, a, "offline").TaskID, Host: "hostb"}, api.CodeHostOffline)

	c, _ := client.New(f.http.URL, "c-00000000000a-hosta")
	info, err := c.Register(t.Context(), "noremote", "")
	testassert.NoErr(t, err)

	b.hb.Projects = append(b.hb.Projects, api.HostProject{Project: "noremote", ProjectID: api.ProjectID("noremote"), Agents: []string{"claude"}, Launchers: []string{}})
	b.beat()
	noRemote := c.Project(info.ID)
	local := todoTask(t, noRemote, "local")
	_, err = noRemote.CreateStartOrder(t.Context(), "", api.NewStartOrder{TaskID: local.TaskID, Host: "hostb"})
	expectCode(t, err, api.CodeRemoteRequired)
}

func TestStartOrderStartsThroughItsClaimAndConfirmation(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a := f.project("c-00000000000a-hosta")
	task := todoTask(t, a, "lifecycle")
	b := f.host("c-00000000000b-hostb", "hostb")
	b.beat()
	cursor := ""
	if page, err := a.Events(t.Context(), "", 0); err == nil {
		cursor = page.Cursor
	}
	o := newOrder(t, a, task.TaskID, "hostb")
	orders := b.beat().Orders
	testassert.False(t, len(orders) != 1 || orders[0].ID != o.ID || orders[0].State != api.StartOrderPending, "heartbeat orders = %+v", orders)

	_, err := a.AcceptStartOrder(t.Context(), "", o.ID)
	expectCode(t, err, api.CodeStartOrderRefused)
	bp := b.project(a.ID())
	_, err = orderClaim(t, bp, task.TaskID, "c-00000000000b-hostb", o.ID)
	expectCode(t, err, api.CodeStartOrderRefused)
	if o, err = bp.AcceptStartOrder(t.Context(), "", o.ID); err != nil || o.State != api.StartOrderAccepted {
		t.Fatalf("accept = %+v %v", o, err)
	}
	if again, err := bp.AcceptStartOrder(t.Context(), "", o.ID); err != nil || again.State != api.StartOrderAccepted {
		t.Fatalf("repeated accept = %+v %v", again, err)
	}

	_, err = orderClaim(t, a, task.TaskID, "c-00000000000a-hosta", o.ID)
	expectCode(t, err, api.CodeStartOrderRefused)

	grant, err := orderClaim(t, bp, task.TaskID, "c-00000000000b-hostb", o.ID)
	testassert.NoErr(t, err)

	if o = orderState(t, a, o.ID); o.State != api.StartOrderAccepted || o.Generation != grant.Claim.Generation {
		t.Fatalf("bound order = %+v", o)
	}

	_, err = bp.AcceptStartOrder(t.Context(), "accept-after-claim", o.ID)
	expectCode(t, err, api.CodeStartOrderRefused)
	if after := orderState(t, a, o.ID); after.Generation != grant.Claim.Generation || !after.UpdatedAt.Equal(o.UpdatedAt) {
		t.Fatalf("bound order changed: %+v", after)
	}

	_, err = a.CancelStartOrder(t.Context(), "", o.ID)
	expectCode(t, err, api.CodeStartOrderRefused)

	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	testassert.NoErr(t, testassert.ErrOf(bp.Execution(t.Context(), "", task.TaskID, api.ExecutionUpdate{Action: api.ExecutionWindow, Window: "tmux-session:$1:@1:%1"}, proof)))
	testassert.NoErr(t, testassert.ErrOf(bp.Execution(t.Context(), "", task.TaskID, api.ExecutionUpdate{Action: api.ExecutionConfirm}, proof)))

	o = orderState(t, a, o.ID)
	testassert.False(t, o.State != api.StartOrderStarted || o.Window != "tmux-session:$1:@1:%1" || o.Generation != grant.Claim.Generation, "started order = %+v", o)
	testassert.Eq(t, len(b.beat().Orders), 0, "a started order is still listed for its host")

	_, err = a.CancelStartOrder(t.Context(), "", o.ID)
	expectCode(t, err, api.CodeStartOrderRefused)

	page, err := a.Events(t.Context(), cursor, 0)
	testassert.NoErr(t, err)

	var states []string
	for _, e := range page.Events {
		if e.Kind == api.EventStartOrderChanged && e.OrderID == o.ID {
			states = append(states, e.State)
		}
	}
	testassert.True(t, slices.Equal(states, []string{api.StartOrderPending, api.StartOrderAccepted, api.StartOrderAccepted, api.StartOrderStarted}), "order events = %v", states)
}

func TestStartOrderEndsWithItsGeneration(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a := f.project("c-00000000000a-hosta")
	b := f.host("c-00000000000b-hostb", "hostb")
	b.beat()
	bp := b.project(a.ID())
	bound := func(slug string) (api.Task, api.StartOrder, api.ClaimGrant) {
		task := todoTask(t, a, slug)
		o := newOrder(t, a, task.TaskID, "hostb")
		testassert.NoErr(t, testassert.ErrOf(bp.AcceptStartOrder(t.Context(), "", o.ID)))

		grant, err := orderClaim(t, bp, task.TaskID, "c-00000000000b-hostb", o.ID)
		testassert.NoErr(t, err)

		return task, o, grant
	}

	task, o, grant := bound("rollback")
	testassert.NoErr(t, testassert.ErrOf(bp.Execution(t.Context(), "", task.TaskID, api.ExecutionUpdate{Action: api.ExecutionRollback}, client.Claim{Token: grant.Token, Generation: grant.Claim.Generation})))

	if o = orderState(t, a, o.ID); o.State != api.StartOrderFailed || o.Reason == nil || o.Reason.Code != api.OrderReasonRolledBack {
		t.Fatalf("rolled back order = %+v", o)
	}

	newOrder(t, a, task.TaskID, "hostb")

	task, o, grant = bound("takeover")
	f.clock.advance(91 * time.Second)
	b.beat()
	shown, err := a.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(a.Takeover(t.Context(), "", task.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "c-00000000000a-hosta", ExecutionID: "exec-takeover", Owner: "claude", Decision: "user:takeover", ExpectedGeneration: grant.Claim.Generation, ExpectedRevision: shown.Revision})))

	if o = orderState(t, a, o.ID); o.State != api.StartOrderFailed || o.Reason == nil || o.Reason.Code != api.OrderReasonSuperseded {
		t.Fatalf("superseded order = %+v", o)
	}

	_, err = orderClaim(t, bp, todoTask(t, a, "late").TaskID, "c-00000000000b-hostb", o.ID)
	expectCode(t, err, api.CodeStartOrderRefused)
}

func TestStartOrderPreemptExpireHostLostAndCancel(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a := f.project("c-00000000000a-hosta")
	b := f.host("c-00000000000b-hostb", "hostb")
	b.beat()
	bp := b.project(a.ID())

	task := todoTask(t, a, "preempt")
	o := newOrder(t, a, task.TaskID, "hostb")
	testassert.NoErr(t, testassert.ErrOf(bp.AcceptStartOrder(t.Context(), "", o.ID)))
	testassert.NoErr(t, testassert.ErrOf(claim(t, a, task.TaskID, "c-00000000000a-hosta")))

	if o = orderState(t, a, o.ID); o.State != api.StartOrderFailed || o.Reason.Code != api.OrderReasonAlreadyClaimed {
		t.Fatalf("preempted order = %+v", o)
	}
	_, err := orderClaim(t, bp, task.TaskID, "c-00000000000b-hostb", o.ID)
	expectCode(t, err, api.CodeHeldByOther)

	pending := newOrder(t, a, todoTask(t, a, "expire").TaskID, "hostb")
	f.srv.SweepStartOrders()
	testassert.Eq(t, orderState(t, a, pending.ID).State, api.StartOrderPending, "the sweep expired an order inside its window")

	f.clock.advance(api.StartOrderAcceptWindow)
	b.beat()
	f.srv.SweepStartOrders()
	if o = orderState(t, a, pending.ID); o.State != api.StartOrderExpired || o.Reason.Code != api.OrderReasonExpired {
		t.Fatalf("expired order = %+v", o)
	}
	_, err = bp.AcceptStartOrder(t.Context(), "", pending.ID)
	expectCode(t, err, api.CodeStartOrderRefused)

	accepted := newOrder(t, a, todoTask(t, a, "lost").TaskID, "hostb")
	testassert.NoErr(t, testassert.ErrOf(bp.AcceptStartOrder(t.Context(), "", accepted.ID)))

	f.clock.advance(api.HostOnlineWindow)
	f.srv.SweepStartOrders()
	if o = orderState(t, a, accepted.ID); o.State != api.StartOrderFailed || o.Reason.Code != api.OrderReasonHostLost {
		t.Fatalf("host lost order = %+v", o)
	}

	b.beat()
	cancelled := newOrder(t, a, todoTask(t, a, "cancel").TaskID, "hostb")
	if o, err = a.CancelStartOrder(t.Context(), "", cancelled.ID); err != nil || o.State != api.StartOrderCancelled {
		t.Fatalf("cancel = %+v %v", o, err)
	}
	f.clock.advance(time.Second)
	if retry, err := bp.CancelStartOrder(t.Context(), "retry-cancel", cancelled.ID); err != nil || retry.State != o.State || !retry.UpdatedAt.Equal(o.UpdatedAt) || retry.Reason == nil || *retry.Reason != *o.Reason {
		t.Fatalf("cancel replay must preserve its first reason and timestamp: %+v %v", retry, err)
	}

	failing := newOrder(t, a, todoTask(t, a, "fail").TaskID, "hostb")
	testassert.NoErr(t, testassert.ErrOf(bp.AcceptStartOrder(t.Context(), "", failing.ID)))

	_, err = a.FailStartOrder(t.Context(), "", failing.ID, api.StartOrderFailure{Code: "registration_invalid", Message: "x"})
	expectCode(t, err, api.CodeStartOrderRefused)
	if o, err = bp.FailStartOrder(t.Context(), "", failing.ID, api.StartOrderFailure{Code: "registration_invalid", Message: "no\ncheckout"}); err != nil || o.State != api.StartOrderFailed || o.Reason.Message != "no checkout" {
		t.Fatalf("fail = %+v %v", o, err)
	}
}

func TestHeartbeatWakesOnANewOrder(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a := f.project("c-00000000000a-hosta")
	task := todoTask(t, a, "wake")
	b := f.host("c-00000000000b-hostb", "hostb")
	b.beat()
	done := make(chan api.HostHeartbeatResult, 1)
	go func() {
		result, err := b.c.Heartbeat(t.Context(), b.hb, 20*time.Second)
		testassert.CheckNoErr(t, err)

		done <- result
	}()
	time.Sleep(100 * time.Millisecond)
	o := newOrder(t, a, task.TaskID, "hostb")
	select {
	case result := <-done:
		testassert.False(t, len(result.Orders) != 1 || result.Orders[0].ID != o.ID, "woken heartbeat = %+v", result)

	case <-time.After(5 * time.Second):
		t.Fatal("the heartbeat did not return for the new order")
	}
}
