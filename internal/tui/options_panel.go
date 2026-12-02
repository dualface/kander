package tui

import (
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/menu"
)

// The sections of the options panel. The root form is a Select that opens the matching section form.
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
)

// reportView displays multi-line text such as doctor output and save results.
// The raw lines are kept until render time and wrapped to the popup width there, because that width depends on the terminal size.
type reportView struct {
	title string
	extra string
	lines []menu.ReportLine
	view  viewport.Model
	width int
	// grows marks a report that receives lines while it is shown; follow keeps it at its newest
	// lines while the reader stays at its end.
	grows, follow bool
}

// optionsPanel is the options popup opened with o.
// Huh owns the fields; Bubbles viewports scroll forms and reports independently of values.
type optionsPanel struct {
	app     *App
	session *menu.Session
	loadErr string
	loadSeq uint64
	// loadedTUI tracks accepted form values for the current edit target.
	// Rebuilding or switching the form must not manufacture an interface edit.
	loadedTUI config.TUI
	// appliedTUI is the last TUI actually pushed to the board; nil until the user edits a field.
	appliedTUI *config.TUI

	form            *huh.Form
	formGroup       *huh.Group
	formView        viewport.Model
	followFocus     bool
	menuOptions     []huh.Option[string]
	menuDescription string
	actionHits      []optionsActionHit
	confirmHits     []optionsConfirmHit
	formTheme       *huh.Theme
	formNatural     int
	formWidth       int
	// pendingMeasure asks for a second measure after Huh finishes Init; Note
	// titles can leave the first View() empty until that update lands.
	pendingMeasure bool
	section        string
	current        string
	// While confirming is true the form is the "confirm before closing" prompt rather than a settings section.
	confirming  bool
	closeChoice string
	// restoreConfirming is the "clear this page's project overrides" prompt.
	restoreConfirming  bool
	restoreChoice      string
	wantRestoreConfirm bool
	confirm            *confirmDialog
	confirmKind        int
	// A non-empty rebuildFocus means the current section must be rebuilt after this update, with focus landing back on that selector.
	// It records the selector's identifier rather than a line number: a rebuild may change the field count (different agents have
	// different numbers of model fields), so the line number has to be looked up again in the new form.
	rebuildFocus string
	// rebuildFallback is the focus position of a rebuild whose key the new form does not hold.
	rebuildFallback int
	// custom is the model or effort field being typed as a custom value; nil when none.
	custom *customModel
	// languageBase is the interface language restored when edits are cancelled; nil while nothing is unsaved.
	languageBase *languageBaseline
	bind         *formBinding
	report       *reportView
	// flowScale is "large" or "small" while the workflow report is open; empty otherwise.
	// While it is set, Tab still cycles Global/Project and ←→ cycles this scale.
	flowScale   string
	spinner     spinner.Model
	status      string
	doctorTools menu.TerminalTools
	doctorLines []menu.ReportLine
	// doctorFeed is the running environment check; nil when none runs.
	doctorFeed   *doctorFeed
	installHerdr bool
	dirty        bool
	initial      string
	// overlayNotice is the captured overlay path, used when scope chrome is unavailable.
	overlayNotice string
	tabHits       []tabHit
	tabLabelRow   int
	chromeLines   int
	headerX       int
	headerY       int
	// policyNotice is the last result of a project policy refresh or write.
	policyNotice string

	// The geometry and body lines of the most recent render, for mouse hit testing.
	box        popupBox
	bodyX      int
	bodyY      int
	bodyWidth  int
	bodyHeight int
	bodyLines  []string
}

func (a *App) openOptions() {
	a.openOptionsAt("")
}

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

// Init returns the command to run when the panel starts (the loading spinner or the form initialization).
func (p *optionsPanel) Init() tea.Cmd {
	if p.form != nil {
		return p.form.Init()
	}
	return p.spinner.Tick
}

// newOptionsSession builds the editable options session. Tests replace this to skip agent probing.
var newOptionsSession = menu.NewSession

func (p *optionsPanel) requestSession() {
	seq := p.loadSeq
	p.app.pendingWork = func() any {
		result := loadOptionsSession()
		result.seq = seq
		return result
	}
}

func loadOptionsSession() sessionResult {
	if _, err := config.Load(false); err != nil {
		return sessionResult{err: err}
	}
	existing, scopeRaw, err := config.LoadScopeRaw(true)
	if err != nil {
		return sessionResult{err: err}
	}
	overlayPath, overlayRaw, err := config.ReadOverlay("")
	if err != nil {
		return sessionResult{err: err}
	}
	if overlayRaw != nil {
		if err := config.ValidateOverlayMerge(scopeRaw, overlayRaw); err != nil {
			return sessionResult{err: err}
		}
	}
	language := ""
	if existing.WelcomeComplete {
		language = overlayLanguage(overlayRaw)
		if language == "" {
			language = config.ExplicitConfigLanguage(scopeRaw)
		}
	}
	session, sessionErr := newOptionsSession(existing, true)
	if sessionErr != nil {
		return sessionResult{err: sessionErr}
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

func overlayLanguage(overlay map[string]any) string {
	if overlay == nil {
		return ""
	}
	lang, _ := overlay["language"].(string)
	if containsString(config.Languages, lang) {
		return lang
	}
	return ""
}

type sessionResult struct {
	seq         uint64
	session     *menu.Session
	overlayPath string
	language    string
	err         error
}

type doctorResult struct {
	healthy bool
	before  *config.Config
	after   *config.Config
}

// applyWork consumes the result of a background task; the Bubble Tea shell calls it on a workMsg.
func (a *App) applyWork(payload any) tea.Cmd {
	switch result := payload.(type) {
	case boardEventResult:
		a.applyBoardEvents(result)
		return nil
	case policyResult:
		return a.applyPolicyResult(result)
	case boardReadResult:
		a.applyBoardRead(result)
		return nil
	case detailReadResult:
		a.applyDetailRead(result)
		return nil
	case agentStatusResult:
		a.applyAgentStatus(result)
		return nil
	case taskActionsLoaded:
		a.applyTaskActionsLoaded(result)
		return nil
	case taskActionResult:
		a.applyTaskActionResult(result)
		return nil
	case chatPreviewResult:
		a.applyChatPreview(result)
		return nil
	case chatStartResult:
		a.applyChatStart(result)
		return nil
	case confirmWork:
		a.applyConfirmWork(result)
		return nil
	}
	if result, ok := payload.(focusResult); ok {
		a.focusRunning = false
		a.showFocusNotice(result.message)
		return nil
	}
	if result, ok := payload.(issuesListResult); ok {
		a.applyIssuesList(result)
		return nil
	}
	if result, ok := payload.(issuesDetailResult); ok {
		a.applyIssuesDetail(result)
		return nil
	}
	if result, ok := payload.(issuesImportResult); ok {
		a.applyIssuesImport(result)
		return nil
	}
	if result, ok := payload.(issuesIndexResult); ok {
		a.applyIssuesIndex(result)
		return nil
	}
	panel := a.Options
	if panel == nil {
		return nil
	}
	switch result := payload.(type) {
	case sessionResult:
		if result.seq != panel.loadSeq {
			return nil
		}
		if result.err != nil {
			panel.loadErr = result.err.Error()
			a.Session = nil
			panel.session = nil
			panel.overlayNotice = ""
			return nil
		}
		a.Session = result.session
		panel.session = result.session
		// The policy this process knows now, not when the load started: a refresh that
		// finished while the session loaded found no session to update.
		a.attachKnownPolicy(panel.session)
		// Prefer the Project tab when the overlay customizes the project; an invalid
		// overlay merge stays on Global so Options can still open.
		_ = panel.session.PreferProjectTabIfPresent()
		panel.loadedTUI = result.session.Config.TUI
		panel.appliedTUI = nil
		if result.language != "" {
			config.BindConfigLanguage(&config.Config{Language: result.language})
		} else {
			config.BindConfigLanguage(nil)
		}
		a.Context = tuiPageContext()
		panel.session.RefreshCopy()
		if result.overlayPath != "" {
			panel.overlayNotice = t("tui.overlay_file", result.overlayPath)
		} else {
			panel.overlayNotice = ""
		}
		if panel.initial != "" {
			section := panel.initial
			panel.initial = ""
			return panel.dispatch(section)
		}
		return panel.openRoot()
	case terminalToolsResult:
		return panel.beginDoctor(result.tools)
	case doctorLines:
		return panel.receiveDoctorLines(result)
	}
	return nil
}

// close leaves the panel without saving, so unsaved interface language edits are cancelled first.
func (p *optionsPanel) close() {
	if err := p.restoreLanguage(); err != nil {
		p.showReport(t("tui.load_failed"), nil, err.Error())
		return
	}
	p.app.Options = nil
}

func (p *optionsPanel) markDirty() {
	p.dirty = true
}

// showReport displays one report through a viewport, on top of the form.
func (p *optionsPanel) showReport(title string, lines []menu.ReportLine, extra string) {
	p.report = &reportView{title: title, extra: extra, lines: lines, view: viewport.New(1, 1)}
}

// spaceSaveReport splits the agent wiring results and the closing notes into readable paragraphs.
func spaceSaveReport(lines []menu.ReportLine) []menu.ReportLine {
	out := make([]menu.ReportLine, 0, len(lines)+2)
	for index, line := range lines {
		if index > 0 && (line.Level == menu.LevelOK || line.Level == menu.LevelWarning ||
			(line.Level == menu.LevelNote && lines[index-1].Level != menu.LevelNote)) {
			out = append(out, menu.ReportLine{})
		}
		out = append(out, line)
	}
	return out
}

// build wraps and colors the lines at the given width and returns the actual line count.
func (r *reportView) build(palette palette, width int) int {
	var body []string
	if r.extra != "" {
		for _, text := range wrapText(r.extra, width) {
			body = append(body, styleFor("popup-ok", palette).Render(text))
		}
		if len(r.lines) > 0 {
			body = append(body, "")
		}
	}
	for _, line := range r.lines {
		style := styleFor(reportTag(line.Level), palette)
		for _, raw := range strings.Split(line.Text, "\n") {
			for _, text := range wrapText(raw, width) {
				body = append(body, style.Render(text))
			}
		}
	}
	if len(body) == 0 {
		body = append(body, styleFor("popup-dim", palette).Render(t("tui.no_output")))
	}
	r.view.SetContent(strings.Join(body, "\n"))
	r.width = width
	return len(body)
}

func reportTag(level string) string {
	switch level {
	case menu.LevelWarning:
		return "popup-warn"
	case menu.LevelOK:
		return "popup-ok"
	case menu.LevelNote:
		return "popup-title"
	}
	return "popup"
}

// Update is the input entry point of the panel: the shared confirmation first,
// then the report, then the current Huh form.
func (p *optionsPanel) Update(msg tea.Msg) tea.Cmd {
	if p.confirm != nil {
		return p.updateConfirm(msg)
	}
	if tick, ok := msg.(spinner.TickMsg); ok {
		if p.form != nil || p.loadErr != "" {
			return nil
		}
		var cmd tea.Cmd
		p.spinner, cmd = p.spinner.Update(tick)
		return cmd
	}
	if p.report != nil {
		return p.updateReport(msg)
	}
	if event, ok := msg.(tea.KeyMsg); ok && p.form != nil {
		key := mapKey(event)
		if p.canCycleTabs() {
			switch key {
			case "tab":
				return p.cycleTab(1)
			case "shift-tab":
				return p.cycleTab(-1)
			}
		}
		if !p.acceptsText() {
			switch key {
			case "q", "Q", "o", "O":
				// Consistent with the rest of the board: q closes, and pressing o again closes too.
				return p.requestClose()
			}
		}
	}
	if p.form == nil {
		if key, ok := msg.(tea.KeyMsg); ok {
			switch mapKey(key) {
			case "esc", "q", "Q":
				p.close()
			}
		}
		return nil
	}
	return p.updateForm(msg)
}

func (p *optionsPanel) updateReport(msg tea.Msg) tea.Cmd {
	if key, ok := msg.(tea.KeyMsg); ok {
		switch mapKey(key) {
		case "tab":
			if p.viewingFlow() {
				return p.cycleTab(1)
			}
		case "shift-tab":
			if p.viewingFlow() {
				return p.cycleTab(-1)
			}
		case "left":
			if p.viewingFlow() {
				p.cycleFlowScale(-1)
				return nil
			}
		case "right":
			if p.viewingFlow() {
				p.cycleFlowScale(1)
				return nil
			}
		case "esc", "q", "Q", "enter", "backspace":
			if p.doctorFeed != nil {
				// The environment check report stays until doctor ended.
				return nil
			}
			p.report = nil
			p.flowScale = ""
			if p.form == nil && p.session != nil {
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

// keepFollowing follows a growing report while the reader is at its end: scrolling up stops
// it, scrolling back to the end resumes it.
func (r *reportView) keepFollowing() {
	if r.grows {
		r.follow = r.view.AtBottom()
	}
}

// acceptsText reports whether the current section contains a text input;
// while it does, q and o must reach the input verbatim and the panel is closed with Esc instead.
func (p *optionsPanel) acceptsText() bool {
	return p.current == sectionExecution || p.current == sectionReview
}

// rebuildAt requests a rebuild of the current section after this update, with focus landing back on the selector named by key.
// When the execution agent or the reviewer changes, the model fields on the same screen belong to a different object and must be rebuilt.
func (p *optionsPanel) rebuildAt(key string) {
	p.rebuildFocus = key
	p.rebuildFallback = 0
}

// rebuildSection rebuilds the current section and moves focus back to the original field.
// The focus move is left to Bubble Tea to run asynchronously; the form commands must not run synchronously here,
// because the blink chain of a text input contains a tea.Tick that would block for over half a second.
func (p *optionsPanel) rebuildSection() tea.Cmd {
	key := p.rebuildFocus
	p.rebuildFocus = ""
	section := p.current
	if section == "" {
		return nil
	}
	var inputs map[string]modelInput
	if p.bind != nil {
		inputs = p.bind.modelInputs
	}
	cmd := p.openSectionWithInputs(section, inputs)
	// openSection rebuilt bind, so only now is it known which position that selector holds in the new form.
	index := p.rebuildFallback
	if p.bind != nil {
		if position, ok := p.bind.fieldIndex[key]; ok {
			index = position
		}
	}
	return tea.Batch(cmd, repeatCmd(index, huh.NextField))
}

// resizeForm rebuilds fields at the new width and restores keyboard focus.
func (p *optionsPanel) resizeForm() tea.Cmd {
	if p.form == nil || p.report != nil {
		return nil
	}
	if p.confirming {
		return p.openCloseConfirm()
	}
	if p.current == "" {
		return p.openRoot()
	}
	index := 0
	if p.bind != nil {
		focused := p.form.GetFocusedField()
		for _, field := range p.bind.formFields {
			if field.Skip() {
				continue
			}
			if field == focused {
				break
			}
			index++
		}
	}
	section := p.current
	cmd := p.openSection(section)
	return tea.Batch(cmd, repeatCmd(index, huh.NextField))
}

// requestClose closes the panel; unsaved changes make the user choose first.
func (p *optionsPanel) requestClose() tea.Cmd {
	if p.confirming {
		return nil
	}
	if !p.dirty {
		p.close()
		return nil
	}
	p.report = nil
	p.flowScale = ""
	return p.openCloseConfirm()
}

func (p *optionsPanel) updateForm(msg tea.Msg) tea.Cmd {
	if _, ok := msg.(tea.KeyMsg); ok {
		p.followFocus = true
	}
	before := p.form.GetFocusedField()
	// Inside the panel Enter always means "submit the current form", no matter which field the cursor is on;
	// Huh treats Enter as "move to the next field" by default, so it is intercepted here first.
	if event, ok := msg.(tea.KeyMsg); ok && mapKey(event) == "esc" && p.customFocused() {
		return p.cancelCustom()
	}
	if event, ok := msg.(tea.KeyMsg); ok && mapKey(event) == "enter" {
		p.commitCustom()
		if p.bind != nil {
			p.bind.apply(p)
		}
		if p.wantRestoreConfirm {
			p.wantRestoreConfirm = false
			return p.openRestoreConfirm()
		}
		if p.confirming {
			return p.finishCloseConfirm()
		}
		return p.finishSection()
	}
	model, cmd := p.form.Update(msg)
	if form, ok := model.(*huh.Form); ok {
		p.form = form
	}
	if p.form.GetFocusedField() != before {
		p.followFocus = true
	}
	if p.pendingMeasure {
		p.pendingMeasure = false
		p.measureForm()
	}
	// Bound values are written back as the cursor moves, which is what lets UI preferences such as the theme preview while being selected.
	if p.bind != nil {
		p.bind.apply(p)
	}
	p.settleCustom()
	if p.wantRestoreConfirm {
		p.wantRestoreConfirm = false
		return tea.Batch(cmd, p.openRestoreConfirm())
	}
	if p.rebuildFocus != "" {
		// Drop cmds from the old form: a pending NextField applied to the rebuilt form
		// would stack with focus restore and walk past the last field, completing the page.
		return p.rebuildSection()
	}
	switch p.form.State {
	case huh.StateCompleted:
		if p.confirming {
			return p.finishCloseConfirm()
		}
		// Settings pages submit only through the Enter interceptor above. Huh also
		// completes when NextField moves past the last field (Down into a trailing
		// skipped note, focus-restore overshoot, etc.); keep the user on this page.
		if p.current == "" {
			return tea.Batch(cmd, p.openRoot())
		}
		return tea.Batch(cmd, p.openSection(p.current))
	case huh.StateAborted:
		if p.confirming {
			p.confirming = false
			return p.openRoot()
		}
		return p.abortSection()
	}
	return cmd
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

// finishSection runs the side effects and returns to the root menu once a section form is confirmed.
// Ordinary values were already written back in apply; interface / task execution / review / workflow reach disk on submit,
// so there is no need to return to the root menu and pick "save and apply".
func (p *optionsPanel) finishSection() tea.Cmd {
	if p.current == "" {
		return p.dispatch(p.section)
	}
	if p.bind != nil {
		p.bind.commitSideEffects(p)
	}
	if p.savesOnSubmit() {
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

func (p *optionsPanel) savesOnSubmit() bool {
	return p.current == sectionInterface || p.current == sectionExecution || p.current == sectionReview || p.current == sectionReviewStages || p.current == sectionWorkflow
}

// persistNow writes the current session to the config file, UI preferences included.
func (p *optionsPanel) persistNow() error {
	p.queuePolicySave()
	if p.session != nil && p.session.EditingOverlay() {
		if _, err := p.session.Save(); err != nil {
			return err
		}
		p.dirty = p.session.HasUnsaved()
		return nil
	}
	p.persistUI()
	if p.session == nil {
		return nil
	}
	p.session.Config.WelcomeComplete = true
	if _, err := p.session.Save(); err != nil {
		return err
	}
	p.dirty = p.session.HasUnsaved()
	return nil
}

// abortSection handles Esc: a section returns to the root menu, the root menu closes the panel.
// Changed values are kept (apply wrote them back long ago); only side effects that need confirmation are skipped.
// The interface language is the exception: leaving the interface page with Esc cancels its unsaved change.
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

// leaveSection is the outside-click form of Back. Unlike Esc it keeps an interface
// language edit pending, so every mouse edit reaches the unsaved-close confirmation.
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
		p.app.pendingWork = func() any {
			return terminalToolsResult{tools: menu.CheckTerminalTools()}
		}
		p.form = nil
		return nil
	case "":
		return p.openRoot()
	}
	return p.openSection(section)
}

func (p *optionsPanel) save() {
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
	path, err := p.session.SaveAllDirty()
	p.advanceLanguageBaseline()
	if err != nil {
		p.showReport(t("tui.save_failed"), finishLines, err.Error())
		return
	}
	p.dirty = p.session.HasUnsaved()
	p.app.Context = tuiPageContext()
	p.showReport(
		t("tui.configuration_saved"),
		finishLines,
		t("tui.configuration_saved_2")+path,
	)
	p.form = nil
}

func (p *optionsPanel) persistUI() {
	if p.session == nil || p.session.EditingOverlay() {
		return
	}
	// Write the session's scope TUI, not the merged App display values.
	written, err := savePrefs(prefsFromConfig(p.session.Config.TUI))
	// When the write fails, only the edited value in the session is updated and the baseline is not advanced.
	p.session.SyncTUI(written, err == nil)
	if err != nil {
		p.app.PrefsError = err.Error()
		return
	}
	p.app.PrefsError = ""
}
