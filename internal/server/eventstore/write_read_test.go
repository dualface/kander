package eventstore

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
)

func TestAppendBatchIdempotencyUint64AndValidation(t *testing.T) {
	dir := t.TempDir()
	baseTime := time.Date(2026, 12, 14, 12, 0, 0, 123456789, time.UTC)
	store, err := Open(dir, fixedClock(baseTime))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Append initial batch including uint64 max Revision & Generation and exact 16 KiB Data.
	maxDataPrefix := `{"pad":"`
	maxDataSuffix := `"}`
	exactMaxData := json.RawMessage(maxDataPrefix + strings.Repeat("x", api.MaxEventDataBytes-len(maxDataPrefix)-len(maxDataSuffix)) + maxDataSuffix)
	if len(exactMaxData) != api.MaxEventDataBytes {
		t.Fatalf("test bug: exactMaxData len = %d", len(exactMaxData))
	}

	inserted, err := store.AppendBatch(t.Context(), []Record{
		{
			OutboxID: "outbox-1",
			Event: api.Event{
				ProjectID:   "p-alpha",
				ProjectName: "alpha",
				Kind:        api.EventTaskChanged,
				Type:        api.EventTypeTaskCreated,
				SubjectKind: "task",
				SubjectID:   "20261214-a-task",
				TaskID:      "20261214-a-task",
				State:       "backlog",
				Revision:    math.MaxUint64,
				Generation:  math.MaxUint64 - 1,
				Actor:       "dualface",
				Source:      "api",
				Hop:         2,
				Data:        exactMaxData,
				At:          baseTime.Add(5 * time.Nanosecond),
			},
		},
		{
			OutboxID: "", // Empty outbox_id allows unkeyed writes.
			Event: api.Event{
				ProjectID: "p-alpha",
				Kind:      api.EventClaimChanged,
				Type:      api.EventTypeClaimAcquired,
				TaskID:    "20261214-a-task",
				At:        baseTime.Add(15 * time.Nanosecond),
			},
		},
		{
			OutboxID: "", // Second empty outbox_id must NOT collide.
			Event: api.Event{
				ProjectID: "p-alpha",
				Kind:      api.EventClaimChanged,
				Type:      api.EventTypeClaimReleased,
				TaskID:    "20261214-a-task",
				// Zero At uses store clock.
			},
		},
	})
	if err != nil {
		t.Fatalf("AppendBatch: %v", err)
	}
	if len(inserted) != 3 {
		t.Fatalf("inserted len = %d; want 3", len(inserted))
	}
	if inserted[0].Seq != 1 || inserted[1].Seq != 2 || inserted[2].Seq != 3 {
		t.Fatalf("seqs = (%d, %d, %d); want (1, 2, 3)", inserted[0].Seq, inserted[1].Seq, inserted[2].Seq)
	}
	if inserted[0].EventID != FormatCursor(store.Epoch(), 1) {
		t.Fatalf("event_id = %q; want %q", inserted[0].EventID, FormatCursor(store.Epoch(), 1))
	}
	if !inserted[2].At.Equal(baseTime) {
		t.Fatalf("defaulted At = %v; want %v", inserted[2].At, baseTime)
	}

	// Duplicate outbox_id returns 0 newly inserted events; mixed batch inserts only new ones.
	dupOnly, err := store.AppendBatch(t.Context(), []Record{
		{OutboxID: "outbox-1", Event: api.Event{Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated}},
	})
	if err != nil {
		t.Fatalf("duplicate AppendBatch: %v", err)
	}
	if len(dupOnly) != 0 {
		t.Fatalf("duplicate batch returned %d events; want 0", len(dupOnly))
	}

	mixed, err := store.AppendBatch(t.Context(), []Record{
		{OutboxID: "outbox-1", Event: api.Event{Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated}},
		{OutboxID: "outbox-2", Event: api.Event{Kind: api.EventTaskChanged, Type: api.EventTypeTaskMoved}},
	})
	if err != nil {
		t.Fatalf("mixed AppendBatch: %v", err)
	}
	// SQLite AUTOINCREMENT advances its counter on ignored UNIQUE conflicts, so
	// seq is strictly monotonic (> 3) while total stored rows remain exact (4).
	if len(mixed) != 1 || mixed[0].Seq <= inserted[2].Seq || mixed[0].Type != api.EventTypeTaskMoved {
		t.Fatalf("mixed inserted = %+v; want 1 event with seq > %d", mixed, inserted[2].Seq)
	}
	wantHeadAfterMixed := mixed[0].Seq

	// Verify uint64 max Revision/Generation, exact 4-row count, and Data round-trip from SQLite.
	hist, err := store.QueryHistory(t.Context(), HistoryRequest{Order: "asc", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(hist.Events) != 4 {
		t.Fatalf("stored event count = %d; want 4", len(hist.Events))
	}
	got0 := hist.Events[0]
	if got0.Revision != math.MaxUint64 || got0.Generation != math.MaxUint64-1 {
		t.Fatalf("uint64 round-trip failed: rev=%d gen=%d", got0.Revision, got0.Generation)
	}
	if string(got0.Data) != string(exactMaxData) {
		t.Fatalf("max-size data round-trip length=%d; want %d", len(got0.Data), len(exactMaxData))
	}

	// Validation failure cases must reject the entire batch atomically.
	overMaxData := json.RawMessage(maxDataPrefix + strings.Repeat("x", api.MaxEventDataBytes-len(maxDataPrefix)-len(maxDataSuffix)+1) + maxDataSuffix)
	badRecords := []struct {
		name string
		rec  Record
	}{
		{"empty_kind", Record{Event: api.Event{Type: api.EventTypeTaskCreated}}},
		{"invalid_type", Record{Event: api.Event{Kind: api.EventTaskChanged, Type: "task.bogus"}}},
		{"wildcard_type", Record{Event: api.Event{Kind: api.EventTaskChanged, Type: "task.*"}}},
		{"negative_hop", Record{Event: api.Event{Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, Hop: -1}}},
		{"oversized_data", Record{Event: api.Event{Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, Data: overMaxData}}},
		{"array_data", Record{Event: api.Event{Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, Data: json.RawMessage(`[1,2]`)}}},
		{"string_data", Record{Event: api.Event{Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, Data: json.RawMessage(`"hello"`)}}},
		{"null_data", Record{Event: api.Event{Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, Data: json.RawMessage(`null`)}}},
		{"non_compact_space", Record{Event: api.Event{Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, Data: json.RawMessage(`{"a": 1}`)}}},
		{"non_compact_newline", Record{Event: api.Event{Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, Data: json.RawMessage("{\"a\":1}\n")}}},
		{"trailing_json", Record{Event: api.Event{Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, Data: json.RawMessage(`{"a":1}{"b":2}`)}}},
		{"invalid_utf8", Record{Event: api.Event{Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, Data: json.RawMessage([]byte{'{', '"', 'a', '"', ':', '"', 0xff, '"', '}'})}}},
	}
	for _, tc := range badRecords {
		t.Run(tc.name, func(t *testing.T) {
			_, err := store.AppendBatch(t.Context(), []Record{
				{OutboxID: "should-not-commit-" + tc.name, Event: api.Event{Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated}},
				tc.rec,
			})
			if !errors.Is(err, ErrInvalidRecord) {
				t.Fatalf("AppendBatch(%s) = %v; want ErrInvalidRecord", tc.name, err)
			}
		})
	}
	// Head seq must remain unchanged after all rejected batches.
	_, headSeq, err := store.HeadCursor(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if headSeq != wantHeadAfterMixed {
		t.Fatalf("headSeq after invalid batches = %d; want %d", headSeq, wantHeadAfterMixed)
	}
}

func TestReadPageCursorsProjectResetIsolationAndFilteredPaging(t *testing.T) {
	dir := t.TempDir()
	baseTime := time.Date(2026, 12, 14, 13, 0, 0, 0, time.UTC)
	store, err := Open(dir, fixedClock(baseTime))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	startCursor, startHead, err := store.HeadCursor(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if startHead != 0 || startCursor != FormatCursor(store.Epoch(), 0) {
		t.Fatalf("initial HeadCursor = (%q, %d)", startCursor, startHead)
	}

	// Append events across projects A, B, and host-level (project_id="").
	_, err = store.AppendBatch(t.Context(), []Record{
		{Event: api.Event{ProjectID: "p-a", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, TaskID: "t1"}},
		{Event: api.Event{ProjectID: "p-b", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, TaskID: "t2"}},
		{Event: api.Event{ProjectID: "p-a", Kind: api.EventClaimChanged, Type: api.EventTypeClaimAcquired, TaskID: "t1"}},
		{Event: api.Event{ProjectID: "p-a", Kind: api.EventTaskChanged, Type: api.EventTypeTaskMoved, TaskID: "t1"}},
		{Event: api.Event{ProjectID: "", Kind: api.EventHostChanged, Type: api.EventTypeHostOnline}},
		{Event: api.Event{ProjectID: "p-a", Kind: api.EventStartOrderChanged, Type: api.EventTypeStartOrderCreated, OrderID: "o1"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Empty, malformed, wrong-epoch, and future cursors must reset.
	for _, badCursor := range []string{
		"",
		"not-a-cursor",
		store.Epoch() + ":01",
		store.Epoch() + ":-1",
		"wrongepoch:0",
		FormatCursor(store.Epoch(), 99),
	} {
		page, err := store.ReadPage(t.Context(), ReadPageRequest{Cursor: badCursor, ProjectID: "p-a"})
		if err != nil {
			t.Fatalf("ReadPage(%q): %v", badCursor, err)
		}
		if !page.Reset || page.Cursor != FormatCursor(store.Epoch(), 6) || len(page.Events) != 0 {
			t.Fatalf("ReadPage(%q) = %+v; want Reset=true at seq 6", badCursor, page)
		}
	}

	// Filtered pagination with limit=1 across task.* and start_order.* must never skip matches.
	var collected []uint64
	cursor := startCursor
	for step := 0; ; step++ {
		if step > 10 {
			t.Fatal("pagination loop did not terminate")
		}
		page, err := store.ReadPage(t.Context(), ReadPageRequest{
			Cursor:    cursor,
			ProjectID: "p-a",
			Types:     []string{"task.*", "start_order.*"},
			Limit:     1,
		})
		if err != nil {
			t.Fatal(err)
		}
		if page.Reset {
			t.Fatalf("unexpected reset on step %d: %+v", step, page)
		}
		for _, ev := range page.Events {
			collected = append(collected, ev.Seq)
		}
		cursor = page.Cursor
		if !page.HasMore {
			break
		}
	}
	// Project A matches task.* at seq 1, 4 and start_order.* at seq 6.
	if len(collected) != 3 || collected[0] != 1 || collected[1] != 4 || collected[2] != 6 {
		t.Fatalf("filtered paginated seqs = %v; want [1 4 6]", collected)
	}
	if cursor != FormatCursor(store.Epoch(), 6) {
		t.Fatalf("final cursor = %q; want head seq 6", cursor)
	}

	// RecordProjectReset for p-a isolates p-a from p-b and from global stream.
	cursorBeforeReset := FormatCursor(store.Epoch(), 2)
	resetMarker := Record{
		OutboxID: "import-p-a-1",
		Event: api.Event{
			ProjectID:   "p-a",
			ProjectName: "a",
			Kind:        api.EventProjectChanged,
			Type:        api.EventTypeProjectImported,
		},
	}
	ins1, err := store.RecordProjectReset(t.Context(), "p-a", resetMarker)
	if err != nil {
		t.Fatal(err)
	}
	if len(ins1) != 1 || ins1[0].Seq != 7 {
		t.Fatalf("first RecordProjectReset = %+v; want seq 7", ins1)
	}
	// Idempotent replay with same outbox_id returns 0 events.
	ins2, err := store.RecordProjectReset(t.Context(), "p-a", resetMarker)
	if err != nil {
		t.Fatal(err)
	}
	if len(ins2) != 0 {
		t.Fatalf("duplicate RecordProjectReset returned %d events; want 0", len(ins2))
	}

	// Project A stream at cursor seq 2 (< reset_seq 7) must Reset.
	pageA, err := store.ReadPage(t.Context(), ReadPageRequest{Cursor: cursorBeforeReset, ProjectID: "p-a"})
	if err != nil {
		t.Fatal(err)
	}
	if !pageA.Reset || pageA.Cursor != FormatCursor(store.Epoch(), 7) {
		t.Fatalf("project A after reset = %+v; want Reset=true at seq 7", pageA)
	}
	// Project A at cursor seq 7 (== reset_seq 7) does NOT reset.
	pageAAtReset, err := store.ReadPage(t.Context(), ReadPageRequest{Cursor: FormatCursor(store.Epoch(), 7), ProjectID: "p-a"})
	if err != nil {
		t.Fatal(err)
	}
	if pageAAtReset.Reset {
		t.Fatalf("project A at reset seq should not reset: %+v", pageAAtReset)
	}

	// Project B stream at cursor seq 2 is unaffected by project A reset.
	pageB, err := store.ReadPage(t.Context(), ReadPageRequest{Cursor: cursorBeforeReset, ProjectID: "p-b"})
	if err != nil {
		t.Fatal(err)
	}
	if pageB.Reset || len(pageB.Events) != 0 || pageB.Cursor != FormatCursor(store.Epoch(), 7) {
		t.Fatalf("project B was affected by project A reset: %+v", pageB)
	}

	// Global stream (ProjectID == "", even filtered by Projects=["p-a"]) ignores project_resets
	// and delivers the project.imported marker event.
	globalPage, err := store.ReadPage(t.Context(), ReadPageRequest{
		Cursor:   cursorBeforeReset,
		Projects: []string{"p-a"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if globalPage.Reset {
		t.Fatalf("global stream should ignore project_resets: %+v", globalPage)
	}
	if len(globalPage.Events) != 4 || globalPage.Events[3].Type != api.EventTypeProjectImported || globalPage.Events[3].Seq != 7 {
		t.Fatalf("global stream events = %+v; want seqs [3 4 6 7] ending in project.imported", globalPage.Events)
	}
}

func TestQueryHistoryKeysetPaginationAndFilters(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	store, err := Open(dir, fixedClock(t0))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Insert sub-second nanosecond ordered timestamps across tasks and groups.
	_, err = store.AppendBatch(t.Context(), []Record{
		{Event: api.Event{ProjectID: "p-1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, TaskID: "t1", GroupID: "g1", At: t0.Add(10 * time.Nanosecond)}},
		{Event: api.Event{ProjectID: "p-1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskMoved, TaskID: "t1", GroupID: "g1", At: t0.Add(20 * time.Nanosecond)}},
		{Event: api.Event{ProjectID: "p-2", Kind: api.EventGroupChanged, Type: api.EventTypeGroupReconciled, GroupID: "g2", At: t0.Add(30 * time.Nanosecond)}},
		{Event: api.Event{ProjectID: "p-1", Kind: api.EventClaimChanged, Type: api.EventTypeClaimAcquired, TaskID: "t2", GroupID: "g1", At: t0.Add(40 * time.Nanosecond)}},
		{Event: api.Event{ProjectID: "p-1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskConfirmed, TaskID: "t1", GroupID: "g1", At: t0.Add(50 * time.Nanosecond)}},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Desc keyset pagination (default order) with Limit=2.
	p1, err := store.QueryHistory(t.Context(), HistoryRequest{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !p1.HasMore || p1.NextBeforeSeq != 4 || p1.NextAfterSeq != 0 || p1.HeadSeq != 5 || len(p1.Events) != 2 || p1.Events[0].Seq != 5 || p1.Events[1].Seq != 4 {
		t.Fatalf("desc page 1 = %+v", p1)
	}
	p2, err := store.QueryHistory(t.Context(), HistoryRequest{BeforeSeq: p1.NextBeforeSeq, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !p2.HasMore || p2.NextBeforeSeq != 2 || len(p2.Events) != 2 || p2.Events[0].Seq != 3 || p2.Events[1].Seq != 2 {
		t.Fatalf("desc page 2 = %+v", p2)
	}
	p3, err := store.QueryHistory(t.Context(), HistoryRequest{BeforeSeq: p2.NextBeforeSeq, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if p3.HasMore || p3.NextBeforeSeq != 0 || len(p3.Events) != 1 || p3.Events[0].Seq != 1 {
		t.Fatalf("desc page 3 = %+v", p3)
	}

	// Asc keyset pagination with TaskID + Types filter.
	a1, err := store.QueryHistory(t.Context(), HistoryRequest{
		ProjectID: "p-1",
		TaskID:    "t1",
		Types:     []string{"task.*"},
		Order:     "asc",
		Limit:     2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !a1.HasMore || a1.NextAfterSeq != 2 || a1.NextBeforeSeq != 0 || len(a1.Events) != 2 || a1.Events[0].Seq != 1 || a1.Events[1].Seq != 2 {
		t.Fatalf("asc page 1 = %+v", a1)
	}
	a2, err := store.QueryHistory(t.Context(), HistoryRequest{
		ProjectID: "p-1",
		TaskID:    "t1",
		Types:     []string{"task.*"},
		Order:     "asc",
		AfterSeq:  a1.NextAfterSeq,
		Limit:     2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if a2.HasMore || a2.NextAfterSeq != 0 || len(a2.Events) != 1 || a2.Events[0].Seq != 5 {
		t.Fatalf("asc page 2 = %+v", a2)
	}

	// Sub-second nanosecond Since/Until bounds + GroupID filter.
	since := t0.Add(20 * time.Nanosecond)
	until := t0.Add(40 * time.Nanosecond)
	window, err := store.QueryHistory(t.Context(), HistoryRequest{
		GroupID: "g1",
		Since:   &since,
		Until:   &until,
		Order:   "asc",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(window.Events) != 2 || window.Events[0].Seq != 2 || window.Events[1].Seq != 4 {
		t.Fatalf("nanosecond window events = %+v; want seqs [2 4]", window.Events)
	}

	// Invalid queries must return ErrInvalidQuery.
	badSince := t0.Add(100 * time.Nanosecond)
	badUntil := t0.Add(10 * time.Nanosecond)
	badQueries := []HistoryRequest{
		{Order: "sideways"},
		{Order: "desc", AfterSeq: 1},
		{Order: "asc", BeforeSeq: 5},
		{Since: &badSince, Until: &badUntil},
		{Limit: -1},
		{Types: []string{"invalid.*"}},
	}
	for i, q := range badQueries {
		if _, err := store.QueryHistory(t.Context(), q); !errors.Is(err, ErrInvalidQuery) {
			t.Fatalf("bad query[%d] = %v; want ErrInvalidQuery", i, err)
		}
	}

	// uint64 keyset bounds above math.MaxInt64 must not overflow to negative SQLite values.
	for _, bound := range []uint64{math.MaxInt64 + 1, math.MaxUint64} {
		descHigh, err := store.QueryHistory(t.Context(), HistoryRequest{Order: "desc", BeforeSeq: bound, Limit: 10})
		if err != nil {
			t.Fatalf("desc BeforeSeq=%d: %v", bound, err)
		}
		if len(descHigh.Events) != 5 || descHigh.Events[0].Seq != 5 || descHigh.Events[4].Seq != 1 || descHigh.HasMore {
			t.Fatalf("desc BeforeSeq=%d = %+v; want all 5 events [5..1]", bound, descHigh)
		}
		ascHigh, err := store.QueryHistory(t.Context(), HistoryRequest{Order: "asc", AfterSeq: bound, Limit: 10})
		if err != nil {
			t.Fatalf("asc AfterSeq=%d: %v", bound, err)
		}
		if len(ascHigh.Events) != 0 || ascHigh.HasMore || ascHigh.HeadSeq != 5 {
			t.Fatalf("asc AfterSeq=%d = %+v; want empty page with HeadSeq=5", bound, ascHigh)
		}
	}
}
