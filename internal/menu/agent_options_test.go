package menu

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func isolateMenuAgentDirs(t *testing.T, shareDir string) {
	t.Helper()
	saved := config.AgentDefinitionDirs
	config.AgentDefinitionDirs = func() []config.AgentDefinitionDir {
		return []config.AgentDefinitionDir{{
			Source: config.AgentSourceGlobal,
			Root:   shareDir,
			Path:   filepath.Join(shareDir, config.AgentDefinitionsDirName),
		}}
	}
	config.ReloadAgentDefinitions()
	t.Cleanup(func() {
		config.AgentDefinitionDirs = saved
		config.ReloadAgentDefinitions()
	})
}

func TestDoctorAgentDefinitionsInventory(t *testing.T) {
	share := t.TempDir()
	agentsDir := filepath.Join(share, config.AgentDefinitionsDirName)
	testassert.NoErr(t, os.MkdirAll(agentsDir, 0o700))
	isolateMenuAgentDirs(t, share)

	// No external files: healthy, zero lines.
	healthy := true
	lines := CaptureReport(func() { healthy = reportAgentDefinitions() })
	testassert.True(t, healthy)
	testassert.Len(t, lines, 0)

	// Valid external agent + valid override of claude.
	testkit.WriteConfig(t, filepath.Join(agentsDir, "myplugin.json"), `{"schema_version":2,"name":"myplugin","display_name":"My Plugin","path":"myplugin","args":{"start":["--model","{model}"]},"session":{"mode":"none"}}`)
	testkit.WriteConfig(t, filepath.Join(agentsDir, "claude.json"), `{"schema_version":2,"name":"claude","display_name":"Claude Custom","path":"claude","args":{"start":["--model","{model}"]},"session":{"mode":"none"}}`)
	config.ReloadAgentDefinitions()

	lines = CaptureReport(func() { healthy = reportAgentDefinitions() })
	testassert.True(t, healthy, "expected healthy for valid global definitions, lines=%+v", lines)
	hasLine := func(level, substr string) bool {
		return slices.ContainsFunc(lines, func(l ReportLine) bool { return l.Level == level && strings.Contains(l.Text, substr) })
	}
	testassert.True(t, hasLine(LevelOK, "My Plugin"), "missing My Plugin: %+v", lines)
	testassert.True(t, hasLine(LevelOK, "Claude Custom"), "missing Claude Custom: %+v", lines)
	testassert.True(t, hasLine(LevelInfo, "agents/claude.json"), "missing embedded hint: %+v", lines)

	// Broken override makes doctor unhealthy while embedded claude stays active.
	testkit.WriteConfig(t, filepath.Join(agentsDir, "claude.json"), `{broken`)
	config.ReloadAgentDefinitions()
	lines = CaptureReport(func() { healthy = reportAgentDefinitions() })
	testassert.False(t, healthy, "expected unhealthy for broken claude.json, lines=%+v", lines)
	testassert.True(t, config.HasAgent("claude"), "embedded claude fallback should remain active")
}

func TestDoctorConfiguredAgentHelpers(t *testing.T) {
	share := t.TempDir()
	agentsDir := filepath.Join(share, config.AgentDefinitionsDirName)
	helperDir := filepath.Join(agentsDir, "helperagent")
	testassert.NoErr(t, os.MkdirAll(helperDir, 0o700))
	isolateMenuAgentDirs(t, share)

	// Build a tiny helper executable inside helperDir.
	src := filepath.Join(t.TempDir(), "main.go")
	testkit.WriteFile(t, src, "package main\nfunc main(){}\n")
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	out, err := exec.Command("go", "build", "-o", filepath.Join(helperDir, "discover"+ext), src).CombinedOutput()
	testassert.NoErr(t, err, "build helper:\n%s", out)

	// Missing allocate helper + present discovery helper.
	testkit.WriteConfig(t, filepath.Join(agentsDir, "helperagent.json"), `{
  "schema_version": 2, "name": "helperagent", "path": "helperagent",
  "args": { "start": ["--model", "{model}"] },
  "session": { "mode": "discovered", "discovery": { "command": ["{def_dir}/helperagent/discover", "list"], "format": "lines" } }
}`)
	testkit.WriteConfig(t, filepath.Join(agentsDir, "missingalloc.json"), `{
  "schema_version": 2, "name": "missingalloc", "path": "missingalloc",
  "args": { "start": ["--session", "{session}"], "resume": ["--resume", "{session}"] },
  "session": { "mode": "allocated", "allocate": { "command": ["definitely-missing-alloc-helper-xyz"], "output": { "source": "stdout", "parse": "last_line" } } }
}`)
	config.ReloadAgentDefinitions()

	cfg := config.DefaultConfig()
	cfg.KanbanAgent = "helperagent"
	cfg.KanbanAgents = map[string]string{"large": "helperagent", "small": "helperagent"}

	healthy := false
	lines := CaptureReport(func() { healthy = reportConfiguredAgentHelpers(cfg) })
	testassert.True(t, healthy, "expected healthy for present discovery helper, lines=%+v", lines)

	cfg.KanbanAgents["small"] = "missingalloc"
	lines = CaptureReport(func() { healthy = reportConfiguredAgentHelpers(cfg) })
	testassert.False(t, healthy, "expected unhealthy for missing allocate helper, lines=%+v", lines)
}

func installGlobalAgentDefs(t *testing.T, defs map[string]map[string]any) {
	t.Helper()
	dir := t.TempDir()
	for name, doc := range defs {
		doc["schema_version"] = 2
		doc["name"] = name
		testkit.WriteConfig(t, filepath.Join(dir, name+".json"), doc)
	}
	prev := config.AgentDefinitionDirs
	config.AgentDefinitionDirs = func() []config.AgentDefinitionDir {
		return []config.AgentDefinitionDir{{Source: config.AgentSourceGlobal, Path: dir}}
	}
	config.ReloadAgentDefinitions()
	t.Cleanup(func() {
		config.AgentDefinitionDirs = prev
		config.ReloadAgentDefinitions()
	})
}

func TestCustomAgentChoicesAndDisplayName(t *testing.T) {
	isolateOverlay(t)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	executable, err := os.Executable()
	testassert.NoErr(t, err)
	installGlobalAgentDefs(t, map[string]map[string]any{
		"helper": {
			"display_name": "Helper Agent",
			"path":         executable,
			"process_name": "node",
			"args":         map[string]any{"start": []string{"--session-id", "{session}"}, "resume": []string{"--resume", "{session}"}},
			"session":      map[string]any{"mode": "generated"},
		},
	})
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.KanbanAgents["large"], cfg.KanbanAgents["small"] = "helper", "helper"
	saveConfig(t, cfg)
	choices := mustSession(t, mustLoad(t, false)).ExecutionChoices()
	idx := slices.IndexFunc(choices, func(c Choice) bool { return c.Value == "helper" })
	testassert.True(t, idx >= 0, "custom agent absent")
	testassert.Eq(t, choices[idx].Label, "Helper Agent")
	testassert.Eq(t, config.AgentProcessName("helper"), "node")
}

func TestReviewerChoicesFollowReviewTemplates(t *testing.T) {
	exe, err := os.Executable()
	testassert.NoErr(t, err)
	installGlobalAgentDefs(t, map[string]map[string]any{
		"helper": {
			"path":    exe,
			"args":    map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--x"}},
			"session": map[string]any{"mode": "none"},
			"review": map[string]any{
				"cwd": config.ReviewCWDRuntime, "output_name": "out.txt",
				"output": map[string]any{"source": "file", "parse": "raw"},
			},
		},
		"plain": {
			"path":    exe,
			"args":    map[string]any{"start": []string{}, "resume": []string{}},
			"session": map[string]any{"mode": "none"},
		},
	})
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	values := choiceValues(mustSession(t, cfg).ReviewerChoicesFor("codex"))
	testassert.True(t, slices.Contains(values, "helper"), "reviewer choices=%v", values)
	testassert.False(t, slices.Contains(values, "plain"), "reviewer choices=%v", values)
}

func TestReviewModelFieldsHideCursorEffort(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	for _, scale := range config.TaskScales {
		cfg.Reviewers[scale]["PMQA"] = "cursor"
	}
	for _, field := range mustSession(t, cfg).ReviewModelFieldsFor("PMQA", "large") {
		testassert.False(t, field.field == "large_effort" || field.field == "effort", "review effort shown for cursor")
	}
}

func TestModelFieldsOmitTheModelAStartTemplateDoesNotTake(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.KanbanAgents["large"] = "droid"
	cfg.KanbanAgents["small"] = "claude"
	cfg.ChatAgent = "droid"
	s := mustSession(t, cfg)
	testassert.Len(t, s.ExecutionModelFieldsFor("large"), 0)
	testassert.Len(t, s.ChatModelFieldsFor(), 0)
	testassert.NotEq(t, len(s.ExecutionModelFieldsFor("small")), 0, "claude execution fields missing")
	s.Config.ChatAgent = "claude"
	testassert.NotEq(t, len(s.ChatModelFieldsFor()), 0, "claude chat fields missing")
	// An agent that takes an effort but no model keeps its effort field.
	installGlobalAgentDefs(t, map[string]map[string]any{
		"effort-only": {
			"path":    "effort-only",
			"args":    map[string]any{"start": []string{"--effort", "{effort}"}, "resume": []string{}},
			"session": map[string]any{"mode": "none"},
		},
	})
	s.Config.KanbanAgents["large"] = "effort-only"
	s.Config.ChatAgent = "effort-only"
	for name, fields := range map[string][]ModelField{"execution": s.ExecutionModelFieldsFor("large"), "chat": s.ChatModelFieldsFor()} {
		testassert.Len(t, fields, 1, "%s fields", name)
		testassert.True(t, fields[0].FieldName() == "large_effort" || fields[0].FieldName() == "effort", "%s fields=%v", name, fields)
	}
}

func TestSessionKeepsStoredAgentLanguage(t *testing.T) {
	existing := config.DefaultConfig()
	existing.WelcomeComplete, existing.Language, existing.AgentLanguage = true, "en", "ja"
	session := mustSession(t, existing)
	testassert.Eq(t, session.Config.AgentLanguage, "ja")
	session.SetAgentLanguage("  ko ")
	testassert.Eq(t, session.Config.AgentLanguage, "ko", "SetAgentLanguage should trim")
}

func TestAgentLanguageChoicesFollowInterfaceLanguageAndPreserveOutOfList(t *testing.T) {
	t.Setenv(config.EnvLangCLI, "")
	config.ApplyLanguageArgument(nil)
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
	values := []string{"en", "zh-CN", "zh-TW", "ja", "ko", "es", "fr", "de"}
	labels := map[string][]string{
		"en": {"English", "Simplified Chinese", "Traditional Chinese", "Japanese", "Korean", "Spanish", "French", "German"},
		"cn": {"英语", "简体中文", "繁体中文", "日语", "韩语", "西班牙语", "法语", "德语"},
		"ja": {"英語", "簡体字中国語", "繁体字中国語", "日本語", "韓国語", "スペイン語", "フランス語", "ドイツ語"},
	}
	for _, language := range []string{"en", "cn", "ja"} {
		config.BindConfigLanguage(&config.Config{Language: language})
		want := make([]Choice, len(values))
		for i, value := range values {
			want[i] = Choice{Value: value, Label: labels[language][i]}
		}
		testassert.True(t, slices.Equal(agentLanguageChoices("zh-CN"), want), "%s choices mismatch", language)

		existing := config.DefaultConfig()
		existing.WelcomeComplete, existing.AgentLanguage = true, "pt"
		got := mustSession(t, existing).AgentLanguageChoices()
		testassert.True(t, slices.Equal(got, append(want, Choice{Value: "pt", Label: "pt"})), "%s out-of-list choices=%+v", language, got)
	}
}

func TestCombinedReviewProjectOverridesAndRestore(t *testing.T) {
	session, path := tempOverlaySession(t)
	const role = config.CombinedReviewRole
	session.SetReviewer("large", role, "claude")
	session.NoteModelOverride(session.ReviewModelFieldsFor(role, "large")[0], "scope-combined")
	session.SetReviewMode("large", config.ReviewModeCombined)
	saveSession(t, session)
	setTarget(t, session, config.TargetOverlay)
	testassert.Eq(t, session.Config.CombinedReview["large"]["model"], "scope-combined")
	_ = session.ReviewModelFieldsFor(role, "small")
	testassert.False(t, session.FieldOverridden("combined_review"), "preview created a project override")
	session.SetReviewer("large", role, "codex")
	session.NoteModelOverride(session.ReviewModelFieldsFor(role, "large")[0], "project-combined")
	saveSession(t, session)
	scope := mustLoadScope(t, false)
	testassert.Eq(t, scope.CombinedReview["large"]["model"], "scope-combined", "project edit changed scope")
	assertOverlayEq(t, mustReadOverlay(t, path), "project-combined", "combined_review", "large", "model")
	testassert.NoErr(t, session.RestoreSection("review"))
	testassert.DeepEq(t, session.Config.CombinedReview, scope.CombinedReview)
	testassert.False(t, session.FieldOverridden("combined_review"))
}

func TestReviewerSwitchKeepsModelsWithAgent(t *testing.T) {
	for _, target := range []string{config.TargetScope, config.TargetOverlay} {
		for _, scale := range config.TaskScales {
			for _, next := range []string{"grok", "cursor", "claude"} {
				t.Run(target+"/"+scale+"/"+next, func(t *testing.T) {
					s, path := sessionWith(t, target, func(cfg *config.Config) {
						cfg.Models.ReviewRoles["PMQA"] = map[string]string{
							"model": "legacy-model", "effort": "legacy-effort",
							"large_model": "old-large", "small_model": "old-small",
						}
					}, nil)
					s.SetReviewer(scale, "PMQA", next)
					other := "small"
					if scale == other {
						other = "large"
					}
					check := func(cfg *config.Config) {
						t.Helper()
						model, effort := config.ReviewModelFor(cfg, next, "PMQA", scale)
						want := cfg.Models.Review[next]
						testassert.Eq(t, model, want["model"])
						testassert.Eq(t, effort, want["effort"])
						model, effort = config.ReviewModelFor(cfg, "codex", "PMQA", other)
						testassert.Eq(t, model, "old-"+other)
						testassert.Eq(t, effort, "legacy-effort")
					}
					check(s.Config)
					// Rebuilding the form must not seed a legacy value back into the selection.
					fields := s.ReviewModelFieldsFor("PMQA", scale)
					testassert.Eq(t, fields[0].Value(), s.Config.Models.Review[next]["model"], "stale field")
					if next == "cursor" {
						testassert.Len(t, fields, 1, "cursor effort visible")
					}
					saveSession(t, s)
					raw, err := config.LoadScopeDocument(false)
					testassert.NoErr(t, err)
					loaded, err := config.MergeOverlayOnRaw(raw, mustReadOverlay(t, path))
					testassert.NoErr(t, err)
					check(loaded)
					if target == config.TargetOverlay {
						testassert.NoErr(t, s.RestoreInherit("models", "review_roles", "PMQA", scale+"_model"))
						check(s.Config)
						testassert.NoErr(t, s.RestoreInherit("reviewers", scale, "PMQA"))
						model, _ := config.ReviewModelFor(s.Config, "codex", "PMQA", scale)
						testassert.Eq(t, model, "old-"+scale)
					}
				})
			}
		}
	}
}

func TestProjectReviewModelEditPinsReviewer(t *testing.T) {
	s, _ := tempProjectTabSession(t)
	s.NoteModelOverride(s.ReviewModelFieldsFor("PMQA", "large")[0], "project-codex")
	testassert.True(t, s.FieldOverridden("reviewers", "large", "PMQA"), "reviewer not pinned")
	setTarget(t, s, config.TargetScope)
	s.SetReviewer("large", "PMQA", "claude")
	setTarget(t, s, config.TargetOverlay)
	testassert.Eq(t, config.ReviewerFor(s.Config, "large", "PMQA"), "codex")
	model, _ := config.ReviewModelFor(s.Config, "codex", "PMQA", "large")
	testassert.Eq(t, model, "project-codex")
}

func TestRestoreReviewerRetiresLegacySharedProjectModel(t *testing.T) {
	s, _ := tempOverlaySession(t)
	overlay := map[string]any{}
	config.OverlaySet(overlay, "claude", "reviewers", "large", "PM")
	config.OverlaySet(overlay, "claude", "reviewers", "small", "PM")
	config.OverlaySet(overlay, "project-legacy", "models", "review_roles", "PM", "model")
	testassert.NoErr(t, s.AttachOverlay(s.OverlayLocation, overlay))
	setTarget(t, s, config.TargetOverlay)
	s.SetReviewer("large", "PMQA", "grok")
	testassert.NoErr(t, s.RestoreInherit("reviewers", "large", "PMQA"))
	model, _ := config.ReviewModelFor(s.Config, "codex", "PMQA", "large")
	testassert.Eq(t, model, s.Config.Models.Review["codex"]["model"])
	model, _ = config.ReviewModelFor(s.Config, "claude", "PMQA", "small")
	testassert.Eq(t, model, "project-legacy")
}

func TestReviewFieldsPreserveAnotherOwnersStoredValues(t *testing.T) {
	s, _ := tempOverlaySession(t)
	entry := s.Config.Models.ReviewRoles["PMQA"]
	entry["large_agent"], entry["large_model"], entry["large_effort"] = "claude", "claude-custom", "low"
	fields := s.ReviewModelFieldsFor("PMQA", "large")
	testassert.Eq(t, fields[0].Value(), s.Config.Models.Review["codex"]["model"])
	saveSession(t, s)
	entry = mustLoadScope(t, false).Models.ReviewRoles["PMQA"]
	testassert.Eq(t, entry["large_agent"], "claude")
	testassert.Eq(t, entry["large_model"], "claude-custom")
	testassert.Eq(t, entry["large_effort"], "low")
	fields[0].Set("codex-custom")
	s.NoteModelOverride(fields[0], "codex-custom")
	model, _ := config.ReviewModelFor(s.Config, "codex", "PMQA", "large")
	testassert.Eq(t, model, "codex-custom")
	testassert.Eq(t, s.Config.Models.ReviewRoles["PMQA"]["large_agent"], "codex")
}

func choiceValues(choices []Choice) []string {
	out := make([]string, 0, len(choices))
	for _, choice := range choices {
		out = append(out, choice.Value)
	}
	return out
}

func TestModelChoicesOrderForEveryPosition(t *testing.T) {
	for _, position := range []switchPosition{executionPosition(), reviewPosition(), chatPosition()} {
		t.Run(position.name, func(t *testing.T) {
			s, _ := sessionWith(t, config.TargetScope, nil, nil)
			position.setAgent(s, "agy")
			typeModel(s, position, 0, "gemini-4-carbon")
			fields := position.fields(s)
			want := []string{"", "claude-opus-5-5", "claude-sonnet-5-5", "gemini-4-carbon", "gemini-4-neon", CustomChoiceValue}
			efforts := []string{"", "low", "medium", "high", CustomChoiceValue}
			if position.name == "review" {
				// An empty role value inherits the reviewer's, so review offers no CLI default.
				want, efforts = want[1:], efforts[1:]
			}
			testassert.True(t, slices.Equal(choiceValues(fields[0].Choices()), want), "model choices=%q", choiceValues(fields[0].Choices()))
			testassert.False(t, fields[0].IsEffort())
			testassert.True(t, fields[1].IsEffort())
			choices := fields[0].Choices()
			if position.name != "review" {
				testassert.Eq(t, choices[0].Label, config.Text("config.cli_default"))
			}
			testassert.Eq(t, choices[len(choices)-1].Label, config.Text("menu.custom_value"))
			// gemini-4-carbon lists its own efforts, without xhigh.
			testassert.True(t, slices.Equal(choiceValues(fields[1].Choices()), efforts), "effort choices=%q", choiceValues(fields[1].Choices()))
			// A model outside the list is offered as the current value, and the
			// effort falls back to the agent's general list.
			typeModel(s, position, 0, "my-model")
			typeModel(s, position, 1, "turbo")
			fields = position.fields(s)
			model := choiceValues(fields[0].Choices())
			testassert.Eq(t, slices.Index(model, "my-model"), len(model)-2, "model choices=%q", model)
			agentEfforts := []string{"", "low", "medium", "high", "xhigh", "turbo", CustomChoiceValue}
			if position.name == "review" {
				agentEfforts = agentEfforts[1:]
			}
			testassert.True(t, slices.Equal(choiceValues(fields[1].Choices()), agentEfforts), "effort choices=%q", choiceValues(fields[1].Choices()))
			// The current effort survives a model change.
			typeModel(s, position, 0, "gemini-4-neon")
			testassert.Eq(t, position.fields(s)[1].Value(), "turbo", "effort")
		})
	}
}

// A review field belongs to a role; its lists come from the reviewer.
func TestReviewChoicesUseTheReviewer(t *testing.T) {
	s, _ := sessionWith(t, config.TargetScope, nil, nil)
	s.SetReviewer("large", "PMQA", "claude")
	fields := s.ReviewModelFieldsFor("PMQA", "large")
	testassert.Eq(t, fields[0].Agent, "PMQA")
	testassert.True(t, slices.Contains(choiceValues(fields[0].Choices()), "opus[1m]"), "review choices=%q", choiceValues(fields[0].Choices()))
}

func TestFieldsWithoutListsHaveNoChoices(t *testing.T) {
	installGlobalAgentDefs(t, map[string]map[string]any{
		"my-claude": {
			"path":    "claude",
			"args":    map[string]any{"start": []string{"--model", "{model}", "--session-id", "{session}"}, "resume": []string{"--resume", "{session}"}},
			"session": map[string]any{"mode": "generated"},
		},
	})
	for _, position := range []switchPosition{executionPosition(), chatPosition()} {
		t.Run("my-claude/"+position.name, func(t *testing.T) {
			s, _ := sessionWith(t, config.TargetScope, nil, nil)
			position.setAgent(s, "my-claude")
			fields := position.fields(s)
			testassert.NotEq(t, len(fields), 0, "no fields")
			for _, field := range fields {
				testassert.Nil(t, field.Choices(), "choices for %s", field.FieldName())
			}
		})
	}
}

// An empty review role value inherits the reviewer's value, so the review
// fields offer the CLI default only where the inherited value is empty too.
func TestReviewChoicesOfferTheCLIDefaultOnlyWhenItRuns(t *testing.T) {
	s, _ := sessionWith(t, config.TargetScope, nil, nil)
	s.SetReviewer("large", "PMQA", "claude")
	fields := s.ReviewModelFieldsFor("PMQA", "large")
	testassert.NotEq(t, s.Config.Models.Review["claude"]["model"], "", "setup: the claude review default must be a model")
	for _, field := range fields {
		testassert.False(t, slices.Contains(choiceValues(field.Choices()), ""), "%s offers a CLI default that resolves to the reviewer's value", field.FieldName())
	}
	s.SetReviewer("large", "PMQA", "grok")
	fields = s.ReviewModelFieldsFor("PMQA", "large")
	testassert.Eq(t, s.Config.Models.Review["grok"]["model"], "")
	testassert.Eq(t, fields[0].Value(), "")
	testassert.Eq(t, choiceValues(fields[0].Choices())[0], "")
	model, _ := config.ReviewModelFor(s.Config, "grok", "PMQA", "large")
	testassert.Eq(t, model, "")
}

// The options save writes no agent rules file, in the default or a relocated config directory.
func TestFinishWritesNoGlobalRulesFile(t *testing.T) {
	home, _, _ := isolatedMenuHome(t)
	relocated := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", relocated)
	testassert.NoErr(t, os.MkdirAll(filepath.Join(home, ".claude"), 0o755))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	testassert.NoErr(t, testassert.ErrOf(mustSession(t, cfg).Finish()))
	for _, file := range []string{filepath.Join(relocated, "CLAUDE.md"), filepath.Join(home, ".claude", "CLAUDE.md")} {
		assertNotExists(t, file, "options save wrote %s", file)
	}
}
