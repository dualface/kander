//go:build unix

package menu

import (
	"encoding/json"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestDoctorJSONReportsInvalidAgentDefinition(t *testing.T) {
	h := newHarness(t)
	h.writeDefault(map[string]any{"launcher": "foreground", "language": "en"})
	stubKanderInventory(t, []install.PathKanderBinary{{Path: "/usr/local/bin/kander", Version: "dev"}})

	share := t.TempDir()
	testkit.WriteConfig(t, filepath.Join(share, config.AgentDefinitionsDirName, "claude.json"), `{invalid`)
	isolateMenuAgentDirs(t, share)

	stubConfirmations(t, nil)
	code, out, stderr := runDoctorJSON(t)
	testassert.Eq(t, code, 1, "stdout=%s stderr=%s", out, stderr)
	var payload struct {
		Healthy bool         `json:"healthy"`
		Lines   []doctorLine `json:"lines"`
	}
	testassert.NoErr(t, json.Unmarshal([]byte(out), &payload))
	testassert.False(t, payload.Healthy, "expected doctor healthy=false: %s", out)
	testassert.True(t, slices.ContainsFunc(payload.Lines, func(l doctorLine) bool {
		return strings.Contains(l.Message, "claude.json")
	}), "expected claude.json diagnostic in doctor --json output: %s", out)
}

func TestDoctorAndPanelProbeAgentOverride(t *testing.T) {
	h := newHarness(t)
	path := testkit.WriteExecutable(t, h.fakeBin, "renamed-agent", "#!/bin/sh\necho renamed-version\n")
	t.Setenv("PATH", h.fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	globalPaths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	agentsDir := filepath.Join(globalPaths.ShareDir, config.AgentDefinitionsDirName)
	for name, doc := range map[string]map[string]any{
		"codex": {
			"schema_version": 2, "name": "codex", "display_name": "Codex", "path": path,
			"args":    map[string]any{"start": []string{}, "resume": []string{"resume", "{session}"}},
			"session": map[string]any{"mode": "none"},
		},
		"helper": {
			"schema_version": 2, "name": "helper", "path": path,
			"args":    map[string]any{"start": []string{"--session-id", "{session}"}, "resume": []string{"--resume", "{session}"}},
			"session": map[string]any{"mode": "generated"},
		},
	} {
		testkit.WriteConfig(t, filepath.Join(agentsDir, name+".json"), doc)
	}
	config.ReloadAgentDefinitions()
	t.Cleanup(config.ReloadAgentDefinitions)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete, cfg.Launcher = true, "foreground"
	setAllReviewers(cfg, "claude")
	_ = findAgents(cfg)
	t.Setenv("PATH", h.fakeBin)
	states := findAgents(cfg)
	testassert.False(t, reviewerUsable(states["codex"]), "execution wrapper offered as reviewer")
	testassert.False(t, states["helper"].Review, "helper without review offered as reviewer")
	testassert.Eq(t, states["codex"].Path, path)
	testassert.Eq(t, states["helper"].Version, "renamed-version")
	t.Setenv(config.EnvConfig, h.configPath)
	saveConfig(t, cfg)
	_, out, diagnostic := h.run("doctor")
	out += diagnostic
	testassert.True(t, regexp.MustCompile(`Codex +renamed-version`).MatchString(out), "%s", out)
	testassert.True(t, regexp.MustCompile(`helper +renamed-version`).MatchString(out), "%s", out)
}

func TestFindAgentsProbesConcurrently(t *testing.T) {
	h := newHarness(t)
	t.Setenv("PATH", h.fakeBin)
	for _, name := range config.ExecutionAgents {
		t.Setenv(strings.ToUpper(name)+"_REVIEW_BIN", "")
	}
	started := filepath.Join(h.root, "probe-started")
	testassert.NoErr(t, os.MkdirAll(started, 0o755))
	quotedStarted := strings.ReplaceAll(started, "'", `'\''`)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete, cfg.Launcher = true, "foreground"
	setAllReviewers(cfg, "claude")
	names := []string{"slow-a", "slow-b", "slow-c"}
	defs := map[string]map[string]any{}
	for _, name := range names {
		script := strings.NewReplacer("@DIR@", quotedStarted, "@NAME@", name, "@COUNT@", strconv.Itoa(len(names))).Replace(`#!/bin/sh
dir='@DIR@'
: > "$dir/@NAME@"
i=0
while [ "$i" -lt 300 ]; do
  n=0
  for f in "$dir"/*; do
    [ -e "$f" ] && n=$((n+1))
  done
  if [ "$n" -ge @COUNT@ ]; then
    echo slow-version
    exit 0
  fi
  /bin/sleep 0.01
  i=$((i+1))
done
echo barrier-timeout
`)
		path := testkit.WriteExecutable(t, h.fakeBin, name, script)
		defs[name] = map[string]any{
			"path":    path,
			"args":    map[string]any{"start": []string{"--session-id", "{session}"}, "resume": []string{"--resume", "{session}"}},
			"session": map[string]any{"mode": "generated"},
		}
	}
	installGlobalAgentDefs(t, defs)
	states := findAgents(cfg)
	for _, name := range names {
		testassert.Eq(t, states[name].Version, "slow-version", "%s did not run alongside the other probes", name)
	}
}

func TestPanelCanConfigureUnselectedRenamedBuiltin(t *testing.T) {
	isolateOverlay(t)
	h := newHarness(t)
	t.Setenv("PATH", h.fakeBin)
	t.Setenv(config.EnvConfig, h.configPath)
	wrapper := testkit.WriteExecutable(t, h.fakeBin, "kander-codex", "#!/bin/sh\necho fixture\n")
	testkit.WriteExecutable(t, h.fakeBin, "claude", "#!/bin/sh\necho fixture\n")
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete, cfg.Launcher, cfg.KanbanAgent = true, "foreground", "claude"
	setAllReviewers(cfg, "claude")
	cfg.KanbanAgents = map[string]string{"large": "claude", "small": "claude"}
	saveConfig(t, cfg)
	s, err := NewSession(cfg, true)
	testassert.NoErr(t, err)
	testassert.True(t, slices.ContainsFunc(s.ExecutionChoicesFor("claude"), func(c Choice) bool { return c.Value == "codex" }), "unavailable Codex cannot be selected")
	s.SetExecutionAgent("small", "codex")
	installGlobalAgentDefs(t, map[string]map[string]any{
		"codex": {
			"path":    wrapper,
			"args":    map[string]any{"start": []string{}, "resume": []string{"resume", "{session}"}},
			"session": map[string]any{"mode": "none"},
		},
	})
	testassert.Eq(t, config.AgentPath("codex"), wrapper)
}

func stubOtherBinary(t *testing.T, formula string) install.OtherBinary {
	t.Helper()
	other := install.OtherBinary{
		Running: "/home/u/.local/bin/kander", Version: "2.0.0-beta.4", BrewOnPath: true,
		Brew: install.BrewKander{Link: "/home/linuxbrew/.linuxbrew/bin/kander", Formula: formula, Version: "2.0.0-beta.4",
			Resolved: "/home/linuxbrew/.linuxbrew/Cellar/" + formula + "/2.0.0-beta.4/bin/kander"},
	}
	old := runningOtherBinary
	runningOtherBinary = func() (install.OtherBinary, bool) { return other, true }
	t.Cleanup(func() { runningOtherBinary = old })
	return other
}

func lineIndex(lines []ReportLine, match func(string) bool) int {
	return slices.IndexFunc(lines, func(line ReportLine) bool { return match(line.Text) })
}

func TestDoctorWithAnotherBinaryOnlyReads(t *testing.T) {
	env := newSetupEnv(t)
	t.Setenv("PATH", t.TempDir())
	stubOtherBinary(t, install.BrewFormulaBeta)
	stubKanderInventory(t, []install.PathKanderBinary{{Path: "/home/u/.local/bin/kander", Version: "2.0.0-beta.4"}})
	oldAsk := askKanderChoice
	askKanderChoice = func(prompt string, _ []choice, defaultValue string) (string, error) {
		t.Errorf("doctor asked %q", prompt)
		return defaultValue, nil
	}
	t.Cleanup(func() { askKanderChoice = oldAsk })
	before := snapshotTree(t, env.home)
	outcome := runDoctor(directDoctorRun(TerminalTools{}, pathKanderBinaries(), true), reportStyle{}, nil)
	testassert.True(t, slices.Equal(before, snapshotTree(t, env.home)), "doctor wrote into the home")
	assertNotExists(t, env.client, "doctor created the client home")
	testassert.False(t, outcome.Healthy)
	testassert.Len(t, outcome.Steps.Files, 0)
	testassert.Len(t, outcome.Steps.Services, 0)
	assertSectionsOnceInOrder(t, outcome.Report)
	title := config.Text("install.brew_other_title")
	section := lineIndex(outcome.Report, func(text string) bool { return text == "  [!]  "+title })
	result := lineIndex(outcome.Report, func(text string) bool { return text == config.Text("setup.result_preamble") })
	item := lineIndex(outcome.Report, func(text string) bool {
		return strings.HasPrefix(text, config.Text("setup.result_label_warning")+title)
	})
	testassert.True(t, section >= 0 && result >= section && item >= result, "section=%d result=%d item=%d:\n%s", section, result, item, reportText(outcome.Report))
	text := reportText(outcome.Report[item:])
	for _, want := range []string{"/home/u/.local/bin/kander (2.0.0-beta.4)", "/home/linuxbrew/.linuxbrew/bin/kander (kander-beta 2.0.0-beta.4)",
		config.Text("install.brew_steps_skipped"), "/home/linuxbrew/.linuxbrew/bin/kander doctor", "brew update && brew upgrade kander-beta"} {
		testassert.Contains(t, text, want)
	}
}

func TestDoctorWarnsAnotherBinaryBeforeTheVersionGuard(t *testing.T) {
	newSetupEnv(t)
	stubOtherBinary(t, install.BrewFormulaBeta)
	stubKanderInventory(t, []install.PathKanderBinary{{Path: "/home/linuxbrew/.linuxbrew/bin/kander", Version: "2.0.0-beta.9", Brew: true}})
	outcome := runDoctor(directDoctorRun(TerminalTools{}, pathKanderBinaries(), false), reportStyle{}, nil)
	guard := config.Text("menu.running_kander_is_older_than_path_binary_doctor_stopped", "2.0.0-beta.4", "/home/linuxbrew/.linuxbrew/bin/kander", "2.0.0-beta.9")
	testassert.False(t, outcome.Healthy)
	testassert.Len(t, outcome.Checks, 2)
	testassert.True(t, strings.HasPrefix(outcome.Checks[0].Text, config.Text("install.brew_other_title")))
	testassert.Eq(t, outcome.Checks[1].Text, guard)
	testassert.Eq(t, outcome.Report[0].Text, config.Text("install.brew_other_title"))
	testassert.Eq(t, outcome.Report[len(outcome.Report)-1].Text, guard)
}

func TestDoctorJSONCarriesTheOtherBinaryWarning(t *testing.T) {
	h := newHarness(t)
	h.writeDefault(map[string]any{"launcher": "foreground", "language": "en"})
	stubOtherBinary(t, install.BrewFormulaStable)
	stubKanderInventory(t, []install.PathKanderBinary{{Path: "/home/u/.local/bin/kander", Version: "2.0.0-beta.4"}})
	code, stdout, stderr := runDoctorJSON(t)
	testassert.Eq(t, code, 1, "stdout=%s stderr=%s", stdout, stderr)
	var result struct {
		Lines []doctorLine `json:"lines"`
	}
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &result))
	var messages []string
	for _, line := range result.Lines {
		if line.Level == LevelWarning {
			messages = append(messages, line.Message)
		}
	}
	for _, want := range []string{config.Text("install.brew_other_title"), "brew update && brew upgrade kander", "/home/linuxbrew/.linuxbrew/bin/kander doctor"} {
		testassert.True(t, slices.Contains(messages, want), "lines lack %q: %q", want, messages)
	}
}

func TestInstallWithAnotherBinaryStops(t *testing.T) {
	preserveBoundLanguage(t)
	env := newSetupEnv(t)
	stubOtherBinary(t, install.BrewFormulaBeta)
	order := flowSeams(t)
	before := snapshotTree(t, env.home)
	code, _, stderr := commandtest.Capture(RunInstall)
	testassert.NotEq(t, code, 0)
	testassert.Len(t, *order, 0)
	testassert.True(t, slices.Equal(before, snapshotTree(t, env.home)), "install wrote into the home")
	for _, want := range []string{config.Text("install.brew_install_stopped"), "brew update && brew upgrade kander-beta", "/home/linuxbrew/.linuxbrew/bin/kander install"} {
		testassert.Contains(t, stderr, want)
	}
}

func TestInstallWithAnotherBinaryKeepsAnEmptyOverlay(t *testing.T) {
	preserveBoundLanguage(t)
	env := newSetupEnv(t)
	writeScopeConfig(t, map[string]any{"language": "en"})
	project := testkit.InitGitRepo(t)
	t.Chdir(project)
	overlay := filepath.Join(project, config.OverlayFilename)
	testkit.WriteFile(t, overlay, "{}\n")
	stubOtherBinary(t, install.BrewFormulaBeta)
	flowSeams(t)
	reset := config.KeepEmptyOverlay()
	reset()
	t.Cleanup(reset)
	before := snapshotTree(t, env.home)
	code, _, _ := commandtest.Capture(RunInstall)
	testassert.NotEq(t, code, 0, "install did not stop")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(overlay)), "the empty overlay was removed")
	testassert.True(t, slices.Equal(before, snapshotTree(t, env.home)), "install wrote into the home")
}

func TestScanHostRecordsAgentsLaunchersAndPath(t *testing.T) {
	_, clientHome, _ := isolatedMenuHome(t)
	bin := t.TempDir()
	for _, name := range []string{"claude", "tmux"} {
		testkit.WriteExecutable(t, bin, name, "#!/bin/sh\nexit 0\n")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	path := bin + string(os.PathListSeparator) + filepath.Dir(git)
	t.Setenv("PATH", path)
	t.Setenv("CLAUDE_CONFIG_DIR", "/accounts/two")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("GROK_HOME", "/accounts/grok")
	t.Setenv("SSH_AUTH_SOCK", "/tmp/agent.sock")
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	saveConfig(t, cfg)
	repo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "app")))
	testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(clientHome, "http://hosts:7878", api.ProjectID("app"), "app", repo, time.Now())))
	broken := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "broken")))
	testkit.WriteFile(t, filepath.Join(broken, config.OverlayFilename), "{")
	testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(clientHome, "http://hosts:7878", api.ProjectID("gone"), "gone", broken, time.Now())))

	scan, problems, err := scanHost(clientHome, time.Now(), processScanEnvironment())
	testassert.NoErr(t, err)
	testassert.Eq(t, scan.Path, path)
	testassert.Len(t, scan.Projects, 2)
	testassert.Len(t, problems, 1)
	testassert.Eq(t, problems[0].Project, "gone")
	app := scan.Projects[0]
	claude := slices.IndexFunc(app.Agents, func(a remote.AgentScan) bool { return a.Name == "claude" })
	testassert.True(t, claude >= 0, "claude not scanned: %+v", app.Agents)
	testassert.Eq(t, app.Agents[claude].Path, filepath.Join(bin, "claude"))
	testassert.DeepEq(t, app.Agents[claude].Env, map[string]string{"CLAUDE_CONFIG_DIR": "/accounts/two"})
	testassert.False(t, slices.ContainsFunc(app.Agents, func(a remote.AgentScan) bool { return a.Name == "codex" }), "an agent without an executable was scanned: %+v", app.Agents)
	testassert.True(t, slices.Contains(app.Launchers, "tmux-session"), "launchers = %v", app.Launchers)
	for _, name := range []string{"tmux", "foreground", "console", "dsh", "herdr", "herdr-core", "luvus"} {
		testassert.False(t, slices.Contains(app.Launchers, name), "launcher %s needs a terminal but was recorded: %v", name, app.Launchers)
	}
	testassert.True(t, maps.Equal(scan.Env, map[string]string{"CLAUDE_CONFIG_DIR": "/accounts/two", "GROK_HOME": "/accounts/grok"}), "env snapshot = %v", scan.Env)
	record, err := remote.ReadHostRecord(clientHome)
	testassert.NoErr(t, err)
	testassert.NotNil(t, record.Scan)
	testassert.Eq(t, record.Scan.Path, path)
	testassert.True(t, maps.Equal(record.Scan.Env, scan.Env))
}

func TestScanHostWithoutProjectsWritesNothing(t *testing.T) {
	clientHome := t.TempDir()
	scan, problems, err := scanHost(clientHome, time.Now(), processScanEnvironment())
	testassert.NoErr(t, err)
	testassert.Len(t, scan.Projects, 0)
	testassert.Len(t, problems, 0)
	assertNotExists(t, filepath.Join(clientHome, remote.HostRecordName), "host.json written")
}

func TestDoctorRegistersABoundCheckoutOnlyWhenMissing(t *testing.T) {
	_, clientHome, _ := isolatedMenuHome(t)
	repo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "app")))
	testkit.WriteFile(t, filepath.Join(repo, config.OverlayFilename), `{"server":{"url":"http://hosts:7878"},"project":{"name":"app"}}`)
	t.Chdir(repo)
	cfg := mustLoad(t, true)
	root := remote.ProjectDir(repo)

	elsewhere := t.TempDir()
	testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(clientHome, "http://hosts:7878", api.ProjectID("app"), "app", elsewhere, time.Now())))
	testassert.True(t, registerBoundCheckout(clientHome, cfg), "a registration elsewhere is not a failure")
	record, err := remote.ReadHostRecord(clientHome)
	testassert.NoErr(t, err)
	reg, _ := record.Registration("http://hosts:7878", api.ProjectID("app"))
	testassert.Eq(t, reg.Root, elsewhere, "doctor replaced the registration")

	testassert.NoErr(t, os.Remove(filepath.Join(clientHome, remote.HostRecordName)))
	testassert.True(t, registerBoundCheckout(clientHome, cfg), "registration failed")
	record, err = remote.ReadHostRecord(clientHome)
	testassert.NoErr(t, err)
	reg, ok := record.Registration("http://hosts:7878", api.ProjectID("app"))
	testassert.True(t, ok)
	testassert.Eq(t, reg.Root, root)
}

func TestOptionsSaveScansTheHostAgain(t *testing.T) {
	_, clientHome, _ := isolatedMenuHome(t)
	t.Chdir(t.TempDir())
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	saveConfig(t, cfg)
	repo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "app")))
	testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(clientHome, "http://hosts:7878", api.ProjectID("app"), "app", repo, time.Now())))
	session := mustSession(t, cfg)
	session.SetTUIField("theme", "dark")
	saveSession(t, session)
	record, err := remote.ReadHostRecord(clientHome)
	testassert.NoErr(t, err)
	testassert.NotNil(t, record.Scan)
	testassert.Len(t, record.Scan.Projects, 1)
	testassert.Eq(t, record.Scan.Projects[0].Project, "app")
}

func TestScanHostIncludesHerdrCoreWhenHCOnPath(t *testing.T) {
	_, clientHome, _ := isolatedMenuHome(t)
	useDefinitionDirs(t)
	bin := t.TempDir()
	testkit.WriteExecutable(t, bin, "hc", "#!/bin/sh\nexit 0\n")
	testkit.WriteExecutable(t, bin, "tmux", "#!/bin/sh\nexit 0\n")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+filepath.Dir(git))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	saveConfig(t, cfg)
	repo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "app")))
	testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(clientHome, "http://hosts:7878", api.ProjectID("app"), "app", repo, time.Now())))

	scan, problems, err := scanHost(clientHome, time.Now(), processScanEnvironment())
	testassert.NoErr(t, err)
	testassert.Len(t, problems, 0)
	testassert.Len(t, scan.Projects, 1)
	testassert.DeepEq(t, scan.Projects[0].Launchers, []string{"herdr-core", "tmux-session"})

	lookHC := func(name string) (string, error) {
		if name == "hc" {
			return `C:\hc.exe`, nil
		}
		return "", exec.ErrNotFound
	}
	testassert.DeepEq(t, terminal.BackgroundLaunchers(true, func(string) string { return "" }, lookHC), []string{"herdr-core"})
	testassert.DeepEq(t, terminal.BackgroundLaunchers(false, func(string) string { return "" }, lookHC), []string{"herdr-core"})
}

func TestDoctorReportsARenamedProjectAndKeepsItsScan(t *testing.T) {
	_, clientHome, _ := isolatedMenuHome(t)
	const id, origin = "p-00000000000000aa", "https://example.invalid/app.git"
	reachable, hostsDenied := true, false
	hs := testkit.NewJSONServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case hostsDenied && r.URL.Path == "/api/v1/hosts":
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeForbidden, Message: "denied"})
		case !reachable:
			conn, _, _ := w.(http.Hijacker).Hijack()
			_ = conn.Close()
		case r.URL.Path == "/api/v1/projects/"+id:
			_ = json.NewEncoder(w).Encode(api.Project{ID: id, Name: "tennis", Remote: origin})
		case r.URL.Path == "/api/v1/hosts":
			_ = json.NewEncoder(w).Encode(api.HostList{})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeNotFound, Message: r.URL.Path})
		}
	}))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	saveConfig(t, cfg)
	repo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "app")))
	testkit.RunGit(t, repo, "remote", "add", "origin", origin)
	testkit.WriteFile(t, filepath.Join(repo, config.OverlayFilename), `{"server":{"url":"`+hs.URL+`"},"project":{"name":"golf","id":"`+id+`"}}`)
	t.Chdir(repo)

	var healthy bool
	stdout, stderr := captureProcessOutput(t, func() { healthy = reportHost() })
	testassert.False(t, healthy, "a renamed project was healthy")
	testassert.Contains(t, stdout+stderr, "kander project rename --sync")
	record, err := remote.ReadHostRecord(clientHome)
	testassert.NoErr(t, err)
	_, ok := record.ScanOf(hs.URL, id)
	testassert.True(t, ok, "the scan was dropped: %+v", record.Scan)

	out := captureStdoutOf(t, func() { testassert.NoErr(t, printConfig(mustLoad(t, false), "en")) })
	testassert.Contains(t, out, config.Text("config.project_renamed", "tennis"))
	testassert.Contains(t, out, config.Text("config.project_id")+": "+id)

	hostsDenied = true
	stdout, stderr = captureProcessOutput(t, func() { healthy = reportHost() })
	testassert.False(t, healthy, "a denied host list hid the renamed project")
	testassert.Contains(t, stdout+stderr, "kander project rename --sync")
	testassert.Contains(t, stdout+stderr, strings.TrimSpace(strings.Split(config.Text("host.hosts_unavailable", hs.URL, "\x00"), "\x00")[0]))
	testassert.NotContains(t, stdout+stderr, config.Text("host.registrations_skipped", hs.URL))

	hostsDenied, reachable = false, false
	stdout, stderr = captureProcessOutput(t, func() { healthy = reportHost() })
	testassert.True(t, healthy, "an unreachable server made doctor unhealthy: %s%s", stdout, stderr)
	testassert.Contains(t, stdout+stderr, config.Text("host.registrations_skipped", hs.URL))
}

func TestDoctorRegistrationRepairCommands(t *testing.T) {
	_, home, _ := isolatedMenuHome(t)
	saveConfig(t, config.DefaultConfig())
	const id = "p-00000000000000bb"
	hs := testkit.NewJSONServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.Project{ID: id, Name: "tennis"})
	}))
	c, err := client.New(hs.URL, "c-doctor")
	testassert.NoErr(t, err)
	root := testkit.InitGitRepo(t)
	record := remote.HostRecord{Projects: []remote.ProjectRegistration{{Root: root, ServerURL: hs.URL, Project: "golf", ProjectID: id}}}
	defer config.BindConfigLanguage(&config.Config{Language: config.BoundConfigLanguage()})
	for _, tc := range []struct{ project, cmd string }{
		{`{"name":"golf","id":"` + id + `"}`, "kander project rename --sync"},
		{`{"name":"golf"}`, "kander init --project tennis"},
		{`{"name":"other"}`, "kander init"},
	} {
		testkit.WriteFile(t, filepath.Join(root, config.OverlayFilename), `{"server":{"url":"`+hs.URL+`"},"project":`+tc.project+`}`)
		for lang, heartbeat := range map[string]string{"cn": "心跳", "tw": "心跳", "ja": "ハートビート", "ko": "하트비트", "en": "heartbeats"} {
			config.BindConfigLanguage(&config.Config{Language: lang})
			var healthy bool
			stdout, stderr := captureProcessOutput(t, func() { healthy = reportRegistrations(c, home, record) })
			out := stdout + stderr
			testassert.False(t, healthy, "%s: %s", lang, out)
			testassert.Contains(t, out, tc.cmd)
			testassert.Eq(t, strings.Count(out, "kander "), 1, "%s: %s", lang, out)
			testassert.Contains(t, out, root)
			testassert.Contains(t, strings.ToLower(out), heartbeat)
		}
	}
}

func TestDoctorSkipsRegistrationsWhenServerReturnsNonKanderHTTP(t *testing.T) {
	_, clientHome, _ := isolatedMenuHome(t)
	const id, origin = "p-00000000000000bb", "https://example.invalid/app.git"
	realServer := testkit.NewJSONServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/projects/" + id:
			_ = json.NewEncoder(w).Encode(api.Project{ID: id, Name: "quicktui", Remote: origin})
		case "/api/v1/hosts":
			_ = json.NewEncoder(w).Encode(api.HostList{})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeNotFound, Message: r.URL.Path})
		}
	}))
	nonKander := testkit.NewJSONServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
	}))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Server.URL = realServer.URL
	saveConfig(t, cfg)
	repo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "quicktui-mono")))
	testkit.RunGit(t, repo, "remote", "add", "origin", origin)
	testkit.WriteFile(t, filepath.Join(repo, config.OverlayFilename), `{"server":{"url":"`+realServer.URL+`"},"project":{"name":"quicktui","id":"`+id+`"}}`)
	_, _, err := remote.RegisterProjectIfMissing(clientHome, nonKander.URL, id, "quicktui", repo, time.Now())
	testassert.NoErr(t, err)
	t.Chdir(repo)

	var healthy bool
	stdout, stderr := captureProcessOutput(t, func() { healthy = reportHost() })
	combined := stdout + stderr
	testassert.True(t, healthy, "non-kander HTTP 401 made doctor unhealthy: %s", combined)
	testassert.Contains(t, combined, strings.TrimSpace(strings.Split(config.Text("host.hosts_unavailable", nonKander.URL, "\x00"), "\x00")[0]))
	testassert.Contains(t, combined, config.Text("host.registrations_skipped", nonKander.URL))
	testassert.NotContains(t, combined, config.Text("host.check_binding", repo, "quicktui", nonKander.URL))
}

func captureStdoutOf(t *testing.T, f func()) string {
	t.Helper()
	out, _ := captureProcessOutput(t, f)
	return out
}
