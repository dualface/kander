package cli

import (
	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/menu"
)

const NoticeProjectInstallRetired = "project_install_retired"

var (
	refreshForVersion  = menu.RefreshForVersion
	runningOtherBinary = install.RunningOtherBinary
)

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
	skipOverlay := skipsProjectOverlayMigration(c)
	if skipOverlay {
		restore := config.SuspendProjectOverlayMigration()
		defer restore()
	}
	if c.HasParent() && !skipsVersionRefresh(c) {
		for _, notice := range refreshForVersion().Notices() {
			command.Notify(notice.Code, notice.Text)
		}
	}
	if !skipOverlay {
		config.MigrateProjectOverlayIfReady("")
	}
}

func skipsProjectOverlayMigration(c *cobra.Command) bool {
	if !c.HasParent() {
		return false
	}
	switch topCommandName(c) {
	case "agent", "hook", "events", "config", "list", "show", "next", "check", "subscribe", "host", "order", "policy", "terminal", "doctor":
		return true
	}
	return false
}

func skipsVersionRefresh(c *cobra.Command) bool {
	switch topCommandName(c) {
	case "agent", "hook", "events":
		return true
	}
	return false
}

func topCommandName(c *cobra.Command) string {
	top := c
	for top.HasParent() && top.Parent().HasParent() {
		top = top.Parent()
	}
	return top.Name()
}

func preserveEmptyOverlayForReadOnlyCommands(root *cobra.Command) {
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		if run := c.RunE; run != nil && topCommandName(c) == "events" {
			c.RunE = func(c *cobra.Command, args []string) error {
				restore := config.KeepEmptyOverlay()
				defer restore()
				return run(c, args)
			}
		}
		for _, child := range c.Commands() {
			walk(child)
		}
	}
	walk(root)
}

func startupExempt(c *cobra.Command) bool {
	if c.Name() == "retirement" && c.HasParent() && (c.Parent().Name() == "host" || c.Parent().Name() == "server") {
		return true
	}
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

func warnsAsOtherBinary(c *cobra.Command) bool {
	return !c.HasParent() || (c.Name() == "doctor" && !c.Parent().HasParent())
}
