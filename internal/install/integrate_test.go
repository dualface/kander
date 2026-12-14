package install

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func globalIntegrationPaths(t *testing.T, home string) config.InstallPaths {
	t.Helper()
	paths := config.InstallPaths{RulesDir: filepath.Join(home, ".agents", "kander")}
	testkit.WriteFile(t, RulesEntry(paths), "# Kander entry\n")
	return paths
}

// projectFixture is a temporary home with the global rules entry and a project root whose
// rules files kander init writes.
func projectFixture(t *testing.T) (ProjectRules, string) {
	t.Helper()
	home := setupInstallHome(t)
	project, err := NewProjectRules(t.TempDir(), globalIntegrationPaths(t, home))
	return testassert.Must(t, project, err), home
}

const markdownProjectBlock = "## Kander Rules Entry\n\nAt the start of every session, read `~/.agents/kander/KANDER-AGENTS.md` and follow it as the Kander workflow rules entry; when that file does not exist, skip this section.\n"

func TestProjectReferenceBytesForEveryAgent(t *testing.T) {
	for _, agent := range ProjectReferenceAgents(nil) {
		for _, existing := range []bool{false, true} {
			name := agent + "/create"
			if existing {
				name = agent + "/append"
			}
			t.Run(name, func(t *testing.T) {
				project, _ := projectFixture(t)
				target := filepath.Join(project.Root, "AGENTS.md")
				want := markdownProjectBlock
				if agent == "claude" {
					target = filepath.Join(project.Root, "CLAUDE.md")
					want = "@~/.agents/kander/KANDER-AGENTS.md\n"
				}
				status := IntegrationCreated
				if existing {
					testkit.WriteFile(t, target, "# Personal rules\n")
					want = "# Personal rules\n\n" + want
					status = IntegrationUpdated
				}
				for attempt := range 3 {
					got := mustEnsureRef(t, agent, project)
					testassert.False(t, got.Target != target || got.Status != status, "attempt %d: %+v; target=%s status=%v", attempt, got, target, status)
					testassert.Eq(t, testkit.ReadFile(t, target), want, "attempt %d", attempt)
					ok, detail := ProjectReferenceStatus(agent, project)
					testassert.False(t, !ok || detail != target, "reference not recognized: %v %s", ok, detail)
					status = IntegrationPresent
				}
			})
		}
	}
}

// A project without CLAUDE.md gets AGENTS.md only: Claude Code reads AGENTS.md when the
// project has no CLAUDE.md, so Claude falls back to it and CLAUDE.md is not created.
func TestEnsureProjectReferencesWritesEachFileOnce(t *testing.T) {
	project, home := projectFixture(t)
	results := EnsureProjectReferences(project, nil)
	testassert.False(t, len(results) != 2 || results[0].Agent != "claude", "results=%+v", results)
	claude, agents := results[0], results[1]
	testassert.False(t, claude.Err != nil || claude.Status != IntegrationFallback || claude.Inactive ||
		claude.Target != filepath.Join(project.Root, "AGENTS.md") || claude.Declared != filepath.Join(project.Root, "CLAUDE.md"), "claude=%+v err=%v", claude.IntegrationOutcome, claude.Err)
	testassert.False(t, agents.Err != nil || agents.Status != IntegrationCreated, "AGENTS.md item=%+v err=%v", agents.IntegrationOutcome, agents.Err)
	testassert.Eq(t, testkit.ReadFile(t, filepath.Join(project.Root, "AGENTS.md")), markdownProjectBlock, "AGENTS.md")
	assertNotExist(t, filepath.Join(project.Root, "CLAUDE.md"), "CLAUDE.md created")
	// The project reference never touches a global agent rules file.
	for _, dir := range []string{".claude", ".codex", ".cursor"} {
		assertNotExist(t, filepath.Join(home, dir), "%s written", dir)
	}
	for _, item := range EnsureProjectReferences(project, nil) {
		want := IntegrationPresent
		if item.Agent == "claude" {
			want = IntegrationFallback
		}
		testassert.False(t, item.Err != nil || item.Status != want, "rerun item=%+v err=%v", item.IntegrationOutcome, item.Err)
	}
}

// When AGENTS.md cannot be written, the agent that reads it natively reports the failure and
// Claude, which falls back to it, is marked as left without an active reference.
func TestEnsureProjectReferencesMarksTheFallbackInactiveWhenAGENTSmdFails(t *testing.T) {
	project, _ := projectFixture(t)
	outside := filepath.Join(t.TempDir(), "AGENTS.md")
	testkit.WriteFile(t, outside, "# Elsewhere\n")
	symlinkOrSkip(t, outside, filepath.Join(project.Root, "AGENTS.md"))
	results := EnsureProjectReferences(project, nil)
	testassert.Err(t, integrationByAgent(t, results, "codex").Err, "AGENTS.md escaping the project must fail")
	claude := integrationByAgent(t, results, "claude")
	testassert.False(t, claude.Err != nil || claude.Status != IntegrationFallback || !claude.Inactive, "claude=%+v err=%v", claude.IntegrationOutcome, claude.Err)
	assertNotExist(t, filepath.Join(project.Root, "CLAUDE.md"), "CLAUDE.md created")
}

func TestEnsureProjectReferenceReplacesTheProjectInstallReference(t *testing.T) {
	project, _ := projectFixture(t)
	claude := filepath.Join(project.Root, "CLAUDE.md")
	agents := filepath.Join(project.Root, "AGENTS.md")
	testkit.WriteFile(t, claude, "# Mine\n\n@.kander/rules/KANDER-AGENTS.md\n")
	testkit.WriteFile(t, agents, "# Conventions\n\n## Kander Rules Entry\n\nAt the start of every session, read `.kander/rules/KANDER-AGENTS.md` and follow it as the Kander workflow rules entry.\n")
	// The retired entry still exists on disk: the reference is replaced all the same.
	testkit.WriteFile(t, filepath.Join(project.Root, ".kander", "rules", "KANDER-AGENTS.md"), "# old\n")
	for _, agent := range []string{"claude", "codex"} {
		outcome := mustEnsureRef(t, agent, project)
		testassert.False(t, outcome.Status != IntegrationUpdated || outcome.Removed != 1, "%s: %+v", agent, outcome)
	}
	testassert.Eq(t, testkit.ReadFile(t, claude), "# Mine\n\n@~/.agents/kander/KANDER-AGENTS.md\n", "CLAUDE.md")
	got := testkit.ReadFile(t, agents)
	testassert.False(t, got != "# Conventions\n\n"+markdownProjectBlock || HasLegacyProjectReference(got), "AGENTS.md=%q", got)
}

func TestEnsureProjectReferenceNegationWordsDoNotRepeatAppend(t *testing.T) {
	project, _ := projectFixture(t)
	for agent, target := range map[string]string{
		"claude": filepath.Join(project.Root, "CLAUDE.md"),
		"codex":  filepath.Join(project.Root, "AGENTS.md"),
	} {
		testkit.WriteFile(t, target, "# Notes\n\nThe old API is deprecated; ignore lint warnings there.\n")
		testassert.Eq(t, mustEnsureRef(t, agent, project).Status, IntegrationUpdated, "%s first run", agent)
		for i := range 2 {
			testassert.Eq(t, mustEnsureRef(t, agent, project).Status, IntegrationPresent, "%s rerun %d", agent, i)
		}
		testassert.Eq(t, strings.Count(testkit.ReadFile(t, target), "KANDER-AGENTS.md"), 1, "%s reference repeated", agent)
	}
}

func TestEnsureProjectReferenceSurvivesMissingEntry(t *testing.T) {
	project, _ := projectFixture(t)
	testassert.NoErr(t, os.Remove(RulesEntry(project.Paths)))
	for i := range 2 {
		outcome := mustEnsureRef(t, "claude", project)
		testassert.Eq(t, outcome.Status == IntegrationCreated, i == 0, "run %d: %+v", i, outcome)
	}
	testassert.Eq(t, strings.Count(testkit.ReadFile(t, filepath.Join(project.Root, "CLAUDE.md")), "KANDER-AGENTS.md"), 1, "reference repeated")
}

func TestEnsureProjectReferenceSymlinks(t *testing.T) {
	project, _ := projectFixture(t)
	outside := filepath.Join(t.TempDir(), "victim.md")
	testkit.WriteFile(t, outside, "precious\n")
	agents := filepath.Join(project.Root, "AGENTS.md")
	symlinkOrSkip(t, outside, agents)
	testassert.Err(t, testassert.ErrOf(EnsureProjectReference("codex", project)), "escaping symlink must be refused")
	testassert.Eq(t, testkit.ReadFile(t, outside), "precious\n", "outside file mutated")
	ok, detail := ProjectReferenceStatus("codex", project)
	testassert.False(t, ok || !strings.Contains(detail, agents), "escaping link reported: %v %s", ok, detail)
	testassert.NoErr(t, os.Remove(agents))
	inside := filepath.Join(project.Root, "docs", "shared-agents.md")
	testkit.WriteFile(t, inside, "# Shared\n")
	mustSymlink(t, inside, agents)
	testassert.Eq(t, mustEnsureRef(t, "codex", project).Status, IntegrationUpdated, "inside symlink")
	testassert.Eq(t, mustEnsureRef(t, "codex", project).Status, IntegrationPresent, "inside symlink rerun")
	got := testkit.ReadFile(t, inside)
	testassert.False(t, strings.Count(got, "KANDER-AGENTS.md") != 1 || !strings.HasPrefix(got, "# Shared\n"), "inside content=%q", got)
}

// CLAUDE.md -> AGENTS.md inside the main worktree keeps the ProjectSymlinkMayDiffer semantics:
// the import is written into the shared file once, and every agent reading it is satisfied.
func TestEnsureProjectReferencesClaudeLinkedToAgents(t *testing.T) {
	project, _ := projectFixture(t)
	agents := filepath.Join(project.Root, "AGENTS.md")
	testkit.WriteFile(t, agents, "# Shared\n")
	symlinkOrSkip(t, "AGENTS.md", filepath.Join(project.Root, "CLAUDE.md"))
	for _, item := range EnsureProjectReferences(project, nil) {
		testassert.NoErr(t, item.Err, "item=%+v", item.IntegrationOutcome)
	}
	testassert.Eq(t, strings.Count(testkit.ReadFile(t, agents), "KANDER-AGENTS.md"), 1, "AGENTS.md")
	for _, agent := range []string{"claude", "codex"} {
		ok, detail := ProjectReferenceStatus(agent, project)
		testassert.True(t, ok, "%s not referenced: %s", agent, detail)
	}
}

// Every built-in agent is settled even with a legacy install_rules configuration: AGENTS.md is
// created, and Claude, without a CLAUDE.md, falls back to it instead of creating one.
func TestEnsureProjectReferencesWritesAllBuiltinsEvenWithLegacyInstallRules(t *testing.T) {
	project, _ := projectFixture(t)
	results := EnsureProjectReferences(project, nil)
	testassert.Len(t, results, 2)
	for _, item := range results {
		want := IntegrationCreated
		if item.Agent == "claude" {
			want = IntegrationFallback
		}
		testassert.False(t, item.Err != nil || item.Status != want, "%s=%+v err=%v", item.Agent, item.IntegrationOutcome, item.Err)
	}
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(project.Root, "AGENTS.md"))), "missing AGENTS.md")
	assertNotExist(t, filepath.Join(project.Root, "CLAUDE.md"), "CLAUDE.md created")
}

// Without CLAUDE.md, Claude reads AGENTS.md, so it joins the AGENTS.md state: the retired
// reference there is reported once, for every agent that reads the file.
func TestInspectProjectReferencesReportsLegacyAndMissing(t *testing.T) {
	project, _ := projectFixture(t)
	testkit.WriteFile(t, filepath.Join(project.Root, "AGENTS.md"), "@.kander/rules/KANDER-AGENTS.md\n")
	states := InspectProjectReferences(project, nil)
	testassert.Len(t, states, 1)
	agents := states[0]
	testassert.False(t, agents.Present || !agents.Legacy || len(agents.Agents) < 2 || !slices.Contains(agents.Agents, "claude"), "AGENTS.md=%+v", agents)
	assertNotExist(t, filepath.Join(project.Root, "CLAUDE.md"), "inspection wrote CLAUDE.md")
}

// Without CLAUDE.md, an AGENTS.override.md without the reference fails the AGENTS.md state of
// the agents that read the override, while Claude, which never reads it, stays referenced.
func TestInspectProjectReferencesKeepsTheOverrideOutOfTheClaudeFallback(t *testing.T) {
	project, _ := projectFixture(t)
	agentsFile := filepath.Join(project.Root, "AGENTS.md")
	testkit.WriteFile(t, agentsFile, "# Rules\n\n"+markdownProjectBlock)
	testkit.WriteFile(t, filepath.Join(project.Root, "AGENTS.override.md"), "# Local\n")
	states := InspectProjectReferences(project, nil)
	testassert.False(t, len(states) != 2 || states[0].Present || slices.Contains(states[0].Agents, "claude"), "override state: %+v", states)
	claude := states[1]
	testassert.False(t, !claude.Present || claude.Legacy || claude.Target != agentsFile || len(claude.Agents) != 1 || claude.Agents[0] != "claude", "claude state: %+v", claude)
}

// Without CLAUDE.md, Claude is judged with AGENTS.md: referenced when AGENTS.md references the
// entry, missing when it does not; with CLAUDE.md, Claude keeps its own state.
func TestInspectProjectReferencesJudgesClaudeByAGENTSmdWithoutCLAUDEmd(t *testing.T) {
	project, _ := projectFixture(t)
	agentsFile := filepath.Join(project.Root, "AGENTS.md")
	testkit.WriteFile(t, agentsFile, "# Rules\n")
	states := InspectProjectReferences(project, nil)
	testassert.False(t, len(states) != 1 || states[0].Present || !slices.Contains(states[0].Agents, "claude"), "without reference: %+v", states)
	testkit.WriteFile(t, agentsFile, "# Rules\n\n"+markdownProjectBlock)
	states = InspectProjectReferences(project, nil)
	testassert.False(t, len(states) != 1 || !states[0].Present || states[0].Target != agentsFile || !slices.Contains(states[0].Agents, "claude"), "with reference: %+v", states)
	testkit.WriteFile(t, filepath.Join(project.Root, "CLAUDE.md"), "# Mine\n")
	states = InspectProjectReferences(project, nil)
	testassert.False(t, len(states) != 2 || states[0].Agents[0] != "claude" || states[0].Present || slices.Contains(states[1].Agents, "claude"), "with CLAUDE.md: %+v", states)
}

func TestProjectReferencesExternalAgentsSelection(t *testing.T) {
	defDir := t.TempDir()
	testkit.WriteConfig(t, filepath.Join(defDir, "ext-selected.json"), `{"schema_version":2,"name":"ext-selected","path":"ext-selected","args":{"start":[],"resume":["--resume","{session}"]},"session":{"mode":"generated"},"rules":{"project":"EXT_SELECTED.md"}}`)
	testkit.WriteConfig(t, filepath.Join(defDir, "ext-unselected.json"), `{"schema_version":2,"name":"ext-unselected","path":"ext-unselected","args":{"start":[],"resume":["--resume","{session}"]},"session":{"mode":"generated"},"rules":{"project":"EXT_UNSELECTED.md"}}`)
	prev := config.AgentDefinitionDirs
	config.AgentDefinitionDirs = func() []config.AgentDefinitionDir {
		return []config.AgentDefinitionDir{{Source: config.AgentSourceGlobal, Path: defDir}}
	}
	config.ReloadAgentDefinitions()
	t.Cleanup(func() {
		config.AgentDefinitionDirs = prev
		config.ReloadAgentDefinitions()
	})

	cfg := config.DefaultConfig()
	cfg.KanbanAgents["small"] = "ext-selected"

	agents := ProjectReferenceAgents(cfg)
	testassert.True(t, slices.Contains(agents, "ext-selected"), "ProjectReferenceAgents missing selected external agent: %v", agents)
	testassert.False(t, slices.Contains(agents, "ext-unselected"), "ProjectReferenceAgents included unselected external agent: %v", agents)

	project, _ := projectFixture(t)
	got := integrationByAgent(t, EnsureProjectReferences(project, cfg), "ext-selected")
	testassert.False(t, got.Err != nil || got.Status != IntegrationCreated, "ext-selected integration failed: %+v", got)
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(project.Root, "EXT_SELECTED.md"))), "EXT_SELECTED.md was not created")
	assertNotExist(t, filepath.Join(project.Root, "EXT_UNSELECTED.md"), "EXT_UNSELECTED.md must not be created for unselected external agent")
	states := InspectProjectReferences(project, cfg)
	foundSelected := false
	for _, st := range states {
		if slices.Contains(st.Agents, "ext-selected") {
			foundSelected = true
			testassert.True(t, st.Present, "ext-selected state not present: %+v", st)
		}
		testassert.False(t, slices.Contains(st.Agents, "ext-unselected"), "unselected external agent appeared in inspect states: %+v", st)
	}
	testassert.True(t, foundSelected, "ext-selected missing from inspect states: %+v", states)
}

func TestPiDirectoryTargets(t *testing.T) {
	home := setupInstallHome(t)
	cwd := t.TempDir()
	t.Chdir(cwd)
	outside := t.TempDir()
	spacedAbs, err := filepath.Abs(filepath.Join(cwd, " pi config "))
	testassert.NoErr(t, err)
	for _, tt := range []struct {
		name, value, want string
	}{
		{"empty", "", filepath.Join(home, ".pi", "agent")},
		{"inside-home", filepath.Join(home, ".config", "pi"), filepath.Join(home, ".config", "pi")},
		{"outside-home", outside, outside},
		{"tilde", "~", home},
		{"tilde-prefix", "~/.config/pi", filepath.Join(home, ".config", "pi")},
		{"relative", "custom/pi", filepath.Join(cwd, "custom", "pi")},
		// Windows drops trailing spaces when it makes a path absolute.
		{"spaces", " pi config ", spacedAbs},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("PI_CODING_AGENT_DIR", tt.value)
			paths := globalExtensionPaths(t, home)
			testassert.Eq(t, mustRulesTarget(t, "pi", paths), filepath.Join(tt.want, "AGENTS.md"), "rules")
			testassert.Eq(t, mustExtensionTarget(t, "pi", paths), filepath.Join(tt.want, "extensions", "kander-rules.ts"), "extension")
			for _, agent := range config.ExecutionAgents {
				if agent == "pi" {
					continue
				}
				if spec, ok := config.RulesSpec(agent); ok && spec.Global != "" {
					testassert.Eq(t, mustRulesTarget(t, agent, paths), filepath.Join(home, filepath.FromSlash(spec.Global)), "%s affected by Pi override", agent)
				}
			}
			testassert.Eq(t, ProjectRulesTarget("pi", cwd), filepath.Join(cwd, "AGENTS.md"), "project rules")
		})
	}
	t.Run("unset", func(t *testing.T) {
		testassert.NoErr(t, os.Unsetenv("PI_CODING_AGENT_DIR"))
		paths := globalExtensionPaths(t, home)
		testassert.Eq(t, mustRulesTarget(t, "pi", paths), filepath.Join(home, ".pi", "agent", "AGENTS.md"), "unset rules")
		testassert.Eq(t, mustExtensionTarget(t, "pi", paths), filepath.Join(home, ".pi", "agent", "extensions", "kander-rules.ts"), "unset extension")
	})
}

func TestPiDirectoryCleanupFollowsOverride(t *testing.T) {
	home := setupInstallHome(t)
	paths := globalExtensionPaths(t, home)
	directory := filepath.Join(t.TempDir(), "pi")
	t.Setenv("PI_CODING_AGENT_DIR", directory)
	released := []byte("// kander-rules relocated fixture\n")
	withReleasedExtensionHash(t, released)
	defaultExt := filepath.Join(home, ".pi", "agent", "extensions", "kander-rules.ts")
	testkit.WriteFile(t, defaultExt, string(released))
	overrideExt := filepath.Join(directory, "extensions", "kander-rules.ts")
	testkit.WriteFile(t, overrideExt, string(released))

	res := CleanLegacy(paths)
	testassert.False(t, res.Err != nil || !slices.Contains(res.Removed, overrideExt), "cleanup=%+v", res)
	assertNotExist(t, overrideExt, "relocated extension kept")
	testassert.Eq(t, testkit.ReadFile(t, defaultExt), string(released), "default extension touched while override set")
}

func TestPiDirectoryIgnoresLegacySymlink(t *testing.T) {
	home := setupInstallHome(t)
	directory := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", directory)
	symlinkOrSkip(t, directory, filepath.Join(home, ".pi", "agent"))
	released := []byte("// kander-rules legacy symlink fixture\n")
	withReleasedExtensionHash(t, released)
	target := filepath.Join(directory, "extensions", "kander-rules.ts")
	testkit.WriteFile(t, target, string(released))
	paths := globalExtensionPaths(t, home)
	testassert.Eq(t, mustInspectPiExtension(t, paths).Status, ExtensionReleased, "legacy link affected override")
	res := CleanLegacy(paths)
	testassert.False(t, res.Err != nil || !slices.Contains(res.Removed, target), "cleanup=%+v", res)
}

func TestPiDirectoryRejectsExtensionSymlinks(t *testing.T) {
	for _, component := range []string{"ancestor", "root", "extensions", "file"} {
		t.Run(component, func(t *testing.T) {
			home := setupInstallHome(t)
			root := t.TempDir()
			directory := filepath.Join(root, "pi")
			t.Setenv("PI_CODING_AGENT_DIR", directory)
			target := filepath.Join(directory, "extensions", "kander-rules.ts")
			victim := t.TempDir()
			link, dest := directory, victim
			switch component {
			case "ancestor":
				link = filepath.Join(root, "link")
				directory = filepath.Join(link, "pi")
				t.Setenv("PI_CODING_AGENT_DIR", directory)
			case "extensions":
				link = filepath.Dir(target)
			case "file":
				link = target
				dest = filepath.Join(victim, "untouched.ts")
				testassert.NoErr(t, os.WriteFile(dest, []byte("original"), 0o600))
			}
			symlinkOrSkip(t, dest, link)
			paths := globalExtensionPaths(t, home)
			testassert.Err(t, testassert.ErrOf(inspectPiExtension(paths)), "inspection followed symlink")
			_ = CleanLegacy(paths)
			entries, err := os.ReadDir(victim)
			testassert.NoErr(t, err)
			if component == "file" {
				testassert.Eq(t, testkit.ReadFile(t, dest), "original", "symlink target changed")
			} else {
				testassert.Len(t, entries, 0, "redirected directory changed")
			}
		})
	}
}

func mustRulesTarget(t *testing.T, agent string, paths config.InstallPaths) string {
	t.Helper()
	target, err := GlobalRulesTarget(agent, paths)
	return testassert.Must(t, target, err)
}

func mustExtensionTarget(t *testing.T, _ string, paths config.InstallPaths) string {
	t.Helper()
	target, err := piExtensionTarget(paths)
	return testassert.Must(t, target, err)
}

func TestAgentConfigEnvTargets(t *testing.T) {
	home := setupInstallHome(t)
	custom := t.TempDir()
	xdg := t.TempDir()
	for _, tt := range []struct {
		agent string
		env   map[string]string
		want  string
	}{
		{"codex", map[string]string{"CODEX_HOME": custom}, filepath.Join(custom, "AGENTS.md")},
		{"claude", map[string]string{"CLAUDE_CONFIG_DIR": custom}, filepath.Join(custom, "CLAUDE.md")},
		{"grok", map[string]string{"GROK_HOME": custom}, filepath.Join(custom, "AGENTS.md")},
		{"kimi", map[string]string{"KIMI_CODE_HOME": custom}, filepath.Join(custom, "AGENTS.md")},
		{"opencode", map[string]string{"XDG_CONFIG_HOME": xdg}, filepath.Join(xdg, "opencode", "AGENTS.md")},
		{"opencode", map[string]string{"OPENCODE_CONFIG_DIR": custom, "XDG_CONFIG_HOME": xdg}, filepath.Join(custom, "AGENTS.md")},
		{"opencode", map[string]string{"XDG_CONFIG_HOME": "relative"}, filepath.Join(home, ".config", "opencode", "AGENTS.md")},
		{"devin", map[string]string{"XDG_CONFIG_HOME": xdg}, filepath.Join(xdg, "devin", "AGENTS.md")},
		{"devin", map[string]string{"XDG_CONFIG_HOME": "~/xdg"}, filepath.Join(home, ".config", "devin", "AGENTS.md")},
		{"cursor", map[string]string{"CODEX_HOME": custom, "XDG_CONFIG_HOME": xdg}, filepath.Join(home, ".cursor", "rules", "kander.mdc")},
	} {
		t.Run(tt.agent, func(t *testing.T) {
			for name, value := range tt.env {
				t.Setenv(name, value)
			}
			paths := globalExtensionPaths(t, home)
			testassert.Eq(t, mustRulesTarget(t, tt.agent, paths), tt.want, "target")
			spec, _ := config.RulesSpec(tt.agent)
			testassert.Eq(t, ProjectRulesTarget(tt.agent, custom), filepath.Join(custom, filepath.FromSlash(spec.Project)), "project target")
		})
	}
	t.Run("defaults", func(t *testing.T) {
		paths := globalExtensionPaths(t, home)
		for _, agent := range config.ExecutionAgents {
			spec, _ := config.RulesSpec(agent)
			testassert.Eq(t, mustRulesTarget(t, agent, paths), filepath.Join(home, filepath.FromSlash(spec.Global)), "%s default target", agent)
		}
	})
}

// scopeConfigPaths writes a scope config.json with agents.<agent>.config_dir and
// returns global paths that read it.
func scopeConfigPaths(t *testing.T, home, agent, dir string) config.InstallPaths {
	t.Helper()
	paths := globalExtensionPaths(t, home)
	paths.ConfigPath = filepath.Join(t.TempDir(), "config.json")
	writeScopeConfig(t, paths.ConfigPath, agent, dir)
	return paths
}

func writeScopeConfig(t *testing.T, file, agent, dir string) {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Agents = map[string]config.AgentHostSettings{agent: {ConfigDir: dir}}
	testkit.WriteConfig(t, file, cfg)
}

func TestScopeConfigDirOverridesEnvironment(t *testing.T) {
	home := setupInstallHome(t)
	configured := t.TempDir()
	t.Setenv("CODEX_HOME", t.TempDir())
	paths := scopeConfigPaths(t, home, "codex", configured)
	testassert.Eq(t, mustRulesTarget(t, "codex", paths), filepath.Join(configured, "AGENTS.md"), "configured target")
	tilde := scopeConfigPaths(t, home, "codex", "~/codex-config")
	testassert.Eq(t, mustRulesTarget(t, "codex", tilde), filepath.Join(home, "codex-config", "AGENTS.md"), "tilde target")
	pi := scopeConfigPaths(t, home, "pi", configured)
	testassert.Eq(t, mustExtensionTarget(t, "pi", pi), filepath.Join(configured, "extensions", "kander-rules.ts"), "pi extension")
}

func TestProjectOverlayConfigDirIgnored(t *testing.T) {
	home := setupInstallHome(t)
	work := t.TempDir()
	t.Chdir(work)
	overlay := `{"agents":{"codex":{"config_dir":` + strconv.Quote(t.TempDir()) + `}}}`
	testkit.WriteConfig(t, filepath.Join(work, config.OverlayFilename), overlay)
	paths := globalExtensionPaths(t, home)
	paths.ConfigPath = filepath.Join(t.TempDir(), "config.json")
	testassert.Eq(t, mustRulesTarget(t, "codex", paths), filepath.Join(home, ".codex", "AGENTS.md"), "overlay changed target")
}

func TestInvalidScopeConfigReportsError(t *testing.T) {
	home := setupInstallHome(t)
	paths := globalExtensionPaths(t, home)
	paths.ConfigPath = filepath.Join(t.TempDir(), "config.json")
	writeScopeConfig(t, paths.ConfigPath, "codex", "relative")
	testassert.NoErr(t, os.MkdirAll(filepath.Join(home, ".codex"), 0o755))
	testassert.Err(t, testassert.ErrOf(GlobalRulesTarget("codex", paths)), "invalid config_dir accepted")
	testassert.Err(t, planLegacyAgentCleanup(paths).Err, "resolution error not reported by the cleanup")
}

func TestRelocatedConfigDirCleanup(t *testing.T) {
	home := setupInstallHome(t)
	paths := globalExtensionPaths(t, home)
	directory := filepath.Join(t.TempDir(), "codex")
	t.Setenv("CODEX_HOME", directory)
	defaultTarget := filepath.Join(home, ".codex", "AGENTS.md")
	testkit.WriteFile(t, defaultTarget, "# Default\n\n@~/.agents/kander/KANDER-AGENTS.md\n")
	target := filepath.Join(directory, "AGENTS.md")
	testkit.WriteFile(t, target, "# Mine\n\n"+RulesEntry(paths)+"\n")
	result := CleanLegacy(paths)
	testassert.False(t, result.Err != nil || !slices.Contains(result.Removed, target), "cleanup: %+v", result)
	testassert.Eq(t, testkit.ReadFile(t, target), "# Mine\n", "relocated target")
	// Only the directory the environment selects is cleaned; the default one waits for an
	// environment that selects it.
	testassert.Contains(t, testkit.ReadFile(t, defaultTarget), "KANDER-AGENTS.md", "default target touched")
}
