package issue

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/version"
)

func TestIssueImportAssessmentFlagsAndHelp(t *testing.T) {
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Chdir(t.TempDir())

	cfg := config.DefaultConfig()
	cfg.Language = "en"
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}

	run := func(args ...string) (int, string, string) {
		return commandtest.Capture(func() int {
			return commandtest.Run(NewCommand(nil), append([]string{"import"}, args...)...)
		})
	}

	// Invalid assessment values and --large conflict exit 2.
	for _, bad := range [][]string{
		{"42", "--difficulty", "easy"},
		{"42", "--risk", "urgent"},
		{"42", "--scale", "XXL"},
		{"42", "--large", "--difficulty", "routine", "--scale", "S"},
	} {
		if code, _, _ := run(bad...); code != 2 {
			t.Fatalf("issue import %v: exit=%d, want 2", bad, code)
		}
	}

	// --help includes the three new flags.
	code, out, _ := run("--help")
	if code != 0 || !strings.Contains(out, "--difficulty") || !strings.Contains(out, "--risk") || !strings.Contains(out, "--scale") {
		t.Fatalf("issue import --help missing assessment flags: exit=%d out=%q", code, out)
	}
}

func TestImportRemoteProtocolGate(t *testing.T) {
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Chdir(t.TempDir())

	const name = "iss-proto"
	id := api.ProjectID(name)
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: 9, MinProtocol: api.MinProtocolVersion, ServerVersion: version.String()})
		case "/api/v1/projects":
			_ = json.NewEncoder(w).Encode(api.Project{ID: id, Name: name})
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
	repo := Repository{Host: "github.com", Owner: "acme", Name: "demo", URL: "https://github.com/acme/demo"}
	_, err = ImportRemote(context.Background(), session, nil, repo, 42, ImportOptions{Difficulty: "hard", Language: "en"})
	if !api.IsCode(err, api.CodeProtocolIncompatible) {
		t.Fatalf("expected protocol_incompatible against protocol 9 server, got %v", err)
	}
}

func TestResultCardUsesBoardUsesReport(t *testing.T) {
	// SCALE: S with hard difficulty (derived SIZE: large) does not require report.md.
	textS := "# Done\n\n- TYPE: Chore\n- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: S\n- RESULT: completed\n\n## SUMMARY\n\nDone.\n"
	snapS := board.Snapshot{
		Entry: board.Entry{TaskID: "20261208-s-task", State: "done", Kind: "large"},
		Text:  textS,
	}
	readNone := func(string) ([]byte, bool, error) { return nil, false, nil }
	repo := Repository{Host: "github.com", Owner: "acme", Name: "demo", URL: "https://github.com/acme/demo"}
	if _, err := resultEvidence(snapS, "github://github.com/acme/demo/issues/1", repo, 1, snapS.Entry.TaskID, false, readNone); err != nil {
		t.Fatalf("SCALE S card without report.md should succeed: %v", err)
	}

	// SCALE: M with standard difficulty (derived SIZE: small) requires report.md.
	textM := "# Done\n\n- TYPE: Chore\n- SIZE: small\n- DIFFICULTY: standard\n- RISK: medium\n- SCALE: M\n- RESULT: completed\n\n## SUMMARY\n\nDone.\n"
	snapM := board.Snapshot{
		Entry: board.Entry{TaskID: "20261208-m-task", State: "done", Kind: "small"},
		Text:  textM,
	}
	if _, err := resultEvidence(snapM, "github://github.com/acme/demo/issues/1", repo, 1, snapM.Entry.TaskID, false, readNone); err == nil {
		t.Fatalf("SCALE M card without report.md should fail")
	}
}
