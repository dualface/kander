package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/internal/testassert"
)

func paneTestContext() pageContext {
	return pageContext{
		StateLabels: map[string]string{
			"backlog": "backlog", "todo": "todo", "working": "working",
			"review": "review", "done": "done",
		},
		Empty: "empty",
	}
}

func makeStateTasks(counts map[string]int, order []string) []Task {
	var tasks []Task
	for _, state := range order {
		for index := range counts[state] {
			tasks = append(tasks, Task{
				TaskID: state + "-" + itoa(index),
				Title:  state + " task " + itoa(index),
				State:  state,
			})
		}
	}
	return tasks
}

func newTestBoardPane(states []string, tasks []Task, rect boardRect) boardPane {
	model := newBoardModel(false)
	model.AllowedStates = slices.Clone(states)
	model.SetBoard(BoardPayload{Tasks: tasks})
	return boardPane{
		Model:          model,
		States:         slices.Clone(states),
		Rect:           rect,
		Columns:        5,
		MinColumnWidth: 44,
		Compact:        true,
		Single:         false,
		Context:        paneTestContext(),
	}
}

func TestBoardModelAllowedStates(t *testing.T) {
	model := newBoardModel(false)
	model.SetBoard(BoardPayload{Tasks: []Task{
		{TaskID: "h1", Title: "handed", State: "handed_off"},
		{TaskID: "d1", Title: "done", State: "done"},
	}})
	testassert.DeepEq(t, model.States(), []string{"backlog", "todo", "working", "handed_off", "review", "done"})

	subset := []string{"backlog", "todo", "working", "review"}
	model.AllowedStates = subset
	model.ShowArchived = true
	testassert.DeepEq(t, model.States(), subset)
	model.Normalize()
	testassert.Eq(t, model.CurrentState(), "backlog")
}

func TestBoardPaneCompactFourStateLayout(t *testing.T) {
	states := []string{"backlog", "todo", "working", "review"}
	tasks := makeStateTasks(map[string]int{
		"backlog": 12,
		"todo":    3,
		"working": 2,
		"review":  1,
		"done":    4,
	}, []string{"backlog", "todo", "working", "review", "done"})
	pane := newTestBoardPane(states, tasks, boardRect{X: 0, Y: 0, Width: 96, Height: 29})

	layout := pane.layout()
	testassert.Len(t, layout, 4, "visible panels")
	gotStates := make([]string, len(layout))
	gotColumns := make([]int, len(layout))
	gotHeights := make([]int, len(layout))
	for i, panel := range layout {
		gotStates[i] = panel.State
		gotColumns[i] = panel.VisualColumn
		gotHeights[i] = panel.Height
	}
	testassert.DeepEq(t, gotStates, states)
	testassert.DeepEq(t, gotColumns, []int{0, 1, 1, 1})
	testassert.DeepEq(t, gotHeights, []int{29, 13, 10, 6})

	pane.Model.SelectTaskIndex("todo", 2)
	pane.moveTask(1)
	testassert.Eq(t, pane.Model.CurrentState(), "working")
	testassert.Eq(t, pane.Model.SelectedIDs["working"], "working-0")
	pane.moveTask(-1)
	testassert.Eq(t, pane.Model.CurrentState(), "todo")
	testassert.Eq(t, pane.Model.SelectedIDs["todo"], "todo-2")

	pane.Model.SelectTaskIndex("backlog", 0)
	pane.pageFocus(1)
	testassert.True(t, pane.Model.SelectedIndexes["backlog"] > 0, "backlog paged forward")
}

func TestBoardPaneOffsetCoordinatesAndHitTesting(t *testing.T) {
	states := []string{"backlog", "todo", "working", "review"}
	tasks := makeStateTasks(map[string]int{
		"backlog": 12,
		"todo":    3,
		"working": 2,
		"review":  1,
	}, states)
	origin := newTestBoardPane(states, tasks, boardRect{X: 0, Y: 0, Width: 96, Height: 29})
	offsetX, offsetY := 12, 5
	shifted := newTestBoardPane(states, tasks, boardRect{X: offsetX, Y: offsetY, Width: 96, Height: 29})

	baseLayout := origin.layout()
	shiftedLayout := shifted.layout()
	testassert.Len(t, shiftedLayout, len(baseLayout))
	for i := range baseLayout {
		testassert.Eq(t, shiftedLayout[i].State, baseLayout[i].State)
		testassert.Eq(t, shiftedLayout[i].X, baseLayout[i].X+offsetX)
		testassert.Eq(t, shiftedLayout[i].Y, baseLayout[i].Y+offsetY)
		testassert.Eq(t, shiftedLayout[i].Width, baseLayout[i].Width)
		testassert.Eq(t, shiftedLayout[i].Height, baseLayout[i].Height)
		testassert.Eq(t, shiftedLayout[i].BodyHeight, baseLayout[i].BodyHeight)
	}

	rendered, visible := shifted.render(themePalette("dark"))
	testassert.Eq(t, visible, 4)
	lines := strings.Split(ansi.Strip(rendered), "\n")
	testassert.Len(t, lines, 29)

	for _, panel := range shiftedLayout {
		bodyStartY := panel.Y + 1
		hit := shifted.hitBoard(panel.X+2, bodyStartY)
		testassert.False(t, hit == nil || hit.Kind != "task" || hit.State != panel.State || hit.Index != 0, "hit=%+v panel=%+v", hit, panel)
		testassert.Eq(t, shifted.hitColumnAt(panel.X+2, bodyStartY), panel.State)
		sel := shifted.cardHit(panel.X+2, bodyStartY)
		testassert.False(t, sel == nil || sel.TaskID != panel.State+"-0", "sel=%+v panel=%+v", sel, panel)

		relY := bodyStartY - offsetY
		relX := panel.X - offsetX
		segment := sliceRunes(lines[relY], relX, relX+panel.Width)
		testassert.Contains(t, segment, panel.State+" task 0")
	}

	testassert.True(t, shifted.hitBoard(offsetX-1, offsetY+1) == nil, "left of rect should miss")
	testassert.True(t, shifted.hitBoard(offsetX+2, offsetY-1) == nil, "above rect should miss")
	testassert.Eq(t, shifted.hitColumnAt(offsetX-1, offsetY+1), "")

	narrow := newTestBoardPane(states, tasks, boardRect{X: 7, Y: 4, Width: 48, Height: 20})
	cells := narrow.columnTabCells()
	testassert.True(t, len(cells) > 0, "narrow pane should have tab cells")
	testassert.Eq(t, cells[0].x, 7)
	todoCell := tabCellByState(t, cells, "todo")
	testassert.Eq(t, narrow.hitColumnStrip(todoCell.x+todoCell.width/2, 4), "todo")
	testassert.Eq(t, narrow.hitColumnStrip(todoCell.x+todoCell.width/2, 3), "")
}

func TestBoardPaneMinHeight(t *testing.T) {
	states := []string{"backlog", "todo", "working", "review"}
	tasks := makeStateTasks(map[string]int{
		"backlog": 1,
		"todo":    2,
		"working": 0,
		"review":  0,
	}, states)
	pane := newTestBoardPane(states, tasks, boardRect{X: 0, Y: 0, Width: 96, Height: 0})
	pane.Model.ColumnOffset = 1

	testassert.Eq(t, pane.minHeight(40), 14)
	testassert.Eq(t, pane.Model.ColumnOffset, 1, "minHeight must not mutate ColumnOffset")
	testassert.Eq(t, pane.minHeight(10), 10, "minHeight must cap at maxHeight")

	pane.Rect.Height = 14
	layout := pane.layout()
	testassert.Len(t, layout, 4)
	for _, panel := range layout {
		testassert.True(t, panel.BodyHeight >= columnBodyLines(pane.Model, panel.State), "panel %s truncated: body=%d need=%d", panel.State, panel.BodyHeight, columnBodyLines(pane.Model, panel.State))
	}
}

func TestBoardPaneIsolatedAgentStatusLookup(t *testing.T) {
	states := []string{"working", "review"}
	tasks := []Task{
		{TaskID: "20270101-same-a", Title: "Alpha task", State: "working", Window: "herdr-core:w1"},
		{TaskID: "20270101-same-b", Title: "Beta task", State: "working", Window: "herdr-core:w2"},
	}
	paneA := newTestBoardPane(states, tasks, boardRect{X: 0, Y: 0, Width: 96, Height: 16})
	paneA.AgentStatus = func(task Task) (agentStatus, bool) {
		if task.TaskID == "20270101-same-a" {
			return agentStatus{class: agentBlocked, window: task.Window}, true
		}
		return agentStatus{class: agentWorking, window: task.Window}, true
	}
	paneB := newTestBoardPane(states, tasks, boardRect{X: 0, Y: 0, Width: 96, Height: 16})
	paneB.AgentStatus = func(task Task) (agentStatus, bool) {
		if task.TaskID == "20270101-same-a" {
			return agentStatus{class: agentWaiting, window: task.Window}, true
		}
		return agentStatus{}, false
	}

	pal := themePalette("dark")
	outA, _ := paneA.render(pal)
	plainA := ansi.Strip(outA)
	outB, _ := paneB.render(pal)
	plainB := ansi.Strip(outB)

	testassert.Contains(t, plainA, "working 2 !1")
	testassert.Contains(t, plainA, "! Alpha task")
	testassert.Contains(t, plainA, "◐ Beta task")

	testassert.Contains(t, plainB, "working 2 ")
	testassert.NotContains(t, plainB, "!1")
	testassert.Contains(t, plainB, "○ Alpha task")
	testassert.NotContains(t, plainB, "◐ Beta task")
}

func TestBoardPaneCustomStatesAndEmptyStateLists(t *testing.T) {
	model := newBoardModel(false)
	model.SetBoard(BoardPayload{Tasks: []Task{
		{TaskID: "A0", Title: "Archived 0", State: "archived"},
		{TaskID: "A1", Title: "Archived 1", State: "archived"},
	}})
	pane := boardPane{
		Model:          model,
		States:         []string{"archived"},
		Rect:           boardRect{X: 0, Y: 0, Width: 96, Height: 14},
		Columns:        5,
		MinColumnWidth: 44,
		Compact:        true,
		Context:        paneTestContext(),
	}
	pane.moveTask(1)
	testassert.Eq(t, model.SelectedIDs["archived"], "A1")

	pane.moveTask(-1)
	testassert.Eq(t, model.SelectedIDs["archived"], "A0")

	pane.pageFocus(1)
	testassert.Eq(t, model.SelectedIDs["archived"], "A1")

	emptyPane := boardPane{
		Model:          model,
		States:         []string{},
		Rect:           boardRect{X: 0, Y: 0, Width: 96, Height: 14},
		Columns:        5,
		MinColumnWidth: 44,
		Compact:        true,
		Context:        paneTestContext(),
	}
	testassert.Len(t, emptyPane.layout(), 0)
	testassert.Eq(t, emptyPane.minHeight(40), 0)

	emptyModel := newBoardModel(false)
	emptyModel.AllowedStates = []string{}
	emptyModel.SetBoard(BoardPayload{Tasks: []Task{
		{TaskID: "B0", Title: "Backlog 0", State: "backlog"},
	}})
	emptyModelPane := boardPane{
		Model:          emptyModel,
		Rect:           boardRect{X: 0, Y: 0, Width: 96, Height: 14},
		Columns:        5,
		MinColumnWidth: 44,
		Compact:        true,
		Context:        paneTestContext(),
	}
	testassert.Len(t, emptyModelPane.layout(), 0)
	testassert.Eq(t, emptyModelPane.minHeight(40), 0)
}

func TestBoardPaneWheelStaysInPanelWhileKeyCrossesStack(t *testing.T) {
	tasks := []Task{
		{TaskID: "T0", Title: "todo 0", State: "todo"},
		{TaskID: "T1", Title: "todo 1", State: "todo"},
		{TaskID: "W0", Title: "working 0", State: "working"},
	}
	app := compactLayoutApp(minColumnWidth*3+2, 40, tasks)
	todoPanel := layoutPanelForState(app.visibleColumnLayout(), "todo")
	workingPanel := layoutPanelForState(app.visibleColumnLayout(), "working")
	testassert.False(t, todoPanel == nil || workingPanel == nil || todoPanel.VisualColumn != workingPanel.VisualColumn, "todo and working should stack in same column")

	app.Model.SelectTaskIndex("todo", 0)
	x, y := todoPanel.X+2, todoPanel.Y+1
	app.HandleMouse(x, y, mouseBtn5Pressed)
	assertFocus(t, app, "todo", "T1")

	app.HandleMouse(x, y, mouseBtn5Pressed)
	assertFocus(t, app, "todo", "T1")

	app.handleBoardKey("down")
	assertFocus(t, app, "working", "W0")
}

func TestBoardPaneCustomStatesCrossPanelFocus(t *testing.T) {
	newCustomPane := func() (*BoardModel, boardPane) {
		model := newBoardModel(false)
		model.SetBoard(BoardPayload{Tasks: []Task{
			{TaskID: "T0", Title: "Todo 0", State: "todo"},
			{TaskID: "A0", Title: "Archived 0", State: "archived"},
			{TaskID: "A1", Title: "Archived 1", State: "archived"},
		}})
		model.FocusState("todo")
		pane := boardPane{
			Model:          model,
			States:         []string{"todo", "archived"},
			Rect:           boardRect{X: 0, Y: 0, Width: 80, Height: 30},
			Columns:        5,
			MinColumnWidth: 44,
			Compact:        true,
			Context: pageContext{
				StateLabels: map[string]string{"todo": "todo", "archived": "archived"},
				Empty:       "empty",
			},
		}
		return model, pane
	}

	useTrueColor(t)
	pal := themePalette("dark")
	model, pane := newCustomPane()
	layout := pane.layout()
	testassert.Len(t, layout, 2)
	testassert.Eq(t, layout[0].VisualColumn, 0)
	testassert.Eq(t, layout[1].VisualColumn, 0)

	pane.moveTask(1)
	testassert.Eq(t, pane.currentState(pane.states()), "archived")
	testassert.Eq(t, model.SelectedIDs["archived"], "A0")
	renderedA0, _ := pane.render(pal)
	wantA0 := pane.renderCard(pal, "archived", model.TasksFor("archived")[0], max(1, layout[1].Width-panelChrome), true)[0]
	testassert.Contains(t, renderedA0, wantA0)

	pane.pageFocus(1)
	testassert.Eq(t, pane.currentState(pane.states()), "archived")
	testassert.Eq(t, model.SelectedIDs["archived"], "A1")
	renderedA1, _ := pane.render(pal)
	wantA1 := pane.renderCard(pal, "archived", model.TasksFor("archived")[1], max(1, layout[1].Width-panelChrome), true)[0]
	testassert.Contains(t, renderedA1, wantA1)

	model2, pane2 := newCustomPane()
	archivedPanel := layoutPanelForState(pane2.layout(), "archived")
	testassert.True(t, archivedPanel != nil, "archived panel missing")
	pane2.scrollAt(archivedPanel.X+2, archivedPanel.Y+1, 1)
	testassert.Eq(t, pane2.currentState(pane2.states()), "archived")
	testassert.Eq(t, model2.SelectedIDs["archived"], "A1")
	renderedScroll, _ := pane2.render(pal)
	wantScrollA1 := pane2.renderCard(pal, "archived", model2.TasksFor("archived")[1], max(1, archivedPanel.Width-panelChrome), true)[0]
	testassert.Contains(t, renderedScroll, wantScrollA1)
}
