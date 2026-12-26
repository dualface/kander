package hooks

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
)

func TestStoreLifecycleIngestReplayAndRecovery(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	dbPath := filepath.Join(t.TempDir(), DispatchDBName)
	store, err := OpenStore(dbPath, clock)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()

	if runtime.GOOS != "windows" {
		info, err := os.Stat(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("dispatch.sqlite mode = %04o, want 0600", perm)
		}
	}

	cur, created, err := store.EnsureCursorTail(ctx, "local", "hook-a", "ep1", 25)
	if err != nil || !created || cur.LastSeq != 25 || cur.Epoch != "ep1" {
		t.Fatalf("EnsureCursorTail first = (%+v, created=%v, err=%v)", cur, created, err)
	}
	cur2, created2, err := store.EnsureCursorTail(ctx, "local", "hook-a", "ep1", 99)
	if err != nil || created2 || cur2.LastSeq != 25 {
		t.Fatalf("EnsureCursorTail second = (%+v, created=%v, err=%v)", cur2, created2, err)
	}

	ev1 := api.Event{EventID: "ep1:26", Seq: 26, Type: api.EventTypeTaskMoved, ProjectID: "p-1", State: "review", At: now}
	ev2 := api.Event{EventID: "ep1:27", Seq: 27, Type: api.EventTypeTaskMoved, ProjectID: "p-1", State: "done", At: now}

	inserted, err := store.IngestBatch(ctx, "local", "ep1", map[string]uint64{"hook-a": 27, "exec-a": 27}, []IngestEntry{
		{HookName: "hook-a", Mode: ModeWebhook, Event: ev1, MaxAttempts: 5},
		{HookName: "exec-a", Mode: ModeExec, Event: ev2, MaxAttempts: 1},
	})
	if err != nil || inserted != 2 {
		t.Fatalf("IngestBatch first = (%d, %v), want (2, nil)", inserted, err)
	}
	insertedAgain, err := store.IngestBatch(ctx, "local", "ep1", map[string]uint64{"hook-a": 27, "exec-a": 27}, []IngestEntry{
		{HookName: "hook-a", Mode: ModeWebhook, Event: ev1, MaxAttempts: 5},
		{HookName: "exec-a", Mode: ModeExec, Event: ev2, MaxAttempts: 1},
	})
	if err != nil || insertedAgain != 0 {
		t.Fatalf("IngestBatch duplicate = (%d, %v), want (0, nil)", insertedAgain, err)
	}

	claimed, err := store.ClaimDue(ctx, ClaimDueOptions{Limit: 10, Now: now})
	if err != nil || len(claimed) != 2 {
		t.Fatalf("ClaimDue = (%d, %v), want 2", len(claimed), err)
	}

	deadCount, retryCount, err := store.RecoverInterrupted(ctx)
	if err != nil || deadCount != 1 || retryCount != 1 {
		t.Fatalf("RecoverInterrupted = (dead=%d, retry=%d, err=%v), want (1, 1, nil)", deadCount, retryCount, err)
	}
	list, _, _, err := store.ListDeliveries(ctx, DeliveryFilter{ServerKey: "local", Limit: 10})
	if err != nil || len(list) != 2 {
		t.Fatalf("ListDeliveries = (%d, %v)", len(list), err)
	}
	byHook := map[string]Delivery{}
	for _, d := range list {
		byHook[d.HookName] = d
	}
	if byHook["exec-a"].Status != DeliveryStatusDead || byHook["exec-a"].LastError != interruptedExitError {
		t.Fatalf("exec-a after recovery = %+v, want dead with interrupted error", byHook["exec-a"])
	}
	if byHook["hook-a"].Status != DeliveryStatusRetryWait || byHook["hook-a"].LastError != interruptedExitError {
		t.Fatalf("hook-a after recovery = %+v, want retry_wait with interrupted error", byHook["hook-a"])
	}

	if err := store.MarkSucceeded(ctx, byHook["hook-a"].ID, 200); err != nil {
		t.Fatal(err)
	}
	replayIDs1, err := store.EnqueueReplay(ctx, "local", "hook-a", ModeWebhook, []api.Event{ev1}, 5)
	if err != nil || len(replayIDs1) != 1 {
		t.Fatalf("EnqueueReplay #1 = (%v, %v)", replayIDs1, err)
	}
	replayIDs2, err := store.EnqueueReplay(ctx, "local", "hook-a", ModeWebhook, []api.Event{ev1}, 5)
	if err != nil || len(replayIDs2) != 1 || replayIDs2[0] == replayIDs1[0] {
		t.Fatalf("EnqueueReplay #2 = (%v, %v)", replayIDs2, err)
	}

	hookADels, _, _, err := store.ListDeliveries(ctx, DeliveryFilter{ServerKey: "local", HookName: "hook-a", Limit: 10})
	if err != nil || len(hookADels) != 3 {
		t.Fatalf("hook-a deliveries = %d (err=%v), want 3", len(hookADels), err)
	}
	for _, d := range hookADels {
		if d.EventID != ev1.EventID {
			t.Fatalf("replayed delivery polluted event_id: got %q, want %q", d.EventID, ev1.EventID)
		}
		if d.ID == replayIDs1[0] || d.ID == replayIDs2[0] {
			if !strings.HasPrefix(d.DedupeKey, "replay:") || !strings.HasSuffix(d.DedupeKey, ":"+ev1.EventID) {
				t.Fatalf("unexpected replay dedupe_key %q", d.DedupeKey)
			}
		}
	}

	requeued, err := store.RequeueDeliveries(ctx, RequeueRequest{ServerKey: "local", HookName: "exec-a", Dead: true})
	if err != nil || len(requeued) != 1 || requeued[0] != byHook["exec-a"].ID {
		t.Fatalf("RequeueDeliveries = (%v, %v)", requeued, err)
	}
	execDels, _, _, err := store.ListDeliveries(ctx, DeliveryFilter{ServerKey: "local", HookName: "exec-a"})
	if err != nil || len(execDels) != 1 || execDels[0].Status != DeliveryStatusPending || execDels[0].Attempts != 0 {
		t.Fatalf("exec-a after requeue = %+v", execDels)
	}

	now = now.Add(time.Minute)
	resetCur, err := store.RecordCursorReset(ctx, "local", "hook-a", "ep2", 5)
	if err != nil || resetCur.Epoch != "ep2" || resetCur.LastSeq != 5 || resetCur.ResetCount != 1 || !resetCur.LastResetAt.Equal(now) {
		t.Fatalf("RecordCursorReset = (%+v, %v)", resetCur, err)
	}

	now = now.Add(time.Minute)
	advCur, err := store.AdvanceCursor(ctx, "local", "hook-a", "ep2", 12)
	if err != nil || advCur.LastSeq != 12 || advCur.ResetCount != 1 || !advCur.LastResetAt.Equal(resetCur.LastResetAt) {
		t.Fatalf("AdvanceCursor forward = (%+v, %v)", advCur, err)
	}
	noRegress, err := store.AdvanceCursor(ctx, "local", "hook-a", "ep2", 8)
	if err != nil || noRegress.LastSeq != 12 || noRegress.ResetCount != 1 {
		t.Fatalf("AdvanceCursor non-regressing = (%+v, %v)", noRegress, err)
	}
	if noRegress.InitialSeq != 5 {
		t.Fatalf("InitialSeq after epoch rotation and advance = %d, want 5", noRegress.InitialSeq)
	}

	if err := store.EnsureProjectRecoveryCursor(ctx, "local", "p-1", "ep2", 10); err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureProjectRecoveryCursor(ctx, "local", "p-1", "ep2", 20); err != nil {
		t.Fatal(err)
	}
	recMap, err := store.ListProjectRecoveryCursors(ctx, "local")
	if err != nil || recMap["p-1"].LastSeq != 10 {
		t.Fatalf("EnsureProjectRecoveryCursor must preserve earlier same-epoch seq: %+v err=%v", recMap, err)
	}
	if err := store.AdvanceProjectRecoveryCursor(ctx, "local", "p-1", "ep2", 15); err != nil {
		t.Fatal(err)
	}
	recMap, err = store.ListProjectRecoveryCursors(ctx, "local")
	if err != nil || recMap["p-1"].LastSeq != 15 {
		t.Fatalf("AdvanceProjectRecoveryCursor = %+v err=%v", recMap, err)
	}
	if err := store.DeleteProjectRecoveryCursor(ctx, "local", "p-1"); err != nil {
		t.Fatal(err)
	}
	recMap, err = store.ListProjectRecoveryCursors(ctx, "local")
	if err != nil || len(recMap) != 0 {
		t.Fatalf("DeleteProjectRecoveryCursor left %+v err=%v", recMap, err)
	}
}

func TestStoreMinPinnedSeqStalenessCap(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	store, err := OpenStore(filepath.Join(t.TempDir(), DispatchDBName), clock)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	now = time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	if _, _, err := store.EnsureCursorTail(ctx, "local", "stale-hook", "ep1", 10); err != nil {
		t.Fatal(err)
	}

	now = time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	if _, _, err := store.EnsureCursorTail(ctx, "local", "fresh-a", "ep1", 50); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.EnsureCursorTail(ctx, "local", "fresh-b", "ep1", 30); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.EnsureCursorTail(ctx, "local", "disabled-hook", "ep1", 5); err != nil {
		t.Fatal(err)
	}

	checkNow := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	minSeq, err := store.MinPinnedSeq(ctx, "local", "ep1", []string{"stale-hook", "fresh-a", "fresh-b"}, checkNow, DefaultPinMaxAge)
	if err != nil {
		t.Fatal(err)
	}

	if minSeq != 30 {
		t.Fatalf("MinPinnedSeq = %d, want 30", minSeq)
	}

	minAfterExpiry, err := store.MinPinnedSeq(ctx, "local", "ep1", []string{"stale-hook", "fresh-a", "fresh-b"}, checkNow.Add(8*24*time.Hour), DefaultPinMaxAge)
	if err != nil || minAfterExpiry != 0 {
		t.Fatalf("MinPinnedSeq after expiry = (%d, %v), want (0, nil)", minAfterExpiry, err)
	}

	now = checkNow
	if _, _, err := store.EnsureCursorTail(ctx, "local", "empty-tail-hook", "ep1", 0); err != nil {
		t.Fatal(err)
	}
	zeroFloor, err := store.MinPinnedSeq(ctx, "local", "ep1", []string{"empty-tail-hook"}, checkNow, DefaultPinMaxAge)
	if err != nil || zeroFloor != 1 {
		t.Fatalf("MinPinnedSeq for active cursor at seq 0 = (%d, %v), want (1, nil)", zeroFloor, err)
	}
	absentFloor, err := store.MinPinnedSeq(ctx, "local", "ep1", []string{"no-such-hook"}, checkNow, DefaultPinMaxAge)
	if err != nil || absentFloor != 0 {
		t.Fatalf("MinPinnedSeq with no cursor = (%d, %v), want (0, nil)", absentFloor, err)
	}
}

func TestStorePruneRetentionAndBatching(t *testing.T) {
	ctx := t.Context()
	base := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	now := base
	store, err := OpenStore(filepath.Join(t.TempDir(), DispatchDBName), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	enqueueAndMark := func(seq uint64, at time.Time, status string) {
		now = at
		ev := api.Event{EventID: fmt.Sprintf("ep1:%d", seq), Seq: seq, Type: api.EventTypeTaskMoved, At: at}
		if _, err := store.IngestBatch(ctx, "local", "ep1", nil, []IngestEntry{{HookName: "h", Event: ev, MaxAttempts: 1}}); err != nil {
			t.Fatal(err)
		}
		if status == DeliveryStatusPending {
			return
		}
		claimed, err := store.ClaimDue(ctx, ClaimDueOptions{Limit: 1, Now: at})
		if err != nil || len(claimed) != 1 {
			t.Fatalf("claim seq %d: %v (%d)", seq, err, len(claimed))
		}
		if status == DeliveryStatusSucceeded {
			if err := store.MarkSucceeded(ctx, claimed[0].ID, 200); err != nil {
				t.Fatal(err)
			}
		} else {
			if err := store.MarkDead(ctx, claimed[0].ID, 500, "err"); err != nil {
				t.Fatal(err)
			}
		}
	}

	pruneNow := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	var seq uint64 = 1
	for range 10 {
		enqueueAndMark(seq, pruneNow.Add(-10*24*time.Hour), DeliveryStatusSucceeded)
		seq++
	}
	for range 5 {
		enqueueAndMark(seq, pruneNow.Add(-24*time.Hour), DeliveryStatusSucceeded)
		seq++
	}
	for range 4 {
		enqueueAndMark(seq, pruneNow.Add(-40*24*time.Hour), DeliveryStatusDead)
		seq++
	}
	for range 4 {
		enqueueAndMark(seq, pruneNow.Add(-5*24*time.Hour), DeliveryStatusDead)
		seq++
	}
	enqueueAndMark(seq, pruneNow.Add(-60*24*time.Hour), DeliveryStatusPending)

	res, err := store.Prune(ctx, PruneOptions{
		Now:              pruneNow,
		SucceededMaxAge:  7 * 24 * time.Hour,
		SucceededMaxRows: 3,
		DeadMaxAge:       30 * 24 * time.Hour,
		DeadMaxRows:      2,
		BatchSize:        2,
	})
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if res.SucceededDeleted != 12 || res.DeadDeleted != 6 {
		t.Fatalf("Prune = %+v, want SucceededDeleted=12 DeadDeleted=6", res)
	}
	counts, err := store.CountDeliveriesByHook(ctx, "local")
	if err != nil {
		t.Fatal(err)
	}
	c := counts["h"]
	if c.Succeeded != 3 || c.Dead != 2 || c.Pending != 1 {
		t.Fatalf("remaining counts = %+v, want Succeeded=3 Dead=2 Pending=1", c)
	}
}

func TestInspectReadOnlyZeroWriteAndResetCorrupt(t *testing.T) {
	ctx := t.Context()

	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	missingDB := filepath.Join(missingDir, DispatchDBName)
	snap, err := InspectReadOnly(ctx, missingDB, InspectOptions{})
	if err != nil || snap.Exists {
		t.Fatalf("InspectReadOnly missing = (%+v, %v), want Exists=false, nil", snap, err)
	}
	if _, statErr := os.Stat(missingDir); !os.IsNotExist(statErr) {
		t.Fatalf("InspectReadOnly created missing directory: %v", statErr)
	}

	dir := t.TempDir()
	dbPath := filepath.Join(dir, DispatchDBName)
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	store, err := OpenStore(dbPath, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.EnsureCursorTail(ctx, "local", "h1", "ep1", 42); err != nil {
		t.Fatal(err)
	}
	if _, err := store.IngestBatch(ctx, "local", "ep1", map[string]uint64{"h1": 43}, []IngestEntry{{
		HookName: "h1",
		Event:    api.Event{EventID: "ep1:43", Seq: 43, Type: api.EventTypeTaskMoved, At: now},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	beforeBytes, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	beforeEntries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	snap, err = InspectReadOnly(ctx, dbPath, InspectOptions{ServerKey: "local"})
	if err != nil || !snap.Exists || len(snap.Cursors) != 1 || snap.Cursors[0].LastSeq != 43 || len(snap.Deliveries) != 1 {
		t.Fatalf("InspectReadOnly closed WAL = (%+v, %v)", snap, err)
	}

	afterBytes, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	afterEntries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeBytes, afterBytes) {
		t.Fatal("InspectReadOnly modified dispatch.sqlite bytes")
	}
	if len(beforeEntries) != len(afterEntries) {
		t.Fatalf("InspectReadOnly changed directory entries: before=%d after=%d", len(beforeEntries), len(afterEntries))
	}
	if _, err := os.Stat(dbPath + "-shm"); !os.IsNotExist(err) {
		t.Fatal("InspectReadOnly created dispatch.sqlite-shm")
	}

	if runtime.GOOS != "windows" {
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		roSnap, roErr := InspectReadOnly(ctx, dbPath, InspectOptions{ServerKey: "local"})
		_ = os.Chmod(dir, 0o700)
		if roErr != nil || !roSnap.Exists || len(roSnap.Deliveries) != 1 {
			t.Fatalf("InspectReadOnly on 0500 dir = (%+v, %v)", roSnap, roErr)
		}

		symDir := t.TempDir()
		symDB := filepath.Join(symDir, DispatchDBName)
		if err := os.Symlink(dbPath, symDB); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenStore(symDB, nil); err == nil {
			t.Fatal("OpenStore accepted symlink dispatch.sqlite")
		}
		if _, err := InspectReadOnly(ctx, symDB, InspectOptions{}); err == nil {
			t.Fatal("InspectReadOnly accepted symlink dispatch.sqlite")
		}
	}

	badSchemaPath := filepath.Join(t.TempDir(), DispatchDBName)
	badStore, err := OpenStore(badSchemaPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := badStore.writer.ExecContext(ctx, "UPDATE dispatch_meta SET schema_version = 99 WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	if err := badStore.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStore(badSchemaPath, nil); !errors.Is(err, ErrUnsupportedSchema) {
		t.Fatalf("OpenStore schema 99 err = %v, want ErrUnsupportedSchema", err)
	}

	corruptBytes := []byte("not a valid sqlite database file at all")
	if err := os.WriteFile(dbPath, corruptBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStore(dbPath, nil); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("OpenStore corrupt err = %v, want ErrCorrupt", err)
	}
	stillCorrupt, _ := os.ReadFile(dbPath)
	if !bytes.Equal(stillCorrupt, corruptBytes) {
		t.Fatal("OpenStore modified corrupt file instead of failing fast")
	}

	backupPath, err := ResetCorrupt(dbPath, now)
	if err != nil || backupPath == "" {
		t.Fatalf("ResetCorrupt = (%q, %v)", backupPath, err)
	}
	backedUp, err := os.ReadFile(backupPath)
	if err != nil || !bytes.Equal(backedUp, corruptBytes) {
		t.Fatalf("backup file mismatch: err=%v", err)
	}
	reopened, err := OpenStore(dbPath, nil)
	if err != nil {
		t.Fatalf("OpenStore after ResetCorrupt: %v", err)
	}
	_ = reopened.Close()
}

func TestInspectReadOnlyWithUncheckpointedWALZeroWrite(t *testing.T) {
	ctx := t.Context()
	liveDir := t.TempDir()
	liveDB := filepath.Join(liveDir, DispatchDBName)
	now := time.Date(2026, 12, 15, 14, 0, 0, 0, time.UTC)

	store, err := OpenStore(liveDB, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.writer.ExecContext(ctx, "PRAGMA wal_autocheckpoint = 0"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.EnsureCursorTail(ctx, "local", "wal-hook", "ep1", 10); err != nil {
		t.Fatal(err)
	}
	if _, err := store.IngestBatch(ctx, "local", "ep1", map[string]uint64{"wal-hook": 11}, []IngestEntry{{
		HookName:    "wal-hook",
		Mode:        ModeWebhook,
		Event:       api.Event{EventID: "ep1:11", Seq: 11, Type: api.EventTypeTaskMoved, At: now},
		MaxAttempts: 5,
	}}); err != nil {
		t.Fatal(err)
	}

	walBytes, err := os.ReadFile(liveDB + "-wal")
	if err != nil || len(walBytes) == 0 {
		t.Fatalf("expected non-empty live -wal file, got len=%d err=%v", len(walBytes), err)
	}
	mainBytes, err := os.ReadFile(liveDB)
	if err != nil {
		t.Fatal(err)
	}

	offlineDir := t.TempDir()
	offlineDB := filepath.Join(offlineDir, DispatchDBName)
	if err := os.WriteFile(offlineDB, mainBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(offlineDB+"-wal", walBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	liveSnap, err := InspectReadOnly(ctx, liveDB, InspectOptions{ServerKey: "local"})
	if err != nil || !liveSnap.Exists || len(liveSnap.Cursors) != 1 || liveSnap.Cursors[0].LastSeq != 11 || len(liveSnap.Deliveries) != 1 || liveSnap.Deliveries[0].EventID != "ep1:11" {
		t.Fatalf("InspectReadOnly live WAL = (%+v, %v)", liveSnap, err)
	}

	beforeMainInfo, err := os.Stat(offlineDB)
	if err != nil {
		t.Fatal(err)
	}
	beforeWALInfo, err := os.Stat(offlineDB + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	beforeEntries, err := os.ReadDir(offlineDir)
	if err != nil {
		t.Fatal(err)
	}

	if runtime.GOOS != "windows" {
		if err := os.Chmod(offlineDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(offlineDir, 0o700) })
	}

	snap, err := InspectReadOnly(ctx, offlineDB, InspectOptions{ServerKey: "local"})
	if err != nil {
		t.Fatalf("InspectReadOnly offline WAL failed: %v", err)
	}
	if !snap.Exists || len(snap.Cursors) != 1 || snap.Cursors[0].LastSeq != 11 || len(snap.Deliveries) != 1 || snap.Deliveries[0].EventID != "ep1:11" {
		t.Fatalf("InspectReadOnly offline WAL missed committed WAL rows: %+v", snap)
	}

	if runtime.GOOS != "windows" {
		_ = os.Chmod(offlineDir, 0o700)
	}

	afterEntries, err := os.ReadDir(offlineDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(beforeEntries) != len(afterEntries) {
		t.Fatalf("InspectReadOnly offline WAL changed directory entries: before=%d after=%d", len(beforeEntries), len(afterEntries))
	}
	if _, err := os.Stat(offlineDB + "-shm"); !os.IsNotExist(err) {
		t.Fatal("InspectReadOnly offline WAL created dispatch.sqlite-shm")
	}
	afterMainBytes, _ := os.ReadFile(offlineDB)
	afterWALBytes, _ := os.ReadFile(offlineDB + "-wal")
	if !bytes.Equal(mainBytes, afterMainBytes) || !bytes.Equal(walBytes, afterWALBytes) {
		t.Fatal("InspectReadOnly offline WAL modified database or -wal bytes")
	}
	afterMainInfo, _ := os.Stat(offlineDB)
	afterWALInfo, _ := os.Stat(offlineDB + "-wal")
	if !afterMainInfo.ModTime().Equal(beforeMainInfo.ModTime()) || !afterWALInfo.ModTime().Equal(beforeWALInfo.ModTime()) {
		t.Fatal("InspectReadOnly offline WAL modified file mtimes")
	}
}

func TestStoreClaimDueCrossRoundFairnessAndModeMismatch(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2026, 12, 15, 15, 0, 0, 0, time.UTC)
	store, err := OpenStore(filepath.Join(t.TempDir(), DispatchDBName), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	var entries []IngestEntry
	for i := range 4 {
		seq := uint64(i + 1)
		ev := api.Event{EventID: fmt.Sprintf("ep1:%d", seq), Seq: seq, Type: api.EventTypeTaskMoved, At: now}
		entries = append(entries,
			IngestEntry{HookName: "alpha-hook", Mode: ModeWebhook, Event: ev, MaxAttempts: 5},
			IngestEntry{HookName: "beta-hook", Mode: ModeWebhook, Event: ev, MaxAttempts: 5},
		)
	}
	if _, err := store.IngestBatch(ctx, "local", "ep1", nil, entries); err != nil {
		t.Fatal(err)
	}

	var order []string
	for range 4 {
		claimed, err := store.ClaimDue(ctx, ClaimDueOptions{
			Limit: 1,
			Now:   now,
			StrictOrderHooks: map[string]bool{
				"alpha-hook": true,
				"beta-hook":  true,
			},
		})
		if err != nil || len(claimed) != 1 {
			t.Fatalf("ClaimDue = (%d, %v)", len(claimed), err)
		}
		order = append(order, claimed[0].HookName)
		if err := store.MarkSucceeded(ctx, claimed[0].ID, 200); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"alpha-hook", "beta-hook", "alpha-hook", "beta-hook"}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("fair claim order = %v, want %v", order, want)
		}
	}

	stopped, err := store.FailMismatchedModeDeliveries(ctx, map[string]string{
		"alpha-hook": ModeExec,
		"beta-hook":  ModeWebhook,
	})
	if err != nil || stopped != 2 {
		t.Fatalf("FailMismatchedModeDeliveries = (%d, %v), want (2, nil)", stopped, err)
	}
	alphaDead, _, _, err := store.ListDeliveries(ctx, DeliveryFilter{ServerKey: "local", HookName: "alpha-hook", Status: DeliveryStatusDead})
	if err != nil || len(alphaDead) != 2 {
		t.Fatalf("alpha-hook dead rows = (%d, %v), want 2", len(alphaDead), err)
	}
	if !strings.Contains(alphaDead[0].LastError, "hook mode changed") {
		t.Fatalf("unexpected mode-change dead reason: %q", alphaDead[0].LastError)
	}
	betaPending, _, _, err := store.ListDeliveries(ctx, DeliveryFilter{ServerKey: "local", HookName: "beta-hook", Status: DeliveryStatusPending})
	if err != nil || len(betaPending) != 2 {
		t.Fatalf("beta-hook pending rows = (%d, %v), want 2 untouched", len(betaPending), err)
	}
}

func TestOpenStoreRejectsOverlyPermissiveExistingDBOnUnix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX file mode check applies on Unix")
	}
	dbPath := filepath.Join(t.TempDir(), DispatchDBName)
	store, err := OpenStore(dbPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	if err := os.Chmod(dbPath, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStore(dbPath, nil); err == nil || !strings.Contains(err.Error(), "0644") || !strings.Contains(err.Error(), "chmod 0600") {
		t.Fatalf("OpenStore on 0644 DB = %v, want permissive-mode rejection with chmod 0600 hint", err)
	}

	if err := os.Chmod(dbPath, 0o600); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenStore(dbPath, nil)
	if err != nil {
		t.Fatalf("OpenStore after chmod 0600: %v", err)
	}
	_ = reopened.Close()
}

func TestStoreMigratesLegacySchemaV1MissingModeColumn(t *testing.T) {
	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), DispatchDBName)
	now := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)

	if err := os.WriteFile(dbPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	rawDB, err := sql.Open("sqlite", dispatchSQLiteURI(dbPath, "mode=rw&_pragma=journal_mode(WAL)"))
	if err != nil {
		t.Fatal(err)
	}
	const legacyDDL = `
CREATE TABLE dispatch_meta (
	id             INTEGER PRIMARY KEY CHECK (id = 1),
	schema_version INTEGER NOT NULL,
	created_at     TEXT    NOT NULL
);
CREATE TABLE hook_cursors (
	server_key    TEXT    NOT NULL,
	hook_name     TEXT    NOT NULL,
	epoch         TEXT    NOT NULL,
	last_seq      INTEGER NOT NULL,
	reset_count   INTEGER NOT NULL DEFAULT 0,
	last_reset_at TEXT    NOT NULL DEFAULT '',
	updated_at    TEXT    NOT NULL,
	updated_at_ns INTEGER NOT NULL,
	PRIMARY KEY (server_key, hook_name)
);
CREATE TABLE deliveries (
	id                 INTEGER PRIMARY KEY AUTOINCREMENT,
	server_key         TEXT    NOT NULL,
	hook_name          TEXT    NOT NULL,
	dedupe_key         TEXT    NOT NULL,
	event_id           TEXT    NOT NULL,
	seq                INTEGER NOT NULL,
	event_type         TEXT    NOT NULL,
	project_id         TEXT    NOT NULL DEFAULT '',
	payload            TEXT    NOT NULL,
	status             TEXT    NOT NULL,
	attempts           INTEGER NOT NULL DEFAULT 0,
	max_attempts       INTEGER NOT NULL,
	next_attempt_at_ns INTEGER NOT NULL DEFAULT 0,
	last_status_code   INTEGER NOT NULL DEFAULT 0,
	last_error         TEXT    NOT NULL DEFAULT '',
	created_at_ns      INTEGER NOT NULL,
	updated_at_ns      INTEGER NOT NULL,
	UNIQUE (server_key, hook_name, dedupe_key)
);`
	if _, err := rawDB.ExecContext(ctx, legacyDDL); err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.ExecContext(ctx, "INSERT INTO dispatch_meta (id, schema_version, created_at) VALUES (1, 1, ?)", now.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.ExecContext(ctx, "INSERT INTO hook_cursors (server_key, hook_name, epoch, last_seq, updated_at, updated_at_ns) VALUES ('local', 'legacy-hook', 'ep1', 5, ?, ?)", now.Format(time.RFC3339Nano), now.UnixNano()); err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.ExecContext(ctx, "INSERT INTO deliveries (server_key, hook_name, dedupe_key, event_id, seq, event_type, payload, status, attempts, max_attempts, created_at_ns, updated_at_ns) VALUES ('local', 'legacy-hook', 'ep1:3', 'ep1:3', 3, 'task.moved', '{}', 'retry_wait', 1, 5, ?, ?)", now.UnixNano(), now.UnixNano()); err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.ExecContext(ctx, "INSERT INTO deliveries (server_key, hook_name, dedupe_key, event_id, seq, event_type, payload, status, attempts, max_attempts, created_at_ns, updated_at_ns) VALUES ('local', 'legacy-hook', 'ep1:4', 'ep1:4', 4, 'task.moved', '{}', 'pending', 0, 5, ?, ?)", now.UnixNano(), now.UnixNano()); err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.ExecContext(ctx, "INSERT INTO deliveries (server_key, hook_name, dedupe_key, event_id, seq, event_type, payload, status, attempts, max_attempts, created_at_ns, updated_at_ns) VALUES ('local', 'legacy-hook', 'ep1:5', 'ep1:5', 5, 'task.moved', '{}', 'succeeded', 1, 5, ?, ?)", now.UnixNano(), now.UnixNano()); err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		t.Fatal(err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatal(err)
	}

	beforeBytes, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := InspectReadOnly(ctx, dbPath, InspectOptions{ServerKey: "local"})
	if err != nil || !snap.Exists || len(snap.Cursors) != 1 || len(snap.Deliveries) != 3 {
		t.Fatalf("InspectReadOnly legacy schema v1 = (%+v, %v)", snap, err)
	}
	afterBytes, _ := os.ReadFile(dbPath)
	if !bytes.Equal(beforeBytes, afterBytes) {
		t.Fatal("InspectReadOnly modified legacy schema v1 database bytes")
	}

	store, err := OpenStore(dbPath, func() time.Time { return now })
	if err != nil {
		t.Fatalf("OpenStore legacy schema v1 migration failed: %v", err)
	}
	defer store.Close()

	if _, err := store.IngestBatch(ctx, "local", "ep1", map[string]uint64{"legacy-hook": 6}, []IngestEntry{{
		HookName:    "legacy-hook",
		Mode:        ModeExec,
		Event:       api.Event{EventID: "ep1:6", Seq: 6, Type: api.EventTypeTaskMoved, At: now},
		MaxAttempts: 1,
	}}); err != nil {
		t.Fatalf("IngestBatch after migration failed: %v", err)
	}
	list, _, _, err := store.ListDeliveries(ctx, DeliveryFilter{ServerKey: "local", HookName: "legacy-hook", Limit: 10})
	if err != nil || len(list) != 4 {
		t.Fatalf("ListDeliveries after migration = (%+v, %v), want 4 rows", list, err)
	}
	byEv := map[string]Delivery{}
	for _, d := range list {
		byEv[d.EventID] = d
	}
	if byEv["ep1:5"].Status != DeliveryStatusSucceeded || byEv["ep1:5"].Mode != "" {
		t.Fatalf("terminal legacy row ep1:5 = %+v, want succeeded preserved", byEv["ep1:5"])
	}
	for _, id := range []string{"ep1:3", "ep1:4"} {
		if byEv[id].Status != DeliveryStatusDead || byEv[id].LastError != legacyUnknownModeError {
			t.Fatalf("unfinished legacy row %s = %+v, want dead with unknown-mode notice", id, byEv[id])
		}
	}
	if byEv["ep1:6"].Status != DeliveryStatusPending || byEv["ep1:6"].Mode != ModeExec {
		t.Fatalf("new row ep1:6 = %+v, want pending with mode=exec", byEv["ep1:6"])
	}
}

func TestStoreQuarantinesPreMigratedUnknownModeDeliveriesOnOpen(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2026, 12, 15, 10, 20, 0, 0, time.UTC)
	dbPath := filepath.Join(t.TempDir(), DispatchDBName)

	if err := os.WriteFile(dbPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	rawDB, err := sql.Open("sqlite", dispatchSQLiteURI(dbPath, "mode=rw&_pragma=journal_mode(WAL)"))
	if err != nil {
		t.Fatal(err)
	}
	if err := initDispatchSchema(ctx, rawDB, now); err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	if _, err := rawDB.ExecContext(ctx, "INSERT INTO hook_cursors (server_key, hook_name, epoch, last_seq, updated_at, updated_at_ns) VALUES ('local', 'two-step-hook', 'ep1', 10, ?, ?)", now.Format(time.RFC3339Nano), now.UnixNano()); err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	for _, row := range []struct {
		evID   string
		seq    int
		mode   string
		status string
		att    int
	}{
		{"ep1:7", 7, "", DeliveryStatusPending, 0},
		{"ep1:8", 8, "", DeliveryStatusRetryWait, 2},
		{"ep1:9", 9, "", DeliveryStatusRunning, 1},
		{"ep1:10", 10, "", DeliveryStatusSucceeded, 1},
		{"ep1:11", 11, ModeExec, DeliveryStatusPending, 0},
	} {
		if _, err := rawDB.ExecContext(ctx,
			`INSERT INTO deliveries (server_key, hook_name, mode, dedupe_key, event_id, seq, event_type, payload, status, attempts, max_attempts, next_attempt_at_ns, created_at_ns, updated_at_ns)
			 VALUES ('local', 'two-step-hook', ?, ?, ?, ?, 'task.moved', '{}', ?, ?, 5, ?, ?, ?)`,
			row.mode, row.evID, row.evID, row.seq, row.status, row.att, now.Add(time.Minute).UnixNano(), now.UnixNano(), now.UnixNano(),
		); err != nil {
			rawDB.Close()
			t.Fatal(err)
		}
	}
	if _, err := rawDB.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dbPath, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	store, err := OpenStore(dbPath, func() time.Time { return now })
	if err != nil {
		t.Fatalf("OpenStore two-step migrated DB failed: %v", err)
	}
	defer store.Close()

	list, _, _, err := store.ListDeliveries(ctx, DeliveryFilter{ServerKey: "local", HookName: "two-step-hook", Limit: 10})
	if err != nil || len(list) != 5 {
		t.Fatalf("ListDeliveries = (%+v, %v), want 5 rows", list, err)
	}
	byEv := map[string]Delivery{}
	for _, d := range list {
		byEv[d.EventID] = d
	}
	for _, id := range []string{"ep1:7", "ep1:8", "ep1:9"} {
		if byEv[id].Status != DeliveryStatusDead || byEv[id].LastError != legacyUnknownModeError || !byEv[id].NextAttemptAt.IsZero() {
			t.Fatalf("pre-migrated unknown-mode unfinished row %s = %+v, want dead with unknown-mode notice and zero next_attempt", id, byEv[id])
		}
	}
	if byEv["ep1:10"].Status != DeliveryStatusSucceeded || byEv["ep1:10"].Mode != "" {
		t.Fatalf("terminal legacy row ep1:10 = %+v, want succeeded preserved", byEv["ep1:10"])
	}
	if byEv["ep1:11"].Status != DeliveryStatusPending || byEv["ep1:11"].Mode != ModeExec {
		t.Fatalf("known-mode pending row ep1:11 = %+v, want pending with mode=exec preserved", byEv["ep1:11"])
	}
	cur, found, err := store.GetCursor(ctx, "local", "two-step-hook")
	if err != nil || !found || cur.LastSeq != 10 {
		t.Fatalf("cursor after two-step quarantine = (%+v, found=%v, err=%v), want last_seq=10", cur, found, err)
	}
}

func TestStoreLegacyMigrationBackfillsInitialSeqFromLastSeq(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, DispatchDBName)
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	nowStr := now.Format(time.RFC3339Nano)
	nowNS := now.UnixNano()

	legacyDB, err := sql.Open("sqlite", dispatchSQLiteURI(dbPath, "mode=rwc&_pragma=journal_mode(WAL)"))
	if err != nil {
		t.Fatal(err)
	}
	legacyDDL := `
CREATE TABLE dispatch_meta (
	id             INTEGER PRIMARY KEY CHECK (id = 1),
	schema_version INTEGER NOT NULL,
	created_at     TEXT    NOT NULL
);
CREATE TABLE hook_cursors (
	server_key    TEXT    NOT NULL,
	hook_name     TEXT    NOT NULL,
	epoch         TEXT    NOT NULL,
	last_seq      INTEGER NOT NULL,
	reset_count   INTEGER NOT NULL DEFAULT 0,
	last_reset_at TEXT    NOT NULL DEFAULT '',
	updated_at    TEXT    NOT NULL,
	updated_at_ns INTEGER NOT NULL,
	PRIMARY KEY (server_key, hook_name)
);
CREATE TABLE deliveries (
	id                 INTEGER PRIMARY KEY AUTOINCREMENT,
	server_key         TEXT    NOT NULL,
	hook_name          TEXT    NOT NULL,
	mode               TEXT    NOT NULL DEFAULT '',
	dedupe_key         TEXT    NOT NULL,
	event_id           TEXT    NOT NULL,
	seq                INTEGER NOT NULL,
	event_type         TEXT    NOT NULL,
	project_id         TEXT    NOT NULL DEFAULT '',
	payload            TEXT    NOT NULL,
	status             TEXT    NOT NULL,
	attempts           INTEGER NOT NULL DEFAULT 0,
	max_attempts       INTEGER NOT NULL,
	next_attempt_at_ns INTEGER NOT NULL DEFAULT 0,
	last_status_code   INTEGER NOT NULL DEFAULT 0,
	last_error         TEXT    NOT NULL DEFAULT '',
	created_at_ns      INTEGER NOT NULL,
	updated_at_ns      INTEGER NOT NULL,
	UNIQUE (server_key, hook_name, dedupe_key)
);`
	if _, err := legacyDB.ExecContext(ctx, legacyDDL); err != nil {
		_ = legacyDB.Close()
		t.Fatal(err)
	}
	if _, err := legacyDB.ExecContext(ctx, "INSERT INTO dispatch_meta (id, schema_version, created_at) VALUES (1, 1, ?)", nowStr); err != nil {
		_ = legacyDB.Close()
		t.Fatal(err)
	}
	if _, err := legacyDB.ExecContext(ctx,
		`INSERT INTO hook_cursors (server_key, hook_name, epoch, last_seq, reset_count, last_reset_at, updated_at, updated_at_ns)
		 VALUES ('local', 'hook-old', 'ep1', 70, 0, '', ?, ?),
		        ('local', 'hook-new', 'ep1', 100, 0, '', ?, ?)`,
		nowStr, nowNS, nowStr, nowNS,
	); err != nil {
		_ = legacyDB.Close()
		t.Fatal(err)
	}
	if err := legacyDB.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dbPath, 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := OpenStore(dbPath, func() time.Time { return now })
	if err != nil {
		t.Fatalf("OpenStore migrated legacy DB: %v", err)
	}
	defer store.Close()

	oldCur, found, err := store.GetCursor(ctx, "local", "hook-old")
	if err != nil || !found || oldCur.InitialSeq != 70 || oldCur.LastSeq != 70 {
		t.Fatalf("hook-old after migration = (%+v, found=%v, err=%v), want initial_seq=70 last_seq=70", oldCur, found, err)
	}
	newCur, found, err := store.GetCursor(ctx, "local", "hook-new")
	if err != nil || !found || newCur.InitialSeq != 100 || newCur.LastSeq != 100 {
		t.Fatalf("hook-new after migration = (%+v, found=%v, err=%v), want initial_seq=100 last_seq=100", newCur, found, err)
	}

	hooksDir := filepath.Join(t.TempDir(), "hooks")
	if err := os.MkdirAll(hooksDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"hook-old", "hook-new"} {
		body := `{"schema_version":1,"name":"` + name + `","mode":"exec","match":{"events":["task.created"]},"exec":{"command":["true"]}}`
		if err := os.WriteFile(filepath.Join(hooksDir, name+".json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	reg := NewRegistry(hooksDir, hooksDir, LoadOptions{Role: HostRoleWorker, AllowExecHooks: true})
	disp, err := NewDispatcher(DispatcherOptions{
		Store:    store,
		Registry: reg,
		Now:      func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}

	inserted, err := disp.IngestBackfill(ctx, "local", "ep1", []api.Event{{
		EventID: "ep1:80",
		Seq:     80,
		Type:    api.EventTypeTaskCreated,
		At:      now,
	}})
	if err != nil || inserted != 1 {
		t.Fatalf("IngestBackfill(#80) = (%d, %v), want (1, nil)", inserted, err)
	}

	oldDels, _, _, err := store.ListDeliveries(ctx, DeliveryFilter{ServerKey: "local", HookName: "hook-old", Limit: 10})
	if err != nil || len(oldDels) != 1 || oldDels[0].Seq != 80 {
		t.Fatalf("hook-old deliveries = (%+v, %v), want 1 delivery for seq 80", oldDels, err)
	}
	newDels, _, _, err := store.ListDeliveries(ctx, DeliveryFilter{ServerKey: "local", HookName: "hook-new", Limit: 10})
	if err != nil || len(newDels) != 0 {
		t.Fatalf("hook-new deliveries = (%+v, %v), want 0 (pre-activation #80 skipped)", newDels, err)
	}
}
