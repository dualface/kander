package tui

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/focus"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/liveness"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/remote"
)

type copyFn func(string) (bool, string)
type persistFn func(int) (config.TUI, error)

type mouseSel struct {
	Kind         string
	TaskID       string
	Line, Col    int
	ContentWidth int
}

type boardHit struct {
	Kind     string
	State    string
	Index    int
	Delta    int
	CardLine int
}

type App struct {
	boardEvents        boardEventWatch
	policy             policyWatch
	TaskActions        *taskActions
	LoadTaskActions    func(string) (taskActionSource, error)
	actionSequence     uint64
	Width, Height      int
	Model              *BoardModel
	RefreshSecs        int
	Theme              string
	AutoThemes         autoThemes
	Compact            bool
	Columns            int
	MinColumnWidth     int
	Context            pageContext
	GetBoard           func() (BoardPayload, error)
	GetTask            func(string) (Task, error)
	GetBoardCtx        func(context.Context) (BoardPayload, error)
	GetTaskCtx         func(context.Context, string) (Task, error)
	GetOverviewCtx     func(context.Context) (OverviewSnapshot, error)
	ReadOverviewPrefs  func() ([]byte, bool, error)
	WriteOverviewPrefs func([]byte) error
	OpenProjectSession func(ctx context.Context, root, expectedProjectID, expectedServerURL string) (*remote.Session, []string, error)
	ChangeWorkDir      func(string) error
	CopyFn             copyFn
	FocusWindow        focusFn
	PrepareStart       func(string) (startRequest, error)
	StartTask          func(startRequest) (launch.StartResult, error)
	StartConfirmation  *startDialog
	startSequence      uint64
	startNotice        *startNotice
	focusRunning       bool
	PersistColumns     persistFn
	Now                func() time.Time

	PrepareTriage func() (launch.TriagePreview, error)
	ResultIssue   func(ctx context.Context, repository issue.Repository, number int, options issue.TriageOptions) (issue.TriageOutcome, error)
	RefineIssue   func(ctx context.Context, repository issue.Repository, number int, options issue.TriageOptions) (issue.TriageOutcome, error)
	TriageIssue   func(ctx context.Context, repository issue.Repository, number int, options issue.TriageOptions) (issue.TriageOutcome, error)

	PrepareChat func() (launch.ChatPreview, error)
	StartChat   func(message string) (launch.ChatResult, error)

	ObserveAgents func(context.Context, []liveness.AgentStatusInput) []liveness.Report
	agents        agentStatusTracker
	boardRoot     string
	projectName   string
	remoteSession *remote.Session

	Chat      *chatBox
	chatSeq   uint64
	chatDraft string

	Takeover    *takeoverState
	takeoverSeq uint64

	ImportPrompt        *importPromptDialog
	importPromptSeq     uint64
	importInspectSeq    uint64
	importInspectQueued bool
	importInspectDir    string
	importInspectCancel context.CancelFunc
	importRunCancel     context.CancelFunc
	importFeed          *importFeed
	importExitMessage   string
	importLaunchWizard  bool

	CheckUpgrade       func(context.Context) (*install.UpgradeReminder, error)
	UpgradeReminder    *install.UpgradeReminder
	UpgradeDialog      *upgradeDialog
	upgradeCheckQueued bool
	upgradeCheckSeq    uint64
	upgradeCheckCancel context.CancelFunc

	CheckRulesStatus      func(context.Context) (api.RulesStatus, error)
	ReadRulesStatusSeen   func() string
	WriteRulesStatusSeen  func(string) error
	RulesStatus           *rulesStatusSummary
	RulesStatusDialog     *rulesStatusDialog
	rulesStatusQueued     bool
	rulesStatusSeq        uint64
	rulesStatusCancel     context.CancelFunc
	rulesStatusLastCheck  time.Time
	rulesStatusSeenDigest string
	rulesStatusSeenLoaded bool

	WhatsNew           *whatsNewDialog
	whatsNewAutoArmed  bool
	whatsNewAutoDone   bool
	whatsNewSuppressed bool
	ReadHostRecord     func() (remote.HostRecord, error)
	DismissWhatsNew    func(string) error

	Searching           bool
	Detail              *Task
	DetailScroll        int
	DetailSearching     bool
	DetailQuery         string
	DetailMatchIndex    int
	DetailPendingG      bool
	DetailCount         int
	DetailCountOn       bool
	DetailOp            string
	DetailFindWait      string
	DetailObjWait       string
	DetailLastFind      string
	DetailLastChar      rune
	DetailSelectMode    string
	DetailAnchor        *[2]int
	DetailCursor        [2]int
	detailCursorRestore bool
	MouseSelecting      bool
	MouseAnchor         *mouseSel
	MouseCursor         *mouseSel
	CopyNotice          string
	CopyNoticeUntil     time.Time
	SuppressClick       bool
	LastRefresh         time.Time
	Running             bool
	PrefsError          string
	Glyphs              map[string]string
	CursorX, CursorY    int
	ShowCursor          bool
	mouse               mouseTracker

	Options *optionsPanel

	Session *menu.Session

	Help       bool
	helpView   viewport.Model
	helpBox    popupBox
	statusHits []statusActionHit

	welcomeDismissed bool

	Issues *issuesState

	IssueProvider func() issue.IssueProvider

	ImportIssue func(ctx context.Context, repository issue.Repository, number int, options issue.ImportOptions) (issue.ImportResult, error)

	ImportIndex func() (issue.Index, error)

	LoadIssueCache func(repository issue.Repository, number int) (issue.IssueSnapshot, bool)

	SaveIssueCache func(snapshot issue.IssueSnapshot) error

	OpenBrowser     func(string) error
	issuesRepo      *issue.Repository
	issuesListSeq   uint64
	issuesDetailSeq uint64
	issuesImportSeq uint64

	issuesImporting bool
	issuesIndexSeq  uint64

	pendingShell func()
	pendingWork  func() any
	workInFlight int

	pendingCmd        tea.Cmd
	pendingGitWarning string

	boardReadSeq      uint64
	boardInFlightSeq  uint64
	boardReadQueued   bool
	boardReadCancel   context.CancelFunc
	detailReadSeq     uint64
	detailInFlightSeq uint64
	detailQueuedID    string
	detailReadCancel  context.CancelFunc

	Overview             *overviewState
	overviewPrefs        overviewPrefs
	overviewPrefsDirty   bool
	overviewInstance     uint64
	overviewReadSeq      uint64
	overviewInFlightSeq  uint64
	overviewInFlightInst uint64
	overviewReadQueued   bool
	overviewReadCancel   context.CancelFunc
	overviewSwitchSeq    uint64
	overviewSwitchCancel context.CancelFunc

	optionsLoadSeq uint64

	detailView  viewport.Model
	detailCache detailRender

	probe         *backgroundProbe
	resolvedTheme string

	lastInputAt        time.Time
	autoRestart        *autoRestartController
	pendingRestartExec *restartExecPlan
}

func (a *App) Update(msg tea.Msg) tea.Cmd {
	a.noteUserInput(msg)
	if event, ok := msg.(tea.KeyMsg); ok && mapKey(event) == "ctrl-c" && !a.confirmCapturesKeys() && (a.TaskActions == nil || !a.TaskActions.running) && (a.Chat == nil || a.Chat.phase != chatRunning) {
		a.requestQuit()
		return nil
	}
	if a.ImportPrompt != nil {
		switch event := msg.(type) {
		case tea.KeyMsg:
			a.HandleKey(mapKey(event))
		case tea.MouseMsg:
			a.HandleMouse(event.X, event.Y, a.mouse.mapButtons(event.X, event.Y, neutralButtons(event), time.Now()))
		}
		return nil
	}
	if a.TaskActions != nil {
		cmd := a.updateTaskActions(msg)
		a.maybeOpenWhatsNew()
		return cmd
	}
	if a.Chat != nil {
		cmd := a.updateChat(msg)
		a.maybeOpenWhatsNew()
		return cmd
	}
	if a.Options != nil {
		var cmd tea.Cmd
		if event, ok := msg.(tea.MouseMsg); ok {
			cmd = a.Options.HandleMouse(event.X, event.Y, a.mouse.mapButtons(event.X, event.Y, neutralButtons(event), time.Now()))
		} else {
			cmd = a.Options.Update(msg)
		}
		a.maybeOpenWhatsNew()
		return cmd
	}
	switch event := msg.(type) {
	case tea.KeyMsg:
		a.HandleKey(mapKey(event))
		if a.Options != nil {
			return a.Options.Init()
		}
	case tea.MouseMsg:
		a.HandleMouse(event.X, event.Y, a.mouse.mapButtons(event.X, event.Y, neutralButtons(event), time.Now()))
		if a.Options != nil {
			return a.Options.Init()
		}
	}
	return nil
}

func (a *App) View() string {
	var base string
	switch {
	case a.Overview != nil && a.Options == nil:
		a.ShowCursor = false
		base = a.renderOverviewView()
	case a.Detail != nil && a.Options == nil:
		a.ShowCursor = a.DetailSearching
		base = a.renderDetailView()
	default:
		a.ShowCursor = a.Searching
		base = a.renderBoardView()
	}
	if a.Issues != nil {
		a.ShowCursor = a.Issues.editing != ""
	}
	if a.Takeover != nil {
		a.ShowCursor = false
	}
	h, w := a.size()
	p := themePalette(a.themeName())
	switch {
	case a.ImportPrompt != nil:
		a.ShowCursor = false
		box, popup := a.renderImportPrompt()
		base = overlay(base, popup, box.X, box.Y, p)
	case a.WhatsNew != nil:
		a.ShowCursor = false
		box, popup := a.renderWhatsNew()
		base = overlay(base, popup, box.X, box.Y, p)
	case a.TaskActions != nil:
		a.ShowCursor = false
		box, popup := a.renderTaskActions()
		base = overlay(base, popup, box.X, box.Y, p)
	case a.Chat != nil:
		a.ShowCursor = false
		box, popup := a.renderChat()
		base = overlay(base, popup, box.X, box.Y, p)
	case a.Options != nil:
		box, popup := a.Options.view()
		base = overlay(base, popup, box.X, box.Y, p)
		if a.Options.confirm != nil {
			a.ShowCursor = false
			cbox, cpopup := a.Options.renderConfirm()
			base = overlay(base, cpopup, cbox.X, cbox.Y, p)
		}
	case a.StartConfirmation != nil:
		box, popup := a.renderStartConfirmation()
		base = overlay(base, popup, box.X, box.Y, p)
	case a.Takeover != nil:
		if a.Issues != nil {
			issuesBox, issuesPopup := a.renderIssues()
			base = overlay(base, issuesPopup, issuesBox.X, issuesBox.Y, p)
		}
		box, popup := a.renderTakeover()
		base = overlay(base, popup, box.X, box.Y, p)
		if a.Help {
			helpBox, helpPopup := a.renderHelp()
			base = overlay(base, helpPopup, helpBox.X, helpBox.Y, p)
		}
	case a.Issues != nil:
		box, popup := a.renderIssues()
		base = overlay(base, popup, box.X, box.Y, p)
		if a.Help {
			helpBox, helpPopup := a.renderHelp()
			base = overlay(base, helpPopup, helpBox.X, helpBox.Y, p)
		}
	case a.UpgradeDialog != nil:
		a.ShowCursor = false
		box, popup := a.renderUpgradeDialog()
		base = overlay(base, popup, box.X, box.Y, p)
	case a.RulesStatusDialog != nil:
		a.ShowCursor = false
		box, popup := a.renderRulesStatusDialog()
		base = overlay(base, popup, box.X, box.Y, p)
	case a.Help:
		box, popup := a.renderHelp()
		base = overlay(base, popup, box.X, box.Y, p)
	case a.shouldShowWelcome():
		box, popup := a.renderWelcome()
		base = overlay(base, popup, box.X, box.Y, p)
	}
	if a.ImportPrompt == nil && a.WhatsNew == nil && a.TaskActions == nil && a.Chat == nil && a.Options == nil && a.Overview == nil && a.UpgradeDialog == nil && a.RulesStatusDialog == nil && !a.Help && a.StartConfirmation == nil && !a.shouldShowWelcome() && a.startNoticeOverflows(w) {
		box, popup := a.renderStartPopup([]string{a.startNotice.full})
		base = overlay(base, popup, box.X, box.Y, p)
	}
	return paintScreen(base, w, h, p)
}

func newApp(single bool, refresh int, ctx pageContext, getBoard func() (BoardPayload, error), getTask func(string) (Task, error), theme string, columns int, persist persistFn, copy copyFn) *App {
	if copy == nil {
		copy = copyToClipboard
	}
	if persist == nil {
		persist = saveColumns
	}
	return &App{
		Model:          newBoardModel(single),
		RefreshSecs:    refresh,
		Theme:          theme,
		AutoThemes:     defaultAutoThemes(),
		Columns:        clampColumns(columns),
		MinColumnWidth: minColumnWidth,
		Context:        ctx,
		GetBoard:       getBoard,
		GetTask:        getTask,
		CopyFn:         copy,
		FocusWindow:    focus.Window,
		StartTask:      runTaskStart,
		PersistColumns: persist,
		Now:            time.Now,
		Running:        true,
		Glyphs:         map[string]string{"vbar": "│", "bar": "▎", "hbar": "─", "dot": "·", "left": "‹", "right": "›"},
		LastRefresh:    time.Now(),
		detailView:     newDetailViewport(),
		resolvedTheme:  resolveTheme(theme),
	}
}

func (a *App) size() (h, w int) {
	if a.Height < 1 {
		a.Height = 24
	}
	if a.Width < 1 {
		a.Width = 80
	}
	return a.Height, a.Width
}

func (a *App) resetDetailSearch() {
	a.DetailSearching, a.DetailQuery, a.DetailMatchIndex, a.ShowCursor = false, "", 0, false
	a.resetDetailPending()
	a.resetDetailSelection()
}

func (a *App) resetDetailSelection() { a.DetailSelectMode, a.DetailAnchor = "", nil }
func (a *App) resetMouseSelection() {
	a.MouseSelecting, a.MouseAnchor, a.MouseCursor, a.SuppressClick = false, nil, nil, false
}
func (a *App) mouseSelectionMoved() bool {
	return a.MouseAnchor != nil && a.MouseCursor != nil && *a.MouseAnchor != *a.MouseCursor
}

func (a *App) notifyCopy(text string, success bool, err string) {
	if success {
		preview := clipText(strings.ReplaceAll(text, "\n", " "), 40)
		a.CopyNotice = a.Context.Copied + ": " + preview
	} else {
		if err == "" {
			err = a.Context.ClipboardNA
		}
		a.CopyNotice = a.Context.CopyFailed + ": " + err
	}
	a.CopyNoticeUntil = a.Now().Add(time.Duration(copyNoticeSeconds * float64(time.Second)))
}

func (a *App) copyText(text string) bool {
	ok, err := a.CopyFn(text)
	a.notifyCopy(text, ok, err)
	return ok
}

func (a *App) copySelectedTaskID() {
	selected := a.Model.SelectedTask()
	if selected == nil || selected.TaskID == "" {
		return
	}
	a.copyText(selected.TaskID)
}

func (c pageContext) assessmentLabel(task Task) string {
	if !board.ValidDifficulty(task.Difficulty) || !board.ValidRisk(task.Risk) || !board.ValidScale(task.Scale) {
		return c.sizeLabel(task.Kind)
	}

	title := func(value string) string { return strings.ToUpper(value[:1]) + value[1:] }
	return t("tui.assessment", title(task.Difficulty), title(task.Risk), task.Scale)
}

func shortTypeLabel(value string) string {
	switch value {
	case "Feature":
		return "Fe"
	case "Bug":
		return "Bu"
	case "Chore":
		return "Ch"
	case "Research":
		return "Re"
	default:
		return value
	}
}

func shortDifficultyLabel(value string) string {
	switch value {
	case "routine":
		return "Ro"
	case "standard":
		return "St"
	case "hard":
		return "Ha"
	case "frontier":
		return "Fr"
	default:
		return ""
	}
}

func shortRiskLabel(value string) string {
	switch value {
	case "low":
		return "Lo"
	case "medium":
		return "Me"
	case "high":
		return "Hi"
	case "critical":
		return "Cr"
	default:
		return ""
	}
}

func (c pageContext) shortAssessmentLabel(task Task) string {
	if !board.ValidDifficulty(task.Difficulty) || !board.ValidRisk(task.Risk) || !board.ValidScale(task.Scale) {
		return c.sizeLabel(task.Kind)
	}
	return shortDifficultyLabel(task.Difficulty) + "/" + shortRiskLabel(task.Risk) + "/" + task.Scale
}

func joinDot(dot string, parts ...string) string {
	var out []string
	for _, part := range parts {
		if part != "" {
			out = append(out, part)
		}
	}
	return strings.Join(out, dot)
}

func (a *App) cardMetaLine(task Task, width int) string {
	label := a.Context.shortAssessmentLabel(task)
	suffix := label
	if prefix := shortTypeLabel(task.Type); prefix != "" {
		suffix = prefix + "/" + label
	}
	dot := " " + a.Glyphs["dot"] + " "
	stamp := compactTime(orDash(task.Time))
	owner := a.executionLabel(task)
	full := joinDot(dot, stamp, owner, suffix)
	if displayWidth(full) <= width {
		return full
	}
	noType := joinDot(dot, stamp, owner, label)
	if displayWidth(noType) <= width {
		return noType
	}
	if owner == "" {
		return label
	}
	noTime := label + dot + owner
	if displayWidth(noTime) <= width || width >= displayWidth(label+dot)+4 {
		return noTime
	}
	return label
}

func orDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}

func cardHasStatusLine(task Task) bool {
	f := task.Flow
	if f == nil {
		return false
	}
	if f.Role != board.HandoffRoleStandalone {
		return true
	}
	if f.Reason != "" {
		return true
	}
	return f.Start != nil && f.Start.State != board.ScheduleConfirmed
}

func cardFlowStatusText(f *board.TaskFlow) string {
	status := f.Status
	if status == "" {
		status = t("handoff.not_authorized")
	}
	if f.Start != nil {
		status += " · " + f.Start.State
	}
	if f.Finish != "" {
		status = f.Outcome + " · " + f.Finish
	}
	if f.Reason != "" {
		status = "! " + f.Reason + " · " + status
	}
	if f.Next != "" {
		status += " → " + f.Next
	} else if f.Previous != "" {
		status += " ← " + f.Previous
	}
	return sanitizeOverviewText(status)
}

func (a *App) boardCardLines(task Task, contentWidth int) []string {
	title := task.Title
	if title == "" {
		title = task.TaskID
	}
	lines := []string{
		clipText(a.agentMarkText(task)+title, contentWidth),
		clipText(task.TaskID, contentWidth),
		clipText(a.cardMetaLine(task, contentWidth), contentWidth),
	}
	if cardHasStatusLine(task) {
		lines = append(lines, clipText(cardFlowStatusText(task.Flow), contentWidth))
	}
	return lines
}

func (a *App) detailBodyHeight() int {
	h, _ := a.size()
	return max(1, h-detailBodyTop-2)
}

func (a *App) detailMatches(lines []string) []int {
	if lines == nil {
		lines = a.detailLines()
	}
	return lineMatchIndexes(lines, a.DetailQuery)
}

func (a *App) clampDetailCursor() {
	a.DetailCursor = clampDetailPos(a.detailLines(), posFrom(a.DetailCursor)).coords()
}

func (a *App) scrollDetailBy(delta int) {
	lines, body := a.detailLines(), a.detailBodyHeight()
	a.DetailScroll = min(max(a.DetailScroll+delta, 0), max(0, len(lines)-body))
	line := min(max(a.DetailCursor[0], a.DetailScroll), a.DetailScroll+body-1)
	col := a.DetailCursor[1]
	if len(lines) > 0 {
		line = min(max(line, 0), len(lines)-1)
		col = min(col, runeCount(lines[line]))
	} else {
		line = max(0, line)
	}
	a.DetailCursor = [2]int{line, col}
}

func (a *App) ensureDetailCursorVisible(lines []string) {
	body, line := a.detailBodyHeight(), a.DetailCursor[0]
	if line < a.DetailScroll {
		a.DetailScroll = line
	} else if line >= a.DetailScroll+body {
		a.DetailScroll = line - body + 1
	}
	a.DetailScroll = min(max(a.DetailScroll, 0), max(0, len(lines)-body))
}

func (a *App) jumpDetailMatch(direction int) {
	matches := a.detailMatches(nil)
	if len(matches) == 0 {
		return
	}
	a.DetailMatchIndex = ((a.DetailMatchIndex+direction)%len(matches) + len(matches)) % len(matches)
	a.DetailCursor = [2]int{matches[a.DetailMatchIndex], 0}
	a.ensureDetailCursorVisible(a.detailLines())
}

func (a *App) applyDetailSearch() {
	a.DetailSearching, a.ShowCursor = false, false
	if matches := a.detailMatches(nil); len(matches) > 0 {
		a.DetailMatchIndex, a.DetailCursor = 0, [2]int{matches[0], 0}
		a.ensureDetailCursorVisible(a.detailLines())
	}
}

func (a *App) page(direction int) { a.pageFocus(direction) }

func (a *App) visibleColumnLayout() []boardLayout {
	_, width := a.size()
	states := a.Model.States()
	visualCount := visibleColumnCount(width, len(states), a.Model.Single, a.Columns, a.MinColumnWidth)
	desired := effectiveDesiredColumns(len(states), a.Columns)
	compact := a.Compact && !a.Model.Single && visualCount < desired
	if !compact {
		visible := a.Model.VisibleStates(visualCount)
		return a.buildColumnLayout(visible, visualCount, false)
	}

	current := a.Model.CurrentState()
	currentIndex := max(0, slices.Index(states, current))
	for offset := 0; ; offset++ {
		layout := a.buildColumnLayout(states[offset:], visualCount, true)
		if offset == currentIndex || layoutContainsState(layout, current) {
			a.Model.ColumnOffset = offset
			return layout
		}
	}
}

func layoutContainsState(layout []boardLayout, state string) bool {
	return slices.ContainsFunc(layout, func(panel boardLayout) bool {
		return panel.State == state
	})
}

func (a *App) buildColumnLayout(states []string, visualCount int, compact bool) []boardLayout {
	_, width := a.size()
	visualCount = min(visualCount, len(states))
	if visualCount < 1 {
		return nil
	}
	geometry := columnGeometry(width, visualCount)
	tabs := a.columnStripVisible()
	areaTop := panelTopRow
	areaHeight := a.boardBodyHeight() + 2
	if tabs {
		areaTop = bodyTop
		areaHeight--
	}
	if !compact {
		layout := make([]boardLayout, len(states))
		for index, state := range states {
			layout[index] = boardLayout{
				State: state, X: geometry[index].X, Y: areaTop,
				Width: geometry[index].Width, Height: areaHeight, BodyHeight: a.boardBodyHeight(),
				VisualColumn: index, HasSeparator: geometry[index].HasSeparator, SkipTop: tabs,
				FirstVisual: index == 0, LastVisual: index == len(states)-1,
			}
		}
		return layout
	}

	layout := make([]boardLayout, 0, len(states))
	cursor := 0
	for visual := range visualCount {
		remainingColumns := visualCount - visual - 1
		group := []string{states[cursor]}
		minimums := []int{panelMinimumHeight(a.Model, states[cursor], tabs)}
		minimumTotal := minimums[0]
		cursor++
		for cursor < len(states) && len(states)-cursor > remainingColumns {
			minimum := panelMinimumHeight(a.Model, states[cursor], false)
			if minimumTotal+minimum > areaHeight {
				break
			}
			group = append(group, states[cursor])
			minimums = append(minimums, minimum)
			minimumTotal += minimum
			cursor++
		}

		heights := stackedPanelHeights(minimums, areaHeight)
		y := areaTop
		for index, state := range group {
			skipTop := tabs && index == 0
			chrome := 2
			if skipTop {
				chrome = 1
			}
			layout = append(layout, boardLayout{
				State: state, X: geometry[visual].X, Y: y,
				Width: geometry[visual].Width, Height: heights[index], BodyHeight: max(1, heights[index]-chrome),
				VisualColumn: visual, HasSeparator: geometry[visual].HasSeparator, SkipTop: skipTop,
				FirstVisual: visual == 0, LastVisual: visual == visualCount-1,
			})
			y += heights[index]
		}
	}
	return layout
}

func (a *App) adjustColumns(delta int) {
	next := clampColumns(a.Columns + delta)
	if next == a.Columns {
		return
	}
	a.Columns = next
	if a.PersistColumns == nil {
		a.PrefsError = ""
		return
	}
	written, err := a.PersistColumns(a.Columns)
	if err != nil {
		a.PrefsError = err.Error()
		return
	}

	if a.Session != nil {
		a.Session.SyncTUI(written, true)
	}
	a.PrefsError = ""
}

func (a *App) handleBoardKey(key string) {
	switch key {
	case "q", "Q":
		a.requestQuit()
	case "left", "h", "H":
		a.Model.MoveColumn(-1)
	case "right", "l", "L", "tab":
		a.Model.MoveColumn(1)
	case "up", "k", "K":
		a.moveTask(-1)
	case "down", "j", "J":
		a.moveTask(1)
	case "pgup":
		a.page(-1)
	case "pgdn":
		a.page(1)
	case "home":
		a.Model.MoveFocusEdge(false)
	case "end":
		a.Model.MoveFocusEdge(true)
	case "/":
		a.Searching = true
		a.ShowCursor = true
	case "a", "A":
		a.Model.ToggleArchived()
	case "t", "T":
		a.Theme = themes[(themeIndex(a.Theme)+1)%len(themes)]
	case "-", "_":
		a.adjustColumns(-1)
	case "=", "+":
		a.adjustColumns(1)
	case "r", "R":
		a.requestBoardRefresh(true)
		a.requestAgentStatus()
	case "o", "O":
		a.openOptions()
	case "?":
		a.openHelp()
	case "y":
		a.copySelectedTaskID()
	case "m":
		a.openTaskActions()
	case "enter":
		a.openDetail()
	case "g":
		a.openIssues()
	case "p", "P":
		a.openOverview()
	case "c":
		a.openChat()
	case "u":
		a.openUpgradeDialog()
	case "n":
		a.openRulesStatusDialog()
	case "w":
		a.openWhatsNew()
	}
}

func (a *App) moveTask(delta int) {
	state := a.Model.CurrentState()
	if a.atPanelEdge(state, delta) {
		if next := a.stackedNeighbor(state, delta); next != "" {
			a.Model.FocusState(next)
			a.Model.MoveFocusEdge(delta < 0)
			return
		}
	}
	a.Model.MoveTask(delta)
}

func (a *App) atPanelEdge(state string, delta int) bool {
	tasks := a.Model.TasksFor(state)
	a.Model.ensureColumnFocus(state, tasks)
	next := a.Model.SelectedIndexes[state] + delta
	return next < 0 || next >= len(tasks)
}

func (a *App) stackedNeighbor(state string, delta int) string {
	layout := a.visibleColumnLayout()
	current := slices.IndexFunc(layout, func(panel boardLayout) bool {
		return panel.State == state
	})
	if current < 0 {
		return ""
	}
	column := layout[current].VisualColumn
	for index := current + delta; index >= 0 && index < len(layout); index += delta {
		if layout[index].VisualColumn != column {
			return ""
		}
		if len(a.Model.TasksFor(layout[index].State)) > 0 {
			return layout[index].State
		}
	}
	return ""
}

func (a *App) handleSearchKey(key string) {
	switch key {
	case "enter":
		a.Searching = false
		a.ShowCursor = false
	case "esc":
		a.Model.Query = ""
		a.Model.Normalize()
		a.Searching = false
		a.ShowCursor = false
	case "backspace":
		if a.Model.Query != "" {
			runes := []rune(a.Model.Query)
			a.Model.Query = string(runes[:len(runes)-1])
			a.Model.Normalize()
		}
	default:
		if isPrintableKey(key) {
			a.Model.Query += key
			a.Model.Normalize()
		}
	}
}

func (a *App) HandleKey(key string) {
	switch {
	case a.ImportPrompt != nil:
		a.handleImportPromptKey(key)
	case a.StartConfirmation != nil:
		a.handleStartConfirmation(key)
	case a.Takeover != nil:
		a.handleTakeoverKey(key)
	case key == "ctrl-c":
		a.requestQuit()
	case a.WhatsNew != nil:
		a.handleWhatsNewKey(key)
	case a.UpgradeDialog != nil:
		a.handleUpgradeDialogKey(key)
	case a.RulesStatusDialog != nil:
		a.handleRulesStatusKey(key)
	case a.Help:
		a.Help = false
	case a.Overview != nil:
		a.handleOverviewKey(key)
	case a.shouldShowWelcome():
		switch key {
		case "esc":
			a.dismissWelcome()
		case "q", "Q", "c", "g", "?", "o", "O", "r", "R", "p", "P", "w":
			a.handleBoardKey(key)
		}
	case a.Issues != nil:
		a.handleIssuesKey(key)
	case a.Detail != nil:
		a.handleDetailKey(key)
	case a.Searching:
		a.handleSearchKey(key)
	default:
		a.handleBoardKey(key)
	}
	a.maybeOpenWhatsNew()
}
