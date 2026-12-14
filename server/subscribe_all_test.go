package server_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/client"
	"github.com/dualface/kander/v2/server"
)

func openTestEmbeddedServer(t *testing.T) (*server.Server, *httptest.Server, *client.Client) {
	t.Helper()
	s, err := server.Open(server.Options{
		DataDir: t.TempDir(),
		Version: "test",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s.Handler())
	t.Cleanup(func() {
		h.Close()
		_ = s.Close()
	})
	c, err := client.New(h.URL, "embed-host")
	if err != nil {
		t.Fatal(err)
	}
	return s, h, c
}

func TestSubscribeAllLiveReplayFiltersAndLifecycle(t *testing.T) {
	s, _, c := openTestEmbeddedServer(t)
	ctx := t.Context()

	alpha, err := c.Register(ctx, "alpha", "")
	if err != nil {
		t.Fatal(err)
	}
	beta, err := c.Register(ctx, "beta", "")
	if err != nil {
		t.Fatal(err)
	}

	// Capture initial cursor via global stream.
	initPage, err := c.Events(ctx, api.EventStreamOptions{})
	if err != nil {
		t.Fatal(err)
	}

	// Validation errors.
	if _, err := s.SubscribeAll(ctx, "", server.SubscribeFilter{Types: []string{"bad_filter"}}); err == nil {
		t.Fatal("expected invalid_request error for malformed type filter")
	} else {
		var ae *api.Error
		if !errors.As(err, &ae) || ae.Code != api.CodeInvalidRequest {
			t.Fatalf("bad type filter error = %v, want %q", err, api.CodeInvalidRequest)
		}
	}
	if _, err := s.SubscribeAll(ctx, "", server.SubscribeFilter{Projects: []string{"no-such-project"}}); err == nil {
		t.Fatal("expected not_found error for unknown project")
	} else {
		var ae *api.Error
		if !errors.As(err, &ae) || ae.Code != api.CodeNotFound {
			t.Fatalf("unknown project error = %v, want %q", err, api.CodeNotFound)
		}
	}

	// Filtered subscriber: project by name ("beta") + wildcard ("task.*").
	subCtx, cancelSub := context.WithCancel(ctx)
	betaSub, err := s.SubscribeAll(subCtx, initPage.Cursor, server.SubscribeFilter{
		Projects: []string{"beta"},
		Types:    []string{"task.*"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Unfiltered subscriber for multi-project live events.
	allCtx, cancelAll := context.WithCancel(ctx)
	allSub, err := s.SubscribeAll(allCtx, initPage.Cursor, server.SubscribeFilter{})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := c.Project(alpha.ID).NewTask(ctx, "", api.NewTask{Type: "feature", Slug: "a1", Title: "Alpha 1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Project(beta.ID).NewTask(ctx, "", api.NewTask{Type: "feature", Slug: "b1", Title: "Beta 1"}); err != nil {
		t.Fatal(err)
	}

	// allSub receives both events.
	for i, wantProj := range []string{alpha.ID, beta.ID} {
		select {
		case n, ok := <-allSub:
			if !ok || n.Reset || n.Event.ProjectID != wantProj {
				t.Fatalf("allSub[%d] = (%+v, %v), want project %s", i, n, ok, wantProj)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for allSub[%d]", i)
		}
	}

	// betaSub receives only beta's event.
	select {
	case n, ok := <-betaSub:
		if !ok || n.Reset || n.Event.ProjectID != beta.ID || n.Event.Type != api.EventTypeTaskCreated {
			t.Fatalf("betaSub = (%+v, %v), want beta task.created", n, ok)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for betaSub")
	}

	// Replay from initPage.Cursor delivers existing matching events immediately.
	replayCtx, cancelReplay := context.WithCancel(ctx)
	replaySub, err := s.SubscribeAll(replayCtx, initPage.Cursor, server.SubscribeFilter{
		Projects: []string{alpha.ID},
		Types:    []string{api.EventTypeTaskCreated},
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case n, ok := <-replaySub:
		if !ok || n.Reset || n.Event.ProjectID != alpha.ID {
			t.Fatalf("replaySub = (%+v, %v), want alpha replay", n, ok)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for replaySub")
	}
	cancelReplay()
	select {
	case _, ok := <-replaySub:
		if ok {
			t.Fatal("expected replaySub channel to close on context cancel")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("replaySub did not close after cancel")
	}

	// Slow reader overflow: emit > 64 events without reading -> writer never blocks and reader sees Reset: true.
	slowCtx, cancelSlow := context.WithCancel(ctx)
	defer cancelSlow()
	tipPage, err := c.Events(ctx, api.EventStreamOptions{})
	if err != nil {
		t.Fatal(err)
	}
	slowSub, err := s.SubscribeAll(slowCtx, tipPage.Cursor, server.SubscribeFilter{})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 70 {
		if _, err := c.Project(alpha.ID).NewTask(ctx, "", api.NewTask{
			Type:  "chore",
			Slug:  fmt.Sprintf("burst-%d", i),
			Title: fmt.Sprintf("Burst %d", i),
		}); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case n, ok := <-slowSub:
		if !ok || !n.Reset || n.Cursor == "" {
			t.Fatalf("slowSub overflow notification = (%+v, %v), want Reset=true with tip cursor", n, ok)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for slowSub reset")
	}

	// Cancel betaSub and allSub cleanly.
	cancelSub()
	cancelAll()
	for name, ch := range map[string]<-chan server.Notification{"betaSub": betaSub, "allSub": allSub} {
		deadline := time.After(2 * time.Second)
		for {
			select {
			case _, ok := <-ch:
				if !ok {
					goto closed
				}
			case <-deadline:
				t.Fatalf("%s did not close on cancel", name)
			}
		}
	closed:
	}
}

func TestSubscribeAllClosesOnServerClose(t *testing.T) {
	s, err := server.Open(server.Options{
		DataDir: t.TempDir(),
		Version: "test",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	ch, err := s.SubscribeAll(t.Context(), "", server.SubscribeFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(2 * time.Second)
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal("SubscribeAll channel did not close on Server.Close")
		}
	}
}
