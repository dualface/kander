package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

func TestOnlineGCEventsResetsStaleHTTPStreamCursors(t *testing.T) {
	f := newGCFixture(t)
	c, err := client.New(f.http.URL, "gc-reset-host")
	if err != nil {
		t.Fatal(err)
	}
	info, err := c.Register(t.Context(), "demo", "")
	if err != nil {
		t.Fatal(err)
	}
	p := c.Project(info.ID)
	for i := range 3 {
		if _, err := p.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: fmt.Sprintf("old-%d", i), Title: "Old"}); err != nil {
			t.Fatal(err)
		}
	}
	// Capture a cursor pointing inside the rows that will be pruned.
	hist, err := c.EventsHistory(t.Context(), api.EventHistoryOptions{Order: "asc", Limit: 10})
	if err != nil || len(hist.Events) < 2 {
		t.Fatalf("seed history = (%+v, %v)", hist, err)
	}
	staleCursor := hist.Events[0].EventID

	f.clock.advance(10 * 24 * time.Hour)
	if _, err := p.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "fresh", Title: "Fresh"}); err != nil {
		t.Fatal(err)
	}
	rep, err := f.gc(api.ServerGCRequest{
		DryRun:    false,
		OlderThan: (7 * 24 * time.Hour).String(),
		LogKeep:   64 << 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Events == nil || rep.Events.Pruned < 3 {
		t.Fatalf("online GC Events = %+v, want >= 3 pruned", rep.Events)
	}

	// Both project and global HTTP streams must reset for the pruned cursor.
	projPage, err := p.Events(t.Context(), staleCursor, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !projPage.Reset || projPage.Cursor == "" || projPage.Cursor == staleCursor {
		t.Fatalf("project stream after GC prune = %+v, want Reset=true with tip cursor", projPage)
	}
	globalPage, err := c.Events(t.Context(), api.EventStreamOptions{Cursor: staleCursor})
	if err != nil {
		t.Fatal(err)
	}
	if !globalPage.Reset || globalPage.Cursor == "" || globalPage.Cursor == staleCursor {
		t.Fatalf("global stream after GC prune = %+v, want Reset=true with tip cursor", globalPage)
	}
}

func TestOutboxFaultBeforeUnlinkSurvivesOfflineGCWithoutDuplicate(t *testing.T) {
	clock := &gcClock{}
	clock.at.Store(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC).UnixNano())
	dir := t.TempDir()

	s, err := Open(Options{
		DataDir: dir,
		Now:     clock.now,
		Version: "test",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s.Handler())
	c, err := client.New(h.URL, "outbox-gc-host")
	if err != nil {
		t.Fatal(err)
	}
	info, err := c.Register(t.Context(), "demo", "")
	if err != nil {
		t.Fatal(err)
	}
	p := c.Project(info.ID)
	task := gcTodoTask(t, p, "dedup-card", "")
	cursorBefore := mustHeadCursor(t, s.events)

	// Interrupt right after SQLite insert and before unlinking the outbox file.
	s.publicationFault = func(stage string) error {
		if stage == "outbox-before-unlink" {
			return errors.New("injected unlink interruption")
		}
		return nil
	}
	if _, err := p.PutDocument(t.Context(), "dedup-put", task.TaskID, api.Document{
		Path: "notes.md", Text: "durable dedup\n", ExpectedRevision: task.Revision,
	}, nil); err != nil {
		t.Fatal(err)
	}
	s.publicationFault = nil
	firstPage, err := p.Events(t.Context(), cursorBefore, 0)
	if err != nil || len(firstPage.Events) != 1 {
		t.Fatalf("events after insert before unlink = (%+v, %v)", firstPage, err)
	}
	h.Close()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Advance clock past retention and run offline GC (both dry-run and real) BEFORE restart.
	clock.advance(10 * 24 * time.Hour)
	offline, err := OpenOfflineGC(dir, "test")
	if err != nil {
		t.Fatal(err)
	}
	offline.run.now = clock.now
	if _, err := offline.Run(t.Context(), api.ServerGCRequest{
		DryRun:    true,
		OlderThan: (7 * 24 * time.Hour).String(),
		LogKeep:   64 << 20,
	}); err != nil {
		_ = offline.Close()
		t.Fatal(err)
	}
	if _, err := offline.Run(t.Context(), api.ServerGCRequest{
		DryRun:    false,
		OlderThan: (7 * 24 * time.Hour).String(),
		LogKeep:   64 << 20,
	}); err != nil {
		_ = offline.Close()
		t.Fatal(err)
	}
	if err := offline.Close(); err != nil {
		t.Fatal(err)
	}

	// Restart drains the leftover outbox file: dedup row must still exist so zero duplicate is emitted.
	s2, err := Open(Options{
		DataDir: dir,
		Now:     clock.now,
		Version: "test",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s2.Close() }()
	hist, err := s2.events.queryHistory(t.Context(), eventstore.HistoryRequest{
		ProjectID: info.ID,
		Types:     []string{api.EventTypeTaskDocumentUpdated},
		Order:     "asc",
		Limit:     20,
	})
	if err != nil {
		t.Fatal(err)
	}
	var matching []api.Event
	for _, ev := range hist.Events {
		if ev.TaskID == task.TaskID && ev.EventID == firstPage.Events[0].EventID {
			matching = append(matching, ev)
		}
	}
	if len(matching) != 1 {
		t.Fatalf("expected original event preserved without duplicate, got %+v", hist.Events)
	}
	for _, ev := range hist.Events {
		if ev.Seq > firstPage.Events[0].Seq && ev.TaskID == task.TaskID {
			t.Fatalf("duplicate event emitted after offline GC: original=%+v dup=%+v", firstPage.Events[0], ev)
		}
	}
}

func TestOfflineGCHonorsCustomEventMaxRowsAndPinnedSeq(t *testing.T) {
	clock := &gcClock{}
	clock.at.Store(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC).UnixNano())
	dir := t.TempDir()
	var pin atomic.Uint64

	s, err := Open(Options{
		DataDir:           dir,
		Now:               clock.now,
		Version:           "test",
		EventMaxRows:      MinEventMaxRows,
		MinPinnedEventSeq: pin.Load,
		Logger:            slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	// Append 1050 events directly into the hub so row-cap pruning (1000) is triggered within age retention.
	records := make([]eventstore.Record, 1050)
	for i := range records {
		records[i] = eventstore.Record{
			OutboxID: fmt.Sprintf("custom-cap-%d", i),
			Event: api.Event{
				Kind:        "task_created",
				Type:        api.EventTypeTaskCreated,
				ProjectID:   "p-0123456789abcdef",
				ProjectName: "demo",
				TaskID:      fmt.Sprintf("20261201-t-%04d", i),
				At:          clock.now(),
				Source:      "api",
			},
		}
	}
	inserted, err := s.events.appendBatch(t.Context(), records)
	if err != nil || len(inserted) != 1050 {
		t.Fatalf("appendBatch = (%d, %v)", len(inserted), err)
	}
	// Pin at the 21st event so only the first 20 rows (out of 50 excess over 1000) may be pruned.
	pinSeq := inserted[20].Seq
	pin.Store(pinSeq)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Clean shutdown: both offline dry-run and real run honor EventMaxRows=1000 and MinPinnedSeq=pinSeq.
	beforeDry := dataFiles(t, dir)
	offline, err := OpenOfflineGC(dir, "test")
	if err != nil {
		t.Fatal(err)
	}
	offline.run.now = clock.now
	dryRep, err := offline.Run(t.Context(), api.ServerGCRequest{
		DryRun:    true,
		OlderThan: (7 * 24 * time.Hour).String(),
		LogKeep:   64 << 20,
	})
	if err != nil {
		_ = offline.Close()
		t.Fatal(err)
	}
	if dryRep.Events == nil || dryRep.Events.Pruned != 20 || dryRep.Events.PrunedThrough != pinSeq-1 {
		_ = offline.Close()
		t.Fatalf("offline dry-run with custom cap+pin = %+v, want pruned=20 through=%d", dryRep.Events, pinSeq-1)
	}
	afterDry := dataFiles(t, dir)
	for name, want := range beforeDry {
		if got := afterDry[name]; got != want {
			_ = offline.Close()
			t.Fatalf("offline dry-run mutated %s", name)
		}
	}

	realRep, err := offline.Run(t.Context(), api.ServerGCRequest{
		DryRun:    false,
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
	if realRep.Events == nil || realRep.Events.Pruned != 20 || realRep.Events.PrunedThrough != pinSeq-1 {
		t.Fatalf("offline real GC with custom cap+pin = %+v, want pruned=20 through=%d", realRep.Events, pinSeq-1)
	}

	// Unclean shutdown with active MinPinnedEventSeq callback: offline GC must refuse to prune events.
	if err := writeEventRetentionPolicy(dir, eventRetentionPolicy{
		Schema:            1,
		MaxRows:           MinEventMaxRows,
		HasPinnedCallback: true,
		PinnedSeq:         0,
		CleanShutdown:     false,
	}); err != nil {
		t.Fatal(err)
	}
	offlineCrash, err := OpenOfflineGC(dir, "test")
	if err != nil {
		t.Fatal(err)
	}
	offlineCrash.run.now = clock.now
	crashRep, err := offlineCrash.Run(t.Context(), api.ServerGCRequest{
		DryRun:    false,
		OlderThan: (7 * 24 * time.Hour).String(),
		LogKeep:   64 << 20,
	})
	if err != nil {
		_ = offlineCrash.Close()
		t.Fatal(err)
	}
	if err := offlineCrash.Close(); err != nil {
		t.Fatal(err)
	}
	if crashRep.Events == nil || crashRep.Events.Pruned != 0 || len(crashRep.Events.Kept) == 0 || !crashRep.Incomplete() {
		t.Fatalf("unclean shutdown offline GC must refuse event prune, got %+v", crashRep)
	}
}

func TestOpenDoesNotInvokeMinPinnedEventSeqCallback(t *testing.T) {
	// Simulate an embedded host holding its own lifecycle mutex across server.Open()
	// while MinPinnedEventSeq acquires that same mutex. Use TryLock so any regression
	// fails immediately instead of hanging until test timeout.
	var hostMu sync.Mutex
	var calls atomic.Int32
	var calledWhileLocked atomic.Bool
	var pin atomic.Uint64
	pin.Store(42)

	hostMu.Lock()
	s, err := Open(Options{
		DataDir: t.TempDir(),
		Version: "test",
		MinPinnedEventSeq: func() uint64 {
			calls.Add(1)
			if !hostMu.TryLock() {
				calledWhileLocked.Store(true)
				return pin.Load()
			}
			defer hostMu.Unlock()
			return pin.Load()
		},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	openCalls := calls.Load()
	hostMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if calledWhileLocked.Load() || openCalls != 0 {
		_ = s.Close()
		t.Fatalf("MinPinnedEventSeq called synchronously during Open: calls=%d while_locked=%v", openCalls, calledWhileLocked.Load())
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if calls.Load() < 1 {
		t.Fatalf("MinPinnedEventSeq was not persisted on clean Close: calls=%d", calls.Load())
	}
}

func TestOpenFailureAfterEventStoreSkipsPinCallbackAndReleasesLock(t *testing.T) {
	dir := t.TempDir()
	projectsPath := filepath.Join(dir, "projects.json")
	if err := os.WriteFile(projectsPath, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}

	var hostMu sync.Mutex
	var calls atomic.Int32
	var calledWhileLocked atomic.Bool

	hostMu.Lock()
	s, err := Open(Options{
		DataDir: dir,
		Version: "test",
		MinPinnedEventSeq: func() uint64 {
			calls.Add(1)
			if !hostMu.TryLock() {
				calledWhileLocked.Store(true)
				return 99
			}
			defer hostMu.Unlock()
			return 99
		},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	openCalls := calls.Load()
	hostMu.Unlock()
	if s != nil {
		_ = s.Close()
		t.Fatal("expected Open to fail on damaged projects.json")
	}
	if err == nil || !strings.Contains(err.Error(), "projects.json") {
		t.Fatalf("expected original projects.json read error, got: %v", err)
	}
	if calledWhileLocked.Load() || openCalls != 0 {
		t.Fatalf("failed Open invoked MinPinnedEventSeq during cleanup: calls=%d while_locked=%v", openCalls, calledWhileLocked.Load())
	}
	if _, statErr := os.Stat(filepath.Join(dir, "events.sqlite")); statErr != nil {
		t.Fatalf("expected events.sqlite to have been opened before s.load failed: %v", statErr)
	}

	// Repair projects.json and verify server.lock was released by reopening immediately.
	if err := os.Remove(projectsPath); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(Options{
		DataDir: dir,
		Version: "test",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("expected server.lock to be released after failed Open, got: %v", err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestCollectPendingReplayOutboxIDsToleratesConcurrentControlDirRemoval(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(Options{
		DataDir: dir,
		Version: "test",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s.Handler())
	c, err := client.New(h.URL, "dir-race-host")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Register(t.Context(), "alpha", ""); err != nil {
		t.Fatal(err)
	}
	h.Close()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	ctrlDir := filepath.Join(projectRoot(dir, "alpha"), pendingControlDirRel())
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
				_ = os.MkdirAll(ctrlDir, 0o700)
				_ = os.Remove(ctrlDir)
			}
		}
	})
	for range 200 {
		if _, err := collectPendingReplayOutboxIDs(dir); err != nil {
			close(stop)
			wg.Wait()
			t.Fatalf("collectPendingReplayOutboxIDs failed during concurrent dir removal: %v", err)
		}
	}
	close(stop)
	wg.Wait()
}
