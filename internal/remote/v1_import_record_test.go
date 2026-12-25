package remote

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestHostRecordV1ImportsAndForget(t *testing.T) {
	home := filepath.Join(t.TempDir(), "client-home")
	boardA := filepath.Join(t.TempDir(), "repo-a", "kanban")
	boardB := filepath.Join(t.TempDir(), "repo-b", "kanban")
	boardC := filepath.Join(t.TempDir(), "repo-c", "kanban")
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	testassert.NoErr(t, RecordV1Import(home, V1ImportRecord{
		BoardPath:  boardA,
		Status:     V1ImportStatusImported,
		ServerURL:  "http://127.0.0.1:7878",
		ProjectID:  "p-a",
		Project:    "alpha",
		RecordedAt: now,
	}))
	testassert.NoErr(t, RecordV1Import(home, V1ImportRecord{
		BoardPath:  boardB,
		Status:     V1ImportStatusDismissed,
		RecordedAt: now,
	}))
	testassert.NoErr(t, RecordV1Import(home, V1ImportRecord{
		BoardPath:  boardC,
		Status:     V1ImportStatusImported,
		ServerURL:  "http://127.0.0.1:7999",
		ProjectID:  "p-c",
		Project:    "charlie",
		RecordedAt: now,
	}))

	rec, err := ReadHostRecord(home)
	testassert.NoErr(t, err)
	testassert.Eq(t, rec.Schema, hostRecordSchema)
	gotA, ok := rec.V1ImportOf(boardA)
	testassert.True(t, ok)
	testassert.Eq(t, gotA.Status, V1ImportStatusImported)
	testassert.Eq(t, gotA.Project, "alpha")
	testassert.Eq(t, gotA.ProjectID, "p-a")

	plan, err := PlanServerForget(home, "http://127.0.0.1:7878")
	testassert.NoErr(t, err)
	testassert.False(t, plan.empty(), "server with imported v1 record must not be considered empty")
	plan.Execute(t.Context())
	testassert.Len(t, plan.Errors, 0)

	after, err := ReadHostRecord(home)
	testassert.NoErr(t, err)
	_, okA := after.V1ImportOf(boardA)
	testassert.False(t, okA, "imported record for forgotten server must be removed")
	gotB, okB := after.V1ImportOf(boardB)
	testassert.True(t, okB, "dismissed record must be preserved on host forget")
	testassert.Eq(t, gotB.Status, V1ImportStatusDismissed)
	gotC, okC := after.V1ImportOf(boardC)
	testassert.True(t, okC, "imported record for another server must be preserved")
	testassert.Eq(t, gotC.Project, "charlie")

	rawHost, err := os.ReadFile(filepath.Join(home, HostRecordName))
	testassert.NoErr(t, err)
	var rawMap map[string]any
	testassert.NoErr(t, json.Unmarshal(rawHost, &rawMap))
	testassert.Eq(t, rawMap["schema"], any(float64(1)))
}

func TestNotConfiguredHintsForV1Boards(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	clientHome := filepath.Join(t.TempDir(), "client-home")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv(config.EnvClientHome, clientHome)
	t.Setenv(config.EnvConfig, filepath.Join(home, ".config", "kander", "config.json"))
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	config.ApplyLanguageArgument([]string{"--lang", "en"})

	emptyDir := t.TempDir()
	t.Chdir(emptyDir)
	code, msg := command.Describe(ErrNotConfigured)
	testassert.Eq(t, code, CodeNotConfigured)
	testassert.Contains(t, msg, "kander init --project <name>")

	repo := filepath.Join(t.TempDir(), "legacy-app")
	testkit.InitGitRepo(t, testkit.WithDir(repo), testkit.WithInitialCommit())
	if resolved, err := filepath.EvalSymlinks(repo); err == nil {
		repo = resolved
	}
	boardDir := filepath.Join(repo, "kanban")
	for _, st := range []string{"backlog", "todo", "working", "review", "done", "archived", "trash"} {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(boardDir, st), 0o755))
	}

	t.Chdir(repo)
	code, msg = command.Describe(ErrNotConfigured)
	testassert.Eq(t, code, CodeNotConfigured)
	testassert.Contains(t, msg, "kander init --project <name>", "empty v1 board without cards must keep default hint")

	testkit.WriteFile(t, filepath.Join(boardDir, "todo", "20261225-sample-task", "spec.md"), "# Sample\n")
	code, msg = command.Describe(ErrNotConfigured)
	testassert.Eq(t, code, CodeNotConfigured)
	testassert.Contains(t, msg, "kander migrate --from "+repo)
	testassert.NotContains(t, msg, "kander init")

	subDir := filepath.Join(repo, "nested", "pkg")
	testassert.NoErr(t, os.MkdirAll(subDir, 0o755))
	t.Chdir(subDir)
	code, msg = command.Describe(ErrNotConfigured)
	testassert.Eq(t, code, CodeNotConfigured)
	testassert.Contains(t, msg, "kander migrate --from "+repo)

	wtDir := filepath.Join(t.TempDir(), "linked-wt")
	testkit.RunGit(t, repo, "worktree", "add", "-b", "feat-x", wtDir)
	t.Chdir(wtDir)
	code, msg = command.Describe(ErrNotConfigured)
	testassert.Eq(t, code, CodeNotConfigured)
	testassert.Contains(t, msg, "kander migrate --from "+repo)

	if runtime.GOOS != "windows" {
		symDir := filepath.Join(t.TempDir(), "sym-legacy-app")
		testassert.NoErr(t, os.Symlink(repo, symDir))
		t.Chdir(symDir)
		code, msg = command.Describe(ErrNotConfigured)
		testassert.Eq(t, code, CodeNotConfigured)
		testassert.Contains(t, msg, "kander migrate --from "+repo)
	}

	testassert.NoErr(t, RecordV1Import(clientHome, V1ImportRecord{
		BoardPath: boardDir,
		Status:    V1ImportStatusImported,
		ServerURL: "http://127.0.0.1:7878",
		ProjectID: "p-legacy",
		Project:   "legacy-app",
	}))
	t.Chdir(repo)
	code, msg = command.Describe(ErrNotConfigured)
	testassert.Eq(t, code, CodeNotConfigured)
	testassert.Contains(t, msg, "kander init --project legacy-app")
	testassert.NotContains(t, msg, "kander migrate --from")

	testassert.NoErr(t, RecordV1Import(clientHome, V1ImportRecord{
		BoardPath: boardDir,
		Status:    V1ImportStatusDismissed,
	}))
	code, msg = command.Describe(ErrNotConfigured)
	testassert.Eq(t, code, CodeNotConfigured)
	testassert.Contains(t, msg, "kander init --project <name>")

	if runtime.GOOS != "windows" {
		symBoardRepo := filepath.Join(t.TempDir(), "sym-board-repo")
		testkit.InitGitRepo(t, testkit.WithDir(symBoardRepo), testkit.WithInitialCommit())
		testassert.NoErr(t, os.Symlink(boardDir, filepath.Join(symBoardRepo, "kanban")))
		t.Chdir(symBoardRepo)
		code, msg = command.Describe(ErrNotConfigured)
		testassert.Eq(t, code, CodeNotConfigured)
		testassert.Contains(t, msg, "kander init --project <name>")
	}
}
