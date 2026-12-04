package liveness

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/remote"
)

// pendingSnapshotRefusals answers the first limit snapshot reads after on() with
// the refusal a running server gives while a board transaction is unfinished.
type pendingSnapshotRefusals struct {
	mu      sync.Mutex
	enabled bool
	limit   int
	refused int
}

func (p *pendingSnapshotRefusals) on() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.enabled = true
}

func (p *pendingSnapshotRefusals) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.refused
}

func (p *pendingSnapshotRefusals) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/snapshot") {
			p.mu.Lock()
			refuse := p.enabled && p.refused < p.limit
			if refuse {
				p.refused++
			}
			p.mu.Unlock()
			if refuse {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"code":"not_ready","message":"Board transaction op-test is unfinished","board_code":"board.transaction_pending"}`))
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func nextRuntimeEventWithin(t *testing.T, events runtimeEvents, limit time.Duration) groupEvent {
	t.Helper()
	select {
	case event := <-events:
		return event
	case <-time.After(limit):
		t.Fatal("subscription event deadline")
		return groupEvent{}
	}
}

func TestRemoteSubscriptionRetriesTransactionPendingRefusal(t *testing.T) {
	t.Run("watch-group", func(t *testing.T) {
		refusals := &pendingSnapshotRefusals{limit: 3}
		service, executor := remoteSubscriptionServiceBehind(t, refusals.wrap)
		// One request per read, so every refusal reaches the subscription.
		service.Client.Retries = 0
		group := "20261204-pending-watch-group"
		first := subscriptionRemoteCard(t, executor, "pending-first", group)
		events, done := runRemotePendingSubscription(t, service, subscribeOptions{Watch: []string{group}, Refresh: 0.1, Heartbeat: 900, Follow: true})
		initial := nextRuntimeEvent(t, events, func(event groupEvent) bool { return event.Event == "snapshot" })
		if initial.Tasks[first.TaskID] != "backlog" || !initial.MembershipComplete {
			t.Fatalf("incomplete service snapshot: %+v", initial)
		}
		refusals.on()
		second := subscriptionRemoteCard(t, executor, "pending-second", group)
		changed := nextRuntimeEventWithin(t, events, 15*time.Second)
		if changed.Event != "membership-change" || !changed.MembershipComplete || changed.ReadStatus != "committed" || changed.Tasks[second.TaskID] != "backlog" {
			t.Fatalf("first event after the refusals: %+v", changed)
		}
		if refused := refusals.count(); refused != 3 {
			t.Fatalf("refused=%d", refused)
		}
		assertRunning(t, done)
	})
	t.Run("group-members", func(t *testing.T) {
		// The observer keeps the production client retries: the first read
		// spends all four attempts, the second succeeds on its third.
		refusals := &pendingSnapshotRefusals{limit: 6}
		service, executor := remoteSubscriptionServiceBehind(t, refusals.wrap)
		group := "20261204-pending-member-group"
		member := subscriptionRemoteCard(t, executor, "pending-member", group)
		events, done := runRemotePendingSubscription(t, service, subscribeOptions{Group: group, Members: []string{member.TaskID}, Refresh: 0.1, Heartbeat: 900, Follow: true})
		initial := nextRuntimeEvent(t, events, func(event groupEvent) bool { return event.Event == "snapshot" })
		if initial.Tasks[member.TaskID] != "backlog" {
			t.Fatalf("service snapshot: %+v", initial)
		}
		refusals.on()
		if _, err := executor.Move(t.Context(), "", member.TaskID, api.Move{State: "todo"}, nil); err != nil {
			t.Fatal(err)
		}
		changed := nextRuntimeEventWithin(t, events, 15*time.Second)
		if changed.Event != "state-change" || changed.ReadStatus != "committed" || !slices.ContainsFunc(changed.Changed, func(c changeEvent) bool {
			return c.TaskID == member.TaskID && c.From == "backlog" && c.To == "todo"
		}) {
			t.Fatalf("first event after the refusals: %+v", changed)
		}
		if refused := refusals.count(); refused != 6 {
			t.Fatalf("refused=%d", refused)
		}
		assertRunning(t, done)
	})
}

// runRemotePendingSubscription runs a service subscription until the test ends;
// only a cancellation may end it.
func runRemotePendingSubscription(t *testing.T, service *remote.Session, opts subscribeOptions) (runtimeEvents, <-chan error) {
	t.Helper()
	events := make(runtimeEvents, 64)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- subscribeContext(ctx, service.Location(""), opts, events, service) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("remote subscription did not join")
		}
	})
	return events, done
}

func assertRunning(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		t.Fatalf("subscription ended: %v", err)
	default:
	}
}
