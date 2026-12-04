package launch

import (
	"context"
	"os"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/terminal"
	_ "github.com/dualface/kander/v2/internal/terminal/builtin"
	"github.com/dualface/kander/v2/internal/terminal/direct"
)

// launchCommandTimeout caps startup terminal commands independently of probe defaults.
const launchCommandTimeout = 30 * time.Second

const (
	sessionField = board.FieldSession
	windowField  = board.FieldWindow

	notifyDefaultTimeout = 120.0
	notifyPollInterval   = 100 * time.Millisecond
	sessionDiscoverWait  = 10 * time.Second
	sessionReportBudget  = time.Second
	resumeOutputLimit    = 8192
)

// AgentSession is the session identity written into the task card so resume can wake it.
type AgentSession struct {
	Agent     string
	Reference string
}

func (s AgentSession) Render() string {
	if s.Reference == "" {
		return s.Agent
	}
	return s.Agent + " " + s.Reference
}

// LaunchPlan is the result of the launcher preflight checks run before claiming; a failed check does not claim the card.
type LaunchPlan struct {
	diagnostics     *launchDiagnostics
	warning         func(string)
	sessionFinalize func(AgentSession) error
	// judge decides what a failed launch may destroy. A launch that owns no
	// start attempt leaves it nil and always cleans up.
	judge func() launchVerdict
	// processRecord records the identity of a process without a pane. A launch
	// that owns no execution record leaves it nil.
	processRecord func(pid int, running func() bool) <-chan struct{}
	// sessionFileDeclared marks an agent whose session.file declaration means
	// its own integration reports a path-kind session identity; the proactive
	// id report is skipped for it.
	sessionFileDeclared bool
	// processName is the foreground command of the running agent; the pane
	// watch accepts it as proof that the shell got past cd.
	processName string
	// agent and programStatusApp name the agent of this launch and the OSC
	// 7501 app it declares; a program status terminal is delivered to only
	// once its pane reports that app. programStatusApp stays empty for an
	// agent that does not report, which such a terminal never waits for.
	agent            string
	programStatusApp string
	Launcher         string
	Target           terminal.Target
	PromptDelivery   config.PromptDelivery
	beforePrompt     func() error
	// beforeAgentCommand, when set, runs right before launchAgent sends the
	// agent command (the pane command or the agent process). An error stops
	// the launch before the command is sent. Only a server-mode launch binds
	// it, to record in its launch receipt that the command was sent.
	beforeAgentCommand func() error
	Prompt             string
	rename             sessionRename

	// interrupted, when set, reports a signal that stops the launch before the delivery point:
	// launchAgent calls it between its steps and in every round of a wait before the delivery
	// point, and fails with its error. Only a server-mode start or resume binds it.
	interrupted func() error

	// extendedTimeouts carries extended_launch_timeouts into the launch-time
	// waits; see launchTimeout.
	extendedTimeouts bool

	// agentDialect is the built-in agent the definition of agent derives
	// from. An agent identity terminal names a pane by the agent it
	// recognizes, which is the dialect for a custom agent name.
	agentDialect string
}

// backend returns the terminal backend of the resolved launcher. An unknown
// name launches in the foreground, as the launcher switch always did.
func (p LaunchPlan) backend() terminal.Backend {
	if backend, ok := terminal.Lookup(p.Launcher); ok {
		return backend
	}
	backend, _ := terminal.Lookup(direct.Foreground)
	return backend
}

// launchTimeout returns the budget of one launch-time wait that takes base
// when extended_launch_timeouts is off.
func (p LaunchPlan) launchTimeout(base time.Duration) time.Duration {
	return config.LaunchTimeout(p.extendedTimeouts, base)
}

// warn reports a launch warning to the caller's collector, or to stderr when
// the caller collects none.
func (p LaunchPlan) warn(message string) {
	if p.warning != nil {
		p.warning(message)
		return
	}
	command.Notify("launch_warning", message)
}

// interruption runs the interrupted hook of the plan, if any.
func (p LaunchPlan) interruption() error {
	if p.interrupted == nil {
		return nil
	}
	return p.interrupted()
}

func (p LaunchPlan) judgeFailure() launchVerdict {
	if p.judge == nil {
		return verdictCleanup
	}
	return p.judge()
}

func (p LaunchPlan) capabilities() terminal.Capabilities {
	return p.backend().Capabilities()
}

// OccupiesTerminal reports that the agent runs in the current terminal, so the
// caller must wait for it to exit.
func (p LaunchPlan) OccupiesTerminal() bool {
	caps := p.capabilities()
	return !caps.Container && !caps.Detached
}

// address is the terminal address of a launch outcome.
func (p LaunchPlan) address(outcome LaunchOutcome) terminal.Address {
	return terminal.Address{Session: p.Target.Session, Container: outcome.Container, Pane: outcome.Pane}
}

// OpaqueAddress renders the backend part of the container address of a
// launch, without the launcher prefix; it is empty without a container.
func OpaqueAddress(plan LaunchPlan, outcome LaunchOutcome) string {
	if !plan.capabilities().Container {
		return ""
	}
	return plan.backend().OpaqueAddress(plan.address(outcome))
}

// spawnConn runs launch-time terminal commands as plain child processes.
func spawnConn(plan LaunchPlan) terminal.Conn {
	return terminal.Conn{Program: plan.Target.Program, Run: terminal.SpawnRunner}
}

// boundedSpawnConn bounds each launch-time command by the startup command cap.
func boundedSpawnConn(plan LaunchPlan) terminal.Conn {
	return terminal.Conn{Program: plan.Target.Program, Run: spawnRunnerWithin(launchCommandTimeout)}
}

// commandContext keeps an observation within both the command cap and the
// remaining wait budget. Convert the clock's remaining duration to a real
// context timeout so tests can advance nowFn independently of wall time.
func commandContext(deadline time.Time) (context.Context, context.CancelFunc) {
	timeout := launchCommandTimeout
	if !deadline.IsZero() {
		timeout = min(timeout, deadline.Sub(nowFn()))
	}
	return context.WithTimeout(context.Background(), timeout)
}

// probeConn runs pane probes with process-tree ownership and probe budgets.
func probeConn(plan LaunchPlan) terminal.Conn {
	return terminal.Conn{Program: plan.Target.Program, Run: terminal.ProbeRunner}
}

// LaunchOutcome is the process or terminal address of one launch.
type LaunchOutcome struct {
	// Replayed is a read-only receipt, not a newly observed process exit.
	Replayed  bool
	Process   *os.Process
	Wait      func() (int, error)
	Poll      func() *int
	Container string
	Pane      string
	// SessionMarked: the pane carries the session marker of this launch. Only a
	// PaneMetadata backend writes one, and without it no probe can prove the
	// executor alive.
	SessionMarked bool
	// IdentityDone closes when the process identity step ended. It is nil for a
	// launch that records none.
	IdentityDone <-chan struct{}
}

// LaunchFailure is a failed launch, together with the result of closing the container created by this attempt.
type LaunchFailure struct {
	DeliveryUnknown bool
	Err             error
	CloseError      string
	Verdict         launchVerdict
	// Outcome is what the attempt left running, as far as it got.
	Outcome LaunchOutcome
}

func (f *LaunchFailure) Error() string {
	if f == nil || f.Err == nil {
		return ""
	}
	return f.Err.Error()
}

func (f *LaunchFailure) Unwrap() error {
	if f == nil {
		return nil
	}
	return f.Err
}

var (
	spawnRunnerWithin   = terminal.SpawnRunnerWithin
	lookPath            = lookPathExec
	resolveAgent        = process.ResolveAgentProgram
	newInvocation       = process.NewProcessInvocation
	newShellInvocation  = process.NewShellInvocation
	createTaskFile      = process.CreateTaskFile
	removeTaskFile      = os.Remove
	loadEffective       = func() (*config.Config, error) { return config.Load(false) }
	currentInstallPaths = config.CurrentInstallPaths
	newUUID             = randomUUID
	runtimeWindows      = func() bool { return isWindowsGOOS() }
	stdinIsTTY          = func() bool { return fileIsTTY(os.Stdin) }
	stdoutIsTTY         = func() bool { return fileIsTTY(os.Stdout) }
	stderrIsTTY         = func() bool { return fileIsTTY(os.Stderr) }
	sleepFn             = time.Sleep
	nowFn               = time.Now
	recordWindowFn      = board.RecordExecutionWindow
	startProcessFn      = startProcess
	loadBoardFn         = board.LoadBoard
	locateFn            = board.Locate
	readDocumentFn      = board.ReadDocument
	beginStartFn        = board.BeginTaskStart
	confirmStartFn      = board.ConfirmTaskStart
	readStandingFn      = board.ReadExecutionStanding
)
