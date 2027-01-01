package tui

import (
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

type boardRect struct {
	X, Y          int
	Width, Height int
}

type boardPaneSelection struct {
	Active bool
	Anchor *mouseSel
	Cursor *mouseSel
}

type boardPane struct {
	Model          *BoardModel
	States         []string
	Rect           boardRect
	Columns        int
	MinColumnWidth int
	Compact        bool
	Single         bool
	AgentStatus    func(Task) (agentStatus, bool)
	Context        pageContext
	Glyphs         map[string]string
	Selection      *boardPaneSelection
}

func (p boardPane) states() []string {
	if p.States != nil {
		return slices.Clone(p.States)
	}
	if p.Model != nil {
		return p.Model.States()
	}
	return nil
}

func (p boardPane) currentState(states []string) string {
	if len(states) == 0 {
		return ""
	}
	if p.Model != nil {
		if p.Model.focusedState != "" && slices.Contains(states, p.Model.focusedState) {
			return p.Model.focusedState
		}
		if current := p.Model.CurrentState(); slices.Contains(states, current) {
			return current
		}
	}
	return states[0]
}

func (p boardPane) focusState(state string) bool {
	if p.Model == nil || !slices.Contains(p.states(), state) {
		return false
	}
	if !p.Model.FocusState(state) {
		p.Model.focusedState = state
	}
	return true
}

func (p boardPane) glyph(key, fallback string) string {
	if p.Glyphs != nil {
		if value := p.Glyphs[key]; value != "" {
			return value
		}
	}
	return fallback
}

func (p boardPane) columnStripVisible() bool {
	return p.Rect.Width > 0 && p.Rect.Width <= columnStripMaxWidth && p.Rect.Height >= 3
}

func (p boardPane) bodyHeight() int {
	return max(1, p.Rect.Height-2)
}

func (p boardPane) visibleStates(states []string, visibleCount int) []string {
	if len(states) == 0 {
		return nil
	}
	visibleCount = min(max(visibleCount, 1), len(states))
	currentIndex := max(0, slices.Index(states, p.currentState(states)))
	offset := 0
	if p.Model != nil {
		offset = p.Model.ColumnOffset
	}
	if currentIndex < offset {
		offset = currentIndex
	} else if currentIndex >= offset+visibleCount {
		offset = currentIndex - visibleCount + 1
	}
	offset = min(max(offset, 0), max(0, len(states)-visibleCount))
	if p.Model != nil {
		p.Model.ColumnOffset = offset
	}
	return slices.Clone(states[offset:min(offset+visibleCount, len(states))])
}

func (p boardPane) layout() []boardLayout {
	if p.Model == nil || p.Rect.Width < 1 || p.Rect.Height < 1 {
		return nil
	}
	states := p.states()
	if len(states) == 0 {
		return nil
	}
	visualCount := visibleColumnCount(p.Rect.Width, len(states), p.Single, p.Columns, p.MinColumnWidth)
	desired := effectiveDesiredColumns(len(states), p.Columns)
	compact := p.Compact && !p.Single && visualCount < desired
	if !compact {
		visible := p.visibleStates(states, visualCount)
		return p.buildLayout(visible, visualCount, false)
	}

	current := p.currentState(states)
	currentIndex := max(0, slices.Index(states, current))
	for offset := 0; ; offset++ {
		layout := p.buildLayout(states[offset:], visualCount, true)
		if offset == currentIndex || layoutContainsState(layout, current) {
			p.Model.ColumnOffset = offset
			return layout
		}
	}
}

func (p boardPane) buildLayout(states []string, visualCount int, compact bool) []boardLayout {
	visualCount = min(visualCount, len(states))
	if visualCount < 1 {
		return nil
	}
	geometry := columnGeometry(p.Rect.Width, visualCount)
	tabs := p.columnStripVisible()
	areaTop := p.Rect.Y
	areaHeight := p.Rect.Height
	if tabs {
		areaTop = p.Rect.Y + 1
		areaHeight = max(1, p.Rect.Height-1)
	}
	if !compact {
		visible := states[:visualCount]
		bodyHeight := p.bodyHeight()
		layout := make([]boardLayout, len(visible))
		for index, state := range visible {
			layout[index] = boardLayout{
				State: state, X: p.Rect.X + geometry[index].X, Y: areaTop,
				Width: geometry[index].Width, Height: areaHeight, BodyHeight: bodyHeight,
				VisualColumn: index, HasSeparator: geometry[index].HasSeparator, SkipTop: tabs,
				FirstVisual: index == 0, LastVisual: index == len(visible)-1,
			}
		}
		return layout
	}

	layout := make([]boardLayout, 0, len(states))
	cursor := 0
	for visual := range visualCount {
		remainingColumns := visualCount - visual - 1
		group := []string{states[cursor]}
		minimums := []int{panelMinimumHeight(p.Model, states[cursor], tabs)}
		minimumTotal := minimums[0]
		cursor++
		for cursor < len(states) && len(states)-cursor > remainingColumns {
			minimum := panelMinimumHeight(p.Model, states[cursor], false)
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
				State: state, X: p.Rect.X + geometry[visual].X, Y: y,
				Width: geometry[visual].Width, Height: heights[index], BodyHeight: max(1, heights[index]-chrome),
				VisualColumn: visual, HasSeparator: geometry[visual].HasSeparator, SkipTop: skipTop,
				FirstVisual: visual == 0, LastVisual: visual == visualCount-1,
			})
			y += heights[index]
		}
	}
	return layout
}

func (p boardPane) minHeight(maxHeight int) int {
	if maxHeight <= 0 || p.Model == nil || p.Rect.Width < 1 {
		return max(0, maxHeight)
	}
	states := p.states()
	if len(states) == 0 {
		return 0
	}
	visualCount := visibleColumnCount(p.Rect.Width, len(states), p.Single, p.Columns, p.MinColumnWidth)
	desired := effectiveDesiredColumns(len(states), p.Columns)
	compact := p.Compact && !p.Single && visualCount < desired
	if !compact && visualCount < len(states) {
		return maxHeight
	}
	const start = 3
	if start > maxHeight {
		return maxHeight
	}
	probe := p
	for height := start; height <= maxHeight; height++ {
		probe.Rect.Height = height
		layout := probe.buildLayout(states, visualCount, compact)
		if len(layout) != len(states) {
			continue
		}
		fits := true
		for _, panel := range layout {
			if panel.BodyHeight < columnBodyLines(p.Model, panel.State) {
				fits = false
				break
			}
		}
		if fits {
			return height
		}
	}
	return maxHeight
}

func (p boardPane) agentStatus(task Task) (agentStatus, bool) {
	if p.AgentStatus == nil {
		return agentStatus{}, false
	}
	return p.AgentStatus(task)
}

func (p boardPane) agentMarkText(task Task) string {
	status, ok := p.agentStatus(task)
	if !ok {
		return ""
	}
	return agentClassGlyphs[status.class] + " "
}

func (p boardPane) renderAgentMark(pal palette, task Task, body string, style lipgloss.Style) (string, bool) {
	status, ok := p.agentStatus(task)
	if !ok {
		return "", false
	}
	glyph := agentClassGlyphs[status.class]
	rest, found := strings.CutPrefix(body, glyph)
	if !found {
		return "", false
	}
	mark := style.Foreground(agentClassColor(pal, status.class)).Bold(true)
	return mark.Render(glyph) + style.Render(rest), true
}

func (p boardPane) blockedCount(tasks []Task) int {
	count := 0
	for _, task := range tasks {
		if status, ok := p.agentStatus(task); ok && status.class == agentBlocked {
			count++
		}
	}
	return count
}

func (p boardPane) countBadge(tasks []Task) string {
	badge := itoa(len(tasks))
	if blocked := p.blockedCount(tasks); blocked > 0 {
		badge += " " + agentClassGlyphs[agentBlocked] + itoa(blocked)
	}
	return badge
}

func (p boardPane) cardMetaLine(task Task, width int) string {
	label := p.Context.shortAssessmentLabel(task)
	suffix := label
	if prefix := shortTypeLabel(task.Type); prefix != "" {
		suffix = prefix + "/" + label
	}
	dot := " " + p.glyph("dot", "·") + " "
	stamp := compactTime(orDash(task.Time))
	owner := executionLabel(task)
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

func (p boardPane) cardLines(task Task, contentWidth int) []string {
	title := task.Title
	if title == "" {
		title = task.TaskID
	}
	lines := []string{
		clipText(p.agentMarkText(task)+title, contentWidth),
		clipText(task.TaskID, contentWidth),
		clipText(p.cardMetaLine(task, contentWidth), contentWidth),
	}
	if cardHasStatusLine(task) {
		lines = append(lines, clipText(cardFlowStatusText(task.Flow), contentWidth))
	}
	return lines
}

func (p boardPane) renderCard(pal palette, state string, task Task, contentWidth int, focused bool) []string {
	selected := focused && task.TaskID != "" && p.Model.SelectedIDs[state] == task.TaskID
	card := p.cardLines(task, contentWidth)
	out := make([]string, 0, len(card))
	for offset, text := range card {
		style := cardStyle(pal, state, offset, selected)
		var spans [][2]int
		if p.Selection != nil && p.Selection.Active && p.Selection.Anchor != nil && p.Selection.Cursor != nil &&
			p.Selection.Anchor.Kind == "board" && p.Selection.Anchor.TaskID == task.TaskID {
			spans = selectionSpansForLine(offset, text, [2]int{p.Selection.Anchor.Line, p.Selection.Anchor.Col}, [2]int{p.Selection.Cursor.Line, p.Selection.Cursor.Col}, false, true)
		}
		if len(spans) > 0 {
			style = styleFor("select", pal)
		}
		body := padLine(clipText(text, contentWidth), contentWidth) + " "
		rendered := style.Render(" " + body)
		if offset == 0 && len(spans) == 0 {
			if marked, ok := p.renderAgentMark(pal, task, body, style); ok {
				rendered = style.Render(" ") + marked
			}
		}
		out = append(out, rendered)
	}
	return out
}

func (p boardPane) renderColumnPanel(pal palette, col boardLayout, visibleStates int) string {
	width := col.Width
	states := p.states()
	focused := col.State == p.currentState(states)
	tasks, scroll := columnWindow(p.Model, col.State, col.BodyHeight)

	label := p.Context.stateLabel(col.State)
	single := p.Single || (col.FirstVisual && col.LastVisual && len(states) > 1)
	moreLeft := p.Model.ColumnOffset > 0
	moreRight := p.Model.ColumnOffset+visibleStates < len(states)
	showLeft := (single || col.FirstVisual) && moreLeft
	showRight := (single || col.LastVisual) && moreRight
	if single && len(states) > 1 {
		showLeft, showRight = true, true
	}

	var lines []string
	if !col.SkipTop {
		lines = append(lines, renderPanelTop(pal, p.glyph("left", "‹"), p.glyph("right", "›"), col.State, label, p.countBadge(tasks), width, focused, showLeft, showRight))
	}
	contentWidth := max(1, width-panelChrome)
	body := make([]string, 0, col.BodyHeight)
	if len(tasks) == 0 {
		if col.BodyHeight > 1 {
			body = append(body, "")
		}
		body = append(body, styleFor("dim", pal).Render(centerText(p.Context.Empty, width-2)))
	} else {
		total := columnTotalRows(tasks)
		end := min(scroll+col.BodyHeight, total)
		base := 0
		for _, task := range tasks {
			slot := cardLineCount(task) + 1
			if base >= end {
				break
			}
			if base+slot > scroll {
				card := p.renderCard(pal, col.State, task, contentWidth, focused)
				card = append(card, "")
				from := max(0, scroll-base)
				to := min(end-base, len(card))
				if from < to {
					body = append(body, card[from:to]...)
				}
			}
			base += slot
		}
	}
	for i := range col.BodyHeight {
		content := ""
		if i < len(body) {
			content = body[i]
		}
		lines = append(lines, renderPanelRow(pal, col.State, content, width, focused))
	}
	lines = append(lines, renderPanelBottom(pal, col.State, width, focused))
	return strings.Join(lines, "\n")
}

func (p boardPane) columnTabOverflow(layout []boardLayout) (bool, bool) {
	if p.Model == nil || p.Rect.Width < 3 || len(layout) == 0 {
		return false, false
	}
	states := p.states()
	moreLeft := p.Model.ColumnOffset > 0
	moreRight := p.Model.ColumnOffset+len(layout) < len(states)
	if !moreLeft && !moreRight {
		return false, false
	}
	leftPanel := slices.ContainsFunc(layout, func(panel boardLayout) bool {
		return !panel.SkipTop && (p.Single || panel.FirstVisual)
	})
	rightPanel := slices.ContainsFunc(layout, func(panel boardLayout) bool {
		return !panel.SkipTop && (p.Single || panel.LastVisual)
	})
	return moreLeft && !leftPanel, moreRight && !rightPanel
}

func (p boardPane) columnTabCellsWithOverflow(showLeft, showRight bool) []columnTabCell {
	if p.Rect.Width < 1 || p.Model == nil {
		return nil
	}
	states := p.states()
	if len(states) == 0 {
		return nil
	}
	leftW := 0
	if showLeft {
		leftW = displayWidth(p.glyph("left", "‹"))
	}
	rightW := 0
	if showRight {
		rightW = displayWidth(p.glyph("right", "›"))
	}
	availWidth := p.Rect.Width - leftW - rightW
	if availWidth < 1 {
		leftW, rightW = 0, 0
		availWidth = p.Rect.Width
	}
	current := p.currentState(states)
	labels := make([]string, len(states))
	counts := make([]int, len(states))
	badges := make([]string, len(states))
	for i, state := range states {
		labels[i] = p.Context.stateLabel(state)
		tasks := p.Model.TasksFor(state)
		counts[i] = len(tasks)
		badges[i] = p.countBadge(tasks)
	}
	for measureTabLabels(states, labels, current, counts, badges) > availWidth {
		idle := longestIdleLabel(states, labels, current)
		if idle < 0 {
			break
		}
		labels[idle] = trimLastRune(labels[idle])
	}
	cells := make([]columnTabCell, 0, len(states))
	x := p.Rect.X + leftW
	limit := x + availWidth
	prevSelected := false
	for i, state := range states {
		selected := state == current
		text := columnTabSegment(labels[i], selected, i, prevSelected, counts[i], badges[i])
		w := displayWidth(text)
		if x+w > limit {
			remain := limit - x
			if remain < 1 {
				break
			}
			text = clipText(text, remain)
			w = displayWidth(text)
			if w < 1 {
				break
			}
		}
		cells = append(cells, columnTabCell{state: state, x: x, width: w, text: text, selected: selected})
		x += w
		prevSelected = selected
		if x >= limit {
			break
		}
	}
	return cells
}

func (p boardPane) columnTabCells() []columnTabCell {
	showLeft, showRight := p.columnTabOverflow(p.layout())
	return p.columnTabCellsWithOverflow(showLeft, showRight)
}

func (p boardPane) renderColumnTabs(pal palette, layout []boardLayout) string {
	showLeft, showRight := p.columnTabOverflow(layout)
	leftGlyph := p.glyph("left", "‹")
	rightGlyph := p.glyph("right", "›")
	leftW, rightW := 0, 0
	if showLeft {
		leftW = displayWidth(leftGlyph)
	}
	if showRight {
		rightW = displayWidth(rightGlyph)
	}
	availWidth := p.Rect.Width - leftW - rightW
	if availWidth < 1 {
		showLeft, showRight = false, false
		leftW, rightW = 0, 0
		availWidth = p.Rect.Width
	}
	cells := p.columnTabCellsWithOverflow(showLeft, showRight)
	parts := make([]string, 0, len(cells))
	for _, cell := range cells {
		if cell.selected {
			parts = append(parts, columnStripStyle(pal, cell.state, true).Render(cell.text))
			continue
		}
		parts = append(parts, styleFor("dim", pal).Render(cell.text))
	}
	middle := pal.fillLine(availWidth)
	if len(parts) > 0 {
		middle = padLineFill(strings.Join(parts, ""), availWidth, pal)
	}
	arrowStyle := panelBorderStyle(pal, p.currentState(p.states()), true)
	var out strings.Builder
	if showLeft {
		out.WriteString(arrowStyle.Render(leftGlyph))
	}
	out.WriteString(middle)
	if showRight {
		out.WriteString(arrowStyle.Render(rightGlyph))
	}
	return out.String()
}

func (p boardPane) render(pal palette) (string, int) {
	if p.Rect.Width < 1 || p.Rect.Height < 1 {
		return "", 0
	}
	layout := p.layout()
	tabs := p.columnStripVisible()
	columnHeight := p.Rect.Height
	if tabs {
		columnHeight = max(1, p.Rect.Height-1)
	}

	blocks := make([]string, 0, len(layout)*2)
	for start := 0; start < len(layout); {
		end := start + 1
		for end < len(layout) && layout[end].VisualColumn == layout[start].VisualColumn {
			end++
		}
		panels := make([]string, 0, end-start)
		for _, panel := range layout[start:end] {
			panels = append(panels, p.renderColumnPanel(pal, panel, len(layout)))
		}
		blocks = append(blocks, lipgloss.JoinVertical(lipgloss.Left, panels...))
		if layout[start].HasSeparator {
			blocks = append(blocks, pal.fillColumn(1, columnHeight))
		}
		start = end
	}
	board := padBlock(lipgloss.JoinHorizontal(lipgloss.Top, blocks...), p.Rect.Width, columnHeight, pal)
	if tabs {
		return lipgloss.JoinVertical(lipgloss.Left, p.renderColumnTabs(pal, layout), board), len(layout)
	}
	return board, len(layout)
}

func (p boardPane) hitColumnStrip(x, y int) string {
	if !p.columnStripVisible() || y != p.Rect.Y {
		return ""
	}
	for _, cell := range p.columnTabCells() {
		if cell.width > 0 && x >= cell.x && x < cell.x+cell.width {
			return cell.state
		}
	}
	return ""
}

func (p boardPane) hitColumnAt(x, y int) string {
	if x < p.Rect.X || x >= p.Rect.X+p.Rect.Width || y < p.Rect.Y || y >= p.Rect.Y+p.Rect.Height {
		return ""
	}
	if state := p.hitColumnStrip(x, y); state != "" {
		return state
	}
	for _, panel := range p.layout() {
		if x >= panel.X && x < panel.X+panel.Width && y >= panel.Y && y < panel.Y+panel.Height {
			return panel.State
		}
	}
	return ""
}

func (p boardPane) hitBoard(x, y int) *boardHit {
	layout := p.layout()
	if len(layout) == 0 {
		return nil
	}
	states := p.states()
	singleNav := p.Single || layout[len(layout)-1].VisualColumn == 0
	for _, panel := range layout {
		if x < panel.X || x >= panel.X+panel.Width || y < panel.Y || y >= panel.Y+panel.Height {
			continue
		}
		localX := x - panel.X
		if y == panel.Y && !panel.SkipTop && singleNav && len(states) > 1 {
			if localX <= 2 {
				return &boardHit{Kind: "nav", Delta: -1}
			}
			if localX >= max(0, panel.Width-3) {
				return &boardHit{Kind: "nav", Delta: 1}
			}
		}
		bodyStart := panel.Y
		if !panel.SkipTop {
			bodyStart++
		}
		if y >= bodyStart && y < bodyStart+panel.BodyHeight && panel.BodyHeight > 0 {
			tasks, scroll := columnWindow(p.Model, panel.State, panel.BodyHeight)
			row := scroll + y - bodyStart
			if index, line, ok := cardRowAt(tasks, row); ok {
				return &boardHit{Kind: "task", State: panel.State, Index: index, CardLine: line}
			}
		}
		return &boardHit{Kind: "column", State: panel.State}
	}
	return nil
}

func (p boardPane) cardHit(x, y int) *mouseSel {
	hit := p.hitBoard(x, y)
	if hit == nil || hit.Kind != "task" {
		return nil
	}
	tasks := p.Model.TasksFor(hit.State)
	if hit.Index < 0 || hit.Index >= len(tasks) {
		return nil
	}
	panel := layoutPanelForState(p.layout(), hit.State)
	if panel == nil || x < panel.X || x >= panel.X+panel.Width {
		return nil
	}
	task := tasks[hit.Index]
	contentWidth := max(1, panel.Width-panelChrome)
	displayCol := x - panel.X - 2
	lines := p.cardLines(task, contentWidth)
	if len(lines) == 0 {
		return nil
	}
	lineInCard := min(max(hit.CardLine, 0), len(lines)-1)
	return &mouseSel{
		Kind: "board", TaskID: task.TaskID, Line: lineInCard,
		Col: displayColumnToCharIndex(lines[lineInCard], max(0, displayCol)), ContentWidth: contentWidth,
	}
}

func (p boardPane) selectTaskIndex(state string, index int) bool {
	if !p.focusState(state) {
		return false
	}
	tasks := p.Model.TasksFor(state)
	if len(tasks) == 0 {
		p.Model.SelectedIDs[state] = ""
		return false
	}
	index = min(max(index, 0), len(tasks)-1)
	p.Model.SelectedIDs[state], p.Model.SelectedIndexes[state] = tasks[index].TaskID, index
	return true
}

func (p boardPane) moveFocusEdge(state string, last bool) {
	if p.Model == nil || !slices.Contains(p.states(), state) {
		return
	}
	index := 0
	if last {
		index = len(p.Model.TasksFor(state)) - 1
	}
	if !p.selectTaskIndex(state, index) {
		p.Model.SelectedIDs[state] = ""
	}
}

func (p boardPane) scrollAt(x, y, delta int) {
	if p.Model == nil || delta == 0 {
		return
	}
	states := p.states()
	if len(states) == 0 {
		return
	}
	state := p.currentState(states)
	if target := p.hitColumnAt(x, y); target != "" {
		p.focusState(target)
		state = target
	}
	tasks := p.Model.TasksFor(state)
	p.Model.ensureColumnFocus(state, tasks)
	p.selectTaskIndex(state, p.Model.SelectedIndexes[state]+delta)
}

func (p boardPane) moveTask(delta int) {
	if p.Model == nil || delta == 0 {
		return
	}
	state := p.currentState(p.states())
	if state == "" {
		return
	}
	if p.atPanelEdge(state, delta) {
		if next := p.stackedNeighbor(state, delta); next != "" {
			p.moveFocusEdge(next, delta < 0)
			return
		}
	}
	p.Model.ensureColumnFocus(state, p.Model.TasksFor(state))
	p.selectTaskIndex(state, p.Model.SelectedIndexes[state]+delta)
}

func (p boardPane) atPanelEdge(state string, delta int) bool {
	tasks := p.Model.TasksFor(state)
	p.Model.ensureColumnFocus(state, tasks)
	next := p.Model.SelectedIndexes[state] + delta
	return next < 0 || next >= len(tasks)
}

func (p boardPane) stackedNeighbor(state string, delta int) string {
	layout := p.layout()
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
		if len(p.Model.TasksFor(layout[index].State)) > 0 {
			return layout[index].State
		}
	}
	return ""
}

func (p boardPane) pageFocus(direction int) {
	if direction == 0 || p.Model == nil {
		return
	}
	state := p.currentState(p.states())
	if state == "" {
		return
	}
	body := p.bodyHeight()
	for _, panel := range p.layout() {
		if panel.State == state {
			body = panel.BodyHeight
			break
		}
	}
	tasks := p.Model.TasksFor(state)
	if len(tasks) == 0 {
		return
	}
	p.Model.ensureColumnFocus(state, tasks)
	current := p.Model.SelectedIndexes[state]
	next := min(max(0, current+direction*pageStep(tasks, current, direction, body)), len(tasks)-1)
	p.selectTaskIndex(state, next)
	scroll := p.Model.Scrolls[state] + cardStartRow(tasks, next) - cardStartRow(tasks, current)
	p.Model.Scrolls[state] = max(0, min(scroll, columnTotalRows(tasks)-max(body, 1)))
}
