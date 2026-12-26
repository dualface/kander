package client

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
)

func TestEventsDecodesProtocol11FieldsAndData(t *testing.T) {
	at := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/projects/p-demo/events" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(api.HeaderProtocol, "11")
		page := api.EventPage{
			Cursor:         "epoch-abc:3",
			PolicyEpoch:    "pol-epoch-1",
			PolicyRevision: 4,
			Events: []api.Event{
				{
					EventID:     "epoch-abc:1",
					Seq:         1,
					At:          at,
					ProjectID:   "p-demo",
					ProjectName: "demo",
					Kind:        api.EventProjectChanged,
					Type:        api.EventTypeProjectRegistered,
					SubjectKind: "project",
					SubjectID:   "p-demo",
					Actor:       "host-a",
					Source:      "api",
					Hop:         0,
					Data:        json.RawMessage(`{"name":"demo","binding":""}`),
				},
				{
					EventID:     "epoch-abc:2",
					Seq:         2,
					At:          at.Add(time.Second),
					ProjectID:   "p-demo",
					ProjectName: "demo",
					Kind:        api.EventTaskChanged,
					Type:        api.EventTypeTaskMoved,
					SubjectKind: "task",
					SubjectID:   "20261215-demo-task",
					TaskID:      "20261215-demo-task",
					PrevState:   "backlog",
					State:       "todo",
					Revision:    2,
					Actor:       "alice",
					Source:      "automation",
					Hop:         3,
					Data:        json.RawMessage(`{"result":"","reason":"ready"}`),
				},
				{
					EventID:     "epoch-abc:3",
					Seq:         3,
					At:          at.Add(2 * time.Second),
					Kind:        api.EventHostChanged,
					Type:        api.EventTypeHostOnline,
					SubjectKind: "host",
					SubjectID:   "host-a",
					Actor:       "host-a",
					Source:      "api",
					Data:        json.RawMessage(`{"host_name":"workstation"}`),
				},
			},
		}
		_ = json.NewEncoder(w).Encode(page)
	}))
	defer srv.Close()

	c, err := New(srv.URL, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	page, err := c.Project("p-demo").Events(t.Context(), "epoch-abc:0", 0)
	if err != nil {
		t.Fatal(err)
	}
	if page.Cursor != "epoch-abc:3" || page.Reset || page.PolicyEpoch != "pol-epoch-1" || page.PolicyRevision != 4 {
		t.Fatalf("unexpected page envelope: %+v", page)
	}
	if len(page.Events) != 3 {
		t.Fatalf("events count = %d, want 3", len(page.Events))
	}
	ev := page.Events[1]
	if ev.EventID != "epoch-abc:2" || ev.Type != api.EventTypeTaskMoved || ev.PrevState != "backlog" || ev.State != "todo" ||
		ev.SubjectKind != "task" || ev.SubjectID != "20261215-demo-task" || ev.Actor != "alice" || ev.Source != "automation" || ev.Hop != 3 {
		t.Fatalf("decoded task.moved event mismatch: %+v", ev)
	}
	var payload map[string]string
	if err := json.Unmarshal(ev.Data, &payload); err != nil {
		t.Fatalf("unmarshal event data: %v", err)
	}
	if payload["reason"] != "ready" {
		t.Fatalf("event data = %v, want reason=ready", payload)
	}
	if page.Events[0].Kind != api.EventProjectChanged || page.Events[2].Kind != api.EventHostChanged {
		t.Fatalf("new kinds did not decode cleanly: %+v / %+v", page.Events[0], page.Events[2])
	}
}
