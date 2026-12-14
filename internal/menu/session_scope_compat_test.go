package menu

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

// codeModeSession is a Global-tab session over a scope file that holds agents.
func codeModeSession(t *testing.T, agents map[string]any) (*Session, string, string) {
	t.Helper()
	scope := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, scope)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete, cfg.Language = true, "en"
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	if agents != nil {
		var doc map[string]any
		data, _ := os.ReadFile(scope)
		testassert.NoErr(t, json.Unmarshal(data, &doc))
		doc["agents"] = agents
		data, _ = json.Marshal(doc)
		testassert.NoErr(t, os.WriteFile(scope, data, 0o600))
	}
	loaded, err := config.LoadScope(false)
	testassert.NoErr(t, err)
	session, err := NewSessionForTest(loaded)
	testassert.NoErr(t, err)
	dir := t.TempDir()
	loc := config.OverlayLocation{ProjectRoot: dir, Path: filepath.Join(dir, config.OverlayFilename)}
	testassert.NoErr(t, session.AttachOverlay(loc, nil))
	return session, scope, loc.Path
}

func savedAgents(t *testing.T, path string) map[string]any {
	t.Helper()
	var doc map[string]any
	data, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	testassert.NoErr(t, json.Unmarshal(data, &doc))
	agents, _ := doc["agents"].(map[string]any)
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
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	after := savedAgents(t, scope)
	claude, _ := after["claude"].(map[string]any)
	testassert.Eq[any](t, claude["executor_code_mode"], true, "the switch was not saved: %v", after)
	delete(claude, "executor_code_mode")
	testassert.DeepEq(t, before, after, "a Code Mode save changed agents.*:\nbefore %v\nafter  %v", before, after)
}

// Without an agents.claude entry the save creates one that holds only the key,
// and turning the switch off again removes that entry.
func TestOptionsCreateACodeModeOnlyClaudeEntry(t *testing.T) {
	session, scope, _ := codeModeSession(t, map[string]any{"codex": map[string]any{"path": filepath.Join(t.TempDir(), "codex")}})
	session.SetExecutorCodeMode(true)
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	agents := savedAgents(t, scope)
	if !reflect.DeepEqual(agents["claude"], map[string]any{"executor_code_mode": true}) {
		t.Fatalf("claude entry=%v", agents["claude"])
	}
	session.SetExecutorCodeMode(false)
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	if agents := savedAgents(t, scope); agents["claude"] != nil || agents["codex"] == nil {
		t.Fatalf("agents after turning the switch off=%v", agents)
	}
}

// The Project tab never writes the host switch into the overlay.
func TestProjectTabNeverWritesCodeMode(t *testing.T) {
	session, scope, overlay := codeModeSession(t, nil)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	session.SetExecutorCodeMode(true)
	session.SetExtendedLaunchTimeouts(true)
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	data, err := os.ReadFile(overlay)
	testassert.NoErr(t, err)
	var doc map[string]any
	testassert.NoErr(t, json.Unmarshal(data, &doc))
	if _, found := doc["agents"]; found || doc["extended_launch_timeouts"] != true {
		t.Fatalf("overlay=%s", data)
	}
	if savedAgents(t, scope) != nil || session.ScopeDirty {
		t.Fatalf("the Project tab edit reached the scope: dirty=%t agents=%v", session.ScopeDirty, savedAgents(t, scope))
	}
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
	saved, err := config.LoadScope(true)
	testassert.NoErr(t, err)
	if got := config.PolicyValuesOf(saved); !jsonEqual(t, got, want) {
		t.Fatalf("config.json holds the policy values %+v, want the file values %+v", got, want)
	}
}

func TestOptionsShowTheServerPolicyAndSaveHostValuesOnly(t *testing.T) {
	session, _ := tempOverlaySession(t)
	fileValues := config.PolicyValuesOf(session.Config)
	session.AttachPolicy(serverPolicy(3))
	if session.Config.Git.BranchMode != "main-only" || session.Config.Issue.ResultOnDone != "ask" || session.Config.AgentLanguage != "zh-CN" {
		t.Fatalf("the panel shows %+v, not the server policy", config.PolicyValuesOf(session.Config))
	}
	if label := session.PolicyLabel("git", "branch_mode"); !strings.Contains(label, "3") {
		t.Fatalf("policy label %q does not name revision 3", label)
	}
	if label := session.PolicyLabel("launcher"); label != "" {
		t.Fatalf("a host value carries the policy label %q", label)
	}
	testassert.NoErr(t, session.SetIssueResultOnDone("off"))
	if !session.PolicyDirty() || session.ScopeDirty || !session.HasUnsaved() {
		t.Fatalf("a policy edit: policy dirty %v, scope dirty %v", session.PolicyDirty(), session.ScopeDirty)
	}
	session.SetExtendedLaunchTimeouts(true)
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	requireFileValues(t, fileValues)
	saved, _ := config.LoadScope(true)
	testassert.True(t, saved.ExtendedLaunchTimeouts, "the host value of the same save was not written")
	if session.Config.Issue.ResultOnDone != "off" || !session.PolicyDirty() {
		t.Fatalf("after the file save the panel shows %q, dirty %v", session.Config.Issue.ResultOnDone, session.PolicyDirty())
	}
	expected, values, err := session.PolicyWrite()
	testassert.False(t, err != nil || expected != 3, "policy write expects revision %d: %v", expected, err)
	for _, want := range []string{`"result_on_done":"off"`, `"branch_mode":"main-only"`, `"future_option":true`, `"future":{"knob":"x"}`} {
		testassert.Contains(t, string(values), want, "policy write %s lacks %s", values, want)
	}
	testassert.NotContains(t, string(values), `"rules"`, "policy write %s keeps the retired rules key", values)
	session.AcceptPolicyWrite(config.PolicySnapshot{Epoch: "e1", Revision: 4, Values: values})
	if session.PolicyDirty() || session.PolicyRevision() != 4 || session.HasUnsaved() {
		t.Fatalf("after the write: dirty %v, revision %d", session.PolicyDirty(), session.PolicyRevision())
	}
}

func TestOptionsProjectTabKeepsPolicyEditsOutOfTheOverlay(t *testing.T) {
	session, overlay := tempOverlaySession(t)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	session.AttachPolicy(serverPolicy(2))
	testassert.NoErr(t, session.SetGitBranchMode("main-develop"))
	testassert.False(t, session.OverlayDirty, "a policy edit marked the overlay dirty")
	// A host edit rebuilds the merged buffer; the policy stays on display.
	session.SetExtendedLaunchTimeouts(true)
	if session.Config.Git.BranchMode != "main-develop" || session.Config.Issue.ResultOnDone != "ask" {
		t.Fatalf("after a host edit the panel shows %+v", config.PolicyValuesOf(session.Config))
	}
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	data, err := os.ReadFile(overlay)
	testassert.NoErr(t, err)
	for _, key := range config.PolicyKeys {
		testassert.NotContains(t, string(data), `"`+key+`"`, "the overlay %s holds the policy key %s", data, key)
	}
	testassert.
		// The Global tab shows the same server values.
		NoErr(t, session.SetTarget(config.TargetScope))
	if session.Config.Git.BranchMode != "main-develop" || session.Config.AgentLanguage != "zh-CN" {
		t.Fatalf("the Global tab shows %+v", config.PolicyValuesOf(session.Config))
	}
}

func TestOptionsKeepPolicyEditsWhenTheServerChanges(t *testing.T) {
	session, _ := tempOverlaySession(t)
	session.AttachPolicy(serverPolicy(3))
	// Without edits a newer policy replaces the shown one and the expected revision.
	if session.AttachPolicy(serverPolicy(4)) || session.PolicyRevision() != 4 {
		t.Fatalf("a refresh without edits left revision %d", session.PolicyRevision())
	}
	testassert.NoErr(t, session.SetGitBranchMode("main-develop"))
	testassert.True(t, session.AttachPolicy(serverPolicy(5)), "a newer policy during an edit was not reported")
	if session.PolicyRevision() != 4 || session.PolicyChangedOnServer() != 5 || session.Config.Git.BranchMode != "main-develop" {
		t.Fatalf("the edit moved: revision %d, newer %d, branch %s", session.PolicyRevision(), session.PolicyChangedOnServer(), session.Config.Git.BranchMode)
	}
	// After a refused write the panel drops the edit and shows the server values.
	session.ResetPolicy(serverPolicy(5))
	if session.PolicyDirty() || session.PolicyRevision() != 5 || session.Config.Git.BranchMode != "main-only" || session.PolicyChangedOnServer() != 0 {
		t.Fatalf("after the reset: dirty %v, revision %d, branch %s", session.PolicyDirty(), session.PolicyRevision(), session.Config.Git.BranchMode)
	}
}

func TestOptionsWithoutAPolicyKeepTheFileBehavior(t *testing.T) {
	session, _ := tempOverlaySession(t)
	session.AttachPolicy(config.PolicySnapshot{})
	testassert.False(t, session.PolicyBacked(), "an unset policy backs the panel")
	if label := session.PolicyLabel("git", "branch_mode"); !strings.Contains(label, "kander policy init") {
		t.Fatalf("unset policy label %q", label)
	}
	testassert.NoErr(t, session.SetGitBranchMode("main-only"))
	testassert.False(t, !session.ScopeDirty || session.PolicyDirty(), "an edit without a policy did not go to the file")
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	if saved, _ := config.LoadScope(true); saved.Git.BranchMode != "main-only" {
		t.Fatalf("config.json holds %q", saved.Git.BranchMode)
	}
	// A session of no server project shows no policy label at all.
	plain, _ := tempOverlaySession(t)
	if label := plain.PolicyLabel("git", "branch_mode"); label != "" {
		t.Fatalf("an unbound session labels %q", label)
	}
}

func jsonEqual(t *testing.T, a, b any) bool {
	t.Helper()
	left, err := json.Marshal(a)
	testassert.NoErr(t, err)
	right, err := json.Marshal(b)
	testassert.NoErr(t, err)
	return string(left) == string(right)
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
		open: func(t *testing.T, existing *config.Config) *Session {
			t.Helper()
			session, err := NewSessionForTest(existing)
			testassert.NoErr(t, err)
			return session
		},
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
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	return path
}

func requireScopeSections(t *testing.T, path string) {
	t.Helper()
	saved := readDoc(t, path)
	for _, want := range []struct {
		path  []string
		value string
	}{
		{[]string{"server", "url"}, "http://127.0.0.1:7979"},
		{[]string{"project", "name"}, "kander"},
		{[]string{"host", "name"}, "devbox"},
		{[]string{"git", "branch_mode"}, config.GitBranchModeMainOnly},
		{[]string{"issue", "result_on_done"}, "off"},
	} {
		if got, _ := config.OverlayGet(saved, want.path...); got != want.value {
			t.Errorf("config.json holds %v at %v, want %q", got, want.path, want.value)
		}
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
				existing, err := config.LoadScope(true)
				testassert.NoErr(t, err)
				session := opener.open(t, existing)
				testassert.
					// Without a server policy the panel shows the file values of both workflow options.
					False(t, session.PolicyBacked(), "the session is backed by a policy")
				if got := session.Config; got.Git.BranchMode != config.GitBranchModeMainOnly || got.Issue.ResultOnDone != "off" ||
					got.Server != existing.Server || got.Project != existing.Project || got.Host != existing.Host {
					t.Fatalf("the edit buffer differs from the file: git %+v issue %+v server %+v project %+v host %+v",
						got.Git, got.Issue, got.Server, got.Project, got.Host)
				}
				// An unrelated edit.
				session.SetLauncher("foreground")
				testassert.NoErr(t, testassert.ErrOf(saver.save(session)))
				requireScopeSections(t, path)
				if saved := readDoc(t, path); saved["launcher"] != "foreground" {
					t.Fatalf("the launcher edit was not written: %v", saved["launcher"])
				}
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
			existing, err := config.LoadScope(true)
			testassert.NoErr(t, err)
			session := opener.open(t, existing)
			testassert.NoErr(t, session.SetGitBranchMode(config.GitBranchModeMainDevelop))
			testassert.NoErr(t, session.SetIssueResultOnDone("ask"))
			testassert.NoErr(t, testassert.ErrOf(session.Save()))
			saved := readDoc(t, path)
			if got, _ := config.OverlayGet(saved, "git", "branch_mode"); got != config.GitBranchModeMainDevelop {
				t.Errorf("git.branch_mode is %v after the edit", got)
			}
			if got, _ := config.OverlayGet(saved, "issue", "result_on_done"); got != "ask" {
				t.Errorf("issue.result_on_done is %v after the edit", got)
			}
			for _, want := range []struct {
				path  []string
				value string
			}{
				{[]string{"server", "url"}, "http://127.0.0.1:7979"},
				{[]string{"project", "name"}, "kander"},
				{[]string{"host", "name"}, "devbox"},
			} {
				if got, _ := config.OverlayGet(saved, want.path...); got != want.value {
					t.Errorf("config.json holds %v at %v, want %q", got, want.path, want.value)
				}
			}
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
			existing, err := config.LoadScope(true)
			testassert.NoErr(t, err)
			session := opener.open(t, existing)
			session.AttachPolicy(serverPolicy(3))
			session.SetLauncher("foreground")
			testassert.NoErr(t, testassert.ErrOf(session.Save()))
			requireScopeSections(t, path)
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
	base := config.DefaultConfig()
	base.WelcomeComplete = true
	base.Language = "en"
	data, err := json.Marshal(base)
	testassert.NoErr(t, err)
	var doc map[string]any
	testassert.NoErr(t, json.Unmarshal(data, &doc))
	doc["future_top"] = map[string]any{"enabled": true}
	doc["kanban_agent"] = "newagent"
	doc["kanban_agents"] = map[string]any{"large": "newagent", "small": "codex"}
	doc["chat_agent"] = "newagent"
	reviewers := doc["reviewers"].(map[string]any)
	reviewers["large"].(map[string]any)["PMQA"] = "newagent"
	config.OverlaySet(doc, map[string]any{"large_model": "m"}, "models", "kanban", "newagent")
	config.OverlaySet(doc, "x", "tui", "future")
	writeDoc(t, path, doc)
	cfg, err := config.Load(false)
	testassert.NoErr(t, err, "a configuration with unknown content must load")
	return path, cfg
}

func writeDoc(t *testing.T, path string, doc map[string]any) {
	t.Helper()
	data, err := json.Marshal(doc)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(path, data, 0o600))
}

func readDoc(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	var doc map[string]any
	testassert.NoErr(t, json.Unmarshal(data, &doc))
	return doc
}

func TestOptionsShowAndKeepUnknownAgentReferences(t *testing.T) {
	path, cfg := futureScope(t)
	session, err := NewSessionForTest(cfg)
	testassert.NoErr(t, err)
	for name, choices := range map[string][]Choice{
		"execution": session.ExecutionChoicesFor("newagent"),
		"reviewer":  session.ReviewerChoicesFor("newagent"),
	} {
		var current *Choice
		for i := range choices {
			if choices[i].Value == "newagent" {
				current = &choices[i]
			}
		}
		testassert.False(t, current == nil || current.Label == "", "%s: the unknown agent must stay selectable under its own name: %+v", name, choices)
	}
	// Editing another field must not touch the unknown references.
	session.SetTUIField("theme", "dark")
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	saved := readDoc(t, path)
	if saved["kanban_agent"] != "newagent" || saved["chat_agent"] != "newagent" {
		t.Fatalf("unknown references changed: %v %v", saved["kanban_agent"], saved["chat_agent"])
	}
	if got, _ := config.OverlayGet(saved, "kanban_agents", "hard"); got != "newagent" {
		t.Fatalf("kanban_agents.hard=%v", got)
	}
	if got, _ := config.OverlayGet(saved, "kanban_agents", "frontier"); got != "newagent" {
		t.Fatalf("kanban_agents.frontier=%v", got)
	}
	if got, _ := config.OverlayGet(saved, "reviewers", "large", "PMQA"); got != "newagent" {
		t.Fatalf("reviewers.large.PMQA=%v", got)
	}
	for _, p := range [][]string{{"future_top", "enabled"}, {"tui", "future"}, {"models", "kanban", "newagent", "large_model"}} {
		testassert.True(t, testassert.OkOf(config.OverlayGet(saved, p...)), "Options save lost %v", p)
	}
	if got, _ := config.OverlayGet(saved, "tui", "theme"); got != "dark" {
		t.Fatalf("the edit was not saved: %v", got)
	}
}

func TestOptionsProjectSaveKeepsUnknownOverlayKeys(t *testing.T) {
	_, cfg := futureScope(t)
	session, err := NewSessionForTest(cfg)
	testassert.NoErr(t, err)
	dir := t.TempDir()
	loc := config.OverlayLocation{ProjectRoot: dir, Path: filepath.Join(dir, config.OverlayFilename), Exists: true}
	overlay := map[string]any{
		"future_overlay": map[string]any{"a": 1},
		"tui":            map[string]any{"refresh": 45, "future": "y"},
		"kanban_agents":  map[string]any{"small": "otheragent"},
	}
	writeDoc(t, loc.Path, overlay)
	raw, err := config.ReadOverlayFile(loc.Path)
	testassert.NoErr(t, err, "an overlay with unknown keys must read")
	testassert.NoErr(t, session.AttachOverlay(loc, raw), "an overlay with unknown keys must attach")
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	session.SetTUIField("theme", "dark")
	testassert.NoErr(t, testassert.ErrOf(session.Save()), "an overlay with unknown keys must be saveable")
	saved := readDoc(t, loc.Path)
	for _, p := range [][]string{{"future_overlay", "a"}, {"tui", "future"}, {"tui", "refresh"}, {"kanban_agents", "standard"}, {"kanban_agents", "routine"}} {
		testassert.True(t, testassert.OkOf(config.OverlayGet(saved, p...)), "overlay save lost %v: %v", p, saved)
	}
	if got, _ := config.OverlayGet(saved, "kanban_agents", "standard"); got != "otheragent" {
		t.Fatalf("an unknown agent reference in the overlay changed: %v", got)
	}
	if got, _ := config.OverlayGet(saved, "tui", "theme"); got != "dark" {
		t.Fatalf("the edit was not saved: %v", got)
	}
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
	testassert.False(t, cfg.KanbanAgent != "newagent" || cfg.ChatAgent != "newagent" || cfg.Reviewers["large"]["PMQA"] != "newagent", "references changed: %+v", cfg)
}

// attachProject opens a Project-tab session over an overlay file.
func attachProject(t *testing.T, cfg *config.Config, overlay map[string]any) (*Session, string) {
	t.Helper()
	session, err := NewSessionForTest(cfg)
	testassert.NoErr(t, err)
	dir := t.TempDir()
	loc := config.OverlayLocation{ProjectRoot: dir, Path: filepath.Join(dir, config.OverlayFilename), Exists: true}
	writeDoc(t, loc.Path, overlay)
	raw, err := config.ReadOverlayFile(loc.Path)
	testassert.NoErr(t, err)
	testassert.NoErr(t, session.AttachOverlay(loc, raw))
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
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	saved := readDoc(t, path)
	if got, _ := config.OverlayGet(saved, "models", "kanban", "newagent", "large_model"); got != "m" {
		t.Fatalf("switching the agent cleared the unknown agent's overrides: %v", saved)
	}
	testassert.
		// Restoring the execution page clears known overrides and keeps the unknown ones.
		NoErr(t, session.RestoreSection("execution"))
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	saved = readDoc(t, path)
	if got, _ := config.OverlayGet(saved, "models", "kanban", "newagent", "large_effort"); got != "high" {
		t.Fatalf("restoring the page cleared unknown content: %v", saved)
	}
	testassert.False(t, testassert.OkOf(config.OverlayGet(saved, "kanban_agents", "large")), "restoring the page kept a known override: %v", saved)
}

// Restoring a page keeps unknown overlay content as the overlay holds it, not as the
// merge with the scope file shows it.
func TestRestoreKeepsTheOverlaysOwnUnknownValues(t *testing.T) {
	path, cfg := futureScope(t)
	scope := readDoc(t, path)
	config.OverlaySet(scope, "scope-large", "models", "kanban", "newagent", "large_model")
	writeDoc(t, path, scope)
	cfg, err := config.Load(false)
	testassert.NoErr(t, err)
	overlay := map[string]any{"models": map[string]any{"kanban": map[string]any{"newagent": map[string]any{"small_model": "own"}}}}
	session, overlayPath := attachProject(t, cfg, overlay)
	testassert.NoErr(t, session.RestoreSection("execution"))
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	saved := readDoc(t, overlayPath)
	if got, _ := config.OverlayGet(saved, "models", "kanban", "newagent", "small_model"); got != "own" {
		t.Fatalf("the overlay's own value was lost: %v", saved)
	}
	testassert.False(t, testassert.OkOf(config.OverlayGet(saved, "models", "kanban", "newagent", "large_model")), "a scope value was copied into the overlay: %v", saved)
}

func TestOptionsOffersNoModelFieldsForUnknownAgents(t *testing.T) {
	_, cfg := futureScope(t)
	session, err := NewSessionForTest(cfg)
	testassert.NoErr(t, err)
	if got := session.ExecutionModelFieldsFor("large"); len(got) != 0 {
		t.Fatalf("execution fields for an unknown agent: %+v", got)
	}
	if got := session.ChatModelFieldsFor(); len(got) != 0 {
		t.Fatalf("chat fields for an unknown agent: %+v", got)
	}
	if got := session.ReviewModelFieldsFor("PMQA", "large"); len(got) != 0 {
		t.Fatalf("review fields for an unknown reviewer: %+v", got)
	}
}

func TestEditingTheSmallScaleLeavesKanbanAgentAlone(t *testing.T) {
	_, cfg := futureScope(t)
	session, err := NewSessionForTest(cfg)
	testassert.NoErr(t, err)
	session.SetExecutionAgent("standard", "claude")
	testassert.Eq(t, session.Config.KanbanAgent, "newagent", "kanban_agent was overwritten: %q", session.Config.KanbanAgent)
	// Editing the hard tier leaves a kanban_agent that names an unknown agent alone,
	// whether it equals the replaced value or not.
	session.Config.KanbanAgent = "independentagent"
	session.SetExecutionAgent("hard", "claude")
	testassert.Eq(t, session.Config.KanbanAgent, "independentagent", "an independent kanban_agent was overwritten: %q", session.Config.KanbanAgent)
	session.Config.KanbanAgent = "newagent"
	session.Config.KanbanAgents["hard"] = "newagent"
	session.SetExecutionAgent("hard", "codex")
	testassert.Eq(t, session.Config.KanbanAgent, "newagent", "an unknown kanban_agent was overwritten by a tier edit: %q", session.Config.KanbanAgent)
	session.Config.KanbanAgent = "claude"
	session.Config.KanbanAgents["hard"] = "claude"
	session.SetExecutionAgent("hard", "codex")
	testassert.Eq(t, session.Config.KanbanAgent, "codex", "a mirroring kanban_agent must follow the hard tier: %q", session.Config.KanbanAgent)
	// Editing frontier or routine must not change kanban_agent.
	session.SetExecutionAgent("frontier", "claude")
	session.SetExecutionAgent("routine", "claude")
	testassert.Eq(t, session.Config.KanbanAgent, "codex", "non-hard tier overwrote kanban_agent: %q", session.Config.KanbanAgent)
}

// Saving a config whose agent entry held a retired install_rules key beside an unknown section
// drops install_rules, keeps the unknown section, and lets a second save in the same session succeed.
func TestOptionsSaveDropsLegacyInstallRulesAndKeepsUnknownSections(t *testing.T) {
	isolateOverlay(t)
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, path)
	base := config.DefaultConfig()
	base.WelcomeComplete = true
	base.Language = "en"
	data, err := json.Marshal(base)
	testassert.NoErr(t, err)
	var doc map[string]any
	testassert.NoErr(t, json.Unmarshal(data, &doc))
	doc["agents"] = map[string]any{
		"codex":  map[string]any{"path": "codex"},
		"claude": map[string]any{"install_rules": false, "session": map[string]any{"Mode": "generated"}},
	}
	writeDoc(t, path, doc)
	cfg, err := config.Load(false)
	testassert.NoErr(t, err)
	session, err := NewSessionForTest(cfg)
	testassert.NoErr(t, err)
	session.SetTUIField("theme", "light")
	testassert.NoErr(t, testassert.ErrOf(session.Save()), "the first save")
	saved := readDoc(t, path)
	if got, _ := config.OverlayGet(saved, "agents", "claude", "session", "Mode"); got != "generated" {
		t.Fatalf("the unknown content of the entry was lost: %v", got)
	}
	if _, ok := config.OverlayGet(saved, "agents", "claude", "install_rules"); ok {
		t.Fatalf("retired install_rules survived the save: %v", saved["agents"])
	}
	session.SetTUIField("theme", "dark")
	testassert.NoErr(t, testassert.ErrOf(session.Save()), "the second save in the same session was refused")
}
