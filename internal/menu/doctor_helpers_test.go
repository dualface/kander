package menu

import "github.com/dualface/kander/v2/internal/config"

// repairDoctorConfig is doctor's configuration repair outside the install steps: the adjust of
// doctorConfigAdjust applied through config.Repair, then its report.
func repairDoctorConfig(agents map[string]agentState, tools TerminalTools, interactive bool) (*config.Config, bool) {
	adjust, report := doctorConfigAdjust(agents, tools, interactive)
	cfg, _, err := config.Repair(adjust)
	if err != nil {
		return nil, false
	}
	return cfg, report()
}

// printDoctorWithTools runs a direct doctor and writes its check lines into the current report
// sink, so a test that captures the report sees every check line.
func printDoctorWithTools(tools TerminalTools, interactive bool) bool {
	outcome := runDoctor(directDoctorRun(tools, pathKanderBinaries(), interactive), reportStyle{}, nil)
	for _, line := range outcome.Checks {
		emit(line.Level, line.Text)
	}
	return outcome.Healthy
}
