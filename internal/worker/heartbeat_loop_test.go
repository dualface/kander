package worker

import (
	"context"
	"log/slog"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

func TestHeartbeatLoopKeepsBackoffAndBoundsHourOfFailures(t *testing.T) {
	h := newHarness(t)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	if _, err := config.Save(config.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	// No registrations are needed to test the heartbeat request itself.
	if err := remote.UpdateHostRecord(h.home, func(*remote.HostRecord) error { return nil }); err != nil {
		t.Fatal(err)
	}
	url := h.http.URL
	h.partition()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	logs := &recording{}
	o := h.workerOptions()
	o.Version = func() string { return "test" }
	o.HeartbeatWait = time.Second
	var waits []time.Duration
	start := h.now()
	o.After = func(d time.Duration) <-chan time.Time {
		waits = append(waits, d)
		h.advance(d)
		if h.now().Sub(start) >= time.Hour {
			cancel()
		}
		ch := make(chan time.Time, 1)
		ch <- h.now()
		return ch
	}
	host := &hostAgent{o: o, log: slog.New(logs), workerID: "test-worker"}
	host.wg.Add(1)
	host.heartbeats(ctx, url)
	if len(waits) < 5 || !slices.Equal(waits[:5], []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, time.Minute}) {
		t.Fatalf("heartbeat backoff changed: %v", waits)
	}
	if n := len(logs.find(slog.LevelWarn, "host heartbeat failed")); n != 1 {
		t.Fatalf("first heartbeat failure logs: %d", n)
	}
	if n := len(logs.find(slog.LevelWarn, "host heartbeat still failing")); n > 6 {
		t.Fatalf("hour summaries: %d", n)
	}
}
