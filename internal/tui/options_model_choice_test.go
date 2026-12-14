package tui

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/x/ansi"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

// setModelValue stands for an edit of model field i: the bound value of a
// Select, or the bound value and the widget of a text input, as a keystroke
// updates both.
func setModelValue(panel *optionsPanel, i int, value string) {
	*panel.bind.modelValues[i] = value
	if input, ok := panel.bind.modelInputs[panel.bind.modelFields[i].Key()]; ok {
		input.input.Value(panel.bind.modelValues[i])
	}
}

// freeTextConfig is a config whose execution agents, Chat Agent and reviewers
// have no predefined models, so their model fields stay text inputs. Execution
// and Chat use an external agent without models.choices; droid has no list.
func freeTextConfig(t *testing.T) *config.Config {
	t.Helper()
	const agent = "my-devin"
	dir := t.TempDir()
	defJSON := `{"schema_version":2,"name":"my-devin","path":"devin","args":{"start":["--model","{model}","--session-id","{session}"],"resume":["--resume","{session}"]},"session":{"mode":"generated"}}`
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, agent+".json"), []byte(defJSON), 0o600))
	prev := config.AgentDefinitionDirs
	config.AgentDefinitionDirs = func() []config.AgentDefinitionDir {
		return []config.AgentDefinitionDir{{Source: config.AgentSourceGlobal, Path: dir}}
	}
	config.ReloadAgentDefinitions()
	t.Cleanup(func() {
		config.AgentDefinitionDirs = prev
		config.ReloadAgentDefinitions()
	})
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.KanbanAgent, cfg.ChatAgent = agent, agent
	cfg.Models.Kanban[agent] = map[string]string{
		"routine_model": "free-model", "standard_model": "free-model",
		"hard_model": "free-model", "frontier_model": "free-model",
	}
	cfg.Models.Chat[agent] = map[string]string{"model": "free-model"}
	cfg.Models.Review["droid"]["model"] = "free-model"
	for _, tier := range config.ExecutionTiers {
		cfg.KanbanAgents[tier] = agent
	}
	for _, scale := range config.TaskScales {
		for _, role := range config.ReviewRoles {
			cfg.Reviewers[scale][role] = "droid"
		}
	}
	return cfg
}

// modelAt finds the model field of the open page by kind and config key, and
// returns its index among the model fields and the form field it is shown as.
func modelAt(t *testing.T, panel *optionsPanel, kind, name string) (int, huh.Field) {
	t.Helper()
	for i, field := range panel.bind.modelFields {
		if field.Kind() == kind && field.FieldName() == name {
			return i, focusableFieldAt(panel.bind, panel.bind.fieldIndex[modelFocusKey(field)])
		}
	}
	t.Fatalf("no %s %s field", kind, name)
	return -1, nil
}

func focusModel(t *testing.T, panel *optionsPanel, kind, name string) {
	t.Helper()
	i, _ := modelAt(t, panel, kind, name)
	pumpPanel(panel, repeatCmd(panel.bind.fieldIndex[modelFocusKey(panel.bind.modelFields[i])], huh.NextField))
	if _, field := modelAt(t, panel, kind, name); panel.form.GetFocusedField() != field {
		t.Fatalf("focus did not reach %s %s", kind, name)
	}
}

func isModelSelect(field huh.Field) bool {
	_, ok := field.(*huh.Select[string])
	return ok
}

func pageView(panel *optionsPanel) string {
	_, view := panel.view()
	return ansi.Strip(view)
}

func TestModelFieldsWithListsAreSelects(t *testing.T) {
	_, panel := openPanel(t)
	pumpPanel(panel, panel.dispatch(sectionExecution))
	for _, item := range [][2]string{{"kanban", "frontier_model"}, {"kanban", "frontier_effort"}, {"chat", "model"}, {"chat", "effort"}} {
		if _, field := modelAt(t, panel, item[0], item[1]); !isModelSelect(field) {
			t.Fatalf("%v is %T", item, field)
		}
	}
	if !strings.Contains(pageView(panel), "← gpt-6.2-sol →") {
		t.Fatalf("model select missing:\n%s", pageView(panel))
	}
	pumpPanel(panel, panel.openSection(sectionReview))
	if _, field := modelAt(t, panel, "review", "large_model"); !isModelSelect(field) {
		t.Fatalf("review model is %T", field)
	}
}

func TestModelSelectChoosesListedModelAndEffortsFollow(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.KanbanAgents["frontier"] = "agy"
	cfg.Models.Kanban["agy"]["frontier_effort"] = "medium"
	_, panel := openPanel(t, cfg)
	pumpPanel(panel, panel.dispatch(sectionExecution))
	focusModel(t, panel, "kanban", "frontier_model")
	// gemini-4-carbon is listed before gemini-4-neon.
	drivePanel(panel, keyMsg("left"))
	entry := panel.session.Config.Models.Kanban["agy"]
	testassert.False(t, entry["frontier_model"] != "gemini-4-carbon" || entry["frontier_effort"] != "medium", "entry=%v", entry)
	if !strings.Contains(pageView(panel), "← gemini-4-carbon →") {
		t.Fatalf("view:\n%s", pageView(panel))
	}
	// A listed effort applies directly. gemini-4-carbon stops at high, so the step
	// after high is the custom option; the agent list would offer xhigh there.
	// The rebuild kept focus on the model.
	drivePanel(panel, keyMsg("down"))
	if _, effort := modelAt(t, panel, "kanban", "frontier_effort"); panel.form.GetFocusedField() != effort {
		t.Fatal("focus did not stay on the model across the rebuild")
	}
	drivePanel(panel, keyMsg("right"))
	if entry["frontier_effort"] != "high" || panel.custom != nil {
		t.Fatalf("effort=%q custom=%v", entry["frontier_effort"], panel.custom)
	}
	drivePanel(panel, keyMsg("right"))
	if panel.custom == nil || entry["frontier_effort"] != "high" {
		t.Fatalf("effort=%q custom=%v", entry["frontier_effort"], panel.custom)
	}
}

func TestCustomModelInput(t *testing.T) {
	enterCustom := func(t *testing.T) *optionsPanel {
		t.Helper()
		t.Chdir(t.TempDir())
		cfg := config.DefaultConfig()
		cfg.WelcomeComplete = true
		cfg.Models.Kanban["codex"]["frontier_model"] = "gpt-6.1-sol"
		_, panel := openPanel(t, cfg)
		pumpPanel(panel, panel.dispatch(sectionExecution))
		focusModel(t, panel, "kanban", "frontier_model")
		// gpt-6.1-sol is the last listed model, so the custom option follows it.
		drivePanel(panel, keyMsg("right"))
		_, field := modelAt(t, panel, "kanban", "frontier_model")
		if _, ok := field.(*huh.Input); !ok || panel.form.GetFocusedField() != field {
			t.Fatalf("custom did not open a focused input: %T", field)
		}
		typeRune(panel, 'X')
		testassert.Eq(t, panel.session.Config.Models.Kanban["codex"]["frontier_model"], "gpt-6.1-sol", "typed text applied before leaving")
		return panel
	}
	t.Run("leave", func(t *testing.T) {
		panel := enterCustom(t)
		drivePanel(panel, keyMsg("down"))
		testassert.Eq(t, panel.session.Config.Models.Kanban["codex"]["frontier_model"], "gpt-6.1-solX", "model")
		_, field := modelAt(t, panel, "kanban", "frontier_model")
		testassert.False(t, !isModelSelect(field) || panel.custom != nil, "field did not return to its select: %T", field)
		_, effort := modelAt(t, panel, "kanban", "frontier_effort")
		testassert.Eq(t, panel.form.GetFocusedField(), effort, "focus did not stay on the field moved to")
		if !strings.Contains(pageView(panel), "← gpt-6.1-solX →") {
			t.Fatalf("view:\n%s", pageView(panel))
		}
	})
	t.Run("enter", func(t *testing.T) {
		panel := enterCustom(t)
		drivePanel(panel, keyMsg("enter"))
		loaded, err := config.Load(true)
		testassert.NoErr(t, err)
		testassert.Eq(t, loaded.Models.Kanban["codex"]["frontier_model"], "gpt-6.1-solX", "saved model")
	})
	t.Run("esc", func(t *testing.T) {
		panel := enterCustom(t)
		drivePanel(panel, keyMsg("esc"))
		testassert.False(t, panel.current != sectionExecution || panel.custom != nil, "esc left the page or kept the input: %q", panel.current)
		_, field := modelAt(t, panel, "kanban", "frontier_model")
		testassert.False(t, !isModelSelect(field) || panel.form.GetFocusedField() != field, "field=%T", field)
		if got := panel.session.Config.Models.Kanban["codex"]["frontier_model"]; got != "gpt-6.1-sol" || panel.dirty {
			t.Fatalf("model=%q dirty=%v", got, panel.dirty)
		}
	})
}

func TestModelOutsideListIsShownAndKept(t *testing.T) {
	t.Chdir(t.TempDir())
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Models.Kanban["codex"]["frontier_model"] = "gpt-6.2-astra"
	cfg.Models.Kanban["codex"]["frontier_effort"] = "turbo"
	_, panel := openPanel(t, cfg)
	pumpPanel(panel, panel.dispatch(sectionExecution))
	view := pageView(panel)
	testassert.False(t, !strings.Contains(view, "← gpt-6.2-astra →") || !strings.Contains(view, "← turbo →"), "view:\n%s", view)
	drivePanel(panel, keyMsg("enter"))
	loaded, err := config.Load(true)
	testassert.NoErr(t, err)
	if entry := loaded.Models.Kanban["codex"]; entry["frontier_model"] != "gpt-6.2-astra" || entry["frontier_effort"] != "turbo" {
		t.Fatalf("saved=%v", entry)
	}
}

func TestModelSelectOnProjectTab(t *testing.T) {
	path := []string{"models", "kanban", "codex", "frontier_model"}
	var overlayPath string
	open := func(t *testing.T) (*optionsPanel, int) {
		t.Helper()
		_, panel := openPanel(t)
		_, overlayPath = attachProjectTab(t, panel.session)
		pumpPanel(panel, panel.dispatch(sectionExecution))
		i, _ := modelAt(t, panel, "kanban", "frontier_model")
		return panel, i
	}
	saved := func(t *testing.T, panel *optionsPanel) (any, bool) {
		t.Helper()
		testassert.NoErr(t, testassert.ErrOf(panel.session.Save()))
		overlay, err := config.ReadOverlayFile(overlayPath)
		testassert.NoErr(t, err)
		return config.OverlayGet(overlay, path...)
	}
	for _, test := range []struct {
		key   string
		model string
	}{
		{key: "left", model: "gpt-6.3-astra"},
		{key: "right", model: "gpt-6.1-sol"},
	} {
		t.Run("save "+test.model, func(t *testing.T) {
			panel, _ := open(t)
			field := panel.bind.modelFields[0]
			label := optionTitle(modelIndent+field.Short) + "  " + panel.session.FormatInherited("gpt-6.2-sol")
			if !strings.Contains(pageView(panel), label) {
				t.Fatalf("missing %q:\n%s", label, pageView(panel))
			}
			focusModel(t, panel, "kanban", "frontier_model")
			drivePanel(panel, keyMsg(test.key))
			if got, _ := saved(t, panel); got != test.model {
				t.Fatalf("override=%v, want %s", got, test.model)
			}
		})
	}
	t.Run("inherited CLI default", func(t *testing.T) {
		panel, i := open(t)
		setModelValue(panel, i, "")
		panel.bind.apply(panel)
		testassert.False(t, panel.session.FieldOverridden(path...) || panel.dirty, "choosing the CLI default overrode an inherited field")
	})
	t.Run("overridden CLI default", func(t *testing.T) {
		panel, i := open(t)
		setModelValue(panel, i, "gpt-6.3-astra")
		panel.bind.apply(panel)
		pumpPanel(panel, panel.rebuildSection())
		i, _ = modelAt(t, panel, "kanban", "frontier_model")
		setModelValue(panel, i, "")
		panel.bind.apply(panel)
		if got, ok := saved(t, panel); !ok || got != "" {
			t.Fatalf("override=%v %v", got, ok)
		}
	})
}

func TestModelSelectMouseClick(t *testing.T) {
	app, panel := openPanel(t)
	pumpPanel(panel, panel.dispatch(sectionExecution))
	for y, line := range strings.Split(ansi.Strip(app.View()), "\n") {
		if i := strings.Index(line, "← gpt-6.2-sol →"); i >= 0 {
			clickOptions(t, app, displayWidth(line[:i]), y)
			break
		}
	}
	if got := panel.session.Config.Models.Kanban["codex"]["frontier_model"]; got != "gpt-6.3-astra" || panel.current != sectionExecution {
		t.Fatalf("model=%q section=%q", got, panel.current)
	}
	_, field := modelAt(t, panel, "kanban", "frontier_model")
	testassert.Eq(t, panel.form.GetFocusedField(), field, "click did not focus the model select")
}

func TestCustomAgentModelStaysInput(t *testing.T) {
	dir := t.TempDir()
	defJSON := `{"schema_version":2,"name":"my-claude","path":"claude","args":{"start":["--model","{model}","--session-id","{session}"],"resume":["--resume","{session}"]},"session":{"mode":"generated"}}`
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "my-claude.json"), []byte(defJSON), 0o600))
	prev := config.AgentDefinitionDirs
	config.AgentDefinitionDirs = func() []config.AgentDefinitionDir {
		return []config.AgentDefinitionDir{{Source: config.AgentSourceGlobal, Path: dir}}
	}
	config.ReloadAgentDefinitions()
	t.Cleanup(func() {
		config.AgentDefinitionDirs = prev
		config.ReloadAgentDefinitions()
	})
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.KanbanAgents["frontier"] = "my-claude"
	_, panel := openPanel(t, cfg)
	pumpPanel(panel, panel.dispatch(sectionExecution))
	for i, field := range panel.bind.modelFields {
		if field.Agent != "my-claude" {
			continue
		}
		if shown := focusableFieldAt(panel.bind, panel.bind.fieldIndex[modelFocusKey(field)]); isModelSelect(shown) || panel.bind.modelSelects[i] {
			t.Fatalf("%s is a select", field.FieldName())
		}
		return
	}
	t.Fatal("no my-claude field")
}

func TestEffortCLIDefaultSaves(t *testing.T) {
	t.Run("global", func(t *testing.T) {
		t.Chdir(t.TempDir())
		_, panel := openPanel(t)
		pumpPanel(panel, panel.dispatch(sectionExecution))
		focusModel(t, panel, "kanban", "frontier_effort")
		// high, medium, low, then the CLI default.
		for range 3 {
			drivePanel(panel, keyMsg("left"))
		}
		testassert.Eq(t, panel.session.Config.Models.Kanban["codex"]["frontier_effort"], "", "effort")
		i, _ := modelAt(t, panel, "chat", "effort")
		setModelValue(panel, i, "")
		panel.bind.apply(panel)
		drivePanel(panel, keyMsg("enter"))
		testassert.Nil(t, panel.report, "save failed: %+v", panel.report)
		loaded, err := config.Load(true)
		testassert.NoErr(t, err)
		if got, ok := loaded.Models.Kanban["codex"]["frontier_effort"]; !ok || got != "" {
			t.Fatalf("saved effort=%q %v", got, ok)
		}
		if got, ok := loaded.Models.Chat["codex"]["effort"]; !ok || got != "" {
			t.Fatalf("saved chat effort=%q %v", got, ok)
		}
	})
	t.Run("project override", func(t *testing.T) {
		_, panel := openPanel(t)
		_, path := attachProjectTab(t, panel.session)
		pumpPanel(panel, panel.dispatch(sectionExecution))
		for _, value := range []string{"low", ""} {
			i, _ := modelAt(t, panel, "kanban", "frontier_effort")
			setModelValue(panel, i, value)
			panel.bind.apply(panel)
			pumpPanel(panel, panel.rebuildSection())
		}
		testassert.NoErr(t, testassert.ErrOf(panel.session.Save()))
		overlay, err := config.ReadOverlayFile(path)
		testassert.NoErr(t, err)
		if got, ok := config.OverlayGet(overlay, "models", "kanban", "codex", "frontier_effort"); !ok || got != "" {
			t.Fatalf("override=%v %v", got, ok)
		}
	})
}

// A click on the reviewer selector while a custom model is typed applies the
// text to the reviewer it was typed for, before the reviewer changes.
func TestCustomModelCommitsBeforeAClickedReviewerSwitch(t *testing.T) {
	useInterfaceLanguage(t, "en")
	app, panel := openPanel(t)
	pumpPanel(panel, panel.dispatch(sectionReview))
	focusModel(t, panel, "review", "large_model")
	testassert.Eq(t, panel.bind.modelFields[0].Value(), "gpt-6.2-sol", "setup: model")
	drivePanel(panel, keyMsg("right"))
	// gpt-6.1-sol is the last listed Codex model, so the custom option follows it.
	drivePanel(panel, keyMsg("right"))
	testassert.NotNil(t, panel.custom, "custom input did not open")
	typeRune(panel, 'X')
	app.View()
	clicked := false
	for y, line := range strings.Split(ansi.Strip(app.View()), "\n") {
		if i := strings.Index(line, "← Codex →"); i >= 0 {
			arrow := i + strings.Index(line[i:], "→")
			clickOptions(t, app, displayWidth(line[:arrow]), y)
			clicked = true
			break
		}
	}
	if !clicked {
		t.Fatalf("no reviewer selector:\n%s", ansi.Strip(app.View()))
	}
	reviewer := config.ReviewerFor(panel.session.Config, "large", "PMQA")
	testassert.False(t, reviewer == "codex" || panel.custom != nil, "reviewer=%q custom=%v", reviewer, panel.custom)
	if model, _ := config.ReviewModelFor(panel.session.Config, reviewer, "PMQA", "large"); model == "gpt-6.1-solX" {
		t.Fatalf("the text typed for codex went to %s", reviewer)
	}
	// Switching back shows the text typed for codex.
	panel.session.SetReviewer("large", "PMQA", "codex")
	if model, _ := config.ReviewModelFor(panel.session.Config, "codex", "PMQA", "large"); model != "gpt-6.1-solX" {
		t.Fatalf("codex model=%q", model)
	}
}

func TestOptionsAgentSwitchDoesNotReplayOldModelDraft(t *testing.T) {
	for _, project := range []bool{false, true} {
		for _, section := range []string{sectionExecution, sectionReview} {
			name := "global/" + section
			if project {
				name = "project/" + section
			}
			t.Run(name, func(t *testing.T) {
				_, panel := openPanel(t)
				_, path := attachTempOverlay(t, panel.session)
				if project {
					testassert.NoErr(t, panel.session.SetTarget(config.TargetOverlay))
				}
				pumpPanel(panel, panel.openSection(section))
				binding := panel.bind
				// An edit and selector change can be applied by the same update.
				for i, field := range binding.modelFields {
					if (section == sectionExecution && field.FieldName() == "hard_model") || (section == sectionReview && field.FieldName() == "large_model" && field.Agent == "PMQA") {
						*binding.modelValues[i] = "old-agent-draft"
						break
					}
				}
				if section == sectionReview {
					*binding.reviewers[reviewerFocusKey("PMQA", "large")] = "grok"
				} else {
					*binding.tiers["hard"] = "grok"
				}
				binding.apply(panel)
				testassert.NoErr(t, panel.persistNow())
				raw, err := config.LoadScopeDocument(false)
				testassert.NoErr(t, err)
				overlay, err := config.ReadOverlayFile(path)
				testassert.NoErr(t, err)
				loaded, err := config.MergeOverlayOnRaw(raw, overlay)
				testassert.NoErr(t, err)
				if section == sectionReview {
					model, effort := config.ReviewModelFor(loaded, "grok", "PMQA", "large")
					testassert.False(t, config.ReviewerFor(loaded, "large", "PMQA") != "grok" || model != "" || effort != loaded.Models.Review["grok"]["effort"], "wrong reviewer selection: %q/%q", model, effort)
				} else {
					if loaded.KanbanAgents["hard"] != "grok" || loaded.Models.Kanban["grok"]["hard_model"] != "" {
						t.Fatalf("wrong execution selection: %+v", loaded.Models.Kanban["grok"])
					}
				}
			})
		}
	}
}

func TestOptionsSwitchingBackRestoresTheTypedModel(t *testing.T) {
	for _, project := range []bool{false, true} {
		name := "global"
		if project {
			name = "project"
		}
		t.Run(name, func(t *testing.T) {
			_, panel := openPanel(t)
			attachTempOverlay(t, panel.session)
			if project {
				testassert.NoErr(t, panel.session.SetTarget(config.TargetOverlay))
			}
			pumpPanel(panel, panel.openSection(sectionReview))
			modelIndex := func() int {
				for i, field := range panel.bind.modelFields {
					if field.Agent == "PMQA" && field.FieldName() == "large_model" {
						return i
					}
				}
				t.Fatal("no PMQA large model input")
				return -1
			}
			choose := func(agent string) {
				*panel.bind.reviewers[reviewerFocusKey("PMQA", "large")] = agent
				panel.bind.apply(panel)
				pumpPanel(panel, panel.rebuildSection())
			}
			original := config.ReviewerFor(panel.session.Config, "large", "PMQA")
			i := modelIndex()
			setModelValue(panel, i, "typed-model")
			panel.bind.apply(panel)
			pumpPanel(panel, panel.rebuildSection())
			choose("grok")
			choose(original)
			if got := *panel.bind.modelValues[modelIndex()]; got != "typed-model" {
				t.Fatalf("input shows %q", got)
			}
			if model, _ := config.ReviewModelFor(panel.session.Config, original, "PMQA", "large"); model != "typed-model" {
				t.Fatalf("effective model=%q", model)
			}
		})
	}
}

func TestReviewModelEditRefreshesCoupledInheritance(t *testing.T) {
	for _, pinned := range []bool{false, true} {
		name := "inherited-reviewer"
		if pinned {
			name = "pinned-reviewer"
		}
		t.Run(name, func(t *testing.T) {
			_, panel := openPanel(t)
			dir, path := attachTempOverlay(t, panel.session)
			overlay := map[string]any{}
			config.OverlaySet(overlay, "existing-model", "models", "review_roles", "PMQA", "large_model")
			if pinned {
				config.OverlaySet(overlay, "codex", "reviewers", "large", "PMQA")
			}
			testassert.NoErr(t, panel.session.AttachOverlay(config.OverlayLocation{ProjectRoot: dir, Path: path}, overlay))
			testassert.NoErr(t, panel.session.SetTarget(config.TargetOverlay))
			pumpPanel(panel, panel.openSection(sectionReview))
			key := ""
			for i, field := range panel.bind.modelFields {
				if field.Agent == "PMQA" && field.FieldName() == "large_model" {
					*panel.bind.modelValues[i] = "edited-model"
					key = modelFocusKey(field)
					break
				}
			}
			panel.bind.apply(panel)
			testassert.False(t, key == "" || panel.rebuildFocus != key, "coupled override did not request rebuild at the edited model")
			pumpPanel(panel, panel.rebuildSection())
			testassert.True(t, panel.session.FieldOverridden("reviewers", "large", "PMQA"), "reviewer remains inherited")
			for i, field := range panel.bind.modelFields {
				testassert.False(t, field.Agent == "PMQA" && field.FieldName() == "large_effort" && strings.HasPrefix(*panel.bind.modelValues[i], "("), "paired effort still shows an inherited marker")
			}
		})
	}
}

func TestOptionsPassingOverAnAgentKeepsItsSavedModels(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.KanbanAgent, cfg.KanbanAgents["hard"] = "codex", "codex"
	cfg.Models.Kanban["claude"]["hard_model"] = ""
	cfg.Models.Kanban["claude"]["hard_effort"] = ""
	_, panel := openPanel(t, cfg)
	attachTempOverlay(t, panel.session)
	storedClaude := func() any {
		t.Helper()
		raw, err := config.LoadScopeDocument(false)
		testassert.NoErr(t, err)
		entry, _ := config.OverlayGet(raw, "models", "kanban", "claude")
		return entry
	}
	before := storedClaude()
	pumpPanel(panel, panel.openSection(sectionExecution))
	*panel.bind.tiers["hard"] = "claude"
	panel.bind.apply(panel)
	pumpPanel(panel, panel.rebuildSection())
	*panel.bind.tiers["hard"] = "grok"
	panel.bind.apply(panel)
	testassert.NoErr(t, panel.persistNow())
	if after := storedClaude(); !reflect.DeepEqual(after, before) {
		t.Fatalf("saved %#v, was %#v", after, before)
	}
}

func TestOptionsPassingOverAnAgentKeepsItsProjectOverrides(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.KanbanAgent, cfg.KanbanAgents["hard"] = "codex", "codex"
	_, panel := openPanel(t, cfg)
	dir, path := attachTempOverlay(t, panel.session)
	testassert.NoErr(t, os.WriteFile(path, []byte(`{"models":{"kanban":{"claude":{"hard_model":"hand-model"}}}}`), 0o600))
	storedClaude := func() any {
		t.Helper()
		overlay, err := config.ReadOverlayFile(path)
		testassert.NoErr(t, err)
		entry, _ := config.OverlayGet(overlay, "models", "kanban", "claude")
		return entry
	}
	overlay, err := config.ReadOverlayFile(path)
	testassert.NoErr(t, err)
	testassert.NoErr(t, panel.session.AttachOverlay(config.OverlayLocation{ProjectRoot: dir, Path: path, Exists: true}, overlay))
	testassert.NoErr(t, panel.session.SetTarget(config.TargetOverlay))
	before := storedClaude()
	pumpPanel(panel, panel.openSection(sectionExecution))
	*panel.bind.tiers["hard"] = "claude"
	panel.bind.apply(panel)
	pumpPanel(panel, panel.rebuildSection())
	*panel.bind.tiers["hard"] = "grok"
	panel.bind.apply(panel)
	testassert.NoErr(t, panel.persistNow())
	if after := storedClaude(); !reflect.DeepEqual(after, before) {
		t.Fatalf("saved %#v, was %#v", after, before)
	}
}

func TestExecutionSectionOrderPutsChatBeforeLauncher(t *testing.T) {
	app, panel := openPanel(t)
	app.Height = 80
	pumpPanel(panel, panel.openSection(sectionExecution))
	_, view := panel.view()
	plain := ansi.Strip(view)
	frontier := optionTitle(uiText("tiers.agent_frontier"))
	hard := optionTitle(uiText("tiers.agent_hard"))
	standard := optionTitle(uiText("tiers.agent_standard"))
	routine := optionTitle(uiText("tiers.agent_routine"))
	chat := optionTitle(uiText("tui.titles.chat"))
	launcher := optionTitle(uiText("menu.launcher"))
	fi, hi, si, ri, ci, lai := strings.Index(plain, frontier), strings.Index(plain, hard), strings.Index(plain, standard), strings.Index(plain, routine), strings.Index(plain, chat), strings.Index(plain, launcher)
	testassert.False(t, fi < 0 || hi < 0 || si < 0 || ri < 0 || ci < 0 || lai < 0, "missing titles:\n%s", plain)
	testassert.True(t, (fi < hi && hi < si && si < ri && ri < ci && ci < lai), "order frontier=%d hard=%d standard=%d routine=%d chat=%d launcher=%d\n%s", fi, hi, si, ri, ci, lai, plain)
	indentModel := optionTitle(modelIndent + uiText("menu.field_model"))
	testassert.Contains(t, plain, indentModel, "chat/execution model title is not indented:\n%s", plain)
}

func TestChatAgentSwitchRebuildsFieldsAndKeepsFocus(t *testing.T) {
	_, panel := openPanel(t)
	pumpPanel(panel, panel.openSection(sectionExecution))
	testassert.NotNil(t, panel.bind, "no bind")
	before := panel.bind.chat
	next := "claude"
	if before == next {
		next = "grok"
	}
	panel.bind.chat = next
	panel.bind.apply(panel)
	testassert.Eq(t, panel.rebuildFocus, chatFocusKey(), "rebuildFocus=%q", panel.rebuildFocus)
	testassert.Eq(t, panel.session.Config.ChatAgent, next, "chat_agent=%s", panel.session.Config.ChatAgent)
	pumpPanel(panel, panel.rebuildSection())
	testassert.Eq(t, panel.bind.chat, next, "bind.chat=%s", panel.bind.chat)
	fields := panel.session.ChatModelFieldsFor()
	testassert.False(t, len(fields) == 0 || fields[0].Agent != next, "fields=%+v", fields)
}

func TestCursorChatOmitsEffortInput(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.ChatAgent = "cursor"
	_, panel := openPanel(t, cfg)
	pumpPanel(panel, panel.openSection(sectionExecution))
	for _, field := range panel.bind.modelFields {
		testassert.False(t, field.Kind() == "chat" && field.FieldName() == "effort", "cursor chat created effort: %+v", field)
	}
	var chatFields int
	for _, field := range panel.bind.modelFields {
		if field.Kind() == "chat" {
			chatFields++
		}
	}
	testassert.Eq(t, chatFields, 1, "chat fields=%d", chatFields)
}

// A kanban_agent that names an agent this version does not know has no control of its
// own, so the execution page shows it as a note.
func TestExecutionSectionShowsAnUnknownKanbanAgent(t *testing.T) {
	_, panel := openPanel(t)
	panel.session.Config.KanbanAgent = "newagent"
	pumpPanel(panel, panel.openSection(sectionExecution))
	_, view := panel.view()
	if plain := ansi.Strip(view); !strings.Contains(plain, "kanban_agent: newagent") {
		t.Fatalf("the unknown kanban_agent is not shown:\n%s", plain)
	}
	panel.session.Config.KanbanAgent = "codex"
	pumpPanel(panel, panel.openSection(sectionExecution))
	_, view = panel.view()
	if plain := ansi.Strip(view); strings.Contains(plain, "newagent") {
		t.Fatalf("the note stayed for a known agent:\n%s", plain)
	}
}

func TestReviewModeSwitchKeepsFocusAndDrafts(t *testing.T) {
	initial := config.DefaultConfig()
	initial.WelcomeComplete = true
	initial.ReviewMode["small"] = config.ReviewModeCombined
	_, panel := openPanel(t, initial)
	pumpPanel(panel, panel.dispatch(sectionReview))

	modeKey := reviewModeFocusKey("large")
	assertMode := func(want string, roles ...string) {
		t.Helper()
		testassert.Eq(t, config.ReviewModeFor(panel.session.Config, "large"), want, "large mode")
		key, _ := panel.currentFocus()
		testassert.False(t, key != modeKey || panel.bind.fieldIndex[modeKey] != 0, "focus = %q, want first field %s", key, modeKey)
		for _, role := range []string{"PMQA", "Security", config.CombinedReviewRole} {
			_, shown := panel.bind.fieldIndex[reviewerFocusKey(role, "large")]
			testassert.Eq(t, shown, slices.Contains(roles, role), "large mode %s, %s shown = %t", want, role, shown)
		}
		smallMode := panel.bind.fieldIndex[reviewModeFocusKey("small")]
		if combined, ok := panel.bind.fieldIndex[reviewerFocusKey(config.CombinedReviewRole, "small")]; !ok || combined != smallMode+1 {
			t.Fatal("small combined reviewer must follow its mode selector")
		}
	}
	editModel := func(scale, role, value string) {
		t.Helper()
		for i, field := range panel.bind.modelFields {
			if field.Agent == role && field.FieldName() == scale+"_model" {
				*panel.bind.modelValues[i] = value
				panel.bind.apply(panel)
				if panel.rebuildFocus != "" {
					pumpPanel(panel, panel.rebuildSection())
				}
				return
			}
		}
		t.Fatalf("missing %s %s model field", scale, role)
	}
	assertMode(config.ReviewModeSeparate, "PMQA", "Security")
	editModel("large", "PMQA", "large-pm")
	editModel("large", "Security", "large-security")
	editModel("small", config.CombinedReviewRole, "small-combined")
	panel.rebuildAt(modeKey)
	pumpPanel(panel, panel.rebuildSection())
	drivePanel(panel, keyMsg("right"))
	assertMode(config.ReviewModeCombined, config.CombinedReviewRole)
	editModel("large", config.CombinedReviewRole, "large-combined")
	panel.rebuildAt(modeKey)
	pumpPanel(panel, panel.rebuildSection())
	drivePanel(panel, keyMsg("left"))
	assertMode(config.ReviewModeSeparate, "PMQA", "Security")
	testassert.Eq(t, panel.session.Config.CombinedReview["large"]["model"], "large-combined", "hidden combined draft")

	// Edit the other two small settings, keeping its combined setting in the draft.
	panel.session.SetReviewMode("small", config.ReviewModeSeparate)
	panel.rebuildAt(modeKey)
	pumpPanel(panel, panel.rebuildSection())
	editModel("small", "PMQA", "small-pm")
	editModel("small", "Security", "small-security")
	panel.session.SetReviewMode("small", config.ReviewModeCombined)
	testassert.NoErr(t, testassert.ErrOf(panel.session.Save()))
	saved, err := config.LoadScope(false)
	testassert.NoErr(t, err)
	want := map[string]string{
		"large/PMQA": "large-pm", "large/Security": "large-security", "large/PMQA+Security": "large-combined",
		"small/PMQA": "small-pm", "small/Security": "small-security", "small/PMQA+Security": "small-combined",
	}
	got := map[string]string{}
	for _, scale := range config.TaskScales {
		for _, role := range []string{"PMQA", "Security", config.CombinedReviewRole} {
			agent := config.ReviewerFor(saved, scale, role)
			got[scale+"/"+role], _ = config.ReviewModelFor(saved, agent, role, scale)
		}
	}
	testassert.True(t, maps.Equal(got, want), "saved models = %v, want %v", got, want)
}

func TestFirstCombinedModeSaveKeepsDisplayedSelection(t *testing.T) {
	initial := config.DefaultConfig()
	initial.WelcomeComplete = true
	initial.Reviewers["large"]["PMQA"], initial.Reviewers["large"]["Security"] = "codex", "claude"
	initial.Models.ReviewRoles["PMQA"]["large_model"] = "shown-model"
	initial.Models.ReviewRoles["PMQA"]["large_effort"] = "medium"
	_, panel := openPanel(t, initial)
	pumpPanel(panel, panel.dispatch(sectionReview))
	drivePanel(panel, keyMsg("right"))
	drivePanel(panel, keyMsg("enter"))
	saved, err := config.LoadScope(false)
	testassert.NoErr(t, err)
	want := map[string]string{"agent": "codex", "model": "shown-model", "effort": "medium"}
	if got := saved.CombinedReview["large"]; !maps.Equal(got, want) {
		t.Fatalf("saved combined settings = %v, want %v", got, want)
	}
	testassert.False(t, config.ReviewModeFor(saved, "large") != config.ReviewModeCombined ||
		saved.Reviewers["large"]["Security"] != "claude" || len(saved.CombinedReview["small"]) != 0, "mode change affected another reviewer or scale: %v", saved.CombinedReview)
}
