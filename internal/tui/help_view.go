package tui

import (
	"strings"

	"github.com/charmbracelet/bubbles/viewport"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type helpEntry struct {
	Keys string
	Desc string
}

type helpGroup struct {
	Title   string
	Entries []helpEntry
}

func (a *App) boardHelpGroups() []helpGroup {
	return []helpGroup{
		{
			Title: t("tui.board"),
			Entries: []helpEntry{
				{"←→ hl", t("tui.switch_column")},
				{"↑↓ jk", t("tui.switch_task")},
				{"PgUp PgDn", t("tui.page")},
				{"Enter", t("tui.task_detail")},
				{"/", t("tui.search_2")},
				{"y", t("tui.copy_task_id")},
				{"m", t("actions.menu")},
				{"g", t("tui.browse_github_issues")},
				{"p", t("tui.overview_help")},
				{"c", t("tui.chat_help")},
				{"- =", t("tui.columns_on_screen")},
				{"a", t("tui.archived_columns")},
				{"t", t("tui.cycle_theme")},
				{"o", t("tui.options")},
				{"u", t("upgrade.help_entry")},
				{"n", t("rules_status.help_entry")},
				{"w", t("whatsnew.help_entry")},
				{"r", t("tui.refresh_now")},
				{"? q", t("tui.help_quit")},
			},
		},
		{
			Title:   t("tui.issues_overlay"),
			Entries: a.issuesHelpEntries(),
		},
		{
			Title: t("tui.overview_help_title"),
			Entries: []helpEntry{
				{"←→↑↓ hjkl", t("tui.overview_help_select")},
				{"Tab Shift+Tab", t("tui.overview_help_select")},
				{"Space", t("tui.overview_help_pin")},
				{"s", t("tui.overview_help_sort")},
				{"Enter", t("tui.overview_help_switch")},
				{"PgUp PgDn", t("tui.overview_help_page")},
				{"r", t("tui.refresh_now")},
				{"p Esc", t("tui.overview_help_back")},
				{"q", t("tui.help_quit")},
			},
		},
		{
			Title: t("tui.task_detail_2"),
			Entries: []helpEntry{
				{"hjkl ←→↑↓", t("tui.move_cursor")},
				{"w b e W B E", t("tui.word_motions")},
				{"0 ^ $", t("tui.line_start_end")},
				{"{ } %", t("tui.para_match")},
				{"f F t T ; ,", t("tui.find_char")},
				{"iw aw i` a\" count", t("tui.text_objects")},
				{"Ctrl-d Ctrl-u", t("tui.half_page")},
				{"Ctrl-f Ctrl-b", t("tui.full_page")},
				{"gg G", t("tui.top_bottom")},
				{"/ n N", t("tui.search_and_jump")},
				{"v V o", t("tui.char_line_select")},
				{"y yy Y", t("tui.copy_selection")},
				{"q Esc", t("tui.back_to_board")},
			},
		},
		{
			Title: t("tui.mouse"),
			Entries: []helpEntry{
				{t("tui.click"), t("tui.focus_column_or_task")},
				{t("tui.double_click"), t("tui.open_task_detail")},
				{t("tui.drag"), t("tui.copy_text")},
				{t("tui.wheel"), t("tui.cards_document")},
			},
		},
		{
			Title: t("tui.import_help_title"),
			Entries: []helpEntry{
				{"y", t("tui.import_help_confirm")},
				{"n Esc", t("tui.import_help_skip")},
				{"x", t("tui.import_help_dismiss")},
				{"o", t("tui.import_help_options")},
			},
		},
		{
			Title:   t("tui.agent_status_title"),
			Entries: agentStatusHelpEntries(),
		},
	}
}

func (a *App) issuesHelpEntries() []helpEntry {
	entries := []helpEntry{
		{"↑↓ jk", t("tui.switch_issue")},
		{"PgUp PgDn", t("tui.scroll_issue")},
		{"Enter", t("tui.open_issue_detail")},
		{"/", t("tui.search_issues")},
		{"Tab", t("tui.cycle_issue_state")},
		{"l", t("tui.filter_issues_by_label")},
	}
	if a != nil && a.Issues != nil && a.issuesSelectedNumber() > 0 {
		if card, ok := a.issuesSelectedBound(); ok {
			if card.State == "backlog" {
				entries = append(entries, helpEntry{"s", t("tui.issues_refine_help")})
			}
			if card.WorkReady {
				entries = append(entries, helpEntry{"s", t("tui.issues_result_help")})
			}
			entries = append(entries, helpEntry{"g", t("tui.jump_to_local_card")})
		} else {
			entries = append(entries,
				helpEntry{"i", t("tui.import_issue")},
				helpEntry{"s", t("tui.issues_takeover_help")},
			)
		}
	}
	return append(entries,
		helpEntry{"r", t("tui.refresh_issues")},
		helpEntry{"o", t("tui.open_issue_in_browser")},
		helpEntry{"Esc q", t("tui.back_or_close")},
	)
}

func (a *App) renderHelp() (popupBox, string) {
	h, w := a.size()
	p := themePalette(a.themeName())
	groups := a.boardHelpGroups()
	rendered := make([]string, 0, len(groups))
	for _, group := range groups {
		rendered = append(rendered, renderHelpGroup(p, group))
	}

	left := joinBlocksVertical(p, rendered[0], rendered[1], rendered[2])
	right := joinBlocksVertical(p, rendered[3], rendered[4], rendered[5], rendered[6])
	height := blockHeight(left)
	if got := blockHeight(right); got > height {
		height = got
	}
	left = padBlock(left, blockWidth(left), height, p)
	right = padBlock(right, blockWidth(right), height, p)
	body := lipgloss.JoinHorizontal(lipgloss.Top, left, p.fillColumn(3, height), right)

	available := w - 8
	if available > 108 {
		available = 108
	}
	if blockWidth(body) > available-4 {
		body = joinBlocksVertical(p, rendered...)
	}

	frame := popup{Title: t("tui.key_bindings"), Hint: t("tui.help_mouse_hint"), MaxWidth: available}
	inner := blockWidth(body)
	if width := displayWidth(frame.Hint); width > inner {
		inner = width
	}
	if width := displayWidth(frame.Title); width > inner {
		inner = width
	}
	inner = frame.inner(w, h, inner)
	body = ansi.Wrap(body, inner, "")
	a.helpView.Width = inner
	a.helpView.Height = max(1, min(blockHeight(body), h-2-frame.chrome()))
	a.helpView.SetContent(body)
	a.helpView.SetYOffset(a.helpView.YOffset)
	box, _, out := frame.render(p, w, h, inner, a.helpView.View())
	a.helpBox = box
	return box, out
}

func joinBlocksVertical(p palette, blocks ...string) string {
	width := 0
	for _, block := range blocks {
		if got := blockWidth(block); got > width {
			width = got
		}
	}
	lines := make([]string, 0, len(blocks))
	for i, block := range blocks {
		if i > 0 {
			lines = append(lines, p.fillLine(width))
		}
		lines = append(lines, padBlock(block, width, blockHeight(block), p))
	}
	return strings.Join(lines, "\n")
}

func blockWidth(block string) int {
	width := 0
	for _, line := range strings.Split(block, "\n") {
		if got := ansi.StringWidth(line); got > width {
			width = got
		}
	}
	return width
}

func blockHeight(block string) int {
	return len(strings.Split(block, "\n"))
}

func renderHelpGroup(p palette, group helpGroup) string {
	keyWidth := 0
	for _, entry := range group.Entries {
		if width := displayWidth(entry.Keys); width > keyWidth {
			keyWidth = width
		}
	}
	lines := []string{styleFor("popup-group", p).Render(group.Title)}
	for _, entry := range group.Entries {
		lines = append(lines,
			styleFor("popup-title", p).Render(padLine(entry.Keys, keyWidth))+
				p.fillLine(2)+styleFor("popup", p).Render(entry.Desc))
	}
	return strings.Join(lines, "\n")
}

func (a *App) openHelp() {
	a.Help = true
	a.helpView = viewport.New(1, 1)
}
