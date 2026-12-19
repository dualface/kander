package tui

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func openOverviewWithSnapshot(t *testing.T, width, height int, snap OverviewSnapshot) *App {
	t.Helper()
	app := newOverviewTestApp(t, nil)
	app.Width, app.Height = width, height
	app.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) { return snap, nil }
	app.HandleKey("p")
	app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)
	return app
}

func TestOverviewProjectPanelsRenderingAndMarkers(t *testing.T) {
	snap := OverviewSnapshot{
		GeneratedAt:  time.Date(2026, 12, 19, 15, 0, 0, 0, time.UTC),
		WorkingCount: 1,
		ReviewCount:  1,
		FailedCount:  1,
		Projects: []OverviewProject{
			{
				ID:           "p-active",
				Name:         "\x1b[31malpha\r\nproj\x1b[0m",
				Current:      true,
				WorkingCount: 1,
				ReviewCount:  1,
				Tasks: []OverviewTask{
					{ProjectID: "p-active", TaskID: "t1", Title: "First task", State: "working", Owner: "agy-1"},
					{ProjectID: "p-active", TaskID: "t2", Title: "Second task", State: "review", Owner: "codex"},
				},
			},
			{
				ID:   "p-failed",
				Name: "broken-proj",
				Err:  "\x1b[33mnot_ready:\nopening\x1b[0m",
			},
			{
				ID:   "p-idle",
				Name: "idle-proj",
			},
		},
	}

	app := openOverviewWithSnapshot(t, 80, 24, snap)
	plain := ansi.Strip(app.View())
	lines := strings.Split(plain, "\n")

	var topBorders []string
	var bottomBorders []string
	for _, line := range lines {
		if strings.HasPrefix(line, borderTopLeft) {
			topBorders = append(topBorders, line)
		}
		if strings.HasPrefix(line, borderBottomLeft) {
			bottomBorders = append(bottomBorders, line)
		}
	}
	testassert.Eq(t, len(topBorders), 3, "expected 3 independent project box top borders")
	testassert.Eq(t, len(bottomBorders), 3, "expected 3 independent project box bottom borders")

	testassert.Contains(t, topBorders[0], overviewCurrentMarker+" alpha proj")
	testassert.Contains(t, topBorders[0], " 2 ")
	testassert.Contains(t, topBorders[1], "broken-proj")
	testassert.Contains(t, topBorders[1], " ! ")
	testassert.NotContains(t, topBorders[1], overviewCurrentMarker)
	testassert.Contains(t, topBorders[2], "idle-proj")
	testassert.Contains(t, topBorders[2], " 0 ")
	testassert.NotContains(t, topBorders[2], overviewCurrentMarker)

	testassert.Contains(t, plain, "First task")
	testassert.Contains(t, plain, "Second task")
	testassert.Contains(t, plain, config.Text("tui.overview_project_failed"))
	testassert.Contains(t, plain, "not_ready: opening")
	testassert.Contains(t, plain, config.Text("tui.overview_project_no_tasks"))
}

func TestOverviewFocusedVsUnfocusedBorderStyles(t *testing.T) {
	prevProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(prevProfile) })

	snap := OverviewSnapshot{
		GeneratedAt:  time.Date(2026, 12, 19, 15, 5, 0, 0, time.UTC),
		WorkingCount: 2,
		Projects: []OverviewProject{
			{
				ID:           "p-one",
				Name:         "proj-one",
				WorkingCount: 1,
				Tasks:        []OverviewTask{{ProjectID: "p-one", TaskID: "t1", Title: "One", State: "working"}},
			},
			{
				ID:           "p-two",
				Name:         "proj-two",
				WorkingCount: 1,
				Tasks:        []OverviewTask{{ProjectID: "p-two", TaskID: "t2", Title: "Two", State: "working"}},
			},
		},
	}

	for _, theme := range []string{"dark", "light", "slate-dark", "slate-light"} {
		app := openOverviewWithSnapshot(t, 60, 20, snap)
		app.Theme = theme
		p := themePalette(theme)
		expectedFocusedBottom := app.panelBottom(p, "working", 60, true)
		expectedUnfocusedBottom := app.panelBottom(p, "working", 60, false)
		testassert.True(t, expectedFocusedBottom != expectedUnfocusedBottom, "theme=%s focused and unfocused borders must differ", theme)

		lines := strings.Split(app.View(), "\n")
		firstBottom := lines[overviewBodyTop+2]
		secondBottom := lines[overviewBodyTop+5]
		testassert.Eq(t, firstBottom, expectedFocusedBottom, "theme=%s first selected box must use focused border", theme)
		testassert.Eq(t, secondBottom, expectedUnfocusedBottom, "theme=%s second unselected box must use unfocused border", theme)

		app.HandleKey("j")
		linesAfter := strings.Split(app.View(), "\n")
		testassert.Eq(t, linesAfter[overviewBodyTop+2], expectedUnfocusedBottom, "theme=%s first box must become unfocused", theme)
		testassert.Eq(t, linesAfter[overviewBodyTop+5], expectedFocusedBottom, "theme=%s second box must become focused", theme)
	}
}

func TestOverviewInitialSelectionAndKeyNavigationNoWrap(t *testing.T) {
	snapWithCurrent := OverviewSnapshot{
		GeneratedAt: time.Date(2026, 12, 19, 15, 10, 0, 0, time.UTC),
		Projects: []OverviewProject{
			{ID: "p1", Name: "first"},
			{ID: "p2", Name: "second", Current: true},
			{ID: "p3", Name: "third"},
		},
	}
	app := openOverviewWithSnapshot(t, 80, 20, snapWithCurrent)
	sel, ok := app.overviewSelectedProject()
	testassert.True(t, ok)
	testassert.Eq(t, sel.ID, "p2", "initial selection must pick Current project")

	app.HandleKey("j")
	sel, _ = app.overviewSelectedProject()
	testassert.Eq(t, sel.ID, "p3")
	app.HandleKey("down")
	sel, _ = app.overviewSelectedProject()
	testassert.Eq(t, sel.ID, "p3", "must clamp at last project without wrapping")
	app.HandleKey("tab")
	sel, _ = app.overviewSelectedProject()
	testassert.Eq(t, sel.ID, "p3", "tab must not wrap past last project")

	app.HandleKey("k")
	sel, _ = app.overviewSelectedProject()
	testassert.Eq(t, sel.ID, "p2")
	app.HandleKey("up")
	sel, _ = app.overviewSelectedProject()
	testassert.Eq(t, sel.ID, "p1")
	app.HandleKey("shift-tab")
	sel, _ = app.overviewSelectedProject()
	testassert.Eq(t, sel.ID, "p1", "shift-tab must not wrap before first project")

	app.HandleKey("tab")
	sel, _ = app.overviewSelectedProject()
	testassert.Eq(t, sel.ID, "p2")
	app.HandleKey("shift-tab")
	sel, _ = app.overviewSelectedProject()
	testassert.Eq(t, sel.ID, "p1")

	snapNoCurrent := OverviewSnapshot{
		GeneratedAt: time.Date(2026, 12, 19, 15, 10, 0, 0, time.UTC),
		Projects: []OverviewProject{
			{ID: "p1", Name: "first"},
			{ID: "p2", Name: "second"},
		},
	}
	appNoCur := openOverviewWithSnapshot(t, 80, 20, snapNoCurrent)
	sel, ok = appNoCur.overviewSelectedProject()
	testassert.True(t, ok)
	testassert.Eq(t, sel.ID, "p1", "initial selection without Current must pick first project")
}

func TestOverviewEnsureSelectedVisibleIncludingTallBox(t *testing.T) {
	tallTasks := make([]OverviewTask, 10)
	for i := range tallTasks {
		tallTasks[i] = OverviewTask{ProjectID: "p-tall", TaskID: "t-" + itoa(i), Title: "Tall " + itoa(i), State: "working"}
	}
	snap := OverviewSnapshot{
		GeneratedAt:  time.Date(2026, 12, 19, 15, 15, 0, 0, time.UTC),
		WorkingCount: 10,
		Projects: []OverviewProject{
			{ID: "p-top", Name: "top-proj"},
			{ID: "p-tall", Name: "tall-proj", WorkingCount: 10, Tasks: tallTasks},
			{ID: "p-bottom", Name: "bottom-proj"},
		},
	}

	app := openOverviewWithSnapshot(t, 80, 10, snap)
	layout := buildOverviewLayout(snap)
	bodyH := app.overviewBodyHeight()
	testassert.Eq(t, bodyH, 6)
	testassert.True(t, layout.boxes[1].height > bodyH, "tall box must exceed viewport height")

	app.HandleKey("j")
	testassert.Eq(t, app.Overview.selected, 1)
	testassert.Eq(t, app.Overview.scroll, layout.boxes[1].start, "tall box must align its title line to top of viewport")
	testassert.Contains(t, strings.Split(ansi.Strip(app.View()), "\n")[overviewBodyTop], "tall-proj")

	app.HandleKey("j")
	testassert.Eq(t, app.Overview.selected, 2)
	box2 := layout.boxes[2]
	testassert.True(t, box2.start >= app.Overview.scroll && box2.start < app.Overview.scroll+bodyH, "bottom box title must be visible")

	app.HandleKey("k")
	testassert.Eq(t, app.Overview.selected, 1)
	testassert.Eq(t, app.Overview.scroll, layout.boxes[1].start, "returning to tall box must keep its title line visible")
}

func TestOverviewScrollPageHomeEndAndWheelSelectionRules(t *testing.T) {
	projects := make([]OverviewProject, 8)
	for i := range projects {
		projects[i] = OverviewProject{ID: "p-" + itoa(i), Name: "proj-" + itoa(i)}
	}
	snap := OverviewSnapshot{
		GeneratedAt: time.Date(2026, 12, 19, 15, 20, 0, 0, time.UTC),
		Projects:    projects,
	}

	app := openOverviewWithSnapshot(t, 80, 10, snap)
	layout := buildOverviewLayout(snap)
	bodyH := app.overviewBodyHeight()
	testassert.Eq(t, bodyH, 6)

	app.HandleKey("j")
	testassert.Eq(t, app.Overview.selected, 1)
	app.HandleMouse(10, overviewBodyTop, mouseBtn5Pressed)
	testassert.Eq(t, app.Overview.scroll, 3)
	testassert.Eq(t, app.Overview.selected, 1, "selected box still visible after wheel down must keep selection")

	app.HandleMouse(10, overviewBodyTop, mouseBtn5Pressed)
	testassert.Eq(t, app.Overview.scroll, 6)
	testassert.Eq(t, app.Overview.selected, 2, "when scrolled completely out downward, must select first visible box")

	app.HandleKey("pgdn")
	viewTop := app.Overview.scroll
	viewBottom := viewTop + bodyH - 1
	selBox := layout.boxes[app.Overview.selected]
	testassert.True(t, selBox.end() >= viewTop && selBox.start <= viewBottom, "PgDn selection must be visible")

	app.HandleKey("end")
	testassert.Eq(t, app.Overview.selected, 7, "End must select last project")
	testassert.Eq(t, app.Overview.scroll, layout.totalRows-bodyH, "End must scroll to bottom")

	app.HandleKey("k")
	testassert.Eq(t, app.Overview.selected, 6)
	app.HandleMouse(10, overviewBodyTop, mouseBtn4Pressed)
	testassert.Eq(t, app.Overview.scroll, 15)
	testassert.Eq(t, app.Overview.selected, 6, "wheel up keeping selected box visible must not change selection")

	app.HandleKey("end")
	testassert.Eq(t, app.Overview.selected, 7)
	app.HandleMouse(10, overviewBodyTop, mouseBtn4Pressed)
	testassert.Eq(t, app.Overview.scroll, 15)
	testassert.Eq(t, app.Overview.selected, 6, "wheel up scrolling selected box completely out must select last visible box")

	app.HandleKey("ctrl-b")
	upTop := app.Overview.scroll
	upBottom := upTop + bodyH - 1
	expectedLast := -1
	for i := len(layout.boxes) - 1; i >= 0; i-- {
		if layout.boxes[i].end() >= upTop && layout.boxes[i].start <= upBottom {
			expectedLast = i
			break
		}
	}
	testassert.Eq(t, app.Overview.selected, expectedLast, "Ctrl+B scrolling completely out upward must select last visible box")

	app.HandleKey("home")
	testassert.Eq(t, app.Overview.scroll, 0, "Home must scroll to top")
	testassert.Eq(t, app.Overview.selected, 0, "Home must select first project")
	app.HandleKey("ctrl-f")
	testassert.Eq(t, app.Overview.selected, 1, "Ctrl+F scrolling box 0 completely out downward must select first visible box")
}

func TestOverviewMouseClickSelectAndDragCancel(t *testing.T) {
	snap := OverviewSnapshot{
		GeneratedAt: time.Date(2026, 12, 19, 15, 25, 0, 0, time.UTC),
		Projects: []OverviewProject{
			{ID: "p0", Name: "zero"},
			{ID: "p1", Name: "one"},
			{ID: "p2", Name: "two"},
		},
	}
	app := openOverviewWithSnapshot(t, 80, 20, snap)
	testassert.Eq(t, app.Overview.selected, 0)

	app.HandleMouse(10, overviewBodyTop+3, mouseBtn1Pressed)
	app.HandleMouse(10, overviewBodyTop+3, mouseBtn1Released)
	testassert.Eq(t, app.Overview.selected, 1, "press and release on second box top border must select it")

	app.HandleMouse(12, overviewBodyTop+8, mouseBtn1Pressed)
	app.HandleMouse(12, overviewBodyTop+8, mouseBtn1Released)
	testassert.Eq(t, app.Overview.selected, 2, "press and release on third box bottom border must select it")

	app.HandleMouse(5, overviewBodyTop, mouseBtn1Pressed)
	app.HandleMouse(6, overviewBodyTop, mouseBtn1Released)
	testassert.Eq(t, app.Overview.selected, 2, "drag release at different position must not change selection")

	app.HandleMouse(5, overviewBodyTop-1, mouseBtn1Pressed)
	app.HandleMouse(5, overviewBodyTop-1, mouseBtn1Released)
	testassert.Eq(t, app.Overview.selected, 2, "click outside box area must not change selection")
}

func TestOverviewRefreshRestoresSelectionByIDAndFallbackIndex(t *testing.T) {
	step := 0
	snaps := []OverviewSnapshot{
		{
			GeneratedAt: time.Date(2026, 12, 19, 15, 30, 0, 0, time.UTC),
			Projects: []OverviewProject{
				{ID: "p1", Name: "alpha"},
				{ID: "p2", Name: "beta"},
				{ID: "p3", Name: "gamma"},
			},
		},
		{
			GeneratedAt: time.Date(2026, 12, 19, 15, 31, 0, 0, time.UTC),
			Projects: []OverviewProject{
				{ID: "p3", Name: "gamma"},
				{ID: "p1", Name: "alpha"},
				{ID: "p2", Name: "beta"},
			},
		},
		{
			GeneratedAt: time.Date(2026, 12, 19, 15, 32, 0, 0, time.UTC),
			Projects: []OverviewProject{
				{ID: "p3", Name: "gamma"},
				{ID: "p1", Name: "alpha"},
			},
		},
		{
			GeneratedAt: time.Date(2026, 12, 19, 15, 33, 0, 0, time.UTC),
			Projects:    nil,
		},
	}

	app := newOverviewTestApp(t, nil)
	app.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) {
		s := snaps[step]
		step++
		return s, nil
	}
	app.HandleKey("p")
	app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)
	app.HandleKey("j")
	sel, ok := app.overviewSelectedProject()
	testassert.True(t, ok)
	testassert.Eq(t, sel.ID, "p2")

	app.HandleKey("r")
	app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)
	sel, ok = app.overviewSelectedProject()
	testassert.True(t, ok)
	testassert.Eq(t, sel.ID, "p2", "refresh must keep selected project by ID even after reordering")
	testassert.Eq(t, app.Overview.selected, 2)

	app.HandleKey("r")
	app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)
	sel, ok = app.overviewSelectedProject()
	testassert.True(t, ok)
	testassert.Eq(t, app.Overview.selected, 1, "missing selected project must clamp previous index to last item")
	testassert.Eq(t, sel.ID, "p1")

	app.HandleKey("r")
	app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)
	_, ok = app.overviewSelectedProject()
	testassert.False(t, ok, "empty project list must clear selection")
	testassert.Eq(t, app.Overview.selected, -1)
}

func TestOverviewRefreshShortViewportBringsReorderedAndFallbackSelectionIntoView(t *testing.T) {
	step := 0
	snaps := []OverviewSnapshot{
		{
			GeneratedAt:  time.Date(2026, 12, 19, 16, 0, 0, 0, time.UTC),
			WorkingCount: 4,
			Projects: []OverviewProject{
				{
					ID:           "p-moving",
					Name:         "moving-proj",
					WorkingCount: 1,
					Tasks:        []OverviewTask{{ProjectID: "p-moving", TaskID: "t0", Title: "Last task", State: "working"}},
				},
				{
					ID:           "p-b1",
					Name:         "busy-one",
					WorkingCount: 2,
					Tasks: []OverviewTask{
						{ProjectID: "p-b1", TaskID: "t1", Title: "Busy 1", State: "working"},
						{ProjectID: "p-b1", TaskID: "t2", Title: "Busy 2", State: "working"},
					},
				},
				{
					ID:           "p-b2",
					Name:         "busy-two",
					WorkingCount: 1,
					Tasks:        []OverviewTask{{ProjectID: "p-b2", TaskID: "t3", Title: "Busy 3", State: "working"}},
				},
				{ID: "p-idle-a", Name: "idle-a"},
				{ID: "p-idle-b", Name: "idle-b"},
			},
		},
		{
			GeneratedAt:  time.Date(2026, 12, 19, 16, 1, 0, 0, time.UTC),
			WorkingCount: 3,
			Projects: []OverviewProject{
				{
					ID:           "p-b1",
					Name:         "busy-one",
					WorkingCount: 2,
					Tasks: []OverviewTask{
						{ProjectID: "p-b1", TaskID: "t1", Title: "Busy 1", State: "working"},
						{ProjectID: "p-b1", TaskID: "t2", Title: "Busy 2", State: "working"},
					},
				},
				{
					ID:           "p-b2",
					Name:         "busy-two",
					WorkingCount: 1,
					Tasks:        []OverviewTask{{ProjectID: "p-b2", TaskID: "t3", Title: "Busy 3", State: "working"}},
				},
				{ID: "p-idle-a", Name: "idle-a"},
				{ID: "p-idle-b", Name: "idle-b"},
				{ID: "p-moving", Name: "moving-proj"},
			},
		},
		{
			GeneratedAt:  time.Date(2026, 12, 19, 16, 2, 0, 0, time.UTC),
			WorkingCount: 6,
			Projects: []OverviewProject{
				{
					ID:           "p-b1",
					Name:         "busy-one",
					WorkingCount: 4,
					Tasks: []OverviewTask{
						{ProjectID: "p-b1", TaskID: "t1", Title: "Busy 1", State: "working"},
						{ProjectID: "p-b1", TaskID: "t2", Title: "Busy 2", State: "working"},
						{ProjectID: "p-b1", TaskID: "t3", Title: "Busy 3", State: "working"},
						{ProjectID: "p-b1", TaskID: "t4", Title: "Busy 4", State: "working"},
					},
				},
				{
					ID:           "p-b2",
					Name:         "busy-two",
					WorkingCount: 2,
					Tasks: []OverviewTask{
						{ProjectID: "p-b2", TaskID: "t5", Title: "Busy 5", State: "working"},
						{ProjectID: "p-b2", TaskID: "t6", Title: "Busy 6", State: "working"},
					},
				},
				{ID: "p-idle-a", Name: "idle-a"},
				{ID: "p-idle-b", Name: "idle-b"},
			},
		},
	}

	app := newOverviewTestApp(t, nil)
	app.Width, app.Height = 80, 10
	app.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) {
		s := snaps[step]
		step++
		return s, nil
	}

	app.HandleKey("p")
	app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)
	bodyH := app.overviewBodyHeight()
	testassert.Eq(t, bodyH, 6)
	testassert.Eq(t, app.Overview.selected, 0)
	testassert.Eq(t, app.Overview.scroll, 0)

	app.HandleKey("r")
	app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)
	sel, ok := app.overviewSelectedProject()
	testassert.True(t, ok)
	testassert.Eq(t, sel.ID, "p-moving", "same project must stay selected by ID after moving to idle bucket")
	testassert.Eq(t, app.Overview.selected, 4)
	layout1 := buildOverviewLayout(snaps[1])
	box1 := layout1.boxes[4]
	testassert.True(t, box1.start >= app.Overview.scroll && box1.start < app.Overview.scroll+bodyH, "reordered same-ID box title must be scrolled into short viewport (start=%d scroll=%d bodyH=%d)", box1.start, app.Overview.scroll, bodyH)
	testassert.Contains(t, ansi.Strip(app.View()), "moving-proj")

	app.Overview.scroll = 0
	app.HandleKey("r")
	app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)
	sel, ok = app.overviewSelectedProject()
	testassert.True(t, ok)
	testassert.Eq(t, sel.ID, "p-idle-b", "disappeared selected project must fall back to clamped last index")
	testassert.Eq(t, app.Overview.selected, 3)
	layout2 := buildOverviewLayout(snaps[2])
	box2 := layout2.boxes[3]
	testassert.True(t, box2.start >= app.Overview.scroll && box2.start < app.Overview.scroll+bodyH, "fallback box title must be scrolled into short viewport (start=%d scroll=%d bodyH=%d)", box2.start, app.Overview.scroll, bodyH)
	testassert.Contains(t, ansi.Strip(app.View()), "idle-b")
}

func TestOverviewHelpGroupIncludesSelectionKeys(t *testing.T) {
	app := newOverviewTestApp(t, nil)
	groups := app.boardHelpGroups()
	idx := slices.IndexFunc(groups, func(g helpGroup) bool {
		return g.Title == config.Text("tui.overview_help_title")
	})
	testassert.True(t, idx >= 0, "overview help group missing")
	entries := groups[idx].Entries
	testassert.True(t, slices.ContainsFunc(entries, func(e helpEntry) bool {
		return e.Keys == "↑↓ jk" && e.Desc == config.Text("tui.overview_help_select")
	}), "overview help must document ↑↓ jk selection")
	testassert.True(t, slices.ContainsFunc(entries, func(e helpEntry) bool {
		return e.Keys == "Tab Shift+Tab" && e.Desc == config.Text("tui.overview_help_select")
	}), "overview help must document Tab Shift+Tab selection")
}
