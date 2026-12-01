package worker

import (
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

func TestForgetServerEndsWorkerRenewalsAndOutage(t *testing.T) {
	h := newHarness(t)
	t.Setenv(remote.EnvClientHome, h.home)
	h.claimed("forgotten")
	logs := &recording{}
	h.loop.o.Logger = slog.New(logs)
	var calls atomic.Int64
	client.SetDefaultTransport(countRenewalsTransport{calls: &calls})
	defer client.SetDefaultTransport(nil)
	h.partition()
	h.advance(15 * time.Second)
	h.pass(t.Context())
	if calls.Load() == 0 || len(h.loop.servers) == 0 {
		t.Fatal("fixture did not enter outage")
	}
	plan, err := remote.PlanServerForget(h.home, h.http.URL)
	if err != nil {
		t.Fatal(err)
	}
	plan.Execute(t.Context())
	if plan.Credentials.Removed != 1 || len(plan.Kept) != 0 {
		t.Fatalf("forget failed %+v", plan)
	}
	before := calls.Load()
	h.advance(time.Second)
	h.pass(t.Context())
	h.advance(time.Hour)
	h.pass(t.Context())
	if calls.Load() != before || len(h.loop.servers) != 0 || len(logs.find(slog.LevelWarn, "renewal server still unreachable")) != 0 {
		t.Fatal("removed server still renews or logs")
	}
}

func TestForgetServerCancelsHostHeartbeatAtRescan(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	if _, err := config.Save(config.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	// Exercise the actual supervisor and heartbeat loop. The long poll is held until its
	// context is cancelled by the next registration rescan, without a worker restart.
	started := make(chan struct{}, 1)
	cancelled := make(chan struct{}, 1)
	h := newHarnessWrapped(t, 0, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && r.URL.Path == "/api/v1/hosts/heartbeat" {
				io.Copy(io.Discard, r.Body)
				select {
				case started <- struct{}{}:
				default:
				}
				<-r.Context().Done()
				select {
				case cancelled <- struct{}{}:
				default:
				}
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	t.Setenv(remote.EnvClientHome, h.home)
	if _, err := remote.RegisterProject(h.home, h.http.URL, "test", t.TempDir(), h.now()); err != nil {
		t.Fatal(err)
	}
	h.loop.o.AcceptOrders = true
	h.loop.o.Version = func() string { return "dev" }
	h.loop.o.HeartbeatWait = time.Second
	h.loop.o.HostRescan = 20 * time.Millisecond
	stop := h.loop.startHostAgent(t.Context())
	defer stop()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("no heartbeat")
	}
	plan, err := remote.PlanServerForget(h.home, h.http.URL)
	if err != nil {
		t.Fatal(err)
	}
	plan.Execute(t.Context())
	if plan.HostRegistrations.Removed != 1 {
		t.Fatalf("registration not removed %+v", plan)
	}
	select {
	case <-cancelled:
	case <-time.After(10 * h.loop.o.HostRescan):
		t.Fatal("heartbeat not cancelled on rescan")
	}
	select {
	case <-started:
		t.Fatal("heartbeat restarted after forget")
	case <-time.After(2 * h.loop.o.HostRescan):
	}
}
