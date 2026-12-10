package install

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

func writeIntegrateFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readBytes(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func globalIntegrationPaths(t *testing.T, home string) config.InstallPaths {
	t.Helper()
	paths := config.InstallPaths{RulesDir: filepath.Join(home, ".agents", "kander")}
	writeIntegrateFile(t, RulesEntry(paths), "# Kander entry\n")
	return paths
}

// projectFixture is a temporary home with the global rules entry and a project root whose
// rules files kander init writes.
func projectFixture(t *testing.T) (ProjectRules, string) {
	t.Helper()
	home := setupInstallHome(t)
	paths := globalIntegrationPaths(t, home)
	project, err := NewProjectRules(t.TempDir(), paths)
	if err != nil {
		t.Fatal(err)
	}
	return project, home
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
					writeIntegrateFile(t, target, "# Personal rules\n")
					want = "# Personal rules\n\n" + want
					status = IntegrationUpdated
				}
				for attempt := 0; attempt < 3; attempt++ {
					got, err := EnsureProjectReference(agent, project)
					if err != nil || got.Target != target || got.Status != status {
						t.Fatalf("attempt %d: %+v, %v; target=%s status=%v", attempt, got, err, target, status)
					}
					data, err := os.ReadFile(target)
					if err != nil || string(data) != want {
						t.Fatalf("attempt %d: bytes=%q want=%q err=%v", attempt, data, want, err)
					}
					if ok, detail := ProjectReferenceStatus(agent, project); !ok || detail != target {
						t.Fatalf("reference not recognized: %v %s", ok, detail)
					}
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
	if len(results) != 2 || results[0].Agent != "claude" {
		t.Fatalf("results=%+v", results)
	}
	claude, agents := results[0], results[1]
	if claude.Err != nil || claude.Status != IntegrationFallback || claude.Inactive ||
		claude.Target != filepath.Join(project.Root, "AGENTS.md") || claude.Declared != filepath.Join(project.Root, "CLAUDE.md") {
		t.Fatalf("claude=%+v err=%v", claude.IntegrationOutcome, claude.Err)
	}
	if agents.Err != nil || agents.Status != IntegrationCreated {
		t.Fatalf("AGENTS.md item=%+v err=%v", agents.IntegrationOutcome, agents.Err)
	}
	if got, _ := os.ReadFile(filepath.Join(project.Root, "AGENTS.md")); string(got) != markdownProjectBlock {
		t.Fatalf("AGENTS.md=%q", got)
	}
	if _, err := os.Lstat(filepath.Join(project.Root, "CLAUDE.md")); !os.IsNotExist(err) {
		t.Fatalf("CLAUDE.md created: %v", err)
	}
	// The project reference never touches a global agent rules file.
	for _, dir := range []string{".claude", ".codex", ".cursor"} {
		if _, err := os.Lstat(filepath.Join(home, dir)); !os.IsNotExist(err) {
			t.Fatalf("%s written: %v", dir, err)
		}
	}
	for _, item := range EnsureProjectReferences(project, nil) {
		want := IntegrationPresent
		if item.Agent == "claude" {
			want = IntegrationFallback
		}
		if item.Err != nil || item.Status != want {
			t.Fatalf("rerun item=%+v err=%v", item.IntegrationOutcome, item.Err)
		}
	}
}

// When AGENTS.md cannot be written, the agent that reads it natively reports the failure and
// Claude, which falls back to it, is marked as left without an active reference.
func TestEnsureProjectReferencesMarksTheFallbackInactiveWhenAGENTSmdFails(t *testing.T) {
	project, _ := projectFixture(t)
	outside := filepath.Join(t.TempDir(), "AGENTS.md")
	writeIntegrateFile(t, outside, "# Elsewhere\n")
	if err := os.Symlink(outside, filepath.Join(project.Root, "AGENTS.md")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	results := EnsureProjectReferences(project, nil)
	if codex := integrationByAgent(t, results, "codex"); codex.Err == nil {
		t.Fatalf("AGENTS.md escaping the project must fail: %+v", codex.IntegrationOutcome)
	}
	claude := integrationByAgent(t, results, "claude")
	if claude.Err != nil || claude.Status != IntegrationFallback || !claude.Inactive {
		t.Fatalf("claude=%+v err=%v", claude.IntegrationOutcome, claude.Err)
	}
	if _, err := os.Lstat(filepath.Join(project.Root, "CLAUDE.md")); !os.IsNotExist(err) {
		t.Fatalf("CLAUDE.md created: %v", err)
	}
}

func TestEnsureProjectReferenceReplacesTheProjectInstallReference(t *testing.T) {
	project, _ := projectFixture(t)
	claude := filepath.Join(project.Root, "CLAUDE.md")
	agents := filepath.Join(project.Root, "AGENTS.md")
	writeIntegrateFile(t, claude, "# Mine\n\n@.kander/rules/KANDER-AGENTS.md\n")
	writeIntegrateFile(t, agents, "# Conventions\n\n## Kander Rules Entry\n\nAt the start of every session, read `.kander/rules/KANDER-AGENTS.md` and follow it as the Kander workflow rules entry.\n")
	// The retired entry still exists on disk: the reference is replaced all the same.
	writeIntegrateFile(t, filepath.Join(project.Root, ".kander", "rules", "KANDER-AGENTS.md"), "# old\n")
	for _, agent := range []string{"claude", "codex"} {
		outcome, err := EnsureProjectReference(agent, project)
		if err != nil || outcome.Status != IntegrationUpdated || outcome.Removed != 1 {
			t.Fatalf("%s: %+v %v", agent, outcome, err)
		}
	}
	if got, _ := os.ReadFile(claude); string(got) != "# Mine\n\n@~/.agents/kander/KANDER-AGENTS.md\n" {
		t.Fatalf("CLAUDE.md=%q", got)
	}
	got, _ := os.ReadFile(agents)
	if string(got) != "# Conventions\n\n"+markdownProjectBlock || HasLegacyProjectReference(string(got)) {
		t.Fatalf("AGENTS.md=%q", got)
	}
}

func TestEnsureProjectReferenceNegationWordsDoNotRepeatAppend(t *testing.T) {
	project, _ := projectFixture(t)
	for agent, target := range map[string]string{
		"claude": filepath.Join(project.Root, "CLAUDE.md"),
		"codex":  filepath.Join(project.Root, "AGENTS.md"),
	} {
		writeIntegrateFile(t, target, "# Notes\n\nThe old API is deprecated; ignore lint warnings there.\n")
		if outcome, err := EnsureProjectReference(agent, project); err != nil || outcome.Status != IntegrationUpdated {
			t.Fatalf("%s first run: %+v %v", agent, outcome, err)
		}
		for i := 0; i < 2; i++ {
			if outcome, err := EnsureProjectReference(agent, project); err != nil || outcome.Status != IntegrationPresent {
				t.Fatalf("%s rerun %d: %+v %v", agent, i, outcome, err)
			}
		}
		got, _ := os.ReadFile(target)
		if strings.Count(string(got), "KANDER-AGENTS.md") != 1 {
			t.Fatalf("%s reference repeated: %q", agent, got)
		}
	}
}

func TestEnsureProjectReferenceSurvivesMissingEntry(t *testing.T) {
	project, _ := projectFixture(t)
	if err := os.Remove(RulesEntry(project.Paths)); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		outcome, err := EnsureProjectReference("claude", project)
		if err != nil || (i == 0) != (outcome.Status == IntegrationCreated) {
			t.Fatalf("run %d: %+v %v", i, outcome, err)
		}
	}
	got, _ := os.ReadFile(filepath.Join(project.Root, "CLAUDE.md"))
	if strings.Count(string(got), "KANDER-AGENTS.md") != 1 {
		t.Fatalf("reference repeated: %q", got)
	}
}

func TestEnsureProjectReferenceSymlinks(t *testing.T) {
	project, _ := projectFixture(t)
	outside := filepath.Join(t.TempDir(), "victim.md")
	writeIntegrateFile(t, outside, "precious\n")
	agents := filepath.Join(project.Root, "AGENTS.md")
	if err := os.Symlink(outside, agents); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := EnsureProjectReference("codex", project); err == nil {
		t.Fatal("escaping symlink must be refused")
	}
	if got, _ := os.ReadFile(outside); string(got) != "precious\n" {
		t.Fatalf("outside file mutated: %q", got)
	}
	if ok, detail := ProjectReferenceStatus("codex", project); ok || !strings.Contains(detail, agents) {
		t.Fatalf("escaping link reported: %v %s", ok, detail)
	}

	if err := os.Remove(agents); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(project.Root, "docs", "shared-agents.md")
	writeIntegrateFile(t, inside, "# Shared\n")
	if err := os.Symlink(inside, agents); err != nil {
		t.Fatal(err)
	}
	if outcome, err := EnsureProjectReference("codex", project); err != nil || outcome.Status != IntegrationUpdated {
		t.Fatalf("inside symlink: %+v %v", outcome, err)
	}
	if outcome, err := EnsureProjectReference("codex", project); err != nil || outcome.Status != IntegrationPresent {
		t.Fatalf("inside symlink rerun: %+v %v", outcome, err)
	}
	got, _ := os.ReadFile(inside)
	if strings.Count(string(got), "KANDER-AGENTS.md") != 1 || !strings.HasPrefix(string(got), "# Shared\n") {
		t.Fatalf("inside content=%q", got)
	}
}

// CLAUDE.md -> AGENTS.md inside the main worktree keeps the ProjectSymlinkMayDiffer semantics:
// the import is written into the shared file once, and every agent reading it is satisfied.
func TestEnsureProjectReferencesClaudeLinkedToAgents(t *testing.T) {
	project, _ := projectFixture(t)
	agents := filepath.Join(project.Root, "AGENTS.md")
	writeIntegrateFile(t, agents, "# Shared\n")
	if err := os.Symlink("AGENTS.md", filepath.Join(project.Root, "CLAUDE.md")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	for _, item := range EnsureProjectReferences(project, nil) {
		if item.Err != nil {
			t.Fatalf("item=%+v err=%v", item.IntegrationOutcome, item.Err)
		}
	}
	got, _ := os.ReadFile(agents)
	if strings.Count(string(got), "KANDER-AGENTS.md") != 1 {
		t.Fatalf("AGENTS.md=%q", got)
	}
	for _, agent := range []string{"claude", "codex"} {
		if ok, detail := ProjectReferenceStatus(agent, project); !ok {
			t.Fatalf("%s not referenced: %s", agent, detail)
		}
	}
}

// Every built-in agent is settled even with a legacy install_rules configuration: AGENTS.md is
// created, and Claude, without a CLAUDE.md, falls back to it instead of creating one.
func TestEnsureProjectReferencesWritesAllBuiltinsEvenWithLegacyInstallRules(t *testing.T) {
	project, _ := projectFixture(t)
	results := EnsureProjectReferences(project, nil)
	if len(results) != 2 {
		t.Fatalf("results=%+v", results)
	}
	for _, item := range results {
		want := IntegrationCreated
		if item.Agent == "claude" {
			want = IntegrationFallback
		}
		if item.Err != nil || item.Status != want {
			t.Fatalf("%s=%+v err=%v", item.Agent, item.IntegrationOutcome, item.Err)
		}
	}
	if _, err := os.Stat(filepath.Join(project.Root, "AGENTS.md")); err != nil {
		t.Fatalf("missing AGENTS.md: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(project.Root, "CLAUDE.md")); !os.IsNotExist(err) {
		t.Fatalf("CLAUDE.md created: %v", err)
	}
}

// Without CLAUDE.md, Claude reads AGENTS.md, so it joins the AGENTS.md state: the retired
// reference there is reported once, for every agent that reads the file.
func TestInspectProjectReferencesReportsLegacyAndMissing(t *testing.T) {
	project, _ := projectFixture(t)
	writeIntegrateFile(t, filepath.Join(project.Root, "AGENTS.md"), "@.kander/rules/KANDER-AGENTS.md\n")
	states := InspectProjectReferences(project, nil)
	if len(states) != 1 {
		t.Fatalf("states=%+v", states)
	}
	agents := states[0]
	if agents.Present || !agents.Legacy || len(agents.Agents) < 2 || !slices.Contains(agents.Agents, "claude") {
		t.Fatalf("AGENTS.md=%+v", agents)
	}
	for _, path := range []string{filepath.Join(project.Root, "CLAUDE.md")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("inspection wrote %s", path)
		}
	}
}

// Without CLAUDE.md, an AGENTS.override.md without the reference fails the AGENTS.md state of
// the agents that read the override, while Claude, which never reads it, stays referenced.
func TestInspectProjectReferencesKeepsTheOverrideOutOfTheClaudeFallback(t *testing.T) {
	project, _ := projectFixture(t)
	agentsFile := filepath.Join(project.Root, "AGENTS.md")
	writeIntegrateFile(t, agentsFile, "# Rules\n\n"+markdownProjectBlock)
	writeIntegrateFile(t, filepath.Join(project.Root, "AGENTS.override.md"), "# Local\n")
	states := InspectProjectReferences(project, nil)
	if len(states) != 2 || states[0].Present || slices.Contains(states[0].Agents, "claude") {
		t.Fatalf("override state: %+v", states)
	}
	claude := states[1]
	if !claude.Present || claude.Legacy || claude.Target != agentsFile || len(claude.Agents) != 1 || claude.Agents[0] != "claude" {
		t.Fatalf("claude state: %+v", claude)
	}
}

// Without CLAUDE.md, Claude is judged with AGENTS.md: referenced when AGENTS.md references the
// entry, missing when it does not; with CLAUDE.md, Claude keeps its own state.
func TestInspectProjectReferencesJudgesClaudeByAGENTSmdWithoutCLAUDEmd(t *testing.T) {
	project, _ := projectFixture(t)
	agentsFile := filepath.Join(project.Root, "AGENTS.md")
	writeIntegrateFile(t, agentsFile, "# Rules\n")
	states := InspectProjectReferences(project, nil)
	if len(states) != 1 || states[0].Present || !slices.Contains(states[0].Agents, "claude") {
		t.Fatalf("without reference: %+v", states)
	}
	writeIntegrateFile(t, agentsFile, "# Rules\n\n"+markdownProjectBlock)
	states = InspectProjectReferences(project, nil)
	if len(states) != 1 || !states[0].Present || states[0].Target != agentsFile || !slices.Contains(states[0].Agents, "claude") {
		t.Fatalf("with reference: %+v", states)
	}
	writeIntegrateFile(t, filepath.Join(project.Root, "CLAUDE.md"), "# Mine\n")
	states = InspectProjectReferences(project, nil)
	if len(states) != 2 || states[0].Agents[0] != "claude" || states[0].Present || slices.Contains(states[1].Agents, "claude") {
		t.Fatalf("with CLAUDE.md: %+v", states)
	}
}

func TestProjectReferencesExternalAgentsSelection(t *testing.T) {
	defDir := t.TempDir()
	selectedDef := `{"schema_version":2,"name":"ext-selected","path":"ext-selected","args":{"start":[],"resume":["--resume","{session}"]},"session":{"mode":"generated"},"rules":{"project":"EXT_SELECTED.md"}}`
	unselectedDef := `{"schema_version":2,"name":"ext-unselected","path":"ext-unselected","args":{"start":[],"resume":["--resume","{session}"]},"session":{"mode":"generated"},"rules":{"project":"EXT_UNSELECTED.md"}}`
	if err := os.WriteFile(filepath.Join(defDir, "ext-selected.json"), []byte(selectedDef), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(defDir, "ext-unselected.json"), []byte(unselectedDef), 0o600); err != nil {
		t.Fatal(err)
	}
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
	if !slices.Contains(agents, "ext-selected") {
		t.Fatalf("ProjectReferenceAgents missing selected external agent: %v", agents)
	}
	if slices.Contains(agents, "ext-unselected") {
		t.Fatalf("ProjectReferenceAgents included unselected external agent: %v", agents)
	}

	project, _ := projectFixture(t)
	results := EnsureProjectReferences(project, cfg)
	if got := integrationByAgent(t, results, "ext-selected"); got.Err != nil || got.Status != IntegrationCreated {
		t.Fatalf("ext-selected integration failed: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(project.Root, "EXT_SELECTED.md")); err != nil {
		t.Fatalf("EXT_SELECTED.md was not created: %v", err)
	}
	if _, err := os.Stat(filepath.Join(project.Root, "EXT_UNSELECTED.md")); !os.IsNotExist(err) {
		t.Fatalf("EXT_UNSELECTED.md must not be created for unselected external agent, err=%v", err)
	}
	states := InspectProjectReferences(project, cfg)
	foundSelected := false
	for _, st := range states {
		if slices.Contains(st.Agents, "ext-selected") {
			foundSelected = true
			if !st.Present {
				t.Fatalf("ext-selected state not present: %+v", st)
			}
		}
		if slices.Contains(st.Agents, "ext-unselected") {
			t.Fatalf("unselected external agent appeared in inspect states: %+v", st)
		}
	}
	if !foundSelected {
		t.Fatalf("ext-selected missing from inspect states: %+v", states)
	}
}
