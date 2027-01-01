package tui

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

func openDialogWithProject(t *testing.T, width, height int, proj OverviewProject, extra ...OverviewProject) *App {
	t.Helper()
	projects := append([]OverviewProject{proj}, extra...)
	app := openOverviewWithSnapshot(t, width, height, OverviewSnapshot{
		ServerURL:   "http://127.0.0.1:7979",
		GeneratedAt: time.Date(2027, 1, 1, 18, 0, 0, 0, time.UTC),
		Projects:    projects,
	})
	idx := slices.IndexFunc(app.Overview.snapshot.Projects, func(p OverviewProject) bool { return p.ID == proj.ID })
	testassert.True(t, idx >= 0)
	app.Overview.selected = idx
	app.Overview.selectedID = proj.ID
	app.HandleKey("enter")
	testassert.NotNil(t, app.Overview.dialog, "Enter must open task dialog")
	return app
}

func TestOverviewDialogOuterWidthsColumnCountsAndSettings(t *testing.T) {
	tasks := makeStateTasks(map[string]int{
		"backlog": 2,
		"todo":    2,
		"working": 2,
		"review":  2,
	}, overviewDialogStates)
	proj := OverviewProject{
		ID:           "p-kander",
		Name:         "kander",
		Current:      true,
		BacklogCount: 2,
		TodoCount:    2,
		WorkingCount: 2,
		ReviewCount:  2,
		Tasks:        tasks,
	}

	for _, tc := range []struct {
		screenWidth int
		outerWidth  int
		wantCols    int
	}{
		{102, 98, 2},
		{140, 136, 3},
		{185, 181, 4},
	} {
		app := openDialogWithProject(t, tc.screenWidth, 40, proj)
		app.Columns = 5
		app.MinColumnWidth = 44
		app.Compact = true
		app.Model.Single = false

		box, pane, ok := app.overviewDialogPane()
		testassert.True(t, ok)
		testassert.Eq(t, box.Width, tc.outerWidth, "screenWidth=%d outer width mismatch", tc.screenWidth)
		testassert.Eq(t, pane.Rect.Width, tc.outerWidth-2)

		layout := pane.layout()
		testassert.Eq(t, len(layout), 4, "all 4 states must be visible at screenWidth=%d", tc.screenWidth)
		maxCol := 0
		for _, panel := range layout {
			if panel.VisualColumn > maxCol {
				maxCol = panel.VisualColumn
			}
		}
		testassert.Eq(t, maxCol+1, tc.wantCols, "outerWidth=%d must lay out %d visual columns", tc.outerWidth, tc.wantCols)
	}

	appSmall := openDialogWithProject(t, 8, 12, proj)
	boxSmall, _, ok := appSmall.overviewDialogPane()
	testassert.True(t, ok)
	testassert.Eq(t, boxSmall.Width, 8, "narrow terminal without room for margins must use full available width")

	appSingle := openDialogWithProject(t, 185, 40, proj)
	appSingle.Columns = 5
	appSingle.MinColumnWidth = 44
	appSingle.Compact = true
	appSingle.Model.Single = true
	_, singlePane, ok := appSingle.overviewDialogPane()
	testassert.True(t, ok)
	testassert.Eq(t, len(singlePane.layout()), 1, "single-column user setting must apply to task dialog")
}

func TestOverviewDialogDynamicHeightCapRefreshAndOverflowNav(t *testing.T) {
	smallTasks := makeStateTasks(map[string]int{
		"backlog": 1,
		"todo":    2,
		"working": 0,
		"review":  0,
	}, overviewDialogStates)
	largeTasks := makeStateTasks(map[string]int{
		"backlog": 6,
		"todo":    6,
		"working": 6,
		"review":  6,
	}, overviewDialogStates)

	step := 0
	snaps := []OverviewSnapshot{
		{
			GeneratedAt: time.Date(2027, 1, 1, 18, 5, 0, 0, time.UTC),
			Projects: []OverviewProject{{
				ID: "p-dyn", Name: "game-slice", Current: true,
				BacklogCount: 1, TodoCount: 2, Tasks: smallTasks,
			}},
		},
		{
			GeneratedAt: time.Date(2027, 1, 1, 18, 6, 0, 0, time.UTC),
			Projects: []OverviewProject{{
				ID: "p-dyn", Name: "game-slice", Current: true,
				BacklogCount: 6, TodoCount: 6, WorkingCount: 6, ReviewCount: 6, Tasks: largeTasks,
			}},
		},
	}

	app := newOverviewTestApp(t, nil)
	app.Width, app.Height = 102, 36
	app.Columns = 5
	app.MinColumnWidth = 44
	app.Compact = true
	app.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) {
		s := snaps[step]
		step++
		return s, nil
	}
	app.HandleKey("p")
	app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)
	app.HandleKey("enter")

	boxSmall, paneSmall, ok := app.overviewDialogPane()
	testassert.True(t, ok)
	testassert.Eq(t, boxSmall.Width, 98)
	testassert.Eq(t, boxSmall.Height, 16, "minHeight(14) + 2 outer borders must equal 16")
	testassert.Len(t, paneSmall.layout(), 4)

	app.HandleKey("r")
	app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)
	boxLarge, _, ok := app.overviewDialogPane()
	testassert.True(t, ok)
	testassert.Eq(t, boxLarge.Height, 34, "refresh with many tasks must cap dialog height at terminal height - 2")

	app.Height = 14
	boxCapped, paneCapped, ok := app.overviewDialogPane()
	testassert.True(t, ok)
	testassert.Eq(t, boxCapped.Height, 12)
	layoutCapped := paneCapped.layout()
	testassert.True(t, len(layoutCapped) < 4, "capped small height must not fit all 4 columns at once")

	plain := ansi.Strip(app.View())
	testassert.True(t, strings.Contains(plain, "‹") || strings.Contains(plain, "›"), "overflowing columns must show ‹ › indicator")

	app.Overview.dialog.model.FocusState("backlog")
	plainLeft := ansi.Strip(app.View())
	testassert.Contains(t, plainLeft, "›", "starting at backlog must show › for hidden columns on the right")

	app.HandleKey("right")
	testassert.Eq(t, app.Overview.dialog.model.CurrentState(), "todo")
	app.HandleKey("right")
	testassert.Eq(t, app.Overview.dialog.model.CurrentState(), "working")
	app.HandleKey("right")
	testassert.Eq(t, app.Overview.dialog.model.CurrentState(), "review")
	plainRight := ansi.Strip(app.View())
	testassert.Contains(t, plainRight, "‹", "navigating right to review must show ‹ for hidden columns on the left")
}

func TestOverviewDialogNarrowTabStripOverflowArrowsAt70x14(t *testing.T) {
	tasks := makeStateTasks(map[string]int{
		"backlog": 6,
		"todo":    6,
		"working": 6,
		"review":  6,
	}, overviewDialogStates)
	app := openDialogWithProject(t, 70, 14, OverviewProject{
		ID:           "p-narrow-overflow",
		Name:         "narrow-proj",
		Current:      true,
		BacklogCount: 6,
		TodoCount:    6,
		WorkingCount: 6,
		ReviewCount:  6,
		Tasks:        tasks,
	})
	app.Columns = 5
	app.MinColumnWidth = 44
	app.Compact = true

	box, pane, ok := app.overviewDialogPane()
	testassert.True(t, ok)
	testassert.Eq(t, box.Width, 66)
	testassert.Eq(t, pane.Rect.Width, 64)
	testassert.True(t, pane.columnStripVisible())

	app.Overview.dialog.model.FocusState("backlog")
	_, popupBacklog := app.renderOverviewDialog(themePalette("dark"), app.Overview, app.Width, app.Height)
	plainBacklog := ansi.Strip(popupBacklog)
	testassert.Contains(t, plainBacklog, "›", "backlog focus at 70x14 must show › overflow arrow")
	testassert.NotContains(t, plainBacklog, "‹", "backlog focus at 70x14 must not show ‹ overflow arrow")

	app.HandleKey("right")
	testassert.Eq(t, app.Overview.dialog.model.CurrentState(), "todo")
	app.HandleKey("right")
	testassert.Eq(t, app.Overview.dialog.model.CurrentState(), "working")
	app.HandleKey("right")
	testassert.Eq(t, app.Overview.dialog.model.CurrentState(), "review")
	_, popupReview := app.renderOverviewDialog(themePalette("dark"), app.Overview, app.Width, app.Height)
	plainReview := ansi.Strip(popupReview)
	testassert.Contains(t, plainReview, "‹", "review focus at 70x14 must show ‹ overflow arrow")
	testassert.NotContains(t, plainReview, "›", "review focus at 70x14 must not show › overflow arrow")
}

func TestOverviewDialogEnterOnEmptyColumnOfNonEmptyProjectDoesNotSwitch(t *testing.T) {
	openCalls := 0
	newSession := &remote.Session{
		Info:      api.Project{ID: "p-beta", Name: "beta"},
		ServerURL: "http://127.0.0.1:7979",
	}
	app := openDialogWithProject(t, 102, 24, OverviewProject{
		ID:           "p-beta",
		Name:         "beta",
		LocalRoot:    "/tmp/beta",
		WorkingCount: 1,
		Tasks:        []Task{{TaskID: "w-only", Title: "Only Working Task", State: "working"}},
	}, OverviewProject{ID: "p-cur", Name: "alpha", Current: true, LocalRoot: "/tmp/alpha"})
	app.projectName = "alpha"
	app.ChangeWorkDir = func(string) error { return nil }
	app.OpenProjectSession = func(context.Context, string, string, string) (*remote.Session, []string, error) {
		openCalls++
		return newSession, nil, nil
	}

	testassert.Eq(t, app.Overview.dialog.model.CurrentState(), "working")
	app.HandleKey("right")
	testassert.Eq(t, app.Overview.dialog.model.CurrentState(), "review")
	testassert.Nil(t, app.Overview.dialog.model.SelectedTask())

	app.HandleKey("enter")
	testassert.Eq(t, openCalls, 0, "Enter on empty column of non-empty project must not call opener")
	testassert.Nil(t, app.pendingWork)
	testassert.Nil(t, app.Overview.switching)
	testassert.NotNil(t, app.Overview.dialog, "dialog must remain open when no task is selected")
	testassert.Eq(t, app.projectName, "alpha")

	app.HandleKey("left")
	testassert.Eq(t, app.Overview.dialog.model.CurrentState(), "working")
	app.HandleKey("enter")
	m := program{app: app}
	_, _ = m.Update(runSingleCmd(t, app.takePending()))
	testassert.Eq(t, openCalls, 1)
	testassert.Nil(t, app.Overview)
	testassert.Eq(t, app.projectName, "beta")
	testassert.Eq(t, app.pendingSwitchTaskID, "w-only")
}

func TestOverviewDialogFailedProjectLongErrorScrollsWithin44x8Cap(t *testing.T) {
	longErr := `Get "http://kander.example.test:7979/api/v1/projects/p-cffbb4e915abc157/tasks?cursor=eyJvZmZzZXQiOjUwMH0": dial tcp 192.0.2.10:7979: connect: connection refused`
	app := openDialogWithProject(t, 44, 8, OverviewProject{
		ID:        "p-fail-long",
		Name:      "broken",
		LocalRoot: "/tmp/broken",
		Err:       longErr,
	})

	box, popupTop := app.renderOverviewDialog(themePalette("dark"), app.Overview, app.Width, app.Height)
	testassert.Eq(t, box.Height, 6, "44x8 terminal must cap dialog height at terminal height - 2")
	plainTop := ansi.Strip(popupTop)
	testassert.Contains(t, plainTop, "Get ")
	testassert.Contains(t, plainTop, config.Text("tui.overview_dialog_failed_hint_short"))

	joinBody := func(rendered string) string {
		var b strings.Builder
		lines := strings.Split(ansi.Strip(rendered), "\n")
		for _, line := range lines[1 : len(lines)-1] {
			b.WriteString(strings.TrimSpace(strings.Trim(line, borderVertical)))
		}
		return b.String()
	}
	testassert.Contains(t, joinBody(popupTop), `Get "http://kander.example.test:7979/api/v1`)

	app.HandleKey("down")
	app.HandleKey("down")
	_, popupScrolled := app.renderOverviewDialog(themePalette("dark"), app.Overview, app.Width, app.Height)
	plainScrolled := ansi.Strip(popupScrolled)
	testassert.Contains(t, joinBody(popupScrolled), "connection refused", "scrolling failed dialog must reveal trailing connection refused")
	testassert.Contains(t, plainScrolled, config.Text("tui.overview_dialog_failed_hint_short"), "scrolling must keep bottom action hint")

	app.HandleKey("home")
	testassert.Eq(t, app.Overview.dialog.bodyScroll, 0)
	app.HandleMouse(box.X+2, box.Y+2, mouseBtn5Pressed)
	testassert.True(t, app.Overview.dialog.bodyScroll > 0, "mouse wheel must scroll failed error body")
	app.HandleKey("end")
	_, popupEnd := app.renderOverviewDialog(themePalette("dark"), app.Overview, app.Width, app.Height)
	testassert.Contains(t, joinBody(popupEnd), "connection refused")
}

func TestOverviewDialogAgentStatusServerOnlyIsolation(t *testing.T) {
	proj := OverviewProject{
		ID:           "p-remote",
		Name:         "remote-proj",
		WorkingCount: 2,
		Tasks: []Task{
			{
				TaskID: "20270101-same-id-task",
				Title:  "No Server Observation",
				State:  "working",
				Window: "herdr-core:w1",
			},
			{
				TaskID: "20270101-server-obs-task",
				Title:  "With Server Observation",
				State:  "working",
				AgentObservation: &board.ListAgent{
					Status:       "alive",
					RuntimeState: "working",
				},
			},
		},
	}

	app := openDialogWithProject(t, 102, 28, proj)
	app.agents.statuses = map[string]agentStatus{
		"20270101-same-id-task": {
			class:  agentBlocked,
			window: "herdr-core:w1",
			detail: "local-only blocked",
		},
	}

	_, pane, ok := app.overviewDialogPane()
	testassert.True(t, ok)
	_, localLeak := pane.agentStatus(proj.Tasks[0])
	testassert.False(t, localLeak, "dialog must not inherit local board agent observation for identical task ID")

	srvStatus, hasSrv := pane.agentStatus(proj.Tasks[1])
	testassert.True(t, hasSrv)
	testassert.Eq(t, srvStatus.class, agentWorking)

	plain := ansi.Strip(app.View())
	testassert.Contains(t, plain, "◐ With Server Observation")
	testassert.NotContains(t, plain, "! No Server Observation")
	testassert.NotContains(t, plain, "!1")
}

func TestOverviewDialogInitialSelectionPriority(t *testing.T) {
	cases := []struct {
		name      string
		counts    map[string]int
		wantState string
		wantID    string
	}{
		{
			name:      "working wins over all",
			counts:    map[string]int{"backlog": 2, "todo": 2, "working": 2, "review": 2},
			wantState: "working",
			wantID:    "working-0",
		},
		{
			name:      "review wins when no working",
			counts:    map[string]int{"backlog": 2, "todo": 2, "review": 2},
			wantState: "review",
			wantID:    "review-0",
		},
		{
			name:      "todo wins when no working or review",
			counts:    map[string]int{"backlog": 2, "todo": 2},
			wantState: "todo",
			wantID:    "todo-0",
		},
		{
			name:      "backlog fallback",
			counts:    map[string]int{"backlog": 2},
			wantState: "backlog",
			wantID:    "backlog-0",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tasks := makeStateTasks(tc.counts, overviewDialogStates)
			app := openDialogWithProject(t, 102, 28, OverviewProject{
				ID:    "p-init",
				Name:  "init-proj",
				Tasks: tasks,
			})
			dlg := app.Overview.dialog
			testassert.Eq(t, dlg.model.CurrentState(), tc.wantState)
			sel := dlg.model.SelectedTask()
			testassert.NotNil(t, sel)
			testassert.Eq(t, sel.TaskID, tc.wantID)
		})
	}
}

func TestOverviewDialogNavigationKeysClickWheelAndHelp(t *testing.T) {
	tasks := makeStateTasks(map[string]int{
		"backlog": 6,
		"todo":    3,
		"working": 2,
		"review":  1,
	}, overviewDialogStates)
	app := openDialogWithProject(t, 102, 24, OverviewProject{
		ID:           "p-nav",
		Name:         "nav-proj",
		BacklogCount: 6,
		TodoCount:    3,
		WorkingCount: 2,
		ReviewCount:  1,
		Tasks:        tasks,
	})
	app.Columns = 5
	app.MinColumnWidth = 44
	app.Compact = true

	dlg := app.Overview.dialog
	testassert.Eq(t, dlg.model.CurrentState(), "working")
	testassert.Eq(t, dlg.model.SelectedTask().TaskID, "working-0")

	app.HandleKey("j")
	testassert.Eq(t, dlg.model.SelectedTask().TaskID, "working-1")
	app.HandleKey("k")
	testassert.Eq(t, dlg.model.SelectedTask().TaskID, "working-0")

	app.HandleKey("tab")
	testassert.Eq(t, dlg.model.CurrentState(), "review")
	app.HandleKey("right")
	testassert.Eq(t, dlg.model.CurrentState(), "backlog", "right must cycle within the four dialog columns only")
	app.HandleKey("left")
	testassert.Eq(t, dlg.model.CurrentState(), "review")
	app.HandleKey("h")
	testassert.Eq(t, dlg.model.CurrentState(), "working")
	app.HandleKey("l")
	testassert.Eq(t, dlg.model.CurrentState(), "review")

	app.HandleKey("right")
	testassert.Eq(t, dlg.model.CurrentState(), "backlog")
	app.HandleKey("pgdn")
	testassert.True(t, dlg.model.SelectedIndexes["backlog"] > 0, "PgDn must advance selection in backlog")
	app.HandleKey("pgup")
	testassert.Eq(t, dlg.model.SelectedIndexes["backlog"], 0, "PgUp must move back to top")

	_, pane, ok := app.overviewDialogPane()
	testassert.True(t, ok)
	todoPanel := layoutPanelForState(pane.layout(), "todo")
	testassert.NotNil(t, todoPanel)

	clickX, clickY := todoPanel.X+2, todoPanel.Y+1
	app.HandleMouse(clickX, clickY, mouseBtn1Pressed)
	app.HandleMouse(clickX, clickY, mouseBtn1Released)
	testassert.Eq(t, dlg.model.CurrentState(), "todo", "click must focus clicked task column")
	testassert.Eq(t, dlg.model.SelectedTask().TaskID, "todo-0")

	app.HandleMouse(clickX, clickY, mouseBtn5Pressed)
	testassert.Eq(t, dlg.model.SelectedTask().TaskID, "todo-1", "wheel down inside dialog must scroll panel selection")
	app.HandleMouse(clickX, clickY, mouseBtn4Pressed)
	testassert.Eq(t, dlg.model.SelectedTask().TaskID, "todo-0", "wheel up inside dialog must scroll back")

	app.HandleKey("/")
	testassert.False(t, app.Searching, "board search must not activate from task dialog")
	app.HandleKey("a")
	testassert.DeepEq(t, dlg.model.States(), overviewDialogStates, "a must not add archived columns to dialog")
	app.HandleKey("m")
	testassert.Nil(t, app.TaskActions, "m must not open task actions from dialog")

	app.HandleKey("?")
	testassert.True(t, app.Help, "? must open help overlay over dialog")
	testassert.Contains(t, ansi.Strip(app.View()), config.Text("tui.key_bindings"))
	app.HandleKey("esc")
	testassert.False(t, app.Help, "key must close help overlay")
	testassert.NotNil(t, app.Overview.dialog, "closing help must return to task dialog")
}

func TestOverviewDialogRefreshSelectionPreservationAndProjectMissing(t *testing.T) {
	snaps := []OverviewSnapshot{
		{
			GeneratedAt: time.Date(2027, 1, 1, 18, 10, 0, 0, time.UTC),
			Projects: []OverviewProject{
				{
					ID: "p-track", Name: "track-proj", WorkingCount: 3, ReviewCount: 1,
					Tasks: []Task{
						{TaskID: "w-0", Title: "Work 0", State: "working"},
						{TaskID: "w-1", Title: "Work 1", State: "working"},
						{TaskID: "w-2", Title: "Work 2", State: "working"},
						{TaskID: "r-0", Title: "Review 0", State: "review"},
					},
				},
				{ID: "p-other", Name: "other-proj"},
			},
		},
		{
			GeneratedAt: time.Date(2027, 1, 1, 18, 11, 0, 0, time.UTC),
			Projects: []OverviewProject{
				{
					ID: "p-track", Name: "track-proj", WorkingCount: 3, ReviewCount: 1,
					Tasks: []Task{
						{TaskID: "w-2", Title: "Work 2", State: "working"},
						{TaskID: "w-0", Title: "Work 0", State: "working"},
						{TaskID: "w-1", Title: "Work 1", State: "working"},
						{TaskID: "r-0", Title: "Review 0", State: "review"},
					},
				},
				{ID: "p-other", Name: "other-proj"},
			},
		},
		{
			GeneratedAt: time.Date(2027, 1, 1, 18, 12, 0, 0, time.UTC),
			Projects: []OverviewProject{
				{
					ID: "p-track", Name: "track-proj", WorkingCount: 2, ReviewCount: 2,
					Tasks: []Task{
						{TaskID: "w-2", Title: "Work 2", State: "working"},
						{TaskID: "w-0", Title: "Work 0", State: "working"},
						{TaskID: "r-0", Title: "Review 0", State: "review"},
						{TaskID: "w-1", Title: "Work 1", State: "review"},
					},
				},
				{ID: "p-other", Name: "other-proj"},
			},
		},
		{
			GeneratedAt: time.Date(2027, 1, 1, 18, 13, 0, 0, time.UTC),
			Projects: []OverviewProject{
				{
					ID: "p-track", Name: "track-proj", WorkingCount: 2, ReviewCount: 1,
					Tasks: []Task{
						{TaskID: "w-2", Title: "Work 2", State: "working"},
						{TaskID: "w-0", Title: "Work 0", State: "working"},
						{TaskID: "r-0", Title: "Review 0", State: "review"},
					},
				},
				{ID: "p-other", Name: "other-proj"},
			},
		},
		{
			GeneratedAt: time.Date(2027, 1, 1, 18, 14, 0, 0, time.UTC),
			Projects: []OverviewProject{
				{ID: "p-other", Name: "other-proj"},
			},
		},
	}

	step := 0
	app := newOverviewTestApp(t, nil)
	app.Width, app.Height = 102, 24
	app.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) {
		s := snaps[step]
		step++
		return s, nil
	}
	app.HandleKey("p")
	app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)
	app.HandleKey("enter")
	app.HandleKey("j")
	testassert.Eq(t, app.Overview.dialog.model.SelectedTask().TaskID, "w-1")

	app.HandleKey("r")
	app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)
	testassert.Eq(t, app.Overview.dialog.model.CurrentState(), "working")
	testassert.Eq(t, app.Overview.dialog.model.SelectedTask().TaskID, "w-1", "refresh must preserve selected task by ID after reorder")

	app.HandleKey("r")
	app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)
	testassert.Eq(t, app.Overview.dialog.model.CurrentState(), "review", "selection must follow task when it changes state")
	testassert.Eq(t, app.Overview.dialog.model.SelectedTask().TaskID, "w-1")

	app.HandleKey("r")
	app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)
	testassert.Eq(t, app.Overview.dialog.model.CurrentState(), "review", "task leaving 4 states must keep column")
	testassert.Eq(t, app.Overview.dialog.model.SelectedTask().TaskID, "r-0", "task leaving 4 states must select same/clamped position in same column")

	app.HandleKey("r")
	app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)
	testassert.NotNil(t, app.Overview, "project disappearing must remain on project cards")
	testassert.Nil(t, app.Overview.dialog, "project disappearing must close dialog")
	testassert.Contains(t, ansi.Strip(app.View()), config.Text("tui.overview_dialog_project_missing", "track-proj"))
}

func TestOverviewDialogEnterCurrentProjectFocusesTaskAndClearsFilterIfHidden(t *testing.T) {
	boardTasks := []Task{
		{TaskID: "b-0", Title: "Alpha Backlog", State: "backlog"},
		{TaskID: "w-0", Title: "Beta Working", State: "working"},
		{TaskID: "r-0", Title: "Alpha Review", State: "review"},
	}

	t.Run("keeps matching filter and focuses selected task without reopening session", func(t *testing.T) {
		app := openDialogWithProject(t, 102, 24, OverviewProject{
			ID: "p-cur", Name: "alpha", Current: true, Tasks: boardTasks,
		})
		app.Model.SetBoard(BoardPayload{Tasks: boardTasks})
		app.Model.Query = "Alpha"
		app.Model.Normalize()
		openCalls := 0
		app.OpenProjectSession = func(context.Context, string, string, string) (*remote.Session, []string, error) {
			openCalls++
			return nil, nil, nil
		}

		app.HandleKey("right")
		testassert.Eq(t, app.Overview.dialog.model.SelectedTask().TaskID, "r-0")
		app.HandleKey("enter")

		testassert.Nil(t, app.Overview)
		testassert.Eq(t, openCalls, 0)
		testassert.Eq(t, app.Model.Query, "Alpha", "filter that does not hide selected task must remain intact")
		testassert.Eq(t, app.Model.CurrentState(), "review")
		testassert.Eq(t, app.Model.SelectedTask().TaskID, "r-0")
	})

	t.Run("clears filter when it would hide selected task", func(t *testing.T) {
		app := openDialogWithProject(t, 102, 24, OverviewProject{
			ID: "p-cur", Name: "alpha", Current: true, Tasks: boardTasks,
		})
		app.Model.SetBoard(BoardPayload{Tasks: boardTasks})
		app.Model.Query = "Alpha"
		app.Model.Normalize()

		testassert.Eq(t, app.Overview.dialog.model.SelectedTask().TaskID, "w-0")
		app.HandleKey("enter")

		testassert.Nil(t, app.Overview)
		testassert.Eq(t, app.Model.Query, "", "filter hiding selected task must be cleared")
		testassert.Eq(t, app.Model.CurrentState(), "working")
		testassert.Eq(t, app.Model.SelectedTask().TaskID, "w-0")
	})
}

func TestOverviewDialogSwitchPositionsTaskOnFirstSuccessfulBoardRead(t *testing.T) {
	newSession := &remote.Session{
		Info:      api.Project{ID: "p-beta", Name: "beta"},
		ServerURL: "http://127.0.0.1:7979",
	}

	t.Run("ignores stale session read, survives failed read, and follows state change", func(t *testing.T) {
		app := openDialogWithProject(t, 102, 24, OverviewProject{
			ID: "p-beta", Name: "beta", LocalRoot: "/tmp/beta", WorkingCount: 1,
			Tasks: []Task{
				{TaskID: "b-0", Title: "Backlog", State: "backlog"},
				{TaskID: "target-task", Title: "Target Task", State: "working"},
			},
		}, OverviewProject{ID: "p-cur", Name: "alpha", Current: true, LocalRoot: "/tmp/alpha"})
		app.ChangeWorkDir = func(string) error { return nil }
		app.OpenProjectSession = func(context.Context, string, string, string) (*remote.Session, []string, error) {
			return newSession, nil, nil
		}

		oldGen := app.boardSessionGen
		app.HandleKey("enter")
		m := program{app: app}
		_, _ = m.Update(runSingleCmd(t, app.takePending()))

		testassert.Nil(t, app.Overview)
		testassert.Eq(t, app.pendingSwitchTaskID, "target-task")
		testassert.True(t, app.boardSessionGen > oldGen)
		testassert.True(t, app.boardInFlightSeq != 0, "switch must schedule an initial board read")

		staleSeq := app.boardInFlightSeq
		app.applyBoardRead(boardReadResult{
			seq:        staleSeq,
			sessionGen: oldGen,
			payload:    BoardPayload{Tasks: []Task{{TaskID: "old-task", Title: "Old", State: "backlog"}}},
		})
		testassert.Eq(t, app.pendingSwitchTaskID, "target-task", "stale session board read must be ignored and keep pending target")
		testassert.Eq(t, app.boardInFlightSeq, staleSeq, "stale session board read must not clear current in-flight seq")

		app.applyBoardRead(boardReadResult{
			seq:        staleSeq,
			sessionGen: app.boardSessionGen,
			err:        context.DeadlineExceeded,
		})
		testassert.Eq(t, app.pendingSwitchTaskID, "target-task", "failed board read must keep pending target for retry")

		app.GetBoardCtx = func(context.Context) (BoardPayload, error) {
			return BoardPayload{Tasks: []Task{
				{TaskID: "b-0", Title: "Backlog", State: "backlog"},
				{TaskID: "target-task", Title: "Target Task", State: "review"},
			}}, nil
		}
		app.requestBoardRefresh(true)
		app.applyWork(runSingleCmd(t, app.takeBoardRead()).(workMsg).payload)

		testassert.Eq(t, app.pendingSwitchTaskID, "", "first successful read must clear pending target")
		testassert.Eq(t, app.Model.CurrentState(), "review", "must find target task after state change")
		testassert.Eq(t, app.Model.SelectedTask().TaskID, "target-task")
	})

	t.Run("missing target task uses default focus without error", func(t *testing.T) {
		app := openDialogWithProject(t, 102, 24, OverviewProject{
			ID: "p-beta", Name: "beta", LocalRoot: "/tmp/beta", WorkingCount: 1,
			Tasks: []Task{{TaskID: "gone-task", Title: "Gone", State: "working"}},
		}, OverviewProject{ID: "p-cur", Name: "alpha", Current: true, LocalRoot: "/tmp/alpha"})
		app.ChangeWorkDir = func(string) error { return nil }
		app.OpenProjectSession = func(context.Context, string, string, string) (*remote.Session, []string, error) {
			return newSession, nil, nil
		}

		app.HandleKey("enter")
		m := program{app: app}
		_, _ = m.Update(runSingleCmd(t, app.takePending()))

		app.applyBoardRead(boardReadResult{
			seq:        app.boardInFlightSeq,
			sessionGen: app.boardSessionGen,
			payload:    BoardPayload{Tasks: []Task{{TaskID: "other-0", Title: "Other", State: "backlog"}}},
		})

		testassert.Eq(t, app.pendingSwitchTaskID, "")
		testassert.Eq(t, app.Model.RefreshError, "")
		testassert.Eq(t, app.Model.CurrentState(), "backlog")
		testassert.Eq(t, app.Model.SelectedTask().TaskID, "other-0")
	})
}

func TestOverviewDialogEmptyAndFailedProjectViews(t *testing.T) {
	t.Run("empty unregistered and current projects", func(t *testing.T) {
		app := openDialogWithProject(t, 102, 24, OverviewProject{
			ID: "p-empty", Name: "x2bsky", Current: false, LocalRoot: "",
		})
		plain := ansi.Strip(app.View())
		testassert.Contains(t, plain, config.Text("tui.overview_dialog_title", "x2bsky"))
		testassert.Contains(t, plain, config.Text("tui.overview_dialog_empty"))
		testassert.Contains(t, plain, config.Text("tui.overview_dialog_empty_hint"))

		app.HandleKey("enter")
		testassert.NotNil(t, app.Overview.dialog)
		testassert.Contains(t, ansi.Strip(app.View()), config.Text("tui.overview_switch_unregistered", "x2bsky"))

		appCur := openDialogWithProject(t, 102, 24, OverviewProject{
			ID: "p-cur-empty", Name: "cur-empty", Current: true,
		})
		appCur.HandleKey("enter")
		testassert.Nil(t, appCur.Overview, "Enter on empty current project dialog must close to board")
	})

	t.Run("failed project shows full error, retries with r, and Enter opens registered project", func(t *testing.T) {
		fullErr := "database busy while reading project snapshot for retry verification"
		step := 0
		snaps := []OverviewSnapshot{
			{
				GeneratedAt: time.Date(2027, 1, 1, 18, 20, 0, 0, time.UTC),
				FailedCount: 1,
				Projects: []OverviewProject{{
					ID: "p-fail", Name: "broken-proj", LocalRoot: "/tmp/broken", Err: fullErr,
				}},
			},
			{
				GeneratedAt:  time.Date(2027, 1, 1, 18, 21, 0, 0, time.UTC),
				WorkingCount: 1,
				Projects: []OverviewProject{{
					ID: "p-fail", Name: "broken-proj", LocalRoot: "/tmp/broken", WorkingCount: 1,
					Tasks: []Task{{TaskID: "rec-1", Title: "Recovered Task", State: "working"}},
				}},
			},
		}

		app := newOverviewTestApp(t, nil)
		app.Width, app.Height = 102, 24
		app.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) {
			s := snaps[step]
			step++
			return s, nil
		}
		app.HandleKey("p")
		app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)
		app.HandleKey("enter")

		box, popup := app.renderOverviewDialog(themePalette("dark"), app.Overview, app.Width, app.Height)
		testassert.True(t, box.Height >= 4, "wrapped error must expand dialog height")
		popupPlain := ansi.Strip(popup)
		var bodyJoined strings.Builder
		popupLines := strings.Split(popupPlain, "\n")
		for _, line := range popupLines[1 : len(popupLines)-1] {
			trimmed := strings.TrimSpace(strings.Trim(line, borderVertical))
			bodyJoined.WriteString(trimmed)
		}
		testassert.Contains(t, bodyJoined.String(), fullErr, "failed project dialog must display full error without truncation")
		testassert.Contains(t, popupPlain, config.Text("tui.overview_dialog_failed_hint"))

		app.HandleKey("r")
		app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)
		testassert.Contains(t, ansi.Strip(app.View()), "Recovered Task", "r must retry and populate dialog tasks on recovery")
		testassert.Eq(t, app.Overview.dialog.model.SelectedTask().TaskID, "rec-1")
	})
}

func TestOverviewDialogEscPOutsideClickAndAutoRestartIdle(t *testing.T) {
	projA := OverviewProject{ID: "p-a", Name: "alpha", Current: true, LocalRoot: "/tmp/a"}
	projB := OverviewProject{
		ID: "p-b", Name: "beta", LocalRoot: "/tmp/b", WorkingCount: 1,
		Tasks: []Task{{TaskID: "b-1", Title: "Beta 1", State: "working"}},
	}

	app := openDialogWithProject(t, 102, 24, projB, projA)
	testassert.Eq(t, app.Overview.selectedID, "p-b")
	app.lastInputAt = app.Now().Add(-10 * time.Second)
	testassert.False(t, app.isAutoRestartIdle(), "isAutoRestartIdle must be false while task dialog is open")

	app.HandleKey("esc")
	testassert.NotNil(t, app.Overview, "Esc from idle dialog must return to project cards")
	testassert.Nil(t, app.Overview.dialog)
	testassert.Eq(t, app.Overview.selectedID, "p-b", "selected project card must stay unchanged after closing dialog")
	testassert.True(t, app.isAutoRestartIdle(), "isAutoRestartIdle must become true once dialog closes")

	app.HandleKey("enter")
	testassert.NotNil(t, app.Overview.dialog)
	app.HandleKey("p")
	testassert.NotNil(t, app.Overview)
	testassert.Nil(t, app.Overview.dialog, "p from idle dialog must close dialog and stay on project cards")

	app.HandleKey("enter")
	box, _, ok := app.overviewDialogPane()
	testassert.True(t, ok)
	outX, outY := 0, 0
	if box.contains(outX, outY) {
		outX = box.X - 1
	}
	app.HandleMouse(outX, outY, mouseBtn1Pressed)
	app.HandleMouse(outX, outY, mouseBtn1Released)
	testassert.NotNil(t, app.Overview)
	testassert.Nil(t, app.Overview.dialog, "clicking outside idle dialog must close dialog")
	testassert.Eq(t, app.Overview.selectedID, "p-b")

	started := make(chan struct{})
	app.OpenProjectSession = func(ctx context.Context, root, expectedID, _ string) (*remote.Session, []string, error) {
		close(started)
		<-ctx.Done()
		return &remote.Session{Info: api.Project{ID: expectedID, Name: "beta"}}, nil, nil
	}
	app.HandleKey("enter")
	app.HandleKey("enter")
	cmd := app.takePending()
	late := make(chan tea.Msg, 1)
	go func() { late <- cmd() }()
	<-started

	app.HandleMouse(outX, outY, mouseBtn1Pressed)
	app.HandleMouse(outX, outY, mouseBtn1Released)
	testassert.NotNil(t, app.Overview.dialog, "clicking outside while switching must not close dialog")
	testassert.NotNil(t, app.Overview.switching)

	app.HandleKey("p")
	testassert.NotNil(t, app.Overview.dialog, "p while switching must cancel switch and stay in dialog")
	testassert.Nil(t, app.Overview.switching)

	m := program{app: app}
	_, _ = m.Update(<-late)
	testassert.NotNil(t, app.Overview.dialog, "late switch result after cancel must be discarded")
}

func TestOverviewDialogFiveLocalesAndHelpCopy(t *testing.T) {
	keys := []string{
		"tui.overview_help_switch",
		"tui.overview_footer_hint",
		"tui.overview_footer_hint_short",
		"tui.overview_footer_hint_min",
		"tui.overview_dialog_title",
		"tui.overview_dialog_hint",
		"tui.overview_dialog_hint_short",
		"tui.overview_dialog_empty",
		"tui.overview_dialog_empty_hint",
		"tui.overview_dialog_empty_hint_short",
		"tui.overview_dialog_failed",
		"tui.overview_dialog_failed_hint",
		"tui.overview_dialog_failed_hint_short",
		"tui.overview_dialog_project_missing",
	}

	for _, lang := range []string{"en", "cn", "tw", "ja", "ko"} {
		preserveLanguageSelection(t)
		config.BindConfigLanguage(&config.Config{Language: lang})
		for _, key := range keys {
			val := config.Text(key, "demo")
			testassert.True(t, strings.TrimSpace(val) != "" && val != key, "lang=%s missing key %s", lang, key)
		}
		app := newOverviewTestApp(t, nil)
		config.BindConfigLanguage(&config.Config{Language: lang})
		app.Context = tuiPageContext()
		groups := app.boardHelpGroups()
		idx := slices.IndexFunc(groups, func(g helpGroup) bool {
			return g.Title == config.Text("tui.overview_help_title")
		})
		testassert.True(t, idx >= 0)
		testassert.True(t, slices.ContainsFunc(groups[idx].Entries, func(e helpEntry) bool {
			return e.Keys == "Enter" && e.Desc == config.Text("tui.overview_help_switch")
		}), "lang=%s overview help must list Enter task dialog action", lang)
	}
}
