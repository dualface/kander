package launch

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/terminal"
	_ "github.com/dualface/kander/v2/internal/terminal/builtin"
	"github.com/dualface/kander/v2/internal/terminal/direct"
)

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

type LaunchPlan struct {
	diagnostics         *launchDiagnostics
	warning             func(string)
	sessionFinalize     func(AgentSession) error
	skipSessionMarker   bool
	judge               func() launchVerdict
	processRecord       func(pid int, running func() bool) <-chan struct{}
	sessionFileDeclared bool
	agentDef            config.AgentDefinition
	agent               string
	programStatusApp    string
	Launcher            string
	Target              terminal.Target
	originBackend       terminal.Backend
	originEnv           map[string]string
	PromptDelivery      config.PromptDelivery
	beforePrompt        func() error
	beforeAgentCommand  func() error
	Prompt              string
	rename              sessionRename
	interrupted         func() error
	extendedTimeouts    bool
}

func (p LaunchPlan) backend() terminal.Backend {
	if p.originBackend != nil {
		return p.originBackend
	}
	if backend, ok := terminal.Lookup(p.Launcher); ok {
		return backend
	}
	backend, _ := terminal.Lookup(direct.Foreground)
	return backend
}

func (p LaunchPlan) launchTimeout(base time.Duration) time.Duration {
	return config.LaunchTimeout(p.extendedTimeouts, base)
}

func (p LaunchPlan) warn(message string) {
	if p.warning != nil {
		p.warning(message)
		return
	}
	command.Notify("launch_warning", message)
}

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

func (p LaunchPlan) OccupiesTerminal() bool {
	caps := p.capabilities()
	return !caps.Container && !caps.Detached
}

func (p LaunchPlan) address(outcome LaunchOutcome) terminal.Address {
	return terminal.Address{Session: p.Target.Session, Container: outcome.Container, Pane: outcome.Pane}
}

func OpaqueAddress(plan LaunchPlan, outcome LaunchOutcome) string {
	if !plan.capabilities().Container {
		return ""
	}
	return plan.backend().OpaqueAddress(plan.address(outcome))
}

func spawnConn(plan LaunchPlan) terminal.Conn {
	if len(plan.originEnv) > 0 {
		return terminal.Conn{
			Program:  plan.Target.Program,
			Run:      terminal.SpawnRunnerWithEnv(plan.originEnv),
			RunInput: terminal.ProbeInputRunnerWithEnv(plan.originEnv),
			RunEnv:   terminal.ProbeEnvRunnerWithEnv(plan.originEnv),
		}
	}
	return terminal.Conn{Program: plan.Target.Program, Run: terminal.SpawnRunner}
}

func boundedSpawnConn(plan LaunchPlan) terminal.Conn {
	if len(plan.originEnv) > 0 {
		return terminal.Conn{
			Program:  plan.Target.Program,
			Run:      terminal.SpawnRunnerWithinWithEnv(launchCommandTimeout, plan.originEnv),
			RunInput: terminal.ProbeInputRunnerWithEnv(plan.originEnv),
			RunEnv:   terminal.ProbeEnvRunnerWithEnv(plan.originEnv),
		}
	}
	return terminal.Conn{Program: plan.Target.Program, Run: spawnRunnerWithin(launchCommandTimeout)}
}

func commandContext(deadline time.Time) (context.Context, context.CancelFunc) {
	timeout := launchCommandTimeout
	if !deadline.IsZero() {
		timeout = min(timeout, deadline.Sub(nowFn()))
	}
	return context.WithTimeout(context.Background(), timeout)
}

func probeConn(plan LaunchPlan) terminal.Conn {
	if len(plan.originEnv) > 0 {
		return terminal.Conn{
			Program:  plan.Target.Program,
			Run:      terminal.ProbeRunnerWithEnv(plan.originEnv),
			RunInput: terminal.ProbeInputRunnerWithEnv(plan.originEnv),
			RunEnv:   terminal.ProbeEnvRunnerWithEnv(plan.originEnv),
		}
	}
	return terminal.Conn{Program: plan.Target.Program, Run: terminal.ProbeRunner}
}

type LaunchOutcome struct {
	Replayed      bool
	Process       *os.Process
	Wait          func() (int, error)
	Poll          func() *int
	Container     string
	Pane          string
	SessionMarked bool
	IdentityDone  <-chan struct{}
}

type LaunchFailure struct {
	DeliveryUnknown bool
	Err             error
	CloseError      string
	Verdict         launchVerdict
	Outcome         LaunchOutcome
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

func metadataFrom(text, name string) string {
	return board.MetadataFrom(text, name)
}

func windowName(entry board.Entry, text string) string {
	title := board.TitleFrom(text)
	var b strings.Builder
	lastDash := false
	for _, r := range title {
		if r < 32 {
			continue
		}
		if r == ' ' || r == '\t' {
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
			continue
		}
		b.WriteRune(r)
		lastDash = false
	}
	label := strings.Trim(b.String(), "-")
	untitled := t("board.untitled")
	if label == "" || title == untitled {
		slug := strings.TrimSuffix(entry.TaskID[9:], "-task")
		label = slug
	}
	name := "kb-" + label
	runes := []rune(name)
	if len(runes) > 50 {
		name = string(runes[:50])
	}
	return name
}

func locationOf(plan LaunchPlan, outcome LaunchOutcome) string {
	return terminal.FormatAddress(plan.backend(), plan.address(outcome))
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
	startProcessFn      = startProcess
)
