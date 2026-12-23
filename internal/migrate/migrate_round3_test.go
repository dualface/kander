package migrate

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func writeV1Card(t *testing.T, boardDir, state, taskID, goal string) {
	t.Helper()
	for _, s := range []string{"backlog", "todo", "working", "review", "done", "archived", "trash"} {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(boardDir, s), 0o755))
	}
	owner := ""
	started := ""
	if state == "working" {
		owner = "claude"
		started = "2026-01-01 10:05"
	}
	spec := strings.Join([]string{
		"# " + taskID,
		"",
		"- TYPE: Feature",
		"- SIZE: small",
		"- LANGUAGE: en",
		"- CREATED_AT: 2026-01-01 10:00",
		"- OWNER: " + owner,
		"- SESSION:",
		"- WINDOW:",
		"- STARTED_AT: " + started,
		"- FINISHED_AT:",
		"- TASK_BRANCH:",
		"- RESULT:",
		"",
		"## GOAL",
		"",
		goal,
		"",
		"## EXPECTED_OUTCOME",
		"",
		"Imported cleanly into v2.",
		"",
		"## ACCEPTANCE_CRITERIA",
		"",
		"- [ ] Imported cleanly into v2.",
		"",
		"## OUT_OF_SCOPE",
		"",
		"None.",
		"",
		"## DISCUSSION",
		"",
		"- SELF_REVIEW: ok",
		"",
		"## IMPLEMENTATION",
		"",
		"## SUMMARY",
		"",
	}, "\n")
	testkit.WriteFile(t, filepath.Join(boardDir, state, taskID, "spec.md"), spec)
}

func TestMigrateNoOriginWorkingCardAndNonGitDir(t *testing.T) {
	home, cfgPath, _ := isolateMigrateEnv(t)
	serverDataDir := filepath.Join(home, ".local", "share", "kander-server")
	store, err := server.Open(server.Options{
		DataDir: serverDataDir,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = store.Close() })
	httpServer := httptest.NewServer(store.Handler())
	t.Cleanup(httpServer.Close)

	baseCfg := config.DefaultConfig()
	baseCfg.WelcomeComplete = true
	baseCfg.Server.URL = httpServer.URL
	rawCfg, err := json.Marshal(baseCfg)
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

	noOriginRepo := filepath.Join(home, "works", "no-origin-working")
	initGitRepoWithOrigin(t, noOriginRepo, "")
	writeV1Card(t, filepath.Join(noOriginRepo, "kanban"), "working", "20260101-active-v1-task", "Active working card.")

	ui1 := &fakeUI{t: t, selects: []string{"skip"}, inputs: []string{"no-origin-working"}}
	var out1, errOut1 bytes.Buffer
	res1, err := Run(t.Context(), RunOptions{
		UI:         ui1,
		FromDir:    noOriginRepo,
		CWD:        noOriginRepo,
		Out:        &out1,
		Err:        &errOut1,
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.Len(t, res1.Imported, 1)
	testassert.NoErr(t, res1.Imported[0].Err, "out=%s err=%s", out1.String(), errOut1.String())
	testassert.Eq(t, boundProjectName(noOriginRepo), "no-origin-working")
	testassert.Contains(t, out1.String(), config.Text("remote.local_binding_deferred"))

	cli, err := client.New(httpServer.URL, "check-client")
	testassert.NoErr(t, err)
	projs, err := cli.Projects(t.Context())
	testassert.NoErr(t, err)
	var workingProjID string
	for _, p := range projs.Projects {
		if p.Name == "no-origin-working" {
			workingProjID = p.ID
		}
	}
	testassert.NotEq(t, workingProjID, "")
	workingTasks, err := cli.Project(workingProjID).List(t.Context(), "working")
	testassert.NoErr(t, err)
	testassert.Len(t, workingTasks.Tasks, 1)
	testassert.Eq(t, workingTasks.Tasks[0].TaskID, "20260101-active-v1-task")

	nonGitDir := filepath.Join(home, "works", "plain-nongit")
	writeV1Card(t, filepath.Join(nonGitDir, "kanban"), "todo", "20260102-nongit-v1-task", "Non-git todo card.")

	ui2 := &fakeUI{t: t, selects: []string{"skip"}, inputs: []string{"plain-nongit"}}
	var out2, errOut2 bytes.Buffer
	res2, err := Run(t.Context(), RunOptions{
		UI:         ui2,
		FromDir:    nonGitDir,
		CWD:        nonGitDir,
		Out:        &out2,
		Err:        &errOut2,
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.Len(t, res2.Imported, 1)
	testassert.NoErr(t, res2.Imported[0].Err, "out=%s err=%s", out2.String(), errOut2.String())
	testassert.Eq(t, boundProjectName(nonGitDir), "plain-nongit")

	t.Chdir(nonGitDir)
	loadedCfg, err := config.Load(true)
	testassert.NoErr(t, err)
	sess, err := remote.Open(t.Context(), loadedCfg, nonGitDir)
	testassert.NoErr(t, err)
	todoTasks, err := sess.Project.List(t.Context(), "todo")
	testassert.NoErr(t, err)
	testassert.Len(t, todoTasks.Tasks, 1)
	testassert.Eq(t, todoTasks.Tasks[0].TaskID, "20260102-nongit-v1-task")
}

func TestMigrateNonDefaultLocalServerDataDir(t *testing.T) {
	home, cfgPath, _ := isolateMigrateEnv(t)
	customDataDir := filepath.Join(t.TempDir(), "custom-kander-data")
	defaultDataDir := filepath.Join(home, ".local", "share", "kander-server")

	store, err := server.Open(server.Options{
		DataDir: customDataDir,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = store.Close() })
	httpServer := httptest.NewServer(store.Handler())
	t.Cleanup(httpServer.Close)

	baseCfg := config.DefaultConfig()
	baseCfg.WelcomeComplete = true
	baseCfg.Server.URL = httpServer.URL
	rawCfg, err := json.Marshal(baseCfg)
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

	repo := filepath.Join(home, "works", "custom-srv-proj")
	initGitRepoWithOrigin(t, repo, "")
	writeV1Card(t, filepath.Join(repo, "kanban"), "todo", "20260103-custom-dir-task", "Imported into non-default data dir.")

	ui := &fakeUI{t: t, selects: []string{"skip"}, inputs: []string{"custom-srv-proj"}}
	var out, errOut bytes.Buffer
	res, err := Run(t.Context(), RunOptions{
		UI:         ui,
		FromDir:    repo,
		CWD:        repo,
		Out:        &out,
		Err:        &errOut,
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.Len(t, res.Imported, 1)
	testassert.NoErr(t, res.Imported[0].Err, "out=%s err=%s", out.String(), errOut.String())

	_, statErr := os.Stat(defaultDataDir)
	testassert.True(t, os.IsNotExist(statErr), "default data dir must not be created when server runs with custom data dir")

	cli, err := client.New(httpServer.URL, "check-custom")
	testassert.NoErr(t, err)
	projs, err := cli.Projects(t.Context())
	testassert.NoErr(t, err)
	testassert.Len(t, projs.Projects, 1)
	tasks, err := cli.Project(projs.Projects[0].ID).List(t.Context(), "todo")
	testassert.NoErr(t, err)
	testassert.Len(t, tasks.Tasks, 1)
	testassert.Eq(t, tasks.Tasks[0].TaskID, "20260103-custom-dir-task")
}

func TestExplicitFromAndManualSubdirRejectsSharedOverlay(t *testing.T) {
	home, cfgPath, _ := isolateMigrateEnv(t)
	baseCfg := config.DefaultConfig()
	baseCfg.WelcomeComplete = true
	rawCfg, err := json.Marshal(baseCfg)
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

	outer := filepath.Join(home, "works", "outer-repo")
	inner := filepath.Join(outer, "sub")
	initGitRepoWithOrigin(t, outer, "")
	writeV1Card(t, filepath.Join(outer, "kanban"), "todo", "20260101-outer-task", "Outer card.")
	writeV1Card(t, filepath.Join(inner, "kanban"), "todo", "20260102-inner-task", "Inner card.")

	importCalls := 0
	noImport := func(_ context.Context, _ server.ImportOptions) (server.ImportOutcome, error) {
		importCalls++
		return server.ImportOutcome{}, nil
	}

	var errOut1 bytes.Buffer
	res1, err := Run(t.Context(), RunOptions{
		UI:         &fakeUI{t: t},
		FromDir:    inner,
		Out:        io.Discard,
		Err:        &errOut1,
		RunImport:  noImport,
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.Len(t, res1.Imported, 1)
	testassert.Err(t, res1.Imported[0].Err)
	testassert.Eq(t, importCalls, 0, "--from /repo/sub must not invoke RunImport")
	testassert.Contains(t, errOut1.String(), filepath.Join(outer, config.OverlayFilename))

	uiManual := &fakeUI{
		t:       t,
		selects: []string{"manual", "done"},
		inputs:  []string{inner},
	}
	var errOut2 bytes.Buffer
	res2, err := Run(t.Context(), RunOptions{
		UI:         uiManual,
		CWD:        t.TempDir(),
		Out:        io.Discard,
		Err:        &errOut2,
		RunImport:  noImport,
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.Len(t, res2.Imported, 1)
	testassert.Err(t, res2.Imported[0].Err)
	testassert.Eq(t, importCalls, 0, "manual /repo/sub must not invoke RunImport")
	testassert.Contains(t, errOut2.String(), filepath.Join(outer, config.OverlayFilename))
}

func TestSkipConflictsSummaryReportsAddedAndSkippedIDs(t *testing.T) {
	home, cfgPath, _ := isolateMigrateEnv(t)
	serverDataDir := filepath.Join(home, ".local", "share", "kander-server")
	store, err := server.Open(server.Options{
		DataDir: serverDataDir,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = store.Close() })
	httpServer := httptest.NewServer(store.Handler())
	t.Cleanup(httpServer.Close)

	baseCfg := config.DefaultConfig()
	baseCfg.WelcomeComplete = true
	baseCfg.Server.URL = httpServer.URL
	rawCfg, err := json.Marshal(baseCfg)
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

	repo1 := filepath.Join(home, "works", "seed")
	writeV1Card(t, filepath.Join(repo1, "kanban"), "todo", "20260101-conflict-task", "ORIGINAL_DESTINATION_GOAL")
	_, err = server.RunImport(t.Context(), server.ImportOptions{
		Target:  httpServer.URL,
		DataDir: serverDataDir,
		Project: "merge-demo",
		From:    filepath.Join(repo1, "kanban"),
	})
	testassert.NoErr(t, err)

	repo2 := filepath.Join(home, "works", "merge-demo")
	initGitRepoWithOrigin(t, repo2, "")
	writeV1Card(t, filepath.Join(repo2, "kanban"), "todo", "20260101-conflict-task", "NEW_CONFLICTING_GOAL")
	writeV1Card(t, filepath.Join(repo2, "kanban"), "todo", "20260102-fresh-task", "Brand new card.")

	ui := &fakeUI{
		t:       t,
		selects: []string{"skip", "retry"},
		inputs:  []string{"merge-demo"},
	}
	var out, errOut bytes.Buffer
	res, err := Run(t.Context(), RunOptions{
		UI:         ui,
		FromDir:    repo2,
		CWD:        repo2,
		Out:        &out,
		Err:        &errOut,
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.Len(t, res.Imported, 1)
	testassert.NoErr(t, res.Imported[0].Err, "out=%s err=%s", out.String(), errOut.String())
	testassert.Eq(t, res.Imported[0].Tasks, 1, "must report 1 newly added task")
	testassert.True(t, slices.Equal(res.Imported[0].SkippedConflicts, []string{"20260101-conflict-task"}), "skipped conflicts: %v", res.Imported[0].SkippedConflicts)
	testassert.Contains(t, out.String(), "1 new task(s) added")
	testassert.Contains(t, out.String(), "20260101-conflict-task")

	cli, err := client.New(httpServer.URL, "check-merge")
	testassert.NoErr(t, err)
	projs, err := cli.Projects(t.Context())
	testassert.NoErr(t, err)
	testassert.Len(t, projs.Projects, 1)
	origTask, err := cli.Project(projs.Projects[0].ID).Show(t.Context(), "20260101-conflict-task")
	testassert.NoErr(t, err)
	testassert.Contains(t, origTask.Text, "ORIGINAL_DESTINATION_GOAL", "conflicting destination card must keep original content")
	newTask, err := cli.Project(projs.Projects[0].ID).Show(t.Context(), "20260102-fresh-task")
	testassert.NoErr(t, err)
	testassert.Contains(t, newTask.Text, "Brand new card.")
}

func TestBackupNoteUsesContractValidResumeCommandInAllLocales(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	for _, lang := range []string{"en", "cn", "ja"} {
		config.ApplyLanguageArgument([]string{"kander", "--lang", lang})
		note := config.Text("migrate.project_backup_note", "/tmp/demo/kanban")
		testassert.NotContains(t, note, "kander takeover", "locale %s must not recommend nonexistent kander takeover", lang)
		testassert.Contains(t, note, "kander resume --agent", "locale %s", lang)
		testassert.Contains(t, note, "--decision", "locale %s", lang)
		testassert.Contains(t, note, "--message", "locale %s", lang)
		testassert.Contains(t, note, "<task-id>", "locale %s", lang)
	}
}

func TestExplicitInvalidScanAndFromExit2WithSyntax(t *testing.T) {
	isolateMigrateEnv(t)
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	code, _, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewCommand(), "--scan", missing)
	})
	testassert.Eq(t, code, 2, "nonexistent --scan must exit 2")
	testassert.Contains(t, stderr, "kander migrate [--guide] [--scan <dir>] [--from <project-dir>]")

	emptyDir := t.TempDir()
	code, _, stderr = commandtest.Capture(func() int {
		return commandtest.Run(NewCommand(), "--from", emptyDir)
	})
	testassert.Eq(t, code, 2, "existing non-v1 --from must exit 2")
	testassert.Contains(t, stderr, "kander migrate [--guide] [--scan <dir>] [--from <project-dir>]")
}
