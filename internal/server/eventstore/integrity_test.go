package eventstore

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
)

func TestStoreIntegrityCheckDetectsInteriorPageCorruption(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ctx := t.Context()

	store, err := Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	recs := make([]Record, 60)
	for i := range recs {
		recs[i] = Record{
			Event: api.Event{
				Kind: api.EventTaskChanged,
				Type: api.EventTypeTaskCreated,
				Data: []byte(`{"payload":"` + strings.Repeat("x", 300) + `"}`),
			},
		}
	}
	if _, err := store.AppendBatch(ctx, recs); err != nil {
		t.Fatal(err)
	}
	if err := store.IntegrityCheck(ctx); err != nil {
		t.Fatalf("IntegrityCheck(healthy) = %v; want nil", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	dbPath := filepath.Join(dir, filename)
	raw, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) < 4*4096 {
		t.Fatalf("expected multi-page event db, got %d bytes", len(raw))
	}
	corruptOffset := len(raw) - 4096
	for i := corruptOffset; i < corruptOffset+512; i++ {
		raw[i] ^= 0xFF
	}
	if err := os.WriteFile(dbPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(dir, nil)
	if err != nil {
		if errors.Is(err, ErrCorrupt) {
			return
		}
		t.Fatalf("Open returned unexpected error: %v", err)
	}
	defer reopened.Close()
	if err := reopened.IntegrityCheck(ctx); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("IntegrityCheck(corrupt) = %v; want ErrCorrupt", err)
	}
}

func TestStoreIntegrityCheckDetectsMissingSecondaryIndexEntry(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ctx := t.Context()

	store, err := Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendBatch(ctx, []Record{{
		Event: api.Event{
			ProjectID: "p-1",
			Kind:      api.EventTaskChanged,
			Type:      api.EventTypeTaskCreated,
			Data:      []byte(`{"ok":true}`),
		},
	}}); err != nil {
		t.Fatal(err)
	}
	var origSQL string
	if err := store.writer.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'index' AND name = 'idx_events_project_seq'`).Scan(&origSQL); err != nil {
		t.Fatal(err)
	}
	if _, err := store.writer.ExecContext(ctx, `DROP INDEX idx_events_project_seq`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.writer.ExecContext(ctx, `CREATE INDEX idx_events_project_seq ON events (type, seq)`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.writer.ExecContext(ctx, `PRAGMA writable_schema = ON`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.writer.ExecContext(ctx, `UPDATE sqlite_master SET sql = ? WHERE type = 'index' AND name = 'idx_events_project_seq'`, origSQL); err != nil {
		t.Fatal(err)
	}
	if _, err := store.writer.ExecContext(ctx, `PRAGMA writable_schema = OFF`); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(dir, nil)
	if err != nil {
		t.Fatalf("Open: %v", err)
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
