package launch

import (
	"maps"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
)

const (
	launchKindCard   = "card"
	launchKindChat   = "chat"
	launchKindTriage = "triage"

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

func mergeEnvLayer(dst, src map[string]string) map[string]string {
	if dst == nil {
		dst = map[string]string{}
	}
	if len(src) == 0 {
		return dst
	}
	if !runtimeWindows() {
		maps.Copy(dst, src)
		return dst
	}
	for _, k := range slices.Sorted(maps.Keys(src)) {
		for existing := range dst {
			if strings.EqualFold(existing, k) {
				delete(dst, existing)
			}
		}
		dst[k] = src[k]
	}
	return dst
}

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
		env = mergeEnvLayer(env, expanded)
	}
	if kind == "" {
		kind = launchKindCard
	}
	return mergeEnvLayer(env, map[string]string{
		envKanderAgent:      def.Name,
		envKanderAgentBin:   program.Path,
		envKanderLaunchCWD:  cwd,
		envKanderTaskID:     taskID,
		envKanderLaunchKind: kind,
		envKanderSessionID:  sessionID,
	})
}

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
