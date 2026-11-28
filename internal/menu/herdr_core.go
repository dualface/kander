package menu

import (
	"strings"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/terminal/builtin"
)

// herdrCoreUnsupported reports whether the active definition, which a user
// file may replace, cannot run on this platform; a launch refuses it then.
func herdrCoreUnsupported() bool {
	backend, ok := terminal.Lookup(builtin.HerdrCore)
	return ok && !terminal.SupportsPlatform(backend, isWindowsOS())
}

// herdrCoreUnsupportedText says which platform the active definition lacks.
func herdrCoreUnsupportedText() string {
	key := "terminal.platform_unsupported_windows"
	if isWindowsOS() {
		key = "terminal.platform_unsupported_posix"
	}
	return config.Text(key, builtin.HerdrCore)
}

// herdrCoreInstalled reports whether the active definition can run here and
// its program is on PATH.
func herdrCoreInstalled() bool {
	backend, ok := terminal.Lookup(builtin.HerdrCore)
	return ok && !herdrCoreUnsupported() && lookPath(backend.Executable()) != ""
}

// validateHerdrCoreLauncher checks the configured herdr-core launcher: hc on
// PATH and a running core. Execution agents that do not report their status
// through OSC 7501 still run there, proved by their session marker, so they
// only get a hint that their state is not shown.
func validateHerdrCoreLauncher(cfg *config.Config, tools TerminalTools) bool {
	if herdrCoreUnsupported() {
		warning(herdrCoreUnsupportedText())
		return false
	}
	if !tools.HerdrCore.Available() {
		warning(config.Text("herdr_core.doctor_not_in_path"))
		return false
	}
	healthy := true
	if tools.HerdrCoreUnknown != "" {
		healthy = false
		warning(tools.HerdrCoreUnknown)
	}
	if tools.HerdrCoreDown != "" {
		healthy = false
		warning(config.Text("herdr_core.doctor_launcher_not_running", tools.HerdrCoreDown))
	}
	if missing := agentsWithoutProgramStatus(cfg); len(missing) > 0 {
		hint(config.Text("herdr_core.doctor_agents_unreported", strings.Join(missing, ", ")))
	}
	if healthy {
		hint(config.Text("herdr_core.doctor_ready"))
	}
	return healthy
}

// agentsWithoutProgramStatus lists the configured execution agents (both task
// scales and the chat agent) that do not declare OSC 7501 reports.
func agentsWithoutProgramStatus(cfg *config.Config) []string {
	var missing []string
	for _, name := range config.ExecutionAgentsInUse(cfg) {
		if _, ok := config.ProgramStatusApp(config.AgentFor(cfg, name)); !ok {
			missing = append(missing, name)
		}
	}
	return missing
}

// herdrCoreLauncherChoices offers herdr-core when the active definition runs
// on this platform and its program is installed. A configured herdr-core stays
// visible otherwise: labelled with the unsupported platform when the definition
// cannot run here, else with the not-installed note.
func herdrCoreLauncherChoices(cfg *config.Config) []Choice {
	installed := herdrCoreInstalled()
	if !installed && cfg.Launcher != builtin.HerdrCore {
		return nil
	}
	label := config.Text("herdr_core.menu_choice")
	switch {
	case herdrCoreUnsupported():
		label = herdrCoreUnsupportedText()
	case !installed:
		label += config.Text("menu.not_currently_installed")
	}
	return []Choice{{Value: builtin.HerdrCore, Label: label}}
}
