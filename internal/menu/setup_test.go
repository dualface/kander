package menu

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/install/installtest"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicecmd"
	"github.com/dualface/kander/v2/internal/svcinstall"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/version"
)

// setupEnv is an isolated home for the install steps: temporary HOME, client home, and config, a
// running version, no service manager, and no host scan unless a test says otherwise.
type setupEnv struct {
	home, client string
	paths        config.InstallPaths
}

func newSetupEnv(t *testing.T) setupEnv {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	installtest.IsolateAgentConfigEnv(t)
	client := filepath.Join(t.TempDir(), "client")
	t.Setenv(remote.EnvClientHome, client)
	t.Setenv(config.EnvConfig, filepath.Join(home, ".config", "kander", "config.json"))
	t.Chdir(t.TempDir())
	oldVersion := version.Version
	version.Version = "2.0.0-beta.4"
	oldAvailable, oldHost := serviceManagerAvailable, setupHost
	serviceManagerAvailable = func(context.Context) error { return errors.New("no service manager in tests") }
	setupHost = func(string, SetupSource, *SetupResult) {}
	t.Cleanup(func() {
		version.Version = oldVersion
		serviceManagerAvailable, setupHost = oldAvailable, oldHost
	})
	paths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	return setupEnv{home: home, client: client, paths: paths}
}

func (e setupEnv) rule(name string) string {
	return filepath.Join(e.paths.RulesDir, filepath.FromSlash(name))
}

func recordsWith(files []FileRecord, op FileOp) []FileRecord {
	var out []FileRecord
	for _, f := range files {
		if f.Op == op {
			out = append(out, f)
		}
	}
	return out
}

func findRecord(files []FileRecord, path string) (FileRecord, bool) {
	for _, f := range files {
		if f.Path == path {
			return f, true
		}
	}
	return FileRecord{}, false
}

// One run of the steps records every file it touched: created, deleted, updated, and unchanged.
func TestInstallStepsRecordEveryFileOperation(t *testing.T) {
	env := newSetupEnv(t)
	if first := RunInstallSteps(SetupOptions{Source: SetupDoctor}); len(first.Failures) > 0 {
		t.Fatalf("first run failed: %v", first.Failures)
	}
	testassert.NoErr(t, os.Remove(env.rule("KANDER-GIT-RULES.md")))
	testassert.NoErr(t, os.WriteFile(env.rule("KANDER-CODE-RULES.md"), []byte("edited locally\n"), 0o644))
	legacy := filepath.Join(filepath.Dir(env.paths.RulesDir), "KANDER-AGENTS.md")
	testassert.NoErr(t, os.WriteFile(legacy, []byte("legacy"), 0o644))
	result := RunInstallSteps(SetupOptions{Source: SetupDoctor})
	testassert.False(t, len(result.Failures) > 0, "failures: %v", result.Failures)
	for _, op := range []FileOp{FileCreate, FileDelete, FileUpdate, FileKeep} {
		testassert.NotEq(t, len(recordsWith(result.Files, op)), 0, "no %s record in %+v", op, result.Files)
	}
	if f, ok := findRecord(result.Files, env.rule("KANDER-GIT-RULES.md")); !ok || f.Op != FileCreate {
		t.Fatalf("restored rule: %+v %v", f, ok)
	}
	if f, ok := findRecord(result.Files, legacy); !ok || f.Op != FileDelete {
		t.Fatalf("legacy rule: %+v %v", f, ok)
	}
	if f, ok := findRecord(result.Files, env.rule("KANDER-BASE-RULES.md")); !ok || f.Op != FileKeep {
		t.Fatalf("unchanged rule: %+v %v", f, ok)
	}
	testassert.True(t, result.Completed, "a run without failures did not record the version")
}

// A locally modified rule file is backed up before it is replaced; the backup holds the modified
// content and its record is a creation.
func TestInstallStepsBackUpAModifiedRuleBeforeReplacingIt(t *testing.T) {
	env := newSetupEnv(t)
	RunInstallSteps(SetupOptions{Source: SetupDoctor})
	modified := env.rule("KANDER-CODE-RULES.md")
	testassert.NoErr(t, os.WriteFile(modified, []byte("edited locally\n"), 0o644))
	result := RunInstallSteps(SetupOptions{Source: SetupDoctor})
	var backup FileRecord
	for _, f := range result.Files {
		if strings.HasPrefix(f.Path, modified+".backup-") {
			backup = f
		}
	}
	testassert.NotEq(t, backup.Path, "", "no backup record: %+v", result.Files)
	testassert.Eq(t, backup.Op, FileCreate, "backup op=%s", backup.Op)
	if data, err := os.ReadFile(backup.Path); err != nil || string(data) != "edited locally\n" {
		t.Fatalf("backup=%q %v", data, err)
	}
	if f, ok := findRecord(result.Files, modified); !ok || f.Op != FileUpdate {
		t.Fatalf("replaced rule: %+v %v", f, ok)
	}
	if data, _ := os.ReadFile(modified); string(data) == "edited locally\n" {
		t.Fatal("the modified rule file was not replaced")
	}
}

// Install writes the server it chose into config.json; a local server gets a loopback server.url.
func TestInstallStepsWriteTheLocalServerURL(t *testing.T) {
	newSetupEnv(t)
	server := ServerChoice{Mode: ServerModeLocal, Listen: "[::]:7979", URL: install.LocalServerURL("[::]:7979")}
	result := RunInstallSteps(SetupOptions{Source: SetupInstall, Language: "ja", Server: server})
	testassert.False(t, len(result.Failures) > 0, "failures: %v", result.Failures)
	cfg, err := config.LoadScope(false)
	testassert.NoErr(t, err)
	testassert.False(t, cfg.Server.URL != "http://127.0.0.1:7979" || cfg.Language != "ja", "server.url=%q language=%q", cfg.Server.URL, cfg.Language)
}

// fakeServices replaces the service manager, the processes, and the server of the service step.
type fakeServices struct {
	installed []svcinstall.Kind
	stopped   []svcinstall.Kind
	defined   map[svcinstall.Kind]bool
	worker    []processVersion
	server    []processVersion
}

func stubServices(t *testing.T, f *fakeServices) {
	t.Helper()
	saved := []any{serviceManagerAvailable, lookupService, installService, readWorkerProcess, readServerProcess, stopWorkerProcess, stopServerProcess, probeServer}
	serviceManagerAvailable = func(context.Context) error { return nil }
	lookupService = func(_ context.Context, kind svcinstall.Kind) (svcinstall.Installed, bool, error) {
		if f.defined[kind] {
			return svcinstall.Installed{Kind: kind, Managed: true, Location: "/units/kander-" + string(kind) + ".service"}, true, nil
		}
		return svcinstall.Installed{}, false, nil
	}
	installService = func(_ context.Context, kind svcinstall.Kind, _ servicecmd.ServerOptions) (servicecmd.InstallResult, error) {
		f.installed = append(f.installed, kind)
		return servicecmd.InstallResult{Service: string(kind), Manager: "systemd", Location: "/units/kander-" + string(kind) + ".service"}, nil
	}
	next := func(list *[]processVersion) processVersion {
		if len(*list) == 0 {
			return processVersion{}
		}
		p := (*list)[0]
		if len(*list) > 1 {
			*list = (*list)[1:]
		}
		return p
	}
	readWorkerProcess = func() processVersion { return next(&f.worker) }
	readServerProcess = func(string) processVersion { return next(&f.server) }
	stopWorkerProcess = func(context.Context) error { f.stopped = append(f.stopped, svcinstall.KindWorker); return nil }
	stopServerProcess = func(context.Context, string) error { f.stopped = append(f.stopped, svcinstall.KindServer); return nil }
	probeServer = func(string) (api.VersionInfo, error) {
		return api.VersionInfo{Protocol: api.ProtocolVersion, ServerVersion: "2.0.0-beta.4"}, nil
	}
	t.Cleanup(func() {
		serviceManagerAvailable = saved[0].(func(context.Context) error)
		lookupService = saved[1].(func(context.Context, svcinstall.Kind) (svcinstall.Installed, bool, error))
		installService = saved[2].(func(context.Context, svcinstall.Kind, servicecmd.ServerOptions) (servicecmd.InstallResult, error))
		readWorkerProcess = saved[3].(func() processVersion)
		readServerProcess = saved[4].(func(string) processVersion)
		stopWorkerProcess = saved[5].(func(context.Context) error)
		stopServerProcess = saved[6].(func(context.Context, string) error)
		probeServer = saved[7].(func(string) (api.VersionInfo, error))
	})
}

var (
	thisHostServer = ServerChoice{Mode: ServerModeLocal, Listen: "127.0.0.1:7878", URL: "http://127.0.0.1:7878"}
	otherServer    = ServerChoice{Mode: ServerModeRemote, URL: "http://lab5900:7878"}
)

func TestServiceStepInstallsServerAndWorkerForALocalServer(t *testing.T) {
	f := &fakeServices{}
	stubServices(t, f)
	var r SetupResult
	setupServices(thisHostServer, &r)
	testassert.True(t, slices.Equal(f.installed, []svcinstall.Kind{svcinstall.KindServer, svcinstall.KindWorker}), "installed=%v", f.installed)
}

func TestServiceStepInstallsOnlyTheWorkerForARemoteServer(t *testing.T) {
	f := &fakeServices{}
	stubServices(t, f)
	var r SetupResult
	setupServices(otherServer, &r)
	testassert.True(t, slices.Equal(f.installed, []svcinstall.Kind{svcinstall.KindWorker}), "installed=%v", f.installed)
}

// A local server service stays when the configuration names another server: it is reported as
// unused, with the command that removes it.
func TestServiceStepKeepsAnUnusedLocalServerService(t *testing.T) {
	f := &fakeServices{defined: map[svcinstall.Kind]bool{svcinstall.KindServer: true}}
	stubServices(t, f)
	var r SetupResult
	var outcomes []ServiceOutcome
	lines := CaptureReport(func() {
		outcomes = setupServices(otherServer, &r)
		reportServiceOutcomes(outcomes)
	})
	testassert.False(t, slices.Contains(f.installed, svcinstall.KindServer) || slices.Contains(f.stopped, svcinstall.KindServer), "the local server service was changed: installed=%v stopped=%v", f.installed, f.stopped)
	text := reportText(lines)
	testassert.False(t, !strings.Contains(text, config.Text("setup.server_retained")) || !strings.Contains(text, "kander service uninstall server"), "report:\n%s", text)
}

func TestServiceStepRestartsAnOldWorker(t *testing.T) {
	for _, old := range []string{"2.0.0-dev+8df9c3d", "2.0.0-beta.3"} {
		t.Run(old, func(t *testing.T) {
			oldVersion := version.Version
			version.Version = "2.0.0-beta.4"
			t.Cleanup(func() { version.Version = oldVersion })
			f := &fakeServices{
				defined: map[svcinstall.Kind]bool{svcinstall.KindWorker: true},
				worker:  []processVersion{{Running: true, Version: old, PID: 343061}, {Running: true, Version: "2.0.0-beta.4", PID: 412873}},
			}
			stubServices(t, f)
			var r SetupResult
			var outcomes []ServiceOutcome
			lines := CaptureReport(func() {
				outcomes = setupServices(otherServer, &r)
				reportServiceOutcomes(outcomes)
			})
			if !slices.Equal(f.stopped, []svcinstall.Kind{svcinstall.KindWorker}) || !outcomes[1].Restarted {
				t.Fatalf("stopped=%v outcome=%+v", f.stopped, outcomes[1])
			}
			text := reportText(lines)
			for _, want := range []string{old + " (pid 343061)", "2.0.0-beta.4 (pid 412873)"} {
				testassert.Contains(t, text, want, "report misses %q:\n%s", want, text)
			}
		})
	}
}

// A worker newer than this binary is never downgraded: no stop, a version warning.
func TestServiceStepLeavesANewerWorker(t *testing.T) {
	oldVersion := version.Version
	version.Version = "2.0.0-beta.4"
	t.Cleanup(func() { version.Version = oldVersion })
	f := &fakeServices{worker: []processVersion{{Running: true, Version: "2.0.0-beta.5", PID: 7}}}
	stubServices(t, f)
	var r SetupResult
	var healthy bool
	lines := CaptureReport(func() { healthy = reportServiceOutcomes(setupServices(otherServer, &r)) })
	testassert.False(t, len(f.stopped) != 0 || slices.Contains(f.installed, svcinstall.KindWorker), "a newer worker was touched: stopped=%v installed=%v", f.stopped, f.installed)
	if healthy || !strings.Contains(reportText(lines), "2.0.0-beta.5") {
		t.Fatalf("healthy=%v report:\n%s", healthy, reportText(lines))
	}
}

// The version refresh runs the steps but never touches a service.
func TestRefreshStepsLeaveTheServicesAlone(t *testing.T) {
	newSetupEnv(t)
	f := &fakeServices{worker: []processVersion{{Running: true, Version: "dev", PID: 1}}}
	stubServices(t, f)
	result := RunInstallSteps(SetupOptions{Source: SetupRefresh})
	testassert.False(t, len(f.installed) != 0 || len(f.stopped) != 0 || len(result.Services) != 0, "installed=%v stopped=%v services=%+v", f.installed, f.stopped, result.Services)
	testassert.NotEq(t, len(recordsWith(result.Files, FileCreate)), 0, "the refresh did not run the rules step: %+v", result.Files)
}

// A local server named by this host's name is read and stopped at the loopback address of its
// listen port: the authenticated stop answers on loopback only.
func TestServiceStepStopsALocalServerThroughLoopback(t *testing.T) {
	oldVersion := version.Version
	version.Version = "2.0.0-beta.4"
	t.Cleanup(func() { version.Version = oldVersion })
	f := &fakeServices{server: []processVersion{{Running: true, Version: "2.0.0-beta.3", PID: 5}, {Running: true, Version: "2.0.0-beta.4", PID: 6}}}
	stubServices(t, f)
	var readAt, stoppedAt []string
	readServerProcess = func(url string) processVersion {
		readAt = append(readAt, url)
		p := f.server[0]
		if len(f.server) > 1 {
			f.server = f.server[1:]
		}
		return p
	}
	stopServerProcess = func(_ context.Context, url string) error { stoppedAt = append(stoppedAt, url); return nil }
	var r SetupResult
	outcomes := setupServices(ServerChoice{Mode: ServerModeLocal, URL: "http://center5900:7979", Listen: "[::]:7979"}, &r)
	if len(r.Failures) > 0 || !outcomes[0].Restarted {
		t.Fatalf("failures=%v outcome=%+v", r.Failures, outcomes[0])
	}
	testassert.False(t, !slices.Equal(stoppedAt, []string{"http://[::1]:7979"}) || readAt[0] != "http://[::1]:7979", "read=%v stopped=%v", readAt, stoppedAt)
}

// An unreachable server on another host fails the steps, with or without a service manager, so
// neither version is recorded.
func TestInstallStepsDoNotCompleteWithAnUnreachableServer(t *testing.T) {
	for _, manager := range []bool{true, false} {
		t.Run(map[bool]string{true: "manager", false: "no manager"}[manager], func(t *testing.T) {
			env := newSetupEnv(t)
			stubServices(t, &fakeServices{})
			probeServer = func(string) (api.VersionInfo, error) { return api.VersionInfo{}, errors.New("connection refused") }
			if !manager {
				serviceManagerAvailable = func(context.Context) error { return errors.New("none") }
			}
			result := RunInstallSteps(SetupOptions{Source: SetupDoctor, Server: otherServer})
			testassert.False(t, len(result.Failures) == 0 || result.Completed, "failures=%v completed=%v", result.Failures, result.Completed)
			record, err := remote.ReadHostRecord(env.client)
			testassert.False(t, err != nil || record.Version != "" || record.InstalledVersion != "", "record=%+v %v", record, err)
		})
	}
}

// A first run records the files it created as created, and the removal of the old AGENTS.md
// entry next to the rules entry and of the old startup cleanup marker as deletions.
func TestInstallStepsRecordFirstWritesAndTheOldEntryRemoval(t *testing.T) {
	env := newSetupEnv(t)
	result := RunInstallSteps(SetupOptions{Source: SetupDoctor})
	for _, path := range []string{filepath.Join(env.client, remote.HostRecordName), install.RulesStatePath(env.paths)} {
		if f, ok := findRecord(result.Files, path); !ok || f.Op != FileCreate {
			t.Fatalf("%s: %+v %v", path, f, ok)
		}
	}
	marker := filepath.Join(env.paths.RulesDir, "kander-global-cleanup.json")
	testassert.NoErr(t, os.WriteFile(marker, []byte("{}\n"), 0o644))
	entry := filepath.Join(env.paths.RulesDir, "AGENTS.md")
	if err := os.Symlink("KANDER-AGENTS.md", entry); err != nil {
		t.Skipf("symlink: %v", err)
	}
	result = RunInstallSteps(SetupOptions{Source: SetupDoctor})
	for _, path := range []string{entry, marker} {
		if f, ok := findRecord(result.Files, path); !ok || f.Op != FileDelete {
			t.Fatalf("%s: %+v %v in %+v", path, f, ok, result.Files)
		}
	}
	if f, ok := findRecord(result.Files, filepath.Join(env.client, remote.HostRecordName)); !ok || f.Op != FileUpdate {
		t.Fatalf("host.json: %+v %v", f, ok)
	}
}

// A local server listening on an interface address is read at that address, and the stop goes the
// kander server stop way: through the service manager when the server service is installed.
func TestServiceStepStopsAnInterfaceBoundServerThroughTheServiceManager(t *testing.T) {
	newSetupEnv(t)
	var calls []string
	svcinstall.UseForTest(t, svcinstall.TestPlatform{GOOS: "linux", Dir: t.TempDir(), User: "u",
		Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
			calls = append(calls, strings.Join(append([]string{name}, args...), " "))
			return nil, nil
		}})
	closed := httptest.NewServer(http.NotFoundHandler())
	listen := strings.TrimPrefix(closed.URL, "http://")
	closed.Close()
	spec := svcinstall.Spec{Kind: svcinstall.KindServer, Executable: "/opt/kander", Args: []string{"server", "start", "--foreground", "--listen", listen},
		ClientHome: os.Getenv(remote.EnvClientHome), WorkDir: t.TempDir(), LogPath: filepath.Join(t.TempDir(), "server.log")}
	prepared, err := svcinstall.Prepare(context.Background(), spec)
	testassert.NoErr(t, err)
	testassert.NoErr(t, prepared.Write(context.Background()))
	testassert.Eq(t, localControlURL(ServerChoice{Mode: ServerModeLocal, URL: "http://192.168.1.20:7979", Listen: "192.168.1.20:7979"}), "http://192.168.1.20:7979", "control url")
	testassert.NoErr(t, // The authenticated stop refuses an interface address; the service manager stops the unit.
		stopServer(context.Background(), "http://192.168.1.20:7979"), "stop")
	testassert.True(t, slices.Contains(calls, "systemctl --user stop kander-server.service"), "calls=%v", calls)
}

// The removal of the AGENTS.md entry of the retired flat rules root is recorded.
func TestInstallStepsRecordTheFlatEntryRemoval(t *testing.T) {
	env := newSetupEnv(t)
	RunInstallSteps(SetupOptions{Source: SetupDoctor})
	flat := filepath.Dir(env.paths.RulesDir)
	entry := filepath.Join(flat, "AGENTS.md")
	if err := os.Symlink("KANDER-AGENTS.md", entry); err != nil {
		t.Skipf("symlink: %v", err)
	}
	result := RunInstallSteps(SetupOptions{Source: SetupDoctor})
	if f, ok := findRecord(result.Files, entry); !ok || f.Op != FileDelete {
		t.Fatalf("flat entry: %+v %v in %+v", f, ok, result.Files)
	}
}

func TestSetupRefreshRewritesLegacyConfigWithBackup(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("KANDER_CLIENT_HOME", filepath.Join(home, ".local", "share", "kander", "client"))
	cfgPath := filepath.Join(home, ".config", "kander", "config.json")
	t.Setenv(config.EnvConfig, cfgPath)
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	original := []byte(`{
  "schema_version": 1,
  "welcome_complete": true,
  "kanban_agent": "claude",
  "kanban_agents": {
    "large": "claude",
    "small": "codex"
  },
  "chat_agent": "claude",
  "launcher": "foreground",
  "reviewers": {
    "large": {"PMQA": "codex", "Security": "codex"},
    "small": {"PMQA": "codex", "Security": "codex"}
  },
  "models": {
    "kanban": {
      "claude": {
        "model": "",
        "large_model": "opus",
        "small_model": "sonnet",
        "large_effort": "high",
        "small_effort": "medium"
      }
    }
  },
  "language": "en",
  "agent_language": "en"
}
`)
	testassert.NoErr(t, os.WriteFile(cfgPath, original, 0o600))

	outcome := RunInstallSteps(SetupOptions{Source: SetupRefresh})
	foundUpdate := false
	for _, file := range outcome.Files {
		if file.Path == cfgPath && file.Op == FileUpdate {
			foundUpdate = true
		}
	}
	testassert.True(t, foundUpdate, "expected update record for %s, got %+v", cfgPath, outcome.Files)

	entries, err := os.ReadDir(filepath.Dir(cfgPath))
	testassert.NoErr(t, err)
	backupFound := false
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "config.json.bak.") {
			backupData, err := os.ReadFile(filepath.Join(filepath.Dir(cfgPath), entry.Name()))
			testassert.NoErr(t, err)
			testassert.True(t, bytes.Equal(backupData, original), "backup content mismatch")
			backupFound = true
		}
	}
	testassert.True(t, backupFound, "missing config.json.bak.* backup next to %s", cfgPath)

	rewritten, err := os.ReadFile(cfgPath)
	testassert.NoErr(t, err)
	var doc map[string]any
	testassert.NoErr(t, json.Unmarshal(rewritten, &doc))
	agents := doc["kanban_agents"].(map[string]any)
	for _, legacy := range []string{"large", "small"} {
		testassert.NoKey(t, agents, legacy, "legacy key kanban_agents.%s remained after SetupRefresh", legacy)
	}
	for _, tier := range config.ExecutionTiers {
		testassert.HasKey(t, agents, tier, "missing tier kanban_agents.%s after SetupRefresh", tier)
	}
	claude := doc["models"].(map[string]any)["kanban"].(map[string]any)["claude"].(map[string]any)
	for _, legacy := range []string{"large_model", "small_model", "large_effort", "small_effort"} {
		testassert.NoKey(t, claude, legacy, "legacy key models.kanban.claude.%s remained after SetupRefresh", legacy)
	}
}

// startupEnv is a setup environment in which the startup check may run: the running binary is
// the global entry, and both services are defined with a current worker unless a test changes it.
func startupEnv(t *testing.T) (setupEnv, *fakeServices) {
	t.Helper()
	env := newSetupEnv(t)
	versionRefreshInjected.Store(true)
	oldGlobal := runningFromGlobalEntry
	runningFromGlobalEntry = func() (bool, error) { return true, nil }
	t.Cleanup(func() {
		versionRefreshInjected.Store(false)
		runningFromGlobalEntry = oldGlobal
	})
	f := &fakeServices{
		defined: map[svcinstall.Kind]bool{svcinstall.KindServer: true, svcinstall.KindWorker: true},
		worker:  []processVersion{{Running: true, Version: version.String(), PID: 9}},
	}
	stubServices(t, f)
	return env, f
}

func markInstalled(t *testing.T, env setupEnv) {
	t.Helper()
	testassert.NoErr(t, remote.UpdateHostRecord(env.client, func(r *remote.HostRecord) error {
		r.InstalledVersion = version.String()
		return nil
	}))
}

func TestStartupInstallEntersWhenOnlyTheStepsArePending(t *testing.T) {
	startupEnv(t)
	check := CheckStartupInstall()
	testassert.False(t, !check.Enter || !check.StepsPending || len(check.Upgrades) != 0 || check.NoServices, "check=%+v", check)
}

// The version refresh of a subcommand records host.json's version but not the install
// completion, so bare kander still enters the install flow afterwards.
func TestStartupInstallStillPendingAfterTheVersionRefresh(t *testing.T) {
	env, _ := startupEnv(t)
	if got := RefreshForVersion(); got.Status != VersionRefreshDone {
		t.Fatalf("refresh=%+v", got)
	}
	record, err := remote.ReadHostRecord(env.client)
	testassert.False(t, err != nil || record.Version != version.String(), "record=%+v %v", record, err)
	if check := CheckStartupInstall(); !check.Enter || !check.StepsPending {
		t.Fatalf("check=%+v", check)
	}
}

func TestStartupInstallEntersWhenOnlyAWorkerNeedsAnUpgrade(t *testing.T) {
	env, f := startupEnv(t)
	markInstalled(t, env)
	f.worker = []processVersion{{Running: true, Version: "2.0.0-dev+8df9c3d", PID: 9}}
	check := CheckStartupInstall()
	testassert.False(t, !check.Enter || check.StepsPending || len(check.Upgrades) != 1 || check.NoServices, "check=%+v", check)
}

func TestStartupInstallEntersWhenOnlyTheServicesAreMissing(t *testing.T) {
	env, f := startupEnv(t)
	markInstalled(t, env)
	f.defined = nil
	check := CheckStartupInstall()
	testassert.False(t, !check.Enter || check.StepsPending || len(check.Upgrades) != 0 || !check.NoServices, "check=%+v", check)
}

func TestStartupInstallOpensTheBoardWhenNothingHolds(t *testing.T) {
	env, _ := startupEnv(t)
	markInstalled(t, env)
	if check := CheckStartupInstall(); check.Enter {
		t.Fatalf("check=%+v", check)
	}
}

// Without a usable service manager, missing services never trigger the install flow.
func TestStartupInstallIgnoresMissingServicesWithoutAManager(t *testing.T) {
	env, f := startupEnv(t)
	markInstalled(t, env)
	f.defined = nil
	serviceManagerAvailable = func(context.Context) error { return errors.New("no systemd user instance") }
	if check := CheckStartupInstall(); check.Enter || check.NoServices {
		t.Fatalf("check=%+v", check)
	}
}

func TestStartupInstallSkipsABinaryThatIsNotTheGlobalEntry(t *testing.T) {
	startupEnv(t)
	runningFromGlobalEntry = func() (bool, error) { return false, nil }
	if check := CheckStartupInstall(); check.Enter || !check.NotGlobalEntry {
		t.Fatalf("check=%+v", check)
	}
}

// A cancelled install flow records nothing, so the next start enters it again.
func TestStartupInstallReturnsAfterACancel(t *testing.T) {
	startupEnv(t)
	quietWizardLanguage(t)
	flowSeams(t)
	if check := CheckStartupInstall(); !check.Enter {
		t.Fatalf("check=%+v", check)
	}
	testassert.False(t, testassert.OkOf(runInstallFlow(newScriptUI(t, "", "local", "", "cancel"), false)), "confirmed")
	if check := CheckStartupInstall(); !check.Enter || !check.StepsPending {
		t.Fatalf("check after the cancel=%+v", check)
	}
}

// defaultPayload is a minimal valid scope configuration document with the
// given top-level keys laid over it. It depends on no platform, so tests of
// every platform can use it.
func defaultPayload(overrides map[string]any) map[string]any {
	payload := map[string]any{
		"schema_version":   1,
		"welcome_complete": true,
		"kanban_agent":     "codex",
		"launcher":         "tmux",
		"reviewers": map[string]any{
			"PM": "codex", "CSA": "codex", "Hacker": "codex", "QA": "codex",
		},
	}
	for k, v := range overrides {
		payload[k] = v
	}
	return payload
}
