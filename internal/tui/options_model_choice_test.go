package tui

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/huh"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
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

func registerCustomAgentDef(t *testing.T, name, defJSON string) {
	t.Helper()
	dir := t.TempDir()
	testkit.WriteConfig(t, filepath.Join(dir, name+".json"), defJSON)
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

// freeTextConfig is a config whose execution agents, Chat Agent and reviewers
// have no predefined models, so their model fields stay text inputs. Execution
// and Chat use an external agent without models.choices; droid has no list.
func freeTextConfig(t *testing.T) *config.Config {
	t.Helper()
	const agent = "my-devin"
	registerCustomAgentDef(t, agent, `{"schema_version":2,"name":"my-devin","path":"devin","args":{"start":["--model","{model}","--session-id","{session}"],"resume":["--resume","{session}"]},"session":{"mode":"generated"}}`)
	return welcomeConfig(func(cfg *config.Config) {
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
	})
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
	_, field := modelAt(t, panel, kind, name)
	testassert.Eq(t, panel.form.GetFocusedField(), field, "focus did not reach %s %s", kind, name)
}

func isModelSelect(field huh.Field) bool {
	_, ok := field.(*huh.Select[string])
	return ok
}

func TestModelFieldsWithListsAreSelects(t *testing.T) {
	_, panel := openPanel(t)
	pumpPanel(panel, panel.dispatch(sectionExecution))
	for _, item := range [][2]string{{"kanban", "frontier_model"}, {"kanban", "frontier_effort"}, {"chat", "model"}, {"chat", "effort"}} {
		_, field := modelAt(t, panel, item[0], item[1])
		testassert.True(t, isModelSelect(field), "%v is %T", item, field)
	}
	testassert.Contains(t, panelText(panel), "← gpt-6.2-sol →", "model select missing")
	pumpPanel(panel, panel.openSection(sectionReview))
	_, field := modelAt(t, panel, "review", "large_model")
	testassert.True(t, isModelSelect(field), "review model is %T", field)
}

func TestModelSelectChoosesListedModelAndEffortsFollow(t *testing.T) {
	cfg := welcomeConfig(func(c *config.Config) {
		c.KanbanAgents["frontier"] = "agy"
		c.Models.Kanban["agy"]["frontier_effort"] = "medium"
	})
	_, panel := openPanel(t, cfg)
	pumpPanel(panel, panel.dispatch(sectionExecution))
	focusModel(t, panel, "kanban", "frontier_model")
	// gemini-4-carbon is listed before gemini-4-neon.
	driveKeys(panel, "left")
	entry := panel.session.Config.Models.Kanban["agy"]
	testassert.False(t, entry["frontier_model"] != "gemini-4-carbon" || entry["frontier_effort"] != "medium", "entry=%v", entry)
	testassert.Contains(t, panelText(panel), "← gemini-4-carbon →", "view")
	// A listed effort applies directly. gemini-4-carbon stops at high, so the step
	// after high is the custom option; the agent list would offer xhigh there.
	// The rebuild kept focus on the model.
	driveKeys(panel, "down")
	_, effort := modelAt(t, panel, "kanban", "frontier_effort")
	testassert.Eq(t, panel.form.GetFocusedField(), effort, "focus did not stay on the model across the rebuild")
	driveKeys(panel, "right")
	testassert.False(t, entry["frontier_effort"] != "high" || panel.custom != nil, "effort=%q custom=%v", entry["frontier_effort"], panel.custom)
	driveKeys(panel, "right")
	testassert.False(t, panel.custom == nil || entry["frontier_effort"] != "high", "effort=%q custom=%v", entry["frontier_effort"], panel.custom)
}

func TestCustomModelInput(t *testing.T) {
	enterCustom := func(t *testing.T) *optionsPanel {
		t.Helper()
		t.Chdir(t.TempDir())
		cfg := welcomeConfig(func(c *config.Config) { c.Models.Kanban["codex"]["frontier_model"] = "gpt-6.1-sol" })
		_, panel := openPanel(t, cfg)
		pumpPanel(panel, panel.dispatch(sectionExecution))
		focusModel(t, panel, "kanban", "frontier_model")
		// gpt-6.1-sol is the last listed model, so the custom option follows it.
		driveKeys(panel, "right")
		_, field := modelAt(t, panel, "kanban", "frontier_model")
		_, ok := field.(*huh.Input)
		testassert.False(t, !ok || panel.form.GetFocusedField() != field, "custom did not open a focused input: %T", field)
		typeRune(panel, 'X')
		testassert.Eq(t, panel.session.Config.Models.Kanban["codex"]["frontier_model"], "gpt-6.1-sol", "typed text applied before leaving")
		return panel
	}
	t.Run("leave", func(t *testing.T) {
		panel := enterCustom(t)
		driveKeys(panel, "down")
		testassert.Eq(t, panel.session.Config.Models.Kanban["codex"]["frontier_model"], "gpt-6.1-solX", "model")
		_, field := modelAt(t, panel, "kanban", "frontier_model")
		testassert.False(t, !isModelSelect(field) || panel.custom != nil, "field did not return to its select: %T", field)
		_, effort := modelAt(t, panel, "kanban", "frontier_effort")
		testassert.Eq(t, panel.form.GetFocusedField(), effort, "focus did not stay on the field moved to")
		testassert.Contains(t, panelText(panel), "← gpt-6.1-solX →", "view")
	})
	t.Run("enter", func(t *testing.T) {
		panel := enterCustom(t)
		driveKeys(panel, "enter")
		testassert.Eq(t, mustLoadConfig(t, true).Models.Kanban["codex"]["frontier_model"], "gpt-6.1-solX", "saved model")
	})
	t.Run("esc", func(t *testing.T) {
		panel := enterCustom(t)
		driveKeys(panel, "esc")
		testassert.False(t, panel.current != sectionExecution || panel.custom != nil, "esc left the page or kept the input: %q", panel.current)
		_, field := modelAt(t, panel, "kanban", "frontier_model")
		testassert.False(t, !isModelSelect(field) || panel.form.GetFocusedField() != field, "field=%T", field)
		testassert.Eq(t, panel.session.Config.Models.Kanban["codex"]["frontier_model"], "gpt-6.1-sol", "model")
		testassert.False(t, panel.dirty, "dirty")
	})
}

func TestModelOutsideListIsShownAndKept(t *testing.T) {
	t.Chdir(t.TempDir())
	cfg := welcomeConfig(func(c *config.Config) {
		c.Models.Kanban["codex"]["frontier_model"] = "gpt-6.2-astra"
		c.Models.Kanban["codex"]["frontier_effort"] = "turbo"
	})
	_, panel := openPanel(t, cfg)
	pumpPanel(panel, panel.dispatch(sectionExecution))
	view := panelText(panel)
	testassert.False(t, !strings.Contains(view, "← gpt-6.2-astra →") || !strings.Contains(view, "← turbo →"), "view:\n%s", view)
	driveKeys(panel, "enter")
	entry := mustLoadConfig(t, true).Models.Kanban["codex"]
	testassert.False(t, entry["frontier_model"] != "gpt-6.2-astra" || entry["frontier_effort"] != "turbo", "saved=%v", entry)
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
		return config.OverlayGet(mustReadOverlay(t, overlayPath), path...)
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
			testassert.Contains(t, panelText(panel), label, "missing inherited label")
			focusModel(t, panel, "kanban", "frontier_model")
			driveKeys(panel, test.key)
			got, _ := saved(t, panel)
			testassert.Eq(t, got, any(test.model), "override")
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
		got, ok := saved(t, panel)
		testassert.False(t, !ok || got != "", "override=%v %v", got, ok)
	})
}

func TestModelSelectMouseClick(t *testing.T) {
	app, panel := openPanel(t)
	pumpPanel(panel, panel.dispatch(sectionExecution))
	for y, line := range strings.Split(appView(app), "\n") {
		if i := strings.Index(line, "← gpt-6.2-sol →"); i >= 0 {
			clickOptions(t, app, displayWidth(line[:i]), y)
			break
		}
	}
	testassert.Eq(t, panel.session.Config.Models.Kanban["codex"]["frontier_model"], "gpt-6.3-astra", "model")
	testassert.Eq(t, panel.current, sectionExecution, "section")
	_, field := modelAt(t, panel, "kanban", "frontier_model")
	testassert.Eq(t, panel.form.GetFocusedField(), field, "click did not focus the model select")
}

func TestCustomAgentModelStaysInput(t *testing.T) {
	registerCustomAgentDef(t, "my-claude", `{"schema_version":2,"name":"my-claude","path":"claude","args":{"start":["--model","{model}","--session-id","{session}"],"resume":["--resume","{session}"]},"session":{"mode":"generated"}}`)
	cfg := welcomeConfig(func(c *config.Config) { c.KanbanAgents["frontier"] = "my-claude" })
	_, panel := openPanel(t, cfg)
	pumpPanel(panel, panel.dispatch(sectionExecution))
	for i, field := range panel.bind.modelFields {
		if field.Agent != "my-claude" {
			continue
		}
		shown := focusableFieldAt(panel.bind, panel.bind.fieldIndex[modelFocusKey(field)])
		testassert.False(t, isModelSelect(shown) || panel.bind.modelSelects[i], "%s is a select", field.FieldName())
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
		driveRepeatKey(panel, "left", 3)
		testassert.Eq(t, panel.session.Config.Models.Kanban["codex"]["frontier_effort"], "", "effort")
		i, _ := modelAt(t, panel, "chat", "effort")
		setModelValue(panel, i, "")
		panel.bind.apply(panel)
		driveKeys(panel, "enter")
		testassert.Nil(t, panel.report, "save failed: %+v", panel.report)
		loaded := mustLoadConfig(t, true)
		testassert.Eq(t, testassert.HasKey(t, loaded.Models.Kanban["codex"], "frontier_effort"), "", "saved effort")
		testassert.Eq(t, testassert.HasKey(t, loaded.Models.Chat["codex"], "effort"), "", "saved chat effort")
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
		got, ok := config.OverlayGet(mustReadOverlay(t, path), "models", "kanban", "codex", "frontier_effort")
		testassert.False(t, !ok || got != "", "override=%v %v", got, ok)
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
	// gpt-6.1-sol is the last listed Codex model, so the custom option follows it.
	driveKeys(panel, "right", "right")
	testassert.NotNil(t, panel.custom, "custom input did not open")
	typeRune(panel, 'X')
	app.View()
	clicked := false
	for y, line := range strings.Split(appView(app), "\n") {
		if i := strings.Index(line, "← Codex →"); i >= 0 {
			arrow := i + strings.Index(line[i:], "→")
			clickOptions(t, app, displayWidth(line[:arrow]), y)
			clicked = true
			break
		}
	}
	testassert.True(t, clicked, "no reviewer selector")
	reviewer := config.ReviewerFor(panel.session.Config, "large", "PMQA")
	testassert.False(t, reviewer == "codex" || panel.custom != nil, "reviewer=%q custom=%v", reviewer, panel.custom)
	model, _ := config.ReviewModelFor(panel.session.Config, reviewer, "PMQA", "large")
	testassert.NotEq(t, model, "gpt-6.1-solX", "the text typed for codex went to %s", reviewer)
	// Switching back shows the text typed for codex.
	panel.session.SetReviewer("large", "PMQA", "codex")
	model, _ = config.ReviewModelFor(panel.session.Config, "codex", "PMQA", "large")
	testassert.Eq(t, model, "gpt-6.1-solX", "codex model")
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
					testassert.False(t, loaded.KanbanAgents["hard"] != "grok" || loaded.Models.Kanban["grok"]["hard_model"] != "", "wrong execution selection: %+v", loaded.Models.Kanban["grok"])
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
			testassert.Eq(t, *panel.bind.modelValues[modelIndex()], "typed-model", "input")
			model, _ := config.ReviewModelFor(panel.session.Config, original, "PMQA", "large")
			testassert.Eq(t, model, "typed-model", "effective model")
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

func TestOptionsPassingOverAnAgentKeepsSavedModels(t *testing.T) {
	for _, project := range []bool{false, true} {
		name := "global"
		if project {
			name = "project"
		}
		t.Run(name, func(t *testing.T) {
			cfg := welcomeConfig(func(c *config.Config) {
				c.KanbanAgent, c.KanbanAgents["hard"] = "codex", "codex"
				if !project {
					c.Models.Kanban["claude"]["hard_model"] = ""
					c.Models.Kanban["claude"]["hard_effort"] = ""
				}
			})
			_, panel := openPanel(t, cfg)
			dir, path := attachTempOverlay(t, panel.session)
			if project {
				testkit.WriteConfig(t, path, `{"models":{"kanban":{"claude":{"hard_model":"hand-model"}}}}`)
				testassert.NoErr(t, panel.session.AttachOverlay(config.OverlayLocation{ProjectRoot: dir, Path: path, Exists: true}, mustReadOverlay(t, path)))
				testassert.NoErr(t, panel.session.SetTarget(config.TargetOverlay))
			}
			storedClaude := func() any {
				t.Helper()
				var doc map[string]any
				if project {
					doc = mustReadOverlay(t, path)
				} else {
					var err error
					doc, err = config.LoadScopeDocument(false)
					testassert.NoErr(t, err)
				}
				entry, _ := config.OverlayGet(doc, "models", "kanban", "claude")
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
			testassert.DeepEq(t, storedClaude(), before, "saved claude models")
		})
	}
}

func TestExecutionSectionOrderPutsChatBeforeLauncher(t *testing.T) {
	app, panel := openPanel(t)
	app.Height = 80
	pumpPanel(panel, panel.openSection(sectionExecution))
	plain := panelText(panel)
	frontier := optionTitle(uiText("tiers.agent_frontier"))
	hard := optionTitle(uiText("tiers.agent_hard"))
	standard := optionTitle(uiText("tiers.agent_standard"))
	routine := optionTitle(uiText("tiers.agent_routine"))
	chat := optionTitle(uiText("tui.titles.chat"))
	launcher := optionTitle(uiText("menu.launcher"))
	fi, hi, si, ri, ci, lai := strings.Index(plain, frontier), strings.Index(plain, hard), strings.Index(plain, standard), strings.Index(plain, routine), strings.Index(plain, chat), strings.Index(plain, launcher)
	testassert.False(t, fi < 0 || hi < 0 || si < 0 || ri < 0 || ci < 0 || lai < 0, "missing titles:\n%s", plain)
	testassert.True(t, fi < hi && hi < si && si < ri && ri < ci && ci < lai, "order frontier=%d hard=%d standard=%d routine=%d chat=%d launcher=%d\n%s", fi, hi, si, ri, ci, lai, plain)
	testassert.Contains(t, plain, optionTitle(modelIndent+uiText("menu.field_model")), "chat/execution model title is not indented")
}

func TestChatAgentSwitchRebuildsFieldsAndKeepsFocus(t *testing.T) {
	_, panel := openPanel(t)
	pumpPanel(panel, panel.openSection(sectionExecution))
	testassert.NotNil(t, panel.bind, "no bind")
	next := "claude"
	if panel.bind.chat == next {
		next = "grok"
	}
	panel.bind.chat = next
	panel.bind.apply(panel)
	testassert.Eq(t, panel.rebuildFocus, chatFocusKey(), "rebuildFocus")
	testassert.Eq(t, panel.session.Config.ChatAgent, next, "chat_agent")
	pumpPanel(panel, panel.rebuildSection())
	testassert.Eq(t, panel.bind.chat, next, "bind.chat")
	fields := panel.session.ChatModelFieldsFor()
	testassert.False(t, len(fields) == 0 || fields[0].Agent != next, "fields=%+v", fields)
}

func TestCursorChatOmitsEffortInput(t *testing.T) {
	_, panel := openPanel(t, welcomeConfig(func(c *config.Config) { c.ChatAgent = "cursor" }))
	pumpPanel(panel, panel.openSection(sectionExecution))
	var chatFields int
	for _, field := range panel.bind.modelFields {
		testassert.False(t, field.Kind() == "chat" && field.FieldName() == "effort", "cursor chat created effort: %+v", field)
		if field.Kind() == "chat" {
			chatFields++
		}
	}
	testassert.Eq(t, chatFields, 1, "chat fields")
}

// A kanban_agent that names an agent this version does not know has no control of its
// own, so the execution page shows it as a note.
func TestExecutionSectionShowsAnUnknownKanbanAgent(t *testing.T) {
	_, panel := openPanel(t)
	panel.session.Config.KanbanAgent = "newagent"
	pumpPanel(panel, panel.openSection(sectionExecution))
	testassert.Contains(t, panelText(panel), "kanban_agent: newagent", "the unknown kanban_agent is not shown")
	panel.session.Config.KanbanAgent = "codex"
	pumpPanel(panel, panel.openSection(sectionExecution))
	testassert.NotContains(t, panelText(panel), "newagent", "the note stayed for a known agent")
}

func TestReviewModeSwitchKeepsFocusAndDrafts(t *testing.T) {
	_, panel := openPanel(t, welcomeConfig(func(c *config.Config) { c.ReviewMode["small"] = config.ReviewModeCombined }))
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
		combined, ok := panel.bind.fieldIndex[reviewerFocusKey(config.CombinedReviewRole, "small")]
		testassert.False(t, !ok || combined != smallMode+1, "small combined reviewer must follow its mode selector")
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
	driveKeys(panel, "right")
	assertMode(config.ReviewModeCombined, config.CombinedReviewRole)
	editModel("large", config.CombinedReviewRole, "large-combined")
	panel.rebuildAt(modeKey)
	pumpPanel(panel, panel.rebuildSection())
	driveKeys(panel, "left")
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
	saved := mustLoadScope(t, false)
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
	initial := welcomeConfig(func(c *config.Config) {
		c.Reviewers["large"]["PMQA"], c.Reviewers["large"]["Security"] = "codex", "claude"
		c.Models.ReviewRoles["PMQA"]["large_model"] = "shown-model"
		c.Models.ReviewRoles["PMQA"]["large_effort"] = "medium"
	})
	_, panel := openPanel(t, initial)
	pumpPanel(panel, panel.dispatch(sectionReview))
	driveKeys(panel, "right", "enter")
	saved := mustLoadScope(t, false)
	want := map[string]string{"agent": "codex", "model": "shown-model", "effort": "medium"}
	testassert.True(t, maps.Equal(saved.CombinedReview["large"], want), "saved combined settings = %v, want %v", saved.CombinedReview["large"], want)
	testassert.False(t, config.ReviewModeFor(saved, "large") != config.ReviewModeCombined ||
		saved.Reviewers["large"]["Security"] != "claude" || len(saved.CombinedReview["small"]) != 0, "mode change affected another reviewer or scale: %v", saved.CombinedReview)
}
