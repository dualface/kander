package tui

import (
	"cmp"
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

const overviewDialogMinMarginScreenWidth = 10

var (
	overviewDialogStates          = []string{"backlog", "todo", "working", "review"}
	overviewDialogInitialPriority = []string{"working", "review", "todo", "backlog"}
)

type overviewTaskDialog struct {
	projectID   string
	projectName string
	projectErr  string
	model       *BoardModel
	bodyScroll  int
	notice      string
	noticeWarn  bool
	mouseDown   bool
	mouseDownX  int
	mouseDownY  int
}

func (d *overviewTaskDialog) setNotice(msg string, warn bool) {
	if d == nil {
		return
	}
	d.notice = sanitizeOverviewText(msg)
	d.noticeWarn = warn
}

func (d *overviewTaskDialog) clearNotice() {
	if d == nil {
		return
	}
	d.notice = ""
	d.noticeWarn = false
}

func (d *overviewTaskDialog) hasTaskBoard() bool {
	return d != nil && d.projectErr == "" && d.model != nil && len(d.model.Tasks) > 0
}

func selectOverviewDialogInitial(model *BoardModel) {
	if model == nil {
		return
	}
	for _, state := range overviewDialogInitialPriority {
		if len(model.TasksFor(state)) > 0 {
			model.SelectTaskIndex(state, 0)
			return
		}
	}
	model.ColumnIndex = 0
	model.ColumnOffset = 0
	model.focusedState = ""
}

func (a *App) openOverviewDialog() {
	st := a.Overview
	if st == nil || !st.hasSnapshot {
		return
	}
	proj, ok := a.overviewSelectedProject()
	if !ok {
		return
	}
	single := a.Model != nil && a.Model.Single
	model := newBoardModel(single)
	model.AllowedStates = slices.Clone(overviewDialogStates)
	if proj.Err == "" {
		model.SetBoard(BoardPayload{Tasks: proj.Tasks})
		selectOverviewDialogInitial(model)
	}
	st.dialog = &overviewTaskDialog{
		projectID:   proj.ID,
		projectName: proj.Name,
		projectErr:  proj.Err,
		model:       model,
	}
	a.clearOverviewNotice()
}

func (a *App) closeOverviewDialog() {
	if a.Overview == nil {
		return
	}
	a.Overview.dialog = nil
}

func (a *App) overviewDialogProject() (OverviewProject, bool) {
	st := a.Overview
	if st == nil || st.dialog == nil || !st.hasSnapshot {
		return OverviewProject{}, false
	}
	idx := slices.IndexFunc(st.snapshot.Projects, func(proj OverviewProject) bool {
		return proj.ID == st.dialog.projectID
	})
	if idx < 0 {
		return OverviewProject{}, false
	}
	return st.snapshot.Projects[idx], true
}

func (a *App) syncOverviewDialogOnRefresh() {
	st := a.Overview
	if st == nil || st.dialog == nil {
		return
	}
	dlg := st.dialog
	proj, ok := a.overviewDialogProject()
	if !ok {
		missingName := cmp.Or(sanitizeOverviewText(dlg.projectName), dlg.projectID)
		a.cancelOverviewSwitch()
		st.dialog = nil
		a.setOverviewNotice(t("tui.overview_dialog_project_missing", missingName), "")
		return
	}

	hadTasks := dlg.hasTaskBoard()
	prevState := dlg.model.CurrentState()
	prevIndex := dlg.model.SelectedIndexes[prevState]
	prevTaskID := ""
	if selected := dlg.model.SelectedTask(); selected != nil {
		prevTaskID = selected.TaskID
	}

	prevErr := dlg.projectErr
	dlg.projectName = proj.Name
	dlg.projectErr = proj.Err
	if proj.Err != "" {
		if prevErr != proj.Err {
			dlg.bodyScroll = 0
		}
		dlg.model.SetBoard(BoardPayload{})
		return
	}
	if prevErr != "" {
		dlg.bodyScroll = 0
	}

	dlg.model.SetBoard(BoardPayload{Tasks: proj.Tasks})
	if len(dlg.model.Tasks) == 0 {
		if hadTasks {
			dlg.bodyScroll = 0
		}
		return
	}
	if !hadTasks {
		selectOverviewDialogInitial(dlg.model)
		return
	}
	if prevTaskID != "" {
		for _, state := range overviewDialogStates {
			tasks := dlg.model.TasksFor(state)
			if foundIdx := slices.IndexFunc(tasks, func(task Task) bool { return task.TaskID == prevTaskID }); foundIdx >= 0 {
				dlg.model.SelectTaskIndex(state, foundIdx)
				return
			}
		}
	}
	dlg.model.FocusState(prevState)
	tasks := dlg.model.TasksFor(prevState)
	if len(tasks) > 0 {
		targetIdx := min(max(prevIndex, 0), len(tasks)-1)
		dlg.model.SelectTaskIndex(prevState, targetIdx)
	} else {
		dlg.model.SelectedIDs[prevState] = ""
		dlg.model.SelectedIndexes[prevState] = 0
	}
}

func overviewDialogOuterWidth(screenWidth int) int {
	if screenWidth < overviewDialogMinMarginScreenWidth {
		return max(1, screenWidth)
	}
	return screenWidth - 4
}

func overviewDialogMaxOuterHeight(screenHeight int) int {
	if screenHeight < 5 {
		return max(1, screenHeight)
	}
	return screenHeight - 2
}

func (a *App) overviewDialogPaneFor(dlg *overviewTaskDialog, rect boardRect) boardPane {
	single := a.Model != nil && a.Model.Single
	if dlg != nil && dlg.model != nil {
		dlg.model.Single = single
	}
	return boardPane{
		Model:          dlg.model,
		States:         overviewDialogStates,
		Rect:           rect,
		Columns:        a.Columns,
		MinColumnWidth: a.MinColumnWidth,
		Compact:        a.Compact,
		Single:         single,
		AgentStatus:    serverAgentStatusFor,
		Context:        a.Context,
		Glyphs:         a.Glyphs,
	}
}

func (a *App) overviewDialogBodyMessageLines(dlg *overviewTaskDialog, innerWidth int) ([]string, bool) {
	msgWidth := max(1, innerWidth-2)
	if dlg.projectErr != "" {
		return wrapText(t("tui.overview_dialog_failed", sanitizeOverviewText(dlg.projectErr)), msgWidth), true
	}
	return wrapText(t("tui.overview_dialog_empty"), msgWidth), false
}

func (a *App) overviewDialogGeometry(dlg *overviewTaskDialog, screenWidth, screenHeight int) (popupBox, boardRect) {
	outerWidth := overviewDialogOuterWidth(screenWidth)
	maxOuterHeight := overviewDialogMaxOuterHeight(screenHeight)
	innerWidth := max(1, outerWidth-2)
	maxInnerHeight := max(1, maxOuterHeight-2)

	var innerHeight int
	if dlg.hasTaskBoard() {
		probe := a.overviewDialogPaneFor(dlg, boardRect{X: 0, Y: 0, Width: innerWidth, Height: 0})
		innerHeight = max(1, probe.minHeight(maxInnerHeight))
	} else {
		lines, _ := a.overviewDialogBodyMessageLines(dlg, innerWidth)
		innerHeight = min(maxInnerHeight, max(1, len(lines)))
	}

	outerHeight := min(maxOuterHeight, innerHeight+2)
	x := max(0, (screenWidth-outerWidth)/2)
	y := max(0, (screenHeight-outerHeight)/2)
	box := popupBox{X: x, Y: y, Width: outerWidth, Height: outerHeight}
	paneRect := boardRect{
		X:      x + 1,
		Y:      y + 1,
		Width:  max(1, outerWidth-2),
		Height: max(1, outerHeight-2),
	}
	return box, paneRect
}

func (a *App) overviewDialogPane() (popupBox, boardPane, bool) {
	if a.Overview == nil || a.Overview.dialog == nil {
		return popupBox{}, boardPane{}, false
	}
	h, w := a.size()
	dlg := a.Overview.dialog
	box, rect := a.overviewDialogGeometry(dlg, w, h)
	return box, a.overviewDialogPaneFor(dlg, rect), true
}

func renderDialogBorderLine(p palette, leftCorner, rightCorner, text string, textStyle lipgloss.Style, width int) string {
	border := styleFor("popup-edge", p)
	if width <= 0 {
		return ""
	}
	if width < 2 {
		return border.Render(strings.Repeat(borderHorizontal, width))
	}
	if text == "" || width < 6 {
		return border.Render(leftCorner + strings.Repeat(borderHorizontal, width-2) + rightCorner)
	}
	head := leftCorner + borderHorizontal
	tail := borderHorizontal + rightCorner
	maxText := width - displayWidth(head) - displayWidth(tail) - 2
	if maxText < 1 {
		return border.Render(leftCorner + strings.Repeat(borderHorizontal, width-2) + rightCorner)
	}
	clipped := clipText(text, maxText)
	label := " " + clipped + " "
	fill := max(0, width-displayWidth(head)-displayWidth(tail)-displayWidth(label))
	return border.Render(head) + textStyle.Render(label) + border.Render(strings.Repeat(borderHorizontal, fill)+tail)
}

func overviewDialogFooter(p palette, st *overviewState, outerWidth int) (string, lipgloss.Style) {
	dlg := st.dialog
	if st.switching != nil {
		return t("tui.overview_switching", st.switching.name), styleFor("popup-title", p)
	}
	if dlg.notice != "" {
		if dlg.noticeWarn {
			return dlg.notice, styleFor("popup-warn", p)
		}
		return dlg.notice, styleFor("popup-dim", p)
	}
	if st.err != "" {
		return t("tui.overview_refresh_failed", st.err), styleFor("popup-warn", p)
	}
	var full, short string
	switch {
	case dlg.projectErr != "":
		full = t("tui.overview_dialog_failed_hint")
		short = t("tui.overview_dialog_failed_hint_short")
	case !dlg.hasTaskBoard():
		full = t("tui.overview_dialog_empty_hint")
		short = t("tui.overview_dialog_empty_hint_short")
	default:
		full = t("tui.overview_dialog_hint")
		short = t("tui.overview_dialog_hint_short")
	}
	if outerWidth >= 6 && displayWidth(full) <= outerWidth-6 {
		return full, styleFor("popup-dim", p)
	}
	return short, styleFor("popup-dim", p)
}

func (a *App) renderOverviewDialog(p palette, st *overviewState, screenWidth, screenHeight int) (popupBox, string) {
	dlg := st.dialog
	box, paneRect := a.overviewDialogGeometry(dlg, screenWidth, screenHeight)
	title := t("tui.overview_dialog_title", cmp.Or(sanitizeOverviewText(dlg.projectName), dlg.projectID))
	topLine := renderDialogBorderLine(p, borderTopLeft, borderTopRight, title, styleFor("popup-title", p), box.Width)
	if box.Height == 1 {
		return box, withDefaultColors(topLine, p.ink(p.Base))
	}
	footerText, footerStyle := overviewDialogFooter(p, st, box.Width)
	bottomLine := renderDialogBorderLine(p, borderBottomLeft, borderBottomRight, footerText, footerStyle, box.Width)
	if box.Height == 2 {
		return box, withDefaultColors(topLine+"\n"+bottomLine, p.ink(p.Base))
	}

	border := styleFor("popup-edge", p)
	innerWidth := max(0, box.Width-2)
	innerHeight := box.Height - 2
	var bodyLines []string
	if dlg.hasTaskBoard() {
		pane := a.overviewDialogPaneFor(dlg, paneRect)
		rendered, _ := pane.render(p)
		if rendered != "" {
			bodyLines = strings.Split(rendered, "\n")
		}
	} else {
		rawLines, isWarn := a.overviewDialogBodyMessageLines(dlg, max(1, innerWidth))
		maxScroll := max(0, len(rawLines)-innerHeight)
		dlg.bodyScroll = min(max(dlg.bodyScroll, 0), maxScroll)
		msgStyle := styleFor("dim", p)
		if isWarn {
			msgStyle = styleFor("popup-warn", p)
		}
		msgWidth := max(1, innerWidth-2)
		for _, line := range rawLines[dlg.bodyScroll:] {
			if len(bodyLines) >= innerHeight {
				break
			}
			styled := msgStyle.Render(padLine(clipText(line, msgWidth), msgWidth))
			bodyLines = append(bodyLines, panelPad(p, styled))
		}
	}

	lines := make([]string, 0, box.Height)
	lines = append(lines, topLine)
	for i := range innerHeight {
		content := ""
		if i < len(bodyLines) {
			content = bodyLines[i]
		}
		if box.Width >= 2 {
			lines = append(lines, border.Render(borderVertical)+padLineFill(content, innerWidth, p)+border.Render(borderVertical))
		} else {
			lines = append(lines, padLineFill(content, box.Width, p))
		}
	}
	lines = append(lines, bottomLine)
	return box, withDefaultColors(strings.Join(lines, "\n"), p.ink(p.Base))
}

func (a *App) scrollOverviewDialogMessage(delta int) {
	if a.Overview == nil || a.Overview.dialog == nil || a.Overview.dialog.hasTaskBoard() {
		return
	}
	h, w := a.size()
	dlg := a.Overview.dialog
	box, _ := a.overviewDialogGeometry(dlg, w, h)
	innerWidth := max(1, box.Width-2)
	innerHeight := max(1, box.Height-2)
	rawLines, _ := a.overviewDialogBodyMessageLines(dlg, innerWidth)
	maxScroll := max(0, len(rawLines)-innerHeight)
	dlg.bodyScroll = min(max(dlg.bodyScroll+delta, 0), maxScroll)
}

func (a *App) overviewDialogMessagePageStep() int {
	if a.Overview == nil || a.Overview.dialog == nil {
		return 1
	}
	h, w := a.size()
	box, _ := a.overviewDialogGeometry(a.Overview.dialog, w, h)
	return max(1, box.Height-3)
}

func (a *App) handleOverviewDialogEnter() {
	st := a.Overview
	if st == nil || st.dialog == nil {
		return
	}
	proj, ok := a.overviewDialogProject()
	if !ok {
		return
	}
	targetTaskID := ""
	if st.dialog.hasTaskBoard() {
		selected := st.dialog.model.SelectedTask()
		if selected == nil || selected.TaskID == "" {
			return
		}
		targetTaskID = selected.TaskID
	}
	a.switchOverviewProject(proj, targetTaskID)
}

func (a *App) handleOverviewDialogKey(key string) {
	st := a.Overview
	if st == nil || st.dialog == nil {
		return
	}
	dlg := st.dialog
	switch key {
	case "esc", "p", "P":
		if st.switching != nil {
			a.cancelOverviewSwitch()
			return
		}
		a.closeOverviewDialog()
		return
	case "q", "Q", "ctrl-c":
		a.requestQuit()
		return
	case "?":
		a.openHelp()
		return
	}
	if st.switching != nil {
		return
	}
	switch key {
	case "r", "R":
		dlg.clearNotice()
		a.requestOverviewRefresh(true)
		return
	case "enter":
		a.handleOverviewDialogEnter()
		return
	}
	if !dlg.hasTaskBoard() {
		switch key {
		case "up", "k", "K":
			a.scrollOverviewDialogMessage(-1)
		case "down", "j", "J":
			a.scrollOverviewDialogMessage(1)
		case "pgup", "ctrl-b":
			a.scrollOverviewDialogMessage(-a.overviewDialogMessagePageStep())
		case "pgdn", "ctrl-f":
			a.scrollOverviewDialogMessage(a.overviewDialogMessagePageStep())
		case "home":
			dlg.bodyScroll = 0
		case "end":
			h, w := a.size()
			box, _ := a.overviewDialogGeometry(dlg, w, h)
			rawLines, _ := a.overviewDialogBodyMessageLines(dlg, max(1, box.Width-2))
			dlg.bodyScroll = max(0, len(rawLines)-max(1, box.Height-2))
		}
		return
	}
	_, pane, ok := a.overviewDialogPane()
	if !ok {
		return
	}
	switch key {
	case "left", "h", "H", "shift-tab":
		dlg.clearNotice()
		dlg.model.MoveColumn(-1)
	case "right", "l", "L", "tab":
		dlg.clearNotice()
		dlg.model.MoveColumn(1)
	case "up", "k", "K":
		dlg.clearNotice()
		pane.moveTask(-1)
	case "down", "j", "J":
		dlg.clearNotice()
		pane.moveTask(1)
	case "pgup", "ctrl-b":
		dlg.clearNotice()
		pane.pageFocus(-1)
	case "pgdn", "ctrl-f":
		dlg.clearNotice()
		pane.pageFocus(1)
	case "home":
		dlg.clearNotice()
		dlg.model.MoveFocusEdge(false)
	case "end":
		dlg.clearNotice()
		dlg.model.MoveFocusEdge(true)
	}
}

func (a *App) handleOverviewDialogClick(x, y int) {
	st := a.Overview
	if st == nil || st.dialog == nil {
		return
	}
	dlg := st.dialog
	box, pane, ok := a.overviewDialogPane()
	if !ok {
		return
	}
	if !box.contains(x, y) {
		if st.switching == nil {
			a.closeOverviewDialog()
		}
		return
	}
	if !dlg.hasTaskBoard() {
		return
	}
	if state := pane.hitColumnStrip(x, y); state != "" {
		dlg.clearNotice()
		dlg.model.FocusState(state)
		return
	}
	hit := pane.hitBoard(x, y)
	if hit == nil {
		return
	}
	switch hit.Kind {
	case "nav":
		dlg.clearNotice()
		dlg.model.MoveColumn(hit.Delta)
	case "column":
		dlg.clearNotice()
		dlg.model.FocusState(hit.State)
	case "task":
		dlg.clearNotice()
		dlg.model.SelectTaskIndex(hit.State, hit.Index)
	}
}

func (a *App) handleOverviewDialogMouse(x, y, bstate int) {
	st := a.Overview
	if st == nil || st.dialog == nil || st.switching != nil {
		return
	}
	dlg := st.dialog
	if delta := mouseWheelDelta(bstate); delta != 0 {
		box, pane, ok := a.overviewDialogPane()
		if ok && box.contains(x, y) {
			if dlg.hasTaskBoard() {
				dlg.clearNotice()
				pane.scrollAt(x, y, delta)
			} else {
				a.scrollOverviewDialogMessage(delta)
			}
		}
		return
	}
	if mouseLeftPressed(bstate) {
		dlg.mouseDown = true
		dlg.mouseDownX = x
		dlg.mouseDownY = y
		return
	}
	if mouseButton1Released(bstate) {
		pressed := dlg.mouseDown
		downX, downY := dlg.mouseDownX, dlg.mouseDownY
		dlg.mouseDown = false
		if pressed && x == downX && y == downY {
			a.handleOverviewDialogClick(x, y)
		}
		return
	}
	if mouseLeftClicked(bstate) {
		dlg.mouseDown = false
		a.handleOverviewDialogClick(x, y)
	}
}
