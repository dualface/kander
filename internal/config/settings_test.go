package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/rules"
)

func TestGitBranchModeDefaultsToMainDevelop(t *testing.T) {
	cfg, err := Validate(minimalPayload(nil))
	testassert.NoErr(t, err)
	testassert.False(t, cfg.Git.BranchMode != GitBranchModeMainDevelop || MainlineBranch(cfg) != "develop", "missing section: %q", cfg.Git.BranchMode)
	cfg, err = Validate(minimalPayload(map[string]any{"git": map[string]any{}}))
	testassert.False(t, err != nil || cfg.Git.BranchMode != GitBranchModeMainDevelop, "missing key: %q err=%v", cfg.Git.BranchMode, err)
}

func TestGitBranchModeValidation(t *testing.T) {
	cfg, err := Validate(minimalPayload(map[string]any{"git": map[string]any{"branch_mode": "main-only"}}))
	testassert.False(t, err != nil || cfg.Git.BranchMode != GitBranchModeMainOnly || MainlineBranch(cfg) != "main", "main-only: %q err=%v", cfg.Git.BranchMode, err)
	for _, value := range []any{"main", "develop", "", true, 1} {
		_, err := Validate(minimalPayload(map[string]any{"git": map[string]any{"branch_mode": value}}))
		testassert.Err(t, err, "accepted %v", value)
	}
	testassert.Err(t, testassert.ErrOf(Validate(minimalPayload(map[string]any{"git": "main-only"}))), "accepted a non-object git section")
}

func TestRepairWritesGitBranchMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(EnvConfig, path)
	testassert.NoErr(t, os.WriteFile(path, []byte(`{"language":"en"}`), 0o644))
	if _, _, err := Repair(nil); err != nil {
		t.Fatal(err)
	}
	saved, _, err := LoadScopeRaw(false)
	testassert.False(t, err != nil || saved.Git.BranchMode != GitBranchModeMainDevelop, "saved value = %q err=%v", saved.Git.BranchMode, err)
	data, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	raw, err := decodeJSON(data)
	testassert.NoErr(t, err)
	git, _ := asObject(raw.(map[string]any)["git"])
	testassert.Eq(t, git["branch_mode"], GitBranchModeMainDevelop, "repair did not write git.branch_mode: %s", data)
}

func TestOverlayOverridesGitBranchMode(t *testing.T) {
	scope := DefaultConfig()
	scope.WelcomeComplete = true
	merged, err := ApplyOverlay(scope, map[string]any{"git": map[string]any{"branch_mode": "main-only"}})
	testassert.NoErr(t, err)
	testassert.False(t, merged.Git.BranchMode != GitBranchModeMainOnly || scope.Git.BranchMode != GitBranchModeMainDevelop, "merged=%q scope=%q", merged.Git.BranchMode, scope.Git.BranchMode)
}

func TestLoadForReadsOverlayOfGivenDirectory(t *testing.T) {
	t.Setenv(EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	scope := DefaultConfig()
	scope.WelcomeComplete = true
	testassert.NoErr(t, testassert.ErrOf(Save(scope)))
	project := t.TempDir()
	testassert.NoErr(t, os.WriteFile(filepath.Join(project, OverlayFilename), []byte(`{"git":{"branch_mode":"main-only"}}`), 0o644))
	cfg, err := LoadFor(project)
	testassert.NoErr(t, err)
	testassert.Eq(t, MainlineBranch(cfg), "main", "overlay of %s ignored: %q", project, cfg.Git.BranchMode)
}

func TestIssueResultOnDoneDefaultsToAuto(t *testing.T) {
	cfg, err := Validate(minimalPayload(nil))
	testassert.NoErr(t, err)
	testassert.Eq(t, cfg.Issue.ResultOnDone, IssueResultAuto, "missing section: %q", cfg.Issue.ResultOnDone)
	cfg, err = Validate(minimalPayload(map[string]any{"issue": map[string]any{}}))
	testassert.False(t, err != nil || cfg.Issue.ResultOnDone != IssueResultAuto, "missing key: %q err=%v", cfg.Issue.ResultOnDone, err)
}

func TestIssueResultOnDoneValidation(t *testing.T) {
	for _, mode := range IssueResultModes {
		cfg, err := Validate(minimalPayload(map[string]any{"issue": map[string]any{"result_on_done": mode}}))
		testassert.False(t, err != nil || cfg.Issue.ResultOnDone != mode, "%s: %q err=%v", mode, cfg.Issue.ResultOnDone, err)
	}
	for _, value := range []any{"always", "", true, 1} {
		testassert.Err(t, testassert.ErrOf(Validate(minimalPayload(map[string]any{"issue": map[string]any{"result_on_done": value}}))), "accepted %v", value)
	}
	testassert.Err(t, testassert.ErrOf(Validate(minimalPayload(map[string]any{"issue": "auto"}))), "accepted a non-object issue section")
}

func TestRepairWritesIssueResultOnDone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(EnvConfig, path)
	testassert.NoErr(t, os.WriteFile(path, []byte(`{"language":"en","issue":{"result_on_done":"never"}}`), 0o644))
	cfg, _, err := Repair(nil)
	testassert.NoErr(t, err)
	testassert.Eq(t, cfg.Issue.ResultOnDone, IssueResultAuto, "repaired value = %q", cfg.Issue.ResultOnDone)
	saved, err := Load(false)
	testassert.False(t, err != nil || saved.Issue.ResultOnDone != IssueResultAuto, "saved value = %q err=%v", saved.Issue.ResultOnDone, err)
}

func TestOverlayOverridesIssueResultOnDone(t *testing.T) {
	scope := DefaultConfig()
	scope.WelcomeComplete = true
	merged, err := ApplyOverlay(scope, map[string]any{"issue": map[string]any{"result_on_done": "off"}})
	testassert.NoErr(t, err)
	testassert.False(t, merged.Issue.ResultOnDone != IssueResultOff || scope.Issue.ResultOnDone != IssueResultAuto, "merged=%q scope=%q", merged.Issue.ResultOnDone, scope.Issue.ResultOnDone)
}

func TestExecutorCodeModeDefaultsOffAndRejectsNonBoolean(t *testing.T) {
	setupHome(t)
	writeScope(t, scopeDocument(t))
	cfg, err := Load(false)
	testassert.NoErr(t, err)
	testassert.False(t, ExecutorCodeMode(cfg), "a missing executor_code_mode must read as false")
	for _, value := range []any{"true", 1, nil} {
		doc := scopeDocument(t)
		doc["agents"] = map[string]any{"claude": map[string]any{"executor_code_mode": value}}
		testassert.ErrContains(t, testassert.ErrOf(Validate(doc)), Text("config.agent_executor_code_mode"), "value %#v:", value)
	}
	doc := scopeDocument(t)
	doc["agents"] = map[string]any{"claude": map[string]any{"executor_code_mode": true}}
	on, err := Validate(doc)
	testassert.False(t, err != nil || !ExecutorCodeMode(on), "true did not apply: %v", err)
	lines, err := FormatConfigLinesFor(on, "", "")
	testassert.False(t, err != nil || !slices.Contains(lines, Text("config.executor_code_mode")+": "+FormatSwitch(true)), "kander config does not show the switch: %v %q", err, lines)
}

// The key on another agent's entry is ignored with a notice that names its JSON
// path; the agent stays usable and a save writes the value back.
func TestExecutorCodeModeOnAnotherAgentIsIgnored(t *testing.T) {
	setupHome(t)
	doc := scopeDocument(t)
	doc["agents"] = map[string]any{
		"codex":   map[string]any{"executor_code_mode": true},
		"wrapper": map[string]any{"executor_code_mode": true},
	}
	path := writeScope(t, doc)
	cfg, err := Load(false)
	testassert.NoErr(t, err)
	if !HasAgent("codex") || ExecutorCodeMode(cfg) {
		t.Fatalf("agents=%v code mode=%v", AgentNames(), ExecutorCodeMode(cfg))
	}
	testassert.False(t, cfg.Agents["codex"].ExecutorCodeMode || cfg.Agents["wrapper"].ExecutorCodeMode, "a misplaced key reached the definition")
	var notices []string
	for _, item := range cfg.Ignored {
		if item.Kind == IgnoredMisplacedField {
			notices = append(notices, IgnoredNotice(item))
		}
	}
	testassert.False(t, len(notices) != 2 || !strings.Contains(notices[0], "agents.codex.executor_code_mode") || !strings.Contains(notices[1], "agents.wrapper.executor_code_mode"), "notices=%q", notices)
	testassert.NoErr(t, testassert.ErrOf(Save(cfg)))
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
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(Save(cfg)))
	saved := readScope(t, path)
	if value, _ := jsonPath(saved, "agents", "claude", "executor_code_mode"); value != true {
		t.Fatalf("saved agents=%v", saved["agents"])
	}
	SetExecutorCodeMode(cfg, false)
	testassert.NoErr(t, testassert.ErrOf(Save(cfg)))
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
	testassert.NoErr(t, err, "an overlay value must not fail the merge")
	testassert.False(t, ExecutorCodeMode(cfg), "the overlay value reached the effective configuration")
	if _, ok := cfg.Agents["claude"]; ok {
		t.Fatalf("an entry that held only the dropped key stayed: %+v", cfg.Agents["claude"])
	}
	file, names, err := OverlayAgentFieldOwners("executor_code_mode")
	testassert.False(t, err != nil || !sameFile(t, file, overlayPath) || !slices.Equal(names, []string{"claude", "codex"}), "file=%q names=%v err=%v", file, names, err)
}

func TestValidateTUIAcceptsNamedThemes(t *testing.T) {
	want := []string{"auto", "light", "light-warm", "light-contrast", "dark", "dark-soft", "dark-contrast", "tide", "dusk", "slate-dark", "slate-light", "matcha-zen", "bamboo-multiplex"}
	testassert.Eq(t, strings.Join(TUIThemes, ","), strings.Join(want, ","), "TUIThemes=%v", TUIThemes)
	for _, theme := range TUIThemes {
		t.Run("accept "+theme, func(t *testing.T) {
			raw := minimalPayload(map[string]any{
				"tui": map[string]any{
					"columns": 3, "min_column_width": 40, "refresh": 30, "single": false, "theme": theme,
				},
			})
			data, err := json.Marshal(raw)
			testassert.NoErr(t, err)
			got, err := ValidateJSON(data)
			testassert.NoErr(t, err)
			testassert.Eq(t, got.TUI.Theme, theme, "theme=%q", got.TUI.Theme)
		})
	}
	t.Run("unknown theme locates tui.theme", func(t *testing.T) {
		raw := minimalPayload(map[string]any{
			"tui": map[string]any{
				"columns": 3, "min_column_width": 40, "refresh": 30, "single": false, "theme": "blue",
			},
		})
		data, err := json.Marshal(raw)
		testassert.NoErr(t, err)
		_, err = ValidateJSON(data)
		testassert.True(t, IsError(err), "expected config error, got %v", err)
		testassert.Contains(t, err.Error(), "tui.theme", "error %q should locate tui.theme", err)
	})
}

func validateTUIPayload(t *testing.T, tui map[string]any) (*Config, error) {
	t.Helper()
	data, err := json.Marshal(minimalPayload(map[string]any{"tui": tui}))
	testassert.NoErr(t, err)
	return ValidateJSON(data)
}

func TestValidateTUIAutoVariantThemes(t *testing.T) {
	base := func() map[string]any {
		return map[string]any{"columns": 3, "min_column_width": 40, "refresh": 30, "single": false, "theme": "auto"}
	}
	t.Run("missing keys default to light and dark", func(t *testing.T) {
		got, err := validateTUIPayload(t, base())
		testassert.NoErr(t, err)
		testassert.False(t, got.TUI.ThemeLight != DefaultTUIThemeLight || got.TUI.ThemeDark != DefaultTUIThemeDark, "variants=%q/%q", got.TUI.ThemeLight, got.TUI.ThemeDark)
	})
	t.Run("named and cross-family values are kept", func(t *testing.T) {
		tui := base()
		tui["theme_light"] = "tide"
		tui["theme_dark"] = "slate-light"
		got, err := validateTUIPayload(t, tui)
		testassert.NoErr(t, err)
		testassert.False(t, got.TUI.ThemeLight != "tide" || got.TUI.ThemeDark != "slate-light", "variants=%q/%q", got.TUI.ThemeLight, got.TUI.ThemeDark)
	})
	for _, tc := range []struct {
		key   string
		value any
	}{
		{"theme_light", "auto"},
		{"theme_dark", "auto"},
		{"theme_light", "blue"},
		{"theme_dark", 7},
	} {
		t.Run("reject "+tc.key, func(t *testing.T) {
			tui := base()
			tui[tc.key] = tc.value
			_, err := validateTUIPayload(t, tui)
			testassert.False(t, !IsError(err) || !strings.Contains(err.Error(), "tui."+tc.key), "expected config error locating tui.%s, got %v", tc.key, err)
		})
	}
}

func TestNamedTUIThemesExcludesAuto(t *testing.T) {
	named := NamedTUIThemes()
	testassert.False(t, len(named) != len(TUIThemes)-1 || slices.Contains(named, "auto"), "named=%v", named)
	testassert.True(t, slices.Contains(TUIThemes, "auto"), "NamedTUIThemes mutated TUIThemes")
}

func TestRepairResetsInvalidAutoVariantTheme(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(EnvConfig, path)
	original := []byte(`{
		"schema_version": 1, "welcome_complete": true, "kanban_agent": "claude", "launcher": "foreground",
		"tui": {"columns":5,"min_column_width":40,"refresh":30,"single":false,"theme":"auto",
			"theme_light":"auto","theme_dark":"tide"}
	}`)
	testassert.NoErr(t, os.WriteFile(path, original, 0o644))
	cfg, _, err := Repair(nil)
	testassert.NoErr(t, err)
	testassert.False(t, cfg.TUI.ThemeLight != DefaultTUIThemeLight || cfg.TUI.ThemeDark != "tide", "variants=%q/%q", cfg.TUI.ThemeLight, cfg.TUI.ThemeDark)
}

func TestApplyOverlayMergesOneAutoVariantTheme(t *testing.T) {
	scope := DefaultConfig()
	scope.WelcomeComplete = true
	scope.TUI.ThemeLight = "slate-light"
	merged, err := ApplyOverlay(scope, map[string]any{"tui": map[string]any{"theme_dark": "dusk"}})
	testassert.NoErr(t, err)
	testassert.False(t, merged.TUI.ThemeLight != "slate-light" || merged.TUI.ThemeDark != "dusk", "merged variants=%q/%q", merged.TUI.ThemeLight, merged.TUI.ThemeDark)
	testassert.Eq(t, scope.TUI.ThemeDark, DefaultTUIThemeDark, "scope mutated: %q", scope.TUI.ThemeDark)
}

func TestDefaultChatSettingsMatchLargeFallbacks(t *testing.T) {
	setupHome(t)
	cfg := DefaultConfig()
	if cfg.ChatAgent != cfg.KanbanAgents["hard"] {
		t.Fatalf("chat_agent=%s hard=%s", cfg.ChatAgent, cfg.KanbanAgents["hard"])
	}
	for _, agent := range ExecutionAgents {
		entry := cfg.Models.Chat[agent]
		testassert.NotNil(t, entry, "missing chat defaults for %s", agent)
		wantModel := KanbanModelFor(cfg.Models.Kanban[agent], "hard")
		if entry["model"] != wantModel {
			t.Fatalf("%s model=%q want %s", agent, entry["model"], wantModel)
		}
		if AgentSupportsEffort(agent) {
			if entry["effort"] != KanbanEffortFor(cfg.Models.Kanban[agent], "hard") {
				t.Fatalf("%s effort=%q", agent, entry["effort"])
			}
		} else if _, ok := entry["effort"]; ok {
			t.Fatalf("%s chat must not store effort: %v", agent, entry)
		}
	}
	encoded, err := json.Marshal(cfg)
	testassert.NoErr(t, err)
	again, err := ValidateJSON(encoded)
	testassert.NoErr(t, err)
	testassert.Eq(t, again.ChatAgent, cfg.ChatAgent, "round-trip chat_agent=%s", again.ChatAgent)
	agent, model, effort := ResolveChat(again)
	wantAgent, wantModel, wantEffort := ResolveChat(cfg)
	testassert.False(t, agent != wantAgent || model != wantModel || effort != wantEffort, "round-trip chat=%s %s %s want %s %s %s", agent, model, effort, wantAgent, wantModel, wantEffort)
}

func TestMissingChatFieldsFallBackToLarge(t *testing.T) {
	setupHome(t)
	payload := minimalPayload(nil)
	payload["kanban_agent"] = "grok"
	payload["kanban_agents"] = map[string]any{"large": "grok", "small": "codex"}
	payload["models"] = map[string]any{
		"kanban": map[string]any{"grok": map[string]any{"large_model": "grok-chat-large", "large_effort": "xhigh"}},
	}
	cfg, err := Validate(payload)
	testassert.NoErr(t, err)
	testassert.Eq(t, cfg.ChatAgent, "grok", "chat_agent=%s", cfg.ChatAgent)
	agent, model, effort := ResolveChat(cfg)
	testassert.False(t, agent != "grok" || model != "grok-chat-large" || effort != "xhigh", "resolved=%s %s %s", agent, model, effort)
}

func TestChatRejectsInvalidValuesAndIgnoresUnknownContent(t *testing.T) {
	setupHome(t)
	cases := []struct {
		models   any
		fragment string
	}{
		{map[string]any{"chat": map[string]any{"codex": map[string]any{"model": 1}}}, "models.chat.codex.model"},
		{map[string]any{"chat": map[string]any{"codex": map[string]any{"model": "a\nb"}}}, "models.chat.codex.model"},
		{map[string]any{"chat": map[string]any{"codex": map[string]any{"effort": "hi\x00gh"}}}, "models.chat.codex.effort"},
	}
	for _, tc := range cases {
		payload := minimalPayload(nil)
		payload["models"] = tc.models
		_, err := Validate(payload)
		if err == nil || !strings.Contains(err.Error(), tc.fragment) {
			t.Fatalf("models=%v err=%v want %s", tc.models, err, tc.fragment)
		}
	}
}

func TestCloneAndFormatCoverChat(t *testing.T) {
	setupHome(t)
	cfg := DefaultConfig()
	cfg.WelcomeComplete = true
	cloned := Clone(cfg)
	cloned.ChatAgent = "claude"
	cloned.Models.Chat["claude"]["model"] = "cloned-model"
	testassert.False(t, cfg.ChatAgent == "claude" || cfg.Models.Chat["claude"]["model"] == "cloned-model", "clone aliased chat settings")
	cfg.ChatAgent = "claude"
	lines, err := FormatConfigLines(cfg, "")
	testassert.NoErr(t, err)
	joined := strings.Join(lines, "\n")
	testassert.Contains(t, joined, Text("config.chat_agent")+": claude", "format missing chat agent:\n%s", joined)
	testassert.Contains(t, joined, Text("config.chat_model")+":", "format missing chat model:\n%s", joined)
}

func TestOverlayChatMergePrefersExplicitThenScopeThenKanban(t *testing.T) {
	setupHome(t)
	scope := DefaultConfig()
	scope.WelcomeComplete = true
	scope.ChatAgent = "codex"
	scope.Models.Chat["claude"] = map[string]string{"model": "scope-chat", "effort": "high"}
	scope.Models.Kanban["claude"]["hard_model"] = "kanban-hard"
	overlay := map[string]any{
		"chat_agent": "claude",
		"models": map[string]any{
			"chat": map[string]any{"claude": map[string]any{"model": "overlay-chat"}},
		},
	}
	merged, err := ApplyOverlay(scope, overlay)
	testassert.NoErr(t, err)
	testassert.Eq(t, merged.ChatAgent, "claude", "chat_agent=%s", merged.ChatAgent)
	if merged.Models.Chat["claude"]["model"] != "overlay-chat" {
		t.Fatalf("model=%s", merged.Models.Chat["claude"]["model"])
	}
	if merged.Models.Chat["claude"]["effort"] != "high" {
		t.Fatalf("effort=%s", merged.Models.Chat["claude"]["effort"])
	}

	overlay = map[string]any{"chat_agent": "claude"}
	merged, err = ApplyOverlay(scope, overlay)
	testassert.NoErr(t, err)
	if merged.Models.Chat["claude"]["model"] != "scope-chat" {
		t.Fatalf("scope chat lost: %s", merged.Models.Chat["claude"]["model"])
	}

	delete(scope.Models.Chat, "claude")
	overlay = map[string]any{"chat_agent": "claude"}
	merged, err = ApplyOverlay(scope, overlay)
	testassert.NoErr(t, err)
	if merged.Models.Chat["claude"]["model"] != "kanban-hard" {
		t.Fatalf("kanban fallback=%s", merged.Models.Chat["claude"]["model"])
	}
}

func TestRepairMissingChatUsesLargeAgent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(EnvConfig, path)
	original := []byte(`{
		"schema_version": 1, "welcome_complete": true, "kanban_agent": "claude",
		"launcher": "foreground",
		"reviewers": {"PMQA":"claude","Security":"codex"},
		"models": {"kanban":{"claude":{"large_model":"my-model","large_effort":"high"}}}
	}`)
	testassert.NoErr(t, os.WriteFile(path, original, 0o644))
	cfg, _, err := Repair(nil)
	testassert.NoErr(t, err)
	testassert.Eq(t, cfg.ChatAgent, "claude", "chat_agent=%s", cfg.ChatAgent)
	if cfg.Models.Chat["claude"]["model"] != "my-model" {
		t.Fatalf("chat model=%s", cfg.Models.Chat["claude"]["model"])
	}
}

func TestLegacyOverlayWithoutChatUsesLarge(t *testing.T) {
	setupHome(t)
	scopeRaw := map[string]any{
		"schema_version": 1, "welcome_complete": true, "kanban_agent": "claude",
		"kanban_agents": map[string]any{"large": "claude", "small": "codex"},
		"launcher":      "tmux", "reviewers": map[string]any{"PMQA": "codex", "Security": "codex"},
		"models": map[string]any{
			"kanban": map[string]any{"claude": map[string]any{"large_model": "legacy-large", "large_effort": "high"}},
		},
	}
	merged, err := MergeOverlayOnRaw(scopeRaw, map[string]any{"launcher": "herdr"})
	testassert.NoErr(t, err)
	agent, model, effort := ResolveChat(merged)
	testassert.False(t, agent != "claude" || model != "legacy-large" || effort != "high", "resolved=%s %s %s", agent, model, effort)
}

func TestExecutionAgentsInUseIncludesDistinctChatAgent(t *testing.T) {
	setupHome(t)
	cfg := DefaultConfig()
	cfg.KanbanAgents["large"] = "codex"
	cfg.KanbanAgents["small"] = "codex"
	cfg.ChatAgent = "claude"
	got := ExecutionAgentsInUse(cfg)
	testassert.False(t, len(got) != 2 || got[0] != "codex" || got[1] != "claude", "%v", got)
	kanban := KanbanAgentsInUse(cfg)
	testassert.False(t, len(kanban) != 1 || kanban[0] != "codex", "kanban in use=%v", kanban)
}

func TestFormatConfigLinesOmitsChatOnlyKanbanModel(t *testing.T) {
	setupHome(t)
	cfg := DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.KanbanAgents["large"] = "codex"
	cfg.KanbanAgents["small"] = "codex"
	cfg.ChatAgent = "claude"
	lines, err := FormatConfigLines(cfg, "")
	testassert.NoErr(t, err)
	joined := strings.Join(lines, "\n")
	testassert.Contains(t, joined, Text("config.chat_agent")+": claude", "missing chat agent:\n%s", joined)
	kanbanLabel := Text("config.kanban_model") + " claude:"
	testassert.NotContains(t, joined, kanbanLabel, "chat-only agent listed as kanban model:\n%s", joined)
	testassert.False(t, !strings.Contains(joined, Text("config.kanban_model")+":") && !strings.Contains(joined, Text("config.kanban_model")+" codex:"), "missing kanban model line:\n%s", joined)
}

func TestReadSentenceCopiesMatch(t *testing.T) {
	want := CommandReadSentence("<rules root>")
	for _, name := range []string{"snippets/commands/README.md", "KANDER-KANBAN-RULES.md", "KANDER-AGENTS.md", "KANDER-BASE-RULES.md"} {
		data, err := rules.File(name)
		testassert.NoErr(t, err)
		testassert.Contains(t, string(data), want, "%s does not carry the conditional read sentence verbatim", name)
	}
}
