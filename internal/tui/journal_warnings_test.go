package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/launch"
)

func withoutJournalOutput(t *testing.T, run func()) {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "terminal")
	if err != nil {
		t.Fatal(err)
	}
	out, stderr := os.Stdout, os.Stderr
	defer func() { os.Stdout, os.Stderr = out, stderr; _ = file.Close() }()
	os.Stdout, os.Stderr = file, file
	run()
	info, err := file.Stat()
	if err != nil || info.Size() != 0 {
		t.Fatalf("journal bypassed TUI output channel: %v %v", info, err)
	}
}

func TestJournalWarningsReachRefreshDetailAndBacklogStart(t *testing.T) {
	root := t.TempDir()
	for _, state := range board.States {
		if err := os.Mkdir(filepath.Join(root, state), 0700); err != nil {
			t.Fatal(err)
		}
	}
	path, err := board.NewTask(root, "feature", "journal-notice", "Journal notice", "en", false)
	if err != nil {
		t.Fatal(err)
	}
	id := filepath.Base(path)
	before, err := board.ReadSnapshot(root, id)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(before.Text, "<FILL_IN>", "Ready")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: Ready\n", 1)
	if err := os.WriteFile(filepath.Join(path, "spec.md"), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".kander", "operations", "legacy.json"), []byte(`{"schema":1,"operation_id":"legacy","phase":"committed"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".kander", "migrations", "cleanup-blocked"), []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KANDER_CONFIG", filepath.Join(t.TempDir(), "config.json"))
	t.Setenv("HERDR_ENV", "")
	t.Setenv("HERDR_WORKSPACE_ID", "")
	app := startTestApp("backlog")
	app.GetBoard = func() (BoardPayload, error) { return board.BoardPayloadContext(t.Context(), root) }
	app.GetTask = func(id string) (Task, error) {
		var warnings board.WarningLog
		snapshot, err := board.ReadSnapshotWithWarnings(root, id, &warnings)
		if err != nil {
			return Task{}, err
		}
		summary := board.TaskSummaryOf(snapshot.Entry, snapshot.Text)
		summary.Document = snapshot.Text
		summary.Warnings = warnings.Messages()
		return summary, nil
	}
	withoutJournalOutput(t, func() {
		app.refreshBoard()
		if !strings.Contains(app.CopyNotice, "kander server maintain --project NAME") {
			t.Fatal("refresh warning not visible")
		}
		app.openDetail()
		finishQueuedWork(t, app)
		if app.Detail == nil || len(app.Detail.Warnings) != 1 {
			t.Fatal("detail warning not retained")
		}
		var startWarnings board.WarningLog
		if _, err := board.ReadSnapshotWithWarnings(root, id, &startWarnings); err != nil {
			t.Fatal(err)
		}
		app.applyStartResult(confirmWork{
			payload: launch.StartResult{TaskID: id, Warnings: append(startWarnings.Messages(), "cleanup-blocked")},
			err:     errors.New("launcher preflight failed"),
		})
		if !strings.Contains(app.CopyNotice, "cleanup-blocked") || !strings.Contains(app.CopyNotice, "kander server maintain --project NAME") {
			t.Fatalf("start warnings not visible: %s", app.CopyNotice)
		}
	})
}

func TestTaskActionJournalWarningsUseNotice(t *testing.T) {
	for _, action := range []taskAction{actionPick, actionBacklog, actionArchive, actionTrash} {
		t.Run(string(action), func(t *testing.T) {
			state := "backlog"
			if action == actionBacklog {
				state = "todo"
			}
			source := actionTestSource(t, state, true)
			for _, dir := range []string{"operations", "migrations"} {
				if err := os.MkdirAll(filepath.Join(source.root, ".kander", dir), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(source.root, ".kander", "operations", "legacy.json"), []byte(`{"schema":1,"operation_id":"legacy","phase":"committed"}`), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(source.root, ".kander", "migrations", "cleanup-blocked"), []byte("preserve"), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv(board.EnvBoardDir, source.root)
			app := actionTestApp(t, source)
			app.LoadTaskActions = loadTaskActionSource
			withoutJournalOutput(t, func() {
				chooseTaskAction(t, app, action)
				if !strings.Contains(app.CopyNotice, "kander server maintain --project NAME") {
					t.Fatal("load warning hidden")
				}
				if action == actionArchive || action == actionTrash {
					result := "cancelled"
					if action == actionTrash {
						result = "trashed"
					}
					app.TaskActions.options = board.MoveOptions{Result: result, Reason: "User reason", Decision: "User reference"}
					app.queueTaskAction()
				}
				runPendingWork(t, app)
				if !strings.Contains(app.CopyNotice, "cleanup-blocked") || !strings.Contains(app.CopyNotice, "kander server maintain --project NAME") {
					t.Fatalf("move warning hidden: %s", app.CopyNotice)
				}
			})
		})
	}
}
