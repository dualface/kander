package eventstore

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/fs"
)

func fixedClock(t time.Time) func() time.Time {
	return func() time.Time { return t }
}

func TestOpenFreshReopenAndClose(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	baseTime := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

	store, err := Open(dir, fixedClock(baseTime))
	if err != nil {
		t.Fatalf("Open fresh: %v", err)
	}
	epoch := store.Epoch()
	if len(epoch) != 32 {
		t.Fatalf("epoch %q length = %d; want 32 hex chars", epoch, len(epoch))
	}

	dbPath := filepath.Join(dir, filename)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Fatalf("events.sqlite mode = %#o; want 0600", mode)
		}
	}

	// Verify writer pragmas are active.
	var journalMode string
	if err := store.writer.QueryRowContext(t.Context(), "PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Fatalf("PRAGMA journal_mode = %q; want wal", journalMode)
	}
	var synchronous, busyTimeout, foreignKeys int
	if err := store.writer.QueryRowContext(t.Context(), "PRAGMA synchronous").Scan(&synchronous); err != nil {
		t.Fatal(err)
	}
	if synchronous != 2 { // FULL = 2
		t.Fatalf("PRAGMA synchronous = %d; want 2 (FULL)", synchronous)
	}
	if err := store.writer.QueryRowContext(t.Context(), "PRAGMA busy_timeout").Scan(&busyTimeout); err != nil {
		t.Fatal(err)
	}
	if busyTimeout != 5000 {
		t.Fatalf("PRAGMA busy_timeout = %d; want 5000", busyTimeout)
	}
	if err := store.writer.QueryRowContext(t.Context(), "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		t.Fatal(err)
	}
	if foreignKeys != 1 {
		t.Fatalf("PRAGMA foreign_keys = %d; want 1", foreignKeys)
	}

	// Verify all 5 required indexes exist.
	for _, idx := range []string{
		"idx_events_project_seq",
		"idx_events_type_seq",
		"idx_events_project_task_seq",
		"idx_events_project_group_seq",
		"idx_events_at_ns",
	} {
		var name string
		if err := store.reader.QueryRowContext(t.Context(), "SELECT name FROM sqlite_master WHERE type='index' AND name=?", idx).Scan(&name); err != nil {
			t.Fatalf("expected index %s missing: %v", idx, err)
		}
	}

	// Append and prune to advance pruned_through_seq before reopen.
	_, err = store.AppendBatch(t.Context(), []Record{
		{OutboxID: "op-1", Event: api.Event{Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, At: baseTime.Add(-48 * time.Hour)}},
		{OutboxID: "op-2", Event: api.Event{Kind: api.EventTaskChanged, Type: api.EventTypeTaskMoved, At: baseTime}},
	})
	if err != nil {
		t.Fatal(err)
	}
	pruned, err := store.Prune(t.Context(), PruneRequest{MaxAge: 24 * time.Hour, Now: baseTime})
	if err != nil {
		t.Fatal(err)
	}
	if pruned.Pruned != 1 || pruned.PrunedThrough != 1 {
		t.Fatalf("Prune = %+v; want Pruned=1, PrunedThrough=1", pruned)
	}

	// Close must be idempotent and clean up WAL.
	if err := store.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, _, err := store.HeadCursor(t.Context()); !errors.Is(err, ErrClosed) {
		t.Fatalf("HeadCursor after Close = %v; want ErrClosed", err)
	}
	if _, err := store.AppendBatch(t.Context(), []Record{{Event: api.Event{Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated}}}); !errors.Is(err, ErrClosed) {
		t.Fatalf("AppendBatch after Close = %v; want ErrClosed", err)
	}

	// Reopen preserves epoch and pruned_through_seq.
	reopened, err := Open(dir, fixedClock(baseTime))
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	if reopened.Epoch() != epoch {
		t.Fatalf("reopened epoch = %q; want %q", reopened.Epoch(), epoch)
	}
	hist, err := reopened.QueryHistory(t.Context(), HistoryRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if hist.Epoch != epoch || hist.PrunedThrough != 1 || hist.HeadSeq != 2 || len(hist.Events) != 1 || hist.Events[0].Seq != 2 {
		t.Fatalf("reopened history = %+v", hist)
	}
}

func TestOpenRejectsSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink test")
	}

	t.Run("data_dir_symlink", func(t *testing.T) {
		base := t.TempDir()
		realDir := filepath.Join(base, "real")
		if err := os.Mkdir(realDir, 0o700); err != nil {
			t.Fatal(err)
		}
		linkDir := filepath.Join(base, "link")
		if err := os.Symlink(realDir, linkDir); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(linkDir, nil); !errors.Is(err, fs.ErrUnsafe) {
			t.Fatalf("Open(symlink dir) = %v; want fs.ErrUnsafe", err)
		}
		if _, err := PruneDryRun(t.Context(), linkDir, PruneRequest{MaxRows: 1}); !errors.Is(err, fs.ErrUnsafe) {
			t.Fatalf("PruneDryRun(symlink dir) = %v; want fs.ErrUnsafe", err)
		}
		if _, _, err := ResetCorrupt(linkDir, time.Now()); !errors.Is(err, fs.ErrUnsafe) {
			t.Fatalf("ResetCorrupt(symlink dir) = %v; want fs.ErrUnsafe", err)
		}
	})

	for _, suffix := range sidecars {
		name := "db"
		if suffix != "" {
			name = "sidecar" + suffix
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "target.file")
			if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			linkPath := filepath.Join(dir, filename+suffix)
			if err := os.Symlink(target, linkPath); err != nil {
				t.Fatal(err)
			}
			if _, err := Open(dir, nil); !errors.Is(err, fs.ErrUnsafe) {
				t.Fatalf("Open(%s symlink) = %v; want fs.ErrUnsafe", name, err)
			}
			if _, err := PruneDryRun(t.Context(), dir, PruneRequest{MaxRows: 1}); !errors.Is(err, fs.ErrUnsafe) {
				t.Fatalf("PruneDryRun(%s symlink) = %v; want fs.ErrUnsafe", name, err)
			}
			if _, _, err := ResetCorrupt(dir, time.Now()); !errors.Is(err, fs.ErrUnsafe) {
				t.Fatalf("ResetCorrupt(%s symlink) = %v; want fs.ErrUnsafe", name, err)
			}
		})
	}
}

func TestOpenFailsFastOnCorruptDatabaseWithoutModifyingFile(t *testing.T) {
	t.Run("garbage_bytes", func(t *testing.T) {
		dir := t.TempDir()
		dbPath := filepath.Join(dir, filename)
		payload := []byte("definitely not a valid sqlite database file")
		if err := os.WriteFile(dbPath, payload, 0o600); err != nil {
			t.Fatal(err)
		}

		_, err := Open(dir, nil)
		if !errors.Is(err, ErrCorrupt) {
			t.Fatalf("Open(corrupt) = %v; want ErrCorrupt", err)
		}
		if !strings.Contains(err.Error(), dbPath) || !strings.Contains(err.Error(), recoveryHint) {
			t.Fatalf("corrupt error missing path or hint: %v", err)
		}

		after, readErr := os.ReadFile(dbPath)
		if readErr != nil {
			t.Fatalf("corrupt file was deleted or unreadable: %v", readErr)
		}
		if !bytes.Equal(after, payload) {
			t.Fatalf("corrupt file bytes were modified")
		}
	})

	t.Run("corrupted_btree_page", func(t *testing.T) {
		dir := t.TempDir()
		store, err := Open(dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		recs := make([]Record, 40)
		for i := range recs {
			recs[i] = Record{
				Event: api.Event{
					Kind: api.EventTaskChanged,
					Type: api.EventTypeTaskCreated,
					Data: []byte(`{"payload":"` + strings.Repeat("a", 200) + `"}`),
				},
			}
		}
		if _, err := store.AppendBatch(t.Context(), recs); err != nil {
			t.Fatal(err)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}

		dbPath := filepath.Join(dir, filename)
		raw, err := os.ReadFile(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) < 8192 {
			t.Fatalf("expected multi-page sqlite db, got %d bytes", len(raw))
		}
		// Corrupt the interior of page 2 while leaving the SQLite header intact.
		for i := 4096; i < 4096+512; i++ {
			raw[i] ^= 0xFF
		}
		if err := os.WriteFile(dbPath, raw, 0o600); err != nil {
			t.Fatal(err)
		}

		_, err = Open(dir, nil)
		if !errors.Is(err, ErrCorrupt) {
			t.Fatalf("Open(corrupted page) = %v; want ErrCorrupt", err)
		}
		after, readErr := os.ReadFile(dbPath)
		if readErr != nil || !bytes.Equal(after, raw) {
			t.Fatalf("corrupted page DB was modified or deleted on failed Open")
		}
	})
}

func TestOpenFailsFastOnUnsupportedSchemaVersion(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.writer.ExecContext(t.Context(), "UPDATE event_meta SET schema_version = 99 WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	dbPath := filepath.Join(dir, filename)
	before, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}

	_, err = Open(dir, nil)
	if !errors.Is(err, ErrUnsupportedSchema) {
		t.Fatalf("Open(schema 99) = %v; want ErrUnsupportedSchema", err)
	}
	after, err := os.ReadFile(dbPath)
	if err != nil || !bytes.Equal(after, before) {
		t.Fatalf("unsupported schema DB was modified or deleted on failed Open")
	}

	// Verify missing event_meta table also fails with ErrCorrupt.
	badDir := t.TempDir()
	badDBPath := filepath.Join(badDir, filename)
	rawDB, err := sql.Open("sqlite", sqliteFileURI(badDBPath, "mode=rwc"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.ExecContext(t.Context(), "CREATE TABLE unrelated (id INTEGER PRIMARY KEY)"); err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(badDir, nil); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Open(missing event_meta) = %v; want ErrCorrupt", err)
	}
}

func TestOpenRejectsUnsupportedSchemaInUncheckpointedWALWithoutModifyingFiles(t *testing.T) {
	liveDir := t.TempDir()
	store, err := Open(liveDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Disable auto-checkpoint so schema_version=99 commits only into -wal.
	if _, err := store.writer.ExecContext(t.Context(), "PRAGMA wal_autocheckpoint = 0"); err != nil {
		store.Close()
		t.Fatal(err)
	}
	if _, err := store.writer.ExecContext(t.Context(), "UPDATE event_meta SET schema_version = 99 WHERE id = 1"); err != nil {
		store.Close()
		t.Fatal(err)
	}

	// Copy main DB + uncheckpointed -wal into two crash fixtures: one without -shm and one with -shm.
	for _, includeSHM := range []bool{false, true} {
		name := "wal_only"
		if includeSHM {
			name = "wal_and_shm"
		}
		t.Run(name, func(t *testing.T) {
			crashDir := t.TempDir()
			suffixes := []string{"", "-wal"}
			if includeSHM {
				suffixes = append(suffixes, "-shm")
			}
			for _, suffix := range suffixes {
				raw, err := os.ReadFile(filepath.Join(liveDir, filename+suffix))
				if err != nil {
					t.Fatalf("read %s%s: %v", filename, suffix, err)
				}
				if err := os.WriteFile(filepath.Join(crashDir, filename+suffix), raw, 0o600); err != nil {
					t.Fatal(err)
				}
			}

			before := snapshotDir(t, crashDir)
			if _, err := Open(crashDir, nil); !errors.Is(err, ErrUnsupportedSchema) {
				t.Fatalf("Open(uncheckpointed schema 99 WAL) = %v; want ErrUnsupportedSchema", err)
			}
			after := snapshotDir(t, crashDir)
			if !slices.Equal(before, after) {
				t.Fatalf("Open modified source file set on ErrUnsupportedSchema:\nbefore=%+v\nafter =%+v", before, after)
			}
		})
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	// Verify a valid Schema v1 offline WAL snapshot (without -shm) opens and recovers committed WAL events.
	v1LiveDir := t.TempDir()
	v1Live, err := Open(v1LiveDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v1Live.writer.ExecContext(t.Context(), "PRAGMA wal_autocheckpoint = 0"); err != nil {
		v1Live.Close()
		t.Fatal(err)
	}
	if _, err := v1Live.AppendBatch(t.Context(), []Record{
		{OutboxID: "wal-only-1", Event: api.Event{ProjectID: "p-1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated}},
	}); err != nil {
		v1Live.Close()
		t.Fatal(err)
	}
	v1CrashDir := t.TempDir()
	for _, suffix := range []string{"", "-wal"} {
		raw, err := os.ReadFile(filepath.Join(v1LiveDir, filename+suffix))
		if err != nil {
			v1Live.Close()
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(v1CrashDir, filename+suffix), raw, 0o600); err != nil {
			v1Live.Close()
			t.Fatal(err)
		}
	}
	wantEpoch := v1Live.Epoch()
	if err := v1Live.Close(); err != nil {
		t.Fatal(err)
	}
	recovered, err := Open(v1CrashDir, nil)
	if err != nil {
		t.Fatalf("Open(valid v1 offline WAL): %v", err)
	}
	defer recovered.Close()
	if recovered.Epoch() != wantEpoch {
		t.Fatalf("recovered epoch = %q; want %q", recovered.Epoch(), wantEpoch)
	}
	hist, err := recovered.QueryHistory(t.Context(), HistoryRequest{Order: "asc"})
	if err != nil || len(hist.Events) != 1 || hist.Events[0].Seq != 1 {
		t.Fatalf("recovered WAL history = %+v, err=%v; want 1 event at seq 1", hist, err)
	}
}

func TestOpenWALProbeRequiresNoWritableTempDir(t *testing.T) {
	// Create a valid v1 offline WAL snapshot (missing -shm) and a schema-99 offline WAL snapshot.
	makeWALSnapshot := func(t *testing.T, upgradeSchema bool) (dir, epoch string) {
		t.Helper()
		liveDir := t.TempDir()
		s, err := Open(liveDir, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.writer.ExecContext(t.Context(), "PRAGMA wal_autocheckpoint = 0"); err != nil {
			s.Close()
			t.Fatal(err)
		}
		if upgradeSchema {
			if _, err := s.writer.ExecContext(t.Context(), "UPDATE event_meta SET schema_version = 99 WHERE id = 1"); err != nil {
				s.Close()
				t.Fatal(err)
			}
		} else {
			if _, err := s.AppendBatch(t.Context(), []Record{
				{OutboxID: "no-tmp-1", Event: api.Event{ProjectID: "p-1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated}},
			}); err != nil {
				s.Close()
				t.Fatal(err)
			}
		}
		snapDir := t.TempDir()
		for _, suffix := range []string{"", "-wal"} {
			raw, err := os.ReadFile(filepath.Join(liveDir, filename+suffix))
			if err != nil {
				s.Close()
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(snapDir, filename+suffix), raw, 0o600); err != nil {
				s.Close()
				t.Fatal(err)
			}
		}
		ep := s.Epoch()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		return snapDir, ep
	}

	v1Snap, wantEpoch := makeWALSnapshot(t, false)
	v99Snap, _ := makeWALSnapshot(t, true)

	// Point all temp-dir env vars at a regular file so any temp directory/file creation fails.
	unwritableTmp := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(unwritableTmp, []byte("block"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", unwritableTmp)
	t.Setenv("TMP", unwritableTmp)
	t.Setenv("TEMP", unwritableTmp)

	beforeV99 := snapshotDir(t, v99Snap)
	if _, err := Open(v99Snap, nil); !errors.Is(err, ErrUnsupportedSchema) {
		t.Fatalf("Open(v99 WAL with unwritable TMPDIR) = %v; want ErrUnsupportedSchema", err)
	}
	if afterV99 := snapshotDir(t, v99Snap); !slices.Equal(beforeV99, afterV99) {
		t.Fatalf("Open modified v99 WAL source files:\nbefore=%+v\nafter =%+v", beforeV99, afterV99)
	}

	opened, err := Open(v1Snap, nil)
	if err != nil {
		t.Fatalf("Open(v1 WAL with unwritable TMPDIR) = %v; want success", err)
	}
	defer opened.Close()
	if opened.Epoch() != wantEpoch {
		t.Fatalf("opened epoch = %q; want %q", opened.Epoch(), wantEpoch)
	}
	hist, err := opened.QueryHistory(t.Context(), HistoryRequest{Order: "asc"})
	if err != nil || len(hist.Events) != 1 || hist.Events[0].Seq != 1 {
		t.Fatalf("opened v1 WAL history = %+v, err=%v; want 1 event", hist, err)
	}
}
