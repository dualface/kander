package eventstore

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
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

	// 5. Active WAL database (with -wal present) reads uncheckpointed rows cleanly.
	liveDir := t.TempDir()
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
	livePlan, err := PruneDryRun(t.Context(), liveDir, PruneRequest{MaxAge: 24 * time.Hour, Now: now})
	if err != nil || livePlan.Pruned != 1 || livePlan.PrunedThrough != 1 {
		t.Fatalf("PruneDryRun(live WAL) = %+v, err=%v; want (1, 1)", livePlan, err)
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
