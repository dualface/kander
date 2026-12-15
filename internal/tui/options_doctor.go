package tui

import (
	"slices"
	"strings"
	"sync"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/flow"
	"github.com/dualface/kander/v2/internal/menu"
)

type terminalToolsResult struct{ tools menu.TerminalTools }

var (
	doctorReport      = menu.DoctorReport
	applyDoctorConfig = (*menu.Session).ApplyDoctorConfig
)

type doctorFeed struct {
	mu     sync.Mutex
	lines  []menu.ReportLine
	done   bool
	result doctorResult
	wake   chan struct{}
}

type doctorLines struct {
	feed   *doctorFeed
	lines  []menu.ReportLine
	done   bool
	result doctorResult
}

func (f *doctorFeed) signal() {
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

func (f *doctorFeed) push(line menu.ReportLine) {
	f.mu.Lock()
	f.lines = append(f.lines, line)
	f.mu.Unlock()
	f.signal()
}

func (f *doctorFeed) finish(result doctorResult) {
	f.mu.Lock()
	f.done, f.result = true, result
	f.mu.Unlock()
	f.signal()
}

func (f *doctorFeed) next() tea.Cmd {
	return func() tea.Msg {
		<-f.wake
		f.mu.Lock()
		batch := doctorLines{feed: f, lines: f.lines, done: f.done, result: f.result}
		f.lines = nil
		f.mu.Unlock()
		return workMsg{payload: batch}
	}
}

func (p *optionsPanel) beginDoctor(tools menu.TerminalTools) tea.Cmd {
	p.doctorTools, p.doctorLines = tools, nil
	if !tools.NeedsHerdrInstall() {
		p.rows, p.current = nil, ""
		p.startDoctor(func() menu.TerminalTools { return tools })
		return nil
	}
	p.status, p.current, p.rows, p.installHerdr = "", sectionDoctor, nil, false
	p.confirmKind, p.confirm = optionsConfirmHerdr, &confirmDialog{phase: confirmReady}
	return nil
}

func (p *optionsPanel) finishHerdrInstall() tea.Cmd {
	p.rows, p.current = nil, ""
	if !p.installHerdr {
		tools := p.doctorTools
		p.startDoctor(func() menu.TerminalTools { return tools })
		return nil
	}
	p.status = t("tui.installing_herdr")
	p.app.pendingShell = func() {
		p.doctorLines, _ = p.session.InstallHerdr()
		p.startDoctor(menu.CheckTerminalTools)
	}
	return nil
}

func (p *optionsPanel) startDoctor(probe func() menu.TerminalTools) {
	feed := &doctorFeed{wake: make(chan struct{}, 1)}
	p.doctorFeed, p.status = feed, t("tui.running_environment_check")
	p.showReport(t("tui.environment_check"), p.doctorLines, "")
	p.doctorLines, p.report.grows, p.report.follow = nil, true, true
	p.app.pendingWork = func() any {
		before, _ := config.LoadScope(true)
		healthy := doctorReport(probe(), feed.push)
		after, _ := config.LoadScope(false)
		feed.finish(doctorResult{healthy: healthy, before: before, after: after})
		return nil
	}
	p.app.pendingCmd = feed.next()
}

func (p *optionsPanel) appendReport(lines []menu.ReportLine) {
	if p.report != nil {
		p.report.lines = append(p.report.lines, lines...)
	}
}

func (p *optionsPanel) finishDoctor(result doctorResult) {
	p.status = ""
	if p.session != nil && result.after != nil {
		if err := applyDoctorConfig(p.session, result.before, result.after, p.dirty); err != nil {
			p.appendReport([]menu.ReportLine{{Level: menu.LevelWarning, Text: err.Error()}})
		}
	}
}

func (p *optionsPanel) receiveDoctorLines(batch doctorLines) tea.Cmd {
	if batch.feed != p.doctorFeed || p.doctorFeed == nil {
		return nil
	}
	p.appendReport(batch.lines)
	if !batch.done {
		return batch.feed.next()
	}
	p.doctorFeed = nil
	p.finishDoctor(batch.result)
	return nil
}

func (p *optionsPanel) openFlow() {
	if p.session == nil {
		return
	}
	if p.flowScale == "" {
		p.flowScale = "large"
	}
	p.refreshFlowReport()
	p.rows = nil
}

func (p *optionsPanel) refreshFlowReport() {
	if p.session == nil {
		return
	}
	if p.flowScale != "large" && p.flowScale != "small" {
		p.flowScale = "large"
	}
	body := renderFlowChart(flow.BuildChart(p.session.Config, p.flowScale), max(24, p.innerWidth()), newFlowText())
	parts := make([]string, len(config.TaskScales))
	for i, scale := range config.TaskScales {
		prefix := "  "
		if scale == p.flowScale {
			prefix = "▸ "
		}
		parts[i] = prefix + t("tui.review_group_"+scale)
	}
	lines := make([]menu.ReportLine, 0, len(body)+2)
	lines = append(lines, menu.ReportLine{Level: menu.LevelNote, Text: strings.Join(parts, "   ")}, menu.ReportLine{})
	for _, row := range body {
		lines = append(lines, menu.ReportLine{Level: menu.LevelInfo, Text: row})
	}
	title := t("flow.title")
	if p.dirty {
		title += t("tui.unsaved")
	}
	p.showReport(title, lines, "")
}

func (p *optionsPanel) cycleFlowScale(delta int) {
	scales := config.TaskScales
	p.flowScale = scales[(max(0, slices.Index(scales, p.flowScale))+delta+len(scales))%len(scales)]
	p.refreshFlowReport()
}
