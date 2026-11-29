package tui

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"golang.org/x/term"

	"github.com/dualface/kander/v2/internal/install"
)

// mouseButtons is a terminal-library-independent button set, so tests can build events directly.
type mouseButtons int

const (
	buttonNone      mouseButtons = 0
	buttonLeft      mouseButtons = 1 << 0
	buttonWheelUp   mouseButtons = 1 << 1
	buttonWheelDown mouseButtons = 1 << 2
	buttonOther     mouseButtons = 1 << 3
)

type mouseTracker struct {
	down                   bool
	downX, downY           int
	lastClickX, lastClickY int
	lastClickAt            time.Time
}

const doubleClickWindow = 500 * time.Millisecond

// mapButtons converts one raw button state into the bstate bitmask of selection.go,
// recognizing press, drag, release, click and double-click along the way.
func (m *mouseTracker) mapButtons(x, y int, btns mouseButtons, when time.Time) int {
	if when.IsZero() {
		when = time.Now()
	}
	if btns&buttonWheelUp != 0 {
		return mouseBtn4Pressed
	}
	if btns&buttonWheelDown != 0 {
		return mouseBtn5Pressed
	}
	if btns&buttonLeft != 0 {
		if !m.down {
			m.down = true
			m.downX, m.downY = x, y
		}
		return mouseBtn1Pressed
	}
	if btns != 0 {
		return 0
	}
	if !m.down {
		return mouseReportPos
	}
	m.down = false
	state := mouseBtn1Released
	if x == m.downX && y == m.downY {
		if !m.lastClickAt.IsZero() && when.Sub(m.lastClickAt) <= doubleClickWindow && x == m.lastClickX && y == m.lastClickY {
			state |= mouseBtn1Double
		}
		m.lastClickAt = when
		m.lastClickX, m.lastClickY = x, y
	}
	return state
}

func isTTY(file *os.File) bool {
	return term.IsTerminal(int(file.Fd()))
}

type tickMsg time.Time

const uiTickInterval = 200 * time.Millisecond

func tickCmd() tea.Cmd {
	return tea.Tick(uiTickInterval, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// shellOut lets App ask for the terminal to be handed back temporarily to an action that occupies it
// (installing tmux). Bubble Tea leaves the alt-screen while it runs.
type shellOut struct {
	run  func()
	done func()
}

func (s *shellOut) SetStdin(io.Reader)  {}
func (s *shellOut) SetStdout(io.Writer) {}
func (s *shellOut) SetStderr(io.Writer) {}

func (s *shellOut) Run() error {
	s.run()
	return nil
}

type shellDoneMsg struct{}

// workMsg carries the result of a background task (environment checks, task starts or terminal focus).
type workMsg struct{ payload any }

type updateCheckMsg struct {
	info *install.UpdateInfo
	err  error
}

type updateApplyMsg struct {
	result install.UpdateResult
	err    error
}

// program is the Bubble Tea shell of App: it only translates events and holds no UI logic.
type program struct {
	app *App
}

func (p program) Init() tea.Cmd {
	return tea.Batch(tickCmd(), p.app.takePending(), p.app.startUpdateCheck())
}

func (p program) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch event := msg.(type) {
	case tea.WindowSizeMsg:
		oldWidth, oldHeight := p.app.Width, p.app.Height
		p.app.Width, p.app.Height = event.Width, event.Height
		p.app.clampDetailCursor()
		p.app.resizeTaskActionForm()
		p.app.resizeChat()
		if p.app.Options != nil && (oldWidth != event.Width || oldHeight != event.Height) {
			return p, p.app.Options.resizeForm()
		}
		return p, nil
	case tickMsg:
		if p.app.Now().Sub(p.app.LastRefresh) >= time.Duration(p.app.RefreshSecs)*time.Second {
			p.app.requestBoardRefresh(false)
		}
		p.app.issuesTick()
		p.app.agentStatusTick()
		p.app.activatePendingUpdate()
		p.app.probeTick()
		return p, tea.Batch(tickCmd(), p.app.takePending())
	case updateCheckMsg:
		p.app.updateCheckCancel = nil
		p.app.receiveUpdateCheck(event.info, event.err)
		return p, nil
	case updateApplyMsg:
		p.app.updateApplyCancel = nil
		p.app.receiveUpdateApply(event.result, event.err)
		if !p.app.Running {
			return p, tea.Quit
		}
		return p, nil
	case shellDoneMsg:
		return p, p.app.takePending()
	case workMsg:
		cmd := p.app.applyWork(event.payload)
		if !p.app.Running {
			return p, tea.Quit
		}
		return p, tea.Batch(cmd, p.app.takePending())
	}
	cmd := p.app.Update(msg)
	if !p.app.Running {
		return p, tea.Quit
	}
	return p, tea.Batch(cmd, p.app.takePending())
}

func (a *App) startUpdateCheck() tea.Cmd {
	if a.updateCheck == nil {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.updateCheckCancel = cancel
	check := a.updateCheck
	return func() tea.Msg {
		info, err := check(ctx)
		return updateCheckMsg{info: info, err: err}
	}
}

func (p program) View() string {
	return p.app.View()
}

// takePending takes the terminal handover requests and background tasks App has queued, returning nil when there are none.
func (a *App) takePending() tea.Cmd {
	var cmds []tea.Cmd
	if a.pendingShell != nil {
		run := a.pendingShell
		a.pendingShell = nil
		cmds = append(cmds, tea.Exec(&shellOut{run: run}, func(error) tea.Msg { return shellDoneMsg{} }))
	}
	if a.pendingWork != nil {
		work := a.pendingWork
		a.pendingWork = nil
		cmds = append(cmds, func() tea.Msg { return workMsg{payload: work()} })
	}
	if a.pendingCmd != nil {
		cmds = append(cmds, a.pendingCmd)
		a.pendingCmd = nil
	}
	if cmd := a.takeQueuedReads(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if cmd := a.takeBoardEvents(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if cmd := a.takePolicy(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if len(cmds) == 0 {
		return nil
	}
	return tea.Batch(cmds...)
}

func neutralButtons(event tea.MouseMsg) mouseButtons {
	if event.Action == tea.MouseActionRelease {
		return buttonNone
	}
	switch event.Button {
	case tea.MouseButtonNone:
		return buttonNone
	case tea.MouseButtonLeft:
		return buttonLeft
	case tea.MouseButtonWheelUp:
		return buttonWheelUp
	case tea.MouseButtonWheelDown:
		return buttonWheelDown
	}
	return buttonOther
}

func mapKey(event tea.KeyMsg) string {
	switch event.Type {
	case tea.KeyRunes:
		if len(event.Runes) == 1 {
			return string(event.Runes)
		}
		return ""
	case tea.KeySpace:
		return " "
	case tea.KeyEsc:
		return "esc"
	case tea.KeyEnter:
		return "enter"
	case tea.KeyBackspace:
		return "backspace"
	case tea.KeyTab:
		return "tab"
	case tea.KeyShiftTab:
		return "shift-tab"
	case tea.KeyLeft:
		return "left"
	case tea.KeyRight:
		return "right"
	case tea.KeyUp:
		return "up"
	case tea.KeyDown:
		return "down"
	case tea.KeyPgUp:
		return "pgup"
	case tea.KeyPgDown:
		return "pgdn"
	case tea.KeyHome:
		return "home"
	case tea.KeyEnd:
		return "end"
	case tea.KeyCtrlB:
		return "ctrl-b"
	case tea.KeyCtrlF:
		return "ctrl-f"
	case tea.KeyCtrlU:
		return "ctrl-u"
	case tea.KeyCtrlD:
		return "ctrl-d"
	case tea.KeyCtrlS:
		return "ctrl-s"
	case tea.KeyCtrlC:
		return "ctrl-c"
	}
	return ""
}

// runTUI starts Bubble Tea. The program enters the alt-screen right away, so all later loading,
// refreshing and error reporting happen on the alternate screen and never pollute the user's terminal scrollback.
func runTUI(app *App) error {
	app.probe = newBackgroundProbe(backgroundProbePeriod, backgroundProbeTimeout, backgroundProbeHold, backgroundProbeStripGrace, probeSupported())
	options := []tea.ProgramOption{
		tea.WithAltScreen(),
		tea.WithMouseCellMotion(),
	}
	if app.probe.supported {
		in := newProbeInput(os.Stdin, app.probe)
		out := newProbeOutput(os.Stdout)
		app.probe.out = out
		options = append(options, tea.WithInput(in), tea.WithOutput(out))
	}
	p := tea.NewProgram(
		program{app: app},
		options...,
	)
	app.LastRefresh = app.Now()
	if _, err := p.Run(); err != nil {
		return fmt.Errorf("%s: %w", app.Context.TermInitFail, err)
	}
	return nil
}
