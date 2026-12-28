package hooks

import (
	"bytes"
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

func TestStoreIntegrityCheckDetectsInteriorPageCorruption(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), DispatchDBName)
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)

	store, err := OpenStore(dbPath, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.EnsureCursorTail(ctx, "local", "hook-a", "ep-1", 0); err != nil {
		t.Fatal(err)
	}
	entries := make([]IngestEntry, 60)
	for i := range entries {
		entries[i] = IngestEntry{
			HookName: "hook-a",
			Mode:     ModeWebhook,
			Event: api.Event{
				EventID: fmt.Sprintf("ep-1:%d", i+1),
				Seq:     uint64(i + 1),
				At:      now,
				Type:    api.EventTypeTaskMoved,
				Kind:    api.EventTaskChanged,
				Data:    []byte(`{"data":"` + strings.Repeat("y", 300) + `"}`),
			},
			MaxAttempts: 3,
		}
	}
	if _, err := store.IngestBatch(ctx, "local", "ep-1", map[string]uint64{"hook-a": 60}, entries); err != nil {
		t.Fatal(err)
	}
	if err := store.IntegrityCheck(ctx); err != nil {
		t.Fatalf("IntegrityCheck(healthy) = %v; want nil", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) < 4*4096 {
		t.Fatalf("expected multi-page dispatch db, got %d bytes", len(raw))
	}
	corruptOffset := len(raw) - 4096
	for i := corruptOffset; i < corruptOffset+512; i++ {
		raw[i] ^= 0xFF
	}
	if err := os.WriteFile(dbPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	reopened, err := OpenStore(dbPath, func() time.Time { return now })
	if err != nil {
		if errors.Is(err, ErrCorrupt) {
			return
		}
		t.Fatalf("OpenStore returned unexpected error: %v", err)
	}
	defer reopened.Close()
	if err := reopened.IntegrityCheck(ctx); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("IntegrityCheck(corrupt) = %v; want ErrCorrupt", err)
	}
}

func TestOpenStoreRejectsUnsupportedSchemaInUncheckpointedWALZeroWrite(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)

	liveDir := t.TempDir()
	liveDB := filepath.Join(liveDir, DispatchDBName)
	store, err := OpenStore(liveDB, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.writer.ExecContext(ctx, "PRAGMA wal_autocheckpoint = 0"); err != nil {
		store.Close()
		t.Fatal(err)
	}
	if _, err := store.writer.ExecContext(ctx, "UPDATE dispatch_meta SET schema_version = 99 WHERE id = 1"); err != nil {
		store.Close()
		t.Fatal(err)
	}

	mainBytes, err := os.ReadFile(liveDB)
	if err != nil {
		store.Close()
		t.Fatal(err)
	}
	walBytes, err := os.ReadFile(liveDB + "-wal")
	if err != nil || len(walBytes) == 0 {
		store.Close()
		t.Fatalf("expected non-empty uncheckpointed -wal, got len=%d err=%v", len(walBytes), err)
	}
	if err := store.Close(); err != nil {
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

	listNames := func() []string {
		ents, err := os.ReadDir(offlineDir)
		if err != nil {
			t.Fatal(err)
		}
		out := make([]string, 0, len(ents))
		for _, ent := range ents {
			out = append(out, ent.Name())
		}
		slices.Sort(out)
		return out
	}
	beforeNames := listNames()

	_, err = OpenStore(offlineDB, func() time.Time { return now })
	if !errors.Is(err, ErrUnsupportedSchema) {
		t.Fatalf("OpenStore(uncheckpointed WAL schema 99) = %v; want ErrUnsupportedSchema", err)
	}
	afterNames := listNames()
	if !slices.Equal(beforeNames, afterNames) {
		t.Fatalf("OpenStore modified directory entries: before=%v after=%v", beforeNames, afterNames)
	}
	afterMain, err := os.ReadFile(offlineDB)
	if err != nil || !bytes.Equal(afterMain, mainBytes) {
		t.Fatalf("OpenStore modified main DB bytes")
	}
	afterWAL, err := os.ReadFile(offlineDB + "-wal")
	if err != nil || !bytes.Equal(afterWAL, walBytes) {
		t.Fatalf("OpenStore modified -wal bytes")
	}
}

func TestStoreIntegrityCheckDetectsMissingSecondaryIndexEntry(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	dbPath := filepath.Join(t.TempDir(), DispatchDBName)

	store, err := OpenStore(dbPath, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.EnsureCursorTail(ctx, "local", "hook-a", "ep-1", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := store.IngestBatch(ctx, "local", "ep-1", map[string]uint64{"hook-a": 1}, []IngestEntry{{
		HookName: "hook-a",
		Mode:     ModeWebhook,
		Event: api.Event{
			EventID: "ep-1:1",
			Seq:     1,
			At:      now,
			Type:    api.EventTypeTaskMoved,
			Kind:    api.EventTaskChanged,
			Data:    []byte(`{"ok":true}`),
		},
		MaxAttempts: 3,
	}}); err != nil {
		t.Fatal(err)
	}
	var origSQL string
	if err := store.writer.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'index' AND name = 'idx_deliveries_due'`).Scan(&origSQL); err != nil {
		t.Fatal(err)
	}
	if _, err := store.writer.ExecContext(ctx, `DROP INDEX idx_deliveries_due`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.writer.ExecContext(ctx, `CREATE INDEX idx_deliveries_due ON deliveries (hook_name, next_attempt_at_ns, id)`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.writer.ExecContext(ctx, `PRAGMA writable_schema = ON`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.writer.ExecContext(ctx, `UPDATE sqlite_master SET sql = ? WHERE type = 'index' AND name = 'idx_deliveries_due'`, origSQL); err != nil {
		t.Fatal(err)
	}
	if _, err := store.writer.ExecContext(ctx, `PRAGMA writable_schema = OFF`); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := OpenStore(dbPath, func() time.Time { return now })
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer reopened.Close()

	var qc string
	if err := reopened.writer.QueryRowContext(ctx, `PRAGMA quick_check`).Scan(&qc); err != nil || qc != "ok" {
		t.Fatalf("expected PRAGMA quick_check to pass on missing secondary index entry, got qc=%q err=%v", qc, err)
	}
	if err := reopened.IntegrityCheck(ctx); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("IntegrityCheck(missing secondary index entry) = %v; want ErrCorrupt", err)
	}
}

func TestOpenStoreLegacyModeProbeUsesPartialIndexWithLargeBacklog(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	dbPath := filepath.Join(t.TempDir(), DispatchDBName)

	store, err := OpenStore(dbPath, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	tx, err := store.writer.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	stmt, err := tx.PrepareContext(ctx,
		`INSERT INTO deliveries (server_key, hook_name, mode, dedupe_key, event_id, seq, event_type, payload, status, attempts, max_attempts, next_attempt_at_ns, created_at_ns, updated_at_ns)
		 VALUES ('local', 'backlog-hook', ?, ?, ?, ?, 'task.moved', '{}', ?, 0, 5, ?, ?, ?)`)
	if err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	for i := range 10000 {
		id := fmt.Sprintf("ep-1:%d", i+1)
		if _, err := stmt.ExecContext(ctx, ModeWebhook, id, id, i+1, DeliveryStatusPending, now.UnixNano(), now.UnixNano(), now.UnixNano()); err != nil {
			stmt.Close()
			tx.Rollback()
			t.Fatal(err)
		}
	}
	stmt.Close()
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.writer.ExecContext(ctx, `DROP INDEX idx_deliveries_legacy_mode`); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	upgraded, err := OpenStore(dbPath, func() time.Time { return now })
	if err != nil {
		t.Fatalf("OpenStore(upgrade pre-index 10k backlog): %v", err)
	}
	if err := upgraded.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := OpenStore(dbPath, func() time.Time { return now })
	if err != nil {
		t.Fatalf("OpenStore(10k pending deliveries): %v", err)
	}
	defer reopened.Close()

	var totalChanges int
	if err := reopened.writer.QueryRowContext(ctx, `SELECT total_changes()`).Scan(&totalChanges); err != nil {
		t.Fatal(err)
	}
	if totalChanges != 0 {
		t.Fatalf("expected zero writes on steady-state reopen, got total_changes=%d", totalChanges)
	}

	rows, err := reopened.writer.QueryContext(ctx,
		`EXPLAIN QUERY PLAN SELECT 1 FROM deliveries WHERE mode = '' AND status IN (?, ?, ?) LIMIT 1`,
		DeliveryStatusPending, DeliveryStatusRunning, DeliveryStatusRetryWait)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var planLines []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		planLines = append(planLines, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	plan := strings.Join(planLines, " | ")
	if !strings.Contains(plan, "COVERING INDEX idx_deliveries_legacy_mode") {
		t.Fatalf("expected legacy mode probe to use COVERING INDEX idx_deliveries_legacy_mode, got plan: %s", plan)
	}

	var rawCount int
	if err := reopened.writer.QueryRowContext(ctx, `SELECT COUNT(*) FROM deliveries WHERE mode = ? AND status = ?`, ModeWebhook, DeliveryStatusPending).Scan(&rawCount); err != nil {
		t.Fatal(err)
	}
	if rawCount != 10000 {
		t.Fatalf("pending webhook rows = %d; want 10000", rawCount)
	}
}
