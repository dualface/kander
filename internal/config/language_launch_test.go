package config

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func setupCleanLocale(t *testing.T, envLang string) {
	t.Helper()
	setupHome(t)
	t.Cleanup(resetLanguageState)
	ApplyLanguageArgument(nil)
	BindConfigLanguage(nil)
	for _, k := range []string{EnvLangCLI, "LC_ALL", "LC_MESSAGES", "LANG"} {
		t.Setenv(k, "")
	}
	t.Setenv(EnvLang, envLang)
}

func TestCatalogTextFollowsLanguageChanges(t *testing.T) {
	setupHome(t)
	t.Cleanup(resetLanguageState)
	t.Setenv(EnvLang, "en_US.UTF-8")
	const key, en, cn = "cli.error_lang_must_be_cn_or_en", "--lang must be cn, en, or ja", "--lang 只接受 cn、en 或 ja"
	testassert.Eq(t, Text(key), en, "environment")
	BindConfigLanguage(&Config{Language: "cn"})
	testassert.Eq(t, Text(key), cn, "config")
	ApplyLanguageArgument([]string{"--lang", "en"})
	testassert.Eq(t, Text(key), en, "CLI")
	ApplyLanguageArgument(nil)
	testassert.Eq(t, Text(key), cn, "cleared CLI")
	BindConfigLanguage(&Config{Language: "en"})
	testassert.Eq(t, Text(key), en, "changed config")
}

func TestResolveLanguage(t *testing.T) {
	t.Run("ResolveScopeLanguage ignores bound config", func(t *testing.T) {
		setupCleanLocale(t, "en_US.UTF-8")
		BindConfigLanguage(&Config{Language: "ja"})
		testassert.Eq(t, ResolveLanguage(), "ja", "ResolveLanguage should keep the bound value")
		testassert.Eq(t, ResolveScopeLanguage(), "en", "ResolveScopeLanguage should ignore the bound value")
	})
	t.Run("Japanese locale", func(t *testing.T) {
		setupCleanLocale(t, "ja_JP.UTF-8")
		testassert.Eq(t, ResolveLanguage(), "ja", "ja_JP locale should resolve to ja")
	})
}

func TestJapaneseConfigAndMenuLabels(t *testing.T) {
	setupHome(t)
	t.Cleanup(resetLanguageState)
	ApplyLanguageArgument([]string{"--lang", "ja"})
	want := map[string]string{
		"config.kanban_agent":               "かんばん Agent",
		"config.kanban_model":               "かんばんモデル",
		"config.large":                      "大規模",
		"config.launcher":                   "起動方式",
		"config.small":                      "小規模",
		"menu.launcher":                     "起動方式",
		"menu.model_2":                      "codex モデル",
		"menu.effort_2":                     "codex 推論強度",
		"menu.large_task":                   "大規模タスク",
		"menu.review":                       "レビュー",
		"menu.models_and_reasoning_efforts": "モデルと推論強度",
		"menu.reasoning_effort_for":         "codex の推論強度は?",
		"menu.reasoning_effort_for_s":       "codexの推論強度は?",
		"config.languageLabels.ja":          "日本語",
	}
	for id, expected := range want {
		got := Text(id)
		switch id {
		case "menu.model_2", "menu.effort_2", "menu.reasoning_effort_for", "menu.reasoning_effort_for_s":
			got = Text(id, "codex")
		}
		testassert.Eq(t, got, expected, id)
	}
	testassert.Eq(t, FormatLanguageSummary("ja"), "日本語")
}

func TestAgentLanguageDefaultsFollowInterfaceLanguage(t *testing.T) {
	setupHome(t)
	payload := map[string]any{
		"schema_version": 1, "welcome_complete": true, "kanban_agent": "codex", "launcher": "tmux",
		"reviewers": map[string]any{"PM": "codex", "CSA": "codex", "Hacker": "codex", "QA": "codex"},
	}
	testassert.Eq(t, mustValidate(t, payload).AgentLanguage, "en", "missing language should derive en")
	payload["language"] = "cn"
	testassert.Eq(t, mustValidate(t, payload).AgentLanguage, "zh-CN", "cn config should derive zh-CN")
	payload["agent_language"] = " ja "
	testassert.Eq(t, mustValidate(t, payload).AgentLanguage, "ja", "explicit value should be kept trimmed")
	payload["agent_language"] = strings.Repeat("语", 64)
	testassert.Eq(t, utf8.RuneCountInString(mustValidate(t, payload).AgentLanguage), 64, "64 multibyte characters must be accepted")
	payload["agent_language"] = "\uFFFD"
	testassert.Eq(t, mustValidate(t, payload).AgentLanguage, "\uFFFD", "literal replacement character is valid")
	for _, bad := range []any{"", "   ", nil, 3, "a\nb", "a\rb", "a\u2028b", "a\u2029b", "a\u0085b", "\u2028ja", "ja\n", strings.Repeat("x", 65), strings.Repeat("语", 65)} {
		payload["agent_language"] = bad
		_, err := Validate(payload)
		testassert.True(t, IsError(err), "expected error for agent_language %#v, got %v", bad, err)
	}
	testassert.Eq(t, DefaultAgentLanguage("nope"), "en", "unknown interface language must fall back to en")
	testassert.Eq(t, DefaultAgentLanguage("ja"), "ja", "ja interface language must derive agent_language ja")
}

func TestRepairDerivesAgentLanguageFromStoredLanguage(t *testing.T) {
	path := writeRawScope(t, `{"language":"cn"}`)
	cfg, _ := mustRepair(t)
	testassert.Eq(t, cfg.Language, "cn")
	testassert.Eq(t, cfg.AgentLanguage, "zh-CN")

	testkit.WriteConfig(t, path, `{"language":"cn","agent_language":"ja"}`)
	cfg, _ = mustRepair(t)
	testassert.Eq(t, cfg.AgentLanguage, "ja", "explicit agent_language lost")

	testkit.WriteConfig(t, path, `{"language":"cn","agent_language":""}`)
	cfg, _ = mustRepair(t)
	testassert.Eq(t, cfg.AgentLanguage, "zh-CN", "empty agent_language should be repaired from language")
}

func TestLanguageConstraint(t *testing.T) {
	for value, want := range map[string]string{
		"zh-CN": "本任务所有相关会话的硬性约束：使用 zh-CN 语言与用户交流。",
		"ja":    "本タスクに関連するすべての会話の必須要件：ja でユーザーとやり取りしてください。",
		"en":    `Hard requirement for every conversation related to this task: communicate with the user in "en".`,
		"fr":    `Hard requirement for every conversation related to this task: communicate with the user in "fr".`,
	} {
		testassert.CheckEq(t, LanguageConstraint(value), want, "%q", value)
	}
	for _, value := range []string{"", "a\nb", "ja\x1b[0m", strings.Repeat("x", 65)} {
		testassert.CheckEq(t, LanguageConstraint(value), "", "invalid %q", value)
	}
}

func TestLaunchTimeoutOnlyRaises(t *testing.T) {
	for _, tc := range []struct {
		extended   bool
		base, want time.Duration
	}{
		{false, 15 * time.Second, 15 * time.Second},
		{true, 15 * time.Second, ExtendedLaunchTimeout},
		{true, 150 * time.Second, 150 * time.Second},
	} {
		testassert.Eq(t, LaunchTimeout(tc.extended, tc.base), tc.want, "LaunchTimeout(%v, %v)", tc.extended, tc.base)
	}
}

func TestExtendedLaunchTimeouts(t *testing.T) {
	t.Run("schema", func(t *testing.T) {
		raw := mustDocument(t, DefaultConfig())
		delete(raw, "extended_launch_timeouts")
		testassert.False(t, mustValidate(t, raw).ExtendedLaunchTimeouts, "missing key")
		raw["extended_launch_timeouts"] = "yes"
		testassert.ErrContains(t, testassert.ErrOf(Validate(raw)), "extended_launch_timeouts", "non-boolean accepted")
		raw["extended_launch_timeouts"] = true
		testassert.True(t, mustValidate(t, raw).ExtendedLaunchTimeouts, "true")
	})
	t.Run("overlay and format", func(t *testing.T) {
		setupHome(t)
		merged, err := MergeScopeAndOverlay(completeDefaultConfig(), map[string]any{"extended_launch_timeouts": true})
		testassert.NoErr(t, err)
		testassert.True(t, merged.ExtendedLaunchTimeouts)
		want := Text("config.extended_launch_timeouts") + ": " + Text("config.switch_on")
		testassert.Contains(t, mustFormatLines(t, merged), want)
	})
}

func resetLauncherRegistry(t *testing.T) {
	t.Helper()
	launcherRegistry.Lock()
	saved, savedSources := launcherRegistry.names, launcherRegistry.sources
	launcherRegistry.names, launcherRegistry.sources = nil, nil
	launcherRegistry.Unlock()
	t.Cleanup(func() {
		launcherRegistry.Lock()
		launcherRegistry.names, launcherRegistry.sources = saved, savedSources
		launcherRegistry.Unlock()
	})
}

func TestLauncherRegistry(t *testing.T) {
	defaults := []string{"auto", "tmux", "tmux-session", "herdr", "herdr-core", "luvus", "foreground", "console"}
	t.Run("defaults without registration", func(t *testing.T) {
		resetLauncherRegistry(t)
		testassert.DeepEq(t, LauncherNames(), defaults)
		testassert.Len(t, RegisteredLauncherNames(), 0)
		for _, name := range defaults {
			testassert.True(t, ValidLauncherName(name), "default launcher %q rejected", name)
		}
		testassert.NoErr(t, testassert.ErrOf(validateLauncher("tmux")))
		testassert.Err(t, testassert.ErrOf(validateLauncher("wezterm")), "unregistered launcher accepted")
	})
	t.Run("RegisterLauncherNames adds names", func(t *testing.T) {
		resetLauncherRegistry(t)
		RegisterLauncherNames("wezterm")
		testassert.True(t, ValidLauncherName("wezterm"))
		testassert.NoErr(t, testassert.ErrOf(validateLauncher("wezterm")))
		testassert.DeepEq(t, LauncherNames(), append(append([]string{}, defaults...), "wezterm"))
	})
	t.Run("RegisterLauncherNames is idempotent", func(t *testing.T) {
		resetLauncherRegistry(t)
		RegisterLauncherNames("tmux", "wezterm", "")
		RegisterLauncherNames("wezterm", "tmux")
		testassert.DeepEq(t, RegisteredLauncherNames(), []string{"tmux", "wezterm"})
		testassert.DeepEq(t, LauncherNames(), append(append([]string{}, defaults...), "wezterm"))
	})
	t.Run("source supplies names lazily", func(t *testing.T) {
		resetLauncherRegistry(t)
		calls := 0
		RegisterLauncherNameSource(func() []string { calls++; return []string{"zellij", "tmux", ""} })
		testassert.Eq(t, calls, 0, "source called at registration")
		testassert.DeepEq(t, LauncherNames(), append(append([]string{}, defaults...), "zellij"))
		testassert.NoErr(t, testassert.ErrOf(validateLauncher("zellij")))
		testassert.Len(t, RegisteredLauncherNames(), 0)
	})
}
