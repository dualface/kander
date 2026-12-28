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
