package svcinstall

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeStartupAPI struct {
	mu           sync.Mutex
	state        MSIXStartupState
	stateErr     error
	enableErr    error
	disableErr   error
	enableResult MSIXStartupState
	stateCalls   int
	enableCalls  int
	disableCalls int
}

func (f *fakeStartupAPI) State(_ context.Context, _ string) (MSIXStartupState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stateCalls++
	if f.stateErr != nil {
		return MSIXStartupUnknown, f.stateErr
	}
	return f.state, nil
}

func (f *fakeStartupAPI) Enable(_ context.Context, _ string) (MSIXStartupState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.enableCalls++
	if f.enableErr != nil {
		return MSIXStartupUnknown, f.enableErr
	}
	if f.state.DisabledBySystem() || f.state.AllowsLoginStart() {
		return f.state, nil
	}
	if f.enableResult != "" {
		f.state = f.enableResult
		return f.state, nil
	}
	f.state = MSIXStartupEnabled
	return f.state, nil
}

func (f *fakeStartupAPI) Disable(_ context.Context, taskID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.disableCalls++
	if f.disableErr != nil {
		return f.disableErr
	}
	if f.state == MSIXStartupEnabledByPolicy {
		return &MSIXStartupBlockedError{TaskID: taskID, State: f.state, Action: "disable"}
	}
	if f.state == MSIXStartupEnabled {
		f.state = MSIXStartupDisabled
	}
	return nil
}

func newTestMSIXManager(t *testing.T, pfn, exe string, api MSIXStartupAPI) (*MSIXManager, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "msix-services")
	defaultHome := filepath.Join(t.TempDir(), "client")
	mgr := &MSIXManager{
		RootDir:           root,
		PackageFamilyName: func() (string, bool) { return pfn, true },
		PackageFullName:   func() (string, bool) { return pfn + "_2.0.5.0_x64", true },
		Executable:        func() (string, error) { return exe, nil },
		DefaultClientHome: func() (string, error) { return defaultHome, nil },
		StartupAPI:        api,
		Backoff: MSIXBackoffPolicy{
			InitialBackoff:         10 * time.Millisecond,
			MaxBackoff:             30 * time.Millisecond,
			MaxConsecutiveFailures: 3,
			StableUptime:           time.Second,
			ControlPollInterval:    5 * time.Millisecond,
			GracefulStopTimeout:    50 * time.Millisecond,
		},
		StopWaitTimeout: 2 * time.Second,
	}
	return mgr, root
}

func sampleMSIXConfigs(t *testing.T) (MSIXServerConfig, MSIXWorkerConfig) {
	t.Helper()
	base := t.TempDir()
	srvDir := filepath.Join(base, "server-data")
	clientHome := filepath.Join(base, "client-home")
	srv := MSIXServerConfig{
		DataDir:    srvDir,
		Listen:     "127.0.0.1:17878",
		TTL:        "1m30s",
		Renew:      "30s",
		ClientHome: clientHome,
		LogPath:    filepath.Join(srvDir, "server.log"),
	}
	wrk := MSIXWorkerConfig{
		ClientHome: clientHome,
		LogPath:    filepath.Join(clientHome, "worker.log"),
	}
	return srv, wrk
}

func TestMSIXManagerFourRoleCombinationsAndIsolation(t *testing.T) {
	api := &fakeStartupAPI{state: MSIXStartupDisabled}
	exe := filepath.Join(t.TempDir(), "pkg-v1", "kander.exe")
	mgr, root := newTestMSIXManager(t, "Kander.LocalTest_abc123", exe, api)
	srvCfg, wrkCfg := sampleMSIXConfigs(t)
	ctx := t.Context()

	statuses, err := mgr.Inspect(ctx, nil)
	if err != nil || len(statuses) != 2 {
		t.Fatalf("initial inspect: %+v %v", statuses, err)
	}
	for _, st := range statuses {
		if st.Registered || st.LoginStartAllowed || !st.StartupSynced || st.StartupState != MSIXStartupDisabled {
			t.Fatalf("unexpected initial status for %s: %+v", st.Kind, st)
		}
	}

	resSrv, err := mgr.InstallServer(ctx, srvCfg, false)
	if err != nil || !resSrv.Changed || resSrv.StartupState != MSIXStartupEnabled || !resSrv.StartupSynced {
		t.Fatalf("install server: %+v %v", resSrv, err)
	}
	if api.enableCalls != 1 {
		t.Fatalf("enableCalls=%d want 1", api.enableCalls)
	}
	stSrv, err := mgr.InspectRole(ctx, KindServer)
	if err != nil || !stSrv.Registered || !stSrv.LoginStartAllowed || !stSrv.StartupSynced {
		t.Fatalf("inspect server: %+v %v", stSrv, err)
	}
	stWrk, err := mgr.InspectRole(ctx, KindWorker)
	if err != nil || stWrk.Registered || stWrk.LoginStartAllowed {
		t.Fatalf("inspect worker while server-only: %+v %v", stWrk, err)
	}

	resWrk, err := mgr.InstallWorker(ctx, wrkCfg, false)
	if err != nil || !resWrk.Changed || resWrk.StartupState != MSIXStartupEnabled || !resWrk.StartupSynced {
		t.Fatalf("install worker: %+v %v", resWrk, err)
	}
	if api.enableCalls != 1 {
		t.Fatalf("shared startup task should not call Enable again: %d", api.enableCalls)
	}

	rmSrv, err := mgr.RemoveRole(ctx, KindServer)
	if err != nil || !rmSrv.Removed || !rmSrv.OtherRoleActive || rmSrv.StartupState != MSIXStartupEnabled {
		t.Fatalf("remove server with worker active: %+v %v", rmSrv, err)
	}
	if api.disableCalls != 0 {
		t.Fatalf("shared startup task must remain enabled while worker stays: disableCalls=%d", api.disableCalls)
	}
	stWrk, err = mgr.InspectRole(ctx, KindWorker)
	if err != nil || !stWrk.Registered || stWrk.Worker == nil || *stWrk.Worker != wrkCfg || !stWrk.LoginStartAllowed {
		t.Fatalf("worker config must survive server removal: %+v %v", stWrk, err)
	}

	rmWrk, err := mgr.RemoveRole(ctx, KindWorker)
	if err != nil || !rmWrk.Removed || rmWrk.OtherRoleActive || rmWrk.StartupState != MSIXStartupDisabled || !rmWrk.StartupSynced {
		t.Fatalf("remove last role worker: %+v %v", rmWrk, err)
	}
	if api.disableCalls != 1 {
		t.Fatalf("disableCalls=%d want 1", api.disableCalls)
	}

	otherAPI := &fakeStartupAPI{state: MSIXStartupDisabled}
	otherMgr := &MSIXManager{
		RootDir:           root,
		PackageFamilyName: func() (string, bool) { return "dualface.Kander_prod999", true },
		Executable:        func() (string, error) { return exe, nil },
		DefaultClientHome: mgr.DefaultClientHome,
		StartupAPI:        otherAPI,
	}
	if _, err := mgr.InstallWorker(ctx, wrkCfg, false); err != nil {
		t.Fatal(err)
	}
	otherStatus, err := otherMgr.InspectRole(ctx, KindWorker)
	if err != nil || otherStatus.Registered {
		t.Fatalf("other package family saw test package role: %+v %v", otherStatus, err)
	}
}

func TestMSIXManagerRespectsUserAndPolicyDisabledStates(t *testing.T) {
	ctx := t.Context()
	srvCfg, _ := sampleMSIXConfigs(t)
	exe := filepath.Join(t.TempDir(), "kander.exe")

	for _, tc := range []struct {
		name       string
		state      MSIXStartupState
		wantReason string
	}{
		{"disabled by user", MSIXStartupDisabledByUser, "user"},
		{"disabled by policy", MSIXStartupDisabledByPolicy, "policy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := &fakeStartupAPI{state: tc.state}
			mgr, _ := newTestMSIXManager(t, "Kander.LocalTest_abc123", exe, api)

			_, err := mgr.InstallServer(ctx, srvCfg, false)
			var blocked *MSIXStartupBlockedError
			if !errors.As(err, &blocked) || blocked.State != tc.state {
				t.Fatalf("expected MSIXStartupBlockedError(%s), got %v", tc.state, err)
			}
			if api.enableCalls != 0 {
				t.Fatalf("must not attempt Enable when %s: enableCalls=%d", tc.state, api.enableCalls)
			}

			api.state = MSIXStartupDisabled
			if _, err := mgr.InstallServer(ctx, srvCfg, false); err != nil {
				t.Fatal(err)
			}
			api.state = tc.state
			st, err := mgr.InspectRole(ctx, KindServer)
			if err != nil {
				t.Fatal(err)
			}
			if !st.Registered || st.LoginStartAllowed || st.StartupState != tc.state || st.StartupBlockedReason != tc.wantReason {
				t.Fatalf("inspect under %s: %+v", tc.state, st)
			}

			rm, err := mgr.RemoveRole(ctx, KindServer)
			if err != nil || !rm.Removed || rm.StartupState != tc.state {
				t.Fatalf("remove under %s: %+v %v", tc.state, rm, err)
			}
			if api.disableCalls != 0 {
				t.Fatalf("remove must not call Disable when already %s: disableCalls=%d", tc.state, api.disableCalls)
			}
		})
	}

	t.Run("enabled by policy blocks disable without false success", func(t *testing.T) {
		api := &fakeStartupAPI{state: MSIXStartupEnabledByPolicy}
		mgr, _ := newTestMSIXManager(t, "Kander.LocalTest_abc123", exe, api)
		res, err := mgr.InstallServer(ctx, srvCfg, false)
		if err != nil || !res.StartupSynced || res.StartupState != MSIXStartupEnabledByPolicy {
			t.Fatalf("install under EnabledByPolicy: %+v %v", res, err)
		}
		if api.enableCalls != 0 {
			t.Fatalf("Enable should not be called when EnabledByPolicy: %d", api.enableCalls)
		}
		rm, err := mgr.RemoveRole(ctx, KindServer)
		var blocked *MSIXStartupBlockedError
		if !errors.As(err, &blocked) || blocked.State != MSIXStartupEnabledByPolicy || !rm.Removed || rm.StartupSynced {
			t.Fatalf("remove under EnabledByPolicy: %+v %v", rm, err)
		}
	})

	t.Run("unpackaged caller refused", func(t *testing.T) {
		mgr := &MSIXManager{
			RootDir:           filepath.Join(t.TempDir(), "msix-services"),
			PackageFamilyName: func() (string, bool) { return "", false },
		}
		_, err := mgr.InstallServer(ctx, srvCfg, false)
		var notPkg *MSIXNotPackagedError
		if !errors.As(err, &notPkg) {
			t.Fatalf("expected MSIXNotPackagedError, got %v", err)
		}
	})
}

func TestMSIXManagerCrossVersionPathRecoveryAndNoOldPathPersisted(t *testing.T) {
	ctx := t.Context()
	api := &fakeStartupAPI{state: MSIXStartupDisabled}
	v1Exe := filepath.Join(t.TempDir(), "WindowsApps", "dualface.Kander_2.0.5.0_x64", "kander.exe")
	v2Exe := filepath.Join(t.TempDir(), "WindowsApps", "dualface.Kander_2.0.6.0_x64", "kander.exe")
	mgrV1, root := newTestMSIXManager(t, "dualface.Kander_8cvcfdf1nqqrt", v1Exe, api)
	srvCfg, wrkCfg := sampleMSIXConfigs(t)

	if _, err := mgrV1.InstallServer(ctx, srvCfg, false); err != nil {
		t.Fatal(err)
	}
	if _, err := mgrV1.InstallWorker(ctx, wrkCfg, false); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(filepath.Join(root, "dualface.Kander_8cvcfdf1nqqrt", msixStoreFileName))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Contains(text, "2.0.5.0") || strings.Contains(text, "WindowsApps") || strings.Contains(text, "executable") {
		t.Fatalf("persisted store must not depend on old package path:\n%s", text)
	}

	var spawned []string
	mgrV2 := &MSIXManager{
		RootDir:           root,
		PackageFamilyName: func() (string, bool) { return "dualface.Kander_8cvcfdf1nqqrt", true },
		PackageFullName:   func() (string, bool) { return "dualface.Kander_2.0.6.0_x64__8cvcfdf1nqqrt", true },
		Executable:        func() (string, error) { return v2Exe, nil },
		DefaultClientHome: mgrV1.DefaultClientHome,
		StartupAPI:        api,
		SupervisorSpawner: func(_ context.Context, executable string, kind Kind, _ uint64) error {
			spawned = append(spawned, string(kind)+":"+executable)
			return nil
		},
	}

	statuses, err := mgrV2.Inspect(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range statuses {
		if !st.Registered || st.Spec == nil || st.Spec.Executable != v2Exe {
			t.Fatalf("upgraded inspect did not rebuild executable for %s: %+v", st.Kind, st)
		}
		if st.Kind == KindServer {
			wantArgs := []string{"server", "start", "--foreground", "--data", srvCfg.DataDir, "--listen", srvCfg.Listen, "--ttl", srvCfg.TTL, "--renew", srvCfg.Renew}
			if !slices.Equal(st.Spec.Args, wantArgs) || st.Spec.ClientHome != srvCfg.ClientHome || st.Spec.LogPath != srvCfg.LogPath {
				t.Fatalf("upgraded server spec mismatch: %+v", st.Spec)
			}
		}
		if st.Kind == KindWorker {
			if !slices.Equal(st.Spec.Args, []string{"worker"}) || st.Spec.ClientHome != wrkCfg.ClientHome || st.Spec.LogPath != wrkCfg.LogPath {
				t.Fatalf("upgraded worker spec mismatch: %+v", st.Spec)
			}
		}
	}

	rep, err := mgrV2.StartupLogin(ctx)
	if err != nil || !rep.Configured || len(spawned) != 2 {
		t.Fatalf("upgraded startup login: rep=%+v spawned=%v err=%v", rep, spawned, err)
	}
	if !slices.Equal(spawned, []string{"server:" + v2Exe, "worker:" + v2Exe}) {
		t.Fatalf("spawned=%v want v2 exe for both roles", spawned)
	}
}

func TestMSIXManagerRejectsCorruptAndDisallowedConfigurations(t *testing.T) {
	ctx := t.Context()
	exe := filepath.Join(t.TempDir(), "kander.exe")
	pfn := "Kander.LocalTest_abc123"
	srvCfg, _ := sampleMSIXConfigs(t)

	badPayloads := []struct {
		name string
		body string
	}{
		{"empty file", ""},
		{"corrupt json", `{"schema": 1`},
		{"trailing garbage", `{"schema":1,"package_family_name":"Kander.LocalTest_abc123","task_id":"KanderServicesStartup","roles":{}} extra`},
		{"unknown schema", `{"schema":99,"package_family_name":"Kander.LocalTest_abc123","task_id":"KanderServicesStartup","roles":{}}`},
		{"wrong pfn", `{"schema":1,"package_family_name":"Other.App_zzz","task_id":"KanderServicesStartup","roles":{}}`},
		{"wrong task id", `{"schema":1,"package_family_name":"Kander.LocalTest_abc123","task_id":"OtherTask","roles":{}}`},
		{"unknown role", `{"schema":1,"package_family_name":"Kander.LocalTest_abc123","task_id":"KanderServicesStartup","roles":{"shell":{"log_path":"/tmp/x.log"}}}`},
		{"arbitrary executable top-level", `{"schema":1,"package_family_name":"Kander.LocalTest_abc123","task_id":"KanderServicesStartup","executable":"C:\\evil.exe","roles":{}}`},
		{"arbitrary command in worker", `{"schema":1,"package_family_name":"Kander.LocalTest_abc123","task_id":"KanderServicesStartup","roles":{"worker":{"log_path":"/tmp/w.log","args":["doctor"]}}}`},
		{"arbitrary executable in server", `{"schema":1,"package_family_name":"Kander.LocalTest_abc123","task_id":"KanderServicesStartup","roles":{"server":{"data_dir":"/tmp/d","listen":"127.0.0.1:7878","ttl":"90s","renew":"30s","log_path":"/tmp/s.log","executable":"/bin/sh"}}}`},
		{"invalid renew >= ttl", `{"schema":1,"package_family_name":"Kander.LocalTest_abc123","task_id":"KanderServicesStartup","roles":{"server":{"data_dir":"/tmp/d","listen":"127.0.0.1:7878","ttl":"30s","renew":"30s","log_path":"/tmp/s.log"}}}`},
		{"invalid listen", `{"schema":1,"package_family_name":"Kander.LocalTest_abc123","task_id":"KanderServicesStartup","roles":{"server":{"data_dir":"/tmp/d","listen":"not-a-host-port","ttl":"90s","renew":"30s","log_path":"/tmp/s.log"}}}`},
		{"relative data dir", `{"schema":1,"package_family_name":"Kander.LocalTest_abc123","task_id":"KanderServicesStartup","roles":{"server":{"data_dir":"relative/data","listen":"127.0.0.1:7878","ttl":"90s","renew":"30s","log_path":"/tmp/s.log"}}}`},
	}

	for _, tc := range badPayloads {
		t.Run(tc.name, func(t *testing.T) {
			api := &fakeStartupAPI{state: MSIXStartupEnabled}
			mgr, root := newTestMSIXManager(t, pfn, exe, api)
			dir := filepath.Join(root, pfn)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, msixStoreFileName), []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			var spawned int
			mgr.SupervisorSpawner = func(context.Context, string, Kind, uint64) error {
				spawned++
				return nil
			}
			_, err := mgr.StartupLogin(ctx)
			var cfgErr *MSIXConfigError
			if !errors.As(err, &cfgErr) {
				t.Fatalf("StartupLogin expected MSIXConfigError, got %v", err)
			}
			if spawned != 0 {
				t.Fatalf("StartupLogin spawned %d processes on invalid config", spawned)
			}
			if _, err := mgr.InstallServer(ctx, srvCfg, false); !errors.As(err, &cfgErr) {
				t.Fatalf("InstallServer expected MSIXConfigError, got %v", err)
			}
			st, err := mgr.InspectRole(ctx, KindServer)
			if err != nil || st.ConfigError == "" || st.LoginStartAllowed {
				t.Fatalf("InspectRole should report ConfigError: %+v %v", st, err)
			}
		})
	}

	if runtime.GOOS != "windows" {
		t.Run("symlink store refused", func(t *testing.T) {
			api := &fakeStartupAPI{state: MSIXStartupEnabled}
			mgr, root := newTestMSIXManager(t, pfn, exe, api)
			dir := filepath.Join(root, pfn)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(t.TempDir(), "outside.json")
			if err := os.WriteFile(outside, []byte(`{"schema":1,"package_family_name":"Kander.LocalTest_abc123","task_id":"KanderServicesStartup","roles":{}}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(dir, msixStoreFileName)); err != nil {
				t.Skip("symlink unavailable:", err)
			}
			_, err := mgr.StartupLogin(ctx)
			var cfgErr *MSIXConfigError
			if !errors.As(err, &cfgErr) {
				t.Fatalf("expected MSIXConfigError for symlink store, got %v", err)
			}
		})
	}
}

func TestMSIXManagerPartialFailureInspectionAndConvergence(t *testing.T) {
	ctx := t.Context()
	exe := filepath.Join(t.TempDir(), "kander.exe")
	srvCfg, _ := sampleMSIXConfigs(t)

	t.Run("save write failure does not enable startup task and retry converges", func(t *testing.T) {
		api := &fakeStartupAPI{state: MSIXStartupDisabled}
		mgr, _ := newTestMSIXManager(t, "Kander.LocalTest_abc123", exe, api)
		mgr.WriteStoreFile = func(string, string, string, bool) error {
			return errors.New("disk write interrupted")
		}
		if _, err := mgr.InstallServer(ctx, srvCfg, false); err == nil {
			t.Fatal("expected write failure")
		}
		if api.enableCalls != 0 {
			t.Fatalf("Enable must not run when save fails: enableCalls=%d", api.enableCalls)
		}
		mgr.WriteStoreFile = nil
		res, err := mgr.InstallServer(ctx, srvCfg, false)
		if err != nil || !res.StartupSynced || res.StartupState != MSIXStartupEnabled {
			t.Fatalf("retry install failed to converge: %+v %v", res, err)
		}
	})

	t.Run("enable API failure surfaces drift and retry converges", func(t *testing.T) {
		api := &fakeStartupAPI{state: MSIXStartupDisabled, enableErr: errors.New("winrt transient failure")}
		mgr, _ := newTestMSIXManager(t, "Kander.LocalTest_abc123", exe, api)
		res, err := mgr.InstallServer(ctx, srvCfg, false)
		if err == nil || res.StartupSynced {
			t.Fatalf("expected error without false success: %+v %v", res, err)
		}
		st, inspectErr := mgr.InspectRole(ctx, KindServer)
		if inspectErr != nil || !st.Registered || st.StartupSynced || st.LoginStartAllowed || st.StartupBlockedReason != "not_enabled" {
			t.Fatalf("inspect should expose unsynced split state: %+v %v", st, inspectErr)
		}
		api.enableErr = nil
		res2, err := mgr.InstallServer(ctx, srvCfg, false)
		if err != nil || !res2.StartupSynced || res2.StartupState != MSIXStartupEnabled {
			t.Fatalf("retry install did not converge: %+v %v", res2, err)
		}
	})

	t.Run("disable API failure after removing last role converges on retry and login starts nothing", func(t *testing.T) {
		api := &fakeStartupAPI{state: MSIXStartupDisabled}
		mgr, _ := newTestMSIXManager(t, "Kander.LocalTest_abc123", exe, api)
		if _, err := mgr.InstallServer(ctx, srvCfg, false); err != nil {
			t.Fatal(err)
		}
		api.disableErr = errors.New("winrt disable timeout")
		rm, err := mgr.RemoveRole(ctx, KindServer)
		if err == nil || !rm.Removed || rm.StartupSynced {
			t.Fatalf("expected disable error without false success: %+v %v", rm, err)
		}
		st, err := mgr.InspectRole(ctx, KindServer)
		if err != nil || st.Registered || st.StartupSynced || st.StartupState != MSIXStartupEnabled {
			t.Fatalf("inspect should expose leftover enabled task: %+v %v", st, err)
		}
		var spawned int
		mgr.SupervisorSpawner = func(context.Context, string, Kind, uint64) error {
			spawned++
			return nil
		}
		rep, err := mgr.StartupLogin(ctx)
		if err != nil || rep.Configured || spawned != 0 {
			t.Fatalf("StartupLogin with empty roles must start nothing: %+v spawned=%d err=%v", rep, spawned, err)
		}
		api.disableErr = nil
		rm2, err := mgr.RemoveRole(ctx, KindServer)
		if err != nil || !rm2.StartupSynced || rm2.StartupState != MSIXStartupDisabled {
			t.Fatalf("retry RemoveRole did not converge: %+v %v", rm2, err)
		}
	})

	t.Run("state API error reported truthfully by inspect", func(t *testing.T) {
		api := &fakeStartupAPI{stateErr: errors.New("winrt rpc error")}
		mgr, _ := newTestMSIXManager(t, "Kander.LocalTest_abc123", exe, api)
		st, err := mgr.InspectRole(ctx, KindServer)
		if err != nil {
			t.Fatal(err)
		}
		if st.StartupState != MSIXStartupUnknown || st.StartupError == "" || st.StartupBlockedReason != "api_error" || st.StartupSynced || st.LoginStartAllowed {
			t.Fatalf("unexpected inspect on API error: %+v", st)
		}
	})
}

func TestMSIXManagerStartupLoginUnconfiguredDoesNothing(t *testing.T) {
	api := &fakeStartupAPI{state: MSIXStartupDisabled}
	exe := filepath.Join(t.TempDir(), "kander.exe")
	mgr, root := newTestMSIXManager(t, "Kander.LocalTest_abc123", exe, api)
	var spawned int
	mgr.SupervisorSpawner = func(context.Context, string, Kind, uint64) error {
		spawned++
		return nil
	}
	rep, err := mgr.StartupLogin(t.Context())
	if err != nil || rep.Configured || len(rep.Roles) != 0 || spawned != 0 {
		t.Fatalf("unconfigured startup login: rep=%+v spawned=%d err=%v", rep, spawned, err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "Kander.LocalTest_abc123")); !os.IsNotExist(statErr) {
		t.Fatalf("unconfigured StartupLogin should not create state dir: %v", statErr)
	}
}
