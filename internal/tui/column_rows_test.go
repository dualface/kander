package tui

import (
	"strings"
	"testing"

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
	start := (len(tasks) - 1) * cardHeight
	_, scroll := columnWindow(model, "todo", 8)
	testassert.False(t, start < scroll || start+cardHeight-1 > scroll+8, "last card not visible")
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
