package tui

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/internal/remote"
)

type overviewRowKind int

const (
	overviewRowProjectActive overviewRowKind = iota
	overviewRowProjectIdle
	overviewRowProjectFailed
	overviewRowTask
	overviewRowSpacer
)

type overviewRow struct {
	kind       overviewRowKind
	projectIdx int
	taskIdx    int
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

func buildOverviewRows(snapshot OverviewSnapshot) []overviewRow {
	var rows []overviewRow
	for i, proj := range snapshot.Projects {
		switch {
		case proj.Err != "":
			rows = append(rows, overviewRow{kind: overviewRowProjectFailed, projectIdx: i})
		case len(proj.Tasks) == 0:
			rows = append(rows, overviewRow{kind: overviewRowProjectIdle, projectIdx: i})
		default:
			rows = append(rows, overviewRow{kind: overviewRowProjectActive, projectIdx: i})
			for j := range proj.Tasks {
				rows = append(rows, overviewRow{kind: overviewRowTask, projectIdx: i, taskIdx: j})
			}
			if i+1 < len(snapshot.Projects) {
				rows = append(rows, overviewRow{kind: overviewRowSpacer, projectIdx: -1})
			}
		}
	}
	return rows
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
		return lipgloss.JoinVertical(lipgloss.Left,
			header,
			padBlock(body, w, max(1, h-2), p),
			styleFor("footer", p).Render(padLine(" "+clipText(t("tui.overview_footer_hint_short"), max(0, w-1)), w)),
		)
	}

	inner := max(1, w-2)
	contentWidth := max(1, w-panelDetailChrome)
	bodyHeight := a.overviewBodyHeight()
	rows := buildOverviewRows(st.snapshot)
	maxScroll := max(0, len(rows)-bodyHeight)
	st.scroll = min(max(st.scroll, 0), maxScroll)

	badge := ""
	if st.hasSnapshot {
		badge = itoa(len(st.snapshot.Projects))
	}
	panelTop := a.panelTop(p, "working", clipText(t("tui.overview_panel_title"), max(1, contentWidth-6)), badge, w, true, false, false)
	summaryRow := a.panelRow(p, "working", panelPad(p, a.renderOverviewSummary(p, st, contentWidth)), w, true)
	ruleRow := a.panelRow(p, "working", a.renderOverviewRule(p, st, rows, inner), w, true)

	bodyLines := a.renderOverviewBody(p, st, rows, contentWidth, bodyHeight)
	panelLines := make([]string, 0, bodyHeight+4)
	panelLines = append(panelLines, panelTop, summaryRow, ruleRow)
	for _, line := range bodyLines {
		panelLines = append(panelLines, a.panelRow(p, "working", panelPad(p, line), w, true))
	}
	panelLines = append(panelLines, a.panelBottom(p, "working", w, true))

	return lipgloss.JoinVertical(lipgloss.Left,
		header,
		p.fillLine(w),
		strings.Join(panelLines, "\n"),
		a.renderOverviewFooter(p, st, len(rows), bodyHeight, w),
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

func joinStyledOverviewSegs(p palette, width int, segs []styledOverviewSeg) string {
	if width <= 0 || len(segs) == 0 {
		return ""
	}
	sepPlain := " · "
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

	workingText := a.Context.stateLabel("working") + " " + itoa(st.snapshot.WorkingCount)
	reviewText := a.Context.stateLabel("review") + " " + itoa(st.snapshot.ReviewCount)
	segs := []styledOverviewSeg{
		{plain: workingText, style: p.ink(stateColor(p, "working")).Bold(true)},
		{plain: reviewText, style: p.ink(stateColor(p, "review")).Bold(true)},
	}
	if st.snapshot.FailedCount > 0 {
		segs = append(segs, styledOverviewSeg{
			plain: t("tui.overview_summary_incomplete", itoa(st.snapshot.FailedCount)),
			style: styleFor("popup-warn", p),
		})
	}
	if st.err != "" {
		segs = append(segs, styledOverviewSeg{
			plain: t("tui.overview_summary_stale"),
			style: styleFor("popup-warn", p),
		})
	}
	segs = append(segs, styledOverviewSeg{
		plain: t("tui.overview_summary_projects", itoa(len(st.snapshot.Projects))),
		style: styleFor("dim", p),
	})
	if len(st.snapshot.Projects) > 0 && st.snapshot.FailedCount == 0 && st.snapshot.WorkingCount == 0 && st.snapshot.ReviewCount == 0 {
		segs = append(segs, styledOverviewSeg{
			plain: t("tui.overview_summary_all_idle"),
			style: styleFor("dim", p),
		})
	}
	return joinStyledOverviewSegs(p, width, segs)
}

func (a *App) renderOverviewRule(p palette, st *overviewState, rows []overviewRow, inner int) string {
	separator := styleFor("separator", p)
	if !st.hasSnapshot || len(rows) == 0 || st.scroll >= len(rows) || inner < 8 {
		return separator.Render(strings.Repeat("─", inner))
	}
	topRow := rows[st.scroll]
	if topRow.kind != overviewRowTask || topRow.projectIdx < 0 || topRow.projectIdx >= len(st.snapshot.Projects) {
		return separator.Render(strings.Repeat("─", inner))
	}
	proj := st.snapshot.Projects[topRow.projectIdx]
	label := sanitizeOverviewText(proj.Name) + " (" + a.Context.stateLabel("working") + " " + itoa(proj.WorkingCount) + " · " + a.Context.stateLabel("review") + " " + itoa(proj.ReviewCount) + ")"
	text := " " + clipText(label, inner-4) + " "
	fill := max(0, inner-2-displayWidth(text))
	return separator.Render("──") + p.ink(p.Accent).Bold(true).Render(text) + separator.Render(strings.Repeat("─", fill))
}

func (a *App) renderOverviewBody(p palette, st *overviewState, rows []overviewRow, width, height int) []string {
	lines := make([]string, 0, height)
	switch {
	case !st.hasSnapshot && st.loading:
		if height > 1 {
			lines = append(lines, p.fillLine(width))
		}
		lines = append(lines, styleFor("dim", p).Render(padLine(clipText(t("tui.overview_loading"), width), width)))
		if len(lines) < height {
			lines = append(lines, styleFor("dim", p).Render(padLine(clipText(t("tui.overview_retry_hint"), width), width)))
		}
	case !st.hasSnapshot && st.err != "":
		if height > 1 {
			lines = append(lines, p.fillLine(width))
		}
		for _, wrapped := range wrapText(t("tui.overview_list_failed", st.err), width) {
			if len(lines) >= height {
				break
			}
			lines = append(lines, styleFor("popup-warn", p).Render(padLine(wrapped, width)))
		}
		if len(lines) < height {
			lines = append(lines, p.fillLine(width))
		}
		for _, wrapped := range wrapText(t("tui.overview_retry_hint"), width) {
			if len(lines) >= height {
				break
			}
			lines = append(lines, styleFor("dim", p).Render(padLine(wrapped, width)))
		}
	case st.hasSnapshot && len(st.snapshot.Projects) == 0:
		if height > 1 {
			lines = append(lines, p.fillLine(width))
		}
		lines = append(lines, styleFor("dim", p).Render(padLine(clipText(t("tui.overview_no_projects"), width), width)))
		if len(lines) < height {
			lines = append(lines, styleFor("dim", p).Render(padLine(clipText(t("tui.overview_retry_hint"), width), width)))
		}
	default:
		end := min(st.scroll+height, len(rows))
		for _, row := range rows[st.scroll:end] {
			switch row.kind {
			case overviewRowProjectActive:
				lines = append(lines, a.renderOverviewActiveProject(p, st.snapshot.Projects[row.projectIdx], width))
			case overviewRowProjectIdle:
				lines = append(lines, a.renderOverviewIdleProject(p, st.snapshot.Projects[row.projectIdx], width))
			case overviewRowProjectFailed:
				lines = append(lines, a.renderOverviewFailedProject(p, st.snapshot.Projects[row.projectIdx], width))
			case overviewRowTask:
				proj := st.snapshot.Projects[row.projectIdx]
				lines = append(lines, a.renderOverviewTaskRow(p, proj.Tasks[row.taskIdx], width))
			default:
				lines = append(lines, p.fillLine(width))
			}
		}
	}
	for len(lines) < height {
		lines = append(lines, p.fillLine(width))
	}
	return lines[:height]
}

func (a *App) renderOverviewActiveProject(p palette, proj OverviewProject, width int) string {
	name := sanitizeOverviewText(proj.Name)
	prefix := "▾ "
	workingPart := a.Context.stateLabel("working") + " " + itoa(proj.WorkingCount)
	reviewPart := a.Context.stateLabel("review") + " " + itoa(proj.ReviewCount)
	countsPlain := workingPart + " · " + reviewPart
	countsW := displayWidth(countsPlain)
	prefixW := displayWidth(prefix)
	nameW := displayWidth(name)

	if prefixW+nameW+2+countsW <= width {
		used := prefixW + nameW + 2 + countsW
		return p.ink(p.Accent).Bold(true).Render(prefix+name) +
			p.fillLine(2) +
			p.ink(stateColor(p, "working")).Bold(true).Render(workingPart) +
			styleFor("dim", p).Render(" · ") +
			p.ink(stateColor(p, "review")).Bold(true).Render(reviewPart) +
			p.fillLine(width-used)
	}

	if width >= prefixW+4+2+countsW {
		clippedName := clipText(name, width-prefixW-2-countsW)
		used := prefixW + displayWidth(clippedName) + 2 + countsW
		return p.ink(p.Accent).Bold(true).Render(prefix+clippedName) +
			p.fillLine(2) +
			p.ink(stateColor(p, "working")).Bold(true).Render(workingPart) +
			styleFor("dim", p).Render(" · ") +
			p.ink(stateColor(p, "review")).Bold(true).Render(reviewPart) +
			p.fillLine(max(0, width-used))
	}

	plain := clipText(prefix+name+"  "+countsPlain, width)
	return p.ink(p.Accent).Bold(true).Render(padLine(plain, width))
}

func (a *App) renderOverviewIdleProject(p palette, proj OverviewProject, width int) string {
	name := sanitizeOverviewText(proj.Name)
	idleTag := t("tui.overview_project_idle")
	fullCounts := a.Context.stateLabel("working") + " 0 · " + a.Context.stateLabel("review") + " 0 · " + idleTag
	dim := styleFor("dim", p)
	nameW := displayWidth(name)
	fullCountsW := displayWidth(fullCounts)

	if nameW+2+fullCountsW <= width {
		used := nameW + 2 + fullCountsW
		return dim.Render(name) + p.fillLine(2) + dim.Render(fullCounts) + p.fillLine(width-used)
	}
	idleW := displayWidth(idleTag)
	if width >= 6+2+idleW {
		clippedName := clipText(name, width-2-idleW)
		used := displayWidth(clippedName) + 2 + idleW
		return dim.Render(clippedName) + p.fillLine(2) + dim.Render(idleTag) + p.fillLine(max(0, width-used))
	}
	return dim.Render(padLine(clipText(name, width), width))
}

func (a *App) renderOverviewFailedProject(p palette, proj OverviewProject, width int) string {
	name := sanitizeOverviewText(proj.Name)
	failTag := t("tui.overview_project_failed")
	errText := sanitizeOverviewText(proj.Err)
	warnStyle := styleFor("popup-warn", p)
	dimStyle := styleFor("dim", p)

	head := "! " + name
	headW := displayWidth(head)
	failW := displayWidth(failTag)

	if headW+2+failW <= width {
		used := headW + 2 + failW
		var out strings.Builder
		out.WriteString(warnStyle.Render(head))
		out.WriteString(p.fillLine(2))
		out.WriteString(warnStyle.Render(failTag))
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

	if width >= 6+2+failW {
		clippedHead := clipText(head, width-2-failW)
		used := displayWidth(clippedHead) + 2 + failW
		return warnStyle.Render(clippedHead) + p.fillLine(2) + warnStyle.Render(failTag) + p.fillLine(max(0, width-used))
	}
	return warnStyle.Render(padLine(clipText(head+" "+failTag, width), width))
}

func (a *App) overviewStateColumnWidth() int {
	return max(displayWidth(a.Context.stateLabel("working")), displayWidth(a.Context.stateLabel("review")))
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

	if markW > rem {
		hasAgent = false
		markGlyph = ""
		markW = 0
		titleSlot = rem
		showExec = false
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

func (a *App) renderOverviewFooter(p palette, st *overviewState, totalRows, bodyHeight, w int) string {
	footerStyle := styleFor("footer", p)
	if st.hasSnapshot && st.err != "" {
		left := " " + t("tui.overview_refresh_failed", st.err)
		right := t("tui.overview_footer_hint_short") + " "
		if displayWidth(left)+displayWidth(right)+1 <= w {
			gap := w - displayWidth(left) - displayWidth(right)
			return footerStyle.Render(padLine(left+strings.Repeat(" ", gap)+right, w))
		}
		return footerStyle.Render(padLine(clipText(left, w), w))
	}

	segments := []string{"KANDER"}
	if st.hasSnapshot && totalRows > bodyHeight {
		start := st.scroll + 1
		end := min(st.scroll+bodyHeight, totalRows)
		segments = append(segments, itoa(start)+"-"+itoa(end)+"/"+itoa(totalRows))
	}
	left := " " + strings.Join(segments, "  "+a.Glyphs["vbar"]+"  ")
	right := t("tui.overview_footer_hint") + " "
	if displayWidth(left)+displayWidth(right)+1 > w {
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
