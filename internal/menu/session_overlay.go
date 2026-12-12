package menu

import (
	"github.com/dualface/kander/v2/internal/config"
)

// EditingOverlay reports whether the session is editing the project overlay.
func (s *Session) EditingOverlay() bool {
	return s != nil && s.Target == config.TargetOverlay
}

// AvailableTargets returns the Options tabs: the Global scope file and the Project overlay.
func (s *Session) AvailableTargets() []string {
	return config.OptionsTargets()
}

// HasUnsaved reports whether either tab or the project policy still has
// unpublished edits.
func (s *Session) HasUnsaved() bool {
	return s != nil && (s.ScopeDirty || s.OverlayDirty || s.PolicyDirty())
}

// FieldOverridden reports overlay key presence for the current edit buffer.
func (s *Session) FieldOverridden(path ...string) bool {
	if s == nil || !s.EditingOverlay() {
		return false
	}
	return config.OverlayHasReviewPath(s.overlayRaw, path...) || config.OverlayHasExecutionPath(s.overlayRaw, path...)
}

// FormatInherited renders an uncovered Project-tab value as "(inherited value)".
// Selects append it to the label; Inputs place it inside the field.
// Parentheses are always ASCII so CJK fullwidth （） cannot widen the chrome.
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

// AttachOverlay installs a test overlay location without probing the real cwd.
func (s *Session) AttachOverlay(loc config.OverlayLocation, raw map[string]any) error {
	s.OverlayLocation = loc
	s.overlayRaw = config.CloneOverlay(raw)
	s.overlayExisting = config.CloneOverlay(raw)
	return s.ensureScopeRaw()
}

// PreferProjectTabIfPresent switches Options to the Project tab when the
// project overlay holds a customization beyond the server binding and retired keys. Doctor and other callers keep the
// Global buffer until they opt in through the Options panel.
func (s *Session) PreferProjectTabIfPresent() error {
	if s == nil {
		return nil
	}
	if !config.OverlayHasCustomization(s.overlayRaw) || s.Target == config.TargetOverlay {
		return nil
	}
	return s.SetTarget(config.TargetOverlay)
}

// SetTarget switches the edit buffer. Unsaved edits on the other tab are kept.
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

// keepOverlayDraft applies an edit the merge refused to the Project buffer, so it
// stays visible and dirty. Save validates the same candidate and reports the error
// instead of silently publishing the old overlay.
func (s *Session) keepOverlayDraft(edit func(map[string]any)) {
	edit(s.overlayRaw)
	s.OverlayDirty = true
	s.overlayDraft = true
	// Model inputs may still reference a map replaced by a previous merge.
	// Rebuild the visible draft from raw edits rather than that old map.
	if draft, err := s.previewOverlayDraft(s.overlayRaw); err == nil {
		s.setConfig(draft)
	}
}

// OptionsSectionOverlayRoots lists the overlay paths owned by one Options page.
func OptionsSectionOverlayRoots(section string) [][]string {
	switch section {
	case "interface":
		return [][]string{{"language"}, {"agent_language"}, {"tui"}}
	case "execution":
		return [][]string{{"kanban_agent"}, {"kanban_agents"}, {"chat_agent"}, {"launcher"}, {"extended_launch_timeouts"}, {"models", "kanban"}, {"models", "chat"}}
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

// SectionHasOverrides reports whether the Project tab has any override for the page.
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

// RestoreSection clears every Project-tab override owned by one Options page.
func (s *Session) RestoreSection(section string) error {
	roots := OptionsSectionOverlayRoots(section)
	if len(roots) == 0 {
		return nil
	}
	if err := s.ensureScopeRaw(); err != nil {
		return err
	}
	candidate := config.CloneOverlay(s.overlayRaw)
	ignored := config.OverlayIgnored(s.scopeRaw, s.overlayRaw)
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
	// Clearing the page's overrides must not clear what this version does not know.
	config.OverlayKeep(candidate, ignored)
	merged, err := config.MergeOverlayOnRaw(s.scopeRaw, candidate)
	if err != nil {
		if !s.overlayDraft {
			return err
		}
		merged, err = s.previewOverlayDraft(candidate)
		if err != nil {
			return err
		}
		s.overlayDraft = true
	} else {
		s.overlayDraft = false
	}
	s.overlayRaw = candidate
	s.OverlayDirty = true
	for _, path := range roots {
		s.forgetRestoredOverlay(path)
	}
	if s.EditingOverlay() {
		s.setConfig(merged)
	}
	return nil
}

// overlayHasUnknownKanbanAgent reports whether overlay sets kanban_agent to a
// non-empty agent name that this host does not know. The Execution page has no
// editor control for kanban_agent, so whole-page inheritance restore preserves it.
func overlayHasUnknownKanbanAgent(overlay map[string]any) bool {
	legacy, ok := overlayStringAt(overlay, "kanban_agent")
	return ok && legacy != "" && !config.HasAgent(legacy)
}

// RestoreInherit deletes an overlay key and refreshes the effective view.
// Restoring a Project-tab execution agent also clears that scale's model
// overrides for the agent that was stored in the overlay.
func (s *Session) RestoreInherit(path ...string) error {
	if len(path) == 0 {
		return nil
	}
	if err := s.ensureScopeRaw(); err != nil {
		return err
	}
	candidate := config.CloneOverlay(s.overlayRaw)
	ignored := config.OverlayIgnored(s.scopeRaw, s.overlayRaw)
	if len(path) == 3 && path[0] == "review_stages" {
		expandReviewStagesOverlay(candidate)
		config.OverlayDeleteReviewRole(candidate, "review_stages", path[1], path[2])
	}
	if len(path) == 3 && path[0] == "reviewers" {
		expandReviewersOverlay(candidate)
		s.preserveOtherReviewScale(candidate, path[2], path[1])
		for _, suffix := range []string{"_model", "_effort", "_agent"} {
			config.OverlayDeleteReviewRoleModel(candidate, path[2], path[1]+suffix)
		}
		config.OverlayDeleteReviewRole(candidate, "reviewers", path[1], path[2])
	}
	if len(path) >= 3 && path[0] == "models" && path[1] == "review_roles" {
		field := ""
		if len(path) >= 4 {
			field = path[3]
		}
		config.OverlayDeleteReviewRoleModel(candidate, path[2], field)
	}
	if len(path) == 3 && path[0] == "combined_review" && path[2] == "agent" {
		config.OverlayDelete(candidate, "combined_review", path[1], "model")
		config.OverlayDelete(candidate, "combined_review", path[1], "effort")
	}
	if len(path) == 2 && path[0] == "kanban_agents" {
		agent, _ := overlayStringAt(candidate, path...)
		config.OverlayDelete(candidate, path...)
		// An agent this version does not know keeps its model overrides.
		if agent != "" && config.HasAgent(agent) {
			deleteKanbanScaleModelKeys(candidate, agent, path[1])
			if path[1] == "hard" {
				if legacy, ok := overlayStringAt(candidate, "kanban_agent"); ok && legacy == agent {
					config.OverlayDelete(candidate, "kanban_agent")
				}
			}
		}
	} else if !(len(path) == 3 && (path[0] == "review_stages" || path[0] == "reviewers") || len(path) >= 3 && path[0] == "models" && path[1] == "review_roles") {
		config.OverlayDelete(candidate, path...)
	}
	config.OverlayKeep(candidate, ignored)
	merged, err := config.MergeOverlayOnRaw(s.scopeRaw, candidate)
	if err != nil {
		if !s.overlayDraft {
			return err
		}
		merged, err = s.previewOverlayDraft(candidate)
		if err != nil {
			return err
		}
		s.overlayDraft = true
	} else {
		s.overlayDraft = false
	}
	s.overlayRaw = candidate
	s.OverlayDirty = true
	s.forgetRestoredOverlay(path)
	if s.EditingOverlay() {
		s.setConfig(merged)
	}
	return nil
}

func deleteKanbanScaleModelKeys(overlay map[string]any, agent, scale string) {
	if overlay == nil || agent == "" || scale == "" {
		return
	}
	config.OverlayDelete(overlay, "models", "kanban", agent, scale+"_model")
	config.OverlayDelete(overlay, "models", "kanban", agent, scale+"_effort")
}

func overlayStringAt(overlay map[string]any, path ...string) (string, bool) {
	if !config.OverlayHas(overlay, path...) {
		return "", false
	}
	current := any(overlay)
	for _, key := range path {
		obj, ok := current.(map[string]any)
		if !ok {
			return "", false
		}
		current = obj[key]
	}
	text, ok := current.(string)
	return text, ok
}

// SetTUIField updates one TUI key so a Project-tab edit cannot copy the whole section.
// An invalid overlay edit remains visible and dirty; the returned error also blocks Save.
func (s *Session) SetTUIField(field string, value any) error {
	if s.Config == nil {
		return nil
	}
	switch field {
	case "theme":
		if text, ok := value.(string); ok {
			s.Config.TUI.Theme = text
		}
	case "theme_light":
		if text, ok := value.(string); ok {
			s.Config.TUI.ThemeLight = text
		}
	case "theme_dark":
		if text, ok := value.(string); ok {
			s.Config.TUI.ThemeDark = text
		}
	case "columns":
		if n, ok := intValue(value); ok {
			s.Config.TUI.Columns = n
		}
	case "min_column_width":
		if n, ok := intValue(value); ok {
			s.Config.TUI.MinColumnWidth = n
		}
	case "refresh":
		if n, ok := intValue(value); ok {
			s.Config.TUI.Refresh = n
		}
	case "single":
		if flag, ok := value.(bool); ok {
			s.Config.TUI.Single = flag
		}
	case "compact":
		if flag, ok := value.(bool); ok {
			s.Config.TUI.Compact = flag
		}
	}
	return s.noteOverride([]string{"tui", field}, value)
}

// NoteModelOverride records a model field the user actually edited.
// On the Project tab, editing a kanban model or effort also pins that scale's
// Agent into the overlay so the choice is no longer inherited alone.
func (s *Session) NoteModelOverride(field ModelField, value string) {
	if field.Agent == "" || field.field == "" {
		return
	}
	switch field.field {
	case "path", "process_name":
		// Agents definitions are hand-edited only; Options must not write them.
		return
	}
	s.rememberModelEdit(field, value)
	s.writeModelOverride(field, value)
}

// writeModelOverride stores a model value in the active tab without recording it
// as a user edit.
func (s *Session) writeModelOverride(field ModelField, value string) {
	switch field.Kind() {
	case "chat":
		s.noteOverride([]string{"models", "chat", field.Agent, field.field}, value)
		s.pinChatAgent()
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
	if isReviewRoleName(field.Agent) {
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

// preserveSiblingExecutionTiers pins any other execution tier whose effective
// agent, model, or effort would change through adjacent-tier or kanban_agent
// fallback after editing editedTier on a sparse Project overlay.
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

func isReviewRoleName(name string) bool {
	for _, role := range config.ReviewRoles {
		if role == name {
			return true
		}
	}
	return false
}

func (s *Session) pinChatAgent() {
	if s == nil || !s.EditingOverlay() || s.overlayRaw == nil || s.Config == nil {
		return
	}
	if config.OverlayHas(s.overlayRaw, "chat_agent") {
		return
	}
	agent := s.Config.ChatAgent
	if agent == "" {
		return
	}
	config.OverlaySet(s.overlayRaw, agent, "chat_agent")
	s.OverlayDirty = true
	if err := s.ensureScopeRaw(); err != nil {
		return
	}
	if merged, err := config.MergeOverlayOnRaw(s.scopeRaw, s.overlayRaw); err == nil {
		s.setConfig(merged)
		s.overlayDraft = false
		return
	}
	if draft, err := s.previewOverlayDraft(s.overlayRaw); err == nil {
		s.setConfig(draft)
		s.overlayDraft = true
	}
}

func kanbanScaleForField(field string) string {
	for _, tier := range config.ExecutionTiers {
		if field == tier+"_model" || field == tier+"_effort" {
			return tier
		}
	}
	return ""
}

func reviewScaleForField(field string) string {
	for _, scale := range config.TaskScales {
		if field == scale+"_model" || field == scale+"_effort" {
			return scale
		}
	}
	return ""
}

func (s *Session) expandOverlayReviewStages() {
	expandReviewStagesOverlay(s.overlayRaw)
}

func (s *Session) expandOverlayReviewers() {
	expandReviewersOverlay(s.overlayRaw)
}

func expandReviewStagesOverlay(overlay map[string]any) {
	if overlay == nil {
		return
	}
	stages, ok := overlay["review_stages"]
	if !ok {
		return
	}
	if obj, ok := stages.(map[string]any); ok {
		if _, hasLarge := obj["large"]; hasLarge {
			return
		}
		if _, hasSmall := obj["small"]; hasSmall {
			return
		}
	}
	normalized, err := config.NormalizeReviewStages(stages)
	if err != nil {
		return
	}
	overlay["review_stages"] = normalized
}

func expandReviewersOverlay(overlay map[string]any) {
	if overlay == nil {
		return
	}
	reviewers, ok := overlay["reviewers"]
	if !ok {
		return
	}
	if obj, ok := reviewers.(map[string]any); ok {
		if _, hasLarge := obj["large"]; hasLarge {
			return
		}
		if _, hasSmall := obj["small"]; hasSmall {
			return
		}
	}
	normalized, err := config.NormalizeReviewers(reviewers)
	if err != nil {
		return
	}
	overlay["reviewers"] = normalized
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
	// Options edits one key of agents.*, agents.claude.executor_code_mode; the
	// rest of the loaded agents section is kept, so a TUI save cannot clobber
	// hand-edited path/process_name/templates.
	if baseline != nil {
		codeMode := config.ExecutorCodeMode(cfg)
		cfg.Agents = config.CloneAgentHostSettings(baseline.Agents)
		if codeMode != config.ExecutorCodeMode(baseline) {
			config.SetExecutorCodeMode(cfg, codeMode)
		}
	}
	if s.PolicyBacked() {
		// The buffer shows the project policy; the file keeps its own values.
		s.scopeFileValues().ApplyTo(cfg)
		defer s.showPolicy()
	}
	path, err := config.SaveIfUnchanged(cfg, baseline)
	if err == nil {
		s.existing = config.Clone(cfg)
		s.scopeExisting = config.Clone(cfg)
		s.scopeConfig = cfg
		// The persisted document is the base of the Project tab, not the encoding of cfg: it
		// holds the content this version ignores (an unusable built-in agent's entry among it),
		// which decides what the overlay may keep.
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
		// What the Global selectors show is saved now, so none of it is merely passed.
		s.passing = nil
		s.ScopeDirty = false
	}
	return path, err
}

// SaveAllDirty writes every unpublished tab. Save still writes only the active tab
// so a section submit on Project cannot copy merged values into the scope file.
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
		// What the Project selectors show is saved now, so none of it is merely passed.
		s.passingOverlay = nil
	}
	return path, err
}

func intValue(value any) (int, bool) {
	switch typed := value.(type) {
	case int:
		return typed, true
	default:
		return 0, false
	}
}
