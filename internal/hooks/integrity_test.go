package hooks

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"modernc.org/sqlite"
)

func writerCacheStats(t *testing.T, ctx context.Context, db *sql.DB) (hit, miss, write int) {
	t.Helper()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.Raw(func(dc any) error {
		st, ok := dc.(sqlite.DBStatus)
		if !ok {
			return fmt.Errorf("driver conn %T does not implement sqlite.DBStatus", dc)
		}
		var err error
		if hit, _, err = st.Status(sqlite.DBStatusCacheHit, false); err != nil {
			return err
		}
		if miss, _, err = st.Status(sqlite.DBStatusCacheMiss, false); err != nil {
			return err
		}
		if write, _, err = st.Status(sqlite.DBStatusCacheWrite, false); err != nil {
			return err
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return hit, miss, write
}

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
	if !upgraded.NeedsLegacyModeIndex() {
		upgraded.Close()
		t.Fatalf("expected NeedsLegacyModeIndex=true before background backfill")
	}
	if err := upgraded.EnsureLegacyModeIndex(ctx); err != nil {
		upgraded.Close()
		t.Fatalf("EnsureLegacyModeIndex: %v", err)
	}
	if upgraded.NeedsLegacyModeIndex() {
		upgraded.Close()
		t.Fatalf("expected NeedsLegacyModeIndex=false after EnsureLegacyModeIndex")
	}
	if err := upgraded.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := OpenStore(dbPath, func() time.Time { return now })
	if err != nil {
		t.Fatalf("OpenStore(10k pending deliveries): %v", err)
	}
	defer reopened.Close()

	if reopened.NeedsLegacyModeIndex() {
		t.Fatalf("expected NeedsLegacyModeIndex=false on steady-state reopen")
	}
	hit, miss, write := writerCacheStats(t, ctx, reopened.writer)
	if write != 0 {
		t.Fatalf("expected zero cache writes on steady-state reopen, got write=%d", write)
	}
	if miss >= 50 || hit >= 150 {
		t.Fatalf("expected O(1) page reads on steady-state reopen with 10k pending rows, got hit=%d miss=%d", hit, miss)
	}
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

func TestOpenStoreUpgradedPreIndexDefersIndexBackfillAndAvoidsFullScan(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	dbPath := filepath.Join(t.TempDir(), DispatchDBName)

	rawDB, err := sql.Open("sqlite", dispatchSQLiteURI(dbPath, "mode=rwc&_pragma=journal_mode(WAL)"))
	if err != nil {
		t.Fatal(err)
	}
	preIndexDDL := `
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
	initial_seq   INTEGER NOT NULL DEFAULT 0,
	reset_count   INTEGER NOT NULL DEFAULT 0,
	last_reset_at TEXT    NOT NULL DEFAULT '',
	updated_at    TEXT    NOT NULL,
	updated_at_ns INTEGER NOT NULL,
	PRIMARY KEY (server_key, hook_name)
);
CREATE TABLE project_recovery_cursors (
	server_key    TEXT    NOT NULL,
	project_id    TEXT    NOT NULL,
	epoch         TEXT    NOT NULL,
	last_seq      INTEGER NOT NULL,
	updated_at    TEXT    NOT NULL,
	updated_at_ns INTEGER NOT NULL,
	PRIMARY KEY (server_key, project_id)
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
);
CREATE INDEX idx_deliveries_due   ON deliveries (status, next_attempt_at_ns, id);
CREATE INDEX idx_deliveries_hook  ON deliveries (server_key, hook_name, status, seq, id);
CREATE INDEX idx_deliveries_prune ON deliveries (status, updated_at_ns, id);
`
	if _, err := rawDB.ExecContext(ctx, preIndexDDL); err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	if _, err := rawDB.ExecContext(ctx, `INSERT INTO dispatch_meta (id, schema_version, created_at) VALUES (1, 1, ?)`, now.Format(time.RFC3339Nano)); err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	tx, err := rawDB.BeginTx(ctx, nil)
	if err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	stmt, err := tx.PrepareContext(ctx,
		`INSERT INTO deliveries (server_key, hook_name, mode, dedupe_key, event_id, seq, event_type, payload, status, attempts, max_attempts, next_attempt_at_ns, created_at_ns, updated_at_ns)
		 VALUES ('local', 'history-hook', ?, ?, ?, ?, 'task.moved', '{}', ?, 1, 5, 0, ?, ?)`)
	if err != nil {
		tx.Rollback()
		rawDB.Close()
		t.Fatal(err)
	}
	for i := range 10000 {
		id := fmt.Sprintf("ep-1:%d", i+1)
		if _, err := stmt.ExecContext(ctx, ModeWebhook, id, id, i+1, DeliveryStatusSucceeded, now.UnixNano(), now.UnixNano()); err != nil {
			stmt.Close()
			tx.Rollback()
			rawDB.Close()
			t.Fatal(err)
		}
	}
	stmt.Close()
	if err := tx.Commit(); err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	if _, err := rawDB.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dbPath, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(dbPath + suffix); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected no %s after checkpoint close, stat err=%v", suffix, err)
		}
	}

	store, err := OpenStore(dbPath, func() time.Time { return now })
	if err != nil {
		t.Fatalf("OpenStore(pre-index 10k succeeded): %v", err)
	}
	defer store.Close()

	if !store.NeedsLegacyModeIndex() {
		t.Fatalf("expected NeedsLegacyModeIndex=true on first open of pre-index DB")
	}
	hit, miss, write := writerCacheStats(t, ctx, store.writer)
	if write != 0 {
		t.Fatalf("expected zero page writes during OpenStore of pre-index DB, got write=%d", write)
	}
	if miss >= 50 || hit >= 150 {
		t.Fatalf("expected O(1) page reads without full-table index build during OpenStore, got hit=%d miss=%d", hit, miss)
	}
	var hasIdx int
	if err := store.writer.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'index' AND name = 'idx_deliveries_legacy_mode')`).Scan(&hasIdx); err != nil {
		t.Fatal(err)
	}
	if hasIdx != 0 {
		t.Fatalf("idx_deliveries_legacy_mode must not be built synchronously during OpenStore")
	}
	var totalChanges int
	if err := store.writer.QueryRowContext(ctx, `SELECT total_changes()`).Scan(&totalChanges); err != nil {
		t.Fatal(err)
	}
	if totalChanges != 0 {
		t.Fatalf("expected zero row changes during OpenStore, got %d", totalChanges)
	}

	if _, err := store.writer.ExecContext(ctx,
		`INSERT INTO deliveries (server_key, hook_name, mode, dedupe_key, event_id, seq, event_type, payload, status, attempts, max_attempts, next_attempt_at_ns, created_at_ns, updated_at_ns)
		 VALUES ('local', 'history-hook', '', 'ep-1:legacy-1', 'ep-1:legacy-1', 10001, 'task.moved', '{}', ?, 0, 5, ?, ?, ?),
		        ('local', 'history-hook', ?, 'ep-1:valid-1', 'ep-1:valid-1', 10002, 'task.moved', '{}', ?, 0, 5, ?, ?, ?)`,
		DeliveryStatusPending, now.UnixNano(), now.UnixNano(), now.UnixNano(),
		ModeWebhook, DeliveryStatusPending, now.UnixNano(), now.UnixNano(), now.UnixNano()); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	reopenedWithLegacy, err := OpenStore(dbPath, func() time.Time { return now })
	if err != nil {
		t.Fatalf("OpenStore(pre-index with legacy unfinished row): %v", err)
	}
	defer reopenedWithLegacy.Close()

	if !reopenedWithLegacy.NeedsLegacyModeIndex() {
		t.Fatalf("expected NeedsLegacyModeIndex=true before deferred backfill")
	}
	if err := reopenedWithLegacy.writer.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'index' AND name = 'idx_deliveries_legacy_mode')`).Scan(&hasIdx); err != nil {
		t.Fatal(err)
	}
	if hasIdx != 0 {
		t.Fatalf("idx_deliveries_legacy_mode must not be built synchronously during OpenStore")
	}

	claimed, err := reopenedWithLegacy.ClaimDue(ctx, ClaimDueOptions{
		Limit:     10,
		Now:       now.Add(time.Minute),
		HookModes: map[string]string{"history-hook": ModeWebhook},
	})
	if err != nil {
		t.Fatalf("ClaimDue(pre-index with legacy row): %v", err)
	}
	if len(claimed) != 1 || claimed[0].EventID != "ep-1:valid-1" {
		t.Fatalf("claimed = %+v; want only ep-1:valid-1 (legacy empty-mode row must be quarantined before claim)", claimed)
	}
	if reopenedWithLegacy.NeedsLegacyModeIndex() {
		t.Fatalf("expected NeedsLegacyModeIndex=false after ClaimDue quarantine/backfill")
	}
	var legacyStatus, legacyErr string
	if err := reopenedWithLegacy.writer.QueryRowContext(ctx, `SELECT status, last_error FROM deliveries WHERE event_id = 'ep-1:legacy-1'`).Scan(&legacyStatus, &legacyErr); err != nil {
		t.Fatal(err)
	}
	if legacyStatus != DeliveryStatusDead || legacyErr != legacyUnknownModeError {
		t.Fatalf("pre-index unknown-mode row = (%q, %q), want (%q, %q)", legacyStatus, legacyErr, DeliveryStatusDead, legacyUnknownModeError)
	}
	if err := reopenedWithLegacy.writer.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'index' AND name = 'idx_deliveries_legacy_mode')`).Scan(&hasIdx); err != nil {
		t.Fatal(err)
	}
	if hasIdx != 1 {
		t.Fatalf("expected idx_deliveries_legacy_mode after ClaimDue backfill")
	}
}
