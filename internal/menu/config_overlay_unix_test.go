//go:build unix

package menu

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestConfigShowsRepositoryBindingFromItsSingleProjectLookup(t *testing.T) {
	for _, tc := range []struct{ kind, binding string }{
		{"local", api.LocalRemote("client", strings.Repeat("a", 64))},
		{"origin", "https://example.invalid/project.git"},
		{"unbound", ""},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			h := newHarness(t)
			h.writeDefault(map[string]any{"language": "en"})
			var calls atomic.Int32
			hs := testkit.NewJSONServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				testassert.CheckFalse(t, r.Method != http.MethodGet || r.URL.Path != "/api/v1/projects", "unexpected %s %s", r.Method, r.URL.Path)
				calls.Add(1)
				_ = json.NewEncoder(w).Encode(api.Project{ID: api.ProjectID("golf"), Name: "golf", Remote: tc.binding, BoardPath: configBoardPath})
			}))
			cwd := bindProject(t, h, hs.URL, "golf")
			out, _ := h.mustRunIn(cwd, "config")
			testassert.Contains(t, out, "Repository binding: "+tc.kind)
			testassert.Eq(t, calls.Load(), int32(1), "project lookups")
			h.mustRunIn(cwd, "config", "--json")
			testassert.Eq(t, calls.Load(), int32(1), "JSON config queried service")
		})
	}
}

const configBoardPath = "/srv/kander/projects/golf-625fe74cad4600b5/board"

// projectServer answers GET /api/v1/projects?name=golf and records every request.
type projectServer struct {
	*httptest.Server
	mu       sync.Mutex
	requests []string
}

func newProjectServer(t *testing.T) *projectServer {
	t.Helper()
	s := &projectServer{}
	s.Server = testkit.NewJSONServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests = append(s.requests, r.Method+" "+r.URL.Path)
		s.mu.Unlock()
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects" && r.URL.Query().Get("name") == "golf" {
			_ = json.NewEncoder(w).Encode(api.Project{ID: api.ProjectID("golf"), Name: "golf", BoardPath: configBoardPath})
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeNotFound, Message: "project is not registered"})
	}))
	return s
}

func (s *projectServer) seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

// bindProject writes a project overlay holding the binding and returns the checkout.
func bindProject(t *testing.T, h *harness, url, name string) string {
	t.Helper()
	dir := filepath.Join(h.root, "checkout")
	binding := map[string]any{}
	if url != "" {
		binding["server"] = map[string]any{"url": url}
	}
	if name != "" {
		binding["project"] = map[string]any{"name": name}
	}
	testkit.WriteConfig(t, filepath.Join(dir, ".kander-config.json"), binding)
	return dir
}

// homeFiles lists every file below the harness home except the scope config.
func homeFiles(t *testing.T, h *harness) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(h.home, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || path == h.configPath {
			return err
		}
		files = append(files, path)
		return nil
	})
	testassert.NoErr(t, err)
	return files
}

func TestConfigPrintsTheServerBoardPath(t *testing.T) {
	h := newHarness(t)
	h.writeDefault(map[string]any{"language": "en"})
	srv := newProjectServer(t)
	dir := bindProject(t, h, srv.URL, "golf")
	before := homeFiles(t, h)
	out, _ := h.mustRunIn(dir, "config")
	testassert.Contains(t, out, ": "+configBoardPath)
	for _, request := range srv.seen() {
		testassert.True(t, strings.HasPrefix(request, "GET "), "config sent %s", request)
	}
	testassert.DeepEq(t, homeFiles(t, h), before, "config wrote files")
}

func TestConfigShowsAnUnavailableBoardPath(t *testing.T) {
	unreachable := httptest.NewServer(http.NotFoundHandler())
	unreachable.Close()
	for name, binding := range map[string][2]string{
		"unreachable":  {unreachable.URL, "golf"},
		"unbound":      {"", ""},
		"unregistered": {"", "tennis"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.writeDefault(map[string]any{"language": "en"})
			url := binding[0]
			if name == "unregistered" {
				url = newProjectServer(t).URL
			}
			out, _ := h.mustRunIn(bindProject(t, h, url, binding[1]), "config")
			testassert.Contains(t, out, "Server board path (on the server host): unavailable")
		})
	}
}

func TestConfigJSONDoesNotContactTheServer(t *testing.T) {
	h := newHarness(t)
	h.writeDefault(map[string]any{"language": "en"})
	srv := newProjectServer(t)
	out, _ := h.mustRunIn(bindProject(t, h, srv.URL, "golf"), "config", "--json")
	testassert.NotContains(t, out, "board_path")
	testassert.NotContains(t, out, configBoardPath)
	testassert.Len(t, srv.seen(), 0, "config --json contacted the server")
}

// The binding is in force before the welcome completes, so config shows it.
func TestConfigShowsTheBindingBeforeTheWelcomeCompletes(t *testing.T) {
	h := newHarness(t)
	h.writeDefault(map[string]any{"language": "en", "welcome_complete": false})
	out, _ := h.mustRunIn(bindProject(t, h, "http://127.0.0.1:1", "golf"), "--lang", "en", "config")
	testassert.Contains(t, out, "Server URL: http://127.0.0.1:1")
	testassert.Contains(t, out, "Project name: golf")
}

func TestConfigPrintsWorkflowFields(t *testing.T) {
	for _, tc := range []struct {
		name      string
		overrides map[string]any
		wantText  []string
		jsonPath  []string
		wantJSON  string
	}{
		{"git.branch_mode", map[string]any{"git": map[string]any{"branch_mode": "main-only"}}, []string{": main-only"}, []string{"git", "branch_mode"}, "main-only"},
		{"issue.result_on_done", map[string]any{"issue": map[string]any{"result_on_done": "ask"}}, []string{": ask", "issue"}, []string{"issue", "result_on_done"}, "ask"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.writeDefault(tc.overrides)
			out, _ := h.mustRun("config")
			for _, want := range tc.wantText {
				testassert.Contains(t, out, want)
			}
			out, _ = h.mustRun("config", "--json")
			var raw map[string]any
			testassert.NoErr(t, json.Unmarshal([]byte(out), &raw))
			assertOverlayEq(t, raw, tc.wantJSON, tc.jsonPath...)
		})
	}
}

func TestSetGitBranchModeRejectsUnknownValue(t *testing.T) {
	s := &Session{Config: config.DefaultConfig()}
	testassert.Err(t, s.SetGitBranchMode("trunk"), "accepted an unknown branch mode")
	testassert.Eq(t, s.Config.Git.BranchMode, config.GitBranchModeMainDevelop)
	testassert.False(t, s.ScopeDirty)
}

func TestConfigOverlayMerging(t *testing.T) {
	t.Run("merges overlay and prints path", func(t *testing.T) {
		h := newHarness(t)
		h.writeDefault(map[string]any{"kanban_agent": "codex", "language": "cn"})
		repo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(h.root, "project")), testkit.WithInitialCommit())
		overlay, _ := writeOverlayFile(t, repo, map[string]any{"kanban_agent": "claude"})

		out, _ := h.mustRunIn(repo, "config", "--json")
		var payload map[string]any
		testassert.NoErr(t, json.Unmarshal([]byte(out), &payload))
		testassert.Eq[any](t, payload["kanban_agent"], "claude")

		out, _ = h.mustRunIn(repo, "config")
		testassert.Contains(t, out, overlay)
		testassert.Contains(t, out, "项目覆盖")
	})

	t.Run("uses overlay language", func(t *testing.T) {
		h := newHarness(t)
		h.writeDefault(map[string]any{"kanban_agent": "codex", "language": "en"})
		repo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(h.root, "project")), testkit.WithInitialCommit())
		writeOverlayFile(t, repo, map[string]any{"language": "ja"})

		out, _ := h.mustRunIn(repo, "config", "--json")
		var payload map[string]any
		testassert.NoErr(t, json.Unmarshal([]byte(out), &payload))
		testassert.Eq[any](t, payload["language"], "ja")

		out, _ = h.mustRunIn(repo, "config")
		testassert.Contains(t, out, "プロジェクト上書き")
		testassert.Contains(t, out, "言語")
		testassert.NotContains(t, out, "项目覆盖")
		testassert.NotContains(t, out, "Language:")
	})
}

func TestSessionSaveLeavesOverlayLanguageIsolated(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	t.Setenv(config.EnvConfig, h.configPath)
	h.writeDefault(map[string]any{"kanban_agent": "codex", "language": "en"})
	repo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(h.root, "project")), testkit.WithInitialCommit())
	overlay, original := writeOverlayFile(t, repo, map[string]any{"language": "ja"})
	t.Chdir(repo)
	t.Setenv("PATH", h.fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))

	session, err := NewSession(mustLoadScope(t, true), true)
	testassert.NoErr(t, err)
	testassert.Eq(t, session.Config.Language, "en")
	testassert.Eq(t, config.ConfiguredLanguage(), "ja")
	saveSession(t, session)
	testassert.Eq(t, testkit.ReadFile(t, overlay), string(original), "overlay bytes changed")
	testassert.Eq(t, mustLoadScope(t, true).Language, "en", "TUI session save wrote overlay language into the scope file")
	testassert.Eq(t, mustLoad(t, true).Language, "ja", "runtime merge lost overlay language")
}

func TestSessionSaveLeavesOverlayLanguageIsolatedWhenScopeOmitsKey(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	t.Cleanup(func() {
		config.ApplyLanguageArgument(nil)
		config.BindConfigLanguage(nil)
	})
	t.Setenv(config.EnvConfig, h.configPath)
	t.Setenv(config.EnvLangCLI, "")
	t.Setenv(config.EnvLang, "en_US.UTF-8")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "")
	config.ApplyLanguageArgument(nil)
	h.writeDefault(map[string]any{"kanban_agent": "codex"})
	repo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(h.root, "project")), testkit.WithInitialCommit())
	overlay, original := writeOverlayFile(t, repo, map[string]any{"language": "ja"})
	t.Chdir(repo)
	t.Setenv("PATH", h.fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	config.BindEffectiveLanguage()
	testassert.Eq(t, config.ConfiguredLanguage(), "ja")
	testassert.Eq(t, config.ConfiguredScopeLanguage(), "")

	session, err := NewSession(mustLoadScope(t, true), true)
	testassert.NoErr(t, err)
	testassert.NotEq(t, session.Config.Language, "ja", "session language fell back to the bound overlay language")
	saveSession(t, session)
	testassert.Eq(t, testkit.ReadFile(t, overlay), string(original), "overlay bytes changed")
	testassert.NotEq(t, mustLoadScope(t, true).Language, "ja", "TUI session save wrote overlay language into a scope file that omitted language")
	testassert.Eq(t, mustLoad(t, true).Language, "ja", "runtime merge lost overlay language")
}

func TestDoctorRepairDoesNotWriteOverlayValues(t *testing.T) {
	h := newHarness(t)
	h.fakeCommand("claude", "")
	h.writeDefault(map[string]any{
		"kanban_agent": "grok",
		"language":     "en",
		"reviewers":    map[string]any{"PM": "grok", "CSA": "grok", "Hacker": "grok", "QA": "grok"},
	})
	repo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(h.root, "project")), testkit.WithInitialCommit())
	overlay, original := writeOverlayFile(t, repo, map[string]any{"kanban_agent": "cursor", "language": "ja"})

	_, _, _ = h.runIn(repo, "doctor")
	testassert.Eq(t, testkit.ReadFile(t, overlay), string(original), "doctor changed overlay")
	cfg := h.readConfig()
	testassert.NotEq(t, cfg.KanbanAgent, "cursor", "scope file absorbed overlay agent")
	testassert.NotEq(t, cfg.Language, "ja", "scope file absorbed overlay language")
}

func TestNewSessionDoesNotBindEffectiveLanguage(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	t.Setenv("PATH", h.fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv(config.EnvConfig, h.configPath)
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete, cfg.Language, cfg.Launcher = true, "en", "foreground"
	saveConfig(t, cfg)
	config.BindConfigLanguage(&config.Config{Language: "ja"})
	session, err := NewSession(cfg, true)
	testassert.NoErr(t, err)
	testassert.Eq(t, config.ResolveLanguage(), "ja")
	testassert.Eq(t, session.Config.Language, "en")
}

func TestWizardLanguageDefaultsToTheConfiguredLanguage(t *testing.T) {
	newSetupEnv(t)
	quietWizardLanguage(t)
	writeScopeConfig(t, map[string]any{"language": "ja"})
	stubServices(t, &fakeServices{})
	flowSeams(t)
	ui := newScriptUI(t, "", "abort")
	runInstallFlow(ui, false)
	testassert.Eq(t, ui.defaults[config.Text("install.choose_language")], "ja", "language default")
}

// TestOptionsAndDoctorCompatWithLegacyInstallRules verifies that legacy install_rules keys in
// scope config.json and project .kander-config.json produce no config_ignored notices, keep
// custom agents usable, and are dropped on Options scope and overlay saves without writing
// anything into agent directories.
func TestOptionsAndDoctorCompatWithLegacyInstallRules(t *testing.T) {
	preserveBoundLanguage(t)
	isolateOverlay(t)
	home, _, scopePath := isolatedMenuHome(t)
	work := t.TempDir()
	t.Chdir(work)

	testkit.WriteConfig(t, scopePath, defaultPayload(map[string]any{
		"welcome_complete": true,
		"language":         "en",
		"install_rules":    "legacy-string",
		"agents": map[string]any{
			"codex": map[string]any{"install_rules": false},
			"pi":    map[string]any{"install_rules": false, "config_dir": filepath.Join(home, ".pi", "agent")},
		},
	}))
	overlayPath := filepath.Join(work, config.OverlayFilename)
	testkit.WriteConfig(t, overlayPath, `{"install_rules":false,"launcher":"tmux","agents":{"codex":{"install_rules":false},"pi":{"install_rules":"bad"}}}`)

	loaded := mustLoad(t, false)
	testassert.Len(t, loaded.Ignored, 0)

	// kander config --json emits no install_rules key and no config_ignored notice for it.
	code, stdout, stderr := commandtest.Capture(func() int { return commandtest.Run(NewConfigCommand(), "--json") })
	testassert.Eq(t, code, 0, "stderr=%q stdout=%s", stderr, stdout)
	testassert.Eq(t, stderr, "")
	testassert.NotContains(t, stdout, "install_rules")
	testassert.NotContains(t, stdout, "config_ignored")

	// Doctor does not report legacy install_rules as ignored.
	testassert.Eq(t, reportText(CaptureReport(func() { reportIgnoredConfig(loaded) })), "", "doctor reported legacy install_rules as forward-compat issue")

	// Options saves drop legacy install_rules from both scope config.json and project overlay.
	session := mustSession(t, loaded)
	session.AttachOverlay(config.OverlayLocation{Path: overlayPath}, mustReadOverlay(t, overlayPath))
	session.SetTUIField("theme", "dark")
	setTarget(t, session, config.TargetOverlay)
	session.SetLauncher("foreground")
	testassert.NoErr(t, testassert.ErrOf(session.Finish()))
	testassert.NoErr(t, testassert.ErrOf(session.SaveAllDirty()))
	testassert.NotContains(t, testkit.ReadFile(t, scopePath), "install_rules")
	testassert.NotContains(t, testkit.ReadFile(t, overlayPath), "install_rules")
	testassert.Eq(t, mustLoadScope(t, false).Agents["pi"].ConfigDir, filepath.Join(home, ".pi", "agent"))
}
