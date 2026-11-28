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

// refreshForVersion is the version refresh the startup maintenance runs, autoCleanLegacy the
// legacy cleanup, and runningOtherBinary reports another binary beside a Homebrew kander; tests
// replace them.
var (
	refreshForVersion  = menu.RefreshForVersion
	autoCleanLegacy    = install.AutoCleanLegacy
	runningOtherBinary = install.RunningOtherBinary
)

// startupMaintenance runs before the body of every command that is not exempt: it names a
// retired project install the binary runs from, runs the version refresh when host.json records
// another kander version than the running one, and removes what earlier releases wrote into the
// agents' global rules files, once per configuration directory. They report through notices and
// never fail the command. Bare kander runs no version refresh: the TUI runs its startup check,
// which enters the install flow while the install steps of this version have not completed.
// Bare kander and doctor run by another binary beside a Homebrew kander skip the legacy cleanup
// and keep an empty project overlay: they only warn and read, and the Homebrew kander cleans up
// when it runs.
func startupMaintenance(c *cobra.Command) {
	if startupExempt(c) {
		return
	}
	otherBinary := false
	if warnsAsOtherBinary(c) {
		if _, otherBinary = runningOtherBinary(); otherBinary {
			config.KeepEmptyOverlay()
		}
	}
	if root, ok := config.LegacyProjectInstallRoot(); ok {
		command.Notify(NoticeProjectInstallRetired, config.Text("projectrules.legacy_entry_notice", root))
	}
	if c.HasParent() {
		for _, notice := range refreshForVersion().Notices() {
			command.Notify(notice.Code, notice.Text)
		}
	}
	if otherBinary {
		return
	}
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		return
	}
	for _, notice := range install.LegacyCleanupNotices(autoCleanLegacy(paths)) {
		command.Notify(notice.Code, notice.Text)
	}
}

// startupExempt reports the commands that skip startupMaintenance, the version refresh included:
// the ones that only print static text (version, help), install, which writes nothing before its
// confirmation page and then runs the install steps itself, uninstall, which removes the global
// injection itself, the background worker and the foreground server (a managed service runs it
// too), which other kander commands start, and guard-write, which agent hooks call before every
// write.
func startupExempt(c *cobra.Command) bool {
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
