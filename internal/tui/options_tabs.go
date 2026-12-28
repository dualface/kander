package tui

import (
	"path/filepath"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/version"
)

type tabHit struct {
	target string
	x0, x1 int
}

const (
	scopeChromeIndent  = 2
	tabFrameHeaderRows = 3
)

func (p *optionsPanel) viewingFlow() bool { return p != nil && p.report != nil && p.report.flow }

func (p *optionsPanel) canCycleTabs() bool {
	return p.session != nil && !p.confirming && p.confirm == nil && (p.report == nil || p.viewingFlow())
}

func tabLabel(target string) string {
	if target == config.TargetOverlay {
		return t("tui.tab_project")
	}
	return t("tui.tab_global")
}

func (p *optionsPanel) scopeTabHint() string {
	if !p.canCycleTabs() {
		return ""
	}
	return t("tui.switch_scope_tabs")
}

func (p *optionsPanel) cycleTab(delta int) tea.Cmd {
	if !p.canCycleTabs() {
		return nil
	}
	targets := p.session.AvailableTargets()
	cur := p.session.Target
	if cur == "" {
		cur = config.TargetScope
	}
	idx := max(0, slices.Index(targets, cur))
	return p.switchTab(targets[(idx+delta+len(targets))%len(targets)])
}

func (p *optionsPanel) switchTab(target string) tea.Cmd {
	if p.session == nil || p.session.Target == target {
		return nil
	}
	p.commitCustom()
	focusKey, focusIndex := p.currentFocus()
	if err := p.session.SetTarget(target); err != nil {
		p.showReport(t("tui.load_failed"), nil, err.Error())
		return nil
	}
	p.syncAppFromSession()
	p.dirty = p.session.HasUnsaved()
	if p.viewingFlow() {
		p.refreshFlowReport()
		return nil
	}
	if p.current == "" {
		return p.openRoot()
	}
	p.savedInputs = nil
	if p.session.Config != nil {
		p.launcherChoice = p.session.Config.Launcher
	}
	return p.openSectionAt(p.current, focusKey, focusIndex)
}

func (p *optionsPanel) currentFocus() (string, int) {
	if row := p.focusedRow(); row != nil && row.focusable() {
		return row.key, p.focusablePosOf(p.focused)
	}
	return "", 0
}

func projectOptionsPalette(pal palette) palette {
	tint := termenv.ConvertToRGB(termenv.RGBColor(pal.Headings["backlog"]))
	blend := func(c lipgloss.Color, amount float64) lipgloss.Color {
		base := termenv.ConvertToRGB(termenv.RGBColor(c))
		return lipgloss.Color(base.BlendRgb(tint, amount).Hex())
	}
	pal.Bg = blend(pal.Bg, 0.07)
	pal.ChromeBg = blend(pal.ChromeBg, 0.22)
	pal.Accent = blend(pal.Accent, 0.45)
	pal.PopupEdge = pal.Accent
	return pal
}

func (p *optionsPanel) viewTabFrame(global palette, screenW, screenH, inner int) (popupBox, string) {
	project := projectOptionsPalette(global)
	pal := global
	if p.session.EditingOverlay() {
		pal = project
	}
	maxBody := max(3, screenH-(tabFrameHeaderRows+1))
	title, body := p.content(pal, inner, maxBody)
	lines := trimTrailingBlank(strings.Split(body, "\n"))
	if len(lines) > maxBody {
		lines = lines[:maxBody]
	}
	if len(lines) == 0 {
		lines = []string{""}
	}
	buildFrame := func(w int) []string {
		top, mid, join := p.renderTabFrameHeader(pal, global, project, w, title)
		edge := styleFor("popup-edge", pal)
		rows := make([]string, 0, tabFrameHeaderRows+len(lines)+1)
		rows = append(rows, top, mid, join)
		for _, line := range lines {
			rows = append(rows, edge.Render("│")+padLineFill(line, w, pal)+edge.Render("│"))
		}
		return append(rows, edge.Render(borderBottomLeft+strings.Repeat("─", w)+borderBottomRight))
	}
	rows := buildFrame(inner)
	box := centerPopup(screenW, screenH, inner+2, len(rows), popupMaxWidth, true)
	if resolved := max(1, box.Width-2); resolved != inner {
		inner = resolved
		rows = buildFrame(inner)
		box = centerPopup(screenW, screenH, inner+2, len(rows), popupMaxWidth, true)
	}
	p.box = popupBox{X: box.X, Y: box.Y, Width: inner + 2, Height: len(rows)}
	p.headerX, p.headerY, p.bodyX, p.bodyY = p.box.X, p.box.Y, p.box.X+1, p.box.Y+tabFrameHeaderRows
	p.bodyWidth, p.bodyHeight, p.bodyLines = inner, len(lines), lines
	return p.box, withDefaultColors(strings.Join(rows, "\n"), pal.ink(pal.Base))
}

func (p *optionsPanel) renderScopeChrome(pal palette, width int) (string, int) {
	if p.confirming {
		return "", 0
	}
	indent, innerW := scopeChromeIndent, width-scopeChromeIndent
	if innerW < 1 {
		indent, innerW = 0, width
	}
	pad, dim := strings.Repeat(" ", indent), styleFor("popup-dim", pal)
	var lines []string
	loc := config.OverlayLocation{}
	if p.session != nil && p.session.OverlayLocation.Path != "" {
		loc = p.session.OverlayLocation
	} else if resolved, err := config.ResolveOverlayLocation(""); err == nil {
		loc = resolved
	}
	if loc.ProjectRoot != "" {
		lines = append(lines, pad+dim.Render(clipPath(t("tui.project_path", homePath(loc.ProjectRoot)), innerW)))
	}
	if p.session != nil && p.session.EditingOverlay() {
		if value := overlayChromeValue(loc); value != "" {
			lines = append(lines, pad+dim.Render(clipPath(t("tui.overlay_file", value), innerW)))
		}
	} else {
		base := ""
		if p.session != nil && p.session.BasePath != "" {
			base = p.session.BasePath
		} else if path, err := config.ConfigPath(); err == nil {
			base = path
		}
		if base != "" {
			lines = append(lines, pad+dim.Render(clipPath(t("tui.base_config", homePath(base)), innerW)))
		}
	}
	if p.policyNotice != "" {
		lines = append(lines, pad+styleFor("popup-warn", pal).Render(clipText(p.policyNotice, innerW)))
	}
	if len(lines) == 0 && p.confirm == nil && p.overlayNotice != "" {
		lines = append(lines, pad+dim.Render(clipText(p.overlayNotice, innerW)))
	}
	if len(lines) == 0 {
		return "", 0
	}
	lines = append(lines, "")
	return strings.Join(lines, "\n") + "\n", len(lines)
}

func overlayChromeValue(loc config.OverlayLocation) string {
	if loc.Path == "" {
		return ""
	}
	if !loc.Exists {
		return t("tui.overlay_missing")
	}
	if loc.ProjectRoot != "" {
		if rel, err := filepath.Rel(loc.ProjectRoot, loc.Path); err == nil && rel != "" && !strings.HasPrefix(rel, "..") {
			return rel
		}
	}
	return filepath.Base(loc.Path)
}

func padTabLabelRight(label string, width int) string {
	if width <= 0 {
		return ""
	}
	if width < 3 {
		return clipText(label, width)
	}
	text := " " + clipText(label, width-2) + " "
	return strings.Repeat(" ", max(0, width-displayWidth(text))) + text
}

func (p *optionsPanel) renderTabFrameHeader(pal, global, project palette, inner int, pageName string) (top, mid, join string) {
	targets, active := p.session.AvailableTargets(), p.session.Target
	if active == "" {
		active = config.TargetScope
	}
	labels, widths, used := make([]string, len(targets)), make([]int, len(targets)), len(targets)
	for i, target := range targets {
		label := tabLabel(target)
		if target == active && pageName != "" {
			label += " - " + pageName
		}
		labels[i], widths[i] = label, max(3, displayWidth(label)+2)
		used += widths[i]
	}
	ver := version.String()
	if ver == "" {
		ver = "dev"
	}
	restW := inner - used
	if minRest := max(5, displayWidth(ver)+2); restW < minRest {
		need := minRest - restW
		for i, target := range targets {
			if target != active || need <= 0 {
				continue
			}
			shrink := min(need, max(0, widths[i]-max(3, displayWidth(tabLabel(target))+2)))
			widths[i] -= shrink
			used -= shrink
			need -= shrink
			labels[i] = clipText(labels[i], max(1, widths[i]-2))
		}
		restW = max(1, inner-used)
	}
	edge := styleFor("popup-edge", pal)
	hline := func(first, midJoin, last string) string {
		var b strings.Builder
		b.WriteString(first)
		for i, w := range widths {
			if i > 0 {
				b.WriteString(midJoin)
			}
			b.WriteString(strings.Repeat("─", w))
		}
		b.WriteString(midJoin + strings.Repeat("─", restW) + last)
		return edge.Render(b.String())
	}
	p.tabHits, p.tabLabelRow = nil, 1
	var midB strings.Builder
	x := 0
	for i, label := range labels {
		midB.WriteString(edge.Render("│"))
		x++
		text := clipText(" "+label+" ", widths[i])
		cell := text + strings.Repeat(" ", max(0, widths[i]-displayWidth(text)))
		style := lipgloss.NewStyle().Foreground(global.Dim).Background(global.Bg)
		if targets[i] == config.TargetOverlay {
			style = style.Foreground(project.Accent).Background(project.Bg)
		}
		if targets[i] == active {
			style = lipgloss.NewStyle().Foreground(pal.ChromeFg).Background(pal.ChromeBg).Bold(true)
		}
		midB.WriteString(style.Render(cell))
		p.tabHits = append(p.tabHits, tabHit{target: targets[i], x0: x, x1: x + widths[i]})
		x += widths[i]
	}
	midB.WriteString(edge.Render("│") + padLineFill(styleFor("popup-dim", pal).Render(padTabLabelRight(version.String(), restW)), restW, pal) + edge.Render("│"))
	return hline(borderTopLeft, "┬", borderTopRight), midB.String(), hline("├", "┴", "┤")
}

func (p *optionsPanel) hitTab(x, y int) string {
	if y != p.tabLabelRow {
		return ""
	}
	for _, hit := range p.tabHits {
		if x >= hit.x0 && x < hit.x1 {
			return hit.target
		}
	}
	return ""
}
