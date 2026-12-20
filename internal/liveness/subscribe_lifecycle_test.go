package liveness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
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

	task := subscriptionRemoteCard(t, executor, "policy-change")
	cachedAtEvent := uint64(0)
	events, err := runSingleRemoteObserved(t, service, subscribeOptions{Watch: []string{task.TaskID}, Refresh: 0.01, Heartbeat: 3600}, func() {
		writeSubscriberPolicy(t, executor, "main-only")
	}, func(event subscriptionEvent) {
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

	task := subscriptionRemoteCard(t, executor, "policy-known")

	first := writeSubscriberPolicy(t, executor, "main-develop")
	service.Info.Policy = &api.ProjectPolicy{Epoch: first.Epoch, Revision: 5}
	events, err := runSingleRemote(t, service, subscribeOptions{Watch: []string{task.TaskID}, Refresh: 0.01, Heartbeat: 3600}, func() {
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

	task := subscriptionRemoteCard(t, executor, "policy-reset")

	written := writeSubscriberPolicy(t, executor, "main-only")
	events, err := runSingleRemote(t, service, subscribeOptions{Watch: []string{task.TaskID}, Refresh: 0.01, Heartbeat: 3600}, func() {})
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

	task := subscriptionRemoteCard(t, executor, "policy-failed")
	events, err := runSingleRemote(t, service, subscribeOptions{Watch: []string{task.TaskID}, Refresh: 0.01, Heartbeat: 3600}, func() {
		writeSubscriberPolicy(t, executor, "main-only")
	})
	requireEventNames(t, events, err, "snapshot", "policy-change")
	got := events[1].PolicyRevision
	testassert.False(t, got == nil || *got != 1, "policy-change carries %v, want the announced revision 1", got)
	testassert.False(t, reads.count.Load() == 0 || subscriberCache(service).Status != config.PolicyCacheMissing, "the failed read was not attempted, or it wrote the cache")
}
