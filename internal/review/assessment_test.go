package review

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/version"
)

func TestReviewScaleMissingSizeFallsBackToLarge(t *testing.T) {
	spec := filepath.Join(t.TempDir(), "spec.md")
	if err := os.WriteFile(spec, []byte("# No size line\n\n- TYPE: Chore\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := reviewScaleFromTask(spec); got != "large" {
		t.Fatalf("reviewScaleFromTask(missing SIZE) = %q, want large", got)
	}
}

func TestRemoteReviewStoreSnapshotMissingSizeIsLarge(t *testing.T) {
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Chdir(t.TempDir())

	const name = "rev-size"
	id := api.ProjectID(name)
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: version.String()})
		case "/api/v1/projects":
			_ = json.NewEncoder(w).Encode(api.Project{ID: id, Name: name})
		case "/api/v1/projects/" + id + "/tasks/20261208-nosize-task":
			_ = json.NewEncoder(w).Encode(api.Task{
				TaskID:   "20261208-nosize-task",
				State:    "working",
				Revision: 1,
				Text:     "# No size\n\n- TYPE: Chore\n",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(hs.Close)

	cfg := config.DefaultConfig()
	cfg.Language = "en"
	cfg.Server.URL, cfg.Project.Name = hs.URL, name
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	session, err := remote.Open(context.Background(), cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	store := &remoteReviewStore{session: session}
	snap, err := store.Snapshot("20261208-nosize-task")
	if err != nil {
		t.Fatal(err)
	}
	if snap.Entry.Kind != "large" {
		t.Fatalf("Snapshot Kind for missing SIZE = %q, want large", snap.Entry.Kind)
	}
}
