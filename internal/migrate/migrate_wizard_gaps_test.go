package migrate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/svcinstall"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "server" && os.Args[2] == "start" {
		os.Exit(runTestHelperServer(os.Args[3:]))
	}
	os.Exit(m.Run())
}

func runTestHelperServer(args []string) int {
	fs := flag.NewFlagSet("server-start", flag.ContinueOnError)
	var dataDir, listen string
	var ttl, renew time.Duration
	var foreground bool
	fs.StringVar(&dataDir, "data", "", "")
	fs.StringVar(&listen, "listen", api.DefaultListen, "")
	fs.DurationVar(&ttl, "ttl", api.DefaultTTL, "")
	fs.DurationVar(&renew, "renew", api.DefaultRenewInterval, "")
	fs.BoolVar(&foreground, "foreground", false, "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	err := server.RunForeground(context.Background(), server.Options{
		DataDir:       dataDir,
		TTL:           ttl,
		RenewInterval: renew,
		Version:       version.String(),
		Logger:        slog.New(slog.NewJSONHandler(io.Discard, nil)),
	}, listen)
	if err != nil {
		return 1
	}
	return 0
}

func writeV1GroupCard(t *testing.T, boardDir, state, taskID, groupID, goal string) {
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
		"- TASK_GROUP: " + groupID,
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

func TestWizardOutputsLegacyGroupImportNotice(t *testing.T) {
	t.Run("unfinished task groups printed on import", func(t *testing.T) {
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

		repo := filepath.Join(home, "works", "demo-group-proj")
		initGitRepoWithOrigin(t, repo, "https://github.com/example/demo-group-proj.git")
		boardDir := filepath.Join(repo, "kanban")
		writeV1Card(t, boardDir, "todo", "20261223-ordinary-task", "Ordinary card.")
		writeV1GroupCard(t, boardDir, "todo", "20261223-member-a-task", "20261223-demo-group", "Group member A.")
		writeV1GroupCard(t, boardDir, "working", "20261223-member-b-task", "20261223-demo-group", "Group member B.")

		ui := &fakeUI{
			t:       t,
			selects: []string{"origin", "skip"},
			inputs:  []string{"demo-group-proj"},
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
		wantNotice := config.LegacyGroupImportNotice("", "demo-group-proj", []string{"20261223-demo-group"})
		testassert.Contains(t, out.String(), wantNotice)
	})

	t.Run("unfinished task groups still printed when binding fails", func(t *testing.T) {
		home, cfgPath, _ := isolateMigrateEnv(t)
		baseCfg := config.DefaultConfig()
		baseCfg.WelcomeComplete = true
		rawCfg, err := json.Marshal(baseCfg)
		testassert.NoErr(t, err)
		testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

		repo := filepath.Join(home, "works", "bind-fail-group")
		writeV1Board(t, repo)

		ui := &fakeUI{
			t:       t,
			selects: []string{"skip"},
			inputs:  []string{"bind-fail-group"},
		}
		var out, errOut bytes.Buffer
		res, err := Run(t.Context(), RunOptions{
			UI:      ui,
			FromDir: repo,
			CWD:     repo,
			Out:     &out,
			Err:     &errOut,
			RunImport: func(_ context.Context, _ server.ImportOptions) (server.ImportOutcome, error) {
				return server.ImportOutcome{
					Result: api.ImportResult{
						Project: api.Project{Name: "bind-fail-group"},
						Tasks:   2,
						UnfinishedTaskGroups: []api.ImportUnfinishedTaskGroup{
							{GroupID: "20261223-bind-group", UnfinishedMembers: []string{"20261223-m1-task"}},
						},
					},
				}, nil
			},
			RunInit: func(_ context.Context, _ remote.InitOptions) (remote.InitOutcome, error) {
				return remote.InitOutcome{}, errors.New("simulated bind failure")
			},
			MarkGuided: func(time.Time) error { return nil },
		})
		testassert.NoErr(t, err)
		testassert.Len(t, res.Imported, 1)
		testassert.Err(t, res.Imported[0].Err)
		wantNotice := config.LegacyGroupImportNotice("", "bind-fail-group", []string{"20261223-bind-group"})
		testassert.Contains(t, out.String(), wantNotice)
	})

	t.Run("no notice when there are no unfinished task groups", func(t *testing.T) {
		home, cfgPath, _ := isolateMigrateEnv(t)
		baseCfg := config.DefaultConfig()
		baseCfg.WelcomeComplete = true
		rawCfg, err := json.Marshal(baseCfg)
		testassert.NoErr(t, err)
		testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

		repo := filepath.Join(home, "works", "ordinary-only")
		writeV1Board(t, repo)

		ui := &fakeUI{
			t:       t,
			selects: []string{"skip"},
			inputs:  []string{"ordinary-only"},
		}
		var out, errOut bytes.Buffer
		res, err := Run(t.Context(), RunOptions{
			UI:      ui,
			FromDir: repo,
			CWD:     repo,
			Out:     &out,
			Err:     &errOut,
			RunImport: func(_ context.Context, _ server.ImportOptions) (server.ImportOutcome, error) {
				return server.ImportOutcome{
					Result: api.ImportResult{
						Project: api.Project{Name: "ordinary-only"},
						Tasks:   1,
					},
				}, nil
			},
			RunInit: func(_ context.Context, opts remote.InitOptions) (remote.InitOutcome, error) {
				return remote.InitOutcome{ProjectName: opts.ProjectName, ServerURL: "http://127.0.0.1:7878", Binding: "local"}, nil
			},
			MarkGuided: func(time.Time) error { return nil },
		})
		testassert.NoErr(t, err)
		testassert.Len(t, res.Imported, 1)
		testassert.NoErr(t, res.Imported[0].Err)
		testassert.NotContains(t, out.String(), config.LegacyGroupConversionGuideRelPath)
	})
}

func TestWizardStartsLocalServerWithChosenListenAddress(t *testing.T) {
	home, cfgPath, _ := isolateMigrateEnv(t)

	probe, err := net.Listen("tcp", "127.0.0.1:0")
	testassert.NoErr(t, err)
	addr := probe.Addr().String()
	_, port, err := net.SplitHostPort(addr)
	testassert.NoErr(t, err)
	testassert.NoErr(t, probe.Close())

	chosenListen := "[::]:" + port
	targetURL := "http://" + addr

	baseCfg := config.DefaultConfig()
	baseCfg.WelcomeComplete = true
	baseCfg.Server.URL = targetURL
	rawCfg, err := json.Marshal(baseCfg)
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

	repo := filepath.Join(home, "works", "autostart-proj")
	initGitRepoWithOrigin(t, repo, "https://github.com/example/autostart-proj.git")
	writeV1Card(t, filepath.Join(repo, "kanban"), "todo", "20261223-autostart-task", "Imported after local server start.")

	serverDataDir := filepath.Join(home, ".local", "share", "kander-server")
	var gotStartOpts servicectl.StartOptions
	startCalls := 0
	var httpSrv *http.Server

	ui := &fakeUI{
		t:       t,
		selects: []string{"origin", "skip"},
		inputs:  []string{"autostart-proj"},
	}
	var out, errOut bytes.Buffer
	res, err := Run(t.Context(), RunOptions{
		UI:                ui,
		FromDir:           repo,
		CWD:               repo,
		LocalServerListen: chosenListen,
		Out:               &out,
		Err:               &errOut,
		StartLocalServer: func(_ context.Context, opts servicectl.StartOptions) (api.ServerInfo, error) {
			startCalls++
			gotStartOpts = opts
			store, openErr := server.Open(server.Options{
				DataDir: serverDataDir,
				Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
			})
			if openErr != nil {
				return api.ServerInfo{}, openErr
			}
			t.Cleanup(func() { _ = store.Close() })
			ln, listenErr := net.Listen("tcp", addr)
			if listenErr != nil {
				return api.ServerInfo{}, listenErr
			}
			httpSrv = &http.Server{Handler: store.Handler()}
			t.Cleanup(func() { _ = httpSrv.Close() })
			go func() { _ = httpSrv.Serve(ln) }()
			return api.ServerInfo{
				URL:     targetURL,
				Listen:  opts.Listen,
				DataDir: serverDataDir,
			}, nil
		},
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.Len(t, res.Imported, 1)
	testassert.NoErr(t, res.Imported[0].Err, "out=%s err=%s", out.String(), errOut.String())
	testassert.Eq(t, startCalls, 1)
	testassert.Eq(t, gotStartOpts.Listen, chosenListen)
	testassert.Eq(t, gotStartOpts.TTL, api.DefaultTTL)
	testassert.Eq(t, gotStartOpts.Renew, api.DefaultRenewInterval)
	testassert.False(t, gotStartOpts.ExplicitListen)
	testassert.False(t, gotStartOpts.ExplicitData)
	testassert.Eq(t, res.Imported[0].Binding, "origin")
	testassert.Eq(t, boundProjectName(repo), "autostart-proj")

	cli, err := client.New(targetURL, "check-autostart")
	testassert.NoErr(t, err)
	proj, err := cli.ProjectByName(t.Context(), "autostart-proj")
	testassert.NoErr(t, err)
	tasks, err := cli.Project(proj.ID).List(t.Context(), "todo")
	testassert.NoErr(t, err)
	testassert.Len(t, tasks.Tasks, 1)
	testassert.Eq(t, tasks.Tasks[0].TaskID, "20261223-autostart-task")
}

func TestWizardLocalServerStartFailureReportsReasonAndContinues(t *testing.T) {
	home, cfgPath, _ := isolateMigrateEnv(t)

	liveDataDir := filepath.Join(t.TempDir(), "live-data")
	liveStore, err := server.Open(server.Options{
		DataDir: liveDataDir,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = liveStore.Close() })
	liveHTTP := httptest.NewServer(liveStore.Handler())
	t.Cleanup(liveHTTP.Close)

	deadProbe, err := net.Listen("tcp", "127.0.0.1:0")
	testassert.NoErr(t, err)
	deadAddr := deadProbe.Addr().String()
	testassert.NoErr(t, deadProbe.Close())

	baseCfg := config.DefaultConfig()
	baseCfg.WelcomeComplete = true
	baseCfg.Server.URL = "http://" + deadAddr
	rawCfg, err := json.Marshal(baseCfg)
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

	ws := filepath.Join(home, "ws")
	repoFail := filepath.Join(ws, "alpha-fail")
	repoLive := filepath.Join(ws, "beta-live")
	initGitRepoWithOrigin(t, repoFail, "")
	initGitRepoWithOrigin(t, repoLive, "")
	writeV1Card(t, filepath.Join(repoFail, "kanban"), "todo", "20261223-fail-task", "Should fail cleanly.")
	testkit.WriteFile(t, filepath.Join(repoLive, config.OverlayFilename), `{"server":{"url":"`+liveHTTP.URL+`"}}`)
	writeV1Card(t, filepath.Join(repoLive, "kanban"), "todo", "20261223-live-task", "Should still succeed.")

	startCalls := 0
	ui := &fakeUI{
		t:            t,
		multiSelects: [][]string{{repoFail, repoLive}},
		selects:      []string{"skip", "skip"},
		inputs:       []string{"alpha-fail", "beta-live"},
	}
	var out, errOut bytes.Buffer
	res, err := Run(t.Context(), RunOptions{
		UI:      ui,
		ScanDir: ws,
		Out:     &out,
		Err:     &errOut,
		StartLocalServer: func(_ context.Context, _ servicectl.StartOptions) (api.ServerInfo, error) {
			startCalls++
			return api.ServerInfo{}, errors.New("bind: address already in use")
		},
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.Len(t, res.Imported, 2)
	testassert.Eq(t, startCalls, 1)
	testassert.Err(t, res.Imported[0].Err)
	testassert.NoErr(t, res.Imported[1].Err, "second project must not be blocked: out=%s err=%s", out.String(), errOut.String())
	testassert.Contains(t, errOut.String(), "bind: address already in use")
	testassert.Contains(t, errOut.String(), "kander migrate --from "+shellQuote(repoFail))
}

func TestWizardDoesNotStartLocalServerForRemoteOrNoServerPolicy(t *testing.T) {
	t.Run("remote server target", func(t *testing.T) {
		home, cfgPath, _ := isolateMigrateEnv(t)
		baseCfg := config.DefaultConfig()
		baseCfg.WelcomeComplete = true
		baseCfg.Server.URL = "http://192.0.2.10:7878"
		rawCfg, err := json.Marshal(baseCfg)
		testassert.NoErr(t, err)
		testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

		repo := filepath.Join(home, "works", "remote-proj")
		writeV1Board(t, repo)

		startCalls := 0
		ui := &fakeUI{
			t:       t,
			selects: []string{"skip"},
			inputs:  []string{"remote-proj"},
		}
		res, err := Run(t.Context(), RunOptions{
			UI:      ui,
			FromDir: repo,
			Out:     io.Discard,
			Err:     io.Discard,
			StartLocalServer: func(_ context.Context, _ servicectl.StartOptions) (api.ServerInfo, error) {
				startCalls++
				return api.ServerInfo{}, nil
			},
			RunImport: func(_ context.Context, _ server.ImportOptions) (server.ImportOutcome, error) {
				return server.ImportOutcome{Result: api.ImportResult{Tasks: 1}}, nil
			},
			RunInit: func(_ context.Context, opts remote.InitOptions) (remote.InitOutcome, error) {
				return remote.InitOutcome{ProjectName: opts.ProjectName, ServerURL: "http://192.0.2.10:7878", Binding: "local"}, nil
			},
			MarkGuided: func(time.Time) error { return nil },
		})
		testassert.NoErr(t, err)
		testassert.Len(t, res.Imported, 1)
		testassert.NoErr(t, res.Imported[0].Err)
		testassert.Eq(t, startCalls, 0, "remote server target must never start local server")
	})

	t.Run("host install policy NoServer", func(t *testing.T) {
		home, cfgPath, _ := isolateMigrateEnv(t)
		install.RestoreHostInstallPolicyForTest(t)
		install.SetHostInstallPolicy(install.HostInstallPolicy{NoServer: true})

		deadProbe, err := net.Listen("tcp", "127.0.0.1:0")
		testassert.NoErr(t, err)
		deadAddr := deadProbe.Addr().String()
		testassert.NoErr(t, deadProbe.Close())

		baseCfg := config.DefaultConfig()
		baseCfg.WelcomeComplete = true
		baseCfg.Server.URL = "http://" + deadAddr
		rawCfg, err := json.Marshal(baseCfg)
		testassert.NoErr(t, err)
		testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

		repo := filepath.Join(home, "works", "noserver-proj")
		writeV1Board(t, repo)

		startCalls := 0
		ui := &fakeUI{
			t:       t,
			selects: []string{"skip"},
			inputs:  []string{"noserver-proj"},
		}
		var errOut bytes.Buffer
		res, err := Run(t.Context(), RunOptions{
			UI:                ui,
			FromDir:           repo,
			LocalServerListen: deadAddr,
			Out:               io.Discard,
			Err:               &errOut,
			StartLocalServer: func(_ context.Context, _ servicectl.StartOptions) (api.ServerInfo, error) {
				startCalls++
				return api.ServerInfo{}, nil
			},
			MarkGuided: func(time.Time) error { return nil },
		})
		testassert.NoErr(t, err)
		testassert.Len(t, res.Imported, 1)
		testassert.Err(t, res.Imported[0].Err)
		testassert.Eq(t, startCalls, 0, "HostInstallPolicy.NoServer must forbid starting local server")
		testassert.Contains(t, errOut.String(), "kander migrate --from")
	})
}

func TestWizardStartsRealLocalServerWithStaleUnitAndUnavailableSystemd(t *testing.T) {
	home, cfgPath, clientHome := isolateMigrateEnv(t)

	probe, err := net.Listen("tcp", "127.0.0.1:0")
	testassert.NoErr(t, err)
	addr := probe.Addr().String()
	testassert.NoErr(t, probe.Close())
	targetURL := "http://" + addr

	baseCfg := config.DefaultConfig()
	baseCfg.WelcomeComplete = true
	baseCfg.Server.URL = targetURL
	rawCfg, err := json.Marshal(baseCfg)
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

	unitDir := filepath.Join(home, ".config", "systemd", "user")
	setupMode := true
	var systemctlCalls []string
	svcinstall.UseForTest(t, svcinstall.TestPlatform{
		GOOS: "linux",
		Dir:  unitDir,
		User: "tester",
		Run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			joined := strings.Join(args, " ")
			if setupMode {
				return nil, nil
			}
			systemctlCalls = append(systemctlCalls, joined)
			return []byte("Failed to connect to bus: No medium found"), errors.New("exit status 1")
		},
	})

	serverDataDir := filepath.Join(home, ".local", "share", "kander-server")
	exe, err := os.Executable()
	testassert.NoErr(t, err)
	prepared, err := svcinstall.Prepare(t.Context(), svcinstall.Spec{
		Kind:       svcinstall.KindServer,
		Executable: exe,
		Args:       servicectl.ServerStartArguments(serverDataDir, servicectl.StartOptions{Listen: addr, TTL: api.DefaultTTL, Renew: api.DefaultRenewInterval}),
		WorkDir:    serverDataDir,
		LogPath:    filepath.Join(serverDataDir, "server.log"),
		ClientHome: clientHome,
	})
	testassert.NoErr(t, err)
	testassert.NoErr(t, prepared.Write(t.Context()))
	setupMode = false

	_, foundManaged, merr := svcinstall.ManagedFor(t.Context(), svcinstall.KindServer)
	testassert.NoErr(t, merr)
	testassert.True(t, foundManaged, "stale Kander unit must match isolated client home")
	testassert.Err(t, svcinstall.Available(t.Context()), "systemd user instance must report unavailable")

	repo := filepath.Join(home, "works", "stale-unit-proj")
	initGitRepoWithOrigin(t, repo, "https://github.com/example/stale-unit-proj.git")
	writeV1Card(t, filepath.Join(repo, "kanban"), "todo", "20261223-real-start-task", "Imported after direct local start.")

	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = servicectl.Controller{Unmanaged: true}.Stop(stopCtx, targetURL)
	})

	ui := &fakeUI{
		t:       t,
		selects: []string{"origin", "skip"},
		inputs:  []string{"stale-unit-proj"},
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
	testassert.Eq(t, res.Imported[0].Binding, "origin")
	testassert.Eq(t, boundProjectName(repo), "stale-unit-proj")

	for _, call := range systemctlCalls {
		testassert.NotContains(t, call, "start ", "must not invoke unavailable systemctl start: %v", systemctlCalls)
	}

	cli, err := client.New(targetURL, "check-real-start")
	testassert.NoErr(t, err)
	proj, err := cli.ProjectByName(t.Context(), "stale-unit-proj")
	testassert.NoErr(t, err)
	tasks, err := cli.Project(proj.ID).List(t.Context(), "todo")
	testassert.NoErr(t, err)
	testassert.Len(t, tasks.Tasks, 1)
	testassert.Eq(t, tasks.Tasks[0].TaskID, "20261223-real-start-task")
}
