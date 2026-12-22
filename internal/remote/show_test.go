package remote

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/version"
)

const shownTask = "20261116-a-task"

const shownText = "# Card\n\n- TYPE: Feature\n- SESSION: codex a:b\n- TASK_GROUP:\n\n## GOAL\n\n- OWNER: body\n\n```text\n## FENCED\n```\n\n## SUMMARY\n\nDone.\n"

func showFixture(t *testing.T) func(args ...string) (int, string, string) {
	t.Helper()
	t.Setenv(EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv(EnvExecutionID, "")
	t.Setenv(EnvCoordinatorExecutionID, "")
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Chdir(t.TempDir())
	task := api.Task{TaskID: shownTask, State: "working", Revision: 7, Text: shownText, ObservedAt: time.Unix(1, 0).UTC(),
		Claim: &api.ClaimView{ClientID: "host-a", ExecutionID: "x-1", Owner: "claude", Generation: 3, Status: api.ClaimActive}}
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: version.String()})
		case r.URL.Path == "/api/v1/projects":
			_ = json.NewEncoder(w).Encode(api.Project{ID: api.ProjectID("doc"), Name: "doc"})
		case strings.HasSuffix(r.URL.Path, "/tasks/"+shownTask):
			_ = json.NewEncoder(w).Encode(task)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(hs.Close)
	cfg := config.DefaultConfig()
	cfg.Language = "en"
	cfg.Server.URL = hs.URL
	cfg.Project.Name = "doc"
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	oldOut, oldErr := stdout, stderr
	t.Cleanup(func() { stdout, stderr = oldOut, oldErr })
	return func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		stdout, stderr = &out, &errOut
		code, printed, reported := commandtest.Capture(func() int { return commandtest.Run(NewShowCommand(), args...) })
		return code, out.String() + printed, errOut.String() + reported
	}
}

func TestShowBriefOmitsTheBody(t *testing.T) {
	run := showFixture(t)
	code, out, errOut := run("--brief", shownTask)
	testassert.Eq(t, code, 0, errOut)
	for _, want := range []string{"working", "7", "claude", "host-a", "- SESSION: codex a:b"} {
		testassert.Contains(t, out, want)
	}
	testassert.NotContains(t, out, "GOAL")

	_, full, _ := run("--json", shownTask)
	code, out, errOut = run("--json", "--brief", shownTask)
	testassert.Eq(t, code, 0, errOut)
	var whole, brief map[string]any
	testassert.NoErr(t, json.Unmarshal([]byte(full), &whole))
	testassert.NoErr(t, json.Unmarshal([]byte(out), &brief))
	testassert.Eq(t, whole["text"], any(shownText), "full output changed")
	header, _ := brief["header"].(map[string]any)
	testassert.True(t, len(header) == 3 && header["TYPE"] == "Feature" && header["SESSION"] == "codex a:b" && header["TASK_GROUP"] == "", "header=%v", header)
	delete(whole, "text")
	delete(brief, "header")
	left, _ := json.Marshal(whole)
	right, _ := json.Marshal(brief)
	testassert.Eq(t, string(right), string(left))
}

func TestShowSectionPrintsOnlyTheNamedSections(t *testing.T) {
	run := showFixture(t)
	code, out, errOut := run("--section", "GOAL", shownTask)
	testassert.Eq(t, code, 0, errOut)
	testassert.Eq(t, out, "## GOAL\n\n- OWNER: body\n\n```text\n## FENCED\n```\n")
	code, out, errOut = run("--json", "--section", "SUMMARY", "--section", "GOAL", shownTask)
	testassert.Eq(t, code, 0, errOut)
	var result sectionsResult
	testassert.NoErr(t, json.Unmarshal([]byte(out), &result))
	testassert.True(t, result.Revision == 7 && len(result.Sections) == 2 && result.Sections[0] == cardSection{Name: "SUMMARY", Text: "## SUMMARY\n\nDone."}, "result=%+v", result)
	code, out, errOut = run("--section", "FENCED", shownTask)
	testassert.True(t, code == 1 && out == "" && strings.Contains(errOut, "FENCED") && strings.Contains(errOut, "GOAL, SUMMARY"), "code=%d out=%q err=%q", code, out, errOut)
}

func TestShowFormsAreExclusive(t *testing.T) {
	run := showFixture(t)
	for _, args := range [][]string{
		{"--brief", "--section", "GOAL", shownTask},
		{"--brief", "--document", "plan.md", shownTask},
		{"--section", "GOAL", "--document", "plan.md", shownTask},
	} {
		code, out, errOut := run(args...)
		testassert.True(t, code == 2 && out == "" && errOut != "", "%v: code=%d out=%q err=%q", args, code, out, errOut)
	}
}
