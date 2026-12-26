package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/testassert"
)

func columnTestApp(tasks []Task) *App {
	app := newApp(true, 30, tuiPageContext(),
		func() (BoardPayload, error) { return BoardPayload{}, nil },
		func(string) (Task, error) { return Task{}, nil },
		"light", 5, nil, func(string) (bool, string) { return true, "" })
	app.Width = 80
	app.Height = 30
	app.Model.SetBoard(BoardPayload{Tasks: tasks})
	app.Model.FocusState("todo")
	return app
}

func focusedBody(t *testing.T, app *App, state string) (boardLayout, int, bool) {
	t.Helper()
	panel := layoutPanelForState(app.visibleColumnLayout(), state)
	if panel == nil {
		return boardLayout{}, 0, false
	}
	body := panel.Y
	if !panel.SkipTop {
		body++
	}
	return *panel, body, true
}

func TestColumnWindowKeepsFocusedRowVisible(t *testing.T) {
	tasks := make([]Task, 8)
	for i := range tasks {
		tasks[i] = Task{TaskID: "P" + itoa(i), Title: "plain", State: "todo"}
	}
	model := columnTestApp(tasks).Model
	model.SelectTaskIndex("todo", len(tasks)-1)
	start := cardStartRow(tasks, len(tasks)-1)
	height := cardLineCount(tasks[len(tasks)-1])
	_, scroll := columnWindow(model, "todo", 8)
	testassert.False(t, start < scroll || start+height > scroll+8, "last card not visible")
	_, pinned := columnWindow(model, "todo", 2)
	testassert.Eq(t, pinned, start, "short body must show the title")
}

func TestColumnMouseSelection(t *testing.T) {
	for _, mode := range []string{"plain", "filtered-singleton"} {
		t.Run(mode, func(t *testing.T) {
			task := Task{TaskID: "A", Title: "甲乙abcd" + strings.Repeat("长标题", 30), State: "todo"}
			app := columnTestApp([]Task{task, {TaskID: "B", Title: "other", State: "todo"}})
			if mode == "filtered-singleton" {
				app.Model.Query = "甲"
				app.Model.Normalize()
			}
			panel, body, ok := focusedBody(t, app, "todo")
			testassert.True(t, ok, "todo panel missing")
			startX, width := panel.X+2, panel.Width-4
			for _, point := range []struct{ display, char int }{{0, 0}, {1, 0}, {2, 1}, {4, 2}, {6, 4}} {
				hit := app.boardCardHit(startX+point.display, body)
				testassert.False(t, hit == nil || hit.TaskID != "A" || hit.Line != 0 || hit.Col != point.char || hit.ContentWidth != width, "display %d hit %#v; want char %d width %d", point.display, hit, point.char, width)
			}
			app.MouseAnchor = app.boardCardHit(startX, body)
			app.MouseCursor = app.boardCardHit(startX+6, body)
			testassert.Eq(t, app.extractBoardMouseSelection(), "甲乙abc", "copied text")
			app.MouseCursor = app.boardCardHit(panel.X+panel.Width-2, body)
			testassert.Eq(t, app.extractBoardMouseSelection(), clipText(task.Title, width), "copied clipped title")
		})
	}
}

func TestSelectedCardStaysOneBlock(t *testing.T) {
	useTrueColor(t)
	task := Task{TaskID: "U", Title: "plain", State: "todo"}
	app := columnTestApp([]Task{task})
	app.Model.SelectedIDs["todo"] = task.TaskID
	p := themePalette("light")
	const width = 40
	lines := app.renderCard(p, "todo", task, width, true)
	card := app.boardCardLines(task, width)
	for offset, line := range lines {
		style := cardStyle(p, "todo", offset, true)
		want := style.Render(" " + padLine(clipText(card[offset], width), width) + " ")
		testassert.Eq(t, line, want, "line %d split the selected block", offset)
	}
}

func waitingFlow(reason string) *board.TaskFlow {
	return &board.TaskFlow{
		Role:   board.HandoffRoleStandalone,
		Status: "active",
		Reason: reason,
		Start:  &board.ScheduledStart{State: board.ScheduleWaiting},
	}
}

func TestMixedHeightColumnRenderingAndWindow(t *testing.T) {
	tasks := []Task{
		{TaskID: "T0", Title: "three-0", State: "todo", Type: "Feature", Difficulty: "standard", Risk: "low", Scale: "S"},
		{TaskID: "T1", Title: "four-1", State: "todo", Type: "Feature", Difficulty: "hard", Risk: "medium", Scale: "M", Flow: waitingFlow("awaiting_completion")},
		{TaskID: "T2", Title: "three-2", State: "todo", Type: "Bug", Difficulty: "routine", Risk: "low", Scale: "S"},
		{TaskID: "T3", Title: "four-3", State: "todo", Type: "Chore", Difficulty: "frontier", Risk: "critical", Scale: "L", Flow: waitingFlow("blocked_predecessor")},
		{TaskID: "T4", Title: "three-4", State: "todo", Type: "Research", Difficulty: "hard", Risk: "high", Scale: "M"},
	}
	testassert.Eq(t, columnTotalRows(tasks), 21)
	for i, want := range []int{0, 4, 9, 13, 18} {
		testassert.Eq(t, cardStartRow(tasks, i), want, "start row %d", i)
	}
	app := columnTestApp(tasks)
	app.Height = 30
	panel, _, ok := focusedBody(t, app, "todo")
	testassert.True(t, ok, "todo panel missing")
	rendered := strings.Split(ansi.Strip(app.renderColumnPanel(themePalette("light"), panel, 1)), "\n")
	bodyStart := 0
	if !panel.SkipTop {
		bodyStart = 1
	}
	bodyRows := rendered[bodyStart : bodyStart+columnTotalRows(tasks)]
	for _, blank := range []int{3, 8, 12, 17} {
		inner := strings.Trim(bodyRows[blank], borderVertical+" ")
		testassert.Eq(t, inner, "", "row %d should be blank separator", blank)
	}
	testassert.Contains(t, bodyRows[7], "! awaiting_completion · active · waiting")
	testassert.Contains(t, bodyRows[16], "! blocked_predecessor · active · waiting")

	app.Model.SelectTaskIndex("todo", 1)
	_, scroll := columnWindow(app.Model, "todo", 4)
	testassert.Eq(t, scroll, 4, "4-line card fits in height 4")
	_, pinned := columnWindow(app.Model, "todo", 3)
	testassert.Eq(t, pinned, 4, "4-line card in height 3 pins to title")

	app.Model.MoveFocusEdge(true)
	_, endScroll := columnWindow(app.Model, "todo", 6)
	testassert.Eq(t, app.Model.SelectedIDs["todo"], "T4")
	testassert.False(t, 18 < endScroll || 21 > endScroll+6, "end card not visible at scroll %d", endScroll)

	app.Model.MoveFocusEdge(false)
	_, homeScroll := columnWindow(app.Model, "todo", 6)
	testassert.Eq(t, app.Model.SelectedIDs["todo"], "T0")
	testassert.Eq(t, homeScroll, 0)
}

func TestMixedHeightPaging(t *testing.T) {
	tasks := []Task{
		{TaskID: "T0", Title: "t0", State: "todo"},
		{TaskID: "T1", Title: "t1", State: "todo", Flow: waitingFlow("r1")},
		{TaskID: "T2", Title: "t2", State: "todo", Flow: waitingFlow("r2")},
		{TaskID: "T3", Title: "t3", State: "todo"},
		{TaskID: "T4", Title: "t4", State: "todo", Flow: waitingFlow("r4")},
		{TaskID: "T5", Title: "t5", State: "todo"},
	}
	app := columnTestApp(tasks)
	app.Height = 14
	testassert.Eq(t, app.boardBodyHeight(), 9)
	app.pageFocus(1)
	testassert.Eq(t, app.Model.SelectedIndexes["todo"], 2)
	testassert.Eq(t, app.Model.Scrolls["todo"], 9)
	app.pageFocus(1)
	testassert.Eq(t, app.Model.SelectedIndexes["todo"], 4)
	app.pageFocus(-1)
	testassert.Eq(t, app.Model.SelectedIndexes["todo"], 2)
	app.pageFocus(-1)
	testassert.Eq(t, app.Model.SelectedIndexes["todo"], 1)

	uniform := make([]Task, 10)
	for i := range uniform {
		uniform[i] = Task{TaskID: "U" + itoa(i), Title: "u", State: "todo"}
	}
	uApp := columnTestApp(uniform)
	uApp.Height = 15
	testassert.Eq(t, uApp.boardBodyHeight(), 10)
	uApp.pageFocus(1)
	testassert.Eq(t, uApp.Model.SelectedIndexes["todo"], 2)
	testassert.Eq(t, uApp.Model.Scrolls["todo"], 8)
	uApp.pageFocus(-1)
	testassert.Eq(t, uApp.Model.SelectedIndexes["todo"], 0)
	testassert.Eq(t, uApp.Model.Scrolls["todo"], 0)
}

func TestMixedHeightMouseClickAndDragStatusLine(t *testing.T) {
	tasks := []Task{
		{TaskID: "A", Title: "first", State: "todo"},
		{TaskID: "B", Title: "second", State: "todo", Flow: waitingFlow("awaiting_completion")},
		{TaskID: "C", Title: "third", State: "todo"},
	}
	copied := ""
	app := columnTestApp(tasks)
	app.CopyFn = func(text string) (bool, string) {
		copied = text
		return true, ""
	}
	panel, body, ok := focusedBody(t, app, "todo")
	testassert.True(t, ok, "todo panel missing")
	x := panel.X + 2

	for line := range 3 {
		hit := app.hitBoard(x, body+line)
		testassert.False(t, hit == nil || hit.Kind != "task" || hit.Index != 0 || hit.CardLine != line, "card A line %d: %+v", line, hit)
	}
	blank0 := app.hitBoard(x, body+3)
	testassert.False(t, blank0 == nil || blank0.Kind != "column", "blank after A hit %+v", blank0)
	app.Model.SelectTaskIndex("todo", 0)
	app.handleBoardClick(x, body+3, mouseBtn1Clicked)
	testassert.Eq(t, app.Model.SelectedIDs["todo"], "A", "blank row click changed selection")

	for line := range 4 {
		hit := app.hitBoard(x, body+4+line)
		testassert.False(t, hit == nil || hit.Kind != "task" || hit.Index != 1 || hit.CardLine != line, "card B line %d: %+v", line, hit)
		app.Model.SelectTaskIndex("todo", 0)
		app.handleBoardClick(x, body+4+line, mouseBtn1Clicked)
		testassert.Eq(t, app.Model.SelectedIDs["todo"], "B", "click card B line %d did not select B", line)
	}
	blank1 := app.hitBoard(x, body+8)
	testassert.False(t, blank1 == nil || blank1.Kind != "column", "blank after B hit %+v", blank1)

	hitC := app.hitBoard(x, body+9)
	testassert.False(t, hitC == nil || hitC.Kind != "task" || hitC.Index != 2 || hitC.CardLine != 0, "card C row 0 hit %+v", hitC)

	statusY := body + 7
	app.MouseSelecting = true
	app.MouseAnchor = app.boardCardHit(x, statusY)
	app.MouseCursor = app.boardCardHit(panel.X+panel.Width-3, statusY)
	testassert.False(t, app.MouseAnchor == nil || app.MouseAnchor.TaskID != "B" || app.MouseAnchor.Line != 3, "status anchor %+v", app.MouseAnchor)
	testassert.False(t, app.MouseCursor == nil || app.MouseCursor.Line != 3, "status cursor %+v", app.MouseCursor)
	app.finishMouseSelection()
	testassert.Eq(t, copied, "! awaiting_completion · active · waiting")
}

func TestMixedHeightStackedPanelAndRefresh(t *testing.T) {
	tasks := []Task{
		{TaskID: "B0", Title: "b0", State: "backlog", Flow: waitingFlow("r0")},
		{TaskID: "B1", Title: "b1", State: "backlog"},
		{TaskID: "T0", Title: "t0", State: "todo", Flow: waitingFlow("r1")},
	}
	app := compactLayoutApp(minColumnWidth, 24, tasks)
	testassert.Eq(t, columnBodyLines(app.Model, "backlog"), 8)
	testassert.Eq(t, columnBodyLines(app.Model, "todo"), 4)
	backlogPanel := layoutPanelForState(app.visibleColumnLayout(), "backlog")
	todoPanel := layoutPanelForState(app.visibleColumnLayout(), "todo")
	testassert.False(t, backlogPanel == nil || backlogPanel.BodyHeight < 8, "stacked backlog panel too short: %+v", backlogPanel)
	testassert.False(t, todoPanel == nil || todoPanel.BodyHeight < 4, "stacked todo panel too short: %+v", todoPanel)

	refreshTasks := []Task{
		{TaskID: "R0", Title: "r0", State: "todo"},
		{TaskID: "R1", Title: "r1", State: "todo"},
		{TaskID: "R2", Title: "r2", State: "todo"},
	}
	rApp := columnTestApp(refreshTasks)
	rApp.Model.SelectTaskIndex("todo", 1)
	const bodyHeight = 6
	_, _ = columnWindow(rApp.Model, "todo", bodyHeight)

	grew := []Task{
		{TaskID: "R0", Title: "r0", State: "todo", Flow: waitingFlow("queued")},
		{TaskID: "R1", Title: "r1", State: "todo", Flow: waitingFlow("awaiting_completion")},
		{TaskID: "R2", Title: "r2", State: "todo"},
	}
	testassert.True(t, rApp.Model.SetBoard(BoardPayload{Tasks: grew}))
	testassert.Eq(t, rApp.Model.SelectedIDs["todo"], "R1")
	_, scroll := columnWindow(rApp.Model, "todo", bodyHeight)
	start, height := cardStartRow(grew, 1), cardLineCount(grew[1])
	testassert.False(t, start < scroll || start+height > scroll+bodyHeight, "grew: selected R1 [%d,%d) not in [%d,%d)", start, start+height, scroll, scroll+bodyHeight)

	shrunk := []Task{
		{TaskID: "R0", Title: "r0", State: "todo"},
		{TaskID: "R1", Title: "r1", State: "todo"},
		{TaskID: "R2", Title: "r2", State: "todo"},
	}
	testassert.True(t, rApp.Model.SetBoard(BoardPayload{Tasks: shrunk}))
	testassert.Eq(t, rApp.Model.SelectedIDs["todo"], "R1")
	_, scroll = columnWindow(rApp.Model, "todo", bodyHeight)
	start, height = cardStartRow(shrunk, 1), cardLineCount(shrunk[1])
	testassert.False(t, start < scroll || start+height > scroll+bodyHeight, "shrunk: selected R1 [%d,%d) not in [%d,%d)", start, start+height, scroll, scroll+bodyHeight)
}
