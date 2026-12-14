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
)

// withTempAgentDir installs a temporary global agents directory for the test
// and restores the test-isolated empty AgentDefinitionDirs on cleanup.
func withTempAgentDir(t *testing.T) (shareDir, agentsDir string) {
	t.Helper()
	shareDir = t.TempDir()
	agentsDir = filepath.Join(shareDir, AgentDefinitionsDirName)
	if err := os.MkdirAll(agentsDir, 0o755); err != nil {
		t.Fatal(err)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name+".json")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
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
		if !ok {
			t.Fatalf("%s missing from builtinLegacyGlobalRules", name)
		}
		if !strings.HasPrefix(target.GlobalRulesPath, target.ConfigHomeDefault+"/") {
			t.Fatalf("%s: global %q not under %q/", name, target.GlobalRulesPath, target.ConfigHomeDefault)
		}
	}
	if groups := ReviewWindowsReadGroups("codex"); !slices.Equal(groups, []string{"CodexSandboxUsers"}) {
		t.Fatalf("codex read groups=%v", groups)
	}
	if groups := ReviewWindowsReadGroups("claude"); groups != nil {
		t.Fatalf("claude read groups=%v", groups)
	}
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

	if !HasAgent("myagent") {
		t.Fatal("myagent not found in registry")
	}
	if !slices.Contains(AgentNames(), "myagent") {
		t.Fatalf("AgentNames=%v missing myagent", AgentNames())
	}
	if got := AgentDisplayName("myagent"); got != "Custom myagent" {
		t.Fatalf("display_name=%q", got)
	}
	if !AgentSupportsEffort("myagent") {
		t.Fatal("myagent should infer supports_effort=true from args.start {effort}")
	}
	if !ReviewLastMessageReport("myagent") {
		t.Fatal("external review.last_message_report did not take effect")
	}
	if got := ReviewExecutable("myagent"); got != "myagent-review" {
		t.Fatalf("ReviewExecutable=%q want myagent-review", got)
	}
	choices := ModelChoices("myagent")
	if len(choices) != 2 || choices[0].ID != "custom-large" {
		t.Fatalf("ModelChoices=%+v", choices)
	}
	if got := EffortChoices("myagent", "custom-large"); !slices.Equal(got, []string{"medium", "high"}) {
		t.Fatalf("EffortChoices(custom-large)=%v", got)
	}
	if got := EffortChoices("myagent", "custom-small"); !slices.Equal(got, []string{"low", "medium", "high"}) {
		t.Fatalf("EffortChoices(custom-small)=%v", got)
	}
	spec, ok := RulesSpec("myagent")
	if !ok || spec.Project != "CUSTOM.md" || spec.Integration != "markdown-reference" || spec.ConfigHome != ".custom-agent" {
		t.Fatalf("RulesSpec=%+v ok=%v", spec, ok)
	}
	if len(spec.ConfigEnv) != 1 || spec.ConfigEnv[0].Name != "CUSTOM_AGENT_HOME" {
		t.Fatalf("ConfigEnv=%+v", spec.ConfigEnv)
	}
	def, ok := LookupAgent("myagent")
	if !ok || def.DefinitionDir != filepath.Clean(dir) || def.Env["MY_FLAG"] != "1" {
		t.Fatalf("LookupAgent=%+v ok=%v", def, ok)
	}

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
	if _, ok := models.Review["exec-only"]; ok {
		t.Fatalf("exec-only without review template appeared in DefaultModels().Review")
	}
	if _, ok := models.Kanban["exec-only"]; !ok {
		t.Fatalf("exec-only missing from DefaultModels().Kanban")
	}
	if _, ok := models.Chat["exec-only"]; !ok {
		t.Fatalf("exec-only missing from DefaultModels().Chat")
	}
}

func TestRegistryOverrideAndCorruptFallback(t *testing.T) {
	_, dir := withTempAgentDir(t)

	// Corrupt override of built-in "codex" must be recorded and ignored; built-in codex stays active.
	corruptPath := filepath.Join(dir, "codex.json")
	if err := os.WriteFile(corruptPath, []byte(`{"schema_version":2,"name":"codex","review_windows_read_groups":["Everyone"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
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
	if !embeddedActive || !globalErr {
		t.Fatalf("inventory did not show active embedded fallback + global error: %+v", inv)
	}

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
	if spec.ConfigHome != ".my-codex" || spec.LegacyConfigHome != ".codex" || spec.Global != ".codex/AGENTS.md" {
		t.Fatalf("RulesSpec after override=%+v", spec)
	}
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
		if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name := range cases {
		if HasAgent(name) {
			t.Fatalf("invalid agent %q was loaded", name)
		}
	}
	reports := AgentDefinitionReports()
	if len(reports) != len(cases) {
		t.Fatalf("reports=%d want %d", len(reports), len(cases))
	}
	for _, r := range reports {
		if r.Err == nil || r.Active {
			t.Fatalf("expected error report, got %+v", r)
		}
	}
}

func TestRegistryFingerprintAutoRefresh(t *testing.T) {
	_, dir := withTempAgentDir(t)
	if HasAgent("hot") {
		t.Fatal("hot should not exist yet")
	}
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

	// Delete file.
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if HasAgent("hot") {
		t.Fatal("auto-refresh did not detect deleted file")
	}
}

func TestRegistryRejectsSymlinkAndDirectory(t *testing.T) {
	_, dir := withTempAgentDir(t)
	// A directory named foo.json must be rejected.
	if err := os.Mkdir(filepath.Join(dir, "diragent.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	if HasAgent("diragent") {
		t.Fatal("directory named .json was loaded")
	}
	if runtime.GOOS != "windows" {
		target := filepath.Join(t.TempDir(), "real.json")
		data, _ := json.Marshal(minimalExternalAgentDoc("linkagent"))
		if err := os.WriteFile(target, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(dir, "linkagent.json")); err != nil {
			t.Fatal(err)
		}
		if HasAgent("linkagent") {
			t.Fatal("symlink .json was loaded")
		}
		reports := AgentDefinitionReports()
		if len(reports) == 0 || reports[0].Err == nil {
			t.Fatalf("expected symlink error report, got %+v", reports)
		}
	}
}

func TestLegacyConfigJSONProtocolFieldsIgnoredAndConfigDirMisplaced(t *testing.T) {
	dirs := t.TempDir()
	claudeDir := filepath.Join(dirs, "my-claude")
	base, _ := json.Marshal(DefaultConfig())
	var root map[string]any
	if err := json.Unmarshal(base, &root); err != nil {
		t.Fatal(err)
	}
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
	if err != nil {
		t.Fatalf("legacy config.json should load without error: %v", err)
	}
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
			if err != nil {
				t.Fatal(err)
			}
			corrupt := append(validCodex, []byte(tc.suffix)...)
			if err := os.WriteFile(filepath.Join(dir, "codex.json"), corrupt, 0o600); err != nil {
				t.Fatal(err)
			}

			// Built-in codex must stay active instead of adopting the corrupt override.
			got, ok := LookupAgent("codex")
			if !ok || got.Path != "codex" {
				t.Fatalf("expected embedded codex fallback, got ok=%v path=%q", ok, got.Path)
			}
			reports := AgentDefinitionReports()
			if len(reports) != 1 || reports[0].Name != "codex" || reports[0].Err == nil || reports[0].Active {
				t.Fatalf("expected error report for corrupt codex override, got %+v", reports)
			}
			// Inventory must keep embedded codex active alongside the failed override.
			inv := AgentDefinitionInventory()
			embeddedActive := false
			for _, item := range inv {
				if item.Name == "codex" && item.Source == AgentSourceEmbedded && item.Active {
					embeddedActive = true
				}
			}
			if !embeddedActive {
				t.Fatalf("embedded codex not marked active in inventory: %+v", inv)
			}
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
		if err != nil {
			t.Fatalf("initial parse failed: %v", err)
		}
		if def.Args.Resume == nil || len(def.Args.Resume) != 0 {
			t.Fatalf("expected non-nil empty resume, got %#v", def.Args.Resume)
		}
		if def.Args.Review == nil || len(def.Args.Review) != 0 {
			t.Fatalf("expected non-nil empty review, got %#v", def.Args.Review)
		}
		encoded, err := json.Marshal(def)
		if err != nil {
			t.Fatalf("marshal failed: %v", err)
		}
		var obj map[string]any
		if err := json.Unmarshal(encoded, &obj); err != nil {
			t.Fatal(err)
		}
		argsObj := obj["args"].(map[string]any)
		if _, ok := argsObj["resume"]; !ok {
			t.Fatalf("marshaled JSON omitted explicit empty args.resume: %s", encoded)
		}
		if _, ok := argsObj["review"]; !ok {
			t.Fatalf("marshaled JSON omitted explicit empty args.review: %s", encoded)
		}
		reparsed, err := parseAgentDefinitionFile("empty-argv.json", "empty-argv", encoded)
		if err != nil {
			t.Fatalf("strict re-parse of marshaled definition failed: %v\njson=%s", err, encoded)
		}
		if reparsed.Args.Resume == nil || reparsed.Args.Review == nil {
			t.Fatalf("reparsed slices lost non-nil emptiness: %+v", reparsed.Args)
		}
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
		if err != nil {
			t.Fatalf("initial parse failed: %v", err)
		}
		if def.Args.Resume != nil || def.Args.Review != nil {
			t.Fatalf("expected nil resume and review, got %#v", def.Args)
		}
		encoded, err := json.Marshal(def)
		if err != nil {
			t.Fatalf("marshal failed: %v", err)
		}
		var obj map[string]any
		if err := json.Unmarshal(encoded, &obj); err != nil {
			t.Fatal(err)
		}
		argsObj := obj["args"].(map[string]any)
		if _, ok := argsObj["resume"]; ok {
			t.Fatalf("marshaled JSON included nil args.resume: %s", encoded)
		}
		if _, ok := argsObj["review"]; ok {
			t.Fatalf("marshaled JSON included nil args.review: %s", encoded)
		}
		reparsed, err := parseAgentDefinitionFile("none-only.json", "none-only", encoded)
		if err != nil {
			t.Fatalf("strict re-parse failed: %v\njson=%s", err, encoded)
		}
		if reparsed.Args.Resume != nil || reparsed.Args.Review != nil {
			t.Fatalf("expected nil slices after round-trip, got %#v", reparsed.Args)
		}
	})

	t.Run("all embedded agents survive marshal and strict re-parse", func(t *testing.T) {
		for _, name := range EmbeddedAgentNames() {
			def, ok := LookupAgent(name)
			if !ok {
				t.Fatalf("missing embedded agent %q", name)
			}
			encoded, err := json.Marshal(def)
			if err != nil {
				t.Fatalf("%s: marshal failed: %v", name, err)
			}
			if _, err := parseAgentDefinitionFile(name+".json", name, encoded); err != nil {
				t.Fatalf("%s: strict re-parse failed: %v", name, err)
			}
		}
	})
}
