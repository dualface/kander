package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/focus"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/muesli/termenv"
)

func compactLayoutApp(width, height int, tasks []Task) *App {
	app := newApp(false, 30, pageContext{
		StateLabels: map[string]string{
			"backlog": "backlog", "todo": "todo", "working": "working",
			"review": "review", "done": "done",
		},
		Empty: "empty",
	}, func() (BoardPayload, error) {
		return BoardPayload{GeneratedAt: "now", Tasks: tasks}, nil
	}, func(string) (Task, error) {
		return Task{}, nil
	}, "dark", 5, nil, nil)
	app.Compact = true
	app.Width = width
	app.Height = height
	app.Model.SetBoard(BoardPayload{GeneratedAt: "now", Tasks: tasks})
	return app
}

func tasksPerActiveState(count int) []Task {
	var tasks []Task
	for _, state := range activeStates {
		for index := range count {
			tasks = append(tasks, Task{
				TaskID: state + "-" + itoa(index), Title: state, State: state,
			})
		}
	}
	return tasks
}

func TestStackedPanelHeights(t *testing.T) {
	for _, test := range []struct {
		minimums []int
		total    int
		want     []int
	}{
		{minimums: []int{3, 3, 3}, total: 17, want: []int{5, 6, 6}},
		{minimums: []int{12, 4}, total: 20, want: []int{14, 6}},
		{minimums: []int{7}, total: 25, want: []int{25}},
	} {
		got := stackedPanelHeights(test.minimums, test.total)
		testassert.True(t, slices.Equal(got, test.want), "minimums=%v total=%d got=%v want=%v", test.minimums, test.total, got, test.want)
	}
}

func TestCompactLayoutKeepsWideBoardUnstacked(t *testing.T) {
	app := compactLayoutApp(minColumnWidth*5+4, 20, nil)
	layout := app.visibleColumnLayout()
	if len(layout) != len(activeStates) {
		t.Fatalf("visible panels=%d", len(layout))
	}
	for index, panel := range layout {
		testassert.False(t, panel.VisualColumn != index || panel.Y != panelTopRow || panel.Height != app.boardBodyHeight()+2, "panel %d stacked on a wide board: %+v", index, panel)
	}
}

func TestCompactLayoutStacksOnlyAfterWidthReduction(t *testing.T) {
	app := compactLayoutApp(minColumnWidth*3+2, 20, nil)
	layout := app.visibleColumnLayout()
	if len(layout) != len(activeStates) {
		t.Fatalf("visible panels=%d", len(layout))
	}
	wantColumns := []int{0, 0, 0, 1, 2}
	wantHeights := []int{5, 6, 6}
	for index, want := range wantColumns {
		if layout[index].State != activeStates[index] || layout[index].VisualColumn != want {
			t.Fatalf("panel %d=%+v", index, layout[index])
		}
	}
	for index, want := range wantHeights {
		if layout[index].Height != want {
			t.Fatalf("stack height %d=%d want %d", index, layout[index].Height, want)
		}
	}
	if layout[0].Y != panelTopRow || layout[1].Y != panelTopRow+5 || layout[2].Y != panelTopRow+11 {
		t.Fatalf("stack y positions=%d,%d,%d", layout[0].Y, layout[1].Y, layout[2].Y)
	}
}

func TestCompactLayoutLeavesOverflowingPanelAlone(t *testing.T) {
	app := compactLayoutApp(minColumnWidth*3+2, 20, tasksPerActiveState(4))
	layout := app.visibleColumnLayout()
	testassert.Eq(t, len(layout), 3, "overflowing panels should not stack: %+v", layout)
	for index, panel := range layout {
		testassert.False(t, panel.VisualColumn != index || panel.State != activeStates[index], "panel %d=%+v", index, panel)
	}
}

func TestCompactLayoutKeepsFocusedStateVisible(t *testing.T) {
	app := compactLayoutApp(minColumnWidth*3+2, 20, tasksPerActiveState(4))
	app.Model.FocusState("done")
	layout := app.visibleColumnLayout()
	testassert.False(t, app.Model.ColumnOffset != 2 || len(layout) != 3, "offset=%d layout=%+v", app.Model.ColumnOffset, layout)
	for index, want := range []string{"working", "review", "done"} {
		if layout[index].State != want {
			t.Fatalf("panel %d=%s want %s", index, layout[index].State, want)
		}
	}
}

func TestCompactLayoutDoesNotShiftForAlreadyStackedFocus(t *testing.T) {
	app := compactLayoutApp(minColumnWidth*2+1, 20, nil)
	initial := app.visibleColumnLayout()
	testassert.True(t, layoutContainsState(initial, "working"), "working not initially stacked: %+v", initial)
	app.Model.FocusState("working")
	layout := app.visibleColumnLayout()
	testassert.False(t, app.Model.ColumnOffset != 0 || !layoutContainsState(layout, "working"), "offset=%d layout=%+v", app.Model.ColumnOffset, layout)
}

func TestCompactLayoutShowsLeftStatesThatFitBesideFocus(t *testing.T) {
	app := compactLayoutApp(minColumnWidth, 20, tasksPerActiveState(1))
	for _, step := range []struct {
		focus  string
		offset int
		want   []string
	}{
		{focus: "done", offset: 2, want: []string{"working", "review", "done"}},
		{focus: "working", offset: 0, want: []string{"backlog", "todo", "working"}},
	} {
		app.Model.FocusState(step.focus)
		layout := app.visibleColumnLayout()
		states := make([]string, len(layout))
		for index, panel := range layout {
			states[index] = panel.State
		}
		testassert.False(t, app.Model.ColumnOffset != step.offset || !slices.Equal(states, step.want), "focus %s: offset=%d states=%v", step.focus, app.Model.ColumnOffset, states)
	}
}

func TestCompactLayoutMouseTargetsStackedPanel(t *testing.T) {
	tasks := []Task{
		{TaskID: "backlog-0", Title: "backlog", State: "backlog"},
		{TaskID: "todo-0", Title: "todo", State: "todo"},
		{TaskID: "working-0", Title: "working", State: "working"},
	}
	app := compactLayoutApp(minColumnWidth*3+2, 20, tasks)
	panel := layoutPanelForState(app.visibleColumnLayout(), "todo")
	testassert.False(t, panel == nil || panel.VisualColumn != 0 || panel.Y == panelTopRow, "todo panel not stacked: %+v", panel)
	bodyStart := panel.Y + 1
	hit := app.hitBoard(panel.X+2, bodyStart)
	testassert.False(t, hit == nil || hit.Kind != "task" || hit.State != "todo" || hit.Index != 0, "stacked hit=%+v panel=%+v", hit, panel)
	testassert.Eq(t, app.hitColumnAt(panel.X+2, bodyStart), "todo", "wheel target")
	selection := app.boardCardHit(panel.X+2, bodyStart)
	testassert.False(t, selection == nil || selection.TaskID != "todo-0", "selection=%+v", selection)
}

func TestCompactLayoutStacksBelowNarrowColumnStrip(t *testing.T) {
	app := compactLayoutApp(columnStripMaxWidth, 20, nil)
	layout := app.visibleColumnLayout()
	if len(layout) != len(activeStates) {
		t.Fatalf("visible panels=%d", len(layout))
	}
	if !layout[0].SkipTop || layout[0].Y != bodyTop {
		t.Fatalf("first panel must reuse the tab-strip top: %+v", layout[0])
	}
	for _, panel := range layout[1:] {
		testassert.False(t, panel.SkipTop || panel.VisualColumn != 0, "stacked panel geometry=%+v", panel)
	}
	last := layout[len(layout)-1]
	testassert.Eq(t, last.Y+last.Height, app.Height-1, "stack ends at %d want status row %d", last.Y+last.Height, app.Height-1)
	todo := tabCellByState(t, app.columnTabCells(app.Width), "todo")
	testassert.Eq(t, app.hitColumnAt(todo.x, panelTopRow), "todo", "tab strip target")
}

func TestCompactStackRelayoutsOnGroupToggle(t *testing.T) {
	var tasks []Task
	for index := range 4 {
		tasks = append(tasks, Task{TaskID: "B" + itoa(index), Title: "b", State: "backlog", TaskGroup: "20261004-g"})
	}
	tasks = append(tasks, Task{TaskID: "B9", Title: "b", State: "backlog"})
	for index := range 2 {
		tasks = append(tasks,
			Task{TaskID: "T" + itoa(index), Title: "t", State: "todo"},
			Task{TaskID: "W" + itoa(index), Title: "w", State: "working"})
	}
	app := compactLayoutApp(minColumnWidth*3+2, 40, tasks)
	app.Model.FocusState("backlog")
	columns := func() map[string]boardLayout {
		panels := map[string]boardLayout{}
		for _, panel := range app.visibleColumnLayout() {
			panels[panel.State] = panel
		}
		return panels
	}
	expanded := columns()
	testassert.False(t, expanded["todo"].VisualColumn != 0 || expanded["working"].VisualColumn != 1, "expanded layout=%+v", expanded)
	assertEvenSpareRows(t, app, expanded, "backlog", "todo")

	app.Model.ToggleCollapsed("20261004-g")
	collapsed := columns()
	testassert.Eq(t, collapsed["working"].VisualColumn, 0, "working did not join the stack after collapse: %+v", collapsed)
	assertEvenSpareRows(t, app, collapsed, "backlog", "todo", "working")
	if collapsed["backlog"].Height >= expanded["backlog"].Height {
		t.Fatalf("collapsed backlog height=%d not below expanded %d", collapsed["backlog"].Height, expanded["backlog"].Height)
	}
	testassert.Eq(t, collapsed["todo"].Y, collapsed["backlog"].Y+collapsed["backlog"].Height, "todo does not follow the shrunk backlog: %+v", collapsed)

	app.Model.ToggleCollapsed("20261004-g")
	if reopened := columns(); reopened["working"].VisualColumn != 1 || reopened["backlog"].Height != expanded["backlog"].Height {
		t.Fatalf("expand did not restore the stack: %+v", reopened)
	}
}

// assertEvenSpareRows checks that the stacked panels of one column each got
// their content height plus an even share of the spare rows.
func assertEvenSpareRows(t *testing.T, app *App, panels map[string]boardLayout, states ...string) {
	t.Helper()
	low, high := -1, -1
	for _, state := range states {
		spare := panels[state].Height - panelMinimumHeight(app.Model, state, false)
		if spare < 0 {
			t.Fatalf("%s height=%d below its content", state, panels[state].Height)
		}
		if low < 0 || spare < low {
			low = spare
		}
		high = max(high, spare)
	}
	testassert.False(t, high-low > 1, "spare rows of %v differ by %d: %+v", states, high-low, panels)
}

func TestCompactExactHeightPanelPagesWithoutHidingFirstRow(t *testing.T) {
	tasks := []Task{
		{TaskID: "T0", Title: "t", State: "todo"},
		{TaskID: "T1", Title: "t", State: "todo"},
	}
	app := compactLayoutApp(minColumnWidth*3+2, 40, tasks)
	// Shrink the board until the first column has no spare rows, so todo is
	// exactly as tall as its content.
	columnHeight := 0
	contentHeight := 0
	for _, panel := range app.visibleColumnLayout() {
		if panel.VisualColumn == 0 {
			columnHeight += panel.Height
			contentHeight += panelMinimumHeight(app.Model, panel.State, false)
		}
	}
	app.Height -= columnHeight - contentHeight
	app.Model.FocusState("todo")
	panel := layoutPanelForState(app.visibleColumnLayout(), "todo")
	testassert.False(t, panel == nil || panel.VisualColumn != 0 || panel.LastVisual || panel.BodyHeight != columnBodyLines(app.Model, "todo"), "todo is not an exact-height stacked panel: %+v", panel)
	app.pageFocus(1)
	app.View()
	if scroll := app.Model.Scrolls["todo"]; scroll != 0 || app.Model.SelectedIDs["todo"] != "T1" {
		t.Fatalf("page down scrolled %d selected %q", scroll, app.Model.SelectedIDs["todo"])
	}
}

// stackedNavigationApp stacks backlog, an empty todo and working in the first
// visual column; review and done sit in their own columns.
func stackedNavigationApp(t *testing.T) *App {
	t.Helper()
	tasks := []Task{
		{TaskID: "B0", Title: "b", State: "backlog"},
		{TaskID: "B1", Title: "b", State: "backlog"},
		{TaskID: "W0", Title: "w", State: "working"},
		{TaskID: "W1", Title: "w", State: "working"},
		{TaskID: "R0", Title: "r", State: "review"},
	}
	app := compactLayoutApp(minColumnWidth*3+2, 40, tasks)
	columns := map[string]int{}
	for _, panel := range app.visibleColumnLayout() {
		columns[panel.State] = panel.VisualColumn
	}
	testassert.False(t, columns["backlog"] != 0 || columns["todo"] != 0 || columns["working"] != 0 || columns["review"] != 1, "unexpected stack: %+v", columns)
	return app
}

func assertFocus(t *testing.T, app *App, state, taskID string) {
	t.Helper()
	testassert.Eq(t, app.Model.CurrentState(), state, "focused state")
	if got := app.Model.SelectedIDs[state]; got != taskID {
		t.Fatalf("selected %s in %s, want %s", got, state, taskID)
	}
}

func TestCompactStackUpDownCrossesPanelsInColumn(t *testing.T) {
	app := stackedNavigationApp(t)
	app.Model.SelectTaskIndex("working", 0)
	app.handleBoardKey("up")
	assertFocus(t, app, "backlog", "B1")
	app.handleBoardKey("k")
	assertFocus(t, app, "backlog", "B0")

	app.handleBoardKey("down")
	app.handleBoardKey("j")
	assertFocus(t, app, "working", "W0")
	app.handleBoardKey("down")
	assertFocus(t, app, "working", "W1")
}

func TestCompactStackUpDownLeavesEmptyPanel(t *testing.T) {
	app := stackedNavigationApp(t)
	app.Model.FocusState("todo")
	app.handleBoardKey("up")
	assertFocus(t, app, "backlog", "B1")

	app.Model.FocusState("todo")
	app.handleBoardKey("down")
	assertFocus(t, app, "working", "W0")
}

func TestCompactStackUpDownStopsAtColumnEnds(t *testing.T) {
	app := stackedNavigationApp(t)
	app.Model.SelectTaskIndex("backlog", 0)
	app.handleBoardKey("up")
	assertFocus(t, app, "backlog", "B0")

	app.Model.SelectTaskIndex("working", 1)
	app.handleBoardKey("down")
	assertFocus(t, app, "working", "W1")

	app.Model.SelectTaskIndex("review", 0)
	app.handleBoardKey("up")
	assertFocus(t, app, "review", "R0")
}

func TestWideBoardUpDownStaysInPanel(t *testing.T) {
	tasks := []Task{
		{TaskID: "B0", Title: "b", State: "backlog"},
		{TaskID: "T0", Title: "t", State: "todo"},
	}
	app := compactLayoutApp(minColumnWidth*5+4, 40, tasks)
	app.Model.SelectTaskIndex("todo", 0)
	app.handleBoardKey("up")
	assertFocus(t, app, "todo", "T0")
}

func stripBoardApp(t *testing.T, width, height int) *App {
	t.Helper()
	board := BoardPayload{GeneratedAt: "t", Tasks: []Task{
		{TaskID: "20260821-one-task", Title: "one", State: "backlog", Type: "Feature", Kind: "small", Time: "-"},
		{TaskID: "20260821-todo-task", Title: "todo", State: "todo", Type: "Feature", Kind: "small", Time: "-"},
		{TaskID: "20260821-work-task", Title: "work", State: "working", Type: "Bug", Kind: "small", Time: "-"},
	}}
	ctx := pageContext{
		StateLabels: map[string]string{
			"backlog": "backlog", "todo": "todo", "working": "working",
			"review": "review", "done": "done", "archived": "archived", "trash": "trash",
		},
		QuitHelp:   "q quit",
		StatusHelp: "? help",
		TooSmall:   "too small",
		Empty:      "empty",
	}
	app := newApp(false, 30, ctx,
		func() (BoardPayload, error) { return board, nil },
		func(id string) (Task, error) { return Task{TaskID: id, Title: id}, nil },
		"dark", 5, nil, func(string) (bool, string) { return true, "" })
	app.Width, app.Height = width, height
	app.Model.SetBoard(board)
	return app
}

func TestEmptyColumnHintHasBlankLineAbove(t *testing.T) {
	for _, width := range []int{64, 80} {
		app := stripBoardApp(t, width, 20)
		app.Model.FocusState("review")
		blank := viewLine(app, bodyTop)
		hint := viewLine(app, bodyTop+1)
		testassert.NotContains(t, blank, "empty", "width %d first body has hint: %q", width, blank)
		testassert.Contains(t, hint, "empty", "width %d second body missing hint: %q", width, hint)
		app.Model.FocusState("backlog")
		card := viewLine(app, bodyTop)
		testassert.Contains(t, card, "one", "width %d occupied first body %q", width, card)
		testassert.NotContains(t, card, "empty", "width %d occupied showed empty hint: %q", width, card)
	}
}

func TestColumnStripShowsOnNarrowBoard(t *testing.T) {
	app := stripBoardApp(t, 64, 20)
	testassert.True(t, app.columnStripVisible(), "width 64 should show tabs")
	names := viewLine(app, panelTopRow)
	testassert.Contains(t, names, "backlog 1", "selected tab missing count: %q", names)
	for _, want := range []string{"todo 1", "working 1"} {
		testassert.Contains(t, names, want, "idle non-empty tab missing count %q in %q", want, names)
	}
	testassert.False(t, strings.Contains(names, "review 0") || strings.Contains(names, "done 0"), "idle empty tab showed zero count: %q", names)
	for _, name := range []string{"todo", "working", "review", "done"} {
		testassert.Contains(t, names, name, "tab row %q missing %s", names, name)
	}
	bottom := viewLine(app, 20-2)
	testassert.False(t, strings.Contains(bottom, "backlog") && strings.Contains(bottom, "done"), "bottom still a tab strip: %q", bottom)
	wide := stripBoardApp(t, 65, 20)
	testassert.False(t, wide.columnStripVisible(), "width 65 should hide tabs")
	wideNames := viewLine(wide, panelTopRow)
	testassert.False(t, strings.Contains(wideNames, "backlog") && strings.Contains(wideNames, "done"), "wide board kept tabs: %q", wideNames)
}

func TestColumnStripClickSwitchesColumn(t *testing.T) {
	app := stripBoardApp(t, 64, 20)
	if app.Model.CurrentState() != "backlog" {
		t.Fatalf("start %s", app.Model.CurrentState())
	}
	cells := app.columnTabCells(64)
	todo := tabCellByState(t, cells, "todo")
	app.HandleMouse(todo.x+todo.width/2, panelTopRow, mouseBtn1Clicked)
	if app.Model.CurrentState() != "todo" {
		t.Fatalf("tab click %s", app.Model.CurrentState())
	}
	working := tabCellByState(t, app.columnTabCells(64), "working")
	app.HandleMouse(working.x+working.width/2, panelTopRow, mouseBtn1Clicked)
	if app.Model.CurrentState() != "working" {
		t.Fatalf("tab click %s", app.Model.CurrentState())
	}
	if app.visibleColumnLayout()[0].State != "working" {
		t.Fatalf("visible %s", app.visibleColumnLayout()[0].State)
	}
}

func TestColumnStripClickSecondPanelTab(t *testing.T) {
	app := stripBoardApp(t, 64, 20)
	app.MinColumnWidth = 28
	app.Model.Single = false
	layout := app.visibleColumnLayout()
	if len(layout) < 2 {
		t.Fatalf("want two columns, got %d", len(layout))
	}
	done := tabCellByState(t, app.columnTabCells(64), "done")
	app.HandleMouse(done.x+done.width/2, panelTopRow, mouseBtn1Clicked)
	if app.Model.CurrentState() != "done" {
		t.Fatalf("packed tab click %s", app.Model.CurrentState())
	}
	visible := false
	for _, col := range app.visibleColumnLayout() {
		if col.State == "done" {
			visible = true
		}
	}
	testassert.True(t, visible, "done not visible after tab click")
}

func tabCellByState(t *testing.T, cells []columnTabCell, state string) columnTabCell {
	t.Helper()
	for _, cell := range cells {
		if cell.state == state {
			return cell
		}
	}
	t.Fatalf("missing tab %s", state)
	return columnTabCell{}
}

func TestColumnStripKeepsBoardBodyHeight(t *testing.T) {
	narrow := stripBoardApp(t, 64, 20)
	wide := stripBoardApp(t, 80, 20)
	if narrow.boardBodyHeight() != wide.boardBodyHeight() {
		t.Fatalf("narrow body %d wide body %d", narrow.boardBodyHeight(), wide.boardBodyHeight())
	}
	testassert.NotEq(t, narrow.hitColumnStrip(1, panelTopRow), "", "tab hit missed")
	testassert.Eq(t, wide.hitColumnStrip(1, panelTopRow), "", "wide board hit tabs")
	testassert.Eq(t, narrow.hitColumnStrip(1, 20-2), "", "bottom still a strip")
}

func TestColumnStripStyleUsesColumnColor(t *testing.T) {
	profile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(profile)
	p := themePalette("dark")
	idle := columnStripStyle(p, "todo", false)
	testassert.NotEq[lipgloss.TerminalColor](t, idle.GetBackground(), p.Headings["todo"], "idle tab used the column fill")
	focused := columnStripStyle(p, "todo", true)
	testassert.False(t, focused.GetForeground() == idle.GetForeground() && focused.GetBackground() == idle.GetBackground(), "focused tab matched the idle cell")
}

func TestColumnStripClipsLongNames(t *testing.T) {
	app := stripBoardApp(t, 12, 20)
	nameLine := viewLine(app, panelTopRow)
	testassert.NotContains(t, nameLine, "working", "unclipped name in %q", nameLine)
	cells := app.columnTabCells(12)
	testassert.NotEq(t, len(cells), 0, "no tab cells")
}

func TestColumnStripKeepsSelectedCountWhenNarrow(t *testing.T) {
	app := stripBoardApp(t, 32, 20)
	app.Model.FocusState("done")
	names := viewLine(app, panelTopRow)
	testassert.Contains(t, names, "done 0", "selected count clipped: %q", names)
	testassert.Eq(t, len(app.columnTabCells(32)), 5, "shortened tabs")
	app.Width = 26
	names = viewLine(app, panelTopRow)
	testassert.Contains(t, names, "done 0", "selected count dropped: %q", names)
	done := tabCellByState(t, app.columnTabCells(26), "done")
	app.HandleMouse(done.x+done.width/2, panelTopRow, mouseBtn1Clicked)
	if app.Model.CurrentState() != "done" {
		t.Fatalf("selected tab click %s", app.Model.CurrentState())
	}
}

func TestLongestIdleLabelSkipsUnshortenableCJK(t *testing.T) {
	states := []string{"backlog", "todo", "working"}
	labels := []string{"待办池", "待", "进"}
	if got := longestIdleLabel(states, labels, "backlog"); got != -1 {
		t.Fatalf("unshortenable idle picked %d label %q", got, labels[got])
	}
	labels = []string{"待办池", "待处理", "进"}
	if got := longestIdleLabel(states, labels, "backlog"); got != 1 {
		t.Fatalf("shortenable idle got %d, want 1", got)
	}
}

func TestColumnTabCellsCJKIdleShrinkTerminates(t *testing.T) {
	cases := []struct {
		lang    string
		width   int
		current string
		labels  map[string]string
	}{
		{
			lang: "zh-CN", width: 20, current: "backlog",
			labels: map[string]string{
				"backlog": "待办池", "todo": "待处理", "working": "进行中",
				"review": "审核中", "done": "已完成",
			},
		},
		{
			lang: "ja", width: 24, current: "backlog",
			labels: map[string]string{
				"backlog": "バックログ", "todo": "未着手", "working": "作業中",
				"review": "レビュー", "done": "完了",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.lang, func(t *testing.T) {
			app := stripBoardApp(t, tc.width, 20)
			app.Context.StateLabels = tc.labels
			app.Model.SetBoard(BoardPayload{GeneratedAt: "t"})
			app.Model.FocusState(tc.current)
			result := make(chan []columnTabCell, 1)
			go func() {
				result <- app.columnTabCells(tc.width)
			}()
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			select {
			case cells := <-result:
				used := 0
				for _, cell := range cells {
					used += cell.width
				}
				testassert.False(t, used > tc.width, "%s width %d current %s used %d labels %v cells %+v", tc.lang, tc.width, tc.current, used, tc.labels, cells)
				tabCellByState(t, cells, tc.current)
			case <-ctx.Done():
				t.Fatalf("%s width %d current %s labels %v hung", tc.lang, tc.width, tc.current, tc.labels)
			}
		})
	}
}

func focusTestApp() *App {
	task := Task{TaskID: "focus-task", Title: "Focus", State: "working", Document: "- WINDOW: herdr:w1:t2:w1:p3\n"}
	app := newApp(true, 30, tuiPageContext(), func() (BoardPayload, error) { return BoardPayload{Tasks: []Task{task}}, nil }, func(string) (Task, error) { return task, nil }, "dark", 1, nil, nil)
	app.Width, app.Height = 120, 30
	app.refreshBoard()
	app.Model.ColumnIndex = indexOf(app.Model.States(), "working")
	return app
}

func TestBoardFocusBackgroundResult(t *testing.T) {
	for _, tc := range []struct {
		name             string
		success, options bool
	}{
		{"success", true, false}, {"failure", false, false}, {"options-opened-during-focus", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := focusTestApp()
			calls, reads := 0, 0
			getTask := app.GetTask
			app.GetTask = func(id string) (Task, error) { reads++; return getTask(id) }
			app.FocusWindow = func(ctx context.Context, address string) focus.Result {
				calls++
				testassert.Eq(t, address, "herdr:w1:t2:w1:p3", "address=%q", address)
				return focus.Result{Success: tc.success, Message: "focus result"}
			}
			p := program{app: app}
			app.focusSelectedTask()
			cmd := app.takePending()
			testassert.False(t, cmd == nil || reads != 0 || calls != 0 || !app.focusRunning, "focus must be queued without blocking input")
			app.focusSelectedTask()
			duplicate := app.takePending()
			testassert.Nil(t, duplicate, "duplicate focus queued")
			app.HandleKey("/")
			testassert.True(t, app.Searching, "input blocked while focus pending")
			if tc.options {
				app.Options = &optionsPanel{app: app}
			}
			p.Update(cmd())
			testassert.False(t, reads != 1 || calls != 1 || app.focusRunning, "reads=%d calls=%d running=%v", reads, calls, app.focusRunning)
			testassert.False(t, app.CopyNotice != "focus result" || !app.CopyNoticeUntil.After(app.Now()), "notice=%q", app.CopyNotice)
			testassert.Contains(t, ansi.Strip(app.renderBoardView()), "focus result", "result missing from footer")
		})
	}
}

func TestFocusKeyContexts(t *testing.T) {
	app := focusTestApp()
	app.HandleKey("/")
	app.HandleKey("g")
	testassert.False(t, app.Model.Query != "g" || app.pendingWork != nil, "search g must remain input")
	app.HandleKey("esc")
	app.HandleKey("g")
	testassert.False(t, app.Issues == nil || app.DetailPendingG, "board g must open the issues overlay")
	app.HandleKey("esc")
	testassert.Nil(t, app.Issues, "esc must close the issues overlay")
	app.pendingWork = nil
	app.HandleKey("enter")
	app.HandleKey("g")
	testassert.False(t, !app.DetailPendingG || app.pendingWork != nil, "detail g must remain gg prefix")
	app.HandleKey("g")
	testassert.False(t, app.DetailPendingG || app.DetailScroll != 0, "detail gg changed")
}

func TestFocusMissingTask(t *testing.T) {
	app := focusTestApp()
	app.GetTask = func(string) (Task, error) { return Task{}, errors.New("task removed") }
	app.FocusWindow = func(context.Context, string) focus.Result {
		t.Fatal("unreadable task must not focus")
		return focus.Result{}
	}
	app.focusSelectedTask()
	app.applyWork(app.takePending()().(workMsg).payload)
	testassert.False(t, app.focusRunning || !strings.Contains(app.CopyNotice, "task removed"), "notice=%q", app.CopyNotice)
	app.Model.SetBoard(BoardPayload{})
	app.focusSelectedTask()
	testassert.False(t, app.pendingWork != nil || app.CopyNotice == "", "empty selection must show notice")
}

func TestOptionsDismissalHints(t *testing.T) {
	preserveLanguageSelection(t)
	for _, language := range []string{"en", "cn", "ja"} {
		for _, width := range []int{48, 120} {
			t.Run(fmt.Sprintf("%s/%d", language, width), func(t *testing.T) {
				useInterfaceLanguage(t, language)
				cfg := englishConfig()
				cfg.Language = language
				app, panel := openPanel(t, cfg)
				attachTempOverlay(t, panel.session)
				app.Width, app.Height = width, 18
				pumpPanel(panel, panel.openRoot())
				app.View()
				testassert.Eq(t, len(panel.actionHits), 0, "root still renders standalone action buttons")
				label := config.Text("tui.options_close_hint")
				row := len(panel.bodyLines) - 1
				line := ansi.Strip(panel.bodyLines[row])
				index := strings.Index(line, label)
				testassert.False(t, index < 0, "footer lost close hint: %s", line)
				clickOptions(t, app, panel.bodyX+displayWidth(line[:index]), panel.bodyY+row)
				testassert.Nil(t, app.Options, "visible footer hint did not close options")
			})
		}
	}
}

func TestOptionsDismissalOutsidePages(t *testing.T) {
	preserveLanguageSelection(t)
	for _, page := range []string{"root", "section", "report", "flow"} {
		for _, dirty := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/dirty=%v", page, dirty), func(t *testing.T) {
				app, panel := openPanel(t)
				app.dismissWelcome()
				switch page {
				case "section":
					pumpPanel(panel, panel.openSection(sectionReviewStages))
				case "report":
					panel.showReport("report", nil, "body")
				case "flow":
					panel.openFlow()
				}
				if dirty {
					panel.session.SetLauncher("foreground")
					panel.markDirty()
				}
				app.View()
				// Use the underlying status action unless the tall flow covers it.
				x, y := app.statusHits[0].x, app.Height-1
				if panel.box.contains(x, y) {
					x = panel.box.X - 1
				}
				if page == "section" {
					// A section click only returns to the root; the next one tries to close.
					clickOptions(t, app, x, y)
					testassert.False(t, app.Options == nil || panel.current != "" || panel.confirming || panel.dirty != dirty, "outside click on a section did not return to root")
					app.View()
				}
				clickOptions(t, app, x, y)
				if !dirty {
					testassert.False(t, app.Options != nil || app.Help, "outside click did not close clean options without fallthrough")
					return
				}
				testassert.False(t, app.Options == nil || !panel.confirming || panel.report != nil, "outside click did not show unsaved confirmation")
				app.View()
				clickOptions(t, app, 0, 0)
				testassert.False(t, app.Options == nil || !panel.confirming || !panel.dirty, "outside click bypassed unsaved confirmation")
				clickOptionsText(t, app, config.Text("tui.keep_editing"))
				testassert.False(t, app.Options == nil || panel.confirming || !panel.dirty || panel.session.Config.Launcher != "foreground", "keep editing lost pending changes")
			})
		}
	}
}

func TestOptionsDismissalUnsavedRoutes(t *testing.T) {
	preserveLanguageSelection(t)
	for _, route := range []string{"footer", "description", "esc", "menu"} {
		t.Run(route, func(t *testing.T) {
			app, panel := openPanel(t)
			panel.session.SetLauncher("foreground")
			panel.markDirty()
			pumpPanel(panel, panel.openRoot())
			switch route {
			case "footer":
				clickOptionsText(t, app, config.Text("tui.options_close_hint"))
			case "description":
				_, suffix, _ := strings.Cut(panel.menuDescription, "Esc")
				clickOptionsText(t, app, "Esc"+suffix)
			case "esc":
				drivePanel(panel, keyMsg("esc"))
			case "menu":
				clickOptionsText(t, app, config.Text("tui.close_2"))
			}
			testassert.False(t, app.Options == nil || !panel.confirming, "close route bypassed unsaved confirmation")
		})
	}
}

func TestOptionsDismissalSaveAndDiscard(t *testing.T) {
	preserveLanguageSelection(t)
	for _, choice := range []string{"save", "discard", "save-error"} {
		t.Run(choice, func(t *testing.T) {
			t.Chdir(t.TempDir())
			app, panel := openPanel(t)
			before, err := os.ReadFile(os.Getenv(config.EnvConfig))
			testassert.NoErr(t, err)
			panel.session.SetLauncher("foreground")
			panel.markDirty()
			if choice == "save-error" {
				testassert.
					// An invalid file forces the normal save path to retain pending edits.
					NoErr(t, os.WriteFile(os.Getenv(config.EnvConfig), []byte("{"), 0o600))
			}
			app.View()
			clickOptions(t, app, 0, 0)
			label := config.Text("tui.save_and_close")
			if choice == "discard" {
				label = config.Text("tui.discard_and_close")
			}
			clickOptionsText(t, app, label)
			switch choice {
			case "discard":
				after, err := os.ReadFile(os.Getenv(config.EnvConfig))
				testassert.False(t, err != nil || string(before) != string(after) || app.Options != nil, "discard changed disk config or kept options open")
			case "save-error":
				testassert.False(t, app.Options == nil || panel.report == nil || !panel.dirty || panel.session.Config.Launcher != "foreground", "failed save lost edits or error report")
			case "save":
				saved, err := config.Load(false)
				testassert.False(t, err != nil || saved.Launcher != "foreground" || panel.dirty || panel.report == nil, "save did not persist changes and show its receipt")
				app.View()
				clickOptions(t, app, 0, 0)
				testassert.Nil(t, app.Options, "saved receipt did not close on outside click")
			}
		})
	}
}

func TestPopupDismissalIgnoresInsideAndDrag(t *testing.T) {
	preserveLanguageSelection(t)
	for _, help := range []bool{false, true} {
		t.Run(fmt.Sprintf("help=%v", help), func(t *testing.T) {
			app, panel := openPanel(t)
			if help {
				app.Options = nil
				app.openHelp()
			}
			for _, width := range []int{120, 48} {
				app.Width, app.Height = width, 20
				app.View()
				box := panel.box
				if help {
					box = app.helpBox
				}
				for _, pos := range [][2]int{{box.X, box.Y}, {box.X + box.Width - 1, box.Y + box.Height - 1}, {box.X + 1, box.Y + 1}} {
					clickOptions(t, app, pos[0], pos[1])
				}
				if help {
					clickOptions(t, app, box.X+box.Width/2, box.Y+box.Height/2)
				}
				app.Update(tea.MouseMsg{X: box.X + 1, Y: box.Y + 1, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
				app.Update(tea.MouseMsg{X: 0, Y: 0, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease})
				app.Update(tea.MouseMsg{X: 0, Y: 0, Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
				testassert.False(t, help && !app.Help || !help && app.Options == nil, "inside/border click, drag or wheel dismissed popup")
			}
			if help {
				clickOptions(t, app, 0, 0)
				testassert.False(t, app.Help || app.Options != nil, "outside click failed to close help without fallthrough")
			}
		})
	}
}
