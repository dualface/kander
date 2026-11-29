package menu

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/version"
)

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
	}
	if !line || (want.Warning != "") != warn {
		t.Fatalf("want line %q and warning %q:\n%s", want.Line, want.Warning, joinLines(lines))
	}
	for _, l := range lines {
		if l.Level == LevelWarning && strings.Contains(l.Text, "environment") && l.Text != want.Warning {
			t.Fatalf("an unexpected environment warning: %q", l.Text)
		}
	}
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
			if !healthy || len(r.Failures) != 0 {
				t.Fatalf("an environment line changed the health: healthy=%v\n%s", healthy, joinLines(lines))
			}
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
			if err := remote.WriteWorkerRecord(home, record); err != nil {
				t.Fatal(err)
			}
			healthy, lines := workerDoctor(t, home)
			if !healthy {
				t.Fatalf("an environment line changed the health:\n%s", joinLines(lines))
			}
			checkEnvLines(t, lines, record)

			// Without a service manager the services step hands the report to the same check.
			f := &fakeServices{}
			stubServices(t, f)
			serviceManagerAvailable = func(context.Context) error { return errors.New("no user instance") }
			var r SetupResult
			lines = CaptureReport(func() { healthy = reportServiceOutcomes(setupServices(otherServer, &r)) })
			if !healthy || len(f.installed) != 0 {
				t.Fatalf("healthy=%v installed=%v\n%s", healthy, f.installed, joinLines(lines))
			}
			checkEnvLines(t, lines, record)
		})
	}
}

// A worker older than the environment fields gets no environment line.
func TestDoctorWorkerWithoutEnvironmentFieldsReportsNoEnvironment(t *testing.T) {
	home := t.TempDir()
	holdLock(t, home)
	if err := remote.WriteWorkerRecord(home, remote.WorkerRecord{Version: version.String(), PID: 5, StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	healthy, lines := workerDoctor(t, home)
	if !healthy || len(lines) != 1 {
		t.Fatalf("healthy=%v\n%s", healthy, joinLines(lines))
	}
	f := &fakeServices{worker: []processVersion{{Running: true, Version: version.String(), PID: 5}}}
	stubServices(t, f)
	var r SetupResult
	lines = withoutEnvComparison(CaptureReport(func() { reportServiceOutcomes(setupServices(otherServer, &r)) }))
	for _, l := range lines {
		if strings.Contains(l.Text, "environment") {
			t.Fatalf("an environment line for an older worker:\n%s", joinLines(lines))
		}
	}
}
