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
	if c.HasParent() && !skipsVersionRefresh(c) {
		for _, notice := range refreshForVersion().Notices() {
			command.Notify(notice.Code, notice.Text)
		}
	}
}

func skipsVersionRefresh(c *cobra.Command) bool {
	switch topCommandName(c) {
	case "agent", "hook", "event", "migrate":
		return true
	case "project":
		switch c.Name() {
		case "rename", "rebind", "set-server", "init", "set":
			return true
		case "list":
			return c.Flags().Changed("data")
		}
	}
	return false
}

func keepsEmptyOverlay(c *cobra.Command) bool {
	top := topCommandName(c)
	return top == "event" || top == "project" || top == "migrate"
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
		if run := c.RunE; run != nil && keepsEmptyOverlay(c) {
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
	if !c.HasParent() && isMSIXStartupActivation() {
		return true
	}
	if c.Name() == "retirement" && c.HasParent() && (c.Parent().Name() == "host" || c.Parent().Name() == "server") {
		return true
	}
	if c.Name() == "forget" && c.HasParent() && c.Parent().Name() == "host" {
		return true
	}
	if c.HasParent() && c.Parent().Name() == "service" && (c.Name() == "run" || c.Name() == "msix-startup" || c.Name() == "msix-supervise") {
		return true
	}
	top := c
	for top.HasParent() && top.Parent().HasParent() {
		top = top.Parent()
	}
	switch top.Name() {
	case "update":
		return top.Flags().NArg() == 0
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
