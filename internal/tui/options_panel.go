package tui

import (
	"context"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/menu"
)

const (
	sectionInterface    = "interface"
	sectionExecution    = "execution"
	sectionReview       = "review"
	sectionReviewStages = "review_stages"
	sectionWorkflow     = "workflow"
	sectionFlow         = "flow"
	sectionDoctor       = "doctor"
	sectionSave         = "save"
	sectionClose        = "close"

	closeSave    = "save"
	closeDiscard = "discard"
	closeBack    = "back"

	optionsConfirmRestore = 1
	optionsConfirmHerdr   = 2
)

type reportView struct {
	flow          bool
	title, extra  string
	lines         []menu.ReportLine
	view          viewport.Model
	width         int
	grows, follow bool
}

type languageBaseline struct {
	session  menu.LanguageState
	bound    string
	boundSeq int
	edits    map[string]languageEdit
	seq      int
}

type languageEdit struct {
	language string
	seq      int
}

type optionsPanel struct {
	app         *App
	session     *menu.Session
	loadErr     string
	loadSeq     uint64
	probeCancel context.CancelFunc
	loadedTUI   config.TUI
	appliedTUI  *config.TUI

	rows            []optionRow
	focused         int
	rowHits         []rowHit
	formLines       []string
	formView        viewport.Model
	followFocus     bool
	formNatural     int
	formWidth       int
	menuDesc        string
	actionHits      []optionsActionHit
	confirmHits     []optionsConfirmHit
	formCloseHits   []optionsCloseHit
	footerCloseHits []optionsCloseHit

	section, current string
	confirming       bool
	closeChoice      string
	confirm          *confirmDialog
	confirmKind      int

	launcherChoice string
	savedInputs    map[string]*textinput.Model
	custom         *customModel
	languageBase   *languageBaseline

	report        *reportView
	spinner       spinner.Model
	status        string
	doctorTools   menu.TerminalTools
	doctorLines   []menu.ReportLine
	doctorFeed    *doctorFeed
	installHerdr  bool
	dirty         bool
	initial       string
	overlayNotice string
	tabHits       []tabHit
	tabLabelRow   int
	chromeLines   int
	headerX       int
	headerY       int
	policyNotice  string

	box        popupBox
	bodyX      int
	bodyY      int
	bodyWidth  int
	bodyHeight int
	bodyLines  []string
}

func (a *App) openOptions() { a.openOptionsAt("") }

func (a *App) openOptionsAt(section string) {
	if a.Options != nil {
		return
	}
	p := themePalette(a.themeName())
	spin := spinner.New()
	spin.Spinner = spinner.Dot
	spin.Style = lipgloss.NewStyle().Foreground(p.Accent).Background(p.Bg)
	a.optionsLoadSeq++
	panel := &optionsPanel{app: a, spinner: spin, initial: section, loadSeq: a.optionsLoadSeq}
	a.Options = panel
	panel.requestSession()
}

func (p *optionsPanel) Init() tea.Cmd {
	if p.hasForm() {
		return nil
	}
	return p.spinner.Tick
}

func (p *optionsPanel) hasForm() bool { return len(p.rows) > 0 }
func (p *optionsPanel) markDirty()    { p.dirty = true }

var newOptionsSession = menu.NewOptionsSession

func (p *optionsPanel) requestSession() {
	seq := p.loadSeq
	p.app.pendingWork = func() any {
		result := loadOptionsSession()
		result.seq = seq
		return result
	}
}

func loadOptionsSession() sessionResult {
	existing, scopeRaw, overlayPath, overlayRaw, err := config.LoadOptionsLayers()
	if err != nil {
		return sessionResult{err: err}
	}
	language := ""
	if existing.WelcomeComplete {
		if overlayRaw != nil {
			if l, _ := overlayRaw["language"].(string); containsString(config.Languages, l) {
				language = l
			}
		}
		if language == "" {
			language = config.ExplicitConfigLanguage(scopeRaw)
		}
	}
	session, err := newOptionsSession(existing, true)
	if err != nil {
		return sessionResult{err: err}
	}
	if existing.WelcomeComplete && !session.EditingOverlay() {
		if stored := config.ExplicitConfigLanguage(scopeRaw); stored != "" {
			session.Config.Language = stored
		} else {
			session.Config.Language = config.ResolveScopeLanguage()
		}
	}
	return sessionResult{session: session, overlayPath: overlayPath, language: language}
}

type sessionResult struct {
	seq         uint64
	session     *menu.Session
	overlayPath string
	language    string
	err         error
}

type doctorResult struct {
	healthy       bool
	before, after *config.Config
}

func (a *App) applyWork(payload any) tea.Cmd {
	switch result := payload.(type) {
	case boardEventResult:
		a.applyBoardEvents(result)
	case policyResult:
		return a.applyPolicyResult(result)
	case boardReadResult:
		a.applyBoardRead(result)
	case detailReadResult:
		a.applyDetailRead(result)
	case overviewReadResult:
		a.applyOverviewRead(result)
	case overviewSwitchResult:
		a.applyOverviewSwitch(result)
	case agentStatusResult:
		a.applyAgentStatus(result)
	case taskActionsLoaded:
		a.applyTaskActionsLoaded(result)
	case taskActionResult:
		a.applyTaskActionResult(result)
	case chatPreviewResult:
		a.applyChatPreview(result)
	case chatStartResult:
		a.applyChatStart(result)
	case confirmWork:
		a.applyConfirmWork(result)
	case focusResult:
		a.focusRunning = false
		a.showFocusNotice(result.message)
	case issuesListResult:
		a.applyIssuesList(result)
	case issuesDetailResult:
		a.applyIssuesDetail(result)
	case issuesImportResult:
		a.applyIssuesImport(result)
	case issuesIndexResult:
		a.applyIssuesIndex(result)
	case importInspectResult:
		a.applyImportInspect(result)
	case importProgressBatch:
		return a.applyImportProgress(result)
	case importRunResult:
		a.applyImportRunResult(result)
	case upgradeCheckResult:
		a.applyUpgradeCheck(result)
	case rulesStatusResult:
		a.applyRulesStatus(result)
	case autoRestartProbeResult:
		a.applyAutoRestartProbe(result)
	default:
		if panel := a.Options; panel != nil {
			return panel.applyOptionsWork(payload)
		}
	}
	return nil
}

func (p *optionsPanel) applyOptionsWork(payload any) tea.Cmd {
	switch result := payload.(type) {
	case sessionResult:
		if result.seq != p.loadSeq {
			return nil
		}
		if result.err != nil {
			p.loadErr, p.app.Session, p.session, p.overlayNotice = result.err.Error(), nil, nil, ""
			return nil
		}
		p.app.Session, p.session = result.session, result.session
		p.app.attachKnownPolicy(p.session)
		_ = p.session.PreferProjectTabIfPresent()
		p.loadedTUI, p.appliedTUI = result.session.Config.TUI, nil
		if result.language != "" {
			config.BindConfigLanguage(&config.Config{Language: result.language})
		} else {
			config.BindConfigLanguage(nil)
		}
		p.app.Context = tuiPageContext()
		p.session.RefreshCopy()
		p.overlayNotice = ""
		if result.overlayPath != "" {
			p.overlayNotice = t("tui.overlay_file", result.overlayPath)
		}
		probe := p.startAgentProbe()
		if section := p.initial; section != "" {
			p.initial = ""
			return tea.Batch(p.dispatch(section), probe)
		}
		return tea.Batch(p.openRoot(), probe)
	case optionsAgentResult:
		if result.seq == p.loadSeq && p.probeCancel != nil {
			p.cancelAgentProbe()
			p.session.ApplyAgentSnapshot(result.snapshot)
			p.refreshAgentChoices()
		}
	case terminalToolsResult:
		return p.beginDoctor(result.tools)
	case doctorLines:
		return p.receiveDoctorLines(result)
	}
	return nil
}

type optionsAgentResult struct {
	seq      uint64
	snapshot menu.AgentSnapshot
}

func (p *optionsPanel) startAgentProbe() tea.Cmd {
	if !p.session.ProbingAgents() {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.probeCancel = cancel
	seq := p.loadSeq
	return func() tea.Msg {
		defer cancel()
		return workMsg{payload: optionsAgentResult{seq: seq, snapshot: menu.ProbeAgents(ctx)}}
	}
}

func (p *optionsPanel) cancelAgentProbe() {
	if p.probeCancel != nil {
		p.probeCancel()
		p.probeCancel = nil
	}
}

func (p *optionsPanel) refreshAgentChoices() {
	refresh := func(key string, choices func(string) []menu.Choice) {
		if i := p.rowIndexByKey(key); i >= 0 {
			row := &p.rows[i]
			row.choices = choices(row.selected)
		}
	}
	switch p.current {
	case sectionExecution:
		for _, tier := range config.ExecutionTierDisplayOrder {
			refresh(scaleFocusKey(tier), p.session.ExecutionChoicesFor)
		}
		refresh(chatFocusKey(), p.session.ExecutionChoicesFor)
	case sectionReview:
		for _, scale := range config.TaskScales {
			for _, role := range reviewOptionsRoles(p.session.Config, scale) {
				refresh(reviewerFocusKey(role, scale), p.session.ReviewerChoicesFor)
			}
		}
	}
}

func (p *optionsPanel) close() {
	if err := p.restoreLanguage(); err != nil {
		p.showReport(t("tui.load_failed"), nil, err.Error())
		return
	}
	p.cancelAgentProbe()
	p.app.Options = nil
	p.app.maybeOpenWhatsNew()
}

func (p *optionsPanel) showReport(title string, lines []menu.ReportLine, extra string) {
	p.report = &reportView{title: title, extra: extra, lines: lines, view: viewport.New(1, 1)}
}

func spaceSaveReport(lines []menu.ReportLine) []menu.ReportLine {
	out := make([]menu.ReportLine, 0, len(lines)+2)
	for i, line := range lines {
		if i > 0 && (line.Level == menu.LevelOK || line.Level == menu.LevelWarning ||
			(line.Level == menu.LevelNote && lines[i-1].Level != menu.LevelNote)) {
			out = append(out, menu.ReportLine{})
		}
		out = append(out, line)
	}
	return out
}

func (r *reportView) build(pal palette, width int) int {
	var body []string
	if r.extra != "" {
		for _, text := range wrapText(r.extra, width) {
			body = append(body, styleFor("popup-ok", pal).Render(text))
		}
		if len(r.lines) > 0 {
			body = append(body, "")
		}
	}
	for _, line := range r.lines {
		tag := "popup"
		switch line.Level {
		case menu.LevelWarning:
			tag = "popup-warn"
		case menu.LevelOK:
			tag = "popup-ok"
		case menu.LevelNote:
			tag = "popup-title"
		}
		style := styleFor(tag, pal)
		for _, raw := range strings.Split(line.Text, "\n") {
			for _, text := range wrapText(raw, width) {
				body = append(body, style.Render(text))
			}
		}
	}
	if len(body) == 0 {
		body = []string{styleFor("popup-dim", pal).Render(t("tui.no_output"))}
	}
	r.view.SetContent(strings.Join(body, "\n"))
	r.width = width
	return len(body)
}

func (r *reportView) keepFollowing() {
	if r.grows {
		r.follow = r.view.AtBottom()
	}
}

func (p *optionsPanel) Update(msg tea.Msg) tea.Cmd {
	if p.confirm != nil {
		return p.updateConfirm(msg)
	}
	if tick, ok := msg.(spinner.TickMsg); ok {
		if p.hasForm() || p.loadErr != "" {
			return nil
		}
		var cmd tea.Cmd
		p.spinner, cmd = p.spinner.Update(tick)
		return cmd
	}
	if p.report != nil {
		return p.updateReport(msg)
	}
	if !p.hasForm() {
		if key, ok := msg.(tea.KeyMsg); ok {
			if k := mapKey(key); k == "esc" || k == "q" || k == "Q" {
				p.close()
			}
		}
		return nil
	}
	if event, ok := msg.(tea.KeyMsg); ok {
		key := mapKey(event)
		if p.canCycleTabs() && (key == "tab" || key == "shift-tab") {
			delta := 1
			if key == "shift-tab" {
				delta = -1
			}
			return p.cycleTab(delta)
		}
		if !p.acceptsText() && (key == "q" || key == "Q" || key == "o" || key == "O") {
			return p.requestClose()
		}
	}
	return p.updateRows(msg)
}

func (p *optionsPanel) updateReport(msg tea.Msg) tea.Cmd {
	if key, ok := msg.(tea.KeyMsg); ok {
		switch mapKey(key) {
		case "tab", "shift-tab":
			if p.viewingFlow() {
				if mapKey(key) == "tab" {
					return p.cycleTab(1)
				}
				return p.cycleTab(-1)
			}
		case "esc", "q", "Q", "enter", "backspace":
			if p.doctorFeed != nil {
				return nil
			}
			p.report = nil
			if !p.hasForm() && p.session != nil {
				return p.openRoot()
			}
			return nil
		}
	}
	var cmd tea.Cmd
	p.report.view, cmd = p.report.view.Update(msg)
	p.report.keepFollowing()
	return cmd
}

func (p *optionsPanel) acceptsText() bool {
	return p.current == sectionExecution || p.current == sectionReview
}

func (p *optionsPanel) resizeForm() tea.Cmd {
	if !p.hasForm() || p.report != nil {
		return nil
	}
	if p.confirming {
		return p.openCloseConfirm()
	}
	if p.current == "" {
		return p.openRoot()
	}
	key, pos := p.currentFocus()
	return p.rebuildSection(key, pos)
}

func (p *optionsPanel) requestClose() tea.Cmd {
	if p.confirming {
		return nil
	}
	if !p.dirty {
		p.close()
		return nil
	}
	p.report = nil
	return p.openCloseConfirm()
}

func (p *optionsPanel) updateRows(msg tea.Msg) tea.Cmd {
	event, isKey := msg.(tea.KeyMsg)
	if !isKey {
		if row := p.focusedRow(); row != nil && row.kind == optInput && row.input != nil {
			var cmd tea.Cmd
			*row.input, cmd = row.input.Update(msg)
			return cmd
		}
		return nil
	}
	p.followFocus = true
	key := mapKey(event)
	if p.current == "" {
		switch key {
		case "up", "k":
			p.moveFocus(-1, true)
			p.syncMenuSelection()
		case "down", "j":
			p.moveFocus(1, true)
			p.syncMenuSelection()
		case "enter":
			if p.confirming {
				return p.finishCloseConfirm()
			}
			return p.finishSection()
		case "esc":
			if p.confirming {
				p.confirming = false
				return p.openRoot()
			}
			return p.abortSection()
		}
		return nil
	}
	switch key {
	case "esc":
		if p.customFocused() {
			return p.cancelCustom()
		}
		return p.abortSection()
	case "enter":
		p.commitCustom()
		return p.finishSection()
	case "up", "shift-tab":
		return p.moveSectionFocus(-1)
	case "down", "tab":
		return p.moveSectionFocus(1)
	}
	row := p.focusedRow()
	if row == nil {
		return nil
	}
	switch row.kind {
	case optSelect:
		if key == "left" || key == "h" {
			return p.stepSelect(p.focused, -1)
		}
		if key == "right" || key == "l" {
			return p.stepSelect(p.focused, 1)
		}
	case optToggle:
		if key == "left" || key == "h" || key == "right" || key == "l" {
			return p.toggleRow(p.focused)
		}
	case optInput:
		if row.input != nil {
			before := row.input.Value()
			var cmd tea.Cmd
			*row.input, cmd = row.input.Update(event)
			if !row.isCustom && row.input.Value() != before && row.onInput != nil {
				row.onInput(row.input.Value())
			}
			return cmd
		}
	}
	return nil
}

func (p *optionsPanel) finishCloseConfirm() tea.Cmd {
	p.confirming = false
	switch p.closeChoice {
	case closeSave:
		p.save()
		return nil
	case closeDiscard:
		p.close()
		return nil
	}
	return p.openRoot()
}

func (p *optionsPanel) finishSection() tea.Cmd {
	if p.current == "" {
		return p.dispatch(p.section)
	}
	p.commitSideEffects()
	switch p.current {
	case sectionInterface, sectionExecution, sectionReview, sectionReviewStages, sectionWorkflow:
		err := p.persistNow()
		p.advanceLanguageBaseline()
		if err != nil {
			p.showReport(t("tui.save_failed"), nil, err.Error())
			return nil
		}
	}
	p.current = ""
	return p.openRoot()
}

func (p *optionsPanel) persistNow() error {
	if p.session == nil {
		return nil
	}
	if p.session.EditingOverlay() {
		p.queuePolicySave()
		if !p.session.OverlayDirty {
			p.dirty = p.session.HasUnsaved()
			return nil
		}
	} else {
		p.persistUI()
		p.session.Config.WelcomeComplete = true
	}
	_, err := p.saveChanges(p.session.Save)
	return err
}

func (p *optionsPanel) saveChanges(save func() (string, error)) (string, error) {
	projectEdit := p.session.EditingOverlay() && p.session.OverlayDirty
	path, err := save()
	if err != nil {
		return path, err
	}
	if projectEdit && !p.session.HasProjectCustomization() {
		if err := p.session.SetTarget(config.TargetScope); err != nil {
			return path, err
		}
		p.syncAppFromSession()
	}
	p.dirty = p.session.HasUnsaved()
	return path, nil
}

func (p *optionsPanel) abortSection() tea.Cmd {
	if p.current == "" {
		return p.requestClose()
	}
	if p.current == sectionInterface {
		if err := p.restoreLanguage(); err != nil {
			p.showReport(t("tui.load_failed"), nil, err.Error())
		}
	}
	p.current = ""
	return p.openRoot()
}

func (p *optionsPanel) leaveSection() tea.Cmd {
	p.commitCustom()
	p.current = ""
	return p.openRoot()
}

func (p *optionsPanel) dispatch(section string) tea.Cmd {
	switch section {
	case sectionSave:
		p.save()
		return nil
	case sectionClose:
		return p.requestClose()
	case sectionFlow:
		p.openFlow()
		return nil
	case sectionDoctor:
		p.status = t("tui.running_environment_check")
		p.app.pendingWork = func() any { return terminalToolsResult{tools: menu.CheckTerminalTools()} }
		p.rows = nil
		return nil
	case "":
		return p.openRoot()
	}
	return p.openSection(section)
}

func (p *optionsPanel) save() {
	if p.session != nil && p.session.PolicyDirty() && !p.session.ScopeDirty && !p.session.OverlayDirty {
		p.queuePolicySave()
		p.openRoot()
		return
	}
	p.persistUI()
	if p.session == nil {
		p.status = t("tui.environment_not_ready_interface_preferences_saved")
		return
	}
	finishLines, err := p.session.Finish()
	finishLines = spaceSaveReport(finishLines)
	if err != nil {
		p.showReport(t("tui.save_failed"), finishLines, err.Error())
		return
	}
	p.queuePolicySave()
	path, err := p.saveChanges(p.session.SaveAllDirty)
	p.advanceLanguageBaseline()
	if err != nil {
		p.showReport(t("tui.save_failed"), finishLines, err.Error())
		return
	}
	p.app.Context = tuiPageContext()
	p.showReport(t("tui.configuration_saved"), finishLines, t("tui.configuration_saved_2")+path)
	p.rows = nil
}

func (p *optionsPanel) persistUI() {
	if p.session == nil || p.session.EditingOverlay() {
		return
	}
	written, err := savePrefs(prefsFromConfig(p.session.Config.TUI))
	p.session.SyncTUI(written, err == nil)
	if err != nil {
		p.app.PrefsError = err.Error()
		return
	}
	p.app.PrefsError = ""
}

func (p *optionsPanel) scopeTUI() config.TUI {
	if p.session != nil && p.session.Config != nil {
		return p.session.Config.TUI
	}
	return config.TUI{
		Compact: p.app.Compact, Theme: p.app.Theme, ThemeLight: p.app.AutoThemes.Light,
		ThemeDark: p.app.AutoThemes.Dark, Columns: p.app.Columns, MinColumnWidth: p.app.MinColumnWidth,
		Refresh: p.app.RefreshSecs, Single: p.app.Model.Single,
	}
}

func (p *optionsPanel) syncAppFromSession() {
	if p == nil || p.app == nil || p.session == nil || p.session.Config == nil {
		return
	}
	tui := p.session.Config.TUI
	p.loadedTUI, p.appliedTUI = tui, nil
	p.app.Theme, p.app.AutoThemes = tui.Theme, autoThemes{Light: tui.ThemeLight, Dark: tui.ThemeDark}
	p.app.Columns, p.app.MinColumnWidth, p.app.RefreshSecs = tui.Columns, tui.MinColumnWidth, tui.Refresh
	p.app.Model.Single, p.app.Compact = tui.Single, tui.Compact
}

func (p *optionsPanel) applyLanguage(language string) {
	base := p.languageBase
	if base == nil {
		base = &languageBaseline{session: p.session.CaptureLanguage(), bound: config.BoundConfigLanguage(), edits: map[string]languageEdit{}}
		p.languageBase = base
	}
	tab := config.TargetScope
	if p.session.EditingOverlay() {
		tab = config.TargetOverlay
	}
	base.seq++
	base.edits[tab] = languageEdit{language: language, seq: base.seq}
	p.session.SetLanguage(language)
	p.app.Context = tuiPageContext()
	p.session.RefreshCopy()
	p.dirty = true
}

func (p *optionsPanel) advanceLanguageBaseline() {
	base := p.languageBase
	if base == nil || p.session == nil {
		return
	}
	base.session = p.session.AdvanceLanguage(base.session)
	for tab, edit := range base.edits {
		if (tab == config.TargetOverlay && p.session.OverlayDirty) || (tab != config.TargetOverlay && p.session.ScopeDirty) {
			continue
		}
		if edit.seq > base.boundSeq {
			base.bound, base.boundSeq = edit.language, edit.seq
		}
		delete(base.edits, tab)
	}
	if len(base.edits) == 0 && base.session.Equal(p.session.CaptureLanguage()) {
		p.languageBase = nil
	}
}

func (p *optionsPanel) restoreLanguage() error {
	base := p.languageBase
	if base == nil || p.session == nil {
		return nil
	}
	if err := p.session.RestoreLanguage(base.session); err != nil {
		return err
	}
	p.languageBase = nil
	config.BindConfigLanguage(&config.Config{Language: base.bound})
	p.app.Context = tuiPageContext()
	p.session.RefreshCopy()
	return nil
}

func (p *optionsPanel) openRestoreConfirm() tea.Cmd {
	if p.current == "" {
		return nil
	}
	p.confirmKind, p.confirm = optionsConfirmRestore, &confirmDialog{phase: confirmReady}
	return nil
}

func (p *optionsPanel) updateConfirm(msg tea.Msg) tea.Cmd {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	switch p.confirm.handleKey(mapKey(key)) {
	case confirmAccept:
		return p.finishOptionsConfirm(true)
	case confirmCancel, confirmClose:
		return p.finishOptionsConfirm(false)
	}
	return nil
}

func (p *optionsPanel) finishOptionsConfirm(accepted bool) tea.Cmd {
	kind := p.confirmKind
	p.confirm, p.confirmKind = nil, 0
	switch kind {
	case optionsConfirmRestore:
		section := p.current
		if accepted && p.session != nil {
			if err := p.session.RestoreSection(section); err != nil {
				p.showReport(t("tui.load_failed"), nil, err.Error())
				return nil
			}
			p.syncAppFromSession()
			p.dirty = p.session.HasUnsaved()
		}
		if section == "" {
			return p.openRoot()
		}
		return p.openSection(section)
	case optionsConfirmHerdr:
		p.installHerdr = accepted
		return p.finishHerdrInstall()
	}
	return nil
}

func (p *optionsPanel) renderConfirm() (popupBox, string) {
	title, paragraphs := t("tui.restore_field_inherit"), []string{t("tui.restore_page_confirm")}
	if p.confirmKind == optionsConfirmHerdr {
		title, paragraphs = menu.HerdrInstallPrompt(), []string{menu.HerdrInstallCommand()}
	}
	yes, no := "["+t("tui.mouse_yes")+"]", "["+t("tui.mouse_no")+"]"
	box, out := p.app.renderConfirm(paragraphs, yes+"  "+no+"\n"+confirmHint(confirmReady), title, &p.confirm.bodyView)
	p.confirmHits = nil
	for row, line := range strings.Split(ansi.Strip(out), "\n") {
		for _, btn := range []struct {
			label  string
			accept bool
		}{{yes, true}, {no, false}} {
			if i := strings.Index(line, btn.label); i >= 0 {
				p.confirmHits = append(p.confirmHits, optionsConfirmHit{box.X + displayWidth(line[:i]), box.Y + row, displayWidth(btn.label), btn.accept})
			}
		}
	}
	return box, out
}

func (p *optionsPanel) clickConfirmation(x, y int) tea.Cmd {
	if p.confirm.phase != confirmReady {
		return nil
	}
	for _, hit := range p.confirmHits {
		if y == hit.y && x >= hit.x && x < hit.x+hit.width {
			return p.finishOptionsConfirm(hit.accept)
		}
	}
	return nil
}
