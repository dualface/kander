//go:build unix

package menu

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/testassert"
)

func runDoctorJSON(t *testing.T) (int, string, string) {
	t.Helper()
	preserveBoundLanguage(t)
	return commandtest.Capture(func() int { return commandtest.Run(NewDoctorCommand(), "--json") })
}

// modifiedRulesFixture installs the embedded rules into the temp home through one doctor run,
// then rewrites one file so the next inspection reports it modified.
func modifiedRulesFixture(t *testing.T, h *harness) (paths config.InstallPaths, file string) {
	t.Helper()
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	CaptureReport(func() { printDoctorWithTools(TerminalTools{}, false) })
	paths, err := config.CurrentInstallPaths()
	testassert.NoErr(t, err)
	file = filepath.Join(paths.RulesDir, "KANDER-CODE-RULES.md")
	testassert.NoErr(t, os.WriteFile(file, []byte("edited locally\n"), 0o644))
	return paths, file
}

func ruleBackups(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	testassert.NoErr(t, err)
	var backups []string
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".backup-") {
			backups = append(backups, entry.Name())
		}
	}
	return backups
}

// A locally modified rule file is no longer something doctor --json refuses over: the real
// confirmation check gives the same answer with and without it, and the run backs the file up and
// replaces it. Only the probed terminal tools are fixed (tmux available) and the PATH inventory
// holds one kander, so no other question applies.
func TestDoctorJSONBacksUpAModifiedRuleFileWithoutRefusing(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	stubKanderInventory(t, []install.PathKanderBinary{{Path: "/usr/local/bin/kander", Version: "dev"}})
	tools := TerminalTools{Tmux: TerminalTool{Path: "/usr/bin/tmux"}}
	CaptureReport(func() { printDoctorWithTools(tools, false) })
	paths, err := config.CurrentInstallPaths()
	testassert.NoErr(t, err)
	clean := doctorConfirmations(tools, pathKanderBinaries())
	file := filepath.Join(paths.RulesDir, "KANDER-CODE-RULES.md")
	testassert.NoErr(t, os.WriteFile(file, []byte("edited locally\n"), 0o644))
	modified := doctorConfirmations(tools, pathKanderBinaries())
	testassert.True(t, slices.Equal(clean, modified), "a modified rule file changes the confirmations: %v -> %v", clean, modified)
	testassert.Eq(t, len(modified), 0, "the fixture still has questions: %v", modified)
	old := confirmationsOf
	confirmationsOf = func(_ TerminalTools, binaries []install.PathKanderBinary) []string {
		return doctorConfirmations(tools, binaries)
	}
	t.Cleanup(func() { confirmationsOf = old })
	code, stdout, stderr := runDoctorJSON(t)
	testassert.False(t, code == 2 || strings.Contains(stderr, command.CodeInteractive), "doctor --json refused: code=%d stderr=%q", code, stderr)
	backups := ruleBackups(t, paths.RulesDir)
	testassert.Eq(t, len(backups), 1, "backups=%v", backups)
	if data, err := os.ReadFile(filepath.Join(paths.RulesDir, backups[0])); err != nil || string(data) != "edited locally\n" {
		t.Fatalf("backup=%q %v", data, err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) == "edited locally\n" {
		t.Fatalf("the modified rule file was not replaced: %q %v", data, err)
	}
	var result struct {
		Files []FileRecord `json:"files"`
	}
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &result))
	found := false
	for _, f := range result.Files {
		found = found || (f.Op == FileCreate && strings.HasSuffix(f.Path, backups[0]))
	}
	testassert.True(t, found, "files misses the backup: %+v", result.Files)
}

// With nothing to ask, doctor --json still repairs and reports as before.
func TestDoctorJSONRunsWhenNothingNeedsAConfirmation(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	old := confirmationsOf
	confirmationsOf = func(TerminalTools, []install.PathKanderBinary) []string { return nil }
	t.Cleanup(func() { confirmationsOf = old })
	code, stdout, stderr := runDoctorJSON(t)
	testassert.False(t, (code != 0 && code != 1) || stderr != "" || !strings.Contains(stdout, `"lines"`), "code=%d stdout=%q stderr=%q", code, stdout, stderr)
}

// Two kander executables of one version on PATH make an interactive doctor ask which to keep, so
// doctor --json refuses before it repairs.
func TestDoctorJSONRefusesBeforeAnyRepairWhenPathHoldsTwoCopies(t *testing.T) {
	h := newHarness(t)
	paths, _ := modifiedRulesFixture(t, h)
	missing := filepath.Join(paths.RulesDir, "KANDER-GIT-RULES.md")
	testassert.NoErr(t, os.Remove(missing))
	stubRunningVersion(t, "1.0.0")
	binaries := []install.PathKanderBinary{{Path: "/usr/local/bin/kander", Version: "1.0.0"}, {Path: "/opt/kander/bin/kander", Version: "1.0.0"}}
	stubKanderInventory(t, binaries)
	// The machine's agents and tools are left out: only the PATH question decides here.
	old := confirmationsOf
	confirmationsOf = func(_ TerminalTools, found []install.PathKanderBinary) []string {
		if pathCleanupOffered(found) {
			return []string{"path"}
		}
		return nil
	}
	t.Cleanup(func() { confirmationsOf = old })
	code, stdout, stderr := runDoctorJSON(t)
	testassert.False(t, code != 2 || stdout != "" || !strings.Contains(stderr, command.CodeInteractive), "code=%d stdout=%q stderr=%q", code, stdout, stderr)
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("a repair ran before the refusal: %v", err)
	}
	confirmationsOf = old
	reasons := doctorConfirmations(TerminalTools{}, binaries)
	want := config.Text("menu.doctor_confirm_path_cleanup", 2)
	found := false
	for _, reason := range reasons {
		found = found || reason == want
	}
	testassert.True(t, found, "the precheck misses the PATH cleanup question: %v", reasons)
}

// A running binary older than one on PATH gets the version diagnostic before any step: a modified
// rule file stays as it is.
func TestDoctorJSONReportsTheVersionGuardBeforeAskingAnything(t *testing.T) {
	h := newHarness(t)
	_, file := modifiedRulesFixture(t, h)
	stubRunningVersion(t, "1.0.0")
	stubKanderInventory(t, []install.PathKanderBinary{{Path: "/opt/kander/bin/kander", Version: "2.0.0"}})
	code, stdout, stderr := runDoctorJSON(t)
	testassert.False(t, code != 1 || stderr != "", "code=%d stdout=%q stderr=%q", code, stdout, stderr)
	var result struct {
		Healthy bool `json:"healthy"`
		Lines   []struct {
			Message string `json:"message"`
		} `json:"lines"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil || result.Healthy {
		t.Fatalf("stdout=%q %v", stdout, err)
	}
	text := ""
	for _, line := range result.Lines {
		text += line.Message + "\n"
	}
	testassert.False(t, !strings.Contains(text, "/opt/kander/bin/kander") || !strings.Contains(text, "2.0.0"), "the version diagnostic is missing: %s", text)
	if data, err := os.ReadFile(file); err != nil || string(data) != "edited locally\n" {
		t.Fatalf("the modified file changed: %q %v", data, err)
	}
}

// The questions about the PATH executables are decided by one set of conditions: for every
// inventory, the interactive report asks exactly when the doctor --json precheck says it would.
func TestDoctorPathQuestionsMatchTheJSONPrecheck(t *testing.T) {
	inventories := map[string][]install.PathKanderBinary{
		"one":                  {{Path: "/a/kander", Version: "1.0.0"}},
		"two plain":            {{Path: "/a/kander", Version: "1.0.0"}, {Path: "/b/kander", Version: "1.0.0"}},
		"brew only":            {{Path: "/a/kander", Version: "1.0.0", Brew: true}, {Path: "/b/kander", Version: "1.0.0", Brew: true}},
		"outdated brew":        {{Path: "/a/kander", Version: "1.0.0", Brew: true}, {Path: "/b/kander", Version: "2.0.0"}},
		"plain and brew equal": {{Path: "/a/kander", Version: "1.0.0", Brew: true}, {Path: "/b/kander", Version: "1.0.0"}},
	}
	for name, binaries := range inventories {
		asked := false
		old := askKanderChoice
		askKanderChoice = func(string, []choice, string) (string, error) {
			asked = true
			return "", nil
		}
		CaptureReport(func() { reportPathKanders(true, binaries) })
		askKanderChoice = old
		if want := brewKanderOutdated(binaries) || pathCleanupOffered(binaries); asked != want {
			t.Fatalf("%s: the interactive report asked=%v, the precheck says %v", name, asked, want)
		}
	}
}

// An interactive doctor backs up and replaces a modified rule file without asking about it.
func TestInteractiveDoctorReplacesAModifiedRuleWithoutAsking(t *testing.T) {
	h := newHarness(t)
	paths, file := modifiedRulesFixture(t, h)
	oldAgent, oldKander := askDoctorAgentChoice, askKanderChoice
	ask := func(prompt string, _ []choice, def string) (string, error) {
		testassert.False(t, strings.Contains(prompt, "KANDER-") || strings.Contains(strings.ToLower(prompt), "rule"), "doctor asked about the rules: %q", prompt)
		return def, nil
	}
	askDoctorAgentChoice, askKanderChoice = ask, ask
	t.Cleanup(func() { askDoctorAgentChoice, askKanderChoice = oldAgent, oldKander })
	CaptureReport(func() { printDoctorWithTools(TerminalTools{}, true) })
	if backups := ruleBackups(t, paths.RulesDir); len(backups) != 1 {
		t.Fatalf("backups=%v", backups)
	}
	if data, _ := os.ReadFile(file); string(data) == "edited locally\n" {
		t.Fatal("the modified rule file was not replaced")
	}
}

// The doctor report of the TUI options panel is laid out in the doctor sections.
func TestDoctorReportOfTheOptionsPanelHasTheSections(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	lines, _ := collectDoctorReport(TerminalTools{})
	text := reportText(lines)
	testassert.False(t, resultStart(strings.Split(text, "\n")) < 0, "no result:\n%s", text)
	for _, key := range []string{"setup.section_files", "setup.section_environment", "setup.section_agents"} {
		testassert.Contains(t, text, config.Text(key), "missing %s:\n%s", key, text)
	}
}

// doctor --json carries the environment comparison as lines only: the result keeps its fields.
// A doctor in a terminal records the interactive snapshot after its steps.
func TestDoctorJSONComparisonIsLinesOnly(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	client := filepath.Join(t.TempDir(), "client")
	t.Setenv("KANDER_CLIENT_HOME", client)
	interactiveTerminal(t)
	old := confirmationsOf
	confirmationsOf = func(TerminalTools, []install.PathKanderBinary) []string { return nil }
	t.Cleanup(func() { confirmationsOf = old })
	_, stdout, _ := runDoctorJSON(t)
	var result map[string]json.RawMessage
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("%v: %s", err, stdout)
	}
	keys := slices.Sorted(maps.Keys(result))
	testassert.True(t, slices.Equal(keys, []string{"files", "healthy", "lines"}), "result fields %v", keys)
	if !strings.Contains(string(result["lines"]), "environment comparison") {
		t.Fatalf("no comparison line: %s", result["lines"])
	}
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(client, "interactive-env.json"))), "doctor in a terminal recorded no snapshot")
}

// A doctor that only reads (another binary beside a Homebrew kander) records no snapshot.
func TestReadOnlyDoctorRecordsNoSnapshot(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	client := filepath.Join(t.TempDir(), "client")
	t.Setenv("KANDER_CLIENT_HOME", client)
	interactiveTerminal(t)
	var steps SetupResult
	CaptureReport(func() { doctorChecks(doctorRun{Source: SetupDoctor, ReadOnly: true}, &steps) })
	if _, err := os.Stat(filepath.Join(client, "interactive-env.json")); !os.IsNotExist(err) {
		t.Fatalf("a read-only doctor recorded a snapshot: %v", err)
	}
}

func readDoctorConfig(t *testing.T, h *harness) *config.Config {
	t.Helper()
	data, err := os.ReadFile(h.configPath)
	testassert.NoErr(t, err)
	cfg, err := config.ValidateJSON(data)
	testassert.NoErr(t, err)
	return cfg
}

func TestDoctorCreatesAndRepairsConfig(t *testing.T) {
	for _, original := range []string{"", "broken JSON", `{"schema_version":1,"language":"en","kanban_agent":"grok"}`, `{"language":"cn"}`, `{}`} {
		t.Run(original, func(t *testing.T) {
			h := newHarness(t)
			h.fakeCommand("claude", "")
			if original != "" {
				testassert.NoErr(t, os.MkdirAll(filepath.Dir(h.configPath), 0o755))
				testassert.NoErr(t, os.WriteFile(h.configPath, []byte(original), 0o644))
			}
			code, _, out := h.run("doctor")
			testassert.Eq(t, code, 0, "doctor=%d %s", code, out)
			// The file changes name the configuration: created, or updated by the repair.
			feedback := "update  " + tildeIn(h, h.configPath)
			language := "en"
			if original == `{"language":"cn"}` {
				language = "cn"
			}
			if original == "" {
				feedback = "create  " + tildeIn(h, h.configPath)
			}
			testassert.Contains(t, out, feedback, "missing config save feedback %q: %s", feedback, out)
			cfg := readDoctorConfig(t, h)
			testassert.Eq(t, cfg.Language, language, "language=%s want %s", cfg.Language, language)
			code, _, out = h.run("doctor")
			testassert.False(t, code != 0 || strings.Contains(out, "update  "+tildeIn(h, h.configPath)) || strings.Contains(out, "create  "+tildeIn(h, h.configPath)), "a converged config was written again: doctor=%d %s", code, out)
			testassert.False(t, cfg.KanbanAgent != "claude" || cfg.KanbanAgents["frontier"] != "claude" || cfg.KanbanAgents["hard"] != "claude" || cfg.KanbanAgents["standard"] != "claude" || cfg.KanbanAgents["routine"] != "claude" || cfg.Launcher != "foreground" || !cfg.WelcomeComplete, "unusable result: %+v", cfg)
			for _, role := range config.ReviewRoles {
				for _, scale := range config.TaskScales {
					testassert.Eq(t, cfg.Reviewers[scale][role], "claude", "role %s scale %s not repaired: %+v", role, scale, cfg)
				}
				roleEntry := cfg.Models.ReviewRoles[role]
				wantModel := cfg.Models.Review["claude"]["model"]
				testassert.False(t, roleEntry["large_model"] != wantModel && roleEntry["model"] != wantModel, "role %s model not repaired: %+v", role, roleEntry)
			}
			backups, err := filepath.Glob(h.configPath + ".bak.*")
			testassert.NoErr(t, err)
			testassert.False(t, original == "" && len(backups) != 0, "new config should not have an original backup")
			if original != "" {
				testassert.Eq(t, len(backups), 1, "backups=%v", backups)
				data, err := os.ReadFile(backups[0])
				testassert.False(t, err != nil || !bytes.Equal(data, []byte(original)), "backup lost original: %v", err)
			}
		})
	}
}

func TestDoctorRepairsUnavailableLaunchers(t *testing.T) {
	for _, tc := range []struct {
		launcher    string
		tmux, herdr bool
		want        string
	}{
		{"tmux", false, false, "foreground"},
		{"tmux-session", false, false, "foreground"},
		{"auto", false, false, "foreground"},
		{"herdr", true, false, "tmux-session"},
		{"console", true, false, "auto"},
		{"tmux", false, true, "herdr"},
	} {
		t.Run(tc.launcher+"-"+tc.want, func(t *testing.T) {
			h := newHarness(t)
			h.installFake(tc.tmux)
			if tc.herdr {
				h.fakeCommand("herdr", "")
			}
			h.writeConfig(defaultPayload(map[string]any{"launcher": tc.launcher}))
			code, _, out := h.run("doctor")
			testassert.Eq(t, code, 0, "%d %s", code, out)
			if cfg := readDoctorConfig(t, h); cfg.Launcher != tc.want {
				t.Fatalf("launcher=%s want %s", cfg.Launcher, tc.want)
			}
		})
	}
}

func TestDoctorWindowsLauncherKeepsHerdrWhenInstalled(t *testing.T) {
	previous := windowsOS
	windowsOS = true
	t.Cleanup(func() { windowsOS = previous })
	cfg := config.DefaultConfig()
	cfg.Launcher = "herdr"
	agents := map[string]agentState{"codex": {Path: "codex.exe", Version: "1", Review: true}}
	repairConfiguredTools(cfg, cfg, agents, TerminalTools{Herdr: TerminalTool{Path: "herdr.exe"}}, toolRepairDecisions{chatExplicit: true}, nil)
	testassert.Eq(t, cfg.Launcher, "herdr", "launcher=%s", cfg.Launcher)
}

func TestDoctorWindowsLauncherFallbackWithoutHerdr(t *testing.T) {
	previous := windowsOS
	windowsOS = true
	t.Cleanup(func() { windowsOS = previous })
	cfg := config.DefaultConfig()
	cfg.Launcher = "herdr"
	agents := map[string]agentState{"codex": {Path: "codex.exe", Version: "1", Review: true}}
	repairConfiguredTools(cfg, cfg, agents, TerminalTools{}, toolRepairDecisions{chatExplicit: true}, nil)
	testassert.Eq(t, cfg.Launcher, "console", "launcher=%s", cfg.Launcher)
}

func TestDoctorRepairWritesExtendedLaunchTimeoutsOff(t *testing.T) {
	h := newHarness(t)
	h.fakeCommand("claude", "")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(h.configPath), 0o755))
	testassert.NoErr(t, os.WriteFile(h.configPath, []byte(`{}`), 0o644))
	if code, _, out := h.run("doctor"); code != 0 {
		t.Fatalf("doctor=%d %s", code, out)
	}
	data, err := os.ReadFile(h.configPath)
	testassert.NoErr(t, err)
	var raw map[string]any
	testassert.NoErr(t, json.Unmarshal(data, &raw))
	if value, ok := raw["extended_launch_timeouts"]; !ok || value != false {
		t.Fatalf("extended_launch_timeouts=%v present=%v", value, ok)
	}
}

// tildeIn writes path below the harness home as the report does.
func tildeIn(h *harness, path string) string {
	if rel, err := filepath.Rel(h.home, path); err == nil && !strings.HasPrefix(rel, "..") {
		return "~/" + filepath.ToSlash(rel)
	}
	return path
}

// The doctor file changes must name every rule file the install steps wrote from the embedded
// copy, and list none once the installed set converges. The config pins language=en so the asserted
// text does not depend on the environment locale.
func TestDoctorReportsRewrittenRuleFiles(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	// The first doctor run installs the embedded rules and reports every write.
	code, _, out := h.run("doctor")
	testassert.Eq(t, code, 0, "doctor=%d %s", code, out)
	testassert.Contains(t, out, "create  KANDER-AGENTS.md", "missing rewrite report: %s", out)
	// A converged install reports nothing and rewrites nothing.
	code, _, out = h.run("doctor")
	testassert.Eq(t, code, 0, "doctor=%d %s", code, out)
	testassert.False(t, strings.Contains(out, "create  KANDER-") || strings.Contains(out, "update  KANDER-"), "unexpected rewrite report on converged rules: %s", out)
	// A deleted rule file is restored and reported by name.
	removed := filepath.Join(h.home, ".agents", "kander", "KANDER-CODE-RULES.md")
	testassert.NoErr(t, os.Remove(removed))
	code, _, out = h.run("doctor")
	testassert.Eq(t, code, 0, "doctor=%d %s", code, out)
	testassert.Contains(t, out, "create  KANDER-CODE-RULES.md", "missing rewrite report for restored file: %s", out)
	testassert.NotContains(t, out, "rule file is missing", "restored file still reported missing: %s", out)
}

// Doctor repair extracts and restores leader documents inside ~/.agents/kander/leader/
// and never writes into ~/.agents/skills/ or ~/.claude/skills/.
func TestDoctorRestoresLeaderDocsInRulesRootAndNeverWritesAgentSkillDirs(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	testassert.NoErr(t, os.MkdirAll(filepath.Join(h.home, ".claude"), 0o755))
	if code, _, out := h.run("doctor"); code != 0 {
		t.Fatalf("doctor=%d %s", code, out)
	}
	leader := filepath.Join(h.home, ".agents", "kander", "leader", "leader.md")
	handover := filepath.Join(h.home, ".agents", "kander", "leader", "references", "handover.md")
	for _, file := range []string{leader, handover} {
		testassert.NoErr(t, testassert.ErrOf(os.Stat(file)), "doctor did not extract %s", file)
	}
	for _, forbidden := range []string{
		filepath.Join(h.home, ".agents", "skills"),
		filepath.Join(h.home, ".claude", "skills"),
	} {
		if _, err := os.Lstat(forbidden); !os.IsNotExist(err) {
			t.Fatalf("doctor created retired skill dir %s: %v", forbidden, err)
		}
	}
	want, err := os.ReadFile(handover)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.Remove(handover))
	if code, _, out := h.run("doctor"); code != 0 {
		t.Fatalf("doctor=%d %s", code, out)
	}
	if got, err := os.ReadFile(handover); err != nil || string(got) != string(want) {
		t.Fatalf("doctor did not restore %s: %v", handover, err)
	}
}

func TestDoctorNeverWritesThroughLinkedClaudeSkills(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	linked := filepath.Join(h.home, ".claude", "skills")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(linked), 0o755))
	target := t.TempDir()
	testassert.NoErr(t, os.Symlink(target, linked))
	code, _, out := h.run("doctor")
	testassert.Eq(t, code, 0, "doctor=%d: %s", code, out)
	if entries, err := os.ReadDir(target); err != nil || len(entries) != 0 {
		t.Fatalf("doctor wrote through the linked parent: %v, %v", entries, err)
	}
}

// The doctor repair path must keep a valid server binding in the scope file and
// leave the project overlay file untouched.
func TestRepairDoctorConfigKeepsServerBinding(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	testassert.NoErr(t, os.MkdirAll(home, 0o755))
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	scopePath := filepath.Join(root, "scope", "config.json")
	t.Setenv(config.EnvConfig, scopePath)

	// The tool repair has work to do (codex is not usable), so the scope file is rewritten.
	payload := defaultPayload(map[string]any{
		"kanban_agent": "codex",
		"language":     "en",
		"server":       map[string]any{"url": "http://127.0.0.1:7979"},
		"project":      map[string]any{"name": "demo"},
	})
	h := &harness{t: t, configPath: scopePath}
	h.writeConfig(payload)

	project := filepath.Join(root, "project")
	initGitDir(t, project)
	overlayPath, overlayBytes := writeOverlayFile(t, project, map[string]any{"launcher": "foreground"})
	t.Chdir(project)

	repaired, ok := repairDoctorConfig(usableAgentsFixture(), TerminalTools{}, false)
	testassert.False(t, !ok || repaired == nil, "repair failed")
	saved, err := config.LoadScope(false)
	testassert.NoErr(t, err)
	testassert.Eq(t, saved.KanbanAgent, "claude", "the repair did not rewrite the scope file: %+v", saved)
	testassert.False(t, saved.Server.URL != "http://127.0.0.1:7979" || saved.Project.Name != "demo", "scope file lost the server binding: %+v %+v", saved.Server, saved.Project)
	if after, err := os.ReadFile(overlayPath); err != nil || !bytes.Equal(after, overlayBytes) {
		t.Fatalf("overlay file changed: %s %v", after, err)
	}
}

// doctorInRepo runs a direct doctor from a fresh Git checkout, optionally with a project
// overlay that does not load, and returns what it showed while it ran.
func doctorInRepo(t *testing.T, overlay string) (doctorOutcome, []ReportLine) {
	t.Helper()
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	repo := filepath.Join(h.root, "repo")
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if overlay != "" {
		testassert.NoErr(t, os.WriteFile(filepath.Join(repo, ".kander-config.json"), []byte(overlay), 0o644))
	}
	t.Chdir(repo)
	useEnglish(t)
	shown := &recordReport{}
	outcome := runDoctor(directDoctorRun(TerminalTools{}, pathKanderBinaries(), false), reportStyle{}, shown.show)
	testassert.True(t, slices.Equal(shown.lines, outcome.Report), "the shown lines differ from the report")
	return outcome, shown.lines
}

// A whole doctor run shows every section title at most once, in report order.
func TestDoctorRunShowsEachSectionOnce(t *testing.T) {
	_, shown := doctorInRepo(t, "")
	assertSectionsOnceInOrder(t, shown)
	for _, key := range []string{"setup.section_services", "setup.section_environment", "setup.section_agents", "setup.section_files"} {
		if !slices.Contains(sectionTitles(shown), key) {
			t.Fatalf("no %s:\n%s", key, reportText(shown))
		}
	}
}

// When the configuration does not load after the install steps, doctor still shows the
// environment and the agents once each, warns twice as before, and skips the checks that
// need the configuration.
func TestDoctorRunWithAConfigurationThatDoesNotLoad(t *testing.T) {
	outcome, shown := doctorInRepo(t, "{broken")
	testassert.False(t, outcome.Healthy, "doctor is healthy with a configuration that does not load")
	assertSectionsOnceInOrder(t, shown)
	if !slices.Contains(sectionTitles(shown), "setup.section_agents") {
		t.Fatalf("the agents are missing:\n%s", reportText(shown))
	}
	warnings := 0
	for _, line := range outcome.Checks {
		if line.Level == LevelWarning && strings.Contains(line.Text, ".kander-config.json") {
			warnings++
		}
		testassert.False(t, strings.HasPrefix(line.Text, config.Text("setup.config_label")), "doctor checked the configuration file it could not load: %q", line.Text)
	}
	if warnings != 2 {
		t.Fatalf("%d load warnings:\n%s", warnings, reportText(outcome.Checks))
	}
}
