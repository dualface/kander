package eventcmd

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/server"
)

func startEventServer(t *testing.T, denied ...string) (*httptest.Server, *client.Client) {
	t.Helper()
	srv, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Hooks: server.Hooks{Authorize: func(_ context.Context, r server.Request) error {
		for _, pattern := range denied {
			if r.Pattern == pattern {
				return errors.New("denied")
			}
		}
		return nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { hs.Close(); srv.Close() })
	c, err := client.New(hs.URL, "c-event-lookup")
	if err != nil {
		t.Fatal(err)
	}
	return hs, c
}

func addEventProject(t *testing.T, c *client.Client, name, title string) (api.Project, string) {
	t.Helper()
	info, err := c.RegisterBinding(t.Context(), api.RegisterProject{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	task, err := c.Project(info.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{Slug: title, Title: title, Type: "feature", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	return info, task.TaskID
}

func wantEventsOf(t *testing.T, taskID string, args ...string) {
	t.Helper()
	for _, mode := range [][]string{{"list", "--json"}, {"tail", "--json", "--since", time.Now().Add(-time.Hour).UTC().Format(time.RFC3339), "--limit", "1", "--type", "task.created", "--timeout", "20"}} {
		code, stdout, stderr := runEvents(t, append(mode, args...)...)
		if code != 0 || !strings.Contains(stdout, taskID) {
			t.Fatalf("%v %v: code=%d stdout=%s stderr=%s", mode, args, code, stdout, stderr)
		}
	}
}

func TestServerOverrideResolvesTheNameOnThatServer(t *testing.T) {
	setupIsolatedEnv(t)
	bound, boundClient := startEventServer(t)
	other, otherClient := startEventServer(t)
	project, boundTask := addEventProject(t, boundClient, "golf", "bound-task")
	if _, err := boundClient.Project(project.ID).Rename(t.Context(), client.NewKey(), api.ProjectRename{ExpectedName: "golf", NewName: "tennis"}); err != nil {
		t.Fatal(err)
	}
	_, otherTask := addEventProject(t, otherClient, "tennis", "other-task")
	cfg := config.DefaultConfig()
	cfg.Server.URL, cfg.Project.Name, cfg.Project.ID = bound.URL, "tennis", project.ID
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	wantEventsOf(t, boundTask)
	wantEventsOf(t, boundTask, "--server", bound.URL+"/")
	wantEventsOf(t, otherTask, "--server", other.URL)
}

func TestNamedProjectEventsNeedNoHostLevelRoute(t *testing.T) {
	setupIsolatedEnv(t)
	for _, denied := range [][]string{{"GET /api/v1/projects"}, {"GET /api/v1/projects", "GET /api/v1/projects/{project}"}} {
		hs, c := startEventServer(t, denied...)
		_, task := addEventProject(t, c, "golf", "golf-task")
		wantEventsOf(t, task, "--server", hs.URL, "--project", "golf")
	}
	hs, c := startEventServer(t, "GET /api/v1/projects")
	info, _ := addEventProject(t, c, "golf", "golf-task")
	if _, err := c.Project(info.ID).Rename(t.Context(), client.NewKey(), api.ProjectRename{ExpectedName: "golf", NewName: "tennis"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"golf", "tennis"} {
		if code, stdout, stderr := runEvents(t, "list", "--json", "--server", hs.URL, "--project", name); code == 0 || !strings.Contains(stdout+stderr, api.CodeForbidden) {
			t.Fatalf("%s: code=%d stdout=%s stderr=%s", name, code, stdout, stderr)
		}
	}
}
