package menu

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/terminal/builtin"
)

func herdrCoreUnsupported() bool {
	backend, ok := terminal.Lookup(builtin.HerdrCore)
	return ok && !terminal.SupportsPlatform(backend, isWindowsOS())
}

func herdrCoreUnsupportedText() string {
	key := "terminal.platform_unsupported_windows"
	if isWindowsOS() {
		key = "terminal.platform_unsupported_posix"
	}
	return config.Text(key, builtin.HerdrCore)
}

func herdrCoreInstalled() bool {
	backend, ok := terminal.Lookup(builtin.HerdrCore)
	return ok && !herdrCoreUnsupported() && lookPath(backend.Executable()) != ""
}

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

func agentsWithoutProgramStatus(cfg *config.Config) []string {
	var missing []string
	for _, name := range config.ExecutionAgentsInUse(cfg) {
		if _, ok := config.ProgramStatusApp(config.AgentFor(name)); !ok {
			missing = append(missing, name)
		}
	}
	return missing
}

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

var herdrCoreStatusTimeout = 5 * time.Second

func probeHerdrCoreStatus(program string) (down, unknown string) {
	ctx, cancel := context.WithTimeout(context.Background(), herdrCoreStatusTimeout)
	defer cancel()
	result, err := probe.CaptureContext(ctx, program, []string{"server", "status", "--json"})
	if err != nil {
		return "", config.Text("herdr_core.doctor_status_undecidable", probe.FailureDetail(err))
	}
	if result.Code == 0 {
		var running struct {
			PID *int64 `json:"pid"`
		}
		if json.Unmarshal([]byte(result.Stdout), &running) == nil && running.PID != nil {
			return "", ""
		}
	} else {
		for _, output := range []string{result.Stderr, result.Stdout} {
			var failed struct {
				Error struct {
					Kind    string `json:"kind"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal([]byte(output), &failed) == nil && failed.Error.Kind == "unavailable" {
				return config.Text("herdr_core.doctor_status_unavailable", failed.Error.Message), ""
			}
		}
	}
	detail := strings.TrimSpace(result.Stderr + result.Stdout)
	return "", config.Text("herdr_core.doctor_status_undecidable", detail)
}
