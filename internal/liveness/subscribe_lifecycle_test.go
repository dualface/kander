package liveness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestSubscriptionReadStatusClassifiesServiceRefusals(t *testing.T) {
	refusal := transactionPendingRefusal()
	for _, test := range []struct {
		name string
		err  error
		want string
	}{
		{"transaction pending refusal", refusal, "recoverable"},
		{"refusal joined with the read deadline", errors.Join(context.DeadlineExceeded, refusal), "recoverable"},
		{"wrapped refusal", fmt.Errorf("read: %w", refusal), "recoverable"},
		{"not ready without board code", &api.Error{Code: api.CodeNotReady}, "invalid"},
		{"internal", &api.Error{Code: api.CodeInternal}, "invalid"},
		{"local unfinished transaction", &board.Error{Code: "board.transaction_pending"}, "recoverable"},
		{"deadline", context.DeadlineExceeded, "maintenance"},
		{"canceled", context.Canceled, "maintenance"},
		{"other", errors.New("x"), "invalid"},
	} {
		testassert.CheckEq(t, subscriptionReadStatus(test.err), test.want)
	}
}

func TestSubscribeUnavailableCommittedFacts(t *testing.T) {
	for _, mode := range []string{"prepared", "maintenance", "corrupt-journal", "reparse"} {
		t.Run(mode, func(t *testing.T) {
			root, opts, id := factsMember(t)
			snapshot, err := board.ReadSnapshot(root, id)
			testassert.NoErr(t, err)
			switch mode {
			case "prepared":
				writePreparedOperation(t, root, id)
			case "maintenance":
				file, err := fs.OpenLockFile(root, filepath.Join(root, ".kander", "locks", "board.lock"))
				testassert.NoErr(t, err)
				lock, err := fs.LockExclusive(file)
				if err != nil {
					file.Close()
					t.Fatal(err)
				}
				defer file.Close()
				defer lock.Unlock()
			case "corrupt-journal":
				testassert.NoErr(t, os.WriteFile(filepath.Join(root, ".kander", "operations", "bad.json"), []byte("{"), 0600))
			case "reparse":
				if err = os.Symlink(snapshot.Entry.Path, filepath.Join(root, "todo", id)); err != nil {
					t.Skipf("symlink unavailable: %v", err)
				}
			}
			// Real reads; each failure advances the clock past the contention
			// limit, so only a tolerated failure (a lock wait timeout or an
			// unfinished transaction) earns exactly one retry.
			script := installFailureCrossesWindow(t)
			start := time.Now()
			events, err := factsEvents(t, root, opts, nil)
			testassert.False(t, err == nil || len(events) != 1, "normal facts emitted: %+v %v", events, err)
			expected := "invalid"
			if mode == "prepared" {
				expected = "recoverable"
			}
			if mode == "maintenance" {
				expected = "maintenance"
			}
			testassert.False(t, events[0].ReadStatus != expected || events[0].MembershipComplete || !events[0].ReconciliationRequired, "unsafe failure: %+v", events[0])
			reads := 1
			if mode == "maintenance" || mode == "prepared" {
				reads = 2
			}
			testassert.Eq(t, script.callCount(), reads, "reads")
			testassert.False(t, mode == "maintenance" && time.Since(start) > 2*subscriptionReadTimeout+time.Second, "unbounded maintenance wait")
			raw, err := os.ReadFile(snapshot.Entry.Document)
			testassert.False(t, err != nil || string(raw) != snapshot.Text, "subscriber repaired board")
		})
	}
}

func TestSubscriptionUsesRecoveredEpochDeadline(t *testing.T) {
	root, opts, id := factsMember(t)
	setLocation(t, currentEntry(t, root, id).Document, "codex wanted", "herdr:w1:t1:w1:p0")
	d := prepareSubscriptionDispatch(t, root, id, "sync", time.Minute)
	testassert.NoErr(t, testassert.ErrOf(board.MoveWithOptions(currentEntry(t, root, id), root, "working", board.MoveOptions{Authorization: d.Authorization})))
	s, err := board.ReadSnapshot(root, id)
	testassert.NoErr(t, err)
	d, err = board.ReadDispatch(root, id, d.Input.ID)
	testassert.NoErr(t, err)
	exit := board.WrapUpExitEvidence{Outcome: "stopped", CardRevision: s.Revision, Session: board.MetadataFrom(s.Text, "SESSION"), Window: board.MetadataFrom(s.Text, "WINDOW"), Owner: board.MetadataFrom(s.Text, "OWNER"), StartedAt: board.MetadataFrom(s.Text, "STARTED_AT"), ObservedAt: time.Now().UTC()}
	next, err := board.ReauthorizeDispatch(root, id, d.Input.ID, d.Revision, exit)
	testassert.NoErr(t, err)
	oldNow, oldLookPath := nowFn, lookPath
	// Only the deadline is under test: the recorded address must not be probed
	// through a herdr installed on the host.
	lookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	t.Cleanup(func() { nowFn, lookPath = oldNow, oldLookPath })
	for _, overdue := range []bool{false, true} {
		observed := d.Input.ConfirmBy.Add(time.Second)
		if overdue {
			observed = next.AcceptBefore().Add(time.Second)
		}
		offset := time.Until(observed)
		nowFn = func() time.Time { return time.Now().Add(offset) }
		events, err := factsEvents(t, root, opts, nil)
		testassert.NoErr(t, err)
		attention := false
		for _, event := range events {
			fact := event.Dispatches[id]
			testassert.False(t, !fact.ConfirmBy.Equal(next.AcceptBefore()) || fact.Epoch != next.Authorization.Epoch || fact.ConfirmationOverdue != overdue || !fact.CreatedAt.Equal(d.Input.CreatedAt) || !fact.ConfirmationPending, "wrong epoch summary: %+v", fact)
			attention = attention || event.Event == "dispatch-attention"
		}
		testassert.Eq(t, attention, overdue, "attention")
	}
}

// A new test process models subscriber restart without sharing memory or a cursor.
func TestSubscribeRestartProcess(t *testing.T) {
	if os.Getenv("KANDER_FACTS_CHILD") == "1" {
		stop := make(chan struct{})
		writer := &clockEvents{onEvent: func(event groupEvent) error {
			data, err := json.Marshal(event)
			if err != nil {
				return err
			}
			fmt.Println(string(data))
			close(stop)
			return nil
		}}
		opts := subscribeOptions{Group: os.Getenv("KANDER_FACTS_GROUP"), Members: []string{os.Getenv("KANDER_FACTS_MEMBER")}, Refresh: .001, Heartbeat: 1, Follow: true}
		testassert.NoErr(t, Subscribe(os.Getenv("KANDER_FACTS_ROOT"), opts, writer, stop))
		return
	}
	root, opts, id := factsMember(t)
	readChild := func() groupEvent {
		cmd := exec.Command(os.Args[0], "-test.run=^TestSubscribeRestartProcess$")
		cmd.Env = append(os.Environ(), "KANDER_FACTS_CHILD=1", "KANDER_FACTS_ROOT="+root, "KANDER_FACTS_GROUP="+opts.Group, "KANDER_FACTS_MEMBER="+id)
		raw, err := cmd.CombinedOutput()
		testassert.NoErr(t, err, "restart child: %v %s", err, raw)
		var event groupEvent
		err = json.Unmarshal([]byte(firstJSONLine(string(raw))), &event)
		testassert.NoErr(t, err, "snapshot: %v %s", err, raw)
		return event
	}
	dispatch := prepareSubscriptionDispatch(t, root, id, "sync", time.Minute)
	before := readChild()
	completeSubscriptionDispatch(t, root, id, dispatch, "review")
	after := readChild()
	assertSubscriptionReceipt(t, after, id, dispatch, "review")
	testassert.False(t, before.Seq != 1 || after.Seq != 1 || before.SubscriptionID == after.SubscriptionID || after.TaskRevisions[id] != before.TaskRevisions[id]+2 || before.Tasks[id] != after.Tasks[id], "restart lost revision or reused cursor: before=%+v after=%+v", before, after)
}

func TestGroupExpansionKeepsCommittedSnapshot(t *testing.T) {
	root := tempBoard(t)
	group := "20260907-member-race-group"
	var ids []string
	for _, slug := range []string{"member-a", "member-b"} {
		testassert.NoErr(t, testassert.ErrOf(board.NewTask(root, "chore", slug, "member", "en", false)))
		id := todayID(slug)
		ids = append(ids, id)
		s, err := board.ReadSnapshot(root, id)
		testassert.NoErr(t, err)
		text := strings.Replace(s.Text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
		testassert.NoErr(t, board.UpdateDocument(root, id, board.UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision}))
	}
	scanned, err := board.Scan(root)
	testassert.NoErr(t, err)
	fresh, err := board.ReadSnapshot(root, ids[0])
	testassert.NoErr(t, err)
	testassert.NoErr(t, board.UpdateDocument(root, ids[0], board.UpdateOptions{Document: "spec.md", Text: fresh.Text + "\nupdated execution record\n", ExpectedRevision: fresh.Revision}))
	// The update occurs after Scan and before the consumer reads its entries.
	membership := scanned.GroupMembership()
	members, err := membership.Groups, membership.ErrFor()
	testassert.False(t, err != nil || !reflect.DeepEqual(members[group], ids), "partial expansion returned: %+v, %v", members, err)
	scanned, err = board.Scan(root)
	testassert.NoErr(t, err)
	membership = scanned.GroupMembership()
	members, err = membership.Groups, membership.ErrFor()
	testassert.False(t, err != nil || !reflect.DeepEqual(members[group], ids), "fresh expansion: %+v, %v", members, err)
}

// watchedGroupBoard builds a board with one subscription member, one watched
// group holding a card, and one backlog card whose group ownership is broken in
// the given way.
func watchedGroupBoard(t *testing.T, brokenMetadata string) (string, subscribeOptions, string) {
	t.Helper()
	root, opts, _ := factsMember(t)
	watched := "20260908-watched-group"
	_, path := makeWorking(t, "scope-watched", "Watched")
	setTaskGroup(t, path, watched)
	opts.Watch = []string{watched}
	testassert.NoErr(t, testassert.ErrOf(board.NewTask(root, "chore", "scope-broken", "Broken", "en", false)))
	setMeta(t, filepath.Join(root, "backlog", todayID("scope-broken"), "spec.md"), "- TASK_GROUP:", brokenMetadata)
	return root, opts, watched
}

func TestReadContextIgnoresCardsOutsideTheWatchedGroups(t *testing.T) {
	root, opts, watched := watchedGroupBoard(t, "- TASK_GROUP: not a group id")
	scanned, err := board.Scan(root)
	testassert.NoErr(t, err)
	testassert.NotNil(t, scanned.GroupMembership().ErrFor(), "the card under test is not actually broken")
	s, err := newSubscription(opts)
	testassert.NoErr(t, err)
	facts, err := s.readContext(context.Background(), root)
	testassert.NoErr(t, err, "an unrelated broken card blocked the subscription")
	testassert.Eq(t, len(facts.groups[watched]), 1, "watched members changed under narrowing")
}

func TestReadContextStillBlocksOnOwnershipItCannotRuleOut(t *testing.T) {
	root, opts, watched := watchedGroupBoard(t, "- TASK_GROUP: 20260908-other-group\n- TASK_GROUP: "+"20260908-watched-group")
	s, err := newSubscription(opts)
	testassert.NoErr(t, err)
	testassert.Err(t, testassert.ErrOf(s.readContext(context.Background(), root)), "ownership that could hide a member of %s did not block", watched)
}

func TestSubscriptionShowsBlockedMembers(t *testing.T) {
	root, opts, _ := factsMember(t)
	id := opts.Members[0]
	s, err := board.ReadSnapshot(root, id)
	testassert.NoErr(t, err)
	c, err := board.ClaimCoordinator(context.Background(), root, board.CoordinatorClaim{GroupID: opts.Group, Owner: "coordinator", Token: "session-one", Basis: "fixture", Members: []string{id}})
	testassert.NoErr(t, err)
	opts.Refresh = 0.02
	events := make(runtimeEvents, 64)
	cancel, _ := runRuntimeSubscription(t, root, opts, events)
	defer cancel()
	nextRuntimeEvent(t, events, func(e groupEvent) bool { return e.Event == "snapshot" && len(e.Blocked) == 0 })
	r := board.CoordinatorReconcile{GroupID: c.GroupID, ExpectedRevision: c.Revision, Authority: c.Authority, Members: map[string]board.CoordinatorObservation{id: {Revision: s.Revision, DispatchID: "stale-round", Epoch: 1}}}
	c, _ = board.ReconcileCoordinator(context.Background(), root, r, nil)
	testassert.NotNil(t, c.Members[id].Blocked, "no block: %+v", c.Members[id])
	event := nextRuntimeEvent(t, events, func(e groupEvent) bool { return e.Event == "member-blocked" })
	testassert.Eq(t, event.Blocked[id], c.Members[id].Blocked.Reason, "reason missing")
	r = board.CoordinatorReconcile{GroupID: c.GroupID, ExpectedRevision: c.Revision, Authority: c.Authority, Members: map[string]board.CoordinatorObservation{id: {Revision: s.Revision}}}
	testassert.NoErr(t, testassert.ErrOf(board.ReconcileCoordinator(context.Background(), root, r, nil)))
	nextRuntimeEvent(t, events, func(e groupEvent) bool { return e.Event == "member-blocked" && len(e.Blocked) == 0 })
}

// subscriberPolicyReads counts the policy reads of the observer and fails them
// while failing is set.
type subscriberPolicyReads struct {
	count   atomic.Int32
	failing atomic.Bool
}

func (r *subscriberPolicyReads) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/policy") && req.Header.Get(api.HeaderClientID) == "observer-host" {
			r.count.Add(1)
			if r.failing.Load() {
				http.Error(w, "policy store unavailable", http.StatusInternalServerError)
				return
			}
		}
		next.ServeHTTP(w, req)
	})
}

// writeSubscriberPolicy writes the next policy revision from the executor host.
func writeSubscriberPolicy(t *testing.T, p *client.Project, branchMode string) api.ProjectPolicy {
	t.Helper()
	current, err := p.Policy(t.Context())
	if err != nil {
		t.Error(err)
		return api.ProjectPolicy{}
	}
	values := config.PolicyValuesOf(config.DefaultConfig())
	values.Git.BranchMode = branchMode
	raw, err := json.Marshal(values)
	if err != nil {
		t.Error(err)
		return api.ProjectPolicy{}
	}
	written, err := p.PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: current.Revision, Values: raw})
	testassert.CheckNoErr(t, err)
	return written
}

func subscriberCache(service *remote.Session) config.PolicyCache {
	return config.ReadPolicyCache(service.Home, service.ServerURL, service.Info.ID)
}

func TestSubscribeWritesPolicyChangeAfterTheCacheAndExits(t *testing.T) {
	service, executor := remoteSubscriptionService(t)
	const group = "20261128-policy-change-group"
	subscriptionRemoteCard(t, executor, "policy-change", group)
	cachedAtEvent := uint64(0)
	events, err := runSingleRemoteObserved(t, service, subscribeOptions{Watch: []string{group}, Refresh: 0.01, Heartbeat: 3600}, func() {
		writeSubscriberPolicy(t, executor, "main-only")
	}, func(event groupEvent) {
		if event.Event == "policy-change" {
			cachedAtEvent = subscriberCache(service).Snapshot.Revision
		}
	})
	requireEventNames(t, events, err, "snapshot", "policy-change")
	change := events[1]
	testassert.False(t, change.PolicyRevision == nil || *change.PolicyRevision != 1, "policy-change carries revision %v, want 1", change.PolicyRevision)
	testassert.False(t, change.SchemaVersion != 1 || change.SubscriptionID != events[0].SubscriptionID || change.Seq != 2 || change.ObservedAt.IsZero() || change.Tasks == nil, "policy-change lacks the common fields: %+v", change)
	testassert.Nil(t, events[0].PolicyRevision, "the snapshot carries a policy revision")
	testassert.Eq(t, cachedAtEvent, 1, "the cache held revision")
	testassert.Eq(t, service.PolicyRevision(), 1, "the session works with revision %d after the change", service.PolicyRevision())
}

func TestSubscribeIgnoresAPolicyEventItAlreadyKnows(t *testing.T) {
	reads := &subscriberPolicyReads{}
	service, executor := remoteSubscriptionServiceBehind(t, reads.wrap)
	const group = "20261128-policy-known-group"
	task := subscriptionRemoteCard(t, executor, "policy-known", group)
	// The session already works with a later revision of the same epoch than
	// the next event announces.
	first := writeSubscriberPolicy(t, executor, "main-develop")
	service.Info.Policy = &api.ProjectPolicy{Epoch: first.Epoch, Revision: 5}
	events, err := runSingleRemote(t, service, subscribeOptions{Watch: []string{group}, Refresh: 0.01, Heartbeat: 3600}, func() {
		writeSubscriberPolicy(t, executor, "main-only")
		testassert.CheckNoErr(t, testassert.ErrOf(executor.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)))
	})
	requireEventNames(t, events, err, "snapshot", "state-change")
	testassert.Eq(t, reads.count.Load(), 0, "a known policy revision was read")
}

func TestSubscribeReadsThePolicyAfterAReset(t *testing.T) {
	var polls atomic.Int32
	service, executor := remoteSubscriptionServiceBehind(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/events") && r.URL.Query().Get("cursor") != "" && polls.Add(1) == 1 {
				query := r.URL.Query()
				query.Set("cursor", "unknown-epoch:1")
				r.URL.RawQuery = query.Encode()
			}
			next.ServeHTTP(w, r)
		})
	})
	const group = "20261128-policy-reset-group"
	subscriptionRemoteCard(t, executor, "policy-reset", group)
	// The policy changed while the session was not looking; only the reset tells.
	written := writeSubscriberPolicy(t, executor, "main-only")
	events, err := runSingleRemote(t, service, subscribeOptions{Watch: []string{group}, Refresh: 0.01, Heartbeat: 3600}, func() {})
	requireEventNames(t, events, err, "snapshot", "snapshot-reset", "policy-change")
	got := events[2].PolicyRevision
	testassert.False(t, got == nil || *got != written.Revision, "policy-change after the reset carries %v, want %d", got, written.Revision)
	cache := subscriberCache(service)
	testassert.False(t, cache.Snapshot.Revision != written.Revision, "the reset did not refresh the cache: %+v", cache)
}

func TestSubscribeWritesPolicyChangeWhenTheReadFails(t *testing.T) {
	reads := &subscriberPolicyReads{}
	reads.failing.Store(true)
	service, executor := remoteSubscriptionServiceBehind(t, reads.wrap)
	const group = "20261128-policy-failed-group"
	subscriptionRemoteCard(t, executor, "policy-failed", group)
	events, err := runSingleRemote(t, service, subscribeOptions{Watch: []string{group}, Refresh: 0.01, Heartbeat: 3600}, func() {
		writeSubscriberPolicy(t, executor, "main-only")
	})
	requireEventNames(t, events, err, "snapshot", "policy-change")
	got := events[1].PolicyRevision
	testassert.False(t, got == nil || *got != 1, "policy-change carries %v, want the announced revision 1", got)
	testassert.False(t, reads.count.Load() == 0 || subscriberCache(service).Status != config.PolicyCacheMissing, "the failed read was not attempted, or it wrote the cache")
}

func TestSubscriptionPendingExecutorExits(t *testing.T) {
	root, opts, id := factsMember(t)
	setLocation(t, currentEntry(t, root, id).Document, "codex wanted", "herdr:w1:t1:w1:p0")
	installPOSIXFakes(t, true)
	marker := filepath.Join(t.TempDir(), "exited")
	t.Setenv("SUBSCRIPTION_DISPATCH_EXITED", marker)
	script := `#!/bin/sh
if [ -f "$SUBSCRIPTION_DISPATCH_EXITED" ]; then
 if [ "$2" = list ]; then echo '{"result":{"panes":[]}}'; else echo '{"id":"cli:pane:get","error":{"code":"pane_not_found","message":"gone"}}' >&2; exit 1; fi
else
 echo '{"result":{"pane":{"pane_id":"w1:p0","agent":"codex","agent_status":"working","agent_session":{"value":"wanted"}}}}'
fi
`
	testassert.NoErr(t, os.WriteFile(filepath.Join(os.Getenv("PATH"), "herdr"), []byte(script), 0700))
	dispatch := prepareSubscriptionDispatch(t, root, id, "sync", 250*time.Millisecond)
	opts.Refresh, opts.Heartbeat = .005, .03
	events := make(runtimeEvents, 64)
	cancel, done := runRuntimeSubscription(t, root, opts, events)
	alive := nextRuntimeEvent(t, events, func(e groupEvent) bool { return e.Event == "heartbeat" && e.Liveness[id].Status == Alive })
	testassert.NoErr(t, os.WriteFile(marker, []byte("exited"), 0600))
	attention := nextRuntimeEvent(t, events, func(e groupEvent) bool { return e.Event == "dispatch-attention" && e.Liveness[id].Status == Stopped })
	testassert.False(t, attention.Tasks[id] != "review" || attention.Dispatches[id].Accepted != nil || !attention.Dispatches[id].ConfirmationOverdue || !attention.Liveness[id].ObservedAt.After(*alive.Liveness[id].ObservedAt), "exit confused with acceptance: %+v", attention)
	cancel()
	<-done
	actual, err := board.ReadDispatch(root, id, dispatch.Input.ID)
	testassert.False(t, err != nil || actual.State != board.DispatchPrepared || actual.Attempts != 0, "executor automatically recovered: %+v %v", actual, err)
}

func TestSubscriptionDispatchDeadlineDoesNotWaitForProbe(t *testing.T) {
	root, opts, id := factsMember(t)
	setLocation(t, currentEntry(t, root, id).Document, "codex wanted", "herdr:w1:t1:w1:p0")
	dir := installBatchFake(t, false)
	prepareSubscriptionDispatch(t, root, id, "sync", 100*time.Millisecond)
	opts.Refresh, opts.Heartbeat = 3600, 3600
	events := make(runtimeEvents, 16)
	cancel, done := runRuntimeSubscription(t, root, opts, events)
	attention := nextRuntimeEvent(t, events, func(e groupEvent) bool { return e.Event == "dispatch-attention" })
	testassert.False(t, !attention.Liveness[id].Collecting || attention.Liveness[id].Status != Unknown || !attention.Dispatches[id].ConfirmationOverdue, "slow probe hid deadline: %+v", attention)
	// The attention event may precede the probe process: it never waits for one,
	// and a slow dispatch write can leave the deadline already past at startup.
	waitForBatchProbe(t, dir, "w1:p0")
	cancel()
	<-done
	assertBatchPeakAndCleanup(t, dir, 1, 1)
}

func TestSubscriptionAcceptanceEndsConfirmationDeadline(t *testing.T) {
	root, opts, id := factsMember(t)
	dispatch := prepareSubscriptionDispatch(t, root, id, "sync", time.Minute)
	testassert.NoErr(t, testassert.ErrOf(board.MoveWithOptions(currentEntry(t, root, id), root, "working", board.MoveOptions{Authorization: dispatch.Authorization})))
	// Move only the observation clock beyond the immutable deadline; acceptance
	// already persisted and must not become a synthetic completion timeout.
	oldNow := nowFn
	nowFn = func() time.Time { return time.Now().Add(2 * time.Minute) }
	t.Cleanup(func() { nowFn = oldNow })
	events, err := factsEvents(t, root, opts, nil)
	testassert.NoErr(t, err)
	for _, event := range events {
		fact := event.Dispatches[id]
		testassert.False(t, fact.State != board.DispatchAccepted || fact.Accepted == nil || fact.Completed != nil || fact.ConfirmationPending || fact.ConfirmationOverdue || event.Event == "dispatch-attention", "accepted work assigned a completion deadline: %+v", event)
	}
}
