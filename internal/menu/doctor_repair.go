package menu

import (
	"slices"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/terminal/builtin"
	"github.com/dualface/kander/v2/internal/terminal/direct"
)

var askDoctorAgentChoice = askChoice

func doctorConfigAdjust(agents map[string]agentState, tools TerminalTools, interactive bool) (adjust func(*config.Config), report func() bool) {
	var changes, warnings []string
	language := "en"
	text := func(id string, args ...any) string {
		return i18n.Text(language, id, args...)
	}
	_, overlay, overlayErr := config.ReadOverlay("")
	decisions := toolRepairDecisions{fields: map[string]string{}, chatExplicit: true, orchestratorExplicit: true}
	if scope, raw, loadErr := config.LoadScopeRaw(true); loadErr == nil {
		chatValue, _ := raw["chat_agent"].(string)
		orchValue, _ := raw["orchestrator_agent"].(string)
		decisions.chatExplicit = chatValue != ""
		decisions.orchestratorExplicit = orchValue != ""
		if interactive {
			language = scope.Language
			decisions.fields = collectToolReplacements(planToolReplacements(scope, agents, decisions.chatExplicit, decisions.orchestratorExplicit), text)
		}
	}
	var mergeErr error
	adjust = func(cfg *config.Config) {
		language = cfg.Language
		policy := cfg
		if overlayErr == nil && overlay != nil {
			merged, err := config.ApplyOverlay(cfg, overlay)
			if err != nil {
				mergeErr = err
			} else {
				policy = merged
			}
		}
		changes, warnings = repairConfiguredTools(cfg, policy, agents, tools, decisions, text)
	}
	report = func() bool {
		if overlayErr != nil {
			warning(overlayErr.Error())
		}
		if mergeErr != nil {
			warning(mergeErr.Error())
		}
		for _, change := range changes {
			success(text("setup.config_changed", change))
		}
		for _, item := range warnings {
			warning(item)
		}
		return overlayErr == nil
	}
	return adjust, report
}

type toolReplacement struct {
	field       string
	current     string
	candidates  []string
	defaultFrom string
	fallback    string
}

type toolRepairDecisions struct {
	fields               map[string]string
	chatExplicit         bool
	orchestratorExplicit bool
}

func planToolReplacements(cfg *config.Config, agents map[string]agentState, chatExplicit bool, orchestratorExplicit ...bool) []toolReplacement {
	orchExplicit := chatExplicit
	if len(orchestratorExplicit) > 0 {
		orchExplicit = orchestratorExplicit[0]
	}
	execution := usableAgentNames(config.AgentNames(), agents, false)
	reviewers := usableAgentNames(config.ReviewAgentNames(), agents, true)
	var plans []toolReplacement
	if config.HasAgent(cfg.KanbanAgent) && !agentUsable(agents[cfg.KanbanAgent]) {
		plans = append(plans, toolReplacement{field: "kanban_agent", current: cfg.KanbanAgent, candidates: execution})
	}
	for _, tier := range config.ExecutionTierDisplayOrder {
		if selected := cfg.KanbanAgents[tier]; config.HasAgent(selected) && !agentUsable(agents[selected]) {
			plans = append(plans, toolReplacement{
				field: "kanban_agents." + tier, current: selected, candidates: execution,
				defaultFrom: "kanban_agent", fallback: cfg.KanbanAgent,
			})
		}
	}
	if chatExplicit && cfg.ChatAgent != "" && config.HasAgent(cfg.ChatAgent) && !agentUsable(agents[cfg.ChatAgent]) {
		plans = append(plans, toolReplacement{
			field: "chat_agent", current: cfg.ChatAgent, candidates: execution,
			defaultFrom: "kanban_agents.hard",
		})
	}
	if orchExplicit && cfg.OrchestratorAgent != "" && config.HasAgent(cfg.OrchestratorAgent) && !agentUsable(agents[cfg.OrchestratorAgent]) {
		plans = append(plans, toolReplacement{
			field: "orchestrator_agent", current: cfg.OrchestratorAgent, candidates: execution,
			defaultFrom: "kanban_agents.hard",
		})
	}
	for _, scale := range config.TaskScales {
		for _, role := range config.ReviewRoles {
			if selected := cfg.Reviewers[scale][role]; config.HasAgent(selected) && !reviewerUsable(agents[selected]) {
				plans = append(plans, toolReplacement{
					field: "reviewers." + scale + "." + role, current: selected, candidates: reviewers,
				})
			}
		}
	}
	return plans
}

func collectToolReplacements(plans []toolReplacement, text func(string, ...any) string) map[string]string {
	decisions := map[string]string{}
	labels := agentLabels()
	for _, plan := range plans {
		if len(plan.candidates) == 0 {
			continue
		}
		def := decisions[plan.defaultFrom]
		if def == "" {
			def = plan.fallback
		}
		if !slices.Contains(plan.candidates, def) {
			def = plan.candidates[0]
		}
		choices := make([]choice, 0, len(plan.candidates))
		for _, name := range plan.candidates {
			label := labels[name]
			if label == "" {
				label = name
			}
			choices = append(choices, choice{Value: name, Label: label})
		}
		selected, err := askDoctorAgentChoice(
			text("menu.configured_agent_for_is_unavailable_choose_a_replacement", plan.current, plan.field),
			choices, def,
		)
		if err != nil {
			break
		}
		decisions[plan.field] = selected
	}
	return decisions
}

func usableAgentNames(names []string, agents map[string]agentState, review bool) []string {
	usable := make([]string, 0, len(names))
	for _, name := range names {
		if state := agents[name]; !review && agentUsable(state) || review && reviewerUsable(state) {
			usable = append(usable, name)
		}
	}
	return usable
}

func repairConfiguredTools(cfg, policy *config.Config, agents map[string]agentState, tools TerminalTools, decisions toolRepairDecisions, text func(string, ...any) string) (changes, warnings []string) {
	if text == nil {
		text = func(id string, args ...any) string { return i18n.Text("en", id, args...) }
	}
	execution := usableAgentNames(config.AgentNames(), agents, false)
	reviewers := usableAgentNames(config.ReviewAgentNames(), agents, true)
	pick := func(field string, candidates []string, preferred string) string {
		if chosen := decisions.fields[field]; slices.Contains(candidates, chosen) {
			return chosen
		}
		if slices.Contains(candidates, preferred) {
			return preferred
		}
		if len(candidates) > 0 {
			return candidates[0]
		}
		return ""
	}
	set := func(field string, old *string, replacement string) {
		if replacement == "" || *old == replacement {
			return
		}
		changes = append(changes, field+": "+*old+" -> "+replacement)
		*old = replacement
	}
	noCandidate := func(field, current string) {
		warnings = append(warnings, text("menu.no_usable_agent_replacement_for_keeping", field, current))
	}
	if config.HasAgent(cfg.KanbanAgent) && !agentUsable(agents[cfg.KanbanAgent]) {
		replacement := pick("kanban_agent", execution, "")
		if replacement == "" {
			noCandidate("kanban_agent", cfg.KanbanAgent)
		}
		set("kanban_agent", &cfg.KanbanAgent, replacement)
	}
	for _, tier := range config.ExecutionTierDisplayOrder {
		selected := cfg.KanbanAgents[tier]
		if agentUsable(agents[selected]) || !config.HasAgent(selected) {
			continue
		}
		replacement := pick("kanban_agents."+tier, execution, cfg.KanbanAgent)
		if replacement == "" {
			noCandidate("kanban_agents."+tier, selected)
			continue
		}
		set("kanban_agents."+tier, &selected, replacement)
		cfg.KanbanAgents[tier] = selected
	}
	if cfg.ChatAgent == "" {
		cfg.ChatAgent = cfg.KanbanAgents["hard"]
	}
	if config.HasAgent(cfg.ChatAgent) && !agentUsable(agents[cfg.ChatAgent]) {
		preferred := ""
		if !decisions.chatExplicit {
			preferred = cfg.KanbanAgents["hard"]
		}
		replacement := pick("chat_agent", execution, preferred)
		if replacement == "" {
			noCandidate("chat_agent", cfg.ChatAgent)
		}
		set("chat_agent", &cfg.ChatAgent, replacement)
	}
	if cfg.OrchestratorAgent == "" {
		cfg.OrchestratorAgent = cfg.KanbanAgents["hard"]
	}
	if config.HasAgent(cfg.OrchestratorAgent) && !agentUsable(agents[cfg.OrchestratorAgent]) {
		preferred := ""
		if !decisions.orchestratorExplicit {
			preferred = cfg.KanbanAgents["hard"]
		}
		replacement := pick("orchestrator_agent", execution, preferred)
		if replacement == "" {
			noCandidate("orchestrator_agent", cfg.OrchestratorAgent)
		}
		set("orchestrator_agent", &cfg.OrchestratorAgent, replacement)
	}
	for _, scale := range config.TaskScales {
		if cfg.Reviewers[scale] == nil {
			cfg.Reviewers[scale] = map[string]string{}
		}
		for _, role := range config.ReviewRoles {
			selected := cfg.Reviewers[scale][role]
			if reviewerUsable(agents[selected]) || !config.HasAgent(selected) {
				continue
			}
			replacement := pick("reviewers."+scale+"."+role, reviewers, "")
			if replacement == "" {
				noCandidate("reviewers."+scale+"."+role, selected)
				continue
			}
			set("reviewers."+scale+"."+role, &selected, replacement)
			cfg.Reviewers[scale][role] = selected
			entry := cfg.Models.Review[selected]
			roleEntry := cfg.Models.ReviewRoles[role]
			if roleEntry == nil {
				roleEntry = map[string]string{}
				cfg.Models.ReviewRoles[role] = roleEntry
			}
			roleEntry[scale+"_model"] = entry["model"]
			roleEntry[scale+"_effort"] = entry["effort"]
			roleEntry[scale+"_agent"] = selected
		}
	}
	if !doctorLauncherAvailable(cfg.Launcher, tools) {
		replacement := direct.Foreground
		switch {
		case isWindowsOS():
			replacement = direct.Console
		case tools.Herdr.Available():
			replacement = builtin.Herdr
		case tools.Tmux.Available():
			replacement = builtin.TmuxSession
		}
		set("launcher", &cfg.Launcher, replacement)
	}
	if len(execution) > 0 && len(reviewers) > 0 {
		cfg.WelcomeComplete = true
	}
	return changes, warnings
}

func doctorLauncherAvailable(launcher string, tools TerminalTools) bool {
	if launcher == direct.Foreground {
		return true
	}
	if isWindowsOS() && (launcher == builtin.Tmux || launcher == builtin.TmuxSession) {
		return false
	}
	if launcher == direct.Console {
		return isWindowsOS()
	}
	switch launcher {
	case "auto":
		return tools.Herdr.Installed() || tools.Tmux.Available() || tools.Luvus.Available() || tools.HerdrCore.Available()
	case builtin.Herdr:
		return tools.Herdr.Installed()
	case builtin.Luvus:
		return !isWindowsOS() && tools.Luvus.Available()
	case builtin.HerdrCore:
		return tools.HerdrCore.Available()
	case builtin.Tmux, builtin.TmuxSession:
		return tools.Tmux.Available()
	}
	return definitionLauncherAvailable(launcher)
}
