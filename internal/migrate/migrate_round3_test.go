package migrate

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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

func TestNonGitDirMigratesLegacyKanderConfigIntoOverlay(t *testing.T) {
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

	plainDir := filepath.Join(home, "works", "plain-v1")
	writeV1Card(t, filepath.Join(plainDir, "kanban"), "todo", "20260105-plain-task", "Non-git with .kander/config.json")
	testkit.WriteFile(t, filepath.Join(plainDir, ".kander", "config.json"), `{"launcher":"tmux"}`)

	ui := &fakeUI{
		t:       t,
		selects: []string{"clean", "skip"},
		inputs:  []string{"plain-v1"},
	}
	var out, errOut bytes.Buffer
	res, err := Run(t.Context(), RunOptions{
		UI:         ui,
		FromDir:    plainDir,
		CWD:        plainDir,
		Out:        &out,
		Err:        &errOut,
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.Len(t, res.Imported, 1)
	testassert.NoErr(t, res.Imported[0].Err, "out=%s err=%s", out.String(), errOut.String())
	overlay, err := config.ReadOverlayFile(filepath.Join(plainDir, config.OverlayFilename))
	testassert.NoErr(t, err)
	launcherVal, ok := config.OverlayGet(overlay, "launcher")
	testassert.True(t, ok && launcherVal == "tmux", "launcher migrated from .kander/config.json: %+v", overlay)
	projVal, ok := config.OverlayGet(overlay, "project", "name")
	testassert.True(t, ok && projVal == "plain-v1", "project binding present in overlay: %+v", overlay)
}

func TestSafeOriginWithWorkingCardWarnsBeforeLocalAndAllowsOriginOrSkip(t *testing.T) {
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

	repo := filepath.Join(home, "works", "origin-working")
	initGitRepoWithOrigin(t, repo, "https://github.com/example/origin-working.git")
	writeV1Card(t, filepath.Join(repo, "kanban"), "working", "20260106-working-task", "Active task in working/.")

	uiSkip := &fakeUI{
		t:       t,
		selects: []string{"local", "skip"},
		inputs:  []string{"origin-working"},
	}
	resSkip, err := Run(t.Context(), RunOptions{
		UI:         uiSkip,
		FromDir:    repo,
		CWD:        repo,
		Out:        io.Discard,
		Err:        io.Discard,
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.Len(t, resSkip.Imported, 1)
	testassert.Eq(t, resSkip.Imported[0].Tasks, 0, "skipping on local/working warning must not write to server")

	cli, err := client.New(httpServer.URL, "check-origin-working")
	testassert.NoErr(t, err)
	projsBefore, err := cli.Projects(t.Context())
	testassert.NoErr(t, err)
	testassert.Len(t, projsBefore.Projects, 0, "no project must be created when skipped")

	uiOrigin := &fakeUI{
		t:       t,
		selects: []string{"local", "origin", "skip"},
		inputs:  []string{"origin-working"},
	}
	var out, errOut bytes.Buffer
	resOrigin, err := Run(t.Context(), RunOptions{
		UI:         uiOrigin,
		FromDir:    repo,
		CWD:        repo,
		Out:        &out,
		Err:        &errOut,
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.Len(t, resOrigin.Imported, 1)
	testassert.NoErr(t, resOrigin.Imported[0].Err, "out=%s err=%s", out.String(), errOut.String())
	testassert.Eq(t, resOrigin.Imported[0].Binding, "origin")
	projsAfter, err := cli.Projects(t.Context())
	testassert.NoErr(t, err)
	testassert.Len(t, projsAfter.Projects, 1)
	workingList, err := cli.Project(projsAfter.Projects[0].ID).List(t.Context(), "working")
	testassert.NoErr(t, err)
	testassert.Len(t, workingList.Tasks, 1)
	testassert.Eq(t, workingList.Tasks[0].TaskID, "20260106-working-task")
}

func TestScanReportsUnreadableSubdirAndMigratesReadableSiblings(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires non-root POSIX chmod permissions")
	}
	home, cfgPath, _ := isolateMigrateEnv(t)
	baseCfg := config.DefaultConfig()
	baseCfg.WelcomeComplete = true
	rawCfg, err := json.Marshal(baseCfg)
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

	oldDir := filepath.Join(home, "old")
	teamDir := filepath.Join(oldDir, "team")
	writeV1Card(t, filepath.Join(teamDir, "demo", "kanban"), "todo", "20260107-hidden-task", "Inside unreadable dir.")
	otherDir := filepath.Join(oldDir, "other")
	writeV1Card(t, filepath.Join(otherDir, "kanban"), "todo", "20260108-other-task", "Readable sibling.")

	testassert.NoErr(t, os.Chmod(teamDir, 0o111))
	t.Cleanup(func() { _ = os.Chmod(teamDir, 0o755) })

	ui := &fakeUI{
		t:            t,
		multiSelects: [][]string{{otherDir}},
		selects:      []string{"skip"},
		inputs:       []string{"other"},
	}
	var out, errOut bytes.Buffer
	res, err := Run(t.Context(), RunOptions{
		UI:      ui,
		ScanDir: oldDir,
		Out:     &out,
		Err:     &errOut,
		RunImport: func(_ context.Context, _ server.ImportOptions) (server.ImportOutcome, error) {
			return server.ImportOutcome{Result: server.ImportOutcome{}.Result}, nil
		},
		RunInit: func(_ context.Context, opts remote.InitOptions) (remote.InitOutcome, error) {
			return remote.InitOutcome{ProjectName: opts.ProjectName, ServerURL: "http://127.0.0.1:7878", Binding: "local"}, nil
		},
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.Len(t, res.Imported, 1)
	testassert.NoErr(t, res.Imported[0].Err)
	testassert.Eq(t, res.Imported[0].Root, otherDir)
	testassert.Contains(t, errOut.String(), teamDir)
	testassert.Contains(t, errOut.String(), "kander migrate --scan")
}

func TestShellQuoteProtectsPOSIXBackslashPaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX literal backslash directory name")
	}
	parent := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(parent); err == nil {
		parent = resolved
	}
	target := filepath.Join(parent, `demo\west`)
	testassert.NoErr(t, os.MkdirAll(target, 0o755))
	quoted := shellQuote(target)
	testassert.True(t, strings.HasPrefix(quoted, "'") && strings.HasSuffix(quoted, "'"), "POSIX path with backslash must be single-quoted: %s", quoted)
	cmd := exec.Command("sh", "-c", "cd "+quoted+" && pwd -P")
	got, err := cmd.CombinedOutput()
	testassert.NoErr(t, err, "POSIX cd on backslash path failed: %s", string(got))
	testassert.Eq(t, strings.TrimSpace(string(got)), target)
}
