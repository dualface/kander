package launch

import "github.com/dualface/kander/v2/internal/terminal"

// refuseNativeResume keeps the boundary of foreground and console: a session there
// has no native resume, whichever side of the relaunch has no pane. A relaunch would
// leave the immutable identity naming the old process, and beside a live executor it
// would be a second one. An explicit takeover opens a new record and is not refused.
func refuseNativeResume(task, text string, plan LaunchPlan) error {
	window := metadataFrom(text, windowField)
	direct := terminal.HasCapability(window, func(c terminal.Capabilities) bool { return !c.Container })
	if !direct && plan.capabilities().Container {
		return nil
	}
	return launchError("launch.native_resume_unsupported", task, orNA(window))
}
