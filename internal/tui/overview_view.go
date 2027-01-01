package tui

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/internal/remote"
)

const overviewCurrentMarker = "●"

type overviewBox struct {
	projectIdx int
	start      int
	height     int
}

func (b overviewBox) end() int {
	return b.start + b.height - 1
}

type overviewLayout struct {
	boxes     []overviewBox
	totalRows int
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

func buildOverviewLayout(snapshot OverviewSnapshot) overviewLayout {
	boxes := make([]overviewBox, 0, len(snapshot.Projects))
	row := 0
	for i, proj := range snapshot.Projects {
		contentLines := 1
		if proj.Err == "" && len(proj.Tasks) > 0 {
			contentLines = len(proj.Tasks)
		}
		height := contentLines + 2
		boxes = append(boxes, overviewBox{
			projectIdx: i,
			start:      row,
			height:     height,
		})
		row += height
	}
	return overviewLayout{
		boxes:     boxes,
		totalRows: row,
	}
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
		return lipgloss.JoinVertical(lipgloss.Left,
			header,
			padBlock(body, w, max(1, h-2), p),
			styleFor("footer", p).Render(padLine(" "+clipText(footerText, max(0, w-1)), w)),
		)
	}

	bodyHeight := a.overviewBodyHeight()
	layout := buildOverviewLayout(st.snapshot)
	maxScroll := max(0, layout.totalRows-bodyHeight)
	st.scroll = min(max(st.scroll, 0), maxScroll)

	summaryWidth := max(1, w-2)
	summaryLine := padLineFill(panelPad(p, a.renderOverviewSummary(p, st, summaryWidth)), w, p)
	bodyLines := a.renderOverviewBody(p, st, layout, w, bodyHeight)

	return lipgloss.JoinVertical(lipgloss.Left,
		header,
		p.fillLine(w),
		summaryLine,
		strings.Join(bodyLines, "\n"),
		a.renderOverviewFooter(p, st, layout.totalRows, bodyHeight, w),
	)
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

	workStyle := p.ink(stateColor(p, "working")).Bold(true)
	revStyle := p.ink(stateColor(p, "review")).Bold(true)
	warnStyle := styleFor("popup-warn", p)
	dimStyle := styleFor("dim", p)

	fullReq := []styledOverviewSeg{
		{plain: a.Context.stateLabel("working") + " " + itoa(st.snapshot.WorkingCount), style: workStyle},
		{plain: a.Context.stateLabel("review") + " " + itoa(st.snapshot.ReviewCount), style: revStyle},
	}
	if st.snapshot.FailedCount > 0 {
		fullReq = append(fullReq, styledOverviewSeg{
			plain: t("tui.overview_summary_incomplete", itoa(st.snapshot.FailedCount)),
			style: warnStyle,
		})
	}
	if st.err != "" {
		fullReq = append(fullReq, styledOverviewSeg{
			plain: t("tui.overview_summary_stale"),
			style: warnStyle,
		})
	}

	const sepDot = " · "
	sepDotW := displayWidth(sepDot)
	if styledOverviewSegsWidth(fullReq, sepDotW) <= width {
		segs := append(fullReq, styledOverviewSeg{
			plain: t("tui.overview_summary_projects", itoa(len(st.snapshot.Projects))),
			style: dimStyle,
		})
		if len(st.snapshot.Projects) > 0 && st.snapshot.FailedCount == 0 && st.snapshot.WorkingCount == 0 && st.snapshot.ReviewCount == 0 {
			segs = append(segs, styledOverviewSeg{
				plain: t("tui.overview_summary_all_idle"),
				style: dimStyle,
			})
		}
		return renderStyledOverviewSegs(p, width, segs, sepDot)
	}

	midReq := []styledOverviewSeg{
		{plain: a.Context.stateLabel("working") + " " + itoa(st.snapshot.WorkingCount), style: workStyle},
		{plain: a.Context.stateLabel("review") + " " + itoa(st.snapshot.ReviewCount), style: revStyle},
	}
	if st.snapshot.FailedCount > 0 {
		midReq = append(midReq, styledOverviewSeg{plain: "!" + itoa(st.snapshot.FailedCount), style: warnStyle})
	}
	if st.err != "" {
		midReq = append(midReq, styledOverviewSeg{plain: "!", style: warnStyle})
	}
	if styledOverviewSegsWidth(midReq, sepDotW) <= width {
		return renderStyledOverviewSegs(p, width, midReq, sepDot)
	}

	compactReq := []styledOverviewSeg{
		{plain: t("tui.overview_working_short") + itoa(st.snapshot.WorkingCount), style: workStyle},
		{plain: t("tui.overview_review_short") + itoa(st.snapshot.ReviewCount), style: revStyle},
	}
	if st.snapshot.FailedCount > 0 {
		compactReq = append(compactReq, styledOverviewSeg{plain: "!" + itoa(st.snapshot.FailedCount), style: warnStyle})
	}
	if st.err != "" {
		compactReq = append(compactReq, styledOverviewSeg{plain: "!", style: warnStyle})
	}
	return renderStyledOverviewSegs(p, width, compactReq, " ")
}

func overviewProjectPanelState(proj OverviewProject) string {
	if proj.Err == "" && len(proj.Tasks) > 0 {
		return "working"
	}
	return "archived"
}

func overviewProjectBadge(proj OverviewProject) string {
	if proj.Err != "" {
		return "!"
	}
	return itoa(proj.WorkingCount + proj.ReviewCount)
}

func overviewProjectLabel(proj OverviewProject, width int, badge string) string {
	name := sanitizeOverviewText(proj.Name)
	if proj.Current {
		name = overviewCurrentMarker + " " + name
	}
	maxLabel := max(1, width-7-displayWidth(badge))
	if !proj.Current && proj.LocalRoot == "" {
		nameWidth := displayWidth(name)
		fullTag := sanitizeOverviewText(t("tui.overview_project_unregistered"))
		if fullTag != "" {
			fullSuffix := " [" + fullTag + "]"
			if maxLabel-displayWidth(fullSuffix) >= min(nameWidth, 6) {
				return clipText(name, maxLabel-displayWidth(fullSuffix)) + fullSuffix
			}
		}
		shortTag := sanitizeOverviewText(t("tui.overview_project_unregistered_short"))
		if shortTag != "" {
			shortSuffix := " [" + shortTag + "]"
			if maxLabel-displayWidth(shortSuffix) >= min(nameWidth, 4) {
				return clipText(name, maxLabel-displayWidth(shortSuffix)) + shortSuffix
			}
		}
	}
	return clipText(name, maxLabel)
}

func (a *App) renderOverviewBody(p palette, st *overviewState, layout overviewLayout, width, height int) []string {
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
		contentWidth := max(1, width-panelDetailChrome)
		viewTop := st.scroll
		viewEnd := st.scroll + height
		for _, box := range layout.boxes {
			if box.end() < viewTop {
				continue
			}
			if box.start >= viewEnd {
				break
			}
			proj := st.snapshot.Projects[box.projectIdx]
			focused := box.projectIdx == st.selected
			state := overviewProjectPanelState(proj)
			badge := overviewProjectBadge(proj)
			from := max(0, viewTop-box.start)
			to := min(box.height, viewEnd-box.start)
			for offset := from; offset < to; offset++ {
				switch {
				case offset == 0:
					label := overviewProjectLabel(proj, width, badge)
					lines = append(lines, a.panelTop(p, state, label, badge, width, focused, false, false))
				case offset == box.height-1:
					lines = append(lines, a.panelBottom(p, state, width, focused))
				default:
					var content string
					switch {
					case proj.Err != "":
						content = a.renderOverviewFailedRow(p, proj, contentWidth)
					case len(proj.Tasks) == 0:
						content = styleFor("dim", p).Render(padLine(clipText(t("tui.overview_project_no_tasks"), contentWidth), contentWidth))
					default:
						content = a.renderOverviewTaskRow(p, proj.Tasks[offset-1], contentWidth)
					}
					lines = append(lines, a.panelRow(p, state, panelPad(p, content), width, focused))
				}
			}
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

func (a *App) overviewStateColumnWidth() int {
	return max(displayWidth(a.Context.stateLabel("working")), displayWidth(a.Context.stateLabel("review")))
}

func firstRuneDisplayWidth(text string) int {
	for _, r := range text {
		if w := runeDisplayWidth(r); w > 0 {
			return w
		}
	}
	return 1
}

func (a *App) renderOverviewTaskRow(p palette, task OverviewTask, width int) string {
	indent := "  "
	if width < 36 {
		indent = " "
	}
	stateWidth := a.overviewStateColumnWidth()
	stateLabel := padLine(a.Context.stateLabel(task.State), stateWidth)
	stateStyle := p.ink(stateColor(p, task.State)).Bold(true)

	prefixWidth := displayWidth(indent) + stateWidth + 1
	if width <= prefixWidth {
		return stateStyle.Render(padLine(clipText(indent+a.Context.stateLabel(task.State), width), width))
	}

	class, hasAgent := overviewAgentClass(task)
	markGlyph := ""
	markW := 0
	if hasAgent {
		markGlyph = agentClassGlyphs[class]
		markW = displayWidth(markGlyph) + 1
	}

	title := sanitizeOverviewText(task.Title)
	if title == "" {
		title = sanitizeOverviewText(task.TaskID)
	}
	owner := orUnassigned(sanitizeOverviewText(task.Owner), a.Context.Unassigned)
	execLabel := sanitizeOverviewText(remote.ExecutionLabel(owner, task.ClaimClientID, task.ClaimStatus))

	rem := width - prefixWidth
	titleFullW := displayWidth(title)
	execFullW := displayWidth(execLabel)

	if hasAgent && rem-markW < min(titleFullW, 3+firstRuneDisplayWidth(title)) {
		hasAgent = false
		markGlyph = ""
		markW = 0
	}

	showExec := false
	execSlot := 0
	titleSlot := max(0, rem-markW)

	if execFullW > 0 {
		if markW+titleFullW+2+execFullW <= rem {
			showExec = true
			execSlot = execFullW
			titleSlot = rem - markW - 2 - execSlot
		} else {
			wantTitle := min(titleFullW, max(16, rem*2/3-markW))
			minExec := min(execFullW, 8)
			availForExec := rem - markW - wantTitle - 2
			if availForExec >= minExec {
				showExec = true
				execSlot = min(execFullW, min(28, availForExec))
				titleSlot = rem - markW - 2 - execSlot
			}
		}
	}

	var out strings.Builder
	out.WriteString(p.fillLine(displayWidth(indent)))
	out.WriteString(stateStyle.Render(stateLabel))
	out.WriteString(p.fillLine(1))

	if hasAgent {
		out.WriteString(p.ink(agentClassColor(p, class)).Bold(true).Render(markGlyph))
		out.WriteString(p.fillLine(1))
	}

	clippedTitle := clipText(title, titleSlot)
	clippedTitleW := displayWidth(clippedTitle)
	out.WriteString(p.ink(p.Base).Render(clippedTitle))

	used := prefixWidth + markW + clippedTitleW
	if showExec {
		clippedExec := clipText(execLabel, execSlot)
		clippedExecW := displayWidth(clippedExec)
		gap := max(2, width-used-clippedExecW)
		if used+gap+clippedExecW > width {
			gap = max(0, width-used-clippedExecW)
		}
		out.WriteString(p.fillLine(gap))
		out.WriteString(styleFor("dim", p).Render(clippedExec))
		used += gap + clippedExecW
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

func (a *App) renderOverviewFooter(p palette, st *overviewState, totalRows, bodyHeight, w int) string {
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
		left := " " + st.notice
		if hasRestart {
			return renderNoticeFooterWithRestart(footerStyle, left, restartBanner, w)
		}
		return renderOverviewFooterMessage(footerStyle, left, shortRight, w)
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

	segments := []string{"KANDER"}
	if st.hasSnapshot && totalRows > bodyHeight {
		start := st.scroll + 1
		end := min(st.scroll+bodyHeight, totalRows)
		segments = append(segments, itoa(start)+"-"+itoa(end)+"/"+itoa(totalRows))
	}
	left := " " + strings.Join(segments, "  "+a.Glyphs["vbar"]+"  ")
	right := t("tui.overview_footer_hint") + " "
	if hasRestart {
		right = restartBanner.full + " | " + shortRight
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
	} else if displayWidth(left)+displayWidth(right)+1 > w {
		right = t("tui.overview_footer_hint_short") + " "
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
