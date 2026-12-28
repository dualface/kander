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
	"github.com/charmbracelet/x/ansi"
	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/muesli/termenv"
)

func wheelScroll(app *App, button tea.MouseButton, n int) {
	for range n {
		app.Update(tea.MouseMsg{Button: button, Action: tea.MouseActionPress})
	}
}

func clickOptions(t *testing.T, app *App, x, y int) {
	t.Helper()
	app.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	cmd := app.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease})
	if app.Options != nil {
		pumpPanel(app.Options, cmd)
	}
}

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
	wheelScroll(app, tea.MouseButtonWheelDown, 100)
	testassert.True(t, app.helpView.AtBottom(), "help bottom unreachable")
	app.Width, app.Height = 120, 70
	app.View()
	testassert.Eq(t, app.helpView.YOffset, 0, "resize did not clamp offset")
	app.Width, app.Height = 48, 16
	app.View()
	wheelScroll(app, tea.MouseButtonWheelDown, 1)
	wheelScroll(app, tea.MouseButtonWheelUp, 1)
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
	focused := focusedKey(panel)
	app.View()
	wheelScroll(app, tea.MouseButtonWheelDown, 100)
	app.View()
	after, _ := json.Marshal(panel.session.Config)
	testassert.False(t, string(before) != string(after) || focused != focusedKey(panel), "wheel edited values or focus")
	testassert.False(t, panel.formView.YOffset == 0 || !panel.formView.AtBottom(), "options bottom unreachable")
	old := app.Model.ShowArchived

	label := "Yes"
	if old {
		label = "No"
	}
	clickOptionsText(t, app, label)
	testassert.False(t, app.Model.ShowArchived == old || panel.current != sectionInterface, "scrolled click did not toggle last field in place")
	app.View()
	wheelScroll(app, tea.MouseButtonWheelUp, 100)
	app.View()
	testassert.Eq(t, panel.formView.YOffset, 0, "options top unreachable")
	driveKeys(panel, "up")
	app.View()
	hit, ok := panel.focusedHit()
	testassert.False(t, !ok || hit.y0 < panel.formView.YOffset || hit.y0 >= panel.formView.YOffset+panel.formView.Height, "keyboard did not reveal focus")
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
			key := focusedKey(panel)
			before := rowTextValue(panel.focusedRow())

			clickOptionsText(t, app, "→")
			testassert.Eq(t, panel.current, section, "selector click submitted section")
			testassert.NotEq(t, rowTextValue(rowByKey(panel, key)), before, "selector click did not edit")
			if section == sectionExecution || section == sectionReview {
				var inputKey string
				for i := range panel.rows {
					if panel.rows[i].kind == optInput {
						inputKey = panel.rows[i].key
						break
					}
				}
				testassert.NotEq(t, inputKey, "", "missing model input")
				app.Height = 90
				app.View()
				row := rowByKey(panel, inputKey)
				clickOptionsText(t, app, strings.TrimSpace(row.title)+" "+row.input.Value())
				testassert.Eq(t, focusedKey(panel), inputKey, "text click did not focus input")
				before := rowByKey(panel, inputKey).input.Value()
				drivePanel(panel, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("X")})
				testassert.False(t, rowByKey(panel, inputKey).input.Value() == before || panel.current != section, "typing did not stay in input")
			}
		})
	}
}

func TestOptionsMouseSectionOutsideReturnsWithoutSaving(t *testing.T) {
	app, panel := openPanel(t)
	cfgPath := os.Getenv(config.EnvConfig)
	before := testkit.ReadFile(t, cfgPath)
	pumpPanel(panel, panel.openSection(sectionReviewStages))
	clickOptionsText(t, app, "→")
	edited, _ := config.ReviewStageFor(panel.session.Config, "large", "PMQA")
	testassert.False(t, !panel.dirty || len(panel.actionHits) != 0, "setup: section edit not pending, or section renders action buttons")
	clickOptions(t, app, 0, 0)
	testassert.False(t, app.Options == nil || panel.current != "" || panel.confirming || !panel.dirty, "outside click did not return to root with the edit pending")
	got, _ := config.ReviewStageFor(panel.session.Config, "large", "PMQA")
	testassert.Eq(t, got, edited, "pending stage")
	testassert.Eq(t, testkit.ReadFile(t, cfgPath), before, "outside click saved the section")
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
	wheelScroll(app, tea.MouseButtonWheelDown, 100)
	clickOptionsText(t, app, config.Text("tui.close_2"))
	testassert.Nil(t, app.Options, "scrolled menu close failed")
}

func TestOptionsRootCloseHintWrappedLinesHitRenderedCoordinates(t *testing.T) {
	preserveLanguageSelection(t)
	useInterfaceLanguage(t, "en")
	openNarrow := func(t *testing.T) (*App, *optionsPanel) {
		t.Helper()
		app, panel := openPanel(t, englishConfig())
		app.Width, app.Height = 28, 20
		pumpPanel(panel, panel.openRoot())
		app.View()
		return app, panel
	}

	app, panel := openNarrow(t)
	testassert.True(t, len(panel.formCloseHits) >= 2, "expected wrapped description close hint segments, got %+v", panel.formCloseHits)
	first, second := panel.formCloseHits[0], panel.formCloseHits[1]
	testassert.NotEq(t, first.y, second.y, "wrapped close hint segments must sit on distinct rows")

	clickOptions(t, app, panel.bodyX+2, panel.bodyY+panel.chromeLines+first.y-panel.formView.YOffset)
	testassert.NotNil(t, app.Options, "clicking before Esc in description must not close options")

	clickOptions(t, app, panel.bodyX+second.x1, panel.bodyY+panel.chromeLines+second.y-panel.formView.YOffset)
	testassert.NotNil(t, app.Options, "clicking past wrapped Esc close hint must not close options")

	clickOptions(t, app, panel.bodyX+first.x0, panel.bodyY+panel.chromeLines+first.y-panel.formView.YOffset)
	testassert.Nil(t, app.Options, "clicking first wrapped segment of Esc close hint must close options")

	app, panel = openNarrow(t)
	second = panel.formCloseHits[1]
	clickOptions(t, app, panel.bodyX+second.x0, panel.bodyY+panel.chromeLines+second.y-panel.formView.YOffset)
	testassert.Nil(t, app.Options, "clicking second wrapped segment of Esc close hint must close options")

	app, panel = openPanel(t, englishConfig())
	app.Width, app.Height = 80, 24
	pumpPanel(panel, panel.openRoot())
	app.View()
	testassert.True(t, len(panel.footerCloseHits) == 1, "expected footer close hint hit, got %+v", panel.footerCloseHits)
	fh := panel.footerCloseHits[0]
	clickOptions(t, app, panel.bodyX+fh.x1+1, panel.bodyY+fh.y)
	testassert.NotNil(t, app.Options, "clicking past footer close hint must not close options")
	clickOptions(t, app, panel.bodyX+fh.x0, panel.bodyY+fh.y)
	testassert.Nil(t, app.Options, "clicking rendered footer close hint coordinates must close options")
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
	wheelScroll(app, tea.MouseButtonWheelDown, 100)
	clickOptionsText(t, app, "Yes")
	testassert.NotNil(t, panel.confirm, "restore click did not request confirmation")
	clickOptionsText(t, app, "["+tuiMouseLabel("no")+"]")
	testassert.False(t, panel.confirm != nil || panel.session.Config.Git.BranchMode != config.GitBranchModeMainOnly, "cancel restored config")
	app.View()
	wheelScroll(app, tea.MouseButtonWheelDown, 100)
	clickOptionsText(t, app, "Yes")
	clickOptionsText(t, app, "["+tuiMouseLabel("yes")+"]")
	testassert.Eq(t, panel.session.Config.Git.BranchMode, config.GitBranchModeMainDevelop, "confirm did not restore config")
}

func TestOptionsFieldsFitMouseViewport(t *testing.T) {
	useInterfaceLanguage(t, "en")
	app, panel := openPanel(t)
	app.Width = 40
	for _, section := range []string{sectionInterface, sectionExecution, sectionReview, sectionReviewStages, sectionWorkflow} {
		pumpPanel(panel, panel.openSection(section))
		app.View()
		for _, line := range panel.formLines {
			testassert.False(t, displayWidth(ansi.Strip(line)) > panel.formView.Width, "%s line width %d exceeds viewport %d: %s", section, displayWidth(ansi.Strip(line)), panel.formView.Width, ansi.Strip(line))
		}
	}
}

func TestOptionsMouseKeepEditingAfterCloseConfirmation(t *testing.T) {
	useInterfaceLanguage(t, "en")
	app, panel := openPanel(t)
	pumpPanel(panel, panel.openSection(sectionReviewStages))
	driveKeys(panel, "right", "q")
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
	task := app.Model.SelectedTask()
	testassert.False(t, task == nil || task.TaskID != "two", "status wheel did not select next task")
	app.Update(tea.MouseMsg{X: app.Width - 3, Y: app.Height - 1, Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress})
	task = app.Model.SelectedTask()
	testassert.False(t, task == nil || task.TaskID != "one", "status wheel did not select previous task")
	testassert.False(t, app.Options != nil || app.Help, "wheel activated status action")
}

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

func useTrueColor(t *testing.T) {
	t.Helper()
	useColorProfile(t, termenv.TrueColor)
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
				for _, option := range menuOptionRows(panel) {
					if option.value == sectionClose || option.value == sectionSave || option.value == sectionDoctor {
						continue
					}
					app.Theme = theme
					pumpPanel(panel, panel.openRoot())
					clickMenuOption(t, app, option.title)
					testassert.Eq(t, panel.section, option.value, "%s/%d/%s: click on %q opened %q", language, width, theme, option.title, panel.section)
					panel.report = nil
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
	gotStage, _ := config.ReviewStageFor(panel.session.Config, "small", "Security")
	testassert.NotEq(t, gotStage, before, "last field arrow did not edit its own field")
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
	setFieldValue(t, panel, interfaceFocusKey("theme"), "dark")
	confirmPageRestore(t, panel)
	testassert.False(t, panel.session.FieldOverridden("tui", "theme") || rowByKey(panel, interfaceFocusKey("theme")).selected != "light", "restored inheritance was copied back by the preview baseline")
	pumpPanel(panel, panel.switchTab(config.TargetScope))
	pumpPanel(panel, panel.switchTab(config.TargetOverlay))
	testassert.False(t, panel.session.FieldOverridden("tui"), "switching tabs created TUI overrides")
}

func TestProjectOptionsLoadKeepsOverlayLanguage(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	app := newPanelApp(t)
	_ = newTestSession(t, englishConfig())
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
	testassert.Eq(t, mustLoadScope(t, true).Language, "en", "loading Project changed the scope")
}

func TestProjectLanguageEditDoesNotOverrideDerivedAgentLanguage(t *testing.T) {
	_, panel := openPanel(t)
	basePath, err := config.ConfigPath()
	testassert.NoErr(t, err)
	editJSONFile(t, basePath, func(raw map[string]any) {
		delete(raw, "agent_language")
		raw["language"] = "en"
	})
	panel.session, err = menu.NewSessionForTest(mustLoadScope(t, true))
	testassert.NoErr(t, err)
	_, path := attachProjectTab(t, panel.session)
	pumpPanel(panel, panel.openSection(sectionInterface))
	setFieldValue(t, panel, interfaceFocusKey("language"), "ja")
	testassert.False(t, panel.session.FieldOverridden("agent_language") || rowByKey(panel, interfaceFocusKey("agent_language")).selected != "ja", "unedited derived language became an override: %q", rowByKey(panel, interfaceFocusKey("agent_language")).selected)
	testassert.NoErr(t, testassert.ErrOf(panel.session.Save()))
	saved := mustReadOverlay(t, path)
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
		for i := range panel.rows {
			if panel.rows[i].modelField.Key() == key {
				return i
			}
		}
		t.Fatalf("missing field %s", key)
		return -1
	}
	setModelValue(panel, find(model.Key()), "second-model")

	setModelValue(panel, find(effort.Key()), "low")
	setModelValue(panel, find(effort.Key()), " ")
	pumpPanel(panel, panel.rebuildSection("", 0))
	testassert.Eq(t, rowTextValue(&panel.rows[find(effort.Key())]), " ", "invalid draft hidden by stale map")
	testassert.Err(t, testassert.ErrOf(panel.session.Save()), "invalid effort saved")
	setModelValue(panel, find(effort.Key()), "high")
	testassert.NoErr(t, testassert.ErrOf(panel.session.Save()))
	testassert.Eq(t, panel.session.Config.Models.Kanban[model.Agent][model.FieldName()], "second-model", "earlier edit lost")
}

func tuiPolicyValues(t *testing.T, mode, result string) json.RawMessage {
	t.Helper()
	values := config.PolicyValuesOf(config.DefaultConfig())
	values.Git.BranchMode, values.Issue.ResultOnDone = mode, result
	return testkit.MarshalJSON(t, values)
}

func writeTUIPolicy(t *testing.T, p *client.Project, mode string) api.ProjectPolicy {
	t.Helper()
	current, err := p.Policy(t.Context())
	testassert.NoErr(t, err)
	written, err := p.PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: current.Revision, Values: tuiPolicyValues(t, mode, "auto")})
	testassert.NoErr(t, err)
	return written
}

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
	testassert.Eq(t, app.policy.known.Revision, written.Revision, "process policy revision")
	testassert.Eq(t, session.PolicyRevision(), written.Revision, "session policy revision")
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

	app.notePolicyPage(api.EventPage{Reset: true})
	testassert.NotNil(t, app.takePolicy(), "the next reset did not read again")
}

type sentPolicy struct {
	expected uint64
	values   json.RawMessage
}

func readsPolicy(app *App, snapshot config.PolicySnapshot) {
	app.policy.read = func(context.Context) (config.PolicySnapshot, error, error) { return snapshot, nil, nil }
}

func policyPanel(t *testing.T, page string) (*App, *optionsPanel, *[]sentPolicy) {
	t.Helper()
	app, panel := openPanel(t)
	app.policy.known = config.PolicySnapshot{Epoch: "e1", Revision: 2, Values: tuiPolicyValues(t, "main-only", "ask")}
	attachProjectTab(t, panel.session)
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
	testassert.Eq(t, rowByKey(panel, gitBranchModeFocusKey).selected, "main-only", "workflow branch mode")
	testassert.Eq(t, rowByKey(panel, issueResultFocusKey).selected, "ask", "workflow issue result")
	testassert.Contains(t, appView(app), uiText("tui.policy_source", "2"), "the workflow page does not name the policy revision")
}

func TestOptionsRefreshShowsTheNewPolicy(t *testing.T) {
	app, panel, _ := policyPanel(t, sectionWorkflow)
	readsPolicy(app, config.PolicySnapshot{Epoch: "e1", Revision: 3, Values: tuiPolicyValues(t, "main-develop", "off")})
	app.policy.readQueued = true
	runPolicyRequest(t, app)
	branch := rowByKey(panel, gitBranchModeFocusKey).selected
	issue := rowByKey(panel, issueResultFocusKey).selected
	testassert.False(t, branch != "main-develop" || issue != "off" || panel.session.PolicyRevision() != 3, "after the refresh the page shows %s / %s at revision %d", branch, issue, panel.session.PolicyRevision())
	testassert.Contains(t, appView(app), uiText("tui.policy_source", "3"), "the page does not name revision 3")
}

func TestOptionsSavePolicyThroughTheServerWithTheLoadedRevision(t *testing.T) {
	app, panel, writes := policyPanel(t, sectionWorkflow)
	setFieldValue(t, panel, gitBranchModeFocusKey, "main-develop")
	testassert.True(t, panel.session.PolicyDirty(), "the branch mode edit is not a policy edit")

	readsPolicy(app, config.PolicySnapshot{Epoch: "e1", Revision: 3, Values: tuiPolicyValues(t, "main-only", "auto")})
	app.policy.readQueued = true
	runPolicyRequest(t, app)
	branch := rowByKey(panel, gitBranchModeFocusKey).selected
	testassert.False(t, branch != "main-develop" || !strings.Contains(panel.policyNotice, "3"), "a refresh during an edit: branch %s, notice %q", branch, panel.policyNotice)
	driveKeys(panel, "enter")
	runPolicyRequest(t, app)
	testassert.False(t, len(*writes) != 1 || (*writes)[0].expected != 2 || !strings.Contains(string((*writes)[0].values), `"branch_mode":"main-develop"`), "policy writes %+v, want one with expected revision 2", *writes)
	saved := mustLoadScope(t, true)
	testassert.False(t, saved.Git.BranchMode != config.DefaultGit().BranchMode || saved.Issue.ResultOnDone != config.DefaultConfig().Issue.ResultOnDone, "the policy edit reached config.json: %+v", config.PolicyValuesOf(saved))
	testassert.False(t, panel.session.PolicyDirty() || panel.session.PolicyRevision() != 3 || panel.dirty, "after the write: dirty %v, revision %d", panel.session.PolicyDirty(), panel.session.PolicyRevision())
}

func TestOptionsPolicyConflictShowsTheServerValues(t *testing.T) {
	app, panel, _ := policyPanel(t, sectionWorkflow)
	app.policy.write = func(context.Context, uint64, json.RawMessage) (config.PolicySnapshot, error, error) {
		return config.PolicySnapshot{}, nil, &api.Error{Code: api.CodePolicyRevisionConflict, Status: 409, Message: "conflict"}
	}
	setFieldValue(t, panel, gitBranchModeFocusKey, "main-develop")
	driveKeys(panel, "enter")
	runPolicyRequest(t, app)
	testassert.Eq(t, panel.policyNotice, uiText("tui.policy_conflict"), "conflict notice")
	pumpPanel(panel, panel.switchTab(config.TargetScope))
	testassert.NoErr(t, panel.session.SetIssueResultOnDone("ask"))
	readsPolicy(app, config.PolicySnapshot{Epoch: "e1", Revision: 4, Values: tuiPolicyValues(t, "main-only", "off")})
	runPolicyRequest(t, app)
	testassert.True(t, panel.session.ScopeDirty)
	testassert.Eq(t, panel.session.Config.Issue.ResultOnDone, "ask")
	pumpPanel(panel, panel.switchTab(config.TargetOverlay))
	testassert.False(t, panel.session.PolicyDirty() || panel.session.PolicyRevision() != 4 || panel.session.Config.Git.BranchMode != "main-only" || panel.session.Config.Issue.ResultOnDone != "off", "after the conflict the panel shows %+v at revision %d", config.PolicyValuesOf(panel.session.Config), panel.session.PolicyRevision())
}

func TestOptionsWithoutAPolicyPointAtPolicyInit(t *testing.T) {
	app, panel := openPanel(t)
	readsPolicy(app, config.PolicySnapshot{})
	_, overlay := attachProjectTab(t, panel.session)
	panel.session.AttachPolicy(config.PolicySnapshot{})
	pumpPanel(panel, panel.dispatch(sectionWorkflow))
	testassert.True(t, hasInheritedMarker(appView(app)))
	testassert.Contains(t, appView(app), "kander project policy init", "the workflow page of a project without a policy does not point at kander project policy init")
	setFieldValue(t, panel, gitBranchModeFocusKey, "main-only")
	driveKeys(panel, "enter")
	testassert.Nil(t, app.policy.writeFor, "an edit without a policy was sent to the server")
	testassert.Eq(t, mustLoadScope(t, true).Git.BranchMode, config.DefaultGit().BranchMode)
	testassert.Contains(t, testkit.ReadFile(t, overlay), "main-only")
	pumpPanel(panel, panel.dispatch(sectionWorkflow))
	testassert.Contains(t, appView(app), "("+uiText("config.overlay_file")+")")
}

func TestOptionsLoadTakesThePolicyKnownWhenItIsInstalled(t *testing.T) {
	app := newPanelApp(t)
	_ = newTestSession(t)
	useTestOptionsSession(t)
	app.policy.known = config.PolicySnapshot{Epoch: "e1", Revision: 2, Values: tuiPolicyValues(t, "main-only", "ask")}
	readsPolicy(app, config.PolicySnapshot{Epoch: "e1", Revision: 3, Values: tuiPolicyValues(t, "main-develop", "off")})
	app.HandleKey("o")

	app.policy.readQueued = true
	runPolicyRequest(t, app)
	finishOptionsLoad(t, app)
	session := app.Options.session
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	testassert.False(t, session.PolicyRevision() != 3 || session.Config.Git.BranchMode != "main-develop" || session.Config.Issue.ResultOnDone != "off", "the loaded panel shows %+v at revision %d, not the policy refreshed during the load", config.PolicyValuesOf(session.Config), session.PolicyRevision())
}

func TestOptionsEditsMadeWhileAWriteRunsStayPending(t *testing.T) {
	app, panel, writes := policyPanel(t, sectionWorkflow)
	setFieldValue(t, panel, gitBranchModeFocusKey, "main-develop")
	driveKeys(panel, "enter")
	cmd := app.takePolicy()
	testassert.NotNil(t, cmd, "the save did not start a policy write")

	pumpPanel(panel, panel.dispatch(sectionWorkflow))
	setFieldValue(t, panel, issueResultFocusKey, "off")
	if next := app.applyWork(eventMessage(t, cmd).(workMsg).payload); next != nil {
		pumpPanel(panel, next)
	}
	session := panel.session
	testassert.False(t, session.PolicyRevision() != 3 || !session.PolicyDirty() || session.Config.Issue.ResultOnDone != "off" || session.Config.Git.BranchMode != "main-develop" || !panel.dirty, "after the first write: revision %d, dirty %v, shown %+v", session.PolicyRevision(), session.PolicyDirty(), config.PolicyValuesOf(session.Config))
	driveKeys(panel, "enter")
	runPolicyRequest(t, app)
	testassert.False(t, len(*writes) != 2 || (*writes)[1].expected != 3 || !strings.Contains(string((*writes)[1].values), `"result_on_done":"off"`), "the second write %+v does not carry the later edit against revision 3", *writes)
	testassert.False(t, session.PolicyDirty() || session.PolicyRevision() != 4, "after the second write: dirty %v, revision %d", session.PolicyDirty(), session.PolicyRevision())
}

func TestOptionsWriteOfAClosedPanelDoesNotResetANewOne(t *testing.T) {
	app, panel, _ := policyPanel(t, sectionWorkflow)
	setFieldValue(t, panel, gitBranchModeFocusKey, "main-develop")
	driveKeys(panel, "enter")
	cmd := app.takePolicy()

	reopened := newTestSession(t)
	attachProjectTab(t, reopened)
	reopened.AttachPolicy(config.PolicySnapshot{Epoch: "e1", Revision: 2, Values: tuiPolicyValues(t, "main-only", "ask")})
	testassert.NoErr(t, reopened.SetIssueResultOnDone("off"))
	panel.session = reopened
	app.applyWork(eventMessage(t, cmd).(workMsg).payload)
	testassert.False(t, !reopened.PolicyDirty() || reopened.PolicyRevision() != 2 || reopened.Config.Issue.ResultOnDone != "off", "the write of the closed panel reset the new one: revision %d, dirty %v", reopened.PolicyRevision(), reopened.PolicyDirty())
	testassert.False(t, app.policy.known.Revision != 3 || !strings.Contains(panel.policyNotice, "3"), "the process did not learn the written policy: known %d, notice %q", app.policy.known.Revision, panel.policyNotice)
}

func TestPolicyCacheFailureIsShownAndStoredAtTheNextEvent(t *testing.T) {
	app, panel, writes := policyPanel(t, sectionWorkflow)
	app.policy.write = func(_ context.Context, expected uint64, values json.RawMessage) (config.PolicySnapshot, error, error) {
		*writes = append(*writes, sentPolicy{expected: expected, values: values})
		return config.PolicySnapshot{Epoch: "e1", Revision: expected + 1, Values: values}, errors.New("cache lock busy"), nil
	}
	setFieldValue(t, panel, gitBranchModeFocusKey, "main-develop")
	driveKeys(panel, "enter")
	runPolicyRequest(t, app)
	testassert.False(t, !strings.Contains(panel.policyNotice, "cache lock busy") || !strings.Contains(app.CopyNotice, "cache lock busy") || !app.policy.cacheStale, "a failed cache write was not reported: notice %q", panel.policyNotice)

	reads := 0
	app.policy.read = func(context.Context) (config.PolicySnapshot, error, error) {
		reads++
		return app.policy.known, nil, nil
	}
	app.notePolicyPage(api.EventPage{PolicyEpoch: "e1", PolicyRevision: 3})
	runPolicyRequest(t, app)
	testassert.False(t, reads != 1 || len(*writes) != 1 || app.policy.cacheStale, "after the event: %d reads, %d writes, stale %v", reads, len(*writes), app.policy.cacheStale)
	app.notePolicyPage(api.EventPage{PolicyEpoch: "e1", PolicyRevision: 3})
	testassert.Nil(t, app.takePolicy(), "a stored cache still asks for reads")
}

func TestPolicyRefreshRedrawsTheWorkflowChart(t *testing.T) {
	app, panel, _ := policyPanel(t, sectionWorkflow)
	panel.current = ""
	panel.openFlow()
	before := flowReportText(panel)
	values := config.PolicyValuesOf(config.DefaultConfig())
	values.ReviewStages["large"] = map[string]string{"PMQA": "skip", "Security": "skip"}
	readsPolicy(app, config.PolicySnapshot{Epoch: "e1", Revision: 3, Values: testkit.MarshalJSON(t, values)})
	app.policy.readQueued = true
	runPolicyRequest(t, app)
	after := flowReportText(panel)
	testassert.False(t, after == before || panel.session.Config.ReviewStages["large"]["PMQA"] != "skip", "the workflow chart did not follow the policy that skips both roles:\n%s", after)
}

func TestGlobalStageSaveLeavesProjectDraftPending(t *testing.T) {
	app, panel, writes := policyPanel(t, sectionReviewStages)
	key := stageFocusKey("PMQA", "large")
	setFieldValue(t, panel, key, "required")
	pumpPanel(panel, panel.switchTab(config.TargetScope))
	testassert.Eq(t, rowByKey(panel, key).selected, "auto")
	testassert.NotContains(t, appView(app), uiText("tui.policy_source", "2"))
	setFieldValue(t, panel, key, "self")
	driveKeys(panel, "enter")
	testassert.Nil(t, app.takePolicy())
	testassert.True(t, panel.session.PolicyDirty())
	testassert.Eq(t, mustLoadScope(t, true).ReviewStages["large"]["PMQA"], "self")
	pumpPanel(panel, panel.switchTab(config.TargetOverlay))
	pumpPanel(panel, panel.dispatch(sectionReviewStages))
	testassert.Eq(t, rowByKey(panel, key).selected, "required")
	driveKeys(panel, "enter")
	runPolicyRequest(t, app)
	testassert.Eq(t, len(*writes), 1)
	testassert.Eq(t, mustLoadScope(t, true).ReviewStages["large"]["PMQA"], "self")
}

func TestPolicyOnlySaveDoesNotRewriteOverlay(t *testing.T) {
	app, panel, writes := policyPanel(t, sectionReviewStages)
	path := panel.session.OverlayLocation.Path
	const overlay = `{"language":"en"}`
	testassert.NoErr(t, os.WriteFile(path, []byte(overlay), 0600))
	testassert.NoErr(t, panel.session.AttachOverlay(panel.session.OverlayLocation, mustReadOverlay(t, path)))
	setFieldValue(t, panel, stageFocusKey("PMQA", "large"), "skip")
	driveKeys(panel, "esc", "esc", "enter")
	testassert.False(t, panel.confirming)
	runPolicyRequest(t, app)
	testassert.Eq(t, len(*writes), 1)
	testassert.False(t, panel.dirty)
	testassert.Eq(t, testkit.ReadFile(t, path), overlay)
}
