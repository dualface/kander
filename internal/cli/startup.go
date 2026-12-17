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
	top := c
	for top.HasParent() && top.Parent().HasParent() {
		top = top.Parent()
	}
	switch top.Name() {
	case "agent", "hook", "events":
		return true
	}
	return false
}

func startupExempt(c *cobra.Command) bool {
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
