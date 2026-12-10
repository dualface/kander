package launch

import (
	"maps"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
)

const (
	launchKindCard        = "card"
	launchKindOrchestrate = "orchestrate"
	launchKindChat        = "chat"
	launchKindTriage      = "triage"

	envKanderAgent          = "KANDER_AGENT"
	envKanderAgentBin       = "KANDER_AGENT_BIN"
	envKanderLaunchCWD      = "KANDER_LAUNCH_CWD"
	envKanderTaskID         = "KANDER_TASK_ID"
	envKanderLaunchKind     = "KANDER_LAUNCH_KIND"
	envKanderSessionID      = "KANDER_SESSION_ID"
	envKanderDiscoveryPhase = "KANDER_DISCOVERY_PHASE"
	envKanderLaunchStart    = "KANDER_LAUNCH_START"
	envKanderPromptFile     = "KANDER_PROMPT_FILE"
)

// agentLaunchEnvironment builds the base launch environment for an agent
// start/resume: user-declared def.Env first, then standard KANDER_* launch
// context variables so Kander context always takes precedence over def.Env.
func agentLaunchEnvironment(def config.AgentDefinition, program process.AgentProgram, cwd, taskID, kind, sessionID, model, effort, settingsFile string) map[string]string {
	env := map[string]string{}
	if expanded := config.ExpandAgentEnv(def.Env, config.AgentEnvValues{
		Model:           model,
		Effort:          effort,
		Session:         sessionID,
		SessionSettings: settingsFile,
		CWD:             cwd,
		TaskID:          taskID,
		DefDir:          def.DefinitionDir,
		Path:            program.Path,
	}); len(expanded) > 0 {
		maps.Copy(env, expanded)
	}
	if kind == "" {
		kind = launchKindCard
	}
	env[envKanderAgent] = def.Name
	env[envKanderAgentBin] = program.Path
	env[envKanderLaunchCWD] = cwd
	env[envKanderTaskID] = taskID
	env[envKanderLaunchKind] = kind
	env[envKanderSessionID] = sessionID
	return env
}

// helperContextEnv returns the standard KANDER_* context environment variables
// injected into session.allocate and session.discovery helper commands.
func helperContextEnv(agentName, agentBin, cwd, taskID, kind string) map[string]string {
	if kind == "" {
		kind = launchKindCard
	}
	return map[string]string{
		envKanderAgent:      agentName,
		envKanderAgentBin:   agentBin,
		envKanderLaunchCWD:  cwd,
		envKanderTaskID:     taskID,
		envKanderLaunchKind: kind,
	}
}
