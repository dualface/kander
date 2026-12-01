package worker

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/remote"
)

func assertLeasesKept(t *testing.T, h *harness) {
	t.Helper()
	for _, c := range mustCredentials(t, h.home) {
		if c.Lost {
			t.Fatal("transport failure marked lease lost")
		}
	}
	if len(h.stoppedPIDs()) != 0 {
		t.Fatal("transport failure stopped agent")
	}
}

// Long partitions use one probe, bounded requests and bounded warnings, then
// renew all original generations within the next probe and renewal interval.
func TestRenewalHourPartitionBackoffAndRecovery(t *testing.T) {
	h := newHarness(t)
	logs := &recording{}
	h.loop.o.Logger = slog.New(logs)
	for i := range 3 {
		h.claimed(fmt.Sprintf("hour-%d", i))
	}
	originals := mustCredentials(t, h.home)
	var calls atomic.Int64
	client.SetDefaultTransport(countRenewalsTransport{calls: &calls})
	t.Cleanup(func() { client.SetDefaultTransport(nil) })
	heal := h.partition()
	h.advance(15 * time.Second)
	start := h.now()
	attempts := 0
	var lastAttempt time.Time
	var gaps []time.Duration
	for elapsed := time.Duration(0); elapsed <= time.Hour; elapsed += time.Second {
		h.loop.renewRound(t.Context())
		s := h.loop.servers[h.http.URL]
		if s == nil {
			t.Fatal("all transport failures did not enter outage")
		}
		actual := int(calls.Load())
		if actual > attempts {
			if attempts > 0 && actual-attempts != 1 {
				t.Fatal("more than one failed credential probed")
			}
			if !lastAttempt.IsZero() {
				gaps = append(gaps, h.now().Sub(lastAttempt))
			}
			lastAttempt = h.now()
			attempts = actual
		}
		if elapsed == 60*time.Second && attempts < 5 {
			t.Fatalf("short outage weakened renewal pace: %d", attempts)
		}
		assertLeasesKept(t, h)
		h.advance(time.Second)
	}
	if attempts > 30 {
		t.Fatalf("hour used %d requests", attempts)
	}
	for _, gap := range []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 5 * time.Minute} {
		found := false
		for _, got := range gaps {
			if got == gap {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing backoff gap %v in %v", gap, gaps)
		}
	}
	warn := len(logs.find(slog.LevelWarn, "renewal server unreachable; renewals back off")) + len(logs.find(slog.LevelWarn, "renewal server still unreachable"))
	if warn > 7 || len(logs.find(slog.LevelWarn, "renewal failed; retrying")) != 0 {
		t.Fatalf("outage warnings: %d", warn)
	}
	heal()
	recovered := h.now()
	// No new credential answers during this recovery: only a scheduled
	// probe can end the outage and release the other original generations.
	for elapsed := time.Duration(0); elapsed <= 5*time.Minute+15*time.Second; elapsed += time.Second {
		h.loop.renewRound(t.Context())
		h.advance(time.Second)
	}
	for _, c := range mustCredentials(t, h.home) {
		if c.RenewedAt.Before(recovered) {
			t.Fatalf("credential failed to recover after %v", h.now().Sub(start))
		}
		for _, old := range originals {
			if keyOf(old) == keyOf(c) && old.Generation != c.Generation {
				t.Fatal("recovery changed generation")
			}
		}
	}
	if len(h.loop.servers) != 0 || len(logs.find(slog.LevelInfo, "renewal server answers again")) != 1 {
		t.Fatal("outage did not end once")
	}
	assertLeasesKept(t, h)
}

func TestRenewalRoundWithAnyAnswerStaysReachable(t *testing.T) {
	var broken atomic.Bool
	h := newHarnessWrapped(t, 0, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if broken.Load() && strings.Contains(r.URL.Path, "partial-broken") {
				conn, _, err := w.(http.Hijacker).Hijack()
				if err == nil {
					conn.Close()
				}
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	h.claimed("partial-broken")
	h.claimed("partial-good")
	logs := &recording{}
	h.loop.o.Logger = slog.New(logs)
	broken.Store(true)
	h.advance(15 * time.Second)
	h.loop.renewRound(t.Context())
	if len(h.loop.servers) != 0 {
		t.Fatal("mixed round entered outage")
	}
	if len(logs.find(slog.LevelWarn, "renewal failed; retrying")) != 1 {
		t.Fatal("partial transport failure needs credential warning")
	}
	assertLeasesKept(t, h)
}

// A server response releases the gate before a slower peer call finishes.
func TestRenewalAnswerImmediatelyEndsExistingOutage(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("answer")
	h.loop.recordRenewalResults(h.now(), []remote.Credential{c}, []renewalResult{{credential: c, kind: renewalTransport, err: errors.New("partition")}})
	if len(h.loop.servers) != 1 {
		t.Fatal("no outage")
	}
	h.loop.renewOne(t.Context(), c)
	if len(h.loop.servers) != 0 {
		t.Fatal("answer did not immediately remove outage")
	}
}

func TestRenewalOutageEndsWhenCredentialsDeleted(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("deleted")
	logs := &recording{}
	h.loop.o.Logger = slog.New(logs)
	h.partition()
	h.advance(15 * time.Second)
	h.pass(t.Context())
	if err := remote.RemoveCredential(h.home, c); err != nil {
		t.Fatal(err)
	}
	h.pass(t.Context())
	if len(h.loop.servers) != 0 || len(logs.find(slog.LevelInfo, "renewal outage ended: no credentials left")) != 1 {
		t.Fatal("deleted credentials kept outage")
	}
	h.advance(time.Hour)
	h.pass(t.Context())
	if len(logs.find(slog.LevelWarn, "renewal server still unreachable")) != 0 {
		t.Fatal("removed server kept summaries")
	}
}

func TestRenewalOutagePairedLogs(t *testing.T) {
	for _, longMuted := range []bool{false, true} {
		t.Run(fmt.Sprint(longMuted), func(t *testing.T) {
			h := newHarness(t)
			_, c := h.claimed("episodes")
			logs := &recording{}
			h.loop.o.Logger = slog.New(logs)
			fail := func() {
				h.loop.recordRenewalResults(h.now(), []remote.Credential{c}, []renewalResult{{credential: c, kind: renewalTransport, err: errors.New("partition")}})
			}
			fail()
			h.advance(time.Minute)
			h.loop.serverAnswered(c.ServerURL, h.now())
			if longMuted {
				fail()
				h.advance(api.DefaultTTL)
				fail()
				starts := logs.find(slog.LevelWarn, "renewal server unreachable; renewals back off")
				if len(starts) != 2 {
					t.Fatal("muted long episode got no late start")
				}
				if late, ok := attr(starts[1], "late"); !ok || !late.Bool() {
					t.Fatal("missing late marker")
				}
			} else {
				h.advance(9*time.Minute + 30*time.Second)
				fail()
				h.advance(12 * time.Second)
			}
			h.loop.serverAnswered(c.ServerURL, h.now())
			if len(logs.find(slog.LevelInfo, "renewal server answers again")) != 2 {
				t.Fatal("start/recovery logs not paired")
			}
			h.advance(time.Hour)
			h.loop.recordRenewalResults(h.now(), []remote.Credential{c}, nil)
			if len(logs.find(slog.LevelWarn, "renewal server still unreachable")) != 0 {
				t.Fatal("summary after recovery")
			}
		})
	}
}

func TestCredentialFailuresKeepPaceAndSummarize(t *testing.T) {
	for _, mode := range []string{"active", "lapsed", "not_ready", "502", "504", "malformed"} {
		t.Run(mode, func(t *testing.T) {
			var failing atomic.Bool
			var attempts atomic.Int64
			h := newHarnessWrapped(t, 0, func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if _, ok := isRenewal(r); ok && failing.Load() {
						attempts.Add(1)
						switch mode {
						case "active", "lapsed":
							w.Header().Set("Content-Type", "application/json")
							w.WriteHeader(http.StatusConflict)
							fmt.Fprint(w, `{"code":"lease_invalid","message":"refused"}`)
						case "malformed":
							fmt.Fprint(w, `{"bad`)
						default:
							status := http.StatusServiceUnavailable
							if mode == "502" {
								status = 502
							}
							if mode == "504" {
								status = 504
							}
							w.WriteHeader(status)
							fmt.Fprint(w, `{"code":"not_ready","message":"wait"}`)
						}
						return
					}
					next.ServeHTTP(w, r)
				})
			})
			h.claimed("retry-" + strings.ReplaceAll(mode, "_", "-"))
			if mode == "lapsed" {
				h.advance(2 * time.Minute)
			}
			failing.Store(true)
			logs := &recording{}
			h.loop.o.Logger = slog.New(logs)
			for range 41 {
				h.advance(15 * time.Second)
				h.loop.renewRound(t.Context())
			}
			if attempts.Load() != 41 {
				t.Fatalf("retry pace changed: %d", attempts.Load())
			}
			if len(h.loop.servers) != 0 {
				t.Fatal("HTTP response counted as unreachable")
			}
			warn := len(logs.find(slog.LevelWarn, "renewal failed; retrying")) + len(logs.find(slog.LevelWarn, "renewal still failing"))
			if warn != 2 {
				t.Fatalf("ten minute warnings: %d", warn)
			}
			failing.Store(false)
			h.advance(15 * time.Second)
			h.pass(t.Context())
			if len(logs.find(slog.LevelInfo, "renewal confirmed again")) != 1 {
				t.Fatal("confirmation missing")
			}
			assertLeasesKept(t, h)
		})
	}
}

// The same classifier is used by the real heartbeat loop, with no sleeps in
// this test: one hour of transport failures produces only bounded summaries.
func TestHeartbeatFailureTransitionsAndSummary(t *testing.T) {
	logs := &recording{}
	log := slog.New(logs)
	var f heartbeatFailures
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	err := &client.TransportError{Err: errors.New("partition")}
	for elapsed := time.Duration(0); elapsed <= time.Hour; elapsed += time.Minute {
		f.record(log, now.Add(elapsed), err, time.Minute, 0)
	}
	if n := len(logs.find(slog.LevelWarn, "host heartbeat failed")) + len(logs.find(slog.LevelWarn, "host heartbeat still failing")); n > 7 {
		t.Fatalf("heartbeat warnings %d", n)
	}
	f.record(log, now.Add(time.Hour), &api.Error{Code: api.CodeNotReady}, time.Minute, 0)
	f.record(log, now.Add(time.Hour), &api.Error{Code: api.CodeHostNameConflict}, time.Minute, 0)
	conflicts := logs.find(slog.LevelError, "host heartbeat failed")
	hint, ok := attr(conflicts[0], "hint")
	if !ok || hint.String() != "set host.name in config.json" {
		t.Fatal("host conflict lost its repair hint")
	}

	f.record(log, now.Add(time.Hour), errors.New("local read"), time.Minute, 0)
	f.record(log, now.Add(time.Hour), nil, 0, 0)
	if len(logs.find(slog.LevelWarn, "host heartbeat failed")) != 3 || len(logs.find(slog.LevelError, "host heartbeat failed")) != 1 || len(logs.find(slog.LevelInfo, "host heartbeat restored")) != 1 {
		t.Fatal("heartbeat transitions missing")
	}
}

// countRenewalsTransport counts actual outgoing requests independently of
// the worker's outage counters and still uses the real HTTP transport.
type countRenewalsTransport struct{ calls *atomic.Int64 }

func (c countRenewalsTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if _, ok := isRenewal(r); ok {
		c.calls.Add(1)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func TestNewFailedCredentialDoesNotMoveExistingProbeTime(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("probe-time")
	h.partition()
	h.advance(15 * time.Second)
	h.loop.renewRound(t.Context())
	h.advance(api.DefaultTTL)
	h.loop.renewRound(t.Context())
	s := h.loop.servers[c.ServerURL]
	next, step, attempts := s.nextAttempt, s.step, s.attempts
	fresh := c
	fresh.ExecutionID = "new-during-outage"
	if err := remote.WriteCredential(h.home, fresh); err != nil {
		t.Fatal(err)
	}
	h.advance(time.Second)
	h.loop.renewRound(t.Context())
	s = h.loop.servers[c.ServerURL]
	if s.attempts != attempts+1 || s.step != step || !s.nextAttempt.Equal(next) {
		t.Fatal("new failed credential changed existing probe schedule")
	}
	if _, ok := h.loop.disconnected[keyOf(fresh)]; !ok {
		t.Fatal("new credential was gated before its first failure")
	}
	assertLeasesKept(t, h)
}

// A fresh credential can establish recovery before the next scheduled probe.
// This is separate from recovery driven only by the original credentials.
func TestNewCredentialRenewsBeforePendingOutageProbe(t *testing.T) {
	h := newHarness(t)
	for i := range 3 {
		h.claimed(fmt.Sprintf("fresh-%d", i))
	}
	heal := h.partition()
	for range 3600 {
		h.advance(time.Second)
		h.loop.renewRound(t.Context())
	}
	for h.loop.servers[h.http.URL].nextAttempt.Sub(h.now()) <= 15*time.Second {
		h.advance(time.Second)
		h.loop.renewRound(t.Context())
	}
	next := h.loop.servers[h.http.URL].nextAttempt
	heal()
	_, fresh := h.claimed("recovered-new")
	h.advance(15 * time.Second)
	h.loop.renewRound(t.Context())
	if !h.now().Before(next) {
		t.Fatal("fixture did not precede the probe")
	}
	found := false
	for _, c := range mustCredentials(t, h.home) {
		if keyOf(c) == keyOf(fresh) {
			found = true
			if !c.RenewedAt.Equal(h.now()) || c.Generation != fresh.Generation {
				t.Fatal("fresh credential did not renew at first due tick")
			}
		}
	}
	if !found || len(h.loop.servers) != 0 {
		t.Fatal("fresh answer did not establish recovery")
	}
	assertLeasesKept(t, h)
}
