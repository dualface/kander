package migrate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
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
)

type msixAutoStartupAPI struct {
	mu    sync.Mutex
	state svcinstall.MSIXStartupState
}

func (a *msixAutoStartupAPI) State(context.Context, string) (svcinstall.MSIXStartupState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state, nil
}

func (a *msixAutoStartupAPI) Enable(context.Context, string) (svcinstall.MSIXStartupState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state == svcinstall.MSIXStartupDisabled {
		a.state = svcinstall.MSIXStartupEnabled
	}
	return a.state, nil
}

func (a *msixAutoStartupAPI) Disable(context.Context, string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state == svcinstall.MSIXStartupEnabled {
		a.state = svcinstall.MSIXStartupDisabled
	}
	return nil
}

func reserveLoopbackAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	testassert.NoErr(t, err)
	addr := ln.Addr().String()
	testassert.NoErr(t, ln.Close())
	return addr
}

func newMSIXServerProbeStopRuntime() map[svcinstall.Kind]svcinstall.MSIXRoleRuntime {
	return map[svcinstall.Kind]svcinstall.MSIXRoleRuntime{
		svcinstall.KindServer: {
			Probe: func(ctx context.Context, spec svcinstall.Spec) (svcinstall.MSIXProcessStatus, error) {
				target, err := servicectl.ProbeURL(servicectl.ServiceListen(spec))
				if err != nil {
					return svcinstall.MSIXProcessStatus{}, err
				}
				info, err := servicectl.Info(ctx, target)
				if err != nil {
					if client.IsUnreachable(err) {
						return svcinstall.MSIXProcessStatus{}, nil
					}
					return svcinstall.MSIXProcessStatus{}, err
				}
				dir := servicectl.ServiceDataDir(spec)
				if dir != "" && info.DataDir != "" && !servicectl.SameDirectory(dir, info.DataDir) {
					return svcinstall.MSIXProcessStatus{Running: true, PID: info.PID}, nil
				}
				rec, found, recErr := servicectl.ReadListenRecord(info.DataDir)
				if recErr == nil && found {
					return svcinstall.MSIXProcessStatus{
						Running:   true,
						Managed:   rec.Managed,
						MSIXOwner: rec.MSIXOwner,
						PID:       info.PID,
					}, nil
				}
				return svcinstall.MSIXProcessStatus{Running: true, PID: info.PID}, nil
			},
			Stop: func(ctx context.Context, spec svcinstall.Spec) error {
				target, err := servicectl.ProbeURL(servicectl.ServiceListen(spec))
				if err != nil {
					return err
				}
				_, err = servicectl.Controller{Unmanaged: true, Timeout: 5 * time.Second}.Stop(ctx, target)
				return err
			},
		},
	}
}

func newRealMSIXTestManager(t *testing.T, base, clientHome string) (*svcinstall.MSIXManager, *atomic.Int32, func()) {
	t.Helper()
	exe, err := os.Executable()
	testassert.NoErr(t, err)
	var starts atomic.Int32
	supCtx, supCancel := context.WithCancel(context.Background())
	var supWG sync.WaitGroup
	var mgr *svcinstall.MSIXManager
	mgr = &svcinstall.MSIXManager{
		RootDir:           filepath.Join(base, "msix-services"),
		PackageFamilyName: func() (string, bool) { return "Kander.LocalTest_autoimport", true },
		Executable:        func() (string, error) { return exe, nil },
		DefaultClientHome: func() (string, error) { return clientHome, nil },
		StartupAPI:        &msixAutoStartupAPI{state: svcinstall.MSIXStartupEnabled},
		Runtime:           newMSIXServerProbeStopRuntime(),
		Backoff: svcinstall.MSIXBackoffPolicy{
			InitialBackoff:         20 * time.Millisecond,
			MaxBackoff:             50 * time.Millisecond,
			MaxConsecutiveFailures: 2,
			ControlPollInterval:    10 * time.Millisecond,
			GracefulStopTimeout:    3 * time.Second,
		},
		StopWaitTimeout: 5 * time.Second,
		SupervisorSpawner: func(_ context.Context, _ string, kind svcinstall.Kind, seq uint64) error {
			starts.Add(1)
			supWG.Go(func() {
				_ = mgr.SuperviseRole(supCtx, kind, seq)
			})
			return nil
		},
	}
	cleanup := func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, _ = mgr.StopRole(stopCtx, svcinstall.KindServer)
		cancel()
		supCancel()
		supWG.Wait()
	}
	t.Cleanup(cleanup)
	return mgr, &starts, cleanup
}

func TestRunAutoMSIXRegisteredServerCustomDataAndCleanStop(t *testing.T) {
	cases := []struct {
		name          string
		serviceListen func(port string) string
	}{
		{
			name:          "exact loopback listen",
			serviceListen: func(port string) string { return "127.0.0.1:" + port },
		},
		{
			name:          "empty-host wildcard listen",
			serviceListen: func(port string) string { return ":" + port },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home, cfgPath, clientHome := isolateMigrateEnv(t)
			install.SetPackagedForTest(t, true)

			addr := reserveLoopbackAddr(t)
			_, port, err := net.SplitHostPort(addr)
			testassert.NoErr(t, err)
			targetURL := "http://" + addr
			writeTestScopeConfig(t, cfgPath, targetURL, "")

			defaultDataDir, err := servicectl.DataDir("")
			testassert.NoErr(t, err)
			customDataDir := filepath.Join(home, "custom-msix-data")
			testassert.NoErr(t, os.MkdirAll(customDataDir, 0o700))

			mgr, starts, _ := newRealMSIXTestManager(t, home, clientHome)
			svcinstall.UseMSIXForTest(t, mgr)
			t.Cleanup(func() {
				stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_, _ = servicectl.Controller{Unmanaged: true, Timeout: 5 * time.Second}.Stop(stopCtx, targetURL)
			})

			_, err = mgr.InstallServer(t.Context(), svcinstall.MSIXServerConfig{
				DataDir:    customDataDir,
				Listen:     tc.serviceListen(port),
				TTL:        api.DefaultTTL.String(),
				Renew:      api.DefaultRenewInterval.String(),
				ClientHome: clientHome,
				LogPath:    filepath.Join(customDataDir, "server.log"),
			}, false)
			testassert.NoErr(t, err)

			repo := filepath.Join(home, "works", "msix-auto-app")
			initGitRepoWithOrigin(t, repo, "https://github.com/acme/msix-auto-app.git")
			writeV1Card(t, filepath.Join(repo, "kanban"), "todo", "20261229-msix-import-task", "Imported into custom MSIX data dir.")

			dec, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repo})
			testassert.NoErr(t, err)
			testassert.Eq(t, dec.Status, AutoImportNeeded)
			testassert.True(t, dec.Plan.WillStartLocalServer)
			testassert.False(t, dec.Plan.WillRegisterServices)

			res, err := RunAuto(t.Context(), *dec.Plan, AutoRunOptions{})
			testassert.NoErr(t, err)
			testassert.Eq(t, starts.Load(), int32(1), "RunAuto must start the registered MSIX server service")
			testassert.Eq(t, res.Tasks, 1)
			testassert.Eq(t, res.ProjectName, "msix-auto-app")

			info, err := servicectl.Info(t.Context(), targetURL)
			testassert.NoErr(t, err)
			testassert.True(t, servicectl.SameDirectory(info.DataDir, customDataDir), "running server data dir %q want %q", info.DataDir, customDataDir)

			customProjects, err := server.ListProjectsOffline(customDataDir)
			testassert.NoErr(t, err)
			testassert.Len(t, customProjects, 1)
			testassert.Eq(t, customProjects[0].Name, "msix-auto-app")

			_, defStatErr := os.Stat(filepath.Join(defaultDataDir, "projects.json"))
			testassert.True(t, os.IsNotExist(defStatErr), "default data dir %q must not receive imported projects", defaultDataDir)

			running, stopErr := servicectl.Controller{Timeout: 5 * time.Second}.Stop(t.Context(), targetURL)
			testassert.NoErr(t, stopErr)
			testassert.True(t, running)

			probeCtx, probeCancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
			_, afterStopErr := servicectl.Info(probeCtx, targetURL)
			probeCancel()
			testassert.True(t, client.IsUnreachable(afterStopErr), "expected port to have no lingering server after stop, got %v", afterStopErr)
		})
	}
}

func TestRunAutoMSIXFailureTimeoutConflictAndOverlayDoNotFallbackToDefault(t *testing.T) {
	t.Run("registered service start failure aborts without writing default dir", func(t *testing.T) {
		home, cfgPath, clientHome := isolateMigrateEnv(t)
		install.SetPackagedForTest(t, true)

		addr := reserveLoopbackAddr(t)
		targetURL := "http://" + addr
		writeTestScopeConfig(t, cfgPath, targetURL, "")

		defaultDataDir, err := servicectl.DataDir("")
		testassert.NoErr(t, err)
		customDataDir := filepath.Join(home, "custom-fail-data")
		testassert.NoErr(t, os.MkdirAll(customDataDir, 0o700))

		exe, err := os.Executable()
		testassert.NoErr(t, err)
		mgr := &svcinstall.MSIXManager{
			RootDir:           filepath.Join(home, "msix-services"),
			PackageFamilyName: func() (string, bool) { return "Kander.LocalTest_startfail", true },
			Executable:        func() (string, error) { return exe, nil },
			DefaultClientHome: func() (string, error) { return clientHome, nil },
			StartupAPI:        &msixAutoStartupAPI{state: svcinstall.MSIXStartupEnabled},
			SupervisorSpawner: func(context.Context, string, svcinstall.Kind, uint64) error {
				return errors.New("simulated supervisor launch failure")
			},
		}
		svcinstall.UseMSIXForTest(t, mgr)
		_, err = mgr.InstallServer(t.Context(), svcinstall.MSIXServerConfig{
			DataDir:    customDataDir,
			Listen:     addr,
			TTL:        api.DefaultTTL.String(),
			Renew:      api.DefaultRenewInterval.String(),
			ClientHome: clientHome,
			LogPath:    filepath.Join(customDataDir, "server.log"),
		}, false)
		testassert.NoErr(t, err)

		repo := filepath.Join(home, "works", "msix-fail-app")
		initGitRepoWithOrigin(t, repo, "https://github.com/acme/msix-fail-app.git")
		boardDir := writeV1Board(t, repo)

		dec, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repo})
		testassert.NoErr(t, err)
		_, runErr := RunAuto(t.Context(), *dec.Plan, AutoRunOptions{})
		var stepErr *AutoStepError
		testassert.True(t, errors.As(runErr, &stepErr), "expected AutoStepError, got %v", runErr)
		testassert.Eq(t, stepErr.Step, "server")
		testassert.Contains(t, stepErr.Reason, "simulated supervisor launch failure")

		_, defStatErr := os.Stat(defaultDataDir)
		testassert.True(t, os.IsNotExist(defStatErr), "default data dir must not be created on managed start failure")
		hostRec, err := remote.ReadHostRecord(clientHome)
		testassert.NoErr(t, err)
		_, recorded := hostRec.V1ImportOf(boardDir)
		testassert.False(t, recorded)
	})

	t.Run("registered service startup timeout aborts without writing default dir", func(t *testing.T) {
		home, cfgPath, clientHome := isolateMigrateEnv(t)
		install.SetPackagedForTest(t, true)

		addr := reserveLoopbackAddr(t)
		targetURL := "http://" + addr
		writeTestScopeConfig(t, cfgPath, targetURL, "")

		defaultDataDir, err := servicectl.DataDir("")
		testassert.NoErr(t, err)
		customDataDir := filepath.Join(home, "custom-timeout-data")
		testassert.NoErr(t, os.MkdirAll(customDataDir, 0o700))

		exe, err := os.Executable()
		testassert.NoErr(t, err)
		var spawns atomic.Int32
		mgr := &svcinstall.MSIXManager{
			RootDir:           filepath.Join(home, "msix-services"),
			PackageFamilyName: func() (string, bool) { return "Kander.LocalTest_timeout", true },
			Executable:        func() (string, error) { return exe, nil },
			DefaultClientHome: func() (string, error) { return clientHome, nil },
			StartupAPI:        &msixAutoStartupAPI{state: svcinstall.MSIXStartupEnabled},
			SupervisorSpawner: func(context.Context, string, svcinstall.Kind, uint64) error {
				spawns.Add(1)
				return nil
			},
		}
		svcinstall.UseMSIXForTest(t, mgr)
		_, err = mgr.InstallServer(t.Context(), svcinstall.MSIXServerConfig{
			DataDir:    customDataDir,
			Listen:     addr,
			TTL:        api.DefaultTTL.String(),
			Renew:      api.DefaultRenewInterval.String(),
			ClientHome: clientHome,
			LogPath:    filepath.Join(customDataDir, "server.log"),
		}, false)
		testassert.NoErr(t, err)

		repo := filepath.Join(home, "works", "msix-timeout-app")
		initGitRepoWithOrigin(t, repo, "https://github.com/acme/msix-timeout-app.git")
		writeV1Board(t, repo)

		dec, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repo})
		testassert.NoErr(t, err)

		shortCtx, cancel := context.WithTimeout(t.Context(), 600*time.Millisecond)
		defer cancel()
		_, runErr := RunAuto(shortCtx, *dec.Plan, AutoRunOptions{})
		var stepErr *AutoStepError
		testassert.True(t, errors.As(runErr, &stepErr), "expected AutoStepError on timeout, got %v", runErr)
		testassert.Eq(t, stepErr.Step, "server")
		testassert.Eq(t, spawns.Load(), int32(1))

		_, defStatErr := os.Stat(defaultDataDir)
		testassert.True(t, os.IsNotExist(defStatErr), "default data dir must not be created on managed startup timeout")
	})

	t.Run("listen address conflict aborts without starting service or writing default dir", func(t *testing.T) {
		home, cfgPath, clientHome := isolateMigrateEnv(t)
		install.SetPackagedForTest(t, true)

		serviceAddr := reserveLoopbackAddr(t)
		configAddr := reserveLoopbackAddr(t)
		writeTestScopeConfig(t, cfgPath, "http://"+configAddr, "")

		defaultDataDir, err := servicectl.DataDir("")
		testassert.NoErr(t, err)
		customDataDir := filepath.Join(home, "custom-conflict-data")
		testassert.NoErr(t, os.MkdirAll(customDataDir, 0o700))

		exe, err := os.Executable()
		testassert.NoErr(t, err)
		var spawns atomic.Int32
		mgr := &svcinstall.MSIXManager{
			RootDir:           filepath.Join(home, "msix-services"),
			PackageFamilyName: func() (string, bool) { return "Kander.LocalTest_conflict", true },
			Executable:        func() (string, error) { return exe, nil },
			DefaultClientHome: func() (string, error) { return clientHome, nil },
			StartupAPI:        &msixAutoStartupAPI{state: svcinstall.MSIXStartupEnabled},
			SupervisorSpawner: func(context.Context, string, svcinstall.Kind, uint64) error {
				spawns.Add(1)
				return nil
			},
		}
		svcinstall.UseMSIXForTest(t, mgr)
		_, err = mgr.InstallServer(t.Context(), svcinstall.MSIXServerConfig{
			DataDir:    customDataDir,
			Listen:     serviceAddr,
			TTL:        api.DefaultTTL.String(),
			Renew:      api.DefaultRenewInterval.String(),
			ClientHome: clientHome,
			LogPath:    filepath.Join(customDataDir, "server.log"),
		}, false)
		testassert.NoErr(t, err)

		repo := filepath.Join(home, "works", "msix-conflict-app")
		initGitRepoWithOrigin(t, repo, "https://github.com/acme/msix-conflict-app.git")
		boardDir := writeV1Board(t, repo)

		dec, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repo})
		testassert.NoErr(t, err)
		_, runErr := RunAuto(t.Context(), *dec.Plan, AutoRunOptions{})
		var stepErr *AutoStepError
		testassert.True(t, errors.As(runErr, &stepErr), "expected AutoStepError on listen conflict, got %v", runErr)
		testassert.Eq(t, stepErr.Step, "server")
		testassert.Contains(t, stepErr.Reason, "--listen")
		testassert.Eq(t, spawns.Load(), int32(0), "listen conflict must abort before spawning registered service")

		_, defStatErr := os.Stat(defaultDataDir)
		testassert.True(t, os.IsNotExist(defStatErr), "default data dir must not be created on listen conflict")
		hostRec, err := remote.ReadHostRecord(clientHome)
		testassert.NoErr(t, err)
		_, recorded := hostRec.V1ImportOf(boardDir)
		testassert.False(t, recorded)
	})

	t.Run("project overlay server.url override does not start registered service", func(t *testing.T) {
		home, cfgPath, clientHome := isolateMigrateEnv(t)
		install.SetPackagedForTest(t, true)

		serviceAddr := reserveLoopbackAddr(t)
		overlayAddr := reserveLoopbackAddr(t)
		writeTestScopeConfig(t, cfgPath, "http://"+serviceAddr, "")

		defaultDataDir, err := servicectl.DataDir("")
		testassert.NoErr(t, err)
		customDataDir := filepath.Join(home, "custom-overlay-data")
		testassert.NoErr(t, os.MkdirAll(customDataDir, 0o700))

		exe, err := os.Executable()
		testassert.NoErr(t, err)
		var spawns atomic.Int32
		mgr := &svcinstall.MSIXManager{
			RootDir:           filepath.Join(home, "msix-services"),
			PackageFamilyName: func() (string, bool) { return "Kander.LocalTest_overlay", true },
			Executable:        func() (string, error) { return exe, nil },
			DefaultClientHome: func() (string, error) { return clientHome, nil },
			StartupAPI:        &msixAutoStartupAPI{state: svcinstall.MSIXStartupEnabled},
			SupervisorSpawner: func(context.Context, string, svcinstall.Kind, uint64) error {
				spawns.Add(1)
				return nil
			},
		}
		svcinstall.UseMSIXForTest(t, mgr)
		_, err = mgr.InstallServer(t.Context(), svcinstall.MSIXServerConfig{
			DataDir:    customDataDir,
			Listen:     serviceAddr,
			TTL:        api.DefaultTTL.String(),
			Renew:      api.DefaultRenewInterval.String(),
			ClientHome: clientHome,
			LogPath:    filepath.Join(customDataDir, "server.log"),
		}, false)
		testassert.NoErr(t, err)

		repo := filepath.Join(home, "works", "msix-overlay-app")
		initGitRepoWithOrigin(t, repo, "https://github.com/acme/msix-overlay-app.git")
		testkit.WriteFile(t, filepath.Join(repo, config.OverlayFilename), `{"server":{"url":"http://`+overlayAddr+`"}}`)
		writeV1Board(t, repo)

		dec, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repo})
		testassert.NoErr(t, err)
		testassert.False(t, dec.Plan.WillStartLocalServer)

		_, runErr := RunAuto(t.Context(), *dec.Plan, AutoRunOptions{})
		var stepErr *AutoStepError
		testassert.True(t, errors.As(runErr, &stepErr), "expected AutoStepError, got %v", runErr)
		testassert.Eq(t, stepErr.Step, "server")
		testassert.Eq(t, spawns.Load(), int32(0), "overlay URL override must not start registered service")

		_, defStatErr := os.Stat(defaultDataDir)
		testassert.True(t, os.IsNotExist(defStatErr), "default data dir must not be created on overlay URL override")
	})
}

func TestRunAutoMSIXUnregisteredPreservesStandaloneAndDoesNotAutoRegister(t *testing.T) {
	home, cfgPath, clientHome := isolateMigrateEnv(t)
	install.SetPackagedForTest(t, true)

	addr := reserveLoopbackAddr(t)
	targetURL := "http://" + addr
	writeTestScopeConfig(t, cfgPath, targetURL, "")

	defaultDataDir, err := servicectl.DataDir("")
	testassert.NoErr(t, err)

	mgr, starts, _ := newRealMSIXTestManager(t, home, clientHome)
	svcinstall.UseMSIXForTest(t, mgr)
	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = servicectl.Controller{Unmanaged: true, Timeout: 5 * time.Second}.Stop(stopCtx, targetURL)
	})

	repo := filepath.Join(home, "works", "msix-unregistered-app")
	initGitRepoWithOrigin(t, repo, "https://github.com/acme/msix-unregistered-app.git")
	writeV1Card(t, filepath.Join(repo, "kanban"), "todo", "20261229-msix-standalone-task", "Standalone import when unregistered.")

	dec, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repo})
	testassert.NoErr(t, err)
	testassert.Eq(t, dec.Status, AutoImportNeeded)
	testassert.True(t, dec.Plan.WillStartLocalServer)
	testassert.False(t, dec.Plan.WillRegisterServices)

	res, err := RunAuto(t.Context(), *dec.Plan, AutoRunOptions{})
	testassert.NoErr(t, err)
	testassert.Eq(t, starts.Load(), int32(0), "unregistered MSIX must not spawn managed supervisor")
	testassert.Eq(t, res.Tasks, 1)

	st, err := mgr.InspectRole(t.Context(), svcinstall.KindServer)
	testassert.NoErr(t, err)
	testassert.False(t, st.Registered, "auto-import must not register MSIX services")

	projects, err := server.ListProjectsOffline(defaultDataDir)
	testassert.NoErr(t, err)
	testassert.Len(t, projects, 1)
	testassert.Eq(t, projects[0].Name, "msix-unregistered-app")
}

func TestRunAutoAndExplicitMigratePreserveRunningLocalAndRemoteSelection(t *testing.T) {
	t.Run("explicit migrate --from keeps MSIX managed selection", func(t *testing.T) {
		home, cfgPath, clientHome := isolateMigrateEnv(t)
		install.SetPackagedForTest(t, true)

		addr := reserveLoopbackAddr(t)
		targetURL := "http://" + addr
		baseCfg := config.DefaultConfig()
		baseCfg.WelcomeComplete = true
		baseCfg.Server.URL = targetURL
		rawCfg, err := json.Marshal(baseCfg)
		testassert.NoErr(t, err)
		testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

		defaultDataDir, err := servicectl.DataDir("")
		testassert.NoErr(t, err)
		customDataDir := filepath.Join(home, "custom-explicit-data")
		testassert.NoErr(t, os.MkdirAll(customDataDir, 0o700))

		mgr, starts, _ := newRealMSIXTestManager(t, home, clientHome)
		svcinstall.UseMSIXForTest(t, mgr)
		t.Cleanup(func() {
			stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = servicectl.Controller{Unmanaged: true, Timeout: 5 * time.Second}.Stop(stopCtx, targetURL)
		})

		_, err = mgr.InstallServer(t.Context(), svcinstall.MSIXServerConfig{
			DataDir:    customDataDir,
			Listen:     addr,
			TTL:        api.DefaultTTL.String(),
			Renew:      api.DefaultRenewInterval.String(),
			ClientHome: clientHome,
			LogPath:    filepath.Join(customDataDir, "server.log"),
		}, false)
		testassert.NoErr(t, err)

		repo := filepath.Join(home, "works", "msix-from-app")
		initGitRepoWithOrigin(t, repo, "https://github.com/acme/msix-from-app.git")
		writeV1Card(t, filepath.Join(repo, "kanban"), "todo", "20261229-msix-from-task", "Explicit migrate --from.")

		ui := &fakeUI{
			t:       t,
			selects: []string{"origin", "skip"},
			inputs:  []string{"msix-from-app"},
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
		testassert.Eq(t, starts.Load(), int32(1))

		customProjects, err := server.ListProjectsOffline(customDataDir)
		testassert.NoErr(t, err)
		testassert.Len(t, customProjects, 1)
		testassert.Eq(t, customProjects[0].Name, "msix-from-app")

		_, defStatErr := os.Stat(filepath.Join(defaultDataDir, "projects.json"))
		testassert.True(t, os.IsNotExist(defStatErr))
	})

	t.Run("already running local instance is reused without starting MSIX service", func(t *testing.T) {
		home, cfgPath, clientHome := isolateMigrateEnv(t)
		install.SetPackagedForTest(t, true)

		runningDataDir := filepath.Join(home, "running-local-data")
		_, httpSrv := startTestServer(t, runningDataDir)
		writeTestScopeConfig(t, cfgPath, httpSrv.URL, "")

		customDataDir := filepath.Join(home, "registered-stopped-data")
		testassert.NoErr(t, os.MkdirAll(customDataDir, 0o700))
		mgr, starts, _ := newRealMSIXTestManager(t, home, clientHome)
		svcinstall.UseMSIXForTest(t, mgr)
		_, err := mgr.InstallServer(t.Context(), svcinstall.MSIXServerConfig{
			DataDir:    customDataDir,
			Listen:     strings.TrimPrefix(httpSrv.URL, "http://"),
			TTL:        api.DefaultTTL.String(),
			Renew:      api.DefaultRenewInterval.String(),
			ClientHome: clientHome,
			LogPath:    filepath.Join(customDataDir, "server.log"),
		}, false)
		testassert.NoErr(t, err)

		repo := filepath.Join(home, "works", "msix-running-app")
		initGitRepoWithOrigin(t, repo, "https://github.com/acme/msix-running-app.git")
		writeV1Card(t, filepath.Join(repo, "kanban"), "todo", "20261229-running-reuse-task", "Reuse running server.")

		dec, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repo})
		testassert.NoErr(t, err)
		testassert.False(t, dec.Plan.WillStartLocalServer)

		res, err := RunAuto(t.Context(), *dec.Plan, AutoRunOptions{})
		testassert.NoErr(t, err)
		testassert.Eq(t, starts.Load(), int32(0), "already-running local server must not invoke MSIX start")
		testassert.Eq(t, res.Tasks, 1)

		runningProjects, err := server.ListProjectsOffline(runningDataDir)
		testassert.NoErr(t, err)
		testassert.Len(t, runningProjects, 1)
		testassert.Eq(t, runningProjects[0].Name, "msix-running-app")
	})

	t.Run("remote target does not start MSIX local service", func(t *testing.T) {
		home, cfgPath, clientHome := isolateMigrateEnv(t)
		install.SetPackagedForTest(t, true)

		remoteURL := "http://192.0.2.10:7878"
		writeTestScopeConfig(t, cfgPath, remoteURL, "")

		customDataDir := filepath.Join(home, "registered-remote-data")
		testassert.NoErr(t, os.MkdirAll(customDataDir, 0o700))
		mgr, starts, _ := newRealMSIXTestManager(t, home, clientHome)
		svcinstall.UseMSIXForTest(t, mgr)
		_, err := mgr.InstallServer(t.Context(), svcinstall.MSIXServerConfig{
			DataDir:    customDataDir,
			Listen:     reserveLoopbackAddr(t),
			TTL:        api.DefaultTTL.String(),
			Renew:      api.DefaultRenewInterval.String(),
			ClientHome: clientHome,
			LogPath:    filepath.Join(customDataDir, "server.log"),
		}, false)
		testassert.NoErr(t, err)

		repo := filepath.Join(home, "works", "msix-remote-app")
		initGitRepoWithOrigin(t, repo, "https://github.com/acme/msix-remote-app.git")
		writeV1Board(t, repo)

		dec, err := InspectAuto(t.Context(), AutoInspectOptions{Dir: repo})
		testassert.NoErr(t, err)
		testassert.False(t, dec.Plan.WillStartLocalServer)

		var gotImportTarget string
		res, err := RunAuto(t.Context(), *dec.Plan, AutoRunOptions{
			RunImport: func(_ context.Context, opts server.ImportOptions) (server.ImportOutcome, error) {
				gotImportTarget = opts.Target
				return server.ImportOutcome{Result: api.ImportResult{Tasks: 1}}, nil
			},
			RunInit: func(_ context.Context, opts remote.InitOptions) (remote.InitOutcome, error) {
				return remote.InitOutcome{ProjectName: opts.ProjectName, ServerURL: remoteURL, Binding: "origin"}, nil
			},
		})
		testassert.NoErr(t, err)
		testassert.Eq(t, starts.Load(), int32(0), "remote target must never start local MSIX server")
		testassert.Eq(t, gotImportTarget, remoteURL)
		testassert.Eq(t, res.ServerURL, remoteURL)
	})
}
