package tui

import (
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/terminal/builtin"
)

type optionRowKind int

const (
	optSpacer optionRowKind = iota
	optNote
	optMenu
	optSelect
	optToggle
	optInput
)

type optionRow struct {
	kind       optionRowKind
	key        string
	title      string
	desc       string
	value      string
	choices    []menu.Choice
	selected   string
	onSelect   func(value string)
	checked    bool
	onToggle   func(value bool)
	input      *textinput.Model
	isCustom   bool
	modelField menu.ModelField
	onInput    func(value string)
	isRestore  bool
}

func (r optionRow) focusable() bool { return r.kind != optSpacer && r.kind != optNote }

func (r optionRow) selectedLabel() string {
	for _, c := range r.choices {
		if c.Value == r.selected {
			return c.Label
		}
	}
	if len(r.choices) > 0 {
		return r.choices[0].Label
	}
	return r.selected
}

func optBlank() optionRow               { return optionRow{kind: optSpacer} }
func optNoteRow(title string) optionRow { return optionRow{kind: optNote, title: title} }
func optMenuRow(title, val string) optionRow {
	return optionRow{kind: optMenu, title: title, value: val}
}
func optSelectRow(key, title, desc, selected string, choices []menu.Choice, onSelect func(string)) optionRow {
	return optionRow{kind: optSelect, key: key, title: title, desc: desc, selected: selected, choices: choices, onSelect: onSelect}
}
func optToggleRow(key, title, desc string, checked bool, onToggle func(bool)) optionRow {
	return optionRow{kind: optToggle, key: key, title: title, desc: desc, checked: checked, onToggle: onToggle}
}

type customModel struct {
	key      string
	field    menu.ModelField
	original string
	input    *textinput.Model
}

const (
	modelIndent           = "  "
	gitBranchModeFocusKey = "git:branch_mode"
	issueResultFocusKey   = "issue:result_on_done"
)

func scaleFocusKey(scale string) string          { return "scale:" + scale }
func reviewerFocusKey(role, scale string) string { return "reviewer:" + role + ":" + scale }
func stageFocusKey(role, scale string) string    { return "stage:" + role + ":" + scale }
func interfaceFocusKey(name string) string       { return "ui:" + name }
func launcherFocusKey() string                   { return "launcher" }
func chatFocusKey() string                       { return "chat" }
func orchestratorFocusKey() string               { return "orchestrator" }
func modelFocusKey(field menu.ModelField) string { return "model:" + field.Key() }
func reviewModeFocusKey(scale string) string     { return "review_mode:" + scale }
func launchTimeoutsFocusKey() string             { return "extended_launch_timeouts" }
func codeModeFocusKey() string                   { return "executor_code_mode" }

func optionTitle(name string) string {
	return strings.TrimRightFunc(name, func(r rune) bool { return unicode.IsSpace(r) || r == ':' || r == '：' }) + ":"
}

func (p *optionsPanel) inheritTitle(title, display string, path ...string) string {
	title = optionTitle(title)
	if label := p.session.PolicyLabel(path...); label != "" {
		return title + "  " + label
	}
	if p.session == nil || !p.session.EditingOverlay() || p.session.FieldOverridden(path...) {
		return title
	}
	return title + "  " + p.session.FormatInherited(display)
}

func (p *optionsPanel) overridePresence(path ...string) bool {
	return p.session != nil && p.session.FieldOverridden(path...)
}

func formatInt(value int) string { return strconv.Itoa(value) }

func formatBool(flag bool) string {
	if flag {
		return t("config.switch_on")
	}
	return t("config.switch_off")
}

func (p *optionsPanel) focusedRow() *optionRow {
	if p.focused < 0 || p.focused >= len(p.rows) {
		return nil
	}
	return &p.rows[p.focused]
}

func (p *optionsPanel) rowIndexByKey(key string) int {
	if key == "" {
		return -1
	}
	return slices.IndexFunc(p.rows, func(r optionRow) bool { return r.focusable() && r.key == key })
}

func (p *optionsPanel) focusableIndices() []int {
	out := make([]int, 0, len(p.rows))
	for i := range p.rows {
		if p.rows[i].focusable() {
			out = append(out, i)
		}
	}
	return out
}

func (p *optionsPanel) focusablePosOf(rowIdx int) int {
	return max(0, slices.Index(p.focusableIndices(), rowIdx))
}

func (p *optionsPanel) setFocusIndex(idx int) {
	if idx < 0 || idx >= len(p.rows) || !p.rows[idx].focusable() {
		idx = slices.IndexFunc(p.rows, optionRow.focusable)
	}
	p.focused = idx
	for i := range p.rows {
		if p.rows[i].kind == optInput && p.rows[i].input != nil {
			if i == p.focused {
				p.rows[i].input.Focus()
			} else {
				p.rows[i].input.Blur()
			}
		}
	}
}

func (p *optionsPanel) focusByKeyOrPos(key string, fallback int) {
	if idx := p.rowIndexByKey(key); idx >= 0 {
		p.setFocusIndex(idx)
		return
	}
	if f := p.focusableIndices(); len(f) > 0 {
		p.setFocusIndex(f[min(max(fallback, 0), len(f)-1)])
		return
	}
	p.focused = -1
}

func (p *optionsPanel) moveFocus(delta int, wrap bool) bool {
	f := p.focusableIndices()
	if len(f) == 0 {
		return false
	}
	cur := max(0, slices.Index(f, p.focused))
	next := cur + delta
	if wrap {
		next = (next%len(f) + len(f)) % len(f)
	} else {
		next = min(max(next, 0), len(f)-1)
	}
	if next == cur {
		return false
	}
	p.setFocusIndex(f[next])
	return true
}

func (p *optionsPanel) moveSectionFocus(delta int) tea.Cmd {
	f := p.focusableIndices()
	if len(f) == 0 {
		return nil
	}
	cur := max(0, slices.Index(f, p.focused))
	nextPos := min(max(cur+delta, 0), len(f)-1)
	if nextPos == cur {
		return nil
	}
	if p.customFocused() {
		nextKey := p.rows[f[nextPos]].key
		p.commitCustom()
		return p.rebuildSection(nextKey, nextPos)
	}
	p.setFocusIndex(f[nextPos])
	return nil
}

func (p *optionsPanel) syncMenuSelection() {
	if row := p.focusedRow(); row != nil && row.kind == optMenu {
		if p.confirming {
			p.closeChoice = row.value
		} else {
			p.section = row.value
		}
	}
}

func (p *optionsPanel) stepSelect(rowIdx, delta int) tea.Cmd {
	if rowIdx < 0 || rowIdx >= len(p.rows) {
		return nil
	}
	row := &p.rows[rowIdx]
	if row.kind != optSelect || len(row.choices) == 0 {
		return nil
	}
	cur := max(0, slices.IndexFunc(row.choices, func(c menu.Choice) bool { return c.Value == row.selected }))
	if next := (cur + delta + len(row.choices)) % len(row.choices); next != cur {
		row.selected = row.choices[next].Value
		if row.onSelect != nil {
			row.onSelect(row.selected)
		}
	}
	return nil
}

func (p *optionsPanel) toggleRow(rowIdx int) tea.Cmd {
	if rowIdx < 0 || rowIdx >= len(p.rows) || p.rows[rowIdx].kind != optToggle {
		return nil
	}
	row := &p.rows[rowIdx]
	row.checked = !row.checked
	if row.isRestore {
		if row.checked {
			row.checked = false
			return p.openRestoreConfirm()
		}
		return nil
	}
	if row.onToggle != nil {
		row.onToggle(row.checked)
	}
	return nil
}

func (p *optionsPanel) openMenuRows(desc string, items []optionRow, selectedValue string) tea.Cmd {
	p.current, p.custom, p.savedInputs, p.menuDesc = "", nil, nil, desc
	p.rows = append([]optionRow{optNoteRow(desc)}, items...)
	p.formView, p.followFocus = viewport.New(1, 1), true
	p.setFocusIndex(slices.IndexFunc(p.rows, func(r optionRow) bool { return r.kind == optMenu && r.value == selectedValue }))
	p.syncMenuSelection()
	p.measureForm()
	return nil
}

func rootLabel(name, value string) string {
	if value == "" {
		return name
	}
	return name + ": " + value
}

func (p *optionsPanel) openRoot() tea.Cmd {
	items := []optionRow{optMenuRow(rootLabel(t("tui.interface"), p.interfaceSummary()), sectionInterface)}
	if p.session != nil && p.session.Config != nil {
		cfg := p.session.Config
		items = append(items,
			optMenuRow(rootLabel(t("tui.execution_and_models"), tierValuePreview(cfg.KanbanAgents)+" · "+cfg.Launcher), sectionExecution),
			optMenuRow(rootLabel(t("tui.review_and_models"), reviewAgentPreview(cfg)), sectionReview),
			optMenuRow(rootLabel(t("tui.review_stages"), reviewStagesPreview(cfg)), sectionReviewStages),
			optMenuRow(t("tui.workflow"), sectionWorkflow),
			optMenuRow(t("flow.title"), sectionFlow),
		)
	}
	dirtyText := ""
	if p.dirty {
		dirtyText = t("tui.unsaved_changes")
	}
	items = append(items,
		optMenuRow(t("tui.environment_check"), sectionDoctor),
		optMenuRow(rootLabel(t("tui.save_and_apply"), dirtyText), sectionSave),
		optMenuRow(t("tui.close_2"), sectionClose),
	)
	return p.openMenuRows(t("tui.enter_to_open_esc_to_close"), items, p.section)
}

func (p *optionsPanel) openCloseConfirm() tea.Cmd {
	if !p.confirming {
		p.closeChoice = closeSave
	}
	p.confirming = true
	return p.openMenuRows(t("tui.there_are_unsaved_configuration_changes"), []optionRow{
		optMenuRow(t("tui.save_and_close"), closeSave),
		optMenuRow(t("tui.discard_and_close"), closeDiscard),
		optMenuRow(t("tui.keep_editing"), closeBack),
	}, p.closeChoice)
}

func (p *optionsPanel) openSection(section string) tea.Cmd {
	p.custom, p.savedInputs = nil, map[string]*textinput.Model{}
	if p.session != nil && p.session.Config != nil {
		p.launcherChoice = p.session.Config.Launcher
	}
	p.formView = viewport.New(1, 1)
	return p.openSectionAt(section, "", 0)
}

func (p *optionsPanel) openSectionAt(section, focusKey string, fallback int) tea.Cmd {
	p.current, p.menuDesc = section, ""
	if p.savedInputs == nil {
		p.savedInputs = map[string]*textinput.Model{}
	}
	var rows []optionRow
	switch section {
	case sectionInterface:
		rows = p.buildInterfaceRows()
	case sectionExecution:
		rows = p.buildExecutionRows()
	case sectionReview:
		rows = p.buildReviewRows()
	case sectionReviewStages:
		rows = p.buildReviewStagesRows()
	case sectionWorkflow:
		rows = p.buildWorkflowRows()
	default:
		return p.openRoot()
	}
	p.rows, p.followFocus = rows, true
	p.focusByKeyOrPos(focusKey, fallback)
	p.measureForm()
	return nil
}

func (p *optionsPanel) rebuildSection(focusKey string, fallback int) tea.Cmd {
	if p.current == "" {
		return nil
	}
	yOffset := p.formView.YOffset
	cmd := p.openSectionAt(p.current, focusKey, fallback)
	p.formView.SetYOffset(yOffset)
	return cmd
}

func (p *optionsPanel) editOverlayAware(key string, path []string, edit func()) {
	before := p.overridePresence(path...)
	edit()
	p.dirty = true
	if p.session != nil && p.session.EditingOverlay() && p.overridePresence(path...) != before {
		p.rebuildSection(key, 0)
	}
}

func (p *optionsPanel) interfaceSummary() string {
	tui := p.scopeTUI()
	out := p.app.Context.themeLabel(tui.Theme) + " · " + strconv.Itoa(tui.Columns) + t("tui.cols_2") + " · " + strconv.Itoa(tui.Refresh) + t("tui.s")
	if p.session != nil {
		out += " · " + config.FormatLanguageSummary(p.session.Config.Language)
	}
	return out
}

func tierValuePreview(agents map[string]string) string {
	parts, same := make([]string, len(config.ExecutionTierDisplayOrder)), true
	for i, tier := range config.ExecutionTierDisplayOrder {
		parts[i] = agents[tier]
		same = same && (i == 0 || parts[i] == parts[0])
	}
	if same && len(parts) > 0 {
		return parts[0]
	}
	return strings.Join(parts, " / ")
}

func scaleValuePreview(large, small string) string {
	if large == small {
		return large
	}
	return large + "/" + small
}

func reviewOptionsRoles(cfg *config.Config, scale string) []string {
	if config.ReviewModeFor(cfg, scale) == config.ReviewModeCombined {
		return []string{config.CombinedReviewRole}
	}
	return config.ReviewRoles
}

func reviewAgentPreview(cfg *config.Config) string {
	side := func(scale string) string {
		roles := reviewOptionsRoles(cfg, scale)
		parts := make([]string, len(roles))
		for i, role := range roles {
			parts[i] = role + " " + config.ReviewerFor(cfg, scale, role)
		}
		return strings.Join(parts, " · ")
	}
	return scaleValuePreview(side("large"), side("small"))
}

func reviewStagesPreview(cfg *config.Config) string {
	parts := make([]string, len(config.ReviewRoles))
	val := func(scale, role string) string {
		if stage, err := config.ReviewStageFor(cfg, scale, role); err == nil {
			return stage
		}
		return "auto"
	}
	for i, role := range config.ReviewRoles {
		parts[i] = role + " " + scaleValuePreview(val("large", role), val("small", role))
	}
	return strings.Join(parts, " · ")
}

func reviewerOverlayPath(scale, role string) []string {
	if role == config.CombinedReviewRole {
		return []string{"combined_review", scale, "agent"}
	}
	return []string{"reviewers", scale, role}
}

func intChoices(values []int) []menu.Choice {
	out := make([]menu.Choice, len(values))
	for i, v := range values {
		s := strconv.Itoa(v)
		out[i] = menu.Choice{Value: s, Label: s}
	}
	return out
}

func (p *optionsPanel) themeChoices(names []string) []menu.Choice {
	out := make([]menu.Choice, len(names))
	for i, name := range names {
		out[i] = menu.Choice{Value: name, Label: p.app.Context.themeLabel(name)}
	}
	return out
}

func (p *optionsPanel) autoThemeChoices(current string, dark bool) []menu.Choice {
	names := familyThemeNames(dark)
	if _, ok := themeDefByName(current); ok && !slices.Contains(names, current) {
		names = append(names, current)
	}
	return p.themeChoices(names)
}

func (p *optionsPanel) applyTUIChange(fieldKey string, value any, rebuildAlways bool) {
	app, overlay := p.app, p.session != nil && p.session.EditingOverlay()
	scopeTUI, beforeOverride, changed := p.scopeTUI(), p.overridePresence("tui", fieldKey), false
	switch fieldKey {
	case "theme":
		if v := value.(string); containsString(themes, v) && scopeTUI.Theme != v {
			scopeTUI.Theme, app.Theme, changed = v, v, true
		}
	case "theme_light":
		if v := value.(string); scopeTUI.ThemeLight != v {
			if _, ok := themeDefByName(v); ok {
				scopeTUI.ThemeLight, app.AutoThemes.Light, changed = v, v, true
			}
		}
	case "theme_dark":
		if v := value.(string); scopeTUI.ThemeDark != v {
			if _, ok := themeDefByName(v); ok {
				scopeTUI.ThemeDark, app.AutoThemes.Dark, changed = v, v, true
			}
		}
	case "refresh":
		if v := clampRefresh(value.(int)); scopeTUI.Refresh != v {
			scopeTUI.Refresh, app.RefreshSecs, changed = v, v, true
		}
	case "single":
		if v := value.(bool); scopeTUI.Single != v {
			scopeTUI.Single, app.Model.Single, changed = v, v, true
		}
	case "compact":
		if v := value.(bool); scopeTUI.Compact != v {
			scopeTUI.Compact, app.Compact, changed = v, v, true
		}
	case "columns":
		if v := clampColumns(value.(int)); scopeTUI.Columns != v {
			scopeTUI.Columns, app.Columns, changed = v, v, true
		}
	case "min_column_width":
		if v := clampMinColumnWidth(value.(int)); scopeTUI.MinColumnWidth != v {
			scopeTUI.MinColumnWidth, app.MinColumnWidth, changed = v, v, true
		}
	}
	if !changed {
		return
	}
	if overlay {
		if err := p.session.SetTUIField(fieldKey, value); err != nil {
			p.showReport(t("tui.save_failed"), nil, err.Error())
		}
		p.dirty = true
	} else {
		if p.session != nil && p.session.Config != nil {
			p.session.Config.TUI = scopeTUI
		}
		p.persistUI()
	}
	p.appliedTUI = &scopeTUI
	if rebuildAlways || (overlay && p.overridePresence("tui", fieldKey) != beforeOverride) {
		p.rebuildSection(interfaceFocusKey(fieldKey), 0)
	}
}

func (p *optionsPanel) intTUISelect(key, titleKey string, cur int, vals []int) optionRow {
	s := strconv.Itoa(cur)
	return optSelectRow(interfaceFocusKey(key), p.inheritTitle(t(titleKey), s, "tui", key), "", s, intChoices(vals), func(val string) {
		if n, err := strconv.Atoi(val); err == nil {
			p.applyTUIChange(key, n, false)
		}
	})
}

func spacedRows(items ...optionRow) []optionRow {
	out := make([]optionRow, 0, max(0, len(items)*2-1))
	for i, row := range items {
		if i > 0 {
			out = append(out, optBlank())
		}
		out = append(out, row)
	}
	return out
}

func (p *optionsPanel) buildInterfaceRows() []optionRow {
	tui := p.scopeTUI()
	minW := tui.MinColumnWidth
	if minW == 0 {
		minW = minColumnWidth
	}
	var items []optionRow
	if p.session != nil {
		lang, agentLang := p.session.Config.Language, p.session.Config.AgentLanguage
		items = append(items,
			optSelectRow(interfaceFocusKey("language"), p.inheritTitle(t("menu.default_language"), lang, "language"), "",
				lang, p.session.LanguageChoices(), func(val string) {
					if val != "" && p.session.Config.Language != val {
						p.applyLanguage(val)
						p.rebuildSection(interfaceFocusKey("language"), 0)
					}
				}),
			optSelectRow(interfaceFocusKey("agent_language"), p.inheritTitle(t("menu.agent_language"), agentLang, "agent_language"), "",
				agentLang, p.session.AgentLanguageChoices(), func(val string) {
					if val != "" && p.session.Config.AgentLanguage != val {
						p.editOverlayAware(interfaceFocusKey("agent_language"), []string{"agent_language"}, func() { p.session.SetAgentLanguage(val) })
					}
				}),
		)
	}
	items = append(items,
		optSelectRow(interfaceFocusKey("theme"), p.inheritTitle(t("tui.color_theme"), tui.Theme, "tui", "theme"), "",
			tui.Theme, p.themeChoices(themes), func(val string) { p.applyTUIChange("theme", val, true) }),
		optSelectRow(interfaceFocusKey("theme_light"), p.inheritTitle(t("theme.auto_light"), p.app.Context.themeLabel(tui.ThemeLight), "tui", "theme_light"), "",
			tui.ThemeLight, p.autoThemeChoices(tui.ThemeLight, false), func(val string) { p.applyTUIChange("theme_light", val, true) }),
		optSelectRow(interfaceFocusKey("theme_dark"), p.inheritTitle(t("theme.auto_dark"), p.app.Context.themeLabel(tui.ThemeDark), "tui", "theme_dark"), "",
			tui.ThemeDark, p.autoThemeChoices(tui.ThemeDark, true), func(val string) { p.applyTUIChange("theme_dark", val, true) }),
		p.intTUISelect("refresh", "tui.auto_refresh_s", tui.Refresh, []int{5, 10, 15, 30, 60, 120, 300}),
		optToggleRow(interfaceFocusKey("single"), p.inheritTitle(t("tui.show_only_the_current_column"), formatBool(tui.Single), "tui", "single"), "",
			tui.Single, func(val bool) { p.applyTUIChange("single", val, true) }),
	)
	if !tui.Single {
		var counts, widths []int
		for c := minColumns; c <= maxColumns(); c++ {
			counts = append(counts, c)
		}
		for w := minMinColumnWidth; w <= maxMinColumnWidth; w += minColumnWidthStep {
			widths = append(widths, w)
		}
		if cur := clampMinColumnWidth(minW); !slices.Contains(widths, cur) {
			widths = append([]int{cur}, widths...)
		}
		items = append(items,
			optToggleRow(interfaceFocusKey("compact"), p.inheritTitle(t("tui.compact_columns"), formatBool(tui.Compact), "tui", "compact"), "",
				tui.Compact, func(val bool) { p.applyTUIChange("compact", val, false) }),
			p.intTUISelect("columns", "tui.max_columns_on_screen", tui.Columns, counts),
			p.intTUISelect("min_column_width", "tui.minimum_column_width", minW, widths),
		)
	}
	items = append(items, optToggleRow("", optionTitle(t("tui.show_all_columns")), "", p.app.Model.ShowArchived, func(val bool) {
		if p.app.Model.ShowArchived != val {
			p.app.Model.ToggleArchived()
		}
	}))
	return p.appendPageRestore(spacedRows(items...))
}

func (p *optionsPanel) buildExecutionRows() []optionRow {
	session, cfg, seen := p.session, p.session.Config, map[string]struct{}{}
	var rows []optionRow
	if name := cfg.KanbanAgent; name != "" && !config.HasAgent(name) {
		rows = append(rows, optNoteRow(t("tui.kanban_agent_unknown_note", name)))
	}
	for _, tier := range config.ExecutionTierDisplayOrder {
		if len(rows) > 0 {
			rows = append(rows, optBlank())
		}
		cur := cfg.KanbanAgents[tier]
		rows = append(rows, optSelectRow(scaleFocusKey(tier), p.inheritTitle(t("tiers.agent_"+tier), cur, "kanban_agents", tier), "",
			cur, session.ExecutionChoicesFor(cur), func(val string) {
				if session.Config.KanbanAgents[tier] != val {
					session.SetExecutionAgent(tier, val)
					p.dirty = true
					p.rebuildSection(scaleFocusKey(tier), 0)
				}
			}))
		rows = p.appendModelRows(rows, session.ExecutionModelFieldsFor(tier), seen)
	}
	chat := cfg.ChatAgent
	if chat == "" {
		chat = cfg.KanbanAgents["hard"]
	}
	rows = append(rows, optBlank(), optSelectRow(chatFocusKey(), p.inheritTitle(t("tui.titles.chat"), chat, "chat_agent"), "",
		chat, session.ExecutionChoicesFor(chat), func(val string) {
			if val != "" && session.Config.ChatAgent != val {
				session.SetChatAgent(val)
				p.dirty = true
				p.rebuildSection(chatFocusKey(), 0)
			}
		}))
	rows = p.appendModelRows(rows, session.ChatModelFieldsFor(), seen)
	orch := config.OrchestratorAgentFor(cfg)
	rows = append(rows, optBlank(), optSelectRow(orchestratorFocusKey(), p.inheritTitle(t("tui.titles.orchestrator"), orch, "orchestrator_agent"), "",
		orch, session.ExecutionChoicesFor(orch), func(val string) {
			if val != "" && session.Config.OrchestratorAgent != val {
				session.SetOrchestratorAgent(val)
				p.dirty = true
				p.rebuildSection(orchestratorFocusKey(), 0)
			}
		}))
	rows = p.appendModelRows(rows, session.OrchestratorModelFieldsFor(), seen)
	launcher := p.launcherChoice
	if launcher == "" {
		launcher = cfg.Launcher
	}
	rows = append(rows, optBlank(),
		optSelectRow(launcherFocusKey(), p.inheritTitle(t("menu.launcher"), cfg.Launcher, "launcher"),
			t("tui.how_to_launch_the_agent_when_claiming_a_task"), launcher, session.LauncherChoices(), func(val string) {
				p.launcherChoice = val
				if val != menu.LauncherInstallValue && session.Config.Launcher != val {
					p.editOverlayAware(launcherFocusKey(), []string{"launcher"}, func() { session.SetLauncher(val) })
				}
			}),
		optBlank(),
		optToggleRow(launchTimeoutsFocusKey(), p.inheritTitle(t("tui.extended_launch_timeouts"), formatBool(cfg.ExtendedLaunchTimeouts), "extended_launch_timeouts"),
			t("tui.extended_launch_timeouts_tip"), cfg.ExtendedLaunchTimeouts, func(val bool) {
				if session.Config.ExtendedLaunchTimeouts != val {
					p.editOverlayAware(launchTimeoutsFocusKey(), []string{"extended_launch_timeouts"}, func() { session.SetExtendedLaunchTimeouts(val) })
				}
			}),
	)
	if !session.EditingOverlay() {
		rows = append(rows, optBlank(), optToggleRow(codeModeFocusKey(), optionTitle(t("tui.executor_code_mode")),
			t("tui.executor_code_mode_tip"), config.ExecutorCodeMode(cfg), func(val bool) {
				if config.ExecutorCodeMode(session.Config) != val {
					session.SetExecutorCodeMode(val)
					p.dirty = true
				}
			}))
	}
	return p.appendPageRestore(rows)
}

func (p *optionsPanel) buildReviewRows() []optionRow {
	session, cfg, seen := p.session, p.session.Config, map[string]struct{}{}
	modeChoices := make([]menu.Choice, len(config.ReviewModes))
	for i, mode := range config.ReviewModes {
		modeChoices[i] = menu.Choice{Value: mode, Label: t("tui.review_mode_" + mode)}
	}
	var rows []optionRow
	for i, scale := range config.TaskScales {
		if i > 0 {
			rows = append(rows, optBlank())
		}
		mode, modeKey := config.ReviewModeFor(cfg, scale), reviewModeFocusKey(scale)
		rows = append(rows, optNoteRow(t("tui.review_group_"+scale)),
			optSelectRow(modeKey, p.inheritTitle(t("tui.review_mode"), mode, "review_mode", scale),
				t("tui.review_mode_tip"), mode, modeChoices, func(val string) {
					if config.ReviewModeFor(session.Config, scale) != val {
						session.SetReviewMode(scale, val)
						p.dirty = true
						p.rebuildSection(modeKey, 0)
					}
				}))
		for _, role := range reviewOptionsRoles(cfg, scale) {
			cur, focus := config.ReviewerFor(cfg, scale, role), reviewerFocusKey(role, scale)
			rows = append(rows, optSelectRow(focus, p.inheritTitle(role, cur, reviewerOverlayPath(scale, role)...), "",
				cur, session.ReviewerChoicesFor(cur), func(val string) {
					if config.ReviewerFor(session.Config, scale, role) != val {
						session.SetReviewer(scale, role, val)
						p.dirty = true
						p.rebuildSection(focus, 0)
					}
				}))
			rows = p.appendModelRows(rows, session.ReviewModelFieldsFor(role, scale), seen)
		}
	}
	return p.appendPageRestore(rows)
}

func (p *optionsPanel) buildReviewStagesRows() []optionRow {
	session, cfg := p.session, p.session.Config
	stageChoices := make([]menu.Choice, len(config.ReviewStageModes))
	for i, mode := range config.ReviewStageModes {
		stageChoices[i] = menu.Choice{Value: mode, Label: t("tui.labels." + mode)}
	}
	var rows []optionRow
	for i, scale := range config.TaskScales {
		if i > 0 {
			rows = append(rows, optBlank())
		}
		rows = append(rows, optNoteRow(t("tui.review_group_"+scale)))
		for _, role := range config.ReviewRoles {
			stage, err := config.ReviewStageFor(cfg, scale, role)
			if err != nil {
				stage = "auto"
			}
			key := stageFocusKey(role, scale)
			rows = append(rows, optSelectRow(key, p.inheritTitle(role, stage, "review_stages", scale, role), "",
				stage, stageChoices, func(val string) {
					if cur, _ := config.ReviewStageFor(session.Config, scale, role); cur != val {
						p.editOverlayAware(key, []string{"review_stages", scale, role}, func() { session.SetReviewStage(scale, role, val) })
					}
				}))
		}
	}
	return p.appendPageRestore(rows)
}

func (p *optionsPanel) workflowSelectRow(key, titleKey, current string, modes []string, label func(string) string, path []string, set func(string) error) optionRow {
	choices := make([]menu.Choice, len(modes))
	for i, m := range modes {
		choices[i] = menu.Choice{Value: m, Label: label(m)}
	}
	return optSelectRow(key, p.inheritTitle(t(titleKey), label(current), path...), "", current, choices, func(val string) {
		before := p.overridePresence(path...)
		if err := set(val); err != nil {
			p.showReport(t(titleKey), nil, err.Error())
			p.rebuildSection(key, 0)
			return
		}
		p.dirty = true
		if p.session.EditingOverlay() && p.overridePresence(path...) != before {
			p.rebuildSection(key, 0)
		}
	})
}

func (p *optionsPanel) buildWorkflowRows() []optionRow {
	s := p.session
	return p.appendPageRestore([]optionRow{
		p.workflowSelectRow(gitBranchModeFocusKey, "config.git_branch_mode", s.Config.Git.BranchMode,
			config.GitBranchModes, config.GitBranchModeLabel, []string{"git", "branch_mode"}, s.SetGitBranchMode),
		p.workflowSelectRow(issueResultFocusKey, "config.issue_result_on_done", s.Config.Issue.ResultOnDone,
			config.IssueResultModes, config.IssueResultLabel, []string{"issue", "result_on_done"}, s.SetIssueResultOnDone),
	})
}

func (p *optionsPanel) appendPageRestore(rows []optionRow) []optionRow {
	if p == nil || p.session == nil || !p.session.EditingOverlay() || !p.session.SectionHasOverrides(p.current) {
		return rows
	}
	return append(rows, optBlank(), optionRow{kind: optToggle, title: optionTitle(t("tui.restore_field_inherit")), isRestore: true})
}

func newModelTextInput(value, placeholder string) *textinput.Model {
	ti := textinput.New()
	ti.Prompt, ti.Placeholder = "", placeholder
	ti.SetValue(value)
	ti.CursorEnd()
	return &ti
}

func (p *optionsPanel) appendModelRows(rows []optionRow, fields []menu.ModelField, seen map[string]struct{}) []optionRow {
	for _, field := range fields {
		if _, ok := seen[field.Key()]; ok {
			continue
		}
		seen[field.Key()] = struct{}{}
		key, value, placeholder := modelFocusKey(field), field.Value(), field.Placeholder
		if placeholder == "" {
			placeholder = t("tui.empty_means_cli_default")
		}
		path, title := modelOverlayPath(field), optionTitle(modelIndent+field.Short)
		inherited := len(path) > 0 && p.session != nil && p.session.EditingOverlay() && !p.session.FieldOverridden(path...)
		if c := p.custom; c != nil && c.key == field.Key() {
			c.field = field
			if c.input == nil {
				c.input = newModelTextInput(c.original, placeholder)
			}
			rows = append(rows, optionRow{kind: optInput, key: key, title: title, input: c.input, isCustom: true, modelField: field})
			continue
		}
		if choices := field.Choices(); choices != nil {
			if inherited {
				title += "  " + p.session.FormatInherited(value)
			}
			prev := value
			row := optSelectRow(key, title, "", value, choices, func(next string) {
				if next == menu.CustomChoiceValue {
					p.startCustom(field, prev)
					return
				}
				if next != prev {
					prev = next
					if p.applyModelValue(field, next, true) {
						p.rebuildSection(key, 0)
					}
				}
			})
			row.modelField = field
			rows = append(rows, row)
			continue
		}
		display := value
		if inherited {
			display, placeholder = p.session.FormatInherited(value), ""
		}
		input, ok := p.savedInputs[field.Key()]
		if !ok || input.Value() != display {
			input = newModelTextInput(display, placeholder)
		}
		input.Placeholder = placeholder
		p.savedInputs[field.Key()] = input
		rows = append(rows, optionRow{
			kind: optInput, key: key, title: title, input: input, modelField: field,
			onInput: func(next string) {
				if p.applyModelValue(field, next, false) {
					p.rebuildSection(key, 0)
				}
			},
		})
	}
	return rows
}

func (p *optionsPanel) applyModelValue(field menu.ModelField, next string, fromSelect bool) bool {
	path := modelOverlayPath(field)
	if len(path) > 0 && p.session != nil && p.session.EditingOverlay() && !p.session.FieldOverridden(path...) &&
		(next == "" || next == p.session.FormatInherited(field.Value())) {
		return false
	}
	before, selBefore := p.overridePresence(path...), p.modelSelectionOverrides(field)
	field.Set(next)
	if p.session != nil {
		p.session.NoteModelOverride(field, next)
	}
	p.dirty = true
	return before != p.overridePresence(path...) || selBefore != p.modelSelectionOverrides(field) || (fromSelect && !field.IsEffort())
}

func (p *optionsPanel) startCustom(field menu.ModelField, current string) {
	placeholder := field.Placeholder
	if placeholder == "" {
		placeholder = t("tui.empty_means_cli_default")
	}
	p.custom = &customModel{key: field.Key(), field: field, original: current, input: newModelTextInput(current, placeholder)}
	p.rebuildSection(modelFocusKey(field), 0)
}

func (p *optionsPanel) customFocused() bool {
	row := p.focusedRow()
	return p.custom != nil && row != nil && row.isCustom
}

func (p *optionsPanel) commitCustom() {
	c := p.custom
	if c == nil {
		return
	}
	p.custom = nil
	if c.input != nil && c.input.Value() != c.original {
		p.applyModelValue(c.field, c.input.Value(), false)
	}
}

func (p *optionsPanel) cancelCustom() tea.Cmd {
	c := p.custom
	if c == nil {
		return nil
	}
	p.custom = nil
	return p.rebuildSection(modelFocusKey(c.field), 0)
}

func (p *optionsPanel) commitSideEffects() {
	if p.current != sectionExecution || p.session == nil || p.launcherChoice != menu.LauncherInstallValue {
		return
	}
	session := p.session
	p.app.pendingShell = func() {
		lines, installed := session.InstallTmux()
		menu.FlushReport(lines)
		if installed {
			session.SetLauncher(builtin.Tmux)
			p.launcherChoice, p.dirty = builtin.Tmux, true
		}
	}
}

func modelOverlayPath(field menu.ModelField) []string {
	if field.Agent == "" || field.FieldName() == "" {
		return nil
	}
	switch field.Kind() {
	case "chat":
		return []string{"models", "chat", field.Agent, field.FieldName()}
	case "orchestrator":
		return []string{"models", "orchestrator", field.Agent, field.FieldName()}
	case "review":
		if field.Agent == config.CombinedReviewRole {
			scale, key, _ := strings.Cut(field.FieldName(), "_")
			return []string{"combined_review", scale, key}
		}
		return []string{"models", "review_roles", field.Agent, field.FieldName()}
	}
	name := field.FieldName()
	if name == "model" || name == "effort" || slices.Contains(config.ReviewRoles, field.Agent) {
		return []string{"models", "review_roles", field.Agent, name}
	}
	return []string{"models", "kanban", field.Agent, name}
}

func (p *optionsPanel) modelSelectionOverrides(field menu.ModelField) [3]bool {
	path := modelOverlayPath(field)
	switch {
	case field.Kind() == "chat":
		return [3]bool{p.overridePresence("chat_agent"), p.overridePresence("models", "chat", field.Agent, "model"), p.overridePresence("models", "chat", field.Agent, "effort")}
	case field.Kind() == "orchestrator":
		return [3]bool{p.overridePresence("orchestrator_agent"), p.overridePresence("models", "orchestrator", field.Agent, "model"), p.overridePresence("models", "orchestrator", field.Agent, "effort")}
	case field.Agent == config.CombinedReviewRole:
		return [3]bool{p.overridePresence("combined_review", path[1], "agent"), p.overridePresence("combined_review", path[1], "model"), p.overridePresence("combined_review", path[1], "effort")}
	case len(path) != 4:
		return [3]bool{}
	}
	prefix, _, ok := strings.Cut(field.FieldName(), "_")
	if !ok {
		return [3]bool{}
	}
	if path[1] == "kanban" && slices.Contains(config.ExecutionTiers, prefix) {
		return [3]bool{p.overridePresence("kanban_agents", prefix), p.overridePresence("models", "kanban", field.Agent, prefix+"_model"), p.overridePresence("models", "kanban", field.Agent, prefix+"_effort")}
	}
	if path[1] != "kanban" && slices.Contains(config.TaskScales, prefix) {
		return [3]bool{p.overridePresence("reviewers", prefix, field.Agent), p.overridePresence("models", path[1], field.Agent, prefix+"_model"), p.overridePresence("models", path[1], field.Agent, prefix+"_effort")}
	}
	return [3]bool{}
}
