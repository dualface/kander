package launch

import (
	"github.com/dualface/kander/v2/internal/config"
)

// agentPreflight runs, read-only, the agent check of a launch that has not
// prepared its plan yet, so an entrance can refuse before its own first write
// (a TUI backlog move): an agent this version cannot use is refused with the
// reason. Every launcher runs every usable agent, including a program status
// terminal with an agent that does not report.
func agentPreflight(cfg *config.Config, agent string) error {
	if !config.HasAgent(cfg, agent) {
		return unavailableAgentError(cfg, agent)
	}
	return nil
}
