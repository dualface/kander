package config

import (
	"cmp"
	"fmt"
	"strings"
)

// LayeredConfig is what one read of the layers gives kander config.
type LayeredConfig struct {
	// Loaded is the configuration as Load returns it.
	Loaded *Config
	// Display is the configuration kander config shows: the reference configuration of
	// docs/config-forward-compat.md, the same layers without the content this version ignores.
	Display *Config
	// Language is the language the merged layers save explicitly, or "" when they save none.
	Language string
}

// LoadWithDisplay reads the scope file and the project overlay once and returns the loaded
// configuration, the one to show and the saved language. An unusable agents entry and the keys of
// a newer version stay out of what is shown, so the built-in agent the entry took out of service
// shows with its models again, and a role that names an agent this version does not know shows
// what the other layer or the default gives it. Loaded stays as Load returns it, because saving
// keeps all of that; kander config reports what it hid as notices.
//
// The reference configuration has no definition for layers whose restored settings the loader
// rejects: a built-in agent that an unusable entry took out of service comes back with models
// values this version cannot read. Those layers load, so the command shows the loaded
// configuration instead of failing. No combination of the generated test reaches this branch.
// The saved language is bound for the messages of this process, as BindEffectiveLanguage does.
func LoadWithDisplay(missingOK bool) (LayeredConfig, error) {
	layers, err := readLayers("", missingOK)
	if err != nil {
		return LayeredConfig{}, err
	}
	_, merged, err := layers.effective()
	if err != nil {
		return LayeredConfig{}, err
	}
	// The messages that validation renders (the reason of an unusable entry) use the bound
	// language, so the layers are validated once more after the saved language is bound; the
	// files are not read again.
	language := explicitConfigLanguage(merged)
	bindLanguage(language)
	if layers.scopeConfig, err = Validate(cloneRawObjectDeep(layers.scope)); err != nil {
		return LayeredConfig{}, err
	}
	loaded, _, err := layers.effective()
	if err != nil {
		return LayeredConfig{}, err
	}
	// The project policy covers both: the loaded configuration and the one shown hold the
	// same policy values, and the display carries the same policy state.
	display, err := layers.reference(loaded)
	loaded = layers.withPolicy(loaded)
	if err != nil {
		display = loaded
	} else {
		display = Clone(display)
		if loaded.Policy.Applied() {
			PolicyValuesOf(loaded).ApplyTo(display)
		}
		display.Policy = loaded.Policy
		display.layered = true
	}
	return LayeredConfig{Loaded: loaded, Display: display, Language: language}, nil
}

// reference builds the reference configuration of the layers. The loader already ignores the
// keys it does not know, so they stay in the copies; only the three kinds of content that
// change a setting are taken out, each one from the layer that holds it:
//
//  1. an unusable agents entry, from every layer that holds it;
//  2. a role key that names an agent this version does not know;
//  3. the keys this version does not know in an agents entry, which empties a section or an
//     entry that held only such keys;
//
// and a section the loader requires keys of is dropped from both layers when neither layer holds
// one of its keys (dropUnfilledSections). The layers are not modified.
func (l layerDocuments) reference(loaded *Config) (*Config, error) {
	scope := cloneRawObjectDeep(l.scope)
	DropRetiredKeys(scope)
	layers := []map[string]any{scope}
	var overlay map[string]any
	if l.overlay != nil {
		overlay = cloneRawObjectDeep(l.overlay)
		DropRetiredKeys(overlay)
		layers = append(layers, overlay)
	}
	for _, layer := range layers {
		dropUnknownRoles(layer)
		pruneAgentEntries(layer)
	}
	dropUnfilledSections(layers)
	// The scope file requires kanban_agent, so the default agent stands in for an unknown one;
	// the overlay's key is removed like the other roles.
	if name, ok := scope["kanban_agent"].(string); ok && !HasAgent(name) {
		scope["kanban_agent"] = defaultAgentName()
	}
	if name, ok := overlay["kanban_agent"].(string); ok && !HasAgent(name) {
		delete(overlay, "kanban_agent")
	}
	display, _, err := validateLayers(scope, overlay)
	return display, err
}

// dropUnknownRoles removes from one layer the role keys that name an agent the
// active registry does not have: the task scales of kanban_agents, chat_agent
// and the reviewer roles under their own names (PM and QA are removed as PM and
// QA, before they fold into PMQA). kanban_agent is left to the caller, because
// the scope file requires it.
func dropUnknownRoles(layer map[string]any) {
	unknown := func(value any) bool {
		name, ok := value.(string)
		return ok && name != "" && !HasAgent(name)
	}
	if unknown(layer["chat_agent"]) {
		delete(layer, "chat_agent")
	}
	if agents, ok := layer["kanban_agents"].(map[string]any); ok {
		for _, tier := range ExecutionTiers {
			if unknown(agents[tier]) {
				delete(agents, tier)
			}
		}
		for _, scale := range TaskScales {
			if unknown(agents[scale]) {
				delete(agents, scale)
			}
		}
	}
	// The merge reads reviewers in the two-scale form, so a flat legacy object is read that way.
	if err := reviewersSpec.normalizeField(layer); err != nil {
		return
	}
	reviewers, _ := layer["reviewers"].(map[string]any)
	for _, scale := range TaskScales {
		roles, ok := reviewers[scale].(map[string]any)
		if !ok {
			continue
		}
		for _, role := range historicalReviewRoles {
			if unknown(roles[role]) {
				delete(roles, role)
			}
		}
	}
}

// pruneAgentEntries reduces the agents entries of one layer to the keys
// AgentHostSettings knows. An entry that was not empty and has nothing left is
// removed from the layer; an explicit empty {} entry is preserved.
func pruneAgentEntries(layer map[string]any) {
	agents, ok := layer["agents"].(map[string]any)
	if !ok {
		return
	}
	for name, entry := range agents {
		fields, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		pruned := make(map[string]any, len(hostSettingKeys))
		for key := range hostSettingKeys {
			if val, exists := fields[key]; exists {
				pruned[key] = val
			}
		}
		if len(pruned) == 0 && len(fields) > 0 {
			delete(agents, name)
			continue
		}
		agents[name] = pruned
	}
}

// dropUnfilledSections removes from the layers the sections the loader does not accept empty
// (tui) when no layer holds one of their keys.
func dropUnfilledSections(layers []map[string]any) {
	for _, sec := range structSections {
		if !sec.requiresKnownKey {
			continue
		}
		filled := false
		for _, layer := range layers {
			if obj, ok := asObject(layer[sec.name]); ok && hasKnownKey(obj, sec.known) {
				filled = true
				break
			}
		}
		if filled {
			continue
		}
		for _, layer := range layers {
			delete(layer, sec.name)
		}
	}
}

func FormatLanguageSummary(language string) string {
	labels, ok := languageLabels[language]
	if !ok {
		return language
	}
	return Text(labels)
}

func FormatKanbanAgentsSummary(cfg *Config) string {
	agents := cfg.KanbanAgents
	unique := map[string]struct{}{}
	for _, tier := range ExecutionTierDisplayOrder {
		unique[agents[tier]] = struct{}{}
	}
	if len(unique) == 1 {
		return agents[ExecutionTierDisplayOrder[0]]
	}
	parts := make([]string, 0, len(ExecutionTierDisplayOrder))
	for _, tier := range ExecutionTierDisplayOrder {
		parts = append(parts, Text("tiers."+tier)+" "+agents[tier])
	}
	return strings.Join(parts, " / ")
}

// KanbanModelFor returns the model id in force for one execution tier.
// An empty tier model falls back to the shared "model" key of legacy configs.
func KanbanModelFor(entry map[string]string, tier string) string {
	return cmp.Or(entry[tier+"_model"], entry["model"])
}

// KanbanEffortFor returns the reasoning effort in force for one execution tier.
func KanbanEffortFor(entry map[string]string, tier string) string {
	return entry[tier+"_effort"]
}

func FormatKanbanModelSummary(cfg *Config, agent string, entry map[string]string) string {
	cliDefault := Text("config.cli_default")
	supportsEffort := AgentSupportsEffort(agent)
	parts := make([]string, 0, len(ExecutionTierDisplayOrder))
	for _, tier := range ExecutionTierDisplayOrder {
		model := cmp.Or(KanbanModelFor(entry, tier), cliDefault)
		label := Text("tiers." + tier)
		if !supportsEffort {
			parts = append(parts, fmt.Sprintf("%s %s", label, model))
			continue
		}
		parts = append(parts, fmt.Sprintf("%s %s (%s)", label, model, KanbanEffortFor(entry, tier)))
	}
	return strings.Join(parts, " / ")
}

func FormatReviewModelSummary(entry map[string]string) string {
	if _, ok := entry["effort"]; !ok {
		return formatModelEffort(entry["model"], "")
	}
	return formatModelEffort(entry["model"], entry["effort"])
}

func formatModelEffort(model, effort string) string {
	if model == "" {
		model = Text("config.cli_default")
	}
	if effort == "" {
		return model
	}
	return fmt.Sprintf("%s (%s)", model, effort)
}

func formatReviewRoleModes(stages map[string]string) string {
	parts := make([]string, 0, len(ReviewRoles))
	for _, role := range ReviewRoles {
		parts = append(parts, role+"="+stages[role])
	}
	return strings.Join(parts, " ")
}

func formatReviewerRoleLine(cfg *Config, scale, role string) string {
	reviewer := ReviewerFor(cfg, scale, role)
	model, effort := ReviewModelFor(cfg, reviewer, role, scale)
	return role + ": " + reviewer + " " + formatModelEffort(model, effort)
}

// FormatReviewersSummary returns one line per role when both scales match, or
// large/small-prefixed lines when a role's reviewer or model differs by scale.
func FormatReviewersSummary(cfg *Config) []string {
	var lines []string
	for _, role := range ReviewRoles {
		large := formatReviewerRoleLine(cfg, "large", role)
		small := formatReviewerRoleLine(cfg, "small", role)
		if large == small {
			lines = append(lines, large)
			continue
		}
		lines = append(lines,
			Text("config.large")+" "+large,
			Text("config.small")+" "+small,
		)
	}
	for _, scale := range TaskScales {
		if cfg.CombinedReview[scale]["agent"] != "" {
			lines = append(lines, Text("config."+scale)+" "+formatReviewerRoleLine(cfg, scale, CombinedReviewRole))
		}
	}
	return lines
}

// FormatReviewStagesSummary returns one line when both scales match, or one line
// per scale (large then small) when they differ.
func FormatReviewStagesSummary(stages map[string]map[string]string) []string {
	large := formatReviewRoleModes(stages["large"])
	small := formatReviewRoleModes(stages["small"])
	if large == small {
		return []string{large}
	}
	return []string{
		Text("config.large") + ": " + large,
		Text("config.small") + ": " + small,
	}
}

// FormatConfigLines produces the read-only human-readable output of kander
// config. boardPath is the board path the server reported for the bound
// project; an empty path prints as unavailable.
func FormatConfigLines(cfg *Config, boardPath string) ([]string, error) {
	return FormatConfigLinesFor(cfg, boardPath, ConfiguredLanguage())
}

// FormatConfigLinesFor is FormatConfigLines with the language the layers save explicitly (""
// when they save none) already read by the caller, so the files are not read again.
func FormatConfigLinesFor(cfg *Config, boardPath, stored string, repositoryBinding ...string) ([]string, error) {
	effective, err := Effective(cfg)
	if err != nil {
		return nil, err
	}
	// The binding is in force whatever welcome_complete says (clients read it
	// through Load), so it is shown from the loaded config, not from Effective.
	binding := cmp.Or(cfg, effective)
	status := Text("config.complete")
	if !cfg.WelcomeComplete {
		status = Text("config.incomplete")
	}
	var lines []string
	overlayPath, overlayErr := OverlayPath("")
	if overlayErr != nil {
		return nil, overlayErr
	}
	if overlayPath != "" {
		lines = append(lines, Text("config.overlay_file")+": "+overlayPath)
	}
	lines = append(lines, Text("config.welcome")+": "+status)
	lines = append(lines, AgentWarnings()...)
	lines = append(lines, Text("config.kanban_agent")+": "+FormatKanbanAgentsSummary(effective))
	chatAgent := ChatAgentFor(effective)
	lines = append(lines, Text("config.chat_agent")+": "+chatAgent)
	lines = append(lines, Text("config.chat_model")+": "+FormatChatModelSummary(effective, chatAgent, effective.Models.Chat[chatAgent]))
	lines = append(lines, Text("config.launcher")+": "+effective.Launcher)
	lines = append(lines, Text("config.extended_launch_timeouts")+": "+FormatSwitch(effective.ExtendedLaunchTimeouts))
	lines = append(lines, Text("config.executor_code_mode")+": "+FormatSwitch(ExecutorCodeMode(effective)))
	inUse := KanbanAgentsInUse(effective)
	for _, agent := range inUse {
		entry := effective.Models.Kanban[agent]
		label := ""
		if len(inUse) > 1 {
			label = " " + agent
		}
		lines = append(lines, Text("config.kanban_model")+label+": "+FormatKanbanModelSummary(effective, agent, entry))
	}
	lines = append(lines, FormatReviewersSummary(effective)...)
	stageSummaries := FormatReviewStagesSummary(effective.ReviewStages)
	if len(stageSummaries) == 1 {
		lines = append(lines, Text("config.review_stages")+": "+stageSummaries[0])
	} else {
		for _, summary := range stageSummaries {
			lines = append(lines, Text("config.review_stages")+" "+summary)
		}
	}
	lines = append(lines, FormatReviewModeSummary(effective)...)
	lines = append(lines, Text("config.issue_result_on_done")+": "+effective.Issue.ResultOnDone)
	serverURL := ServerURL(binding)
	if binding.Server.URL == "" {
		serverURL += " (" + Text("config.server_default") + ")"
	}
	lines = append(lines, Text("config.server_url")+": "+serverURL)
	lines = append(lines, Text("config.project_name")+": "+cmp.Or(binding.Project.Name, "-"))
	lines = append(lines, Text("config.server_board_path")+": "+cmp.Or(boardPath, Text("config.server_board_unavailable")))
	kind := "unbound"
	if len(repositoryBinding) > 0 && repositoryBinding[0] != "" {
		kind = repositoryBinding[0]
	}
	lines = append(lines, Text("config.repository_binding")+": "+kind)
	lines = append(lines, Text("policy.config_line")+": "+FormatPolicyStatus(cfg.Policy.Status()))
	lines = append(lines, Text("config.git_branch_mode")+": "+effective.Git.BranchMode)
	language := cmp.Or(stored, ResolveLanguage())
	lines = append(lines, Text("config.language")+": "+FormatLanguageSummary(language))
	lines = append(lines, Text("config.agent_language")+": "+effective.AgentLanguage)
	return lines, nil
}

// ReviewModelLines returns two lines, model and effort, for the review entry point to read.
func ReviewModelLines(cfg *Config, agent string) ([]string, error) {
	effective, err := Effective(cfg)
	if err != nil {
		return nil, err
	}
	if !HasReviewTemplate(agent) {
		return nil, choiceError("agent", strings.Join(ReviewAgentNames(), ", "))
	}
	entry := effective.Models.Review[agent]
	return []string{entry["model"], entry["effort"]}, nil
}

// ReviewStageLines returns auto|skip|required for large then small, each in ReviewRoles order.
func ReviewStageLines(cfg *Config) ([]string, error) {
	effective, err := Effective(cfg)
	if err != nil {
		return nil, err
	}
	lines := make([]string, 0, len(TaskScales)*len(ReviewRoles))
	for _, scale := range TaskScales {
		for _, role := range ReviewRoles {
			lines = append(lines, effective.ReviewStages[scale][role])
		}
	}
	return lines, nil
}

// FormatPolicyStatus is the one-line summary of where the project policy values come from.
func FormatPolicyStatus(status PolicyStatus) string {
	if status.Source == PolicySourceLocal {
		return Text("policy.source_local")
	}
	return Text("policy.source_"+status.Source, status.Revision, status.Epoch)
}
