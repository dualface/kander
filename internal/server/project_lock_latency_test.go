package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/server/eventstore"
	"github.com/dualface/kander/v2/internal/testassert"
)

type pinnedReadPauseKey struct{}

func testLockSpec(id, title, prereqs string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", title)
	b.WriteString("- TYPE: Feature\n- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n- LANGUAGE: en\n")
	b.WriteString("- CREATED_AT: 2026-12-20 10:00\n- SUBMITTER: tester\n- ASSIGNEE:\n- DECISION_MODE: leader\n")
	b.WriteString("- OWNER:\n- SESSION:\n- WINDOW:\n- STARTED_AT:\n- FINISHED_AT:\n- TASK_BRANCH:\n- INTEGRATION_TARGET: v2\n- RESULT:\n")
	b.WriteString("\n## GOAL\n\nGoal for " + id + ".\n")
	b.WriteString("\n## USER_DECISIONS\n\nN/A\n")
	b.WriteString("\n## EXPECTED_OUTCOME\n\nOutcome for " + id + ".\n")
	b.WriteString("\n## ACCEPTANCE_CRITERIA\n\n- [ ] Check " + id + "\n")
	b.WriteString("\n## THREAT_MODEL\n\nN/A\n")
	b.WriteString("\n## OUT_OF_SCOPE\n\nN/A\n")
	b.WriteString("\n## DISCUSSION\n\n")
	if prereqs != "" {
		fmt.Fprintf(&b, "```text\nPREREQUISITES: %s\n```\n\n", prereqs)
	}
	b.WriteString("- SELF_REVIEW: ok\n")
	b.WriteString("\n## IMPLEMENTATION\n\nPending.\n")
	b.WriteString("\n## SUMMARY\n\n")
	return b.String()
}

func openLockLatencyProject(t *testing.T, clock *atomic.Int64) (*Server, *project) {
	t.Helper()
	prevSweep := startOrderSweepInterval
	startOrderSweepInterval = time.Hour
	t.Cleanup(func() { startOrderSweepInterval = prevSweep })

	nowFn := func() time.Time { return time.Unix(0, clock.Load()).UTC() }
	s, err := Open(Options{DataDir: t.TempDir(), TTL: 90 * time.Second, RenewInterval: 25 * time.Second, Now: nowFn})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = s.Close() })

	info, _, err := s.register(api.RegisterProject{Name: "lock-test", Remote: "https://example.invalid/lock-test.git"}, registerMeta{ctx: t.Context(), clientID: "node-1"})
	testassert.NoErr(t, err)
	s.mu.Lock()
	p := s.projects[info.ID]
	s.mu.Unlock()

	_, err = s.recordHeartbeat(api.HostHeartbeat{
		ClientID:      "node-1",
		Name:          "host-1",
		WorkerID:      "worker-1",
		Version:       "2.0.0-test",
		Accepting:     true,
		OrderProtocol: api.FinishOrderProtocol,
		Projects:      []api.HostProject{{Project: info.Name, ProjectID: info.ID, Agents: []string{"claude"}, Launchers: []string{"tmux-session"}}},
	})
	testassert.NoErr(t, err)
	return s, p
}

func putTestTodoCards(t *testing.T, p *project, specs map[string]string) {
	t.Helper()
	err := p.writeTx(t.Context(), func(tx *board.Tx) error {
		for id, spec := range specs {
			if err := tx.PutTaskRaw(id, "todo", 2, "", true, spec, "null"); err != nil {
				return err
			}
		}
		return nil
	})
	testassert.NoErr(t, err)
}

func testScheduleAuth(t *testing.T, p *project, key string, ids ...string) board.StartAuthorization {
	t.Helper()
	binding := p.handoffBindingFact()
	var bindings []board.AuthorizedCardBinding
	for _, id := range ids {
		var snap board.Snapshot
		var deps []string
		err := p.readTx(t.Context(), func(r *board.ReadTx) error {
			var e error
			snap, e = r.Snapshot(id)
			if e != nil {
				return e
			}
			deps, e = r.ScheduleDependencies(id)
			return e
		})
		testassert.NoErr(t, err)
		bindings = append(bindings, board.AuthorizedCardBinding{
			TaskID:            id,
			ExpectedRevision:  snap.Revision,
			ContractDigest:    board.ContractDigest(snap.Text),
			IntegrationTarget: "v2",
			Role:              board.HandoffRoleStandalone,
			Prerequisites:     deps,
		})
	}
	out := p.createStartAuthorization(receiptScope{key: key, clientID: "node-1", peerProtocol: api.ProtocolVersion, origin: eventOrigin{source: "api"}}, api.NewStartAuthorization{
		Schedule:           true,
		ExpectedRepository: &binding,
		Scope:              "task_set",
		Source:             "user",
		DecisionRef:        "test-auth",
		GrantedBy:          "tester",
		TargetHost:         "host-1",
		TargetClientID:     "node-1",
		Cards:              bindings,
	}, "tester")
	testassert.NoErr(t, out.err)
	raw, err := json.Marshal(out.body)
	testassert.NoErr(t, err)
	var auth board.StartAuthorization
	testassert.NoErr(t, json.Unmarshal(raw, &auth))
	return auth
}

func postSnapshotHTTP(t *testing.T, ctx context.Context, s *Server, projectID string) api.BoardSnapshot {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/projects/"+projectID+"/snapshot", bytes.NewReader([]byte(`{}`))).WithContext(ctx)
	req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	req.Header.Set(api.HeaderClientID, "node-1")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	testassert.Eq(t, rec.Code, http.StatusOK)
	var snap api.BoardSnapshot
	testassert.NoErr(t, json.Unmarshal(rec.Body.Bytes(), &snap))
	return snap
}

func cardStateInView(view board.CapturedView, id string) string {
	for _, c := range view.Cards {
		if c.TaskID == id {
			return c.State
		}
	}
	return ""
}

func TestSnapshotPinnedConsistencyUnderConcurrentMutations(t *testing.T) {
	var clock atomic.Int64
	clock.Store(time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC).UnixNano())
	s, p := openLockLatencyProject(t, &clock)

	idClaim := "20261222-snap-claim-task"
	idRenew := "20261222-snap-renew-task"
	idMove := "20261222-snap-move-task"
	idWait := "20261222-snap-wait-task"
	putTestTodoCards(t, p, map[string]string{
		idClaim: testLockSpec(idClaim, "Claim target", ""),
		idRenew: testLockSpec(idRenew, "Renew target", ""),
		idMove:  testLockSpec(idMove, "Move target", ""),
		idWait:  testLockSpec(idWait, "Waiting target", idRenew),
	})

	claimOut := p.claim(receiptScope{key: "c-renew", clientID: "node-1", peerProtocol: api.ProtocolVersion, origin: eventOrigin{source: "api"}}, idRenew, api.ClaimRequest{
		ClientID: "node-1", ExecutionID: "exec-renew-1", Owner: "claude", BranchMode: "main-only",
	})
	testassert.NoErr(t, claimOut.err)
	renewGrant := claimOut.body.(api.ClaimGrant)
	renewedAt0 := renewGrant.Claim.RenewedAt

	auth := testScheduleAuth(t, p, "auth-wait", idWait)
	testassert.Eq(t, auth.Schedule[idWait].State, board.ScheduleWaiting)

	before := postSnapshotHTTP(t, t.Context(), s, p.info.ID)
	cursor0 := before.Cursor
	testassert.True(t, cursor0 != "")

	entered := make(chan struct{})
	release := make(chan struct{})
	var enterOnce sync.Once
	p.storeMu.Lock()
	p.readTxHook = func(ctx context.Context) {
		if ctx.Value(pinnedReadPauseKey{}) == "snap" {
			enterOnce.Do(func() { close(entered) })
			<-release
		}
	}
	p.storeMu.Unlock()

	snapCh := make(chan api.BoardSnapshot, 1)
	go func() {
		pausedCtx := context.WithValue(t.Context(), pinnedReadPauseKey{}, "snap")
		snapCh <- postSnapshotHTTP(t, pausedCtx, s, p.info.ID)
	}()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for snapshot to enter readTx")
	}

	clock.Add(int64(15 * time.Second))

	cOut := p.claim(receiptScope{key: "c-claim", clientID: "node-1", peerProtocol: api.ProtocolVersion, origin: eventOrigin{source: "api"}}, idClaim, api.ClaimRequest{
		ClientID: "node-1", ExecutionID: "exec-claim-1", Owner: "claude", BranchMode: "main-only",
	})
	testassert.NoErr(t, cOut.err)

	renewed, err := p.renew(idRenew, holder{clientID: "node-1", token: renewGrant.Token, generation: renewGrant.Claim.Generation})
	testassert.NoErr(t, err)
	testassert.True(t, renewed.Claim.RenewedAt.After(renewedAt0))

	moveOut := p.move(receiptScope{key: "m-back", clientID: "node-1", peerProtocol: api.ProtocolVersion, origin: eventOrigin{source: "api"}}, idMove, api.Move{State: "backlog"}, holder{clientID: "node-1"})
	testassert.NoErr(t, moveOut.err)

	revOut := p.revokeStartAuthorization(receiptScope{key: "rev-1", clientID: "node-1", peerProtocol: api.ProtocolVersion, origin: eventOrigin{source: "api"}}, auth.ID, api.RevokeStartAuthorization{Reason: "stop"}, "tester")
	testassert.NoErr(t, revOut.err)

	close(release)
	var snap1 api.BoardSnapshot
	select {
	case snap1 = <-snapCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for snapshot response")
	}

	testassert.Eq(t, snap1.Cursor, cursor0)
	testassert.Eq(t, cardStateInView(snap1.View, idClaim), "todo")
	testassert.True(t, snap1.Claims[idClaim] == nil)
	testassert.True(t, snap1.Claims[idRenew] != nil)
	testassert.True(t, snap1.Claims[idRenew].RenewedAt.Equal(renewedAt0))
	testassert.Eq(t, cardStateInView(snap1.View, idMove), "todo")
	testassert.True(t, snap1.Flows[idWait] != nil)
	testassert.Eq(t, snap1.Flows[idWait].Status, board.AuthorizationStatusActive)
	testassert.Eq(t, snap1.Flows[idWait].Start.State, board.ScheduleWaiting)

	snap2 := postSnapshotHTTP(t, t.Context(), s, p.info.ID)
	testassert.True(t, snap2.Cursor != cursor0)
	testassert.Eq(t, cardStateInView(snap2.View, idClaim), "working")
	testassert.True(t, snap2.Claims[idClaim] != nil)
	testassert.True(t, snap2.Claims[idRenew].RenewedAt.Equal(renewed.Claim.RenewedAt))
	testassert.Eq(t, cardStateInView(snap2.View, idMove), "backlog")
	testassert.Eq(t, snap2.Flows[idWait].Status, board.AuthorizationStatusRevoked)
	testassert.Eq(t, snap2.Flows[idWait].Start.State, board.ScheduleBlocked)
}

func TestTaskListPinnedConsistencyUnderConcurrentMutations(t *testing.T) {
	var clock atomic.Int64
	clock.Store(time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC).UnixNano())
	s, p := openLockLatencyProject(t, &clock)

	idMove := "20261222-list-move-task"
	putTestTodoCards(t, p, map[string]string{
		idMove: testLockSpec(idMove, "List move target", ""),
	})

	initial, err := p.list(t.Context(), api.TaskListOptions{})
	testassert.NoErr(t, err)
	cursor0 := initial.Cursor

	entered := make(chan struct{})
	release := make(chan struct{})
	var enterOnce sync.Once
	p.storeMu.Lock()
	p.readTxHook = func(ctx context.Context) {
		if ctx.Value(pinnedReadPauseKey{}) == "list" {
			enterOnce.Do(func() { close(entered) })
			<-release
		}
	}
	p.storeMu.Unlock()

	listCh := make(chan api.TaskList, 1)
	go func() {
		ctx := context.WithValue(t.Context(), pinnedReadPauseKey{}, "list")
		res, e := p.list(ctx, api.TaskListOptions{})
		testassert.NoErr(t, e)
		listCh <- res
	}()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for list to enter readTx")
	}

	moveOut := p.move(receiptScope{key: "list-m-1", clientID: "node-1", peerProtocol: api.ProtocolVersion, origin: eventOrigin{source: "api"}}, idMove, api.Move{State: "backlog"}, holder{clientID: "node-1"})
	testassert.NoErr(t, moveOut.err)

	close(release)
	res1 := <-listCh
	testassert.Eq(t, res1.Cursor, cursor0)
	testassert.Eq(t, len(res1.Tasks), 1)
	testassert.Eq(t, res1.Tasks[0].State, "todo")

	res2, err := p.list(t.Context(), api.TaskListOptions{})
	testassert.NoErr(t, err)
	testassert.True(t, res2.Cursor != cursor0)
	testassert.Eq(t, res2.Tasks[0].State, "backlog")
	_ = s
}

func parseCursorSeq(t *testing.T, cursor string) uint64 {
	t.Helper()
	_, seqStr, ok := strings.Cut(cursor, ":")
	testassert.True(t, ok)
	seq, err := strconv.ParseUint(seqStr, 10, 64)
	testassert.NoErr(t, err)
	return seq
}

func TestSnapshotConcurrentMutationStress(t *testing.T) {
	var clock atomic.Int64
	clock.Store(time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC).UnixNano())
	s, p := openLockLatencyProject(t, &clock)

	const numMoveCards = 6
	specs := map[string]string{}
	moveIDs := make([]string, numMoveCards)
	for i := range numMoveCards {
		id := fmt.Sprintf("20261222-stress-m%02d-task", i)
		moveIDs[i] = id
		specs[id] = testLockSpec(id, fmt.Sprintf("Stress move %d", i), "")
	}
	claimIDs := []string{"20261222-stress-c01-task", "20261222-stress-c02-task", "20261222-stress-c03-task"}
	for _, id := range claimIDs {
		specs[id] = testLockSpec(id, "Stress claim "+id, "")
	}
	putTestTodoCards(t, p, specs)

	renewID := claimIDs[0]
	cOut := p.claim(receiptScope{key: "stress-c0", clientID: "node-1", peerProtocol: api.ProtocolVersion, origin: eventOrigin{source: "api"}}, renewID, api.ClaimRequest{
		ClientID: "node-1", ExecutionID: "exec-stress-0", Owner: "claude", BranchMode: "main-only",
	})
	testassert.NoErr(t, cOut.err)
	renewGrant := cOut.body.(api.ClaimGrant)

	var snapshotsMu sync.Mutex
	var snapshots []api.BoardSnapshot
	var stop atomic.Bool
	var wg sync.WaitGroup

	for range 5 {
		wg.Go(func() {
			for !stop.Load() {
				snap := postSnapshotHTTP(t, t.Context(), s, p.info.ID)
				snapshotsMu.Lock()
				snapshots = append(snapshots, snap)
				snapshotsMu.Unlock()
			}
		})
	}

	wg.Go(func() {
		defer stop.Store(true)
		for step := range 24 {
			clock.Add(int64(time.Second))
			target := moveIDs[step%len(moveIDs)]
			nextState := "backlog"
			if (step/len(moveIDs))%2 == 1 {
				nextState = "todo"
			}
			out := p.move(receiptScope{key: fmt.Sprintf("sm-%d", step), clientID: "node-1", peerProtocol: api.ProtocolVersion, origin: eventOrigin{source: "api"}}, target, api.Move{State: nextState}, holder{clientID: "node-1"})
			testassert.NoErr(t, out.err)

			_, err := p.renew(renewID, holder{clientID: "node-1", token: renewGrant.Token, generation: renewGrant.Claim.Generation})
			testassert.NoErr(t, err)

			if step == 6 || step == 14 {
				cid := claimIDs[1]
				if step == 14 {
					cid = claimIDs[2]
				}
				co := p.claim(receiptScope{key: fmt.Sprintf("sc-%d", step), clientID: "node-1", peerProtocol: api.ProtocolVersion, origin: eventOrigin{source: "api"}}, cid, api.ClaimRequest{
					ClientID: "node-1", ExecutionID: fmt.Sprintf("exec-stress-%d", step), Owner: "claude", BranchMode: "main-only",
				})
				testassert.NoErr(t, co.err)
			}
		}
	})
	wg.Wait()

	testassert.True(t, len(snapshots) > 0)

	hist, err := s.events.queryHistory(t.Context(), eventstore.HistoryRequest{
		Projects: []string{p.info.ID},
		Order:    "asc",
		Limit:    1000,
	})
	testassert.NoErr(t, err)

	for _, snap := range snapshots {
		curSeq := parseCursorSeq(t, snap.Cursor)
		expectedState := map[string]string{}
		for id := range specs {
			expectedState[id] = "todo"
		}
		for _, ev := range hist.Events {
			if ev.Seq > curSeq {
				break
			}
			if ev.TaskID == "" || ev.State == "" {
				continue
			}
			if ev.Type == api.EventTypeTaskMoved || ev.Type == api.EventTypeClaimAcquired {
				expectedState[ev.TaskID] = ev.State
			}
		}
		for _, card := range snap.View.Cards {
			testassert.Eq(t, card.State, expectedState[card.TaskID])
			if card.State == "working" {
				testassert.True(t, snap.Claims[card.TaskID] != nil)
				testassert.Eq(t, snap.Claims[card.TaskID].Status, api.ClaimActive)
			} else {
				testassert.True(t, snap.Claims[card.TaskID] == nil)
			}
		}
	}
}

func TestRefreshSchedulesZeroLockHoldAndGateTransitions(t *testing.T) {
	var clock atomic.Int64
	clock.Store(time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC).UnixNano())
	s, p := openLockLatencyProject(t, &clock)

	idPrereq := "20261222-gate-prereq-task"
	idWaitDone := "20261222-gate-wait-done-task"
	idWaitDrift := "20261222-gate-wait-drift-task"
	idWaitRevoke := "20261222-gate-wait-revoke-task"
	idReadyHost := "20261222-gate-ready-host-task"
	putTestTodoCards(t, p, map[string]string{
		idPrereq:     testLockSpec(idPrereq, "Prereq", ""),
		idWaitDone:   testLockSpec(idWaitDone, "Wait done", idPrereq),
		idWaitDrift:  testLockSpec(idWaitDrift, "Wait drift", idPrereq),
		idWaitRevoke: testLockSpec(idWaitRevoke, "Wait revoke", idPrereq),
		idReadyHost:  testLockSpec(idReadyHost, "Ready host", ""),
	})

	cOut := p.claim(receiptScope{key: "g-claim", clientID: "node-1", peerProtocol: api.ProtocolVersion, origin: eventOrigin{source: "api"}}, idPrereq, api.ClaimRequest{
		ClientID: "node-1", ExecutionID: "exec-prereq-1", Owner: "claude", BranchMode: "main-only",
	})
	testassert.NoErr(t, cOut.err)
	prereqGrant := cOut.body.(api.ClaimGrant)

	authDone := testScheduleAuth(t, p, "auth-done", idWaitDone)
	authDrift := testScheduleAuth(t, p, "auth-drift", idWaitDrift)
	authRevoke := testScheduleAuth(t, p, "auth-revoke", idWaitRevoke)
	authHost := testScheduleAuth(t, p, "auth-host", idReadyHost)

	testassert.Eq(t, authDone.Schedule[idWaitDone].State, board.ScheduleWaiting)
	testassert.Eq(t, authHost.Schedule[idReadyHost].State, board.ScheduleReady)

	p.mu.Lock()
	doneRefresh := make(chan struct{})
	go func() {
		p.refreshSchedules()
		close(doneRefresh)
	}()
	select {
	case <-doneRefresh:
	case <-time.After(3 * time.Second):
		p.mu.Unlock()
		t.Fatal("unchanged refreshSchedules blocked on project lock")
	}
	p.mu.Unlock()

	getSchedule := func(authID, taskID string) board.ScheduledStart {
		var st board.ScheduledStart
		err := p.readTx(t.Context(), func(r *board.ReadTx) error {
			a, ok, e := r.GetStartAuthorization(authID)
			testassert.True(t, ok)
			st = a.Schedule[taskID]
			return e
		})
		testassert.NoErr(t, err)
		return st
	}

	var driftSnap board.Snapshot
	testassert.NoErr(t, p.readTx(t.Context(), func(r *board.ReadTx) error {
		var e error
		driftSnap, e = r.Snapshot(idWaitDrift)
		return e
	}))
	editedSpec := strings.Replace(driftSnap.Text, "Pending.", "Updated spec content.", 1)
	putOut := p.putDocument(receiptScope{key: "g-drift", clientID: "node-1", peerProtocol: api.ProtocolVersion, origin: eventOrigin{source: "api"}}, idWaitDrift, api.Document{
		Path:             "spec.md",
		Text:             editedSpec,
		SHA256:           digest(editedSpec),
		ExpectedRevision: driftSnap.Revision,
	}, holder{clientID: "node-1"})
	testassert.NoErr(t, putOut.err)
	s.SweepStartOrders()
	stDrift := getSchedule(authDrift.ID, idWaitDrift)
	testassert.Eq(t, stDrift.State, board.ScheduleBlocked)
	testassert.Eq(t, stDrift.Reason, api.CodeContractDrift)

	revOut := p.revokeStartAuthorization(receiptScope{key: "g-rev", clientID: "node-1", peerProtocol: api.ProtocolVersion, origin: eventOrigin{source: "api"}}, authRevoke.ID, api.RevokeStartAuthorization{Reason: "cancel"}, "tester")
	testassert.NoErr(t, revOut.err)
	stRevoke := getSchedule(authRevoke.ID, idWaitRevoke)
	testassert.Eq(t, stRevoke.State, board.ScheduleBlocked)
	testassert.Eq(t, stRevoke.Reason, api.CodeAuthorizationRevoked)

	clock.Add(int64(api.HostOnlineWindow + time.Second))
	s.SweepStartOrders()
	stHostOffline := getSchedule(authHost.ID, idReadyHost)
	testassert.Eq(t, stHostOffline.State, board.ScheduleWaiting)
	testassert.Eq(t, stHostOffline.Reason, api.CodeHostOffline)

	_, err := s.recordHeartbeat(api.HostHeartbeat{
		ClientID:      "node-1",
		Name:          "host-1",
		WorkerID:      "worker-1",
		Version:       "2.0.0-test",
		Accepting:     true,
		OrderProtocol: api.FinishOrderProtocol,
		Projects:      []api.HostProject{{Project: p.info.Name, ProjectID: p.info.ID, Agents: []string{"claude"}, Launchers: []string{"tmux-session"}}},
	})
	testassert.NoErr(t, err)
	s.SweepStartOrders()
	testassert.Eq(t, getSchedule(authHost.ID, idReadyHost).State, board.ScheduleReady)

	commitSHA := strings.Repeat("a", 40)
	err = p.writeTx(t.Context(), func(tx *board.Tx) error {
		snap, err := tx.Snapshot(idPrereq)
		if err != nil {
			return err
		}
		doneText := strings.Replace(snap.Text, "## SUMMARY\n\n", "## SUMMARY\n\nDone.\n", 1)
		if err := tx.PutTaskRaw(idPrereq, "done", snap.Revision+1, "", true, doneText, "null"); err != nil {
			return err
		}
		return p.putServiceJSON(tx, taskIntegrationName(idPrereq, prereqGrant.Claim.Generation), api.Integration{
			Phase: "integrated",
			Request: api.IntegrationRequest{
				Purpose:          "deliver",
				Commit:           commitSHA,
				TargetRef:        "refs/heads/v2",
				ActorExecutionID: prereqGrant.Claim.ExecutionID,
				Members:          []api.IntegrationMember{{TaskID: idPrereq, Generation: prereqGrant.Claim.Generation, DeliveryCommit: commitSHA}},
			},
		})
	})
	testassert.NoErr(t, err)

	s.SweepStartOrders()
	stDone := getSchedule(authDone.ID, idWaitDone)
	testassert.Eq(t, stDone.State, board.ScheduleReady)
	testassert.Eq(t, stDone.Reason, "host_check_required")
}
