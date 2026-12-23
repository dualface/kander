package menu

import (
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/version"
)

type VersionRefreshStatus int

const (
	VersionRefreshCurrent VersionRefreshStatus = iota
	VersionRefreshNotGlobalEntry
	VersionRefreshBusy
	VersionRefreshDone
	VersionRefreshFailed
	VersionRefreshCheckFailed
)

type VersionRefresh struct {
	Status     VersionRefreshStatus
	Running    string
	Recorded   string
	Executable string
	Elapsed    time.Duration
	Pending    []string
	Failures   []string
	Steps      SetupResult
}

type VersionRefreshNotice struct {
	Code string
	Text string
}

func (r VersionRefresh) Ran() bool {
	return r.Status == VersionRefreshDone || r.Status == VersionRefreshFailed
}

const (
	NoticeVersionRefreshed      = "version_refreshed"
	NoticeVersionRefreshFailed  = "version_refresh_failed"
	NoticeVersionRefreshSkipped = "version_refresh_skipped"
)

func (r VersionRefresh) Notices() []VersionRefreshNotice {
	var out []VersionRefreshNotice
	elapsed := r.Elapsed.Round(100 * time.Millisecond).String()
	switch r.Status {
	case VersionRefreshNotGlobalEntry:
		recorded := r.Recorded
		if recorded == "" {
			recorded = config.Text("versionrefresh.none_recorded")
		}
		out = append(out, VersionRefreshNotice{Code: NoticeVersionRefreshSkipped,
			Text: config.Text("versionrefresh.not_global_entry", r.Running, r.Executable, recorded)})
	case VersionRefreshDone:
		out = append(out, VersionRefreshNotice{Code: NoticeVersionRefreshed,
			Text: r.withPending(config.Text("versionrefresh.done", r.Running, elapsed))})
	case VersionRefreshFailed, VersionRefreshCheckFailed:
		out = append(out, VersionRefreshNotice{Code: NoticeVersionRefreshFailed,
			Text: r.withPending(config.Text("versionrefresh.failed", r.Running, elapsed, oneLine(r.Failures)))})
	}
	return out
}

func (r VersionRefresh) withPending(text string) string {
	if len(r.Pending) == 0 {
		return text
	}
	return text + " " + config.Text("versionrefresh.pending", oneLine(r.Pending))
}

func oneLine(items []string) string {
	return strings.Join(strings.Fields(strings.Join(items, "; ")), " ")
}

var (
	runningFromGlobalEntry = install.RunningFromGlobalEntry
	versionRefreshInjected atomic.Bool
)

func RefreshForVersion() VersionRefresh {
	out := VersionRefresh{Running: version.String()}
	if testing.Testing() && !versionRefreshInjected.Load() {
		return out
	}
	home, err := remote.Home()
	if err != nil {
		return out.failBefore(err)
	}
	record, err := remote.ReadHostRecord(home)
	if err != nil {
		return out.failBefore(err)
	}
	out.Recorded = record.Version
	if record.Version == out.Running {
		return out
	}
	global, err := runningFromGlobalEntry()
	if err != nil {
		return out.failBefore(err)
	}
	if !global {
		out.Status = VersionRefreshNotGlobalEntry
		out.Executable, _ = os.Executable()
		return out
	}
	release, taken, err := remote.TryVersionRefreshLock(home)
	if err != nil {
		return out.failBefore(err)
	}
	if !taken {
		out.Status = VersionRefreshBusy
		return out
	}
	defer release()
	if record, err = remote.ReadHostRecord(home); err != nil {
		return out.failBefore(err)
	}
	if record.Version == out.Running {
		return out
	}
	start := time.Now()
	out.runSteps(record)
	out.Elapsed = time.Since(start)
	if len(out.Failures) > 0 {
		out.Status = VersionRefreshFailed
	} else {
		out.Status = VersionRefreshDone
	}
	return out
}

func (r VersionRefresh) failBefore(err error) VersionRefresh {
	r.Status = VersionRefreshCheckFailed
	r.Failures = append(r.Failures, err.Error())
	return r
}

func (r *VersionRefresh) runSteps(record remote.HostRecord) {
	var v1Pending bool
	var preSummary *config.V1ConfigSummary
	if record.V1MigrationGuidedAt == "" {
		cwd, _ := os.Getwd()
		if record.V1MigrationPending || detectV1(cwd).Detected {
			v1Pending = true
			if record.V1MigrationSummary != nil {
				copied := *record.V1MigrationSummary
				preSummary = &copied
			} else if inspected, err := config.InspectV1ConfigMigration(); err == nil {
				preSummary = &inspected
			}
			savePendingV1Migration(preSummary, record.V1MigrationBackupPath)
		}
	}
	var steps SetupResult
	setupOpts := SetupOptions{Source: SetupRefresh}
	if v1Pending {
		setupOpts.AfterConfigRepair = func(backupPath string) {
			savePendingV1Migration(preSummary, backupPath)
		}
	}
	CaptureReport(func() { steps = RunInstallSteps(setupOpts) })
	r.Steps = steps
	r.Failures = append(r.Failures, steps.Failures...)
	r.Pending = append(r.Pending, steps.Pending...)
	r.addPending(record)
}

func (r *VersionRefresh) addPending(record remote.HostRecord) {
	pathList := os.Getenv("PATH")
	if record.Scan != nil && record.Scan.Path != "" {
		pathList = record.Scan.Path
	}
	if binaries := install.PathKanderExecutables(pathList); pathCleanupOffered(binaries) {
		r.Pending = append(r.Pending, config.Text("menu.doctor_confirm_path_cleanup", len(binaries)))
	}
}
