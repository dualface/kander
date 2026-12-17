package client_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/client"
	"github.com/dualface/kander/v2/server"
)

func TestClientEventStreamAndHistory(t *testing.T) {
	s, err := server.Open(server.Options{
		DataDir: t.TempDir(),
		Version: "test",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s.Handler())
	t.Cleanup(func() { h.Close(); _ = s.Close() })

	c, err := client.New(h.URL, "sdk-host")
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	info, err := c.Register(ctx, "demo", "")
	if err != nil {
		t.Fatal(err)
	}
	p := c.Project(info.ID)

	initPage, err := p.Events(ctx, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	task, err := p.NewTask(ctx, "", api.NewTask{Type: "feature", Slug: "sdk-1", Title: "SDK 1"})
	if err != nil {
		t.Fatal(err)
	}
	otherTask, err := p.NewTask(ctx, "", api.NewTask{Type: "feature", Slug: "sdk-2", Title: "SDK 2"})
	if err != nil {
		t.Fatal(err)
	}

	projStream, err := p.EventsWithOptions(ctx, api.EventStreamOptions{
		Cursor: initPage.Cursor,
		TaskID: task.TaskID,
		Types:  []string{api.EventTypeTaskCreated},
		Limit:  10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(projStream.Events) != 1 || projStream.Events[0].TaskID != task.TaskID {
		t.Fatalf("Project.EventsWithOptions = %+v", projStream)
	}

	globalStream, err := c.Events(ctx, api.EventStreamOptions{
		Cursor:   initPage.Cursor,
		Projects: []string{"demo"},
		TaskID:   otherTask.TaskID,
		Types:    []string{"task.*"},
		Limit:    10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(globalStream.Events) != 1 || globalStream.Events[0].TaskID != otherTask.TaskID {
		t.Fatalf("Client.Events = %+v", globalStream)
	}

	emptyGroupStream, err := c.Events(ctx, api.EventStreamOptions{
		Cursor:  initPage.Cursor,
		GroupID: "20261217-nonexistent-group",
		Limit:   10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(emptyGroupStream.Events) != 0 {
		t.Fatalf("Client.Events(GroupID) = %+v, want empty", emptyGroupStream)
	}

	projHist, err := p.EventsHistory(ctx, api.EventHistoryOptions{TaskID: task.TaskID, Order: "asc", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(projHist.Events) != 1 || projHist.Events[0].TaskID != task.TaskID {
		t.Fatalf("Project.EventsHistory = %+v", projHist)
	}

	globalHist, err := c.EventsHistory(ctx, api.EventHistoryOptions{Projects: []string{info.ID}, Order: "desc", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(globalHist.Events) == 0 || globalHist.Events[0].TaskID != otherTask.TaskID {
		t.Fatalf("Client.EventsHistory = %+v", globalHist)
	}
}

func TestClientEventMethodsRequireProtocol11(t *testing.T) {
	var domainHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/version":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.VersionInfo{
				ServerVersion: "old-server",
				Protocol:      10,
				MinProtocol:   api.MinProtocolVersion,
			})
		case "/api/v1/projects/p-0123456789abcdef/events":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.EventPage{Cursor: "e:0"})
		default:
			domainHits.Add(1)
			http.Error(w, "unexpected domain call", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c, err := client.New(srv.URL, "sdk-host")
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	p := c.Project("p-0123456789abcdef")

	if _, err := p.Events(ctx, "", 0); err != nil {
		t.Fatalf("legacy Project.Events failed against proto 10 server: %v", err)
	}

	checkIncompatible := func(name string, err error) {
		t.Helper()
		if !api.IsCode(err, api.CodeProtocolIncompatible) {
			t.Fatalf("%s error = %v, want %q", name, err, api.CodeProtocolIncompatible)
		}
	}
	_, err = c.Events(ctx, api.EventStreamOptions{})
	checkIncompatible("Client.Events", err)
	_, err = c.EventsHistory(ctx, api.EventHistoryOptions{})
	checkIncompatible("Client.EventsHistory", err)
	_, err = p.EventsWithOptions(ctx, api.EventStreamOptions{})
	checkIncompatible("Project.EventsWithOptions", err)
	_, err = p.EventsHistory(ctx, api.EventHistoryOptions{})
	checkIncompatible("Project.EventsHistory", err)

	if hits := domainHits.Load(); hits != 0 {
		t.Fatalf("Protocol 11 methods sent %d domain requests to proto 10 server, want 0", hits)
	}
}
