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
	data, err := json.MarshalIndent(doc, "", "  ")
	testassert.NoErr(t, err)
	p := filepath.Join(dir, name+".json")
	testassert.NoErr(t, os.WriteFile(p, data, 0o600))
	return p
}

func minimalExternalAgentDoc(name string) map[string]any {
	return map[string]any{
		"schema_version": 2,
		"name":           name,
		"display_name":   "Custom " + name,
		"path":           name + "-bin",
		"args": map[string]any{
			"start":  []string{"--model", "{model}", "--effort", "{effort}"},
			"resume": []string{"--resume", "{session}"},
		},
		"session": map[string]any{"mode": "generated"},
		"env":     map[string]string{"MY_FLAG": "1"},
		"models": map[string]any{
			"defaults": map[string]any{
				"large_model":  "custom-large",
				"small_model":  "custom-small",
				"large_effort": "high",
				"small_effort": "medium",
			},
			"choices": []any{
				map[string]any{"id": "custom-large", "efforts": []string{"medium", "high"}},
				map[string]any{"id": "custom-small"},
			},
			"effort_choices": []string{"low", "medium", "high"},
		},
		"rules": map[string]any{
			"project": "CUSTOM.md",
		},
		"config_home": map[string]any{
			"default": ".custom-agent",
			"env":     []any{map[string]any{"name": "CUSTOM_AGENT_HOME"}},
		},
	}
}

func TestBuiltinLegacyGlobalRulesUnderConfigHome(t *testing.T) {
	for _, name := range EmbeddedAgentNames() {
		target, ok := builtinLegacyTarget(name)
		testassert.True(t, ok, "%s missing from builtinLegacyGlobalRules", name)
		testassert.True(t, strings.HasPrefix(target.GlobalRulesPath, target.ConfigHomeDefault+"/"), "%s: global %q not under %q/", name, target.GlobalRulesPath, target.ConfigHomeDefault)
	}
	if groups := ReviewWindowsReadGroups("codex"); !slices.Equal(groups, []string{"CodexSandboxUsers"}) {
		t.Fatalf("codex read groups=%v", groups)
	}
	testassert.Nil(t, ReviewWindowsReadGroups("claude"), "claude read groups")
}

func TestRegistryExternalAgentFullMetadataAndDefaults(t *testing.T) {
	_, dir := withTempAgentDir(t)
	doc := minimalExternalAgentDoc("myagent")
	doc["args"].(map[string]any)["review"] = []string{"--review", "--model", "{model}", "{instruction}"}
	doc["review"] = map[string]any{
		"last_message_report": true,
		"cwd":                 "root",
		"output_name":         "out.txt",
		"stdin":               "none",
		"path":                "myagent-review",
		"output":              map[string]any{"source": "stdout", "parse": "raw"},
	}
	writeAgentJSON(t, dir, "myagent", doc)
	testassert.True(t, HasAgent("myagent"), "myagent not found in registry")
	if !slices.Contains(AgentNames(), "myagent") {
		t.Fatalf("AgentNames=%v missing myagent", AgentNames())
	}
	testassert.Eq(t, AgentDisplayName("myagent"), "Custom myagent", "display_name")
	testassert.True(t, AgentSupportsEffort("myagent"), "myagent should infer supports_effort=true from args.start {effort}")
	testassert.True(t, ReviewLastMessageReport("myagent"), "external review.last_message_report did not take effect")
	testassert.Eq(t, ReviewExecutable("myagent"), "myagent-review", "ReviewExecutable")
	choices := ModelChoices("myagent")
	testassert.False(t, len(choices) != 2 || choices[0].ID != "custom-large", "ModelChoices=%+v", choices)
	if got := EffortChoices("myagent", "custom-large"); !slices.Equal(got, []string{"medium", "high"}) {
		t.Fatalf("EffortChoices(custom-large)=%v", got)
	}
	if got := EffortChoices("myagent", "custom-small"); !slices.Equal(got, []string{"low", "medium", "high"}) {
		t.Fatalf("EffortChoices(custom-small)=%v", got)
	}
	spec, ok := RulesSpec("myagent")
	testassert.False(t, !ok || spec.Project != "CUSTOM.md" || spec.Integration != "markdown-reference" || spec.ConfigHome != ".custom-agent", "RulesSpec=%+v ok=%v", spec, ok)
	testassert.False(t, len(spec.ConfigEnv) != 1 || spec.ConfigEnv[0].Name != "CUSTOM_AGENT_HOME", "ConfigEnv=%+v", spec.ConfigEnv)
	def, ok := LookupAgent("myagent")
	testassert.False(t, !ok || def.DefinitionDir != filepath.Clean(dir) || def.Env["MY_FLAG"] != "1", "LookupAgent=%+v ok=%v", def, ok)

	// DefaultModels must include myagent in Kanban, Review (with default "high" effort), and Chat.
	models := DefaultModels()
	if models.Kanban["myagent"]["hard_model"] != "custom-large" || models.Kanban["myagent"]["frontier_model"] != "custom-large" ||
		models.Kanban["myagent"]["standard_model"] != "custom-small" || models.Kanban["myagent"]["routine_model"] != "custom-small" {
		t.Fatalf("Kanban defaults=%v", models.Kanban["myagent"])
	}
	if models.Review["myagent"]["effort"] != "high" {
		t.Fatalf("Review defaults=%v (want default high effort)", models.Review["myagent"])
	}
	if models.Chat["myagent"]["model"] != "custom-large" || models.Chat["myagent"]["effort"] != "high" {
		t.Fatalf("Chat defaults=%v", models.Chat["myagent"])
	}

	// An external agent without review template must NOT appear in DefaultModels().Review.
	writeAgentJSON(t, dir, "exec-only", minimalExternalAgentDoc("exec-only"))
	models = DefaultModels()
	testassert.NoKey(t, models.Review, "exec-only", "exec-only without review template appeared in DefaultModels().Review")
	testassert.HasKey(t, models.Kanban, "exec-only", "exec-only missing from DefaultModels().Kanban")
	testassert.HasKey(t, models.Chat, "exec-only", "exec-only missing from DefaultModels().Chat")
}

func TestRegistryOverrideAndCorruptFallback(t *testing.T) {
	_, dir := withTempAgentDir(t)

	// Corrupt override of built-in "codex" must be recorded and ignored; built-in codex stays active.
	corruptPath := filepath.Join(dir, "codex.json")
	testassert.NoErr(t, os.WriteFile(corruptPath, []byte(`{"schema_version":2,"name":"codex","review_windows_read_groups":["Everyone"]}`), 0o600))
	if AgentDisplayName("codex") != "Codex" {
		t.Fatalf("corrupt override broke codex: %q", AgentDisplayName("codex"))
	}
	inv := AgentDefinitionInventory()
	var embeddedActive, globalErr bool
	for _, r := range inv {
		if r.Source == AgentSourceEmbedded && r.Name == "codex" && r.Active {
			embeddedActive = true
		}
		if r.Source == AgentSourceGlobal && r.Path == corruptPath && r.Err != nil && !r.Active {
			globalErr = true
		}
	}
	testassert.False(t, !embeddedActive || !globalErr, "inventory did not show active embedded fallback + global error: %+v", inv)

	// Valid override of built-in "codex" replaces it as a whole while builtin_internal.go stays immutable.
	override := minimalExternalAgentDoc("codex")
	override["display_name"] = "Custom Codex"
	override["path"] = "my-codex"
	override["config_home"] = map[string]any{"default": ".my-codex"}
	writeAgentJSON(t, dir, "codex", override)
	if AgentDisplayName("codex") != "Custom Codex" || AgentPath("codex") != "my-codex" {
		t.Fatalf("valid override did not take effect: display=%q path=%q", AgentDisplayName("codex"), AgentPath("codex"))
	}
	// Legacy global cleanup metadata remains immutable from builtin_internal.go.
	spec, _ := RulesSpec("codex")
	testassert.False(t, spec.ConfigHome != ".my-codex" || spec.LegacyConfigHome != ".codex" || spec.Global != ".codex/AGENTS.md", "RulesSpec after override=%+v", spec)
	if groups := ReviewWindowsReadGroups("codex"); !slices.Equal(groups, []string{"CodexSandboxUsers"}) {
		t.Fatalf("ReviewWindowsReadGroups changed: %v", groups)
	}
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
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, name+".json"), []byte(content), 0o600))
	}
	for name := range cases {
		testassert.False(t, HasAgent(name), "invalid agent %q was loaded", name)
	}
	reports := AgentDefinitionReports()
	if len(reports) != len(cases) {
		t.Fatalf("reports=%d want %d", len(reports), len(cases))
	}
	for _, r := range reports {
		testassert.False(t, r.Err == nil || r.Active, "expected error report, got %+v", r)
	}
}

func TestRegistryFingerprintAutoRefresh(t *testing.T) {
	_, dir := withTempAgentDir(t)
	testassert.False(t, HasAgent("hot"), "hot should not exist yet")
	p := writeAgentJSON(t, dir, "hot", minimalExternalAgentDoc("hot"))
	if !HasAgent("hot") || AgentDisplayName("hot") != "Custom hot" {
		t.Fatalf("auto-refresh did not detect added file: has=%v display=%q", HasAgent("hot"), AgentDisplayName("hot"))
	}

	// Modify file with distinct modtime and content.
	doc := minimalExternalAgentDoc("hot")
	doc["display_name"] = "Hot v2"
	writeAgentJSON(t, dir, "hot", doc)
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(p, future, future)
	if AgentDisplayName("hot") != "Hot v2" {
		t.Fatalf("auto-refresh did not detect modified file: %q", AgentDisplayName("hot"))
	}
	testassert.

		// Delete file.
		NoErr(t, os.Remove(p))
	testassert.False(t, HasAgent("hot"), "auto-refresh did not detect deleted file")
}

func TestRegistryRejectsSymlinkAndDirectory(t *testing.T) {
	_, dir := withTempAgentDir(t)
	testassert.
		// A directory named foo.json must be rejected.
		NoErr(t, os.Mkdir(filepath.Join(dir, "diragent.json"), 0o755))
	testassert.False(t, HasAgent("diragent"), "directory named .json was loaded")
	if runtime.GOOS != "windows" {
		target := filepath.Join(t.TempDir(), "real.json")
		data, _ := json.Marshal(minimalExternalAgentDoc("linkagent"))
		testassert.NoErr(t, os.WriteFile(target, data, 0o600))
		testassert.NoErr(t, os.Symlink(target, filepath.Join(dir, "linkagent.json")))
		testassert.False(t, HasAgent("linkagent"), "symlink .json was loaded")
		reports := AgentDefinitionReports()
		testassert.False(t, len(reports) == 0 || reports[0].Err == nil, "expected symlink error report, got %+v", reports)
	}
}

func TestLegacyConfigJSONProtocolFieldsIgnoredAndConfigDirMisplaced(t *testing.T) {
	dirs := t.TempDir()
	claudeDir := filepath.Join(dirs, "my-claude")
	base, _ := json.Marshal(DefaultConfig())
	var root map[string]any
	testassert.NoErr(t, json.Unmarshal(base, &root))
	root["agents"] = map[string]any{
		"opencode": map[string]any{
			"path":        "/custom/opencode",
			"args":        map[string]any{"start": []string{"--x"}},
			"future_flag": true,
		},
		"cursor": map[string]any{
			"config_dir": filepath.Join(dirs, "custom-cursor"),
		},
		"external": map[string]any{
			"config_dir":         filepath.Join(dirs, "external"),
			"executor_code_mode": true,
		},
		"claude": map[string]any{
			"config_dir":         claudeDir,
			"executor_code_mode": true,
		},
	}
	data, _ := json.Marshal(root)
	cfg, err := ValidateJSON(data)
	testassert.NoErr(t, err, "legacy config.json should load without")
	if cfg.Agents["claude"].ConfigDir != claudeDir || !cfg.Agents["claude"].ExecutorCodeMode {
		t.Fatalf("claude host settings lost: %+v", cfg.Agents["claude"])
	}
	if _, ok := cfg.Agents["cursor"]; ok {
		t.Fatalf("fixed cursor config_dir should not be active: %+v", cfg.Agents["cursor"])
	}
	if _, ok := cfg.Agents["external"]; ok {
		t.Fatalf("external host settings should not be active: %+v", cfg.Agents["external"])
	}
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
		if kinds[path] != wantKind {
			t.Fatalf("ignored[%q]=%q want %q (all=%+v)", path, kinds[path], wantKind, kinds)
		}
	}
}

func TestRegistryRejectsTrailingClosingDelimitersAndFallsBackToBuiltin(t *testing.T) {
	for _, tc := range []struct {
		name   string
		suffix string
	}{
		{"extra-closing-brace", "}"},
		{"extra-closing-bracket", "]"},
		{"extra-brace-after-whitespace", " \n } "},
		{"extra-object", `{"extra":1}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, dir := withTempAgentDir(t)
			validCodex, err := json.Marshal(map[string]any{
				"schema_version": 2,
				"name":           "codex",
				"path":           "custom-codex",
				"args":           map[string]any{"start": []string{}, "resume": []string{"resume", "{session}"}},
				"session":        map[string]any{"mode": "none"},
			})
			testassert.NoErr(t, err)
			corrupt := append(validCodex, []byte(tc.suffix)...)
			testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "codex.json"), corrupt, 0o600))

			// Built-in codex must stay active instead of adopting the corrupt override.
			got, ok := LookupAgent("codex")
			testassert.False(t, !ok || got.Path != "codex", "expected embedded codex fallback, got ok=%v path=%q", ok, got.Path)
			reports := AgentDefinitionReports()
			testassert.False(t, len(reports) != 1 || reports[0].Name != "codex" || reports[0].Err == nil || reports[0].Active, "expected error report for corrupt codex override, got %+v", reports)
			// Inventory must keep embedded codex active alongside the failed override.
			inv := AgentDefinitionInventory()
			embeddedActive := false
			for _, item := range inv {
				if item.Name == "codex" && item.Source == AgentSourceEmbedded && item.Active {
					embeddedActive = true
				}
			}
			testassert.True(t, embeddedActive, "embedded codex not marked active in inventory: %+v", inv)
		})
	}
}

func TestAgentArgsMarshalPreservesNilVsEmptySliceRoundTrip(t *testing.T) {
	t.Run("explicit empty resume and review survive marshal and strict parse", func(t *testing.T) {
		raw := `{
			"schema_version": 2,
			"name": "empty-argv",
			"path": "empty-argv",
			"args": {"start": [], "resume": [], "review": []},
			"session": {"mode": "generated"},
			"review": {
				"cwd": "runtime",
				"output_name": "out.txt",
				"output": {"source": "file", "parse": "raw"}
			}
		}`
		def, err := parseAgentDefinitionFile("empty-argv.json", "empty-argv", []byte(raw))
		testassert.NoErr(t, err, "initial parse")
		testassert.False(t, def.Args.Resume == nil || len(def.Args.Resume) != 0, "expected non-nil empty resume, got %#v", def.Args.Resume)
		testassert.False(t, def.Args.Review == nil || len(def.Args.Review) != 0, "expected non-nil empty review, got %#v", def.Args.Review)
		encoded, err := json.Marshal(def)
		testassert.NoErr(t, err, "marshal")
		var obj map[string]any
		testassert.NoErr(t, json.Unmarshal(encoded, &obj))
		argsObj := obj["args"].(map[string]any)
		testassert.HasKey(t, argsObj, "resume", "marshaled JSON omitted explicit empty args.resume: %s", encoded)
		testassert.HasKey(t, argsObj, "review", "marshaled JSON omitted explicit empty args.review: %s", encoded)
		reparsed, err := parseAgentDefinitionFile("empty-argv.json", "empty-argv", encoded)
		if err != nil {
			t.Fatalf("strict re-parse of marshaled definition failed: %v\njson=%s", err, encoded)
		}
		testassert.False(t, reparsed.Args.Resume == nil || reparsed.Args.Review == nil, "reparsed slices lost non-nil emptiness: %+v", reparsed.Args)
	})

	t.Run("nil resume and review remain omitted on marshal", func(t *testing.T) {
		raw := `{
			"schema_version": 2,
			"name": "none-only",
			"path": "none-only",
			"args": {"start": ["--run"]},
			"session": {"mode": "none"}
		}`
		def, err := parseAgentDefinitionFile("none-only.json", "none-only", []byte(raw))
		testassert.NoErr(t, err, "initial parse")
		testassert.False(t, def.Args.Resume != nil || def.Args.Review != nil, "expected nil resume and review, got %#v", def.Args)
		encoded, err := json.Marshal(def)
		testassert.NoErr(t, err, "marshal")
		var obj map[string]any
		testassert.NoErr(t, json.Unmarshal(encoded, &obj))
		argsObj := obj["args"].(map[string]any)
		testassert.NoKey(t, argsObj, "resume", "marshaled JSON included nil args.resume: %s", encoded)
		testassert.NoKey(t, argsObj, "review", "marshaled JSON included nil args.review: %s", encoded)
		reparsed, err := parseAgentDefinitionFile("none-only.json", "none-only", encoded)
		if err != nil {
			t.Fatalf("strict re-parse failed: %v\njson=%s", err, encoded)
		}
		testassert.False(t, reparsed.Args.Resume != nil || reparsed.Args.Review != nil, "expected nil slices after round-trip, got %#v", reparsed.Args)
	})

	t.Run("all embedded agents survive marshal and strict re-parse", func(t *testing.T) {
		for _, name := range EmbeddedAgentNames() {
			def, ok := LookupAgent(name)
			testassert.True(t, ok, "missing embedded agent %q", name)
			encoded, err := json.Marshal(def)
			testassert.NoErr(t, err, "%s: marshal", name)
			testassert.NoErr(t, testassert.ErrOf(parseAgentDefinitionFile(name+".json", name, encoded)), "%s: strict re-parse", name)
		}
	})
}
