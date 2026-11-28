package menu

import (
	"context"
	"errors"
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
	if err != nil {
		t.Fatal(err)
	}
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
	if err := os.Remove(env.rule("KANDER-GIT-RULES.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(env.rule("KANDER-CODE-RULES.md"), []byte("edited locally\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(filepath.Dir(env.paths.RulesDir), "KANDER-AGENTS.md")
	if err := os.WriteFile(legacy, []byte("legacy"), 0o644); err != nil {
		t.Fatal(err)
	}
	result := RunInstallSteps(SetupOptions{Source: SetupDoctor})
	if len(result.Failures) > 0 {
		t.Fatalf("failures: %v", result.Failures)
	}
	for _, op := range []FileOp{FileCreate, FileDelete, FileUpdate, FileKeep} {
		if len(recordsWith(result.Files, op)) == 0 {
			t.Fatalf("no %s record in %+v", op, result.Files)
		}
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
	if !result.Completed {
		t.Fatal("a run without failures did not record the version")
	}
}

// A locally modified rule file is backed up before it is replaced; the backup holds the modified
// content and its record is a creation.
func TestInstallStepsBackUpAModifiedRuleBeforeReplacingIt(t *testing.T) {
	env := newSetupEnv(t)
	RunInstallSteps(SetupOptions{Source: SetupDoctor})
	modified := env.rule("KANDER-CODE-RULES.md")
	if err := os.WriteFile(modified, []byte("edited locally\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	result := RunInstallSteps(SetupOptions{Source: SetupDoctor})
	var backup FileRecord
	for _, f := range result.Files {
		if strings.HasPrefix(f.Path, modified+".backup-") {
			backup = f
		}
	}
	if backup.Path == "" {
		t.Fatalf("no backup record: %+v", result.Files)
	}
	if backup.Op != FileCreate {
		t.Fatalf("backup op=%s", backup.Op)
	}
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
	if len(result.Failures) > 0 {
		t.Fatalf("failures: %v", result.Failures)
	}
	cfg, err := config.LoadScope(false)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.URL != "http://127.0.0.1:7979" || cfg.Language != "ja" {
		t.Fatalf("server.url=%q language=%q", cfg.Server.URL, cfg.Language)
	}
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
	if !slices.Equal(f.installed, []svcinstall.Kind{svcinstall.KindServer, svcinstall.KindWorker}) {
		t.Fatalf("installed=%v", f.installed)
	}
}

func TestServiceStepInstallsOnlyTheWorkerForARemoteServer(t *testing.T) {
	f := &fakeServices{}
	stubServices(t, f)
	var r SetupResult
	setupServices(otherServer, &r)
	if !slices.Equal(f.installed, []svcinstall.Kind{svcinstall.KindWorker}) {
		t.Fatalf("installed=%v", f.installed)
	}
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
	if slices.Contains(f.installed, svcinstall.KindServer) || slices.Contains(f.stopped, svcinstall.KindServer) {
		t.Fatalf("the local server service was changed: installed=%v stopped=%v", f.installed, f.stopped)
	}
	text := reportText(lines)
	if !strings.Contains(text, config.Text("setup.server_retained")) || !strings.Contains(text, "kander service uninstall server") {
		t.Fatalf("report:\n%s", text)
	}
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
				if !strings.Contains(text, want) {
					t.Fatalf("report misses %q:\n%s", want, text)
				}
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
	if len(f.stopped) != 0 {
		t.Fatalf("stopped=%v", f.stopped)
	}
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
	if len(f.installed) != 0 || len(f.stopped) != 0 || len(result.Services) != 0 {
		t.Fatalf("installed=%v stopped=%v services=%+v", f.installed, f.stopped, result.Services)
	}
	if len(recordsWith(result.Files, FileCreate)) == 0 {
		t.Fatalf("the refresh did not run the rules step: %+v", result.Files)
	}
}
