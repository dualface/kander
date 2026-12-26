package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func snapshotDirTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	if _, err := os.Stat(root); os.IsNotExist(err) {
		return out
	}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(root, path)
		if rerr != nil {
			return rerr
		}
		if d.IsDir() {
			out[rel] = "dir"
			return nil
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			out[rel] = "err:" + rerr.Error()
			return nil
		}
		out[rel] = string(data)
		return nil
	})
	testassert.NoErr(t, err)
	return out
}

func startTestServer(t *testing.T, dataDir string) (*server.Server, *httptest.Server) {
	t.Helper()
	store, err := server.Open(server.Options{
		DataDir: dataDir,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = store.Close() })
	httpSrv := httptest.NewServer(store.Handler())
	t.Cleanup(httpSrv.Close)
	return store, httpSrv
}

func writeTestScopeConfig(t *testing.T, cfgPath string, serverURL string, branchMode string) {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	if serverURL != "" {
		cfg.Server.URL = serverURL
	}
	if branchMode != "" {
		cfg.Git.BranchMode = branchMode
	}
	raw, err := json.Marshal(cfg)
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, string(raw)+"\n")
}

func makeEmptyV1BoardDirs(t *testing.T, repo string) string {
	t.Helper()
	boardDir := filepath.Join(repo, "kanban")
	for _, st := range []string{"backlog", "todo", "working", "review", "done", "archived", "trash"} {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(boardDir, st), 0o755))
	}
	return boardDir
}

func TestInspectAutoReadOnlyWorktreesSymlinksAndSummary(t *testing.T) {
	home, cfgPath, _ := isolateMigrateEnv(t)
	_, httpSrv := startTestServer(t, filepath.Join(home, ".local", "share", "kander-server"))
	writeTestScopeConfig(t, cfgPath, httpSrv.URL, "")

	repo := filepath.Join(home, "works", "demo-app")
	initGitRepoWithOrigin(t, repo, "https://github.com/acme/demo-app.git")
	boardDir := writeV1Board(t, repo)
	writeV1Card(t, boardDir, "working", "20261225-active-card-task", "Active card.")

	subDir := filepath.Join(repo, "pkg", "sub")
	testassert.NoErr(t, os.MkdirAll(subDir, 0o755))
	wtDir := filepath.Join(home, "works", "demo-app-wt")
	testkit.RunGit(t, repo, "worktree", "add", "-b", "wt-branch", wtDir)
	if resolved, err := filepath.EvalSymlinks(wtDir); err == nil {
		wtDir = resolved
	}

	homeBefore := snapshotDirTree(t, home)
	repoBefore := snapshotDirTree(t, repo)

	inspectOpts := AutoInspectOptions{
		Dir: repo,
		ServiceManagerAvailable: func(context.Context) error {
			return nil
		},
		HasManagedV2Service: func(context.Context) bool {
			return false
		},
	}
	decMain, err := InspectAuto(t.Context(), inspectOpts)
	testassert.NoErr(t, err)
	testassert.Eq(t, decMain.Status, AutoImportNeeded)
	testassert.True(t, decMain.Plan != nil)
	testassert.Eq(t, decMain.Plan.BoardDir, boardDir)
	testassert.Eq(t, decMain.Plan.ProjectRoot, repo)
	testassert.Eq(t, decMain.Plan.TotalCards, 2)
	testassert.Eq(t, decMain.Plan.ActiveCards, 1)
	testassert.Eq(t, decMain.Plan.ProjectName, "demo-app")
	testassert.Eq(t, decMain.Plan.Binding, "origin")
	testassert.Eq(t, decMain.Plan.ServerURL, httpSrv.URL)
	testassert.False(t, decMain.Plan.WillStartLocalServer)
	testassert.True(t, decMain.Plan.WillRunInstallSteps)
	testassert.True(t, decMain.Plan.WillRegisterServices)

	testassert.Contains(t, decMain.Plan.Summary, boardDir)
	testassert.Contains(t, decMain.Plan.Summary, "2")
	testassert.Contains(t, decMain.Plan.Summary, "1")
	testassert.Contains(t, decMain.Plan.Summary, "demo-app")
	testassert.Contains(t, decMain.Plan.Summary, "https://github.com/acme/demo-app.git")
	testassert.Contains(t, decMain.Plan.Summary, httpSrv.URL)

	decSub, err := InspectAuto(t.Context(), AutoInspectOptions{
		Dir:                     subDir,
		ServiceManagerAvailable: inspectOpts.ServiceManagerAvailable,
		HasManagedV2Service:     inspectOpts.HasManagedV2Service,
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, decSub.Status, AutoImportNeeded)
	testassert.DeepEq(t, *decSub.Plan, *decMain.Plan)

	decWT, err := InspectAuto(t.Context(), AutoInspectOptions{
		Dir:                     wtDir,
		ServiceManagerAvailable: inspectOpts.ServiceManagerAvailable,
		HasManagedV2Service:     inspectOpts.HasManagedV2Service,
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, decWT.Status, AutoImportNeeded)
	testassert.DeepEq(t, *decWT.Plan, *decMain.Plan)

	if runtime.GOOS != "windows" {
		symParent := filepath.Join(t.TempDir(), "sym-works")
		testassert.NoErr(t, os.Symlink(filepath.Join(home, "works"), symParent))
		decSym, err := InspectAuto(t.Context(), AutoInspectOptions{
			Dir:                     filepath.Join(symParent, "demo-app"),
			ServiceManagerAvailable: inspectOpts.ServiceManagerAvailable,
			HasManagedV2Service:     inspectOpts.HasManagedV2Service,
		})
		testassert.NoErr(t, err)
		testassert.Eq(t, decSym.Status, AutoImportNeeded)
		testassert.DeepEq(t, *decSym.Plan, *decMain.Plan)

		symBoardRepo := filepath.Join(t.TempDir(), "sym-board-repo")
		testkit.InitGitRepo(t, testkit.WithDir(symBoardRepo), testkit.WithInitialCommit())
		testassert.NoErr(t, os.Symlink(boardDir, filepath.Join(symBoardRepo, "kanban")))
		decSymBoard, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: symBoardRepo})
		testassert.NoErr(t, err)
		testassert.Eq(t, decSymBoard.Status, AutoImportNone)
	}

	homeAfter := snapshotDirTree(t, home)
	repoAfter := snapshotDirTree(t, repo)
	testassert.DeepEq(t, homeAfter, homeBefore, "InspectAuto must not write any file under HOME")
	testassert.DeepEq(t, repoAfter, repoBefore, "InspectAuto must not write any file under project root")
}

func TestInspectAutoDecisionStatesAndCardIDMatching(t *testing.T) {
	home, cfgPath, clientHome := isolateMigrateEnv(t)
	store, httpSrv := startTestServer(t, filepath.Join(home, ".local", "share", "kander-server"))
	writeTestScopeConfig(t, cfgPath, httpSrv.URL, "")

	noBoard := filepath.Join(home, "works", "no-board")
	testkit.InitGitRepo(t, testkit.WithDir(noBoard), testkit.WithInitialCommit())
	dec, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: noBoard})
	testassert.NoErr(t, err)
	testassert.Eq(t, dec.Status, AutoImportNone)

	emptyBoardRepo := filepath.Join(home, "works", "empty-board")
	testkit.InitGitRepo(t, testkit.WithDir(emptyBoardRepo), testkit.WithInitialCommit())
	makeEmptyV1BoardDirs(t, emptyBoardRepo)
	dec, err = InspectAuto(t.Context(), AutoInspectOptions{Dir: emptyBoardRepo})
	testassert.NoErr(t, err)
	testassert.Eq(t, dec.Status, AutoImportNone)

	recordedRepo := filepath.Join(home, "works", "recorded-board")
	testkit.InitGitRepo(t, testkit.WithDir(recordedRepo), testkit.WithInitialCommit())
	recordedBoard := writeV1Board(t, recordedRepo)
	testassert.NoErr(t, RecordAuto(AutoRecordOptions{
		BoardDir:    recordedBoard,
		Status:      remote.V1ImportStatusImported,
		ServerURL:   httpSrv.URL,
		ProjectID:   "p-rec",
		ProjectName: "recorded-board",
	}))
	dec, err = InspectAuto(t.Context(), AutoInspectOptions{Dir: recordedRepo})
	testassert.NoErr(t, err)
	testassert.Eq(t, dec.Status, AutoImportAlreadyImported)
	testassert.False(t, dec.AlreadyImportedByCardID)

	dismissedRepo := filepath.Join(home, "works", "dismissed-board")
	testkit.InitGitRepo(t, testkit.WithDir(dismissedRepo), testkit.WithInitialCommit())
	dismissedBoard := writeV1Board(t, dismissedRepo)
	testassert.NoErr(t, RecordAuto(AutoRecordOptions{
		BoardDir: dismissedBoard,
		Status:   remote.V1ImportStatusDismissed,
	}))
	dec, err = InspectAuto(t.Context(), AutoInspectOptions{Dir: dismissedRepo})
	testassert.NoErr(t, err)
	testassert.Eq(t, dec.Status, AutoImportNone)

	boundEmptyRepo := filepath.Join(home, "works", "bound-empty")
	initGitRepoWithOrigin(t, boundEmptyRepo, "https://github.com/acme/bound-empty.git")
	writeV1Board(t, boundEmptyRepo)
	cli, err := client.New(httpSrv.URL, "setup-client")
	testassert.NoErr(t, err)
	infoEmpty, err := cli.RegisterBinding(t.Context(), api.RegisterProject{
		Name:   "custom-bound",
		Remote: "https://github.com/acme/bound-empty.git",
	})
	testassert.NoErr(t, err)
	testkit.WriteFile(t, filepath.Join(boundEmptyRepo, config.OverlayFilename),
		`{"project":{"name":"custom-bound","id":"`+infoEmpty.ID+`"}}`+"\n")
	dec, err = InspectAuto(t.Context(), AutoInspectOptions{Dir: boundEmptyRepo})
	testassert.NoErr(t, err)
	testassert.Eq(t, dec.Status, AutoImportNeeded)
	testassert.Eq(t, dec.Plan.ProjectName, "custom-bound")

	for _, terminalState := range []string{"done", "archived", "trash"} {
		t.Run("bound matches "+terminalState, func(t *testing.T) {
			repo := filepath.Join(home, "works", "match-"+terminalState)
			origin := "https://github.com/acme/match-" + terminalState + ".git"
			initGitRepoWithOrigin(t, repo, origin)
			bdir := makeEmptyV1BoardDirs(t, repo)
			cardID := "20261225-term-" + terminalState + "-task"
			writeV1Card(t, bdir, terminalState, cardID, "Closed card.")
			impRes, ierr := store.ImportContext(t.Context(), "proj-"+terminalState, origin, bdir)
			testassert.NoErr(t, ierr)
			testkit.WriteFile(t, filepath.Join(repo, config.OverlayFilename),
				`{"project":{"name":"`+impRes.Project.Name+`","id":"`+impRes.Project.ID+`"}}`+"\n")

			got, ierr := InspectAuto(t.Context(), AutoInspectOptions{Dir: repo})
			testassert.NoErr(t, ierr)
			testassert.Eq(t, got.Status, AutoImportAlreadyImported)
			testassert.True(t, got.AlreadyImportedByCardID)
			testassert.Eq(t, got.ProjectName, impRes.Project.Name)
			testassert.Eq(t, got.ProjectID, impRes.Project.ID)

			testassert.NoErr(t, RecordAuto(AutoRecordOptions{
				BoardDir:    got.BoardDir,
				Status:      remote.V1ImportStatusImported,
				ServerURL:   got.ServerURL,
				ProjectID:   got.ProjectID,
				ProjectName: got.ProjectName,
			}))
			rec, rerr := remote.ReadHostRecord(clientHome)
			testassert.NoErr(t, rerr)
			entry, ok := rec.V1ImportOf(bdir)
			testassert.True(t, ok)
			testassert.Eq(t, entry.Status, remote.V1ImportStatusImported)

			gotAgain, ierr := InspectAuto(t.Context(), AutoInspectOptions{Dir: repo})
			testassert.NoErr(t, ierr)
			testassert.Eq(t, gotAgain.Status, AutoImportAlreadyImported)
			testassert.False(t, gotAgain.AlreadyImportedByCardID)
		})
	}

	deadSrv := httptest.NewServer(store.Handler())
	deadURL := deadSrv.URL
	deadSrv.Close()
	unreachableRepo := filepath.Join(home, "works", "unreachable-bound")
	testkit.InitGitRepo(t, testkit.WithDir(unreachableRepo), testkit.WithInitialCommit())
	writeV1Board(t, unreachableRepo)
	testkit.WriteFile(t, filepath.Join(unreachableRepo, config.OverlayFilename),
		`{"server":{"url":"`+deadURL+`"},"project":{"name":"unreachable-proj"}}`+"\n")
	decUnreach, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: unreachableRepo})
	testassert.NoErr(t, err)
	testassert.Eq(t, decUnreach.Status, AutoImportIndeterminate)
	testassert.True(t, decUnreach.Reason != "")
	testassert.True(t, decUnreach.SuggestedCommand != "")
}

func TestInspectAutoProjectNameInferenceAndUnboundCollisionCases(t *testing.T) {
	home, cfgPath, _ := isolateMigrateEnv(t)
	store, httpSrv := startTestServer(t, filepath.Join(home, ".local", "share", "kander-server"))
	writeTestScopeConfig(t, cfgPath, httpSrv.URL, "")
	cli, err := client.New(httpSrv.URL, "setup-client")
	testassert.NoErr(t, err)

	_, err = cli.RegisterBinding(t.Context(), api.RegisterProject{
		Name:   "app",
		Remote: "https://github.com/other/app.git",
	})
	testassert.NoErr(t, err)

	repoOwnerFallback := filepath.Join(home, "works", "case1", "app")
	initGitRepoWithOrigin(t, repoOwnerFallback, "https://github.com/acme/app.git")
	writeV1Board(t, repoOwnerFallback)
	dec1, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repoOwnerFallback})
	testassert.NoErr(t, err)
	testassert.Eq(t, dec1.Status, AutoImportNeeded)
	testassert.Eq(t, dec1.Plan.ProjectName, "acme-app")

	_, err = cli.RegisterBinding(t.Context(), api.RegisterProject{
		Name:   "acme-app",
		Remote: "https://gitlab.com/acme/app.git",
	})
	testassert.NoErr(t, err)
	dec2, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repoOwnerFallback})
	testassert.NoErr(t, err)
	testassert.Eq(t, dec2.Status, AutoImportNeeded)
	testassert.Eq(t, dec2.Plan.ProjectName, "acme-app-2")

	_, err = cli.RegisterBinding(t.Context(), api.RegisterProject{
		Name:   "acme-app-2",
		Remote: "https://codeberg.org/acme/app.git",
	})
	testassert.NoErr(t, err)
	dec3, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repoOwnerFallback})
	testassert.NoErr(t, err)
	testassert.Eq(t, dec3.Status, AutoImportNeeded)
	testassert.Eq(t, dec3.Plan.ProjectName, "acme-app-3")

	sameRepo := filepath.Join(home, "works", "same-repo", "app")
	initGitRepoWithOrigin(t, sameRepo, "https://github.com/other/app.git")
	writeV1Board(t, sameRepo)
	decSame, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: sameRepo})
	testassert.NoErr(t, err)
	testassert.Eq(t, decSame.Status, AutoImportNeeded)
	testassert.Eq(t, decSame.Plan.ProjectName, "app")

	t.Run("unbound same-name project with zero tasks is reused", func(t *testing.T) {
		_, err := cli.RegisterBinding(t.Context(), api.RegisterProject{Name: "unbound-empty"})
		testassert.NoErr(t, err)
		repo := filepath.Join(home, "works", "unbound-empty")
		testkit.InitGitRepo(t, testkit.WithDir(repo), testkit.WithInitialCommit())
		writeV1Board(t, repo)
		dec, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repo})
		testassert.NoErr(t, err)
		testassert.Eq(t, dec.Status, AutoImportNeeded)
		testassert.Eq(t, dec.Plan.ProjectName, "unbound-empty")
	})

	t.Run("unbound same-name project with matching card ID is reused", func(t *testing.T) {
		repo := filepath.Join(home, "works", "unbound-matching")
		testkit.InitGitRepo(t, testkit.WithDir(repo), testkit.WithInitialCommit())
		bdir := makeEmptyV1BoardDirs(t, repo)
		writeV1Card(t, bdir, "todo", "20261225-shared-card-task", "Shared card.")
		_, err := store.ImportContext(t.Context(), "unbound-matching", "", bdir)
		testassert.NoErr(t, err)
		dec, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repo})
		testassert.NoErr(t, err)
		testassert.Eq(t, dec.Status, AutoImportNeeded)
		testassert.Eq(t, dec.Plan.ProjectName, "unbound-matching")
	})

	t.Run("unbound same-name project with unrelated tasks is treated as occupied", func(t *testing.T) {
		otherBoard := filepath.Join(t.TempDir(), "other-board")
		bdirOther := makeEmptyV1BoardDirs(t, otherBoard)
		writeV1Card(t, bdirOther, "todo", "20261225-unrelated-card-task", "Unrelated.")
		_, err := store.ImportContext(t.Context(), "unbound-foreign", "", bdirOther)
		testassert.NoErr(t, err)

		repo := filepath.Join(home, "works", "unbound-foreign")
		testkit.InitGitRepo(t, testkit.WithDir(repo), testkit.WithInitialCommit())
		bdir := makeEmptyV1BoardDirs(t, repo)
		writeV1Card(t, bdir, "todo", "20261225-my-own-card-task", "Mine.")
		dec, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repo})
		testassert.NoErr(t, err)
		testassert.Eq(t, dec.Status, AutoImportNeeded)
		testassert.Eq(t, dec.Plan.ProjectName, "unbound-foreign-2")
	})
}

func TestInspectAutoBindingModesAndTentativeName(t *testing.T) {
	home, cfgPath, _ := isolateMigrateEnv(t)
	store, deadSrv := startTestServer(t, filepath.Join(home, ".local", "share", "kander-server"))
	deadURL := deadSrv.URL
	deadSrv.Close()
	_ = store
	writeTestScopeConfig(t, cfgPath, deadURL, "")

	noOriginNoActive := filepath.Join(home, "works", "local-plain")
	testkit.InitGitRepo(t, testkit.WithDir(noOriginNoActive), testkit.WithInitialCommit())
	writeV1Board(t, noOriginNoActive)
	dec1, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: noOriginNoActive})
	testassert.NoErr(t, err)
	testassert.Eq(t, dec1.Status, AutoImportNeeded)
	testassert.Eq(t, dec1.Plan.Binding, "local")
	testassert.True(t, dec1.Plan.ProjectNameTentative)
	testassert.True(t, dec1.Plan.WillStartLocalServer)

	noOriginWithActive := filepath.Join(home, "works", "local-active")
	testkit.InitGitRepo(t, testkit.WithDir(noOriginWithActive), testkit.WithInitialCommit())
	bdirActive := makeEmptyV1BoardDirs(t, noOriginWithActive)
	writeV1Card(t, bdirActive, "working", "20261225-local-active-task", "Active.")
	dec2, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: noOriginWithActive})
	testassert.NoErr(t, err)
	testassert.Eq(t, dec2.Status, AutoImportNeeded)
	testassert.Eq(t, dec2.Plan.Binding, "deferred")
	testassert.True(t, dec2.Plan.BindingDeferred)

	unsafeNoActive := filepath.Join(home, "works", "unsafe-clean")
	initGitRepoWithOrigin(t, unsafeNoActive, "https://user:secret@github.com/acme/unsafe.git")
	writeV1Board(t, unsafeNoActive)
	dec3, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: unsafeNoActive})
	testassert.NoErr(t, err)
	testassert.Eq(t, dec3.Status, AutoImportNeeded)
	testassert.Eq(t, dec3.Plan.Binding, "local")
	testassert.True(t, dec3.Plan.ExplicitLocal)

	unsafeWithActive := filepath.Join(home, "works", "unsafe-active")
	initGitRepoWithOrigin(t, unsafeWithActive, "https://user:secret@github.com/acme/unsafe-active.git")
	bdirUnsafe := makeEmptyV1BoardDirs(t, unsafeWithActive)
	writeV1Card(t, bdirUnsafe, "review", "20261225-unsafe-review-task", "In review.")
	homeBefore := snapshotDirTree(t, home)
	dec4, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: unsafeWithActive})
	testassert.NoErr(t, err)
	testassert.Eq(t, dec4.Status, AutoImportBlocked)
	testassert.True(t, strings.Contains(dec4.SuggestedCommand, "kander migrate --from"))
	testassert.True(t, dec4.Reason != "")
	testassert.DeepEq(t, snapshotDirTree(t, home), homeBefore, "blocked InspectAuto must not write anything")

	multiURLActive := filepath.Join(home, "works", "multi-url-active")
	initGitRepoWithOrigin(t, multiURLActive, "https://github.com/acme/one.git")
	testkit.RunGit(t, multiURLActive, "remote", "set-url", "--add", "origin", "https://github.com/acme/two.git")
	bdirMulti := makeEmptyV1BoardDirs(t, multiURLActive)
	writeV1Card(t, bdirMulti, "working", "20261225-multi-url-task", "Active.")
	dec5, err := InspectAuto(t.Context(), AutoInspectOptions{
		Dir:                     multiURLActive,
		DetectV1:                func(string) install.V1Detection { return install.V1Detection{} },
		ServiceManagerAvailable: func(context.Context) error { return errors.New("none") },
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, dec5.Status, AutoImportBlocked)
	testassert.True(t, slices.Contains([]AutoStatus{AutoImportBlocked}, dec5.Status))
}

func TestInspectAutoRespectsGlobalConfigProjectBinding(t *testing.T) {
	home, cfgPath, _ := isolateMigrateEnv(t)
	_, httpSrv := startTestServer(t, filepath.Join(home, ".local", "share", "kander-server"))
	writeTestScopeConfig(t, cfgPath, httpSrv.URL, "")
	cli, err := client.New(httpSrv.URL, "test-global-bind")
	testassert.NoErr(t, err)
	proj, err := cli.Register(t.Context(), "global-bound", "")
	testassert.NoErr(t, err)

	repo := filepath.Join(home, "works", "global-repo")
	bdir := makeEmptyV1BoardDirs(t, repo)
	task, err := cli.Project(proj.ID).NewTask(t.Context(), "", api.NewTask{
		Type:     "feature",
		Slug:     "global-card",
		Title:    "Already on server",
		Language: "en",
	})
	testassert.NoErr(t, err)
	writeV1Card(t, bdir, "backlog", task.TaskID, "Already on server.")

	raw := testkit.ReadJSON[map[string]any](t, cfgPath)
	raw["project"] = map[string]any{"name": "global-bound"}
	testkit.WriteConfig(t, cfgPath, raw)

	dec, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repo})
	testassert.NoErr(t, err)
	testassert.Eq(t, dec.Status, AutoImportAlreadyImported)
	testassert.True(t, dec.AlreadyImportedByCardID)
	testassert.Eq(t, dec.ProjectName, "global-bound")
}
