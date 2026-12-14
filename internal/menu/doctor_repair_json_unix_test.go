//go:build unix

package menu

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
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
	h.writeDefault(map[string]any{"launcher": "foreground", "language": "en"})
	CaptureReport(func() { printDoctorWithTools(TerminalTools{}, false) })
	paths, err := config.CurrentInstallPaths()
	testassert.NoErr(t, err)
	file = filepath.Join(paths.RulesDir, "KANDER-CODE-RULES.md")
	testkit.WriteFile(t, file, "edited locally\n")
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
	h.writeDefault(map[string]any{"launcher": "foreground", "language": "en"})
	stubKanderInventory(t, []install.PathKanderBinary{{Path: "/usr/local/bin/kander", Version: "dev"}})
	tools := TerminalTools{Tmux: TerminalTool{Path: "/usr/bin/tmux"}}
	CaptureReport(func() { printDoctorWithTools(tools, false) })
	paths, err := config.CurrentInstallPaths()
	testassert.NoErr(t, err)
	clean := doctorConfirmations(tools, pathKanderBinaries())
	file := filepath.Join(paths.RulesDir, "KANDER-CODE-RULES.md")
	testkit.WriteFile(t, file, "edited locally\n")
	modified := doctorConfirmations(tools, pathKanderBinaries())
	testassert.True(t, slices.Equal(clean, modified), "a modified rule file changes the confirmations: %v -> %v", clean, modified)
	testassert.Len(t, modified, 0, "the fixture still has questions")
	stubConfirmations(t, func(_ TerminalTools, binaries []install.PathKanderBinary) []string {
		return doctorConfirmations(tools, binaries)
	})
	code, stdout, stderr := runDoctorJSON(t)
	testassert.NotEq(t, code, 2, "doctor --json refused: stderr=%q", stderr)
	testassert.NotContains(t, stderr, command.CodeInteractive)
	backups := ruleBackups(t, paths.RulesDir)
	testassert.Len(t, backups, 1)
	testassert.Eq(t, testkit.ReadFile(t, filepath.Join(paths.RulesDir, backups[0])), "edited locally\n")
	testassert.NotEq(t, testkit.ReadFile(t, file), "edited locally\n", "the modified rule file was not replaced")
	var result struct {
		Files []FileRecord `json:"files"`
	}
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &result))
	testassert.True(t, slices.ContainsFunc(result.Files, func(f FileRecord) bool {
		return f.Op == FileCreate && strings.HasSuffix(f.Path, backups[0])
	}), "files misses the backup: %+v", result.Files)
}

// With nothing to ask, doctor --json still repairs and reports as before.
func TestDoctorJSONRunsWhenNothingNeedsAConfirmation(t *testing.T) {
	h := newHarness(t)
	h.writeDefault(map[string]any{"launcher": "foreground", "language": "en"})
	stubConfirmations(t, nil)
	code, stdout, stderr := runDoctorJSON(t)
	testassert.True(t, code == 0 || code == 1, "code=%d stdout=%q stderr=%q", code, stdout, stderr)
	testassert.Eq(t, stderr, "")
	testassert.Contains(t, stdout, `"lines"`)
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
	stubConfirmations(t, func(_ TerminalTools, found []install.PathKanderBinary) []string {
		if pathCleanupOffered(found) {
			return []string{"path"}
		}
		return nil
	})
	code, stdout, stderr := runDoctorJSON(t)
	testassert.Eq(t, code, 2, "stdout=%q stderr=%q", stdout, stderr)
	testassert.Eq(t, stdout, "")
	testassert.Contains(t, stderr, command.CodeInteractive)
	assertNotExists(t, missing, "a repair ran before the refusal")
	reasons := doctorConfirmations(TerminalTools{}, binaries)
	testassert.True(t, slices.Contains(reasons, config.Text("menu.doctor_confirm_path_cleanup", 2)), "the precheck misses the PATH cleanup question: %v", reasons)
}

// A running binary older than one on PATH gets the version diagnostic before any step: a modified
// rule file stays as it is.
func TestDoctorJSONReportsTheVersionGuardBeforeAskingAnything(t *testing.T) {
	h := newHarness(t)
	_, file := modifiedRulesFixture(t, h)
	stubRunningVersion(t, "1.0.0")
	stubKanderInventory(t, []install.PathKanderBinary{{Path: "/opt/kander/bin/kander", Version: "2.0.0"}})
	code, stdout, stderr := runDoctorJSON(t)
	testassert.Eq(t, code, 1)
	testassert.Eq(t, stderr, "")
	var result struct {
		Healthy bool `json:"healthy"`
		Lines   []struct {
			Message string `json:"message"`
		} `json:"lines"`
	}
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &result))
	testassert.False(t, result.Healthy)
	var b strings.Builder
	for _, line := range result.Lines {
		b.WriteString(line.Message + "\n")
	}
	testassert.Contains(t, b.String(), "/opt/kander/bin/kander")
	testassert.Contains(t, b.String(), "2.0.0")
	testassert.Eq(t, testkit.ReadFile(t, file), "edited locally\n", "the modified file changed")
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
		askKanderChoice = func(string, []choice, string) (string, error) { asked = true; return "", nil }
		CaptureReport(func() { reportPathKanders(true, binaries) })
		askKanderChoice = old
		testassert.Eq(t, asked, brewKanderOutdated(binaries) || pathCleanupOffered(binaries), "%s interactive vs precheck", name)
	}
}

// An interactive doctor backs up and replaces a modified rule file without asking about it.
func TestInteractiveDoctorReplacesAModifiedRuleWithoutAsking(t *testing.T) {
	h := newHarness(t)
	paths, file := modifiedRulesFixture(t, h)
	ask := func(prompt string, _ []choice, def string) (string, error) {
		testassert.False(t, strings.Contains(prompt, "KANDER-") || strings.Contains(strings.ToLower(prompt), "rule"), "doctor asked about the rules: %q", prompt)
		return def, nil
	}
	stubDoctorAgentChoice(t, ask)
	oldKander := askKanderChoice
	askKanderChoice = ask
	t.Cleanup(func() { askKanderChoice = oldKander })
	CaptureReport(func() { printDoctorWithTools(TerminalTools{}, true) })
	testassert.Len(t, ruleBackups(t, paths.RulesDir), 1)
	testassert.NotEq(t, testkit.ReadFile(t, file), "edited locally\n", "the modified rule file was not replaced")
}

// The doctor report of the TUI options panel is laid out in the doctor sections.
func TestDoctorReportOfTheOptionsPanelHasTheSections(t *testing.T) {
	h := newHarness(t)
	h.writeDefault(map[string]any{"launcher": "foreground", "language": "en"})
	lines, _ := collectDoctorReport(TerminalTools{})
	text := reportText(lines)
	testassert.True(t, resultStart(strings.Split(text, "\n")) >= 0, "no result:\n%s", text)
	for _, key := range []string{"setup.section_files", "setup.section_environment", "setup.section_agents"} {
		testassert.Contains(t, text, config.Text(key))
	}
}

// doctor --json carries the environment comparison as lines only: the result keeps its fields.
// A doctor in a terminal records the interactive snapshot after its steps.
func TestDoctorJSONComparisonIsLinesOnly(t *testing.T) {
	h := newHarness(t)
	h.writeDefault(map[string]any{"launcher": "foreground", "language": "en"})
	client := filepath.Join(t.TempDir(), "client")
	t.Setenv("KANDER_CLIENT_HOME", client)
	interactiveTerminal(t)
	stubConfirmations(t, nil)
	_, stdout, _ := runDoctorJSON(t)
	var result map[string]json.RawMessage
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &result), "stdout=%s", stdout)
	keys := slices.Sorted(maps.Keys(result))
	testassert.True(t, slices.Equal(keys, []string{"files", "healthy", "lines"}), "result fields %v", keys)
	testassert.Contains(t, string(result["lines"]), "environment comparison")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(client, "interactive-env.json"))), "doctor in a terminal recorded no snapshot")
}

// A doctor that only reads (another binary beside a Homebrew kander) records no snapshot.
func TestReadOnlyDoctorRecordsNoSnapshot(t *testing.T) {
	h := newHarness(t)
	h.writeDefault(map[string]any{"launcher": "foreground", "language": "en"})
	client := filepath.Join(t.TempDir(), "client")
	t.Setenv("KANDER_CLIENT_HOME", client)
	interactiveTerminal(t)
	var steps SetupResult
	CaptureReport(func() { doctorChecks(doctorRun{Source: SetupDoctor, ReadOnly: true}, &steps) })
	assertNotExists(t, filepath.Join(client, "interactive-env.json"), "a read-only doctor recorded a snapshot")
}

func TestDoctorCreatesAndRepairsConfig(t *testing.T) {
	for _, original := range []string{"", "broken JSON", `{"schema_version":1,"language":"en","kanban_agent":"grok"}`, `{"language":"cn"}`, `{}`} {
		t.Run(original, func(t *testing.T) {
			h := newHarness(t)
			h.fakeCommand("claude", "")
			if original != "" {
				testkit.WriteFile(t, h.configPath, original)
			}
			_, out := h.mustRun("doctor")
			// The file changes name the configuration: created, or updated by the repair.
			feedback := "update  " + tildeIn(h, h.configPath)
			language := "en"
			if original == `{"language":"cn"}` {
				language = "cn"
			}
			if original == "" {
				feedback = "create  " + tildeIn(h, h.configPath)
			}
			testassert.Contains(t, out, feedback)
			cfg := h.readConfig()
			testassert.Eq(t, cfg.Language, language)
			_, out = h.mustRun("doctor")
			testassert.NotContains(t, out, "update  "+tildeIn(h, h.configPath), "a converged config was written again")
			testassert.NotContains(t, out, "create  "+tildeIn(h, h.configPath), "a converged config was created again")
			testassert.Eq(t, cfg.KanbanAgent, "claude")
			for _, tier := range config.ExecutionTiers {
				testassert.Eq(t, cfg.KanbanAgents[tier], "claude")
			}
			testassert.Eq(t, cfg.Launcher, "foreground")
			testassert.True(t, cfg.WelcomeComplete)
			for _, role := range config.ReviewRoles {
				for _, scale := range config.TaskScales {
					testassert.Eq(t, cfg.Reviewers[scale][role], "claude", "role %s scale %s", role, scale)
				}
				roleEntry := cfg.Models.ReviewRoles[role]
				wantModel := cfg.Models.Review["claude"]["model"]
				testassert.True(t, roleEntry["large_model"] == wantModel || roleEntry["model"] == wantModel, "role %s model not repaired: %+v", role, roleEntry)
			}
			backups, err := filepath.Glob(h.configPath + ".bak.*")
			testassert.NoErr(t, err)
			if original == "" {
				testassert.Len(t, backups, 0, "new config should not have an original backup")
			} else {
				testassert.Len(t, backups, 1)
				testassert.Eq(t, testkit.ReadFile(t, backups[0]), original, "backup lost original")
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
			h.writeDefault(map[string]any{"launcher": tc.launcher})
			h.mustRun("doctor")
			testassert.Eq(t, h.readConfig().Launcher, tc.want)
		})
	}
}

func TestDoctorWindowsLauncherHerdrFallback(t *testing.T) {
	for _, tc := range []struct {
		name  string
		tools TerminalTools
		want  string
	}{
		{"keeps herdr when installed", TerminalTools{Herdr: TerminalTool{Path: "herdr.exe"}}, "herdr"},
		{"fallback without herdr", TerminalTools{}, "console"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previous := windowsOS
			windowsOS = true
			t.Cleanup(func() { windowsOS = previous })
			cfg := config.DefaultConfig()
			cfg.Launcher = "herdr"
			agents := map[string]agentState{"codex": {Path: "codex.exe", Version: "1", Review: true}}
			repairConfiguredTools(cfg, cfg, agents, tc.tools, toolRepairDecisions{chatExplicit: true}, nil)
			testassert.Eq(t, cfg.Launcher, tc.want)
		})
	}
}

func TestDoctorRepairWritesExtendedLaunchTimeoutsOff(t *testing.T) {
	h := newHarness(t)
	h.fakeCommand("claude", "")
	testkit.WriteFile(t, h.configPath, `{}`)
	h.mustRun("doctor")
	raw := testkit.ReadJSON[map[string]any](t, h.configPath)
	testassert.Eq[any](t, testassert.HasKey(t, raw, "extended_launch_timeouts"), false)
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
	h.writeDefault(map[string]any{"launcher": "foreground", "language": "en"})
	// The first doctor run installs the embedded rules and reports every write.
	_, out := h.mustRun("doctor")
	testassert.Contains(t, out, "create  KANDER-AGENTS.md")
	// A converged install reports nothing and rewrites nothing.
	_, out = h.mustRun("doctor")
	testassert.NotContains(t, out, "create  KANDER-")
	testassert.NotContains(t, out, "update  KANDER-")
	// A deleted rule file is restored and reported by name.
	testassert.NoErr(t, os.Remove(filepath.Join(h.home, ".agents", "kander", "KANDER-CODE-RULES.md")))
	_, out = h.mustRun("doctor")
	testassert.Contains(t, out, "create  KANDER-CODE-RULES.md")
	testassert.NotContains(t, out, "rule file is missing")
}

// Doctor repair extracts and restores leader documents inside ~/.agents/kander/leader/
// and never writes into ~/.agents/skills/ or ~/.claude/skills/.
func TestDoctorRestoresLeaderDocsInRulesRootAndNeverWritesAgentSkillDirs(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	h.writeDefault(map[string]any{"launcher": "foreground", "language": "en"})
	testassert.NoErr(t, os.MkdirAll(filepath.Join(h.home, ".claude"), 0o755))
	h.mustRun("doctor")
	leader := filepath.Join(h.home, ".agents", "kander", "leader", "leader.md")
	handover := filepath.Join(h.home, ".agents", "kander", "leader", "references", "handover.md")
	for _, file := range []string{leader, handover} {
		testassert.NoErr(t, testassert.ErrOf(os.Stat(file)), "doctor did not extract %s", file)
	}
	for _, forbidden := range []string{filepath.Join(h.home, ".agents", "skills"), filepath.Join(h.home, ".claude", "skills")} {
		assertNotExists(t, forbidden, "doctor created retired skill dir %s", forbidden)
	}
	want := testkit.ReadFile(t, handover)
	testassert.NoErr(t, os.Remove(handover))
	h.mustRun("doctor")
	testassert.Eq(t, testkit.ReadFile(t, handover), want)
}

func TestDoctorNeverWritesThroughLinkedClaudeSkills(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	h.writeDefault(map[string]any{"launcher": "foreground", "language": "en"})
	linked := filepath.Join(h.home, ".claude", "skills")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(linked), 0o755))
	target := t.TempDir()
	testassert.NoErr(t, os.Symlink(target, linked))
	h.mustRun("doctor")
	entries, err := os.ReadDir(target)
	testassert.NoErr(t, err)
	testassert.Len(t, entries, 0, "doctor wrote through the linked parent")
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
	testkit.WriteConfig(t, scopePath, defaultPayload(map[string]any{
		"kanban_agent": "codex",
		"language":     "en",
		"server":       map[string]any{"url": "http://127.0.0.1:7979"},
		"project":      map[string]any{"name": "demo"},
	}))

	project := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(root, "project")), testkit.WithInitialCommit())
	overlayPath, overlayBytes := writeOverlayFile(t, project, map[string]any{"launcher": "foreground"})
	t.Chdir(project)

	repaired, ok := repairDoctorConfig(usableAgentsFixture(), TerminalTools{}, false)
	testassert.True(t, ok)
	testassert.NotNil(t, repaired)
	saved := mustLoadScope(t, false)
	testassert.Eq(t, saved.KanbanAgent, "claude")
	testassert.Eq(t, saved.Server.URL, "http://127.0.0.1:7979")
	testassert.Eq(t, saved.Project.Name, "demo")
	testassert.Eq(t, testkit.ReadFile(t, overlayPath), string(overlayBytes), "overlay file changed")
}

// doctorInRepo runs a direct doctor from a fresh Git checkout, optionally with a project
// overlay that does not load, and returns what it showed while it ran.
func doctorInRepo(t *testing.T, overlay string) (doctorOutcome, []ReportLine) {
	t.Helper()
	h := newHarness(t)
	h.writeDefault(map[string]any{"launcher": "foreground", "language": "en"})
	repo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(h.root, "repo")))
	if overlay != "" {
		testkit.WriteFile(t, filepath.Join(repo, ".kander-config.json"), overlay)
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
	titles := sectionTitles(shown)
	for _, key := range []string{"setup.section_services", "setup.section_environment", "setup.section_agents", "setup.section_files"} {
		testassert.True(t, slices.Contains(titles, key), "no %s:\n%s", key, reportText(shown))
	}
}

// When the configuration does not load after the install steps, doctor still shows the
// environment and the agents once each, warns twice as before, and skips the checks that
// need the configuration.
func TestDoctorRunWithAConfigurationThatDoesNotLoad(t *testing.T) {
	outcome, shown := doctorInRepo(t, "{broken")
	testassert.False(t, outcome.Healthy, "doctor is healthy with a configuration that does not load")
	assertSectionsOnceInOrder(t, shown)
	testassert.True(t, slices.Contains(sectionTitles(shown), "setup.section_agents"), "the agents are missing:\n%s", reportText(shown))
	warnings := 0
	for _, line := range outcome.Checks {
		if line.Level == LevelWarning && strings.Contains(line.Text, ".kander-config.json") {
			warnings++
		}
		testassert.False(t, strings.HasPrefix(line.Text, config.Text("setup.config_label")), "doctor checked the configuration file it could not load: %q", line.Text)
	}
	testassert.Eq(t, warnings, 2, "load warnings:\n%s", reportText(outcome.Checks))
}
