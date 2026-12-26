package eventstore

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
)

type syntheticWALFrame struct {
	pgno   uint32
	dbSize uint32
	tag    byte
}

func writeSyntheticWAL(t *testing.T, pageSize int64, frames []syntheticWALFrame) (string, []int64) {
	t.Helper()
	const (
		salt1 = uint32(0x11223344)
		salt2 = uint32(0x55667788)
	)
	hdr := make([]byte, walHeaderSize)
	binary.BigEndian.PutUint32(hdr[0:4], walMagicLE)
	binary.BigEndian.PutUint32(hdr[4:8], walFormatVersion)
	binary.BigEndian.PutUint32(hdr[8:12], uint32(pageSize))
	binary.BigEndian.PutUint32(hdr[12:16], 1)
	binary.BigEndian.PutUint32(hdr[16:20], salt1)
	binary.BigEndian.PutUint32(hdr[20:24], salt2)
	s0, s1 := walChecksum(hdr[0:24], 0, 0, false)
	binary.BigEndian.PutUint32(hdr[24:28], s0)
	binary.BigEndian.PutUint32(hdr[28:32], s1)

	frameSize := walFrameHdrSize + pageSize
	out := make([]byte, 0, walHeaderSize+int64(len(frames))*frameSize)
	out = append(out, hdr...)
	offsets := make([]int64, len(frames))

	for i, f := range frames {
		fh := make([]byte, walFrameHdrSize)
		binary.BigEndian.PutUint32(fh[0:4], f.pgno)
		binary.BigEndian.PutUint32(fh[4:8], f.dbSize)
		binary.BigEndian.PutUint32(fh[8:12], salt1)
		binary.BigEndian.PutUint32(fh[12:16], salt2)
		pd := make([]byte, pageSize)
		pd[0] = f.tag
		s0, s1 = walChecksum(fh[0:8], s0, s1, false)
		s0, s1 = walChecksum(pd, s0, s1, false)
		binary.BigEndian.PutUint32(fh[16:20], s0)
		binary.BigEndian.PutUint32(fh[20:24], s1)
		offsets[i] = int64(len(out)) + walFrameHdrSize
		out = append(out, fh...)
		out = append(out, pd...)
	}

	walPath := filepath.Join(t.TempDir(), "synthetic.sqlite-wal")
	if err := os.WriteFile(walPath, out, 0o600); err != nil {
		t.Fatal(err)
	}
	return walPath, offsets
}

func TestParseCommittedWALFramesGrowthShrinkAndOutOfRange(t *testing.T) {
	const pageSize int64 = 4096

	t.Run("growing_commits_filter_out_of_range_pending_frames", func(t *testing.T) {
		pruneVisits := 0
		origHook := onWALCommittedPruneVisitHook
		t.Cleanup(func() { onWALCommittedPruneVisitHook = origHook })
		onWALCommittedPruneVisitHook = func() { pruneVisits++ }

		frames := []syntheticWALFrame{
			{pgno: 1, dbSize: 0, tag: 1},
			{pgno: 2, dbSize: 0, tag: 2},
			{pgno: 6, dbSize: 0, tag: 6},
			{pgno: 4, dbSize: 4, tag: 4},
			{pgno: 2, dbSize: 0, tag: 22},
			{pgno: 5, dbSize: 0, tag: 5},
			{pgno: 9, dbSize: 0, tag: 9},
			{pgno: 6, dbSize: 6, tag: 66},
			{pgno: 3, dbSize: 0, tag: 3},
		}
		walPath, offsets := writeSyntheticWAL(t, pageSize, frames)
		f, err := os.Open(walPath)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			t.Fatal(err)
		}

		committed, dbPages, err := parseCommittedWALFrames(f, info.Size(), pageSize)
		if err != nil {
			t.Fatalf("parseCommittedWALFrames: %v", err)
		}
		if dbPages != 6 {
			t.Fatalf("committedDBPages = %d; want 6", dbPages)
		}
		if pruneVisits != 0 {
			t.Fatalf("growing WAL commits visited %d committed entries during prune; want 0", pruneVisits)
		}
		want := map[uint32]int64{
			1: offsets[0],
			2: offsets[4],
			4: offsets[3],
			5: offsets[5],
			6: offsets[7],
		}
		if len(committed) != len(want) {
			t.Fatalf("committed = %+v; want %+v", committed, want)
		}
		for pgno, wantOff := range want {
			if gotOff, ok := committed[pgno]; !ok || gotOff != wantOff {
				t.Fatalf("committed[%d] = (%d, %v); want (%d, true)", pgno, gotOff, ok, wantOff)
			}
		}
	})

	t.Run("shrinking_commit_prunes_truncated_pages", func(t *testing.T) {
		pruneVisits := 0
		origHook := onWALCommittedPruneVisitHook
		t.Cleanup(func() { onWALCommittedPruneVisitHook = origHook })
		onWALCommittedPruneVisitHook = func() { pruneVisits++ }

		frames := []syntheticWALFrame{
			{pgno: 1, dbSize: 0, tag: 1},
			{pgno: 2, dbSize: 0, tag: 2},
			{pgno: 4, dbSize: 0, tag: 4},
			{pgno: 6, dbSize: 6, tag: 6},
			{pgno: 1, dbSize: 0, tag: 11},
			{pgno: 5, dbSize: 0, tag: 55},
			{pgno: 3, dbSize: 3, tag: 33},
		}
		walPath, offsets := writeSyntheticWAL(t, pageSize, frames)
		f, err := os.Open(walPath)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			t.Fatal(err)
		}

		committed, dbPages, err := parseCommittedWALFrames(f, info.Size(), pageSize)
		if err != nil {
			t.Fatalf("parseCommittedWALFrames: %v", err)
		}
		if dbPages != 3 {
			t.Fatalf("committedDBPages = %d; want 3", dbPages)
		}
		if pruneVisits != 5 {
			t.Fatalf("shrinking WAL commit visited %d committed entries during prune; want 5", pruneVisits)
		}
		want := map[uint32]int64{
			1: offsets[4],
			2: offsets[1],
			3: offsets[6],
		}
		if len(committed) != len(want) {
			t.Fatalf("committed = %+v; want %+v", committed, want)
		}
		for pgno, wantOff := range want {
			if gotOff, ok := committed[pgno]; !ok || gotOff != wantOff {
				t.Fatalf("committed[%d] = (%d, %v); want (%d, true)", pgno, gotOff, ok, wantOff)
			}
		}
	})
}

func TestPruneDryRunMultiCommitGrowingAndShrinkingWAL(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	payload := json.RawMessage(`{"blob":"` + strings.Repeat("a", 3000) + `"}`)

	t.Run("multi_commit_growing_wal", func(t *testing.T) {
		srcDir := t.TempDir()
		store, err := Open(srcDir, fixedClock(now))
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

		for i := range 12 {
			ts := now
			if i < 7 {
				ts = now.Add(-48*time.Hour + time.Duration(i)*time.Minute)
			}
			if _, err := store.AppendBatch(t.Context(), []Record{{
				Event: api.Event{
					ProjectID: "p-grow",
					Kind:      api.EventTaskChanged,
					Type:      api.EventTypeTaskDocumentUpdated,
					At:        ts,
					Data:      payload,
				},
			}}); err != nil {
				store.Close()
				t.Fatal(err)
			}
		}

		offlineDir := t.TempDir()
		for _, suffix := range []string{"", "-wal"} {
			raw, err := os.ReadFile(filepath.Join(srcDir, filename+suffix))
			if err != nil {
				store.Close()
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(offlineDir, filename+suffix), raw, 0o600); err != nil {
				store.Close()
				t.Fatal(err)
			}
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}

		pruneVisits := 0
		origHook := onWALCommittedPruneVisitHook
		t.Cleanup(func() { onWALCommittedPruneVisitHook = origHook })
		onWALCommittedPruneVisitHook = func() { pruneVisits++ }

		before := snapshotDir(t, offlineDir)
		plan, err := PruneDryRun(t.Context(), offlineDir, PruneRequest{MaxAge: 24 * time.Hour, Now: now})
		if err != nil || plan.Pruned != 7 || plan.PrunedThrough != 7 {
			t.Fatalf("PruneDryRun(growing WAL) = %+v, err=%v; want (7, 7)", plan, err)
		}
		if pruneVisits != 0 {
			t.Fatalf("PruneDryRun(growing WAL) visited %d committed entries during prune; want 0", pruneVisits)
		}
		after := snapshotDir(t, offlineDir)
		if !slices.Equal(before, after) {
			t.Fatalf("PruneDryRun modified growing WAL directory")
		}
	})

	t.Run("shrinking_wal_truncation", func(t *testing.T) {
		srcDir := t.TempDir()
		store, err := Open(srcDir, fixedClock(now))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.writer.ExecContext(t.Context(), "PRAGMA auto_vacuum = FULL"); err != nil {
			store.Close()
			t.Fatal(err)
		}
		if _, err := store.writer.ExecContext(t.Context(), "VACUUM"); err != nil {
			store.Close()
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

		for i := range 20 {
			ts := now.Add(-72*time.Hour + time.Duration(i)*time.Minute)
			if i >= 18 {
				ts = now
			}
			if _, err := store.AppendBatch(t.Context(), []Record{{
				Event: api.Event{
					ProjectID: "p-shrink",
					Kind:      api.EventTaskChanged,
					Type:      api.EventTypeTaskDocumentUpdated,
					At:        ts,
					Data:      payload,
				},
			}}); err != nil {
				store.Close()
				t.Fatal(err)
			}
		}

		pruned, err := store.Prune(t.Context(), PruneRequest{MaxAge: 24 * time.Hour, Now: now})
		if err != nil || pruned.Pruned != 18 || pruned.PrunedThrough != 18 {
			store.Close()
			t.Fatalf("Prune before shrink snapshot = %+v, err=%v; want (18, 18)", pruned, err)
		}

		offlineDir := t.TempDir()
		for _, suffix := range []string{"", "-wal"} {
			raw, err := os.ReadFile(filepath.Join(srcDir, filename+suffix))
			if err != nil {
				store.Close()
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(offlineDir, filename+suffix), raw, 0o600); err != nil {
				store.Close()
				t.Fatal(err)
			}
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}

		walBytes, err := os.ReadFile(filepath.Join(offlineDir, filename+"-wal"))
		if err != nil {
			t.Fatal(err)
		}
		pageSize := int64(binary.BigEndian.Uint32(walBytes[8:12]))
		frameSize := walFrameHdrSize + pageSize
		var maxDBPages, lastDBPages uint32
		for off := int64(walHeaderSize); off+frameSize <= int64(len(walBytes)); off += frameSize {
			dbSize := binary.BigEndian.Uint32(walBytes[off+4 : off+8])
			if dbSize > 0 {
				if dbSize > maxDBPages {
					maxDBPages = dbSize
				}
				lastDBPages = dbSize
			}
		}
		if lastDBPages == 0 || lastDBPages >= maxDBPages {
			t.Fatalf("expected shrinking WAL commits (lastDBPages < maxDBPages), got last=%d max=%d", lastDBPages, maxDBPages)
		}

		pruneVisits := 0
		origHook := onWALCommittedPruneVisitHook
		t.Cleanup(func() { onWALCommittedPruneVisitHook = origHook })
		onWALCommittedPruneVisitHook = func() { pruneVisits++ }

		before := snapshotDir(t, offlineDir)
		plan, err := PruneDryRun(t.Context(), offlineDir, PruneRequest{MaxRows: 1, Now: now})
		if err != nil || plan.Pruned != 1 || plan.PrunedThrough != 19 {
			t.Fatalf("PruneDryRun(shrinking WAL) = %+v, err=%v; want (1, 19)", plan, err)
		}
		if pruneVisits == 0 {
			t.Fatalf("PruneDryRun(shrinking WAL) visited 0 committed entries during prune; want > 0")
		}
		after := snapshotDir(t, offlineDir)
		if !slices.Equal(before, after) {
			t.Fatalf("PruneDryRun modified shrinking WAL directory")
		}
	})
}
