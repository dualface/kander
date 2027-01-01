package tui

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const (
	overviewCurrentMarker = "●"
	overviewPinnedMarker  = "★"
)

type overviewSortBarHit struct {
	mode  overviewSortMode
	start int
	end   int
	label string
}

func sanitizeOverviewText(text string) string {
	plain := ansi.Strip(text)
	plain = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' || unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, plain)
	return strings.Join(strings.Fields(plain), " ")
}

func overviewSortModeLabel(mode overviewSortMode, short bool) string {
	if short {
		switch mode {
		case overviewSortUnstarted:
			return t("tui.overview_sort_unstarted_short")
		case overviewSortRecent:
			return t("tui.overview_sort_recent_short")
		case overviewSortName:
			return t("tui.overview_sort_name_short")
		default:
			return t("tui.overview_sort_in_flight_short")
		}
	}
	switch mode {
	case overviewSortUnstarted:
		return t("tui.overview_sort_unstarted")
	case overviewSortRecent:
		return t("tui.overview_sort_recent")
	case overviewSortName:
		return t("tui.overview_sort_name")
	default:
		return t("tui.overview_sort_in_flight")
	}
}

func buildOverviewSortBarVariant(prefix string, active overviewSortMode, short bool, gap int) (int, []overviewSortBarHit) {
	cursor := displayWidth(prefix)
	hits := make([]overviewSortBarHit, 0, len(overviewSortModes))
	for i, mode := range overviewSortModes {
		if i > 0 {
			cursor += gap
		}
		label := overviewSortModeLabel(mode, short)
		if mode == active {
			label = "[" + label + "]"
		}
		w := displayWidth(label)
		hits = append(hits, overviewSortBarHit{
			mode:  mode,
			start: cursor,
			end:   cursor + w,
			label: label,
		})
		cursor += w
	}
	return cursor, hits
}

func layoutOverviewSortBar(width int, active overviewSortMode) (string, []overviewSortBarHit) {
	if !isValidOverviewSortMode(active) {
		active = overviewSortInFlight
	}
	fullPrefix := " " + t("tui.overview_sort_label") + " "
	variants := []struct {
		prefix string
		short  bool
		gap    int
	}{
		{fullPrefix, false, 2},
		{fullPrefix, false, 1},
		{fullPrefix, true, 1},
		{" ", true, 1},
	}
	chosenPrefix := variants[len(variants)-1].prefix
	var chosenHits []overviewSortBarHit
	for _, v := range variants {
		total, hits := buildOverviewSortBarVariant(v.prefix, active, v.short, v.gap)
		chosenPrefix = v.prefix
		chosenHits = hits
		if total <= width {
			break
		}
	}
	clipped := make([]overviewSortBarHit, 0, len(chosenHits))
	for _, hit := range chosenHits {
		if hit.start >= width {
			break
		}
		hit.end = min(width, hit.end)
		if hit.end > hit.start {
			clipped = append(clipped, hit)
		}
	}
	return chosenPrefix, clipped
}

func hitOverviewSortBar(width, x int, active overviewSortMode) (overviewSortMode, bool) {
	_, hits := layoutOverviewSortBar(width, active)
	for _, hit := range hits {
		if x >= hit.start && x < hit.end {
			return hit.mode, true
		}
	}
	return "", false
}

func (a *App) renderOverviewView() string {
	h, w := a.size()
	p := themePalette(a.themeName())
	st := a.Overview
	if st == nil {
		return a.renderBoardView()
	}
	header := a.renderOverviewHeader(p, st, w)
	if h < minBoardHeight || w < 12 {
		body := styleFor("bold", p).Render(padLine(clipText(a.Context.TooSmall, w), w))
		footerText := t("tui.overview_footer_hint_short")
		switch {
		case st.switching != nil:
			footerText = t("tui.overview_switching", st.switching.name)
		case st.notice != "":
			footerText = st.notice
		}
		base := lipgloss.JoinVertical(lipgloss.Left,
			header,
			padBlock(body, w, max(1, h-2), p),
			styleFor("footer", p).Render(padLine(" "+clipText(footerText, max(0, w-1)), w)),
		)
		if st.dialog != nil {
			box, popup := a.renderOverviewDialog(p, st, w, h)
			base = overlay(base, popup, box.X, box.Y, p)
		}
		return base
	}

	bodyHeight := a.overviewBodyHeight()
	grid := a.currentOverviewGrid()
	maxScroll := max(0, grid.totalRows-bodyHeight)
	st.scroll = min(max(st.scroll, 0), maxScroll)

	summaryWidth := max(1, w-2)
	summaryLine := padLineFill(panelPad(p, a.renderOverviewSummary(p, st, summaryWidth)), w, p)
	sortLine := a.renderOverviewSortBar(p, w)
	bodyLines := a.renderOverviewBody(p, st, grid, w, bodyHeight)

	base := lipgloss.JoinVertical(lipgloss.Left,
		header,
		summaryLine,
		sortLine,
		strings.Join(bodyLines, "\n"),
		a.renderOverviewFooter(p, st, grid, bodyHeight, w),
	)
	if st.dialog != nil {
		box, popup := a.renderOverviewDialog(p, st, w, h)
		base = overlay(base, popup, box.X, box.Y, p)
	}
	return base
}

func (a *App) renderOverviewHeader(p palette, st *overviewState, w int) string {
	left := " " + t("tui.overview_title")
	right := ""
	switch {
	case st.loading && !st.hasSnapshot:
		right = t("tui.overview_loading_badge") + " "
	case st.loading && st.hasSnapshot:
		stamp := "-"
		if !st.snapshot.GeneratedAt.IsZero() {
			stamp = st.snapshot.GeneratedAt.Local().Format("15:04:05")
		}
		right = t("tui.overview_refreshing_badge") + "  " + a.Context.Updated + " " + stamp + " "
	case st.hasSnapshot:
		stamp := "-"
		if !st.snapshot.GeneratedAt.IsZero() {
			stamp = st.snapshot.GeneratedAt.Local().Format("15:04:05")
		}
		right = a.Context.Updated + " " + stamp + " "
	}
	leftWidth, rightWidth := displayWidth(left), displayWidth(right)
	if leftWidth+rightWidth > w {
		right = clipText(right, max(0, w-leftWidth-1))
		rightWidth = displayWidth(right)
	}
	gap := max(0, w-min(w, leftWidth)-rightWidth)
	return styleFor("title", p).Render(padLine(clipText(left, w)+strings.Repeat(" ", gap)+right, w))
}

func (a *App) renderOverviewSortBar(p palette, width int) string {
	active := a.overviewPrefs.Sort
	if !isValidOverviewSortMode(active) {
		active = overviewSortInFlight
	}
	prefix, hits := layoutOverviewSortBar(width, active)
	var out strings.Builder
	clippedPrefix := clipText(prefix, width)
	out.WriteString(styleFor("dim", p).Render(clippedPrefix))
	used := displayWidth(clippedPrefix)
	activeStyle := p.ink(p.Accent).Bold(true)
	inactiveStyle := styleFor("dim", p)
	for _, hit := range hits {
		if hit.start > used {
			out.WriteString(p.fillLine(hit.start - used))
			used = hit.start
		}
		avail := width - used
		if avail <= 0 {
			break
		}
		text := clipText(hit.label, avail)
		if hit.mode == active {
			out.WriteString(activeStyle.Render(text))
		} else {
			out.WriteString(inactiveStyle.Render(text))
		}
		used += displayWidth(text)
	}
	if used < width {
		out.WriteString(p.fillLine(width - used))
	}
	return out.String()
}

type styledOverviewSeg struct {
	plain string
	style lipgloss.Style
}

func styledOverviewSegsWidth(segs []styledOverviewSeg, sepW int) int {
	total := 0
	for i, seg := range segs {
		if i > 0 {
			total += sepW
		}
		total += displayWidth(seg.plain)
	}
	return total
}

func renderStyledOverviewSegs(p palette, width int, segs []styledOverviewSeg, sepPlain string) string {
	if width <= 0 || len(segs) == 0 {
		return ""
	}
	sepW := displayWidth(sepPlain)
	sepStyled := styleFor("dim", p).Render(sepPlain)

	var out strings.Builder
	used := 0
	for i, seg := range segs {
		w := displayWidth(seg.plain)
		if i == 0 {
			if w > width {
				clipped := clipText(seg.plain, width)
				out.WriteString(seg.style.Render(clipped))
				used = displayWidth(clipped)
				break
			}
			out.WriteString(seg.style.Render(seg.plain))
			used += w
			continue
		}
		if used+sepW+w <= width {
			out.WriteString(sepStyled)
			out.WriteString(seg.style.Render(seg.plain))
			used += sepW + w
			continue
		}
		remain := width - used - sepW
		if remain >= 4 && i <= 2 {
			clipped := clipText(seg.plain, remain)
			out.WriteString(sepStyled)
			out.WriteString(seg.style.Render(clipped))
			used += sepW + displayWidth(clipped)
		}
		break
	}
	if used < width {
		out.WriteString(p.fillLine(width - used))
	}
	return out.String()
}

func (a *App) renderOverviewSummary(p palette, st *overviewState, width int) string {
	if !st.hasSnapshot {
		if st.loading {
			return styleFor("dim", p).Render(padLine(clipText(t("tui.overview_loading"), width), width))
		}
		if st.err != "" {
			return styleFor("popup-warn", p).Render(padLine(clipText(t("tui.overview_list_failed", st.err), width), width))
		}
		return p.fillLine(width)
	}

	backlogStyle := p.ink(stateColor(p, "backlog")).Bold(true)
	todoStyle := p.ink(stateColor(p, "todo")).Bold(true)
	workStyle := p.ink(stateColor(p, "working")).Bold(true)
	revStyle := p.ink(stateColor(p, "review")).Bold(true)
	warnStyle := styleFor("popup-warn", p)
	dimStyle := styleFor("dim", p)

	fullSegs := []styledOverviewSeg{
		{plain: t("tui.overview_summary_projects", itoa(len(st.snapshot.Projects))), style: dimStyle},
		{plain: a.Context.stateLabel("backlog") + " " + itoa(st.snapshot.BacklogCount), style: backlogStyle},
		{plain: a.Context.stateLabel("todo") + " " + itoa(st.snapshot.TodoCount), style: todoStyle},
		{plain: a.Context.stateLabel("working") + " " + itoa(st.snapshot.WorkingCount), style: workStyle},
		{plain: a.Context.stateLabel("review") + " " + itoa(st.snapshot.ReviewCount), style: revStyle},
	}
	if st.snapshot.FailedCount > 0 {
		fullSegs = append(fullSegs, styledOverviewSeg{
			plain: t("tui.overview_summary_incomplete", itoa(st.snapshot.FailedCount)),
			style: warnStyle,
		})
	}
	if st.err != "" {
		fullSegs = append(fullSegs, styledOverviewSeg{
			plain: t("tui.overview_summary_stale"),
			style: warnStyle,
		})
	}

	const sepDot = " · "
	sepDotW := displayWidth(sepDot)
	if styledOverviewSegsWidth(fullSegs, sepDotW) <= width {
		return renderStyledOverviewSegs(p, width, fullSegs, sepDot)
	}

	compactSegs := []styledOverviewSeg{
		{plain: t("tui.overview_summary_projects", itoa(len(st.snapshot.Projects))), style: dimStyle},
		{plain: t("tui.overview_backlog_short") + itoa(st.snapshot.BacklogCount), style: backlogStyle},
		{plain: t("tui.overview_todo_short") + itoa(st.snapshot.TodoCount), style: todoStyle},
		{plain: t("tui.overview_working_short") + itoa(st.snapshot.WorkingCount), style: workStyle},
		{plain: t("tui.overview_review_short") + itoa(st.snapshot.ReviewCount), style: revStyle},
	}
	if st.snapshot.FailedCount > 0 {
		compactSegs = append(compactSegs, styledOverviewSeg{plain: "!" + itoa(st.snapshot.FailedCount), style: warnStyle})
	}
	if st.err != "" {
		compactSegs = append(compactSegs, styledOverviewSeg{plain: "!", style: warnStyle})
	}
	if styledOverviewSegsWidth(compactSegs, 1) <= width {
		return renderStyledOverviewSegs(p, width, compactSegs, " ")
	}

	tightSegs := []styledOverviewSeg{
		{plain: t("tui.overview_projects_short", itoa(len(st.snapshot.Projects))), style: dimStyle},
		{plain: t("tui.overview_backlog_short") + itoa(st.snapshot.BacklogCount), style: backlogStyle},
		{plain: t("tui.overview_todo_short") + itoa(st.snapshot.TodoCount), style: todoStyle},
		{plain: t("tui.overview_working_short") + itoa(st.snapshot.WorkingCount), style: workStyle},
		{plain: t("tui.overview_review_short") + itoa(st.snapshot.ReviewCount), style: revStyle},
	}
	if st.snapshot.FailedCount > 0 {
		tightSegs = append(tightSegs, styledOverviewSeg{plain: "!" + itoa(st.snapshot.FailedCount), style: warnStyle})
	}
	if st.err != "" {
		tightSegs = append(tightSegs, styledOverviewSeg{plain: "!", style: warnStyle})
	}
	if styledOverviewSegsWidth(tightSegs, 1) <= width {
		return renderStyledOverviewSegs(p, width, tightSegs, " ")
	}
	if styledOverviewSegsWidth(tightSegs, 0) <= width {
		return renderStyledOverviewSegs(p, width, tightSegs, "")
	}

	numericSegs := []styledOverviewSeg{
		{plain: itoa(len(st.snapshot.Projects)), style: dimStyle},
		{plain: " ", style: dimStyle},
		{plain: itoa(st.snapshot.BacklogCount), style: backlogStyle},
		{plain: "/", style: dimStyle},
		{plain: itoa(st.snapshot.TodoCount), style: todoStyle},
		{plain: "/", style: dimStyle},
		{plain: itoa(st.snapshot.WorkingCount), style: workStyle},
		{plain: "/", style: dimStyle},
		{plain: itoa(st.snapshot.ReviewCount), style: revStyle},
	}
	if st.snapshot.FailedCount > 0 {
		numericSegs = append(numericSegs,
			styledOverviewSeg{plain: " ", style: dimStyle},
			styledOverviewSeg{plain: "!" + itoa(st.snapshot.FailedCount), style: warnStyle},
		)
	}
	if st.err != "" {
		numericSegs = append(numericSegs,
			styledOverviewSeg{plain: " ", style: dimStyle},
			styledOverviewSeg{plain: "!", style: warnStyle},
		)
	}
	return renderStyledOverviewSegs(p, width, numericSegs, "")
}

func overviewProjectPanelState(proj OverviewProject) string {
	if proj.Err == "" && overviewProjectInFlight(proj) > 0 {
		return "working"
	}
	return "archived"
}

func overviewProjectBadge(pinned bool) string {
	if pinned {
		return overviewPinnedMarker
	}
	return ""
}

func overviewProjectLabel(proj OverviewProject, width int, badge string) string {
	name := sanitizeOverviewText(proj.Name)
	prefix := ""
	if proj.Current {
		prefix = overviewCurrentMarker + " "
	}
	overhead := 6
	if badge != "" {
		overhead = 7 + displayWidth(badge)
	}
	maxLabel := max(1, width-overhead)
	prefixW := displayWidth(prefix)
	if !proj.Current && proj.LocalRoot == "" {
		nameWidth := displayWidth(name)
		fullTag := sanitizeOverviewText(t("tui.overview_project_unregistered"))
		if fullTag != "" {
			fullSuffix := " [" + fullTag + "]"
			avail := maxLabel - prefixW - displayWidth(fullSuffix)
			if avail >= min(nameWidth, 6) && avail >= 1 {
				return prefix + clipText(name, avail) + fullSuffix
			}
		}
		shortTag := sanitizeOverviewText(t("tui.overview_project_unregistered_short"))
		if shortTag != "" {
			shortSuffix := " [" + shortTag + "]"
			avail := maxLabel - prefixW - displayWidth(shortSuffix)
			if avail >= min(nameWidth, 4) && avail >= 1 {
				return prefix + clipText(name, avail) + shortSuffix
			}
		}
	}
	return prefix + clipText(name, max(1, maxLabel-prefixW))
}

func (a *App) renderOverviewGroupHeader(p palette, h overviewGridHeader, width int) string {
	var title string
	if h.pinned {
		title = t("tui.overview_group_pinned", itoa(h.count))
	} else {
		title = t("tui.overview_group_other", itoa(h.count))
	}
	prefix := " " + title + " "
	clipped := clipText(prefix, width)
	used := displayWidth(clipped)
	ruleCount := max(0, width-used)
	var out strings.Builder
	out.WriteString(styleFor("bold", p).Render(clipped))
	if ruleCount > 0 {
		out.WriteString(styleFor("dim", p).Render(strings.Repeat(borderHorizontal, ruleCount)))
	}
	return out.String()
}

func (a *App) renderOverviewCardLines(p palette, proj OverviewProject, width int, focused, pinned bool) [overviewCardHeight]string {
	state := overviewProjectPanelState(proj)
	badge := overviewProjectBadge(pinned)
	label := overviewProjectLabel(proj, width, badge)
	contentWidth := max(1, width-panelDetailChrome)

	var row1, row2 string
	if proj.Err != "" {
		row1 = a.renderOverviewFailedRow(p, proj, contentWidth)
		row2 = styleFor("dim", p).Render(padLine(clipText(t("tui.overview_card_retry_hint"), contentWidth), contentWidth))
	} else {
		row1, row2 = a.renderOverviewCountRows(p, proj, contentWidth)
	}

	return [overviewCardHeight]string{
		a.panelTop(p, state, label, badge, width, focused, false, false),
		a.panelRow(p, state, panelPad(p, row1), width, focused),
		a.panelRow(p, state, panelPad(p, row2), width, focused),
		a.panelBottom(p, state, width, focused),
	}
}

func formatOverviewCountCell(p palette, label, state string, count int, blockedCount, colWidth, labelW, countW int) string {
	if colWidth <= 0 {
		return ""
	}
	countStr := itoa(count)
	blockedStr := ""
	if blockedCount > 0 {
		blockedStr = " !" + itoa(blockedCount)
	}
	suffixW := 1 + max(countW, displayWidth(countStr)) + displayWidth(blockedStr)
	availLabel := max(0, min(labelW, colWidth-suffixW))
	if colWidth-suffixW < availLabel {
		availLabel = max(0, colWidth-suffixW)
	}

	clippedLabel := ""
	if availLabel > 0 {
		clippedLabel = padLine(clipText(label, availLabel), availLabel)
	}
	paddedCount := strings.Repeat(" ", max(0, countW-displayWidth(countStr))) + countStr

	dimStyle := styleFor("dim", p)
	labelStyle := p.ink(p.Base)
	countStyle := p.ink(stateColor(p, state)).Bold(true)
	if count == 0 {
		labelStyle = dimStyle
		countStyle = dimStyle
	}

	var out strings.Builder
	used := 0
	if clippedLabel != "" {
		out.WriteString(labelStyle.Render(clippedLabel))
		used += displayWidth(clippedLabel)
	}
	if used < colWidth {
		out.WriteString(p.fillLine(1))
		used++
	}
	if used+displayWidth(paddedCount) <= colWidth {
		out.WriteString(countStyle.Render(paddedCount))
		used += displayWidth(paddedCount)
	} else if rem := colWidth - used; rem > 0 {
		clipped := clipText(countStr, rem)
		out.WriteString(countStyle.Render(clipped))
		used += displayWidth(clipped)
	}
	if blockedStr != "" && used < colWidth {
		rem := colWidth - used
		blockedText := blockedStr
		if displayWidth(blockedText) > rem {
			blockedText = clipText(blockedText, rem)
		}
		out.WriteString(p.ink(agentClassColor(p, agentBlocked)).Bold(true).Render(blockedText))
		used += displayWidth(blockedText)
	}
	if used < colWidth {
		out.WriteString(p.fillLine(colWidth - used))
	}
	return out.String()
}

func (a *App) renderOverviewCountRows(p palette, proj OverviewProject, width int) (string, string) {
	colGap := 1
	if width >= 32 {
		colGap = 2
	}
	leftW := (width - colGap) / 2
	rightW := width - colGap - leftW

	backlogLabel := a.Context.stateLabel("backlog")
	todoLabel := a.Context.stateLabel("todo")
	workingLabel := a.Context.stateLabel("working")
	reviewLabel := a.Context.stateLabel("review")

	leftCountW := max(3, max(displayWidth(itoa(proj.BacklogCount)), displayWidth(itoa(proj.TodoCount))))
	rightCountW := max(3, max(displayWidth(itoa(proj.WorkingCount)), displayWidth(itoa(proj.ReviewCount))))

	leftLabelW := min(max(displayWidth(backlogLabel), displayWidth(todoLabel)), max(1, leftW-1-leftCountW))
	blockedW := 0
	if proj.BlockedCount > 0 {
		blockedW = displayWidth(" !" + itoa(proj.BlockedCount))
	}
	rightMaxLabel := max(1, rightW-1-rightCountW-blockedW)
	rightLabelW := min(max(displayWidth(workingLabel), displayWidth(reviewLabel)), rightMaxLabel)
	reviewLabelW := min(max(displayWidth(workingLabel), displayWidth(reviewLabel)), max(1, rightW-1-rightCountW))
	if proj.BlockedCount > 0 && rightLabelW < reviewLabelW {
		reviewLabelW = rightLabelW
	}

	leftTop := formatOverviewCountCell(p, backlogLabel, "backlog", proj.BacklogCount, 0, leftW, leftLabelW, leftCountW)
	leftBottom := formatOverviewCountCell(p, todoLabel, "todo", proj.TodoCount, 0, leftW, leftLabelW, leftCountW)
	rightTop := formatOverviewCountCell(p, workingLabel, "working", proj.WorkingCount, proj.BlockedCount, rightW, rightLabelW, rightCountW)
	rightBottom := formatOverviewCountCell(p, reviewLabel, "review", proj.ReviewCount, 0, rightW, reviewLabelW, rightCountW)

	gap := p.fillLine(colGap)
	return leftTop + gap + rightTop, leftBottom + gap + rightBottom
}

func (a *App) renderOverviewBody(p palette, st *overviewState, grid overviewGrid, width, height int) []string {
	lines := make([]string, 0, height)
	msgWidth := max(1, width-2)
	switch {
	case !st.hasSnapshot && st.loading:
		if height > 1 {
			lines = append(lines, p.fillLine(width))
		}
		lines = append(lines, padLineFill(panelPad(p, styleFor("dim", p).Render(padLine(clipText(t("tui.overview_loading"), msgWidth), msgWidth))), width, p))
		if len(lines) < height {
			lines = append(lines, padLineFill(panelPad(p, styleFor("dim", p).Render(padLine(clipText(t("tui.overview_retry_hint"), msgWidth), msgWidth))), width, p))
		}
	case !st.hasSnapshot && st.err != "":
		if height > 1 {
			lines = append(lines, p.fillLine(width))
		}
		for _, wrapped := range wrapText(t("tui.overview_list_failed", st.err), msgWidth) {
			if len(lines) >= height {
				break
			}
			lines = append(lines, padLineFill(panelPad(p, styleFor("popup-warn", p).Render(padLine(wrapped, msgWidth))), width, p))
		}
		if len(lines) < height {
			lines = append(lines, p.fillLine(width))
		}
		for _, wrapped := range wrapText(t("tui.overview_retry_hint"), msgWidth) {
			if len(lines) >= height {
				break
			}
			lines = append(lines, padLineFill(panelPad(p, styleFor("dim", p).Render(padLine(wrapped, msgWidth))), width, p))
		}
	case st.hasSnapshot && len(st.snapshot.Projects) == 0:
		if height > 1 {
			lines = append(lines, p.fillLine(width))
		}
		lines = append(lines, padLineFill(panelPad(p, styleFor("dim", p).Render(padLine(clipText(t("tui.overview_no_projects"), msgWidth), msgWidth))), width, p))
		if len(lines) < height {
			lines = append(lines, padLineFill(panelPad(p, styleFor("dim", p).Render(padLine(clipText(t("tui.overview_retry_hint"), msgWidth), msgWidth))), width, p))
		}
	default:
		viewTop := st.scroll
		viewEnd := st.scroll + height

		rowCardCache := make(map[int][][overviewCardHeight]string)
		cardRowAt := func(contentRow int) ([]int, int, bool) {
			for _, indices := range grid.cardRows {
				if len(indices) == 0 {
					continue
				}
				firstCard := grid.cards[indices[0]]
				if contentRow >= firstCard.y && contentRow <= firstCard.end() {
					return indices, contentRow - firstCard.y, true
				}
				if firstCard.y > contentRow {
					break
				}
			}
			return nil, 0, false
		}

		for contentRow := viewTop; contentRow < viewEnd; contentRow++ {
			if header, ok := grid.headerAt(contentRow); ok {
				lines = append(lines, a.renderOverviewGroupHeader(p, header, width))
				continue
			}
			indices, offset, ok := cardRowAt(contentRow)
			if !ok {
				lines = append(lines, p.fillLine(width))
				continue
			}
			rowKey := grid.cards[indices[0]].row
			renderedRow, cached := rowCardCache[rowKey]
			if !cached {
				renderedRow = make([][overviewCardHeight]string, len(indices))
				for i, projIdx := range indices {
					proj := st.snapshot.Projects[projIdx]
					card := grid.cards[projIdx]
					focused := projIdx == st.selected
					pinned := a.overviewPrefs.isPinned(proj.ID)
					renderedRow[i] = a.renderOverviewCardLines(p, proj, card.width, focused, pinned)
				}
				rowCardCache[rowKey] = renderedRow
			}
			var line strings.Builder
			used := 0
			for i, projIdx := range indices {
				card := grid.cards[projIdx]
				if card.x > used {
					line.WriteString(p.fillLine(card.x - used))
					used = card.x
				}
				line.WriteString(renderedRow[i][offset])
				used += card.width
			}
			if used < width {
				line.WriteString(p.fillLine(width - used))
			}
			lines = append(lines, line.String())
		}
	}
	for len(lines) < height {
		lines = append(lines, p.fillLine(width))
	}
	return lines[:height]
}

func (a *App) renderOverviewFailedRow(p palette, proj OverviewProject, width int) string {
	failTag := t("tui.overview_project_failed")
	errText := sanitizeOverviewText(proj.Err)
	warnStyle := styleFor("popup-warn", p)
	dimStyle := styleFor("dim", p)

	failW := displayWidth(failTag)
	if failW > width {
		return warnStyle.Render(padLine(clipText(failTag, width), width))
	}
	var out strings.Builder
	out.WriteString(warnStyle.Render(failTag))
	used := failW
	remain := width - used
	if errText != "" && remain >= 6 {
		clippedErr := clipText(errText, remain-3)
		out.WriteString(dimStyle.Render(" · " + clippedErr))
		used += 3 + displayWidth(clippedErr)
	}
	if used < width {
		out.WriteString(p.fillLine(width - used))
	}
	return out.String()
}

func renderOverviewFooterMessage(footerStyle lipgloss.Style, left, right string, w int) string {
	if displayWidth(left)+displayWidth(right)+1 <= w {
		gap := w - displayWidth(left) - displayWidth(right)
		return footerStyle.Render(padLine(left+strings.Repeat(" ", gap)+right, w))
	}
	return footerStyle.Render(padLine(clipText(left, w), w))
}

func overviewNoticeCandidates(st *overviewState) []string {
	candidates := []string{st.notice}
	if st.noticeShort == "" {
		return candidates
	}
	if st.notice != sanitizeOverviewText(t("tui.overview_prefs_schema_unsupported")) {
		candidates = append(candidates, sanitizeOverviewText(t("tui.overview_prefs_save_failed_short", st.noticeShort)))
	}
	candidates = append(candidates, st.noticeShort)
	return candidates
}

func renderOverviewNoticeFooterWithRestart(footerStyle lipgloss.Style, candidates []string, restart autoRestartStatusText, w int) string {
	banners := []string{restart.full + " ", restart.short + " "}
	for _, candidate := range candidates {
		left := " " + candidate
		for _, right := range banners {
			if displayWidth(left)+1+displayWidth(right) <= w {
				gap := w - displayWidth(left) - displayWidth(right)
				return footerStyle.Render(padLine(left+strings.Repeat(" ", gap)+right, w))
			}
		}
	}
	for _, candidate := range candidates {
		left := " " + candidate
		if displayWidth(left) <= w {
			return footerStyle.Render(padLine(left, w))
		}
	}
	return footerStyle.Render(padLine(clipText(" "+candidates[len(candidates)-1], w), w))
}

func (a *App) renderOverviewFooter(p palette, st *overviewState, grid overviewGrid, bodyHeight, w int) string {
	footerStyle := styleFor("footer", p)
	shortRight := t("tui.overview_footer_hint_short") + " "
	restartBanner, hasRestart := a.autoRestartStatus()
	if st.switching != nil {
		left := " " + t("tui.overview_switching", st.switching.name)
		if hasRestart {
			return renderNoticeFooterWithRestart(footerStyle, left, restartBanner, w)
		}
		return renderOverviewFooterMessage(footerStyle, left, shortRight, w)
	}
	if st.notice != "" {
		candidates := overviewNoticeCandidates(st)
		if hasRestart {
			return renderOverviewNoticeFooterWithRestart(footerStyle, candidates, restartBanner, w)
		}
		notice := candidates[len(candidates)-1]
		for _, candidate := range candidates {
			if displayWidth(" "+candidate) <= w {
				notice = candidate
				break
			}
		}
		return renderOverviewFooterMessage(footerStyle, " "+notice, shortRight, w)
	}
	if a.Now().Before(a.CopyNoticeUntil) && a.CopyNotice != "" {
		left := " " + a.displayNotice()
		if hasRestart {
			return renderNoticeFooterWithRestart(footerStyle, left, restartBanner, w)
		}
		return footerStyle.Render(padLine(clipText(left, w), w))
	}
	if st.hasSnapshot && st.err != "" {
		left := " " + t("tui.overview_refresh_failed", st.err)
		if hasRestart {
			return renderNoticeFooterWithRestart(footerStyle, left, restartBanner, w)
		}
		return renderOverviewFooterMessage(footerStyle, left, shortRight, w)
	}

	brandAndRange := " KANDER"
	rangeOnly := ""
	if st.hasSnapshot && len(st.snapshot.Projects) > 0 {
		if first, last, ok := grid.visibleCardRange(st.scroll, bodyHeight); ok && (grid.totalRows > bodyHeight || last < len(st.snapshot.Projects)) {
			rangeText := itoa(first) + "-" + itoa(last) + "/" + itoa(len(st.snapshot.Projects))
			brandAndRange = " KANDER  " + a.Glyphs["vbar"] + "  " + rangeText
			rangeOnly = " " + rangeText
		}
	}
	if hasRestart {
		left := brandAndRange
		right := restartBanner.full + " | " + shortRight
		if displayWidth(right) > w {
			right = restartBanner.full + " "
		}
		if displayWidth(right) > w {
			right = restartBanner.short + " | " + shortRight
		}
		if displayWidth(right) > w {
			right = restartBanner.short + " "
		}
		if displayWidth(right) > w {
			right = clipText(restartBanner.short, max(0, w-1)) + " "
		}
		gap := w - displayWidth(left) - displayWidth(right)
		if gap < 1 {
			if displayWidth(right) <= w {
				left = clipText(left, max(0, w-displayWidth(right)-1))
				gap = max(0, w-displayWidth(left)-displayWidth(right))
				return footerStyle.Render(padLine(left+strings.Repeat(" ", gap)+right, w))
			}
			return footerStyle.Render(padLine(clipText(left, w), w))
		}
		return footerStyle.Render(padLine(left+strings.Repeat(" ", gap)+right, w))
	}

	fullRight := t("tui.overview_footer_hint") + " "
	minRight := t("tui.overview_footer_hint_min") + " "
	for _, pair := range []struct {
		left  string
		right string
	}{
		{brandAndRange, fullRight},
		{brandAndRange, shortRight},
		{rangeOnly, shortRight},
		{brandAndRange, minRight},
		{rangeOnly, minRight},
		{"", minRight},
	} {
		if displayWidth(pair.left)+1+displayWidth(pair.right) <= w {
			gap := w - displayWidth(pair.left) - displayWidth(pair.right)
			return footerStyle.Render(padLine(pair.left+strings.Repeat(" ", gap)+pair.right, w))
		}
	}
	return footerStyle.Render(padLine(clipText(brandAndRange, w), w))
}
