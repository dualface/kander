package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/muesli/termenv"
)

func TestDisplayHelpers(t *testing.T) {
	testassert.Eq(t, displayWidth("任务"), 4, "width")
	testassert.Eq(t, clipText("任务标题", 5), "任...", "clip")
	testassert.Eq(t, compactTime("2026-08-21 18:00"), "08-21 18:00")
	testassert.Eq(t, compactTime("-"), "-")
	testassert.Eq(t, compactGroup("20260820-terminal-group"), "terminal-group")
	testassert.Eq(t, clipText("A\rB\x1bC", 10), "A B C")
	testassert.DeepEq(t, wrapText("任务标题", 4), []string{"任务", "标题"})
	task := Task{Title: "Alpha", TaskID: "id", TaskGroup: "group-one", Type: "Feature", Owner: "Codex", State: "todo"}
	for _, kw := range []string{"alpha", "ID", "group-one", "feature", "codex", "todo"} {
		testassert.True(t, taskMatches(task, kw), "expected match %q", kw)
	}
	testassert.False(t, taskMatches(task, "missing"), "unexpected match")
}

func TestVisibleColumns(t *testing.T) {
	// The user configures the number of columns on screen; when the terminal cannot fit desired*minColumnWidth, columns are dropped automatically.
	for _, tc := range []struct {
		name                  string
		width, total, desired int
		want                  int
	}{
		{"宽度充裕按用户设定", 160, 5, 3, 3},
		{"宽度充裕也不超过栏目总数", 400, 2, 5, 2},
		// 3 columns also take 2 separator columns, so "exactly fits" is minColumnWidth*3+2.
		{"刚好放下", minColumnWidth*3 + 2, 5, 3, 3},
		{"差一列就减一栏", minColumnWidth*3 + 1, 5, 3, 2},
		{"放不下两栏最小宽度就只显示一栏", minColumnWidth * 2, 5, 4, 1},
		{"比最小宽度还窄也只显示一栏", minColumnWidth - 5, 5, 4, 1},
		{"够两栏最小宽度加分隔线才排两栏", minColumnWidth*2 + 1, 5, 4, 2},
		{"用户只要一栏", 400, 5, 1, 1},
		{"越界的设定被夹住", 400, 5, 99, 5},
	} {
		testassert.Eq(t, visibleColumnCount(tc.width, tc.total, false, tc.desired, minColumnWidth), tc.want, "%s: width=%d desired=%d", tc.name, tc.width, tc.desired)
	}
	testassert.Eq(t, visibleColumnCount(400, 4, true, 4, minColumnWidth), 1, "single")
	testassert.Eq(t, visibleColumnCount(81, 5, false, 4, 40), 2, "min width 40 should fit 2 columns in 81")
	// The computed column widths must fill the terminal width.
	layout := columnGeometry(160, 3)
	total := 0
	for _, col := range layout {
		total += col.Width
		if col.HasSeparator {
			total++
		}
		testassert.False(t, col.Width < minColumnWidth, "column narrower than the minimum: %+v", layout)
	}
	testassert.Eq(t, total, 160, "columns must fill the width, got %d: %+v", total, layout)
	// Regression: ignoring the separators while computing the column count makes every column narrower than the user's minimum width.
	for _, minWidth := range []int{minMinColumnWidth, 40, 48, maxMinColumnWidth} {
		for width := 40; width <= 400; width++ {
			count := visibleColumnCount(width, 5, false, maxColumns(), minWidth)
			if count < 2 {
				continue
			}
			for _, col := range columnGeometry(width, count) {
				testassert.False(t, col.Width < minWidth, "width=%d min=%d count=%d: column %d narrower than the minimum", width, minWidth, count, col.Width)
			}
		}
	}
}

func TestModelNavigationAndSearch(t *testing.T) {
	model := newBoardModel(true)
	model.SetBoard(BoardPayload{
		GeneratedAt: "2026-08-20 22:30:00",
		Tasks: []Task{
			{TaskID: "20260820-first-task", Title: "第一项", State: "todo", TaskGroup: "20260820-terminal-group", Type: "Feature", Owner: "Codex"},
			{TaskID: "20260820-second-task", Title: "Second item", State: "todo", Type: "Bug"},
			{TaskID: "20260820-old-task", Title: "Old item", State: "archived", Type: "Chore", Owner: "QA"},
		},
	})
	testassert.True(t, slices.Equal(model.States(), activeStates), "states=%v", model.States())
	model.ColumnIndex = indexOf(model.States(), "todo")
	testassert.Eq(t, model.SelectedTask().TaskID, "20260820-first-task")
	model.MoveTask(1)
	testassert.Eq(t, model.SelectedTask().TaskID, "20260820-second-task")
	model.Query = "terminal-group"
	model.Normalize()
	todo := model.TasksFor("todo")
	testassert.False(t, len(todo) != 1 || todo[0].TaskID != "20260820-first-task", "%v", todo)
	model.Query = "qa"
	model.Normalize()
	testassert.Len(t, model.TasksFor("todo"), 0, "todo should be empty")
	arch := model.TasksFor("archived")
	testassert.False(t, len(arch) != 1 || arch[0].TaskID != "20260820-old-task", "%v", arch)
	model.Query = ""
	model.ToggleArchived()
	testassert.True(t, slices.Equal(model.States(), allStates), "states=%v", model.States())
	model.ColumnIndex = 0
	model.MoveColumn(-1)
	testassert.Eq(t, model.CurrentState(), "trash")
	model.ToggleArchived()
	testassert.Eq(t, model.CurrentState(), "done")
}

func TestKeepSelectionOnRefresh(t *testing.T) {
	makeTasks := func(ids []string, prefix string) []Task {
		out := make([]Task, len(ids))
		for i, id := range ids {
			out[i] = Task{TaskID: id, Title: prefix + id, State: "todo"}
		}
		return out
	}
	ids := make([]string, 8)
	for i := range 8 {
		ids[i] = "20260820-keep-" + pad2(i) + "-task"
	}
	model := newBoardModel(false)
	model.SetBoard(BoardPayload{GeneratedAt: "t1", Tasks: makeTasks(ids, "")})
	model.ColumnIndex = indexOf(model.States(), "todo")
	model.SelectedIDs["todo"] = ids[4]
	model.SelectedIndexes["todo"] = 4
	model.Scrolls["todo"] = 2
	model.SetBoard(BoardPayload{GeneratedAt: "t2", Tasks: makeTasks(ids, "updated-")})
	testassert.Eq(t, model.SelectedIDs["todo"], ids[4])
	testassert.Eq(t, model.Scrolls["todo"], 2)
	remaining := append(append([]string{}, ids[:4]...), ids[5:]...)
	model.SetBoard(BoardPayload{GeneratedAt: "t3", Tasks: makeTasks(remaining, "")})
	testassert.Eq(t, model.SelectedIDs["todo"], ids[5])
	testassert.False(t, model.SetBoard(BoardPayload{GeneratedAt: "t4", Tasks: makeTasks(remaining, "")}), "same content should not change")
}

func TestThemeCycle(t *testing.T) {
	app := newApp(true, 60, pageContext{}, func() (BoardPayload, error) { return BoardPayload{}, nil }, func(string) (Task, error) { return Task{}, nil }, "auto", 40, nil, func(string) (bool, string) { return true, "" })
	seen := []string{}
	for range themes {
		app.handleBoardKey("t")
		seen = append(seen, app.Theme)
	}
	want := append(append([]string{}, themes[1:]...), themes[0])
	testassert.Eq(t, strings.Join(seen, ","), strings.Join(want, ","))
	seenSet := map[string]int{}
	for _, name := range seen {
		seenSet[name]++
	}
	testassert.MapLen(t, seenSet, len(themes), "cycle missed or repeated themes: %v", seen)
	for _, name := range themes {
		testassert.Eq(t, seenSet[name], 1, "theme %s count in %v", name, seen)
	}
}

func TestPrefsConfigUnknownThemeFallsBackToAuto(t *testing.T) {
	got := prefsConfig(uiPrefs{Compact: true, Columns: 3, MinColumnWidth: 32, Theme: "blue", Refresh: 15, Single: true})
	testassert.Eq(t, got.Theme, "auto", "theme=%q", got.Theme)
	testassert.False(t, got.Columns != 3 || got.MinColumnWidth != 32 || got.Refresh != 15 || !got.Single || !got.Compact, "other fields changed: %+v", got)
}

func TestLoadPrefsInvalidThemeResetsAllPrefs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, path)
	cfg := welcomeConfig(func(c *config.Config) {
		c.TUI.Columns, c.TUI.MinColumnWidth, c.TUI.Refresh, c.TUI.Single, c.TUI.Theme = 2, 32, 15, true, "dark"
	})
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	editJSONFile(t, path, func(obj map[string]any) {
		tuiObj, ok := obj["tui"].(map[string]any)
		testassert.True(t, ok, "tui type %T", obj["tui"])
		tuiObj["theme"] = "blue"
	})
	testassert.Eq(t, loadPrefs(), defaultPrefs())
}

func TestThemeLabelsCoverAllThemes(t *testing.T) {
	ctx := tuiPageContext()
	testassert.Eq(t, len(themes), 13, "themes=%v", themes)
	for _, name := range themes {
		testassert.HasKey(t, ctx.ThemeLabels, name, "missing label for %s", name)
		testassert.NotEq(t, ctx.themeLabel(name), "", "empty label for %s", name)
	}
}

func TestThemePaletteFillsBackground(t *testing.T) {
	dark := themePalette("dark")
	light := themePalette("light")
	testassert.NotEq(t, dark.Bg, light.Bg, "light and dark should paint different canvas backgrounds")
	testassert.False(t, dark.Bg != "#16181d" || light.Bg != "#fafafa", "dark bg=%q light bg=%q", dark.Bg, light.Bg)
	filled := paintScreen("", 8, 2, light)
	testassert.Eq(t, len(strings.Split(filled, "\n")), 2, "paintScreen height")
}

func TestResolveThemeUsesCachedDetection(t *testing.T) {
	originalDetector := detectDarkBackground
	t.Cleanup(func() { detectDarkBackground = originalDetector })
	detections := 0
	dark := false
	detectDarkBackground = func() bool { detections++; return dark }
	check := func(name, in, want string, wantDet int) {
		t.Helper()
		testassert.Eq(t, resolveTheme(in), want, "%s: theme", name)
		testassert.Eq(t, detections, wantDet, "%s: detections", name)
	}
	check("explicit dark", "dark", "dark", 0)
	check("explicit light", "light", "light", 0)
	check("cached terminal result", "auto", "light", 1)
	dark = true
	check("cached dark result", "auto", "dark", 2)
}

func TestSelectionHelpers(t *testing.T) {
	testassert.Eq(t, extractCharSelection([]string{"alpha", "beta"}, [2]int{0, 1}, [2]int{1, 2}), "lpha\nbe")
	testassert.Eq(t, extractLineSelection([]string{"alpha", "beta", "gamma"}, [2]int{1, 0}, [2]int{1, 3}), "beta")
	testassert.Eq(t, displayColumnToCharIndex("a中b", 2), 1)
	testassert.Eq(t, extractMouseCharSelection([]string{"hello"}, [2]int{0, 4}, [2]int{0, 0}), "hello", "mouse sel")
	testassert.Eq(t, extractMouseCharSelection([]string{"hello"}, [2]int{0, 2}, [2]int{0, 2}), "", "empty sel")
	testassert.True(t, mouseLeftPressed(mouseBtn1Pressed), "pressed")
	testassert.False(t, mouseLeftClicked(mouseBtn1Pressed), "pressed is not click")
	testassert.True(t, mouseLeftClicked(mouseBtn1Clicked), "clicked")
}

func TestCopyAndDetailKeys(t *testing.T) {
	copied := []string{}
	board := BoardPayload{
		GeneratedAt: "2026-08-22 12:00:00",
		Tasks: []Task{{
			TaskID: "20260822-copy-task", Title: "复制测试", State: "todo", Type: "Feature", Kind: "small", Time: "-",
		}},
	}
	app := newApp(true, 60, pageContext{Copied: "Copied", Unassigned: "未指派"}, func() (BoardPayload, error) { return board, nil }, func(id string) (Task, error) {
		return Task{TaskID: id, Title: "复制测试", State: "todo", Document: "line one\nline two\nline three\n"}, nil
	}, "auto", 40, nil, func(text string) (bool, string) {
		copied = append(copied, text)
		return true, ""
	})
	app.Width, app.Height = 100, 24
	app.Model.SetBoard(board)
	app.Model.ColumnIndex = indexOf(app.Model.States(), "todo")
	app.copySelectedTaskID()
	testassert.False(t, len(copied) != 1 || copied[0] != "20260822-copy-task", "%v", copied)
	task, _ := app.GetTask("20260822-copy-task")
	app.Detail = &task
	app.handleDetailKey("j")
	testassert.Eq(t, app.DetailCursor, [2]int{1, 0}, "%v", app.DetailCursor)
}

func TestColumnCountPrefs(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv(config.EnvConfig, filepath.Join(dir, "config.json"))
	testassert.Eq(t, loadPrefs().Columns, defaultColumns, "default columns")
	testassert.NoErr(t, testassert.ErrOf(saveColumns(2)))
	testassert.Eq(t, loadPrefs().Columns, 2, "saved columns")
	testassert.Eq(t, mustLoadConfig(t, true).TUI.Columns, 2, "config columns")
	testassert.Eq(t, loadPrefs().MinColumnWidth, minColumnWidth, "min width default")
	ui := loadPrefs()
	ui.MinColumnWidth = 32
	testassert.NoErr(t, testassert.ErrOf(savePrefs(ui)))
	testassert.Eq(t, loadPrefs().MinColumnWidth, 32, "saved min width")
	testassert.Eq(t, loadPrefs().Columns, 2, "saving min width must keep columns")
	saved := []int{}
	app := newApp(false, 30, pageContext{}, func() (BoardPayload, error) { return BoardPayload{}, nil }, func(string) (Task, error) { return Task{}, nil }, "auto", 3, func(n int) (config.TUI, error) {
		saved = append(saved, n)
		return config.TUI{Columns: n}, nil
	}, nil)
	app.handleBoardKey("-")
	testassert.False(t, app.Columns != 2 || len(saved) != 1 || saved[0] != 2, "%d %v", app.Columns, saved)
	app.handleBoardKey("=")
	testassert.Eq(t, app.Columns, 3)
	// The column count is bounded: at least 1, at most all active columns.
	for range 20 {
		app.handleBoardKey("-")
	}
	testassert.Eq(t, app.Columns, minColumns, "min")
	for range 20 {
		app.handleBoardKey("=")
	}
	testassert.Eq(t, app.Columns, maxColumns(), "max")
}

func TestPageKeys(t *testing.T) {
	tasks := make([]Task, 10)
	for i := range 10 {
		tasks[i] = Task{TaskID: "20260821-page-0" + itoa(i) + "-task", Title: itoa(i), State: "todo"}
	}
	app := newApp(true, 30, pageContext{}, func() (BoardPayload, error) { return BoardPayload{Tasks: tasks}, nil }, func(string) (Task, error) { return Task{}, nil }, "auto", 40, nil, nil)
	app.Width, app.Height = 80, 24
	app.Model.SetBoard(BoardPayload{Tasks: tasks})
	app.Model.ColumnIndex = indexOf(app.Model.States(), "todo")
	app.handleBoardKey("pgdn")
	testassert.NotEq(t, app.Model.SelectedIndexes["todo"], 0, "page did not move")
}

func TestRenderKeepsFocusColumn(t *testing.T) {
	tasks := []Task{}
	for _, state := range []string{"backlog", "todo", "working", "done"} {
		tasks = append(tasks, Task{TaskID: "20260821-" + state + "-task", Title: state, State: state})
	}
	// Only 2 columns on screen, which makes it easy to watch whether the selected column stays visible while moving left and right.
	app := newApp(false, 30, pageContext{
		StateLabels: map[string]string{"backlog": "backlog", "todo": "todo", "working": "working", "review": "review", "done": "done"},
		Empty:       "No tasks",
		TooSmall:    "Terminal is too small.",
	}, func() (BoardPayload, error) { return BoardPayload{Tasks: tasks}, nil }, func(string) (Task, error) { return Task{}, nil }, "auto", 2, nil, nil)
	app.Width, app.Height = 122, 24
	app.Model.SetBoard(BoardPayload{GeneratedAt: "2026-08-21 00:00:00", Tasks: tasks})
	headings := viewLine(app, panelTopRow)
	testassert.False(t, !strings.Contains(headings, "backlog") || strings.Contains(headings, "done"), "headings %q", headings)
	app.Model.MoveColumn(3)
	headings = viewLine(app, panelTopRow)
	testassert.False(t, !strings.Contains(headings, "review") || strings.Contains(headings, "backlog"), "focused %q", headings)
	// A terminal too narrow for the minimum width of 2 columns converges to one column instead of forcing two.
	app.Width = minColumnWidth + 4
	testassert.NotContains(t, strings.ToLower(viewLine(app, panelTopRow)+viewLine(app, headerRow)), "too small", "narrow should still render")
	testassert.Eq(t, len(app.visibleColumnLayout()), 1, "narrow terminal should fall back to one column")
}

func TestDefaultRunRejectsNonTTY(t *testing.T) {
	t.Setenv(config.EnvLang, "cn")
	config.ApplyLanguageArgument(nil)
	oldOut, oldErr := os.Stdout, os.Stderr
	devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	testassert.NoErr(t, err)
	defer devNull.Close()
	os.Stdout, os.Stderr = devNull, devNull
	defer func() { os.Stdout, os.Stderr = oldOut, oldErr }()
	testassert.NotEq(t, Run(), 0, "non tty")
}

func TestJSONContentKeyIgnoresGeneratedAt(t *testing.T) {
	a := []Task{{TaskID: "t", Title: "x", State: "todo"}}
	b := []Task{{TaskID: "t", Title: "x", State: "todo"}}
	testassert.Eq(t, boardContentKey(a), boardContentKey(b))
	testassert.Contains(t, string(testkit.MarshalJSON(t, a)), "task_id")
}

func applyMouse(app *App, x, y int, buttons mouseButtons, when time.Time) {
	app.HandleMouse(x, y, app.mouse.mapButtons(x, y, buttons, when))
}

func TestMouseSelectsTask(t *testing.T) {
	board := BoardPayload{GeneratedAt: "t", Tasks: []Task{
		{TaskID: "20260821-one-task", Title: "一号", State: "backlog", Type: "Feature", Kind: "small", Time: "-"},
		{TaskID: "20260821-two-task", Title: "二号", State: "backlog", Type: "Feature", Kind: "small", Time: "-"},
		{TaskID: "20260821-todo-task", Title: "待办", State: "todo", Type: "Feature", Kind: "small", Time: "-"},
	}}
	makeApp := func(doc string) *App {
		a := newApp(false, 30, pageContext{StateLabels: map[string]string{"backlog": "backlog", "todo": "todo"}}, func() (BoardPayload, error) { return board, nil }, func(id string) (Task, error) {
			return Task{TaskID: id, Title: id, Document: doc}, nil
		}, "auto", 40, nil, nil)
		a.Width, a.Height = 120, 24
		a.Model.SetBoard(board)
		return a
	}
	app := makeApp(strings.Repeat("line\n", 40))
	app.Model.FocusState("todo")
	app.Model.SelectTaskIndex("backlog", 1)
	now := time.Unix(1_700_000_000, 0)
	testassert.Eq(t, app.mouse.mapButtons(2, bodyTop, buttonLeft, now), mouseBtn1Pressed, "press")
	app.HandleMouse(2, bodyTop, mouseBtn1Pressed)
	rel := app.mouse.mapButtons(2, bodyTop, buttonNone, now.Add(20*time.Millisecond))
	testassert.False(t, rel&mouseBtn1Released == 0 || rel&mouseBtn1Clicked != 0, "release %d", rel)
	app.HandleMouse(2, bodyTop, rel)
	testassert.Eq(t, app.Model.CurrentState(), "backlog")
	testassert.Eq(t, app.Model.SelectedIDs["backlog"], "20260821-one-task")

	hoverApp := makeApp("body")
	hoverApp.Model.FocusState("todo")
	before := hoverApp.Model.CurrentState()
	applyMouse(hoverApp, 2, bodyTop, buttonNone, time.Time{})
	testassert.Eq(t, hoverApp.Model.CurrentState(), before, "hover must not click")
	testassert.Eq(t, hoverApp.mouse.mapButtons(2, bodyTop, buttonLeft, now.Add(time.Second))&mouseBtn1Double, 0, "ctrl/button1 is not double-click")

	dbl := makeApp("body")
	t1 := now.Add(2 * time.Second)
	for _, step := range []struct {
		btn  mouseButtons
		when time.Time
	}{
		{buttonLeft, t1},
		{buttonNone, t1.Add(10 * time.Millisecond)},
		{buttonLeft, t1.Add(20 * time.Millisecond)},
		{buttonNone, t1.Add(30 * time.Millisecond)},
	} {
		applyMouse(dbl, 2, bodyTop, step.btn, step.when)
	}
	testassert.False(t, dbl.Detail == nil || dbl.Detail.TaskID != "20260821-one-task", "double-click should open detail")
}

func TestDetailRendersMarkdown(t *testing.T) {
	board := BoardPayload{Tasks: []Task{{TaskID: "20260822-copy-task", Title: "复制测试", State: "todo"}}}
	document := "# 标题\n\n- 第一项\n- 第二项\n"
	app := newApp(true, 60, pageContext{Unassigned: "未指派"}, func() (BoardPayload, error) { return board, nil }, func(id string) (Task, error) {
		return Task{TaskID: id, Title: "复制测试", State: "todo", Document: document}, nil
	}, "auto", 40, nil, nil)
	app.Width, app.Height = 80, 24
	task, _ := app.GetTask("20260822-copy-task")
	app.Detail = &task

	lines := app.detailLines()
	joined := strings.Join(lines, "\n")
	testassert.False(t, !strings.Contains(joined, "标题") || !strings.Contains(joined, "第一项"), "markdown not rendered: %q", joined)
	testassert.NotContains(t, joined, "# 标题", "markdown markers should be consumed: %q", joined)

	app.handleDetailKey("j")
	testassert.False(t, app.DetailCursor[0] < 0 || app.DetailCursor[0] > len(lines)-1, "cursor out of range: %v", app.DetailCursor)

	view := stripANSI(app.View())
	testassert.False(t, !strings.Contains(view, "复制测试") || !strings.Contains(view, "第二项"), "detail view missing content: %q", view)
}

func TestRefreshOpenDetailUpdatesState(t *testing.T) {
	state := "todo"
	app := newApp(true, 30, pageContext{}, func() (BoardPayload, error) { return BoardPayload{}, nil }, func(id string) (Task, error) {
		return Task{TaskID: id, Title: "same", State: state, Time: "-", Document: "body"}, nil
	}, "auto", 40, nil, nil)
	first, _ := app.GetTask("t1")
	app.Detail = &first
	state = "working"
	testassert.True(t, app.refreshOpenDetail(), "expected metadata change")
	testassert.Eq(t, app.Detail.State, "working", app.Detail.State)
}

func pad2(n int) string {
	if n < 10 {
		return "0" + itoa(n)
	}
	return itoa(n)
}

func indexOf(list []string, value string) int {
	for i, item := range list {
		if item == value {
			return i
		}
	}
	return 0
}

func TestAutoRefreshInterval(t *testing.T) {
	calls := 0
	payload := BoardPayload{GeneratedAt: "0", Tasks: []Task{{TaskID: "a", Title: "a", State: "todo"}}}
	app := newApp(true, 1, pageContext{}, func() (BoardPayload, error) {
		calls++
		payload.GeneratedAt = itoa(calls)
		payload.Tasks[0].Title = "n" + itoa(calls)
		return payload, nil
	}, func(string) (Task, error) { return Task{}, nil }, "auto", 40, nil, nil)
	now := time.Now()
	app.Now = func() time.Time { return now }
	app.Model.SetBoard(payload)
	app.LastRefresh = now.Add(-2 * time.Second)
	testassert.True(t, app.refreshBoard(), "expected change")
	testassert.Eq(t, calls, 1, calls)
}

// stripANSI removes the styling escapes so the rendered visible text can be asserted on.
func stripANSI(text string) string {
	return ansi.Strip(text)
}

// viewLine returns the visible text of line index in the rendered output.
func viewLine(app *App, index int) string {
	lines := strings.Split(stripANSI(app.View()), "\n")
	if index < 0 || index >= len(lines) {
		return ""
	}
	return lines[index]
}

// Adjusting the column count from the board UI writes config.json directly; the cached options session must sync its baseline,
// otherwise a later save would wrongly claim "the config was modified by another process".
func TestAdjustColumnsKeepsOptionsSessionInSync(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv(config.EnvConfig, filepath.Join(dir, "config.json"))
	testassert.NoErr(t, testassert.ErrOf(config.Update(func(cfg *config.Config) error {
		cfg.WelcomeComplete = true
		return nil
	})))
	existing, err := config.Load(false)
	testassert.NoErr(t, err)
	session, err := menu.NewSessionForTest(existing)
	testassert.NoErr(t, err)
	app := newApp(false, 30, pageContext{}, func() (BoardPayload, error) { return BoardPayload{}, nil },
		func(string) (Task, error) { return Task{}, nil }, "auto", 3, saveColumns, nil)
	app.Session = session
	app.handleBoardKey("-")
	testassert.Eq(t, app.PrefsError, "", "persist columns: %s", app.PrefsError)
	testassert.Eq(t, app.Columns, 2, "columns %d", app.Columns)
	testassert.NoErr(t, testassert.ErrOf(session.Save()), "save after column change")
	saved, err := config.Load(false)
	testassert.NoErr(t, err)
	testassert.Eq(t, saved.TUI.Columns, 2, "config columns %d", saved.TUI.Columns)
}

func TestHomePath(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("no home directory")
	}
	home = filepath.Clean(home)

	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{home, "~"},
		{home + string(filepath.Separator), "~"},
		{filepath.Join(home, "works"), "~/works"},
		{filepath.Join(home, "works", "kander"), "~/works/kander"},
		{filepath.Join(string(filepath.Separator), "tmp", "elsewhere"), filepath.Join(string(filepath.Separator), "tmp", "elsewhere")},
	}
	for _, tc := range cases {
		testassert.Eq(t, homePath(tc.in), tc.want, "homePath(%q)", tc.in)
	}
}

const (
	tinyMaxHeight = 10
	tinyMaxWidth  = 30
)

// renderSurvives renders one frame and reports the panic value, if any.
func renderSurvives(render func() string) (panicked any) {
	defer func() { panicked = recover() }()
	render()
	return nil
}

// resizeThroughProgram delivers the size the way Bubble Tea does, so the overlays that keep sized
// forms (the options panel) resize too.
func resizeThroughProgram(app *App, width, height int) {
	program{app: app}.Update(tea.WindowSizeMsg{Width: width, Height: height})
}

// forEachTinySize resizes the app to every height 1..tinyMaxHeight and width 1..tinyMaxWidth and fails
// for each size whose frame panics. A fresh frame is rendered after every resize.
func forEachTinySize(t *testing.T, app *App, prepare func(*App), render func() string) {
	t.Helper()
	for height := 1; height <= tinyMaxHeight; height++ {
		for width := 1; width <= tinyMaxWidth; width++ {
			resizeThroughProgram(app, width, height)
			if prepare != nil {
				prepare(app)
			}
			testassert.CheckNil(t, renderSurvives(render), "%dx%d (width x height): render panicked", width, height)
		}
	}
}

func TestViewsSurviveTinyTerminals(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*testing.T) *App
	}{
		{"board", func(t *testing.T) *App { return fillProbeApp(t, "dark", 80, 24) }},
		{"detail", func(t *testing.T) *App {
			app := fillProbeApp(t, "dark", 80, 24)
			app.openDetail()
			finishQueuedWork(t, app)
			testassert.NotNil(t, app.Detail, "the detail view did not open")
			return app
		}},
		{"help", func(t *testing.T) *App {
			app := fillProbeApp(t, "dark", 80, 24)
			app.Help = true
			return app
		}},
		{"options", func(t *testing.T) *App {
			app, panel := openPanel(t)
			testassert.Eq(t, app.Options, panel, "the options panel did not open")
			return app
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := tc.setup(t)
			forEachTinySize(t, app, nil, app.View)
		})
	}
}

func TestPadBlockToleratesNonPositiveSizes(t *testing.T) {
	p := themePalette("dark")
	for _, height := range []int{-1, 0} {
		testassert.CheckEq(t, padBlock("a\nb", 4, height, p), "", "padBlock height %d", height)
	}
	for _, width := range []int{-1, 0, 1} {
		testassert.CheckNil(t, renderSurvives(func() string { return padBlock("a\nb", width, 1, p) }), "padBlock width %d panicked", width)
	}
	testassert.CheckEq(t, strings.Count(padBlock("a\nb", 4, 1, p), "\n"), 0, "padBlock height 1 want one line")
}

func TestAssessmentLabelsAndRefresh(t *testing.T) {
	app := labelTestApp()
	app.Context.SizeLabels = map[string]string{"large": "大型", "small": "小型"}
	task := Task{TaskID: "20261212-example-task", State: "backlog", Kind: "large", Difficulty: "hard", Risk: "high", Scale: "M"}
	check := func(want, absent string) {
		t.Helper()
		for _, line := range []string{app.boardCardLines(task, 90)[2], detailMetaLine(t, app, task)} {
			testassert.False(t, !strings.Contains(line, want) || strings.Contains(line, absent), "want %q without %q in %q", want, absent, line)
		}
	}
	check("Hard / High / M", "大型")
	app.Model.SetBoard(BoardPayload{Tasks: []Task{task}})
	task.Risk = "critical"
	testassert.False(t, !app.Model.SetBoard(BoardPayload{Tasks: []Task{task}}) || !app.applyDetailTask(task, nil), "risk-only change ignored")
	check("Hard / Critical / M", "大型")
	task.Risk = ""
	check("大型", "Hard")
	task.Risk = "high\x1b[31m"
	check("大型", "high")
	task.Difficulty, task.Risk, task.Scale = "", "", ""
	check("大型", "Hard")
	task.Kind = ""
	app.applyDetailTask(task, nil)
	testassert.Eq(t, app.Detail.Kind, "large", "lost legacy list size on detail refresh")
	task.Kind = "small"
	check("小型", "Standard")
}

func TestAssessmentNarrowGroup(t *testing.T) {
	app := labelTestApp()
	task := Task{TaskID: strings.Repeat("id", 30), Title: "标题", State: "working", TaskGroup: "20261212-group-very-long-name", Owner: "codex", Time: "2026-12-12 09:00", Difficulty: "hard", Risk: "high", Scale: "M"}
	const label = "Hard / High / M"
	for width := 1; width <= 100; width++ {
		lines := app.boardCardLines(task, width)
		for _, line := range lines {
			testassert.False(t, displayWidth(line) > width, "width %d: %q", width, line)
		}
		if width >= len(label) {
			testassert.Contains(t, lines[2], label, "width %d", width)
		}
		if width == 44 {
			testassert.Contains(t, lines[2], "group")
			testassert.Contains(t, lines[2], "codex")
		}
	}
	app.Width = 30
	testassert.Contains(t, detailMetaLine(t, app, task), label)
}

func TestAssessmentSingleMemberShortGroup(t *testing.T) {
	app := labelTestApp()
	task := Task{TaskID: "example", State: "working", TaskGroup: "20260930-g1", Owner: "codex", Difficulty: "hard", Risk: "high", Scale: "M"}
	app.Model.SetBoard(BoardPayload{Tasks: []Task{task}})
	for _, width := range []int{20, 21, 22, 25} {
		line := app.boardCardLines(app.Model.Tasks[0], width)[2]
		testassert.CheckFalse(t, !strings.Contains(line, "Hard / High / M") || !strings.Contains(line, "g1") || displayWidth(line) > width, "width %d: %q", width, line)
	}
}

// preserveLanguageSelection restores the bound configuration language and the --lang selection
// when t ends. Both are process-wide, and the options panel and the startup path replace them.
// Call it before the first language selection of t.
func preserveLanguageSelection(t *testing.T) {
	t.Helper()
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	bound := config.BoundConfigLanguage()
	t.Cleanup(func() { config.BindConfigLanguage(&config.Config{Language: bound}) })
}

// isolateTestConfig redirects scope writes to a temporary file and keeps explicit
// standalone fixture directories, including their overlays. An inherited overlay
// location (the repository's main worktree during go test) is replaced with a
// temporary working directory before loading configuration. t.Chdir restores the
// package directory after each test.
func isolateTestConfig(t *testing.T) {
	t.Helper()
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	cwd, err := os.Getwd()
	testassert.NoErr(t, err)
	location, err := config.ResolveOverlayLocation(cwd)
	testassert.NoErr(t, err)
	if location.ProjectRoot != cwd {
		t.Chdir(t.TempDir())
	}
}

func TestOptionsSessionIsolatesInheritedOverlay(t *testing.T) {
	root := testkit.InitGitRepo(t)
	path, original := writeTempOverlay(t, root, map[string]any{
		"models": map[string]any{"kanban": map[string]any{
			"codex": map[string]any{"large_model": "inherited-overlay-model"},
		}},
	})
	child := filepath.Join(root, "child")
	testassert.NoErr(t, os.Mkdir(child, 0o700))
	t.Chdir(child)
	session := newTestSession(t)
	loaded := mustLoadConfig(t, true)
	testassert.Eq(t, loaded.Models.Kanban["codex"]["large_model"], session.Config.Models.Kanban["codex"]["large_model"], "inherited overlay changed model")
	testassert.Eq(t, testkit.ReadFile(t, path), string(original), "inherited overlay changed")
}

func mustLoadConfig(t *testing.T, allowInvalid bool) *config.Config {
	t.Helper()
	cfg, err := config.Load(allowInvalid)
	testassert.NoErr(t, err)
	return cfg
}

func mustLoadScope(t *testing.T, allowInvalid bool) *config.Config {
	t.Helper()
	cfg, err := config.LoadScope(allowInvalid)
	testassert.NoErr(t, err)
	return cfg
}

// welcomeConfig returns a default config with WelcomeComplete enabled and optional mutations.
func welcomeConfig(customize ...func(*config.Config)) *config.Config {
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	for _, fn := range customize {
		fn(cfg)
	}
	return cfg
}

// useColorProfile switches lipgloss to profile for the duration of t.
func useColorProfile(t *testing.T, profile termenv.Profile) {
	t.Helper()
	previous := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(profile)
	t.Cleanup(func() { lipgloss.SetColorProfile(previous) })
}

// assertNotExist fails t unless path does not exist.
func assertNotExist(t *testing.T, path string, msg ...any) {
	t.Helper()
	_, err := os.Lstat(path)
	if len(msg) == 0 {
		testassert.True(t, os.IsNotExist(err), "expected %s not to exist (err=%v)", path, err)
		return
	}
	testassert.True(t, os.IsNotExist(err), msg...)
}

// editJSONFile reads a JSON object from path, mutates it, and writes it back with mode 0600.
func editJSONFile(t *testing.T, path string, mutate func(map[string]any)) {
	t.Helper()
	obj := testkit.ReadJSON[map[string]any](t, path)
	mutate(obj)
	testkit.WriteConfig(t, path, obj)
}

func pressKeys(app *App, keys ...string) {
	for _, k := range keys {
		app.HandleKey(k)
	}
}

func sendKeys(t *testing.T, app *App, keys ...string) {
	t.Helper()
	for _, k := range keys {
		app.HandleKey(k)
		runPendingWork(t, app)
	}
}

func sendDetailKeys(app *App, keys ...string) {
	for _, k := range keys {
		app.handleDetailKey(k)
	}
}

func sendBoardKeys(app *App, keys ...string) {
	for _, k := range keys {
		app.handleBoardKey(k)
	}
}

func appView(app *App) string { return ansi.Strip(app.View()) }

// readySpecText fills placeholders and self-review markers in a task spec template.
func readySpecText(text, discussion string) string {
	text = strings.ReplaceAll(text, "<FILL_IN>", "Ready")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	return strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\n"+discussion+"\n", 1)
}
