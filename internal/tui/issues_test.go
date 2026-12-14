package tui

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/testassert"
)

type fakeIssues struct {
	repository issue.Repository
	resolveErr error

	listResult func(call int, query issue.IssueQuery) (issue.IssuePage, error)
	getResult  func(call int, number int, withComments bool) (issue.IssueSnapshot, error)

	resolveCalls int
	listCalls    int
	getCalls     int
	queries      []issue.IssueQuery
	numbers      []int
	withComments []bool
}

func newFakeIssues() *fakeIssues {
	return &fakeIssues{repository: issue.Repository{
		Host: "github.com", Owner: "dualface", Name: "kander",
		URL: "https://github.com/dualface/kander", Remote: "origin",
	}}
}

func (f *fakeIssues) ResolveRepository(context.Context, string, string) (issue.Repository, error) {
	f.resolveCalls++
	return f.repository, f.resolveErr
}

func (f *fakeIssues) ListIssues(_ context.Context, _ issue.Repository, query issue.IssueQuery) (issue.IssuePage, error) {
	f.listCalls++
	f.queries = append(f.queries, query)
	if f.listResult == nil {
		return issue.IssuePage{Repository: f.repository, Limit: query.Limit}, nil
	}
	return f.listResult(f.listCalls, query)
}

func (f *fakeIssues) GetIssue(_ context.Context, _ issue.Repository, number int, withComments bool) (issue.IssueSnapshot, error) {
	f.getCalls++
	f.numbers = append(f.numbers, number)
	f.withComments = append(f.withComments, withComments)
	if f.getResult == nil {
		return issue.IssueSnapshot{}, nil
	}
	return f.getResult(f.getCalls, number, withComments)
}

func issuesTestApp(t *testing.T, provider issue.IssueProvider, width, height int) *App {
	t.Helper()
	task := Task{TaskID: "task-1", Title: "Task", State: "working", Document: "- WINDOW: herdr:w1:t2:w1:p3\n"}
	app := newApp(true, 30, tuiPageContext(), func() (BoardPayload, error) {
		return BoardPayload{Tasks: []Task{task}}, nil
	}, func(string) (Task, error) { return task, nil }, "dark", 1, nil, nil)
	app.Width, app.Height = width, height
	app.IssueProvider = func() issue.IssueProvider { return provider }
	app.OpenBrowser = func(string) error { return nil }
	app.refreshBoard()
	return app
}

func defaultPage(limit int) func(int, issue.IssueQuery) (issue.IssuePage, error) {
	return func(_ int, query issue.IssueQuery) (issue.IssuePage, error) {
		return issue.IssuePage{Limit: query.Limit, Issues: []issue.IssueSummary{
			{Number: 42, Title: "Fix the widget crash", State: "open", Labels: []string{"bug"}, UpdatedAt: time.Date(2026, 9, 11, 2, 3, 0, 0, time.UTC)},
			{Number: 41, Title: "Docs update", State: "open", Labels: []string{"docs"}, UpdatedAt: time.Date(2026, 9, 10, 1, 0, 0, 0, time.UTC)},
		}}, nil
	}
}

func defaultSnapshot(t *testing.T) issue.IssueSnapshot {
	t.Helper()
	return issue.IssueSnapshot{
		Number: 42, Title: "Fix the widget crash", State: "open", Author: "alice",
		URL:            "https://github.com/dualface/kander/issues/42",
		Body:           "Steps to reproduce:\n\n1. open the board\n",
		CreatedAt:      time.Date(2026, 9, 10, 1, 0, 0, 0, time.UTC),
		UpdatedAt:      time.Date(2026, 9, 11, 2, 3, 0, 0, time.UTC),
		FetchedAt:      time.Date(2026, 9, 11, 3, 0, 0, 0, time.UTC),
		CommentsLoaded: true,
		Comments: []issue.IssueComment{
			{Author: "carol", Body: "Confirmed on Linux.", CreatedAt: time.Date(2026, 9, 11, 2, 10, 0, 0, time.UTC)},
		},
	}
}

// runPendingWork executes the queued background task and applies its result,
// exactly like program.Update does for a workMsg.
func runPendingWork(t *testing.T, app *App) {
	t.Helper()
	applyWorkCmd(t, app, app.takePending())
}

func TestIssuesOpenLoadsListAndClosesCleanly(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	app := issuesTestApp(t, fake, 120, 30)
	app.Model.SelectTaskIndex("working", 0)
	selected, scroll := app.Model.SelectedIndexes["working"], app.Model.Scrolls["working"]

	app.HandleKey("g")
	testassert.False(t, app.Issues == nil || !app.Issues.loading || app.Issues.state != issue.IssueStateOpen, "overlay did not open for loading: %+v", app.Issues)
	testassert.Eq(t, fake.listCalls, 0, "list request must run in the background")
	runPendingWork(t, app)
	if len(app.Issues.items) != 2 || app.Issues.loading {
		t.Fatalf("items=%d loading=%v", len(app.Issues.items), app.Issues.loading)
	}
	if fake.queries[0].Limit != issuesListLimit || fake.queries[0].State != issue.IssueStateOpen {
		t.Fatalf("query=%+v", fake.queries[0])
	}
	view := ansi.Strip(app.View())
	for _, want := range []string{"#42", "Fix the widget crash", "bug"} {
		testassert.Contains(t, view, want, "view missing %q:\n%s", want, view)
	}
	testassert.Contains(t, view, app.Context.issueStateLabel(issue.IssueStateOpen), "view missing the state filter:\n%s", view)

	app.HandleKey("esc")
	testassert.Nil(t, app.Issues, "esc must close the overlay")
	if app.Model.SelectedIndexes["working"] != selected || app.Model.Scrolls["working"] != scroll {
		t.Fatalf("board state changed: selected=%d/%d scroll=%d/%d", app.Model.SelectedIndexes["working"], selected, app.Model.Scrolls["working"], scroll)
	}
	testassert.NotContains(t, ansi.Strip(app.View()), "#42", "issues popup survived closing")
}

func TestIssuesStateCycleAndFilters(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	app := issuesTestApp(t, fake, 120, 30)
	app.HandleKey("g")
	runPendingWork(t, app)

	app.HandleKey("tab")
	runPendingWork(t, app)
	testassert.Eq(t, fake.queries[len(fake.queries)-1].State, issue.IssueStateClosed, "tab must move to closed: %+v", fake.queries)
	app.HandleKey("tab")
	runPendingWork(t, app)
	testassert.Eq(t, fake.queries[len(fake.queries)-1].State, issue.IssueStateAll, "tab must move to all: %+v", fake.queries)
	app.HandleKey("tab")
	runPendingWork(t, app)
	testassert.Eq(t, fake.queries[len(fake.queries)-1].State, issue.IssueStateOpen, "tab must wrap to open: %+v", fake.queries)

	app.HandleKey("/")
	for _, key := range []string{"c", "r", "a", "s", "h"} {
		app.HandleKey(key)
	}
	app.HandleKey("enter")
	runPendingWork(t, app)
	testassert.Eq(t, fake.queries[len(fake.queries)-1].Search, "crash", "search")

	app.HandleKey("l")
	app.HandleKey("b")
	app.HandleKey("u")
	app.HandleKey("g")
	app.HandleKey("enter")
	runPendingWork(t, app)
	last := fake.queries[len(fake.queries)-1]
	testassert.False(t, len(last.Labels) != 1 || last.Labels[0] != "bug", "labels=%v", last.Labels)

	// Clearing the label restores the unfiltered query.
	app.HandleKey("l")
	app.HandleKey("backspace")
	app.HandleKey("backspace")
	app.HandleKey("backspace")
	app.HandleKey("enter")
	runPendingWork(t, app)
	if len(fake.queries[len(fake.queries)-1].Labels) != 0 {
		t.Fatalf("labels=%v", fake.queries[len(fake.queries)-1].Labels)
	}
	// Escaping the input must not apply the typed value.
	app.HandleKey("l")
	app.HandleKey("d")
	app.HandleKey("esc")
	app.HandleKey("r")
	runPendingWork(t, app)
	if len(fake.queries[len(fake.queries)-1].Labels) != 0 {
		t.Fatalf("esc applied a label: %v", fake.queries[len(fake.queries)-1].Labels)
	}
}

func TestIssuesRefreshKeepsFilters(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	app := issuesTestApp(t, fake, 120, 30)
	app.HandleKey("g")
	runPendingWork(t, app)
	app.HandleKey("r")
	runPendingWork(t, app)
	testassert.Eq(t, fake.listCalls, 2, "refresh did not reload: %d", fake.listCalls)
}

func TestIssuesEnterLoadsDetailWithComments(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	fake.getResult = func(_ int, number int, withComments bool) (issue.IssueSnapshot, error) {
		testassert.False(t, number != 42 || !withComments, "number=%d withComments=%v", number, withComments)
		return defaultSnapshot(t), nil
	}
	app := issuesTestApp(t, fake, 120, 30)
	app.HandleKey("g")
	runPendingWork(t, app)
	app.HandleKey("enter")
	testassert.Eq(t, fake.getCalls, 0, "detail request must run in the background")
	runPendingWork(t, app)
	testassert.False(t, app.Issues.detail == nil || app.Issues.detail.Number != 42, "detail=%+v", app.Issues.detail)
	view := ansi.Strip(app.View())
	for _, want := range []string{"Fix the widget crash", "Steps to reproduce", "Confirmed on Linux.", "carol"} {
		testassert.Contains(t, view, want, "view missing %q:\n%s", want, view)
	}
}

func TestIssuesStaleResultsAreDropped(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = func(call int, query issue.IssueQuery) (issue.IssuePage, error) {
		title := "first"
		if call > 1 {
			title = "second"
		}
		return issue.IssuePage{Limit: query.Limit, Issues: []issue.IssueSummary{
			{Number: call, Title: title, State: "open", UpdatedAt: time.Now()},
		}}, nil
	}
	app := issuesTestApp(t, fake, 120, 30)
	app.HandleKey("g")
	stale := app.pendingWork
	app.HandleKey("tab")
	fresh := app.pendingWork
	testassert.False(t, stale == nil || fresh == nil, "missing queued work")
	// Run the stale request first and then the fresh one; only the newest may land.
	stalePayload := stale()
	freshPayload := fresh()
	app.applyWork(freshPayload)
	app.applyWork(stalePayload)
	testassert.False(t, len(app.Issues.items) != 1 || app.Issues.items[0].Title != "second", "items=%+v", app.Issues.items)

	// A result that lands after the overlay closed must not resurrect it.
	app.HandleKey("esc")
	app.applyWork(stalePayload)
	testassert.Nil(t, app.Issues, "closed overlay was resurrected by a stale result")
}

func TestIssuesStaleDetailDropped(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	fake.getResult = func(call int, number int, _ bool) (issue.IssueSnapshot, error) {
		snapshot := defaultSnapshot(t)
		snapshot.Number = number
		snapshot.Title = "detail call " + itoa(call)
		return snapshot, nil
	}
	app := issuesTestApp(t, fake, 120, 30)
	clock := freezeIssuesClock(t, app)
	app.HandleKey("g")
	runPendingWork(t, app)
	clock.tick()
	stale := app.takePending()
	testassert.NotNil(t, stale, "no content request was queued")
	// The selection moves while the request is still in flight. Only one
	// content request may run at a time, so the new target waits for a tick
	// after the in-flight result lands.
	app.HandleKey("down")
	clock.tick()
	testassert.Nil(t, app.pendingWork, "a second content request started in parallel")
	// The stale detail belongs to issue 42; it is dropped and only clears the
	// loading state.
	applyWorkCmd(t, app, stale)
	testassert.Nil(t, app.Issues.detail, "stale detail landed: %+v", app.Issues.detail)
	testassert.False(t, app.Issues.detailLoading, "the stale result left the loading state behind")
	// The next tick starts the request of the current selection.
	clock.tick()
	fresh := app.takePending()
	testassert.NotNil(t, fresh, "the current selection was never requested")
	applyWorkCmd(t, app, fresh)
	testassert.False(t, app.Issues.detail == nil || app.Issues.detail.Number != 41, "fresh detail missing: %+v", app.Issues.detail)
}

func TestIssuesDetailErrorThenRefresh(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	failing := true
	fake.getResult = func(_ int, _ int, _ bool) (issue.IssueSnapshot, error) {
		if failing {
			return issue.IssueSnapshot{}, &issue.Error{Kind: issue.ErrorTimeout}
		}
		return defaultSnapshot(t), nil
	}
	app := issuesTestApp(t, fake, 120, 30)
	app.HandleKey("g")
	runPendingWork(t, app)
	app.HandleKey("enter")
	runPendingWork(t, app)
	testassert.False(t, app.Issues.detailErr == "" || app.Issues.detail != nil, "detailErr=%q detail=%v", app.Issues.detailErr, app.Issues.detail)
	testassert.False(t, !strings.Contains(app.Issues.detailErr, "超时") && !strings.Contains(app.Issues.detailErr, "timed out"), "detail error not localized: %q", app.Issues.detailErr)
	failing = false
	app.HandleKey("r")
	runPendingWork(t, app)
	runPendingWork(t, app)
	testassert.False(t, app.Issues.detail == nil || app.Issues.detailErr != "", "refresh did not recover: %+v", app.Issues)
}

func TestIssuesLayoutWideAndNarrow(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	fake.getResult = func(int, int, bool) (issue.IssueSnapshot, error) { return defaultSnapshot(t), nil }

	wide := issuesTestApp(t, fake, 160, 34)
	wide.HandleKey("g")
	runPendingWork(t, wide)
	testassert.True(t, wide.issuesLayout().wide, "wide terminal must use two columns")
	wide.HandleKey("enter")
	runPendingWork(t, wide)
	testassert.False(t, wide.Issues.showDetail && !wide.issuesLayout().wide, "wide layout must keep the list visible next to the detail")
	view := ansi.Strip(wide.View())
	for _, want := range []string{"#42", "Fix the widget crash", "Steps to reproduce"} {
		testassert.Contains(t, view, want, "wide view missing %q:\n%s", want, view)
	}

	narrow := issuesTestApp(t, fake, 80, 34)
	narrow.HandleKey("g")
	runPendingWork(t, narrow)
	testassert.False(t, narrow.issuesLayout().wide, "narrow terminal must use pages")
	firstPage := ansi.Strip(narrow.View())
	testassert.False(t, !strings.Contains(firstPage, "#42") || strings.Contains(firstPage, "Steps to reproduce"), "narrow list page wrong:\n%s", firstPage)
	narrow.HandleKey("enter")
	runPendingWork(t, narrow)
	detailPage := ansi.Strip(narrow.View())
	testassert.Contains(t, detailPage, "Steps to reproduce", "narrow detail page missing body:\n%s", detailPage)
	narrow.HandleKey("esc")
	testassert.False(t, narrow.Issues == nil || narrow.Issues.showDetail, "esc must return to the list page before closing")
	narrow.HandleKey("esc")
	testassert.Nil(t, narrow.Issues, "second esc must close the overlay")
}

func TestIssuesMouseSelectsAndOpens(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	fake.getResult = func(int, int, bool) (issue.IssueSnapshot, error) { return defaultSnapshot(t), nil }
	app := issuesTestApp(t, fake, 160, 34)
	app.HandleKey("g")
	runPendingWork(t, app)
	layout := app.issuesLayout()
	secondRow := layout.body.Y + issuesListHeader + issuesItemLines
	app.HandleMouse(layout.body.X+2, secondRow, mouseBtn1Clicked)
	testassert.Eq(t, app.Issues.selected, 1, "selected=%d", app.Issues.selected)
	app.HandleMouse(layout.body.X+2, secondRow, mouseBtn1Clicked|mouseBtn1Double)
	testassert.False(t, fake.getCalls == 0 && app.pendingWork == nil, "double click must request the detail")
	runPendingWork(t, app)
	testassert.Eq(t, app.Issues.detailNumber, 41, "detail number=%d", app.Issues.detailNumber)
	// The wheel scrolls the list when the pointer is over it.
	app.HandleMouse(layout.body.X+2, layout.body.Y+2, mouseBtn4Pressed)
	testassert.Eq(t, app.Issues.selected, 0, "wheel up must move the selection: %d", app.Issues.selected)
}

func TestIssuesBrowserUsesCanonicalURL(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	app := issuesTestApp(t, fake, 120, 30)
	var opened string
	app.OpenBrowser = func(target string) error {
		opened = target
		return nil
	}
	app.HandleKey("g")
	runPendingWork(t, app)
	app.HandleKey("o")
	testassert.Eq(t, opened, "https://github.com/dualface/kander/issues/42", "opened=%q", opened)
	testassert.Eq(t, app.Issues.notice, app.Context.IssuesBrowserOpened, "notice=%q want %q", app.Issues.notice, app.Context.IssuesBrowserOpened)
	testassert.Contains(t, ansi.Strip(app.View()), app.Context.IssuesBrowserOpened, "browser notice missing from the view")

	// A remote identity that does not match its URL is never opened.
	fake.repository.URL = "https://evil.example/dualface/kander"
	opened = ""
	app2 := issuesTestApp(t, fake, 120, 30)
	app2.OpenBrowser = func(target string) error { opened = target; return nil }
	app2.HandleKey("g")
	runPendingWork(t, app2)
	app2.HandleKey("o")
	testassert.Eq(t, opened, "", "untrusted URL was opened: %q", opened)
	testassert.NotEq(t, app2.Issues.notice, "", "rejected browser open must be reported")
}

func TestIssuesBrowserFailureIsReported(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	app := issuesTestApp(t, fake, 120, 30)
	app.OpenBrowser = func(string) error { return errors.New("no opener") }
	app.HandleKey("g")
	runPendingWork(t, app)
	app.HandleKey("o")
	testassert.Contains(t, app.Issues.notice, "no opener", "notice=%q", app.Issues.notice)
}

func TestIssuesHostileRemoteTextIsSanitized(t *testing.T) {
	fake := newFakeIssues()
	hostile := "\x1b[31mred\x1b[0m \x1b]8;;https://evil.example\x07link\x1b]8;;\x07 \u202eevil\u202c"
	fake.listResult = func(_ int, query issue.IssueQuery) (issue.IssuePage, error) {
		return issue.IssuePage{Limit: query.Limit, Issues: []issue.IssueSummary{
			{Number: 42, Title: "hostile " + hostile, State: "open", Labels: []string{hostile}, UpdatedAt: time.Now()},
		}}, nil
	}
	app := issuesTestApp(t, fake, 120, 30)
	app.HandleKey("g")
	runPendingWork(t, app)
	view := ansi.Strip(app.View())
	testassert.False(t, strings.Contains(view, "evil.example") || strings.ContainsRune(view, '\u202e'), "hostile remote text reached the screen:\n%q", view)
}

func TestIssuesBoardKeysAndHelp(t *testing.T) {
	entries := map[string]string{}
	for _, entry := range (&App{}).boardHelpGroups()[0].Entries {
		entries[entry.Keys] = entry.Desc
	}
	testassert.Eq(t, entries["g"], config.Text("tui.browse_github_issues"), "board help must document g for issues")
	testassert.Eq(t, entries["m"], config.Text("actions.menu"), "board help must document m for task actions")
	for _, old := range []string{"s", "f", "F"} {
		testassert.NoKey(t, entries, old, "obsolete board help key %s", old)
	}
	groups := (&App{}).boardHelpGroups()
	foundIssues := false
	for _, group := range groups {
		if group.Title == config.Text("tui.issues_overlay") {
			foundIssues = true
			for _, entry := range group.Entries {
				testassert.False(t, entry.Keys == "i" || entry.Keys == "I" || entry.Keys == "s" || entry.Keys == "g", "board-only help must not advertise card actions without a selection: %s", entry.Keys)
			}
		}
	}
	testassert.True(t, foundIssues, "help must document the issues overlay")

	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	app := issuesTestApp(t, fake, 120, 30)
	app.HandleKey("g")
	testassert.NotNil(t, app.Issues, "g must open the issues overlay")
	runPendingWork(t, app)
	keys := map[string]string{}
	for _, entry := range app.issuesHelpEntries() {
		keys[entry.Keys] = entry.Desc
	}
	testassert.Eq(t, keys["i"], config.Text("tui.import_issue"), "unbound selection help must document import: %+v", keys)
	testassert.NoKey(t, keys, "g", "unbound selection help must not document jump: %+v", keys)
	app.HandleKey("?")
	testassert.False(t, !app.Help || app.Issues == nil, "? must open help above the issues overlay")
	testassert.Contains(t, ansi.Strip(app.View()), config.Text("tui.key_bindings"), "help overlay missing")
	app.HandleKey("x")
	testassert.False(t, app.Help || app.Issues == nil, "closing help must return to the issues overlay")
}

func TestIssuesUsesNoProviderWhenUnbound(t *testing.T) {
	app := issuesTestApp(t, nil, 120, 30)
	app.IssueProvider = nil
	app.HandleKey("g")
	runPendingWork(t, app)
	testassert.False(t, app.Issues == nil || app.Issues.listErr == "", "missing provider must be reported: %+v", app.Issues)
}

func TestIssuesRendersInLightAndDarkThemes(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	fake.getResult = func(int, int, bool) (issue.IssueSnapshot, error) {
		snapshot := defaultSnapshot(t)
		snapshot.Body = "[link](https://evil.example) and plain text"
		return snapshot, nil
	}
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			app := issuesTestApp(t, fake, 120, 30)
			app.Theme = theme
			app.HandleKey("g")
			runPendingWork(t, app)
			app.HandleKey("enter")
			runPendingWork(t, app)
			raw := app.View()
			testassert.NotContains(t, raw, "\x1b]", "an OSC sequence (including terminal hyperlinks) reached the screen")
			plain := ansi.Strip(raw)
			for _, want := range []string{"#42", "Fix the widget crash", "plain text", "Confirmed on Linux."} {
				testassert.Contains(t, plain, want, "%s view missing %q:\n%s", theme, want, plain)
			}
		})
	}
}

// The detail body scrolls through the Bubbles viewport, which clamps every
// offset against the rendered content height.
func TestIssuesDetailScrollsThroughViewport(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	fake.getResult = func(int, int, bool) (issue.IssueSnapshot, error) {
		snapshot := defaultSnapshot(t)
		var body strings.Builder
		body.WriteString("Steps to reproduce:\n\n")
		for line := 1; line <= 80; line++ {
			body.WriteString(itoa(line) + ". step " + itoa(line) + "\n\n")
		}
		body.WriteString("TAIL-MARKER")
		snapshot.Body = body.String()
		return snapshot, nil
	}
	app := issuesTestApp(t, fake, 120, 24)
	app.HandleKey("g")
	runPendingWork(t, app)
	app.HandleKey("enter")
	runPendingWork(t, app)
	st := app.Issues
	testassert.False(t, st == nil || st.detail == nil, "detail was not loaded")
	view := app.issuesDetailView()
	visible, total := view.Height, view.TotalLineCount()
	testassert.False(t, total <= visible, "body needs scrolling: %d lines, %d visible", total, visible)

	app.HandleKey("pgdn")
	app.View()
	testassert.Eq(t, st.detailScroll, visible, "one page moved to %d, want %d", st.detailScroll, visible)
	if view = app.issuesDetailView(); view.YOffset != st.detailScroll {
		t.Fatalf("viewport offset %d, state %d", view.YOffset, st.detailScroll)
	}

	app.HandleKey("end")
	plain := ansi.Strip(app.View())
	testassert.Eq(t, st.detailScroll, total-visible, "end moved to %d, want %d", st.detailScroll, total-visible)
	testassert.Contains(t, plain, "TAIL-MARKER", "tail not visible after end:\n%s", plain)

	app.HandleKey("home")
	app.HandleKey("up")
	app.View()
	testassert.Eq(t, st.detailScroll, 0, "home and up left scroll at %d", st.detailScroll)
	testassert.NotContains(t, ansi.Strip(app.View()), "TAIL-MARKER", "tail still visible after returning to the top")
}

// issuesClock controls the app clock so the debounce is deterministic: the
// overlay tick runs against this clock instead of sleeping on the UI grid.
type issuesClock struct {
	app *App
	now time.Time
}

func freezeIssuesClock(t *testing.T, app *App) *issuesClock {
	t.Helper()
	now := time.Now()
	clock := &issuesClock{app: app, now: now}
	app.Now = func() time.Time { return clock.now }
	app.LastRefresh = now
	return clock
}

// tick advances one full UI interval and runs the overlay tick handling. The
// queued work is handed off by runPendingWork, exactly like program.Update does.
func (c *issuesClock) tick() {
	c.now = c.now.Add(uiTickInterval)
	c.app.issuesTick()
}

// applyWorkCmd runs one queued command that carries a workMsg, so a test can
// land a specific in-flight result out of order.
func applyWorkCmd(t *testing.T, app *App, cmd tea.Cmd) {
	t.Helper()
	testassert.NotNil(t, cmd, "no pending work was queued")
	applyWorkCmds(t, app, cmd)
}

func applyWorkCmds(t *testing.T, app *App, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	switch message := cmd().(type) {
	case tea.BatchMsg:
		for _, item := range message {
			applyWorkCmds(t, app, item)
		}
	case workMsg:
		next := app.applyWork(message.payload)
		applyWorkCmds(t, app, next)
	default:
		t.Fatalf("unexpected message %T", message)
	}
}

func finishQueuedWork(t *testing.T, app *App) {
	t.Helper()
	for i := 0; i < 16; i++ {
		cmd := app.takePending()
		if cmd == nil {
			return
		}
		applyWorkCmds(t, app, cmd)
	}
	t.Fatal("background work did not drain")
}

// cacheTestApp wires the overlay to one cached snapshot and records every cache
// write, so a test can tell a hit, an unchanged refresh and an update apart.
func cacheTestApp(t *testing.T, fake *fakeIssues, cached issue.IssueSnapshot) (*App, *issuesClock, *[]issue.IssueSnapshot) {
	t.Helper()
	app := issuesTestApp(t, fake, 120, 30)
	clock := freezeIssuesClock(t, app)
	saved := &[]issue.IssueSnapshot{}
	app.LoadIssueCache = func(_ issue.Repository, number int) (issue.IssueSnapshot, bool) {
		if number != cached.Number {
			return issue.IssueSnapshot{}, false
		}
		return cached, true
	}
	app.SaveIssueCache = func(snapshot issue.IssueSnapshot) error {
		*saved = append(*saved, snapshot)
		return nil
	}
	return app, clock, saved
}

// Moving the selection repeatedly inside one tick window must produce exactly
// one network request, and the first selection waits for a stable tick too.
func TestIssuesSelectionDebouncesContentRequests(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	fake.getResult = func(_ int, number int, _ bool) (issue.IssueSnapshot, error) {
		snapshot := defaultSnapshot(t)
		snapshot.Number = number
		return snapshot, nil
	}
	app := issuesTestApp(t, fake, 120, 30)
	clock := freezeIssuesClock(t, app)
	app.HandleKey("g")
	runPendingWork(t, app)
	testassert.False(t, fake.getCalls != 0 || app.pendingWork != nil, "content request started before a tick: calls=%d pending=%v", fake.getCalls, app.pendingWork != nil)
	clock.tick()
	runPendingWork(t, app)
	testassert.False(t, fake.getCalls != 1 || fake.numbers[0] != 42, "first request: calls=%d numbers=%v", fake.getCalls, fake.numbers)

	// A burst of movement resets the debounce; only the final target is sent.
	app.HandleKey("down")
	clock.now = clock.now.Add(uiTickInterval / 4)
	app.issuesTick()
	app.HandleKey("up")
	clock.now = clock.now.Add(uiTickInterval / 4)
	app.issuesTick()
	app.HandleKey("down")
	testassert.Nil(t, app.pendingWork, "a request started while the selection was still moving")
	clock.tick()
	runPendingWork(t, app)
	testassert.False(t, fake.getCalls != 2 || fake.numbers[1] != 41, "burst requests: calls=%d numbers=%v", fake.getCalls, fake.numbers)
}

// A selection that does not survive one full tick is never fetched.
func TestIssuesSelectionWaitsForAStableTick(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	app := issuesTestApp(t, fake, 120, 30)
	clock := freezeIssuesClock(t, app)
	app.HandleKey("g")
	runPendingWork(t, app)
	app.HandleKey("down")

	clock.now = clock.now.Add(uiTickInterval / 2)
	app.issuesTick()
	testassert.Nil(t, app.pendingWork, "the armed selection fired before a full stable tick")
	clock.tick()
	runPendingWork(t, app)
	testassert.False(t, fake.getCalls != 1 || fake.numbers[0] != 41, "calls=%d numbers=%v", fake.getCalls, fake.numbers)
}

// A cache hit paints the content before the background refresh, and an
// unchanged refresh keeps the scroll position and the cache file.
func TestIssuesCacheHitPaintsBeforeTheRefresh(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	cached := defaultSnapshot(t)
	fake.getResult = func(int, int, bool) (issue.IssueSnapshot, error) { return cached, nil }
	app, clock, saved := cacheTestApp(t, fake, cached)

	app.HandleKey("g")
	runPendingWork(t, app)
	st := app.Issues
	testassert.False(t, st.detail == nil || st.detail.Number != 42, "cached detail missing: %+v", st.detail)
	testassert.Contains(t, ansi.Strip(app.View()), "Steps to reproduce", "the cached body is not on screen")
	testassert.Eq(t, fake.getCalls, 0, "a cache hit still blocked on the network")

	st.detailScroll = 3
	clock.tick()
	runPendingWork(t, app)
	testassert.Eq(t, fake.getCalls, 1, "refresh calls=%d", fake.getCalls)
	testassert.Eq(t, st.detailScroll, 3, "an unchanged refresh reset the scroll to %d", st.detailScroll)
	if len(*saved) != 0 {
		t.Fatalf("an unchanged refresh rewrote the cache: %+v", *saved)
	}
	testassert.Eq(t, st.notice, "", "an unchanged refresh produced a notice: %q", st.notice)
}

// A changed refresh writes the cache, repaints and reports the update.
func TestIssuesChangedRefreshUpdatesCacheAndNotice(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	cached := defaultSnapshot(t)
	cached.Body = "OLD-BODY"
	refreshed := defaultSnapshot(t)
	refreshed.Body = "NEW-BODY"
	fake.getResult = func(int, int, bool) (issue.IssueSnapshot, error) { return refreshed, nil }
	app, clock, saved := cacheTestApp(t, fake, cached)

	app.HandleKey("g")
	runPendingWork(t, app)
	testassert.False(t, app.Issues.detail == nil || !strings.Contains(app.Issues.detail.Body, "OLD-BODY"), "cached detail: %+v", app.Issues.detail)
	clock.tick()
	runPendingWork(t, app)
	st := app.Issues
	testassert.False(t, st.detail == nil || !strings.Contains(st.detail.Body, "NEW-BODY"), "the refresh did not replace the body: %+v", st.detail)
	if len(*saved) != 1 || !strings.Contains((*saved)[0].Body, "NEW-BODY") {
		t.Fatalf("a changed refresh did not rewrite the cache: %+v", *saved)
	}
	testassert.Eq(t, st.notice, app.Context.IssuesUpdated, "notice=%q want %q", st.notice, app.Context.IssuesUpdated)
	testassert.Contains(t, ansi.Strip(app.View()), app.Context.IssuesUpdated, "the update notice is not visible")
	testassert.Eq(t, st.detailScroll, 0, "changed content left the scroll at %d", st.detailScroll)
}

// Leaving the issue whose request is in flight and coming back must drop the
// abandoned target: the in-flight result owns the detail pane, so the next tick
// may not fetch the issue the user already moved away from.
func TestIssuesMoveAwayAndBackDropsTheAbandonedTarget(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	fake.getResult = func(_ int, number int, _ bool) (issue.IssueSnapshot, error) {
		snapshot := defaultSnapshot(t)
		snapshot.Number = number
		snapshot.Body = "BODY-" + strconv.Itoa(number)
		return snapshot, nil
	}
	app := issuesTestApp(t, fake, 120, 30)
	clock := freezeIssuesClock(t, app)
	app.HandleKey("g")
	runPendingWork(t, app)
	clock.tick()
	inFlight := app.takePending()
	testassert.NotNil(t, inFlight, "no content request was queued")

	app.HandleKey("down")
	app.HandleKey("up")
	testassert.Eq(t, app.Issues.detailNumber, 42, "selection=%d want 42", app.Issues.detailNumber)
	testassert.Eq(t, app.Issues.detailPending, 0, "the abandoned target survived: %d", app.Issues.detailPending)

	applyWorkCmd(t, app, inFlight)
	testassert.False(t, app.Issues.detail == nil || app.Issues.detail.Number != 42, "the in-flight result did not land: %+v", app.Issues.detail)
	clock.tick()
	testassert.Nil(t, app.pendingWork, "an abandoned target started a request")
	testassert.False(t, fake.getCalls != 1 || fake.numbers[0] != 42, "calls=%d numbers=%v", fake.getCalls, fake.numbers)
	displayed := ansi.Strip(app.View())
	testassert.False(t, !strings.Contains(displayed, "BODY-42") || strings.Contains(displayed, "BODY-41"), "the detail pane does not show the selected issue:\n%s", displayed)
}

// A list reload invalidates an in-flight content request: its result is
// dropped, the loading state clears, and the tick fetches the current
// selection again.
func TestIssuesListReloadInvalidatesTheContentRequest(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	fake.getResult = func(int, int, bool) (issue.IssueSnapshot, error) { return defaultSnapshot(t), nil }
	app := issuesTestApp(t, fake, 120, 30)
	clock := freezeIssuesClock(t, app)
	app.HandleKey("g")
	runPendingWork(t, app)
	clock.tick()
	inFlight := app.takePending()
	testassert.NotNil(t, inFlight, "no content request was queued")
	app.HandleKey("r")
	testassert.NotNil(t, app.pendingWork, "the refresh did not queue the list request")
	runPendingWork(t, app)
	testassert.True(t, app.Issues.detailLoading, "the invalidated content request must keep its flight state")
	applyWorkCmd(t, app, inFlight)
	testassert.Nil(t, app.Issues.detail, "an invalidated content request landed: %+v", app.Issues.detail)
	testassert.False(t, app.Issues.detailLoading, "the loading state leaked")
	clock.tick()
	runPendingWork(t, app)
	testassert.False(t, app.Issues.detail == nil || app.Issues.detail.Number != 42, "the refreshed detail is missing: %+v", app.Issues.detail)
}
