package launch

import (
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestStandaloneOrchestrateAndStartRejectUnmetPrerequisites(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX terminal fake")
	}
	t.Setenv(config.EnvLang, "en")
	_, _, _ = setupBoard(t)
	t.Setenv(config.EnvLang, "en")
	cwd := t.TempDir()
	t.Chdir(cwd)
	t.Setenv("KANBAN_LAUNCH_CWD", cwd)
	home := filepath.Join(t.TempDir(), "client")
	t.Setenv(remote.EnvClientHome, home)

	srv, err := server.Open(server.Options{DataDir: filepath.Join(t.TempDir(), "server"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	httpServer := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })

	connection, err := client.New(httpServer.URL, "fixture-host")
	testassert.NoErr(t, err)
	info, err := connection.Register(t.Context(), "solo-prereq-project", "")
	testassert.NoErr(t, err)
	project := connection.Project(info.ID)

	createReady := func(slug, prereq string) api.Task {
		t.Helper()
		task, err := project.NewTask(t.Context(), "", api.NewTask{
			Type: "chore", Slug: slug, Title: "Solo " + slug, Language: "en",
			Difficulty: "routine", Risk: "low", Scale: "S",
		})
		testassert.NoErr(t, err)
		text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
		discussion := "## DISCUSSION\n\n"
		if prereq != "" {
			discussion += "```text\nPREREQUISITES: " + prereq + "\n```\n\n"
		}
		discussion += "SELF_REVIEW: PASS\n"
		text = strings.Replace(text, "## DISCUSSION\n", discussion, 1)
		task, err = project.PutDocument(t.Context(), "", task.TaskID, api.Document{
			Path: "spec.md", Text: text, ExpectedRevision: task.Revision,
		}, nil)
		testassert.NoErr(t, err)
		task, err = project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
		testassert.NoErr(t, err)
		return task
	}

	prereq := createReady("launch-prereq", "")
	dependent := createReady("launch-dependent", prereq.TaskID)
	missingDep := createReady("launch-missing", "20261219-missing-task")

	cfg := envConfig("codex", "tmux", nil)
	cfg.Language = "en"
	cfg.OrchestratorAgent = "claude"
	cfg.Server.URL = httpServer.URL
	cfg.Project.Name = info.Name
	_, err = config.Save(cfg)
	testassert.NoErr(t, err)
	loadEffective = func() (*config.Config, error) { return cfg, nil }

	_, err = StartOrchestrator(OrchestrateRequest{
		References: []string{dependent.TaskID},
		Handover:   "orchestrate dependent alone",
		Launcher:   "tmux",
	})
	testassert.True(t, api.IsCode(err, api.CodeBoardRejected), "expected board_rejected, got %v", err)
	testassert.ErrContains(t, err, prereq.TaskID)

	_, err = StartOrchestrator(OrchestrateRequest{
		References: []string{missingDep.TaskID},
		Handover:   "orchestrate missing prerequisite",
		Launcher:   "tmux",
	})
	testassert.ErrContains(t, err, "20261219-missing-task")

	_, err = StartRemote("", "tmux", dependent.TaskID)
	testassert.True(t, api.IsCode(err, api.CodeBoardRejected), "expected board_rejected, got %v", err)
	testassert.ErrContains(t, err, prereq.TaskID)

	res, err := StartOrchestrator(OrchestrateRequest{
		References: []string{prereq.TaskID, dependent.TaskID},
		Handover:   "orchestrate prereq then dependent",
		Launcher:   "tmux",
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, res.Agent, "claude")
	testassert.Eq(t, len(res.Tasks), 2)
}
