package menu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/svcinstall"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
	"github.com/spf13/cobra"
)

// workerDoctor runs the worker check against a client home in a temporary
// directory and returns the verdict and the report lines.
func workerDoctor(t *testing.T, home string) (bool, []ReportLine) {
	t.Helper()
	t.Setenv(remote.EnvClientHome, home)
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv(config.EnvLang, "en")
	var healthy bool
	lines := CaptureReport(func() { healthy = reportBackgroundWorker() })
	return healthy, withoutEnvComparison(lines)
}

// withoutEnvComparison drops the lines of the environment comparison, which
// doctor_env_diff_test.go checks, from the lines of the worker report.
func withoutEnvComparison(lines []ReportLine) []ReportLine {
	var out []ReportLine
	for _, line := range lines {
		if line.Level == LevelNote && strings.HasPrefix(line.Text, "environment comparison") {
			continue
		}
		out = append(out, line)
	}
	return out
}

func joinLines(lines []ReportLine) string {
	var b strings.Builder
	for _, line := range lines {
		b.WriteString(line.Level + ": " + line.Text + "\n")
	}
	return b.String()
}

// holdLock stands in for a running worker until the test ends.
func holdLock(t *testing.T, home string) {
	t.Helper()
	file, err := fs.OpenLockFile(home, filepath.Join(home, remote.WorkerLockName))
	testassert.NoErr(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	lock, err := fs.LockExclusiveContext(ctx, file)
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = lock.Unlock(); _ = file.Close() })
}

func TestDoctorWorkerCheckWithoutClientDirectoryReportsNothing(t *testing.T) {
	home := filepath.Join(t.TempDir(), "client")
	healthy, lines := workerDoctor(t, home)
	testassert.True(t, healthy)
	testassert.Len(t, lines, 0)
	assertNotExists(t, home, "doctor must not create the client directory")
}

func TestDoctorWorkerCheckNotRunning(t *testing.T) {
	home := t.TempDir()
	healthy, lines := workerDoctor(t, home)
	testassert.True(t, healthy)
	testassert.Len(t, lines, 1)
	testassert.Eq(t, lines[0].Level, LevelInfo)
	testassert.Contains(t, lines[0].Text, "not running")
	entries, err := os.ReadDir(home)
	testassert.NoErr(t, err)
	testassert.Len(t, entries, 0, "doctor must create no file in the client directory")

	// A lock file that nobody holds, with the record of a worker that has gone.
	testassert.NoErr(t, remote.WriteWorkerRecord(home, remote.WorkerRecord{Version: "v-gone", PID: 5}))
	testkit.WriteConfig(t, filepath.Join(home, remote.WorkerLockName), "")
	healthy, lines = workerDoctor(t, home)
	testassert.True(t, healthy)
	testassert.Len(t, lines, 1)
	testassert.Contains(t, lines[0].Text, "not running")
}

func TestDoctorWorkerCheckVersionStates(t *testing.T) {
	t.Run("same version", func(t *testing.T) {
		home := t.TempDir()
		holdLock(t, home)
		testassert.NoErr(t, remote.WriteWorkerRecord(home, remote.WorkerRecord{Version: version.String(), PID: 4321, Executable: "/x/kander", StartedAt: time.Now()}))
		healthy, lines := workerDoctor(t, home)
		testassert.True(t, healthy)
		testassert.Len(t, lines, 1)
		testassert.Eq(t, lines[0].Level, LevelOK)
		testassert.Contains(t, lines[0].Text, version.String())
		testassert.Contains(t, lines[0].Text, "4321")
	})

	t.Run("another version fails", func(t *testing.T) {
		home := t.TempDir()
		holdLock(t, home)
		self, err := os.Executable()
		testassert.NoErr(t, err)
		testassert.NoErr(t, remote.WriteWorkerRecord(home, remote.WorkerRecord{Version: "v9.9.9", PID: 4711, Executable: "/old/kander", StartedAt: time.Now()}))
		healthy, lines := workerDoctor(t, home)
		testassert.False(t, healthy)
		testassert.Len(t, lines, 1)
		testassert.Eq(t, lines[0].Level, LevelWarning)
		for _, want := range []string{"v9.9.9", version.String(), "4711", "/old/kander", self, "Stop process 4711"} {
			testassert.CheckContains(t, lines[0].Text, want)
		}
	})
}

func TestDoctorWorkerCheckWithoutAUsableRecordFails(t *testing.T) {
	for name, record := range map[string]string{"no record": "", "another schema": `{"schema":2}`, "not JSON": "{"} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			holdLock(t, home)
			if record != "" {
				testkit.WriteConfig(t, filepath.Join(home, remote.WorkerRecordName), record)
			}
			healthy, lines := workerDoctor(t, home)
			testassert.False(t, healthy)
			testassert.Len(t, lines, 1)
			testassert.Eq(t, lines[0].Level, LevelWarning)
			for _, want := range []string{"without a usable version record", home, "Stop the kander worker process", "no lease of this host is renewed"} {
				testassert.CheckContains(t, lines[0].Text, want)
			}
		})
	}
}

// Doctor reads only: the client directory keeps its files. The record keeps its
// modification time and bytes; the lock file keeps its modification time and
// size, because its content cannot be read while the worker holds it.
func TestDoctorWorkerCheckChangesNothing(t *testing.T) {
	home := t.TempDir()
	holdLock(t, home)
	testassert.NoErr(t, remote.WriteWorkerRecord(home, remote.WorkerRecord{Version: "v9.9.9", PID: 1, StartedAt: time.Now()}))
	snapshot := func() map[string]string {
		out := map[string]string{}
		entries, err := os.ReadDir(home)
		testassert.NoErr(t, err)
		for _, e := range entries {
			info, err := e.Info()
			testassert.NoErr(t, err)
			if e.Name() == remote.WorkerLockName {
				// A Windows byte-range lock refuses a read through another
				// handle while the worker holds it, so the lock file is
				// compared by metadata only.
				out[e.Name()] = fmt.Sprintf("%s|%d", info.ModTime(), info.Size())
				continue
			}
			out[e.Name()] = info.ModTime().String() + "|" + testkit.ReadFile(t, filepath.Join(home, e.Name()))
		}
		return out
	}
	before := snapshot()
	workerDoctor(t, home)
	testassert.DeepEq(t, snapshot(), before, "doctor modified client directory")
}

// envRecords are worker records whose environment doctor reports: a neutral line only, a
// fallback warning, and a refresh-failed hint.
func envRecords() map[string]remote.WorkerRecord {
	resolved := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
	attempted := resolved.Add(20 * time.Minute)
	return map[string]remote.WorkerRecord{
		"resolving":      {EnvSource: remote.WorkerEnvScanPath},
		"inherited":      {EnvSource: remote.WorkerEnvInherited, EnvAttemptedAt: attempted, EnvError: "shell timed out"},
		"refresh failed": {EnvSource: remote.WorkerEnvLoginShell, EnvResolvedAt: resolved, EnvAttemptedAt: attempted, EnvError: "exit status 1"},
	}
}

// checkEnvLines checks that lines carry the line and warning kander service status shows for
// record (both come from remote.ReportWorkerEnv), the warning with the warning level.
func checkEnvLines(t *testing.T, lines []ReportLine, record remote.WorkerRecord) {
	t.Helper()
	want, _ := remote.ReportWorkerEnv(record)
	var line, warn bool
	for _, l := range lines {
		line = line || (l.Level == LevelInfo && l.Text == want.Line)
		warn = warn || (l.Level == LevelWarning && l.Text == want.Warning)
		testassert.False(t, l.Level == LevelWarning && strings.Contains(l.Text, "environment") && l.Text != want.Warning, "an unexpected environment warning: %q", l.Text)
	}
	testassert.True(t, line && (want.Warning != "") == warn, "want line %q and warning %q:\n%s", want.Line, want.Warning, joinLines(lines))
}

// With a service manager, the services section shows under the worker row the environment of
// the worker that runs after the step; the lines never make the check fail.
func TestServiceStepReportsTheWorkerEnvironment(t *testing.T) {
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv(config.EnvLang, "en")
	for name, record := range envRecords() {
		t.Run(name, func(t *testing.T) {
			record.Version, record.PID = version.String(), 9
			f := &fakeServices{worker: []processVersion{{}, {Running: true, Version: version.String(), PID: 9, Record: record}}}
			stubServices(t, f)
			var r SetupResult
			var healthy bool
			lines := CaptureReport(func() { healthy = reportServiceOutcomes(setupServices(otherServer, &r)) })
			testassert.True(t, healthy, "output:\n%s", joinLines(lines))
			testassert.Len(t, r.Failures, 0)
			checkEnvLines(t, lines, record)
		})
	}
}

// A read-only doctor and a host without a service manager report the background worker; it
// shows the same environment lines, and they never make the check fail.
func TestBackgroundWorkerReportsTheEnvironment(t *testing.T) {
	for name, record := range envRecords() {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			holdLock(t, home)
			record.Version, record.PID, record.StartedAt = version.String(), 77, time.Now()
			testassert.NoErr(t, remote.WriteWorkerRecord(home, record))
			healthy, lines := workerDoctor(t, home)
			testassert.True(t, healthy, "output:\n%s", joinLines(lines))
			checkEnvLines(t, lines, record)

			// Without a service manager the services step hands the report to the same check.
			f := &fakeServices{}
			stubServices(t, f)
			serviceManagerAvailable = func(context.Context) error { return errors.New("no user instance") }
			var r SetupResult
			lines = CaptureReport(func() { healthy = reportServiceOutcomes(setupServices(otherServer, &r)) })
			testassert.True(t, healthy, "output:\n%s", joinLines(lines))
			testassert.Len(t, f.installed, 0)
			checkEnvLines(t, lines, record)
		})
	}
}

// A worker older than the environment fields gets no environment line.
func TestDoctorWorkerWithoutEnvironmentFieldsReportsNoEnvironment(t *testing.T) {
	home := t.TempDir()
	holdLock(t, home)
	testassert.NoErr(t, remote.WriteWorkerRecord(home, remote.WorkerRecord{Version: version.String(), PID: 5, StartedAt: time.Now()}))
	healthy, lines := workerDoctor(t, home)
	testassert.True(t, healthy)
	testassert.Len(t, lines, 1)
	stubServices(t, &fakeServices{worker: []processVersion{{Running: true, Version: version.String(), PID: 5}}})
	var r SetupResult
	lines = withoutEnvComparison(CaptureReport(func() { reportServiceOutcomes(setupServices(otherServer, &r)) }))
	for _, l := range lines {
		testassert.NotContains(t, l.Text, "environment", "an environment line for an older worker")
	}
}

func TestHostNoServerSkipsProbesWizardQuestionsAndScopeWrites(t *testing.T) {
	newSetupEnv(t)
	quietWizardLanguage(t)
	f := &fakeServices{}
	stubServices(t, f)
	install.RestoreHostInstallPolicyForTest(t)
	install.SetHostInstallPolicy(install.HostInstallPolicy{NoServer: true})
	for _, original := range []string{"", "http://192.0.2.1:7878"} {
		cfg := config.DefaultConfig()
		cfg.Server.URL = original
		saveConfig(t, cfg)
		probes, processes := 0, 0
		probeServer = func(string) (api.VersionInfo, error) { probes++; return api.VersionInfo{}, nil }
		readServerProcess = func(string) processVersion { processes++; return processVersion{} }
		got := ConfiguredServer()
		testassert.Eq(t, got.Mode, ServerModeNone)
		testassert.Eq(t, got.URL, "")
		in := wizardInput()
		testassert.True(t, in.NoServer)
		testassert.Nil(t, in.TestServer)
		testassert.Eq(t, in.ServerURL, "")
		flowSeams(t)
		var received ServerChoice
		installDoctor = func(run doctorRun, _ func(ReportLine)) doctorOutcome {
			received = run.Server
			return doctorOutcome{}
		}
		ui := newScriptUI(t, "", "")
		testassert.True(t, testassert.OkOf(runInstallFlow(ui, false)), "wizard not confirmed")
		testassert.Eq(t, received.Mode, ServerModeNone)
		testassert.Len(t, ui.shown, 3)
		// Even an explicit local/remote choice passed by a caller cannot override NoServer.
		result := RunInstallSteps(SetupOptions{Source: SetupInstall, Server: otherServer})
		testassert.Len(t, result.Failures, 0)
		testassert.Eq(t, probes, 0)
		testassert.Eq(t, processes, 0)
		testassert.Eq(t, mustLoadScope(t, false).Server.URL, original)
		testassert.False(t, slices.Contains(f.installed, svcinstall.KindServer) || slices.Contains(f.stopped, svcinstall.KindServer), "server operations: %+v", f)
	}
}

func TestHostStartupChecksOnlyExpectedServices(t *testing.T) {
	for _, tc := range []struct {
		name   string
		policy install.HostInstallPolicy
		remote bool
		enter  bool
	}{
		{"both disabled with old worker", install.HostInstallPolicy{NoServer: true, NoWorkerService: true}, false, false},
		{"worker disabled remote server", install.HostInstallPolicy{NoWorkerService: true}, true, false},
		{"server disabled expects worker", install.HostInstallPolicy{NoServer: true}, false, true},
		{"worker disabled expects local server", install.HostInstallPolicy{NoWorkerService: true}, false, true},
		{"brew only keeps standard rule", install.HostInstallPolicy{IgnoreHomebrewKander: true}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, f := startupEnv(t)
			markInstalled(t, env)
			install.RestoreHostInstallPolicyForTest(t)
			install.SetHostInstallPolicy(tc.policy)
			f.defined = nil
			if tc.policy.NoWorkerService {
				f.worker = []processVersion{{Running: true, Version: "2.0.0-dev+old", PID: 9}}
			}
			if tc.remote {
				cfg := config.DefaultConfig()
				cfg.Server.URL = "http://192.0.2.1:7878"
				saveConfig(t, cfg)
			}
			got := CheckStartupInstall()
			testassert.Eq(t, got.Enter, tc.enter)
			testassert.Eq(t, got.NoServices, tc.enter)
			testassert.False(t, got.StepsPending)
			testassert.Len(t, got.Upgrades, 0)
		})
	}
}

func TestHostUnmanagedServiceReportsMissingGlobalEntry(t *testing.T) {
	env := newSetupEnv(t)
	stubServices(t, &fakeServices{})
	install.RestoreHostInstallPolicyForTest(t)
	install.SetHostInstallPolicy(install.HostInstallPolicy{NoServer: true, NoWorkerService: true})
	old := filepath.Join(env.home, "old-kander")
	lookupService = func(_ context.Context, kind svcinstall.Kind) (svcinstall.Installed, bool, error) {
		return svcinstall.Installed{Kind: kind, Managed: true, Spec: svcinstall.Spec{Executable: old}}, true, nil
	}
	var result SetupResult
	text := reportText(CaptureReport(func() { reportServiceOutcomes(setupServices(ServerChoice{}, &result)) }))
	testassert.Eq(t, strings.Count(text, config.Text("setup.service_unmanaged_no_entry", old)), 2, "missing global entry guidance:\n%s", text)
	assertNotExists(t, filepath.Join(env.paths.BinDir, "kander"), "unexpected global entry")
}

const cachedPolicyValues = `{"git":{"branch_mode":"main-only"},"review_stages":{"large":{"PMQA":"required","Security":"skip"},"small":{"PMQA":"auto","Security":"auto"}},` +
	`"agent_language":"zh-CN","issue":{"result_on_done":"ask"}}`

// boundPolicyConfig writes a scope configuration bound to a project, in a fresh client home and
// working directory, and returns the client home.
func boundPolicyConfig(t *testing.T, project string) string {
	t.Helper()
	_, home, _ := isolatedMenuHome(t)
	t.Chdir(t.TempDir())
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	cfg.Server.URL = "http://127.0.0.1:7878"
	cfg.Project.Name = project
	cfg.Git.BranchMode = config.GitBranchModeMainDevelop
	saveConfig(t, cfg)
	return home
}

type policyConfigResult struct {
	Git           config.Git          `json:"git"`
	ReviewStages  map[string]any      `json:"review_stages"`
	ProjectPolicy config.PolicyStatus `json:"project_policy"`
	Launcher      string              `json:"launcher"`
	Notices       []command.Notice    `json:"notices"`
}

func runPolicyConfigJSON(t *testing.T) policyConfigResult {
	t.Helper()
	preserveBoundLanguage(t)
	code, stdout, stderr := commandtest.Capture(func() int { return commandtest.Run(NewConfigCommand(), "--json") })
	testassert.Eq(t, code, 0, "stderr=%q", stderr)
	testassert.Eq(t, stderr, "")
	var result policyConfigResult
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &result))
	return result
}

func noticeCodes(notices []command.Notice) string {
	codes := make([]string, len(notices))
	for i, n := range notices {
		codes[i] = n.Code
	}
	return strings.Join(codes, ",")
}

func TestConfigJSONShowsTheCachedProjectPolicy(t *testing.T) {
	home := boundPolicyConfig(t, "golf")
	testassert.NoErr(t, testassert.ErrOf(config.StorePolicy(home, "http://127.0.0.1:7878", config.ProjectIDForName("golf"), config.PolicySnapshot{
		Epoch: "e1", Revision: 4, Values: json.RawMessage(cachedPolicyValues), UpdatedAt: time.Now(), UpdatedBy: "dev",
	})))
	result := runPolicyConfigJSON(t)
	testassert.Eq(t, result.ProjectPolicy, config.PolicyStatus{Epoch: "e1", Revision: 4, Source: config.PolicySourceServerCache})
	testassert.Eq(t, result.Git.BranchMode, "main-only")
	testassert.Eq[any](t, result.ReviewStages["large"].(map[string]any)["PMQA"], "required")
	testassert.NotEq(t, result.Launcher, "")
	testassert.Contains(t, noticeCodes(result.Notices), config.NoticePolicyOverride)
	code, stdout, _ := commandtest.Capture(func() int { return commandtest.Run(NewConfigCommand()) })
	testassert.Eq(t, code, 0)
	testassert.Contains(t, stdout, "server policy revision 4 from the cache")
	lines := CaptureReport(func() { reportPolicyOverrides(mustLoad(t, false)) })
	text := reportText(lines)
	for _, want := range []string{"git.branch_mode", "main-develop", "main-only"} {
		testassert.Contains(t, text, want)
	}
	for _, line := range lines {
		testassert.Eq(t, line.Level, LevelInfo, "an override line is not a hint: %+v", line)
	}
}

func TestConfigJSONLocalPolicyFallbacks(t *testing.T) {
	t.Run("missing cache uses local values", func(t *testing.T) {
		boundPolicyConfig(t, "golf")
		result := runPolicyConfigJSON(t)
		testassert.Eq(t, result.ProjectPolicy, config.PolicyStatus{Source: config.PolicySourceLocal})
		testassert.Eq(t, result.Git.BranchMode, "main-develop")
		testassert.Eq(t, noticeCodes(result.Notices), config.NoticePolicyCacheMissing)
	})

	t.Run("unbound has no policy notice", func(t *testing.T) {
		boundPolicyConfig(t, "")
		result := runPolicyConfigJSON(t)
		testassert.Eq(t, result.ProjectPolicy, config.PolicyStatus{Source: config.PolicySourceLocal})
		testassert.Len(t, result.Notices, 0)
		assertNotExists(t, filepath.Join(os.Getenv(config.EnvClientHome), "policies"), "kander config created the cache directory")
	})
}

// doctor --json carries each replaced file value as a project_policy_override notice beside its
// report line.
func TestDoctorJSONReportsPolicyOverridesAsNotices(t *testing.T) {
	home := boundPolicyConfig(t, "golf")
	testassert.NoErr(t, testassert.ErrOf(config.StorePolicy(home, "http://127.0.0.1:7878", config.ProjectIDForName("golf"), config.PolicySnapshot{
		Epoch: "e1", Revision: 2, Values: json.RawMessage(cachedPolicyValues),
	})))
	cfg := mustLoad(t, false)
	report := &cobra.Command{Use: "report", RunE: func(*cobra.Command, []string) error {
		lines := CaptureReport(func() { reportPolicyOverrides(cfg) })
		return command.Exit(command.Result(map[string]any{"lines": len(lines)}))
	}}
	code, stdout, stderr := commandtest.Capture(func() int { return commandtest.Run(report, "--json") })
	testassert.Eq(t, code, 0, "stderr=%q", stderr)
	testassert.Eq(t, stderr, "")
	var result struct {
		Lines   int              `json:"lines"`
		Notices []command.Notice `json:"notices"`
	}
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &result))
	testassert.NotEq(t, len(result.Notices), 0)
	testassert.Len(t, result.Notices, len(cfg.Policy.Overrides))
	testassert.Eq(t, result.Lines, len(result.Notices)+1)
	for i, notice := range result.Notices {
		testassert.Eq(t, notice.Code, config.NoticePolicyOverride)
		testassert.Eq(t, notice.Message, config.PolicyOverrideText(cfg.Policy.Overrides[i]))
	}
}

// kander config --json reads only the cache: the unset and the unusable cache give their notices
// and the bound server gets no request.
func TestConfigJSONReportsUnsetAndInvalidCachesWithoutARequest(t *testing.T) {
	var requests atomic.Int32
	hs := testkit.NewJSONServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		http.NotFound(w, nil)
	}))
	for _, c := range []struct {
		name   string
		cache  func(home string)
		notice string
	}{
		{"unset", func(home string) {
			testassert.NoErr(t, testassert.ErrOf(config.StorePolicy(home, hs.URL, config.ProjectIDForName("golf"), config.PolicySnapshot{})))
		}, config.NoticePolicyUnset},
		{"invalid", func(home string) {
			testkit.WriteConfig(t, config.PolicyCachePath(home, hs.URL, config.ProjectIDForName("golf")), "{damaged")
		}, config.NoticePolicyCacheInvalid},
	} {
		t.Run(c.name, func(t *testing.T) {
			home := boundPolicyConfig(t, "golf")
			cfg := mustLoadScope(t, false)
			cfg.Server.URL = hs.URL
			saveConfig(t, cfg)
			c.cache(home)
			result := runPolicyConfigJSON(t)
			testassert.Eq(t, result.ProjectPolicy, config.PolicyStatus{Source: config.PolicySourceLocal})
			testassert.Eq(t, noticeCodes(result.Notices), c.notice)
		})
	}
	testassert.Eq(t, requests.Load(), int32(0), "kander config --json contacted the server")
}

// packageDir is the package directory go test started in, recorded by
// enterNeutralDir before it leaves; tests that read repository files build
// their paths from it.
var packageDir string

// enterNeutralDir moves the test process out of the package directory before
// any test runs, and is called by both TestMain variants. During go test the
// working directory is the package directory, whose project overlay resolves
// to the main worktree's .kander-config.json (through git, or by walking up
// when a test hides git from PATH). config.Load would merge a developer's own
// overlay over the configuration a test writes, so results would differ
// between a checkout with an overlay and CI without one. The new directory is
// created under os.TempDir; when TMPDIR points inside a project, the
// directory would still resolve to that project's overlay, so it must be its
// own overlay root with no overlay file, or the run stops with an error that
// names the project root instead of failing assertions later. The returned
// function returns to the package directory and removes the temporary one.
func enterNeutralDir() (func(), error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	packageDir = cwd
	dir, err := os.MkdirTemp("", "kander-menu-cwd")
	if err != nil {
		return nil, err
	}
	remove := func() { _ = os.RemoveAll(dir) }
	if err := requireNeutral(dir); err != nil {
		remove()
		return nil, err
	}
	if err := os.Chdir(dir); err != nil {
		remove()
		return nil, err
	}
	// Windows cannot remove the current directory, so leave it first.
	return func() {
		_ = os.Chdir(packageDir)
		remove()
	}, nil
}

// requireNeutral reports an error unless dir resolves to itself as the overlay
// project root and holds no overlay file.
func requireNeutral(dir string) error {
	location, err := config.ResolveOverlayLocation(dir)
	if err != nil {
		return err
	}
	if location.ProjectRoot != dir || location.Exists {
		return fmt.Errorf("temporary directory %s resolves to the project overlay root %s; set TMPDIR outside any Git worktree or Kander project", dir, location.ProjectRoot)
	}
	return nil
}

// isolateOverlay keeps a test that loads configuration away from an inherited
// project overlay. TestMain already starts every test in a neutral directory
// (enterNeutralDir); this guard also covers a test that changed directory
// before calling it. config.Load merges the overlay while SaveIfUnchanged
// compares against the scope file only, so an inherited overlay would surface
// as a concurrent edit. A working directory that is itself the overlay's
// project root is a fixture the test created and is kept. t.Chdir restores the
// previous directory afterwards.
func isolateOverlay(t *testing.T) {
	t.Helper()
	cwd, err := os.Getwd()
	testassert.NoErr(t, err)
	location, err := config.ResolveOverlayLocation(cwd)
	testassert.NoErr(t, err)
	if location.ProjectRoot != cwd {
		t.Chdir(t.TempDir())
	}
}
