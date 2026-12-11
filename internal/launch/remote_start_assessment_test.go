package launch

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/version"
)

func TestRemoteStartAndPreviewSizeFallback(t *testing.T) {
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Chdir(t.TempDir())

	// Put a fake agent binary on PATH so agentPreflight succeeds without host tools.
	binDir := t.TempDir()
	for _, name := range []string{"claude", "codex"} {
		file := filepath.Join(binDir, name)
		content := "#!/bin/sh\nexit 0\n"
		if runtime.GOOS == "windows" {
			file += ".cmd"
			content = "@echo off\r\nexit /b 0\r\n"
		}
		if err := os.WriteFile(file, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	const name = "launch-size"
	id := api.ProjectID(name)
	claimCalled := false
	cardTexts := map[string]string{
		"20261208-nosize-task":  "# Missing size\n\n- TYPE: Chore\n- LANGUAGE: en\n",
		"20261208-badsize-task": "# Invalid size\n\n- TYPE: Chore\n- SIZE: huge\n- LANGUAGE: en\n",
	}
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: version.String()})
		case r.URL.Path == "/api/v1/projects":
			_ = json.NewEncoder(w).Encode(api.Project{ID: id, Name: name})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/projects/"+id+"/tasks/20261208-badsize-task/claim":
			claimCalled = true
			w.WriteHeader(http.StatusInternalServerError)
		default:
			for tid, text := range cardTexts {
				if r.URL.Path == "/api/v1/projects/"+id+"/tasks/"+tid {
					_ = json.NewEncoder(w).Encode(api.Task{TaskID: tid, State: "todo", Revision: 1, Text: text})
					return
				}
			}
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(hs.Close)

	cfg := config.DefaultConfig()
	cfg.Language = "en"
	cfg.Launcher = "foreground"
	cfg.KanbanAgent = "claude"
	cfg.KanbanAgents = map[string]string{"routine": "claude", "standard": "claude", "hard": "claude", "frontier": "claude"}
	cfg.Server.URL, cfg.Project.Name = hs.URL, name
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}

	session, err := remote.Open(context.Background(), cfg, "")
	if err != nil {
		t.Fatal(err)
	}

	// Missing SIZE falls back to large in PreviewRemoteStart.
	preview, err := PreviewRemoteStart(context.Background(), session, "20261208-nosize-task")
	if err != nil {
		t.Fatalf("PreviewRemoteStart missing SIZE: %v", err)
	}
	if preview.Size != "large" {
		t.Fatalf("PreviewRemoteStart missing SIZE = %q, want large", preview.Size)
	}

	// Invalid SIZE fails with board.size_invalid in PreviewRemoteStart.
	if _, err := PreviewRemoteStart(context.Background(), session, "20261208-badsize-task"); err == nil {
		t.Fatal("PreviewRemoteStart invalid SIZE should fail")
	} else {
		var berr *board.Error
		if !errors.As(err, &berr) || berr.Code != "board.size_invalid" {
			t.Fatalf("PreviewRemoteStart invalid SIZE err = %v, want board.size_invalid", err)
		}
	}

	// Invalid SIZE fails before claim in StartRemote.
	_, err = StartRemote("", "foreground", "20261208-badsize-task")
	var berr *board.Error
	if !errors.As(err, &berr) || berr.Code != "board.size_invalid" {
		t.Fatalf("StartRemote invalid SIZE err = %v, want board.size_invalid", err)
	}
	if claimCalled {
		t.Fatal("StartRemote should fail with board.size_invalid before claiming")
	}
}
