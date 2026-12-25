package tui

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
)

func stubImportHooks(
	t *testing.T,
	inspect func(context.Context, menu.AutoImportInspectOptions) (menu.AutoImportDecision, error),
	run func(context.Context, menu.AutoImportPlan, menu.AutoImportRunOptions) (menu.AutoImportResult, error),
	record func(menu.AutoImportRecordOptions) error,
	detect func(string) install.V1Detection,
) {
	t.Helper()
	oldInspect, oldRun, oldRecord, oldDetect := inspectAutoImport, runAutoImport, recordAutoImport, detectV1Installation
	if inspect != nil {
		inspectAutoImport = inspect
	}
	if run != nil {
		runAutoImport = run
	}
	if record != nil {
		recordAutoImport = record
	}
	if detect != nil {
		detectV1Installation = detect
	}
	t.Cleanup(func() {
		inspectAutoImport = oldInspect
		runAutoImport = oldRun
		recordAutoImport = oldRecord
		detectV1Installation = oldDetect
	})
}

func sampleAutoImportDecision(root string) menu.AutoImportDecision {
	boardDir := filepath.Join(root, "kanban")
	plan := &menu.AutoImportPlan{
		ProjectRoot:          root,
		BoardDir:             boardDir,
		TotalCards:           12,
		ActiveCards:          2,
		ActiveCardIDs:        []string{"20261225-active-task"},
		ProjectName:          "demo-app",
		Binding:              "origin",
		GitRemote:            "https://github.com/example/demo-app.git",
		ServerURL:            "http://127.0.0.1:7878",
		WillStartLocalServer: true,
		WillRegisterServices: true,
		Summary: strings.Join([]string{
			"Source v1 board: " + boardDir,
			"Tasks: 12 total (2 active in working/review)",
			"Project name: demo-app",
			"Binding mode: origin (https://github.com/example/demo-app.git)",
			"Server URL: http://127.0.0.1:7878",
			"Start local server: yes",
			"Register background services: yes",
		}, "\n"),
	}
	return menu.AutoImportDecision{
		Status:      menu.AutoImportNeeded,
		Plan:        plan,
		BoardDir:    boardDir,
		ProjectRoot: root,
		ProjectName: plan.ProjectName,
		ServerURL:   plan.ServerURL,
	}
}

func TestImportPromptFirstUpgradeSkipsWizardsAndStartsUnboundEmptyBoard(t *testing.T) {
	for _, tc := range []struct {
		name           string
		check          menu.StartupInstall
		v1Detected     bool
		pendingHostRec bool
	}{
		{
			name:       "never installed 2.x and v1 detected",
			check:      menu.StartupInstall{Enter: true, StepsPending: true},
			v1Detected: true,
		},
		{
			name:           "io-failure retry with v1_migration_pending",
			check:          menu.StartupInstall{Enter: true, V1MigrationPending: true},
			v1Detected:     false,
			pendingHostRec: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, cwd, capturedPtr := setupStartupRun(t, startupRunOpts{
				writeConfig: true,
				language:    "en",
				skipInstall: true,
			})
			if tc.pendingHostRec {
				home, err := remote.Home()
				testassert.NoErr(t, err)
				testassert.NoErr(t, remote.UpdateHostRecord(home, func(r *remote.HostRecord) error {
					r.InstalledVersion = "2.0.0"
					r.V1MigrationPending = true
					return nil
				}))
			}
			decision := sampleAutoImportDecision(cwd)
			stubImportHooks(t,
				func(context.Context, menu.AutoImportInspectOptions) (menu.AutoImportDecision, error) {
					return decision, nil
				},
				nil,
				nil,
				func(string) install.V1Detection { return install.V1Detection{Detected: tc.v1Detected} },
			)
			oldCheck, oldRun, oldRes, oldPending, oldDoc, oldAck := checkStartupInstall, runStartupInstall, runStartupInstallResult, runPendingV1Guide, runStartupDoctor, confirmDoctorContinue
			checkStartupInstall = func() menu.StartupInstall { return tc.check }
			runStartupInstall = nil
			runStartupInstallResult = func() menu.StartupInstallOutcome {
				t.Fatal("first upgrade must skip install wizard")
				return menu.StartupInstallOutcome{}
			}
			runPendingV1Guide = func() menu.StartupInstallOutcome {
				t.Fatal("first upgrade must skip pending v1 guide")
				return menu.StartupInstallOutcome{}
			}
			runStartupDoctor = func() { t.Fatal("first upgrade must skip doctor") }
			confirmDoctorContinue = func() { t.Fatal("first upgrade must skip doctor ack") }
			t.Cleanup(func() {
				checkStartupInstall, runStartupInstall, runStartupInstallResult, runPendingV1Guide, runStartupDoctor, confirmDoctorContinue = oldCheck, oldRun, oldRes, oldPending, oldDoc, oldAck
			})

			testassert.Eq(t, Run(), 0, "unbound first-upgrade launch must succeed")
			app := *capturedPtr
			testassert.NotNil(t, app)
			testassert.NotNil(t, app.ImportPrompt)
			testassert.True(t, app.ImportPrompt.allowOtherOptions, "first upgrade must offer o key")
			testassert.Nil(t, app.remoteSession, "unbound TUI must start without remote session")
			testassert.False(t, app.shouldShowWelcome(), "welcome must be suppressed while import prompt is open")
			app.requestBoardRefresh(true)
			testassert.Nil(t, app.takeBoardRead(), "unbound TUI must not start board refresh")
			testassert.Nil(t, app.takeBoardEvents(), "unbound TUI must not start event polling")
			testassert.Nil(t, app.takePolicy(), "unbound TUI must not start policy polling")

			view := ansi.Strip(app.View())
			testassert.Contains(t, view, "demo-app")
			testassert.Contains(t, view, "12 total")
			testassert.Contains(t, view, "Stop any running 1.x agents")
			testassert.Contains(t, view, "start the local kander server")
			testassert.Contains(t, view, "register background services")
			testassert.Contains(t, view, "o: other options")
		})
	}
}

func TestImportPromptFirstUpgradeNotMetKeepsNormalStartup(t *testing.T) {
	_, cwd, _ := setupStartupRun(t, startupRunOpts{
		writeConfig: true,
		language:    "en",
		skipInstall: true,
	})
	stubImportHooks(t,
		func(context.Context, menu.AutoImportInspectOptions) (menu.AutoImportDecision, error) {
			return menu.AutoImportDecision{Status: menu.AutoImportNone, ProjectRoot: cwd}, nil
		},
		nil,
		nil,
		func(string) install.V1Detection { return install.V1Detection{Detected: true} },
	)
	oldCheck, oldRun, oldRes, oldAck := checkStartupInstall, runStartupInstall, runStartupInstallResult, confirmDoctorContinue
	wizardRan := false
	checkStartupInstall = func() menu.StartupInstall { return menu.StartupInstall{Enter: true, StepsPending: true} }
	runStartupInstall = nil
	runStartupInstallResult = func() menu.StartupInstallOutcome {
		wizardRan = true
		return menu.StartupInstallOutcome{Confirmed: true, V1Guided: true, BoundCWD: false}
	}
	confirmDoctorContinue = func() {}
	oldOut := doctorAckOut
	var out strings.Builder
	doctorAckOut = &out
	t.Cleanup(func() {
		checkStartupInstall, runStartupInstall, runStartupInstallResult, confirmDoctorContinue, doctorAckOut = oldCheck, oldRun, oldRes, oldAck, oldOut
	})

	testassert.Eq(t, Run(), 0)
	testassert.True(t, wizardRan, "when project is not needed, normal install wizard must run")
}

func TestImportPromptUnboundNormalNeedOmitsOtherOptions(t *testing.T) {
	_, cwd, capturedPtr := setupStartupRun(t, startupRunOpts{
		writeConfig: true,
		language:    "en",
		skipInstall: true,
		stampVer:    true,
	})
	decision := sampleAutoImportDecision(cwd)
	decision.Plan.WillStartLocalServer = false
	decision.Plan.WillRegisterServices = false
	decision.Plan.ActiveCards = 0
	stubImportHooks(t,
		func(context.Context, menu.AutoImportInspectOptions) (menu.AutoImportDecision, error) {
			return decision, nil
		},
		nil,
		nil,
		func(string) install.V1Detection { return install.V1Detection{} },
	)

	testassert.Eq(t, Run(), 0)
	app := *capturedPtr
	testassert.NotNil(t, app)
	testassert.NotNil(t, app.ImportPrompt)
	testassert.False(t, app.ImportPrompt.allowOtherOptions)
	view := ansi.Strip(app.View())
	testassert.NotContains(t, view, "o: other options")
	testassert.NotContains(t, view, "Stop any running 1.x agents")
	app.HandleKey("o")
	testassert.NotNil(t, app.ImportPrompt, "o must be ignored when not first upgrade")
	testassert.False(t, app.importLaunchWizard)
	testassert.True(t, app.Running)
}

func TestImportPromptNonNeededDecisionsDoNotOpenDialog(t *testing.T) {
	for _, tc := range []struct {
		name          string
		decision      menu.AutoImportDecision
		wantBackfills int
	}{
		{
			name:     "no old board",
			decision: menu.AutoImportDecision{Status: menu.AutoImportNone},
		},
		{
			name:     "old board has no task cards",
			decision: menu.AutoImportDecision{Status: menu.AutoImportNone, BoardDir: "/tmp/empty/kanban", ProjectRoot: "/tmp/empty"},
		},
		{
			name:     "existing import record",
			decision: menu.AutoImportDecision{Status: menu.AutoImportAlreadyImported, BoardDir: "/tmp/recorded/kanban", ProjectName: "recorded"},
		},
		{
			name: "server board already has card id",
			decision: menu.AutoImportDecision{
				Status:                  menu.AutoImportAlreadyImported,
				AlreadyImportedByCardID: true,
				BoardDir:                "/tmp/bycard/kanban",
				ProjectName:             "bycard",
				ProjectID:               "p-bycard",
				ServerURL:               "http://127.0.0.1:7878",
			},
			wantBackfills: 1,
		},
		{
			name:     "indeterminate",
			decision: menu.AutoImportDecision{Status: menu.AutoImportIndeterminate, Reason: "unreachable"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			preserveLanguageSelection(t)
			config.BindConfigLanguage(&config.Config{Language: "en"})
			var recorded []menu.AutoImportRecordOptions
			stubImportHooks(t,
				func(context.Context, menu.AutoImportInspectOptions) (menu.AutoImportDecision, error) {
					return tc.decision, nil
				},
				nil,
				func(opts menu.AutoImportRecordOptions) error {
					recorded = append(recorded, opts)
					return nil
				},
				nil,
			)
			app := newPanelApp(t)
			app.startImportInspect("/tmp/demo")
			cmd := app.takeImportInspect()
			testassert.NotNil(t, cmd)
			app.HandleKey("j")
			msg := cmd().(workMsg)
			app.handleWorkMsg(msg)
			testassert.Nil(t, app.ImportPrompt)
			testassert.Eq(t, len(recorded), tc.wantBackfills)
			if tc.wantBackfills == 1 {
				testassert.Eq(t, recorded[0].Status, remote.V1ImportStatusImported)
				testassert.Eq(t, recorded[0].BoardDir, tc.decision.BoardDir)
				testassert.Eq(t, recorded[0].ProjectID, tc.decision.ProjectID)
			}
		})
	}
}

func TestImportPromptStaleInspectDropped(t *testing.T) {
	preserveLanguageSelection(t)
	config.BindConfigLanguage(&config.Config{Language: "en"})
	decision := sampleAutoImportDecision("/tmp/stale")
	stubImportHooks(t,
		func(context.Context, menu.AutoImportInspectOptions) (menu.AutoImportDecision, error) {
			return decision, nil
		},
		nil,
		nil,
		nil,
	)
	app := newPanelApp(t)
	app.startImportInspect("/tmp/stale")
	cmd := app.takeImportInspect()
	testassert.NotNil(t, cmd)
	msg := cmd().(workMsg)
	app.cancelImportInspect()
	app.handleWorkMsg(msg)
	testassert.Nil(t, app.ImportPrompt, "stale inspect result must be discarded")
}

func TestImportPromptBlockedShowsReasonAndCommandOnlyCloses(t *testing.T) {
	_, cwd, capturedPtr := setupStartupRun(t, startupRunOpts{
		writeConfig: true,
		language:    "en",
		skipInstall: true,
		stampVer:    true,
	})
	suggested := "kander migrate --from /tmp/blocked-demo"
	blocked := menu.AutoImportDecision{
		Status:           menu.AutoImportBlocked,
		BoardDir:         filepath.Join(cwd, "kanban"),
		ProjectRoot:      cwd,
		Reason:           "shared overlay conflict detected",
		SuggestedCommand: suggested,
	}
	runCalled := false
	recordCalled := false
	stubImportHooks(t,
		func(context.Context, menu.AutoImportInspectOptions) (menu.AutoImportDecision, error) {
			return blocked, nil
		},
		func(context.Context, menu.AutoImportPlan, menu.AutoImportRunOptions) (menu.AutoImportResult, error) {
			runCalled = true
			return menu.AutoImportResult{}, nil
		},
		func(menu.AutoImportRecordOptions) error {
			recordCalled = true
			return nil
		},
		func(string) install.V1Detection { return install.V1Detection{} },
	)
	oldOut := doctorAckOut
	var out strings.Builder
	doctorAckOut = &out
	t.Cleanup(func() { doctorAckOut = oldOut })
	oldRunTUI := runBoardTUI
	runBoardTUI = func(app *App) error {
		*capturedPtr = app
		app.Width, app.Height = 160, 36
		view := ansi.Strip(app.View())
		testassert.Contains(t, view, "shared overlay conflict detected")
		testassert.Contains(t, view, suggested)
		app.HandleKey("y")
		testassert.Nil(t, app.ImportPrompt)
		testassert.False(t, app.Running)
		return nil
	}
	t.Cleanup(func() { runBoardTUI = oldRunTUI })

	testassert.Eq(t, Run(), 0)
	testassert.False(t, runCalled, "blocked dialog must never start import")
	testassert.False(t, recordCalled, "blocked dialog must never write record")
	testassert.Contains(t, out.String(), suggested)
}

func TestImportPromptKeysSkipAndDismissBoundAndUnbound(t *testing.T) {
	t.Run("unbound n prints migrate command and exits 0", func(t *testing.T) {
		_, cwd, _ := setupStartupRun(t, startupRunOpts{
			writeConfig: true,
			language:    "en",
			skipInstall: true,
			stampVer:    true,
		})
		decision := sampleAutoImportDecision(cwd)
		recordCalls := 0
		stubImportHooks(t,
			func(context.Context, menu.AutoImportInspectOptions) (menu.AutoImportDecision, error) {
				return decision, nil
			},
			nil,
			func(menu.AutoImportRecordOptions) error {
				recordCalls++
				return nil
			},
			func(string) install.V1Detection { return install.V1Detection{} },
		)
		oldOut := doctorAckOut
		var out strings.Builder
		doctorAckOut = &out
		t.Cleanup(func() { doctorAckOut = oldOut })
		oldRunTUI := runBoardTUI
		runBoardTUI = func(app *App) error {
			app.HandleKey("n")
			testassert.False(t, app.Running)
			return nil
		}
		t.Cleanup(func() { runBoardTUI = oldRunTUI })

		testassert.Eq(t, Run(), 0)
		testassert.Eq(t, recordCalls, 0)
		testassert.Contains(t, out.String(), "kander migrate --from ")
		testassert.Contains(t, out.String(), cwd)
	})

	t.Run("unbound esc prints migrate command and exits 0", func(t *testing.T) {
		_, cwd, _ := setupStartupRun(t, startupRunOpts{
			writeConfig: true,
			language:    "en",
			skipInstall: true,
			stampVer:    true,
		})
		decision := sampleAutoImportDecision(cwd)
		stubImportHooks(t,
			func(context.Context, menu.AutoImportInspectOptions) (menu.AutoImportDecision, error) {
				return decision, nil
			},
			nil,
			nil,
			func(string) install.V1Detection { return install.V1Detection{} },
		)
		oldOut := doctorAckOut
		var out strings.Builder
		doctorAckOut = &out
		t.Cleanup(func() { doctorAckOut = oldOut })
		oldRunTUI := runBoardTUI
		runBoardTUI = func(app *App) error {
			app.HandleKey("esc")
			testassert.False(t, app.Running)
			return nil
		}
		t.Cleanup(func() { runBoardTUI = oldRunTUI })

		testassert.Eq(t, Run(), 0)
		testassert.Contains(t, out.String(), "kander migrate --from ")
	})

	t.Run("unbound x records dismissed and prints migrate command", func(t *testing.T) {
		_, cwd, _ := setupStartupRun(t, startupRunOpts{
			writeConfig: true,
			language:    "en",
			skipInstall: true,
			stampVer:    true,
		})
		decision := sampleAutoImportDecision(cwd)
		var got menu.AutoImportRecordOptions
		stubImportHooks(t,
			func(context.Context, menu.AutoImportInspectOptions) (menu.AutoImportDecision, error) {
				return decision, nil
			},
			nil,
			func(opts menu.AutoImportRecordOptions) error {
				got = opts
				return nil
			},
			func(string) install.V1Detection { return install.V1Detection{} },
		)
		oldOut := doctorAckOut
		var out strings.Builder
		doctorAckOut = &out
		t.Cleanup(func() { doctorAckOut = oldOut })
		oldRunTUI := runBoardTUI
		runBoardTUI = func(app *App) error {
			app.HandleKey("x")
			testassert.False(t, app.Running)
			return nil
		}
		t.Cleanup(func() { runBoardTUI = oldRunTUI })

		testassert.Eq(t, Run(), 0)
		testassert.Eq(t, got.Status, remote.V1ImportStatusDismissed)
		testassert.Eq(t, got.BoardDir, decision.BoardDir)
		testassert.Contains(t, out.String(), "kander migrate --from ")
	})

	t.Run("bound n and x enter board without quitting", func(t *testing.T) {
		preserveLanguageSelection(t)
		config.BindConfigLanguage(&config.Config{Language: "en"})
		app := newPanelApp(t)
		app.remoteSession = &remote.Session{Info: api.Project{ID: "p-1", Name: "bound-proj"}}
		decision := sampleAutoImportDecision("/tmp/bound")
		var got menu.AutoImportRecordOptions
		stubImportHooks(t, nil, nil, func(opts menu.AutoImportRecordOptions) error {
			got = opts
			return nil
		}, nil)

		app.openImportPrompt(decision, false)
		app.HandleKey("n")
		testassert.Nil(t, app.ImportPrompt)
		testassert.True(t, app.Running)
		testassert.Eq(t, got.Status, "")

		app.openImportPrompt(decision, false)
		app.HandleKey("x")
		testassert.Nil(t, app.ImportPrompt)
		testassert.True(t, app.Running)
		testassert.Eq(t, got.Status, remote.V1ImportStatusDismissed)
	})
}

func TestImportPromptKeyOLaunchesExistingWizard(t *testing.T) {
	for _, tc := range []struct {
		name          string
		check         menu.StartupInstall
		v1Detected    bool
		expectPending bool
		expectFullWiz bool
	}{
		{
			name:          "first upgrade runs full install wizard",
			check:         menu.StartupInstall{Enter: true, StepsPending: true},
			v1Detected:    true,
			expectFullWiz: true,
		},
		{
			name:          "v1_migration_pending runs pending v1 guide",
			check:         menu.StartupInstall{Enter: true, V1MigrationPending: true},
			v1Detected:    false,
			expectPending: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, cwd, _ := setupStartupRun(t, startupRunOpts{
				writeConfig: true,
				language:    "en",
				skipInstall: true,
			})
			decision := sampleAutoImportDecision(cwd)
			stubImportHooks(t,
				func(context.Context, menu.AutoImportInspectOptions) (menu.AutoImportDecision, error) {
					return decision, nil
				},
				nil,
				nil,
				func(string) install.V1Detection { return install.V1Detection{Detected: tc.v1Detected} },
			)
			oldCheck, oldRun, oldRes, oldPending, oldOut := checkStartupInstall, runStartupInstall, runStartupInstallResult, runPendingV1Guide, doctorAckOut
			checkStartupInstall = func() menu.StartupInstall { return tc.check }
			runStartupInstall = nil
			fullRan := false
			pendingRan := false
			runStartupInstallResult = func() menu.StartupInstallOutcome {
				fullRan = true
				return menu.StartupInstallOutcome{Confirmed: true, V1Guided: true, BoundCWD: false}
			}
			runPendingV1Guide = func() menu.StartupInstallOutcome {
				pendingRan = true
				return menu.StartupInstallOutcome{Confirmed: true, V1Guided: true, BoundCWD: false}
			}
			var out strings.Builder
			doctorAckOut = &out
			t.Cleanup(func() {
				checkStartupInstall, runStartupInstall, runStartupInstallResult, runPendingV1Guide, doctorAckOut = oldCheck, oldRun, oldRes, oldPending, oldOut
			})
			oldRunTUI := runBoardTUI
			runBoardTUI = func(app *App) error {
				testassert.NotNil(t, app.ImportPrompt)
				testassert.True(t, app.ImportPrompt.allowOtherOptions)
				app.HandleKey("o")
				testassert.True(t, app.importLaunchWizard)
				testassert.False(t, app.Running)
				return nil
			}
			t.Cleanup(func() { runBoardTUI = oldRunTUI })

			testassert.Eq(t, Run(), 0)
			testassert.Eq(t, fullRan, tc.expectFullWiz)
			testassert.Eq(t, pendingRan, tc.expectPending)
		})
	}
}

func TestImportPromptExecuteSuccessProgressStaleAndAttachBoard(t *testing.T) {
	preserveLanguageSelection(t)
	config.BindConfigLanguage(&config.Config{Language: "en"})

	store, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = store.Close() })
	httpServer := httptest.NewServer(store.Handler())
	t.Cleanup(httpServer.Close)
	cli, err := client.New(httpServer.URL, "import-test")
	testassert.NoErr(t, err)
	cli.Retries = 0
	proj, err := cli.Register(t.Context(), "demo-imported", "")
	testassert.NoErr(t, err)
	_, err = cli.Project(proj.ID).NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "imported-card", Title: "Imported Card", Language: "en"})
	testassert.NoErr(t, err)

	root := t.TempDir()
	decision := sampleAutoImportDecision(root)
	decision.Plan.ProjectName = "demo-imported"
	decision.Plan.ServerURL = httpServer.URL

	oldLoad, oldOpen := loadImportConfig, openImportSession
	loadImportConfig = func(string) (*config.Config, error) {
		cfg := config.DefaultConfig()
		cfg.Language = "en"
		cfg.Server.URL = httpServer.URL
		cfg.Project.Name = proj.Name
		cfg.Project.ID = proj.ID
		return cfg, nil
	}
	openImportSession = func(_ context.Context, _ *config.Config, _ string, opts remote.OpenOptions) (*remote.Session, error) {
		if opts.OnRemark != nil {
			opts.OnRemark("policy_missing", "remark collected without stderr")
		}
		return &remote.Session{
			Client:    cli,
			Project:   cli.Project(proj.ID),
			Info:      proj,
			Home:      t.TempDir(),
			ServerURL: httpServer.URL,
		}, nil
	}
	t.Cleanup(func() {
		loadImportConfig, openImportSession = oldLoad, oldOpen
	})

	stubImportHooks(t, nil,
		func(_ context.Context, plan menu.AutoImportPlan, opts menu.AutoImportRunOptions) (menu.AutoImportResult, error) {
			if opts.OnProgress != nil {
				opts.OnProgress(menu.AutoImportProgress{Step: "import", Message: "Importing cards...", Done: 3, Total: 12})
			}
			return menu.AutoImportResult{
				Tasks:            12,
				ProjectName:      proj.Name,
				ProjectID:        proj.ID,
				ServerURL:        httpServer.URL,
				ConfigBackupPath: "/tmp/config.json.bak.123",
				RulesWritten:     []string{filepath.Join(root, "AGENTS.md"), filepath.Join(root, "CLAUDE.md")},
				StartBranch:      "develop",
				TakeoverCommands: []string{`kander resume --agent <agent> --base <SHA> --decision "user: take over v1 card" --message "Continue work" 20261225-active-task`},
				ProjectRoot:      root,
				BoardDir:         plan.BoardDir,
			}, nil
		},
		nil,
		nil,
	)

	app := newPanelApp(t)
	app.Width, app.Height = 120, 36
	app.remoteSession = nil
	app.Model = newBoardModel(false)
	app.openImportPrompt(decision, true)
	seq := app.ImportPrompt.sequence

	app.HandleKey("y")
	testassert.Eq(t, app.ImportPrompt.phase, confirmRunning)
	testassert.NotNil(t, app.pendingWork)
	testassert.NotNil(t, app.pendingCmd)

	for _, key := range []string{"n", "esc", "x", "o", "q", "ctrl-c", "y"} {
		app.HandleKey(key)
		testassert.True(t, app.Running, "key %q must be ignored while running", key)
		testassert.Eq(t, app.ImportPrompt.phase, confirmRunning)
	}

	app.applyImportProgress(importProgressBatch{
		seq:     seq + 99,
		updates: []menu.AutoImportProgress{{Step: "stale", Message: "STALE PROGRESS", Done: 1, Total: 2}},
	})
	testassert.NotContains(t, ansi.Strip(app.View()), "STALE PROGRESS")

	app.applyImportProgress(importProgressBatch{
		seq:     seq,
		updates: []menu.AutoImportProgress{{Step: "import", Message: "Importing cards...", Done: 3, Total: 12}},
	})
	runningView := ansi.Strip(app.View())
	testassert.Contains(t, runningView, "Importing cards...")
	testassert.Contains(t, runningView, "3/12")

	app.applyImportRunResult(importRunResult{seq: seq + 99, err: errors.New("stale error")})
	testassert.Eq(t, app.ImportPrompt.phase, confirmRunning, "stale run result must be ignored")

	res := app.pendingWork()
	app.applyWork(res)

	testassert.Eq(t, app.ImportPrompt.phase, confirmFinished)
	testassert.False(t, app.ImportPrompt.failed)
	doneView := ansi.Strip(app.View())
	testassert.Contains(t, doneView, "12")
	testassert.Contains(t, doneView, "/tmp/config.json.bak.123")
	testassert.Contains(t, doneView, "AGENTS.md")
	testassert.Contains(t, doneView, "develop")
	testassert.Contains(t, doneView, "kander resume")
	testassert.Contains(t, doneView, "20261225-active-task")

	app.HandleKey("enter")
	testassert.Nil(t, app.ImportPrompt)
	testassert.True(t, app.Running)
	testassert.Eq(t, app.projectName, "demo-imported")
	testassert.Eq(t, len(app.Model.Tasks), 1)
	boardView := ansi.Strip(app.View())
	testassert.Contains(t, boardView, "demo-imported")
	testassert.Contains(t, boardView, "Imported Card")
}

func TestImportPromptFailureBoundAndUnbound(t *testing.T) {
	stepErr := &menu.AutoImportStepError{
		Step:         "import",
		Reason:       "disk full",
		RetryCommand: "kander server import --project demo --from /tmp/demo/kanban",
	}

	t.Run("bound returns to board on close", func(t *testing.T) {
		preserveLanguageSelection(t)
		config.BindConfigLanguage(&config.Config{Language: "en"})
		stubImportHooks(t, nil,
			func(context.Context, menu.AutoImportPlan, menu.AutoImportRunOptions) (menu.AutoImportResult, error) {
				return menu.AutoImportResult{}, stepErr
			},
			nil, nil,
		)
		app := newPanelApp(t)
		app.Width, app.Height = 120, 36
		app.remoteSession = &remote.Session{Info: api.Project{ID: "p-orig", Name: "orig"}}
		app.openImportPrompt(sampleAutoImportDecision("/tmp/demo"), false)
		app.HandleKey("y")
		app.applyWork(app.pendingWork())
		testassert.Eq(t, app.ImportPrompt.phase, confirmFinished)
		testassert.True(t, app.ImportPrompt.failed)
		view := ansi.Strip(app.View())
		testassert.Contains(t, view, "import")
		testassert.Contains(t, view, "disk full")
		testassert.Contains(t, view, "kander server import --project demo")
		app.HandleKey(" ")
		testassert.Nil(t, app.ImportPrompt)
		testassert.True(t, app.Running, "bound failure close must return to board")
	})

	t.Run("unbound exits TUI on close", func(t *testing.T) {
		preserveLanguageSelection(t)
		config.BindConfigLanguage(&config.Config{Language: "en"})
		stubImportHooks(t, nil,
			func(context.Context, menu.AutoImportPlan, menu.AutoImportRunOptions) (menu.AutoImportResult, error) {
				return menu.AutoImportResult{}, stepErr
			},
			nil, nil,
		)
		app := newPanelApp(t)
		app.Width, app.Height = 120, 36
		app.remoteSession = nil
		app.openImportPrompt(sampleAutoImportDecision("/tmp/demo"), false)
		app.HandleKey("y")
		app.applyWork(app.pendingWork())
		testassert.Eq(t, app.ImportPrompt.phase, confirmFinished)
		testassert.True(t, app.ImportPrompt.failed)
		app.HandleKey("enter")
		testassert.Nil(t, app.ImportPrompt)
		testassert.False(t, app.Running, "unbound failure close must exit TUI")
		testassert.Contains(t, app.importExitMessage, "kander server import --project demo")
	})
}

func TestImportPromptInstallFailuresListedAndNextRunEntersInstallWizardWithoutPrompt(t *testing.T) {
	preserveLanguageSelection(t)
	config.BindConfigLanguage(&config.Config{Language: "en"})

	paragraphs := formatImportSuccessParagraphs(menu.AutoImportResult{
		Tasks:           5,
		ProjectName:     "demo",
		InstallFailures: []string{"worker service failed to start"},
		Warnings:        []string{"worker service failed to start", "extra warning"},
	}, nil, nil)
	joined := strings.Join(paragraphs, "\n")
	testassert.Contains(t, joined, "worker service failed to start")
	testassert.Eq(t, strings.Count(joined, "worker service failed to start"), 1, "install failure should not duplicate in warnings")
	testassert.Contains(t, joined, "extra warning")

	_, cwd, capturedPtr := setupStartupRun(t, startupRunOpts{
		writeConfig: true,
		language:    "en",
		skipInstall: true,
	})
	bindStartupService(t)
	stubImportHooks(t,
		func(context.Context, menu.AutoImportInspectOptions) (menu.AutoImportDecision, error) {
			return menu.AutoImportDecision{Status: menu.AutoImportAlreadyImported, BoardDir: filepath.Join(cwd, "kanban")}, nil
		},
		nil,
		nil,
		func(string) install.V1Detection { return install.V1Detection{} },
	)
	oldCheck, oldRun, oldRes, oldAck := checkStartupInstall, runStartupInstall, runStartupInstallResult, confirmDoctorContinue
	wizardRan := false
	checkStartupInstall = func() menu.StartupInstall { return menu.StartupInstall{Enter: true, StepsPending: true} }
	runStartupInstall = nil
	runStartupInstallResult = func() menu.StartupInstallOutcome {
		wizardRan = true
		return menu.StartupInstallOutcome{Confirmed: true}
	}
	confirmDoctorContinue = func() {}
	t.Cleanup(func() {
		checkStartupInstall, runStartupInstall, runStartupInstallResult, confirmDoctorContinue = oldCheck, oldRun, oldRes, oldAck
	})

	testassert.Eq(t, Run(), 0)
	testassert.True(t, wizardRan, "next run after install failure must enter install wizard")
	app := *capturedPtr
	testassert.NotNil(t, app)
	testassert.Nil(t, app.ImportPrompt)
	if cmd := app.takeImportInspect(); cmd != nil {
		app.handleWorkMsg(cmd().(workMsg))
	}
	testassert.Nil(t, app.ImportPrompt, "already-imported board must not re-prompt after install failure")
}

func TestImportPromptCleanRerunOpensBoardDirectly(t *testing.T) {
	_, cwd, capturedPtr := setupStartupRun(t, startupRunOpts{
		writeConfig: true,
		language:    "en",
		skipInstall: true,
		stampVer:    true,
	})
	bindStartupService(t)
	stubImportHooks(t,
		func(context.Context, menu.AutoImportInspectOptions) (menu.AutoImportDecision, error) {
			return menu.AutoImportDecision{Status: menu.AutoImportAlreadyImported, BoardDir: filepath.Join(cwd, "kanban")}, nil
		},
		nil,
		nil,
		func(string) install.V1Detection { return install.V1Detection{} },
	)
	oldRunRes, oldPending := runStartupInstallResult, runPendingV1Guide
	runStartupInstallResult = func() menu.StartupInstallOutcome {
		t.Fatal("clean rerun must not enter install wizard")
		return menu.StartupInstallOutcome{}
	}
	runPendingV1Guide = func() menu.StartupInstallOutcome {
		t.Fatal("clean rerun must not enter migration wizard")
		return menu.StartupInstallOutcome{}
	}
	t.Cleanup(func() {
		runStartupInstallResult, runPendingV1Guide = oldRunRes, oldPending
	})

	testassert.Eq(t, Run(), 0)
	app := *capturedPtr
	testassert.NotNil(t, app)
	testassert.Nil(t, app.ImportPrompt)
	if cmd := app.takeImportInspect(); cmd != nil {
		app.handleWorkMsg(cmd().(workMsg))
	}
	testassert.Nil(t, app.ImportPrompt)
}

func TestImportPromptHelpAndThreeLanguageCatalogs(t *testing.T) {
	preserveLanguageSelection(t)
	keys := []string{
		"tui.import_title",
		"tui.import_title_running",
		"tui.import_title_done",
		"tui.import_title_failed",
		"tui.import_title_blocked",
		"tui.import_active_warning",
		"tui.import_service_both",
		"tui.import_service_start",
		"tui.import_service_register",
		"tui.import_blocked_command",
		"tui.import_running_step",
		"tui.import_running_progress",
		"tui.import_done_count",
		"tui.import_done_existing",
		"tui.import_done_backup",
		"tui.import_done_rules",
		"tui.import_done_takeover",
		"tui.import_done_install_failures",
		"tui.import_done_warnings",
		"tui.import_done_attach_failed",
		"tui.import_failed_detail",
		"tui.import_record_failed",
		"tui.import_exit_migrate_hint",
		"tui.import_keys",
		"tui.import_keys_first_upgrade",
		"tui.import_keys_running",
		"tui.import_keys_close",
		"tui.import_help_title",
		"tui.import_help_confirm",
		"tui.import_help_skip",
		"tui.import_help_dismiss",
		"tui.import_help_options",
	}
	for _, lang := range []string{"en", "cn", "ja"} {
		for _, id := range keys {
			val := i18n.Text(lang, id, "A", "B", "C")
			testassert.NotEq(t, val, "", "lang=%s id=%s", lang, id)
			testassert.NotEq(t, val, id, "missing translation lang=%s id=%s", lang, id)
		}
	}

	config.BindConfigLanguage(&config.Config{Language: "en"})
	app := newPanelApp(t)
	groups := app.boardHelpGroups()
	var found *helpGroup
	for i := range groups {
		if groups[i].Title == config.Text("tui.import_help_title") {
			found = &groups[i]
			break
		}
	}
	testassert.NotNil(t, found, "help page must include import dialog group")
	var helpKeys []string
	for _, e := range found.Entries {
		helpKeys = append(helpKeys, e.Keys)
	}
	testassert.Eq(t, strings.Join(helpKeys, "|"), "y|n Esc|x|o")
}
