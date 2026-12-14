package tui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/muesli/termenv"
)

func clickOptions(t *testing.T, app *App, x, y int) {
	t.Helper()
	app.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	cmd := app.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease})
	if app.Options != nil {
		pumpPanel(app.Options, cmd)
	}
}

// Click a visible string in the rendered frame, as the terminal user sees it.
func clickOptionsText(t *testing.T, app *App, label string) {
	t.Helper()
	for y, line := range strings.Split(ansi.Strip(app.View()), "\n") {
		if i := strings.Index(line, label); i >= 0 {
			clickOptions(t, app, displayWidth(line[:i]), y)
			return
		}
	}
	t.Fatalf("missing clickable text %q:\n%s", label, ansi.Strip(app.View()))
}

func TestStatusMouseEntrances(t *testing.T) {
	for _, width := range []int{45, 120} {
		app := newPanelApp(t)
		app.Width = width
		app.dismissWelcome()
		app.Context.StatusChat, app.Context.StatusOptions, app.Context.StatusHelp = "c 聊天", "o 选项", "? 帮助"
		view := ansi.Strip(app.View())
		testassert.Contains(t, view, "c 聊天 | o 选项 | ? 帮助", "missing status at width %d", width)
		clickOptionsText(t, app, "? 帮助")
		testassert.True(t, app.Help, "help click failed")
		app.View()
		clickOptions(t, app, 1, 1)
		testassert.False(t, app.Help || app.Options != nil, "help click must close without fallthrough")
		clickOptionsText(t, app, "o 选项")
		testassert.False(t, app.Options == nil || app.pendingWork == nil, "options click did not start load")
	}
}

func TestStatusMouseIgnoresDragAndNotice(t *testing.T) {
	app := newPanelApp(t)
	app.dismissWelcome()
	app.View()
	hit := app.statusHits[slices.IndexFunc(app.statusHits, func(hit statusActionHit) bool {
		return hit.action == statusActionOptions
	})]
	y := app.Height - 1
	app.Update(tea.MouseMsg{X: hit.x - 5, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	app.Update(tea.MouseMsg{X: hit.x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease})
	testassert.Nil(t, app.Options, "drag opened options")
	app.PrefsError = "notice"
	app.View()
	clickOptions(t, app, hit.x, y)
	testassert.False(t, app.Options != nil || app.Help, "notice retained status targets")
}

func TestHelpWheelAndResize(t *testing.T) {
	app := newPanelApp(t)
	app.Width, app.Height = 48, 16
	app.openHelp()
	first := app.View()
	app.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
	testassert.False(t, !app.Help || app.helpView.YOffset == 0 || app.View() == first, "help did not scroll")
	app.View()
	for range 100 {
		app.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
	}
	testassert.True(t, app.helpView.AtBottom(), "help bottom unreachable")
	app.Width, app.Height = 120, 70
	app.View()
	testassert.Eq(t, app.helpView.YOffset, 0, "resize did not clamp offset")
	app.Width, app.Height = 48, 16
	app.View()
	app.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
	app.Update(tea.MouseMsg{Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress})
	testassert.Eq(t, app.helpView.YOffset, 0, "help scroll up failed")
	clickOptions(t, app, 0, 0)
	testassert.False(t, app.Help, "single click failed to close")
	app.HandleKey("?")
	testassert.False(t, !app.Help || app.helpView.YOffset != 0, "help reopen offset")
}

func TestOptionsWheelPreservesValuesAndReachesLastField(t *testing.T) {
	app, panel := openPanel(t)
	app.Height = 16
	pumpPanel(panel, panel.openSection(sectionInterface))
	app.View()
	before, _ := json.Marshal(panel.session.Config)
	focused := panel.form.GetFocusedField()
	app.View()
	for range 100 {
		app.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
	}
	app.View()
	after, _ := json.Marshal(panel.session.Config)
	testassert.False(t, string(before) != string(after) || focused != panel.form.GetFocusedField(), "wheel edited values or focus")
	testassert.False(t, panel.formView.YOffset == 0 || !panel.formView.AtBottom(), "options bottom unreachable")
	old := app.Model.ShowArchived
	// Last option is deliberately below the initial viewport.
	label := "Yes"
	if old {
		label = "No"
	}
	clickOptionsText(t, app, label)
	testassert.False(t, app.Model.ShowArchived == old || panel.current != sectionInterface, "scrolled click did not toggle last field in place")
	app.View()
	for range 100 {
		app.Update(tea.MouseMsg{Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress})
	}
	app.View()
	testassert.Eq(t, panel.formView.YOffset, 0, "options top unreachable")
	drivePanel(panel, keyMsg("up"))
	app.View()
	lo, _, ok := focusRange(panel.currentBodyLines())
	testassert.False(t, !ok || lo < panel.formView.YOffset || lo >= panel.formView.YOffset+panel.formView.Height, "keyboard did not reveal focus")
	app.Height = 90
	pumpPanel(panel, panel.resizeForm())
	app.View()
	testassert.Eq(t, panel.formView.YOffset, 0, "expanded form kept stale scroll")
}

func TestOptionsMouseSelectAndInput(t *testing.T) {
	for _, section := range []string{sectionInterface, sectionExecution, sectionReview, sectionReviewStages, sectionWorkflow} {
		t.Run(section, func(t *testing.T) {
			useInterfaceLanguage(t, "en")
			app, panel := openPanel(t, freeTextConfig(t))
			pumpPanel(panel, panel.openSection(section))
			app.View()
			field := panel.form.GetFocusedField()
			before := field.GetValue()
			// Use the right arrow in the current selector; one click must edit, never submit.
			clickOptionsText(t, app, "→")
			testassert.Eq(t, panel.current, section, "selector click submitted section")
			testassert.NotEq(t, field.GetValue(), before, "selector click did not edit")
			if section == sectionExecution || section == sectionReview {
				var input *huh.Input
				for _, f := range panel.bind.formFields {
					if v, ok := f.(*huh.Input); ok {
						input = v
						break
					}
				}
				testassert.NotNil(t, input, "missing model input")
				app.Height = 90
				app.View()
				// The input's plain line is unique to its model field and includes its label.
				line := strings.TrimSpace(ansi.Strip(input.View()))
				clickOptionsText(t, app, line)
				testassert.Eq[huh.Field](t, panel.form.GetFocusedField(), input, "text click did not focus input")
				before := input.GetValue().(string)
				drivePanel(panel, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("X")})
				testassert.False(t, input.GetValue() == before || panel.current != section, "typing did not stay in input")
			}
		})
	}
}

func TestOptionsMouseSectionOutsideReturnsWithoutSaving(t *testing.T) {
	app, panel := openPanel(t)
	before, err := os.ReadFile(os.Getenv(config.EnvConfig))
	testassert.NoErr(t, err)
	pumpPanel(panel, panel.openSection(sectionReviewStages))
	clickOptionsText(t, app, "→")
	edited, _ := config.ReviewStageFor(panel.session.Config, "large", "PMQA")
	testassert.False(t, !panel.dirty || len(panel.actionHits) != 0, "setup: section edit not pending, or section renders action buttons")
	clickOptions(t, app, 0, 0)
	testassert.False(t, app.Options == nil || panel.current != "" || panel.confirming || !panel.dirty, "outside click did not return to root with the edit pending")
	if got, _ := config.ReviewStageFor(panel.session.Config, "large", "PMQA"); got != edited {
		t.Fatalf("pending stage %s, want %s", got, edited)
	}
	after, err := os.ReadFile(os.Getenv(config.EnvConfig))
	testassert.False(t, err != nil || string(before) != string(after), "outside click saved the section")
	app.View()
	clickOptions(t, app, 0, 0)
	testassert.False(t, app.Options == nil || !panel.confirming, "closing with pending edits skipped confirmation")
}

func TestOptionsMouseSectionOutsideKeepsLanguageEdit(t *testing.T) {
	useInterfaceLanguage(t, "en")
	app, panel := openPanel(t, englishConfig())
	openLanguageField(t, panel)
	edited := panel.session.Config.Language
	app.View()
	clickOptions(t, app, 0, 0)
	testassert.False(t, panel.current != "" || !panel.dirty || panel.session.Config.Language != edited || panel.languageBase == nil, "outside click dropped the pending language edit")
	app.View()
	clickOptions(t, app, 0, 0)
	clickOptionsText(t, app, config.Text("tui.discard_and_close"))
	testassert.Nil(t, app.Options, "discard did not close options")
	assertLanguageCopy(t, app, "en")
}

func tuiMouseLabel(name string) string { return t("tui.mouse_" + name) }

func TestOptionsMouseMenuWrappedAndScrolled(t *testing.T) {
	app, panel := openPanel(t)
	app.Width, app.Height = 45, 14
	pumpPanel(panel, panel.openRoot())
	app.View()
	for range 100 {
		app.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
	}
	clickOptionsText(t, app, config.Text("tui.close_2"))
	testassert.Nil(t, app.Options, "scrolled menu close failed")
}

func TestOptionsMouseRestoreOnTheWorkflowPage(t *testing.T) {
	app, panel := openPanel(t)
	attachTempOverlay(t, panel.session)
	pumpPanel(panel, panel.switchTab(config.TargetOverlay))
	testassert.NoErr(t, panel.session.SetGitBranchMode(config.GitBranchModeMainOnly))
	pumpPanel(panel, panel.openSection(sectionWorkflow))
	app.Width, app.Height = 48, 24
	pumpPanel(panel, panel.resizeForm())
	app.View()
	for range 100 {
		app.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
	}
	clickOptionsText(t, app, "Yes")
	testassert.NotNil(t, panel.confirm, "restore click did not request confirmation")
	clickOptionsText(t, app, "["+tuiMouseLabel("no")+"]")
	testassert.False(t, panel.confirm != nil || panel.session.Config.Git.BranchMode != config.GitBranchModeMainOnly, "cancel restored config")
	app.View()
	for range 100 {
		app.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
	}
	clickOptionsText(t, app, "Yes")
	clickOptionsText(t, app, "["+tuiMouseLabel("yes")+"]")
	testassert.Eq(t, panel.session.Config.Git.BranchMode, config.GitBranchModeMainDevelop, "confirm did not restore config: %q", panel.session.Config.Git.BranchMode)
}

func TestOptionsFieldsFitMouseViewport(t *testing.T) {
	useInterfaceLanguage(t, "en")
	app, panel := openPanel(t)
	app.Width = 40
	for _, section := range []string{sectionInterface, sectionExecution, sectionReview, sectionReviewStages, sectionWorkflow} {
		pumpPanel(panel, panel.openSection(section))
		app.View()
		for _, field := range panel.bind.formFields {
			if got := blockWidth(field.View()); got > panel.formView.Width {
				t.Fatalf("%s field width %d exceeds viewport %d: %s", section, got, panel.formView.Width, ansi.Strip(field.View()))
			}
		}
	}
}

func TestOptionsMouseKeepEditingAfterCloseConfirmation(t *testing.T) {
	useInterfaceLanguage(t, "en")
	app, panel := openPanel(t)
	pumpPanel(panel, panel.openSection(sectionReviewStages))
	drivePanel(panel, keyMsg("right"))
	drivePanel(panel, keyMsg("q"))
	testassert.True(t, panel.confirming, "missing unsaved close confirmation")
	before, _ := json.Marshal(panel.session.Config)
	clickOptionsText(t, app, "["+config.Text("tui.keep_editing")+"]")
	after, _ := json.Marshal(panel.session.Config)
	testassert.False(t, app.Options == nil || panel.confirming || !panel.dirty || string(before) != string(after), "keep editing lost panel or unsaved values")
}

func TestStatusWheelStillMovesBoardSelection(t *testing.T) {
	app := newPanelApp(t)
	app.Model.SetBoard(BoardPayload{Tasks: []Task{
		{TaskID: "one", Title: "one", State: "backlog"},
		{TaskID: "two", Title: "two", State: "backlog"},
	}})
	app.Model.FocusState("backlog")
	app.View()
	app.Update(tea.MouseMsg{X: app.Width - 3, Y: app.Height - 1, Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
	if task := app.Model.SelectedTask(); task == nil || task.TaskID != "two" {
		t.Fatal("status wheel did not select next task")
	}
	app.Update(tea.MouseMsg{X: app.Width - 3, Y: app.Height - 1, Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress})
	if task := app.Model.SelectedTask(); task == nil || task.TaskID != "one" {
		t.Fatal("status wheel did not select previous task")
	}
	testassert.False(t, app.Options != nil || app.Help, "wheel activated status action")
}

// clickMenuOption clicks the rendered row of a menu option: the label follows the
// focus border and optional selector, so descriptions and footers never match.
func clickMenuOption(t *testing.T, app *App, label string) {
	t.Helper()
	pattern := regexp.MustCompile(`┃\s*(▸\s*)?` + regexp.QuoteMeta(label))
	for y, line := range strings.Split(ansi.Strip(app.View()), "\n") {
		if loc := pattern.FindStringIndex(line); loc != nil {
			x := displayWidth(line[:loc[1]]) - displayWidth(label)
			clickOptions(t, app, x+displayWidth(label)-1, y)
			return
		}
	}
	t.Fatalf("missing menu option %q:\n%s", label, ansi.Strip(app.View()))
}

// Real terminals style the selector; its escape bytes once counted as label width.
func useTrueColor(t *testing.T) {
	t.Helper()
	previous := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(previous) })
}

func TestOptionsMouseMenuHitsRenderedOption(t *testing.T) {
	preserveLanguageSelection(t)
	useTrueColor(t)
	for _, language := range []string{"en", "cn", "ja"} {
		for _, width := range []int{80, 120} {
			for _, theme := range []string{"light", "dark"} {
				useInterfaceLanguage(t, language)
				cfg := englishConfig()
				cfg.Language = language
				app, panel := openPanel(t, cfg)
				app.dismissWelcome()
				app.Width, app.Height = width, 40
				for _, option := range panel.menuOptions {
					if option.Value == sectionClose || option.Value == sectionSave || option.Value == sectionDoctor {
						continue
					}
					app.Theme = theme
					pumpPanel(panel, panel.openRoot())
					clickMenuOption(t, app, option.Key)
					testassert.Eq(t, panel.section, option.Value, "%s/%d/%s: click on %q opened %q", language, width, theme, option.Key, panel.section)
					panel.report, panel.flowScale = nil, ""
				}
			}
		}
	}
}

func TestOptionsMouseTrueColorConfirmAndFields(t *testing.T) {
	preserveLanguageSelection(t)
	useTrueColor(t)
	app, panel := openPanel(t)
	app.dismissWelcome()
	pumpPanel(panel, panel.openSection(sectionReviewStages))
	app.View()
	before, _ := config.ReviewStageFor(panel.session.Config, "small", "Security")
	lines := strings.Split(ansi.Strip(app.View()), "\n")
	for y := len(lines) - 1; y >= 0; y-- {
		if i := strings.LastIndex(lines[y], " →"); i >= 0 && strings.Contains(lines[y], "← ") {
			i++
			clickOptions(t, app, displayWidth(lines[y][:i]), y)
			break
		}
	}
	if got, _ := config.ReviewStageFor(panel.session.Config, "small", "Security"); got == before {
		t.Fatal("last field arrow did not edit its own field")
	}
	clickOptions(t, app, 0, 0)
	app.View()
	clickOptions(t, app, 0, 0)
	testassert.True(t, panel.confirming, "setup: close confirmation not shown")
	clickMenuOption(t, app, config.Text("tui.keep_editing"))
	testassert.False(t, panel.confirming || app.Options == nil || !panel.dirty, "keep editing row did not keep editing")
	clickMenuOption(t, app, config.Text("tui.close_2"))
	clickMenuOption(t, app, config.Text("tui.discard_and_close"))
	testassert.Nil(t, app.Options, "discard row did not close options")
}

func TestOptionTitleAppendsColon(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"Color theme", "Color theme:"},
		{"Color theme:", "Color theme:"},
		{"Color theme：", "Color theme:"},
		{"  Model  ", "  Model:"},
		{"review stage: ", "review stage:"},
	}
	for _, tc := range cases {
		testassert.Eq(t, optionTitle(tc.in), tc.want, "optionTitle(%q)", tc.in)
	}
}

func TestOptionsRestoreAndTabSwitchResetPreviewBaseline(t *testing.T) {
	initial := config.DefaultConfig()
	initial.TUI.Theme = "light"
	_, panel := openPanel(t, initial)
	attachTempOverlay(t, panel.session)
	pumpPanel(panel, panel.switchTab(config.TargetOverlay))
	pumpPanel(panel, panel.openSection(sectionInterface))
	panel.bind.theme = "dark"
	panel.bind.apply(panel)
	pumpPanel(panel, panel.rebuildSection())
	confirmPageRestore(t, panel)
	testassert.False(t, panel.session.FieldOverridden("tui", "theme") || panel.bind.theme != "light", "restored inheritance was copied back by the preview baseline")
	pumpPanel(panel, panel.switchTab(config.TargetScope))
	pumpPanel(panel, panel.switchTab(config.TargetOverlay))
	testassert.False(t, panel.session.FieldOverridden("tui"), "switching tabs created TUI overrides")
}

func TestProjectOptionsLoadKeepsOverlayLanguage(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	initial := config.DefaultConfig()
	initial.WelcomeComplete = true
	initial.Language = "en"
	app := newPanelApp(t)
	_ = newTestSession(t, initial)
	raw := map[string]any{"language": "ja"}
	writeTempOverlay(t, dir, raw)
	original := newOptionsSession
	newOptionsSession = func(existing *config.Config, valid bool) (*menu.Session, error) {
		session, err := menu.NewSessionForTest(existing)
		if err != nil {
			return nil, err
		}
		if err := session.AttachOverlay(config.OverlayLocation{
			ProjectRoot: dir, Path: filepath.Join(dir, config.OverlayFilename), Exists: true,
		}, raw); err != nil {
			return nil, err
		}
		return session, session.SetTarget(config.TargetOverlay)
	}
	t.Cleanup(func() { newOptionsSession = original; config.BindConfigLanguage(nil) })
	app.openOptions()
	finishOptionsLoad(t, app)
	testassert.False(t, !app.Session.EditingOverlay() || app.Session.Config.Language != "ja", "captured scope language overwrote the Project edit buffer")
	base, err := config.LoadScope(true)
	testassert.NoErr(t, err)
	testassert.Eq(t, base.Language, "en", "loading Project changed the scope")
}

func TestProjectLanguageEditDoesNotOverrideDerivedAgentLanguage(t *testing.T) {
	_, panel := openPanel(t)
	basePath, err := config.ConfigPath()
	testassert.NoErr(t, err)
	baseData, err := os.ReadFile(basePath)
	testassert.NoErr(t, err)
	var raw map[string]any
	testassert.NoErr(t, json.Unmarshal(baseData, &raw))
	delete(raw, "agent_language")
	raw["language"] = "en"
	data, err := json.Marshal(raw)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(basePath, data, 0600))
	initial, err := config.LoadScope(true)
	testassert.NoErr(t, err)
	panel.session, err = menu.NewSessionForTest(initial)
	testassert.NoErr(t, err)
	_, path := attachProjectTab(t, panel.session)
	pumpPanel(panel, panel.openSection(sectionInterface))
	panel.bind.language = "ja"
	panel.bind.apply(panel)
	pumpPanel(panel, panel.rebuildSection())
	testassert.False(t, panel.session.FieldOverridden("agent_language") || panel.bind.agentLanguage != "ja", "unedited derived language became an override: %q", panel.bind.agentLanguage)
	testassert.NoErr(t, testassert.ErrOf(panel.session.Save()))
	saved, err := config.ReadOverlayFile(path)
	testassert.NoErr(t, err)
	testassert.False(t, len(saved) != 1 || saved["language"] != "ja", "unexpected overrides: %#v", saved)
}

func TestModelDraftSurvivesConfigReplacementAndFormRebuild(t *testing.T) {
	_, panel := openPanel(t)
	attachProjectTab(t, panel.session)
	fields := panel.session.ExecutionModelFieldsFor("hard")
	model, effort := fields[0], fields[1]
	model.Set("first-model")
	panel.session.NoteModelOverride(model, "first-model")
	pumpPanel(panel, panel.openSection(sectionExecution))
	find := func(key string) int {
		for i, f := range panel.bind.modelFields {
			if f.Key() == key {
				return i
			}
		}
		t.Fatalf("missing field %s", key)
		return -1
	}
	setModelValue(panel, find(model.Key()), "second-model")
	panel.bind.apply(panel)
	// An effort of only spaces is invalid (an empty one is the CLI default); set a concrete
	// override first so the invalid draft is a real edit that must stay visible and block Save.
	setModelValue(panel, find(effort.Key()), "low")
	panel.bind.apply(panel)
	setModelValue(panel, find(effort.Key()), " ")
	panel.bind.apply(panel)
	pumpPanel(panel, panel.rebuildSection())
	testassert.Eq(t, *panel.bind.modelValues[find(effort.Key())], " ", "invalid draft hidden by stale map")
	testassert.Err(t, testassert.ErrOf(panel.session.Save()), "invalid effort saved")
	setModelValue(panel, find(effort.Key()), "high")
	panel.bind.apply(panel)
	testassert.NoErr(t, testassert.ErrOf(panel.session.Save()))
	testassert.Eq(t, panel.session.Config.Models.Kanban[model.Agent][model.FieldName()], "second-model", "earlier edit lost")
}

// tuiPolicyValues are policy values with the given branch mode and issue
// completion handoff.
func tuiPolicyValues(t *testing.T, mode, result string) json.RawMessage {
	t.Helper()
	values := config.PolicyValuesOf(config.DefaultConfig())
	values.Git.BranchMode, values.Issue.ResultOnDone = mode, result
	raw, err := json.Marshal(values)
	testassert.NoErr(t, err)
	return raw
}

func writeTUIPolicy(t *testing.T, p *client.Project, mode string) api.ProjectPolicy {
	t.Helper()
	current, err := p.Policy(t.Context())
	testassert.NoErr(t, err)
	written, err := p.PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: current.Revision, Values: tuiPolicyValues(t, mode, "auto")})
	testassert.NoErr(t, err)
	return written
}

// runPolicyRequest runs the queued policy request and applies its answer.
func runPolicyRequest(t *testing.T, app *App) {
	t.Helper()
	cmd := app.takePolicy()
	testassert.NotNil(t, cmd, "no policy request was scheduled")
	if next := app.applyWork(eventMessage(t, cmd).(workMsg).payload); next != nil && app.Options != nil {
		pumpPanel(app.Options, next)
	}
}

func TestPolicyEventRefreshesThePolicyOfTheProcess(t *testing.T) {
	fixture := newEventFixture(t)
	app, session := fixture.app, fixture.session
	cmd := app.takeBoardEvents()
	written := writeTUIPolicy(t, session.Project.(*client.Project), "main-only")
	app.applyWork(eventMessage(t, cmd).(workMsg).payload)
	runPolicyRequest(t, app)
	if app.policy.known.Revision != written.Revision || session.PolicyRevision() != written.Revision {
		t.Fatalf("after the event the process knows revision %d, the session %d", app.policy.known.Revision, session.PolicyRevision())
	}
	cache := config.ReadPolicyCache(session.Home, session.ServerURL, session.Info.ID)
	testassert.False(t, cache.Snapshot.Revision != written.Revision || cache.Values.Git.BranchMode != "main-only", "the policy cache holds %+v", cache)
	testassert.Nil(t, app.takePolicy(), "a second read was scheduled without a new event")
}

func TestPolicyEventAtTheKnownRevisionReadsNothing(t *testing.T) {
	fixture := newEventFixture(t)
	app, session := fixture.app, fixture.session
	project := session.Project.(*client.Project)
	first := writeTUIPolicy(t, project, "main-only")
	app.policy.known = config.PolicySnapshot{Epoch: first.Epoch, Revision: 5}
	cmd := app.takeBoardEvents()
	writeTUIPolicy(t, project, "main-develop")
	app.applyWork(eventMessage(t, cmd).(workMsg).payload)
	testassert.False(t, app.policy.readQueued || app.takePolicy() != nil, "an event at or below the known revision asked for a read")
}

func TestPolicyResetReadsThePolicyAgain(t *testing.T) {
	fixture := newEventFixture(t)
	app := fixture.app
	app.Model.Cursor = "previous-service-epoch:0"
	app.applyWork(eventMessage(t, app.takeBoardEvents()).(workMsg).payload)
	testassert.True(t, app.policy.readQueued, "a reset did not ask for a policy read")
	runPolicyRequest(t, app)
	testassert.False(t, app.policy.readQueued || app.policy.inFlight != 0, "the read after the reset did not settle")
}

func TestPolicyReadFailureKeepsTheOldValues(t *testing.T) {
	app := newPanelApp(t)
	app.policy.known = config.PolicySnapshot{Epoch: "e1", Revision: 2}
	app.policy.read = func(context.Context) (config.PolicySnapshot, error, error) {
		return config.PolicySnapshot{}, nil, errors.New("policy endpoint unavailable")
	}
	app.notePolicyPage(api.EventPage{Events: []api.Event{{Kind: api.EventProjectPolicyChanged, Revision: 3}}})
	runPolicyRequest(t, app)
	testassert.False(t, app.policy.known.Revision != 2 || !app.Running, "a failed read changed the known revision to %d", app.policy.known.Revision)
	testassert.Contains(t, app.CopyNotice, "policy endpoint unavailable", "no notice for the failed read: %q", app.CopyNotice)
	// The next reset tries again.
	app.notePolicyPage(api.EventPage{Reset: true})
	testassert.NotNil(t, app.takePolicy(), "the next reset did not read again")
}

// policyPanel opens Options on page with the server policy at revision 2
// (main-only) and fake policy requests.
// sentPolicy is one policy write a fake server received.
type sentPolicy struct {
	expected uint64
	values   json.RawMessage
}

// readsPolicy makes the policy reads of app answer snapshot.
func readsPolicy(app *App, snapshot config.PolicySnapshot) {
	app.policy.read = func(context.Context) (config.PolicySnapshot, error, error) { return snapshot, nil, nil }
}

func policyPanel(t *testing.T, page string) (*App, *optionsPanel, *[]sentPolicy) {
	t.Helper()
	app, panel := openPanel(t)
	app.policy.known = config.PolicySnapshot{Epoch: "e1", Revision: 2, Values: tuiPolicyValues(t, "main-only", "ask")}
	panel.session.AttachPolicy(app.policy.known)
	writes := &[]sentPolicy{}
	readsPolicy(app, app.policy.known)
	app.policy.write = func(_ context.Context, expected uint64, values json.RawMessage) (config.PolicySnapshot, error, error) {
		*writes = append(*writes, sentPolicy{expected: expected, values: values})
		return config.PolicySnapshot{Epoch: "e1", Revision: expected + 1, Values: values}, nil, nil
	}
	pumpPanel(panel, panel.dispatch(page))
	return app, panel, writes
}

func TestOptionsShowTheServerPolicyWithItsRevision(t *testing.T) {
	app, panel, _ := policyPanel(t, sectionWorkflow)
	if *panel.bind.gitBranchMode != "main-only" || *panel.bind.issueResult != "ask" {
		t.Fatalf("the workflow page shows %s / %s, not the server policy", *panel.bind.gitBranchMode, *panel.bind.issueResult)
	}
	if view := ansi.Strip(app.View()); !strings.Contains(view, catalogText("tui.policy_source", "2")) {
		t.Fatalf("the workflow page does not name the policy revision:\n%s", view)
	}
}

func TestOptionsRefreshShowsTheNewPolicy(t *testing.T) {
	app, panel, _ := policyPanel(t, sectionWorkflow)
	next := config.PolicySnapshot{Epoch: "e1", Revision: 3, Values: tuiPolicyValues(t, "main-develop", "off")}
	readsPolicy(app, next)
	app.policy.readQueued = true
	runPolicyRequest(t, app)
	if *panel.bind.gitBranchMode != "main-develop" || *panel.bind.issueResult != "off" || panel.session.PolicyRevision() != 3 {
		t.Fatalf("after the refresh the page shows %s / %s at revision %d", *panel.bind.gitBranchMode, *panel.bind.issueResult, panel.session.PolicyRevision())
	}
	if view := ansi.Strip(app.View()); !strings.Contains(view, catalogText("tui.policy_source", "3")) {
		t.Fatalf("the page does not name revision 3:\n%s", view)
	}
}

func TestOptionsSavePolicyThroughTheServerWithTheLoadedRevision(t *testing.T) {
	app, panel, writes := policyPanel(t, sectionWorkflow)
	*panel.bind.gitBranchMode = "main-develop"
	panel.bind.apply(panel)
	testassert.True(t, panel.session.PolicyDirty(), "the branch mode edit is not a policy edit")
	// The server changes while the edit is open: the edit and its base stay.
	readsPolicy(app, config.PolicySnapshot{Epoch: "e1", Revision: 3, Values: tuiPolicyValues(t, "main-only", "auto")})
	app.policy.readQueued = true
	runPolicyRequest(t, app)
	if *panel.bind.gitBranchMode != "main-develop" || !strings.Contains(panel.policyNotice, "3") {
		t.Fatalf("a refresh during an edit: branch %s, notice %q", *panel.bind.gitBranchMode, panel.policyNotice)
	}
	drivePanel(panel, keyMsg("enter"))
	runPolicyRequest(t, app)
	if len(*writes) != 1 || (*writes)[0].expected != 2 || !strings.Contains(string((*writes)[0].values), `"branch_mode":"main-develop"`) {
		t.Fatalf("policy writes %+v, want one with expected revision 2", *writes)
	}
	saved, err := config.LoadScope(true)
	testassert.NoErr(t, err)
	if saved.Git.BranchMode != config.DefaultGit().BranchMode || saved.Issue.ResultOnDone != config.DefaultConfig().Issue.ResultOnDone {
		t.Fatalf("the policy edit reached config.json: %+v", config.PolicyValuesOf(saved))
	}
	if panel.session.PolicyDirty() || panel.session.PolicyRevision() != 3 || panel.dirty {
		t.Fatalf("after the write: dirty %v, revision %d", panel.session.PolicyDirty(), panel.session.PolicyRevision())
	}
}

func TestOptionsPolicyConflictShowsTheServerValues(t *testing.T) {
	app, panel, _ := policyPanel(t, sectionWorkflow)
	app.policy.write = func(context.Context, uint64, json.RawMessage) (config.PolicySnapshot, error, error) {
		return config.PolicySnapshot{}, nil, &api.Error{Code: api.CodePolicyRevisionConflict, Status: 409, Message: "conflict"}
	}
	*panel.bind.gitBranchMode = "main-develop"
	panel.bind.apply(panel)
	drivePanel(panel, keyMsg("enter"))
	runPolicyRequest(t, app)
	testassert.Eq(t, panel.policyNotice, catalogText("tui.policy_conflict"), "conflict notice %q", panel.policyNotice)
	server := config.PolicySnapshot{Epoch: "e1", Revision: 4, Values: tuiPolicyValues(t, "main-only", "off")}
	readsPolicy(app, server)
	runPolicyRequest(t, app)
	if panel.session.PolicyDirty() || panel.session.PolicyRevision() != 4 || panel.session.Config.Git.BranchMode != "main-only" || panel.session.Config.Issue.ResultOnDone != "off" {
		t.Fatalf("after the conflict the panel shows %+v at revision %d", config.PolicyValuesOf(panel.session.Config), panel.session.PolicyRevision())
	}
}

func TestOptionsWithoutAPolicyPointAtPolicyInit(t *testing.T) {
	app, panel := openPanel(t)
	readsPolicy(app, config.PolicySnapshot{})
	panel.session.AttachPolicy(config.PolicySnapshot{})
	pumpPanel(panel, panel.dispatch(sectionWorkflow))
	if view := ansi.Strip(app.View()); !strings.Contains(view, "kander policy init") {
		t.Fatalf("the workflow page of a project without a policy does not point at kander policy init:\n%s", view)
	}
	*panel.bind.gitBranchMode = "main-only"
	panel.bind.apply(panel)
	drivePanel(panel, keyMsg("enter"))
	testassert.Nil(t, app.policy.writeFor, "an edit without a policy was sent to the server")
	if saved, _ := config.LoadScope(true); saved.Git.BranchMode != "main-only" {
		t.Fatalf("config.json holds %q", saved.Git.BranchMode)
	}
}

// catalogText renders a catalog message the way the panel does.
func catalogText(key string, args ...any) string { return t(key, args...) }

func TestOptionsLoadTakesThePolicyKnownWhenItIsInstalled(t *testing.T) {
	app := newPanelApp(t)
	_ = newTestSession(t)
	useTestOptionsSession(t)
	app.policy.known = config.PolicySnapshot{Epoch: "e1", Revision: 2, Values: tuiPolicyValues(t, "main-only", "ask")}
	readsPolicy(app, config.PolicySnapshot{Epoch: "e1", Revision: 3, Values: tuiPolicyValues(t, "main-develop", "off")})
	app.HandleKey("o")
	// The refresh finishes while the session still loads: no panel session to update.
	app.policy.readQueued = true
	runPolicyRequest(t, app)
	finishOptionsLoad(t, app)
	session := app.Options.session
	if session.PolicyRevision() != 3 || session.Config.Git.BranchMode != "main-develop" || session.Config.Issue.ResultOnDone != "off" {
		t.Fatalf("the loaded panel shows %+v at revision %d, not the policy refreshed during the load", config.PolicyValuesOf(session.Config), session.PolicyRevision())
	}
}

func TestOptionsEditsMadeWhileAWriteRunsStayPending(t *testing.T) {
	app, panel, writes := policyPanel(t, sectionWorkflow)
	*panel.bind.gitBranchMode = "main-develop"
	panel.bind.apply(panel)
	drivePanel(panel, keyMsg("enter"))
	cmd := app.takePolicy()
	testassert.NotNil(t, cmd, "the save did not start a policy write")
	// The user edits again before the server answers the first write.
	pumpPanel(panel, panel.dispatch(sectionWorkflow))
	*panel.bind.issueResult = "off"
	panel.bind.apply(panel)
	if next := app.applyWork(eventMessage(t, cmd).(workMsg).payload); next != nil {
		pumpPanel(panel, next)
	}
	session := panel.session
	if session.PolicyRevision() != 3 || !session.PolicyDirty() || session.Config.Issue.ResultOnDone != "off" || session.Config.Git.BranchMode != "main-develop" || !panel.dirty {
		t.Fatalf("after the first write: revision %d, dirty %v, shown %+v", session.PolicyRevision(), session.PolicyDirty(), config.PolicyValuesOf(session.Config))
	}
	drivePanel(panel, keyMsg("enter"))
	runPolicyRequest(t, app)
	if len(*writes) != 2 || (*writes)[1].expected != 3 || !strings.Contains(string((*writes)[1].values), `"result_on_done":"off"`) {
		t.Fatalf("the second write %+v does not carry the later edit against revision 3", *writes)
	}
	if session.PolicyDirty() || session.PolicyRevision() != 4 {
		t.Fatalf("after the second write: dirty %v, revision %d", session.PolicyDirty(), session.PolicyRevision())
	}
}

func TestOptionsWriteOfAClosedPanelDoesNotResetANewOne(t *testing.T) {
	app, panel, _ := policyPanel(t, sectionWorkflow)
	*panel.bind.gitBranchMode = "main-develop"
	panel.bind.apply(panel)
	drivePanel(panel, keyMsg("enter"))
	cmd := app.takePolicy()
	// The panel is closed and opened again with its own unsaved policy edit.
	reopened := newTestSession(t)
	reopened.AttachPolicy(config.PolicySnapshot{Epoch: "e1", Revision: 2, Values: tuiPolicyValues(t, "main-only", "ask")})
	testassert.NoErr(t, reopened.SetIssueResultOnDone("off"))
	panel.session = reopened
	app.applyWork(eventMessage(t, cmd).(workMsg).payload)
	if !reopened.PolicyDirty() || reopened.PolicyRevision() != 2 || reopened.Config.Issue.ResultOnDone != "off" {
		t.Fatalf("the write of the closed panel reset the new one: revision %d, dirty %v", reopened.PolicyRevision(), reopened.PolicyDirty())
	}
	testassert.False(t, app.policy.known.Revision != 3 || !strings.Contains(panel.policyNotice, "3"), "the process did not learn the written policy: known %d, notice %q", app.policy.known.Revision, panel.policyNotice)
}

func TestPolicyCacheFailureIsShownAndStoredAtTheNextEvent(t *testing.T) {
	app, panel, writes := policyPanel(t, sectionWorkflow)
	app.policy.write = func(_ context.Context, expected uint64, values json.RawMessage) (config.PolicySnapshot, error, error) {
		*writes = append(*writes, sentPolicy{expected: expected, values: values})
		return config.PolicySnapshot{Epoch: "e1", Revision: expected + 1, Values: values}, errors.New("cache lock busy"), nil
	}
	*panel.bind.gitBranchMode = "main-develop"
	panel.bind.apply(panel)
	drivePanel(panel, keyMsg("enter"))
	runPolicyRequest(t, app)
	testassert.False(t, !strings.Contains(panel.policyNotice, "cache lock busy") || !strings.Contains(app.CopyNotice, "cache lock busy") || !app.policy.cacheStale, "a failed cache write was not reported: notice %q", panel.policyNotice)
	// An event page of the same version reads again, and never writes again.
	reads := 0
	app.policy.read = func(context.Context) (config.PolicySnapshot, error, error) {
		reads++
		return app.policy.known, nil, nil
	}
	app.notePolicyPage(api.EventPage{PolicyEpoch: "e1", PolicyRevision: 3})
	runPolicyRequest(t, app)
	if reads != 1 || len(*writes) != 1 || app.policy.cacheStale {
		t.Fatalf("after the event: %d reads, %d writes, stale %v", reads, len(*writes), app.policy.cacheStale)
	}
	app.notePolicyPage(api.EventPage{PolicyEpoch: "e1", PolicyRevision: 3})
	testassert.Nil(t, app.takePolicy(), "a stored cache still asks for reads")
}

func TestPolicyRefreshRedrawsTheWorkflowChart(t *testing.T) {
	app, panel, _ := policyPanel(t, sectionWorkflow)
	panel.current = ""
	panel.openFlow()
	chart := func() string {
		var lines []string
		for _, line := range panel.report.lines {
			lines = append(lines, line.Text)
		}
		return strings.Join(lines, "\n")
	}
	before := chart()
	values := config.PolicyValuesOf(config.DefaultConfig())
	values.ReviewStages["large"] = map[string]string{"PMQA": "skip", "Security": "skip"}
	raw, err := json.Marshal(values)
	testassert.NoErr(t, err)
	readsPolicy(app, config.PolicySnapshot{Epoch: "e1", Revision: 3, Values: raw})
	app.policy.readQueued = true
	runPolicyRequest(t, app)
	if after := chart(); after == before || panel.session.Config.ReviewStages["large"]["PMQA"] != "skip" {
		t.Fatalf("the workflow chart did not follow the policy that skips both roles:\n%s", after)
	}
}
