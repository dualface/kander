package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/board/boardtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/testassert"
)

func importTestIndex(repository issue.Repository, number int, taskID string, updatedAt, fetchedAt time.Time) issue.Index {
	key, err := repository.IssueSourceKey(number)
	if err != nil {
		panic(err)
	}
	return issue.Index{key: issue.LocalCard{
		TaskID: taskID, State: "backlog", Path: "/board/backlog/" + taskID,
		IssueUpdatedAt: updatedAt, FetchedAt: fetchedAt,
	}}
}

type importCall struct {
	repository issue.Repository
	number     int
	options    issue.ImportOptions
}

func issuesImportApp(t *testing.T, fake *fakeIssues, tasks []Task, index issue.Index, importer func(context.Context, issue.Repository, int, issue.ImportOptions) (issue.ImportResult, error)) (*App, *[]importCall) {
	t.Helper()
	app := newApp(true, 30, tuiPageContext(), func() (BoardPayload, error) {
		return BoardPayload{Tasks: tasks}, nil
	}, func(string) (Task, error) { return Task{}, errors.New("no detail") }, "dark", 1, nil, nil)
	app.Width, app.Height = 120, 30
	app.IssueProvider = func() issue.IssueProvider { return fake }
	app.ImportIndex = func() (issue.Index, error) { return index, nil }
	calls := &[]importCall{}
	app.PrepareTriage = func() (launch.TriagePreview, error) {
		return launch.TriagePreview{Agent: "claude", Launcher: "tmux"}, nil
	}
	app.RefineIssue = func(context.Context, issue.Repository, int, issue.TriageOptions) (issue.TriageOutcome, error) {
		return issue.TriageOutcome{Agent: "claude", Address: "tmux:refine"}, nil
	}
	app.ImportIssue = importer
	if importer != nil {
		original := importer
		app.ImportIssue = func(ctx context.Context, repository issue.Repository, number int, options issue.ImportOptions) (issue.ImportResult, error) {
			*calls = append(*calls, importCall{repository: repository, number: number, options: options})
			return original(ctx, repository, number, options)
		}
	}
	app.refreshBoard()
	return app, calls
}

func TestIssuesImportSwitchesHintsToBound(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	bound := false
	app, _ := issuesImportApp(t, fake, nil, nil, func(context.Context, issue.Repository, int, issue.ImportOptions) (issue.ImportResult, error) {
		bound = true
		return issue.ImportResult{TaskID: "task-42", State: "backlog", Existing: false}, nil
	})
	app.ImportIndex = func() (issue.Index, error) {
		if !bound {
			return issue.Index{}, nil
		}
		return importTestIndex(fake.repository, 42, "task-42",
			time.Date(2026, 9, 11, 2, 3, 0, 0, time.UTC), time.Date(2026, 9, 11, 3, 0, 0, 0, time.UTC)), nil
	}
	sendKeys(t, app, "g")
	testassert.Eq(t, app.issuesActionHint(), config.Text("tui.issues_hint"), "before import hint")
	sendKeys(t, app, "i")
	testassert.Eq(t, app.issuesActionHint(), config.Text("tui.issues_hint_backlog"), "after import hint")
	keys := issuesHelpMap(app)
	testassert.Eq(t, keys["g"], config.Text("tui.jump_to_local_card"), "help entries after import: %+v", keys)
	testassert.NoKey(t, keys, "i", "import key still advertised after binding: %+v", keys)
}

func TestIssuesImportJumpsToTheBoundCard(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	task := Task{TaskID: "task-1", Title: "Task", State: "working", Document: "- WINDOW: herdr:w1:t2:w1:p3\n"}
	index := importTestIndex(fake.repository, 42, "task-1",
		time.Date(2026, 9, 11, 2, 3, 0, 0, time.UTC), time.Date(2026, 9, 11, 3, 0, 0, 0, time.UTC))
	for key, card := range index {
		card.State = "working"
		index[key] = card
	}
	app, calls := issuesImportApp(t, fake, []Task{task}, index, func(context.Context, issue.Repository, int, issue.ImportOptions) (issue.ImportResult, error) {
		t.Fatal("a bound issue must not be imported again")
		return issue.ImportResult{}, nil
	})
	sendKeys(t, app, "g")
	view := appView(app)
	testassert.Contains(t, view, "task-1", "list does not mark the imported card")
	testassert.False(t, !strings.Contains(view, config.Text("tui.issues_hint_bound")) && !strings.Contains(view, "g jump to card"), "bound hint missing:\n%s", view)
	testassert.False(t, strings.Contains(view, " i import ") || strings.Contains(view, "i import  I"), "unbound import keys still shown for a bound issue:\n%s", view)
	for _, key := range []string{"i", "I", "s"} {
		app.HandleKey(key)
		testassert.NotNil(t, app.Issues, "%s closed the overlay on a bound issue", key)
		testassert.Nil(t, app.Takeover, "%s opened takeover on a bound issue", key)
		testassert.Len(t, *calls, 0, "%s imported", key)
	}
	app.HandleKey("g")
	testassert.Nil(t, app.Issues, "jump did not close the overlay")
	testassert.Eq(t, app.Model.CurrentState(), "working", "focus state")
	testassert.False(t, app.Model.SelectedTask() == nil || app.Model.SelectedTask().TaskID != "task-1", "selection %+v", app.Model.SelectedTask())
	testassert.Len(t, *calls, 0, "jump imported the issue")
}

func TestIssuesImportJumpsIntoTheArchivedColumn(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	tasks := []Task{
		{TaskID: "task-1", Title: "Active", State: "working"},
		{TaskID: "task-9", Title: "Old", State: "archived"},
	}
	index := importTestIndex(fake.repository, 42, "task-9",
		time.Date(2026, 9, 11, 2, 3, 0, 0, time.UTC), time.Date(2026, 9, 11, 3, 0, 0, 0, time.UTC))
	app, _ := issuesImportApp(t, fake, tasks, index, nil)
	sendKeys(t, app, "g")
	app.HandleKey("g")
	testassert.Nil(t, app.Issues, "jump did not close the overlay")
	testassert.True(t, app.Model.ShowArchived, "archived column not opened")
	testassert.Eq(t, app.Model.CurrentState(), "archived", "archived state")
	testassert.False(t, app.Model.SelectedTask() == nil || app.Model.SelectedTask().TaskID != "task-9", "selection %+v", app.Model.SelectedTask())
}

func TestIssuesImportReportsMissingCard(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	index := importTestIndex(fake.repository, 42, "task-gone",
		time.Date(2026, 9, 11, 2, 3, 0, 0, time.UTC), time.Date(2026, 9, 11, 3, 0, 0, 0, time.UTC))
	app, _ := issuesImportApp(t, fake, []Task{{TaskID: "task-1", Title: "Task", State: "working"}}, index, nil)
	sendKeys(t, app, "g")
	app.HandleKey("g")
	testassert.False(t, app.Issues == nil || !strings.Contains(app.Issues.notice, "task-gone"), "notice %q", app.Issues.notice)
}

func TestIssuesImportCreatesTheCardThroughPendingWork(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	app, calls := issuesImportApp(t, fake, []Task{{TaskID: "task-1", Title: "Task", State: "working"}}, issue.Index{},
		func(_ context.Context, repository issue.Repository, number int, options issue.ImportOptions) (issue.ImportResult, error) {
			return issue.ImportResult{
				TaskID: "20260911-gh-dualface-kander-42-task", State: "backlog", Existing: false,
				SourceKey: "github://github.com/dualface/kander/issues/42",
				SourceURL: "https://github.com/dualface/kander/issues/42",
			}, nil
		})
	sendKeys(t, app, "g")
	app.HandleKey("i")
	testassert.Len(t, *calls, 0, "import ran on the UI thread")
	testassert.False(t, app.Issues == nil || !app.Issues.importing, "importing flag %+v", app.Issues)
	runPendingWork(t, app)
	testassert.Len(t, *calls, 1, "calls")
	call := (*calls)[0]
	testassert.False(t, call.number != 42 || call.repository.Owner != "dualface" || !call.options.Comments, "call %+v", call)
	testassert.False(t, app.Issues.importing, "importing flag was not cleared")
	testassert.Contains(t, app.Issues.notice, "20260911-gh-dualface-kander-42-task", "notice")
}

func TestIssuesImportWithCommentsAndFailure(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	app, calls := issuesImportApp(t, fake, []Task{{TaskID: "task-1", Title: "Task", State: "working"}}, issue.Index{},
		func(_ context.Context, _ issue.Repository, number int, options issue.ImportOptions) (issue.ImportResult, error) {
			if number == 42 {
				testassert.True(t, options.Comments, "I must request comments")
				return issue.ImportResult{TaskID: "task-42", State: "backlog", CommentsLoaded: true}, nil
			}
			return issue.ImportResult{}, errors.New("gh: rate limited\x1b[2J")
		})
	sendKeys(t, app, "g", "I")
	testassert.Len(t, *calls, 1, "calls")
	testassert.True(t, (*calls)[0].options.Comments, "comments")
	app.HandleKey("down")
	sendKeys(t, app, "i")
	notice := app.Issues.notice
	testassert.False(t, notice == "" || strings.ContainsAny(notice, "\x1b") || !strings.Contains(notice, config.Text("tui.issues_import_failed")), "notice %q", notice)
	testassert.False(t, app.Issues.importing, "failed import left the importing flag set")
	testassert.Contains(t, appView(app), config.Text("tui.issues_import_failed"), "the notice is not rendered")
}

func TestIssuesImportStaleResultIsDropped(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	app, calls := issuesImportApp(t, fake, []Task{{TaskID: "task-1", Title: "Task", State: "working"}}, issue.Index{},
		func(_ context.Context, _ issue.Repository, _ int, _ issue.ImportOptions) (issue.ImportResult, error) {
			return issue.ImportResult{TaskID: "task-42", State: "backlog"}, nil
		})
	sendKeys(t, app, "g")
	app.HandleKey("i")
	stale := app.pendingWork
	testassert.NotNil(t, stale, "no import queued")

	app.HandleKey("down")
	pending := app.Issues.notice
	app.applyWork(stale())
	testassert.Len(t, *calls, 1, "calls")
	testassert.Eq(t, app.Issues.notice, pending, "stale result changed the notice")
	testassert.NotContains(t, app.Issues.notice, "task-42", "stale result reported another issue")
	testassert.False(t, app.Issues.importing, "stale result left the importing flag set")
}

func TestIssuesImportResultFencesOlderBoardRead(t *testing.T) {
	for _, test := range []struct {
		name  string
		stale func(*App)
	}{
		{
			name: "overlay closed",
			stale: func(app *App) {
				app.Issues = nil
			},
		},
		{
			name: "sequence expired",
			stale: func(app *App) {
				app.Issues = &issuesState{importing: true}
				app.issuesImportSeq = 2
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			oldPayload := BoardPayload{Tasks: []Task{{TaskID: "task-old", Title: "Old", State: "todo"}}}
			current := oldPayload
			app := newApp(true, 30, tuiPageContext(), func() (BoardPayload, error) {
				return current, nil
			}, nil, "dark", 1, nil, nil)
			app.Model.SetBoard(oldPayload)
			fixedNow := time.Date(2026, 9, 16, 12, 0, 0, 0, time.UTC)
			app.Now = func() time.Time { return fixedNow }
			app.LastRefresh = fixedNow.Add(-time.Minute)

			app.requestBoardRefresh(false)
			oldCmd := app.takeBoardRead()
			testassert.NotNil(t, oldCmd, "old board read was not queued")
			message := oldCmd()
			oldMessage, ok := message.(workMsg)
			testassert.True(t, ok, "old board read returned %T", message)
			oldResult, ok := oldMessage.payload.(boardReadResult)
			testassert.True(t, ok, "old board read payload %T", oldMessage.payload)

			current = BoardPayload{Tasks: []Task{
				{TaskID: "task-old", Title: "Old", State: "todo"},
				{TaskID: "task-imported", Title: "Imported", State: "backlog"},
			}}
			test.stale(app)
			before := app.LastRefresh
			app.applyIssuesImport(issuesImportResult{
				seq:    1,
				result: issue.ImportResult{TaskID: "task-imported", State: "backlog"},
			})
			testassert.False(t, !app.boardReadQueued || app.boardInFlightSeq != 0, "import result did not replace old read: queued=%v in-flight=%d", app.boardReadQueued, app.boardInFlightSeq)

			app.applyBoardRead(oldResult)
			testassert.True(t, app.LastRefresh.Equal(before), "old result advanced refresh time: got %s want %s", app.LastRefresh, before)
			finishQueuedWork(t, app)
			testassert.False(t, len(app.Model.Tasks) != 2 || app.Model.Tasks[1].TaskID != "task-imported", "fresh board did not include import: %+v", app.Model.Tasks)
		})
	}
}

func TestIssuesImportUpdateMarker(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	index := importTestIndex(fake.repository, 42, "task-1",
		time.Date(2026, 9, 10, 0, 0, 0, 0, time.UTC), time.Date(2026, 9, 10, 1, 0, 0, 0, time.UTC))
	app, _ := issuesImportApp(t, fake, []Task{{TaskID: "task-1", Title: "Task", State: "working"}}, index, nil)
	sendKeys(t, app, "g")
	view := appView(app)
	testassert.False(t, !strings.Contains(view, config.Text("tui.issues_imported", "task-1", config.Text("tui.backlog"))) || !strings.Contains(view, config.Text("tui.issues_import_update")), "update marker missing:\n%s", view)

	fresh := newFakeIssues()
	fresh.listResult = defaultPage(issuesListLimit)
	freshIndex := importTestIndex(fresh.repository, 42, "task-1",
		time.Date(2026, 9, 12, 0, 0, 0, 0, time.UTC), time.Date(2026, 9, 11, 3, 0, 0, 0, time.UTC))
	freshApp, _ := issuesImportApp(t, fresh, []Task{{TaskID: "task-1", Title: "Task", State: "working"}}, freshIndex, nil)
	sendKeys(t, freshApp, "g")
	testassert.NotContains(t, appView(freshApp), config.Text("tui.issues_import_update"), "fresh card reported an update")

	for key, local := range freshApp.Issues.index {
		local.IssueUpdatedAt = time.Time{}
		freshApp.Issues.index[key] = local
	}
	testassert.NotContains(t, appView(freshApp), config.Text("tui.issues_import_update"), "unknown snapshot claimed a remote update")
}

func TestIssuesImportWritesNothingToTheTerminal(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	app, _ := issuesImportApp(t, fake, []Task{{TaskID: "task-1", Title: "Task", State: "working"}}, issue.Index{},
		func(_ context.Context, _ issue.Repository, _ int, _ issue.ImportOptions) (issue.ImportResult, error) {
			return issue.ImportResult{TaskID: "task-42", State: "backlog"}, nil
		})
	sendKeys(t, app, "g")
	app.HandleKey("i")
	cmd := app.takePending()
	testassert.NotNil(t, cmd, "no import queued")
	reader, writer, err := os.Pipe()
	testassert.NoErr(t, err)
	oldStdout, oldStderr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = writer, writer
	message := cmd()
	os.Stdout, os.Stderr = oldStdout, oldStderr
	writer.Close()
	written, err := io.ReadAll(reader)
	reader.Close()
	testassert.NoErr(t, err)
	testassert.Len(t, written, 0, "background import wrote to the terminal")
	work, ok := message.(workMsg)
	testassert.True(t, ok, "unexpected message %T", message)
	app.applyWork(work.payload)
	testassert.False(t, app.Issues == nil || app.Issues.notice == "", "result was not applied")
}

func TestIssuesImportWithoutImporterReportsFailure(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	app, _ := issuesImportApp(t, fake, []Task{{TaskID: "task-1", Title: "Task", State: "working"}}, issue.Index{}, nil)
	sendKeys(t, app, "g")
	app.HandleKey("i")
	testassert.False(t, app.Issues == nil || !strings.Contains(app.Issues.notice, config.Text("tui.issues_import_failed")), "notice %q", app.Issues.notice)
}

func tuiImportBoard(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, state := range board.States {
		testassert.NoErr(t, os.Mkdir(filepath.Join(root, state), 0o755))
	}
	t.Setenv(board.EnvBoardDir, root)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	testassert.NoErr(t, testassert.ErrOf(config.Save(welcomeConfig(func(c *config.Config) { c.Language, c.AgentLanguage = "cn", "zh-CN" }))))
	return root
}

func TestIssuesImportSharesTheCLIService(t *testing.T) {
	root := tuiImportBoard(t)
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	fake.getResult = func(_ int, number int, _ bool) (issue.IssueSnapshot, error) {
		snapshot := defaultSnapshot(t)
		snapshot.Number = number
		snapshot.Repository = fake.repository
		snapshot.URL = "https://github.com/dualface/kander/issues/42"
		return snapshot, nil
	}
	app := newApp(true, 30, tuiPageContext(), func() (BoardPayload, error) {
		return BoardPayload{Tasks: []Task{{TaskID: "task-1", Title: "Task", State: "working"}}}, nil
	}, func(string) (Task, error) { return Task{}, errors.New("no detail") }, "dark", 1, nil, nil)
	app.Width, app.Height = 120, 30
	store, err := boardtest.StoreForRoot(root)
	testassert.NoErr(t, err)
	defer store.Close()
	importViaStore := func(ctx context.Context, repository issue.Repository, number int, options issue.ImportOptions) (issue.ImportResult, error) {
		index, err := issue.LoadIndexStore(ctx, store)
		if err != nil {
			return issue.ImportResult{}, err
		}
		key, err := repository.IssueSourceKey(number)
		if err != nil {
			return issue.ImportResult{}, err
		}
		if local, ok := index[key]; ok {
			return issue.ImportResult{TaskID: local.TaskID, State: local.State, Path: local.Path, Existing: true}, nil
		}
		snap, err := fake.GetIssue(ctx, repository, number, options.Comments)
		if err != nil {
			return issue.ImportResult{}, err
		}
		record, err := issue.BuildImportSnapshot(snap)
		if err != nil {
			return issue.ImportResult{}, err
		}
		return issue.PublishImportStore(ctx, store, record, options)
	}
	app.IssueProvider = func() issue.IssueProvider { return fake }
	app.ImportIndex = func() (issue.Index, error) { return issue.LoadIndexStore(t.Context(), store) }
	app.ImportIssue = func(ctx context.Context, repository issue.Repository, number int, options issue.ImportOptions) (issue.ImportResult, error) {
		if strings.TrimSpace(options.Language) == "" {
			options.Language = configuredAgentLanguage()
		}
		return importViaStore(ctx, repository, number, options)
	}
	app.refreshBoard()

	sendKeys(t, app, "g", "i")
	testassert.False(t, app.Issues == nil || app.Issues.notice == "", "the import result was not reported")
	index, err := issue.LoadIndexStore(t.Context(), store)
	testassert.NoErr(t, err)
	key, err := fake.repository.IssueSourceKey(42)
	testassert.NoErr(t, err)
	local := testassert.HasKey(t, index, key, "index after the TUI import: %+v", index)
	before := fake.getCalls
	result, err := importViaStore(t.Context(), fake.repository, 42, issue.ImportOptions{Language: "zh-CN"})
	testassert.NoErr(t, err)
	testassert.False(t, !result.Existing || result.TaskID != local.TaskID, "CLI import %+v vs TUI card %+v", result, local)
	testassert.Eq(t, fake.getCalls, before, "the repeated import fetched the issue again")
	data, err := boardtest.ReadDocument(root, local.TaskID, "spec.md")
	testassert.NoErr(t, err)
	for _, want := range []string{"- SIZE: small", "## ACCEPTANCE_CRITERIA", "source/github-issue.md"} {
		testassert.Contains(t, data, want, "card missing %q", want)
	}
	_, err = boardtest.ReadDocument(root, local.TaskID, issue.SourceFileName)
	testassert.NoErr(t, err)
}

func TestIssuesBoundMarkerHighlightKeepsGeometry(t *testing.T) {
	useTrueColor(t)
	marker := config.Text("tui.issues_imported", "task-1", config.Text("tui.backlog"))
	labels := "bug, ui"
	const width = 56
	for _, theme := range []string{"dark", "tide"} {
		p := themePalette(theme)
		for _, selected := range []bool{false, true} {
			style := issuesBoundMarkerStyle(p, selected)
			line := paintIssuesBoundLabelsLine(labels, marker, selected, width, p)
			testassert.Eq(t, ansi.StringWidth(line), width, "%s selected=%v width", theme, selected)
			plain := ansi.Strip(line)
			testassert.False(t, !strings.Contains(plain, "bug") || !strings.Contains(plain, "task-1"), "%s plain=%q", theme, plain)
			testassert.Contains(t, line, style.Render(marker), "%s missing marker-styled fragment", theme)
			base := styleFor("popup-dim", p)
			if selected {
				base = styleFor("popup-sel", p)
			}
			uniform := base.Render(padLine(clipText(labels+"  "+marker, width), width))
			testassert.NotEq(t, line, uniform, "%s bound line must not use a single base style", theme)
			if selected {
				if p.SelectionBg != "" {
					testassert.Eq[lipgloss.TerminalColor](t, style.GetBackground(), p.SelectionBg, "%s selected marker lost SelectionBg", theme)
				} else {
					testassert.False(t, style.GetBackground() != base.GetBackground() || !style.GetUnderline(), "%s selected legacy marker must keep popup-sel surface with underline", theme)
				}
			}
		}
	}
	p := themePalette("dark")
	narrow := paintIssuesBoundLabelsLine(strings.Repeat("label-", 8), marker, false, 28, p)
	testassert.Eq(t, ansi.StringWidth(narrow), 28, "truncated width")
	testassert.Contains(t, ansi.Strip(narrow), "...", "expected ellipsis")
	withTab := paintIssuesBoundLabelsLine("bug\tui", marker, false, 64, p)
	testassert.Contains(t, withTab, issuesBoundMarkerStyle(p, false).Render(marker), "tab in labels shifted the marker span")

	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	index := importTestIndex(fake.repository, 42, "task-1",
		time.Date(2026, 9, 11, 2, 3, 0, 0, time.UTC), time.Date(2026, 9, 11, 3, 0, 0, 0, time.UTC))
	app, _ := issuesImportApp(t, fake, []Task{{TaskID: "task-1", Title: "Task", State: "backlog"}}, index, nil)
	sendKeys(t, app, "g")
	item := app.Issues.items[0]
	p = themePalette(app.Theme)
	bound := app.issuesItemPaneLines(item, true, 40, p)
	testassert.Len(t, bound, issuesItemLines, "bound lines")
	for i, line := range bound {
		testassert.Eq(t, ansi.StringWidth(line), 40, "bound line %d width", i)
	}
	app.Issues.index = issue.Index{}
	unbound := app.issuesItemPaneLines(item, false, 40, p)
	testassert.Len(t, unbound, issuesItemLines, "unbound lines")
	testassert.NotContains(t, ansi.Strip(unbound[2]), "task-1", "unbound labels still show card marker")
}

func TestIssuesImportRefinementLaunchAndRetry(t *testing.T) {
	for _, key := range []string{"i", "I"} {
		t.Run(key, func(t *testing.T) {
			fake := newFakeIssues()
			fake.listResult = defaultPage(issuesListLimit)
			imports, starts := 0, 0
			app, _ := issuesImportApp(t, fake, nil, nil, func(_ context.Context, _ issue.Repository, _ int, o issue.ImportOptions) (issue.ImportResult, error) {
				imports++
				testassert.True(t, o.Comments, "comments omitted")
				return issue.ImportResult{TaskID: "task-42", State: "backlog"}, nil
			})
			app.RefineIssue = func(_ context.Context, r issue.Repository, n int, o issue.TriageOptions) (issue.TriageOutcome, error) {
				starts++
				testassert.False(t, imports != 1 || r != fake.repository || n != 42 || o.CardID != "task-42" || o.Agent != "claude" || o.Launcher != "tmux", "wrong order/target: %d %+v %d %+v", imports, r, n, o)
				if starts == 1 {
					return issue.TriageOutcome{}, errors.New("launcher offline")
				}
				return issue.TriageOutcome{Agent: "claude", Address: "tmux:ready"}, nil
			}
			sendKeys(t, app, "g")
			pressKeys(app, key, key)
			testassert.False(t, imports != 0 || starts != 0, "work ran on UI thread")
			runPendingWork(t, app)
			testassert.False(t, imports != 1 || starts != 1 || !strings.Contains(app.Issues.notice, "launcher offline"), "import=%d launch=%d notice=%q", imports, starts, app.Issues.notice)
			card, bound := app.issuesSelectedBound()
			testassert.False(t, !bound || card.TaskID != "task-42", "binding lost after failure")
			pressKeys(app, "s", "s")
			runPendingWork(t, app)
			testassert.False(t, imports != 1 || starts != 2 || !strings.Contains(app.Issues.notice, "tmux:ready"), "retry import=%d launch=%d notice=%q", imports, starts, app.Issues.notice)
		})
	}
}

func TestIssuesImportFailureAndExistingNeverLaunch(t *testing.T) {
	for _, failed := range []bool{true, false} {
		fake := newFakeIssues()
		fake.listResult = defaultPage(issuesListLimit)
		app, _ := issuesImportApp(t, fake, nil, nil, func(context.Context, issue.Repository, int, issue.ImportOptions) (issue.ImportResult, error) {
			if failed {
				return issue.ImportResult{}, errors.New("fetch failed")
			}
			return issue.ImportResult{TaskID: "existing", State: "backlog", Existing: true}, nil
		})
		app.RefineIssue = func(context.Context, issue.Repository, int, issue.TriageOptions) (issue.TriageOutcome, error) {
			t.Fatal("unexpected launch")
			return issue.TriageOutcome{}, nil
		}
		sendKeys(t, app, "g", "i")
		testassert.False(t, app.issuesImporting, "busy flag stuck")
	}
}

func TestIssuesImportRejectsForegroundAfterKeepingCard(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	app, _ := issuesImportApp(t, fake, nil, nil, func(context.Context, issue.Repository, int, issue.ImportOptions) (issue.ImportResult, error) {
		return issue.ImportResult{TaskID: "saved", State: "backlog"}, nil
	})
	app.PrepareTriage = func() (launch.TriagePreview, error) { return launch.TriagePreview{Launcher: "foreground"}, nil }
	app.RefineIssue = func(context.Context, issue.Repository, int, issue.TriageOptions) (issue.TriageOutcome, error) {
		t.Fatal("foreground launched")
		return issue.TriageOutcome{}, nil
	}
	sendKeys(t, app, "g", "i")
	testassert.Contains(t, app.Issues.notice, "foreground", app.Issues.notice)
	testassert.True(t, testassert.OkOf(app.issuesSelectedBound()), "saved card hidden")
}

func TestIssuesImportCloseReopenKeepsOperationAndFencesReceipt(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	imports, starts := 0, 0
	app, _ := issuesImportApp(t, fake, nil, nil, func(context.Context, issue.Repository, int, issue.ImportOptions) (issue.ImportResult, error) {
		imports++
		return issue.ImportResult{TaskID: "saved", State: "backlog"}, nil
	})
	app.RefineIssue = func(context.Context, issue.Repository, int, issue.TriageOptions) (issue.TriageOutcome, error) {
		starts++
		return issue.TriageOutcome{Agent: "claude", Address: "tmux:original"}, nil
	}
	sendKeys(t, app, "g")
	app.HandleKey("i")
	work := app.pendingWork
	app.pendingWork = nil
	app.HandleKey("q")
	sendKeys(t, app, "g")
	pressKeys(app, "i", "s")
	testassert.False(t, app.pendingWork != nil || app.Takeover != nil, "reopened overlay duplicated operation")
	app.applyWork(work())
	testassert.False(t, imports != 1 || starts != 1 || app.issuesImporting, "import=%d launch=%d busy=%v", imports, starts, app.issuesImporting)
	testassert.False(t, app.Issues.notice != "" || !strings.Contains(app.CopyNotice, "tmux:original"), "receipt on wrong overlay: %q / %q", app.Issues.notice, app.CopyNotice)
}

func TestIssuesRefinementFailureRemainsVisibleAfterNavigation(t *testing.T) {
	for _, navigation := range []string{"down", "q", "reopen"} {
		t.Run(navigation, func(t *testing.T) {
			fake := newFakeIssues()
			fake.listResult = defaultPage(issuesListLimit)
			app, _ := issuesImportApp(t, fake, nil, nil, func(context.Context, issue.Repository, int, issue.ImportOptions) (issue.ImportResult, error) {
				return issue.ImportResult{TaskID: "saved", State: "backlog"}, nil
			})
			starts := 0
			app.RefineIssue = func(context.Context, issue.Repository, int, issue.TriageOptions) (issue.TriageOutcome, error) {
				starts++
				return issue.TriageOutcome{}, errors.New("offline")
			}
			sendKeys(t, app, "g")
			app.HandleKey("i")
			work := app.pendingWork
			app.pendingWork = nil
			if navigation == "reopen" {
				app.HandleKey("q")
				sendKeys(t, app, "g")
			} else {
				app.HandleKey(navigation)
			}
			notice := ""
			if app.Issues != nil {
				notice = app.Issues.notice
			}
			app.applyWork(work())
			testassert.False(t, !strings.Contains(app.CopyNotice, "offline") || !strings.Contains(app.CopyNotice, "saved"), "failure receipt lost: %q", app.CopyNotice)
			testassert.False(t, app.Issues != nil && app.Issues.notice != notice, "old result changed another selection/overlay notice")
			switch navigation {
			case "down":
				testassert.Contains(t, app.CopyNotice, "#42", "receipt does not identify the failed issue before retry")
				testassert.Contains(t, app.CopyNotice, "Select", "receipt does not identify the failed issue before retry")
			case "q":
				testassert.Contains(t, app.CopyNotice, "g", "board receipt lacks reopen instructions")
				testassert.Contains(t, app.CopyNotice, "s", "board receipt lacks reopen instructions")
			case "reopen":
				card, ok := app.issuesSelectedBound()
				testassert.False(t, !ok || card.TaskID != "saved", "reopened overlay lost saved binding")
				app.HandleKey("s")
				testassert.Nil(t, app.Takeover, "retry opened unbound takeover")
				runPendingWork(t, app)
				testassert.Eq(t, starts, 2, "retry launches")
			}
		})
	}
}

func TestIssuesRefinementBindingSurvivesOlderListAndIndex(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	app, _ := issuesImportApp(t, fake, nil, nil, func(context.Context, issue.Repository, int, issue.ImportOptions) (issue.ImportResult, error) {
		return issue.ImportResult{TaskID: "saved", State: "backlog"}, nil
	})
	sendKeys(t, app, "g")
	app.HandleKey("i")
	importWork := app.pendingWork
	app.pendingWork = nil
	pressKeys(app, "q", "g")
	listWork := app.pendingWork
	app.pendingWork = nil
	oldList := listWork()
	oldIndex := issuesIndexResult{seq: app.issuesIndexSeq, index: issue.Index{}}
	app.applyWork(importWork())
	app.applyWork(oldList)
	app.applyIssuesIndex(oldIndex)
	card, ok := app.issuesSelectedBound()
	testassert.False(t, !ok || card.TaskID != "saved", "old scan erased committed binding")
	testassert.False(t, app.Issues.importing, "reopened busy hint did not settle")
}

func TestIssuesRefinementKeepsCompleteIndexAcrossReopen(t *testing.T) {
	for _, failed := range []bool{false, true} {
		for _, listFirst := range []bool{false, true} {
			t.Run(fmt.Sprintf("failed=%v/list-first=%v", failed, listFirst), func(t *testing.T) {
				fake := newFakeIssues()
				fake.listResult = defaultPage(issuesListLimit)
				updated := time.Date(2026, 10, 15, 1, 0, 0, 0, time.UTC)
				savedKey, _ := fake.repository.IssueSourceKey(42)
				otherKey, _ := fake.repository.IssueSourceKey(43)
				lateKey, _ := fake.repository.IssueSourceKey(44)
				other := issue.LocalCard{TaskID: "other", State: "backlog", IssueUpdatedAt: updated, FetchedAt: updated}
				saved := issue.LocalCard{TaskID: "saved", State: "backlog", IssueUpdatedAt: updated, FetchedAt: updated}
				index := issue.Index{otherKey: other}
				app, _ := issuesImportApp(t, fake, nil, nil, func(context.Context, issue.Repository, int, issue.ImportOptions) (issue.ImportResult, error) {
					if failed {
						return issue.ImportResult{}, errors.New("fetch failed")
					}
					index = issue.Index{otherKey: other, savedKey: saved}
					return issue.ImportResult{TaskID: "saved", State: "backlog"}, nil
				})
				app.ImportIndex = func() (issue.Index, error) { return index, nil }
				sendKeys(t, app, "g")
				app.HandleKey("i")
				work := app.pendingWork
				app.pendingWork = nil
				pressKeys(app, "q", "g")
				listWork := app.pendingWork
				app.pendingWork = nil
				oldList := listWork().(issuesListResult)
				oldList.index = issue.Index{otherKey: other, lateKey: {TaskID: "late", State: "backlog", IssueUpdatedAt: updated}}
				if listFirst {
					app.applyWork(oldList)
				}
				app.applyWork(work())
				if !listFirst {
					app.applyWork(oldList)
				}
				testassert.Eq(t, app.Issues.index[otherKey], other, "unrelated binding lost")
				if !failed {
					testassert.Eq(t, app.Issues.index[savedKey], saved, "new binding lost metadata")
				}
				testassert.False(t, !listFirst && app.Issues.index[lateKey].TaskID != "late", "later scan lost additional binding")
			})
		}
	}
}
