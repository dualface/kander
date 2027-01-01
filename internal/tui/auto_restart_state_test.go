package tui

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func longDetailDocument(lineCount int) string {
	var b strings.Builder
	b.WriteString("# Long Task\n\n")
	for i := range lineCount {
		b.WriteString("- Line ")
		b.WriteString(strconv.Itoa(i + 1))
		b.WriteByte('\n')
	}
	return b.String()
}

func runDetailReadCmd(t *testing.T, app *App) {
	t.Helper()
	cmd := app.takeDetailRead()
	testassert.NotNil(t, cmd)
	msg := cmd().(workMsg)
	app.applyWork(msg.payload)
}

func TestAutoRestartRestoredDetailCursor(t *testing.T) {
	home := t.TempDir()
	cfg := autoRestartConfig{ClientHome: home, RunningVersion: "2.1.1", Mode: autoRestartModeExec}
	doc := longDetailDocument(80)

	newLongApp := func(t *testing.T) *App {
		t.Helper()
		app, _ := newAutoRestartTestApp(t, cfg)
		app.GetTask = func(id string) (Task, error) {
			for _, task := range app.Model.Tasks {
				if task.TaskID == id {
					task.Document = doc
					return task, nil
				}
			}
			return Task{}, errors.New("not found")
		}
		return app
	}

	t.Run("restores cursor to scroll line and keeps viewport on j", func(t *testing.T) {
		app := newLongApp(t)
		app.applyRestartState(&tuiRestartState{
			Schema:       restartStateSchema,
			View:         "detail",
			DetailTaskID: "20270101-working-task",
			DetailScroll: 20,
		})
		runDetailReadCmd(t, app)
		testassert.Eq(t, app.DetailScroll, 20)
		testassert.Eq(t, app.DetailCursor, [2]int{20, 0})

		app.HandleKey("j")
		testassert.Eq(t, app.DetailCursor, [2]int{21, 0})
		testassert.Eq(t, app.DetailScroll, 20)
	})

	t.Run("clamps oversized restored scroll and keeps cursor visible", func(t *testing.T) {
		app := newLongApp(t)
		app.applyRestartState(&tuiRestartState{
			Schema:       restartStateSchema,
			View:         "detail",
			DetailTaskID: "20270101-working-task",
			DetailScroll: 500,
		})
		runDetailReadCmd(t, app)
		body := app.detailBodyHeight()
		maxScroll := max(0, len(app.detailLines())-body)
		testassert.True(t, maxScroll > 0)
		testassert.Eq(t, app.DetailScroll, maxScroll)
		testassert.True(t, app.DetailCursor[0] >= app.DetailScroll && app.DetailCursor[0] < app.DetailScroll+body)
	})

	t.Run("aligns cursor only once after restore", func(t *testing.T) {
		app := newLongApp(t)
		app.applyRestartState(&tuiRestartState{
			Schema:       restartStateSchema,
			View:         "detail",
			DetailTaskID: "20270101-working-task",
			DetailScroll: 20,
		})
		runDetailReadCmd(t, app)
		testassert.Eq(t, app.DetailCursor, [2]int{20, 0})
		testassert.Eq(t, app.DetailScroll, 20)

		app.DetailCursor = [2]int{2, 0}
		app.requestDetailRead("20270101-working-task")
		runDetailReadCmd(t, app)
		testassert.Eq(t, app.DetailCursor, [2]int{2, 0})
		testassert.Eq(t, app.DetailScroll, 20)
	})

	t.Run("openDetail keeps cursor and scroll at origin", func(t *testing.T) {
		app := newLongApp(t)
		app.Model.FocusState("todo")
		app.applyRestartState(&tuiRestartState{
			Schema:       restartStateSchema,
			View:         "detail",
			DetailTaskID: "20270101-working-task",
			DetailScroll: 20,
		})
		app.closeDetail()
		app.openDetail()
		testassert.NotNil(t, app.Detail)
		runDetailReadCmd(t, app)
		testassert.Eq(t, app.DetailCursor, [2]int{0, 0})
		testassert.Eq(t, app.DetailScroll, 0)
	})
}
