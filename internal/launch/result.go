package launch

import (
	"errors"
	"strings"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/terminal"
)

type launchResult struct {
	Action     string `json:"action"`
	TaskID     string `json:"task_id"`
	Size       string `json:"size,omitempty"`
	Tier       string `json:"tier,omitempty"`
	Agent      string `json:"agent,omitempty"`
	Launcher   string `json:"launcher,omitempty"`
	Address    string `json:"address,omitempty"`
	Replayed   bool   `json:"replayed"`
	Superseded bool   `json:"superseded"`
}

func startedExit(action string, entry board.Entry, tier, agentName string, plan LaunchPlan, outcome LaunchOutcome) int {
	if command.JSON() {
		result := launchResult{Action: action, TaskID: entry.TaskID, Size: entry.Kind, Tier: tier, Agent: agentName, Replayed: outcome.Replayed}
		if plan.Launcher != "" {
			result.Launcher = plan.Launcher
			if plan.capabilities().Container {
				result.Address = terminal.FormatAddress(plan.backend(), plan.address(outcome))
			}
		}
		return command.Result(result)
	}
	if err := reportLaunch(t("launch.started"), entry, tier, agentName, plan, outcome); err != nil {
		return exitLaunch(err)
	}
	return 0
}

func supersededExit(action, task string, plan LaunchPlan, outcome LaunchOutcome) int {
	if command.JSON() {
		return command.Result(launchResult{Action: action, TaskID: task, Superseded: true})
	}
	stepAside(task, plan, outcome)
	return 0
}

func refuseTerminalLauncher(plan LaunchPlan) error {
	if !command.JSON() || plan.capabilities().Container {
		return nil
	}
	return command.Interactive(t("launch.interactive_launcher", plan.Launcher))
}

func RefuseTerminalLauncher(requested string) error {
	if !command.JSON() {
		return nil
	}
	cfg, err := loadEffective()
	if err != nil {
		return nil
	}
	return refuseConfiguredLauncher(cfg, requested)
}

func refuseConfiguredLauncher(cfg *config.Config, requested string) error {
	launcher := strings.TrimSpace(requested)
	if launcher == "" {
		launcher = cfg.Launcher
	}
	if !config.ValidLauncherName(launcher) {
		return nil
	}
	resolved, err := resolveStartLauncher(launcher, false)
	if err != nil {
		return nil
	}
	return refuseTerminalLauncher(LaunchPlan{Launcher: resolved})
}

func unresolvedFailure(unresolved *UnresolvedError) error {
	lines := []string{unresolved.Error(), t(unresolved.nextStepsHeader())}
	for _, step := range unresolved.NextSteps() {
		lines = append(lines, "  "+step)
	}
	return &command.Failure{Code: "launch_unresolved", Status: exitUnresolved, Err: errors.New(strings.Join(lines, "\n"))}
}
