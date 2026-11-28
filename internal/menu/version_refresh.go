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

// The version refresh brings what a kander version writes outside its binary up to that version
// the first time the global entry runs a subcommand with a version host.json does not record. It
// runs the install steps without the services and without a question (RunInstallSteps with
// SetupRefresh); what doctor would have to ask about is listed as pending. It never records the
// install completion: bare kander still enters the install flow for the new version.

// VersionRefreshStatus says what one call of RefreshForVersion did.
type VersionRefreshStatus int

const (
	// VersionRefreshCurrent means host.json already records the running version, or the call
	// was not made (a test without the refresh injected).
	VersionRefreshCurrent VersionRefreshStatus = iota
	// VersionRefreshNotGlobalEntry means the running binary is not the global entry, so it only
	// names the mismatch.
	VersionRefreshNotGlobalEntry
	// VersionRefreshBusy means another kander process holds the refresh lock.
	VersionRefreshBusy
	// VersionRefreshDone means every step succeeded and host.json records the running version.
	VersionRefreshDone
	// VersionRefreshFailed means a step failed; nothing was recorded, so the next command tries
	// again.
	VersionRefreshFailed
	// VersionRefreshCheckFailed means the check before the steps failed (host.json, the global
	// entry, or the lock could not be read); no step ran.
	VersionRefreshCheckFailed
)

// VersionRefresh is the outcome of one RefreshForVersion call.
type VersionRefresh struct {
	Status VersionRefreshStatus
	// Running is the version of this binary; Recorded the version host.json held.
	Running, Recorded string
	// Executable is the running binary, named when it is not the global entry.
	Executable string
	// Elapsed is how long the steps took.
	Elapsed time.Duration
	// Pending lists what kander doctor would ask about or must run for; it is not a failure.
	Pending []string
	// Failures lists the failed steps.
	Failures []string
	// Cleanup is what the shared legacy cleanup removed and kept.
	Cleanup []install.LegacyCleanupNotice
	// Steps is what the install steps did.
	Steps SetupResult
}

// VersionRefreshNotice is one line of the outcome with its --json notice code.
type VersionRefreshNotice struct {
	Code string
	Text string
}

// Ran reports whether the steps ran, to the end or to a failure.
func (r VersionRefresh) Ran() bool {
	return r.Status == VersionRefreshDone || r.Status == VersionRefreshFailed
}

// Notice codes of the version refresh.
const (
	NoticeVersionRefreshed      = "version_refreshed"
	NoticeVersionRefreshFailed  = "version_refresh_failed"
	NoticeVersionRefreshSkipped = "version_refresh_skipped"
)

// Notices renders the outcome: one line for the refresh itself, then the lines of the global
// injection cleanup. A refresh that was not needed or found the lock taken renders nothing.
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
	for _, notice := range r.Cleanup {
		out = append(out, VersionRefreshNotice(notice))
	}
	return out
}

func (r VersionRefresh) withPending(text string) string {
	if len(r.Pending) == 0 {
		return text
	}
	return text + " " + config.Text("versionrefresh.pending", oneLine(r.Pending))
}

// oneLine joins items into one line of text.
func oneLine(items []string) string {
	return strings.Join(strings.Fields(strings.Join(items, "; ")), " ")
}

// Seams of the refresh: tests decide whether the running binary is the global entry, and only a
// test that injects the refresh lets RefreshForVersion run at all.
var (
	runningFromGlobalEntry = install.RunningFromGlobalEntry
	versionRefreshInjected atomic.Bool
)

// RefreshForVersion runs the version refresh when host.json records another version than the
// running one, or none. Only the global entry refreshes; another binary only reports the
// mismatch. The refresh holds a lock and never waits for it: a process that finds it taken skips
// the refresh. It never fails the caller: the outcome carries what to report.
func RefreshForVersion() VersionRefresh {
	out := VersionRefresh{Running: version.String()}
	if testing.Testing() && !versionRefreshInjected.Load() {
		// A test of another package that runs a command must never touch the real home.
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
	// Another process may have finished the refresh between the first read and the lock.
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

// runSteps runs the install steps as the version refresh: no services, no questions, and
// config.json repaired only when it exists. What doctor would ask about is pending.
func (r *VersionRefresh) runSteps(record remote.HostRecord) {
	var steps SetupResult
	// The refresh reports through notices; the lines the steps write are dropped.
	CaptureReport(func() { steps = RunInstallSteps(SetupOptions{Source: SetupRefresh}) })
	r.Steps = steps
	r.Failures = append(r.Failures, steps.Failures...)
	r.Pending = append(r.Pending, steps.Pending...)
	for _, notice := range install.LegacyCleanupNotices(steps.Cleanup) {
		if notice.Code != install.NoticeGlobalRulesCleanupFailed {
			r.Cleanup = append(r.Cleanup, notice)
		}
	}
	r.addPending(record)
}

// addPending lists what an interactive doctor would ask about: the session file stores and the
// cleanup of other kander executables on PATH.
func (r *VersionRefresh) addPending(record remote.HostRecord) {
	if scope, err := config.LoadScope(true); err == nil {
		for _, name := range config.AgentNames(scope) {
			if _, _, ok := sessionFileInheritSpec(scope, name); ok {
				r.Pending = append(r.Pending, config.Text("menu.doctor_confirm_session_file", name))
			}
		}
	}
	pathList := os.Getenv("PATH")
	if record.Scan != nil && record.Scan.Path != "" {
		pathList = record.Scan.Path
	}
	if binaries := install.PathKanderExecutables(pathList); pathCleanupOffered(binaries) {
		r.Pending = append(r.Pending, config.Text("menu.doctor_confirm_path_cleanup", len(binaries)))
	}
}
