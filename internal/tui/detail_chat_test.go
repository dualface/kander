package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/focus"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/testassert"
)

func pinDetailLines(app *App, lines []string) {
	doc := "x"
	if app.Detail == nil {
		app.Detail = &Task{Document: doc}
	} else {
		app.Detail.Document = doc
	}
	app.Width, app.Height = 120, 40
	width := app.detailRenderWidth()
	theme := resolveTheme(app.Theme)
	key := theme + "\x00" + itoa(width) + "\x00" + doc
	plain := append([]string(nil), lines...)
	app.detailCache = detailRender{key: key, styled: plain, plain: plain}
}

func newDetailApp(lines []string, copied *[]string) *App {
	board := BoardPayload{Tasks: []Task{{TaskID: "t", Title: "t", State: "todo"}}}
	app := newApp(true, 60, pageContext{Copied: "Copied"}, func() (BoardPayload, error) {
		return board, nil
	}, func(string) (Task, error) {
		return Task{TaskID: "t", Title: "t", State: "todo", Document: "x"}, nil
	}, "dark", 40, nil, func(text string) (bool, string) {
		if copied != nil {
			*copied = append(*copied, text)
		}
		return true, ""
	})
	app.Width, app.Height = 120, 40
	app.Detail = &Task{TaskID: "t", Title: "t", State: "todo", Document: "x"}
	pinDetailLines(app, lines)
	return app
}

func TestDetailVimWordAndLineKeys(t *testing.T) {
	app := newDetailApp([]string{"hello world", "  next"}, nil)
	app.handleDetailKey("w")
	testassert.Eq(t, app.DetailCursor, [2]int{0, 6}, "w: %v", app.DetailCursor)
	app.handleDetailKey("e")
	testassert.Eq(t, app.DetailCursor, [2]int{0, 10}, "e: %v", app.DetailCursor)
	app.handleDetailKey("b")
	testassert.Eq(t, app.DetailCursor, [2]int{0, 6}, "b: %v", app.DetailCursor)
	app.handleDetailKey("0")
	testassert.Eq(t, app.DetailCursor, [2]int{0, 0}, "0: %v", app.DetailCursor)
	app.handleDetailKey("j")
	app.handleDetailKey("^")
	testassert.Eq(t, app.DetailCursor, [2]int{1, 2}, "^: %v", app.DetailCursor)
	app.handleDetailKey("$")
	testassert.Eq(t, app.DetailCursor, [2]int{1, 6}, "$: %v", app.DetailCursor)
}

func TestDetailCountAndZero(t *testing.T) {
	app := newDetailApp([]string{"one two three four"}, nil)
	app.handleDetailKey("3")
	app.handleDetailKey("w")
	testassert.Eq(t, app.DetailCursor, [2]int{0, 14}, "3w: %v", app.DetailCursor)
	app.handleDetailKey("1")
	app.handleDetailKey("0")
	app.handleDetailKey("h")
	testassert.Eq(t, app.DetailCursor[1], 4, "10h from 14: %v", app.DetailCursor)
	app.handleDetailKey("0")
	testassert.Eq(t, app.DetailCursor, [2]int{0, 0}, "lone 0: %v", app.DetailCursor)
}

func TestDetailVisualWordCopy(t *testing.T) {
	var copied []string
	app := newDetailApp([]string{"hello world"}, &copied)
	app.handleDetailKey("v")
	app.handleDetailKey("e")
	app.handleDetailKey("y")
	testassert.False(t, len(copied) != 1 || copied[0] != "hello", "ve y: %v", copied)
	copied = copied[:0]
	app.DetailCursor = [2]int{0, 0}
	app.handleDetailKey("v")
	app.handleDetailKey("w")
	app.handleDetailKey("y")
	testassert.False(t, len(copied) != 1 || copied[0] != "hello ", "vw y: %v", copied)
	copied = copied[:0]
	app.DetailCursor = [2]int{0, 0}
	app.handleDetailKey("v")
	app.handleDetailKey("$")
	app.handleDetailKey("y")
	testassert.False(t, len(copied) != 1 || copied[0] != "hello world", "v$ y: %v", copied)
}

func TestDetailVisualTextObjectAndFind(t *testing.T) {
	var copied []string
	app := newDetailApp([]string{`use "hi" and x`}, &copied)
	app.DetailCursor = [2]int{0, 5}
	app.handleDetailKey("v")
	app.handleDetailKey("i")
	app.handleDetailKey(`"`)
	app.handleDetailKey("y")
	testassert.False(t, len(copied) != 1 || copied[0] != "hi", "vi\": %v", copied)
	copied = copied[:0]
	app.DetailCursor = [2]int{0, 0}
	app.handleDetailKey("v")
	app.handleDetailKey("f")
	app.handleDetailKey("x")
	app.handleDetailKey("y")
	testassert.False(t, len(copied) != 1 || copied[0] != `use "hi" and x`, "vf x: %v", copied)
	cursor := app.DetailCursor
	app.handleDetailKey("f")
	app.handleDetailKey("z")
	testassert.Eq(t, app.DetailFindWait, "", "failed f left wait=%q", app.DetailFindWait)
	testassert.Eq(t, app.DetailCursor, cursor, "failed f moved cursor: %v", app.DetailCursor)
}

func TestDetailYankOperator(t *testing.T) {
	var copied []string
	app := newDetailApp([]string{"hello world"}, &copied)
	app.handleDetailKey("y")
	app.handleDetailKey("i")
	app.handleDetailKey("w")
	testassert.False(t, len(copied) != 1 || copied[0] != "hello", "yiw: %v", copied)
	testassert.Eq(t, app.DetailCursor, [2]int{0, 0}, "yiw must keep cursor: %v", app.DetailCursor)
	testassert.False(t, app.detailSelectionActive() || app.DetailOp != "", "yiw left pending state")
	copied = copied[:0]
	app.handleDetailKey("y")
	app.handleDetailKey("y")
	testassert.False(t, len(copied) != 1 || copied[0] != "hello world", "yy: %v", copied)
	copied = copied[:0]
	app.DetailCursor = [2]int{0, 6}
	app.handleDetailKey("Y")
	testassert.False(t, len(copied) != 1 || copied[0] != "world", "Y: %v", copied)
}

func TestDetailSearchIgnoresMotions(t *testing.T) {
	app := newDetailApp([]string{"hello world"}, nil)
	app.handleDetailKey("/")
	app.handleDetailKey("w")
	app.handleDetailKey("e")
	testassert.False(t, !app.DetailSearching || app.DetailQuery != "we", "search query=%q searching=%v cursor=%v", app.DetailQuery, app.DetailSearching, app.DetailCursor)
	testassert.Eq(t, app.DetailCursor, [2]int{0, 0}, "search moved cursor: %v", app.DetailCursor)
}

func TestDetailVisualSwapEnds(t *testing.T) {
	app := newDetailApp([]string{"hello"}, nil)
	app.handleDetailKey("v")
	app.handleDetailKey("e")
	testassert.Eq(t, app.DetailCursor, [2]int{0, 5}, "ve cursor: %v", app.DetailCursor)
	app.handleDetailKey("o")
	testassert.Eq(t, app.DetailCursor, [2]int{0, 0}, "o cursor: %v", app.DetailCursor)
	testassert.False(t, app.DetailAnchor == nil || *app.DetailAnchor != [2]int{0, 5}, "o anchor: %v", app.DetailAnchor)
}

func TestDetailEscCancelsPending(t *testing.T) {
	app := newDetailApp([]string{"hello"}, nil)
	app.handleDetailKey("y")
	app.handleDetailKey("esc")
	testassert.False(t, app.DetailOp != "" || app.Detail == nil, "esc cancelled op but closed detail")
	app.handleDetailKey("2")
	app.handleDetailKey("esc")
	testassert.False(t, app.DetailCountOn, "esc left count")
}

func TestDetailEscCancelsFindWait(t *testing.T) {
	var copied []string
	app := newDetailApp([]string{"one two three four"}, &copied)
	app.handleDetailKey("y")
	app.handleDetailKey("f")
	app.handleDetailKey("esc")
	testassert.False(t, app.DetailOp != "" || app.DetailFindWait != "" || app.DetailCountOn, "esc left pending: op=%q wait=%q countOn=%v", app.DetailOp, app.DetailFindWait, app.DetailCountOn)
	app.handleDetailKey("y")
	testassert.Eq(t, len(copied), 0, "yf esc y yanked: %v", copied)
	testassert.Eq(t, app.DetailOp, "y", "second y should enter operator-pending, op=%q", app.DetailOp)
	app.handleDetailKey("esc")
	app.handleDetailKey("3")
	app.handleDetailKey("f")
	app.handleDetailKey("esc")
	app.handleDetailKey("w")
	testassert.Eq(t, app.DetailCursor, [2]int{0, 4}, "3f esc w should be 1w, cursor=%v", app.DetailCursor)
}

func TestDetailRepeatFindKeepsLastCommand(t *testing.T) {
	app := newDetailApp([]string{"x a x b x"}, nil)
	app.handleDetailKey("f")
	app.handleDetailKey("x")
	testassert.Eq(t, app.DetailCursor, [2]int{0, 4}, "fx: %v", app.DetailCursor)
	testassert.Eq(t, app.DetailLastFind, "f", "last find after fx: %q", app.DetailLastFind)
	app.handleDetailKey(",")
	testassert.Eq(t, app.DetailCursor, [2]int{0, 0}, "comma: %v", app.DetailCursor)
	testassert.Eq(t, app.DetailLastFind, "f", "comma must keep last find: %q", app.DetailLastFind)
	app.handleDetailKey(";")
	testassert.Eq(t, app.DetailCursor, [2]int{0, 4}, "semicolon after comma: %v", app.DetailCursor)
	testassert.Eq(t, app.DetailLastFind, "f", "semicolon must keep last find: %q", app.DetailLastFind)
}

func TestDetailYankPercentIncludesCloser(t *testing.T) {
	var copied []string
	app := newDetailApp([]string{"fn(a[0])"}, &copied)
	app.DetailCursor = [2]int{0, 7}
	app.handleDetailKey("y")
	app.handleDetailKey("%")
	testassert.False(t, len(copied) != 1 || copied[0] != "(a[0])", "y%% from closer: %v", copied)
	copied = copied[:0]
	app.DetailCursor = [2]int{0, 7}
	app.handleDetailKey("v")
	app.handleDetailKey("%")
	app.handleDetailKey("y")
	testassert.False(t, len(copied) != 1 || copied[0] != "(a[0])", "v%% y from closer: %v", copied)
}

func TestDetailLineVisualTextObjectYanksChar(t *testing.T) {
	var copied []string
	app := newDetailApp([]string{"hello world extra"}, &copied)
	app.handleDetailKey("V")
	app.handleDetailKey("b")
	app.handleDetailKey("i")
	app.handleDetailKey("w")
	testassert.Eq(t, app.DetailSelectMode, "char", "V iw should switch to char, mode=%q", app.DetailSelectMode)
	app.handleDetailKey("y")
	testassert.False(t, len(copied) != 1 || copied[0] != "extra", "V b iw y: %v", copied)
}

func TestDetailTillYankExcludesTarget(t *testing.T) {
	var copied []string
	app := newDetailApp([]string{"hello,world"}, &copied)
	app.handleDetailKey("y")
	app.handleDetailKey("t")
	app.handleDetailKey(",")
	testassert.False(t, len(copied) != 1 || copied[0] != "hello", "yt,: %v", copied)
}

func TestWordMotions(t *testing.T) {
	lines := []string{"hello world", "你好,x"}
	testassert.Eq(t, wordForward(lines, detailPos{0, 0}, false), (detailPos{0, 6}), "w from start")
	testassert.Eq(t, wordForward(lines, detailPos{0, 4}, false), (detailPos{0, 6}), "w from middle")
	testassert.Eq(t, wordForward(lines, detailPos{0, 6}, false), (detailPos{1, 0}), "w across line")
	testassert.Eq(t, wordBack(lines, detailPos{0, 6}, false), (detailPos{0, 0}), "b to first word")
	testassert.Eq(t, wordBack(lines, detailPos{0, 3}, false), (detailPos{0, 0}), "b from middle")
	testassert.Eq(t, wordEnd(lines, detailPos{0, 0}, false), (detailPos{0, 4}), "e from start")
	testassert.Eq(t, wordEnd(lines, detailPos{0, 4}, false), (detailPos{0, 10}), "e to next word end")
	testassert.Eq(t, wordForward(lines, detailPos{1, 0}, false), (detailPos{1, 2}), "w CJK then punct")
	testassert.Eq(t, wordForward(lines, detailPos{1, 2}, false), (detailPos{1, 3}), "w punct then latin")
	start := detailPos{1, 3}
	testassert.Eq(t, wordForward(lines, start, false), start, "w at last word")
}

func TestWORDMotions(t *testing.T) {
	lines := []string{"foo.bar baz"}
	testassert.Eq(t, wordForward(lines, detailPos{0, 0}, true), (detailPos{0, 8}), "W skips punct")
	testassert.Eq(t, wordEnd(lines, detailPos{0, 0}, true), (detailPos{0, 6}), "E to WORD end")
}

func TestLineMotions(t *testing.T) {
	lines := []string{"  hello", ""}
	testassert.Eq(t, lineBegin(detailPos{0, 5}), (detailPos{0, 0}), "0")
	testassert.Eq(t, lineFirstNonBlank(lines, detailPos{0, 5}), (detailPos{0, 2}), "^")
	testassert.Eq(t, lineFirstNonBlank(lines, detailPos{1, 0}), (detailPos{1, 0}), "^ blank")
	testassert.Eq(t, lineEnd(lines, detailPos{0, 0}), (detailPos{0, 7}), "$")
}

func TestParagraphMotions(t *testing.T) {
	lines := []string{"aaa", "", "bbb", "", "ccc"}
	testassert.Eq(t, paraForward(lines, detailPos{0, 1}), (detailPos{1, 0}), "}")
	testassert.Eq(t, paraForward(lines, detailPos{1, 0}), (detailPos{3, 0}), "} from blank")
	testassert.Eq(t, paraBack(lines, detailPos{2, 1}), (detailPos{1, 0}), "{")
	testassert.Eq(t, paraBack(lines, detailPos{0, 0}), (detailPos{0, 0}), "{ at top")
}

func TestMatchBracket(t *testing.T) {
	lines := []string{"fn(a[0])"}
	got, ok := matchBracket(lines, detailPos{0, 2})
	testassert.False(t, !ok || got != (detailPos{0, 7}), "percent from (: %+v ok=%v", got, ok)
	got, ok = matchBracket(lines, detailPos{0, 4})
	testassert.False(t, !ok || got != (detailPos{0, 6}), "percent from [: %+v ok=%v", got, ok)
	testassert.False(t, testassert.OkOf(matchBracket([]string{"plain text"}, detailPos{0, 0})), "percent with no bracket must not move")
	nested := []string{"{", "  (x)", "}"}
	got, ok = matchBracket(nested, detailPos{0, 0})
	testassert.False(t, !ok || got != (detailPos{2, 0}), "percent nested: %+v ok=%v", got, ok)
}

func TestFindChar(t *testing.T) {
	lines := []string{"abxcxd"}
	got, ok := findChar(lines, detailPos{0, 0}, 'x', true, false, 1)
	testassert.False(t, !ok || got != (detailPos{0, 2}), "f: %+v ok=%v", got, ok)
	got, ok = findChar(lines, detailPos{0, 0}, 'x', true, true, 1)
	testassert.False(t, !ok || got != (detailPos{0, 1}), "t: %+v ok=%v", got, ok)
	got, ok = findChar(lines, detailPos{0, 0}, 'x', true, false, 2)
	testassert.False(t, !ok || got != (detailPos{0, 4}), "2f: %+v ok=%v", got, ok)
	testassert.False(t, testassert.OkOf(findChar(lines, detailPos{0, 0}, 'z', true, false, 1)), "missing f must fail")
	got, ok = findChar(lines, detailPos{0, 5}, 'x', false, false, 1)
	testassert.False(t, !ok || got != (detailPos{0, 4}), "F: %+v ok=%v", got, ok)
}

func TestQuoteAndWordObjects(t *testing.T) {
	start, end, ok := quoteRange(`say "hi" now`, 5, '"', false, 1)
	testassert.False(t, !ok || start != 5 || end != 7, "i\": %d %d ok=%v", start, end, ok)
	start, end, ok = quoteRange(`say "hi" now`, 5, '"', true, 1)
	testassert.False(t, !ok || start != 4 || end != 8, "a\": %d %d ok=%v", start, end, ok)
	start, end, ok = quoteRange("use `code` here", 5, '`', false, 1)
	testassert.False(t, !ok || start != 5 || end != 9, "i`: %d %d ok=%v", start, end, ok)
	lines := []string{"hello world"}
	s, e, ok := wordRange(lines, detailPos{0, 1}, false, false, 1)
	testassert.False(t, !ok || s != (detailPos{0, 0}) || e != (detailPos{0, 5}), "iw: %+v %+v ok=%v", s, e, ok)
	s, e, ok = wordRange(lines, detailPos{0, 1}, false, true, 1)
	testassert.False(t, !ok || s != (detailPos{0, 0}) || e != (detailPos{0, 6}), "aw: %+v %+v ok=%v", s, e, ok)
}

func TestVisualExclusiveEnd(t *testing.T) {
	lines := []string{"hello"}
	origin := detailPos{0, 0}
	got := visualExclusiveEnd(lines, origin, detailPos{0, 4})
	testassert.Eq(t, got, (detailPos{0, 5}), "inclusive forward: %+v", got)
	got = visualExclusiveEnd(lines, origin, detailPos{0, 5})
	testassert.Eq(t, got, (detailPos{0, 5}), "already EOL: %+v", got)
	got = visualExclusiveEnd(lines, detailPos{0, 4}, detailPos{0, 0})
	testassert.Eq(t, got, (detailPos{0, 0}), "backward helper leaves dest: %+v", got)
	testassert.Eq(t, bumpExclusive(lines, detailPos{0, 4}), (detailPos{0, 5}), "bump origin for inclusive reverse")
}

func TestConfirmKeyAction(t *testing.T) {
	cases := []struct {
		phase confirmPhase
		key   string
		want  confirmAction
	}{
		{confirmReady, "y", confirmAccept},
		{confirmReady, "Y", confirmAccept},
		{confirmReady, "n", confirmCancel},
		{confirmReady, "N", confirmCancel},
		{confirmReady, "esc", confirmCancel},
		{confirmReady, "enter", confirmIgnore},
		{confirmReady, "q", confirmIgnore},
		{confirmLoading, "y", confirmWait},
		{confirmLoading, "Y", confirmWait},
		{confirmLoading, "n", confirmCancel},
		{confirmLoading, "N", confirmCancel},
		{confirmLoading, "esc", confirmCancel},
		{confirmLoading, "enter", confirmIgnore},
		{confirmRunning, "y", confirmIgnore},
		{confirmRunning, "n", confirmIgnore},
		{confirmRunning, "esc", confirmIgnore},
		{confirmFinished, "x", confirmClose},
		{confirmFinished, "y", confirmClose},
		{confirmFinished, "esc", confirmClose},
	}
	for _, tc := range cases {
		testassert.Eq(t, confirmKeyAction(tc.phase, tc.key), tc.want, "phase=%d key=%q", tc.phase, tc.key)
	}
}

func TestConfirmReadyKeysOnStartAndTakeover(t *testing.T) {
	start := startTestApp("todo")
	start.StartTask = func(startRequest) (launch.StartResult, error) {
		return launch.StartResult{}, nil
	}
	openStart := func() {
		start.confirmSelectedStart()
		finishStartPreview(start)
	}
	openStart()

	app, _, _ := takeoverListApp(t, func(context.Context, issue.Repository, int, issue.TriageOptions) (issue.TriageOutcome, error) {
		return issue.TriageOutcome{Agent: "claude", Launcher: "tmux"}, nil
	})
	openTakeover := func() {
		app.HandleKey("s")
		runPendingWork(t, app)
	}
	openTakeover()

	type dialog struct {
		name   string
		app    *App
		open   func() bool
		reopen func()
		accept func() bool
	}
	cases := []dialog{
		{
			name:   "start",
			app:    start,
			open:   func() bool { return start.StartConfirmation != nil },
			reopen: openStart,
			accept: func() bool {
				return start.StartConfirmation != nil && start.StartConfirmation.phase == confirmRunning
			},
		},
		{
			name:   "takeover",
			app:    app,
			open:   func() bool { return app.Takeover != nil },
			reopen: openTakeover,
			accept: func() bool {
				return app.Takeover != nil && app.Takeover.phase == confirmRunning
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, key := range []string{"enter", "q", "s", " "} {
				tc.app.HandleKey(key)
				testassert.True(t, tc.open(), "ignored %q closed the dialog", key)
			}
			for _, key := range []string{"n", "N", "esc"} {
				tc.app.HandleKey(key)
				testassert.False(t, tc.open(), "%q must cancel", key)
				tc.reopen()
			}
			tc.app.HandleKey("Y")
			testassert.True(t, tc.accept(), "Y must confirm")
		})
	}
}

func TestConfirmLoadingAndRunningKeys(t *testing.T) {
	app := startTestApp("todo")
	app.confirmSelectedStart()
	testassert.Eq(t, app.StartConfirmation.phase, confirmLoading, "expected loading")
	app.HandleKey("enter")
	app.HandleKey("q")
	testassert.NotNil(t, app.StartConfirmation, "loading ignored keys closed the dialog")
	app.HandleKey("y")
	testassert.False(t, app.StartConfirmation.phase != confirmLoading || !strings.Contains(app.CopyNotice, config.Text("dialog.loading_keys")), "loading y must wait")
	app.HandleKey("n")
	testassert.Nil(t, app.StartConfirmation, "loading n must cancel")

	app = startTestApp("todo")
	app.StartTask = func(startRequest) (launch.StartResult, error) { return launch.StartResult{}, nil }
	app.confirmSelectedStart()
	finishStartPreview(app)
	app.HandleKey("y")
	testassert.Eq(t, app.StartConfirmation.phase, confirmRunning, "expected running")
	for _, key := range []string{"y", "n", "esc", "enter", "q"} {
		app.HandleKey(key)
		testassert.False(t, app.StartConfirmation == nil || app.StartConfirmation.phase != confirmRunning, "running key %q escaped", key)
	}
}

func TestConfirmFinishedAnyKeyAndWheel(t *testing.T) {
	app := startTestApp("todo")
	app.confirmSelectedStart()
	finishStartPreview(app)
	app.StartConfirmation.finish(strings.Repeat("result line\n", 8), false)
	app.Width, app.Height = 40, 10
	app.View()
	app.HandleMouse(0, 0, mouseBtn5Pressed)
	testassert.False(t, app.StartConfirmation == nil || app.StartConfirmation.phase != confirmFinished, "wheel closed the result")
	app.HandleKey("x")
	testassert.Nil(t, app.StartConfirmation, "any key must close the result")
}

func TestOptionsRestoreAndHerdrUseReadyConfirm(t *testing.T) {
	_, panel := openPanel(t)
	panel.current = sectionInterface
	panel.openRestoreConfirm()
	testassert.False(t, panel.confirm == nil || panel.confirm.phase != confirmReady, "restore must open a ready-only dialog")
	drivePanel(panel, keyMsg("enter"))
	testassert.NotNil(t, panel.confirm, "enter must be ignored")
	drivePanel(panel, keyMsg("n"))
	testassert.Nil(t, panel.confirm, "n must cancel restore")

	pumpPanel(panel, panel.beginDoctor(menu.TerminalTools{}))
	testassert.False(t, panel.confirm == nil || panel.confirmKind != optionsConfirmHerdr, "herdr must open a ready-only dialog")
	drivePanel(panel, keyMsg("q"))
	testassert.NotNil(t, panel.confirm, "other keys must be ignored")
	drivePanel(panel, keyMsg("esc"))
	testassert.Nil(t, panel.confirm, "esc must skip herdr install")
}

func TestConfirmIgnoresCtrlCOnTakeoverAndOptions(t *testing.T) {
	app, _, _ := takeoverListApp(t, func(context.Context, issue.Repository, int, issue.TriageOptions) (issue.TriageOutcome, error) {
		return issue.TriageOutcome{Agent: "claude", Launcher: "tmux"}, nil
	})
	app.HandleKey("s")
	runPendingWork(t, app)
	app.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	testassert.False(t, !app.Running || app.Takeover == nil, "ctrl-c must be ignored on the takeover dialog")

	host, panel := openPanel(t)
	panel.current = sectionInterface
	panel.openRestoreConfirm()
	host.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	testassert.False(t, !host.Running || panel.confirm == nil, "ctrl-c must be ignored on the options confirm")
}

func TestOptionsConfirmHintUsesDialogKeys(t *testing.T) {
	_, panel := openPanel(t)
	panel.current = sectionInterface
	panel.openRestoreConfirm()
	if panel.pageHint() != config.Text("dialog.keys") {
		t.Fatalf("hint=%q", panel.pageHint())
	}
}

// chatApp builds a board app with fake chat bindings. start answers every
// submission; the returned slices record the messages and focused addresses.
func chatApp(t *testing.T, start func(string) (launch.ChatResult, error)) (*App, *[]string, *[]string) {
	t.Helper()
	app := newApp(true, 30, tuiPageContext(), func() (BoardPayload, error) { return BoardPayload{}, nil },
		func(string) (Task, error) { return Task{}, errors.New("no detail") }, "dark", 1, nil, nil)
	app.Width, app.Height = 120, 30
	app.PrepareChat = func() (launch.ChatPreview, error) {
		return launch.ChatPreview{Agent: "codex", Launcher: "tmux"}, nil
	}
	messages, focused := &[]string{}, &[]string{}
	app.StartChat = func(message string) (launch.ChatResult, error) {
		*messages = append(*messages, message)
		return start(message)
	}
	app.FocusWindow = func(_ context.Context, address string) focus.Result {
		*focused = append(*focused, address)
		return focus.Result{Success: true}
	}
	return app, messages, focused
}

func chatStarted(string) (launch.ChatResult, error) {
	return launch.ChatResult{Agent: "codex", Launcher: "tmux", Address: "tmux:$1:@2:%3"}, nil
}

func pressKey(app *App, key tea.KeyMsg) { app.Update(key) }

func typeText(app *App, text string) {
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text)})
}

func openReadyChat(t *testing.T, app *App) {
	t.Helper()
	typeText(app, "c")
	testassert.False(t, app.Chat == nil || app.Chat.phase != chatLoading, "c must open the chat box while the preview loads: %+v", app.Chat)
	runPendingWork(t, app)
	testassert.False(t, app.Chat.phase != chatReady || app.Chat.agent != "codex" || app.Chat.launcher != "tmux", "preview not applied: %+v", app.Chat)
}

func TestChatBoxSubmitsMultilineMessageFocusesAndCloses(t *testing.T) {
	app, messages, focused := chatApp(t, chatStarted)
	openReadyChat(t, app)
	if view := ansi.Strip(app.View()); !strings.Contains(view, config.Text("tui.chat_title")) || !strings.Contains(view, "codex") {
		t.Fatalf("chat box not rendered:\n%s", view)
	}

	typeText(app, "first")
	pressKey(app, tea.KeyMsg{Type: tea.KeyEnter})
	typeText(app, "second")
	testassert.Eq(t, app.Chat.input.Value(), "first\nsecond", "Enter must insert a newline")

	pressKey(app, tea.KeyMsg{Type: tea.KeyCtrlS})
	if app.Chat.phase != chatRunning || len(*messages) != 0 {
		t.Fatalf("Ctrl+S must start in the background: phase=%v calls=%v", app.Chat.phase, *messages)
	}
	runPendingWork(t, app)
	if len(*messages) != 1 || (*messages)[0] != "first\nsecond" {
		t.Fatalf("messages=%q", *messages)
	}
	if len(*focused) != 1 || (*focused)[0] != "tmux:$1:@2:%3" {
		t.Fatalf("focus must use the full address: %q", *focused)
	}
	testassert.False(t, app.Chat != nil || app.chatDraft != "" || app.CopyNotice != "", "a started chat must close the box without a board notice: chat=%+v draft=%q notice=%q", app.Chat, app.chatDraft, app.CopyNotice)
}

func TestStatusChatClickOpensChatBox(t *testing.T) {
	app, _, _ := chatApp(t, chatStarted)
	app.dismissWelcome()
	clickOptionsText(t, app, config.Text("tui.status_chat"))
	testassert.False(t, app.Chat == nil || app.Chat.phase != chatLoading, "status chat click must open the chat box: %+v", app.Chat)
}

func TestChatBoxCtrlJInsertsNewlineWithoutSending(t *testing.T) {
	app, messages, _ := chatApp(t, chatStarted)
	openReadyChat(t, app)

	typeText(app, "first")
	pressKey(app, tea.KeyMsg{Type: tea.KeyCtrlJ})
	typeText(app, "second")
	testassert.Eq(t, app.Chat.input.Value(), "first\nsecond", "Ctrl+J must insert a newline")
	if app.Chat.phase != chatReady || len(*messages) != 0 {
		t.Fatalf("Ctrl+J must not send: phase=%v calls=%v", app.Chat.phase, *messages)
	}
}

func TestChatBoxEscKeepsTheDraftAndRejectsBlankMessages(t *testing.T) {
	app, messages, _ := chatApp(t, chatStarted)
	openReadyChat(t, app)

	typeText(app, "   ")
	pressKey(app, tea.KeyMsg{Type: tea.KeyCtrlS})
	testassert.False(t, app.Chat.phase != chatReady || app.pendingWork != nil || app.Chat.status != config.Text("tui.chat_empty"), "blank message must not start: %+v", app.Chat)

	typeText(app, "draft")
	pressKey(app, tea.KeyMsg{Type: tea.KeyEsc})
	testassert.Nil(t, app.Chat, "Esc must close the chat box")
	openReadyChat(t, app)
	testassert.Eq(t, app.Chat.input.Value(), "   draft", "draft not restored")
	if len(*messages) != 0 {
		t.Fatalf("nothing should have started: %q", *messages)
	}
}

func TestChatBoxFailureKeepsTheMessageForRetry(t *testing.T) {
	fail := true
	app, messages, focused := chatApp(t, func(message string) (launch.ChatResult, error) {
		if fail {
			return launch.ChatResult{}, errors.New("tmux exploded")
		}
		return chatStarted(message)
	})
	openReadyChat(t, app)
	typeText(app, "hello")
	pressKey(app, tea.KeyMsg{Type: tea.KeyCtrlS})

	// Keys are ignored while the start runs, Esc and Ctrl+C included.
	typeText(app, "x")
	pressKey(app, tea.KeyMsg{Type: tea.KeyEsc})
	pressKey(app, tea.KeyMsg{Type: tea.KeyCtrlC})
	testassert.False(t, !app.Running || app.Chat == nil || app.Chat.input.Value() != "hello", "running chat must ignore keys: %+v", app.Chat)
	runPendingWork(t, app)
	testassert.False(t, app.Chat.phase != chatReady || app.Chat.input.Value() != "hello" || !strings.Contains(app.Chat.status, "tmux exploded"), "failure must keep the input and show the error: %+v", app.Chat)
	if len(*focused) != 0 {
		t.Fatalf("a failed start must not focus: %q", *focused)
	}

	fail = false
	pressKey(app, tea.KeyMsg{Type: tea.KeyCtrlS})
	runPendingWork(t, app)
	if len(*messages) != 2 || (*messages)[1] != "hello" || app.Chat != nil || app.chatDraft != "" {
		t.Fatalf("retry did not start the kept message and close: %q chat=%+v draft=%q", *messages, app.Chat, app.chatDraft)
	}
}

func TestChatBoxUnavailableLauncherNeverStarts(t *testing.T) {
	app, messages, _ := chatApp(t, chatStarted)
	app.PrepareChat = func() (launch.ChatPreview, error) {
		return launch.ChatPreview{}, errors.New("launcher foreground would take over the board's terminal")
	}
	typeText(app, "c")
	runPendingWork(t, app)
	testassert.Eq(t, app.Chat.phase, chatUnavailable, "phase=%v", app.Chat.phase)
	if view := ansi.Strip(app.View()); !strings.Contains(view, "foreground") {
		t.Fatalf("reason missing:\n%s", view)
	}
	typeText(app, "hello")
	pressKey(app, tea.KeyMsg{Type: tea.KeyCtrlS})
	testassert.False(t, app.pendingWork != nil || len(*messages) != 0, "an unavailable chat must not start")
}

func TestChatBoxDropsStaleResults(t *testing.T) {
	app, _, _ := chatApp(t, chatStarted)
	app.PrepareChat = func() (launch.ChatPreview, error) {
		return launch.ChatPreview{Agent: "stale", Launcher: "tmux"}, nil
	}
	typeText(app, "c")
	stalePreview := app.pendingWork
	app.pendingWork = nil
	pressKey(app, tea.KeyMsg{Type: tea.KeyEsc})
	typeText(app, "c")
	// The reopened box is still loading, so only the sequence can reject the
	// preview requested by the closed box.
	app.applyWork(stalePreview())
	testassert.False(t, app.Chat.phase != chatLoading || app.Chat.agent != "", "stale preview applied: %+v", app.Chat)

	runPendingWork(t, app)
	typeText(app, "hello")
	pressKey(app, tea.KeyMsg{Type: tea.KeyCtrlS})
	app.pendingWork = nil
	app.applyWork(chatStartResult{sequence: app.Chat.sequence - 1, result: launch.ChatResult{Address: "tmux:old"}})
	testassert.False(t, app.Chat.phase != chatRunning || app.Chat.input.Value() != "hello", "stale start result applied: %+v", app.Chat)
}

func TestChatBoxWithoutBoardOnlyShowsANotice(t *testing.T) {
	app, _, _ := chatApp(t, chatStarted)
	app.StartChat = nil
	typeText(app, "c")
	testassert.False(t, app.Chat != nil || app.pendingWork != nil, "no chat box may open without a board")
	testassert.Eq(t, app.CopyNotice, config.Text("tui.chat_no_board"), "notice=%q", app.CopyNotice)
}

func TestChatBoxFocusFailureIsOnlyANotice(t *testing.T) {
	app, _, _ := chatApp(t, chatStarted)
	app.FocusWindow = func(context.Context, string) focus.Result {
		return focus.Result{Message: "pane is gone"}
	}
	openReadyChat(t, app)
	typeText(app, "hello")
	pressKey(app, tea.KeyMsg{Type: tea.KeyCtrlS})
	runPendingWork(t, app)
	testassert.False(t, app.Chat != nil || app.chatDraft != "", "focus failure must still close the box: chat=%+v draft=%q", app.Chat, app.chatDraft)
	testassert.False(t, !strings.Contains(app.CopyNotice, "pane is gone") || !strings.Contains(app.CopyNotice, "tmux:$1:@2:%3"), "focus failure must be a board notice: %q", app.CopyNotice)
}
