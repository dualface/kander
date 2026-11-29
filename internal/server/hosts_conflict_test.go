package server_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
)

// hostConflict returns the conflict the host list shows for the only host.
func hostConflict(t *testing.T, h *orderHost) string {
	t.Helper()
	list, err := h.c.Hosts(t.Context())
	if err != nil || len(list.Hosts) != 1 {
		t.Fatalf("hosts = %+v %v", list, err)
	}
	return list.Hosts[0].Conflict
}

// withWorker returns a copy of h that sends heartbeats under another worker ID.
func withWorker(h *orderHost, workerID string) *orderHost {
	other := *h
	other.hb.WorkerID = workerID
	return &other
}

// A restarted or upgraded worker gets a new worker ID; while the old one stays
// silent the new one only replaces it.
func TestHostHeartbeatReplacingWorkerIsNoConflict(t *testing.T) {
	f := newFixture(t)
	w1 := f.host("c-000000000001-hostb", "hostb")
	w1.beat()
	w2 := withWorker(w1, "w-restarted")
	for range 3 {
		f.clock.advance(20 * time.Second)
		if got := w2.beat().Host.Conflict; got != "" {
			t.Fatalf("heartbeat conflict = %q", got)
		}
		if got := hostConflict(t, w1); got != "" {
			t.Fatalf("listed conflict = %q", got)
		}
	}
}

// The conflict passes a full online window after the last conflicting heartbeat.
func TestHostConflictPassesAfterTheWindow(t *testing.T) {
	f := newFixture(t)
	w1 := f.host("c-000000000001-hostb", "hostb")
	w2 := withWorker(w1, "w-second")
	w1.beat()
	w2.beat()
	if got := w1.beat().Host.Conflict; got != api.ConflictClientID {
		t.Fatalf("conflict = %q", got)
	}
	// w1 keeps running alone; the conflict stays until the window has passed.
	f.clock.advance(api.HostOnlineWindow - time.Second)
	w1.beat()
	if got := hostConflict(t, w1); got != api.ConflictClientID {
		t.Fatalf("conflict before the window passed = %q", got)
	}
	f.clock.advance(time.Second)
	if got := hostConflict(t, w1); got != "" {
		t.Fatalf("conflict after the window = %q", got)
	}
}

// A replaced worker ID that returns only after the online window is no conflict.
func TestHostHeartbeatStaleWorkerReturnIsNoConflict(t *testing.T) {
	f := newFixture(t)
	w1 := f.host("c-000000000001-hostb", "hostb")
	w2 := withWorker(w1, "w-second")
	w1.beat()
	f.clock.advance(10 * time.Second)
	w2.beat()
	// w1's last heartbeat is now a full window old.
	f.clock.advance(api.HostOnlineWindow - 10*time.Second)
	if got := w1.beat().Host.Conflict; got != "" {
		t.Fatalf("conflict = %q", got)
	}
}

// The recent worker IDs survive a server restart, so a replaced worker that
// returns after the restart is still a conflict.
func TestHostConflictSurvivesRestart(t *testing.T) {
	f := newFixture(t)
	w1 := f.host("c-000000000001-hostb", "hostb")
	w1.beat()
	withWorker(w1, "w-second").beat()

	dir, clock := f.dir, f.clock
	f.stop()
	f = start(t, dir, clock)
	f.clock.advance(5 * time.Second)
	again := f.host("c-000000000001-hostb", "hostb")
	if got := again.beat().Host.Conflict; got != api.ConflictClientID {
		t.Fatalf("conflict after restart = %q", got)
	}
}

// A hosts.json an older server wrote has no recent worker IDs; it loads, and a
// new worker ID after it only replaces the recorded one.
func TestHostHeartbeatLoadsOldHostsFile(t *testing.T) {
	f := newFixture(t)
	w1 := f.host("c-000000000001-hostb", "hostb")
	w1.beat()
	dir, clock := f.dir, f.clock
	f.stop()

	path := filepath.Join(dir, "hosts.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var reg struct {
		Hosts []map[string]json.RawMessage `json:"hosts"`
	}
	if err := json.Unmarshal(data, &reg); err != nil || len(reg.Hosts) != 1 {
		t.Fatalf("hosts.json = %s %v", data, err)
	}
	if _, ok := reg.Hosts[0]["recent_workers"]; !ok {
		t.Fatalf("hosts.json has no recent worker IDs: %s", data)
	}
	delete(reg.Hosts[0], "recent_workers")
	if data, err = json.Marshal(reg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	f = start(t, dir, clock)
	f.clock.advance(5 * time.Second)
	again := f.host("c-000000000001-hostb", "hostb")
	if got := hostConflict(t, again); got != "" {
		t.Fatalf("conflict after loading = %q", got)
	}
	if got := withWorker(again, "w-upgraded").beat().Host.Conflict; got != "" {
		t.Fatalf("conflict of a new worker ID = %q", got)
	}
}
