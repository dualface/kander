package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// withTempAgentDir installs a temporary global agents directory for the test
// and restores the test-isolated empty AgentDefinitionDirs on cleanup.
func withTempAgentDir(t *testing.T) (shareDir, agentsDir string) {
	t.Helper()
	shareDir = t.TempDir()
	agentsDir = filepath.Join(shareDir, AgentDefinitionsDirName)
	testassert.NoErr(t, os.MkdirAll(agentsDir, 0o755))
	prev := AgentDefinitionDirs
	AgentDefinitionDirs = func() []AgentDefinitionDir {
		return []AgentDefinitionDir{{Source: AgentSourceGlobal, Root: shareDir, Path: agentsDir}}
	}
	ReloadAgentDefinitions()
	t.Cleanup(func() {
		AgentDefinitionDirs = prev
		ReloadAgentDefinitions()
	})
	return shareDir, agentsDir
}

func writeAgentJSON(t *testing.T, dir, name string, doc map[string]any) string {
	t.Helper()
	p := filepath.Join(dir, name+".json")
	testkit.WriteConfig(t, p, doc)
	return p
}

func minimalExternalAgentDoc(name string) map[string]any {
	return map[string]any{
		"schema_version": 2,
		"name":           name,
		"display_name":   "Custom " + name,
		"path":           name + "-bin",
		"args":           map[string]any{"start": []string{"--model", "{model}", "--effort", "{effort}"}, "resume": []string{"--resume", "{session}"}},
		"session":        map[string]any{"mode": "generated"},
		"env":            map[string]string{"MY_FLAG": "1"},
		"models": map[string]any{
			"defaults":       map[string]any{"large_model": "custom-large", "small_model": "custom-small", "large_effort": "high", "small_effort": "medium"},
			"choices":        []any{map[string]any{"id": "custom-large", "efforts": []string{"medium", "high"}}, map[string]any{"id": "custom-small"}},
			"effort_choices": []string{"low", "medium", "high"},
		},
		"rules":       map[string]any{"project": "CUSTOM.md"},
		"config_home": map[string]any{"default": ".custom-agent", "env": []any{map[string]any{"name": "CUSTOM_AGENT_HOME"}}},
	}
}

func TestBuiltinLegacyGlobalRulesUnderConfigHome(t *testing.T) {
	for _, name := range EmbeddedAgentNames() {
		target, ok := builtinLegacyTarget(name)
		testassert.True(t, ok, "%s missing from builtinLegacyGlobalRules", name)
		testassert.True(t, strings.HasPrefix(target.GlobalRulesPath, target.ConfigHomeDefault+"/"), "%s: global %q not under %q/", name, target.GlobalRulesPath, target.ConfigHomeDefault)
	}
	testassert.DeepEq(t, ReviewWindowsReadGroups("codex"), []string{"CodexSandboxUsers"})
	testassert.Nil(t, ReviewWindowsReadGroups("claude"), "claude read groups")
}

func TestRegistryExternalAgentFullMetadataAndDefaults(t *testing.T) {
	_, dir := withTempAgentDir(t)
	doc := minimalExternalAgentDoc("myagent")
	doc["args"].(map[string]any)["review"] = []string{"--review", "--model", "{model}", "{instruction}"}
	doc["review"] = map[string]any{
		"last_message_report": true, "cwd": "root", "output_name": "out.txt", "stdin": "none",
		"path": "myagent-review", "output": map[string]any{"source": "stdout", "parse": "raw"},
	}
	writeAgentJSON(t, dir, "myagent", doc)
	testassert.True(t, HasAgent("myagent"), "myagent not found in registry")
	testassert.True(t, slices.Contains(AgentNames(), "myagent"), "AgentNames=%v", AgentNames())
	testassert.Eq(t, AgentDisplayName("myagent"), "Custom myagent")
	testassert.True(t, AgentSupportsEffort("myagent"), "myagent should infer supports_effort=true from args.start {effort}")
	testassert.True(t, ReviewLastMessageReport("myagent"))
	testassert.Eq(t, ReviewExecutable("myagent"), "myagent-review")
	choices := ModelChoices("myagent")
	testassert.Len(t, choices, 2)
	testassert.Eq(t, choices[0].ID, "custom-large")
	testassert.DeepEq(t, EffortChoices("myagent", "custom-large"), []string{"medium", "high"})
	testassert.DeepEq(t, EffortChoices("myagent", "custom-small"), []string{"low", "medium", "high"})

	spec, ok := RulesSpec("myagent")
	testassert.True(t, ok)
	testassert.False(t, spec.Project != "CUSTOM.md" || spec.Integration != "markdown-reference" || spec.ConfigHome != ".custom-agent", "RulesSpec=%+v", spec)
	testassert.Len(t, spec.ConfigEnv, 1)
	testassert.Eq(t, spec.ConfigEnv[0].Name, "CUSTOM_AGENT_HOME")

	def, ok := LookupAgent("myagent")
	testassert.True(t, ok)
	testassert.Eq(t, def.DefinitionDir, filepath.Clean(dir))
	testassert.Eq(t, def.Env["MY_FLAG"], "1")

	// DefaultModels must include myagent in Kanban, Review (with default "high" effort), and Chat.
	models := DefaultModels()
	km := models.Kanban["myagent"]
	testassert.False(t, km["hard_model"] != "custom-large" || km["frontier_model"] != "custom-large" || km["standard_model"] != "custom-small" || km["routine_model"] != "custom-small", "Kanban=%v", km)
	testassert.Eq(t, models.Review["myagent"]["effort"], "high")
	testassert.Eq(t, models.Chat["myagent"]["model"], "custom-large")
	testassert.Eq(t, models.Chat["myagent"]["effort"], "high")

	// An external agent without review template must NOT appear in DefaultModels().Review.
	writeAgentJSON(t, dir, "exec-only", minimalExternalAgentDoc("exec-only"))
	models = DefaultModels()
	testassert.NoKey(t, models.Review, "exec-only", "exec-only without review template appeared in Review")
	testassert.HasKey(t, models.Kanban, "exec-only")
	testassert.HasKey(t, models.Chat, "exec-only")
}

func TestRegistryOverrideAndCorruptFallback(t *testing.T) {
	_, dir := withTempAgentDir(t)

	// Corrupt override of built-in "codex" must be recorded and ignored; built-in codex stays active.
	corruptPath := filepath.Join(dir, "codex.json")
	testkit.WriteFile(t, corruptPath, `{"schema_version":2,"name":"codex","review_windows_read_groups":["Everyone"]}`)
	testassert.Eq(t, AgentDisplayName("codex"), "Codex", "corrupt override broke codex")
	inv := AgentDefinitionInventory()
	testassert.True(t, slices.ContainsFunc(inv, func(r AgentDefinitionReport) bool {
		return r.Source == AgentSourceEmbedded && r.Name == "codex" && r.Active
	}), "embedded fallback missing: %+v", inv)
	testassert.True(t, slices.ContainsFunc(inv, func(r AgentDefinitionReport) bool {
		return r.Source == AgentSourceGlobal && r.Path == corruptPath && r.Err != nil && !r.Active
	}), "global error missing: %+v", inv)

	// Valid override of built-in "codex" replaces it as a whole while builtin_internal.go stays immutable.
	override := minimalExternalAgentDoc("codex")
	override["display_name"] = "Custom Codex"
	override["path"] = "my-codex"
	override["config_home"] = map[string]any{"default": ".my-codex"}
	writeAgentJSON(t, dir, "codex", override)
	testassert.Eq(t, AgentDisplayName("codex"), "Custom Codex")
	testassert.Eq(t, AgentPath("codex"), "my-codex")
	// Legacy global cleanup metadata remains immutable from builtin_internal.go.
	spec, _ := RulesSpec("codex")
	testassert.False(t, spec.ConfigHome != ".my-codex" || spec.LegacyConfigHome != ".codex" || spec.Global != ".codex/AGENTS.md", "RulesSpec=%+v", spec)
	testassert.DeepEq(t, ReviewWindowsReadGroups("codex"), []string{"CodexSandboxUsers"})
}

func TestRegistryStrictRejections(t *testing.T) {
	_, dir := withTempAgentDir(t)
	cases := map[string]string{
		"badjson":     `{not json`,
		"v1schema":    `{"schema_version":1,"name":"v1schema","path":"x","args":{"start":[],"resume":[]},"session":{"mode":"generated"}}`,
		"mismatch":    `{"schema_version":2,"name":"other","path":"x","args":{"start":[],"resume":[]},"session":{"mode":"generated"}}`,
		"missingname": `{"schema_version":2,"path":"x","args":{"start":[],"resume":[]},"session":{"mode":"generated"}}`,
		"withdialect": `{"schema_version":2,"name":"withdialect","dialect":"claude","path":"x","args":{"start":[],"resume":[]},"session":{"mode":"generated"}}`,
		"withacl":     `{"schema_version":2,"name":"withacl","path":"x","args":{"start":[],"resume":[]},"session":{"mode":"generated"},"review_windows_read_groups":["Users"]}`,
		"withglobal":  `{"schema_version":2,"name":"withglobal","path":"x","args":{"start":[],"resume":[]},"session":{"mode":"generated"},"rules_target":{"global":".x/AGENTS.md"}}`,
	}
	for name, content := range cases {
		testkit.WriteFile(t, filepath.Join(dir, name+".json"), content)
	}
	for name := range cases {
		testassert.False(t, HasAgent(name), "invalid agent %q was loaded", name)
	}
	reports := AgentDefinitionReports()
	testassert.Len(t, reports, len(cases))
	for _, r := range reports {
		testassert.False(t, r.Err == nil || r.Active, "expected error report, got %+v", r)
	}
}

func TestRegistryFingerprintAutoRefresh(t *testing.T) {
	_, dir := withTempAgentDir(t)
	testassert.False(t, HasAgent("hot"))
	p := writeAgentJSON(t, dir, "hot", minimalExternalAgentDoc("hot"))
	testassert.True(t, HasAgent("hot"))
	testassert.Eq(t, AgentDisplayName("hot"), "Custom hot")

	// Modify file with distinct modtime and content.
	doc := minimalExternalAgentDoc("hot")
	doc["display_name"] = "Hot v2"
	writeAgentJSON(t, dir, "hot", doc)
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(p, future, future)
	testassert.Eq(t, AgentDisplayName("hot"), "Hot v2")
	// Delete file.
	testassert.NoErr(t, os.Remove(p))
	testassert.False(t, HasAgent("hot"), "auto-refresh did not detect deleted file")
}

func TestRegistryRejectsSymlinkAndDirectory(t *testing.T) {
	_, dir := withTempAgentDir(t)
	// A directory named foo.json must be rejected.
	testassert.NoErr(t, os.Mkdir(filepath.Join(dir, "diragent.json"), 0o755))
	testassert.False(t, HasAgent("diragent"), "directory named .json was loaded")
	if runtime.GOOS != "windows" {
		target := filepath.Join(t.TempDir(), "real.json")
		testkit.WriteConfig(t, target, minimalExternalAgentDoc("linkagent"))
		testassert.NoErr(t, os.Symlink(target, filepath.Join(dir, "linkagent.json")))
		testassert.False(t, HasAgent("linkagent"), "symlink .json was loaded")
		reports := AgentDefinitionReports()
		testassert.NotEq(t, len(reports), 0)
		testassert.Err(t, reports[0].Err)
	}
}

func TestLegacyConfigJSONProtocolFieldsIgnoredAndConfigDirMisplaced(t *testing.T) {
	dirs := t.TempDir()
	claudeDir := filepath.Join(dirs, "my-claude")
	root := defaultRaw(t)
	root["agents"] = map[string]any{
		"opencode": map[string]any{"path": "/custom/opencode", "args": map[string]any{"start": []string{"--x"}}, "future_flag": true},
		"cursor":   map[string]any{"config_dir": filepath.Join(dirs, "custom-cursor")},
		"external": map[string]any{"config_dir": filepath.Join(dirs, "external"), "executor_code_mode": true},
		"claude":   map[string]any{"config_dir": claudeDir, "executor_code_mode": true},
	}
	cfg := mustValidateJSON(t, testkit.MarshalJSON(t, root))
	testassert.Eq(t, cfg.Agents["claude"].ConfigDir, claudeDir)
	testassert.True(t, cfg.Agents["claude"].ExecutorCodeMode)
	testassert.NoKey(t, cfg.Agents, "cursor")
	testassert.NoKey(t, cfg.Agents, "external")
	kinds := map[string]string{}
	for _, item := range cfg.Ignored {
		kinds[item.PathString()] = item.Kind
	}
	for path, wantKind := range map[string]string{
		"agents.opencode.path":               IgnoredLegacyAgentField,
		"agents.opencode.args":               IgnoredLegacyAgentField,
		"agents.opencode.future_flag":        IgnoredField,
		"agents.cursor.config_dir":           IgnoredMisplacedField,
		"agents.external.config_dir":         IgnoredMisplacedField,
		"agents.external.executor_code_mode": IgnoredMisplacedField,
	} {
		testassert.Eq(t, kinds[path], wantKind, "ignored[%q]", path)
	}
}

func TestRegistryRejectsTrailingClosingDelimitersAndFallsBackToBuiltin(t *testing.T) {
	for _, tc := range []struct{ name, suffix string }{
		{"extra-closing-brace", "}"},
		{"extra-closing-bracket", "]"},
		{"extra-brace-after-whitespace", " \n } "},
		{"extra-object", `{"extra":1}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, dir := withTempAgentDir(t)
			validCodex := testkit.MarshalJSON(t, map[string]any{
				"schema_version": 2, "name": "codex", "path": "custom-codex",
				"args":    map[string]any{"start": []string{}, "resume": []string{"resume", "{session}"}},
				"session": map[string]any{"mode": "none"},
			})
			testkit.WriteFile(t, filepath.Join(dir, "codex.json"), string(validCodex)+tc.suffix)

			// Built-in codex must stay active instead of adopting the corrupt override.
			got, ok := LookupAgent("codex")
			testassert.True(t, ok && got.Path == "codex", "expected embedded codex fallback, got ok=%v path=%q", ok, got.Path)
			reports := AgentDefinitionReports()
			testassert.Len(t, reports, 1)
			testassert.False(t, reports[0].Name != "codex" || reports[0].Err == nil || reports[0].Active, "report=%+v", reports[0])
			// Inventory must keep embedded codex active alongside the failed override.
			inv := AgentDefinitionInventory()
			testassert.True(t, slices.ContainsFunc(inv, func(item AgentDefinitionReport) bool {
				return item.Name == "codex" && item.Source == AgentSourceEmbedded && item.Active
			}), "embedded codex not marked active in inventory: %+v", inv)
		})
	}
}

func TestAgentArgsMarshalPreservesNilVsEmptySliceRoundTrip(t *testing.T) {
	cases := []struct {
		name, raw   string
		wantPresent bool
	}{
		{
			name: "explicit empty resume and review survive marshal and strict parse",
			raw: `{"schema_version":2,"name":"empty-argv","path":"empty-argv","args":{"start":[],"resume":[],"review":[]},` +
				`"session":{"mode":"generated"},"review":{"cwd":"runtime","output_name":"out.txt","output":{"source":"file","parse":"raw"}}}`,
			wantPresent: true,
		},
		{
			name:        "nil resume and review remain omitted on marshal",
			raw:         `{"schema_version":2,"name":"none-only","path":"none-only","args":{"start":["--run"]},"session":{"mode":"none"}}`,
			wantPresent: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var parsed map[string]any
			testassert.NoErr(t, json.Unmarshal([]byte(tc.raw), &parsed))
			agentName := parsed["name"].(string)
			def, err := parseAgentDefinitionFile(agentName+".json", agentName, []byte(tc.raw))
			testassert.NoErr(t, err, "initial parse")
			testassert.Eq(t, def.Args.Resume != nil, tc.wantPresent)
			testassert.Eq(t, def.Args.Review != nil, tc.wantPresent)
			if tc.wantPresent {
				testassert.Len(t, def.Args.Resume, 0)
				testassert.Len(t, def.Args.Review, 0)
			}
			encoded := testkit.MarshalJSON(t, def)
			var obj map[string]any
			testassert.NoErr(t, json.Unmarshal(encoded, &obj))
			argsObj := obj["args"].(map[string]any)
			if tc.wantPresent {
				testassert.HasKey(t, argsObj, "resume")
				testassert.HasKey(t, argsObj, "review")
			} else {
				testassert.NoKey(t, argsObj, "resume")
				testassert.NoKey(t, argsObj, "review")
			}
			reparsed, err := parseAgentDefinitionFile(agentName+".json", agentName, encoded)
			testassert.NoErr(t, err, "strict re-parse: %s", encoded)
			testassert.Eq(t, reparsed.Args.Resume != nil, tc.wantPresent)
			testassert.Eq(t, reparsed.Args.Review != nil, tc.wantPresent)
		})
	}
	t.Run("all embedded agents survive marshal and strict re-parse", func(t *testing.T) {
		for _, name := range EmbeddedAgentNames() {
			def, ok := LookupAgent(name)
			testassert.True(t, ok, "missing embedded agent %q", name)
			testassert.NoErr(t, testassert.ErrOf(parseAgentDefinitionFile(name+".json", name, testkit.MarshalJSON(t, def))), "%s: strict re-parse", name)
		}
	})
}
