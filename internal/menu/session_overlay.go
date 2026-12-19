package menu

import (
	"slices"

	"github.com/dualface/kander/v2/internal/config"
)

func (s *Session) EditingOverlay() bool {
	return s != nil && s.Target == config.TargetOverlay
}

func (s *Session) AvailableTargets() []string {
	return config.OptionsTargets()
}

func (s *Session) HasUnsaved() bool {
	return s != nil && (s.ScopeDirty || s.OverlayDirty || s.PolicyDirty())
}

func (s *Session) FieldOverridden(path ...string) bool {
	if s == nil || !s.EditingOverlay() {
		return false
	}
	return config.OverlayHasReviewPath(s.overlayRaw, path...) || config.OverlayHasExecutionPath(s.overlayRaw, path...)
}

func (s *Session) FormatInherited(value string) string {
	if value == "" {
		value = config.Text("flow.cli_default")
	}
	return "(" + config.Text("tui.inherited_label") + " " + value + ")"
}

func (s *Session) initOverlayState() {
	s.Target = config.TargetScope
	s.overlayRaw = map[string]any{}
	s.overlayExisting = map[string]any{}
	s.scopeConfig = s.Config
	if s.existing != nil {
		s.scopeExisting = config.Clone(s.existing)
	}
}

func (s *Session) loadOverlayContext() error {
	base, err := config.ConfigPath()
	if err != nil {
		return err
	}
	s.BasePath = base
	loc, err := config.ResolveOverlayLocation("")
	if err != nil {
		return err
	}
	s.OverlayLocation = loc
	if loc.Exists {
		raw, err := config.ReadOverlayFile(loc.Path)
		if err != nil {
			return err
		}
		s.overlayRaw = raw
		s.overlayExisting = config.CloneOverlay(raw)
	}
	return s.ensureScopeRaw()
}

func (s *Session) AttachOverlay(loc config.OverlayLocation, raw map[string]any) error {
	s.OverlayLocation = loc
	s.overlayRaw = config.CloneOverlay(raw)
	s.overlayExisting = config.CloneOverlay(raw)
	return s.ensureScopeRaw()
}

func (s *Session) PreferProjectTabIfPresent() error {
	if s == nil {
		return nil
	}
	if !config.OverlayHasCustomization(s.overlayRaw) || s.Target == config.TargetOverlay {
		return nil
	}
	return s.SetTarget(config.TargetOverlay)
}

func (s *Session) SetTarget(target string) error {
	if target == config.TargetOverlay {
		merged, err := s.previewOverlay()
		if err != nil {
			if !s.overlayDraft {
				return err
			}
			merged, err = s.previewOverlayDraft(s.overlayRaw)
			if err != nil {
				return err
			}
		} else {
			s.overlayDraft = false
		}
		if s.Target == config.TargetScope && s.Config != nil {
			s.scopeConfig = s.Config
		}
		s.Target = target
		s.setConfig(merged)
		return nil
	}
	if s.scopeConfig == nil {
		s.scopeConfig = s.Config
	}
	s.Target = target
	s.setConfig(s.scopeConfig)
	return nil
}

func (s *Session) previewOverlay() (*config.Config, error) {
	if err := s.ensureScopeRaw(); err != nil {
		return nil, err
	}
	return config.MergeOverlayOnRaw(s.scopeRaw, s.overlayRaw)
}

func (s *Session) ensureScopeRaw() error {
	if s.scopeRaw != nil {
		return nil
	}
	raw, err := config.LoadScopeDocument(true)
	if err == nil {
		s.scopeRaw = raw
		return nil
	}
	base := s.scopeBuffer()
	if base == nil {
		base = s.existing
	}
	encoded, encErr := config.DocumentFromConfig(base)
	if encErr != nil {
		return err
	}
	s.scopeRaw = encoded
	return nil
}

func (s *Session) rebuildOverlayConfig() error {
	merged, err := s.previewOverlay()
	if err != nil {
		return err
	}
	s.overlayDraft = false
	s.setConfig(merged)
	return nil
}

func (s *Session) applyOverlayEdit(mutate func(map[string]any)) error {
	if err := s.ensureScopeRaw(); err != nil {
		return err
	}
	candidate := config.CloneOverlay(s.overlayRaw)
	mutate(candidate)
	merged, err := config.MergeOverlayOnRaw(s.scopeRaw, candidate)
	if err != nil {
		return err
	}
	s.overlayRaw = candidate
	s.OverlayDirty = true
	s.overlayDraft = false
	s.setConfig(merged)
	return nil
}

func (s *Session) applyOverlaySet(path []string, value any) error {
	return s.applyOverlayEdit(func(candidate map[string]any) {
		if len(path) == 3 && path[0] == "review_stages" {
			expandReviewStagesOverlay(candidate)
		}
		if len(path) == 3 && path[0] == "reviewers" {
			expandReviewersOverlay(candidate)
		}
		config.OverlaySet(candidate, value, path...)
	})
}

func (s *Session) syncScopeRaw(path []string, value any) {
	if s.scopeRaw == nil || len(path) == 0 {
		return
	}
	if _, ok := s.scopeRaw[path[0]]; !ok {
		filled, err := config.DocumentFromConfig(s.Config)
		if err == nil {
			if section, exists := filled[path[0]]; exists {
				s.scopeRaw[path[0]] = section
				return
			}
		}
	}
	config.OverlaySet(s.scopeRaw, value, path...)
}

func (s *Session) noteOverride(path []string, value any) error {
	if !s.EditingOverlay() {
		s.ScopeDirty = true
		s.syncScopeRaw(path, value)
		return nil
	}
	err := s.applyOverlaySet(path, value)
	if err != nil {
		s.keepOverlayDraft(func(overlay map[string]any) {
			config.OverlaySet(overlay, value, path...)
		})
	}
	return err
}

func (s *Session) keepOverlayDraft(edit func(map[string]any)) {
	edit(s.overlayRaw)
	s.OverlayDirty = true
	s.overlayDraft = true

	if draft, err := s.previewOverlayDraft(s.overlayRaw); err == nil {
		s.setConfig(draft)
	}
}

func OptionsSectionOverlayRoots(section string) [][]string {
	switch section {
	case "interface":
		return [][]string{{"language"}, {"agent_language"}, {"tui"}}
	case "execution":
		return [][]string{{"kanban_agent"}, {"kanban_agents"}, {"chat_agent"}, {"orchestrator_agent"}, {"launcher"}, {"extended_launch_timeouts"}, {"models", "kanban"}, {"models", "chat"}, {"models", "orchestrator"}}
	case "review":
		return [][]string{{"reviewers"}, {"review_mode"}, {"combined_review"}, {"models", "review_roles"}}
	case "review_stages":
		return [][]string{{"review_stages"}}
	case "workflow":
		return [][]string{{"git"}, {"issue"}}
	default:
		return nil
	}
}

func (s *Session) SectionHasOverrides(section string) bool {
	if s == nil || !s.EditingOverlay() {
		return false
	}
	for _, path := range OptionsSectionOverlayRoots(section) {
		if len(path) == 1 && path[0] == "kanban_agent" && overlayHasUnknownKanbanAgent(s.overlayRaw) {
			continue
		}
		if config.OverlayHas(s.overlayRaw, path...) {
			return true
		}
	}
	return false
}

func (s *Session) commitOverlayRestore(mutate func(map[string]any), onCommit func()) error {
	if err := s.ensureScopeRaw(); err != nil {
		return err
	}
	candidate, ignored := config.CloneOverlay(s.overlayRaw), config.OverlayIgnored(s.scopeRaw, s.overlayRaw)
	mutate(candidate)
	config.OverlayKeep(candidate, ignored)
	merged, err := config.MergeOverlayOnRaw(s.scopeRaw, candidate)
	if err != nil {
		if !s.overlayDraft {
			return err
		}
		if merged, err = s.previewOverlayDraft(candidate); err != nil {
			return err
		}
		s.overlayDraft = true
	} else {
		s.overlayDraft = false
	}
	s.overlayRaw, s.OverlayDirty = candidate, true
	onCommit()
	if s.EditingOverlay() {
		s.setConfig(merged)
	}
	return nil
}

func (s *Session) RestoreSection(section string) error {
	roots := OptionsSectionOverlayRoots(section)
	if len(roots) == 0 {
		return nil
	}
	return s.commitOverlayRestore(func(candidate map[string]any) {
		for _, path := range roots {
			if len(path) == 1 && path[0] == "kanban_agent" && overlayHasUnknownKanbanAgent(candidate) {
				continue
			}
			if len(path) > 0 && path[0] == "review_stages" {
				expandReviewStagesOverlay(candidate)
			}
			if len(path) > 0 && path[0] == "reviewers" {
				expandReviewersOverlay(candidate)
			}
			config.OverlayDelete(candidate, path...)
		}
	}, func() {
		for _, path := range roots {
			s.forgetRestoredOverlay(path)
		}
	})
}

func overlayHasUnknownKanbanAgent(overlay map[string]any) bool {
	legacy, ok := overlayStringAt(overlay, "kanban_agent")
	return ok && legacy != "" && !config.HasAgent(legacy)
}

func (s *Session) RestoreInherit(path ...string) error {
	if len(path) == 0 {
		return nil
	}
	return s.commitOverlayRestore(func(candidate map[string]any) {
		switch {
		case len(path) == 3 && path[0] == "review_stages":
			expandReviewStagesOverlay(candidate)
			config.OverlayDeleteReviewRole(candidate, "review_stages", path[1], path[2])
		case len(path) == 3 && path[0] == "reviewers":
			expandReviewersOverlay(candidate)
			s.preserveOtherReviewScale(candidate, path[2], path[1])
			for _, suffix := range []string{"_model", "_effort", "_agent"} {
				config.OverlayDeleteReviewRoleModel(candidate, path[2], path[1]+suffix)
			}
			config.OverlayDeleteReviewRole(candidate, "reviewers", path[1], path[2])
		case len(path) >= 3 && path[0] == "models" && path[1] == "review_roles":
			field := ""
			if len(path) >= 4 {
				field = path[3]
			}
			config.OverlayDeleteReviewRoleModel(candidate, path[2], field)
		case len(path) == 2 && path[0] == "kanban_agents":
			agent, _ := overlayStringAt(candidate, path...)
			config.OverlayDelete(candidate, path...)
			if agent != "" && config.HasAgent(agent) {
				deleteKanbanScaleModelKeys(candidate, agent, path[1])
				if path[1] == "hard" {
					if legacy, ok := overlayStringAt(candidate, "kanban_agent"); ok && legacy == agent {
						config.OverlayDelete(candidate, "kanban_agent")
					}
				}
			}
		default:
			if len(path) == 3 && path[0] == "combined_review" && path[2] == "agent" {
				config.OverlayDelete(candidate, "combined_review", path[1], "model")
				config.OverlayDelete(candidate, "combined_review", path[1], "effort")
			}
			config.OverlayDelete(candidate, path...)
		}
	}, func() { s.forgetRestoredOverlay(path) })
}

func deleteKanbanScaleModelKeys(overlay map[string]any, agent, scale string) {
	if overlay != nil && agent != "" && scale != "" {
		config.OverlayDelete(overlay, "models", "kanban", agent, scale+"_model")
		config.OverlayDelete(overlay, "models", "kanban", agent, scale+"_effort")
	}
}

func overlayStringAt(overlay map[string]any, path ...string) (string, bool) {
	v, ok := config.OverlayGet(overlay, path...)
	if !ok {
		return "", false
	}
	text, ok := v.(string)
	return text, ok
}

func (s *Session) SetTUIField(field string, value any) error {
	if s.Config == nil {
		return nil
	}
	switch field {
	case "theme":
		if v, ok := value.(string); ok {
			s.Config.TUI.Theme = v
		}
	case "theme_light":
		if v, ok := value.(string); ok {
			s.Config.TUI.ThemeLight = v
		}
	case "theme_dark":
		if v, ok := value.(string); ok {
			s.Config.TUI.ThemeDark = v
		}
	case "columns":
		if n, ok := value.(int); ok {
			s.Config.TUI.Columns = n
		}
	case "min_column_width":
		if n, ok := value.(int); ok {
			s.Config.TUI.MinColumnWidth = n
		}
	case "refresh":
		if n, ok := value.(int); ok {
			s.Config.TUI.Refresh = n
		}
	case "single":
		if b, ok := value.(bool); ok {
			s.Config.TUI.Single = b
		}
	case "compact":
		if b, ok := value.(bool); ok {
			s.Config.TUI.Compact = b
		}
	}
	return s.noteOverride([]string{"tui", field}, value)
}

func (s *Session) NoteModelOverride(field ModelField, value string) {
	if field.Agent == "" || field.field == "" {
		return
	}
	switch field.field {
	case "path", "process_name":

		return
	}
	s.rememberModelEdit(field, value)
	s.writeModelOverride(field, value)
}

func (s *Session) writeModelOverride(field ModelField, value string) {
	switch field.Kind() {
	case "chat":
		s.noteOverride([]string{"models", "chat", field.Agent, field.field}, value)
		s.pinChatAgent()
		return
	case "orchestrator":
		s.noteOverride([]string{"models", "orchestrator", field.Agent, field.field}, value)
		s.pinOrchestratorAgent()
		return
	case "review":
		if field.field == "model" || field.field == "effort" {
			s.noteOverride([]string{"models", "review_roles", field.Agent, field.field}, value)
			return
		}
		s.noteReviewModelOverride(field, value)
		return
	}
	if field.field == "model" || field.field == "effort" {
		s.noteOverride([]string{"models", "review_roles", field.Agent, field.field}, value)
		return
	}
	if slices.Contains(config.ReviewRoles, field.Agent) {
		s.noteReviewModelOverride(field, value)
		return
	}
	if !s.EditingOverlay() {
		s.noteOverride([]string{"models", "kanban", field.Agent, field.field}, value)
		return
	}
	beforeTiers := s.snapshotExecutionTiers()
	scale := kanbanScaleForField(field.field)
	mutate := func(candidate map[string]any) {
		config.OverlaySet(candidate, value, "models", "kanban", field.Agent, field.field)
		if scale != "" && !config.OverlayHas(candidate, "kanban_agents", scale) {
			config.OverlaySet(candidate, field.Agent, "kanban_agents", scale)
		}
		s.preserveSiblingExecutionTiers(candidate, scale, beforeTiers)
	}
	if err := s.applyOverlayEdit(mutate); err != nil {
		s.keepOverlayDraft(mutate)
	}
}

type executionTierSnapshot struct {
	agent  string
	model  string
	effort string
}

func (s *Session) snapshotExecutionTiers() map[string]executionTierSnapshot {
	if s == nil || s.Config == nil {
		return nil
	}
	snap := make(map[string]executionTierSnapshot, len(config.ExecutionTiers))
	for _, tier := range config.ExecutionTiers {
		agent := s.Config.KanbanAgents[tier]
		model := ""
		effort := ""
		if agent != "" {
			if entry := s.Config.Models.Kanban[agent]; entry != nil {
				model = entry[tier+"_model"]
				effort = entry[tier+"_effort"]
			}
		}
		snap[tier] = executionTierSnapshot{agent: agent, model: model, effort: effort}
	}
	return snap
}

func (s *Session) preserveSiblingExecutionTiers(candidate map[string]any, editedTier string, before map[string]executionTierSnapshot) {
	if len(before) == 0 || editedTier == "" || s.scopeRaw == nil {
		return
	}
	merge := func() (*config.Config, error) {
		merged, err := config.MergeOverlayOnRaw(s.scopeRaw, candidate)
		if err != nil {
			return s.previewOverlayDraft(candidate)
		}
		return merged, nil
	}
	merged, err := merge()
	if err != nil {
		return
	}
	changed := false
	for _, tier := range config.ExecutionTiers {
		if tier == editedTier {
			continue
		}
		prev := before[tier]
		if prev.agent == "" {
			continue
		}
		if merged.KanbanAgents[tier] != prev.agent {
			config.OverlaySet(candidate, prev.agent, "kanban_agents", tier)
			changed = true
		}
	}
	if changed {
		merged, err = merge()
		if err != nil {
			return
		}
	}
	for _, tier := range config.ExecutionTiers {
		if tier == editedTier {
			continue
		}
		prev := before[tier]
		if prev.agent == "" || !config.HasAgent(prev.agent) {
			continue
		}
		entry := merged.Models.Kanban[prev.agent]
		if entry == nil {
			continue
		}
		if _, hasModel := entry[tier+"_model"]; hasModel && entry[tier+"_model"] != prev.model {
			config.OverlaySet(candidate, prev.model, "models", "kanban", prev.agent, tier+"_model")
		}
		if _, hasEffort := entry[tier+"_effort"]; hasEffort && entry[tier+"_effort"] != prev.effort {
			config.OverlaySet(candidate, prev.effort, "models", "kanban", prev.agent, tier+"_effort")
		}
	}
}

func isReviewRoleName(name string) bool { return slices.Contains(config.ReviewRoles, name) }

func (s *Session) pinSingletonAgent(key, agent string) {
	if s == nil || !s.EditingOverlay() || s.overlayRaw == nil || s.Config == nil || agent == "" || config.OverlayHas(s.overlayRaw, key) {
		return
	}
	config.OverlaySet(s.overlayRaw, agent, key)
	s.OverlayDirty = true
	if err := s.ensureScopeRaw(); err != nil {
		return
	}
	if merged, err := config.MergeOverlayOnRaw(s.scopeRaw, s.overlayRaw); err == nil {
		s.setConfig(merged)
		s.overlayDraft = false
	} else if draft, err := s.previewOverlayDraft(s.overlayRaw); err == nil {
		s.setConfig(draft)
		s.overlayDraft = true
	}
}

func (s *Session) pinChatAgent() {
	if s == nil || s.Config == nil {
		return
	}
	s.pinSingletonAgent("chat_agent", s.Config.ChatAgent)
}

func (s *Session) pinOrchestratorAgent() {
	if s == nil || s.Config == nil {
		return
	}
	s.pinSingletonAgent("orchestrator_agent", s.Config.OrchestratorAgent)
}

func scaleForModelField(field string, scales []string) string {
	for _, s := range scales {
		if field == s+"_model" || field == s+"_effort" {
			return s
		}
	}
	return ""
}

func kanbanScaleForField(field string) string {
	return scaleForModelField(field, config.ExecutionTiers)
}
func reviewScaleForField(field string) string { return scaleForModelField(field, config.TaskScales) }

func expandScaleMapOverlay(overlay map[string]any, key string, normalize func(any) (map[string]any, error)) {
	if overlay == nil {
		return
	}
	raw, ok := overlay[key]
	if !ok {
		return
	}
	if obj, ok := raw.(map[string]any); ok {
		if _, has := obj["large"]; has {
			return
		}
		if _, has := obj["small"]; has {
			return
		}
	}
	if normalized, err := normalize(raw); err == nil {
		overlay[key] = normalized
	}
}

func expandReviewStagesOverlay(overlay map[string]any) {
	expandScaleMapOverlay(overlay, "review_stages", config.NormalizeReviewStages)
}

func expandReviewersOverlay(overlay map[string]any) {
	expandScaleMapOverlay(overlay, "reviewers", config.NormalizeReviewers)
}

func (s *Session) scopeBuffer() *config.Config {
	if s != nil && s.scopeConfig != nil {
		return s.scopeConfig
	}
	return s.Config
}

func (s *Session) saveScope() (string, error) {
	cfg := s.scopeBuffer()
	if cfg == nil {
		return "", nil
	}
	cfg.WelcomeComplete = true
	baseline := s.scopeExisting
	if baseline == nil {
		baseline = s.existing
	}

	if baseline != nil {
		codeMode := config.ExecutorCodeMode(cfg)
		cfg.Agents = config.CloneAgentHostSettings(baseline.Agents)
		if codeMode != config.ExecutorCodeMode(baseline) {
			config.SetExecutorCodeMode(cfg, codeMode)
		}
	}
	if s.PolicyBacked() {

		s.scopeFileValues().ApplyTo(cfg)
		defer s.showPolicy()
	}
	path, err := config.SaveIfUnchanged(cfg, baseline)
	if err == nil {
		s.existing = config.Clone(cfg)
		s.scopeExisting = config.Clone(cfg)
		s.scopeConfig = cfg

		if raw, rawErr := config.LoadScopeDocument(true); rawErr == nil {
			s.scopeRaw = raw
		} else if raw, rawErr := config.DocumentFromConfig(cfg); rawErr == nil {
			s.scopeRaw = raw
		}
		if s.EditingOverlay() {
			_ = s.rebuildOverlayConfig()
		} else {
			s.setConfig(cfg)
		}

		s.passing = nil
		s.ScopeDirty = false
	}
	return path, err
}

func (s *Session) SaveAllDirty() (string, error) {
	if s == nil {
		return "", nil
	}
	var last string
	if s.ScopeDirty {
		path, err := s.saveScope()
		if err != nil {
			return last, err
		}
		last = path
	}
	if s.OverlayDirty {
		path, err := s.saveOverlay()
		if err != nil {
			return last, err
		}
		last = path
	}
	if last != "" {
		refreshHostScan()
		return last, nil
	}
	return s.Save()
}

func (s *Session) saveOverlay() (string, error) {
	if s.OverlayLocation.Path == "" {
		return "", config.ErrMissingOverlayPath()
	}
	path, err := config.SaveOverlayIfUnchanged(s.OverlayLocation.Path, s.overlayRaw, s.overlayExisting)
	if err == nil {
		s.overlayExisting = config.CloneOverlay(s.overlayRaw)
		s.OverlayLocation.Exists = len(s.overlayRaw) > 0
		s.OverlayDirty = false
		s.overlayDraft = false

		s.passingOverlay = nil
	}
	return path, err
}
