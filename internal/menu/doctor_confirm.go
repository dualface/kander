package menu

import (
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
)

var confirmationsOf = doctorConfirmations

func doctorConfirmations(tools TerminalTools, binaries []install.PathKanderBinary) []string {
	var reasons []string
	if scope, raw, err := config.LoadScopeRaw(true); err == nil {
		chat, _ := raw["chat_agent"].(string)
		orch, _ := raw["orchestrator_agent"].(string)
		agents := findAgents(scope)
		for _, plan := range planToolReplacements(scope, agents, chat != "", orch != "") {
			if len(plan.candidates) > 0 {
				reasons = append(reasons, config.Text("menu.doctor_confirm_agent_replacement", plan.field, plan.current))
			}
		}
	}
	if tools.NeedsHerdrInstall() {
		reasons = append(reasons, config.Text("menu.doctor_confirm_herdr_install"))
	}
	if brewKanderOutdated(binaries) {
		reasons = append(reasons, config.Text("menu.doctor_confirm_brew_upgrade"))
	}
	if pathCleanupOffered(binaries) {
		reasons = append(reasons, config.Text("menu.doctor_confirm_path_cleanup", len(binaries)))
	}
	return reasons
}

func refuseDoctorConfirmations(reasons []string) error {
	return command.Interactive(config.Text("menu.doctor_confirm_required", reasons[0], len(reasons)))
}
