package menu

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install/installtest"
	"github.com/dualface/kander/v2/internal/testassert"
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
	testassert.False(t, !healthy || len(lines) != 0, "empty agents dir: healthy=%v lines=%+v", healthy, lines)

	// Valid external agent + valid override of claude.
	custom := `{"schema_version":2,"name":"myplugin","display_name":"My Plugin","path":"myplugin","args":{"start":["--model","{model}"]},"session":{"mode":"none"}}`
	testassert.NoErr(t, os.WriteFile(filepath.Join(agentsDir, "myplugin.json"), []byte(custom), 0o600))
	override := `{"schema_version":2,"name":"claude","display_name":"Claude Custom","path":"claude","args":{"start":["--model","{model}"]},"session":{"mode":"none"}}`
	testassert.NoErr(t, os.WriteFile(filepath.Join(agentsDir, "claude.json"), []byte(override), 0o600))
	config.ReloadAgentDefinitions()

	lines = CaptureReport(func() { healthy = reportAgentDefinitions() })
	testassert.True(t, healthy, "expected healthy for valid global definitions, lines=%+v", lines)
	foundCustom, foundOverride, foundEmbeddedHint := false, false, false
	for _, line := range lines {
		if strings.Contains(line.Text, "My Plugin") && line.Level == LevelOK {
			foundCustom = true
		}
		if strings.Contains(line.Text, "Claude Custom") && line.Level == LevelOK {
			foundOverride = true
		}
		if strings.Contains(line.Text, "agents/claude.json") && line.Level == LevelInfo {
			foundEmbeddedHint = true
		}
	}
	testassert.False(t, !foundCustom || !foundOverride || !foundEmbeddedHint, "missing expected doctor lines: custom=%v override=%v hint=%v lines=%+v", foundCustom, foundOverride, foundEmbeddedHint, lines)
	testassert.NoErr(t, // Broken override makes doctor unhealthy while embedded claude stays active.
		os.WriteFile(filepath.Join(agentsDir, "claude.json"), []byte(`{broken`), 0o600))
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
	testassert.NoErr(t, os.WriteFile(src, []byte("package main\nfunc main(){}\n"), 0o600))
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	cmd := exec.Command("go", "build", "-o", filepath.Join(helperDir, "discover"+ext), src)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build helper: %v\n%s", err, out)
	}

	// Missing allocate helper + present discovery helper.
	defWithMissing := `{
  "schema_version": 2,
  "name": "helperagent",
  "path": "helperagent",
  "args": { "start": ["--model", "{model}"] },
  "session": {
    "mode": "discovered",
    "discovery": {
      "command": ["{def_dir}/helperagent/discover", "list"],
      "format": "lines"
    }
  }
}`
	testassert.NoErr(t, os.WriteFile(filepath.Join(agentsDir, "helperagent.json"), []byte(defWithMissing), 0o600))
	missingAlloc := `{
  "schema_version": 2,
  "name": "missingalloc",
  "path": "missingalloc",
  "args": {
    "start": ["--session", "{session}"],
    "resume": ["--resume", "{session}"]
  },
  "session": {
    "mode": "allocated",
    "allocate": {
      "command": ["definitely-missing-alloc-helper-xyz"],
      "output": { "source": "stdout", "parse": "last_line" }
    }
  }
}`
	testassert.NoErr(t, os.WriteFile(filepath.Join(agentsDir, "missingalloc.json"), []byte(missingAlloc), 0o600))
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
		data, err := json.Marshal(doc)
		testassert.NoErr(t, err)
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, name+".json"), data, 0o600))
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
	cfg.KanbanAgents["large"] = "helper"
	cfg.KanbanAgents["small"] = "helper"
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	cfg, err = config.Load(false)
	testassert.NoErr(t, err)
	s, err := NewSessionForTest(cfg)
	testassert.NoErr(t, err)
	found := false
	for _, choice := range s.ExecutionChoices() {
		if choice.Value == "helper" {
			found = true
			testassert.Eq(t, choice.Label, "Helper Agent", "choice label = %q, want Helper Agent", choice.Label)
		}
	}
	testassert.True(t, found, "custom agent absent")
	if config.AgentProcessName("helper") != "node" {
		t.Fatalf("process_name = %q", config.AgentProcessName("helper"))
	}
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
				"cwd":         config.ReviewCWDRuntime,
				"output_name": "out.txt",
				"output":      map[string]any{"source": "file", "parse": "raw"},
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
	s, err := NewSessionForTest(cfg)
	testassert.NoErr(t, err)
	foundHelper, foundPlain := false, false
	for _, choice := range s.ReviewerChoicesFor("codex") {
		if choice.Value == "helper" {
			foundHelper = true
		}
		if choice.Value == "plain" {
			foundPlain = true
		}
	}
	if !foundHelper || foundPlain {
		t.Fatalf("reviewer choices=%v", s.ReviewerChoicesFor("codex"))
	}
}

func TestReviewModelFieldsHideCursorEffort(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	for _, scale := range config.TaskScales {
		cfg.Reviewers[scale]["PMQA"] = "cursor"
	}
	s, err := NewSessionForTest(cfg)
	testassert.NoErr(t, err)
	for _, field := range s.ReviewModelFieldsFor("PMQA", "large") {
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
	s, err := NewSessionForTest(cfg)
	testassert.NoErr(t, err)
	if fields := s.ExecutionModelFieldsFor("large"); len(fields) != 0 {
		t.Fatalf("droid execution fields=%v", fields)
	}
	if fields := s.ChatModelFieldsFor(); len(fields) != 0 {
		t.Fatalf("droid chat fields=%v", fields)
	}
	if fields := s.ExecutionModelFieldsFor("small"); len(fields) == 0 {
		t.Fatal("claude execution fields missing")
	}
	s.Config.ChatAgent = "claude"
	if fields := s.ChatModelFieldsFor(); len(fields) == 0 {
		t.Fatal("claude chat fields missing")
	}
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
		testassert.False(t, len(fields) != 1 || fields[0].FieldName() != "large_effort" && fields[0].FieldName() != "effort", "%s fields=%v", name, fields)
	}
}

func TestSessionKeepsStoredAgentLanguage(t *testing.T) {
	existing := config.DefaultConfig()
	existing.WelcomeComplete = true
	existing.Language = "en"
	existing.AgentLanguage = "ja"
	session, err := NewSessionForTest(existing)
	testassert.NoErr(t, err)
	testassert.Eq(t, session.Config.AgentLanguage, "ja", "session dropped agent_language: %q", session.Config.AgentLanguage)
	session.SetAgentLanguage("  ko ")
	testassert.Eq(t, session.Config.AgentLanguage, "ko", "SetAgentLanguage should trim, got %q", session.Config.AgentLanguage)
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
		if got := agentLanguageChoices("zh-CN"); !slices.Equal(got, want) {
			t.Fatalf("%s choices=%+v want %+v", language, got, want)
		}

		existing := config.DefaultConfig()
		existing.WelcomeComplete = true
		existing.AgentLanguage = "pt"
		session, err := NewSessionForTest(existing)
		testassert.NoErr(t, err)
		if got := session.AgentLanguageChoices(); !slices.Equal(got, append(want, Choice{Value: "pt", Label: "pt"})) {
			t.Fatalf("%s out-of-list choices=%+v", language, got)
		}
	}
}

func TestCombinedReviewProjectOverridesAndRestore(t *testing.T) {
	session, path := tempOverlaySession(t)
	const role = config.CombinedReviewRole
	session.SetReviewer("large", role, "claude")
	session.NoteModelOverride(session.ReviewModelFieldsFor(role, "large")[0], "scope-combined")
	session.SetReviewMode("large", config.ReviewModeCombined)
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	testassert.Eq(t, session.Config.CombinedReview["large"]["model"], "scope-combined", "inherited model")
	_ = session.ReviewModelFieldsFor(role, "small")
	testassert.False(t, session.FieldOverridden("combined_review"), "preview created a project override")
	session.SetReviewer("large", role, "codex")
	session.NoteModelOverride(session.ReviewModelFieldsFor(role, "large")[0], "project-combined")
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	scope, err := config.LoadScope(false)
	testassert.NoErr(t, err)
	testassert.Eq(t, scope.CombinedReview["large"]["model"], "scope-combined", "project edit changed scope")
	raw, err := config.ReadOverlayFile(path)
	testassert.NoErr(t, err)
	if got, _ := config.OverlayGet(raw, "combined_review", "large", "model"); got != "project-combined" {
		t.Fatalf("saved project model = %v", got)
	}
	testassert.NoErr(t, session.RestoreSection("review"))
	testassert.False(t, !reflect.DeepEqual(session.Config.CombinedReview, scope.CombinedReview) || session.FieldOverridden("combined_review"), "restore did not return to scope: %v", session.Config.CombinedReview)
}

func TestReviewerSwitchKeepsModelsWithAgent(t *testing.T) {
	for _, target := range []string{config.TargetScope, config.TargetOverlay} {
		for _, scale := range config.TaskScales {
			for _, next := range []string{"grok", "cursor", "claude"} {
				t.Run(target+"/"+scale+"/"+next, func(t *testing.T) {
					s, path := tempOverlaySession(t)
					s.Config.Models.ReviewRoles["PMQA"] = map[string]string{
						"model": "legacy-model", "effort": "legacy-effort",
						"large_model": "old-large", "small_model": "old-small",
					}
					testassert.NoErr(t, testassert.ErrOf(config.Save(s.Config)))
					stored, err := config.LoadScope(false)
					testassert.NoErr(t, err)
					fresh, err := NewSessionForTest(stored)
					testassert.NoErr(t, err)
					testassert.NoErr(t, fresh.AttachOverlay(s.OverlayLocation, nil))
					s = fresh
					testassert.NoErr(t, s.SetTarget(target))
					s.SetReviewer(scale, "PMQA", next)
					check := func(cfg *config.Config) {
						t.Helper()
						model, effort := config.ReviewModelFor(cfg, next, "PMQA", scale)
						want := cfg.Models.Review[next]
						testassert.False(t, model != want["model"] || effort != want["effort"], "wrong selection: %s/%s", model, effort)
						other := "small"
						if scale == other {
							other = "large"
						}
						model, effort = config.ReviewModelFor(cfg, "codex", "PMQA", other)
						testassert.False(t, model != "old-"+other || effort != "legacy-effort", "other scale changed: %s/%s", model, effort)
					}
					check(s.Config)
					// Rebuilding the form must not seed a legacy value back into the selection.
					fields := s.ReviewModelFieldsFor("PMQA", scale)
					testassert.Eq(t, fields[0].Value(), s.Config.Models.Review[next]["model"], "stale field")
					testassert.False(t, next == "cursor" && len(fields) != 1, "cursor effort visible")
					testassert.NoErr(t, testassert.ErrOf(s.Save()))
					raw, err := config.LoadScopeDocument(false)
					testassert.NoErr(t, err)
					overlay, err := config.ReadOverlayFile(path)
					testassert.NoErr(t, err)
					loaded, err := config.MergeOverlayOnRaw(raw, overlay)
					testassert.NoErr(t, err)
					check(loaded)
					if target == config.TargetOverlay {
						testassert.NoErr(t, s.RestoreInherit("models", "review_roles", "PMQA", scale+"_model"))
						check(s.Config)
						testassert.NoErr(t, s.RestoreInherit("reviewers", scale, "PMQA"))
						model, _ := config.ReviewModelFor(s.Config, "codex", "PMQA", scale)
						testassert.Eq(t, model, "old-"+scale, "restore reviewer kept model %q", model)
					}
				})
			}
		}
	}
}

func TestProjectReviewModelEditPinsReviewer(t *testing.T) {
	s, _ := tempOverlaySession(t)
	testassert.NoErr(t, s.SetTarget(config.TargetOverlay))
	field := s.ReviewModelFieldsFor("PMQA", "large")[0]
	s.NoteModelOverride(field, "project-codex")
	testassert.True(t, s.FieldOverridden("reviewers", "large", "PMQA"), "reviewer not pinned")
	testassert.NoErr(t, s.SetTarget(config.TargetScope))
	s.SetReviewer("large", "PMQA", "claude")
	testassert.NoErr(t, s.SetTarget(config.TargetOverlay))
	testassert.Eq(t, config.ReviewerFor(s.Config, "large", "PMQA"), "codex", "project reviewer changed")
	model, _ := config.ReviewModelFor(s.Config, "codex", "PMQA", "large")
	testassert.Eq(t, model, "project-codex", "project model changed: %q", model)
}

func TestRestoreReviewerRetiresLegacySharedProjectModel(t *testing.T) {
	s, _ := tempOverlaySession(t)
	overlay := map[string]any{}
	config.OverlaySet(overlay, "claude", "reviewers", "large", "PM")
	config.OverlaySet(overlay, "claude", "reviewers", "small", "PM")
	config.OverlaySet(overlay, "project-legacy", "models", "review_roles", "PM", "model")
	testassert.NoErr(t, s.AttachOverlay(s.OverlayLocation, overlay))
	testassert.NoErr(t, s.SetTarget(config.TargetOverlay))
	s.SetReviewer("large", "PMQA", "grok")
	testassert.NoErr(t, s.RestoreInherit("reviewers", "large", "PMQA"))
	model, _ := config.ReviewModelFor(s.Config, "codex", "PMQA", "large")
	testassert.Eq(t, model, s.Config.Models.Review["codex"]["model"], "restored reviewer inherited legacy model: %s", model)
	model, _ = config.ReviewModelFor(s.Config, "claude", "PMQA", "small")
	testassert.Eq(t, model, "project-legacy", "other scale lost legacy model: %s", model)
}

func TestReviewFieldsPreserveAnotherOwnersStoredValues(t *testing.T) {
	s, _ := tempOverlaySession(t)
	entry := s.Config.Models.ReviewRoles["PMQA"]
	entry["large_agent"], entry["large_model"], entry["large_effort"] = "claude", "claude-custom", "low"
	fields := s.ReviewModelFieldsFor("PMQA", "large")
	testassert.Eq(t, fields[0].Value(), s.Config.Models.Review["codex"]["model"], "field did not display selected reviewer's value")
	testassert.NoErr(t, testassert.ErrOf(s.Save()))
	stored, err := config.LoadScope(false)
	testassert.NoErr(t, err)
	entry = stored.Models.ReviewRoles["PMQA"]
	testassert.False(t, entry["large_agent"] != "claude" || entry["large_model"] != "claude-custom" || entry["large_effort"] != "low", "opening fields corrupted stored overrides: %+v", entry)
	fields[0].Set("codex-custom")
	s.NoteModelOverride(fields[0], "codex-custom")
	model, _ := config.ReviewModelFor(s.Config, "codex", "PMQA", "large")
	testassert.False(t, model != "codex-custom" || s.Config.Models.ReviewRoles["PMQA"]["large_agent"] != "codex", "explicit edit did not bind the selected reviewer")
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
			if got := choiceValues(fields[0].Choices()); !slices.Equal(got, want) {
				t.Fatalf("model choices=%q", got)
			}
			testassert.False(t, fields[0].IsEffort() || !fields[1].IsEffort(), "field kinds")
			choices := fields[0].Choices()
			testassert.False(t, (position.name != "review" && choices[0].Label != config.Text("config.cli_default")) || choices[len(choices)-1].Label != config.Text("menu.custom_value"), "labels=%v", choices)
			// gemini-4-carbon lists its own efforts, without xhigh.
			if got := choiceValues(fields[1].Choices()); !slices.Equal(got, efforts) {
				t.Fatalf("effort choices=%q", got)
			}
			// A model outside the list is offered as the current value, and the
			// effort falls back to the agent's general list.
			typeModel(s, position, 0, "my-model")
			typeModel(s, position, 1, "turbo")
			fields = position.fields(s)
			model := choiceValues(fields[0].Choices())
			testassert.False(t, model[len(model)-2] != "my-model" || slices.Index(model, "my-model") != len(model)-2, "model choices=%q", model)
			agentEfforts := []string{"", "low", "medium", "high", "xhigh", "turbo", CustomChoiceValue}
			if position.name == "review" {
				agentEfforts = agentEfforts[1:]
			}
			if got := choiceValues(fields[1].Choices()); !slices.Equal(got, agentEfforts) {
				t.Fatalf("effort choices=%q", got)
			}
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
	if fields[0].Agent != "PMQA" || !slices.Contains(choiceValues(fields[0].Choices()), "opus[1m]") {
		t.Fatalf("review choices=%q", choiceValues(fields[0].Choices()))
	}
}

func TestFieldsWithoutListsHaveNoChoices(t *testing.T) {
	installGlobalAgentDefs(t, map[string]map[string]any{
		"my-claude": {
			"path":    "claude",
			"args":    map[string]any{"start": []string{"--model", "{model}", "--session-id", "{session}"}, "resume": []string{"--resume", "{session}"}},
			"session": map[string]any{"mode": "generated"},
		},
	})
	for _, agent := range []string{"my-claude"} {
		for _, position := range []switchPosition{executionPosition(), chatPosition()} {
			t.Run(agent+"/"+position.name, func(t *testing.T) {
				s, _ := sessionWith(t, config.TargetScope, nil, nil)
				position.setAgent(s, agent)
				fields := position.fields(s)
				testassert.NotEq(t, len(fields), 0, "no fields")
				for _, field := range fields {
					if choices := field.Choices(); choices != nil {
						t.Fatalf("%s: choices=%v", field.FieldName(), choices)
					}
				}
			})
		}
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
		if slices.Contains(choiceValues(field.Choices()), "") {
			t.Fatalf("%s offers a CLI default that resolves to the reviewer's value", field.FieldName())
		}
	}
	s.SetReviewer("large", "PMQA", "grok")
	fields = s.ReviewModelFieldsFor("PMQA", "large")
	if s.Config.Models.Review["grok"]["model"] != "" || fields[0].Value() != "" {
		t.Fatalf("setup: grok review model=%q", fields[0].Value())
	}
	if got := choiceValues(fields[0].Choices()); got[0] != "" {
		t.Fatalf("model choices=%q", got)
	}
	if model, _ := config.ReviewModelFor(s.Config, "grok", "PMQA", "large"); model != "" {
		t.Fatalf("an empty grok role model resolves to %q", model)
	}
}

// The options save writes no agent rules file, in the default or a relocated config directory.
func TestFinishWritesNoGlobalRulesFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	installtest.IsolateAgentConfigEnv(t)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	relocated := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", relocated)
	testassert.NoErr(t, os.MkdirAll(filepath.Join(home, ".claude"), 0o755))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	session, err := NewSessionForTest(cfg)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(session.Finish()))
	for _, file := range []string{filepath.Join(relocated, "CLAUDE.md"), filepath.Join(home, ".claude", "CLAUDE.md")} {
		if _, err := os.Lstat(file); !os.IsNotExist(err) {
			t.Fatalf("options save wrote %s: %v", file, err)
		}
	}
}
