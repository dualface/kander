package remote

import (
	"time"

	"github.com/dualface/kander/v2/internal/config"
)

// Values of WorkerRecord.EnvSource.
const (
	WorkerEnvLoginShell   = "login_shell"
	WorkerEnvUserRegistry = "user_registry"
	WorkerEnvSnapshot     = "snapshot"
	WorkerEnvScanPath     = "scan_path"
	WorkerEnvInherited    = "inherited"
)

// WorkerEnvReport is what kander service status and kander doctor say about the base
// environment of a running worker. Both build it with ReportWorkerEnv, so they say the same.
type WorkerEnvReport struct {
	Source      string
	ResolvedAt  time.Time
	AttemptedAt time.Time
	// Resolving reports that the first resolution at startup has not ended yet.
	Resolving bool
	// Line is the neutral detail line: the source and both times, or that the first
	// resolution runs.
	Line string
	// Warning is the localized warning or hint; empty when there is nothing wrong.
	Warning string
}

// ReportWorkerEnv judges the environment fields of a worker record. ok is false for a record
// without them (an older worker): there is then nothing to report.
func ReportWorkerEnv(r WorkerRecord) (report WorkerEnvReport, ok bool) {
	if r.EnvSource == "" {
		return WorkerEnvReport{}, false
	}
	report = WorkerEnvReport{Source: r.EnvSource, ResolvedAt: r.EnvResolvedAt, AttemptedAt: r.EnvAttemptedAt}
	if r.EnvAttemptedAt.IsZero() {
		report.Resolving = true
		report.Line = config.Text("service.worker_env_resolving")
		return report, true
	}
	report.Line = config.Text("service.worker_env", r.EnvSource, envTime(r.EnvResolvedAt), envTime(r.EnvAttemptedAt))
	switch r.EnvSource {
	case WorkerEnvSnapshot:
		report.Warning = withEnvError(config.Text("service.worker_env_snapshot", envTime(r.EnvSnapshotRecordedAt), r.EnvSnapshotCommand), r.EnvError)
	case WorkerEnvScanPath:
		report.Warning = withEnvError(config.Text("service.worker_env_scan_path"), r.EnvError)
	case WorkerEnvInherited:
		report.Warning = withEnvError(config.Text("service.worker_env_inherited"), r.EnvError)
	default:
		if r.EnvError != "" {
			report.Warning = withEnvError(config.Text("service.worker_env_refresh_failed", envTime(r.EnvResolvedAt)), r.EnvError)
		}
	}
	return report, true
}

// envTime is a time of the record in local time, or "never" for a zero time.
func envTime(t time.Time) string {
	if t.IsZero() {
		return config.Text("service.worker_env_never")
	}
	return t.Local().Format(time.RFC3339)
}

func withEnvError(text, envError string) string {
	if envError == "" {
		return text
	}
	return text + " " + config.Text("service.worker_env_error", envError)
}
