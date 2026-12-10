package cli

import (
	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/menu"
)

// NoticeProjectInstallRetired is the notice code of a kander that runs from a retired project
// install directory.
const NoticeProjectInstallRetired = "project_install_retired"

// refreshForVersion is the version refresh the startup maintenance runs, and runningOtherBinary
// reports another binary beside a Homebrew kander; tests replace them.
var (
	refreshForVersion  = menu.RefreshForVersion
	runningOtherBinary = install.RunningOtherBinary
)

// startupMaintenance binds the configured language before the body of every non-exempt
// command, then names a
// retired project install the binary runs from, and runs the version refresh when host.json
// records another kander version than the running one. They report through notices and never
// fail the command. Bare kander runs no version refresh: the TUI runs its startup check, which
// enters the install flow while the install steps of this version have not completed. Neither
// removes what earlier releases wrote into agent directories: only doctor and install do, and
// report it in the doctor report. Bare kander and doctor run by another binary beside a Homebrew
// kander keep an empty project overlay: they only warn and read.
func startupMaintenance(c *cobra.Command) {
	if startupExempt(c) {
		return
	}
	if warnsAsOtherBinary(c) {
		if _, otherBinary := runningOtherBinary(); otherBinary {
			config.KeepEmptyOverlay()
		}
	}
	config.BindEffectiveLanguage()
	if root, ok := config.LegacyProjectInstallRoot(); ok {
		command.Notify(NoticeProjectInstallRetired, config.Text("projectrules.legacy_entry_notice", root))
	}
	if c.HasParent() && !skipsVersionRefresh(c) {
		for _, notice := range refreshForVersion().Notices() {
			command.Notify(notice.Code, notice.Text)
		}
	}
}

// skipsVersionRefresh reports commands that keep language binding and notices
// from startupMaintenance but must stay strictly read-only and never trigger
// write-side version refresh (rule sync / config repair).
func skipsVersionRefresh(c *cobra.Command) bool {
	top := c
	for top.HasParent() && top.Parent().HasParent() {
		top = top.Parent()
	}
	return top.Name() == "agent"
}

// startupExempt reports the commands that skip startupMaintenance, the version refresh included:
// the ones that only print static text (version, help), install, which writes nothing before its
// confirmation page and then runs the install steps itself, uninstall, which removes the global
// injection itself, the background worker and the foreground server (a managed service runs it
// too), which other kander commands start, and guard-write, which agent hooks call before every
// write. host forget owns its no-write preflight and skips maintenance as well.
func startupExempt(c *cobra.Command) bool {
	// Forget must remain read-only until its own validation, probe and confirmation finish.
	if c.Name() == "forget" && c.HasParent() && c.Parent().Name() == "host" {
		return true
	}
	top := c
	for top.HasParent() && top.Parent().HasParent() {
		top = top.Parent()
	}
	switch top.Name() {
	case "version", "help", "install", "uninstall", "worker", "guard-write":
		return true
	case "server":
		if foreground, err := c.Flags().GetBool("foreground"); err == nil && foreground {
			return true
		}
	}
	return false
}

// warnsAsOtherBinary reports the commands that warn about another binary beside a Homebrew
// kander and then write nothing: bare kander and doctor.
func warnsAsOtherBinary(c *cobra.Command) bool {
	return !c.HasParent() || (c.Name() == "doctor" && !c.Parent().HasParent())
}
