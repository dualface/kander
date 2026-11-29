package tui

import "github.com/dualface/kander/v2/internal/config"

func codeModeFocusKey() string { return "executor_code_mode" }

// addLaunchSwitches appends the switches below the launcher: the extended
// launch timeouts and the Code Mode of the claude executor.
func (b *formBinding) addLaunchSwitches(p *optionsPanel) {
	b.addLaunchTimeoutsField(p)
	b.addCodeModeField(p)
}

func (b *formBinding) applyLaunchSwitches(p *optionsPanel) {
	b.applyLaunchTimeouts(p)
	b.applyCodeMode(p)
}

// addCodeModeField appends agents.claude.executor_code_mode, separated by a
// blank line. It is a host setting the project overlay cannot hold, so only the
// Global tab shows it.
func (b *formBinding) addCodeModeField(p *optionsPanel) {
	if p.session.EditingOverlay() {
		return
	}
	b.addSpacer()
	b.codeMode = config.ExecutorCodeMode(p.session.Config)
	b.fieldIndex[codeModeFocusKey()] = b.focusable
	b.addField(inlineConfirm().
		Title(optionTitle(t("tui.executor_code_mode"))).
		Description(tip(t("tui.executor_code_mode_tip"))).
		Value(&b.codeMode))
}

func (b *formBinding) applyCodeMode(p *optionsPanel) {
	session := p.session
	if session.EditingOverlay() || config.ExecutorCodeMode(session.Config) == b.codeMode {
		return
	}
	session.SetExecutorCodeMode(b.codeMode)
	p.markDirty()
}
