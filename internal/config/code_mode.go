package config

// CodeModeAgent is the one agent whose entry agents.<name>.executor_code_mode
// applies to: the built-in claude.
const CodeModeAgent = "claude"

// executorCodeModeKey is the JSON key of AgentDefinition.ExecutorCodeMode.
const executorCodeModeKey = "executor_code_mode"

// ExecutorCodeMode reports agents.claude.executor_code_mode: whether the claude
// executions this host starts run with Claude Code's Code Mode. A missing key
// is false. The value is a host setting: Load drops it from the project
// overlay before the merge (see dropOverlayScopeOnlyFields), so only the scope
// config file decides it.
func ExecutorCodeMode(cfg *Config) bool {
	return cfg != nil && cfg.Agents[CodeModeAgent].ExecutorCodeMode
}

// SetExecutorCodeMode writes agents.claude.executor_code_mode and nothing else
// of the agents section: the rest of the claude entry stays as it is, a
// configuration without that entry gets one that holds only this key, and an
// entry left empty by turning the switch off goes.
func SetExecutorCodeMode(cfg *Config, on bool) {
	if cfg.Agents == nil {
		cfg.Agents = map[string]AgentDefinition{}
	}
	entry := cfg.Agents[CodeModeAgent]
	entry.ExecutorCodeMode = on
	if entry == (AgentDefinition{}) {
		delete(cfg.Agents, CodeModeAgent)
		return
	}
	cfg.Agents[CodeModeAgent] = entry
}

// validateExecutorCodeMode refuses a value that is not a JSON boolean, on any
// entry: a misplaced key is ignored, but never a malformed one.
func validateExecutorCodeMode(name string, fields map[string]any) error {
	value, exists := fields[executorCodeModeKey]
	if !exists {
		return nil
	}
	if _, ok := value.(bool); !ok {
		return agentDefinitionError(name, Text("config.agent_executor_code_mode"))
	}
	return nil
}

// scanMisplacedCodeMode lists executor_code_mode on the usable entries of agents
// other than claude. The key is ignored there and the entry stays usable; the
// value is written back on save like the other ignored items.
func scanMisplacedCodeMode(raw any, defs map[string]AgentDefinition) []Ignored {
	obj, ok := asObject(raw)
	if !ok {
		return nil
	}
	var out []Ignored
	for name, value := range obj {
		if _, usable := defs[name]; !usable || name == CodeModeAgent {
			continue
		}
		fields, _ := asObject(value)
		if v, declared := fields[executorCodeModeKey]; declared {
			out = append(out, Ignored{Path: []string{"agents", name, executorCodeModeKey}, Kind: IgnoredMisplacedField, Reason: Text("config.executor_code_mode_claude_only"), Value: v})
		}
	}
	return out
}
