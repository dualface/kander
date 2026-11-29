package tui

import (
	"sync"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/menu"
)

type terminalToolsResult struct{ tools menu.TerminalTools }

// doctorReport runs doctor for the environment check and applyDoctorConfig takes its repairs
// into the session; tests replace them.
var (
	doctorReport      = menu.DoctorReport
	applyDoctorConfig = (*menu.Session).ApplyDoctorConfig
)

// doctorFeed hands the lines of a running doctor to the panel. Doctor never waits for the
// panel: push only appends, so a panel that closed while doctor runs leaves no goroutine
// blocked once doctor ends.
type doctorFeed struct {
	mu    sync.Mutex
	lines []menu.ReportLine
	done  bool
	// wake holds at most one pending signal that lines arrived or doctor ended.
	wake chan struct{}
}

// doctorLines is a batch of doctor lines for the panel; done means doctor ended and no batch
// follows.
type doctorLines struct {
	feed  *doctorFeed
	lines []menu.ReportLine
	done  bool
}

func newDoctorFeed() *doctorFeed {
	return &doctorFeed{wake: make(chan struct{}, 1)}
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

func (f *doctorFeed) finish() {
	f.mu.Lock()
	f.done = true
	f.mu.Unlock()
	f.signal()
}

// take returns the lines that arrived since the last take and whether doctor ended.
func (f *doctorFeed) take() ([]menu.ReportLine, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	lines := f.lines
	f.lines = nil
	return lines, f.done
}

// next waits for the next batch. Every wait ends: each push and the finish signal, and the
// panel stops waiting once a batch says done.
func (f *doctorFeed) next() tea.Cmd {
	return func() tea.Msg {
		<-f.wake
		lines, done := f.take()
		return workMsg{payload: doctorLines{feed: f, lines: lines, done: done}}
	}
}

func (p *optionsPanel) beginDoctor(tools menu.TerminalTools) tea.Cmd {
	p.doctorTools = tools
	p.doctorLines = nil
	if !tools.NeedsHerdrInstall() {
		return p.continueDoctor()
	}
	p.status = ""
	p.current = sectionDoctor
	p.bind = nil
	p.form = nil
	p.installHerdr = false
	p.confirmKind = optionsConfirmHerdr
	p.confirm = &confirmDialog{phase: confirmReady}
	return nil
}

func (p *optionsPanel) finishHerdrInstall() tea.Cmd {
	if !p.installHerdr {
		return p.continueDoctor()
	}
	p.form = nil
	p.current = ""
	p.status = t("tui.installing_herdr")
	p.app.pendingShell = func() {
		lines, _ := p.session.InstallHerdr()
		p.doctorLines = lines
		// Re-probe and continue even when the install fails; no concurrent check runs while the installer does.
		p.startDoctor(menu.CheckTerminalTools)
	}
	return nil
}

func (p *optionsPanel) continueDoctor() tea.Cmd {
	p.form = nil
	p.current = ""
	tools := p.doctorTools
	p.startDoctor(func() menu.TerminalTools { return tools })
	return nil
}

// startDoctor opens the environment check report at once, with the herdr install output
// first, and runs doctor in the background; its lines join the report as they come.
func (p *optionsPanel) startDoctor(probe func() menu.TerminalTools) {
	feed := newDoctorFeed()
	p.doctorFeed = feed
	p.status = t("tui.running_environment_check")
	p.showReport(t("tui.environment_check"), p.doctorLines, "")
	p.doctorLines = nil
	p.app.pendingWork = func() any {
		return runDoctorReport(probe(), feed)
	}
	p.app.pendingCmd = feed.next()
}

func runDoctorReport(tools menu.TerminalTools, feed *doctorFeed) doctorResult {
	before, _ := config.LoadScope(true)
	healthy := doctorReport(tools, feed.push)
	feed.finish()
	after, _ := config.LoadScope(false)
	return doctorResult{feed: feed, healthy: healthy, before: before, after: after}
}

// receiveDoctorLines adds a batch to the report of the running check and waits for the next.
// A batch of a check the panel no longer shows is dropped.
func (p *optionsPanel) receiveDoctorLines(batch doctorLines) tea.Cmd {
	if batch.feed != p.doctorFeed || p.doctorFeed == nil {
		return nil
	}
	p.appendReport(batch.lines)
	if batch.done {
		return nil
	}
	return batch.feed.next()
}

// finishDoctor ends the running check: the lines no batch carried yet, the repaired
// configuration applied to the session, and its error as a warning at the end.
func (p *optionsPanel) finishDoctor(result doctorResult) {
	if result.feed != p.doctorFeed {
		return
	}
	p.status = ""
	p.doctorFeed = nil
	if p.report == nil {
		p.showReport(t("tui.environment_check"), nil, "")
	}
	if result.feed != nil {
		lines, _ := result.feed.take()
		p.appendReport(lines)
	}
	if p.session != nil && result.after != nil {
		if err := applyDoctorConfig(p.session, result.before, result.after, p.dirty); err != nil {
			p.appendReport([]menu.ReportLine{{Level: menu.LevelWarning, Text: err.Error()}})
		}
	}
}

func (p *optionsPanel) appendReport(lines []menu.ReportLine) {
	if p.report != nil {
		p.report.lines = append(p.report.lines, lines...)
	}
}
