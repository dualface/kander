package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/server/eventstore"
)

func TestEventRetentionOptionValidation(t *testing.T) {
	if _, err := Open(Options{
		DataDir:     t.TempDir(),
		Version:     "test",
		EventMaxAge: 10 * time.Minute,
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	}); err == nil {
		t.Fatal("expected Open to reject EventMaxAge < MinEventMaxAge")
	}
	if _, err := Open(Options{
		DataDir:      t.TempDir(),
		Version:      "test",
		EventMaxRows: 500,
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	}); err == nil {
		t.Fatal("expected Open to reject EventMaxRows < MinEventMaxRows")
	}
}

func TestBackgroundEventRetentionPrunesAgeRowsAndRespectsPin(t *testing.T) {
	clock := &gcClock{}
	clock.at.Store(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC).UnixNano())
	var pin atomic.Uint64

	s, err := Open(Options{
		DataDir:                t.TempDir(),
		Now:                    clock.now,
		Version:                "test",
		EventMaxAge:            time.Hour,
		EventMaxRows:           MinEventMaxRows,
		MinPinnedEventSeq:      pin.Load,
		eventRetentionInterval: 10 * time.Millisecond,
		Logger:                 slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s.Handler())
	t.Cleanup(func() { h.Close(); _ = s.Close() })

	c, err := client.New(h.URL, "ret-host")
	if err != nil {
		t.Fatal(err)
	}
	info, err := c.Register(t.Context(), "alpha", "")
	if err != nil {
		t.Fatal(err)
	}
	p := c.Project(info.ID)
	for i := range 4 {
		if _, err := p.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: fmt.Sprintf("old-%d", i), Title: "Old"}); err != nil {
			t.Fatal(err)
		}
	}
	histBefore, err := c.EventsHistory(t.Context(), api.EventHistoryOptions{Order: "asc", Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(histBefore.Events) < 4 {
		t.Fatalf("expected >= 4 events, got %d", len(histBefore.Events))
	}
	// Pin at the 3rd event so only the first two events can be pruned.
	pinSeq := histBefore.Events[2].Seq
	pin.Store(pinSeq)

	// Advance clock past EventMaxAge and wait for background retention loop to prune up to pinSeq-1.
	clock.advance(2 * time.Hour)
	deadline := time.Now().Add(2 * time.Second)
	for {
		hist, err := c.EventsHistory(t.Context(), api.EventHistoryOptions{Order: "asc", Limit: 20})
		if err != nil {
			t.Fatal(err)
		}
		if hist.PrunedThrough >= histBefore.Events[1].Seq {
			if hist.PrunedThrough >= pinSeq {
				t.Fatalf("background retention pruned past pinSeq %d: pruned_through=%d", pinSeq, hist.PrunedThrough)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("background retention did not prune old events: pruned_through=%d", hist.PrunedThrough)
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Release pin and verify remaining old events are pruned cleanly.
	pin.Store(0)
	deadline = time.Now().Add(2 * time.Second)
	for {
		hist, err := c.EventsHistory(t.Context(), api.EventHistoryOptions{Order: "asc", Limit: 20})
		if err != nil {
			t.Fatal(err)
		}
		if hist.PrunedThrough >= histBefore.Events[len(histBefore.Events)-1].Seq && len(hist.Events) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("background retention did not finish after unpin: pruned=%d remaining=%d", hist.PrunedThrough, len(hist.Events))
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func TestServerGCEventsOnlineAndOfflineDryRunZeroWrite(t *testing.T) {
	f := newGCFixture(t)
	dir := f.s.data
	p := f.project("demo")
	for i := range 3 {
		if _, err := p.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: fmt.Sprintf("ev-%d", i), Title: "Ev"}); err != nil {
			t.Fatal(err)
		}
	}
	// Advance clock 10 days so events are eligible for 7d retention.
	f.clock.advance(10 * 24 * time.Hour)

	// Project-scoped GC must leave events untouched and omit report.Events.
	projReport, err := f.gc(api.ServerGCRequest{
		Project:   "demo",
		DryRun:    false,
		OlderThan: (7 * 24 * time.Hour).String(),
		LogKeep:   64 << 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if projReport.Events != nil {
		t.Fatalf("project-scoped GC unexpectedly populated Events: %+v", projReport.Events)
	}

	// Online global dry-run estimates pruned events without mutating the store.
	dryReport, err := f.gc(api.ServerGCRequest{
		DryRun:    true,
		OlderThan: (7 * 24 * time.Hour).String(),
		LogKeep:   64 << 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if dryReport.Events == nil || dryReport.Events.Pruned < 3 {
		t.Fatalf("online dry-run Events = %+v, want >= 3 pruned", dryReport.Events)
	}

	// Add one fresh event, then stop server to verify offline GC zero-write dry-run and real prune.
	if _, err := p.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "fresh", Title: "Fresh"}); err != nil {
		t.Fatal(err)
	}
	f.http.Close()
	if err := f.s.Close(); err != nil {
		t.Fatal(err)
	}

	beforeOfflineDry := dataFiles(t, dir)
	offline, err := OpenOfflineGC(dir, "test")
	if err != nil {
		t.Fatal(err)
	}
	offline.run.now = f.clock.now
	offlineDry, err := offline.Run(t.Context(), api.ServerGCRequest{
		DryRun:    true,
		OlderThan: (7 * 24 * time.Hour).String(),
		LogKeep:   64 << 20,
	})
	if err != nil {
		_ = offline.Close()
		t.Fatal(err)
	}
	if err := offline.Close(); err != nil {
		t.Fatal(err)
	}
	if offlineDry.Events == nil || offlineDry.Events.Pruned != dryReport.Events.Pruned {
		t.Fatalf("offline dry-run Events = %+v, want pruned=%d", offlineDry.Events, dryReport.Events.Pruned)
	}
	afterOfflineDry := dataFiles(t, dir)
	if len(beforeOfflineDry) != len(afterOfflineDry) {
		t.Fatalf("offline dry-run changed file set: before=%d after=%d", len(beforeOfflineDry), len(afterOfflineDry))
	}
	for name, want := range beforeOfflineDry {
		if got, ok := afterOfflineDry[name]; !ok || got != want {
			t.Fatalf("offline dry-run mutated file %s", name)
		}
	}

	// Offline real GC prunes old rows and checkpoints WAL cleanly.
	offline2, err := OpenOfflineGC(dir, "test")
	if err != nil {
		t.Fatal(err)
	}
	offline2.run.now = f.clock.now
	offlineReal, err := offline2.Run(t.Context(), api.ServerGCRequest{
		DryRun:    false,
		OlderThan: (7 * 24 * time.Hour).String(),
		LogKeep:   64 << 20,
	})
	if err != nil {
		_ = offline2.Close()
		t.Fatal(err)
	}
	if err := offline2.Close(); err != nil {
		t.Fatal(err)
	}
	if offlineReal.Events == nil || offlineReal.Events.Pruned != dryReport.Events.Pruned {
		t.Fatalf("offline real GC Events = %+v, want pruned=%d", offlineReal.Events, dryReport.Events.Pruned)
	}

	// Reopen event store directly and verify only the 1 fresh row remains.
	store, err := eventstore.Open(dir, f.clock.now)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	hist, err := store.QueryHistory(t.Context(), eventstore.HistoryRequest{Order: "asc", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(hist.Events) != 1 || hist.PrunedThrough != offlineReal.Events.PrunedThrough {
		t.Fatalf("after offline GC history len=%d pruned=%d, want len=1 pruned=%d", len(hist.Events), hist.PrunedThrough, offlineReal.Events.PrunedThrough)
	}

	// Verify JSON encoding and 3-locale text rendering of Events GC output.
	raw, err := json.Marshal(offlineReal)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"events"`) || !strings.Contains(string(raw), `"pruned_through_seq"`) {
		t.Fatalf("GC JSON missing events fields: %s", string(raw))
	}
	var buf bytes.Buffer
	printGCReport(&buf, offlineReal)
	if !strings.Contains(buf.String(), fmt.Sprintf("%d", offlineReal.Events.Pruned)) {
		t.Fatalf("printGCReport missing events count: %s", buf.String())
	}
	for _, lang := range []string{"en", "cn", "ja"} {
		for _, id := range []string{"gc.events_line", "gc.kept_events"} {
			rendered := i18n.Text(lang, id, offlineReal.Events.Pruned, "reason")
			if rendered == id {
				t.Fatalf("locale %s missing message %s", lang, id)
			}
		}
	}
}
