package commands

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/cli"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/rules"
)

func TestProjectCLILangCNMismatchReasonLocalized(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	t.Cleanup(func() { config.ApplyLanguageArgument(nil); config.BindConfigLanguage(nil) })

	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	t.Setenv("XDG_DATA_HOME", root)
	t.Setenv(remote.EnvClientHome, filepath.Join(root, "client"))
	t.Setenv(config.EnvConfig, filepath.Join(root, "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))

	expectedID := api.ProjectID("golf")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "2.0.0"})
		case "/api/v1/projects/" + expectedID:
			_ = json.NewEncoder(w).Encode(api.Project{ID: api.ProjectID("other"), Name: "other"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	repo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(root, "repo")), testkit.WithInitialCommit())
	testkit.WriteFile(t, filepath.Join(repo, config.OverlayFilename), `{"server":{"url":"`+srv.URL+`"},"project":{"name":"golf","id":"`+expectedID+`"}}`)
	t.Chdir(repo)

	code, _, errOut := commandtest.Capture(func() int {
		return cli.Run([]string{"kander", "--lang", "cn", "project", "rename", "--sync", "--yes", "--json"})
	})
	testassert.Eq(t, code, 1, errOut)
	env := testkit.UnmarshalJSON[struct {
		Error command.Notice `json:"error"`
	}](t, []byte(errOut))
	testassert.Eq(t, env.Error.Code, api.CodeProjectMismatch)
	testassert.Contains(t, env.Error.Message, "项目不匹配")
	testassert.Contains(t, env.Error.Message, "无效的项目身份")
	testassert.NotContains(t, env.Error.Message, "server returned invalid project identity")

	code, _, errOut = commandtest.Capture(func() int {
		return cli.Run([]string{"kander", "--lang", "cn", "project", "show"})
	})
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, "项目不匹配")
	testassert.Contains(t, errOut, "无效的项目身份")
	testassert.NotContains(t, errOut, "server returned invalid project identity")
}

func TestProjectHelpDescribesReadOnlyProbesAndSyncOldName(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	t.Cleanup(func() { config.ApplyLanguageArgument(nil); config.BindConfigLanguage(nil) })

	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	t.Setenv(config.EnvConfig, filepath.Join(root, "config.json"))

	code, out, errOut := commandtest.Capture(func() int {
		return cli.Run([]string{"kander", "project", "--help"})
	})
	testassert.Eq(t, code, 0, "%s %s", out, errOut)
	flatHelp := strings.Join(strings.Fields(out), " ")
	testassert.Contains(t, flatHelp, "never auto-starting a loopback server")
	testassert.Contains(t, flatHelp, "without auto-starting a loopback server")
	testassert.Contains(t, flatHelp, "old_name")

	code, jsonOut, errOut := commandtest.Capture(func() int {
		return cli.Run([]string{"kander", "project", "--help", "--json"})
	})
	testassert.Eq(t, code, 0, "%s %s", jsonOut, errOut)
	testassert.Contains(t, jsonOut, "never auto-starting a loopback server")
	testassert.Contains(t, jsonOut, "old_name")

	contract, err := rules.File("snippets/commands/project.md")
	testassert.NoErr(t, err)
	text := string(contract)
	testassert.Contains(t, text, "`rename --sync`, `rebind --update-origin`, and `set-server` probe servers read-only and never auto-start a stopped loopback server")
	testassert.Contains(t, text, "`old_name` matches the preview old name selected in order")
}
