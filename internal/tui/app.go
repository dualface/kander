package tui

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/focus"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/liveness"
	"github.com/dualface/kander/v2/internal/menu"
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
	Group    string
	CardLine int
}

type App struct {
	boardEvents       boardEventWatch
	policy            policyWatch
	TaskActions       *taskActions
	LoadTaskActions   func(string) (taskActionSource, error)
	actionSequence    uint64
	Width, Height     int
	Model             *BoardModel
	RefreshSecs       int
	Theme             string
	AutoThemes        autoThemes
	Compact           bool
	Columns           int
	MinColumnWidth    int
	Context           pageContext
	GetBoard          func() (BoardPayload, error)
	GetTask           func(string) (Task, error)
	GetBoardCtx       func(context.Context) (BoardPayload, error)
	GetTaskCtx        func(context.Context, string) (Task, error)
	CopyFn            copyFn
	FocusWindow       focusFn
	PrepareStart      func(string) (startRequest, error)
	StartTask         func(startRequest) (launch.StartResult, error)
	StartConfirmation *startDialog
	startSequence     uint64
	startNotice       *startNotice
	focusRunning      bool
	PersistColumns    persistFn
	Now               func() time.Time
	// PrepareTriage resolves the configured agent and launcher of an unstarted
	// takeover session; TriageIssue prepares the evidence and starts it through
	// the shared issue.StartTriage path, the same one `kander issue triage`
	// uses. RefineIssue completes an existing backlog contract from its saved
	// attachments. cmd.go binds these callbacks and tests inject fakes.
	PrepareTriage func() (launch.TriagePreview, error)
	ResultIssue   func(ctx context.Context, repository issue.Repository, number int, options issue.TriageOptions) (issue.TriageOutcome, error)
	RefineIssue   func(ctx context.Context, repository issue.Repository, number int, options issue.TriageOptions) (issue.TriageOutcome, error)
	TriageIssue   func(ctx context.Context, repository issue.Repository, number int, options issue.TriageOptions) (issue.TriageOutcome, error)
	// PrepareChat resolves the agent and launcher of the chat box; StartChat
	// starts one card-less session for a typed message. cmd.go binds StartChat
	// when a board exists. A missing board offers kander init instead of
	// leaving StartChat nil for the whole process.
	PrepareChat func() (launch.ChatPreview, error)
	StartChat   func(message string) (launch.ChatResult, error)
	// ObserveAgents classifies the executing agents of in-flight cards; Run
	// binds liveness.ObserveAgentStatus and tests inject fakes. Nil disables
	// the observation.
	ObserveAgents func(context.Context, []liveness.AgentStatusInput) []liveness.Report
	agents        agentStatusTracker
	// missingBoard is set when startup could not locate kanban/. Board-requiring
	// actions then confirm creating it through InitBoard, the same path as
	// kander init. AttachBoard rebinds board-backed operations after success.
	missingBoard     bool
	boardRoot        string
	summaries        *board.SummaryIndex
	BoardInit        *boardInitState
	boardInitSeq     uint64
	PreviewBoardInit func() (string, error)
	InitBoard        func() (string, error)
	AttachBoard      func(root string)
	// While Chat is non-nil the chat box covers the board and owns the input;
	// chatDraft keeps the text of a closed chat box for the next open.
	Chat      *chatBox
	chatSeq   uint64
	chatDraft string
	// While Takeover is non-nil it covers the issues overlay and owns the input.
	Takeover    *takeoverState
	takeoverSeq uint64

	Searching        bool
	Detail           *Task
	DetailScroll     int
	DetailSearching  bool
	DetailQuery      string
	DetailMatchIndex int
	DetailPendingG   bool
	DetailCount      int
	DetailCountOn    bool
	DetailOp         string
	DetailFindWait   string
	DetailObjWait    string
	DetailLastFind   string
	DetailLastChar   rune
	DetailSelectMode string
	DetailAnchor     *[2]int
	DetailCursor     [2]int
	MouseSelecting   bool
	MouseAnchor      *mouseSel
	MouseCursor      *mouseSel
	CopyNotice       string
	CopyNoticeUntil  time.Time
	SuppressClick    bool
	LastRefresh      time.Time
	Running          bool
	PrefsError       string
	Glyphs           map[string]string
	CursorX, CursorY int
	ShowCursor       bool
	mouse            mouseTracker

	// While Options is non-nil the options popup covers the board and takes over input.
	Options *optionsPanel
	// Session is the editable options config session, replaced from disk each time Options opens.
	Session *menu.Session
	// While Help is true the key reference overlay covers the board.
	Help       bool
	helpView   viewport.Model
	helpBox    popupBox
	statusHits []statusActionHit
	// welcomeDismissed hides the empty-board welcome overlay for this process.
	welcomeDismissed bool
	// While Issues is non-nil the GitHub issues overlay covers the board; it
	// owns its own filters, selection and scrolling and never touches the board
	// model, so closing it leaves the board exactly as it was.
	Issues *issuesState
	// IssueProvider builds the read-only issue provider; cmd.go binds it from
	// internal/cli, while tests inject a fake.
	IssueProvider func() issue.IssueProvider
	// ImportIssue runs one issue import through the shared service; cmd.go
	// binds it from internal/cli and tests inject a fake.
	ImportIssue func(ctx context.Context, repository issue.Repository, number int, options issue.ImportOptions) (issue.ImportResult, error)
	// ImportIndex reads the board cards that already carry an imported source.
	ImportIndex func() (issue.Index, error)
	// LoadIssueCache returns the cached snapshot of one issue; ok=false is a
	// miss. cmd.go binds it to the machine-local cache below the board.
	LoadIssueCache func(repository issue.Repository, number int) (issue.IssueSnapshot, bool)
	// SaveIssueCache stores one fetched snapshot in the machine-local cache. The
	// cache is best effort; a failed write never blocks the view.
	SaveIssueCache func(snapshot issue.IssueSnapshot) error
	// OpenBrowser hands one validated issue URL to the platform opener.
	OpenBrowser     func(string) error
	issuesRepo      *issue.Repository
	issuesListSeq   uint64
	issuesDetailSeq uint64
	issuesImportSeq uint64
	// Survives closing the overlay until import and launch have both settled.
	issuesImporting bool
	issuesIndexSeq  uint64
	// pendingShell is an action that must hand the terminal back; pendingWork is a background task.
	pendingShell func()
	pendingWork  func() any
	// pendingCmd is a command to start with the next pending batch, such as the wait for the
	// next lines of a running environment check.
	pendingCmd tea.Cmd
	// board/detail snapshot reads use a dedicated scheduler so they do not occupy
	// pendingWork (start, Issues, chat, task actions) and cannot block Update.
	boardReadSeq      uint64
	boardInFlightSeq  uint64
	boardReadQueued   bool
	boardReadCancel   context.CancelFunc
	detailReadSeq     uint64
	detailInFlightSeq uint64
	detailQueuedID    string
	detailReadCancel  context.CancelFunc
	// optionsLoadSeq identifies the in-flight Options config reload so a stale result cannot land on a newer panel.
	optionsLoadSeq uint64

	detailView  viewport.Model
	detailCache detailRender

	// probe drives the runtime terminal background query behind the "auto"
	// theme; nil outside runTUI. resolvedTheme is the last theme name
	// themeName produced, so probeTick can spot a palette switch.
	probe         *backgroundProbe
	resolvedTheme string
}

// Update routes messages to the active popup, board, or detail view.
func (a *App) Update(msg tea.Msg) tea.Cmd {
	if event, ok := msg.(tea.KeyMsg); ok && mapKey(event) == "ctrl-c" && !a.confirmCapturesKeys() && (a.TaskActions == nil || !a.TaskActions.running) && (a.Chat == nil || a.Chat.phase != chatRunning) {
		a.requestQuit()
		return nil
	}
	if a.TaskActions != nil {
		return a.updateTaskActions(msg)
	}
	if a.Chat != nil {
		return a.updateChat(msg)
	}
	if a.Options != nil {
		if event, ok := msg.(tea.MouseMsg); ok {
			return a.Options.HandleMouse(event.X, event.Y, a.mouse.mapButtons(event.X, event.Y, neutralButtons(event), time.Now()))
		}
		return a.Options.Update(msg)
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

// View renders the board or detail view with the active popup on top.
func (a *App) View() string {
	var base string
	switch {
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
	case a.BoardInit != nil:
		if a.Issues != nil {
			issuesBox, issuesPopup := a.renderIssues()
			base = overlay(base, issuesPopup, issuesBox.X, issuesBox.Y, p)
		}
		box, popup := a.renderBoardInit()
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
	case a.Help:
		box, popup := a.renderHelp()
		base = overlay(base, popup, box.X, box.Y, p)
	case a.shouldShowWelcome():
		box, popup := a.renderWelcome()
		base = overlay(base, popup, box.X, box.Y, p)
	}
	if a.TaskActions == nil && a.Chat == nil && a.Options == nil && !a.Help && a.StartConfirmation == nil && a.BoardInit == nil && !a.shouldShowWelcome() && a.startNoticeOverflows(w) {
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
		Model:           newBoardModel(single),
		RefreshSecs:     refresh,
		Theme:           theme,
		AutoThemes:      defaultAutoThemes(),
		Columns:         clampColumns(columns),
		MinColumnWidth:  minColumnWidth,
		Context:         ctx,
		GetBoard:        getBoard,
		GetTask:         getTask,
		CopyFn:          copy,
		LoadTaskActions: loadTaskActionSource,
		FocusWindow:     focus.Window,
		PrepareStart:    prepareTaskStart,
		StartTask:       runTaskStart,
		PersistColumns:  persist,
		Now:             time.Now,
		Running:         true,
		Glyphs:          map[string]string{"vbar": "│", "bar": "▎", "hbar": "─", "dot": "·", "left": "‹", "right": "›"},
		LastRefresh:     time.Now(),
		detailView:      newDetailViewport(),
		resolvedTheme:   resolveTheme(theme),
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
	a.DetailSearching = false
	a.DetailQuery = ""
	a.DetailMatchIndex = 0
	a.resetDetailPending()
	a.resetDetailSelection()
	a.ShowCursor = false
}

func (a *App) resetDetailSelection() {
	a.DetailSelectMode = ""
	a.DetailAnchor = nil
}

func (a *App) resetMouseSelection() {
	a.MouseSelecting = false
	a.MouseAnchor = nil
	a.MouseCursor = nil
	a.SuppressClick = false
}

func (a *App) mouseSelectionMoved() bool {
	if a.MouseAnchor == nil || a.MouseCursor == nil {
		return false
	}
	return *a.MouseAnchor != *a.MouseCursor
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
	// The validated wire values are ASCII identifiers in every locale.
	title := func(value string) string { return strings.ToUpper(value[:1]) + value[1:] }
	return t("tui.assessment", title(task.Difficulty), title(task.Risk), task.Scale)
}

func (a *App) cardMetaLine(task Task, width int) string {
	label := a.Context.assessmentLabel(task)
	group := compactGroup(task.TaskGroup)
	prefix := task.Type
	if group != "" {
		prefix = group
	}
	suffix := label
	if prefix != "" {
		suffix = prefix + " / " + label
	}
	dot := " " + a.Glyphs["dot"] + " "
	owner := a.executionLabel(task)
	lead := compactTime(orDash(task.Time)) + dot + owner + dot
	full := lead + suffix
	if displayWidth(full) <= width {
		return full
	}
	// Keep the assessment intact before spending space on variable-width names.
	// Clipped names need one character and an ellipsis. Short names can fit as-is.
	minName := 4
	if group != "" {
		minName = min(minName, displayWidth(group))
	}
	if width < displayWidth(label+dot)+minName {
		return label
	}
	if group == "" {
		if displayWidth(lead+label) <= width {
			return lead + label
		}
		return label + dot + owner
	}
	remaining := width - displayWidth(label+dot+dot)
	groupWidth := max(remaining/2, remaining-displayWidth(owner))
	if groupWidth < minName || remaining < minName+min(4, displayWidth(owner)) {
		return label + dot + group
	}
	return label + dot + clipText(group, groupWidth) + dot + owner
}

func orDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}

func (a *App) boardCardLines(task Task, contentWidth int) []string {
	title := task.Title
	if title == "" {
		title = task.TaskID
	}
	return []string{
		clipText(a.agentMarkText(task)+title, contentWidth),
		clipText(task.TaskID, contentWidth),
		clipText(a.cardMetaLine(task, contentWidth), contentWidth),
	}
}

// detailBodyHeight is the number of body lines visible in the detail panel:
// the header, the blank line, the panel top border, the metadata, the separator, the panel bottom border and the status bar are all subtracted.
func (a *App) detailBodyHeight() int {
	h, _ := a.size()
	n := h - detailBodyTop - 2
	if n < 1 {
		return 1
	}
	return n
}

func (a *App) detailMatches(lines []string) []int {
	if lines == nil {
		lines = a.detailLines()
	}
	return lineMatchIndexes(lines, a.DetailQuery)
}

func (a *App) clampDetailCursor() {
	lines := a.detailLines()
	if len(lines) == 0 {
		a.DetailCursor = [2]int{0, 0}
		return
	}
	line, col := a.DetailCursor[0], a.DetailCursor[1]
	if line > len(lines)-1 {
		line = len(lines) - 1
	}
	if line < 0 {
		line = 0
	}
	n := runeCount(lines[line])
	if col > n {
		col = n
	}
	if col < 0 {
		col = 0
	}
	a.DetailCursor = [2]int{line, col}
}

func (a *App) scrollDetailBy(delta int) {
	lines := a.detailLines()
	body := a.detailBodyHeight()
	maxScroll := len(lines) - body
	if maxScroll < 0 {
		maxScroll = 0
	}
	a.DetailScroll += delta
	if a.DetailScroll < 0 {
		a.DetailScroll = 0
	}
	if a.DetailScroll > maxScroll {
		a.DetailScroll = maxScroll
	}
	line, col := a.DetailCursor[0], a.DetailCursor[1]
	if line < a.DetailScroll {
		line = a.DetailScroll
	}
	if line >= a.DetailScroll+body {
		line = a.DetailScroll + body - 1
	}
	if line < 0 {
		line = 0
	}
	if len(lines) > 0 && line > len(lines)-1 {
		line = len(lines) - 1
	}
	if len(lines) > 0 {
		n := runeCount(lines[line])
		if col > n {
			col = n
		}
	}
	a.DetailCursor = [2]int{line, col}
}

func (a *App) ensureDetailCursorVisible(lines []string) {
	body := a.detailBodyHeight()
	line := a.DetailCursor[0]
	if line < a.DetailScroll {
		a.DetailScroll = line
	} else if line >= a.DetailScroll+body {
		a.DetailScroll = line - body + 1
	}
	maxScroll := len(lines) - body
	if maxScroll < 0 {
		maxScroll = 0
	}
	if a.DetailScroll < 0 {
		a.DetailScroll = 0
	}
	if a.DetailScroll > maxScroll {
		a.DetailScroll = maxScroll
	}
}

func (a *App) jumpDetailMatch(direction int) {
	matches := a.detailMatches(nil)
	if len(matches) == 0 {
		return
	}
	a.DetailMatchIndex = (a.DetailMatchIndex + direction) % len(matches)
	if a.DetailMatchIndex < 0 {
		a.DetailMatchIndex += len(matches)
	}
	line := matches[a.DetailMatchIndex]
	a.DetailCursor = [2]int{line, 0}
	a.ensureDetailCursorVisible(a.detailLines())
}

func (a *App) applyDetailSearch() {
	a.DetailSearching = false
	a.ShowCursor = false
	matches := a.detailMatches(nil)
	if len(matches) == 0 {
		return
	}
	a.DetailMatchIndex = 0
	a.DetailCursor = [2]int{matches[0], 0}
	a.ensureDetailCursorVisible(a.detailLines())
}

func (a *App) page(direction int) {
	a.pageFocus(direction)
}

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

	// Start at the leftmost state whose stacked layout still shows the
	// focused panel. Reusing the previous offset would keep states on the
	// left hidden after the focus moves back, although they fit beside it.
	// Starting at the focused state always shows it, so the loop returns.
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

// adjustColumns changes how many columns the user wants on screen. How many are actually shown also depends on the terminal width
// and is settled by visibleColumnCount.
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
	// The preference already reached disk, so the cached baseline of the options session is synced, otherwise the next save would blame another process for the change.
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
		if group := a.Model.focusedHeaderGroup(a.Model.CurrentState()); group != "" {
			a.copyText(group)
			return
		}
		a.copySelectedTaskID()
	case "m":
		if a.Model.focusedHeaderGroup(a.Model.CurrentState()) != "" {
			return
		}
		a.openTaskActions()
	case "z":
		a.toggleFocusedGroup()
	case " ", "enter":
		if group := a.Model.focusedHeaderGroup(a.Model.CurrentState()); group != "" {
			a.Model.ToggleCollapsed(group)
			return
		}
		if key == "enter" {
			a.openDetail()
		}
	case "g":
		a.openIssues()
	case "c":
		a.openChat()
	}
}

// moveTask moves the focus one stop. In compact mode, once the focused panel
// has no stop left in that direction, the focus continues into the nearest
// non-empty panel stacked in the same visual column, never into another
// column and never wrapping around.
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

// atPanelEdge reports whether moving delta stops would leave the panel.
func (a *App) atPanelEdge(state string, delta int) bool {
	lines := columnRows(a.Model, state)
	stops := focusStops(lines)
	if len(stops) == 0 {
		return true
	}
	a.Model.ensureColumnFocus(state, lines)
	next := a.Model.focusStopIndex(state, stops) + delta
	return next < 0 || next >= len(stops)
}

// stackedNeighbor returns the nearest panel in the delta direction that is
// stacked in the same visual column as state and has a focus stop.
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
		if len(focusStops(columnRows(a.Model, layout[index].State))) > 0 {
			return layout[index].State
		}
	}
	return ""
}

func (a *App) toggleFocusedGroup() {
	state := a.Model.CurrentState()
	if group := a.Model.focusedHeaderGroup(state); group != "" {
		a.Model.ToggleCollapsed(group)
		return
	}
	task := a.Model.SelectedTask()
	if task == nil || task.TaskGroup == "" {
		return
	}
	if !clusterInColumn(a.Model.TasksFor(state), task.TaskGroup) {
		return
	}
	a.Model.ToggleCollapsed(task.TaskGroup)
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
	if a.StartConfirmation != nil {
		a.handleStartConfirmation(key)
		return
	}
	if a.BoardInit != nil {
		a.handleBoardInitKey(key)
		return
	}
	if a.Takeover != nil {
		a.handleTakeoverKey(key)
		return
	}
	if key == "ctrl-c" {
		a.requestQuit()
		return
	}
	// The help overlay is read-only and any key closes it.
	if a.Help {
		a.Help = false
		return
	}
	if a.shouldShowWelcome() {
		switch key {
		case "esc":
			a.dismissWelcome()
			return
		case "q", "Q", "c", "g", "?", "o", "O", "r", "R":
		default:
			return
		}
	}
	if a.Issues != nil {
		a.handleIssuesKey(key)
		return
	}
	if a.Detail != nil {
		a.handleDetailKey(key)
		return
	}
	if a.Searching {
		a.handleSearchKey(key)
		return
	}
	a.handleBoardKey(key)
}
