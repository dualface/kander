package tui

import (
	"strings"

	"github.com/charmbracelet/bubbles/viewport"
	"github.com/charmbracelet/glamour"
	glamansi "github.com/charmbracelet/glamour/ansi"
	glamstyles "github.com/charmbracelet/glamour/styles"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/internal/remote"
)

type detailRender struct {
	key    string
	styled []string
	plain  []string
}

func (a *App) detailRenderWidth() int {
	_, w := a.size()
	return max(20, w-1)
}

func (a *App) renderedDetail() []string {
	doc := ""
	if a.Detail != nil {
		doc = a.Detail.Document
		if a.Detail.HandoffReport != "" {
			doc = printableText(ansi.Strip(a.Detail.HandoffReport)) + "\n\n" + doc
		}
		if a.Detail.Flow != nil {
			doc = remote.FlowText(a.Detail.Flow) + "\n\n" + doc
		}
	}
	width := a.detailRenderWidth()
	theme := a.themeName()
	key := theme + "\x00" + itoa(width) + "\x00" + doc
	if a.detailCache.key == key {
		return a.detailCache.styled
	}
	styled := renderMarkdown(doc, width, theme)
	plain := make([]string, len(styled))
	for i, line := range styled {
		plain[i] = ansi.Strip(line)
	}
	a.detailCache = detailRender{key: key, styled: styled, plain: plain}
	return styled
}

func (a *App) detailLines() []string {
	a.renderedDetail()
	return a.detailCache.plain
}

func renderMarkdown(doc string, width int, theme string) []string {
	if strings.TrimSpace(doc) == "" {
		return []string{""}
	}
	renderer, err := glamour.NewTermRenderer(
		glamour.WithStyles(markdownCanvasStyle(theme)),
		glamour.WithWordWrap(width),
		glamour.WithEmoji(),
		glamour.WithColorProfile(lipgloss.ColorProfile()),
	)
	if err != nil {
		return wrapText(doc, width)
	}
	out, err := renderer.Render(doc)
	if err != nil {
		return wrapText(doc, width)
	}
	lines := strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
	for len(lines) > 1 && strings.TrimSpace(ansi.Strip(lines[len(lines)-1])) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return []string{""}
	}
	return lines
}

func markdownCanvasStyle(theme string) glamansi.StyleConfig {
	name := resolveTheme(theme)
	key := glamstyles.LightStyle
	if themeIsDark(name) {
		key = glamstyles.DarkStyle
	}
	src, ok := glamstyles.DefaultStyles[key]
	if !ok || src == nil {
		src = glamstyles.DefaultStyles[glamstyles.DarkStyle]
	}
	style := *src
	bg := string(themePalette(name).Bg)
	style.Document.BackgroundColor = &bg
	return style
}

func (a *App) detailBody(p palette) string {
	styled := a.renderedDetail()
	plain := a.detailLines()
	selectStyle := styleFor("select", p)
	matchStyle := styleFor("match", p)
	caretStyle := styleFor("caret", p)
	out := make([]string, len(styled))
	for i := range styled {
		line := styled[i]
		text := plain[i]
		var spans [][2]int
		switch {
		case a.detailSelectionActive() && a.DetailAnchor != nil:
			spans = selectionSpansForLine(i, text, *a.DetailAnchor, a.DetailCursor, a.DetailSelectMode == "line", false)
		case a.MouseSelecting && a.MouseAnchor != nil && a.MouseCursor != nil && a.MouseAnchor.Kind == "detail":
			spans = selectionSpansForLine(i, text, [2]int{a.MouseAnchor.Line, a.MouseAnchor.Col}, [2]int{a.MouseCursor.Line, a.MouseCursor.Col}, false, true)
		}
		if len(spans) > 0 {
			line = renderSpans(text, spans, selectStyle)
		} else if a.DetailQuery != "" && len(matchSpans(text, a.DetailQuery)) > 0 {
			line = matchStyle.Render(text)
		}
		if !a.DetailSearching && i == a.DetailCursor[0] {
			line = renderCaret(text, a.DetailCursor[1], caretStyle, line, len(spans) > 0)
		}
		out[i] = line
	}
	return strings.Join(out, "\n")
}

func panelPad(p palette, content string) string {
	return p.fillLine(1) + content + p.fillLine(1)
}

func renderSpans(text string, spans [][2]int, style lipgloss.Style) string {
	if len(spans) == 0 {
		return text
	}
	n := runeCount(text)
	start, end := max(0, spans[0][0]), min(n, spans[0][1])
	if start >= end {
		return text
	}
	return sliceRunes(text, 0, start) + style.Render(sliceRunes(text, start, end)) + sliceRunes(text, end, n)
}

func renderCaret(text string, col int, style lipgloss.Style, fallback string, selected bool) string {
	if selected {
		return fallback
	}
	n := runeCount(text)
	col = min(max(col, 0), n)
	if col == n {
		return text + style.Render(" ")
	}
	return sliceRunes(text, 0, col) + style.Render(sliceRunes(text, col, col+1)) + sliceRunes(text, col+1, n)
}

func (a *App) renderDetailView() string {
	h, w := a.size()
	p := themePalette(a.themeName())
	if h < minBoardHeight || w < 20 {
		return padBlock(styleFor("bold", p).Render(a.Context.TooSmall), w, h, p)
	}
	task := Task{}
	if a.Detail != nil {
		task = *a.Detail
	}
	title := task.Title
	if title == "" {
		title = task.TaskID
	}
	state, inner, contentWidth := task.State, max(1, w-2), max(1, w-panelDetailChrome)

	label := a.Context.assessmentLabel(task)
	meta := joinNonEmpty(task.TaskID, a.Context.stateLabel(task.State), label, task.Type, a.executionLabel(task))
	if displayWidth(meta) > contentWidth {
		meta = joinNonEmpty(label, a.executionLabel(task), a.Context.stateLabel(task.State), task.TaskID, task.Type)
		if contentWidth < displayWidth(label)+7 {
			meta = label
		}
	}
	metaRow := a.panelRow(p, state, panelPad(p, styleFor("dim", p).Render(padLine(clipText(meta, contentWidth), contentWidth))), w, true)

	var ruleRow string
	if a.DetailSearching {
		prefix := a.Context.Search + ": "
		ruleRow = a.panelRow(p, state, panelPad(p, styleFor("search", p).Render(padLine(prefix+a.DetailQuery, contentWidth))), w, true)
		a.CursorY, a.CursorX = detailRuleRow, 2+displayWidth(prefix+a.DetailQuery)
	} else {
		ruleRow = a.panelRow(p, state, a.detailRule(p, task, inner), w, true)
	}

	bodyHeight := a.detailBodyHeight()
	a.detailView.Width, a.detailView.Height = contentWidth, bodyHeight
	a.detailView.SetContent(a.detailBody(p))
	a.detailView.SetYOffset(a.DetailScroll)
	view := strings.Split(a.detailView.View(), "\n")
	for i, line := range view {

		view[i] = withDefaultColors(line, p.ink(p.Base))
	}
	bodyLines := strings.Split(padBlock(strings.Join(view, "\n"), contentWidth, bodyHeight, p), "\n")
	rows := make([]string, 0, bodyHeight+3)
	rows = append(rows,
		a.panelTop(p, state, clipText(title, max(1, contentWidth-6)), "", w, true, false, false),
		metaRow,
		ruleRow,
	)
	for _, line := range bodyLines {
		rows = append(rows, a.panelRow(p, state, panelPad(p, line), w, true))
	}
	rows = append(rows, a.panelBottom(p, state, w, true))

	return lipgloss.JoinVertical(lipgloss.Left,
		a.renderHeader(p, w),
		p.fillLine(w),
		strings.Join(rows, "\n"),
		a.renderDetailStatusBar(p, w, task),
	)
}

func (a *App) renderDetailStatusBar(p palette, w int, task Task) string {
	if a.Now().Before(a.CopyNoticeUntil) && a.CopyNotice != "" {
		return styleFor("footer", p).Render(padLine(" "+clipText(a.displayNotice(), max(0, w-1)), w))
	}
	if notice := a.transientNotice(); notice != "" {
		if restartBanner, hasRestart := a.autoRestartStatus(); hasRestart {
			return renderNoticeFooterWithRestart(styleFor("footer", p), " "+notice, restartBanner, w)
		}
		return styleFor("footer", p).Render(padLine(" "+clipText(notice, max(0, w-1)), w))
	}
	segments := []string{"KANDER"}
	if task.TaskID != "" {
		segments = append(segments, task.TaskID)
	}
	if label := a.Context.stateLabel(task.State); task.State != "" {
		segments = append(segments, label)
	}
	left := " " + strings.Join(segments, "  "+a.Glyphs["vbar"]+"  ")
	right := a.Context.DetailStatusHelp + " "
	if restartBanner, hasRestart := a.autoRestartStatus(); hasRestart {
		right = restartBanner.full + " | " + a.Context.DetailStatusHelp + " "
		if displayWidth(right) > w {
			right = restartBanner.short + " | " + a.Context.DetailStatusHelp + " "
		}
		if displayWidth(right) > w {
			right = restartBanner.short + " "
		}
		if displayWidth(right) > w {
			right = clipText(restartBanner.short, max(0, w-1)) + " "
		}
		gap := w - displayWidth(left) - displayWidth(right)
		if gap < 1 {
			left = clipText(left, max(0, w-displayWidth(right)-1))
			gap = max(0, w-displayWidth(left)-displayWidth(right))
		}
		return styleFor("footer", p).Render(padLine(left+strings.Repeat(" ", gap)+right, w))
	}
	gap := w - displayWidth(left) - displayWidth(right)
	if gap < 1 {
		return styleFor("footer", p).Render(padLine(clipText(left, w), w))
	}
	return styleFor("footer", p).Render(padLine(left+strings.Repeat(" ", gap)+right, w))
}

func newDetailViewport() viewport.Model {
	return viewport.New(1, 1)
}

func (a *App) detailRule(p palette, task Task, inner int) string {
	separator := styleFor("separator", p)
	line := a.agentStatusLine(task)
	if line == "" || inner < 6 {
		return separator.Render(strings.Repeat("─", inner))
	}
	text := " " + clipText(line, inner-4) + " "
	fill := max(0, inner-2-displayWidth(text))
	return separator.Render("──") + styleFor("dim", p).Render(text) + separator.Render(strings.Repeat("─", fill))
}
