//go:build unix

package menu

import (
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/install/installtest"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestDoctorJSONReportsInvalidAgentDefinition(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	stubKanderInventory(t, []install.PathKanderBinary{{Path: "/usr/local/bin/kander", Version: "dev"}})

	share := t.TempDir()
	agentsDir := filepath.Join(share, config.AgentDefinitionsDirName)
	testassert.NoErr(t, os.MkdirAll(agentsDir, 0o700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(agentsDir, "claude.json"), []byte(`{invalid`), 0o600))
	isolateMenuAgentDirs(t, share)

	// Exercise the diagnostic once Doctor can run without unrelated prompts.
	oldConfirmations := confirmationsOf
	confirmationsOf = func(TerminalTools, []install.PathKanderBinary) []string { return nil }
	t.Cleanup(func() { confirmationsOf = oldConfirmations })

	preserveBoundLanguage(t)
	code, out, stderr := commandtest.Capture(func() int { return commandtest.Run(NewDoctorCommand(), "--json") })
	testassert.Eq(t, code, 1, "doctor --json with broken agent def exit=%d, want 1; stdout=%s stderr=%s", code, out, stderr)
	var payload struct {
		Healthy bool `json:"healthy"`
		Lines   []struct {
			Level   string `json:"level"`
			Message string `json:"message"`
		} `json:"lines"`
	}
	testassert.Nil(t, json.Unmarshal([]byte(out), &payload), "unmarshal doctor --json")
	testassert.False(t, payload.Healthy, "expected doctor healthy=false: %s", out)
	found := false
	for _, line := range payload.Lines {
		if strings.Contains(line.Message, "claude.json") {
			found = true
			break
		}
	}
	testassert.True(t, found, "expected claude.json diagnostic in doctor --json output: %s", out)
}

func TestDoctorAndPanelProbeAgentOverride(t *testing.T) {
	h := newHarness(t)
	path := filepath.Join(h.fakeBin, "renamed-agent")
	testassert.NoErr(t, os.WriteFile(path, []byte("#!/bin/sh\necho renamed-version\n"), 0700))
	t.Setenv("PATH", h.fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// Write into the harness's global agents directory so both in-process probes
	// and the subprocess `kander doctor` load the same definitions.
	globalPaths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	agentsDir := filepath.Join(globalPaths.ShareDir, config.AgentDefinitionsDirName)
	testassert.NoErr(t, os.MkdirAll(agentsDir, 0o755))
	for name, doc := range map[string]map[string]any{
		"codex": {
			"schema_version": 2,
			"name":           "codex",
			"display_name":   "Codex",
			"path":           path,
			"args":           map[string]any{"start": []string{}, "resume": []string{"resume", "{session}"}},
			"session":        map[string]any{"mode": "none"},
		},
		"helper": {
			"schema_version": 2,
			"name":           "helper",
			"path":           path,
			"args":           map[string]any{"start": []string{"--session-id", "{session}"}, "resume": []string{"--resume", "{session}"}},
			"session":        map[string]any{"mode": "generated"},
		},
	} {
		data, err := json.Marshal(doc)
		testassert.NoErr(t, err)
		testassert.NoErr(t, os.WriteFile(filepath.Join(agentsDir, name+".json"), data, 0o600))
	}
	config.ReloadAgentDefinitions()
	t.Cleanup(config.ReloadAgentDefinitions)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Launcher = "foreground"
	for _, scale := range config.TaskScales {
		for _, role := range config.ReviewRoles {
			cfg.Reviewers[scale][role] = "claude"
		}
	}
	states := findAgents(cfg)
	t.Setenv("PATH", h.fakeBin)
	states = findAgents(cfg)
	testassert.False(t, reviewerUsable(states["codex"]), "execution wrapper offered as reviewer")
	testassert.False(t, states["helper"].Review, "helper without review offered as reviewer")
	testassert.False(t, states["codex"].Path != path || states["helper"].Version != "renamed-version", states)
	t.Setenv(config.EnvConfig, h.configPath)
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	_, out, diagnostic := h.run("doctor")
	out += diagnostic
	testassert.False(t, !regexp.MustCompile(`Codex +renamed-version`).MatchString(out) || !regexp.MustCompile(`helper +renamed-version`).MatchString(out), "%s %s", out, diagnostic)
}

// Each fake agent announces itself and then waits until all three have
// started, so only probes that overlap in time can report the version. The
// judgment is made from the start markers, not from the clock. The barrier
// gives up after 300 polls, which is about 3 seconds of nominal sleep, so a
// sequential findAgents normally fails with a readable value instead of the 5
// second probe timeout. Under heavy load the polls take longer than nominal: a
// late third probe can still end the barrier early, and the probe timeout can
// come first. PATH holds only the fake directory and the reviewer override
// variables are cleared, so the real agent CLIs of the machine are not probed:
// limiting PATH alone is not enough, because an absolute <NAME>_REVIEW_BIN does
// not consult PATH. The scripts call only shell builtins and /bin/sleep because
// they run with that PATH.
func TestFindAgentsProbesConcurrently(t *testing.T) {
	h := newHarness(t)
	t.Setenv("PATH", h.fakeBin)
	for _, name := range config.ExecutionAgents {
		t.Setenv(strings.ToUpper(name)+"_REVIEW_BIN", "")
	}
	started := filepath.Join(h.root, "probe-started")
	testassert.NoErr(t, os.MkdirAll(started, 0o755))
	// The directory sits inside a single-quoted shell string, so escape any
	// quote that a custom TMPDIR may put in its path.
	quotedStarted := strings.ReplaceAll(started, "'", `'\''`)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Launcher = "foreground"
	for _, scale := range config.TaskScales {
		for _, role := range config.ReviewRoles {
			cfg.Reviewers[scale][role] = "claude"
		}
	}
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
		path := filepath.Join(h.fakeBin, name)
		testassert.NoErr(t, os.WriteFile(path, []byte(script), 0700))
		defs[name] = map[string]any{
			"path":    path,
			"args":    map[string]any{"start": []string{"--session-id", "{session}"}, "resume": []string{"--resume", "{session}"}},
			"session": map[string]any{"mode": "generated"},
		}
	}
	installGlobalAgentDefs(t, defs)
	states := findAgents(cfg)
	for _, name := range names {
		if states[name].Version != "slow-version" {
			t.Fatalf("%s did not run alongside the other probes: version %q", name, states[name].Version)
		}
	}
}

func TestPanelCanConfigureUnselectedRenamedBuiltin(t *testing.T) {
	isolateOverlay(t)
	h := newHarness(t)
	t.Setenv("PATH", h.fakeBin)
	t.Setenv(config.EnvConfig, h.configPath)
	wrapper := filepath.Join(h.fakeBin, "kander-codex")
	for _, name := range []string{"claude", "kander-codex"} {
		testassert.NoErr(t, os.WriteFile(filepath.Join(h.fakeBin, name), []byte("#!/bin/sh\necho fixture\n"), 0700))
	}
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Launcher = "foreground"
	for _, scale := range config.TaskScales {
		for _, role := range config.ReviewRoles {
			cfg.Reviewers[scale][role] = "claude"
		}
	}
	cfg.KanbanAgent = "claude"
	cfg.KanbanAgents = map[string]string{"large": "claude", "small": "claude"}
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	s, err := NewSession(cfg, true)
	testassert.NoErr(t, err)
	found := false
	for _, choice := range s.ExecutionChoicesFor("claude") {
		if choice.Value == "codex" {
			found = true
		}
	}
	testassert.True(t, found, "unavailable Codex cannot be selected")
	s.SetExecutionAgent("small", "codex")
	installGlobalAgentDefs(t, map[string]map[string]any{
		"codex": {
			"path":    wrapper,
			"args":    map[string]any{"start": []string{}, "resume": []string{"resume", "{session}"}},
			"session": map[string]any{"mode": "none"},
		},
	})
	if config.AgentPath("codex") != wrapper {
		t.Fatalf("AgentPath(codex)=%q, want %q", config.AgentPath("codex"), wrapper)
	}
}

// stubOtherBinary makes the running binary another binary beside a Homebrew kander of formula.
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

// Another binary only reads: no install step, no repair, no question; the environment section
// keeps the title and the result lists the facts and the commands.
func TestDoctorWithAnotherBinaryOnlyReads(t *testing.T) {
	env := newSetupEnv(t)
	// No agent CLI runs, so nothing but doctor could write into the home.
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
	if after := snapshotTree(t, env.home); !slices.Equal(before, after) {
		t.Fatalf("doctor wrote into the home:\nbefore=%v\nafter=%v", before, after)
	}
	// Naming the host in the header creates no client identity either.
	if _, err := os.Lstat(env.client); !os.IsNotExist(err) {
		t.Fatalf("doctor created the client home: %v", err)
	}
	testassert.False(t, outcome.Healthy || len(outcome.Steps.Files) != 0 || len(outcome.Steps.Services) != 0, "healthy=%v steps=%+v", outcome.Healthy, outcome.Steps)
	// The read-only report keeps the section order too: each title at most once.
	assertSectionsOnceInOrder(t, outcome.Report)
	title := config.Text("install.brew_other_title")
	section := lineIndex(outcome.Report, func(text string) bool { return text == "  [!]  "+title })
	result := lineIndex(outcome.Report, func(text string) bool { return text == config.Text("setup.result_preamble") })
	item := lineIndex(outcome.Report, func(text string) bool {
		return strings.HasPrefix(text, config.Text("setup.result_label_warning")+title)
	})
	if section < 0 || result < section || item < result {
		t.Fatalf("section=%d result=%d item=%d:\n%s", section, result, item, reportText(outcome.Report))
	}
	text := reportText(outcome.Report[item:])
	for _, want := range []string{"/home/u/.local/bin/kander (2.0.0-beta.4)", "/home/linuxbrew/.linuxbrew/bin/kander (kander-beta 2.0.0-beta.4)",
		config.Text("install.brew_steps_skipped"), "/home/linuxbrew/.linuxbrew/bin/kander doctor", "brew update && brew upgrade kander-beta"} {
		testassert.Contains(t, text, want, "the result lacks %q:\n%s", want, text)
	}
}

// The warning comes before the version guard, which keeps its diagnostic and still stops doctor.
func TestDoctorWarnsAnotherBinaryBeforeTheVersionGuard(t *testing.T) {
	newSetupEnv(t)
	stubOtherBinary(t, install.BrewFormulaBeta)
	stubKanderInventory(t, []install.PathKanderBinary{{Path: "/home/linuxbrew/.linuxbrew/bin/kander", Version: "2.0.0-beta.9", Brew: true}})
	outcome := runDoctor(directDoctorRun(TerminalTools{}, pathKanderBinaries(), false), reportStyle{}, nil)
	guard := config.Text("menu.running_kander_is_older_than_path_binary_doctor_stopped", "2.0.0-beta.4", "/home/linuxbrew/.linuxbrew/bin/kander", "2.0.0-beta.9")
	testassert.False(t, outcome.Healthy || len(outcome.Checks) != 2 || !strings.HasPrefix(outcome.Checks[0].Text, config.Text("install.brew_other_title")) ||
		outcome.Checks[1].Text != guard, "checks: %+v", outcome.Checks)
	if outcome.Report[0].Text != config.Text("install.brew_other_title") || outcome.Report[len(outcome.Report)-1].Text != guard {
		t.Fatalf("report:\n%s", reportText(outcome.Report))
	}
}

// doctor --json carries the warning in its lines, one fact or command each, and asks nothing.
func TestDoctorJSONCarriesTheOtherBinaryWarning(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	stubOtherBinary(t, install.BrewFormulaStable)
	stubKanderInventory(t, []install.PathKanderBinary{{Path: "/home/u/.local/bin/kander", Version: "2.0.0-beta.4"}})
	code, stdout, stderr := runDoctorJSON(t)
	var result struct {
		Lines []doctorLine `json:"lines"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil || code != 1 {
		t.Fatalf("code=%d err=%v\nstdout=%s\nstderr=%s", code, err, stdout, stderr)
	}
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

// kander install run by another binary writes nothing and exits non-zero with the brew command.
func TestInstallWithAnotherBinaryStops(t *testing.T) {
	preserveBoundLanguage(t)
	env := newSetupEnv(t)
	stubOtherBinary(t, install.BrewFormulaBeta)
	order := flowSeams(t)
	before := snapshotTree(t, env.home)
	code, _, stderr := commandtest.Capture(RunInstall)
	if code == 0 || len(*order) != 0 {
		t.Fatalf("code=%d order=%v", code, *order)
	}
	if after := snapshotTree(t, env.home); !slices.Equal(before, after) {
		t.Fatalf("install wrote into the home:\nbefore=%v\nafter=%v", before, after)
	}
	for _, want := range []string{config.Text("install.brew_install_stopped"), "brew update && brew upgrade kander-beta", "/home/linuxbrew/.linuxbrew/bin/kander install"} {
		testassert.Contains(t, stderr, want, "stderr lacks %q:\n%s", want, stderr)
	}
}

// Reading the language for the refusal leaves an empty project overlay and takes no lock.
func TestInstallWithAnotherBinaryKeepsAnEmptyOverlay(t *testing.T) {
	preserveBoundLanguage(t)
	env := newSetupEnv(t)
	writeScopeConfig(t, map[string]any{"language": "en"})
	project := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", project).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	t.Chdir(project)
	overlay := filepath.Join(project, config.OverlayFilename)
	testassert.NoErr(t, os.WriteFile(overlay, []byte("{}\n"), 0o644))
	stubOtherBinary(t, install.BrewFormulaBeta)
	flowSeams(t)
	// The refusal turns the switch on for the process; the test turns it off again afterwards.
	reset := config.KeepEmptyOverlay()
	reset()
	t.Cleanup(reset)
	before := snapshotTree(t, env.home)
	code, _, _ := commandtest.Capture(RunInstall)
	testassert.NotEq(t, code, 0, "install did not stop")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(overlay)), "the empty overlay was removed")
	if after := snapshotTree(t, env.home); !slices.Equal(before, after) {
		t.Fatalf("install wrote into the home:\nbefore=%v\nafter=%v", before, after)
	}
}

// A scan resolves the agents of each registered project with that checkout's
// configuration, records only their config_home.env values that are set, and
// lists only the launchers a process without a terminal can use.
func TestScanHostRecordsAgentsLaunchersAndPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	installtest.IsolateAgentConfigEnv(t)
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	bin := t.TempDir()
	for _, name := range []string{"claude", "tmux"} {
		testassert.NoErr(t, os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 0\n"), 0o755))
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
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	repo := filepath.Join(t.TempDir(), "app")
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	clientHome, _ := remote.Home()
	testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(clientHome, "http://hosts:7878", "app", repo, time.Now())))
	broken := filepath.Join(t.TempDir(), "broken")
	if out, err := exec.Command("git", "init", "-q", broken).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	testassert.NoErr(t, os.WriteFile(filepath.Join(broken, config.OverlayFilename), []byte("{"), 0o644))
	testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(clientHome, "http://hosts:7878", "gone", broken, time.Now())))

	scan, problems, err := scanHost(clientHome, time.Now(), processScanEnvironment())
	testassert.NoErr(t, err)
	testassert.False(t, scan.Path != path || len(scan.Projects) != 2, "scan = %+v", scan)
	testassert.False(t, len(problems) != 1 || problems[0].Project != "gone", "problems = %+v", problems)
	app := scan.Projects[0]
	claude := slices.IndexFunc(app.Agents, func(a remote.AgentScan) bool { return a.Name == "claude" })
	testassert.False(t, claude < 0, "claude not scanned: %+v", app.Agents)
	agent := app.Agents[claude]
	testassert.False(t, agent.Path != filepath.Join(bin, "claude") || agent.Env["CLAUDE_CONFIG_DIR"] != "/accounts/two" || len(agent.Env) != 1, "claude = %+v", agent)
	testassert.False(t, slices.ContainsFunc(app.Agents, func(a remote.AgentScan) bool { return a.Name == "codex" }), "an agent without an executable was scanned: %+v", app.Agents)
	testassert.True(t, slices.Contains(app.Launchers, "tmux-session"), "launchers = %v", app.Launchers)
	for _, name := range []string{"tmux", "foreground", "console", "dsh", "herdr", "herdr-core", "luvus"} {
		testassert.False(t, slices.Contains(app.Launchers, name), "launcher %s needs a terminal but was recorded: %v", name, app.Launchers)
	}
	// The snapshot records the set values of every agent definition, also of grok, which does
	// not resolve, and nothing else of the environment.
	if want := map[string]string{"CLAUDE_CONFIG_DIR": "/accounts/two", "GROK_HOME": "/accounts/grok"}; !maps.Equal(scan.Env, want) {
		t.Fatalf("env snapshot = %v, want %v", scan.Env, want)
	}
	record, err := remote.ReadHostRecord(clientHome)
	testassert.False(t, err != nil || record.Scan == nil || record.Scan.Path != path || !maps.Equal(record.Scan.Env, scan.Env), "scan not stored: %+v %v", record.Scan, err)
}

// A host without registrations writes no host.json.
func TestScanHostWithoutProjectsWritesNothing(t *testing.T) {
	clientHome := t.TempDir()
	scan, problems, err := scanHost(clientHome, time.Now(), processScanEnvironment())
	testassert.False(t, err != nil || len(scan.Projects) != 0 || len(problems) != 0, "scan = %+v %v %v", scan, problems, err)
	if _, err := os.Stat(filepath.Join(clientHome, remote.HostRecordName)); !os.IsNotExist(err) {
		t.Fatalf("host.json written: %v", err)
	}
}

// doctor registers a bound checkout that has no registration, and leaves a
// registration of another directory as it is.
func TestDoctorRegistersABoundCheckoutOnlyWhenMissing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	repo := filepath.Join(t.TempDir(), "app")
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	testassert.NoErr(t, os.WriteFile(filepath.Join(repo, config.OverlayFilename), []byte(`{"server":{"url":"http://hosts:7878"},"project":{"name":"app"}}`), 0o644))
	t.Chdir(repo)
	cfg, err := config.Load(true)
	testassert.NoErr(t, err)
	clientHome, _ := remote.Home()
	root := remote.ProjectDir(repo)

	elsewhere := t.TempDir()
	testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(clientHome, "http://hosts:7878", "app", elsewhere, time.Now())))
	testassert.True(t, registerBoundCheckout(clientHome, cfg), "a registration elsewhere is not a failure")
	record, _ := remote.ReadHostRecord(clientHome)
	if reg, _ := record.Registration("http://hosts:7878", "app"); reg.Root != elsewhere {
		t.Fatalf("doctor replaced the registration: %+v", reg)
	}
	testassert.NoErr(t, os.Remove(filepath.Join(clientHome, remote.HostRecordName)))
	testassert.True(t, registerBoundCheckout(clientHome, cfg), "registration failed")
	record, _ = remote.ReadHostRecord(clientHome)
	if reg, ok := record.Registration("http://hosts:7878", "app"); !ok || reg.Root != root {
		t.Fatalf("registration = %+v %v", reg, ok)
	}
}

// An Options save scans the registered projects again.
func TestOptionsSaveScansTheHostAgain(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	installtest.IsolateAgentConfigEnv(t)
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Chdir(t.TempDir())
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	repo := filepath.Join(t.TempDir(), "app")
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	clientHome, _ := remote.Home()
	testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(clientHome, "http://hosts:7878", "app", repo, time.Now())))
	session, err := NewSessionForTest(cfg)
	testassert.NoErr(t, err)
	session.SetTUIField("theme", "dark")
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	record, err := remote.ReadHostRecord(clientHome)
	testassert.False(t, err != nil || record.Scan == nil || len(record.Scan.Projects) != 1 || record.Scan.Projects[0].Project != "app", "no scan after the save: %+v %v", record.Scan, err)
}
