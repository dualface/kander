//go:build unix

package menu

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install/installtest"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestConfigShowsRepositoryBindingFromItsSingleProjectLookup(t *testing.T) {
	for _, tc := range []struct{ kind, binding string }{
		{"local", api.LocalRemote("client", strings.Repeat("a", 64))},
		{"origin", "https://example.invalid/project.git"},
		{"unbound", ""},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			h := newHarness(t)
			h.writeConfig(defaultPayload(map[string]any{"language": "en"}))
			var calls atomic.Int32
			hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				testassert.CheckFalse(t, r.Method != http.MethodGet || r.URL.Path != "/api/v1/projects", "unexpected %s %s", r.Method, r.URL.Path)
				calls.Add(1)
				_ = json.NewEncoder(w).Encode(api.Project{ID: api.ProjectID("golf"), Name: "golf", Remote: tc.binding, BoardPath: configBoardPath})
			}))
			defer hs.Close()
			cwd := bindProject(t, h, hs.URL, "golf")
			code, out, errOut := h.runIn(cwd, "config")
			testassert.False(t, code != 0 || !strings.Contains(out, "Repository binding: "+tc.kind), "config %d %s %s", code, out, errOut)
			testassert.Eq(t, calls.Load(), 1, "project lookups")
			code, out, errOut = h.runIn(cwd, "config", "--json")
			testassert.Eq(t, code, 0, "JSON config %d %s %s", code, out, errOut)
			testassert.Eq(t, calls.Load(), 1, "JSON config queried service")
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
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests = append(s.requests, r.Method+" "+r.URL.Path)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects" && r.URL.Query().Get("name") == "golf" {
			_ = json.NewEncoder(w).Encode(api.Project{ID: api.ProjectID("golf"), Name: "golf", BoardPath: configBoardPath})
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeNotFound, Message: "project is not registered"})
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *projectServer) seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.requests...)
}

// bindProject writes a project overlay holding the binding and returns the checkout.
func bindProject(t *testing.T, h *harness, url, name string) string {
	t.Helper()
	dir := filepath.Join(h.root, "checkout")
	testassert.NoErr(t, os.MkdirAll(dir, 0o755))
	binding := map[string]any{}
	if url != "" {
		binding["server"] = map[string]any{"url": url}
	}
	if name != "" {
		binding["project"] = map[string]any{"name": name}
	}
	data, err := json.Marshal(binding)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, ".kander-config.json"), data, 0o600))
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
	h.writeConfig(defaultPayload(map[string]any{"language": "en"}))
	srv := newProjectServer(t)
	dir := bindProject(t, h, srv.URL, "golf")
	before := homeFiles(t, h)
	code, out, errOut := h.runIn(dir, "config")
	testassert.Eq(t, code, 0, "%d %s", code, errOut)
	testassert.Contains(t, out, ": "+configBoardPath, "output lacks the board path:\n%s", out)
	for _, request := range srv.seen() {
		testassert.True(t, strings.HasPrefix(request, "GET "), "config sent %s", request)
	}
	if after := homeFiles(t, h); strings.Join(after, "\n") != strings.Join(before, "\n") {
		t.Fatalf("config wrote files: before %v, after %v", before, after)
	}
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
			h.writeConfig(defaultPayload(map[string]any{"language": "en"}))
			url := binding[0]
			if name == "unregistered" {
				url = newProjectServer(t).URL
			}
			dir := bindProject(t, h, url, binding[1])
			code, out, errOut := h.runIn(dir, "config")
			testassert.Eq(t, code, 0, "%d %s", code, errOut)
			testassert.Contains(t, out, "Server board path (on the server host): unavailable", "output lacks the unavailable board path:\n%s", out)
		})
	}
}

func TestConfigJSONDoesNotContactTheServer(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"language": "en"}))
	srv := newProjectServer(t)
	dir := bindProject(t, h, srv.URL, "golf")
	code, out, errOut := h.runIn(dir, "config", "--json")
	testassert.Eq(t, code, 0, "%d %s", code, errOut)
	testassert.False(t, strings.Contains(out, "board_path") || strings.Contains(out, configBoardPath), "JSON output changed:\n%s", out)
	if requests := srv.seen(); len(requests) != 0 {
		t.Fatalf("config --json contacted the server: %v", requests)
	}
}

// The binding is in force before the welcome completes, so config shows it.
func TestConfigShowsTheBindingBeforeTheWelcomeCompletes(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"language": "en", "welcome_complete": false}))
	dir := bindProject(t, h, "http://127.0.0.1:1", "golf")
	code, out, errOut := h.runIn(dir, "--lang", "en", "config")
	testassert.Eq(t, code, 0, "%d %s", code, errOut)
	for _, want := range []string{"Server URL: http://127.0.0.1:1", "Project name: golf"} {
		testassert.Contains(t, out, want, "output lacks %q:\n%s", want, out)
	}
}

func TestConfigPrintsGitBranchMode(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"git": map[string]any{"branch_mode": "main-only"}}))
	code, out, err := h.run("config")
	testassert.Eq(t, code, 0, "%d %s", code, err)
	testassert.Contains(t, out, ": main-only", "human output misses git.branch_mode:\n%s", out)
	code, out, err = h.run("config", "--json")
	testassert.Eq(t, code, 0, "%d %s", code, err)
	var cfg struct {
		Git struct {
			BranchMode string `json:"branch_mode"`
		} `json:"git"`
	}
	testassert.Nil(t, json.Unmarshal([]byte(out), &cfg))
	testassert.Eq(t, cfg.Git.BranchMode, "main-only", "json git.branch_mode = %q", cfg.Git.BranchMode)
}

func TestSetGitBranchModeRejectsUnknownValue(t *testing.T) {
	s := &Session{Config: config.DefaultConfig()}
	testassert.Err(t, s.SetGitBranchMode("trunk"), "accepted an unknown branch mode")
	testassert.False(t, s.Config.Git.BranchMode != config.GitBranchModeMainDevelop || s.ScopeDirty, "rejected value changed the session: %q dirty=%v", s.Config.Git.BranchMode, s.ScopeDirty)
}

func TestConfigPrintsIssueResultOnDone(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"issue": map[string]any{"result_on_done": "ask"}}))
	code, out, err := h.run("config")
	testassert.Eq(t, code, 0, "%d %s", code, err)
	testassert.False(t, !strings.Contains(out, ": ask") || !strings.Contains(out, "issue"), "human output misses issue.result_on_done:\n%s", out)
	code, out, err = h.run("config", "--json")
	testassert.Eq(t, code, 0, "%d %s", code, err)
	var cfg struct {
		Issue struct {
			ResultOnDone string `json:"result_on_done"`
		} `json:"issue"`
	}
	testassert.Nil(t, json.Unmarshal([]byte(out), &cfg))
	testassert.Eq(t, cfg.Issue.ResultOnDone, "ask", "json issue.result_on_done = %q", cfg.Issue.ResultOnDone)
}

func initGitDir(t *testing.T, dir string) {
	t.Helper()
	testassert.NoErr(t, os.MkdirAll(dir, 0o755))
	cmd := exec.Command("git", "init", "-q", dir)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	for _, args := range [][]string{
		{"-C", dir, "config", "user.email", "kander@example.com"},
		{"-C", dir, "config", "user.name", "Kander Test"},
		{"-C", dir, "commit", "--allow-empty", "-q", "-m", "init"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
}

func writeOverlayFile(t *testing.T, dir string, payload map[string]any) (string, []byte) {
	t.Helper()
	path := filepath.Join(dir, config.OverlayFilename)
	data, err := json.Marshal(payload)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(path, data, 0o600))
	return path, data
}

func TestConfigJSONMergesOverlayAndHumanPrintsPath(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"kanban_agent": "codex", "language": "cn"}))
	repo := filepath.Join(h.root, "project")
	initGitDir(t, repo)
	overlay, _ := writeOverlayFile(t, repo, map[string]any{"kanban_agent": "claude"})

	code, out, errOut := h.runIn(repo, "config", "--json")
	testassert.Eq(t, code, 0, "json=%d %s", code, errOut)
	var payload map[string]any
	testassert.NoErr(t, json.Unmarshal([]byte(out), &payload))
	if payload["kanban_agent"] != "claude" {
		t.Fatalf("merged json agent=%v", payload["kanban_agent"])
	}

	code, out, errOut = h.runIn(repo, "config")
	testassert.Eq(t, code, 0, "human=%d %s", code, errOut)
	testassert.False(t, !strings.Contains(out, overlay) || !strings.Contains(out, "项目覆盖"), "human output missing overlay path:\n%s", out)
}

func TestConfigUsesOverlayLanguage(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"kanban_agent": "codex", "language": "en"}))
	repo := filepath.Join(h.root, "project")
	initGitDir(t, repo)
	writeOverlayFile(t, repo, map[string]any{"language": "ja"})

	code, out, errOut := h.runIn(repo, "config", "--json")
	testassert.Eq(t, code, 0, "json=%d %s", code, errOut)
	var payload map[string]any
	testassert.NoErr(t, json.Unmarshal([]byte(out), &payload))
	if payload["language"] != "ja" {
		t.Fatalf("merged json language=%v", payload["language"])
	}

	code, out, errOut = h.runIn(repo, "config")
	testassert.Eq(t, code, 0, "human=%d %s", code, errOut)
	testassert.False(t, !strings.Contains(out, "プロジェクト上書き") || !strings.Contains(out, "言語"), "human output did not use overlay language:\n%s", out)
	testassert.False(t, strings.Contains(out, "项目覆盖") || strings.Contains(out, "Language:"), "human output still used scope or English labels:\n%s", out)
}

func TestSessionSaveLeavesOverlayLanguageIsolated(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	t.Setenv(config.EnvConfig, h.configPath)
	h.writeConfig(defaultPayload(map[string]any{"kanban_agent": "codex", "language": "en"}))
	repo := filepath.Join(h.root, "project")
	initGitDir(t, repo)
	overlay, original := writeOverlayFile(t, repo, map[string]any{"language": "ja"})
	t.Chdir(repo)
	t.Setenv("PATH", h.fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))

	scope, err := config.LoadScope(true)
	testassert.NoErr(t, err)
	session, err := NewSession(scope, true)
	testassert.NoErr(t, err)
	testassert.Eq(t, session.Config.Language, "en", "session language=%s", session.Config.Language)
	if config.ConfiguredLanguage() != "ja" {
		t.Fatalf("effective language=%s", config.ConfiguredLanguage())
	}
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	data, err := os.ReadFile(overlay)
	testassert.False(t, err != nil || !bytes.Equal(data, original), "overlay bytes changed: %s", data)
	scopeCfg, err := config.LoadScope(true)
	testassert.NoErr(t, err)
	testassert.Eq(t, scopeCfg.Language, "en", "TUI session save wrote overlay language into the scope file: %s", scopeCfg.Language)
	merged, err := config.Load(true)
	testassert.NoErr(t, err)
	testassert.Eq(t, merged.Language, "ja", "runtime merge lost overlay language: %s", merged.Language)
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
	h.writeConfig(defaultPayload(map[string]any{"kanban_agent": "codex"}))
	repo := filepath.Join(h.root, "project")
	initGitDir(t, repo)
	overlay, original := writeOverlayFile(t, repo, map[string]any{"language": "ja"})
	t.Chdir(repo)
	t.Setenv("PATH", h.fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	config.BindEffectiveLanguage()
	if config.ConfiguredLanguage() != "ja" {
		t.Fatalf("effective language=%s", config.ConfiguredLanguage())
	}
	if config.ConfiguredScopeLanguage() != "" {
		t.Fatalf("scope language should be unset, got %q", config.ConfiguredScopeLanguage())
	}

	scope, err := config.LoadScope(true)
	testassert.NoErr(t, err)
	session, err := NewSession(scope, true)
	testassert.NoErr(t, err)
	testassert.NotEq(t, session.Config.Language, "ja", "session language fell back to the bound overlay language")
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	data, err := os.ReadFile(overlay)
	testassert.False(t, err != nil || !bytes.Equal(data, original), "overlay bytes changed: %s", data)
	scopeCfg, err := config.LoadScope(true)
	testassert.NoErr(t, err)
	testassert.NotEq(t, scopeCfg.Language, "ja", "TUI session save wrote overlay language into a scope file that omitted language")
	merged, err := config.Load(true)
	testassert.NoErr(t, err)
	testassert.Eq(t, merged.Language, "ja", "runtime merge lost overlay language: %s", merged.Language)
}

func TestDoctorRepairDoesNotWriteOverlayValues(t *testing.T) {
	h := newHarness(t)
	h.fakeCommand("claude", "")
	h.writeConfig(defaultPayload(map[string]any{
		"kanban_agent": "grok",
		"language":     "en",
		"reviewers":    map[string]any{"PM": "grok", "CSA": "grok", "Hacker": "grok", "QA": "grok"},
	}))
	repo := filepath.Join(h.root, "project")
	initGitDir(t, repo)
	overlay, original := writeOverlayFile(t, repo, map[string]any{"kanban_agent": "cursor", "language": "ja"})

	_, _, _ = h.runIn(repo, "doctor")
	data, err := os.ReadFile(overlay)
	testassert.False(t, err != nil || !bytes.Equal(data, original), "doctor changed overlay: %s", data)
	cfg := readDoctorConfig(t, h)
	testassert.False(t, cfg.KanbanAgent == "cursor" || cfg.Language == "ja", "scope file absorbed overlay-only values: agent=%s language=%s", cfg.KanbanAgent, cfg.Language)
}

func TestNewSessionDoesNotBindEffectiveLanguage(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	t.Setenv("PATH", h.fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv(config.EnvConfig, h.configPath)
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	cfg.Launcher = "foreground"
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	config.BindConfigLanguage(&config.Config{Language: "ja"})
	session, err := NewSession(cfg, true)
	testassert.NoErr(t, err)
	if config.ResolveLanguage() != "ja" {
		t.Fatalf("NewSession bound %q", config.ResolveLanguage())
	}
	testassert.Eq(t, session.Config.Language, "en", "session language=%s", session.Config.Language)
}

func writeScopeConfig(t *testing.T, payload map[string]any) {
	t.Helper()
	path := os.Getenv(config.EnvConfig)
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(path), 0o755))
	data, err := json.Marshal(defaultPayload(payload))
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(path, data, 0o644))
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
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	installtest.IsolateAgentConfigEnv(t)
	work := t.TempDir()
	t.Chdir(work)
	scopePath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, scopePath)

	scopeDoc := defaultPayload(map[string]any{
		"welcome_complete": true,
		"language":         "en",
		"install_rules":    "legacy-string",
		"agents": map[string]any{
			"codex": map[string]any{"install_rules": false},
			"pi":    map[string]any{"install_rules": false, "config_dir": filepath.Join(home, ".pi", "agent")},
		},
	})
	rawScope, err := json.Marshal(scopeDoc)
	testassert.NoErr(t, err)
	writeRulesFile(t, scopePath, string(rawScope))
	overlayPath := filepath.Join(work, config.OverlayFilename)
	writeRulesFile(t, overlayPath, `{"install_rules":false,"launcher":"tmux","agents":{"codex":{"install_rules":false},"pi":{"install_rules":"bad"}}}`)

	loaded, err := config.Load(false)
	testassert.NoErr(t, err)
	testassert.Eq(t, len(loaded.Ignored), 0, "ignored=%+v", loaded.Ignored)

	// kander config --json emits no install_rules key and no config_ignored notice for it.
	code, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewConfigCommand(), "--json")
	})
	testassert.False(t, code != 0 || stderr != "", "config --json: code=%d stderr=%q stdout=%s", code, stderr, stdout)
	testassert.False(t, strings.Contains(stdout, "install_rules") || strings.Contains(stdout, "config_ignored"), "config --json leaked install_rules or config_ignored: %s", stdout)

	// Doctor does not report legacy install_rules as ignored.
	lines := CaptureReport(func() {
		reportIgnoredConfig(loaded)
	})
	if text := reportText(lines); text != "" {
		t.Fatalf("doctor reported legacy install_rules as forward-compat issue:\n%s", text)
	}

	// Options saves drop legacy install_rules from both scope config.json and project overlay.
	rawOverlay, err := config.ReadOverlayFile(overlayPath)
	testassert.NoErr(t, err)
	session, err := NewSessionForTest(loaded)
	testassert.NoErr(t, err)
	session.AttachOverlay(config.OverlayLocation{Path: overlayPath}, rawOverlay)
	session.SetTUIField("theme", "dark")
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	session.SetLauncher("foreground")
	testassert.NoErr(t, testassert.ErrOf(session.Finish()))
	testassert.NoErr(t, testassert.ErrOf(session.SaveAllDirty()))
	savedScope, err := os.ReadFile(scopePath)
	testassert.NoErr(t, err)
	testassert.NotContains(t, string(savedScope), "install_rules", "scope save kept install_rules: %s", savedScope)
	savedOverlay, err := os.ReadFile(overlayPath)
	testassert.NoErr(t, err)
	testassert.NotContains(t, string(savedOverlay), "install_rules", "overlay save kept install_rules: %s", savedOverlay)
	reloaded, err := config.LoadScope(false)
	testassert.NoErr(t, err)
	testassert.Eq(t, reloaded.Agents["pi"].ConfigDir, filepath.Join(home, ".pi", "agent"), "scope save lost surviving agents: %+v", reloaded.Agents)
}
