package eventstore

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
)

func TestReadPageTaskAndGroupFiltersAndValidation(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	store, err := Open(dir, fixedClock(base))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	startCursor, _, err := store.HeadCursor(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	_, err = store.AppendBatch(t.Context(), []Record{
		{Event: api.Event{ProjectID: "p-a", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, TaskID: "t-1", GroupID: "g-1"}},
		{Event: api.Event{ProjectID: "p-a", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, TaskID: "t-2", GroupID: "g-1"}},
		{Event: api.Event{ProjectID: "p-a", Kind: api.EventClaimChanged, Type: api.EventTypeClaimAcquired, TaskID: "t-1", GroupID: "g-1"}},
		{Event: api.Event{ProjectID: "p-b", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, TaskID: "t-1", GroupID: "g-2"}},
		{Event: api.Event{ProjectID: "p-a", Kind: api.EventTaskChanged, Type: api.EventTypeTaskMoved, TaskID: "t-1", GroupID: "g-1"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	var taskSeqs []uint64
	cur := startCursor
	for range 10 {
		page, err := store.ReadPage(t.Context(), ReadPageRequest{
			Cursor:    cur,
			ProjectID: "p-a",
			TaskID:    "t-1",
			Limit:     1,
		})
		if err != nil {
			t.Fatal(err)
		}
		if page.Reset {
			t.Fatalf("unexpected reset: %+v", page)
		}
		for _, ev := range page.Events {
			taskSeqs = append(taskSeqs, ev.Seq)
		}
		cur = page.Cursor
		if !page.HasMore {
			break
		}
	}
	if len(taskSeqs) != 3 || taskSeqs[0] != 1 || taskSeqs[1] != 3 || taskSeqs[2] != 5 {
		t.Fatalf("project+task_id seqs = %v, want [1 3 5]", taskSeqs)
	}
	if cur != FormatCursor(store.Epoch(), 5) {
		t.Fatalf("final cursor = %q, want head seq 5", cur)
	}

	groupPage, err := store.ReadPage(t.Context(), ReadPageRequest{
		Cursor:  startCursor,
		GroupID: "g-1",
		Types:   []string{"task.*"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(groupPage.Events) != 3 || groupPage.Events[0].Seq != 1 || groupPage.Events[1].Seq != 2 || groupPage.Events[2].Seq != 5 {
		t.Fatalf("group_id+types events = %+v, want seqs [1 2 5]", groupPage.Events)
	}

	bothPage, err := store.ReadPage(t.Context(), ReadPageRequest{
		Cursor:  startCursor,
		TaskID:  "t-1",
		GroupID: "g-2",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(bothPage.Events) != 1 || bothPage.Events[0].Seq != 4 || bothPage.Events[0].ProjectID != "p-b" {
		t.Fatalf("task_id+group_id events = %+v, want seq [4]", bothPage.Events)
	}

	emptyPage, err := store.ReadPage(t.Context(), ReadPageRequest{
		Cursor: startCursor,
		TaskID: "no-match",
	})
	if err != nil {
		t.Fatal(err)
	}
	if emptyPage.Reset || len(emptyPage.Events) != 0 || emptyPage.Cursor != FormatCursor(store.Epoch(), 5) {
		t.Fatalf("empty filtered page = %+v, want cursor at head seq 5", emptyPage)
	}

	badValues := []string{
		strings.Repeat("x", 257),
		"bad\x00value",
		string([]byte{0xff, 0xfe}),
	}
	for _, bad := range badValues {
		if _, err := store.ReadPage(t.Context(), ReadPageRequest{Cursor: startCursor, TaskID: bad}); !errors.Is(err, ErrInvalidQuery) {
			t.Fatalf("ReadPage(TaskID=%q) = %v, want ErrInvalidQuery", bad, err)
		}
		if _, err := store.ReadPage(t.Context(), ReadPageRequest{Cursor: startCursor, GroupID: bad}); !errors.Is(err, ErrInvalidQuery) {
			t.Fatalf("ReadPage(GroupID=%q) = %v, want ErrInvalidQuery", bad, err)
		}
		if _, err := store.QueryHistory(t.Context(), HistoryRequest{TaskID: bad}); !errors.Is(err, ErrInvalidQuery) {
			t.Fatalf("QueryHistory(TaskID=%q) = %v, want ErrInvalidQuery", bad, err)
		}
		if _, err := store.QueryHistory(t.Context(), HistoryRequest{GroupID: bad}); !errors.Is(err, ErrInvalidQuery) {
			t.Fatalf("QueryHistory(GroupID=%q) = %v, want ErrInvalidQuery", bad, err)
		}
	}
}
