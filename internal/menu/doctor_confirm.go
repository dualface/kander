package menu

import (
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
)

// confirmationsOf is the seam of doctorJSON: tests replace it to leave the probing of the
// machine's agents and terminal tools out.
var confirmationsOf = doctorConfirmations

// doctorConfirmations lists, without writing or printing anything, what an interactive doctor
// would ask the person about before it repairs: the replacement of an unusable agent, the storing
// of a session file, the herdr install, the upgrade of an outdated Homebrew copy, and the cleanup
// of other kander executables on PATH. Locally modified rule files are not among them: the
// install steps back them up and replace them without asking. With --json none of these can be
// answered, so a non-empty list refuses the whole run before any repair.
func doctorConfirmations(tools TerminalTools, binaries []install.PathKanderBinary) []string {
	var reasons []string
	if scope, raw, err := config.LoadScopeRaw(true); err == nil {
		chat, _ := raw["chat_agent"].(string)
		agents := findAgents(scope)
		for _, plan := range planToolReplacements(scope, agents, chat != "") {
			if len(plan.candidates) > 0 {
				reasons = append(reasons, config.Text("menu.doctor_confirm_agent_replacement", plan.field, plan.current))
			}
		}
		for _, name := range config.AgentNames(scope) {
			if _, _, ok := sessionFileInheritSpec(scope, name); ok {
				reasons = append(reasons, config.Text("menu.doctor_confirm_session_file", name))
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

// refuseDoctorConfirmations is the error of a doctor run that has something to ask: the
// interactive_required refusal, with the first thing it would have asked in its text.
func refuseDoctorConfirmations(reasons []string) error {
	return command.Interactive(config.Text("menu.doctor_confirm_required", reasons[0], len(reasons)))
}
