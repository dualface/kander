package migrate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/servicecmd"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/svcinstall"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
)

func captureProcessStdIO(t *testing.T, fn func()) (stdoutText, stderrText string) {
	t.Helper()
	origOut, origErr := os.Stdout, os.Stderr
	outR, outW, err := os.Pipe()
	testassert.NoErr(t, err)
	errR, errW, err := os.Pipe()
	testassert.NoErr(t, err)
	os.Stdout, os.Stderr = outW, errW
	defer func() {
		os.Stdout, os.Stderr = origOut, origErr
	}()
	var outBuf, errBuf bytes.Buffer
	outDone := make(chan struct{})
	errDone := make(chan struct{})
	go func() {
		_, _ = io.Copy(&outBuf, outR)
		close(outDone)
	}()
	go func() {
		_, _ = io.Copy(&errBuf, errR)
		close(errDone)
	}()
	fn()
	_ = outW.Close()
	_ = errW.Close()
	<-outDone
	<-errDone
	_ = outR.Close()
	_ = errR.Close()
	return outBuf.String(), errBuf.String()
}

func TestRunAutoEndToEndRealServerWithWorkingCardAndBranchModes(t *testing.T) {
	home, cfgPath, clientHome := isolateMigrateEnv(t)
	_, httpSrv := startTestServer(t, filepath.Join(home, ".local", "share", "kander-server"))

	v1Raw := map[string]any{
		"language":      "en",
		"install_rules": true,
		"git":           map[string]any{"branch_mode": "main-only"},
		"server":        map[string]any{"url": httpSrv.URL},
	}
	rawBytes, err := json.Marshal(v1Raw)
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, string(rawBytes)+"\n")

	repo := filepath.Join(home, "works", "e2e-app")
	initGitRepoWithOrigin(t, repo, "https://github.com/acme/e2e-app.git")
	boardDir := makeEmptyV1BoardDirs(t, repo)
	writeV1Card(t, boardDir, "todo", "20261225-e2e-todo-task", "Todo task.")
	writeV1Card(t, boardDir, "working", "20261225-e2e-working-task", "Working task.")
	boardBefore := snapshotDirTree(t, boardDir)

	restoreSvc := menu.UseServiceHooksForTest(
		func(context.Context) error { return errors.New("no service manager") },
		func(context.Context, svcinstall.Kind) (svcinstall.Installed, bool, error) {
			return svcinstall.Installed{}, false, nil
		},
		func(context.Context, svcinstall.Kind, servicecmd.ServerOptions) (servicecmd.InstallResult, error) {
			return servicecmd.InstallResult{}, nil
		},
	)
	t.Cleanup(restoreSvc)

	dec1, err := InspectAuto(t.Context(), AutoInspectOptions{
		Dir: repo,
		DetectV1: func(string) install.V1Detection {
			return install.V1Detection{Detected: true, HasScopeConfig: true}
		},
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, dec1.Status, AutoImportNeeded)
	testassert.True(t, dec1.Plan.WillRunInstallSteps)
	testassert.False(t, dec1.Plan.WillRegisterServices)

	var progressSteps []string
	var remarks []string
	var res AutoResult
	var runErr error
	stdoutText, stderrText := captureProcessStdIO(t, func() {
		res, runErr = RunAuto(t.Context(), *dec1.Plan, AutoRunOptions{
			OnProgress: func(p AutoProgress) {
				progressSteps = append(progressSteps, p.Step)
			},
			OnRemark: func(code, text string) {
				remarks = append(remarks, code+":"+text)
			},
			DetectV1: func(string) install.V1Detection {
				return install.V1Detection{Detected: true, HasScopeConfig: true}
			},
		})
	})
	testassert.NoErr(t, runErr)
	testassert.Eq(t, stdoutText, "", "RunAuto must not write to stdout")
	testassert.Eq(t, stderrText, "", "RunAuto must not write to stderr")
	testassert.True(t, len(progressSteps) > 0)

	testassert.Eq(t, res.Tasks, 2)
	testassert.Eq(t, res.ProjectName, "e2e-app")
	testassert.Eq(t, res.ServerURL, httpSrv.URL)
	testassert.Eq(t, res.Binding, "origin")
	testassert.True(t, res.ConfigBackupPath != "", "config backup path must be returned after v1 config repair")
	testassert.True(t, len(res.RulesWritten) > 0, "rules files written must be returned")
	testassert.Eq(t, res.StartBranch, "main")
	testassert.Len(t, res.TakeoverCommands, 1)
	testassert.Contains(t, res.TakeoverCommands[0], "--base <SHA>")
	testassert.Contains(t, res.TakeoverCommands[0], "20261225-e2e-working-task")
	testassert.True(t, res.PolicyWritten)

	testassert.DeepEq(t, snapshotDirTree(t, boardDir), boardBefore, "source kanban/ must remain untouched")

	hostRec, err := remote.ReadHostRecord(clientHome)
	testassert.NoErr(t, err)
	entry, ok := hostRec.V1ImportOf(boardDir)
	testassert.True(t, ok)
	testassert.Eq(t, entry.Status, remote.V1ImportStatusImported)
	testassert.Eq(t, entry.Project, "e2e-app")
	testassert.True(t, hostRec.V1MigrationGuidedAt != "")
	testassert.False(t, hostRec.V1MigrationPending)

	dec2, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repo})
	testassert.NoErr(t, err)
	testassert.Eq(t, dec2.Status, AutoImportAlreadyImported)

	cli, err := client.New(httpSrv.URL, "verify-policy")
	testassert.NoErr(t, err)
	projInfo, err := cli.ProjectByName(t.Context(), "e2e-app")
	testassert.NoErr(t, err)
	testassert.True(t, projInfo.Policy != nil && projInfo.Policy.Revision == 1)

	repo2 := filepath.Join(home, "works", "e2e-existing-policy")
	initGitRepoWithOrigin(t, repo2, "https://github.com/acme/e2e-existing-policy.git")
	bdir2 := writeV1Board(t, repo2)
	existingInfo, err := cli.RegisterBinding(t.Context(), api.RegisterProject{
		Name:   "e2e-existing-policy",
		Remote: "https://github.com/acme/e2e-existing-policy.git",
	})
	testassert.NoErr(t, err)
	vals := config.LocalPolicyValues(config.DefaultConfig())
	vals.Git.BranchMode = config.GitBranchModeMainDevelop
	rawPolicy, err := json.Marshal(vals)
	testassert.NoErr(t, err)
	_, err = cli.Project(existingInfo.ID).PutPolicy(t.Context(), "k-pol", api.PolicyWrite{
		ExpectedRevision: 0,
		Values:           rawPolicy,
	})
	testassert.NoErr(t, err)

	decP, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repo2})
	testassert.NoErr(t, err)
	resP, err := RunAuto(t.Context(), *decP.Plan, AutoRunOptions{})
	testassert.NoErr(t, err)
	testassert.False(t, resP.PolicyWritten, "existing server project policy must not be overwritten")
	testassert.Eq(t, resP.StartBranch, "develop")
	_ = bdir2
}

func TestRunAutoPortBusyFallbackAndRefusal(t *testing.T) {
	t.Run("fresh v1 host reassigns busy default port before install steps", func(t *testing.T) {
		home, cfgPath, _ := isolateMigrateEnv(t)
		busyLn, err := net.Listen("tcp", "127.0.0.1:0")
		testassert.NoErr(t, err)
		t.Cleanup(func() { _ = busyLn.Close() })
		busyAddr := busyLn.Addr().String()
		busyURL := "http://" + busyAddr

		oldDefault := config.DefaultServerURL
		config.DefaultServerURL = busyURL
		t.Cleanup(func() { config.DefaultServerURL = oldDefault })

		testkit.WriteFile(t, cfgPath, `{"language":"cn","install_rules":true}`+"\n")
		repo := filepath.Join(home, "works", "port-fresh")
		initGitRepoWithOrigin(t, repo, "https://github.com/acme/port-fresh.git")
		writeV1Board(t, repo)

		var gotInstallOpts menu.SetupOptions
		var gotStartOpts servicectl.StartOptions
		var gotImportTarget string
		var gotInitURL string

		dec, err := InspectAuto(t.Context(), AutoInspectOptions{
			Dir:                     repo,
			DetectV1:                func(string) install.V1Detection { return install.V1Detection{Detected: true} },
			ServiceManagerAvailable: func(context.Context) error { return nil },
			HasManagedV2Service:     func(context.Context) bool { return false },
		})
		testassert.NoErr(t, err)
		testassert.Eq(t, dec.Status, AutoImportNeeded)

		res, err := RunAuto(t.Context(), *dec.Plan, AutoRunOptions{
			DetectV1:            func(string) install.V1Detection { return install.V1Detection{Detected: true} },
			HasManagedV2Service: func(context.Context) bool { return false },
			RunInstallSteps: func(opts menu.SetupOptions) (menu.SetupResult, []menu.ReportLine) {
				gotInstallOpts = opts
				_, _, _ = config.RepairWithBackupHook(func(c *config.Config) {
					c.Language = opts.Language
					c.Server.URL = opts.Server.URL
				}, opts.OnConfigBackup)
				return menu.SetupResult{Completed: true}, nil
			},
			StartLocalServer: func(_ context.Context, opts servicectl.StartOptions) (api.ServerInfo, error) {
				gotStartOpts = opts
				return api.ServerInfo{DataDir: filepath.Join(home, "srv-data"), Listen: opts.Listen}, nil
			},
			RunImport: func(_ context.Context, opts server.ImportOptions) (server.ImportOutcome, error) {
				gotImportTarget = opts.Target
				return server.ImportOutcome{Result: api.ImportResult{Tasks: 1}}, nil
			},
			RunInit: func(_ context.Context, opts remote.InitOptions) (remote.InitOutcome, error) {
				scopeCfg, _ := config.LoadScope(true)
				gotInitURL = config.ServerURL(scopeCfg)
				return remote.InitOutcome{
					ProjectName: opts.ProjectName,
					ProjectID:   "p-port",
					ServerURL:   gotInitURL,
					Binding:     "origin",
				}, nil
			},
		})
		testassert.NoErr(t, err)
		testassert.NotEq(t, gotInstallOpts.Server.Listen, busyAddr)
		testassert.True(t, gotInstallOpts.Server.Listen != "")
		testassert.Eq(t, gotInstallOpts.Language, "cn")
		expectedURL := install.LocalServerURL(gotInstallOpts.Server.Listen)
		testassert.Eq(t, gotInstallOpts.Server.URL, expectedURL)
		testassert.Eq(t, gotStartOpts.Listen, gotInstallOpts.Server.Listen)
		testassert.Eq(t, gotImportTarget, expectedURL)
		testassert.Eq(t, gotInitURL, expectedURL)
		testassert.Eq(t, res.ServerURL, expectedURL)
	})

	t.Run("installed v2 host refuses to change busy port", func(t *testing.T) {
		home, _, clientHome := isolateMigrateEnv(t)
		busyLn, err := net.Listen("tcp", "127.0.0.1:0")
		testassert.NoErr(t, err)
		t.Cleanup(func() { _ = busyLn.Close() })
		busyURL := "http://" + busyLn.Addr().String()

		oldDefault := config.DefaultServerURL
		config.DefaultServerURL = busyURL
		t.Cleanup(func() { config.DefaultServerURL = oldDefault })

		testassert.NoErr(t, remote.UpdateHostRecord(clientHome, func(r *remote.HostRecord) error {
			r.InstalledVersion = version.String()
			return nil
		}))
		repo := filepath.Join(home, "works", "port-installed")
		testkit.InitGitRepo(t, testkit.WithDir(repo), testkit.WithInitialCommit())
		boardDir := writeV1Board(t, repo)

		dec, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repo})
		testassert.NoErr(t, err)
		_, runErr := RunAuto(t.Context(), *dec.Plan, AutoRunOptions{})
		var stepErr *AutoStepError
		testassert.True(t, errors.As(runErr, &stepErr), "expected AutoStepError, got %v", runErr)
		testassert.Eq(t, stepErr.Step, "port")
		testassert.True(t, stepErr.RetryCommand != "")

		hostRec, err := remote.ReadHostRecord(clientHome)
		testassert.NoErr(t, err)
		_, recorded := hostRec.V1ImportOf(boardDir)
		testassert.False(t, recorded, "failed RunAuto must not write import record")
	})

	t.Run("explicit non-default server.url refuses to change busy port", func(t *testing.T) {
		home, cfgPath, clientHome := isolateMigrateEnv(t)
		busyLn, err := net.Listen("tcp", "127.0.0.1:0")
		testassert.NoErr(t, err)
		t.Cleanup(func() { _ = busyLn.Close() })
		explicitURL := "http://" + busyLn.Addr().String()

		writeTestScopeConfig(t, cfgPath, explicitURL, "")
		repo := filepath.Join(home, "works", "port-explicit")
		testkit.InitGitRepo(t, testkit.WithDir(repo), testkit.WithInitialCommit())
		boardDir := writeV1Board(t, repo)

		dec, err := InspectAuto(t.Context(), AutoInspectOptions{
			Dir:                 repo,
			HasManagedV2Service: func(context.Context) bool { return false },
		})
		testassert.NoErr(t, err)
		_, runErr := RunAuto(t.Context(), *dec.Plan, AutoRunOptions{
			HasManagedV2Service: func(context.Context) bool { return false },
		})
		var stepErr *AutoStepError
		testassert.True(t, errors.As(runErr, &stepErr), "expected AutoStepError, got %v", runErr)
		testassert.Eq(t, stepErr.Step, "port")

		hostRec, err := remote.ReadHostRecord(clientHome)
		testassert.NoErr(t, err)
		_, recorded := hostRec.V1ImportOf(boardDir)
		testassert.False(t, recorded)
	})
}

func TestRunAutoPartialInstallFailurePendingVersionAndTentativeResolution(t *testing.T) {
	home, cfgPath, clientHome := isolateMigrateEnv(t)
	_, httpSrv := startTestServer(t, filepath.Join(home, ".local", "share", "kander-server"))
	writeTestScopeConfig(t, cfgPath, httpSrv.URL, "")

	testassert.NoErr(t, remote.UpdateHostRecord(clientHome, func(r *remote.HostRecord) error {
		r.V1MigrationPending = true
		r.InstalledVersion = "2.0.0-old"
		return nil
	}))

	cli, err := client.New(httpSrv.URL, "pre-occupy")
	testassert.NoErr(t, err)
	_, err = cli.RegisterBinding(t.Context(), api.RegisterProject{
		Name:   "collision-repo",
		Remote: "https://github.com/other/collision-repo.git",
	})
	testassert.NoErr(t, err)

	repo := filepath.Join(home, "works", "collision-repo")
	initGitRepoWithOrigin(t, repo, "https://github.com/acme/collision-repo.git")
	writeV1Board(t, repo)

	plan := AutoPlan{
		ProjectRoot:          repo,
		BoardDir:             filepath.Join(repo, "kanban"),
		TotalCards:           1,
		ProjectName:          "collision-repo",
		ProjectNameTentative: true,
		Binding:              "origin",
		GitRemote:            "https://github.com/acme/collision-repo.git",
		ServerURL:            httpSrv.URL,
	}

	installCalled := false
	res, err := RunAuto(t.Context(), plan, AutoRunOptions{
		RunInstallSteps: func(opts menu.SetupOptions) (menu.SetupResult, []menu.ReportLine) {
			installCalled = true
			return menu.SetupResult{
				Failures: []string{"service registration failed: permission denied"},
			}, []menu.ReportLine{{Level: menu.LevelError, Text: "service install error"}}
		},
	})
	testassert.NoErr(t, err)
	testassert.True(t, installCalled, "v1_migration_pending with old installed_version must run install steps")
	testassert.Eq(t, res.ProjectName, "acme-collision-repo", "tentative name must be re-resolved after server is available")
	testassert.Len(t, res.InstallFailures, 1)
	testassert.True(t, len(res.Warnings) >= 1)
}

func TestRunAutoDeferredLocalBindingAndInterruptionRecovery(t *testing.T) {
	home, cfgPath, clientHome := isolateMigrateEnv(t)
	_, httpSrv := startTestServer(t, filepath.Join(home, ".local", "share", "kander-server"))
	writeTestScopeConfig(t, cfgPath, httpSrv.URL, "")

	t.Run("no origin with active cards defers binding", func(t *testing.T) {
		repo := filepath.Join(home, "works", "no-origin-active")
		testkit.InitGitRepo(t, testkit.WithDir(repo), testkit.WithInitialCommit())
		bdir := makeEmptyV1BoardDirs(t, repo)
		writeV1Card(t, bdir, "working", "20261225-deferred-work-task", "Active local card.")

		dec, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repo})
		testassert.NoErr(t, err)
		testassert.Eq(t, dec.Status, AutoImportNeeded)
		testassert.True(t, dec.Plan.BindingDeferred)

		res, err := RunAuto(t.Context(), *dec.Plan, AutoRunOptions{})
		testassert.NoErr(t, err)
		testassert.Eq(t, res.Tasks, 1)
		testassert.True(t, res.BindingDeferred)
		testassert.Eq(t, res.Binding, "deferred")
		testassert.Len(t, res.TakeoverCommands, 1)
	})

	t.Run("interruption after import before init recovers without duplicates", func(t *testing.T) {
		repo := filepath.Join(home, "works", "interrupted-app")
		initGitRepoWithOrigin(t, repo, "https://github.com/acme/interrupted-app.git")
		bdir := makeEmptyV1BoardDirs(t, repo)
		writeV1Card(t, bdir, "todo", "20261225-interrupt-1-task", "Card 1.")
		writeV1Card(t, bdir, "done", "20261225-interrupt-2-task", "Card 2.")

		dec1, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repo})
		testassert.NoErr(t, err)
		testassert.Eq(t, dec1.Status, AutoImportNeeded)

		_, failErr := RunAuto(t.Context(), *dec1.Plan, AutoRunOptions{
			RunInit: func(context.Context, remote.InitOptions) (remote.InitOutcome, error) {
				return remote.InitOutcome{}, errors.New("simulated crash before binding")
			},
		})
		var stepErr *AutoStepError
		testassert.True(t, errors.As(failErr, &stepErr))
		testassert.Eq(t, stepErr.Step, "init")
		testassert.Contains(t, stepErr.RetryCommand, "kander init --project interrupted-app")

		hostRec, err := remote.ReadHostRecord(clientHome)
		testassert.NoErr(t, err)
		_, recorded := hostRec.V1ImportOf(bdir)
		testassert.False(t, recorded)

		dec2, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repo})
		testassert.NoErr(t, err)
		testassert.Eq(t, dec2.Status, AutoImportNeeded)
		testassert.Eq(t, dec2.Plan.ProjectName, "interrupted-app")

		res2, err := RunAuto(t.Context(), *dec2.Plan, AutoRunOptions{})
		testassert.NoErr(t, err)
		testassert.True(t, res2.Existing, "second import must reuse existing snapshot receipt")
		testassert.Eq(t, res2.Tasks, 2)

		cli, err := client.New(httpSrv.URL, "verify-dup")
		testassert.NoErr(t, err)
		info, err := cli.ProjectByName(t.Context(), "interrupted-app")
		testassert.NoErr(t, err)
		list, err := cli.Project(info.ID).List(t.Context(), "")
		testassert.NoErr(t, err)
		testassert.Len(t, list.Tasks, 2, "interrupted retry must not duplicate cards")
	})
}

func TestWizardCWDConfirmationHintsSymlinksAndServerImportRecordSeparation(t *testing.T) {
	home, cfgPath, clientHome := isolateMigrateEnv(t)
	_, httpSrv := startTestServer(t, filepath.Join(home, ".local", "share", "kander-server"))
	writeTestScopeConfig(t, cfgPath, httpSrv.URL, config.GitBranchModeMainDevelop)

	repo := filepath.Join(home, "works", "wizard-confirm-app")
	initGitRepoWithOrigin(t, repo, "https://github.com/acme/wizard-confirm-app.git")
	boardDir := writeV1Board(t, repo)

	uiSkip := &fakeUI{
		t:       t,
		selects: []string{"cwd", "skip", "done"},
	}
	resSkip, err := Run(t.Context(), RunOptions{
		UI:         uiSkip,
		FirstRun:   true,
		CWD:        repo,
		Out:        io.Discard,
		Err:        io.Discard,
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.Len(t, resSkip.Imported, 1)
	testassert.True(t, resSkip.Imported[0].Skipped)
	hostAfterSkip, err := remote.ReadHostRecord(clientHome)
	testassert.NoErr(t, err)
	_, recordedAfterSkip := hostAfterSkip.V1ImportOf(boardDir)
	testassert.False(t, recordedAfterSkip)

	var out bytes.Buffer
	uiImport := &fakeUI{
		t:       t,
		selects: []string{"cwd", "import", "done"},
	}
	resImport, err := Run(t.Context(), RunOptions{
		UI:         uiImport,
		FirstRun:   true,
		CWD:        repo,
		Out:        &out,
		Err:        io.Discard,
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.Len(t, resImport.Imported, 1)
	testassert.NoErr(t, resImport.Imported[0].Err)
	testassert.Eq(t, resImport.Imported[0].ProjectName, "wizard-confirm-app")
	testassert.True(t, resImport.BoundCWD)
	testassert.Contains(t, out.String(), "--base <SHA>")
	testassert.Contains(t, out.String(), "develop")

	hostAfterImport, err := remote.ReadHostRecord(clientHome)
	testassert.NoErr(t, err)
	rec, ok := hostAfterImport.V1ImportOf(boardDir)
	testassert.True(t, ok, "wizard import must write v1_imports record")
	testassert.Eq(t, rec.Status, remote.V1ImportStatusImported)

	if runtime.GOOS != "windows" {
		realTarget := filepath.Join(home, "works", "sym-scan-root")
		realProj := filepath.Join(realTarget, "sym-proj")
		initGitRepoWithOrigin(t, realProj, "https://github.com/acme/sym-proj.git")
		writeV1Board(t, realProj)
		symScan := filepath.Join(t.TempDir(), "link-scan-root")
		testassert.NoErr(t, os.Symlink(realTarget, symScan))

		cands, err := ScanParentDir(t.Context(), symScan)
		testassert.NoErr(t, err)
		testassert.Len(t, cands, 1)
		testassert.Eq(t, cands[0].Root, realProj)

		symProj := filepath.Join(t.TempDir(), "link-proj")
		testassert.NoErr(t, os.Symlink(realProj, symProj))
		candManual, okManual, err := InspectExplicitProjectDir(t.Context(), symProj)
		testassert.NoErr(t, err)
		testassert.True(t, okManual)
		testassert.Eq(t, candManual.Root, realProj)
	}

	rawRepo := filepath.Join(home, "works", "raw-server-import")
	testkit.InitGitRepo(t, testkit.WithDir(rawRepo), testkit.WithInitialCommit())
	rawBoard := writeV1Board(t, rawRepo)
	_, err = server.RunImport(t.Context(), server.ImportOptions{
		Target:  httpSrv.URL,
		Project: "raw-server-import",
		From:    rawBoard,
		Stderr:  io.Discard,
	})
	testassert.NoErr(t, err)
	hostAfterServerImport, err := remote.ReadHostRecord(clientHome)
	testassert.NoErr(t, err)
	_, recordedRaw := hostAfterServerImport.V1ImportOf(rawBoard)
	testassert.False(t, recordedRaw, "kander server import must not write v1_imports record")
}

func TestRunAutoTentativeNameFailClosedAndRetry(t *testing.T) {
	t.Run("connect failure stops before import and bind and retry completes", func(t *testing.T) {
		home, cfgPath, clientHome := isolateMigrateEnv(t)
		store, directSrv := startTestServer(t, filepath.Join(home, ".local", "share", "kander-server"))

		otherBoard := filepath.Join(t.TempDir(), "other-connect")
		bdirOther := makeEmptyV1BoardDirs(t, otherBoard)
		writeV1Card(t, bdirOther, "todo", "20261225-unrelated-connect-task", "Unrelated card.")
		_, err := store.ImportContext(t.Context(), "fail-connect", "", bdirOther)
		testassert.NoErr(t, err)

		var failVersion atomic.Bool
		failVersion.Store(true)
		proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if failVersion.Load() && r.URL.Path == "/api/v1/version" {
				http.Error(w, "version probe failed", http.StatusServiceUnavailable)
				return
			}
			store.Handler().ServeHTTP(w, r)
		}))
		t.Cleanup(proxySrv.Close)

		writeTestScopeConfig(t, cfgPath, proxySrv.URL, "")
		repo := filepath.Join(home, "works", "fail-connect")
		testkit.InitGitRepo(t, testkit.WithDir(repo), testkit.WithInitialCommit())
		boardDir := makeEmptyV1BoardDirs(t, repo)
		writeV1Card(t, boardDir, "todo", "20261225-local-connect-task", "Local card.")

		dec1, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repo})
		testassert.NoErr(t, err)
		testassert.Eq(t, dec1.Status, AutoImportNeeded)
		testassert.True(t, dec1.Plan.ProjectNameTentative)
		testassert.Eq(t, dec1.Plan.ProjectName, "fail-connect")

		_, runErr := RunAuto(t.Context(), *dec1.Plan, AutoRunOptions{})
		var stepErr *AutoStepError
		testassert.True(t, errors.As(runErr, &stepErr), "expected AutoStepError, got %v", runErr)
		testassert.Eq(t, stepErr.Step, "resolve")
		testassert.Contains(t, stepErr.Reason, proxySrv.URL)
		testassert.True(t, errors.Unwrap(stepErr) != nil)
		testassert.Contains(t, stepErr.Reason, errors.Unwrap(stepErr).Error())
		testassert.Eq(t, stepErr.RetryCommand, "kander migrate --from "+shellQuote(repo))

		_, overlayErr := os.Stat(filepath.Join(repo, ".kander-config.json"))
		testassert.True(t, os.IsNotExist(overlayErr), "failed resolve must not bind repository")

		directCli, err := client.New(directSrv.URL, "verify-connect-fail")
		testassert.NoErr(t, err)
		projList, err := directCli.Projects(t.Context())
		testassert.NoErr(t, err)
		testassert.Len(t, projList.Projects, 1)
		testassert.Eq(t, projList.Projects[0].Name, "fail-connect")
		origTasks, err := directCli.Project(projList.Projects[0].ID).List(t.Context(), "")
		testassert.NoErr(t, err)
		testassert.Len(t, origTasks.Tasks, 1)
		testassert.Eq(t, origTasks.Tasks[0].TaskID, "20261225-unrelated-connect-task")

		hostRec, err := remote.ReadHostRecord(clientHome)
		testassert.NoErr(t, err)
		_, recorded := hostRec.V1ImportOf(boardDir)
		testassert.False(t, recorded)
		testassert.Eq(t, hostRec.V1MigrationGuidedAt, "")

		failVersion.Store(false)
		dec2, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repo})
		testassert.NoErr(t, err)
		testassert.Eq(t, dec2.Status, AutoImportNeeded)
		testassert.Eq(t, dec2.Plan.ProjectName, "fail-connect-2")

		res, err := RunAuto(t.Context(), *dec2.Plan, AutoRunOptions{})
		testassert.NoErr(t, err)
		testassert.Eq(t, res.ProjectName, "fail-connect-2")
		testassert.Eq(t, res.Tasks, 1)

		origTasksAfter, err := directCli.Project(projList.Projects[0].ID).List(t.Context(), "")
		testassert.NoErr(t, err)
		testassert.Len(t, origTasksAfter.Tasks, 1)
		testassert.Eq(t, origTasksAfter.Tasks[0].TaskID, "20261225-unrelated-connect-task")
	})

	t.Run("query failure stops before import and bind and retry completes", func(t *testing.T) {
		home, cfgPath, clientHome := isolateMigrateEnv(t)
		store, directSrv := startTestServer(t, filepath.Join(home, ".local", "share", "kander-server"))

		otherBoard := filepath.Join(t.TempDir(), "other-query")
		bdirOther := makeEmptyV1BoardDirs(t, otherBoard)
		writeV1Card(t, bdirOther, "todo", "20261225-unrelated-query-task", "Unrelated card.")
		_, err := store.ImportContext(t.Context(), "fail-query", "", bdirOther)
		testassert.NoErr(t, err)

		var failVersion atomic.Bool
		var failQuery atomic.Bool
		failVersion.Store(true)
		proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if failVersion.Load() && r.URL.Path == "/api/v1/version" {
				http.Error(w, "version probe failed", http.StatusServiceUnavailable)
				return
			}
			if failQuery.Load() && strings.HasPrefix(r.URL.Path, "/api/v1/projects/") {
				http.Error(w, "project lookup failed", http.StatusInternalServerError)
				return
			}
			store.Handler().ServeHTTP(w, r)
		}))
		t.Cleanup(proxySrv.Close)

		writeTestScopeConfig(t, cfgPath, proxySrv.URL, "")
		repo := filepath.Join(home, "works", "fail-query")
		testkit.InitGitRepo(t, testkit.WithDir(repo), testkit.WithInitialCommit())
		boardDir := makeEmptyV1BoardDirs(t, repo)
		writeV1Card(t, boardDir, "todo", "20261225-local-query-task", "Local card.")

		dec1, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repo})
		testassert.NoErr(t, err)
		testassert.Eq(t, dec1.Status, AutoImportNeeded)
		testassert.True(t, dec1.Plan.ProjectNameTentative)

		failVersion.Store(false)
		failQuery.Store(true)

		_, runErr := RunAuto(t.Context(), *dec1.Plan, AutoRunOptions{})
		var stepErr *AutoStepError
		testassert.True(t, errors.As(runErr, &stepErr), "expected AutoStepError, got %v", runErr)
		testassert.Eq(t, stepErr.Step, "resolve")
		testassert.Contains(t, stepErr.Reason, proxySrv.URL)
		testassert.True(t, errors.Unwrap(stepErr) != nil)
		testassert.Contains(t, stepErr.Reason, errors.Unwrap(stepErr).Error())
		testassert.Eq(t, stepErr.RetryCommand, "kander migrate --from "+shellQuote(repo))

		_, overlayErr := os.Stat(filepath.Join(repo, ".kander-config.json"))
		testassert.True(t, os.IsNotExist(overlayErr), "failed query must not bind repository")

		directCli, err := client.New(directSrv.URL, "verify-query-fail")
		testassert.NoErr(t, err)
		projList, err := directCli.Projects(t.Context())
		testassert.NoErr(t, err)
		testassert.Len(t, projList.Projects, 1)
		testassert.Eq(t, projList.Projects[0].Name, "fail-query")
		origTasks, err := directCli.Project(projList.Projects[0].ID).List(t.Context(), "")
		testassert.NoErr(t, err)
		testassert.Len(t, origTasks.Tasks, 1)
		testassert.Eq(t, origTasks.Tasks[0].TaskID, "20261225-unrelated-query-task")

		hostRec, err := remote.ReadHostRecord(clientHome)
		testassert.NoErr(t, err)
		_, recorded := hostRec.V1ImportOf(boardDir)
		testassert.False(t, recorded)
		testassert.Eq(t, hostRec.V1MigrationGuidedAt, "")

		failQuery.Store(false)
		dec2, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repo})
		testassert.NoErr(t, err)
		testassert.Eq(t, dec2.Status, AutoImportNeeded)
		testassert.Eq(t, dec2.Plan.ProjectName, "fail-query-2")

		res, err := RunAuto(t.Context(), *dec2.Plan, AutoRunOptions{})
		testassert.NoErr(t, err)
		testassert.Eq(t, res.ProjectName, "fail-query-2")
		testassert.Eq(t, res.Tasks, 1)

		origTasksAfter, err := directCli.Project(projList.Projects[0].ID).List(t.Context(), "")
		testassert.NoErr(t, err)
		testassert.Len(t, origTasksAfter.Tasks, 1)
		testassert.Eq(t, origTasksAfter.Tasks[0].TaskID, "20261225-unrelated-query-task")
	})

	t.Run("tentative resolution avoids unbound same-name project with unrelated tasks", func(t *testing.T) {
		home, cfgPath, _ := isolateMigrateEnv(t)
		store, httpSrv := startTestServer(t, filepath.Join(home, ".local", "share", "kander-server"))
		writeTestScopeConfig(t, cfgPath, httpSrv.URL, "")

		otherBoard := filepath.Join(t.TempDir(), "other-unbound")
		bdirOther := makeEmptyV1BoardDirs(t, otherBoard)
		writeV1Card(t, bdirOther, "todo", "20261225-unrelated-unbound-task", "Unrelated card.")
		_, err := store.ImportContext(t.Context(), "same-unbound", "", bdirOther)
		testassert.NoErr(t, err)

		repo := filepath.Join(home, "works", "same-unbound")
		testkit.InitGitRepo(t, testkit.WithDir(repo), testkit.WithInitialCommit())
		boardDir := makeEmptyV1BoardDirs(t, repo)
		writeV1Card(t, boardDir, "todo", "20261225-my-unbound-task", "My card.")

		plan := AutoPlan{
			ProjectRoot:          repo,
			BoardDir:             boardDir,
			TotalCards:           1,
			CardIDs:              []string{"20261225-my-unbound-task"},
			ProjectName:          "same-unbound",
			ProjectNameTentative: true,
			Binding:              "local",
			ServerURL:            httpSrv.URL,
		}

		res, err := RunAuto(t.Context(), plan, AutoRunOptions{})
		testassert.NoErr(t, err)
		testassert.Eq(t, res.ProjectName, "same-unbound-2")
		testassert.Eq(t, res.Tasks, 1)

		cli, err := client.New(httpSrv.URL, "verify-unbound-resolve")
		testassert.NoErr(t, err)
		origProj, err := cli.ProjectByName(t.Context(), "same-unbound")
		testassert.NoErr(t, err)
		origTasks, err := cli.Project(origProj.ID).List(t.Context(), "")
		testassert.NoErr(t, err)
		testassert.Len(t, origTasks.Tasks, 1)
		testassert.Eq(t, origTasks.Tasks[0].TaskID, "20261225-unrelated-unbound-task")
	})
}
