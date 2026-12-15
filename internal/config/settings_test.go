package config

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/rules"
)

func TestGitBranchMode(t *testing.T) {
	t.Run("defaults to main-develop", func(t *testing.T) {
		cfg := mustValidate(t, minimalPayload(nil))
		testassert.Eq(t, cfg.Git.BranchMode, GitBranchModeMainDevelop)
		testassert.Eq(t, MainlineBranch(cfg), "develop")
		cfg = mustValidate(t, minimalPayload(map[string]any{"git": map[string]any{}}))
		testassert.Eq(t, cfg.Git.BranchMode, GitBranchModeMainDevelop)
	})
	t.Run("validation", func(t *testing.T) {
		cfg := mustValidate(t, minimalPayload(map[string]any{"git": map[string]any{"branch_mode": "main-only"}}))
		testassert.Eq(t, cfg.Git.BranchMode, GitBranchModeMainOnly)
		testassert.Eq(t, MainlineBranch(cfg), "main")
		for _, value := range []any{"main", "develop", "", true, 1} {
			testassert.Err(t, testassert.ErrOf(Validate(minimalPayload(map[string]any{"git": map[string]any{"branch_mode": value}}))), "accepted %v", value)
		}
		testassert.Err(t, testassert.ErrOf(Validate(minimalPayload(map[string]any{"git": "main-only"}))), "accepted a non-object git section")
	})
	t.Run("repair writes git.branch_mode", func(t *testing.T) {
		path := writeRawScope(t, `{"language":"en"}`)
		mustRepair(t)
		saved, _, err := LoadScopeRaw(false)
		testassert.NoErr(t, err)
		testassert.Eq(t, saved.Git.BranchMode, GitBranchModeMainDevelop)
		git, _ := asObject(readScope(t, path)["git"])
		testassert.Eq(t, git["branch_mode"], any(GitBranchModeMainDevelop), "repair did not write git.branch_mode")
	})
	t.Run("overlay overrides", func(t *testing.T) {
		scope := completeDefaultConfig()
		merged := mustApplyOverlay(t, scope, map[string]any{"git": map[string]any{"branch_mode": "main-only"}})
		testassert.Eq(t, merged.Git.BranchMode, GitBranchModeMainOnly)
		testassert.Eq(t, scope.Git.BranchMode, GitBranchModeMainDevelop)
	})
	t.Run("LoadFor reads overlay of given directory", func(t *testing.T) {
		writeScopeFile(t, filepath.Join(t.TempDir(), "config.json"))
		project := t.TempDir()
		testkit.WriteFile(t, filepath.Join(project, OverlayFilename), `{"git":{"branch_mode":"main-only"}}`)
		cfg, err := LoadFor(project)
		testassert.NoErr(t, err)
		testassert.Eq(t, MainlineBranch(cfg), "main", "overlay of %s ignored", project)
	})
}

func TestIssueResultOnDone(t *testing.T) {
	t.Run("defaults to auto", func(t *testing.T) {
		testassert.Eq(t, mustValidate(t, minimalPayload(nil)).Issue.ResultOnDone, IssueResultAuto)
		testassert.Eq(t, mustValidate(t, minimalPayload(map[string]any{"issue": map[string]any{}})).Issue.ResultOnDone, IssueResultAuto)
	})
	t.Run("validation", func(t *testing.T) {
		for _, mode := range IssueResultModes {
			cfg := mustValidate(t, minimalPayload(map[string]any{"issue": map[string]any{"result_on_done": mode}}))
			testassert.Eq(t, cfg.Issue.ResultOnDone, mode)
		}
		for _, value := range []any{"always", "", true, 1} {
			testassert.Err(t, testassert.ErrOf(Validate(minimalPayload(map[string]any{"issue": map[string]any{"result_on_done": value}}))), "accepted %v", value)
		}
		testassert.Err(t, testassert.ErrOf(Validate(minimalPayload(map[string]any{"issue": "auto"}))), "accepted a non-object issue section")
	})
	t.Run("repair writes issue.result_on_done", func(t *testing.T) {
		writeRawScope(t, `{"language":"en","issue":{"result_on_done":"never"}}`)
		cfg, _ := mustRepair(t)
		testassert.Eq(t, cfg.Issue.ResultOnDone, IssueResultAuto)
		testassert.Eq(t, mustLoad(t, false).Issue.ResultOnDone, IssueResultAuto)
	})
	t.Run("overlay overrides", func(t *testing.T) {
		scope := completeDefaultConfig()
		merged := mustApplyOverlay(t, scope, map[string]any{"issue": map[string]any{"result_on_done": "off"}})
		testassert.Eq(t, merged.Issue.ResultOnDone, IssueResultOff)
		testassert.Eq(t, scope.Issue.ResultOnDone, IssueResultAuto)
	})
}

func TestExecutorCodeMode(t *testing.T) {
	t.Run("defaults off and rejects non-boolean", func(t *testing.T) {
		setupHome(t)
		writeScope(t, scopeDocument(t))
		testassert.False(t, ExecutorCodeMode(mustLoad(t, false)), "a missing executor_code_mode must read as false")
		for _, value := range []any{"true", 1, nil} {
			doc := scopeDocument(t)
			doc["agents"] = map[string]any{"claude": map[string]any{"executor_code_mode": value}}
			testassert.ErrContains(t, testassert.ErrOf(Validate(doc)), Text("config.agent_executor_code_mode"), "value %#v", value)
		}
		doc := scopeDocument(t)
		doc["agents"] = map[string]any{"claude": map[string]any{"executor_code_mode": true}}
		on := mustValidate(t, doc)
		testassert.True(t, ExecutorCodeMode(on))
		lines, err := FormatConfigLinesFor(on, "", "")
		testassert.NoErr(t, err)
		testassert.True(t, slices.Contains(lines, Text("config.executor_code_mode")+": "+FormatSwitch(true)), "kander config does not show the switch: %q", lines)
	})

	// The key on another agent's entry is ignored with a notice that names its JSON
	// path; the agent stays usable and a save writes the value back.
	t.Run("ignored on another agent and preserved on save", func(t *testing.T) {
		setupHome(t)
		doc := scopeDocument(t)
		doc["agents"] = map[string]any{
			"codex":   map[string]any{"executor_code_mode": true},
			"wrapper": map[string]any{"executor_code_mode": true},
		}
		path := writeScope(t, doc)
		cfg := mustLoad(t, false)
		testassert.True(t, HasAgent("codex"))
		testassert.False(t, ExecutorCodeMode(cfg))
		testassert.False(t, cfg.Agents["codex"].ExecutorCodeMode || cfg.Agents["wrapper"].ExecutorCodeMode, "a misplaced key reached the definition")
		var notices []string
		for _, item := range cfg.Ignored {
			if item.Kind == IgnoredMisplacedField {
				notices = append(notices, IgnoredNotice(item))
			}
		}
		testassert.Len(t, notices, 2)
		testassert.Contains(t, notices[0], "agents.codex.executor_code_mode")
		testassert.Contains(t, notices[1], "agents.wrapper.executor_code_mode")
		testassert.NoErr(t, testassert.ErrOf(Save(cfg)))
		saved := readScope(t, path)
		for _, name := range []string{"codex", "wrapper"} {
			v, ok := jsonPath(saved, "agents", name, "executor_code_mode")
			testassert.True(t, ok, "save dropped agents.%s.executor_code_mode", name)
			testassert.Eq(t, v, any(true))
		}
	})

	t.Run("save keeps true and omits false", func(t *testing.T) {
		setupHome(t)
		doc := scopeDocument(t)
		// An absolute path of this platform: Windows does not take /opt/claude as one.
		claudePath := filepath.Join(t.TempDir(), "claude")
		doc["agents"] = map[string]any{"claude": map[string]any{"executor_code_mode": true, "path": claudePath}}
		path := writeScope(t, doc)
		cfg := mustLoad(t, false)
		testassert.NoErr(t, testassert.ErrOf(Save(cfg)))
		v, _ := jsonPath(readScope(t, path), "agents", "claude", "executor_code_mode")
		testassert.Eq(t, v, any(true))
		SetExecutorCodeMode(cfg, false)
		testassert.NoErr(t, testassert.ErrOf(Save(cfg)))
		saved := readScope(t, path)
		testassert.False(t, testassert.OkOf(jsonPath(saved, "agents", "claude", "executor_code_mode")), "false is written as an absent key")
		v, _ = jsonPath(saved, "agents", "claude", "path")
		testassert.Eq(t, v, any(claudePath), "the rest of the entry changed")
	})

	t.Run("overlay never merged", func(t *testing.T) {
		r := setupRepo(t)
		writeJSONFile(t, r.scope, scopeDocument(t))
		writeJSONFile(t, r.overlay, map[string]any{"agents": map[string]any{
			"claude": map[string]any{"executor_code_mode": true},
			"codex":  map[string]any{"executor_code_mode": "not a boolean"},
		}})
		cfg := mustLoad(t, false)
		testassert.False(t, ExecutorCodeMode(cfg), "the overlay value reached the effective configuration")
		testassert.NoKey(t, cfg.Agents, "claude", "an entry that held only the dropped key stayed")
		file, names, err := OverlayAgentFieldOwners("executor_code_mode")
		testassert.NoErr(t, err)
		testassert.True(t, sameFile(t, file, r.overlay))
		testassert.DeepEq(t, names, []string{"claude", "codex"})
	})
}

func validateTUIPayload(t *testing.T, tui map[string]any) (*Config, error) {
	t.Helper()
	return ValidateJSON(testkit.MarshalJSON(t, minimalPayload(map[string]any{"tui": tui})))
}

func TestTUIThemes(t *testing.T) {
	base := func() map[string]any {
		return map[string]any{"columns": 3, "min_column_width": 40, "refresh": 30, "single": false, "theme": "auto"}
	}
	t.Run("named themes and unknown theme error", func(t *testing.T) {
		want := []string{"auto", "light", "light-warm", "light-contrast", "dark", "dark-soft", "dark-contrast", "tide", "dusk", "slate-dark", "slate-light", "matcha-zen", "bamboo-multiplex"}
		testassert.DeepEq(t, TUIThemes, want)
		for _, theme := range TUIThemes {
			tui := base()
			tui["theme"] = theme
			got, err := validateTUIPayload(t, tui)
			testassert.NoErr(t, err, "theme %s", theme)
			testassert.Eq(t, got.TUI.Theme, theme)
		}
		tui := base()
		tui["theme"] = "blue"
		_, err := validateTUIPayload(t, tui)
		testassert.True(t, IsError(err), "expected config error, got %v", err)
		testassert.ErrContains(t, err, "tui.theme")
	})

	t.Run("auto variant themes", func(t *testing.T) {
		got, err := validateTUIPayload(t, base())
		testassert.NoErr(t, err)
		testassert.Eq(t, got.TUI.ThemeLight, DefaultTUIThemeLight)
		testassert.Eq(t, got.TUI.ThemeDark, DefaultTUIThemeDark)

		tui := base()
		tui["theme_light"] = "tide"
		tui["theme_dark"] = "slate-light"
		got, err = validateTUIPayload(t, tui)
		testassert.NoErr(t, err)
		testassert.Eq(t, got.TUI.ThemeLight, "tide")
		testassert.Eq(t, got.TUI.ThemeDark, "slate-light")

		for _, tc := range []struct {
			key   string
			value any
		}{{"theme_light", "auto"}, {"theme_dark", "auto"}, {"theme_light", "blue"}, {"theme_dark", 7}} {
			tui := base()
			tui[tc.key] = tc.value
			_, err := validateTUIPayload(t, tui)
			testassert.True(t, IsError(err), "expected config error for %s=%v", tc.key, tc.value)
			testassert.ErrContains(t, err, "tui."+tc.key)
		}
	})

	t.Run("NamedTUIThemes excludes auto", func(t *testing.T) {
		named := NamedTUIThemes()
		testassert.Len(t, named, len(TUIThemes)-1)
		testassert.False(t, slices.Contains(named, "auto"))
		testassert.True(t, slices.Contains(TUIThemes, "auto"), "NamedTUIThemes mutated TUIThemes")
	})

	t.Run("repair resets invalid auto variant theme", func(t *testing.T) {
		writeRawScope(t, `{
			"schema_version": 1, "welcome_complete": true, "kanban_agent": "claude", "launcher": "foreground",
			"tui": {"columns":5,"min_column_width":40,"refresh":30,"single":false,"theme":"auto","theme_light":"auto","theme_dark":"tide"}
		}`)
		cfg, _ := mustRepair(t)
		testassert.Eq(t, cfg.TUI.ThemeLight, DefaultTUIThemeLight)
		testassert.Eq(t, cfg.TUI.ThemeDark, "tide")
	})

	t.Run("apply overlay merges one auto variant theme", func(t *testing.T) {
		scope := completeDefaultConfig()
		scope.TUI.ThemeLight = "slate-light"
		merged := mustApplyOverlay(t, scope, map[string]any{"tui": map[string]any{"theme_dark": "dusk"}})
		testassert.Eq(t, merged.TUI.ThemeLight, "slate-light")
		testassert.Eq(t, merged.TUI.ThemeDark, "dusk")
		testassert.Eq(t, scope.TUI.ThemeDark, DefaultTUIThemeDark, "scope mutated")
	})
}

func TestChatSettings(t *testing.T) {
	t.Run("defaults match large fallbacks and round-trip", func(t *testing.T) {
		setupHome(t)
		cfg := DefaultConfig()
		testassert.Eq(t, cfg.ChatAgent, cfg.KanbanAgents["hard"])
		for _, agent := range ExecutionAgents {
			entry := cfg.Models.Chat[agent]
			testassert.NotNil(t, entry, "missing chat defaults for %s", agent)
			testassert.Eq(t, entry["model"], KanbanModelFor(cfg.Models.Kanban[agent], "hard"), "%s model", agent)
			if AgentSupportsEffort(agent) {
				testassert.Eq(t, entry["effort"], KanbanEffortFor(cfg.Models.Kanban[agent], "hard"), "%s effort", agent)
			} else {
				testassert.NoKey(t, entry, "effort", "%s chat must not store effort", agent)
			}
		}
		again := mustValidateJSON(t, testkit.MarshalJSON(t, cfg))
		testassert.Eq(t, again.ChatAgent, cfg.ChatAgent)
		agent, model, effort := ResolveChat(again)
		wantAgent, wantModel, wantEffort := ResolveChat(cfg)
		testassert.Eq(t, agent, wantAgent)
		testassert.Eq(t, model, wantModel)
		testassert.Eq(t, effort, wantEffort)
	})

	t.Run("missing chat fields fall back to large", func(t *testing.T) {
		setupHome(t)
		cfg := mustValidate(t, minimalPayload(map[string]any{
			"kanban_agent":  "grok",
			"kanban_agents": map[string]any{"large": "grok", "small": "codex"},
			"models":        map[string]any{"kanban": map[string]any{"grok": map[string]any{"large_model": "grok-chat-large", "large_effort": "xhigh"}}},
		}))
		testassert.Eq(t, cfg.ChatAgent, "grok")
		agent, model, effort := ResolveChat(cfg)
		testassert.Eq(t, agent, "grok")
		testassert.Eq(t, model, "grok-chat-large")
		testassert.Eq(t, effort, "xhigh")
	})

	t.Run("rejects invalid values", func(t *testing.T) {
		setupHome(t)
		for _, tc := range []struct {
			models   any
			fragment string
		}{
			{map[string]any{"chat": map[string]any{"codex": map[string]any{"model": 1}}}, "models.chat.codex.model"},
			{map[string]any{"chat": map[string]any{"codex": map[string]any{"model": "a\nb"}}}, "models.chat.codex.model"},
			{map[string]any{"chat": map[string]any{"codex": map[string]any{"effort": "hi\x00gh"}}}, "models.chat.codex.effort"},
		} {
			testassert.ErrContains(t, testassert.ErrOf(Validate(minimalPayload(map[string]any{"models": tc.models}))), tc.fragment)
		}
	})

	t.Run("clone and format cover chat", func(t *testing.T) {
		setupHome(t)
		cfg := completeDefaultConfig()
		cloned := Clone(cfg)
		cloned.ChatAgent = "claude"
		cloned.Models.Chat["claude"]["model"] = "cloned-model"
		testassert.NotEq(t, cfg.ChatAgent, "claude", "clone aliased chat_agent")
		testassert.NotEq(t, cfg.Models.Chat["claude"]["model"], "cloned-model", "clone aliased chat model")
		cfg.ChatAgent = "claude"
		joined := mustFormatLines(t, cfg)
		testassert.Contains(t, joined, Text("config.chat_agent")+": claude")
		testassert.Contains(t, joined, Text("config.chat_model")+":")
	})

	t.Run("overlay chat merge prefers explicit then scope then kanban", func(t *testing.T) {
		setupHome(t)
		scope := completeDefaultConfig()
		scope.ChatAgent = "codex"
		scope.Models.Chat["claude"] = map[string]string{"model": "scope-chat", "effort": "high"}
		scope.Models.Kanban["claude"]["hard_model"] = "kanban-hard"

		merged := mustApplyOverlay(t, scope, map[string]any{
			"chat_agent": "claude",
			"models":     map[string]any{"chat": map[string]any{"claude": map[string]any{"model": "overlay-chat"}}},
		})
		testassert.Eq(t, merged.ChatAgent, "claude")
		testassert.Eq(t, merged.Models.Chat["claude"]["model"], "overlay-chat")
		testassert.Eq(t, merged.Models.Chat["claude"]["effort"], "high")

		merged = mustApplyOverlay(t, scope, map[string]any{"chat_agent": "claude"})
		testassert.Eq(t, merged.Models.Chat["claude"]["model"], "scope-chat", "scope chat lost")

		delete(scope.Models.Chat, "claude")
		merged = mustApplyOverlay(t, scope, map[string]any{"chat_agent": "claude"})
		testassert.Eq(t, merged.Models.Chat["claude"]["model"], "kanban-hard", "kanban fallback")
	})

	t.Run("repair missing chat uses large agent", func(t *testing.T) {
		writeRawScope(t, `{
			"schema_version": 1, "welcome_complete": true, "kanban_agent": "claude", "launcher": "foreground",
			"reviewers": {"PMQA":"claude","Security":"codex"},
			"models": {"kanban":{"claude":{"large_model":"my-model","large_effort":"high"}}}
		}`)
		cfg, _ := mustRepair(t)
		testassert.Eq(t, cfg.ChatAgent, "claude")
		testassert.Eq(t, cfg.Models.Chat["claude"]["model"], "my-model")
	})

	t.Run("legacy overlay without chat uses large", func(t *testing.T) {
		setupHome(t)
		scopeRaw := map[string]any{
			"schema_version": 1, "welcome_complete": true, "kanban_agent": "claude",
			"kanban_agents": map[string]any{"large": "claude", "small": "codex"},
			"launcher":      "tmux", "reviewers": map[string]any{"PMQA": "codex", "Security": "codex"},
			"models": map[string]any{"kanban": map[string]any{"claude": map[string]any{"large_model": "legacy-large", "large_effort": "high"}}},
		}
		agent, model, effort := ResolveChat(mustMergeOverlayOnRaw(t, scopeRaw, map[string]any{"launcher": "herdr"}))
		testassert.Eq(t, agent, "claude")
		testassert.Eq(t, model, "legacy-large")
		testassert.Eq(t, effort, "high")
	})

	t.Run("agents in use and format omit chat-only kanban model", func(t *testing.T) {
		setupHome(t)
		cfg := completeDefaultConfig()
		cfg.KanbanAgents["large"] = "codex"
		cfg.KanbanAgents["small"] = "codex"
		cfg.ChatAgent = "claude"
		testassert.DeepEq(t, ExecutionAgentsInUse(cfg), []string{"codex", "claude"})
		testassert.DeepEq(t, KanbanAgentsInUse(cfg), []string{"codex"})
		joined := mustFormatLines(t, cfg)
		testassert.Contains(t, joined, Text("config.chat_agent")+": claude")
		testassert.NotContains(t, joined, Text("config.kanban_model")+" claude:", "chat-only agent listed as kanban model")
		testassert.True(t, strings.Contains(joined, Text("config.kanban_model")+":") || strings.Contains(joined, Text("config.kanban_model")+" codex:"), "missing kanban model line:\n%s", joined)
	})
}

func TestReadSentenceCopiesMatch(t *testing.T) {
	want := CommandReadSentence("<rules root>")
	for _, name := range []string{"snippets/commands/README.md", "KANDER-KANBAN-RULES.md", "KANDER-AGENTS.md", "KANDER-BASE-RULES.md"} {
		data, err := rules.File(name)
		testassert.NoErr(t, err)
		testassert.Contains(t, string(data), want, "%s does not carry the conditional read sentence verbatim", name)
	}
}
