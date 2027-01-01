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

func TestOverviewProjectCardsRenderingAndMarkers(t *testing.T) {
	snap := OverviewSnapshot{
		GeneratedAt:  time.Date(2026, 12, 19, 15, 0, 0, 0, time.UTC),
		BacklogCount: 12,
		TodoCount:    3,
		WorkingCount: 2,
		ReviewCount:  1,
		FailedCount:  1,
		Projects: []OverviewProject{
			{
				ID:           "p-active",
				Name:         "\x1b[31malpha\r\nproj\x1b[0m",
				Current:      true,
				BacklogCount: 12,
				TodoCount:    3,
				WorkingCount: 2,
				ReviewCount:  1,
				BlockedCount: 1,
			},
			{
				ID:   "p-failed",
				Name: "broken-proj",
				Err:  "\x1b[33mnot_ready:\nopening\x1b[0m",
			},
			{
				ID:        "p-idle",
				Name:      "idle-proj-with-a-very-long-name-that-truncates",
				LocalRoot: "",
			},
		},
	}

	app := openOverviewWithSnapshot(t, 98, 24, snap)
	plain := ansi.Strip(app.View())
	lines := strings.Split(plain, "\n")

	testassert.Contains(t, lines[1], "Projects 3")
	testassert.Contains(t, lines[1], "Backlog 12")
	testassert.Contains(t, lines[1], "Todo 3")
	testassert.Contains(t, lines[1], "Working 2")
	testassert.Contains(t, lines[1], "Review 1")
	testassert.Contains(t, lines[1], "Failed 1")

	testassert.Contains(t, lines[2], "[In flight]")
	testassert.Contains(t, lines[2], "Unstarted")
	testassert.Contains(t, lines[2], "Recent")
	testassert.Contains(t, lines[2], "Name")

	testassert.Contains(t, plain, overviewCurrentMarker+" alpha proj")
	testassert.Contains(t, plain, "!1")
	testassert.Contains(t, plain, "broken-proj")
	testassert.Contains(t, plain, config.Text("tui.overview_project_failed"))
	testassert.Contains(t, plain, "not_ready:")
	testassert.Contains(t, plain, config.Text("tui.overview_card_retry_hint"))
	testassert.Contains(t, plain, "[Unregistered]")
}

func TestOverviewFocusedVsUnfocusedBorderStyles(t *testing.T) {
	prevProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(prevProfile) })

	snap := OverviewSnapshot{
		GeneratedAt:  time.Date(2026, 12, 19, 15, 5, 0, 0, time.UTC),
		WorkingCount: 2,
		Projects: []OverviewProject{
			{ID: "p-one", Name: "proj-one", WorkingCount: 1},
			{ID: "p-two", Name: "proj-two", WorkingCount: 1},
		},
	}

	for _, theme := range []string{"dark", "light", "slate-dark", "slate-light"} {
		app := openOverviewWithSnapshot(t, 44, 20, snap)
		app.Theme = theme
		p := themePalette(theme)
		expectedFocusedBottom := app.panelBottom(p, "working", 44, true)
		expectedUnfocusedBottom := app.panelBottom(p, "working", 44, false)
		testassert.True(t, expectedFocusedBottom != expectedUnfocusedBottom, "theme=%s focused and unfocused borders must differ", theme)

		lines := strings.Split(app.View(), "\n")
		firstBottom := lines[overviewBodyTop+3]
		secondBottom := lines[overviewBodyTop+7]
		testassert.Eq(t, firstBottom, expectedFocusedBottom, "theme=%s first selected card must use focused border", theme)
		testassert.Eq(t, secondBottom, expectedUnfocusedBottom, "theme=%s second unselected card must use unfocused border", theme)

		app.HandleKey("j")
		linesAfter := strings.Split(app.View(), "\n")
		testassert.Eq(t, linesAfter[overviewBodyTop+3], expectedUnfocusedBottom, "theme=%s first card must become unfocused", theme)
		testassert.Eq(t, linesAfter[overviewBodyTop+7], expectedFocusedBottom, "theme=%s second card must become focused", theme)
	}
}

func TestOverviewInitialSelectionAndKeyNavigationNoWrap(t *testing.T) {
	snapWithCurrent := OverviewSnapshot{
		GeneratedAt: time.Date(2026, 12, 19, 15, 10, 0, 0, time.UTC),
		Projects: []OverviewProject{
			{ID: "p1", Name: "alpha"},
			{ID: "p2", Name: "beta", Current: true},
			{ID: "p3", Name: "gamma"},
		},
	}
	app := openOverviewWithSnapshot(t, 44, 20, snapWithCurrent)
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

	app.HandleKey("right")
	sel, _ = app.overviewSelectedProject()
	testassert.Eq(t, sel.ID, "p2")
	app.HandleKey("left")
	sel, _ = app.overviewSelectedProject()
	testassert.Eq(t, sel.ID, "p1")

	snapNoCurrent := OverviewSnapshot{
		GeneratedAt: time.Date(2026, 12, 19, 15, 10, 0, 0, time.UTC),
		Projects: []OverviewProject{
			{ID: "p1", Name: "alpha"},
			{ID: "p2", Name: "beta"},
		},
	}
	appNoCur := openOverviewWithSnapshot(t, 44, 20, snapNoCurrent)
	sel, ok = appNoCur.overviewSelectedProject()
	testassert.True(t, ok)
	testassert.Eq(t, sel.ID, "p1", "initial selection without Current must pick first project")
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

	app := openOverviewWithSnapshot(t, 44, 10, snap)
	grid := app.currentOverviewGrid()
	bodyH := app.overviewBodyHeight()
	testassert.Eq(t, bodyH, 6)

	app.HandleKey("j")
	testassert.Eq(t, app.Overview.selected, 1)
	app.HandleMouse(10, overviewBodyTop, mouseBtn5Pressed)
	testassert.Eq(t, app.Overview.selected, 1, "selected card still visible after wheel down must keep selection")

	app.HandleKey("pgdn")
	viewTop := app.Overview.scroll
	viewBottom := viewTop + bodyH - 1
	selCard := grid.cards[app.Overview.selected]
	testassert.True(t, selCard.end() >= viewTop && selCard.y <= viewBottom, "PgDn selection must be visible")

	app.HandleKey("end")
	testassert.Eq(t, app.Overview.selected, 7, "End must select last project")
	testassert.Eq(t, app.Overview.scroll, grid.totalRows-bodyH, "End must scroll to bottom")

	app.HandleKey("ctrl-b")
	upTop := app.Overview.scroll
	upBottom := upTop + bodyH - 1
	selCard = grid.cards[app.Overview.selected]
	testassert.True(t, selCard.end() >= upTop && selCard.y <= upBottom, "Ctrl+B selection must be visible")

	app.HandleKey("home")
	testassert.Eq(t, app.Overview.scroll, 0, "Home must scroll to top")
	testassert.Eq(t, app.Overview.selected, 0, "Home must select first project")
}

func TestOverviewMouseClickSelectAndDragCancel(t *testing.T) {
	snap := OverviewSnapshot{
		GeneratedAt: time.Date(2026, 12, 19, 15, 25, 0, 0, time.UTC),
		Projects: []OverviewProject{
			{ID: "p0", Name: "alpha"},
			{ID: "p1", Name: "beta"},
			{ID: "p2", Name: "gamma"},
		},
	}
	app := openOverviewWithSnapshot(t, 98, 20, snap)
	grid := app.currentOverviewGrid()
	testassert.Eq(t, grid.cols, 3)
	testassert.Eq(t, app.Overview.selected, 0)

	c1 := grid.cards[1]
	app.HandleMouse(c1.x+2, overviewBodyTop+c1.y+1, mouseBtn1Pressed)
	app.HandleMouse(c1.x+2, overviewBodyTop+c1.y+1, mouseBtn1Released)
	testassert.Eq(t, app.Overview.selected, 1, "click on second card must select it")

	c2 := grid.cards[2]
	app.HandleMouse(c2.x+2, overviewBodyTop+c2.y+3, mouseBtn1Pressed)
	app.HandleMouse(c2.x+2, overviewBodyTop+c2.y+3, mouseBtn1Released)
	testassert.Eq(t, app.Overview.selected, 2, "click on third card bottom border must select it")

	app.HandleMouse(2, overviewBodyTop, mouseBtn1Pressed)
	app.HandleMouse(3, overviewBodyTop, mouseBtn1Released)
	testassert.Eq(t, app.Overview.selected, 2, "drag release at different position must not change selection")

	app.HandleMouse(5, 0, mouseBtn1Pressed)
	app.HandleMouse(5, 0, mouseBtn1Released)
	testassert.Eq(t, app.Overview.selected, 2, "click in header must not change selection")
}

func TestOverviewRefreshRestoresSelectionByIDAndFallbackIndex(t *testing.T) {
	step := 0
	snaps := []OverviewSnapshot{
		{
			GeneratedAt: time.Date(2026, 12, 19, 15, 30, 0, 0, time.UTC),
			Projects: []OverviewProject{
				{ID: "p1", Name: "alpha", WorkingCount: 3},
				{ID: "p2", Name: "beta", WorkingCount: 2},
				{ID: "p3", Name: "gamma", WorkingCount: 1},
			},
		},
		{
			GeneratedAt: time.Date(2026, 12, 19, 15, 31, 0, 0, time.UTC),
			Projects: []OverviewProject{
				{ID: "p3", Name: "gamma", WorkingCount: 5},
				{ID: "p1", Name: "alpha", WorkingCount: 3},
				{ID: "p2", Name: "beta", WorkingCount: 1},
			},
		},
		{
			GeneratedAt: time.Date(2026, 12, 19, 15, 32, 0, 0, time.UTC),
			Projects: []OverviewProject{
				{ID: "p3", Name: "gamma", WorkingCount: 5},
				{ID: "p1", Name: "alpha", WorkingCount: 3},
			},
		},
		{
			GeneratedAt: time.Date(2026, 12, 19, 15, 33, 0, 0, time.UTC),
			Projects:    nil,
		},
	}

	app := newOverviewTestApp(t, nil)
	app.Width, app.Height = 44, 20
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

func TestOverviewHelpGroupIncludesCardKeys(t *testing.T) {
	app := newOverviewTestApp(t, nil)
	groups := app.boardHelpGroups()
	idx := slices.IndexFunc(groups, func(g helpGroup) bool {
		return g.Title == config.Text("tui.overview_help_title")
	})
	testassert.True(t, idx >= 0, "overview help group missing")
	entries := groups[idx].Entries
	testassert.True(t, slices.ContainsFunc(entries, func(e helpEntry) bool {
		return e.Keys == "←→↑↓ hjkl" && e.Desc == config.Text("tui.overview_help_select")
	}), "overview help must document 2D grid navigation")
	testassert.True(t, slices.ContainsFunc(entries, func(e helpEntry) bool {
		return e.Keys == "Space" && e.Desc == config.Text("tui.overview_help_pin")
	}), "overview help must document Space pin/unpin")
	testassert.True(t, slices.ContainsFunc(entries, func(e helpEntry) bool {
		return e.Keys == "s" && e.Desc == config.Text("tui.overview_help_sort")
	}), "overview help must document s sort")
}
