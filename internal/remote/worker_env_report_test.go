package remote

import (
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/i18n"
)

func TestReportWorkerEnv(t *testing.T) {
	resolved := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
	attempted := resolved.Add(10 * time.Minute)
	for name, tc := range map[string]struct {
		record  WorkerRecord
		ok      bool
		warning string // a substring of the warning; empty means no warning
	}{
		"older worker":        {record: WorkerRecord{Version: "v"}},
		"first resolution":    {record: WorkerRecord{EnvSource: WorkerEnvScanPath}, ok: true},
		"login shell":         {record: WorkerRecord{EnvSource: WorkerEnvLoginShell, EnvResolvedAt: resolved, EnvAttemptedAt: attempted}, ok: true},
		"scan path":           {record: WorkerRecord{EnvSource: WorkerEnvScanPath, EnvAttemptedAt: attempted, EnvError: "shell timed out"}, ok: true, warning: "did not get the user environment"},
		"inherited":           {record: WorkerRecord{EnvSource: WorkerEnvInherited, EnvAttemptedAt: attempted, EnvError: "shell timed out"}, ok: true, warning: "to the scanned PATH once the host scan is written"},
		"refresh failed":      {record: WorkerRecord{EnvSource: WorkerEnvLoginShell, EnvResolvedAt: resolved, EnvAttemptedAt: attempted, EnvError: "exit status 1"}, ok: true, warning: "last refresh"},
		"snapshot":            {record: WorkerRecord{EnvSource: WorkerEnvSnapshot, EnvAttemptedAt: attempted, EnvError: "shell timed out", EnvSnapshotRecordedAt: resolved, EnvSnapshotCommand: "tui"}, ok: true, warning: "interactive snapshot recorded at " + envTime(resolved) + " by kander tui"},
		"registry refresh ok": {record: WorkerRecord{EnvSource: WorkerEnvUserRegistry, EnvResolvedAt: resolved, EnvAttemptedAt: attempted}, ok: true},
	} {
		t.Run(name, func(t *testing.T) {
			report, ok := ReportWorkerEnv(tc.record)
			if ok != tc.ok {
				t.Fatalf("ok=%v report=%+v", ok, report)
			}
			if !ok {
				return
			}
			if tc.warning == "" && report.Warning != "" || tc.warning != "" && !strings.Contains(report.Warning, tc.warning) {
				t.Fatalf("warning %q, want %q", report.Warning, tc.warning)
			}
			if tc.record.EnvError != "" && !strings.Contains(report.Warning, tc.record.EnvError) {
				t.Fatalf("the warning lacks the error: %q", report.Warning)
			}
			if tc.record.EnvAttemptedAt.IsZero() {
				if !report.Resolving || !strings.Contains(report.Line, "resolving the user environment") {
					t.Fatalf("first resolution: %+v", report)
				}
				return
			}
			for _, want := range []string{tc.record.EnvSource, envTime(tc.record.EnvResolvedAt), envTime(tc.record.EnvAttemptedAt)} {
				if !strings.Contains(report.Line, want) {
					t.Fatalf("line %q lacks %q", report.Line, want)
				}
			}
			if tc.record.EnvSource == WorkerEnvLoginShell && tc.record.EnvError != "" && !strings.Contains(report.Warning, envTime(resolved)) {
				t.Fatalf("the hint names the time of the kept environment: %q", report.Warning)
			}
		})
	}
}

// The inherited warning must not send the user to kander doctor again: the worker switches by
// itself once the host scan or the interactive snapshot is written, and the text says that the
// snapshot a terminal run records is used. The texts exist in every language.
func TestWorkerEnvTexts(t *testing.T) {
	ids := []string{"service.worker_env", "service.worker_env_resolving", "service.worker_env_never", "service.worker_env_scan_path",
		"service.worker_env_inherited", "service.worker_env_refresh_failed", "service.worker_env_error", "service.worker_env_snapshot"}
	snapshotWord := map[string]string{"cn": "快照", "en": "snapshot", "ja": "スナップショット"}
	for _, lang := range []string{"cn", "en", "ja"} {
		for _, id := range ids {
			if text := i18n.Text(lang, id, "a", "b", "c"); text == id || text == "" {
				t.Errorf("%s/%s is missing", lang, id)
			}
		}
		inherited := i18n.Text(lang, "service.worker_env_inherited")
		if strings.Contains(strings.ToLower(inherited), "run kander doctor") || strings.Contains(inherited, "请运行") {
			t.Errorf("%s inherited text sends the user to doctor: %q", lang, inherited)
		}
		if !strings.Contains(inherited, snapshotWord[lang]) {
			t.Errorf("%s inherited text does not name the snapshot: %q", lang, inherited)
		}
	}
}
