package config

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestExecutorCodeModeDefaultsOffAndRejectsNonBoolean(t *testing.T) {
	setupHome(t)
	writeScope(t, scopeDocument(t))
	cfg, err := Load(false)
	if err != nil {
		t.Fatal(err)
	}
	if ExecutorCodeMode(cfg) {
		t.Fatal("a missing executor_code_mode must read as false")
	}
	for _, value := range []any{"true", 1, nil} {
		doc := scopeDocument(t)
		doc["agents"] = map[string]any{"claude": map[string]any{"executor_code_mode": value}}
		if _, err := Validate(doc); err == nil || !strings.Contains(err.Error(), Text("config.agent_executor_code_mode")) {
			t.Fatalf("value %#v: err=%v", value, err)
		}
	}
	doc := scopeDocument(t)
	doc["agents"] = map[string]any{"claude": map[string]any{"executor_code_mode": true}}
	on, err := Validate(doc)
	if err != nil || !ExecutorCodeMode(on) {
		t.Fatalf("true did not apply: %v", err)
	}
	lines, err := FormatConfigLinesFor(on, "", "")
	if err != nil || !slices.Contains(lines, Text("config.executor_code_mode")+": "+FormatSwitch(true)) {
		t.Fatalf("kander config does not show the switch: %v %q", err, lines)
	}
}

// The key on another agent's entry is ignored with a notice that names its JSON
// path; the agent stays usable and a save writes the value back.
func TestExecutorCodeModeOnAnotherAgentIsIgnored(t *testing.T) {
	setupHome(t)
	doc := scopeDocument(t)
	custom := customAgent()
	custom["executor_code_mode"] = true
	doc["agents"] = map[string]any{
		"codex":   map[string]any{"executor_code_mode": true},
		"wrapper": custom,
	}
	path := writeScope(t, doc)
	cfg, err := Load(false)
	if err != nil {
		t.Fatal(err)
	}
	if !HasAgent(cfg, "codex") || !HasAgent(cfg, "wrapper") || ExecutorCodeMode(cfg) {
		t.Fatalf("agents=%v code mode=%v", AgentNames(cfg), ExecutorCodeMode(cfg))
	}
	if cfg.Agents["codex"].ExecutorCodeMode || cfg.Agents["wrapper"].ExecutorCodeMode {
		t.Fatal("a misplaced key reached the definition")
	}
	var notices []string
	for _, item := range cfg.Ignored {
		if item.Kind == IgnoredMisplacedField {
			notices = append(notices, IgnoredNotice(item))
		}
	}
	if len(notices) != 2 || !strings.Contains(notices[0], "agents.codex.executor_code_mode") || !strings.Contains(notices[1], "agents.wrapper.executor_code_mode") {
		t.Fatalf("notices=%q", notices)
	}
	if _, err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	saved := readScope(t, path)
	for _, name := range []string{"codex", "wrapper"} {
		if value, ok := jsonPath(saved, "agents", name, "executor_code_mode"); !ok || value != true {
			t.Fatalf("save dropped agents.%s.executor_code_mode: %v", name, saved["agents"])
		}
	}
}

func TestExecutorCodeModeSaveKeepsTheValue(t *testing.T) {
	setupHome(t)
	doc := scopeDocument(t)
	// An absolute path of this platform: Windows does not take /opt/claude as one.
	claudePath := filepath.Join(t.TempDir(), "claude")
	doc["agents"] = map[string]any{"claude": map[string]any{"executor_code_mode": true, "path": claudePath}}
	path := writeScope(t, doc)
	cfg, err := Load(false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	saved := readScope(t, path)
	if value, _ := jsonPath(saved, "agents", "claude", "executor_code_mode"); value != true {
		t.Fatalf("saved agents=%v", saved["agents"])
	}
	SetExecutorCodeMode(cfg, false)
	if _, err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	saved = readScope(t, path)
	if _, ok := jsonPath(saved, "agents", "claude", "executor_code_mode"); ok {
		t.Fatalf("false is written as an absent key: %v", saved["agents"])
	}
	if value, _ := jsonPath(saved, "agents", "claude", "path"); value != claudePath {
		t.Fatalf("the rest of the entry changed: %v", saved["agents"])
	}
}

func TestOverlayExecutorCodeModeNeverMerged(t *testing.T) {
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	t.Chdir(main)
	scopePath := filepath.Join(root, "config.json")
	t.Setenv(EnvConfig, scopePath)
	writeJSONFile(t, scopePath, scopeDocument(t))
	overlayPath := filepath.Join(main, OverlayFilename)
	writeJSONFile(t, overlayPath, map[string]any{"agents": map[string]any{
		"claude": map[string]any{"executor_code_mode": true},
		"codex":  map[string]any{"executor_code_mode": "not a boolean"},
	}})
	cfg, err := Load(false)
	if err != nil {
		t.Fatalf("an overlay value must not fail the merge: %v", err)
	}
	if ExecutorCodeMode(cfg) {
		t.Fatal("the overlay value reached the effective configuration")
	}
	if _, ok := cfg.Agents["claude"]; ok {
		t.Fatalf("an entry that held only the dropped key stayed: %+v", cfg.Agents["claude"])
	}
	file, names, err := OverlayAgentFieldOwners("executor_code_mode")
	if err != nil || !sameFile(t, file, overlayPath) || !slices.Equal(names, []string{"claude", "codex"}) {
		t.Fatalf("file=%q names=%v err=%v", file, names, err)
	}
}
