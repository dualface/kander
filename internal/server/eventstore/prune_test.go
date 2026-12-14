package eventstore

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
)

func TestPruneDimensionsPinFenceBatchingAndCursorReset(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 14, 16, 0, 0, 0, time.UTC)
	store, err := Open(dir, fixedClock(now))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Insert 10 events: seqs 1..4 are > 48h old; seqs 5..10 are recent.
	recs := make([]Record, 10)
	for i := range recs {
		ts := now.Add(-time.Duration(10-i) * time.Minute)
		if i < 4 {
			ts = now.Add(-72*time.Hour + time.Duration(i)*time.Nanosecond)
		}
		recs[i] = Record{
			Event: api.Event{
				ProjectID: "p-1",
				Kind:      api.EventTaskChanged,
				Type:      api.EventTypeTaskCreated,
				At:        ts,
			},
		}
	}
	if _, err := store.AppendBatch(t.Context(), recs); err != nil {
		t.Fatal(err)
	}

	// MaxAge==0 and MaxRows==0 disables both dimensions: zero pruned.
	noop, err := store.Prune(t.Context(), PruneRequest{MaxAge: 0, MaxRows: 0, Now: now})
	if err != nil || noop.Pruned != 0 || noop.PrunedThrough != 0 {
		t.Fatalf("disabled prune = %+v, err=%v; want zero", noop, err)
	}

	// DryRun with MaxAge only (MaxRows==0) plans pruning 4 old rows without mutating DB.
	dryAge, err := store.Prune(t.Context(), PruneRequest{MaxAge: 24 * time.Hour, MaxRows: 0, DryRun: true, Now: now})
	if err != nil || dryAge.Pruned != 4 || dryAge.PrunedThrough != 4 {
		t.Fatalf("dry age prune = %+v, err=%v; want (4, 4)", dryAge, err)
	}

	// MinPinnedSeq=3 prevents pruning seq >= 3 even when MaxRows=2 would prune up to seq 8.
	pinnedRes, err := store.Prune(t.Context(), PruneRequest{
		MaxAge:       24 * time.Hour,
		MaxRows:      2,
		BatchSize:    1,
		MinPinnedSeq: 3,
		Now:          now,
	})
	if err != nil || pinnedRes.Pruned != 2 || pinnedRes.PrunedThrough != 2 {
		t.Fatalf("pinned prune = %+v, err=%v; want (2, 2)", pinnedRes, err)
	}

	// MinPinnedSeq=1 protects even seq 1 (nothing more pruned when seq 1..2 already gone, seq 3+ >= 1).
	pinnedAll, err := store.Prune(t.Context(), PruneRequest{MaxRows: 1, MinPinnedSeq: 1, Now: now})
	if err != nil || pinnedAll.Pruned != 0 || pinnedAll.PrunedThrough != 2 {
		t.Fatalf("pinned-all prune = %+v, err=%v; want (0, 2)", pinnedAll, err)
	}

	// Cursor at seq 1 (< pruned_through_seq 2) must reset; cursor at seq 2 continues cleanly.
	resetPage, err := store.ReadPage(t.Context(), ReadPageRequest{Cursor: FormatCursor(store.Epoch(), 1)})
	if err != nil || !resetPage.Reset || resetPage.Cursor != FormatCursor(store.Epoch(), 10) {
		t.Fatalf("pruned cursor page = %+v, err=%v; want Reset=true at seq 10", resetPage, err)
	}
	contPage, err := store.ReadPage(t.Context(), ReadPageRequest{Cursor: FormatCursor(store.Epoch(), 2)})
	if err != nil || contPage.Reset || len(contPage.Events) != 8 || contPage.Events[0].Seq != 3 {
		t.Fatalf("boundary cursor page = %+v, err=%v; want 8 events starting at seq 3", contPage, err)
	}

	// Dual limit without pin: MaxAge covers up to seq 4, MaxRows=3 covers up to seq 7 -> takes max(4,7)=7.
	// Use BatchSize=2 to exercise multi-batch deletion across remaining seqs 3..7 (5 rows in 3 batches).
	dualRes, err := store.Prune(t.Context(), PruneRequest{
		MaxAge:    24 * time.Hour,
		MaxRows:   3,
		BatchSize: 2,
		Now:       now,
	})
	if err != nil || dualRes.Pruned != 5 || dualRes.PrunedThrough != 7 {
		t.Fatalf("dual prune = %+v, err=%v; want (5, 7)", dualRes, err)
	}

	// Prune ALL remaining rows via MaxAge and verify HeadCursor stays at 10 and next seq is 11.
	allRes, err := store.Prune(t.Context(), PruneRequest{
		MaxAge: time.Second,
		Now:    now.Add(time.Hour),
	})
	if err != nil || allRes.Pruned != 3 || allRes.PrunedThrough != 10 {
		t.Fatalf("prune all = %+v, err=%v; want (3, 10)", allRes, err)
	}
	cur, head, err := store.HeadCursor(t.Context())
	if err != nil || head != 10 || cur != FormatCursor(store.Epoch(), 10) {
		t.Fatalf("HeadCursor after pruning all = (%q, %d, %v); want seq 10", cur, head, err)
	}
	next, err := store.AppendBatch(t.Context(), []Record{
		{Event: api.Event{Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, At: now.Add(2 * time.Hour)}},
	})
	if err != nil || len(next) != 1 || next[0].Seq != 11 {
		t.Fatalf("post-empty-prune append = %+v, err=%v; want seq 11", next, err)
	}
}

func TestPruneMaxAgePreservesInRetentionEventsWhenTimestampsOutOfOrder(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 14, 16, 0, 0, 0, time.UTC)
	store, err := Open(dir, fixedClock(now))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Insert in order: expired (seq 1), in-retention (seq 2), expired late event (seq 3).
	_, err = store.AppendBatch(t.Context(), []Record{
		{Event: api.Event{ProjectID: "p-1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, At: now.Add(-48 * time.Hour)}},
		{Event: api.Event{ProjectID: "p-1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskMoved, At: now.Add(-1 * time.Hour)}},
		{Event: api.Event{ProjectID: "p-2", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, At: now.Add(-72 * time.Hour)}},
	})
	if err != nil {
		t.Fatal(err)
	}

	// DryRun must stop strictly before the first in-retention event (seq 2).
	dry, err := store.Prune(t.Context(), PruneRequest{MaxAge: 24 * time.Hour, DryRun: true, Now: now})
	if err != nil || dry.Pruned != 1 || dry.PrunedThrough != 1 {
		t.Fatalf("out-of-order DryRun = %+v, err=%v; want (1, 1)", dry, err)
	}

	// Real MaxAge prune must delete only seq 1, leaving seq 2 (in-retention) and seq 3 intact.
	res, err := store.Prune(t.Context(), PruneRequest{MaxAge: 24 * time.Hour, Now: now})
	if err != nil || res.Pruned != 1 || res.PrunedThrough != 1 {
		t.Fatalf("out-of-order Prune = %+v, err=%v; want (1, 1)", res, err)
	}
	hist, err := store.QueryHistory(t.Context(), HistoryRequest{Order: "asc"})
	if err != nil {
		t.Fatal(err)
	}
	if hist.PrunedThrough != 1 || len(hist.Events) != 2 || hist.Events[0].Seq != 2 || hist.Events[1].Seq != 3 {
		t.Fatalf("remaining after out-of-order MaxAge prune = %+v; want seqs [2 3], pruned_through=1", hist)
	}

	// A second MaxAge prune at the same time must delete nothing (seq 2 is still fresh).
	noop, err := store.Prune(t.Context(), PruneRequest{MaxAge: 24 * time.Hour, Now: now})
	if err != nil || noop.Pruned != 0 || noop.PrunedThrough != 1 {
		t.Fatalf("repeat out-of-order Prune = %+v, err=%v; want (0, 1)", noop, err)
	}

	// MinPinnedSeq still protects seq 2 when MaxRows=1 would prune it.
	pinned, err := store.Prune(t.Context(), PruneRequest{MaxAge: 24 * time.Hour, MaxRows: 1, MinPinnedSeq: 2, Now: now})
	if err != nil || pinned.Pruned != 0 || pinned.PrunedThrough != 1 {
		t.Fatalf("pinned MaxRows prune = %+v, err=%v; want (0, 1)", pinned, err)
	}

	// MaxRows=1 without pin still works independently and prunes seq 2, keeping newest row seq 3.
	byRows, err := store.Prune(t.Context(), PruneRequest{MaxAge: 24 * time.Hour, MaxRows: 1, Now: now})
	if err != nil || byRows.Pruned != 1 || byRows.PrunedThrough != 2 {
		t.Fatalf("MaxRows independent prune = %+v, err=%v; want (1, 2)", byRows, err)
	}

	// Once now advances past seq 3's age, all remaining expired rows are reaped cleanly.
	finalRes, err := store.Prune(t.Context(), PruneRequest{MaxAge: 24 * time.Hour, Now: now.Add(48 * time.Hour)})
	if err != nil || finalRes.Pruned != 1 || finalRes.PrunedThrough != 3 {
		t.Fatalf("final MaxAge prune = %+v, err=%v; want (1, 3)", finalRes, err)
	}
}

type fileDigest struct {
	name string
	size int64
	hash string
}

func snapshotDir(t *testing.T, dir string) []fileDigest {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]fileDigest, 0, len(entries))
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		out = append(out, fileDigest{
			name: entry.Name(),
			size: info.Size(),
			hash: hex.EncodeToString(sum[:]),
		})
	}
	return out
}

func TestPruneDryRunZeroWriteSideEffects(t *testing.T) {
	// 1. Non-existent directory: returns zero and creates nothing.
	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	res, err := PruneDryRun(t.Context(), missingDir, PruneRequest{MaxRows: 1})
	if err != nil || res.Pruned != 0 || res.PrunedThrough != 0 {
		t.Fatalf("PruneDryRun(missing dir) = %+v, err=%v", res, err)
	}
	if _, statErr := os.Stat(missingDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("PruneDryRun created missing dir: statErr=%v", statErr)
	}

	// 2. Existing empty directory without events.sqlite: returns zero and creates no file.
	emptyDir := t.TempDir()
	res, err = PruneDryRun(t.Context(), emptyDir, PruneRequest{MaxRows: 1})
	if err != nil || res.Pruned != 0 || res.PrunedThrough != 0 {
		t.Fatalf("PruneDryRun(empty dir) = %+v, err=%v", res, err)
	}
	if got := snapshotDir(t, emptyDir); len(got) != 0 {
		t.Fatalf("PruneDryRun created files in empty dir: %+v", got)
	}

	// 3. Cleanly closed WAL database: counts exact prunable rows and modifies zero files/bytes.
	dir := t.TempDir()
	now := time.Date(2026, 12, 14, 17, 0, 0, 0, time.UTC)
	store, err := Open(dir, fixedClock(now))
	if err != nil {
		t.Fatal(err)
	}
	for i := range 6 {
		_, err := store.AppendBatch(t.Context(), []Record{
			{Event: api.Event{
				ProjectID: "p-1",
				Kind:      api.EventTaskChanged,
				Type:      api.EventTypeTaskCreated,
				At:        now.Add(-time.Duration(6-i) * 24 * time.Hour),
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	before := snapshotDir(t, dir)
	if len(before) != 1 || before[0].name != filename {
		t.Fatalf("expected clean WAL close leaving only events.sqlite, got %+v", before)
	}

	plan, err := PruneDryRun(t.Context(), dir, PruneRequest{
		MaxAge:       72 * time.Hour,
		MaxRows:      2,
		MinPinnedSeq: 4,
		Now:          now,
	})
	if err != nil {
		t.Fatalf("PruneDryRun(existing db): %v", err)
	}
	// MaxRows=2 would prune seqs 1..4, clamped by MinPinnedSeq=4 -> seqs 1..3 (3 rows).
	if plan.Pruned != 3 || plan.PrunedThrough != 3 {
		t.Fatalf("PruneDryRun plan = %+v; want (3, 3)", plan)
	}

	after := snapshotDir(t, dir)
	if !slices.Equal(before, after) {
		t.Fatalf("PruneDryRun modified directory files or bytes:\nbefore=%+v\nafter =%+v", before, after)
	}

	// 4. Corrupt DB fails PruneDryRun with ErrCorrupt without modifying bytes.
	corruptDir := t.TempDir()
	corruptPath := filepath.Join(corruptDir, filename)
	if err := os.WriteFile(corruptPath, []byte("not-sqlite"), 0o600); err != nil {
		t.Fatal(err)
	}
	beforeCorrupt := snapshotDir(t, corruptDir)
	if _, err := PruneDryRun(t.Context(), corruptDir, PruneRequest{MaxRows: 1}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("PruneDryRun(corrupt) = %v; want ErrCorrupt", err)
	}
	if afterCorrupt := snapshotDir(t, corruptDir); !slices.Equal(beforeCorrupt, afterCorrupt) {
		t.Fatalf("PruneDryRun modified corrupt directory")
	}

	// 5. Offline WAL snapshot without -shm: reads committed WAL frames with zero source modifications.
	walSrcDir := t.TempDir()
	walSrcStore, err := Open(walSrcDir, fixedClock(now))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := walSrcStore.AppendBatch(t.Context(), []Record{
		{Event: api.Event{ProjectID: "p-1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, At: now.Add(-72 * time.Hour)}},
	}); err != nil {
		walSrcStore.Close()
		t.Fatal(err)
	}
	if _, err := walSrcStore.writer.ExecContext(t.Context(), "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		walSrcStore.Close()
		t.Fatal(err)
	}
	if _, err := walSrcStore.writer.ExecContext(t.Context(), "PRAGMA wal_autocheckpoint = 0"); err != nil {
		walSrcStore.Close()
		t.Fatal(err)
	}
	// Commit 2 more expired events and 1 fresh event strictly in -wal.
	if _, err := walSrcStore.AppendBatch(t.Context(), []Record{
		{Event: api.Event{ProjectID: "p-1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, At: now.Add(-48 * time.Hour)}},
		{Event: api.Event{ProjectID: "p-1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, At: now.Add(-36 * time.Hour)}},
		{Event: api.Event{ProjectID: "p-1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskMoved, At: now}},
	}); err != nil {
		walSrcStore.Close()
		t.Fatal(err)
	}
	offlineWALDir := t.TempDir()
	offlineWALWithSHMDir := t.TempDir()
	for _, suffix := range []string{"", "-wal"} {
		raw, err := os.ReadFile(filepath.Join(walSrcDir, filename+suffix))
		if err != nil {
			walSrcStore.Close()
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(offlineWALDir, filename+suffix), raw, 0o600); err != nil {
			walSrcStore.Close()
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(offlineWALWithSHMDir, filename+suffix), raw, 0o600); err != nil {
			walSrcStore.Close()
			t.Fatal(err)
		}
	}
	shmRaw, err := os.ReadFile(filepath.Join(walSrcDir, filename+"-shm"))
	if err != nil {
		walSrcStore.Close()
		t.Fatal(err)
	}
	if len(shmRaw) == 0 {
		walSrcStore.Close()
		t.Fatal("expected non-empty -shm in live WAL fixture")
	}
	if err := os.WriteFile(filepath.Join(offlineWALWithSHMDir, filename+"-shm"), shmRaw, 0o600); err != nil {
		walSrcStore.Close()
		t.Fatal(err)
	}
	if err := walSrcStore.Close(); err != nil {
		t.Fatal(err)
	}

	beforeOfflineWAL := snapshotDir(t, offlineWALDir)
	if len(beforeOfflineWAL) != 2 {
		t.Fatalf("offline WAL fixture should have exactly 2 files (main + -wal), got %+v", beforeOfflineWAL)
	}
	beforeOfflineWALWithSHM := snapshotDir(t, offlineWALWithSHMDir)
	if len(beforeOfflineWALWithSHM) != 3 {
		t.Fatalf("offline WAL+SHM fixture should have exactly 3 files (main + -wal + -shm), got %+v", beforeOfflineWALWithSHM)
	}
	// Make TMPDIR unwritable to prove offline WAL dry-run creates zero temp files.
	unwritableTmp := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(unwritableTmp, []byte("block"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Run("offline_wal_unwritable_tmpdir", func(t *testing.T) {
		t.Setenv("TMPDIR", unwritableTmp)
		t.Setenv("TMP", unwritableTmp)
		t.Setenv("TEMP", unwritableTmp)

		offlinePlan, err := PruneDryRun(t.Context(), offlineWALDir, PruneRequest{MaxAge: 24 * time.Hour, Now: now})
		if err != nil || offlinePlan.Pruned != 3 || offlinePlan.PrunedThrough != 3 {
			t.Fatalf("PruneDryRun(offline WAL, unwritable TMPDIR) = %+v, err=%v; want (3, 3)", offlinePlan, err)
		}
		afterOfflineWAL := snapshotDir(t, offlineWALDir)
		if !slices.Equal(beforeOfflineWAL, afterOfflineWAL) {
			t.Fatalf("PruneDryRun modified offline WAL source directory (e.g. created -shm):\nbefore=%+v\nafter =%+v", beforeOfflineWAL, afterOfflineWAL)
		}
	})

	// 5b. Offline crash copy retaining main + -wal + -shm must remain byte-identical (zero -shm truncation or writes).
	t.Run("offline_wal_with_shm_unwritable_tmpdir", func(t *testing.T) {
		t.Setenv("TMPDIR", unwritableTmp)
		t.Setenv("TMP", unwritableTmp)
		t.Setenv("TEMP", unwritableTmp)

		offlinePlan, err := PruneDryRun(t.Context(), offlineWALWithSHMDir, PruneRequest{MaxAge: 24 * time.Hour, Now: now})
		if err != nil || offlinePlan.Pruned != 3 || offlinePlan.PrunedThrough != 3 {
			t.Fatalf("PruneDryRun(offline WAL+SHM, unwritable TMPDIR) = %+v, err=%v; want (3, 3)", offlinePlan, err)
		}
		afterOfflineWALWithSHM := snapshotDir(t, offlineWALWithSHMDir)
		if !slices.Equal(beforeOfflineWALWithSHM, afterOfflineWALWithSHM) {
			t.Fatalf("PruneDryRun modified offline WAL+SHM source file set:\nbefore=%+v\nafter =%+v", beforeOfflineWALWithSHM, afterOfflineWALWithSHM)
		}
	})

	// 6. Active WAL database (with -wal and -shm present) reads uncheckpointed rows cleanly
	// without touching -shm or requiring a writable temp directory.
	t.Run("active_wal_database", func(t *testing.T) {
		liveDir := t.TempDir()
		t.Setenv("TMPDIR", unwritableTmp)
		t.Setenv("TMP", unwritableTmp)
		t.Setenv("TEMP", unwritableTmp)
		liveStore, err := Open(liveDir, fixedClock(now))
		if err != nil {
			t.Fatal(err)
		}
		defer liveStore.Close()
		if _, err := liveStore.AppendBatch(t.Context(), []Record{
			{Event: api.Event{ProjectID: "p-1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, At: now.Add(-48 * time.Hour)}},
			{Event: api.Event{ProjectID: "p-1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskMoved, At: now}},
		}); err != nil {
			t.Fatal(err)
		}

		// Record stat metadata (without opening -shm) so we can confirm PruneDryRun does not mutate sidecars.
		type fileMeta struct {
			size  int64
			modNS int64
		}
		statSet := func() map[string]fileMeta {
			out := make(map[string]fileMeta)
			for _, suffix := range []string{"", "-wal", "-shm"} {
				info, err := os.Stat(filepath.Join(liveDir, filename+suffix))
				if err != nil {
					t.Fatalf("stat %s%s: %v", filename, suffix, err)
				}
				out[filename+suffix] = fileMeta{size: info.Size(), modNS: info.ModTime().UnixNano()}
			}
			return out
		}
		beforeMeta := statSet()

		livePlan, err := PruneDryRun(t.Context(), liveDir, PruneRequest{MaxAge: 24 * time.Hour, Now: now})
		if err != nil || livePlan.Pruned != 1 || livePlan.PrunedThrough != 1 {
			t.Fatalf("PruneDryRun(live WAL) = %+v, err=%v; want (1, 1)", livePlan, err)
		}
		afterMeta := statSet()
		for name, want := range beforeMeta {
			if got := afterMeta[name]; got != want {
				t.Fatalf("PruneDryRun mutated active file %s metadata: before=%+v after=%+v", name, want, got)
			}
		}
		// Ensure the live store can still write and close cleanly afterward.
		if _, err := liveStore.AppendBatch(t.Context(), []Record{
			{Event: api.Event{ProjectID: "p-1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskDocumentUpdated, At: now}},
		}); err != nil {
			t.Fatalf("liveStore.AppendBatch after PruneDryRun: %v", err)
		}
		if err := liveStore.Close(); err != nil {
			t.Fatalf("liveStore.Close after PruneDryRun: %v", err)
		}
	})
}

func TestPruneDryRunCheckpointInterleavings(t *testing.T) {
	now := time.Date(2026, 12, 14, 17, 30, 0, 0, time.UTC)

	t.Run("active_db_concurrent_close_checkpoint_returns_retryable_error", func(t *testing.T) {
		dir := t.TempDir()
		store, err := Open(dir, fixedClock(now))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.writer.ExecContext(t.Context(), "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			store.Close()
			t.Fatal(err)
		}
		if _, err := store.writer.ExecContext(t.Context(), "PRAGMA wal_autocheckpoint = 0"); err != nil {
			store.Close()
			t.Fatal(err)
		}
		// Commit 2 expired events + 1 fresh event strictly in -wal while store stays live.
		if _, err := store.AppendBatch(t.Context(), []Record{
			{Event: api.Event{ProjectID: "p-1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, At: now.Add(-48 * time.Hour)}},
			{Event: api.Event{ProjectID: "p-1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, At: now.Add(-36 * time.Hour)}},
			{Event: api.Event{ProjectID: "p-1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskMoved, At: now}},
		}); err != nil {
			store.Close()
			t.Fatal(err)
		}

		// Deterministically run store.Close() (TRUNCATE checkpoint) synchronously
		// between opening mainFile and opening -wal so no sleep is involved.
		hookTriggered := false
		origHook := beforeOverlayWALOpenHook
		t.Cleanup(func() { beforeOverlayWALOpenHook = origHook })
		beforeOverlayWALOpenHook = func() {
			hookTriggered = true
			if err := store.Close(); err != nil {
				t.Errorf("concurrent store.Close(): %v", err)
			}
		}

		if _, err := PruneDryRun(t.Context(), dir, PruneRequest{MaxAge: 24 * time.Hour, Now: now}); !errors.Is(err, ErrSnapshotChanged) {
			t.Fatalf("PruneDryRun(active mid-read Close checkpoint) = %v; want ErrSnapshotChanged", err)
		}
		if !hookTriggered {
			t.Fatal("expected deterministic checkpoint hook to execute during PruneDryRun")
		}

		// Retrying after the checkpoint completes returns the exact count.
		beforeOverlayWALOpenHook = nil
		retryPlan, err := PruneDryRun(t.Context(), dir, PruneRequest{MaxAge: 24 * time.Hour, Now: now})
		if err != nil || retryPlan.Pruned != 2 || retryPlan.PrunedThrough != 2 {
			t.Fatalf("PruneDryRun retry after active Close = %+v, err=%v; want (2, 2)", retryPlan, err)
		}
	})

	t.Run("offline_wal_returns_retryable_error_when_checkpointed_mid_read", func(t *testing.T) {
		srcDir := t.TempDir()
		srcStore, err := Open(srcDir, fixedClock(now))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := srcStore.writer.ExecContext(t.Context(), "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			srcStore.Close()
			t.Fatal(err)
		}
		if _, err := srcStore.writer.ExecContext(t.Context(), "PRAGMA wal_autocheckpoint = 0"); err != nil {
			srcStore.Close()
			t.Fatal(err)
		}
		if _, err := srcStore.AppendBatch(t.Context(), []Record{
			{Event: api.Event{ProjectID: "p-1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, At: now.Add(-48 * time.Hour)}},
			{Event: api.Event{ProjectID: "p-1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, At: now.Add(-36 * time.Hour)}},
			{Event: api.Event{ProjectID: "p-1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskMoved, At: now}},
		}); err != nil {
			srcStore.Close()
			t.Fatal(err)
		}

		// Stage an offline WAL directory (main + -wal, no -shm).
		offlineDir := t.TempDir()
		for _, suffix := range []string{"", "-wal"} {
			raw, err := os.ReadFile(filepath.Join(srcDir, filename+suffix))
			if err != nil {
				srcStore.Close()
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(offlineDir, filename+suffix), raw, 0o600); err != nil {
				srcStore.Close()
				t.Fatal(err)
			}
		}
		if err := srcStore.Close(); err != nil {
			t.Fatal(err)
		}

		// Deterministically checkpoint and remove -wal between opening mainFile and opening walFile.
		origHook := beforeOverlayWALOpenHook
		t.Cleanup(func() { beforeOverlayWALOpenHook = origHook })
		beforeOverlayWALOpenHook = func() {
			db, err := sql.Open("sqlite", sqliteFileURI(filepath.Join(offlineDir, filename), "mode=rw&_pragma=busy_timeout(5000)"))
			if err != nil {
				t.Errorf("checkpoint open: %v", err)
				return
			}
			if _, err := db.ExecContext(t.Context(), "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
				t.Errorf("checkpoint exec: %v", err)
			}
			if err := db.Close(); err != nil {
				t.Errorf("checkpoint close: %v", err)
			}
		}

		if _, err := PruneDryRun(t.Context(), offlineDir, PruneRequest{MaxAge: 24 * time.Hour, Now: now}); !errors.Is(err, ErrSnapshotChanged) {
			t.Fatalf("PruneDryRun(mid-read checkpoint) = %v; want ErrSnapshotChanged", err)
		}

		// Retrying after the checkpoint settles returns the exact count.
		beforeOverlayWALOpenHook = nil
		retryPlan, err := PruneDryRun(t.Context(), offlineDir, PruneRequest{MaxAge: 24 * time.Hour, Now: now})
		if err != nil || retryPlan.Pruned != 2 || retryPlan.PrunedThrough != 2 {
			t.Fatalf("PruneDryRun retry = %+v, err=%v; want (2, 2)", retryPlan, err)
		}
	})
}

func TestHotRollbackJournalReadOnlyRecovery(t *testing.T) {
	now := time.Date(2026, 12, 14, 18, 0, 0, 0, time.UTC)
	srcDir := t.TempDir()
	store, err := Open(srcDir, fixedClock(now))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendBatch(t.Context(), []Record{
		{Event: api.Event{ProjectID: "p-1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, At: now.Add(-48 * time.Hour)}},
		{Event: api.Event{ProjectID: "p-1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, At: now.Add(-36 * time.Hour)}},
		{Event: api.Event{ProjectID: "p-1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskMoved, At: now}},
	}); err != nil {
		store.Close()
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	// Switch to rollback journal mode with a tiny cache so an uncommitted
	// transaction spills dirty pages into the main DB while writing original
	// pages into events.sqlite-journal.
	rawDB, err := sql.Open("sqlite", sqliteFileURI(filepath.Join(srcDir, filename), "mode=rw&_pragma=journal_mode(DELETE)&_pragma=synchronous(FULL)&_pragma=cache_size(1)"))
	if err != nil {
		t.Fatal(err)
	}
	rawDB.SetMaxOpenConns(1)
	tx, err := rawDB.BeginTx(t.Context(), nil)
	if err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(t.Context(), "DELETE FROM events"); err != nil {
		tx.Rollback()
		rawDB.Close()
		t.Fatal(err)
	}
	largeData := `{"pad":"` + strings.Repeat("x", 2048) + `"}`
	for i := range 80 {
		if _, err := tx.ExecContext(t.Context(),
			`INSERT INTO events (outbox_id, at, at_ns, project_id, kind, type, task_id, data)
			 VALUES (?, ?, ?, 'p-1', 'task_changed', 'task.document_updated', ?, ?)`,
			fmt.Sprintf("uncommitted-%d", i), now.Format(time.RFC3339Nano), now.UnixNano(), fmt.Sprintf("uncommitted-%d", i), largeData,
		); err != nil {
			tx.Rollback()
			rawDB.Close()
			t.Fatal(err)
		}
	}

	mainBytes, err := os.ReadFile(filepath.Join(srcDir, filename))
	if err != nil {
		tx.Rollback()
		rawDB.Close()
		t.Fatal(err)
	}
	journalBytes, err := os.ReadFile(filepath.Join(srcDir, filename+"-journal"))
	if err != nil {
		tx.Rollback()
		rawDB.Close()
		t.Fatal(err)
	}
	_ = tx.Rollback()
	if err := rawDB.Close(); err != nil {
		t.Fatal(err)
	}

	if len(journalBytes) < 512 || !bytes.Equal(journalBytes[:8], rollbackJournalMagic[:]) {
		t.Fatalf("expected non-empty hot rollback journal with magic header, got len=%d", len(journalBytes))
	}

	// Prove non-vacuity: the main DB alone (without applying -journal) does not
	// reflect the committed 2-prunable-events state because dirty pages spilled.
	mainOnlyDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(mainOnlyDir, filename), mainBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if mainOnlyPlan, mainOnlyErr := PruneDryRun(t.Context(), mainOnlyDir, PruneRequest{MaxAge: 24 * time.Hour, Now: now}); mainOnlyErr == nil && mainOnlyPlan.Pruned == 2 && mainOnlyPlan.PrunedThrough == 2 {
		t.Fatalf("main-only fixture unexpectedly matched committed state (%+v); dirty pages did not spill to main DB", mainOnlyPlan)
	}

	// Stage two offline copies with both main DB and hot -journal.
	dryRunDir := t.TempDir()
	reopenDir := t.TempDir()
	for _, dst := range []string{dryRunDir, reopenDir} {
		if err := os.WriteFile(filepath.Join(dst, filename), mainBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, filename+"-journal"), journalBytes, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	unwritableTmp := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(unwritableTmp, []byte("block"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", unwritableTmp)
	t.Setenv("TMP", unwritableTmp)
	t.Setenv("TEMP", unwritableTmp)

	before := snapshotDir(t, dryRunDir)
	plan, err := PruneDryRun(t.Context(), dryRunDir, PruneRequest{MaxAge: 24 * time.Hour, Now: now})
	if err != nil || plan.Pruned != 2 || plan.PrunedThrough != 2 {
		t.Fatalf("PruneDryRun(hot rollback journal) = %+v, err=%v; want (2, 2)", plan, err)
	}
	after := snapshotDir(t, dryRunDir)
	if !slices.Equal(before, after) {
		t.Fatalf("PruneDryRun modified hot rollback journal directory:\nbefore=%+v\nafter =%+v", before, after)
	}

	// Open startup probe must roll back the hot journal in memory (not report
	// ErrCorrupt) and let SQLite recover the 3 committed events cleanly.
	reopened, err := Open(reopenDir, fixedClock(now))
	if err != nil {
		t.Fatalf("Open(hot rollback journal): %v", err)
	}
	defer reopened.Close()
	hist, err := reopened.QueryHistory(t.Context(), HistoryRequest{Order: "asc", Limit: 100})
	if err != nil {
		t.Fatalf("QueryHistory after hot rollback journal recovery: %v", err)
	}
	if len(hist.Events) != 3 || hist.Events[0].Seq != 1 || hist.Events[1].Seq != 2 || hist.Events[2].Seq != 3 {
		t.Fatalf("recovered events = %+v; want 3 committed events (seqs 1..3)", hist.Events)
	}
}

func TestResetCorruptExistingAndAbsentDB(t *testing.T) {
	now := time.Date(2026, 12, 14, 18, 30, 45, 0, time.UTC)

	// 1. Absent DB: backupPath is empty, initializes fresh Schema v1 DB with new epoch.
	absentDir := filepath.Join(t.TempDir(), "fresh")
	backup, epoch, err := ResetCorrupt(absentDir, now)
	if err != nil {
		t.Fatalf("ResetCorrupt(absent): %v", err)
	}
	if backup != "" || len(epoch) != 32 {
		t.Fatalf("ResetCorrupt(absent) = (%q, %q); want empty backup and 32-hex epoch", backup, epoch)
	}
	reopened, err := Open(absentDir, fixedClock(now))
	if err != nil {
		t.Fatalf("Open after absent ResetCorrupt: %v", err)
	}
	if reopened.Epoch() != epoch {
		t.Fatalf("reopened epoch = %q; want %q", reopened.Epoch(), epoch)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}

	// 2. Existing corrupt DB + sidecars: moves all to .corrupt-<ts> and creates fresh epoch.
	corruptDir := t.TempDir()
	dbPath := filepath.Join(corruptDir, filename)
	if err := os.WriteFile(dbPath, []byte("corrupt-main"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dbPath+"-wal", []byte("corrupt-wal"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dbPath+"-shm", []byte("corrupt-shm"), 0o600); err != nil {
		t.Fatal(err)
	}

	backup1, epoch1, err := ResetCorrupt(corruptDir, now)
	if err != nil {
		t.Fatalf("ResetCorrupt(corrupt): %v", err)
	}
	wantBackup := filepath.Join(corruptDir, "events.sqlite.corrupt-20261214T183045Z")
	if backup1 != wantBackup || len(epoch1) != 32 {
		t.Fatalf("ResetCorrupt(corrupt) = (%q, %q); want (%q, 32-hex)", backup1, epoch1, wantBackup)
	}
	for suffix, want := range map[string]string{"": "corrupt-main", "-wal": "corrupt-wal", "-shm": "corrupt-shm"} {
		got, err := os.ReadFile(backup1 + suffix)
		if err != nil || string(got) != want {
			t.Fatalf("backup%s = %q, err=%v; want %q", suffix, got, err, want)
		}
	}

	// Calling ResetCorrupt again in the same second avoids colliding with the first backup.
	backup2, epoch2, err := ResetCorrupt(corruptDir, now)
	if err != nil {
		t.Fatalf("second ResetCorrupt: %v", err)
	}
	if backup2 != wantBackup+"-1" || epoch2 == epoch1 || len(epoch2) != 32 {
		t.Fatalf("second ResetCorrupt = (%q, %q); want (%q, distinct 32-hex)", backup2, epoch2, wantBackup+"-1")
	}

	s2, err := Open(corruptDir, fixedClock(now))
	if err != nil {
		t.Fatalf("Open after second ResetCorrupt: %v", err)
	}
	defer s2.Close()
	if s2.Epoch() != epoch2 {
		t.Fatalf("reopened epoch = %q; want %q", s2.Epoch(), epoch2)
	}
}

func TestResetCorruptPartialRenameRollbackAndFailure(t *testing.T) {
	now := time.Date(2026, 12, 14, 18, 30, 45, 0, time.UTC)
	injectedErr := errors.New("injected sidecar busy")

	t.Run("rollback_restores_full_set_for_clean_retry", func(t *testing.T) {
		dir := t.TempDir()
		dbPath := filepath.Join(dir, filename)
		if err := os.WriteFile(dbPath, []byte("main-bytes"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dbPath+"-wal", []byte("wal-bytes"), 0o600); err != nil {
			t.Fatal(err)
		}
		before := snapshotDir(t, dir)

		origRename := renameFile
		t.Cleanup(func() { renameFile = origRename })
		renameFile = func(oldpath, newpath string) error {
			if oldpath == dbPath+"-wal" {
				return injectedErr
			}
			return origRename(oldpath, newpath)
		}

		backup, epoch, err := ResetCorrupt(dir, now)
		if !errors.Is(err, injectedErr) || backup != "" || epoch != "" {
			t.Fatalf("ResetCorrupt(failed sidecar) = (%q, %q, %v); want empty backup/epoch and injectedErr", backup, epoch, err)
		}
		after := snapshotDir(t, dir)
		if !slices.Equal(before, after) {
			t.Fatalf("failed ResetCorrupt did not roll back cleanly:\nbefore=%+v\nafter =%+v", before, after)
		}

		// Retry after fault clears keeps the entire file set under one backup prefix.
		renameFile = origRename
		backup, epoch, err = ResetCorrupt(dir, now)
		if err != nil {
			t.Fatalf("retry ResetCorrupt: %v", err)
		}
		wantBackup := filepath.Join(dir, "events.sqlite.corrupt-20261214T183045Z")
		if backup != wantBackup || len(epoch) != 32 {
			t.Fatalf("retry ResetCorrupt = (%q, %q); want (%q, 32-hex)", backup, epoch, wantBackup)
		}
		for suffix, want := range map[string]string{"": "main-bytes", "-wal": "wal-bytes"} {
			got, err := os.ReadFile(backup + suffix)
			if err != nil || string(got) != want {
				t.Fatalf("retry backup%s = %q, err=%v; want %q", suffix, got, err, want)
			}
		}
	})

	t.Run("rollback_failure_reports_actual_backup_and_remaining", func(t *testing.T) {
		dir := t.TempDir()
		dbPath := filepath.Join(dir, filename)
		if err := os.WriteFile(dbPath, []byte("main-bytes"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dbPath+"-wal", []byte("wal-bytes"), 0o600); err != nil {
			t.Fatal(err)
		}

		rbErr := errors.New("injected rollback failure")
		origRename := renameFile
		t.Cleanup(func() { renameFile = origRename })
		renameFile = func(oldpath, newpath string) error {
			if oldpath == dbPath+"-wal" {
				return injectedErr
			}
			if newpath == dbPath {
				return rbErr
			}
			return origRename(oldpath, newpath)
		}

		wantBackup := filepath.Join(dir, "events.sqlite.corrupt-20261214T183045Z")
		backup, epoch, err := ResetCorrupt(dir, now)
		if !errors.Is(err, injectedErr) || !errors.Is(err, rbErr) {
			t.Fatalf("err = %v; want both injectedErr and rbErr", err)
		}
		if backup != wantBackup || epoch != "" {
			t.Fatalf("backup=%q epoch=%q; want backup=%q empty epoch", backup, epoch, wantBackup)
		}
		if !strings.Contains(err.Error(), wantBackup) || !strings.Contains(err.Error(), dbPath+"-wal") {
			t.Fatalf("error missing backed-up or remaining path details: %v", err)
		}
	})
}
