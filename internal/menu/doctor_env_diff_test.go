package menu

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/version"
)

var posixEnvNames = envNamePlatform{separator: ":", foldCase: false}

// digestRecord is the record a worker with base environment env and digest key writes.
func digestRecord(key []byte, env []string, path []string, primary int) remote.WorkerRecord {
	r := remote.WorkerRecord{EnvSource: remote.WorkerEnvLoginShell, EnvDigest: map[string]string{}, EnvDigestKeyID: remote.EnvDigestKeyID(key), EnvPath: path, EnvPathPrimary: primary}
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		r.EnvNames = append(r.EnvNames, name)
		r.EnvDigest[name] = remote.EnvDigest(key, entry)
	}
	slices.Sort(r.EnvNames)
	return r
}

var diffKey = []byte("0123456789abcdef0123456789abcdef")

func TestCompareEnvironmentListsEveryDifference(t *testing.T) {
	worker := []string{"PATH=/w/bin:/shared:/scan", "SAME=1", "CHANGED=old", "WORKER_ONLY=x", "SSH_AUTH_SOCK=/service.sock", "KANDER_MANAGED=1", "TMUX=/service"}
	record := digestRecord(diffKey, worker, []string{"/w/bin", "/shared", "/scan"}, 2)
	terminal := []string{"PATH=/venv/bin:/shared:", "SAME=1", "CHANGED=new-value-5e1a", "TERMINAL_ONLY=y", "SSH_AUTH_SOCK=/terminal.sock", "VIRTUAL_ENV=/venv", "HC_SOCKET=/hc", "KANDER_EXECUTION_ID=e"}
	d := compareEnvironment(posixEnvNames, terminal, record, diffKey)
	for name, got := range map[string][]string{
		"terminal only":      d.terminalOnly,
		"worker only":        d.workerOnly,
		"values":             d.values,
		"PATH terminal only": d.pathTerminalOnly,
		"PATH worker only":   d.pathWorkerOnly,
		"PATH service":       d.pathService,
	} {
		want := map[string][]string{
			"terminal only":      {"TERMINAL_ONLY"},
			"worker only":        {"WORKER_ONLY"},
			"values":             {"CHANGED"},
			"PATH terminal only": {"/venv/bin"},
			"PATH worker only":   {"/w/bin"},
			"PATH service":       {"/scan"},
		}[name]
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
	if d.valuesSkipped != "" || d.consistent() {
		t.Fatalf("diff %+v", d)
	}
}

// Environments that differ only in the names of the exclusion table and the kept sets and in
// the entries the merge added are consistent.
func TestCompareEnvironmentIgnoresServiceNamesAndAdditions(t *testing.T) {
	worker := []string{"PATH=/a:/b:/scan:/usr/bin", "A=1", "DISPLAY=:0", "KANDER_MANAGED=1", "HC_SESSION=s"}
	record := digestRecord(diffKey, worker, []string{"/a", "/b", "/scan", "/usr/bin"}, 2)
	terminal := []string{"PATH=/a:/b/", "A=1", "TERM=xterm", "SSH_TTY=/dev/pts/1", "HC_SESSION=other"}
	d := compareEnvironment(posixEnvNames, terminal, record, diffKey)
	if !d.consistent() || !slices.Equal(d.pathService, []string{"/scan", "/usr/bin"}) {
		t.Fatalf("diff %+v", d)
	}
}

// Values are compared only with the key the worker used.
func TestCompareEnvironmentNeedsTheWorkersKey(t *testing.T) {
	record := digestRecord(diffKey, []string{"PATH=/a", "A=1"}, []string{"/a"}, 1)
	terminal := []string{"PATH=/a", "A=2"}
	if d := compareEnvironment(posixEnvNames, terminal, record, []byte("another key of thirty-two bytes!")); d.valuesSkipped != "envsnapshot.diff_values_other_key" || len(d.values) != 0 {
		t.Fatalf("another key: %+v", d)
	}
	if d := compareEnvironment(posixEnvNames, terminal, record, nil); d.valuesSkipped != "envsnapshot.diff_values_other_key" {
		t.Fatalf("no key: %+v", d)
	}
	record.EnvDigest, record.EnvDigestKeyID = nil, ""
	if d := compareEnvironment(posixEnvNames, terminal, record, diffKey); d.valuesSkipped != "envsnapshot.diff_values_no_digest" {
		t.Fatalf("no digests: %+v", d)
	}
}

// On Windows names and PATH entries ignore case.
func TestCompareEnvironmentWindowsRules(t *testing.T) {
	windows := envNamePlatform{separator: ";", foldCase: true}
	record := digestRecord(diffKey, []string{`Path=C:\Tools;C:\Windows`, "UserProfile=C:\\Users\\u"}, []string{`C:\Tools`, `C:\Windows`}, 2)
	terminal := []string{`PATH=c:\tools;C:\WINDOWS`, "USERPROFILE=C:\\Users\\u"}
	if d := compareEnvironment(windows, terminal, record, diffKey); !d.consistent() {
		t.Fatalf("diff %+v", d)
	}
}

// reportOf runs the comparison report of record in this process's environment.
func reportOf(t *testing.T, record *remote.WorkerRecord) []ReportLine {
	t.Helper()
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv(config.EnvLang, "en")
	return CaptureReport(func() { reportEnvDiff(record) })
}

// The report names variables and PATH entries, never a value, and its lines are notes.
func TestEnvDiffReportHoldsNoValue(t *testing.T) {
	home := t.TempDir()
	t.Setenv(remote.EnvClientHome, home)
	key, err := remote.LoadEnvDigestKey(home, true)
	if err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(t.TempDir(), "venv", "bin")
	t.Setenv("PATH", extra+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ENV_DIFF_UNIQUE", "unique-value-0c9d7e")
	t.Setenv("ENV_DIFF_CHANGED", "changed-value-a41f")
	record := digestRecord(key, []string{"PATH=/worker/bin", "ENV_DIFF_CHANGED=old", "ENV_DIFF_WORKER=1"}, []string{"/worker/bin"}, 1)
	lines := reportOf(t, &record)
	text := joinLines(lines)
	for _, want := range []string{"differs from the worker", "only in this terminal: ", "ENV_DIFF_UNIQUE", "only in the worker: ENV_DIFF_WORKER", "different values: ENV_DIFF_CHANGED", extra, "PATH entries only in the worker: /worker/bin"} {
		if !strings.Contains(text, want) {
			t.Fatalf("report lacks %q:\n%s", want, text)
		}
	}
	for _, secret := range []string{"unique-value-0c9d7e", "changed-value-a41f"} {
		if strings.Contains(text, secret) {
			t.Fatalf("the report holds a value:\n%s", text)
		}
	}
	for _, line := range lines {
		if line.Level != LevelNote {
			t.Fatalf("a comparison line of level %s: %q", line.Level, line.Text)
		}
	}
}

func TestEnvDiffReportConsistentAndSkipped(t *testing.T) {
	home := t.TempDir()
	t.Setenv(remote.EnvClientHome, home)
	key, err := remote.LoadEnvDigestKey(home, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "/only/bin")
	var env []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if envNamesCompared(name) {
			env = append(env, entry)
		}
	}
	record := digestRecord(key, append(env, "SSH_AUTH_SOCK=/service.sock"), []string{"/only/bin", "/usr/bin"}, 1)
	if lines := reportOf(t, &record); len(lines) != 1 || !strings.Contains(lines[0].Text, "same environment") {
		t.Fatalf("consistent:\n%s", joinLines(lines))
	}
	if lines := reportOf(t, nil); len(lines) != 1 || !strings.Contains(lines[0].Text, "the worker is not running") {
		t.Fatalf("not running:\n%s", joinLines(lines))
	}
	if lines := reportOf(t, &remote.WorkerRecord{EnvSource: remote.WorkerEnvLoginShell}); len(lines) != 1 || !strings.Contains(lines[0].Text, "no variable names") {
		t.Fatalf("no names:\n%s", joinLines(lines))
	}
}

func envNamesCompared(name string) bool { return nativeEnvNames.comparedName(name) }

// The comparison lines never change the health of the worker report.
func TestEnvDiffKeepsTheWorkerHealthy(t *testing.T) {
	home := t.TempDir()
	holdLock(t, home)
	record := digestRecord(diffKey, []string{"PATH=/elsewhere", "ENV_DIFF_WORKER=1"}, []string{"/elsewhere"}, 1)
	record.Version, record.PID, record.StartedAt = version.String(), 31, time.Now()
	if err := remote.WriteWorkerRecord(home, record); err != nil {
		t.Fatal(err)
	}
	t.Setenv(remote.EnvClientHome, home)
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv(config.EnvLang, "en")
	var healthy bool
	lines := CaptureReport(func() { healthy = reportBackgroundWorker() })
	if !healthy || !strings.Contains(joinLines(lines), "differs from the worker") {
		t.Fatalf("healthy=%v\n%s", healthy, joinLines(lines))
	}
}

// Doctor hints at a snapshot file wider than 0600 and at one recorded outside the home
// directory.
func TestInteractiveSnapshotHints(t *testing.T) {
	home := t.TempDir()
	t.Setenv(remote.EnvClientHome, home)
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv(config.EnvLang, "en")
	userHome := t.TempDir()
	t.Setenv("HOME", userHome)
	t.Setenv("USERPROFILE", userHome)
	interactiveTerminal(t)
	t.Chdir(t.TempDir())
	if _, err := remote.RecordInteractiveEnv(home, remote.InteractiveEnvTUI); err != nil {
		t.Fatal(err)
	}
	lines := CaptureReport(reportInteractiveSnapshot)
	if len(lines) != 1 || lines[0].Level != LevelInfo || !strings.Contains(lines[0].Text, "outside your home directory") {
		t.Fatalf("outside home:\n%s", joinLines(lines))
	}
	t.Chdir(userHome)
	if _, err := remote.RecordInteractiveEnv(home, remote.InteractiveEnvTUI); err != nil {
		t.Fatal(err)
	}
	if lines := CaptureReport(reportInteractiveSnapshot); len(lines) != 0 {
		t.Fatalf("in the home directory:\n%s", joinLines(lines))
	}
	if os.PathSeparator != '/' {
		return
	}
	if err := os.Chmod(remote.InteractiveEnvPath(home), 0o644); err != nil {
		t.Fatal(err)
	}
	lines = CaptureReport(reportInteractiveSnapshot)
	if len(lines) != 1 || lines[0].Level != LevelWarning || !strings.Contains(lines[0].Text, "0644") {
		t.Fatalf("too open:\n%s", joinLines(lines))
	}
}

// interactiveTerminal makes the test process a terminal without the execution variables of an
// agent session, which the session that runs the tests may have set.
func interactiveTerminal(t *testing.T) {
	t.Helper()
	for _, name := range []string{"KANDER_EXECUTION_ID", "KANDER_COORDINATOR_EXECUTION_ID", "KANDER_START_ORDER"} {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(remote.UseInteractiveTerminalForTest(func() bool { return true }))
}

// Doctor and install record the snapshot after their steps in a terminal; the version refresh
// never does, and without a terminal neither does doctor.
func TestInstallStepsRecordTheSnapshot(t *testing.T) {
	for _, tc := range []struct {
		source   SetupSource
		terminal bool
		command  string
	}{
		{SetupDoctor, true, remote.InteractiveEnvDoctor},
		{SetupInstall, true, remote.InteractiveEnvInstall},
		{SetupRefresh, true, ""},
		{SetupDoctor, false, ""},
	} {
		t.Run(string(tc.source)+map[bool]string{true: "-terminal", false: "-pipe"}[tc.terminal], func(t *testing.T) {
			e := newSetupEnv(t)
			if tc.terminal {
				interactiveTerminal(t)
			} else {
				t.Cleanup(remote.UseInteractiveTerminalForTest(func() bool { return false }))
			}
			var result SetupResult
			CaptureReport(func() { result = RunInstallSteps(SetupOptions{Source: tc.source}) })
			snapshot, ok, err := remote.ReadInteractiveEnv(e.client)
			if tc.command == "" {
				if ok || err != nil {
					t.Fatalf("a snapshot was recorded: %+v %v", snapshot, err)
				}
				return
			}
			if !ok || snapshot.Command != tc.command {
				t.Fatalf("snapshot %+v ok=%v err=%v", snapshot, ok, err)
			}
			if record, found := findRecord(result.Files, remote.InteractiveEnvPath(e.client)); !found || record.Op != FileCreate {
				t.Fatalf("file record %+v", record)
			}
		})
	}
}
