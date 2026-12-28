package hooks

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
