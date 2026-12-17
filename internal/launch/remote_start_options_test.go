package launch

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/version"
)

func TestPreviewRemoteStartWithOptionsOverridesAutoAndAgent(t *testing.T) {
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	for _, envVar := range []string{"TMUX", "HERDR_SOCKET_PATH", "HERDR_PANE_ID", "HC_SOCKET", "HC_TERMINAL_ID", "TERM_PROGRAM"} {
		t.Setenv(envVar, "")
	}
	t.Chdir(t.TempDir())

	binDir := t.TempDir()
	for _, name := range []string{"claude", "codex"} {
		file := filepath.Join(binDir, name)
		content := "#!/bin/sh\nexit 0\n"
		if runtime.GOOS == "windows" {
			file += ".cmd"
			content = "@echo off\r\nexit /b 0\r\n"
		}
		testassert.NoErr(t, os.WriteFile(file, []byte(content), 0o755))
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	const projectName = "preview-override"
	projectID := api.ProjectID(projectName)
	const taskID = "20261217-preview-task"
	cardText := "# Preview test\n\n- TYPE: Chore\n- SIZE: small\n- LANGUAGE: en\n"

	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: version.String()})
		case "/api/v1/projects":
			_ = json.NewEncoder(w).Encode(api.Project{ID: projectID, Name: projectName})
		case "/api/v1/projects/" + projectID + "/tasks/" + taskID:
			_ = json.NewEncoder(w).Encode(api.Task{TaskID: taskID, State: "todo", Revision: 5, Text: cardText})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(hs.Close)

	cfg := config.DefaultConfig()
	cfg.Language = "en"
	cfg.Launcher = "auto"
	cfg.KanbanAgent = "claude"
	cfg.KanbanAgents = map[string]string{"routine": "claude", "standard": "claude", "hard": "claude", "frontier": "claude"}
	cfg.Server.URL, cfg.Project.Name = hs.URL, projectName
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))

	session, err := remote.Open(context.Background(), cfg, "")
	testassert.NoErr(t, err)

	_, err = PreviewRemoteStart(context.Background(), session, taskID)
	testassert.Err(t, err, "PreviewRemoteStart with auto and no terminal must fail")

	preview, err := PreviewRemoteStartWithOptions(context.Background(), session, taskID, "codex", "tmux")
	testassert.NoErr(t, err, "PreviewRemoteStartWithOptions with explicit tmux must succeed")
	testassert.Eq(t, preview.Agent, "codex")
	testassert.Eq(t, preview.Launcher, "tmux")
	testassert.Eq(t, preview.State, "todo")
}

func TestStartRemoteWithExpectedRevisionRejectsStaleRevisionBeforeClaim(t *testing.T) {
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Chdir(t.TempDir())

	const projectName = "start-revision"
	projectID := api.ProjectID(projectName)
	const taskID = "20261217-rev-task"
	cardText := "# Revision test\n\n- TYPE: Chore\n- SIZE: small\n- LANGUAGE: en\n"
	claimCalled := false

	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: version.String()})
		case r.URL.Path == "/api/v1/projects":
			_ = json.NewEncoder(w).Encode(api.Project{ID: projectID, Name: projectName})
		case r.URL.Path == "/api/v1/projects/"+projectID+"/tasks/"+taskID:
			_ = json.NewEncoder(w).Encode(api.Task{TaskID: taskID, State: "todo", Revision: 7, Text: cardText})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/projects/"+projectID+"/tasks/"+taskID+"/claim":
			claimCalled = true
			w.WriteHeader(http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(hs.Close)

	cfg := config.DefaultConfig()
	cfg.Language = "en"
	cfg.Launcher = "tmux"
	cfg.KanbanAgent = "claude"
	cfg.KanbanAgents = map[string]string{"routine": "claude", "standard": "claude", "hard": "claude", "frontier": "claude"}
	cfg.Server.URL, cfg.Project.Name = hs.URL, projectName
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))

	stale := uint64(6)
	_, err := StartRemoteWithExpectedRevision("claude", "tmux", taskID, &stale)
	testassert.Err(t, err, "stale expected revision must fail")
	testassert.True(t, api.IsCode(err, api.CodeRevisionConflict), "err = %v, want revision_conflict", err)
	testassert.False(t, claimCalled, "stale expected revision must not call claim")
}
