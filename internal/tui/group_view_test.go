package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/muesli/termenv"
)

func clusterTasks() []Task {
	return []Task{
		{TaskID: "A", Title: "alpha", State: "todo", TaskGroup: "20260930-g1"},
		{TaskID: "B", Title: "beta", State: "todo"},
		{TaskID: "C", Title: "gamma", State: "todo", TaskGroup: "20260930-g1"},
		{TaskID: "solo", Title: "only", State: "working", TaskGroup: "20260930-g1"},
	}
}

func collapseModel(tasks []Task) *BoardModel {
	model := newBoardModel(false)
	model.SetBoard(BoardPayload{Tasks: tasks})
	model.FocusState("todo")
	return model
}

func collapseApp(tasks []Task) *App {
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

func renderStateColumn(t *testing.T, model *BoardModel, state string) string {
	t.Helper()
	app := newApp(true, 30, tuiPageContext(),
		func() (BoardPayload, error) { return BoardPayload{}, nil },
		func(string) (Task, error) { return Task{}, nil },
		"light", 5, nil, nil)
	app.Model = model
	app.Model.FocusState(state)
	body := len(columnRows(model, state))
	if body < 1 {
		body = 1
	}
	return app.renderColumnPanel(themePalette("light"), boardLayout{
		State: state, Width: 44, Height: body + 2, BodyHeight: body,
		FirstVisual: true, LastVisual: true,
	}, 1)
}

func columnPlain(t *testing.T, model *BoardModel, state string) string {
	t.Helper()
	return ansi.Strip(renderStateColumn(t, model, state))
}

func TestGroupHeaderStartsExpanded(t *testing.T) {
	model := collapseModel(clusterTasks())
	testassert.Eq(t, len(model.Collapsed), 0, "flag stored before a collapse: %v", model.Collapsed)
	rows := columnRows(model, "todo")
	testassert.False(t, len(rows) == 0 || rows[0].kind != "header" || rows[0].group != "20260930-g1", "first row %#v", rows)
	want := []string{"header", "card", "card", "card", "gap", "card", "card", "card", "gap", "card", "card", "card", "gap"}
	if len(rows) != len(want) {
		t.Fatalf("rows %d want %d", len(rows), len(want))
	}
	for i, kind := range want {
		if rows[i].kind != kind {
			t.Fatalf("row %d %s want %s", i, rows[i].kind, kind)
		}
	}
	testassert.False(t, !rows[4].rail || rows[8].rail, "rail gaps header-to-member %#v", rows)
	plain := columnPlain(t, model, "todo")
	testassert.False(t, !strings.Contains(plain, "▾") || strings.Contains(plain, "▸"), "twistie:\n%s", plain)
	for _, id := range []string{"A", "C", "B"} {
		testassert.Contains(t, plain, id, "missing %s\n%s", id, plain)
	}
	working := columnRows(model, "working")
	for _, row := range working {
		testassert.NotEq(t, row.kind, "header", "singleton column drew a header")
	}
	testassert.Contains(t, columnPlain(t, model, "working"), "solo", "singleton card missing")
	if !strings.Contains(strings.Split(plain, "\n")[0], " 3 ") {
		t.Fatalf("badge %q", strings.Split(plain, "\n")[0])
	}
}

func TestGroupHeaderTextWithoutRail(t *testing.T) {
	previous := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(previous) })

	text := groupHeaderText(compactGroup("20260930-g1"), 2, 40, false)
	testassert.False(t, displayWidth(text) != 40 || !strings.HasPrefix(text, "▾ ") || !strings.HasSuffix(text, "2") || !strings.Contains(text, "g1"), "header text %q", text)
	narrow := groupHeaderText("group-name", 12, 4, true)
	testassert.False(t, displayWidth(narrow) != 4 || !strings.HasSuffix(narrow, "12"), "narrow header %q", narrow)

	model := collapseModel(clusterTasks())
	app := newApp(true, 30, tuiPageContext(),
		func() (BoardPayload, error) { return BoardPayload{}, nil },
		func(string) (Task, error) { return Task{}, nil },
		"light", 5, nil, nil)
	app.Model = model
	app.Model.FocusState("todo")
	plain := ansi.Strip(renderStateColumn(t, model, "todo"))
	testassert.Contains(t, plain, text, "rendered header missing %q\n%s", text, plain)
	testassert.NotContains(t, plain, "20260930-g1", "raw group id leaked")
	model.HeaderFocus["todo"] = "20260930-g1"
	p := themePalette("light")
	for _, collapsed := range []bool{false, true} {
		model.Collapsed["20260930-g1"] = collapsed
		header := app.renderGroupHeader(p, "todo", "20260930-g1", 2, 40, true)
		want := cardStyle(p, "todo", 0, true).Render(" " + groupHeaderText("g1", 2, 40, collapsed) + " ")
		testassert.False(t, header != want || strings.Contains(ansi.Strip(header), "│"), "collapsed=%v header style or rail: %q", collapsed, header)
	}
}

func TestCollapseHidesOnlyClusteredColumn(t *testing.T) {
	model := collapseModel(clusterTasks())
	model.SelectTaskIndex("todo", 0)
	model.ToggleCollapsed("20260930-g1")
	testassert.True(t, model.Collapsed["20260930-g1"], "collapse flag was not stored")
	if model.HeaderFocus["todo"] != "20260930-g1" {
		t.Fatalf("focus %q", model.HeaderFocus["todo"])
	}
	if model.HeaderFocus["working"] != "" || model.SelectedIDs["working"] != "solo" {
		t.Fatalf("working focus header %q card %q", model.HeaderFocus["working"], model.SelectedIDs["working"])
	}
	todo := columnPlain(t, model, "todo")
	testassert.False(t, strings.Contains(todo, "\nA") || strings.Contains(todo, " A") || strings.Contains(todo, "C"), "collapsed members still drawn:\n%s", todo)
	testassert.False(t, !strings.Contains(todo, "▸") || strings.Contains(todo, "▾"), "collapsed twistie:\n%s", todo)
	testassert.Contains(t, todo, "B", "plain card hidden with the cluster")
	working := columnPlain(t, model, "working")
	testassert.False(t, !strings.Contains(working, "solo") || strings.Contains(working, "▸") || strings.Contains(working, "▾"), "singleton changed:\n%s", working)
	model.ToggleCollapsed("20260930-g1")
	model.FocusState("todo")
	testassert.False(t, model.Collapsed["20260930-g1"], "expand removed the remembered flag value")
	testassert.HasKey(t, model.Collapsed, "20260930-g1", "expand dropped the flag")
	if model.HeaderFocus["todo"] != "20260930-g1" || model.SelectedTask() != nil {
		t.Fatalf("header %q task %#v", model.HeaderFocus["todo"], model.SelectedTask())
	}
	testassert.Contains(t, columnPlain(t, model, "todo"), "A", "expand did not draw members")
}

func TestGroupHeaderKeys(t *testing.T) {
	app := collapseApp(clusterTasks())
	app.Model.MoveFocusEdge(false)
	testassert.Eq(t, app.Model.focusedHeaderGroup("todo"), "20260930-g1", "home did not land on the header")
	app.handleBoardKey("enter")
	testassert.False(t, !app.Model.Collapsed["20260930-g1"] || app.Detail != nil, "enter on a header should collapse without opening detail")
	app.handleBoardKey(" ")
	testassert.False(t, app.Model.Collapsed["20260930-g1"] || app.Detail != nil, "space on a header should expand without opening detail")
	app.handleBoardKey("j")
	if app.Model.SelectedTask() == nil || app.Model.SelectedTask().TaskID != "A" {
		t.Fatalf("j from header = %#v", app.Model.SelectedTask())
	}
	app.handleBoardKey(" ")
	testassert.False(t, app.Model.Collapsed["20260930-g1"] || app.Detail != nil, "space on a card changed the group or opened detail")
	app.handleBoardKey("z")
	testassert.False(t, !app.Model.Collapsed["20260930-g1"] || app.Model.focusedHeaderGroup("todo") != "20260930-g1", "z on a member did not collapse to the header")
	app.handleBoardKey("j")
	if app.Model.SelectedTask() == nil || app.Model.SelectedTask().TaskID != "B" {
		t.Fatalf("j skipped to %#v", app.Model.SelectedTask())
	}
	app.handleBoardKey("k")
	testassert.Eq(t, app.Model.focusedHeaderGroup("todo"), "20260930-g1", "k did not return to the collapsed header")
	app.HandleMouse(8, 8, mouseBtn5Pressed)
	if app.Model.SelectedTask() == nil || app.Model.SelectedTask().TaskID != "B" {
		t.Fatalf("wheel skipped to %#v", app.Model.SelectedTask())
	}
	app.handleBoardKey("k")
	app.Model.SelectTaskIndex("todo", 2)
	before := app.Model.Collapsed["20260930-g1"]
	app.handleBoardKey("z")
	testassert.False(t, app.Model.Collapsed["20260930-g1"] != before || app.Model.SelectedIDs["todo"] != "B", "z on a plain card toggled the group")
	app.Model.MoveFocusEdge(false)
	copied := ""
	app.CopyFn = func(text string) (bool, string) {
		copied = text
		return true, ""
	}
	app.handleBoardKey("y")
	testassert.False(t, copied != "20260930-g1" || app.CopyNotice == "", "header y copied %q notice %q", copied, app.CopyNotice)
	app.handleBoardKey("m")
	testassert.Nil(t, app.TaskActions, "header m opened the task menu")
	app.handleBoardKey("j")
	app.handleBoardKey("y")
	testassert.Eq(t, copied, "B", "card y copied %q", copied)
	app.handleBoardKey("k")
	app.handleBoardKey("enter")
	testassert.Nil(t, app.Detail, "enter on a header opened detail")
}

func TestGroupHeaderClickAndDoubleClick(t *testing.T) {
	app := collapseApp(clusterTasks())
	panel, body, ok := focusedBody(t, app, "todo")
	testassert.True(t, ok, "todo panel missing")
	x := panel.X + 4
	headerY := body
	when := time.Unix(1_700_000_100, 0)
	when = releaseClick(app, x, headerY, when)
	testassert.False(t, !app.Model.Collapsed["20260930-g1"] || app.Detail != nil || app.Model.focusedHeaderGroup("todo") != "20260930-g1", "single click should focus and collapse once")
	when = releaseClick(app, x, headerY, when)
	testassert.False(t, !app.Model.Collapsed["20260930-g1"] || app.Detail != nil, "the double-click release toggled again or opened detail")
	when = when.Add(600 * time.Millisecond)
	when = releaseClick(app, x, headerY, when)
	when = releaseClick(app, x, headerY, when)
	if app.Model.Collapsed["20260930-g1"] || app.Detail != nil {
		t.Fatalf("second double-click collapsed=%v detail=%v", app.Model.Collapsed["20260930-g1"], app.Detail != nil)
	}

	rows := columnRows(app.Model, "todo")
	cardY := -1
	for i, row := range rows {
		if row.kind == "card" && row.cardLine == 0 && row.task == 0 {
			cardY = body + i
		}
	}
	testassert.False(t, cardY < 0, "member line missing")
	releaseClick(app, x, cardY, when.Add(time.Second))
	if app.Model.Collapsed["20260930-g1"] || app.Detail != nil || app.Model.SelectedIDs["todo"] != "A" {
		t.Fatalf("member click collapsed=%v detail=%v id=%s", app.Model.Collapsed["20260930-g1"], app.Detail != nil, app.Model.SelectedIDs["todo"])
	}
	gapY := -1
	for i, row := range rows {
		if row.kind == "gap" && row.rail {
			gapY = body + i
			break
		}
	}
	hit := app.hitBoard(x, gapY)
	testassert.False(t, hit == nil || hit.Kind != "column", "rail gap hit %#v", hit)
}

func TestSearchDrawsCollapsedGroupExpanded(t *testing.T) {
	model := collapseModel(clusterTasks())
	model.SelectTaskIndex("todo", 0)
	model.ToggleCollapsed("20260930-g1")
	model.Query = "a"
	model.Normalize()
	testassert.True(t, model.Collapsed["20260930-g1"], "search cleared the flag")
	plain := columnPlain(t, model, "todo")
	testassert.False(t, !strings.Contains(plain, "A") || !strings.Contains(plain, "C") || !strings.Contains(plain, "▾"), "search did not draw the cluster:\n%s", plain)
	model.SelectTaskIndex("todo", 0)
	model.Query = ""
	model.Normalize()
	testassert.Eq(t, model.focusedHeaderGroup("todo"), "20260930-g1", "clearing search left focus on a hidden member")
	hidden := columnPlain(t, model, "todo")
	testassert.False(t, strings.Contains(hidden, "A") || strings.Contains(hidden, "C") || !strings.Contains(hidden, "▸"), "cleared search still draws members:\n%s", hidden)
	if !strings.Contains(strings.Split(hidden, "\n")[0], " 3 ") {
		t.Fatalf("badge lost a hidden card: %q", strings.Split(hidden, "\n")[0])
	}
}

func TestCollapseFlagSurvivesRefresh(t *testing.T) {
	app := collapseApp(clusterTasks())
	writes := 0
	app.PersistColumns = func(int) (config.TUI, error) {
		writes++
		return config.TUI{}, nil
	}
	app.Model.SelectTaskIndex("todo", 0)
	app.handleBoardKey("z")
	testassert.Eq(t, writes, 0, "toggle wrote config %d times", writes)
	testassert.True(t, app.Model.Collapsed["20260930-g1"], "flag missing")
	app.Model.SetBoard(BoardPayload{Tasks: []Task{
		{TaskID: "N1", Title: "next", State: "todo", TaskGroup: "20260930-g1"},
		{TaskID: "N2", Title: "next-2", State: "todo", TaskGroup: "20260930-g1"},
	}})
	testassert.True(t, app.Model.Collapsed["20260930-g1"], "SetBoard cleared the flag")
	plain := columnPlain(t, app.Model, "todo")
	testassert.False(t, strings.Contains(plain, "N1") || strings.Contains(plain, "N2"), "new cards ignored the flag:\n%s", plain)
	app.Model.ToggleArchived()
	testassert.True(t, app.Model.Collapsed["20260930-g1"], "archived toggle cleared the flag")
}

func TestColumnWindowKeepsFocusedRowVisible(t *testing.T) {
	tasks := make([]Task, 0, 8)
	for i := range 6 {
		tasks = append(tasks, Task{TaskID: "P" + itoa(i), Title: "plain", State: "todo"})
	}
	tasks = append(tasks,
		Task{TaskID: "M1", Title: "member", State: "todo", TaskGroup: "20260930-g1"},
		Task{TaskID: "M2", Title: "member-2", State: "todo", TaskGroup: "20260930-g1"},
	)
	model := collapseModel(tasks)
	model.SelectTaskIndex("todo", len(model.TasksFor("todo"))-1)
	rows := columnRows(model, "todo")
	stops := focusStops(rows)
	var card focusStop
	for _, stop := range stops {
		if stop.kind == "card" && stop.task == len(model.TasksFor("todo"))-1 {
			card = stop
		}
	}
	_, scroll := columnWindow(model, "todo", 8)
	testassert.False(t, card.start < scroll || card.start+card.height > scroll+8, "card start %d height %d scroll %d", card.start, card.height, scroll)
	model.FocusGroupHeader("todo", "20260930-g1")
	_, scroll = columnWindow(model, "todo", 5)
	header := -1
	for i, row := range columnRows(model, "todo") {
		if row.kind == "header" {
			header = i
		}
	}
	testassert.False(t, header < scroll || header >= scroll+5, "header %d scroll %d", header, scroll)
	model.SelectTaskIndex("todo", len(model.TasksFor("todo"))-1)
	_, pinned := columnWindow(model, "todo", 2)
	testassert.Eq(t, pinned, card.start, "short body pinned %d want %d", pinned, card.start)
}

func TestArchivedClusterCollapses(t *testing.T) {
	model := newBoardModel(false)
	model.ShowArchived = true
	model.SetBoard(BoardPayload{Tasks: []Task{
		{TaskID: "AR1", Title: "arch one", State: "archived", TaskGroup: "20260930-arch"},
		{TaskID: "AR2", Title: "arch two", State: "archived", TaskGroup: "20260930-arch"},
	}})
	model.FocusState("archived")
	rows := columnRows(model, "archived")
	testassert.False(t, len(rows) == 0 || rows[0].kind != "header", "archived cluster has no header")
	plain := columnPlain(t, model, "archived")
	testassert.False(t, !strings.Contains(plain, "▾") || !strings.Contains(plain, "AR1"), "archived expanded:\n%s", plain)
	model.SelectTaskIndex("archived", 0)
	model.ToggleCollapsed("20260930-arch")
	hidden := columnPlain(t, model, "archived")
	testassert.False(t, strings.Contains(hidden, "AR1") || strings.Contains(hidden, "AR2") || !strings.Contains(hidden, "▸"), "archived collapsed:\n%s", hidden)
	testassert.Eq(t, model.HeaderFocus["archived"], "20260930-arch", "archived focus did not move to the header")
}

func TestCompactClusterUsesSameRows(t *testing.T) {
	tasks := []Task{
		{TaskID: "T1", Title: "one", State: "todo", TaskGroup: "20260930-g1"},
		{TaskID: "T2", Title: "two", State: "todo", TaskGroup: "20260930-g1"},
	}
	app := compactLayoutApp(minColumnWidth*2+1, 80, tasks)
	app.Model.FocusState("todo")
	// A stacked panel fits its content, which omits the trailing gap row.
	rows := columnRows(app.Model, "todo")
	rows = rows[:columnBodyLines(app.Model, "todo")]
	panel := layoutPanelForState(app.visibleColumnLayout(), "todo")
	if panel == nil || panel.BodyHeight < len(rows) {
		t.Fatalf("panel %#v rows %d", panel, len(rows))
	}
	body := panel.Y
	if !panel.SkipTop {
		body++
	}
	for i, row := range rows {
		hit := app.hitBoard(panel.X+4, body+i)
		switch row.kind {
		case "header":
			testassert.False(t, hit == nil || hit.Kind != "header" || hit.Group != row.group, "row %d header hit %#v", i, hit)
		case "card":
			testassert.False(t, hit == nil || hit.Kind != "task" || hit.Index != row.task || hit.CardLine != row.cardLine, "row %d card hit %#v", i, hit)
		default:
			testassert.False(t, hit == nil || hit.Kind != "column", "row %d gap hit %#v", i, hit)
		}
	}
}

func TestToggleTaskGroupHelp(t *testing.T) {
	found := false
	for _, entry := range (&App{}).boardHelpGroups()[0].Entries {
		if entry.Keys == "z" {
			found = true
			testassert.False(t, entry.Desc == "" || entry.Desc == "tui.toggle_task_group", "help desc %q", entry.Desc)
		}
	}
	testassert.True(t, found, "help missing z")
	wants := map[string]string{
		"en.json":    "collapse or expand task group",
		"zh-CN.json": "折叠或展开任务组",
		"ja.json":    "タスクグループを折りたたむ／展開",
	}
	for name, want := range wants {
		data, err := os.ReadFile(filepath.Join("..", "i18n", "locales", name))
		testassert.NoErr(t, err)
		var msgs map[string]string
		testassert.NoErr(t, json.Unmarshal(data, &msgs))
		if msgs["tui.toggle_task_group"] != want {
			t.Fatalf("%s %q", name, msgs["tui.toggle_task_group"])
		}
	}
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

func releaseClick(app *App, x, y int, when time.Time) time.Time {
	applyMouse(app, x, y, buttonLeft, when)
	when = when.Add(20 * time.Millisecond)
	applyMouse(app, x, y, buttonNone, when)
	return when.Add(20 * time.Millisecond)
}

func TestGroupIndentAndColumnWidth(t *testing.T) {
	previous := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(previous) })

	title := strings.Repeat("任务abc", 12)
	tasks := []Task{
		{TaskID: "A", Title: title, State: "todo", TaskGroup: "20260930-g1"},
		{TaskID: "B", Title: title, State: "todo", TaskGroup: "20260930-g1"},
	}
	for _, contentWidth := range []int{4, 8, 18, 40} {
		for _, theme := range []string{"light", "dark", "slate-light", "slate-dark"} {
			t.Run(fmt.Sprintf("%s/%d", theme, contentWidth), func(t *testing.T) {
				app := railApp(tasks)
				app.Theme = theme
				app.Model.FocusState("todo")
				app.Model.SelectedIDs["todo"] = "A"
				rows := columnRows(app.Model, "todo")
				width := contentWidth + 4
				frame := app.renderColumnPanel(themePalette(theme), boardLayout{
					State: "todo", Width: width, Height: len(rows) + 2, BodyHeight: len(rows),
					FirstVisual: true, LastVisual: true,
				}, 1)
				expectFilled(t, "grouped column", frame)
				lines := strings.Split(ansi.Strip(frame), "\n")
				for i, line := range lines[1 : len(lines)-1] {
					if displayWidth(line) != width {
						t.Fatalf("row %d width %d want %d: %q", i, displayWidth(line), width, line)
					}
				}
				if !strings.HasPrefix(lines[1], "│ ▾ ") || !strings.HasSuffix(lines[1], "2 │") {
					t.Fatalf("header indent or count: %q", lines[1])
				}
				wantTitle := "│ │ " + clipText(title, contentWidth-2)
				if !strings.HasPrefix(lines[2], wantTitle) {
					t.Fatalf("member title: %q want prefix %q", lines[2], wantTitle)
				}
				for i, row := range rows {
					if row.kind == "card" || row.rail {
						if !strings.HasPrefix(lines[i+1], "│ │ ") {
							t.Fatalf("member row %d indent: %q", i, lines[i+1])
						}
					}
				}
			})
		}
	}
}

func TestGroupIndentMouseSelection(t *testing.T) {
	for _, mode := range []string{"grouped", "ungrouped", "filtered-singleton"} {
		t.Run(mode, func(t *testing.T) {
			task := Task{TaskID: "A", Title: "甲乙abcd" + strings.Repeat("长标题", 30), State: "todo"}
			if mode != "ungrouped" {
				task.TaskGroup = "g1"
			}
			app := collapseApp([]Task{task, {TaskID: "B", Title: "other", State: "todo", TaskGroup: task.TaskGroup}})
			if mode == "filtered-singleton" {
				app.Model.Query = "甲"
				app.Model.Normalize()
			}
			panel, body, ok := focusedBody(t, app, "todo")
			testassert.True(t, ok, "todo panel missing")
			startX, width := panel.X+2, panel.Width-4
			if mode == "grouped" {
				startX += 2
				width -= 2
				body++
			}
			for _, point := range []struct{ display, char int }{{0, 0}, {1, 0}, {2, 1}, {4, 2}, {6, 4}} {
				hit := app.boardCardHit(startX+point.display, body)
				testassert.False(t, hit == nil || hit.TaskID != "A" || hit.Line != 0 || hit.Col != point.char || hit.ContentWidth != width, "display %d hit %#v; want char %d width %d", point.display, hit, point.char, width)
			}
			app.MouseAnchor = app.boardCardHit(startX, body)
			app.MouseCursor = app.boardCardHit(startX+6, body)
			if got := app.extractBoardMouseSelection(); got != "甲乙abc" {
				t.Fatalf("copied text %q", got)
			}
			app.MouseCursor = app.boardCardHit(panel.X+panel.Width-2, body)
			if got, want := app.extractBoardMouseSelection(), clipText(task.Title, width); got != want {
				t.Fatalf("copied clipped title %q want %q", got, want)
			}
		})
	}
}

func TestColumnClustersOrderAndRail(t *testing.T) {
	model := newBoardModel(true)
	model.SetBoard(BoardPayload{Tasks: []Task{
		{TaskID: "A", Title: "alpha", State: "todo", TaskGroup: "20260930-g1"},
		{TaskID: "B", Title: "beta", State: "todo"},
		{TaskID: "C", Title: "gamma", State: "todo", TaskGroup: "20260930-g1"},
		{TaskID: "D", Title: "delta", State: "todo", TaskGroup: "20260930-g2"},
		{TaskID: "E", Title: "epsilon", State: "todo", TaskGroup: "20260930-g2"},
	}})
	got := taskIDs(model.TasksFor("todo"))
	testassert.Eq(t, strings.Join(got, ","), "A,C,B,D,E", "order %v", got)
	pads := columnRailMarks(t, model, "todo")
	want := []rune{
		' ',
		'│', '│', '│', '│',
		'│', '│', '│', ' ',
		' ', ' ', ' ', ' ',
		' ',
		'│', '│', '│', '│',
		'│', '│', '│', ' ',
	}
	if string(pads) != string(want) {
		t.Fatalf("pads %q want %q", string(pads), string(want))
	}
	plain := ansi.Strip(renderTodoColumn(t, model))
	testassert.False(t, strings.Contains(plain, "20260930-g1") || strings.Contains(plain, "20260930-g2"), "raw group id leaked:\n%s", plain)
	testassert.False(t, !strings.Contains(plain, "g1") || !strings.Contains(plain, "g2"), "compact group missing:\n%s", plain)
	if !strings.Contains(strings.Split(plain, "\n")[0], " 5 ") {
		t.Fatalf("badge lost the card count:\n%s", strings.Split(plain, "\n")[0])
	}
}

func TestPlainCardsKeepFilteredOrderWithoutRail(t *testing.T) {
	model := newBoardModel(true)
	model.SetBoard(BoardPayload{Tasks: []Task{
		{TaskID: "U1", Title: "one", State: "todo"},
		{TaskID: "S", Title: "single", State: "todo", TaskGroup: "only-one"},
		{TaskID: "U2", Title: "two", State: "todo"},
	}})
	if strings.Join(taskIDs(model.TasksFor("todo")), ",") != "U1,S,U2" {
		t.Fatalf("order %v", taskIDs(model.TasksFor("todo")))
	}
	for i, pad := range columnRailMarks(t, model, "todo") {
		testassert.NotEq(t, pad, '│', "pad %d is a group rail", i)
	}
}

func TestFilteredSingletonStaysPutWithoutRail(t *testing.T) {
	model := newBoardModel(true)
	model.SetBoard(BoardPayload{Tasks: []Task{
		{TaskID: "S", Title: "keep-s", State: "todo", TaskGroup: "g1"},
		{TaskID: "U", Title: "keep-u", State: "todo"},
		{TaskID: "H", Title: "drop-h", State: "todo", TaskGroup: "g1"},
		{TaskID: "M1", Title: "keep-m1", State: "todo", TaskGroup: "g2"},
		{TaskID: "M2", Title: "keep-m2", State: "todo", TaskGroup: "g2"},
	}})
	model.Query = "keep"
	model.Normalize()
	got := taskIDs(model.TasksFor("todo"))
	testassert.Eq(t, strings.Join(got, ","), "S,U,M1,M2", "order %v", got)
	pads := columnRailMarks(t, model, "todo")
	// S and U are plain. M1 and M2 are a cluster, with a header and the gap under M1.
	want := []rune{
		' ', ' ', ' ', ' ',
		' ', ' ', ' ', ' ',
		' ',
		'│', '│', '│', '│',
		'│', '│', '│', ' ',
	}
	if string(pads) != string(want) {
		t.Fatalf("pads %q want %q", string(pads), string(want))
	}
}

func TestGroupRailSlotsBumpOnlyAgainstPreviousCluster(t *testing.T) {
	zeros := groupsWithSlot(t, 0, 3)
	testassert.Eq(t, groupRailSlot(zeros[0]), groupRailSlot(zeros[0]), "base slot changed")
	tasks := make([]Task, 0, 6)
	for _, group := range zeros {
		tasks = append(tasks,
			Task{TaskID: group + "-a", State: "todo", TaskGroup: group},
			Task{TaskID: group + "-b", State: "todo", TaskGroup: group},
		)
	}
	if got := displayedRailSlots(tasks, false); strings.Join(ints(got), ",") != "0,1,0" {
		t.Fatalf("slots %v", got)
	}

	// A singleton between two base-0 clusters does not take a slot.
	between := []Task{
		{TaskID: "a1", State: "todo", TaskGroup: zeros[0]},
		{TaskID: "a2", State: "todo", TaskGroup: zeros[0]},
		{TaskID: "s", State: "todo", TaskGroup: "solo"},
		{TaskID: "b1", State: "todo", TaskGroup: zeros[1]},
		{TaskID: "b2", State: "todo", TaskGroup: zeros[1]},
	}
	if got := displayedRailSlots(between, false); strings.Join(ints(got), ",") != "0,1" {
		t.Fatalf("slots around a singleton %v", got)
	}

	todo := []Task{
		{TaskID: "t1", State: "todo", TaskGroup: zeros[0]},
		{TaskID: "t2", State: "todo", TaskGroup: zeros[0]},
		{TaskID: "t3", State: "todo", TaskGroup: zeros[1]},
		{TaskID: "t4", State: "todo", TaskGroup: zeros[1]},
	}
	working := []Task{
		{TaskID: "w1", State: "working", TaskGroup: zeros[1]},
		{TaskID: "w2", State: "working", TaskGroup: zeros[1]},
	}
	todoSlots := displayedRailSlots(todo, false)
	workingSlots := displayedRailSlots(working, false)
	testassert.NotEq(t, todoSlots[1], workingSlots[0], "same group should diverge across columns: todo %v working %v", todoSlots, workingSlots)
	testassert.False(t, todoSlots[1] != 1 || workingSlots[0] != 0, "todo %v working %v", todoSlots, workingSlots)
}

func TestGroupRailContrast(t *testing.T) {
	assertRailFamily(t, groupRailLight, false)
	assertRailFamily(t, groupRailDark, true)
}

func TestSelectedClusterKeepsIndentedSlotColor(t *testing.T) {
	previous := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(previous) })

	task := Task{TaskID: "A", Title: "alpha", State: "todo", TaskGroup: "20260930-g1"}
	mate := Task{TaskID: "C", Title: "gamma", State: "todo", TaskGroup: "20260930-g1"}
	app := railApp([]Task{task, mate})
	app.Model.SelectedIDs["todo"] = task.TaskID
	rail := columnGroupRails(app.Model.TasksFor("todo"), false)[0]
	testassert.True(t, rail.member, "expected a cluster member")
	const width = 40
	for _, theme := range []string{"light", "slate-light"} {
		p := themePalette(theme)
		lines := app.renderCard(p, "todo", task, width, true, rail)
		for offset, line := range lines {
			style := cardStyle(p, "todo", offset, true)
			body := style.Render(" " + padLine(app.boardCardLines(task, width-2)[offset], width-2) + " ")
			left := p.fillLine(1) + p.ink(rail.color).Render(borderVertical)
			testassert.Eq(t, line, left+body, "%s line %d left pad or title style diverged", theme, offset)
		}
		testassert.Contains(t, lines[0], trueColorSeq(string(rail.color), true), "left pad lost the slot foreground")
	}
}

func TestUngroupedSelectedCardStaysOneBlock(t *testing.T) {
	previous := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(previous) })

	task := Task{TaskID: "U", Title: "plain", State: "todo"}
	app := railApp([]Task{task})
	app.Model.SelectedIDs["todo"] = task.TaskID
	p := themePalette("light")
	const width = 40
	lines := app.renderCard(p, "todo", task, width, true, groupRail{})
	card := app.boardCardLines(task, width)
	for offset, line := range lines {
		style := cardStyle(p, "todo", offset, true)
		want := style.Render(" " + padLine(clipText(card[offset], width), width) + " ")
		testassert.Eq(t, line, want, "line %d split the selected block", offset)
	}
}

func assertRailFamily(t *testing.T, colors [groupRailSlots]lipgloss.Color, dark bool) {
	t.Helper()
	seen := map[string]bool{}
	for _, color := range colors {
		value := string(color)
		assertHexColor(t, "rail", color)
		testassert.False(t, seen[value], "duplicate rail color %s", value)
		seen[value] = true
	}
	if len(seen) != groupRailSlots {
		t.Fatalf("palette size %d", len(seen))
	}
	for _, name := range namedThemeNames() {
		if themeIsDark(name) != dark {
			continue
		}
		bg := string(themePalette(name).Bg)
		for _, color := range colors {
			if ratio := contrastRatio(string(color), bg); ratio < 3 {
				t.Fatalf("%s on %s = %.2f", color, name, ratio)
			}
		}
	}
}

func groupsWithSlot(t *testing.T, slot, count int) []string {
	t.Helper()
	out := make([]string, 0, count)
	for i := range 10000 {
		id := fmt.Sprintf("g-%d", i)
		if groupRailSlot(id) != slot {
			continue
		}
		out = append(out, id)
		if len(out) == count {
			return out
		}
	}
	t.Fatalf("found %d groups for slot %d", len(out), slot)
	return nil
}

func displayedRailSlots(tasks []Task, dark bool) []int {
	ordered := clusterColumnTasks(tasks)
	rails := columnGroupRails(ordered, dark)
	palette := groupRailPalette(dark)
	var slots []int
	seen := map[string]bool{}
	for i, task := range ordered {
		if !rails[i].member || seen[task.TaskGroup] {
			continue
		}
		seen[task.TaskGroup] = true
		found := -1
		for slot, color := range palette {
			if color == rails[i].color {
				found = slot
			}
		}
		slots = append(slots, found)
	}
	return slots
}

func railApp(tasks []Task) *App {
	app := newApp(true, 30, tuiPageContext(),
		func() (BoardPayload, error) { return BoardPayload{}, nil },
		func(string) (Task, error) { return Task{}, nil },
		"light", 5, nil, nil)
	app.Model.SetBoard(BoardPayload{Tasks: tasks})
	return app
}

func renderTodoColumn(t *testing.T, model *BoardModel) string {
	t.Helper()
	app := newApp(true, 30, tuiPageContext(),
		func() (BoardPayload, error) { return BoardPayload{}, nil },
		func(string) (Task, error) { return Task{}, nil },
		"light", 5, nil, nil)
	app.Model = model
	body := len(columnRows(model, "todo"))
	if body < 1 {
		body = 1
	}
	return app.renderColumnPanel(themePalette("light"), boardLayout{
		State: "todo", Width: 44, Height: body + 2, BodyHeight: body,
		FirstVisual: true, LastVisual: true,
	}, 1)
}

func columnRailMarks(t *testing.T, model *BoardModel, state string) []rune {
	t.Helper()
	testassert.Eq(t, state, "todo", "helper renders %s", state)
	var pads []rune
	for line := range strings.SplitSeq(renderTodoColumn(t, model), "\n") {
		plain := []rune(ansi.Strip(line))
		if len(plain) < 2 || plain[0] != '│' || plain[len(plain)-1] != '│' {
			continue
		}
		if plain[1] != ' ' {
			t.Fatalf("left pad is not blank: %q", string(plain))
		}
		mark := ' '
		if len(plain) > 3 && plain[2] == '│' {
			if plain[3] != ' ' {
				t.Fatalf("rail has no following space: %q", string(plain))
			}
			mark = '│'
		}
		pads = append(pads, mark)
	}
	return pads
}

func taskIDs(tasks []Task) []string {
	out := make([]string, len(tasks))
	for i, task := range tasks {
		out[i] = task.TaskID
	}
	return out
}

func ints(values []int) []string {
	out := make([]string, len(values))
	for i, value := range values {
		out[i] = fmt.Sprintf("%d", value)
	}
	return out
}
