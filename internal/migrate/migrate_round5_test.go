package migrate

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestFromDirPrefersProjectKanbanOverSiblingTodoDir(t *testing.T) {
	home, _, _ := isolateMigrateEnv(t)
	repo := filepath.Join(home, "work", "demo")
	initGitRepoWithOrigin(t, repo, "")
	testassert.NoErr(t, os.MkdirAll(filepath.Join(repo, "todo"), 0o755))
	writeV1Card(t, filepath.Join(repo, "kanban"), "todo", "20260110-real-board-task", "Real kanban board.")

	cand, ok, err := InspectExplicitProjectDir(t.Context(), repo)
	testassert.NoErr(t, err)
	testassert.True(t, ok)
	testassert.Eq(t, cand.Root, repo, "project root must be /work/demo, not parent /work")
	testassert.Eq(t, cand.BoardDir, filepath.Join(repo, "kanban"), "import source must be /work/demo/kanban")

	scanned, err := ScanParentDir(t.Context(), repo)
	testassert.NoErr(t, err)
	testassert.Len(t, scanned, 1)
	testassert.Eq(t, scanned[0].Root, repo)
	testassert.Eq(t, scanned[0].BoardDir, filepath.Join(repo, "kanban"))
}

func TestMultiURLOriginOffersLocalBindingAndImportsCleanly(t *testing.T) {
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

	repo := filepath.Join(home, "works", "multi-origin")
	initGitRepoWithOrigin(t, repo, "https://github.com/example/primary.git")
	cmd := exec.Command("git", "-C", repo, "remote", "set-url", "--add", "origin", "https://github.com/example/mirror.git")
	outCmd, err := cmd.CombinedOutput()
	testassert.NoErr(t, err, "git remote set-url --add: %s", string(outCmd))
	writeV1Card(t, filepath.Join(repo, "kanban"), "todo", "20260111-multi-url-task", "Multi-URL origin todo task.")

	ui := &fakeUI{
		t:       t,
		selects: []string{"local", "skip"},
		inputs:  []string{"multi-origin"},
	}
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
	testassert.False(t, res.Imported[0].Skipped)
	testassert.Eq(t, res.Imported[0].Binding, "local")

	cli, err := client.New(httpServer.URL, "check-multi-origin")
	testassert.NoErr(t, err)
	projs, err := cli.Projects(t.Context())
	testassert.NoErr(t, err)
	testassert.Len(t, projs.Projects, 1)
	tasks, err := cli.Project(projs.Projects[0].ID).List(t.Context(), "todo")
	testassert.NoErr(t, err)
	testassert.Len(t, tasks.Tasks, 1)
	testassert.Eq(t, tasks.Tasks[0].TaskID, "20260111-multi-url-task")
}

func TestUnreachableLocalLoopbackDoesNotWriteDefaultDataDirAndContinues(t *testing.T) {
	home, cfgPath, _ := isolateMigrateEnv(t)
	defaultDataDir := filepath.Join(home, ".local", "share", "kander-server")
	liveDataDir := filepath.Join(t.TempDir(), "live-server-data")

	liveStore, err := server.Open(server.Options{
		DataDir: liveDataDir,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = liveStore.Close() })
	liveHTTP := httptest.NewServer(liveStore.Handler())
	t.Cleanup(liveHTTP.Close)

	deadHTTP := httptest.NewServer(liveStore.Handler())
	deadURL := deadHTTP.URL
	deadHTTP.Close()

	baseCfg := config.DefaultConfig()
	baseCfg.WelcomeComplete = true
	baseCfg.Server.URL = liveHTTP.URL
	rawCfg, err := json.Marshal(baseCfg)
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

	ws := filepath.Join(home, "ws")
	repoDead := filepath.Join(ws, "alpha-dead")
	repoLive := filepath.Join(ws, "beta-live")
	initGitRepoWithOrigin(t, repoDead, "")
	initGitRepoWithOrigin(t, repoLive, "")
	testkit.WriteFile(t, filepath.Join(repoDead, config.OverlayFilename), `{"server":{"url":"`+deadURL+`"}}`)
	writeV1Card(t, filepath.Join(repoDead, "kanban"), "todo", "20260112-dead-task", "Should not land in default dir.")
	writeV1Card(t, filepath.Join(repoLive, "kanban"), "todo", "20260113-live-task", "Should land in live server.")

	ui := &fakeUI{
		t:            t,
		multiSelects: [][]string{{repoDead, repoLive}},
		selects:      []string{"skip", "skip"},
		inputs:       []string{"alpha-dead", "beta-live"},
	}
	var out, errOut bytes.Buffer
	res, err := Run(t.Context(), RunOptions{
		UI:         ui,
		ScanDir:    ws,
		Out:        &out,
		Err:        &errOut,
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.Len(t, res.Imported, 2)
	testassert.Err(t, res.Imported[0].Err, "unreachable custom loopback server must fail project 1")
	testassert.NoErr(t, res.Imported[1].Err, "project 2 must still succeed: out=%s err=%s", out.String(), errOut.String())
	testassert.Contains(t, errOut.String(), deadURL)
	testassert.Contains(t, errOut.String(), "kander migrate --from")

	_, statErr := os.Stat(defaultDataDir)
	testassert.True(t, os.IsNotExist(statErr), "default data dir must not be created when target loopback server is unreachable")

	cliLive, err := client.New(liveHTTP.URL, "check-live")
	testassert.NoErr(t, err)
	projsLive, err := cliLive.Projects(t.Context())
	testassert.NoErr(t, err)
	testassert.Len(t, projsLive.Projects, 1)
	testassert.Eq(t, projsLive.Projects[0].Name, "beta-live")
}

func TestPrintedGitCommitCommandCommitsOnlyRulesAndKeepsPreStagedFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX sh execution check")
	}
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

	for _, tc := range []struct {
		name   string
		origin string
		mode   string
	}{
		{"local", "", ""},
		{"origin", "https://github.com/example/only-rules.git", "origin"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := filepath.Join(home, "works", "commit-only-"+tc.name)
			initGitRepoWithOrigin(t, repo, tc.origin)
			testkit.WriteFile(t, filepath.Join(repo, "README.md"), "init\n")
			for _, args := range [][]string{
				{"-C", repo, "add", "README.md"},
				{"-C", repo, "commit", "-m", "init"},
			} {
				outCmd, cerr := exec.Command("git", args...).CombinedOutput()
				testassert.NoErr(t, cerr, "git %v: %s", args, string(outCmd))
			}
			testkit.WriteFile(t, filepath.Join(repo, "src", "app.go"), "package app\n")
			outCmd, cerr := exec.Command("git", "-C", repo, "add", "src/app.go").CombinedOutput()
			testassert.NoErr(t, cerr, "git add src/app.go: %s", string(outCmd))

			writeV1Card(t, filepath.Join(repo, "kanban"), "todo", "20260114-rules-task", "Rules commit scope check.")

			var selects []string
			if tc.mode != "" {
				selects = append(selects, tc.mode)
			}
			selects = append(selects, "skip")
			ui := &fakeUI{t: t, selects: selects, inputs: []string{"commit-only-" + tc.name}}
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
			testassert.NoErr(t, res.Imported[0].Err, "out=%s err=%s", out.String(), errOut.String())

			var gitLine string
			for line := range strings.SplitSeq(out.String(), "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "git add -- ") {
					gitLine = trimmed
					break
				}
			}
			testassert.NotEq(t, gitLine, "", "missing git add/commit command in:\n%s", out.String())
			testassert.Contains(t, gitLine, "git commit --only")
			execLine := strings.TrimSuffix(gitLine, " && git push")
			shOut, shErr := exec.Command("sh", "-c", "cd "+shellQuote(repo)+" && "+execLine).CombinedOutput()
			testassert.NoErr(t, shErr, "printed git command failed: %s", string(shOut))

			committed, cerr := exec.Command("git", "-C", repo, "show", "--name-only", "--pretty=", "HEAD").CombinedOutput()
			testassert.NoErr(t, cerr, "git show: %s", string(committed))
			testassert.NotContains(t, string(committed), "src/app.go", "pre-staged src/app.go must not be included in rules commit")
			testassert.Contains(t, string(committed), "AGENTS.md")

			staged, serr := exec.Command("git", "-C", repo, "diff", "--cached", "--name-only").CombinedOutput()
			testassert.NoErr(t, serr, "git diff --cached: %s", string(staged))
			testassert.Contains(t, string(staged), "src/app.go", "src/app.go must remain staged")
		})
	}
}

func TestSkippedWorkingLocalProjectDoesNotCountAsBoundCWD(t *testing.T) {
	home, cfgPath, _ := isolateMigrateEnv(t)
	baseCfg := config.DefaultConfig()
	baseCfg.WelcomeComplete = true
	rawCfg, err := json.Marshal(baseCfg)
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

	repo := filepath.Join(home, "works", "skip-cwd-working")
	initGitRepoWithOrigin(t, repo, "https://github.com/example/skip-cwd.git")
	writeV1Card(t, filepath.Join(repo, "kanban"), "working", "20260115-working-skip-task", "Working card skipped.")

	ui := &fakeUI{
		t:       t,
		selects: []string{"cwd", "customize", "local", "skip", "done"},
		inputs:  []string{"skip-cwd-working"},
	}
	res, err := Run(t.Context(), RunOptions{
		UI:         ui,
		FirstRun:   true,
		CWD:        repo,
		Out:        io.Discard,
		Err:        io.Discard,
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.True(t, res.Completed)
	testassert.Len(t, res.Imported, 1)
	testassert.True(t, res.Imported[0].Skipped, "skipped project must set Skipped=true")
	testassert.False(t, res.BoundCWD, "skipped project must not mark BoundCWD=true")
}

func TestImportRefusesSameNameDifferentRepoBeforeWritingCards(t *testing.T) {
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

	repoA := filepath.Join(home, "works", "repo-a")
	initGitRepoWithOrigin(t, repoA, "https://github.com/example/repo-a.git")
	writeV1Card(t, filepath.Join(repoA, "kanban"), "todo", "20260120-a-task", "Task from repo A.")
	uiA := &fakeUI{t: t, selects: []string{"origin", "skip"}, inputs: []string{"demo"}}
	resA, err := Run(t.Context(), RunOptions{
		UI:         uiA,
		FromDir:    repoA,
		CWD:        repoA,
		Out:        io.Discard,
		Err:        io.Discard,
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.NoErr(t, resA.Imported[0].Err)

	repoB := filepath.Join(home, "works", "repo-b")
	initGitRepoWithOrigin(t, repoB, "https://github.com/example/repo-b.git")
	writeV1Card(t, filepath.Join(repoB, "kanban"), "todo", "20260121-b-task", "Task from repo B.")
	uiB := &fakeUI{t: t, selects: []string{"local", "skip"}, inputs: []string{"demo"}}
	var errOutB bytes.Buffer
	resB, err := Run(t.Context(), RunOptions{
		UI:         uiB,
		FromDir:    repoB,
		CWD:        repoB,
		Out:        io.Discard,
		Err:        &errOutB,
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.Len(t, resB.Imported, 1)
	testassert.Err(t, resB.Imported[0].Err, "repo B using existing origin-bound project name demo with --local must be refused before importing")
	testassert.Contains(t, errOutB.String(), "https://github.com/example/repo-a.git")

	cli, err := client.New(httpServer.URL, "check-cross-repo")
	testassert.NoErr(t, err)
	proj, err := cli.ProjectByName(t.Context(), "demo")
	testassert.NoErr(t, err)
	tasks, err := cli.Project(proj.ID).List(t.Context(), "todo")
	testassert.NoErr(t, err)
	testassert.Len(t, tasks.Tasks, 1, "repo A board must NOT receive repo B cards")
	testassert.Eq(t, tasks.Tasks[0].TaskID, "20260120-a-task")
}

func TestTargetedScanOrFromDoesNotMarkFullFirstRunGuided(t *testing.T) {
	home, cfgPath, clientHome := isolateMigrateEnv(t)
	baseCfg := config.DefaultConfig()
	baseCfg.WelcomeComplete = true
	rawCfg, err := json.Marshal(baseCfg)
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

	ws := filepath.Join(home, "ws")
	repo := filepath.Join(ws, "old-app")
	writeV1Card(t, filepath.Join(repo, "kanban"), "todo", "20260122-scan-task", "Scan candidate.")

	ui := &fakeUI{
		t:            t,
		multiSelects: [][]string{{}},
	}
	res, err := Run(t.Context(), RunOptions{
		UI:      ui,
		ScanDir: ws,
		Out:     io.Discard,
		Err:     io.Discard,
	})
	testassert.NoErr(t, err)
	testassert.True(t, res.Completed)

	rec, err := remote.ReadHostRecord(clientHome)
	testassert.NoErr(t, err)
	testassert.Eq(t, rec.V1MigrationGuidedAt, "", "targeted --scan must not suppress first-run full upgrade guide")
}

func TestAutoCWDDiscoveryIgnoresPlainTodoDirWithoutKanban(t *testing.T) {
	home, _, _ := isolateMigrateEnv(t)
	repo := filepath.Join(home, "works", "plain-checkout")
	initGitRepoWithOrigin(t, repo, "")
	testassert.NoErr(t, os.MkdirAll(filepath.Join(repo, "todo"), 0o755))

	_, ok, err := InspectAutoCWDProjectDir(t.Context(), repo)
	testassert.NoErr(t, err)
	testassert.False(t, ok, "checkout with plain todo/ and no kanban/ must not match auto CWD discovery")

	writeV1Card(t, filepath.Join(repo, "kanban"), "todo", "20260123-cwd-task", "Valid board.")
	cand, ok, err := InspectAutoCWDProjectDir(t.Context(), repo)
	testassert.NoErr(t, err)
	testassert.True(t, ok)
	testassert.Eq(t, cand.Root, repo)
	testassert.Eq(t, cand.BoardDir, filepath.Join(repo, "kanban"))
}

func TestBoundCWDDetectsParentOverlayFromNonGitSubdir(t *testing.T) {
	home, _, _ := isolateMigrateEnv(t)
	projectRoot := filepath.Join(home, "works", "nongit-root")
	docsDir := filepath.Join(projectRoot, "docs")
	testassert.NoErr(t, os.MkdirAll(docsDir, 0o755))
	testkit.WriteFile(t, filepath.Join(projectRoot, config.OverlayFilename), `{"project":{"name":"nongit-root"}}`)

	testassert.True(t, isCWDBound(docsDir, nil), "non-git docs/ subdir must detect parent .kander-config.json binding")
}
