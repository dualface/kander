package remote

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/version"
)

func TestNewAssessmentFlagsAndProtocolGate(t *testing.T) {
	t.Setenv(EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Chdir(t.TempDir())

	const name = "assess"
	id := api.ProjectID(name)
	serverProtocol := api.ProtocolVersion
	postCount := 0
	var lastBody api.NewTask
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: serverProtocol, MinProtocol: api.MinProtocolVersion, ServerVersion: version.String()})
		case r.URL.Path == "/api/v1/projects":
			_ = json.NewEncoder(w).Encode(api.Project{ID: id, Name: name})
		case r.URL.Path == "/api/v1/projects/"+id+"/tasks" && r.Method == http.MethodPost:
			postCount++
			if err := json.NewDecoder(r.Body).Decode(&lastBody); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(api.Task{TaskID: "20261208-demo-task", State: "backlog", Revision: 1})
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

	run := func(args ...string) (int, string, string) {
		return commandtest.Capture(func() int {
			return commandtest.Run(NewNewCommand(), args...)
		})
	}

	// Invalid values exit 2 without sending a request.
	for _, bad := range [][]string{
		{"chore", "demo", "Demo", "--difficulty", "easy"},
		{"chore", "demo", "Demo", "--risk", "extreme"},
		{"chore", "demo", "Demo", "--scale", "XL"},
		{"chore", "demo", "Demo", "--large", "--difficulty", "standard", "--scale", "S"},
	} {
		if code, _, _ := run(bad...); code != 2 {
			t.Fatalf("args %v: exit=%d, want 2", bad, code)
		}
	}
	if postCount != 0 {
		t.Fatalf("expected 0 requests on usage errors, got %d", postCount)
	}

	// Valid flags against protocol 10 server succeed and transmit fields.
	if code, out, stderr := run("feature", "demo", "Demo", "--difficulty", "hard", "--risk", "high", "--scale", "M", "--json"); code != 0 {
		t.Fatalf("valid new: exit=%d out=%q stderr=%q", code, out, stderr)
	}
	if lastBody.Difficulty != "hard" || lastBody.Risk != "high" || lastBody.Scale != "M" {
		t.Fatalf("posted body = %+v", lastBody)
	}

	// Against protocol 9 server: new flags fail with protocol_incompatible before POST.
	serverProtocol = 9
	before := postCount
	code, out, stderr := run("feature", "demo", "Demo", "--difficulty", "hard", "--json")
	if code == 0 || !strings.Contains(out+stderr, api.CodeProtocolIncompatible) {
		t.Fatalf("old server with flag: exit=%d out=%q stderr=%q", code, out, stderr)
	}
	if postCount != before {
		t.Fatalf("old server with flag should not send POST")
	}

	// Against protocol 9 server: without new flags succeeds.
	if code, out, stderr := run("feature", "demo", "Demo", "--json"); code != 0 {
		t.Fatalf("old server without flags: exit=%d out=%q stderr=%q", code, out, stderr)
	}

	// --help shows the three new options.
	code, out, _ = run("--help")
	if code != 0 || !strings.Contains(out, "--difficulty") || !strings.Contains(out, "--risk") || !strings.Contains(out, "--scale") {
		t.Fatalf("help missing assessment flags: exit=%d out=%q", code, out)
	}
}
