package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/internal/version"
)

const (
	focusMarker = "▸"
	focusBorder = "┃"
)

type optionsActionHit struct {
	x, width int
	key      tea.KeyType
}

type optionsConfirmHit struct {
	x, y, width int
	accept      bool
}

type optionsCloseHit struct {
	y, x0, x1 int
}

type rowHit struct {
	rowIdx, y0, y1               int
	leftX, leftY, rightX, rightY int
	yesX0, yesX1, yesY           int
	noX0, noX1, noY              int
}

func (p *optionsPanel) frame(title string) popup { return popup{Title: title, TightFit: true} }

func (p *optionsPanel) innerWidth() int {
	h, w := p.app.size()
	return p.frame("").inner(w, h, w-12)
}

func (p *optionsPanel) measureForm() {
	if !p.hasForm() {
		return
	}
	p.formWidth = p.innerWidth()
	p.formLines, p.rowHits = p.renderRows(themePalette(p.app.themeName()), p.formWidth)
	p.formNatural = max(1, len(p.formLines))
}

func optionsHeader(left string, width int) string {
	right := clipText(version.String(), width)
	rw := displayWidth(right)
	if rw >= width {
		return padLine(right, width)
	}
	left = clipText(left, width-rw-1)
	return left + strings.Repeat(" ", width-displayWidth(left)-rw) + right
}

func (p *optionsPanel) view() (popupBox, string) {
	pal := themePalette(p.app.themeName())
	h, w := p.app.size()
	inner := p.innerWidth()
	if p.canCycleTabs() {
		return p.viewTabFrame(pal, w, h, inner)
	}
	frame := p.frame("title")
	maxBody := max(3, h-frame.chrome())
	title, body := p.content(pal, inner, maxBody)
	lines := trimTrailingBlank(strings.Split(body, "\n"))
	if len(lines) > maxBody {
		lines = lines[:maxBody]
	}
	frame.Title = optionsHeader(title, inner)
	box, bodyBox, out := frame.render(pal, w, h, inner, strings.Join(lines, "\n"))
	p.box, p.bodyX, p.bodyY, p.bodyWidth, p.bodyHeight, p.bodyLines = box, bodyBox.X, bodyBox.Y, bodyBox.Width, bodyBox.Height, lines
	p.headerX, p.headerY, p.tabHits, p.tabLabelRow = bodyBox.X, box.Y+1, nil, -1
	return box, out
}

func trimTrailingBlank(lines []string) []string {
	for len(lines) > 1 && strings.TrimSpace(ansi.Strip(lines[len(lines)-1])) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func (p *optionsPanel) content(pal palette, width, height int) (string, string) {
	p.footerCloseHits = nil
	switch {
	case p.report != nil:
		count := p.report.build(pal, width)
		p.report.view.Width, p.report.view.Height = width, max(1, min(count, height-2))
		if p.report.follow {
			p.report.view.GotoBottom()
		}
		return p.report.title, p.report.view.View() + "\n\n" + styleFor("popup-dim", pal).Render(p.reportHintLine(width))
	case p.loadErr != "":
		return t("tui.options_2"), styleFor("popup-warn", pal).Render(p.loadErr)
	case !p.hasForm():
		p.spinner.Style = lipgloss.NewStyle().Foreground(pal.Accent).Background(pal.Bg)
		status := p.status
		if status == "" {
			status = t("tui.detecting_environment")
		}
		return t("tui.options_2"), styleFor("popup-dim", pal).Render(p.spinner.View() + " " + status)
	}
	title := t("tui.kander_options")
	if p.confirming {
		title = t("tui.close_options")
	} else if p.current != "" {
		title = sectionTitle(p.current)
	}
	if p.dirty {
		title += t("tui.unsaved")
	}
	notice, noticeLines := p.renderScopeChrome(pal, width)
	p.chromeLines = noticeLines
	actions, actionHeight := p.renderActions(width), 0
	if actions != "" {
		actionHeight = 1
	}
	formView := p.renderForm(pal, width, height-noticeLines-actionHeight)
	hintText := joinHint(p.pageHint(), p.scopeTabHint(), width)
	if p.current == "" && !p.confirming {
		footerY := noticeLines + p.formView.Height + 1 + actionHeight
		p.footerCloseHits = closeHintSpans(hintText, t("tui.options_close_hint"), width, 0, footerY)
	}
	footer := styleFor("popup-dim", pal).Render(hintText)
	if actions != "" {
		footer = actions + "\n" + footer
	}
	return title, notice + formView + "\n\n" + footer
}

func fitOptionsForm(natural, available int) (int, string) {
	return max(1, min(natural, available-2)), "\n\n"
}

func joinHint(page, scope string, width int) string {
	if scope == "" {
		return clipText(page, width)
	}
	const sep = " · "
	joined := page + sep + scope
	if width <= 0 || displayWidth(joined) <= width {
		return joined
	}
	if budget := width - displayWidth(scope) - displayWidth(sep); budget >= 8 {
		return clipText(page, budget) + sep + scope
	}
	return clipText(scope, width)
}

func (p *optionsPanel) reportHintLine(width int) string {
	if p.doctorFeed != nil {
		return p.spinner.View() + " " + p.status
	}
	if p.viewingFlow() {
		return joinHint(t("tui.flow_scale_scroll_esc"), p.scopeTabHint(), width)
	}
	return joinHint(t("tui.scroll_esc_back"), "", width)
}

func (p *optionsPanel) pageHint() string {
	switch {
	case p.confirm != nil:
		return confirmHint(confirmReady)
	case p.confirming:
		return t("tui.move_enter_confirm_esc_keep_editing")
	case p.current == "":
		return t("tui.options_root_hint")
	case p.acceptsText():
		return t("tui.field_change_type_model_ids_enter_save_esc_back")
	}
	return t("tui.field_change_enter_save_esc_back")
}

func sectionTitle(section string) string {
	switch section {
	case sectionDoctor:
		return t("menu.install_herdr")
	case sectionInterface:
		return t("tui.interface")
	case sectionExecution:
		return t("tui.execution_and_models")
	case sectionReview:
		return t("tui.review_and_models")
	case sectionReviewStages:
		return t("tui.review_stages")
	case sectionWorkflow:
		return t("tui.workflow")
	}
	return t("tui.options_2")
}

func padBlock(text string, width, height int, p palette) string {
	if height <= 0 {
		return ""
	}
	lines := strings.Split(text, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for i, line := range lines {
		lines[i] = padLineFill(line, width, p)
	}
	for len(lines) < height {
		lines = append(lines, p.fillLine(width))
	}
	return strings.Join(lines, "\n")
}

func (p *optionsPanel) renderForm(pal palette, width, available int) string {
	p.formWidth = width
	p.formLines, p.rowHits = p.renderRows(pal, width)
	p.formNatural = max(1, len(p.formLines))
	height, _ := fitOptionsForm(p.formNatural, available)
	p.formView.Width, p.formView.Height = width, height
	p.formView.SetContent(strings.Join(p.formLines, "\n"))
	if p.followFocus {
		if hit, ok := p.focusedHit(); ok {
			lo, hi := hit.y0, max(hit.y0, hit.y1-1)
			if hi-lo >= p.formView.Height {
				hi = lo
			}
			if lo < p.formView.YOffset {
				p.formView.SetYOffset(lo)
			} else if hi >= p.formView.YOffset+p.formView.Height {
				p.formView.SetYOffset(hi - p.formView.Height + 1)
			}
		}
		p.followFocus = false
	}
	if maxOff := max(0, len(p.formLines)-height); p.formView.YOffset > maxOff {
		p.formView.SetYOffset(maxOff)
	}
	return p.formView.View()
}

func (p *optionsPanel) focusedHit() (rowHit, bool) {
	for _, hit := range p.rowHits {
		if hit.rowIdx == p.focused {
			return hit, true
		}
	}
	return rowHit{}, false
}

func closeHintSpans(text, target string, width, gutterW, y0 int) []optionsCloseHit {
	idx := strings.Index(text, target)
	if idx < 0 || target == "" {
		return nil
	}
	targetStart := runeCount(text[:idx])
	targetEnd := targetStart + runeCount(target)
	var hits []optionsCloseHit
	pos := 0
	for li, line := range wrapText(text, width) {
		runes := []rune(line)
		lineStart, lineEnd := pos, pos+len(runes)
		ovStart, ovEnd := max(lineStart, targetStart), min(lineEnd, targetEnd)
		if ovStart < ovEnd {
			x0 := gutterW + displayWidth(string(runes[:ovStart-lineStart]))
			x1 := gutterW + displayWidth(string(runes[:ovEnd-lineStart]))
			hits = append(hits, optionsCloseHit{y: y0 + li, x0: x0, x1: x1})
		}
		pos = lineEnd
	}
	return hits
}

func (p *optionsPanel) renderRows(pal palette, width int) ([]string, []rowHit) {
	width = max(4, width)
	isMenu := p.current == ""
	p.formCloseHits = nil
	lines, hits := make([]string, 0, len(p.rows)*2), make([]rowHit, 0, len(p.rows))
	for i := range p.rows {
		hit := rowHit{rowIdx: i, y0: len(lines), leftX: -1, rightX: -1, yesX0: -1, noX0: -1}
		if isMenu && !p.confirming && i == 0 && p.rows[i].kind == optNote {
			if _, suffix, ok := strings.Cut(p.rows[i].title, "Esc"); ok {
				p.formCloseHits = closeHintSpans(p.rows[i].title, "Esc"+suffix, max(1, width-2), 2, hit.y0)
			}
		}
		lines = append(lines, p.renderRow(&p.rows[i], i == p.focused, isMenu, pal, width, &hit)...)
		hit.y1 = len(lines)
		hits = append(hits, hit)
	}
	if len(lines) == 0 {
		lines = []string{""}
	}
	return lines, hits
}

func rowGutter(active bool, pal palette) string {
	if active {
		return pal.ink(pal.PopupEdge).Render(focusBorder) + pal.ink(pal.Base).Render(" ")
	}
	return pal.ink(pal.Base).Render("  ")
}

func appendWrapped(out []string, gutter, text string, width int, style lipgloss.Style) []string {
	for _, line := range wrapText(text, width) {
		out = append(out, gutter+style.Render(line))
	}
	return out
}

func renderTogglePills(checked bool, pal palette, leadingSpace bool) (string, int, int) {
	accent, dim, sp := pal.ink(pal.Accent), pal.ink(pal.Dim), pal.ink(pal.Base).Render(" ")
	chrome := lipgloss.NewStyle().Foreground(pal.ChromeFg).Background(pal.ChromeBg).Bold(true)
	pill := func(word string, active bool) (string, int) {
		w := displayWidth(word) + 4
		if active {
			return accent.Render("[") + chrome.Render(" "+word+" ") + accent.Render("]"), w
		}
		return dim.Render("  " + word + "  "), w
	}
	yesStr, yw := pill("Yes", checked)
	noStr, nw := pill("No", !checked)
	if leadingSpace {
		return sp + yesStr + sp + noStr, yw, nw
	}
	return yesStr + sp + noStr, yw, nw
}

func (p *optionsPanel) renderRow(row *optionRow, focused, isMenu bool, pal palette, width int, hit *rowHit) []string {
	contentW := max(1, width-2)
	titleStyle, descStyle := pal.ink(pal.Dim), pal.ink(pal.Separator)
	valStyle, arrowStyle := pal.ink(pal.Base).Bold(true), pal.ink(pal.Dim)
	if focused {
		valStyle, arrowStyle = pal.ink(pal.Accent).Bold(true), pal.ink(pal.Accent)
	}
	switch row.kind {
	case optSpacer:
		return []string{""}
	case optNote:
		style := titleStyle
		if isMenu {
			style = descStyle
		}
		return appendWrapped(nil, rowGutter(isMenu, pal), row.title, contentW, style)
	case optMenu:
		gutter, wrapped := rowGutter(true, pal), wrapText(row.title, max(1, contentW-2))
		out := make([]string, len(wrapped))
		for i, line := range wrapped {
			if i == 0 && focused {
				out[i] = gutter + pal.ink(pal.Accent).Render(focusMarker+" ") + valStyle.Render(line)
			} else if focused {
				out[i] = gutter + pal.ink(pal.Base).Render("  ") + valStyle.Render(line)
			} else {
				out[i] = gutter + pal.ink(pal.Base).Render("  "+line)
			}
		}
		return out
	case optSelect:
		gutter := rowGutter(focused, pal)
		out := appendWrapped(nil, gutter, row.title, contentW, titleStyle)
		if row.desc != "" {
			out = appendWrapped(out, gutter, row.desc, contentW, descStyle)
		}
		label := clipText(row.selectedLabel(), max(1, contentW-4))
		valY := hit.y0 + len(out)
		hit.leftX, hit.leftY, hit.rightX, hit.rightY = 2, valY, 5+displayWidth(label), valY
		return append(out, gutter+arrowStyle.Render("← ")+valStyle.Render(label)+arrowStyle.Render(" →"))
	case optToggle:
		gutter, headerText, headerStyled := rowGutter(focused, pal), row.title, titleStyle.Render(row.title)
		if row.desc != "" {
			headerText += " " + row.desc
			headerStyled += pal.ink(pal.Base).Render(" ") + descStyle.Render(row.desc)
		}
		if displayWidth(headerText)+15 <= contentW {
			pills, yw, nw := renderTogglePills(row.checked, pal, true)
			baseX := 3 + displayWidth(headerText)
			hit.yesX0, hit.yesX1, hit.yesY = baseX, baseX+yw, hit.y0
			hit.noX0, hit.noX1, hit.noY = baseX+yw+1, baseX+yw+1+nw, hit.y0
			return []string{gutter + headerStyled + pills}
		}
		out := appendWrapped(nil, gutter, row.title, contentW, titleStyle)
		if row.desc != "" {
			out = appendWrapped(out, gutter, row.desc, contentW, descStyle)
		}
		pills, yw, nw := renderTogglePills(row.checked, pal, false)
		btnY := hit.y0 + len(out)
		hit.yesX0, hit.yesX1, hit.yesY = 2, 2+yw, btnY
		hit.noX0, hit.noX1, hit.noY = 3+yw, 3+yw+nw, btnY
		return append(out, gutter+pills)
	case optInput:
		gutter, ti := rowGutter(focused, pal), row.input
		ti.TextStyle, ti.PlaceholderStyle, ti.PromptStyle = valStyle, pal.ink(pal.Dim), pal.ink(pal.Base)
		ti.Cursor.TextStyle, ti.Cursor.Style = valStyle, pal.ink(pal.Accent).Reverse(true)
		if titleW := displayWidth(row.title); titleW+11 <= contentW {
			ti.Width = max(1, contentW-titleW-2)
			return []string{gutter + titleStyle.Render(row.title) + pal.ink(pal.Base).Render(" ") + ti.View()}
		}
		out := appendWrapped(nil, gutter, row.title, contentW, titleStyle)
		ti.Width = max(1, contentW-1)
		return append(out, gutter+ti.View())
	}
	return nil
}

func (p *optionsPanel) renderActions(width int) string {
	p.actionHits = nil
	if !p.confirming {
		return ""
	}
	label := "[" + t("tui.keep_editing") + "]"
	if w := displayWidth(label); w <= width {
		p.actionHits = []optionsActionHit{{x: 0, width: w, key: tea.KeyEsc}}
		return styleFor("popup-title", themePalette(p.app.themeName())).Render(label)
	}
	return ""
}

func (p *optionsPanel) HandleMouse(x, y, bstate int) tea.Cmd {
	click := p.app.popupClick(x, y, bstate)
	if p.confirm != nil {
		p.confirm.handleWheel(x, y, bstate, nil, nil)
		if click {
			return p.clickConfirmation(x, y)
		}
		return nil
	}
	if click && !p.box.contains(x, y) {
		if p.current != "" && !p.confirming && p.report == nil && p.hasForm() {
			return p.leaveSection()
		}
		return p.requestClose()
	}
	if click && p.canCycleTabs() {
		if target := p.hitTab(x-p.headerX, y-p.headerY); target != "" {
			return p.switchTab(target)
		}
	}
	if p.report != nil {
		if delta := mouseWheelDelta(bstate); delta != 0 {
			p.report.view.SetYOffset(p.report.view.YOffset + delta*mouseScrollStep)
			p.report.keepFollowing()
		} else if click {
			return p.updateReport(tea.KeyMsg{Type: tea.KeyEsc})
		}
		return nil
	}
	if !p.hasForm() {
		if click && p.loadErr != "" {
			p.close()
		}
		return nil
	}
	if delta := mouseWheelDelta(bstate); delta != 0 {
		p.followFocus = false
		p.formView.SetYOffset(p.formView.YOffset + delta*mouseScrollStep)
		return nil
	}
	if !click || x < p.bodyX || x >= p.bodyX+p.bodyWidth {
		return nil
	}
	if p.closeHintAt(x, y) {
		return p.requestClose()
	}
	row := y - p.bodyY - p.chromeLines
	if row == p.formView.Height+1 {
		for _, hit := range p.actionHits {
			if x-p.bodyX >= hit.x && x-p.bodyX < hit.x+hit.width {
				return p.Update(tea.KeyMsg{Type: hit.key})
			}
		}
	}
	if row < 0 || row >= p.formView.Height {
		return nil
	}
	return p.clickRow(x-p.bodyX, row+p.formView.YOffset)
}

func (p *optionsPanel) closeHintAt(x, y int) bool {
	if p.current != "" || p.confirming {
		return false
	}
	localX, localY := x-p.bodyX, y-p.bodyY
	if localY < 0 || localY >= p.bodyHeight {
		return false
	}
	for _, h := range p.footerCloseHits {
		if localY == h.y && localX >= h.x0 && localX < h.x1 {
			return true
		}
	}
	row := localY - p.chromeLines
	if row < 0 || row >= p.formView.Height {
		return false
	}
	formY := row + p.formView.YOffset
	for _, h := range p.formCloseHits {
		if formY == h.y && localX >= h.x0 && localX < h.x1 {
			return true
		}
	}
	return false
}

func (p *optionsPanel) clickRow(localX, contentY int) tea.Cmd {
	var hit rowHit
	found := false
	for _, h := range p.rowHits {
		if contentY >= h.y0 && contentY < h.y1 {
			hit, found = h, true
			break
		}
	}
	if !found || hit.rowIdx < 0 || hit.rowIdx >= len(p.rows) || !p.rows[hit.rowIdx].focusable() {
		return nil
	}
	if p.current == "" {
		p.setFocusIndex(hit.rowIdx)
		p.syncMenuSelection()
		p.followFocus = true
		if p.confirming {
			return p.finishCloseConfirm()
		}
		return p.finishSection()
	}
	row := &p.rows[hit.rowIdx]
	selectDelta, toggleWant := 0, -1
	if row.kind == optSelect {
		if contentY == hit.leftY && localX == hit.leftX {
			selectDelta = -1
		} else if contentY == hit.rightY && localX == hit.rightX {
			selectDelta = 1
		}
	} else if row.kind == optToggle {
		if contentY == hit.yesY && localX >= hit.yesX0 && localX < hit.yesX1 {
			toggleWant = 1
		} else if contentY == hit.noY && localX >= hit.noX0 && localX < hit.noX1 {
			toggleWant = 0
		}
	}
	targetIdx, targetKey, targetPos := hit.rowIdx, row.key, p.focusablePosOf(hit.rowIdx)
	if p.customFocused() && targetIdx != p.focused {
		p.commitCustom()
		p.rebuildSection(targetKey, targetPos)
		targetIdx = p.focused
	} else {
		p.setFocusIndex(targetIdx)
	}
	p.followFocus = true
	if targetIdx < 0 || targetIdx >= len(p.rows) {
		return nil
	}
	if selectDelta != 0 && p.rows[targetIdx].kind == optSelect {
		return p.stepSelect(targetIdx, selectDelta)
	}
	if toggleWant >= 0 && p.rows[targetIdx].kind == optToggle && (toggleWant == 1) != p.rows[targetIdx].checked {
		return p.toggleRow(targetIdx)
	}
	return nil
}
