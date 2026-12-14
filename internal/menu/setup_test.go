package menu

import (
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
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
)

// isolatedMenuHome isolates HOME, XDG dirs, KANDER_CLIENT_HOME, KANDER_CONFIG,
// and agent config env vars into a temporary directory.
func isolatedMenuHome(t *testing.T) (home, client, cfgPath string) {
	t.Helper()
	home = testkit.IsolatedHome(t)
	installtest.IsolateAgentConfigEnv(t)
	client = filepath.Join(home, ".local", "share", "kander", "client")
	cfgPath = filepath.Join(home, ".config", "kander", "config.json")
	t.Setenv(config.EnvConfig, cfgPath)
	return home, client, cfgPath
}

func mustSession(t *testing.T, cfg *config.Config) *Session {
	t.Helper()
	s, err := NewSessionForTest(cfg)
	return testassert.Must(t, s, err)
}

func mustLoadScope(t *testing.T, allowMissing bool) *config.Config {
	t.Helper()
	cfg, err := config.LoadScope(allowMissing)
	return testassert.Must(t, cfg, err)
}

func mustLoad(t *testing.T, allowMissing bool) *config.Config {
	t.Helper()
	cfg, err := config.Load(allowMissing)
	return testassert.Must(t, cfg, err)
}

func mustReadOverlay(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := config.ReadOverlayFile(path)
	return testassert.Must(t, raw, err)
}

func saveConfig(t *testing.T, cfg *config.Config) {
	t.Helper()
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
}

func saveSession(t *testing.T, s *Session) {
	t.Helper()
	testassert.NoErr(t, testassert.ErrOf(s.Save()))
}

func assertNotExists(t *testing.T, path string, msg ...any) {
	t.Helper()
	_, err := os.Lstat(path)
	if len(msg) > 0 {
		testassert.True(t, os.IsNotExist(err), msg...)
		return
	}
	testassert.True(t, os.IsNotExist(err), "expected %s not to exist (err=%v)", path, err)
}

func assertOverlayEq(t *testing.T, raw map[string]any, want any, path ...string) {
	t.Helper()
	got, ok := config.OverlayGet(raw, path...)
	testassert.True(t, ok, "missing overlay key %v in %#v", path, raw)
	testassert.DeepEq(t, got, want, "overlay %v", path)
}

func defaultConfigDoc(t *testing.T) map[string]any {
	t.Helper()
	base := config.DefaultConfig()
	base.WelcomeComplete = true
	base.Language = "en"
	var doc map[string]any
	testassert.NoErr(t, json.Unmarshal(testkit.MarshalJSON(t, base), &doc))
	return doc
}

func writeScopeConfig(t *testing.T, payload map[string]any) {
	t.Helper()
	testkit.WriteConfig(t, os.Getenv(config.EnvConfig), defaultPayload(payload))
}

func stubConfirmations(t *testing.T, fn func(TerminalTools, []install.PathKanderBinary) []string) {
	t.Helper()
	old := confirmationsOf
	if fn == nil {
		fn = func(TerminalTools, []install.PathKanderBinary) []string { return nil }
	}
	confirmationsOf = fn
	t.Cleanup(func() { confirmationsOf = old })
}

func stubDoctorAgentChoice(t *testing.T, fn func(string, []choice, string) (string, error)) {
	t.Helper()
	old := askDoctorAgentChoice
	askDoctorAgentChoice = fn
	t.Cleanup(func() { askDoctorAgentChoice = old })
}

func allTiers(agent string) func(*config.Config) {
	return func(cfg *config.Config) {
		cfg.KanbanAgent = agent
		for _, tier := range config.ExecutionTiers {
			cfg.KanbanAgents[tier] = agent
		}
	}
}

func setAllReviewers(cfg *config.Config, agent string) {
	for _, scale := range config.TaskScales {
		for _, role := range config.ReviewRoles {
			cfg.Reviewers[scale][role] = agent
		}
	}
}

// setupEnv is an isolated home for the install steps: temporary HOME, client home, and config, a
// running version, no service manager, and no host scan unless a test says otherwise.
type setupEnv struct {
	home, client string
	paths        config.InstallPaths
}

func newSetupEnv(t *testing.T) setupEnv {
	t.Helper()
	home, client, _ := isolatedMenuHome(t)
	t.Chdir(t.TempDir())
	stubRunningVersion(t, "2.0.0-beta.4")
	oldAvailable, oldHost := serviceManagerAvailable, setupHost
	serviceManagerAvailable = func(context.Context) error { return errors.New("no service manager in tests") }
	setupHost = func(string, SetupSource, *SetupResult) {}
	t.Cleanup(func() { serviceManagerAvailable, setupHost = oldAvailable, oldHost })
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

func requireRecord(t *testing.T, files []FileRecord, path string, op FileOp) {
	t.Helper()
	f, ok := findRecord(files, path)
	testassert.True(t, ok, "missing file record for %s in %+v", path, files)
	testassert.Eq(t, f.Op, op, "file record op for %s", path)
}

// One run of the steps records every file it touched: created, deleted, updated, and unchanged.
func TestInstallStepsRecordEveryFileOperation(t *testing.T) {
	env := newSetupEnv(t)
	testassert.Len(t, RunInstallSteps(SetupOptions{Source: SetupDoctor}).Failures, 0, "first run failed")
	testassert.NoErr(t, os.Remove(env.rule("KANDER-GIT-RULES.md")))
	testkit.WriteFile(t, env.rule("KANDER-CODE-RULES.md"), "edited locally\n")
	legacy := filepath.Join(filepath.Dir(env.paths.RulesDir), "KANDER-AGENTS.md")
	testkit.WriteFile(t, legacy, "legacy")
	result := RunInstallSteps(SetupOptions{Source: SetupDoctor})
	testassert.Len(t, result.Failures, 0, "failures: %v", result.Failures)
	for _, op := range []FileOp{FileCreate, FileDelete, FileUpdate, FileKeep} {
		testassert.NotEq(t, len(recordsWith(result.Files, op)), 0, "no %s record in %+v", op, result.Files)
	}
	requireRecord(t, result.Files, env.rule("KANDER-GIT-RULES.md"), FileCreate)
	requireRecord(t, result.Files, legacy, FileDelete)
	requireRecord(t, result.Files, env.rule("KANDER-BASE-RULES.md"), FileKeep)
	testassert.True(t, result.Completed, "a run without failures did not record the version")
}

// A locally modified rule file is backed up before it is replaced; the backup holds the modified
// content and its record is a creation.
func TestInstallStepsBackUpAModifiedRuleBeforeReplacingIt(t *testing.T) {
	env := newSetupEnv(t)
	RunInstallSteps(SetupOptions{Source: SetupDoctor})
	modified := env.rule("KANDER-CODE-RULES.md")
	testkit.WriteFile(t, modified, "edited locally\n")
	result := RunInstallSteps(SetupOptions{Source: SetupDoctor})
	var backup FileRecord
	for _, f := range result.Files {
		if strings.HasPrefix(f.Path, modified+".backup-") {
			backup = f
		}
	}
	testassert.NotEq(t, backup.Path, "", "no backup record: %+v", result.Files)
	testassert.Eq(t, backup.Op, FileCreate, "backup op")
	testassert.Eq(t, testkit.ReadFile(t, backup.Path), "edited locally\n", "backup content")
	requireRecord(t, result.Files, modified, FileUpdate)
	testassert.NotEq(t, testkit.ReadFile(t, modified), "edited locally\n", "the modified rule file was not replaced")
}

// Install writes the server it chose into config.json; a local server gets a loopback server.url.
func TestInstallStepsWriteTheLocalServerURL(t *testing.T) {
	newSetupEnv(t)
	server := ServerChoice{Mode: ServerModeLocal, Listen: "[::]:7979", URL: install.LocalServerURL("[::]:7979")}
	result := RunInstallSteps(SetupOptions{Source: SetupInstall, Language: "ja", Server: server})
	testassert.Len(t, result.Failures, 0, "failures: %v", result.Failures)
	cfg := mustLoadScope(t, false)
	testassert.Eq(t, cfg.Server.URL, "http://127.0.0.1:7979", "server.url")
	testassert.Eq(t, cfg.Language, "ja", "language")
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
	oldAvail, oldLookup, oldInstall := serviceManagerAvailable, lookupService, installService
	oldReadW, oldReadS := readWorkerProcess, readServerProcess
	oldStopW, oldStopS, oldProbe := stopWorkerProcess, stopServerProcess, probeServer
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
		serviceManagerAvailable, lookupService, installService = oldAvail, oldLookup, oldInstall
		readWorkerProcess, readServerProcess = oldReadW, oldReadS
		stopWorkerProcess, stopServerProcess, probeServer = oldStopW, oldStopS, oldProbe
	})
}

var (
	thisHostServer = ServerChoice{Mode: ServerModeLocal, Listen: "127.0.0.1:7878", URL: "http://127.0.0.1:7878"}
	otherServer    = ServerChoice{Mode: ServerModeRemote, URL: "http://lab5900:7878"}
)

func TestServiceStepInstallsExpectedServices(t *testing.T) {
	for _, tc := range []struct {
		name   string
		server ServerChoice
		want   []svcinstall.Kind
	}{
		{"local server", thisHostServer, []svcinstall.Kind{svcinstall.KindServer, svcinstall.KindWorker}},
		{"remote server", otherServer, []svcinstall.Kind{svcinstall.KindWorker}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeServices{}
			stubServices(t, f)
			var r SetupResult
			setupServices(tc.server, &r)
			testassert.True(t, slices.Equal(f.installed, tc.want), "installed=%v want %v", f.installed, tc.want)
		})
	}
}

// A local server service stays when the configuration names another server: it is reported as
// unused, with the command that removes it.
func TestServiceStepKeepsAnUnusedLocalServerService(t *testing.T) {
	f := &fakeServices{defined: map[svcinstall.Kind]bool{svcinstall.KindServer: true}}
	stubServices(t, f)
	var r SetupResult
	lines := CaptureReport(func() { reportServiceOutcomes(setupServices(otherServer, &r)) })
	testassert.False(t, slices.Contains(f.installed, svcinstall.KindServer) || slices.Contains(f.stopped, svcinstall.KindServer),
		"the local server service was changed: installed=%v stopped=%v", f.installed, f.stopped)
	text := reportText(lines)
	testassert.Contains(t, text, config.Text("setup.server_retained"), "report:\n%s", text)
	testassert.Contains(t, text, "kander service uninstall server", "report:\n%s", text)
}

func TestServiceStepRestartsAnOldWorker(t *testing.T) {
	for _, old := range []string{"2.0.0-dev+8df9c3d", "2.0.0-beta.3"} {
		t.Run(old, func(t *testing.T) {
			stubRunningVersion(t, "2.0.0-beta.4")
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
			testassert.True(t, slices.Equal(f.stopped, []svcinstall.Kind{svcinstall.KindWorker}), "stopped=%v", f.stopped)
			testassert.True(t, outcomes[1].Restarted, "outcome=%+v", outcomes[1])
			text := reportText(lines)
			for _, want := range []string{old + " (pid 343061)", "2.0.0-beta.4 (pid 412873)"} {
				testassert.Contains(t, text, want, "report misses %q:\n%s", want, text)
			}
		})
	}
}

// A worker newer than this binary is never downgraded: no stop, a version warning.
func TestServiceStepLeavesANewerWorker(t *testing.T) {
	stubRunningVersion(t, "2.0.0-beta.4")
	f := &fakeServices{worker: []processVersion{{Running: true, Version: "2.0.0-beta.5", PID: 7}}}
	stubServices(t, f)
	var r SetupResult
	var healthy bool
	lines := CaptureReport(func() { healthy = reportServiceOutcomes(setupServices(otherServer, &r)) })
	testassert.Len(t, f.stopped, 0, "a newer worker was stopped")
	testassert.False(t, slices.Contains(f.installed, svcinstall.KindWorker), "a newer worker was installed")
	testassert.False(t, healthy, "expected unhealthy")
	testassert.Contains(t, reportText(lines), "2.0.0-beta.5")
}

// The version refresh runs the steps but never touches a service.
func TestRefreshStepsLeaveTheServicesAlone(t *testing.T) {
	newSetupEnv(t)
	f := &fakeServices{worker: []processVersion{{Running: true, Version: "dev", PID: 1}}}
	stubServices(t, f)
	result := RunInstallSteps(SetupOptions{Source: SetupRefresh})
	testassert.Len(t, f.installed, 0)
	testassert.Len(t, f.stopped, 0)
	testassert.Len(t, result.Services, 0)
	testassert.NotEq(t, len(recordsWith(result.Files, FileCreate)), 0, "the refresh did not run the rules step: %+v", result.Files)
}

// A local server named by this host's name is read and stopped at the loopback address of its
// listen port: the authenticated stop answers on loopback only.
func TestServiceStepStopsALocalServerThroughLoopback(t *testing.T) {
	stubRunningVersion(t, "2.0.0-beta.4")
	f := &fakeServices{server: []processVersion{{Running: true, Version: "2.0.0-beta.3", PID: 5}, {Running: true, Version: "2.0.0-beta.4", PID: 6}}}
	stubServices(t, f)
	var readAt, stoppedAt []string
	origRead := readServerProcess
	readServerProcess = func(url string) processVersion { readAt = append(readAt, url); return origRead(url) }
	stopServerProcess = func(_ context.Context, url string) error { stoppedAt = append(stoppedAt, url); return nil }
	var r SetupResult
	outcomes := setupServices(ServerChoice{Mode: ServerModeLocal, URL: "http://center5900:7979", Listen: "[::]:7979"}, &r)
	testassert.Len(t, r.Failures, 0, "failures=%v", r.Failures)
	testassert.True(t, outcomes[0].Restarted, "outcome=%+v", outcomes[0])
	testassert.True(t, slices.Equal(stoppedAt, []string{"http://[::1]:7979"}), "stopped=%v", stoppedAt)
	testassert.Eq(t, readAt[0], "http://[::1]:7979", "read=%v", readAt)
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
			testassert.NotEq(t, len(result.Failures), 0, "expected failures")
			testassert.False(t, result.Completed, "expected incomplete")
			record, err := remote.ReadHostRecord(env.client)
			testassert.NoErr(t, err)
			testassert.Eq(t, record.Version, "")
			testassert.Eq(t, record.InstalledVersion, "")
		})
	}
}

// A first run records the files it created as created, and the removal of the old AGENTS.md
// entry next to the rules entry and of the old startup cleanup marker as deletions.
func TestInstallStepsRecordFirstWritesAndTheOldEntryRemoval(t *testing.T) {
	env := newSetupEnv(t)
	result := RunInstallSteps(SetupOptions{Source: SetupDoctor})
	for _, path := range []string{filepath.Join(env.client, remote.HostRecordName), install.RulesStatePath(env.paths)} {
		requireRecord(t, result.Files, path, FileCreate)
	}
	marker := filepath.Join(env.paths.RulesDir, "kander-global-cleanup.json")
	testkit.WriteFile(t, marker, "{}\n")
	entry := filepath.Join(env.paths.RulesDir, "AGENTS.md")
	if err := os.Symlink("KANDER-AGENTS.md", entry); err != nil {
		t.Skipf("symlink: %v", err)
	}
	result = RunInstallSteps(SetupOptions{Source: SetupDoctor})
	for _, path := range []string{entry, marker} {
		requireRecord(t, result.Files, path, FileDelete)
	}
	requireRecord(t, result.Files, filepath.Join(env.client, remote.HostRecordName), FileUpdate)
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
	prepared, err := svcinstall.Prepare(t.Context(), spec)
	testassert.NoErr(t, err)
	testassert.NoErr(t, prepared.Write(t.Context()))
	testassert.Eq(t, localControlURL(ServerChoice{Mode: ServerModeLocal, URL: "http://192.168.1.20:7979", Listen: "192.168.1.20:7979"}), "http://192.168.1.20:7979", "control url")
	// The authenticated stop refuses an interface address; the service manager stops the unit.
	testassert.NoErr(t, stopServer(t.Context(), "http://192.168.1.20:7979"), "stop")
	testassert.True(t, slices.Contains(calls, "systemctl --user stop kander-server.service"), "calls=%v", calls)
}

// The removal of the AGENTS.md entry of the retired flat rules root is recorded.
func TestInstallStepsRecordTheFlatEntryRemoval(t *testing.T) {
	env := newSetupEnv(t)
	RunInstallSteps(SetupOptions{Source: SetupDoctor})
	entry := filepath.Join(filepath.Dir(env.paths.RulesDir), "AGENTS.md")
	if err := os.Symlink("KANDER-AGENTS.md", entry); err != nil {
		t.Skipf("symlink: %v", err)
	}
	result := RunInstallSteps(SetupOptions{Source: SetupDoctor})
	requireRecord(t, result.Files, entry, FileDelete)
}

func TestSetupRefreshRewritesLegacyConfigWithBackup(t *testing.T) {
	_, _, cfgPath := isolatedMenuHome(t)
	original := `{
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
`
	testkit.WriteConfig(t, cfgPath, original)

	outcome := RunInstallSteps(SetupOptions{Source: SetupRefresh})
	requireRecord(t, outcome.Files, cfgPath, FileUpdate)

	backups, err := filepath.Glob(cfgPath + ".bak.*")
	testassert.NoErr(t, err)
	testassert.NotEq(t, len(backups), 0, "missing config.json.bak.* backup next to %s", cfgPath)
	testassert.Eq(t, testkit.ReadFile(t, backups[0]), original, "backup content mismatch")

	doc := testkit.ReadJSON[map[string]any](t, cfgPath)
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

func TestStartupInstallConditions(t *testing.T) {
	for _, tc := range []struct {
		name           string
		setup          func(t *testing.T, env setupEnv, f *fakeServices)
		wantEnter      bool
		wantPending    bool
		wantUpgrades   int
		wantNoServices bool
		wantNotGlobal  bool
	}{
		{
			name:        "steps pending",
			setup:       func(*testing.T, setupEnv, *fakeServices) {},
			wantEnter:   true,
			wantPending: true,
		},
		{
			name: "worker needs upgrade",
			setup: func(t *testing.T, env setupEnv, f *fakeServices) {
				markInstalled(t, env)
				f.worker = []processVersion{{Running: true, Version: "2.0.0-dev+8df9c3d", PID: 9}}
			},
			wantEnter:    true,
			wantUpgrades: 1,
		},
		{
			name: "services missing",
			setup: func(t *testing.T, env setupEnv, f *fakeServices) {
				markInstalled(t, env)
				f.defined = nil
			},
			wantEnter:      true,
			wantNoServices: true,
		},
		{
			name:  "nothing holds",
			setup: func(t *testing.T, env setupEnv, _ *fakeServices) { markInstalled(t, env) },
		},
		{
			name: "missing services without manager",
			setup: func(t *testing.T, env setupEnv, f *fakeServices) {
				markInstalled(t, env)
				f.defined = nil
				serviceManagerAvailable = func(context.Context) error { return errors.New("no systemd user instance") }
			},
		},
		{
			name: "not global entry",
			setup: func(*testing.T, setupEnv, *fakeServices) {
				runningFromGlobalEntry = func() (bool, error) { return false, nil }
			},
			wantNotGlobal: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, f := startupEnv(t)
			tc.setup(t, env, f)
			check := CheckStartupInstall()
			testassert.Eq(t, check.Enter, tc.wantEnter, "check=%+v", check)
			testassert.Eq(t, check.StepsPending, tc.wantPending, "check=%+v", check)
			testassert.Len(t, check.Upgrades, tc.wantUpgrades, "check=%+v", check)
			testassert.Eq(t, check.NoServices, tc.wantNoServices, "check=%+v", check)
			testassert.Eq(t, check.NotGlobalEntry, tc.wantNotGlobal, "check=%+v", check)
		})
	}
}

// The version refresh of a subcommand records host.json's version but not the install
// completion, so bare kander still enters the install flow afterwards.
func TestStartupInstallStillPendingAfterTheVersionRefresh(t *testing.T) {
	env, _ := startupEnv(t)
	testassert.Eq(t, RefreshForVersion().Status, VersionRefreshDone)
	record, err := remote.ReadHostRecord(env.client)
	testassert.NoErr(t, err)
	testassert.Eq(t, record.Version, version.String())
	check := CheckStartupInstall()
	testassert.True(t, check.Enter && check.StepsPending, "check=%+v", check)
}

// A cancelled install flow records nothing, so the next start enters it again.
func TestStartupInstallReturnsAfterACancel(t *testing.T) {
	startupEnv(t)
	quietWizardLanguage(t)
	flowSeams(t)
	testassert.True(t, CheckStartupInstall().Enter, "expected enter before cancel")
	testassert.False(t, testassert.OkOf(runInstallFlow(newScriptUI(t, "", "local", "", "cancel"), false)), "confirmed")
	check := CheckStartupInstall()
	testassert.True(t, check.Enter && check.StepsPending, "check after the cancel=%+v", check)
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
