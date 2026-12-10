package server

import (
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/statemachine/hostregistry"
)

func TestHostHeartbeatRefinesKernel(t *testing.T) {
	at := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	s, h := openTest(t, t.TempDir(), func() time.Time { return at })
	defer func() { h.Close(); s.Close() }()

	stepBeat := func(hb api.HostHeartbeat, wantTriggered bool) api.Host {
		t.Helper()
		beforeRec, foundBefore := s.hostByClient(hb.ClientID)
		beforeState := projectHostRecord(beforeRec, foundBefore)
		recent := recentWorkers(beforeRec, foundBefore, at)
		_, inPruned := recent[hb.WorkerID]
		sameWorker := foundBefore && beforeRec.WorkerID == hb.WorkerID
		prunedCount := min(uint64(len(recent)), uint64(maxRecentWorkers))

		expectedStaged, ok := hostregistry.Step(beforeState, hostregistry.BeginHeartbeat{
			NameUsedByOther: false,
			SameWorker:      sameWorker,
			InPrunedRecent:  inPruned,
			PrunedCount:     prunedCount,
		}, hostRegistryParams)
		if !ok {
			t.Fatalf("kernel unexpectedly refused valid heartbeat %+v", hb)
		}
		if got := hostregistry.IsConflictTriggered(expectedStaged, hostRegistryParams); got != wantTriggered {
			t.Fatalf("conflict triggered = %v, want %v", got, wantTriggered)
		}
		expectedCommitted, ok := hostregistry.Step(expectedStaged, hostregistry.CommitWrite{}, hostRegistryParams)
		if !ok {
			t.Fatal("kernel unexpectedly refused commitWrite")
		}

		view, err := s.recordHeartbeat(hb)
		if err != nil {
			t.Fatalf("recordHeartbeat(%+v): %v", hb, err)
		}
		afterRec, foundAfter := s.hostByClient(hb.ClientID)
		if !foundAfter {
			t.Fatalf("host %s missing after accepted heartbeat", hb.ClientID)
		}
		if got := projectHostRecord(afterRec, foundAfter); got != expectedCommitted {
			t.Fatalf("projected state = %+v, want %+v", got, expectedCommitted)
		}
		return view
	}

	const clientA = "c-000000000001-alpha"
	const clientB = "c-000000000002-beta"

	// 1. First registration does not trigger a conflict.
	v := stepBeat(api.HostHeartbeat{ClientID: clientA, Name: "alpha", WorkerID: "w-1", Version: "test"}, false)
	if !v.Online || v.Conflict != "" {
		t.Fatalf("first view = %+v", v)
	}

	// 2. Same worker re-heartbeating does not trigger a conflict.
	at = at.Add(10 * time.Second)
	v = stepBeat(api.HostHeartbeat{ClientID: clientA, Name: "alpha", WorkerID: "w-1", Version: "test"}, false)
	if !v.Online || v.Conflict != "" {
		t.Fatalf("same-worker view = %+v", v)
	}

	// 3. New worker replacing w-1 does not trigger a conflict.
	at = at.Add(10 * time.Second)
	v = stepBeat(api.HostHeartbeat{ClientID: clientA, Name: "alpha", WorkerID: "w-2", Version: "test"}, false)
	if !v.Online || v.Conflict != "" {
		t.Fatalf("replacement view = %+v", v)
	}

	// 4. Another client claiming the same host name is refused without mutating state.
	beforeAlpha, okAlpha := s.hostByClient(clientA)
	if !okAlpha {
		t.Fatal("clientA missing")
	}
	beforeBetaState := projectHostRecord(hostRecord{}, false)
	if next, ok := hostregistry.Step(beforeBetaState, hostregistry.BeginHeartbeat{NameUsedByOther: true}, hostRegistryParams); ok || next != beforeBetaState {
		t.Fatalf("kernel accepted hostname conflict: %+v %v", next, ok)
	}
	if _, err := s.recordHeartbeat(api.HostHeartbeat{ClientID: clientB, Name: "alpha", WorkerID: "w-b1", Version: "test"}); !api.IsCode(err, api.CodeHostNameConflict) {
		t.Fatalf("expected CodeHostNameConflict, got %v", err)
	}
	if _, exists := s.hostByClient(clientB); exists {
		t.Fatal("conflicting clientB was registered")
	}
	afterAlpha, _ := s.hostByClient(clientA)
	if projectHostRecord(afterAlpha, true) != projectHostRecord(beforeAlpha, true) {
		t.Fatal("hostname conflict mutated existing host")
	}

	// 5. Replaced worker w-1 sending again within the online window triggers client_id_conflict.
	at = at.Add(5 * time.Second)
	v = stepBeat(api.HostHeartbeat{ClientID: clientA, Name: "alpha", WorkerID: "w-1", Version: "test"}, true)
	if !v.Online || v.Conflict != api.ConflictClientID {
		t.Fatalf("conflict view = %+v", v)
	}

	// 6. After a full HostOnlineWindow, w-2 returning is outside the pruned set: no new conflict, old conflict expired in view.
	at = at.Add(api.HostOnlineWindow)
	v = stepBeat(api.HostHeartbeat{ClientID: clientA, Name: "alpha", WorkerID: "w-2", Version: "test"}, false)
	if !v.Online || v.Conflict != "" {
		t.Fatalf("stale-return view = %+v", v)
	}

	// 7. Same client renaming to a free hostname frees the old hostname for clientB.
	at = at.Add(time.Second)
	stepBeat(api.HostHeartbeat{ClientID: clientA, Name: "alpha-renamed", WorkerID: "w-2", Version: "test"}, false)
	stepBeat(api.HostHeartbeat{ClientID: clientB, Name: "alpha", WorkerID: "w-b1", Version: "test"}, false)
}

func TestRecordHeartbeatWriteFailureRollsBackExactly(t *testing.T) {
	errWrite := errors.New("injected hosts.json write failure")

	t.Run("new_host_deleted", func(t *testing.T) {
		at := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
		s, h := openTest(t, t.TempDir(), func() time.Time { return at })
		defer func() { h.Close(); s.Close() }()

		const clientID = "c-000000000001-new"
		before := projectHostRecord(hostRecord{}, false)
		staged, ok := hostregistry.Step(before, hostregistry.BeginHeartbeat{}, hostRegistryParams)
		if !ok {
			t.Fatal("kernel refused initial heartbeat")
		}
		rolled, ok := hostregistry.Step(staged, hostregistry.RollbackWrite{}, hostRegistryParams)
		if !ok || rolled != before || hostregistry.IsRegistered(rolled, hostRegistryParams) {
			t.Fatalf("kernel rollback = %+v %v, want %+v", rolled, ok, before)
		}

		s.hosts.writeFault = func() error { return errWrite }
		_, err := s.recordHeartbeat(api.HostHeartbeat{ClientID: clientID, Name: "new-host", WorkerID: "w-1", Version: "test"})
		if !errors.Is(err, errWrite) {
			t.Fatalf("got err = %v, want %v", err, errWrite)
		}
		if rec, found := s.hostByClient(clientID); found {
			t.Fatalf("new host remained after write failure: %+v", rec)
		}
		if len(s.hostList().Hosts) != 0 {
			t.Fatalf("host list not empty after failed first registration: %+v", s.hostList())
		}
	})

	t.Run("existing_host_restored_without_mutating_recent", func(t *testing.T) {
		at := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
		s, h := openTest(t, t.TempDir(), func() time.Time { return at })
		defer func() { h.Close(); s.Close() }()

		const clientID = "c-000000000001-existing"
		if _, err := s.recordHeartbeat(api.HostHeartbeat{ClientID: clientID, Name: "existing", WorkerID: "w-1", Version: "test"}); err != nil {
			t.Fatal(err)
		}
		at = at.Add(5 * time.Second)
		if _, err := s.recordHeartbeat(api.HostHeartbeat{ClientID: clientID, Name: "existing", WorkerID: "w-2", Version: "test"}); err != nil {
			t.Fatal(err)
		}

		previous, found := s.hostByClient(clientID)
		if !found {
			t.Fatal("existing host missing")
		}
		snapshotRecent := maps.Clone(previous.RecentWorkers)
		beforeState := projectHostRecord(previous, true)

		s.hosts.writeFault = func() error { return errWrite }

		// Conflicting heartbeat fails to persist and must restore the exact prior record and map.
		at = at.Add(5 * time.Second)
		_, err := s.recordHeartbeat(api.HostHeartbeat{ClientID: clientID, Name: "renamed", WorkerID: "w-1", Version: "v2"})
		if !errors.Is(err, errWrite) {
			t.Fatalf("got err = %v, want %v", err, errWrite)
		}

		after, found := s.hostByClient(clientID)
		if !found {
			t.Fatal("existing host vanished after rollback")
		}
		if projectHostRecord(after, true) != beforeState {
			t.Fatalf("projected state after rollback = %+v, want %+v", projectHostRecord(after, true), beforeState)
		}
		if after.Name != previous.Name || after.WorkerID != previous.WorkerID || after.Version != previous.Version {
			t.Fatalf("record fields mutated after rollback: got %+v, want %+v", after.HostHeartbeat, previous.HostHeartbeat)
		}
		if !after.LastHeartbeat.Equal(previous.LastHeartbeat) || !after.ConflictAt.Equal(previous.ConflictAt) {
			t.Fatalf("timestamps mutated after rollback: got (%v, %v), want (%v, %v)", after.LastHeartbeat, after.ConflictAt, previous.LastHeartbeat, previous.ConflictAt)
		}
		if !maps.Equal(after.RecentWorkers, snapshotRecent) {
			t.Fatalf("RecentWorkers mutated in place: got %v, want %v", after.RecentWorkers, snapshotRecent)
		}
	})
}

func TestHostOnlineWindowExactBoundary(t *testing.T) {
	base := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	rec := hostRecord{
		HostHeartbeat: api.HostHeartbeat{ClientID: "c-000000000001-bound", Name: "bound", WorkerID: "w-1", Version: "test"},
		LastHeartbeat: base,
		ConflictAt:    base,
		RecentWorkers: map[string]time.Time{"w-1": base},
	}

	// Strictly below HostOnlineWindow: online, conflict visible, entry retained.
	justBefore := base.Add(api.HostOnlineWindow - time.Nanosecond)
	viewBefore := hostView(rec, justBefore)
	if !viewBefore.Online || viewBefore.Conflict != api.ConflictClientID {
		t.Fatalf("at window-1ns: view = %+v", viewBefore)
	}
	if recent := recentWorkers(rec, true, justBefore); len(recent) != 1 {
		t.Fatalf("at window-1ns: recentWorkers = %v, want 1 entry", recent)
	}

	// At exact HostOnlineWindow: offline, conflict cleared, entry pruned.
	atBoundary := base.Add(api.HostOnlineWindow)
	viewAt := hostView(rec, atBoundary)
	if viewAt.Online || viewAt.Conflict != "" {
		t.Fatalf("at exact window: view = %+v", viewAt)
	}
	if recent := recentWorkers(rec, true, atBoundary); len(recent) != 0 {
		t.Fatalf("at exact window: recentWorkers = %v, want empty", recent)
	}

	// Online host whose conflict timestamp hits the exact window boundary.
	freshBeat := hostRecord{
		HostHeartbeat: rec.HostHeartbeat,
		LastHeartbeat: atBoundary.Add(-time.Second),
		ConflictAt:    base,
	}
	if v := hostView(freshBeat, justBefore); !v.Online || v.Conflict != api.ConflictClientID {
		t.Fatalf("online with conflict at window-1ns: view = %+v", v)
	}
	if v := hostView(freshBeat, atBoundary); !v.Online || v.Conflict != "" {
		t.Fatalf("online with conflict at exact window: view = %+v", v)
	}
}

func TestCapRecentWorkersSameTimestampDeterministicEviction(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Second)

	// Twelve equal-timestamp IDs plus two older IDs; eviction must drop both
	// older IDs first and then the lexicographically smallest t1 IDs.
	t1IDs := []string{
		"w-m", "w-a", "w-z", "w-b", "w-k", "w-c",
		"w-j", "w-d", "w-y", "w-e", "w-x", "w-f",
	}
	sortedT1 := slices.Clone(t1IDs)
	slices.Sort(sortedT1)
	wantKept := sortedT1[len(sortedT1)-maxRecentWorkers:]

	for round := range 32 {
		recent := map[string]time.Time{
			"w-older-b": t0,
			"w-older-a": t0,
		}
		for _, id := range t1IDs {
			recent[id] = t1
		}
		capped := capRecentWorkers(recent, maxRecentWorkers)
		got := slices.Sorted(maps.Keys(capped))
		if !slices.Equal(got, wantKept) {
			t.Fatalf("round %d: kept = %v, want %v", round, got, wantKept)
		}
	}

	// Check evictWorkerBefore agrees with the strict total order on equal and unequal timestamps.
	if !evictWorkerBefore(t0, "w-z", t1, "w-a") {
		t.Fatal("earlier timestamp must evict before later timestamp regardless of ID")
	}
	if evictWorkerBefore(t1, "w-a", t0, "w-z") {
		t.Fatal("later timestamp must not evict before earlier timestamp")
	}
	if !evictWorkerBefore(t1, "w-a", t1, "w-b") || evictWorkerBefore(t1, "w-b", t1, "w-a") {
		t.Fatal("equal timestamps must break ties strictly by ascending worker ID")
	}
	if evictWorkerBefore(t1, "w-a", t1, "w-a") {
		t.Fatal("evictWorkerBefore must be irreflexive")
	}
}

func TestHostRegistryKernelNegativeControls(t *testing.T) {
	idle := hostregistry.Initial(hostRegistryParams)

	// Hostname conflict is always refused and leaves state unchanged.
	if next, ok := hostregistry.Step(idle, hostregistry.BeginHeartbeat{NameUsedByOther: true}, hostRegistryParams); ok || next != idle {
		t.Fatalf("name conflict accepted: %+v %v", next, ok)
	}

	// Unregistered host cannot claim sameWorker, inPrunedRecent, or non-zero prunedCount.
	for _, ev := range []hostregistry.BeginHeartbeat{
		{SameWorker: true},
		{InPrunedRecent: true, PrunedCount: 1},
		{PrunedCount: 1},
	} {
		if next, ok := hostregistry.Step(idle, ev, hostRegistryParams); ok || next != idle {
			t.Fatalf("unregistered invalid begin %+v accepted: %+v %v", ev, next, ok)
		}
	}

	// Commit and rollback are refused while idle.
	if _, ok := hostregistry.Step(idle, hostregistry.CommitWrite{}, hostRegistryParams); ok {
		t.Fatal("commitWrite accepted in idle phase")
	}
	if _, ok := hostregistry.Step(idle, hostregistry.RollbackWrite{}, hostRegistryParams); ok {
		t.Fatal("rollbackWrite accepted in idle phase")
	}

	// Registered host with inPrunedRecent=true and prunedCount=0 is refused when MaxRecent > 0.
	registered := hostregistry.State{Phase: hostregistry.PhaseIdle, Found: true, RecentCount: 1}
	if next, ok := hostregistry.Step(registered, hostregistry.BeginHeartbeat{InPrunedRecent: true, PrunedCount: 0}, hostRegistryParams); ok || next != registered {
		t.Fatalf("impossible inPrunedRecent with prunedCount=0 accepted: %+v %v", next, ok)
	}

	// Same worker or worker absent from pruned recent set never triggers a conflict.
	for _, ev := range []hostregistry.BeginHeartbeat{
		{SameWorker: true, InPrunedRecent: true, PrunedCount: 1},
		{SameWorker: false, InPrunedRecent: false, PrunedCount: 1},
	} {
		staged, ok := hostregistry.Step(registered, ev, hostRegistryParams)
		if !ok {
			t.Fatalf("valid heartbeat %+v refused", ev)
		}
		if hostregistry.IsConflictTriggered(staged, hostRegistryParams) {
			t.Fatalf("non-conflict heartbeat %+v triggered conflict", ev)
		}
		// Nested beginHeartbeat while pendingWrite is refused.
		if _, ok := hostregistry.Step(staged, hostregistry.BeginHeartbeat{}, hostRegistryParams); ok {
			t.Fatal("nested beginHeartbeat accepted in pendingWrite phase")
		}
	}

	// PruneEntry strictly enforces elapsed < HostOnlineWindow.
	if _, keep := hostregistry.Step(idle, hostregistry.PruneEntry{ElapsedLtWindow: false}, hostRegistryParams); keep {
		t.Fatal("pruneEntry kept expired entry")
	}
	if _, keep := hostregistry.Step(idle, hostregistry.PruneEntry{ElapsedLtWindow: true}, hostRegistryParams); !keep {
		t.Fatal("pruneEntry dropped live entry")
	}

	// EvictOrder rejects equal-ID and greater-timestamp pairs.
	if _, before := hostregistry.Step(idle, hostregistry.EvictOrder{TimeCmp: hostregistry.TimeOrderEq, IdLt: false}, hostRegistryParams); before {
		t.Fatal("evictOrder accepted eq with idLt=false")
	}
	if _, before := hostregistry.Step(idle, hostregistry.EvictOrder{TimeCmp: hostregistry.TimeOrderGt, IdLt: true}, hostRegistryParams); before {
		t.Fatal("evictOrder accepted gt")
	}
}

func TestHostHeartbeatCapacityEvictionRefinesKernel(t *testing.T) {
	at := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	s, h := openTest(t, t.TempDir(), func() time.Time { return at })
	defer func() { h.Close(); s.Close() }()

	const clientID = "c-000000000009-cap"
	// Send 10 distinct workers within HostOnlineWindow through real recordHeartbeat:
	// the first three share t0 so the 9th and 10th heartbeats exercise both
	// capacity eviction and same-timestamp lexicographical tie-breaking on disk.
	steps := []struct {
		workerID string
		advance  time.Duration
		wantKept []string
	}{
		{"w-b", 0, []string{"w-b"}},
		{"w-a", 0, []string{"w-a", "w-b"}},
		{"w-c", 0, []string{"w-a", "w-b", "w-c"}},
		{"w-04", time.Second, []string{"w-04", "w-a", "w-b", "w-c"}},
		{"w-05", time.Second, []string{"w-04", "w-05", "w-a", "w-b", "w-c"}},
		{"w-06", time.Second, []string{"w-04", "w-05", "w-06", "w-a", "w-b", "w-c"}},
		{"w-07", time.Second, []string{"w-04", "w-05", "w-06", "w-07", "w-a", "w-b", "w-c"}},
		{"w-08", time.Second, []string{"w-04", "w-05", "w-06", "w-07", "w-08", "w-a", "w-b", "w-c"}},
		// 9th worker crosses maxRecentWorkers=8: evicts smallest t0 worker "w-a".
		{"w-09", time.Second, []string{"w-04", "w-05", "w-06", "w-07", "w-08", "w-09", "w-b", "w-c"}},
		// 10th worker crosses maxRecentWorkers=8 again: evicts next smallest t0 worker "w-b".
		{"w-10", time.Second, []string{"w-04", "w-05", "w-06", "w-07", "w-08", "w-09", "w-10", "w-c"}},
	}

	for i, tc := range steps {
		at = at.Add(tc.advance)
		beforeRec, foundBefore := s.hostByClient(clientID)
		beforeState := projectHostRecord(beforeRec, foundBefore)
		recent := recentWorkers(beforeRec, foundBefore, at)
		_, inPruned := recent[tc.workerID]
		sameWorker := foundBefore && beforeRec.WorkerID == tc.workerID

		staged, ok := hostregistry.Step(beforeState, hostregistry.BeginHeartbeat{
			SameWorker:     sameWorker,
			InPrunedRecent: inPruned,
			PrunedCount:    uint64(len(recent)),
		}, hostRegistryParams)
		if !ok {
			t.Fatalf("step %d (%s): kernel refused heartbeat", i+1, tc.workerID)
		}
		committed, ok := hostregistry.Step(staged, hostregistry.CommitWrite{}, hostRegistryParams)
		if !ok {
			t.Fatalf("step %d (%s): kernel refused commitWrite", i+1, tc.workerID)
		}

		if _, err := s.recordHeartbeat(api.HostHeartbeat{
			ClientID: clientID, Name: "cap-host", WorkerID: tc.workerID, Version: "test",
		}); err != nil {
			t.Fatalf("step %d (%s): recordHeartbeat failed: %v", i+1, tc.workerID, err)
		}
		afterRec, foundAfter := s.hostByClient(clientID)
		if !foundAfter {
			t.Fatalf("step %d (%s): host missing", i+1, tc.workerID)
		}
		if got := projectHostRecord(afterRec, true); got != committed {
			t.Fatalf("step %d (%s): projected state = %+v, want %+v", i+1, tc.workerID, got, committed)
		}
		if got := slices.Sorted(maps.Keys(afterRec.RecentWorkers)); !slices.Equal(got, tc.wantKept) {
			t.Fatalf("step %d (%s): stored recent workers = %v, want %v", i+1, tc.workerID, got, tc.wantKept)
		}
	}

	// Negative control: projectHostRecord must not clamp an overflowed map, so
	// any persistence regression that stores 9 entries diverges from maxRecentWorkers.
	overflow := hostRecord{
		HostHeartbeat: api.HostHeartbeat{ClientID: clientID, Name: "cap-host", WorkerID: "w-10", Version: "test"},
		LastHeartbeat: at,
		RecentWorkers: map[string]time.Time{
			"w-1": at, "w-2": at, "w-3": at, "w-4": at, "w-5": at,
			"w-6": at, "w-7": at, "w-8": at, "w-9": at,
		},
	}
	if got := projectHostRecord(overflow, true).RecentCount; got != maxRecentWorkers+1 {
		t.Fatalf("projectHostRecord masked overflow: RecentCount = %d, want %d", got, maxRecentWorkers+1)
	}
}

func TestHostHeartbeatSameTickEvictsCurrentWorkerAndRecovers(t *testing.T) {
	at := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	s, h := openTest(t, t.TempDir(), func() time.Time { return at })
	defer func() { h.Close(); s.Close() }()

	const clientID = "c-000000000010-sametick"
	// Fill maxRecentWorkers=8 entries all at the exact same clock tick t0.
	for _, wid := range []string{"w-1", "w-2", "w-3", "w-4", "w-5", "w-6", "w-7", "w-8"} {
		if _, err := s.recordHeartbeat(api.HostHeartbeat{
			ClientID: clientID, Name: "sametick", WorkerID: wid, Version: "test",
		}); err != nil {
			t.Fatalf("seed %s: %v", wid, err)
		}
	}

	// 9th worker "w-0" at the same tick t0 has the lexicographically smallest ID,
	// so deterministic eviction drops "w-0" from RecentWorkers while WorkerID="w-0".
	if _, err := s.recordHeartbeat(api.HostHeartbeat{
		ClientID: clientID, Name: "sametick", WorkerID: "w-0", Version: "test",
	}); err != nil {
		t.Fatalf("9th same-tick worker w-0 failed: %v", err)
	}
	rec, ok := s.hostByClient(clientID)
	if !ok || rec.WorkerID != "w-0" || len(rec.RecentWorkers) != maxRecentWorkers {
		t.Fatalf("after w-0: ok=%v rec=%+v", ok, rec)
	}
	if _, present := rec.RecentWorkers["w-0"]; present {
		t.Fatalf("expected smallest same-tick worker w-0 to be evicted: %v", rec.RecentWorkers)
	}

	// Next heartbeat within HostOnlineWindow re-injects previous.WorkerID ("w-0")
	// into recentWorkers (yielding 9 pre-cap entries). Saturating only the kernel
	// PrunedCount input must allow both same-worker and new-worker heartbeats to
	// succeed, without false conflict and with untruncated stored length == 8.
	at = at.Add(time.Second)
	vSame, err := s.recordHeartbeat(api.HostHeartbeat{
		ClientID: clientID, Name: "sametick", WorkerID: "w-0", Version: "test",
	})
	if err != nil {
		t.Fatalf("same-worker heartbeat after self-eviction failed: %v", err)
	}
	if !vSame.Online || vSame.Conflict != "" {
		t.Fatalf("unexpected conflict on same-worker recovery: %+v", vSame)
	}
	afterSame, _ := s.hostByClient(clientID)
	if got := projectHostRecord(afterSame, true).RecentCount; got != maxRecentWorkers {
		t.Fatalf("after same-worker recovery: RecentCount = %d, want %d", got, maxRecentWorkers)
	}
	if _, present := afterSame.RecentWorkers["w-0"]; !present {
		t.Fatalf("newer timestamp w-0 should now be retained: %v", afterSame.RecentWorkers)
	}

	// A subsequent new worker also succeeds and preserves exact cap 8.
	at = at.Add(time.Second)
	if _, err := s.recordHeartbeat(api.HostHeartbeat{
		ClientID: clientID, Name: "sametick", WorkerID: "w-9", Version: "test",
	}); err != nil {
		t.Fatalf("new worker w-9 after recovery failed: %v", err)
	}
	afterNew, _ := s.hostByClient(clientID)
	if len(afterNew.RecentWorkers) != maxRecentWorkers {
		t.Fatalf("after w-9: len(RecentWorkers) = %d, want %d", len(afterNew.RecentWorkers), maxRecentWorkers)
	}
}
