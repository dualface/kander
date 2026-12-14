package menu

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// codeModeSession is a Global-tab session over a scope file that holds agents.
func codeModeSession(t *testing.T, agents map[string]any) (*Session, string, string) {
	t.Helper()
	scope := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, scope)
	doc := defaultConfigDoc(t)
	if agents != nil {
		doc["agents"] = agents
	}
	testkit.WriteConfig(t, scope, doc)
	session := mustSession(t, mustLoadScope(t, false))
	dir := t.TempDir()
	loc := config.OverlayLocation{ProjectRoot: dir, Path: filepath.Join(dir, config.OverlayFilename)}
	testassert.NoErr(t, session.AttachOverlay(loc, nil))
	return session, scope, loc.Path
}

func savedAgents(t *testing.T, path string) map[string]any {
	t.Helper()
	agents, _ := testkit.ReadJSON[map[string]any](t, path)["agents"].(map[string]any)
	return agents
}

// The Global tab writes agents.claude.executor_code_mode and leaves every other
// key of agents.* as the file has it.
func TestOptionsWriteOnlyTheCodeModeKeyOfAgents(t *testing.T) {
	// Absolute paths of this platform: Windows does not take /opt/... as one.
	root := t.TempDir()
	agents := map[string]any{
		"claude": map[string]any{"path": filepath.Join(root, "claude", "bin", "claude"), "process_name": "claude", "config_dir": "~/.claude-work",
			"args": map[string]any{"start": []any{"--model", "{model}"}, "resume": []any{"--resume", "{session}"}}},
		"codex": map[string]any{"path": filepath.Join(root, "codex")},
	}
	session, scope, _ := codeModeSession(t, agents)
	before := savedAgents(t, scope)
	session.SetExecutorCodeMode(true)
	saveSession(t, session)
	after := savedAgents(t, scope)
	claude, _ := after["claude"].(map[string]any)
	testassert.Eq[any](t, claude["executor_code_mode"], true, "the switch was not saved: %v", after)
	delete(claude, "executor_code_mode")
	testassert.DeepEq(t, before, after, "a Code Mode save changed agents.*")
}

// Without an agents.claude entry the save creates one that holds only the key,
// and turning the switch off again removes that entry.
func TestOptionsCreateACodeModeOnlyClaudeEntry(t *testing.T) {
	session, scope, _ := codeModeSession(t, map[string]any{"codex": map[string]any{"path": filepath.Join(t.TempDir(), "codex")}})
	session.SetExecutorCodeMode(true)
	saveSession(t, session)
	testassert.DeepEq(t, savedAgents(t, scope)["claude"], map[string]any{"executor_code_mode": true})
	session.SetExecutorCodeMode(false)
	saveSession(t, session)
	agents := savedAgents(t, scope)
	testassert.Nil(t, agents["claude"])
	testassert.NotNil(t, agents["codex"])
}

// The Project tab never writes the host switch into the overlay.
func TestProjectTabNeverWritesCodeMode(t *testing.T) {
	session, scope, overlay := codeModeSession(t, nil)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	session.SetExecutorCodeMode(true)
	session.SetExtendedLaunchTimeouts(true)
	saveSession(t, session)
	doc := testkit.ReadJSON[map[string]any](t, overlay)
	testassert.NoKey(t, doc, "agents")
	testassert.Eq[any](t, doc["extended_launch_timeouts"], true)
	testassert.Nil(t, savedAgents(t, scope))
	testassert.False(t, session.ScopeDirty)
}

// serverPolicy is a set policy in the shape the panel receives it: main-only,
// result_on_done ask, and keys this version does not know.
func serverPolicy(revision uint64) config.PolicySnapshot {
	values := strings.Replace(cachedPolicyValues, `"result_on_done":"ask"}`, `"result_on_done":"ask","future_option":true}`, 1)
	// The retired rules key of a policy an earlier version wrote.
	values = strings.Replace(values, `{"git":`, `{"future":{"knob":"x"},"rules":{"review":false},"git":`, 1)
	return config.PolicySnapshot{Epoch: "e1", Revision: revision, Values: json.RawMessage(values)}
}

func requireFileValues(t *testing.T, want config.PolicyValues) {
	t.Helper()
	got := config.PolicyValuesOf(mustLoadScope(t, true))
	testassert.True(t, jsonEqual(t, got, want), "config.json holds policy values %+v, want %+v", got, want)
}

func TestOptionsShowTheServerPolicyAndSaveHostValuesOnly(t *testing.T) {
	session, _ := tempOverlaySession(t)
	fileValues := config.PolicyValuesOf(session.Config)
	session.AttachPolicy(serverPolicy(3))
	testassert.Eq(t, session.Config.Git.BranchMode, "main-only")
	testassert.Eq(t, session.Config.Issue.ResultOnDone, "ask")
	testassert.Eq(t, session.Config.AgentLanguage, "zh-CN")
	testassert.Contains(t, session.PolicyLabel("git", "branch_mode"), "3")
	testassert.Eq(t, session.PolicyLabel("launcher"), "")
	testassert.NoErr(t, session.SetIssueResultOnDone("off"))
	testassert.True(t, session.PolicyDirty() && !session.ScopeDirty && session.HasUnsaved())
	session.SetExtendedLaunchTimeouts(true)
	saveSession(t, session)
	requireFileValues(t, fileValues)
	testassert.True(t, mustLoadScope(t, true).ExtendedLaunchTimeouts, "the host value of the same save was not written")
	testassert.Eq(t, session.Config.Issue.ResultOnDone, "off")
	testassert.True(t, session.PolicyDirty())
	expected, values, err := session.PolicyWrite()
	testassert.NoErr(t, err)
	testassert.Eq(t, expected, uint64(3))
	for _, want := range []string{`"result_on_done":"off"`, `"branch_mode":"main-only"`, `"future_option":true`, `"future":{"knob":"x"}`} {
		testassert.Contains(t, string(values), want, "policy write %s lacks %s", values, want)
	}
	testassert.NotContains(t, string(values), `"rules"`, "policy write %s keeps the retired rules key", values)
	session.AcceptPolicyWrite(config.PolicySnapshot{Epoch: "e1", Revision: 4, Values: values})
	testassert.False(t, session.PolicyDirty() || session.HasUnsaved())
	testassert.Eq(t, session.PolicyRevision(), uint64(4))
}

func TestOptionsProjectTabKeepsPolicyEditsOutOfTheOverlay(t *testing.T) {
	session, overlay := tempProjectTabSession(t)
	session.AttachPolicy(serverPolicy(2))
	testassert.NoErr(t, session.SetGitBranchMode("main-develop"))
	testassert.False(t, session.OverlayDirty, "a policy edit marked the overlay dirty")
	// A host edit rebuilds the merged buffer; the policy stays on display.
	session.SetExtendedLaunchTimeouts(true)
	testassert.Eq(t, session.Config.Git.BranchMode, "main-develop")
	testassert.Eq(t, session.Config.Issue.ResultOnDone, "ask")
	saveSession(t, session)
	data := testkit.ReadFile(t, overlay)
	for _, key := range config.PolicyKeys {
		testassert.NotContains(t, data, `"`+key+`"`, "the overlay %s holds the policy key %s", data, key)
	}
	// The Global tab shows the same server values.
	testassert.NoErr(t, session.SetTarget(config.TargetScope))
	testassert.Eq(t, session.Config.Git.BranchMode, "main-develop")
	testassert.Eq(t, session.Config.AgentLanguage, "zh-CN")
}

func TestOptionsKeepPolicyEditsWhenTheServerChanges(t *testing.T) {
	session, _ := tempOverlaySession(t)
	session.AttachPolicy(serverPolicy(3))
	// Without edits a newer policy replaces the shown one and the expected revision.
	testassert.False(t, session.AttachPolicy(serverPolicy(4)))
	testassert.Eq(t, session.PolicyRevision(), uint64(4))
	testassert.NoErr(t, session.SetGitBranchMode("main-develop"))
	testassert.True(t, session.AttachPolicy(serverPolicy(5)), "a newer policy during an edit was not reported")
	testassert.Eq(t, session.PolicyRevision(), uint64(4))
	testassert.Eq(t, session.PolicyChangedOnServer(), uint64(5))
	testassert.Eq(t, session.Config.Git.BranchMode, "main-develop")
	// After a refused write the panel drops the edit and shows the server values.
	session.ResetPolicy(serverPolicy(5))
	testassert.False(t, session.PolicyDirty())
	testassert.Eq(t, session.PolicyRevision(), uint64(5))
	testassert.Eq(t, session.Config.Git.BranchMode, "main-only")
	testassert.Eq(t, session.PolicyChangedOnServer(), uint64(0))
}

func TestOptionsWithoutAPolicyKeepTheFileBehavior(t *testing.T) {
	session, _ := tempOverlaySession(t)
	session.AttachPolicy(config.PolicySnapshot{})
	testassert.False(t, session.PolicyBacked(), "an unset policy backs the panel")
	testassert.Contains(t, session.PolicyLabel("git", "branch_mode"), "kander policy init")
	testassert.NoErr(t, session.SetGitBranchMode("main-only"))
	testassert.True(t, session.ScopeDirty && !session.PolicyDirty(), "an edit without a policy did not go to the file")
	saveSession(t, session)
	testassert.Eq(t, mustLoadScope(t, true).Git.BranchMode, "main-only")
	// A session of no server project shows no policy label at all.
	plain, _ := tempOverlaySession(t)
	testassert.Eq(t, plain.PolicyLabel("git", "branch_mode"), "")
}

func jsonEqual(t *testing.T, a, b any) bool {
	t.Helper()
	return string(testkit.MarshalJSON(t, a)) == string(testkit.MarshalJSON(t, b))
}

// sessionOpener builds an Options session over a loaded scope file. Every way the
// product or its tests builds the edit buffer is listed here, so the regression
// below covers all of them with the same assertions.
type sessionOpener struct {
	name string
	// setup prepares the process for the opener (agent probing, home directories).
	setup func(t *testing.T)
	open  func(t *testing.T, existing *config.Config) *Session
}

// extraOpeners holds the openers that need a platform the portable tests lack.
var extraOpeners []sessionOpener

func sessionOpeners() []sessionOpener {
	return append([]sessionOpener{{
		name:  "NewSessionForTest",
		setup: func(*testing.T) {},
		open:  mustSession,
	}}, extraOpeners...)
}

type scopeSectionSaver struct {
	name string
	save func(*Session) (string, error)
}

func scopeSectionSavers() []scopeSectionSaver {
	return []scopeSectionSaver{
		{"Save", func(s *Session) (string, error) { return s.Save() }},
		{"SaveAllDirty", func(s *Session) (string, error) { return s.SaveAllDirty() }},
	}
}

// scopeSectionsFile writes a global config.json that holds a value in each section
// the edit buffer must carry over, none of them at its default, and returns its path.
func scopeSectionsFile(t *testing.T) string {
	t.Helper()
	isolateOverlay(t)
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, path)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	cfg.Server.URL = "http://127.0.0.1:7979"
	cfg.Project.Name = "kander"
	cfg.Host.Name = "devbox"
	cfg.Git.BranchMode = config.GitBranchModeMainOnly
	cfg.Issue.ResultOnDone = "off"
	saveConfig(t, cfg)
	return path
}

func requireScopeSections(t *testing.T, path string, includeWorkflow bool) {
	t.Helper()
	saved := testkit.ReadJSON[map[string]any](t, path)
	checks := []struct {
		path  []string
		value string
	}{
		{[]string{"server", "url"}, "http://127.0.0.1:7979"},
		{[]string{"project", "name"}, "kander"},
		{[]string{"host", "name"}, "devbox"},
	}
	if includeWorkflow {
		checks = append(checks,
			struct {
				path  []string
				value string
			}{[]string{"git", "branch_mode"}, config.GitBranchModeMainOnly},
			struct {
				path  []string
				value string
			}{[]string{"issue", "result_on_done"}, "off"},
		)
	}
	for _, want := range checks {
		got, _ := config.OverlayGet(saved, want.path...)
		testassert.CheckEq[any](t, got, want.value, "config.json at %v", want.path)
	}
}

// Options builds its edit buffer from config.DefaultConfig. A section the builder
// does not copy is saved as its default: server, project, and host (omitzero)
// vanish from the file, and git and issue are rewritten to their defaults.
func TestOptionsSaveKeepsServerProjectHostGitAndIssue(t *testing.T) {
	for _, opener := range sessionOpeners() {
		for _, saver := range scopeSectionSavers() {
			t.Run(opener.name+"/"+saver.name, func(t *testing.T) {
				opener.setup(t)
				path := scopeSectionsFile(t)
				existing := mustLoadScope(t, true)
				session := opener.open(t, existing)
				// Without a server policy the panel shows the file values of both workflow options.
				testassert.False(t, session.PolicyBacked(), "the session is backed by a policy")
				got := session.Config
				testassert.Eq(t, got.Git.BranchMode, config.GitBranchModeMainOnly)
				testassert.Eq(t, got.Issue.ResultOnDone, "off")
				testassert.Eq(t, got.Server, existing.Server)
				testassert.Eq(t, got.Project, existing.Project)
				testassert.Eq(t, got.Host, existing.Host)
				// An unrelated edit.
				session.SetLauncher("foreground")
				testassert.NoErr(t, testassert.ErrOf(saver.save(session)))
				requireScopeSections(t, path, true)
				testassert.Eq[any](t, testkit.ReadJSON[map[string]any](t, path)["launcher"], "foreground")
			})
		}
	}
}

// Editing the workflow options still writes the new values, and the sections the
// panel does not edit stay as they were.
func TestOptionsSaveWritesEditedWorkflowValuesAndKeepsTheRest(t *testing.T) {
	for _, opener := range sessionOpeners() {
		t.Run(opener.name, func(t *testing.T) {
			opener.setup(t)
			path := scopeSectionsFile(t)
			session := opener.open(t, mustLoadScope(t, true))
			testassert.NoErr(t, session.SetGitBranchMode(config.GitBranchModeMainDevelop))
			testassert.NoErr(t, session.SetIssueResultOnDone("ask"))
			saveSession(t, session)
			saved := testkit.ReadJSON[map[string]any](t, path)
			assertOverlayEq(t, saved, config.GitBranchModeMainDevelop, "git", "branch_mode")
			assertOverlayEq(t, saved, "ask", "issue", "result_on_done")
			requireScopeSections(t, path, false)
		})
	}
}

// With a server policy the file keeps its own git and issue values while the panel
// shows the policy; the sections the policy does not cover stay too.
func TestOptionsSaveKeepsScopeSectionsUnderAServerPolicy(t *testing.T) {
	for _, opener := range sessionOpeners() {
		t.Run(opener.name, func(t *testing.T) {
			opener.setup(t)
			path := scopeSectionsFile(t)
			session := opener.open(t, mustLoadScope(t, true))
			session.AttachPolicy(serverPolicy(3))
			session.SetLauncher("foreground")
			saveSession(t, session)
			requireScopeSections(t, path, true)
		})
	}
}

// futureScope writes a scope config that a newer Kander could have written: an
// unknown key, an entry for an agent this version does not know, and roles that name it.
func futureScope(t *testing.T) (string, *config.Config) {
	t.Helper()
	isolateOverlay(t)
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, path)
	doc := defaultConfigDoc(t)
	doc["future_top"] = map[string]any{"enabled": true}
	doc["kanban_agent"] = "newagent"
	doc["kanban_agents"] = map[string]any{"large": "newagent", "small": "codex"}
	doc["chat_agent"] = "newagent"
	doc["reviewers"].(map[string]any)["large"].(map[string]any)["PMQA"] = "newagent"
	config.OverlaySet(doc, map[string]any{"large_model": "m"}, "models", "kanban", "newagent")
	config.OverlaySet(doc, "x", "tui", "future")
	testkit.WriteConfig(t, path, doc)
	cfg, err := config.Load(false)
	testassert.NoErr(t, err, "a configuration with unknown content must load")
	return path, cfg
}

func TestOptionsShowAndKeepUnknownAgentReferences(t *testing.T) {
	path, cfg := futureScope(t)
	session := mustSession(t, cfg)
	for name, choices := range map[string][]Choice{
		"execution": session.ExecutionChoicesFor("newagent"),
		"reviewer":  session.ReviewerChoicesFor("newagent"),
	} {
		idx := slices.IndexFunc(choices, func(c Choice) bool { return c.Value == "newagent" && c.Label != "" })
		testassert.True(t, idx >= 0, "%s: the unknown agent must stay selectable under its own name: %+v", name, choices)
	}
	// Editing another field must not touch the unknown references.
	session.SetTUIField("theme", "dark")
	saveSession(t, session)
	saved := testkit.ReadJSON[map[string]any](t, path)
	testassert.Eq[any](t, saved["kanban_agent"], "newagent")
	testassert.Eq[any](t, saved["chat_agent"], "newagent")
	assertOverlayEq(t, saved, "newagent", "kanban_agents", "hard")
	assertOverlayEq(t, saved, "newagent", "kanban_agents", "frontier")
	assertOverlayEq(t, saved, "newagent", "reviewers", "large", "PMQA")
	for _, p := range [][]string{{"future_top", "enabled"}, {"tui", "future"}, {"models", "kanban", "newagent", "large_model"}} {
		testassert.True(t, testassert.OkOf(config.OverlayGet(saved, p...)), "Options save lost %v", p)
	}
	assertOverlayEq(t, saved, "dark", "tui", "theme")
}

func TestOptionsProjectSaveKeepsUnknownOverlayKeys(t *testing.T) {
	_, cfg := futureScope(t)
	overlay := map[string]any{
		"future_overlay": map[string]any{"a": 1},
		"tui":            map[string]any{"refresh": 45, "future": "y"},
		"kanban_agents":  map[string]any{"small": "otheragent"},
	}
	session, path := attachProject(t, cfg, overlay)
	session.SetTUIField("theme", "dark")
	saveSession(t, session)
	saved := testkit.ReadJSON[map[string]any](t, path)
	for _, p := range [][]string{{"future_overlay", "a"}, {"tui", "future"}, {"tui", "refresh"}, {"kanban_agents", "standard"}, {"kanban_agents", "routine"}} {
		testassert.True(t, testassert.OkOf(config.OverlayGet(saved, p...)), "overlay save lost %v: %v", p, saved)
	}
	assertOverlayEq(t, saved, "otheragent", "kanban_agents", "standard")
	assertOverlayEq(t, saved, "dark", "tui", "theme")
}

func TestDoctorReportsIgnoredContent(t *testing.T) {
	_, cfg := futureScope(t)
	text := reportText(CaptureReport(func() { reportIgnoredConfig(cfg) }))
	for _, want := range []string{"future_top", "tui.future", "models.kanban.newagent", "kanban_agent", "reviewers.large.PMQA", "newagent"} {
		testassert.Contains(t, text, want, "doctor output misses %q:\n%s", want, text)
	}
}

func TestDoctorRepairKeepsUnknownAgentReferences(t *testing.T) {
	_, cfg := futureScope(t)
	// With no agent installed every known agent probes unavailable; the unknown
	// references still must not be offered a replacement.
	for _, plan := range planToolReplacements(cfg, map[string]agentState{}, true) {
		testassert.NotEq(t, plan.current, "newagent", "repair plans to replace an unknown agent reference: %+v", plan)
	}
	changes, _ := repairConfiguredTools(cfg, cfg, map[string]agentState{}, TerminalTools{}, toolRepairDecisions{}, nil)
	for _, change := range changes {
		testassert.NotContains(t, change, "newagent", "repair changed an unknown agent reference: %s", change)
	}
	testassert.Eq(t, cfg.KanbanAgent, "newagent")
	testassert.Eq(t, cfg.ChatAgent, "newagent")
	testassert.Eq(t, cfg.Reviewers["large"]["PMQA"], "newagent")
}

// attachProject opens a Project-tab session over an overlay file.
func attachProject(t *testing.T, cfg *config.Config, overlay map[string]any) (*Session, string) {
	t.Helper()
	session := mustSession(t, cfg)
	dir := t.TempDir()
	loc := config.OverlayLocation{ProjectRoot: dir, Path: filepath.Join(dir, config.OverlayFilename), Exists: true}
	testkit.WriteConfig(t, loc.Path, overlay)
	testassert.NoErr(t, session.AttachOverlay(loc, mustReadOverlay(t, loc.Path)))
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	return session, loc.Path
}

func TestOptionsEditsDoNotClearUnknownOverlayContent(t *testing.T) {
	_, cfg := futureScope(t)
	overlay := map[string]any{
		"kanban_agents": map[string]any{"large": "newagent"},
		"models":        map[string]any{"kanban": map[string]any{"newagent": map[string]any{"large_model": "m", "large_effort": "high"}}},
		"tui":           map[string]any{"refresh": 45},
	}
	session, path := attachProject(t, cfg, overlay)
	// Switching away from the unknown agent must not delete its model overrides.
	session.SetExecutionAgent("large", "codex")
	saveSession(t, session)
	assertOverlayEq(t, testkit.ReadJSON[map[string]any](t, path), "m", "models", "kanban", "newagent", "large_model")
	// Restoring the execution page clears known overrides and keeps the unknown ones.
	testassert.NoErr(t, session.RestoreSection("execution"))
	saveSession(t, session)
	saved := testkit.ReadJSON[map[string]any](t, path)
	assertOverlayEq(t, saved, "high", "models", "kanban", "newagent", "large_effort")
	testassert.False(t, testassert.OkOf(config.OverlayGet(saved, "kanban_agents", "large")), "restoring the page kept a known override: %v", saved)
}

// Restoring a page keeps unknown overlay content as the overlay holds it, not as the
// merge with the scope file shows it.
func TestRestoreKeepsTheOverlaysOwnUnknownValues(t *testing.T) {
	path, _ := futureScope(t)
	scope := testkit.ReadJSON[map[string]any](t, path)
	config.OverlaySet(scope, "scope-large", "models", "kanban", "newagent", "large_model")
	testkit.WriteConfig(t, path, scope)
	overlay := map[string]any{"models": map[string]any{"kanban": map[string]any{"newagent": map[string]any{"small_model": "own"}}}}
	session, overlayPath := attachProject(t, mustLoad(t, false), overlay)
	testassert.NoErr(t, session.RestoreSection("execution"))
	saveSession(t, session)
	saved := testkit.ReadJSON[map[string]any](t, overlayPath)
	assertOverlayEq(t, saved, "own", "models", "kanban", "newagent", "small_model")
	testassert.False(t, testassert.OkOf(config.OverlayGet(saved, "models", "kanban", "newagent", "large_model")), "a scope value was copied into the overlay: %v", saved)
}

func TestOptionsOffersNoModelFieldsForUnknownAgents(t *testing.T) {
	_, cfg := futureScope(t)
	session := mustSession(t, cfg)
	testassert.Len(t, session.ExecutionModelFieldsFor("large"), 0)
	testassert.Len(t, session.ChatModelFieldsFor(), 0)
	testassert.Len(t, session.ReviewModelFieldsFor("PMQA", "large"), 0)
}

func TestEditingTheSmallScaleLeavesKanbanAgentAlone(t *testing.T) {
	_, cfg := futureScope(t)
	session := mustSession(t, cfg)
	session.SetExecutionAgent("standard", "claude")
	testassert.Eq(t, session.Config.KanbanAgent, "newagent", "kanban_agent was overwritten")
	// Editing the hard tier leaves a kanban_agent that names an unknown agent alone,
	// whether it equals the replaced value or not.
	session.Config.KanbanAgent = "independentagent"
	session.SetExecutionAgent("hard", "claude")
	testassert.Eq(t, session.Config.KanbanAgent, "independentagent", "an independent kanban_agent was overwritten")
	session.Config.KanbanAgent = "newagent"
	session.Config.KanbanAgents["hard"] = "newagent"
	session.SetExecutionAgent("hard", "codex")
	testassert.Eq(t, session.Config.KanbanAgent, "newagent", "an unknown kanban_agent was overwritten by a tier edit")
	session.Config.KanbanAgent = "claude"
	session.Config.KanbanAgents["hard"] = "claude"
	session.SetExecutionAgent("hard", "codex")
	testassert.Eq(t, session.Config.KanbanAgent, "codex", "a mirroring kanban_agent must follow the hard tier")
	// Editing frontier or routine must not change kanban_agent.
	session.SetExecutionAgent("frontier", "claude")
	session.SetExecutionAgent("routine", "claude")
	testassert.Eq(t, session.Config.KanbanAgent, "codex", "non-hard tier overwrote kanban_agent")
}

// Saving a config whose agent entry held a retired install_rules key beside an unknown section
// drops install_rules, keeps the unknown section, and lets a second save in the same session succeed.
func TestOptionsSaveDropsLegacyInstallRulesAndKeepsUnknownSections(t *testing.T) {
	isolateOverlay(t)
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, path)
	doc := defaultConfigDoc(t)
	doc["agents"] = map[string]any{
		"codex":  map[string]any{"path": "codex"},
		"claude": map[string]any{"install_rules": false, "session": map[string]any{"Mode": "generated"}},
	}
	testkit.WriteConfig(t, path, doc)
	session := mustSession(t, mustLoad(t, false))
	session.SetTUIField("theme", "light")
	saveSession(t, session)
	saved := testkit.ReadJSON[map[string]any](t, path)
	assertOverlayEq(t, saved, "generated", "agents", "claude", "session", "Mode")
	testassert.False(t, testassert.OkOf(config.OverlayGet(saved, "agents", "claude", "install_rules")), "retired install_rules survived: %v", saved["agents"])
	session.SetTUIField("theme", "dark")
	saveSession(t, session)
}
