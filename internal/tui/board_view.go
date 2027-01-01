package tui

import (
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

type boardLayout struct {
	State        string
	X, Y         int
	Width        int
	Height       int
	BodyHeight   int
	VisualColumn int
	HasSeparator bool
	SkipTop      bool
	FirstVisual  bool
	LastVisual   bool
}

const (
	borderTopLeft     = "╭"
	borderTopRight    = "╮"
	borderBottomLeft  = "╰"
	borderBottomRight = "╯"
	borderHorizontal  = "─"
	borderVertical    = "│"
)

const panelChrome = 4

const panelDetailChrome = 4

func (a *App) columnStripVisible() bool {
	h, _ := a.size()
	return h >= minBoardHeight && a.boardPane().columnStripVisible()
}

func (a *App) boardBodyHeight() int {
	h, _ := a.size()
	return max(1, h-bodyTop-2)
}

func (a *App) renderBoardView() string {
	h, w := a.size()
	p := themePalette(a.themeName())
	header := a.renderHeader(p, w)
	if h < minBoardHeight || w < 1 {
		body := styleFor("bold", p).Render(padLine(a.Context.TooSmall, w))
		return lipgloss.JoinVertical(lipgloss.Left,
			header,
			padBlock(body, w, h-2, p),
			styleFor("footer", p).Render(padLine(" "+a.Context.QuitHelp, w)),
		)
	}
	pane := a.boardPane()
	board, visible := pane.render(p)
	return lipgloss.JoinVertical(lipgloss.Left,
		header,
		p.fillLine(w),
		board,
		a.renderStatusBar(p, w, visible),
	)
}

func (a *App) renderHeader(p palette, w int) string {
	title := a.Context.Title
	if a.projectName != "" {
		title += " · " + sanitizeOverviewText(a.projectName)
	}
	left := " " + title + "   " + a.Context.Search + ": " + a.Model.Query
	if a.Searching {
		left += "▏"
	}
	stamp := compactStamp(a.Model.GeneratedAt)
	right := a.Context.Columns + " " + itoa(a.Columns) + "   " + a.Context.Updated + " " + stamp + " "
	leftWidth, rightWidth := displayWidth(left), displayWidth(right)
	if leftWidth+rightWidth > w {
		right = clipText(right, max(0, w-leftWidth))
		rightWidth = displayWidth(right)
	}
	return styleFor("title", p).Render(padLine(clipText(left, w)+strings.Repeat(" ", max(0, w-leftWidth-rightWidth))+right, w))
}

func compactStamp(value string) string {
	if value == "" {
		return "-"
	}
	if _, clock, ok := strings.Cut(value, " "); ok {
		return clock
	}
	return value
}

func renderNoticeFooterWithRestart(footerStyle lipgloss.Style, left string, restart autoRestartStatusText, w int) string {
	right := restart.full + " "
	if displayWidth(left)+1+displayWidth(right) <= w {
		gap := w - displayWidth(left) - displayWidth(right)
		return footerStyle.Render(padLine(left+strings.Repeat(" ", gap)+right, w))
	}
	if budget := w - displayWidth(right) - 1; budget >= 12 {
		clipped := clipText(left, budget)
		gap := max(0, w-displayWidth(clipped)-displayWidth(right))
		return footerStyle.Render(padLine(clipped+strings.Repeat(" ", gap)+right, w))
	}
	right = restart.short + " "
	if displayWidth(left)+1+displayWidth(right) <= w {
		gap := w - displayWidth(left) - displayWidth(right)
		return footerStyle.Render(padLine(left+strings.Repeat(" ", gap)+right, w))
	}
	if displayWidth(right) <= w {
		clipped := clipText(left, max(0, w-displayWidth(right)-1))
		gap := max(0, w-displayWidth(clipped)-displayWidth(right))
		return footerStyle.Render(padLine(clipped+strings.Repeat(" ", gap)+right, w))
	}
	return footerStyle.Render(padLine(clipText(left, w), w))
}

func (a *App) renderStatusBar(p palette, w, visible int) string {
	a.statusHits = nil
	if notice := a.transientNotice(); notice != "" {
		if restartBanner, hasRestart := a.autoRestartStatus(); hasRestart {
			return renderNoticeFooterWithRestart(styleFor("footer", p), " "+notice, restartBanner, w)
		}
		return styleFor("footer", p).Render(padLine(" "+clipText(notice, max(0, w-1)), w))
	}
	brand := "KANDER"
	if a.Model.Stale {
		brand += " · " + t("remote.stale_label")
	}
	segments := []string{
		brand,
		itoa(visible) + "/" + itoa(len(a.Model.States())) + " " + a.Context.ColumnUnit,
		itoa(a.visibleTaskCount()) + " " + a.Context.CardUnit,
	}
	left := " " + strings.Join(segments, "  "+a.Glyphs["vbar"]+"  ")
	type statusEntry struct {
		label  string
		action statusAction
	}
	baseEntries := []statusEntry{
		{a.Context.StatusChat, statusActionChat},
		{a.Context.StatusOptions, statusActionOptions},
		{a.Context.StatusHelp, statusActionHelp},
	}
	entries := append([]statusEntry(nil), baseEntries...)
	rulesBanner := a.rulesStatusBanner()
	if rulesBanner != nil {
		entries = append([]statusEntry{{t("rules_status.status_entry", rulesBanner.DisplayVersion, rulesBanner.Succeeded, rulesBanner.NotUpdated), statusActionRulesStatus}}, entries...)
	}
	restartBanner, hasRestartBanner := a.autoRestartStatus()
	hasLeadingBanner := false
	leadingShort := ""
	if hasRestartBanner {
		entries = append([]statusEntry{{restartBanner.full, statusActionNone}}, entries...)
		hasLeadingBanner = true
		leadingShort = restartBanner.short
	} else if a.UpgradeReminder != nil {
		entries = append([]statusEntry{{t("upgrade.status_entry", "v"+a.UpgradeReminder.Target), statusActionUpgrade}}, entries...)
		hasLeadingBanner = true
		leadingShort = "u v" + a.UpgradeReminder.Target
	}
	formatRight := func(items []statusEntry) string {
		labels := make([]string, len(items))
		for index, entry := range items {
			labels[index] = entry.label
		}
		return strings.Join(labels, " | ") + " "
	}
	right := formatRight(entries)
	if displayWidth(right) > w && rulesBanner != nil {
		rulesIdx := slices.IndexFunc(entries, func(e statusEntry) bool { return e.action == statusActionRulesStatus })
		if rulesIdx >= 0 {
			entries[rulesIdx].label = t("rules_status.status_entry_short", rulesBanner.DisplayVersion, rulesBanner.Succeeded, rulesBanner.NotUpdated)
			right = formatRight(entries)
			if displayWidth(right) > w {
				entries = slices.Delete(entries, rulesIdx, rulesIdx+1)
				right = formatRight(entries)
			}
		}
	}
	if displayWidth(right) > w && hasLeadingBanner {
		entries[0].label = leadingShort
		right = formatRight(entries)
		if displayWidth(right) > w && hasRestartBanner {
			for i := 1; i < len(entries); i++ {
				if key, _, ok := strings.Cut(entries[i].label, " "); ok && key != "" {
					entries[i].label = key
				}
			}
			right = formatRight(entries)
		}
		if displayWidth(right) > w {
			baseRight := formatRight(entries[1:])
			budget := w - displayWidth(baseRight) - 3
			if budget >= 3 {
				entries[0].label = clipText(leadingShort, budget)
				right = formatRight(entries)
			} else {
				entries = entries[1:]
				right = baseRight
			}
		}
	}
	gap := w - displayWidth(left) - displayWidth(right)
	if gap < 1 {
		left = clipText(left, max(0, w-displayWidth(right)-1))
		gap = max(0, w-displayWidth(left)-displayWidth(right))
	}
	if displayWidth(right) > w {
		return styleFor("footer", p).Render(padLine(clipText(left, w), w))
	}
	x := displayWidth(left) + gap
	for _, entry := range entries {
		width := displayWidth(entry.label)
		if entry.action != statusActionNone {
			a.statusHits = append(a.statusHits, statusActionHit{x: x, width: width, action: entry.action})
		}
		x += width + 3
	}
	return styleFor("footer", p).Render(padLine(left+strings.Repeat(" ", gap)+right, w))
}

func (a *App) transientNotice() string {
	if a.Now().Before(a.CopyNoticeUntil) && a.CopyNotice != "" {
		return a.displayNotice()
	}
	if status := a.statusError(); status != "" {
		return a.Context.Error + ": " + status
	}
	if a.Searching {
		return a.Context.SearchHelp
	}
	return ""
}

func (a *App) visibleTaskCount() int {
	total := 0
	for _, state := range a.Model.States() {
		total += len(a.Model.TasksFor(state))
	}
	return total
}

func (a *App) renderColumnPanel(p palette, col boardLayout, visibleStates int) string {
	return a.boardPane().renderColumnPanel(p, col, visibleStates)
}

type columnTabCell struct {
	state    string
	x, width int
	text     string
	selected bool
}

func columnTabSegment(label string, selected bool, index int, prevSelected bool, count int, badge string) string {
	text := label

	if selected || count > 0 {
		text = label + " " + badge
	}
	if selected {
		return borderVertical + text + borderVertical
	}
	if index > 0 && !prevSelected {
		return borderVertical + text
	}
	return text
}

func measureTabLabels(states, labels []string, current string, counts []int, badges []string) int {
	width := 0
	prevSelected := false
	for i, state := range states {
		selected := state == current
		width += displayWidth(columnTabSegment(labels[i], selected, i, prevSelected, counts[i], badges[i]))
		prevSelected = selected
	}
	return width
}

func longestIdleLabel(states, labels []string, current string) int {
	best, bestWidth := -1, 0
	for i, state := range states {
		if state == current {
			continue
		}

		if displayWidth(trimLastRune(labels[i])) >= displayWidth(labels[i]) {
			continue
		}
		if w := displayWidth(labels[i]); w > bestWidth {
			best, bestWidth = i, w
		}
	}
	return best
}

func trimLastRune(value string) string {
	runes := []rune(value)
	if len(runes) <= 1 {
		return value
	}
	return string(runes[:len(runes)-1])
}

func (a *App) columnTabCells(width int) []columnTabCell {
	pane := a.boardPane()
	pane.Rect.Width = width
	return pane.columnTabCells()
}

func (a *App) renderCard(p palette, state string, task Task, contentWidth int, focused bool) []string {
	return a.boardPane().renderCard(p, state, task, contentWidth, focused)
}

func renderPanelTop(p palette, leftGlyph, rightGlyph, state, label, badge string, width int, focused, moreLeft, moreRight bool) string {
	border := panelBorderStyle(p, state, focused)
	if width < 6 {
		return border.Render(strings.Repeat(borderHorizontal, max(0, width)))
	}
	head := borderTopLeft + borderHorizontal
	if moreLeft {
		head = borderTopLeft + leftGlyph
	}
	tail := borderHorizontal + borderTopRight
	if moreRight {
		tail = rightGlyph + borderTopRight
	}

	title := " " + label + " "
	chip := ""
	if badge != "" {
		title = " " + label
		chip = " " + badge + " "
	}
	used := displayWidth(title) + displayWidth(chip)
	fill := width - displayWidth(head) - displayWidth(tail) - used
	if fill < 0 {
		title = " " + clipText(label, max(1, width-8))
		if chip == "" {
			title += " "
		}
		used = displayWidth(title) + displayWidth(chip)
		fill = max(0, width-displayWidth(head)-displayWidth(tail)-used)
	}
	rendered := headingStyle(p, state, focused).Render(title)
	if chip != "" {
		rendered += badgeStyle(p, state, focused).Render(chip)
	}
	return border.Render(head) + rendered +
		border.Render(strings.Repeat(borderHorizontal, fill)) +
		border.Render(tail)
}

func renderPanelBottom(p palette, state string, width int, focused bool) string {
	border := panelBorderStyle(p, state, focused)
	if width < 2 {
		return border.Render(strings.Repeat(borderHorizontal, max(0, width)))
	}
	return border.Render(borderBottomLeft + strings.Repeat(borderHorizontal, width-2) + borderBottomRight)
}

func renderPanelRow(p palette, state, content string, width int, focused bool) string {
	border := panelBorderStyle(p, state, focused)
	return border.Render(borderVertical) + padLineFill(content, max(0, width-2), p) + border.Render(borderVertical)
}

func (a *App) panelTop(p palette, state, label, badge string, width int, focused, moreLeft, moreRight bool) string {
	return renderPanelTop(p, a.Glyphs["left"], a.Glyphs["right"], state, label, badge, width, focused, moreLeft, moreRight)
}

func (a *App) panelBottom(p palette, state string, width int, focused bool) string {
	return renderPanelBottom(p, state, width, focused)
}

func (a *App) panelRow(p palette, state, content string, width int, focused bool) string {
	return renderPanelRow(p, state, content, width, focused)
}

func centerText(text string, width int) string {
	return padLine(strings.Repeat(" ", max(0, (width-displayWidth(text))/2))+text, width)
}
