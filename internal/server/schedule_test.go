package server_test

import (
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
)

func scheduleRequest(t *testing.T, p *client.Project, cards ...api.Task) api.NewStartAuthorization {
	t.Helper()
	view, err := p.TaskHandoff(t.Context(), cards[0].TaskID)
	testassert.NoErr(t, err)
	req := api.NewStartAuthorization{Schedule: true, ExpectedRepository: view.Repository, Scope: "task_set", Source: "user", DecisionRef: "confirmed order and parallel scope", GrantedBy: "operator", TargetHost: "node", TargetClientID: "node-id"}
	for _, c := range cards {
		deps, err := board.PrerequisiteIDsFrom(c.Text, c.TaskID)
		testassert.NoErr(t, err)
		req.Cards = append(req.Cards, board.AuthorizedCardBinding{TaskID: c.TaskID, ExpectedRevision: c.Revision, ContractDigest: board.ContractDigest(c.Text), IntegrationTarget: "develop", Role: board.HandoffRoleStandalone, Prerequisites: deps})
	}
	return req
}

func TestScheduleReviewedRepository(t *testing.T) {
	f := newFixture(t)
	p := f.project("node-id")
	ctx := t.Context()
	card := backlogTask(t, p, "rebind")
	req := scheduleRequest(t, p, card)
	missing := req
	missing.ExpectedRepository = nil
	_, err := p.CreateStartAuthorization(ctx, "", missing)
	testassert.True(t, api.IsCode(err, api.CodeRevisionConflict))
	first := req.ExpectedRepository.Remote
	for _, target := range []string{"https://example.invalid/other", first} {
		_, err := p.Rebind(ctx, "", api.ProjectBindingUpdate{ExpectedRemote: first, Remote: target})
		testassert.NoErr(t, err)
		first = target
		_, err = p.CreateStartAuthorization(ctx, "", req)
		testassert.True(t, api.IsCode(err, api.CodeRevisionConflict))
		current, err := p.Show(ctx, card.TaskID)
		testassert.NoErr(t, err)
		testassert.Eq(t, current.State, "backlog")
	}
	refreshed := scheduleRequest(t, p, card)
	testassert.True(t, refreshed.ExpectedRepository.BindingRevision > req.ExpectedRepository.BindingRevision)
	_, err = p.CreateStartAuthorization(ctx, "", refreshed)
	testassert.NoErr(t, err)
}

func TestScheduleMissingHistoricalEvidence(t *testing.T) {
	f := newFixture(t)
	source, id := server.ScheduleHistory(t)
	_, err := f.srv.Import("demo", "git@example.invalid:demo.git", source)
	testassert.NoErr(t, err)
	p := f.project("node-id")
	h := f.host("node-id", "node")
	h.beat()
	join := readyStandaloneWithPrereq(t, p, "history-join", id)
	a, err := p.CreateStartAuthorization(t.Context(), "", scheduleRequest(t, p, join))
	testassert.NoErr(t, err)
	testassert.Eq(t, a.Schedule[join.TaskID].Reason, "dependency_evidence_unknown")
	testassert.Eq(t, len(h.beat().Checks), 0)
	_, err = p.CreateStartOrder(t.Context(), "", scheduledOrder(a.ID, join.TaskID, 1))
	testassert.True(t, err != nil)
}

func TestScheduleAtomicAdmissionAndManualRace(t *testing.T) {
	f := newFixture(t)
	p := f.project("node-id")
	h := f.host("node-id", "node")
	h.beat()
	ctx := t.Context()
	a := backlogTask(t, p, "early")
	b := backlogTask(t, p, "late")
	other := backlogTask(t, p, "excluded")
	req := scheduleRequest(t, p, a, b)
	req.Cards[1].ExpectedRevision++
	_, err := p.CreateStartAuthorization(ctx, "", req)
	testassert.True(t, err != nil)
	shown, err := p.Show(ctx, a.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, shown.State, "backlog")
	req.Cards[1].ExpectedRevision--
	auth, err := p.CreateStartAuthorization(ctx, "grant", req)
	testassert.NoErr(t, err)
	again, err := p.CreateStartAuthorization(ctx, "grant", req)
	testassert.NoErr(t, err)
	testassert.Eq(t, auth.ID, again.ID)
	testassert.Eq(t, len(h.beat().Checks), 2)
	shown, err = p.Show(ctx, other.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, shown.State, "backlog")
	_, err = claim(t, p, a.TaskID, "node-id")
	testassert.NoErr(t, err)
	_, err = p.CreateStartOrder(ctx, "", scheduledOrder(auth.ID, a.TaskID, 1))
	testassert.True(t, err != nil)
	o, err := p.CreateStartOrder(ctx, "", scheduledOrder(auth.ID, b.TaskID, 1))
	testassert.NoErr(t, err)
	_, err = p.AcceptStartOrder(ctx, "", o.ID)
	testassert.NoErr(t, err)
	_, err = p.RevokeStartAuthorization(ctx, "", auth.ID, api.RevokeStartAuthorization{Reason: "stop"})
	testassert.NoErr(t, err)
	_, err = orderClaim(t, p, b.TaskID, "node-id", o.ID)
	testassert.True(t, err != nil)
	testassert.Eq(t, orderState(t, p, o.ID).State, api.StartOrderCancelled)
	testassert.Eq(t, len(h.beat().Checks), 0)
}

func scheduledOrder(auth, id string, attempt int) api.NewStartOrder {
	return api.NewStartOrder{TaskID: id, Host: "node", StartMode: api.StartModeAutoAdvance, AuthorizationID: auth, ScheduleAttempt: attempt}
}

func TestScheduleJoinRestartAndRetry(t *testing.T) {
	f := newFixture(t)
	p := f.project("node-id")
	h := f.host("node-id", "node")
	h.beat()
	ctx := t.Context()
	a := todoTask(t, p, "a")
	b := todoTask(t, p, "b")
	join := readyStandaloneWithPrereq(t, p, "join", a.TaskID+", "+b.TaskID)
	auth, err := p.CreateStartAuthorization(ctx, "", scheduleRequest(t, p, join))
	testassert.NoErr(t, err)
	for _, task := range []api.Task{a, b} {
		testassert.Eq(t, len(h.beat().Checks), 0)
		g, err := claim(t, p, task.TaskID, "node-id")
		testassert.NoErr(t, err)
		proof := claimOfGrant(g)
		completeNoDeliveryTask(t, p, g.Task, &proof)
	}
	f.stop()
	f = start(t, f.dir, f.clock)
	h = f.host("node-id", "node")
	p = f.project("node-id")
	testassert.Eq(t, len(h.beat().Checks), 1)
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() { _, _ = p.CreateStartOrder(ctx, "", scheduledOrder(auth.ID, join.TaskID, 1)) })
	}
	wg.Wait()
	orders := h.beat().Orders
	testassert.Eq(t, len(orders), 1)
	_, err = p.AcceptStartOrder(ctx, "", orders[0].ID)
	testassert.NoErr(t, err)
	_, err = p.FailStartOrder(ctx, "", orders[0].ID, api.StartOrderFailure{Code: "start_not_run"})
	testassert.NoErr(t, err)
	testassert.Eq(t, len(h.beat().Checks), 0)
	f.clock.advance(30 * time.Second)
	f.srv.SweepStartOrders()
	testassert.Eq(t, len(h.beat().Checks), 1)
	_, err = p.CreateStartOrder(ctx, "", scheduledOrder(auth.ID, join.TaskID, 1))
	testassert.True(t, err != nil)
	_, err = p.CreateStartOrder(ctx, "", scheduledOrder(auth.ID, join.TaskID, 2))
	testassert.NoErr(t, err)
}

func TestScheduleRetryAfterProvenRollbackAndRevokeAfterClaim(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	p, h := f.project("node-id"), f.host("node-id", "node")
	h.beat()
	task := todoTask(t, p, "rollback")
	a, err := p.CreateStartAuthorization(ctx, "", scheduleRequest(t, p, task))
	testassert.NoErr(t, err)
	for attempt := 1; attempt <= 2; attempt++ {
		checks := h.beat().Checks
		testassert.Eq(t, len(checks), 1)
		testassert.Eq(t, checks[0].Attempt, attempt)
		o, err := p.CreateStartOrder(ctx, "", scheduledOrder(a.ID, task.TaskID, attempt))
		testassert.NoErr(t, err)
		_, err = p.AcceptStartOrder(ctx, "", o.ID)
		testassert.NoErr(t, err)
		card, err := p.Show(ctx, task.TaskID)
		testassert.NoErr(t, err)
		claim := api.ClaimRequest{BranchMode: "main-develop", ClientID: "node-id", ExecutionID: "exec-" + o.ID, Owner: "claude", StartOrderID: o.ID, Launcher: "tmux-session", ExpectedRevision: card.Revision, Start: &api.StartInput{Session: "claude pending", Window: "tmux-session:$1:@1:%1"}}
		_, err = f.project("wrong-client").Claim(ctx, "", card.TaskID, claim)
		testassert.True(t, err != nil)
		g, err := p.Claim(ctx, "", card.TaskID, claim)
		testassert.NoErr(t, err)
		testassert.Eq(t, g.Claim.Generation, uint64(attempt))
		proof := claimOfGrant(g)
		if attempt == 1 {
			_, err = p.Execution(ctx, "", task.TaskID, api.ExecutionUpdate{Action: api.ExecutionRollback}, proof)
			testassert.NoErr(t, err)
			testassert.Eq(t, len(h.beat().Checks), 0)
			f.clock.advance(10 * time.Second)
			f.srv.SweepStartOrders()
			continue
		}
		_, err = p.RevokeStartAuthorization(ctx, "", a.ID, api.RevokeStartAuthorization{Reason: "stop future claims"})
		testassert.NoErr(t, err)
		testassert.Eq(t, len(h.beat().Checks), 0)
		testassert.Eq(t, orderState(t, p, o.ID).Generation, g.Claim.Generation)
		_, err = p.Execution(ctx, "", task.TaskID, api.ExecutionUpdate{Action: api.ExecutionConfirm}, proof)
		testassert.NoErr(t, err)
		list, err := p.StartAuthorizations(ctx, task.TaskID, "")
		testassert.NoErr(t, err)
		st := list.Authorizations[0].Schedule[task.TaskID]
		testassert.Eq(t, st.State, board.ScheduleConfirmed)
		testassert.Eq(t, st.ExecutionID, g.Claim.ExecutionID)
	}
}

func TestScheduleAdmissionAndCheckFences(t *testing.T) {
	f := newFixture(t)
	p, h := f.project("node-id"), f.host("node-id", "node")
	ctx := t.Context()
	h.hb.OrderProtocol = api.HandoffStartOrderProtocol
	h.beat()
	draft := confirmCard(t, p, "confirm", "request", confirmReviews)
	_, err := p.CreateStartAuthorization(ctx, "", scheduleRequest(t, p, draft))
	testassert.True(t, err != nil)
	task := todoTask(t, p, "retry")
	req := scheduleRequest(t, p, task)
	legacy := req
	legacy.Schedule = false
	a, err := p.CreateStartAuthorization(ctx, "", legacy)
	testassert.NoErr(t, err)
	_, err = p.RevokeStartAuthorization(ctx, "", a.ID, api.RevokeStartAuthorization{Reason: "explicit scheduling"})
	testassert.NoErr(t, err)
	a, err = p.CreateStartAuthorization(ctx, "", req)
	testassert.NoErr(t, err)
	testassert.Eq(t, a.Schedule[task.TaskID].Reason, api.CodeHostUnsupported)
	testassert.Eq(t, len(h.beat().Checks), 0)
	h.hb.OrderProtocol = api.ScheduleOrderProtocol
	h.beat()
	f.srv.SweepStartOrders()
	testassert.Eq(t, len(h.beat().Checks), 1)
	_, err = p.CreateStartAuthorization(ctx, "", legacy)
	testassert.True(t, err != nil)
	_, err = p.CreateStartOrder(ctx, "", scheduledOrder(a.ID, task.TaskID, 0))
	testassert.True(t, err != nil)
	for attempt := 1; attempt <= 5; attempt++ {
		failure := api.StartCheckFailure{TaskID: task.TaskID, Attempt: attempt, Code: "repository_unavailable"}
		_, err = f.project("other").ReportStartCheckFailure(ctx, "", a.ID, failure)
		testassert.True(t, err != nil)
		st, err := p.ReportStartCheckFailure(ctx, "", a.ID, failure)
		testassert.NoErr(t, err)
		_, err = p.ReportStartCheckFailure(ctx, "", a.ID, failure)
		testassert.True(t, err != nil)
		if attempt < 5 {
			testassert.Eq(t, st.State, board.ScheduleRetry)
			testassert.Eq(t, st.RetryAt.Sub(st.UpdatedAt), 5*time.Second<<(attempt-1))
			f.clock.advance(st.RetryAt.Sub(st.UpdatedAt))
			h.beat()
			f.srv.SweepStartOrders()
		} else {
			testassert.Eq(t, st.State, board.ScheduleBlocked)
		}
	}
	testassert.Eq(t, len(h.beat().Checks), 0)
}

func TestScheduleUnknownLaunchSurvivesRestart(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	p, h := f.project("node-id"), f.host("node-id", "node")
	h.beat()
	task := todoTask(t, p, "recover")
	req := scheduleRequest(t, p, task)
	resp, _ := sendRawProtocolRequest(t, "POST", f.http.URL+"/api/v1/projects/"+p.ID()+"/start-authorizations", "node-id", "13", req)
	testassert.Eq(t, resp.StatusCode, 412)
	auth, err := p.CreateStartAuthorization(ctx, "", req)
	testassert.NoErr(t, err)
	o, err := p.CreateStartOrder(ctx, "", scheduledOrder(auth.ID, task.TaskID, 1))
	testassert.NoErr(t, err)
	_, err = p.AcceptStartOrder(ctx, "", o.ID)
	testassert.NoErr(t, err)
	request := api.ClaimRequest{ClientID: "node-id", BranchMode: "main-develop", Owner: "claude", ExecutionID: "original", Launcher: "tmux-session", ExpectedRevision: task.Revision, StartOrderID: o.ID, Start: &api.StartInput{Session: "claude pending"}}
	g, err := p.Claim(ctx, "original-claim", task.TaskID, request)
	testassert.NoErr(t, err)
	f.stop()
	f = start(t, f.dir, f.clock)
	p, h = f.project("node-id"), f.host("node-id", "node")
	again, err := p.Claim(ctx, "original-claim", task.TaskID, request)
	testassert.NoErr(t, err)
	testassert.Eq(t, again.Claim.ExecutionID, g.Claim.ExecutionID)
	testassert.Eq(t, again.Claim.Generation, g.Claim.Generation)
	testassert.True(t, again.Token == g.Token)
	_, err = p.FailStartOrder(ctx, "", o.ID, api.StartOrderFailure{Code: "unknown"})
	testassert.True(t, err != nil)
	f.clock.advance(api.StartOrderAcceptWindow + time.Second)
	f.srv.SweepStartOrders()
	testassert.Eq(t, len(h.beat().Checks), 0)
	list, err := p.StartAuthorizations(ctx, task.TaskID, "")
	testassert.NoErr(t, err)
	st := list.Authorizations[0].Schedule[task.TaskID]
	testassert.Eq(t, st.State, board.ScheduleStarting)
	testassert.Eq(t, st.Reason, "launch_unconfirmed")
	testassert.Eq(t, st.OrderID, o.ID)
	testassert.Eq(t, st.ExecutionID, "original")
	page, err := p.EventsHistory(ctx, api.EventHistoryOptions{Order: "asc", TaskID: task.TaskID, Types: []string{api.EventTypeScheduledStartChanged}})
	testassert.NoErr(t, err)
	testassert.True(t, len(page.Events) >= 4)
}

func TestScheduleRevisionDriftCancelsAcceptedOrder(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	p, h := f.project("node-id"), f.host("node-id", "node")
	h.beat()
	task := todoTask(t, p, "drift")
	a, err := p.CreateStartAuthorization(ctx, "", scheduleRequest(t, p, task))
	testassert.NoErr(t, err)
	o, err := p.CreateStartOrder(ctx, "", scheduledOrder(a.ID, task.TaskID, 1))
	testassert.NoErr(t, err)
	_, err = p.AcceptStartOrder(ctx, "", o.ID)
	testassert.NoErr(t, err)
	task, err = p.PutDocument(ctx, "", task.TaskID, api.Document{Path: "spec.md", Text: task.Text + "\nChanged after approval.\n", ExpectedRevision: task.Revision}, nil)
	testassert.NoErr(t, err)
	_, err = p.Claim(ctx, "", task.TaskID, api.ClaimRequest{ClientID: "node-id", BranchMode: "main-develop", Owner: "claude", ExecutionID: "changed", Launcher: "tmux-session", ExpectedRevision: task.Revision, StartOrderID: o.ID, Start: &api.StartInput{Session: "claude pending"}})
	testassert.True(t, err != nil)
	f.srv.SweepStartOrders()
	testassert.Eq(t, orderState(t, p, o.ID).State, api.StartOrderCancelled)
	testassert.Eq(t, len(h.beat().Checks), 0)
}
