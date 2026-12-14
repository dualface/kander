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
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/muesli/termenv"
)

// importTestIndex builds the board mapping the TUI shows beside the issue list.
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

// issuesImportApp wires the overlay to a fake importer and a fixed index loader.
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
	app.HandleKey("g")
	runPendingWork(t, app)
	testassert.Eq(t, app.issuesActionHint(), config.Text("tui.issues_hint"), "before import hint")
	app.HandleKey("i")
	runPendingWork(t, app)
	testassert.Eq(t, app.issuesActionHint(), config.Text("tui.issues_hint_backlog"), "after import hint")
	keys := map[string]string{}
	for _, entry := range app.issuesHelpEntries() {
		keys[entry.Keys] = entry.Desc
	}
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
	app.HandleKey("g")
	runPendingWork(t, app)
	view := ansi.Strip(app.View())
	testassert.Contains(t, view, "task-1", "list does not mark the imported card:\n%s", view)
	testassert.False(t, !strings.Contains(view, config.Text("tui.issues_hint_bound")) && !strings.Contains(view, "g jump to card"), "bound hint missing:\n%s", view)
	testassert.False(t, strings.Contains(view, " i import ") || strings.Contains(view, "i import  I"), "unbound import keys still shown for a bound issue:\n%s", view)
	for _, key := range []string{"i", "I", "s"} {
		app.HandleKey(key)
		testassert.NotNil(t, app.Issues, "%s closed the overlay on a bound issue", key)
		testassert.Nil(t, app.Takeover, "%s opened takeover on a bound issue", key)
		if len(*calls) != 0 {
			t.Fatalf("%s imported: %+v", key, *calls)
		}
	}
	app.HandleKey("g")
	testassert.Nil(t, app.Issues, "jump did not close the overlay")
	if app.Model.CurrentState() != "working" {
		t.Fatalf("focus is on %s", app.Model.CurrentState())
	}
	if selected := app.Model.SelectedTask(); selected == nil || selected.TaskID != "task-1" {
		t.Fatalf("selection %+v", selected)
	}
	if len(*calls) != 0 {
		t.Fatalf("jump imported the issue: %+v", *calls)
	}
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
	app.HandleKey("g")
	runPendingWork(t, app)
	app.HandleKey("g")
	testassert.Nil(t, app.Issues, "jump did not close the overlay")
	if !app.Model.ShowArchived || app.Model.CurrentState() != "archived" {
		t.Fatalf("archived column not opened: show=%v state=%s", app.Model.ShowArchived, app.Model.CurrentState())
	}
	if selected := app.Model.SelectedTask(); selected == nil || selected.TaskID != "task-9" {
		t.Fatalf("selection %+v", selected)
	}
}

func TestIssuesImportReportsMissingCard(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	index := importTestIndex(fake.repository, 42, "task-gone",
		time.Date(2026, 9, 11, 2, 3, 0, 0, time.UTC), time.Date(2026, 9, 11, 3, 0, 0, 0, time.UTC))
	app, _ := issuesImportApp(t, fake, []Task{{TaskID: "task-1", Title: "Task", State: "working"}}, index, nil)
	app.HandleKey("g")
	runPendingWork(t, app)
	app.HandleKey("g")
	testassert.False(t, app.Issues == nil || !strings.Contains(app.Issues.notice, "task-gone"), "notice %q", app.Issues.notice)
}

func TestIssuesImportCreatesTheCardThroughPendingWork(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	index := issue.Index{}
	app, calls := issuesImportApp(t, fake, []Task{{TaskID: "task-1", Title: "Task", State: "working"}}, index,
		func(_ context.Context, repository issue.Repository, number int, options issue.ImportOptions) (issue.ImportResult, error) {
			return issue.ImportResult{
				TaskID: "20260911-gh-dualface-kander-42-task", State: "backlog", Existing: false,
				SourceKey: "github://github.com/dualface/kander/issues/42",
				SourceURL: "https://github.com/dualface/kander/issues/42",
			}, nil
		})
	app.HandleKey("g")
	runPendingWork(t, app)
	app.HandleKey("i")
	testassert.Eq(t, len(*calls), 0, "import ran on the UI thread")
	testassert.False(t, app.Issues == nil || !app.Issues.importing, "importing flag %+v", app.Issues)
	runPendingWork(t, app)
	if len(*calls) != 1 {
		t.Fatalf("calls %+v", *calls)
	}
	call := (*calls)[0]
	testassert.False(t, call.number != 42 || call.repository.Owner != "dualface" || !call.options.Comments, "call %+v", call)
	testassert.False(t, app.Issues.importing, "importing flag was not cleared")
	testassert.Contains(t, app.Issues.notice, "20260911-gh-dualface-kander-42-task", "notice %q", app.Issues.notice)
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
	app.HandleKey("g")
	runPendingWork(t, app)
	app.HandleKey("I")
	runPendingWork(t, app)
	if len(*calls) != 1 || !(*calls)[0].options.Comments {
		t.Fatalf("calls %+v", *calls)
	}
	app.HandleKey("down")
	app.HandleKey("i")
	runPendingWork(t, app)
	notice := app.Issues.notice
	testassert.False(t, notice == "" || strings.ContainsAny(notice, "\x1b") || !strings.Contains(notice, config.Text("tui.issues_import_failed")), "notice %q", notice)
	testassert.False(t, app.Issues.importing, "failed import left the importing flag set")
	testassert.Contains(t, ansi.Strip(app.View()), config.Text("tui.issues_import_failed"), "the notice is not rendered")
}

func TestIssuesImportStaleResultIsDropped(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	app, calls := issuesImportApp(t, fake, []Task{{TaskID: "task-1", Title: "Task", State: "working"}}, issue.Index{},
		func(_ context.Context, _ issue.Repository, _ int, _ issue.ImportOptions) (issue.ImportResult, error) {
			return issue.ImportResult{TaskID: "task-42", State: "backlog"}, nil
		})
	app.HandleKey("g")
	runPendingWork(t, app)
	app.HandleKey("i")
	stale := app.pendingWork
	testassert.NotNil(t, stale, "no import queued")
	// Select another issue before the result lands.
	app.HandleKey("down")
	pending := app.Issues.notice
	payload := stale()
	app.applyWork(payload)
	if len(*calls) != 1 {
		t.Fatalf("calls %+v", *calls)
	}
	testassert.Eq(t, app.Issues.notice, pending, "stale result changed the notice: %q", app.Issues.notice)
	testassert.NotContains(t, app.Issues.notice, "task-42", "stale result reported another issue: %q", app.Issues.notice)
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
	app.HandleKey("g")
	runPendingWork(t, app)
	view := ansi.Strip(app.View())
	testassert.False(t, !strings.Contains(view, config.Text("tui.issues_imported", "task-1", config.Text("tui.backlog"))) || !strings.Contains(view, config.Text("tui.issues_import_update")), "update marker missing:\n%s", view)
	// Without a newer remote revision the marker stays quiet.
	fresh := newFakeIssues()
	fresh.listResult = defaultPage(issuesListLimit)
	freshIndex := importTestIndex(fresh.repository, 42, "task-1",
		time.Date(2026, 9, 12, 0, 0, 0, 0, time.UTC), time.Date(2026, 9, 11, 3, 0, 0, 0, time.UTC))
	freshApp, _ := issuesImportApp(t, fresh, []Task{{TaskID: "task-1", Title: "Task", State: "working"}}, freshIndex, nil)
	freshApp.HandleKey("g")
	runPendingWork(t, freshApp)
	freshView := ansi.Strip(freshApp.View())
	testassert.NotContains(t, freshView, config.Text("tui.issues_import_update"), "fresh card reported an update:\n%s", freshView)
	// A fallback binding has no snapshot timestamp until an index scan succeeds.
	for key, local := range freshApp.Issues.index {
		local.IssueUpdatedAt = time.Time{}
		freshApp.Issues.index[key] = local
	}
	testassert.NotContains(t, ansi.Strip(freshApp.View()), config.Text("tui.issues_import_update"), "unknown snapshot claimed a remote update")
}

func TestIssuesImportWritesNothingToTheTerminal(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	app, _ := issuesImportApp(t, fake, []Task{{TaskID: "task-1", Title: "Task", State: "working"}}, issue.Index{},
		func(_ context.Context, _ issue.Repository, _ int, _ issue.ImportOptions) (issue.ImportResult, error) {
			return issue.ImportResult{TaskID: "task-42", State: "backlog"}, nil
		})
	app.HandleKey("g")
	runPendingWork(t, app)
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
	testassert.Eq(t, len(written), 0, "background import wrote to the terminal: %q", written)
	work, ok := message.(workMsg)
	testassert.True(t, ok, "unexpected message %T", message)
	app.applyWork(work.payload)
	testassert.False(t, app.Issues == nil || app.Issues.notice == "", "result was not applied")
}

func TestIssuesImportWithoutImporterReportsFailure(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	app, _ := issuesImportApp(t, fake, []Task{{TaskID: "task-1", Title: "Task", State: "working"}}, issue.Index{}, nil)
	app.HandleKey("g")
	runPendingWork(t, app)
	app.HandleKey("i")
	testassert.False(t, app.Issues == nil || !strings.Contains(app.Issues.notice, config.Text("tui.issues_import_failed")), "notice %q", app.Issues.notice)
}

// tuiImportBoard creates an isolated board and configuration for the one test
// that drives the real import service instead of a fake.
func tuiImportBoard(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, state := range board.States {
		testassert.NoErr(t, os.Mkdir(filepath.Join(root, state), 0o755))
	}
	t.Setenv(board.EnvBoardDir, root)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "cn"
	cfg.AgentLanguage = "zh-CN"
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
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
	app.IssueProvider = func() issue.IssueProvider { return fake }
	app.ImportIndex = func() (issue.Index, error) { return issue.LoadIndex(root) }
	app.ImportIssue = func(ctx context.Context, repository issue.Repository, number int, options issue.ImportOptions) (issue.ImportResult, error) {
		if strings.TrimSpace(options.Language) == "" {
			options.Language = configuredAgentLanguage()
		}
		return issue.Import(ctx, fake, root, repository, number, options)
	}
	app.refreshBoard()

	app.HandleKey("g")
	runPendingWork(t, app)
	app.HandleKey("i")
	runPendingWork(t, app)
	testassert.False(t, app.Issues == nil || app.Issues.notice == "", "the import result was not reported")
	index, err := issue.LoadIndex(root)
	testassert.NoErr(t, err)
	key, err := fake.repository.IssueSourceKey(42)
	testassert.NoErr(t, err)
	local, ok := index[key]
	testassert.True(t, ok, "index after the TUI import: %+v", index)
	// The CLI entry point resolves to the same card without a second fetch.
	before := fake.getCalls
	result, err := issue.Import(context.Background(), fake, root, fake.repository, 42, issue.ImportOptions{Language: "zh-CN"})
	testassert.NoErr(t, err)
	testassert.False(t, !result.Existing || result.TaskID != local.TaskID, "CLI import %+v vs TUI card %+v", result, local)
	testassert.Eq(t, fake.getCalls, before, "the repeated import fetched the issue again")
	data, err := os.ReadFile(filepath.Join(root, "backlog", local.TaskID, "spec.md"))
	testassert.NoErr(t, err)
	for _, want := range []string{"- SIZE: small", "## ACCEPTANCE_CRITERIA", "source/github-issue.md"} {
		testassert.Contains(t, string(data), want, "card missing %q:\n%s", want, data)
	}
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(root, "backlog", local.TaskID, "source", "github-issue.json"))))
}

// Bound markers keep an emphasized style after plain-text clip/pad, without
// changing row width or unbound label styling. Legacy selected rows use the
// selection surface plus underline rather than an Accent chip.
func TestIssuesBoundMarkerHighlightKeepsGeometry(t *testing.T) {
	previous := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(previous)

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
				} else if style.GetBackground() != base.GetBackground() || !style.GetUnderline() {
					t.Fatalf("%s selected legacy marker must keep popup-sel surface with underline", theme)
				}
			}
		}
	}
	p := themePalette("dark")
	narrow := paintIssuesBoundLabelsLine(strings.Repeat("label-", 8), marker, false, 28, p)
	testassert.Eq(t, ansi.StringWidth(narrow), 28, "truncated width")
	if !strings.Contains(ansi.Strip(narrow), "...") {
		t.Fatalf("expected ellipsis: %q", ansi.Strip(narrow))
	}
	withTab := paintIssuesBoundLabelsLine("bug\tui", marker, false, 64, p)
	if !strings.Contains(withTab, issuesBoundMarkerStyle(p, false).Render(marker)) {
		t.Fatalf("tab in labels shifted the marker span: %q", ansi.Strip(withTab))
	}

	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	index := importTestIndex(fake.repository, 42, "task-1",
		time.Date(2026, 9, 11, 2, 3, 0, 0, time.UTC), time.Date(2026, 9, 11, 3, 0, 0, 0, time.UTC))
	app, _ := issuesImportApp(t, fake, []Task{{TaskID: "task-1", Title: "Task", State: "backlog"}}, index, nil)
	app.HandleKey("g")
	runPendingWork(t, app)
	item := app.Issues.items[0]
	p = themePalette(app.Theme)
	bound := app.issuesItemPaneLines(item, true, 40, p)
	if len(bound) != issuesItemLines {
		t.Fatalf("bound lines=%d", len(bound))
	}
	for i, line := range bound {
		testassert.Eq(t, ansi.StringWidth(line), 40, "bound line %d width", i)
	}
	app.Issues.index = issue.Index{}
	unbound := app.issuesItemPaneLines(item, false, 40, p)
	if len(unbound) != issuesItemLines {
		t.Fatalf("unbound lines=%d", len(unbound))
	}
	if strings.Contains(ansi.Strip(unbound[2]), "task-1") {
		t.Fatalf("unbound labels still show card marker: %q", ansi.Strip(unbound[2]))
	}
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
			app.HandleKey("g")
			runPendingWork(t, app)
			app.HandleKey(key)
			app.HandleKey(key)
			testassert.False(t, imports != 0 || starts != 0, "work ran on UI thread")
			runPendingWork(t, app)
			testassert.False(t, imports != 1 || starts != 1 || !strings.Contains(app.Issues.notice, "launcher offline"), "import=%d launch=%d notice=%q", imports, starts, app.Issues.notice)
			card, bound := app.issuesSelectedBound()
			testassert.False(t, !bound || card.TaskID != "task-42", "binding lost after failure")
			app.HandleKey("s")
			app.HandleKey("s")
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
		app.HandleKey("g")
		runPendingWork(t, app)
		app.HandleKey("i")
		runPendingWork(t, app)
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
	app.HandleKey("g")
	runPendingWork(t, app)
	app.HandleKey("i")
	runPendingWork(t, app)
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
	app.HandleKey("g")
	runPendingWork(t, app)
	app.HandleKey("i")
	work := app.pendingWork
	app.pendingWork = nil
	app.HandleKey("q")
	app.HandleKey("g")
	runPendingWork(t, app)
	app.HandleKey("i")
	app.HandleKey("s")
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
			app.HandleKey("g")
			runPendingWork(t, app)
			app.HandleKey("i")
			work := app.pendingWork
			app.pendingWork = nil
			if navigation == "reopen" {
				app.HandleKey("q")
				app.HandleKey("g")
				runPendingWork(t, app)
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
			if navigation == "down" && (!strings.Contains(app.CopyNotice, "#42") || !strings.Contains(app.CopyNotice, "Select")) {
				t.Fatal("receipt does not identify the failed issue before retry", app.CopyNotice)
			}
			if navigation == "q" {
				if !strings.Contains(app.CopyNotice, "g") || !strings.Contains(app.CopyNotice, "s") {
					t.Fatal("board receipt lacks reopen instructions", app.CopyNotice)
				}
			}
			if navigation == "reopen" {
				if card, ok := app.issuesSelectedBound(); !ok || card.TaskID != "saved" {
					t.Fatal("reopened overlay lost saved binding")
				}
				app.HandleKey("s")
				testassert.Nil(t, app.Takeover, "retry opened unbound takeover")
				runPendingWork(t, app)
				testassert.Eq(t, starts, 2, "retry launches=%d", starts)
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
	app.HandleKey("g")
	runPendingWork(t, app)
	app.HandleKey("i")
	importWork := app.pendingWork
	app.pendingWork = nil
	app.HandleKey("q")
	app.HandleKey("g")
	listWork := app.pendingWork
	app.pendingWork = nil
	oldList := listWork()
	oldIndex := issuesIndexResult{seq: app.issuesIndexSeq, index: issue.Index{}}
	app.applyWork(importWork())
	app.applyWork(oldList)
	app.applyIssuesIndex(oldIndex)
	if card, ok := app.issuesSelectedBound(); !ok || card.TaskID != "saved" {
		t.Fatal("old scan erased committed binding")
	}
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
				app.HandleKey("g")
				runPendingWork(t, app)
				app.HandleKey("i")
				work := app.pendingWork
				app.pendingWork = nil
				app.HandleKey("q")
				app.HandleKey("g")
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
				if app.Issues.index[otherKey] != other {
					t.Fatal("unrelated binding lost", app.Issues.index)
				}
				if !failed && app.Issues.index[savedKey] != saved {
					t.Fatal("new binding lost metadata", app.Issues.index)
				}
				testassert.False(t, !listFirst && app.Issues.index[lateKey].TaskID != "late", "later scan lost additional binding")
			})
		}
	}
}
