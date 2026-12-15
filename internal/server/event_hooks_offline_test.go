package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/hooks"
	"github.com/dualface/kander/v2/internal/server/eventstore"
)

func TestServerEventHooksOfflineGCUsesPersistedAbsoluteHooksDirAcrossCWDs(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	now := base
	clock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	dataDir := t.TempDir()
	hooksDir := t.TempDir()
	otherDir := t.TempDir()

	wh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer wh.Close()

	writeHookJSONFile(t, hooksDir, "cwd-pin-hook", map[string]any{
		"schema_version": 1,
		"name":           "cwd-pin-hook",
		"mode":           "webhook",
		"match":          map[string]any{"events": []string{"task.created"}},
		"webhook":        map[string]any{"url": wh.URL},
	})

	t.Chdir(hooksDir)

	s, err := Open(Options{
		DataDir: dataDir,
		Version: "test-v2",
		Now:     clock,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		HooksPolicy: ServerHooksPolicy{
			Enabled:                    true,
			HooksDir:                   ".",
			AllowPrivateWebhookTargets: true,
			PinMaxAge:                  7 * 24 * time.Hour,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	registerProjectAndCreateTask(t, s, "cwd-proj", "t1")
	waitForHookCondition(t, 10*time.Second, "cursor advanced past first task", func() bool {
		return s.minPinnedEventSeq() >= 2
	})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	st, err := hooks.OpenStore(filepath.Join(dataDir, hooks.DispatchDBName), clock)
	if err != nil {
		t.Fatal(err)
	}
	ep, found, err := eventstore.ReadEpochReadOnly(t.Context(), dataDir)
	if err != nil || !found {
		_ = st.Close()
		t.Fatalf("ReadEpochReadOnly = (%q, %v, %v)", ep, found, err)
	}
	if _, err := st.RecordCursorReset(t.Context(), serverHookKey, "cwd-pin-hook", ep, 1); err != nil {
		_ = st.Close()
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	t.Chdir(otherDir)

	advance(3 * 24 * time.Hour)
	offlineProtected, err := OpenOfflineGC(dataDir, "test-v2")
	if err != nil {
		t.Fatal(err)
	}
	offlineProtected.run.now = clock
	protRep, err := offlineProtected.Run(t.Context(), api.ServerGCRequest{
		DryRun:    false,
		OlderThan: (24 * time.Hour).String(),
		LogKeep:   64 << 20,
	})
	_ = offlineProtected.Close()
	if err != nil {
		t.Fatal(err)
	}
	if protRep.Events == nil || len(protRep.Events.Kept) > 0 || protRep.Events.Pruned != 0 {
		t.Fatalf("offline GC from different CWD within pin_max_age must protect pinned events, got %+v", protRep.Events)
	}

	advance(5 * 24 * time.Hour)
	offlineExpired, err := OpenOfflineGC(dataDir, "test-v2")
	if err != nil {
		t.Fatal(err)
	}
	offlineExpired.run.now = clock
	expRep, err := offlineExpired.Run(t.Context(), api.ServerGCRequest{
		DryRun:    false,
		OlderThan: (24 * time.Hour).String(),
		LogKeep:   64 << 20,
	})
	_ = offlineExpired.Close()
	if err != nil {
		t.Fatal(err)
	}
	if expRep.Events == nil || len(expRep.Events.Kept) > 0 || expRep.Events.Pruned == 0 {
		t.Fatalf("offline GC from different CWD after pin_max_age must prune events, got %+v", expRep.Events)
	}
}
