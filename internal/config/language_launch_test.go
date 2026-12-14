package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestCatalogTextFollowsLanguageChanges(t *testing.T) {
	setupHome(t)
	t.Cleanup(resetLanguageState)
	t.Setenv(EnvLang, "en_US.UTF-8")
	testassert.Eq(t, Text("cli.error_lang_must_be_cn_or_en"), "--lang must be cn, en, or ja", "environment")
	BindConfigLanguage(&Config{Language: "cn"})
	testassert.Eq(t, Text("cli.error_lang_must_be_cn_or_en"), "--lang 只接受 cn、en 或 ja", "config")
	ApplyLanguageArgument([]string{"--lang", "en"})
	testassert.Eq(t, Text("cli.error_lang_must_be_cn_or_en"), "--lang must be cn, en, or ja", "CLI")
	ApplyLanguageArgument(nil)
	testassert.Eq(t, Text("cli.error_lang_must_be_cn_or_en"), "--lang 只接受 cn、en 或 ja", "cleared CLI")
	BindConfigLanguage(&Config{Language: "en"})
	testassert.Eq(t, Text("cli.error_lang_must_be_cn_or_en"), "--lang must be cn, en, or ja", "changed config")
}

func TestResolveScopeLanguageIgnoresBoundConfig(t *testing.T) {
	setupHome(t)
	t.Cleanup(resetLanguageState)
	ApplyLanguageArgument(nil)
	t.Setenv(EnvLangCLI, "")
	t.Setenv(EnvLang, "en_US.UTF-8")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "")
	BindConfigLanguage(&Config{Language: "ja"})
	testassert.Eq(t, ResolveLanguage(), "ja", "ResolveLanguage should keep the bound value")
	testassert.Eq(t, ResolveScopeLanguage(), "en", "ResolveScopeLanguage should ignore the bound value")
}

func TestResolveLanguageJapaneseLocale(t *testing.T) {
	setupHome(t)
	t.Cleanup(resetLanguageState)
	ApplyLanguageArgument(nil)
	BindConfigLanguage(nil)
	t.Setenv(EnvLangCLI, "")
	t.Setenv(EnvLang, "ja_JP.UTF-8")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "")
	testassert.Eq(t, ResolveLanguage(), "ja", "ja_JP locale should resolve to ja")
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
		testassert.Eq(t, got, expected, "%s = %q, want %q", id, got, expected)
	}
	if FormatLanguageSummary("ja") != "日本語" {
		t.Fatalf("FormatLanguageSummary(ja)=%q", FormatLanguageSummary("ja"))
	}
}

func TestAgentLanguageDefaultsFollowInterfaceLanguage(t *testing.T) {
	setupHome(t)
	base := func() map[string]any {
		return map[string]any{
			"schema_version":   1,
			"welcome_complete": true,
			"kanban_agent":     "codex",
			"launcher":         "tmux",
			"reviewers":        map[string]any{"PM": "codex", "CSA": "codex", "Hacker": "codex", "QA": "codex"},
		}
	}
	payload := base()
	cfg, err := Validate(payload)
	testassert.NoErr(t, err)
	testassert.Eq(t, cfg.AgentLanguage, "en", "missing language should derive en, got %q", cfg.AgentLanguage)
	payload["language"] = "cn"
	if cfg, err = Validate(payload); err != nil || cfg.AgentLanguage != "zh-CN" {
		t.Fatalf("cn config should derive zh-CN, got %q err=%v", cfg.AgentLanguage, err)
	}
	payload["agent_language"] = " ja "
	if cfg, err = Validate(payload); err != nil || cfg.AgentLanguage != "ja" {
		t.Fatalf("explicit value should be kept trimmed, got %q err=%v", cfg.AgentLanguage, err)
	}
	if cfg, err = Validate(map[string]any{"schema_version": 1, "welcome_complete": true, "kanban_agent": "codex", "launcher": "tmux",
		"reviewers":      map[string]any{"PM": "codex", "CSA": "codex", "Hacker": "codex", "QA": "codex"},
		"agent_language": strings.Repeat("语", 64)}); err != nil || utf8.RuneCountInString(cfg.AgentLanguage) != 64 {
		t.Fatalf("64 multibyte characters must be accepted: %q err=%v", cfg.AgentLanguage, err)
	}
	payload["agent_language"] = "\uFFFD"
	if cfg, err = Validate(payload); err != nil || cfg.AgentLanguage != "\uFFFD" {
		t.Fatalf("a literal replacement character is a valid single-line value, got %q err=%v", cfg.AgentLanguage, err)
	}
	for _, bad := range []any{"", "   ", nil, 3, "a\nb", "a\rb", "a\u2028b", "a\u2029b", "a\u0085b", "\u2028ja", "ja\n", strings.Repeat("x", 65), strings.Repeat("语", 65)} {
		payload["agent_language"] = bad
		if _, err := Validate(payload); !IsError(err) {
			t.Fatalf("expected error for agent_language %#v, got %v", bad, err)
		}
	}
	testassert.Eq(t, DefaultAgentLanguage("nope"), "en", "unknown interface language must fall back to en")
	testassert.Eq(t, DefaultAgentLanguage("ja"), "ja", "ja interface language must derive agent_language ja")
}

func TestRepairDerivesAgentLanguageFromStoredLanguage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(EnvConfig, path)
	testassert.NoErr(t, os.WriteFile(path, []byte(`{"language":"cn"}`), 0o644))
	cfg, _, err := Repair(nil)
	testassert.NoErr(t, err)
	testassert.False(t, cfg.Language != "cn" || cfg.AgentLanguage != "zh-CN", "language=%q agent_language=%q", cfg.Language, cfg.AgentLanguage)
	testassert.NoErr(t, os.WriteFile(path, []byte(`{"language":"cn","agent_language":"ja"}`), 0o644))
	if cfg, _, err = Repair(nil); err != nil || cfg.AgentLanguage != "ja" {
		t.Fatalf("explicit agent_language lost: %q err=%v", cfg.AgentLanguage, err)
	}
	testassert.NoErr(t, os.WriteFile(path, []byte(`{"language":"cn","agent_language":""}`), 0o644))
	if cfg, _, err = Repair(nil); err != nil || cfg.AgentLanguage != "zh-CN" {
		t.Fatalf("empty agent_language should be repaired from language: %q err=%v", cfg.AgentLanguage, err)
	}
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
		extended bool
		base     time.Duration
		want     time.Duration
	}{
		{false, 15 * time.Second, 15 * time.Second},
		{true, 15 * time.Second, ExtendedLaunchTimeout},
		{true, 150 * time.Second, 150 * time.Second},
	} {
		testassert.Eq(t, LaunchTimeout(tc.extended, tc.base), tc.want, "LaunchTimeout(%v, %v)", tc.extended, tc.base)
	}
}

func TestExtendedLaunchTimeoutsSchema(t *testing.T) {
	raw, err := DocumentFromConfig(DefaultConfig())
	testassert.NoErr(t, err)
	delete(raw, "extended_launch_timeouts")
	cfg, err := Validate(raw)
	testassert.False(t, err != nil || cfg.ExtendedLaunchTimeouts, "missing key: extended=%v err=%v", cfg != nil && cfg.ExtendedLaunchTimeouts, err)
	raw["extended_launch_timeouts"] = "yes"
	testassert.ErrContains(t, testassert.ErrOf(Validate(raw)), "extended_launch_timeouts", "non-boolean accepted")
	raw["extended_launch_timeouts"] = true
	if cfg, err = Validate(raw); err != nil || !cfg.ExtendedLaunchTimeouts {
		t.Fatalf("true: extended=%v err=%v", cfg != nil && cfg.ExtendedLaunchTimeouts, err)
	}
}

func TestExtendedLaunchTimeoutsOverlayAndFormat(t *testing.T) {
	setupHome(t)
	scope := DefaultConfig()
	scope.WelcomeComplete = true
	merged, err := MergeScopeAndOverlay(scope, map[string]any{"extended_launch_timeouts": true})
	testassert.False(t, err != nil || !merged.ExtendedLaunchTimeouts, "overlay: extended=%v err=%v", merged != nil && merged.ExtendedLaunchTimeouts, err)
	lines, err := FormatConfigLines(merged, "")
	testassert.NoErr(t, err)
	want := Text("config.extended_launch_timeouts") + ": " + Text("config.switch_on")
	if joined := strings.Join(lines, "\n"); !strings.Contains(joined, want) {
		t.Fatalf("format missing %q:\n%s", want, joined)
	}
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

func TestLauncherNamesDefaultWithoutRegistration(t *testing.T) {
	resetLauncherRegistry(t)
	want := []string{"auto", "tmux", "tmux-session", "herdr", "herdr-core", "luvus", "foreground", "console"}
	testassert.DeepEq(t, LauncherNames(), want, "LauncherNames()")
	if got := RegisteredLauncherNames(); len(got) != 0 {
		t.Fatalf("RegisteredLauncherNames()=%q, want none", got)
	}
	for _, name := range want {
		testassert.True(t, ValidLauncherName(name), "default launcher %q rejected", name)
	}
	testassert.NoErr(t, testassert.ErrOf(validateLauncher("tmux")), "default launcher rejected by config validation")
	testassert.Err(t, testassert.ErrOf(validateLauncher("wezterm")), "unregistered launcher accepted")
}

func TestRegisterLauncherNamesAddsNames(t *testing.T) {
	resetLauncherRegistry(t)
	RegisterLauncherNames("wezterm")
	testassert.True(t, ValidLauncherName("wezterm"), "registered launcher rejected")
	testassert.NoErr(t, testassert.ErrOf(validateLauncher("wezterm")), "registered launcher rejected by config validation")
	want := []string{"auto", "tmux", "tmux-session", "herdr", "herdr-core", "luvus", "foreground", "console", "wezterm"}
	testassert.DeepEq(t, LauncherNames(), want, "LauncherNames()")
}

func TestRegisterLauncherNamesIsIdempotent(t *testing.T) {
	resetLauncherRegistry(t)
	RegisterLauncherNames("tmux", "wezterm", "")
	RegisterLauncherNames("wezterm", "tmux")
	if got, want := RegisteredLauncherNames(), []string{"tmux", "wezterm"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("RegisteredLauncherNames()=%q, want %q", got, want)
	}
	want := []string{"auto", "tmux", "tmux-session", "herdr", "herdr-core", "luvus", "foreground", "console", "wezterm"}
	testassert.DeepEq(t, LauncherNames(), want, "LauncherNames()")
}

func TestLauncherNameSourceSuppliesNamesLazily(t *testing.T) {
	resetLauncherRegistry(t)
	calls := 0
	RegisterLauncherNameSource(func() []string {
		calls++
		return []string{"zellij", "tmux", ""}
	})
	testassert.Eq(t, calls, 0, "source called at registration: %d", calls)
	want := []string{"auto", "tmux", "tmux-session", "herdr", "herdr-core", "luvus", "foreground", "console", "zellij"}
	testassert.DeepEq(t, LauncherNames(), want, "LauncherNames()")
	testassert.NoErr(t, testassert.ErrOf(validateLauncher("zellij")), "source launcher rejected by config validation")
	if got := RegisteredLauncherNames(); len(got) != 0 {
		t.Fatalf("RegisteredLauncherNames()=%q, want only pushed names", got)
	}
}
