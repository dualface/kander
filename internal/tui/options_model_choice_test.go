package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/internal/config"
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
	if err := os.WriteFile(filepath.Join(dir, agent+".json"), []byte(defJSON), 0o600); err != nil {
		t.Fatal(err)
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
	if entry["frontier_model"] != "gemini-4-carbon" || entry["frontier_effort"] != "medium" {
		t.Fatalf("entry=%v", entry)
	}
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
		if got := panel.session.Config.Models.Kanban["codex"]["frontier_model"]; got != "gpt-6.1-sol" {
			t.Fatalf("typed text applied before leaving: %q", got)
		}
		return panel
	}
	t.Run("leave", func(t *testing.T) {
		panel := enterCustom(t)
		drivePanel(panel, keyMsg("down"))
		if got := panel.session.Config.Models.Kanban["codex"]["frontier_model"]; got != "gpt-6.1-solX" {
			t.Fatalf("model=%q", got)
		}
		_, field := modelAt(t, panel, "kanban", "frontier_model")
		if !isModelSelect(field) || panel.custom != nil {
			t.Fatalf("field did not return to its select: %T", field)
		}
		_, effort := modelAt(t, panel, "kanban", "frontier_effort")
		if panel.form.GetFocusedField() != effort {
			t.Fatal("focus did not stay on the field moved to")
		}
		if !strings.Contains(pageView(panel), "← gpt-6.1-solX →") {
			t.Fatalf("view:\n%s", pageView(panel))
		}
	})
	t.Run("enter", func(t *testing.T) {
		panel := enterCustom(t)
		drivePanel(panel, keyMsg("enter"))
		loaded, err := config.Load(true)
		if err != nil {
			t.Fatal(err)
		}
		if got := loaded.Models.Kanban["codex"]["frontier_model"]; got != "gpt-6.1-solX" {
			t.Fatalf("saved model=%q", got)
		}
	})
	t.Run("esc", func(t *testing.T) {
		panel := enterCustom(t)
		drivePanel(panel, keyMsg("esc"))
		if panel.current != sectionExecution || panel.custom != nil {
			t.Fatalf("esc left the page or kept the input: %q", panel.current)
		}
		_, field := modelAt(t, panel, "kanban", "frontier_model")
		if !isModelSelect(field) || panel.form.GetFocusedField() != field {
			t.Fatalf("field=%T", field)
		}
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
	if !strings.Contains(view, "← gpt-6.2-astra →") || !strings.Contains(view, "← turbo →") {
		t.Fatalf("view:\n%s", view)
	}
	drivePanel(panel, keyMsg("enter"))
	loaded, err := config.Load(true)
	if err != nil {
		t.Fatal(err)
	}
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
		if _, err := panel.session.Save(); err != nil {
			t.Fatal(err)
		}
		overlay, err := config.ReadOverlayFile(overlayPath)
		if err != nil {
			t.Fatal(err)
		}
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
		if panel.session.FieldOverridden(path...) || panel.dirty {
			t.Fatal("choosing the CLI default overrode an inherited field")
		}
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
	if panel.form.GetFocusedField() != field {
		t.Fatal("click did not focus the model select")
	}
}

func TestCustomAgentModelStaysInput(t *testing.T) {
	dir := t.TempDir()
	defJSON := `{"schema_version":2,"name":"my-claude","path":"claude","args":{"start":["--model","{model}","--session-id","{session}"],"resume":["--resume","{session}"]},"session":{"mode":"generated"}}`
	if err := os.WriteFile(filepath.Join(dir, "my-claude.json"), []byte(defJSON), 0o600); err != nil {
		t.Fatal(err)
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
		if got := panel.session.Config.Models.Kanban["codex"]["frontier_effort"]; got != "" {
			t.Fatalf("effort=%q", got)
		}
		i, _ := modelAt(t, panel, "chat", "effort")
		setModelValue(panel, i, "")
		panel.bind.apply(panel)
		drivePanel(panel, keyMsg("enter"))
		if panel.report != nil {
			t.Fatalf("save failed: %+v", panel.report)
		}
		loaded, err := config.Load(true)
		if err != nil {
			t.Fatal(err)
		}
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
		if _, err := panel.session.Save(); err != nil {
			t.Fatal(err)
		}
		overlay, err := config.ReadOverlayFile(path)
		if err != nil {
			t.Fatal(err)
		}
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
	if got := panel.bind.modelFields[0].Value(); got != "gpt-6.2-sol" {
		t.Fatalf("setup: model=%q", got)
	}
	drivePanel(panel, keyMsg("right"))
	// gpt-6.1-sol is the last listed Codex model, so the custom option follows it.
	drivePanel(panel, keyMsg("right"))
	if panel.custom == nil {
		t.Fatal("custom input did not open")
	}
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
	if reviewer == "codex" || panel.custom != nil {
		t.Fatalf("reviewer=%q custom=%v", reviewer, panel.custom)
	}
	if model, _ := config.ReviewModelFor(panel.session.Config, reviewer, "PMQA", "large"); model == "gpt-6.1-solX" {
		t.Fatalf("the text typed for codex went to %s", reviewer)
	}
	// Switching back shows the text typed for codex.
	panel.session.SetReviewer("large", "PMQA", "codex")
	if model, _ := config.ReviewModelFor(panel.session.Config, "codex", "PMQA", "large"); model != "gpt-6.1-solX" {
		t.Fatalf("codex model=%q", model)
	}
}
