package launch

import (
	"context"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
)

func attachPrompt(plan *LaunchPlan, args []string, prompt string) []string {
	return attachPromptWithTemplate(plan, nil, args, prompt)
}

func newAgentSession(agent string, program *process.AgentProgram, configs ...*config.Config) (AgentSession, error) {
	var cfg *config.Config
	if len(configs) > 0 {
		cfg = configs[0]
	}
	return newAgentSessionWithContext(sessionLaunch{AgentName: agent, Program: program}, cfg)
}

func agentArguments(agent string, model map[string]string, tier string, session AgentSession, resume bool, configs ...*config.Config) ([]string, error) {
	var cfg *config.Config
	if len(configs) > 0 {
		cfg = configs[0]
	}
	modelID := config.KanbanModelFor(model, tier)
	return expandAgentInvocation(agent, modelID, config.KanbanEffortFor(model, tier), session, resume, cfg)
}

func enumerateAgentSessions(ctx context.Context, disc *config.SessionDiscovery, program *process.AgentProgram, cwd, taskID string) ([]string, error) {
	return enumerateAgentSessionsWithLaunch(ctx, sessionLaunch{
		Program:    program,
		CWD:        cwd,
		TaskID:     taskID,
		Definition: &config.AgentSessionDefinition{Mode: "discovered", Discovery: disc},
	}, "snapshot", "", "")
}
