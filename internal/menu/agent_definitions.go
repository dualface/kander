package menu

import (
	"maps"
	"slices"

	"github.com/dualface/kander/v2/internal/config"
)

// reportAgentDefinitions prints the load outcome of external agent definitions
// and any built-in definition overridden by a global file. An invalid file
// marks doctor unhealthy while leaving built-in fallbacks active.
func reportAgentDefinitions() bool {
	healthy := true
	for _, report := range config.AgentDefinitionInventory() {
		switch {
		case report.Err != nil:
			healthy = false
			warning(config.Text("agent.definition_invalid", report.Err.Error()))
		case report.Source == config.AgentSourceGlobal && report.Active:
			if config.IsBuiltinAgent(report.Name) {
				success(config.Text("agent.definition_loaded_override", report.Path, report.DisplayName, report.Name))
			} else {
				success(config.Text("agent.definition_loaded", report.Path, report.DisplayName))
			}
		case report.Source == config.AgentSourceEmbedded && !report.Active:
			hint(config.Text("agent.definition_overridden", report.Path, report.Name))
		}
	}
	return healthy
}

// reportConfiguredAgentHelpers checks standalone external allocate and
// discovery helper executables (commands whose command[0] is not "{path}")
// declared by any agent currently referenced in cfg.
func reportConfiguredAgentHelpers(cfg *config.Config) bool {
	if cfg == nil {
		return true
	}
	names := configuredAgentNames(cfg)
	healthy := true
	for _, name := range names {
		def, ok := config.LookupAgent(name)
		if !ok {
			continue
		}
		if def.Session.Allocate != nil && len(def.Session.Allocate.Command) > 0 && def.Session.Allocate.Command[0] != "{path}" {
			healthy = checkAgentHelper(name, "allocate", def, def.Session.Allocate.Command[0]) && healthy
		}
		if def.Session.Discovery != nil && len(def.Session.Discovery.Command) > 0 && def.Session.Discovery.Command[0] != "{path}" {
			healthy = checkAgentHelper(name, "discovery", def, def.Session.Discovery.Command[0]) && healthy
		}
	}
	return healthy
}

func checkAgentHelper(name, kind string, def config.AgentDefinition, rawCmd0 string) bool {
	prog, err := config.ResolveHelperProgram(def, rawCmd0, nil)
	if err != nil {
		warning(config.Text("agent.helper_binary_invalid", name, kind, rawCmd0, err.Error()))
		return false
	}
	if prog == nil {
		warning(config.Text("agent.helper_binary_missing", name, kind, rawCmd0))
		return false
	}
	success(config.Text("agent.helper_binary_ok", name, kind, prog.Path))
	return true
}

func configuredAgentNames(cfg *config.Config) []string {
	seen := map[string]struct{}{}
	add := func(name string) {
		if name != "" {
			seen[name] = struct{}{}
		}
	}
	add(cfg.KanbanAgent)
	for _, agent := range cfg.KanbanAgents {
		add(agent)
	}
	add(cfg.ChatAgent)
	for _, byRole := range cfg.Reviewers {
		for _, reviewer := range byRole {
			add(reviewer)
		}
	}
	for _, role := range cfg.Models.ReviewRoles {
		add(role["large_agent"])
		add(role["small_agent"])
	}
	return slices.Sorted(maps.Keys(seen))
}
