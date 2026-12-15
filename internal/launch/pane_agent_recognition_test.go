package launch

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/cli"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/terminal/builtin"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/spf13/cobra"
)

// recognitionBackend reports the agent TUI as ready at once but names the pane
// agent only after unrecognized polls, like herdr while it detects a new agent.
type recognitionBackend struct {
	terminal.Backend
	name         string
	unrecognized int
	polls        int
	delivered    []string
	pollsAtSend  int
}

func (b *recognitionBackend) Name() string                        { return b.name }
func (b *recognitionBackend) Executable() string                  { return os.Args[0] }
func (b *recognitionBackend) AutoDetect(func(string) string) bool { return false }
func (b *recognitionBackend) Capabilities() terminal.Capabilities {
	return terminal.Capabilities{Container: true, AgentIdentity: true}
}

// ParseAddress claims only this backend's own addresses: the registry is
// global, so later tests probe every registered backend.
func (b *recognitionBackend) ParseAddress(value string) (terminal.Address, bool) {
	pane, ok := strings.CutPrefix(value, b.name+":")
	return terminal.Address{Pane: pane, Container: "tab"}, ok
}
func (b *recognitionBackend) ReadOutput(context.Context, terminal.Conn, string) (string, error) {
	return "? for help", nil
}
func (b *recognitionBackend) PaneFacts(context.Context, terminal.Conn, string) (terminal.PaneFacts, error) {
	b.polls++
	if b.polls <= b.unrecognized {
		return terminal.PaneFacts{}, nil
	}
	return terminal.PaneFacts{Agent: "droid", AgentStatus: "idle"}, nil
}
func (b *recognitionBackend) DeliverText(_ context.Context, _ terminal.Conn, _ string, text string) error {
	b.delivered = append(b.delivered, text)
	b.pollsAtSend = b.polls
	return nil
}

func recognitionPlan(t *testing.T, backend *recognitionBackend) LaunchPlan {
	t.Helper()
	terminal.Register(backend)
	previousNow, previousSleep := nowFn, sleepFn
	t.Cleanup(func() { nowFn, sleepFn = previousNow, previousSleep })
	clock := time.Unix(1_800_000_000, 0)
	nowFn = func() time.Time { return clock }
	sleepFn = func(d time.Duration) { clock = clock.Add(d) }
	return LaunchPlan{
		Launcher:       backend.name,
		Prompt:         "Execute Kanban task",
		PromptDelivery: config.PromptDelivery{Mode: "pane", Ready: &config.PromptReady{Match: "? for help", TimeoutMS: 2000}},
	}
}

func TestPaneDeliveryWaitsForTheBackendToRecognizeTheAgent(t *testing.T) {
	backend := &recognitionBackend{name: "recognition-late-" + terminal.ProjectKey(t.TempDir()), unrecognized: 3}
	plan := recognitionPlan(t, backend)
	testassert.NoErr(t, completePaneDelivery(plan, LaunchOutcome{Container: "tab", Pane: "pane"}, "task"))
	testassert.False(t, len(backend.delivered) != 1 || backend.delivered[0] != plan.Prompt, "delivered=%q", backend.delivered)
	testassert.Eq(t, backend.pollsAtSend, 4, "prompt sent after")
}

func TestPaneDeliveryStillSendsWhenTheAgentStaysUnrecognized(t *testing.T) {
	backend := &recognitionBackend{name: "recognition-never-" + terminal.ProjectKey(t.TempDir()), unrecognized: 1 << 30}
	plan := recognitionPlan(t, backend)
	testassert.NoErr(t, completePaneDelivery(plan, LaunchOutcome{Container: "tab", Pane: "pane"}, "task"))
	testassert.Eq(t, len(backend.delivered), 1, "an unrecognized pane must still get the prompt at the deadline")
	want := int(2 * time.Second / notifyPollInterval)
	testassert.False(t, backend.pollsAtSend != want, "polled %d times, want %d within the ready deadline", backend.pollsAtSend, want)
}

func TestTmuxPaneDeliveryWaitsBeforeSessionDiscovery(t *testing.T) {
	testkit.SkipOnWindows(t, "POSIX terminal fakes")
	root, _, bin := setupBoard(t)
	cfg := usePaneAgent(t, root, bin, "tmux")
	t.Setenv("KANBAN_TMUX_READY_AFTER", "2")
	t.Setenv("KANBAN_TMUX_PANE_OUTPUT", "TUI_READY")
	log := filepath.Join(root, "tmux.log")
	freezeClock(t)
	advance := sleepFn
	waited := false
	sleepFn = func(d time.Duration) {
		waited = true
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(log+".send-keys"))), "prompt sent before ready")
		advance(d)
	}
	plan, err := prepareLaunch("tmux", filepath.Dir(root), "start")
	testassert.NoErr(t, err)
	testassert.NoErr(t, applyAgentDelivery(&plan, cfg, "panecli"))
	program, err := requireAgentProgram("panecli", cfg)
	testassert.NoErr(t, err)
	inv, err := launchInvocation(plan, *program, attachPrompt(&plan, []string{"--interactive"}, "task prompt"))
	testassert.NoErr(t, err)
	discovered := false
	callback := func() (AgentSession, error) {
		discovered = true
		order := mustRead(t, log+".order")
		testassert.
			// The display-message line is the pane watch, which answers on its first
			// poll because the pane reports the startup directory.
			Contains(t, order, "respawn-pane\ndisplay-message\ncapture-pane\ncapture-pane\nsend-keys\nsend-keys\n", "launch, readiness and delivery out of order")
		sent := mustRead(t, log+".send-keys")
		testassert.Eq(t, sent, "send-keys\n-t\n%9\n-l\ntask prompt\nsend-keys\n-t\n%9\nEnter\n", "prompt and Enter must be separate calls before session discovery")
		return AgentSession{Agent: "panecli", Reference: "discovered-session"}, nil
	}
	testassert.NoErr(t, testassert.ErrOf(launchAgent(plan, root, "pane-order", inv, nil, callback, nil)))
	testassert.False(t, !waited || !discovered, "waited=%v discovered=%v", waited, discovered)
	testassert.Eq(t, strings.TrimSpace(mustRead(t, log+".pane-session")), "discovered-session", "session marker")
}

// initTestPolicy gives the fixture project a project policy with the default values, so the
// commands a test runs carry no project_policy_unset remark and their output stays the one the
// test pins.
func initTestPolicy(t *testing.T, session *remote.Session) {
	t.Helper()
	putTestPolicy(t, session, config.DefaultConfig())
}

// putTestPolicy makes the policy values of cfg the project policy: the policy, not the local
// configuration, decides them once a project has one.
func putTestPolicy(t *testing.T, session *remote.Session, cfg *config.Config) {
	t.Helper()
	current, err := session.Project.Policy(t.Context())
	testassert.NoErr(t, err)
	values := testkit.MarshalJSON(t, config.PolicyValuesOf(cfg))
	testassert.NoErr(t, testassert.ErrOf(session.Project.PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: current.Revision, Values: values})))
	testassert.NoErr(
		// The session works with the policy it wrote, as a command that opens the project after the
		// write would; requests that depend on the policy carry its revision.
		t, session.RefreshPolicy(t.Context()))
}

const (
	lineAgentOutEnv  = "KANDER_LINE_AGENT_OUT"
	lineAgentExitEnv = "KANDER_LINE_AGENT_EXIT"
	lineAgentArg     = "line-agent"
)

type lineAgentReport struct {
	Args []string
	Env  map[string]*string
}

// serveLineAgent turns the test binary into the agent of a PowerShell line
// test: it records its arguments and the forwarded variables and exits with
// the requested code.
func serveLineAgent() {
	out := os.Getenv(lineAgentOutEnv)
	if out == "" || len(os.Args) < 2 || os.Args[1] != lineAgentArg {
		return
	}
	report := lineAgentReport{Args: os.Args[2:], Env: map[string]*string{}}
	for _, name := range terminal.ForwardedEnv() {
		if value, ok := os.LookupEnv(name); ok {
			report.Env[name] = &value
		}
	}
	data, err := json.Marshal(report)
	if err != nil {
		os.Exit(90)
	}
	if err := os.WriteFile(out, data, 0o600); err != nil {
		os.Exit(91)
	}
	code, err := strconv.Atoi(os.Getenv(lineAgentExitEnv))
	if err != nil {
		os.Exit(92)
	}
	os.Exit(code)
}

// linePowerShell is the container shell: powershell.exe on Windows, where its
// absence fails, and pwsh elsewhere when it is installed.
func linePowerShell(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		path, err := exec.LookPath("powershell.exe")
		testassert.NoErr(t, err, "powershell.exe is the herdr-core container shell")
		return path
	}
	path, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh is not installed")
	}
	return path
}

// typedLine is the line the herdr-core definition sends for invocation, and
// the command part of it.
func typedLine(t *testing.T, invocation process.ProcessInvocation, env map[string]string) (line, command string) {
	t.Helper()
	saved := runtimeWindows
	runtimeWindows = func() bool { return true }
	defer func() { runtimeWindows = saved }()
	command, err := paneCommand(invocation)
	testassert.NoErr(t, err)
	backend, err := builtin.DefinitionBackend("herdr-core", builtin.HerdrCore, func(name string) string { return env[name] })
	testassert.NoErr(t, err)
	conn := terminal.Conn{Program: "hc", Run: func(_ context.Context, _ string, args []string) (probe.Result, error) {
		line = args[len(args)-1]
		return probe.Result{Stdout: "{}"}, nil
	}}
	testassert.NoErr(t, backend.RunCommand(conn, "t8", "", command, false))
	return line, command
}

type openShell struct {
	done chan error
}

// startShell types line into a shell whose stdin stays open, as in a terminal.
// Windows PowerShell 5.1 decodes a redirected stdin by the console code page,
// so the line travels as ASCII and is restored, checked and then run.
func startShell(t *testing.T, shell, line string) *openShell {
	t.Helper()
	received := filepath.Join(t.TempDir(), "received")
	cmd := exec.Command(shell, "-NoLogo", "-NoProfile", "-Command", "-")
	stdin, err := cmd.StdinPipe()
	testassert.NoErr(t, err)
	cmd.WaitDelay = 2 * time.Second
	testassert.NoErr(t, cmd.Start())
	s := &openShell{done: make(chan error, 1)}
	go func() { s.done <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = stdin.Close()
	})
	encode := func(text string) string {
		return "[Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('" + base64.StdEncoding.EncodeToString([]byte(text)) + "'))"
	}
	typed := fmt.Sprintf("$kdrLine=%s; [IO.File]::WriteAllText(%s, $kdrLine); . ([scriptblock]::Create($kdrLine))\n", encode(line), encode(received))
	testassert.NoErr(t, testassert.ErrOf(io.WriteString(stdin, typed)))
	deadline := time.Now().Add(30 * time.Second)
	for {
		if data, err := os.ReadFile(received); err == nil && string(data) == line {
			return s
		}
		if time.Now().After(deadline) {
			data, err := os.ReadFile(received)
			t.Fatalf("the shell received %q (%v), want %q", data, err, line)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (s *openShell) exitCode(t *testing.T) int {
	t.Helper()
	select {
	case err := <-s.done:
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode()
		}
		testassert.NoErr(t, err)
		return 0
	case <-time.After(30 * time.Second):
		t.Fatal("the shell stayed open after the agent ended")
		return -1
	}
}

func lineInvocation(t *testing.T, program process.AgentProgram, args ...string) process.ProcessInvocation {
	t.Helper()
	invocation, err := process.NewShellInvocation(program, append([]string{lineAgentArg}, args...), nil)
	testassert.NoErr(t, err)
	return invocation
}

func readLineReport(t *testing.T, out string) lineAgentReport {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		var report lineAgentReport
		data, err := os.ReadFile(out)
		if err == nil && json.Unmarshal(data, &report) == nil {
			return report
		}
		testassert.False(t, time.Now().After(deadline), "the agent wrote no report: %q %v", data, err)
		time.Sleep(20 * time.Millisecond)
	}
}

func TestPowerShellLine(t *testing.T) {
	shell := linePowerShell(t)
	self, err := os.Executable()
	testassert.NoErr(t, err)
	agent := process.AgentProgram{Path: self}
	setup := func(t *testing.T, code int) string {
		out := filepath.Join(t.TempDir(), "report.json")
		t.Setenv(lineAgentOutEnv, out)
		t.Setenv(lineAgentExitEnv, strconv.Itoa(code))
		for _, name := range terminal.ForwardedEnv() {
			t.Setenv(name, "")
		}
		return out
	}

	t.Run("values arrive verbatim", func(t *testing.T) {
		out := setup(t, 0)
		args := []string{
			"with space", "中文 路径", "O'Brien", "a\u2018b", "a\u2019b", "a\u201ab", "a\u201bb", "",
			`say "hi"`, "100% %PATH%", "!PATH!", "a&b", "a|b", "a^b", `C:\dir with space\`, `back\"quote`, "<in>", "(p)", "$env:PATH", "`tick",
		}
		env := map[string]string{
			"KANBAN_DIR":         "C:\\看板 dir\\O'Brien \u2018\u2019\u201a\u201b",
			"KANDER_LANG":        "cn",
			"KANDER_CLIENT_HOME": "C:\\work\\client O\u2019Brien",
		}
		// A stale value of the terminal service must not survive.
		t.Setenv("KANDER_CONFIG", "stale")
		line, _ := typedLine(t, lineInvocation(t, agent, args...), env)
		testassert.Eq(t, startShell(t, shell, line).exitCode(t), 0, "exit")
		report := readLineReport(t, out)
		testassert.True(t, slices.Equal(report.Args, args), "args=%q\nwant %q", report.Args, args)
		for name, want := range env {
			got := report.Env[name]
			testassert.False(t, got == nil || *got != want, "%s=%v, want %q", name, got, want)
		}
		testassert.Nil(t, report.Env["KANDER_CONFIG"], "an unset variable kept")
	})

	t.Run("a typographic quote runs nothing", func(t *testing.T) {
		out := setup(t, 0)
		marker := filepath.Join(t.TempDir(), "injected")
		payload := "x\u2019; [IO.File]::WriteAllText('" + marker + "','x'); \u2019"
		line, _ := typedLine(t, lineInvocation(t, agent, payload), map[string]string{"KANBAN_DIR": payload})
		startShell(t, shell, line).exitCode(t)
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(marker))), "the value ran as a command")
		report := readLineReport(t, out)
		testassert.True(t, slices.Equal(report.Args, []string{payload}), "args=%q", report.Args)
	})

	for _, code := range []int{0, 7} {
		t.Run("exit "+strconv.Itoa(code), func(t *testing.T) {
			setup(t, code)
			line, _ := typedLine(t, lineInvocation(t, agent), nil)
			testassert.Eq(t, startShell(t, shell, line).exitCode(t), code, "exit")
		})
	}

	t.Run("control without finally stays open", func(t *testing.T) {
		out := setup(t, 7)
		_, command := typedLine(t, lineInvocation(t, agent), nil)
		s := startShell(t, shell, command)
		readLineReport(t, out)
		select {
		case err := <-s.done:
			t.Fatalf("the shell ended without the finally block: %v", err)
		case <-time.After(2 * time.Second):
		}
	})

	missing := filepath.Join(t.TempDir(), "no-such-program")
	for name, invocation := range map[string]process.ProcessInvocation{
		"agent cannot start":       lineInvocation(t, process.AgentProgram{Path: missing}),
		"interpreter cannot start": {Argv: []string{missing}},
	} {
		t.Run(name, func(t *testing.T) {
			setup(t, 0)
			line, _ := typedLine(t, invocation, nil)
			testassert.NotEq(t, startShell(t, shell, line).exitCode(t), 0, "a failed start exited 0")
		})
	}

	t.Run("a program path with operators and odd quotes", func(t *testing.T) {
		out := setup(t, 0)
		dir := filepath.Join(t.TempDir(), "agent & (x) ^ !A! %B% O'Brien \u2019 中文")
		testassert.NoErr(t, os.Mkdir(dir, 0o755))
		program := filepath.Join(dir, filepath.Base(self))
		data := []byte(testkit.ReadFile(t, self))
		testassert.NoErr(t, os.WriteFile(program, data, 0o755))
		marker := filepath.Join(t.TempDir(), "injected")
		args := []string{
			`one " quote`, `x"&echo.>` + marker + `&"`, `q"|echo.>` + marker, `z^&echo.>` + marker,
			`"`, `%COMSPEC%&echo.>` + marker, `!COMSPEC!&echo.>` + marker, `tail\`, "last",
		}
		line, _ := typedLine(t, lineInvocation(t, process.AgentProgram{Path: program}, args...), nil)
		testassert.Eq(t, startShell(t, shell, line).exitCode(t), 0, "exit")
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(marker))), "a value ran as a command")
		report := readLineReport(t, out)
		testassert.True(t, slices.Equal(report.Args, args), "args=%q\nwant %q", report.Args, args)
	})

	// Only Windows has cmd.exe, the second parser of the line; elsewhere there
	// is nothing to test, and a skip here would hide nothing on Windows.
	if runtime.GOOS == "windows" {
		t.Run("cmd script runs nothing", func(t *testing.T) {
			out := setup(t, 0)
			dir := t.TempDir()
			script := filepath.Join(dir, "agent shim.cmd")
			t.Setenv("KANDER_LINE_AGENT_PATH", self)
			testassert.NoErr(t, os.WriteFile(script, []byte("@\"%KANDER_LINE_AGENT_PATH%\" %*\r\n@exit /b %ERRORLEVEL%\r\n"), 0o755))
			marker := filepath.Join(dir, "injected")
			args := []string{
				`x"&echo.>` + marker + `&"`, `y|echo.>` + marker, `z^&echo.>` + marker,
				`%COMSPEC%&echo.>` + marker, `!COMSPEC!&echo.>` + marker, `q"|echo.>` + marker,
			}
			line, _ := typedLine(t, lineInvocation(t, process.AgentProgram{Path: script, Batch: true}, args...), nil)
			testassert.Eq(t, startShell(t, shell, line).exitCode(t), 0, "exit")
			testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(marker))), "a value ran as a command")
			readLineReport(t, out)
		})
	}
}

// foregroundClaude installs a fake claude: it needs no session discovery.
func foregroundClaude(t *testing.T, bin, script string) {
	t.Helper()
	t.Setenv("TMPDIR", t.TempDir())
	foregroundAgent(t, bin)
	testassert.NoErr(t, os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755))
}

func TestRefuseNativeResume(t *testing.T) {
	pane, direct := LaunchPlan{Launcher: "tmux-session"}, LaunchPlan{Launcher: "foreground"}
	for _, c := range []struct {
		name    string
		window  string
		plan    LaunchPlan
		refused bool
	}{
		{"foreground card, pane relaunch", "foreground", pane, true},
		{"console card, relaunch without a pane", "console", direct, true},
		{"pane card, relaunch without a pane", "tmux-session:$1:@1:%1", direct, true},
		{"pane card, pane relaunch", "tmux-session:$1:@1:%1", pane, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := refuseNativeResume("task", "- WINDOW: "+c.window+"\n", c.plan)
			testassert.Eq(t, c.refused, (err != nil))
		})
	}
}

// promptCommand finds the command lines in a rendered prompt: an occurrence of "kander
// <command>" up to the end of the sentence or clause.
var promptCommand = regexp.MustCompile("kander ([a-z][a-z-]*(?: [^ \\n`]*[^ \\n`.,;:)])*?)(?: (?:to|then|with|and|in|for) |[.,;:)`](?: |$)|\\n|$)")

// promptProse are the mentions of the command name in a prompt that are not command lines.
var promptProse = map[string]bool{"move prints it prefilled": true}

// promptReferences are the exact phrases that name a command without telling the agent to run
// it. The context decides, not the command name: the same `kander update` outside this phrase,
// as in "Then run kander update", is an instruction, and an instruction goes through the
// argument validation however short it is. Each phrase is removed before the command lines are
// read, and a phrase that no prompt contains any more fails the test, so the list cannot
// outlive the text it excuses.
//
// The orchestrate prompt names `kander subscribe` and `kander review` while it explains how a
// session is woken, which tells the agent nothing to run.
var promptReferences = []string{"controlled `kander update` commands", "a background `kander subscribe`", "such as `kander review`"}

// promptActions finds the actions the result prompt lists after its command line.
var promptActions = regexp.MustCompile(`--action ([a-z]+)`)

// resultActions are the actions the result prompt must name, each as a command line of its own.
var resultActions = []string{"inspect", "apply", "decide"}

// resultActionInput is what the protocol the result prompt points at adds to an action's command
// line: apply and decide read their JSON from --file (KANDER-ISSUE-RULES.md "Completed Result
// Reconciliation"), and issue result refuses either of them without it.
var resultActionInput = map[string]string{"apply": " --file /abs/result.json", "decide": " --file /abs/result.json"}

// promptCommandLines are the command lines a rendered prompt tells an agent to run. The three
// actions of `issue result` stand in the sentence after the line, so they are added to it; a
// prompt that lost one of them has lost a command line, which fails the test.
func promptCommandLines(t *testing.T, name, text string, referenced map[string]bool) []string {
	t.Helper()
	for _, reference := range promptReferences {
		if strings.Contains(text, reference) {
			referenced[reference] = true
			text = strings.ReplaceAll(text, reference, "")
		}
	}
	var lines []string
	for _, match := range promptCommand.FindAllStringSubmatch(text, -1) {
		line := match[1]
		switch {
		case promptProse[line]:
		case strings.HasPrefix(line, "issue result "):
			var actions []string
			for _, action := range promptActions.FindAllStringSubmatch(text, -1) {
				actions = append(actions, action[1])
				lines = append(lines, line+" --action "+action[1]+resultActionInput[action[1]])
			}
			testassert.CheckTrue(t, slices.Equal(actions, resultActions), "%s: the result prompt names the actions %v, want %v", name, actions, resultActions)
		default:
			lines = append(lines, line)
		}
	}
	return lines
}

// renderedPrompts renders every prompt Kander writes for an agent with the production
// renderers, the way a launch does.
func renderedPrompts(t *testing.T) map[string]string {
	t.Helper()
	goldenConfig(t)
	const task = "20260101-golden-task"
	single := "- LANGUAGE: en\n- SIZE: small\n"
	member := "- LANGUAGE: en\n- SIZE: large\n- TASK_GROUP: 20260101-golden-group\n"
	prompts := map[string]string{}
	must := func(name, text string, err error) {
		t.Helper()
		testassert.NoErr(t, err, "%s: %v", name, err)
		prompts[name] = text
	}
	text, err := startAgentPrompt(task, goldenPaths, "", single)
	must("start single", text, err)
	text, err = startAgentPrompt(task, goldenPaths, "20260101-golden-group", member)
	must("start member", text, err)
	text, err = takeoverAgentPrompt(task, "continue the work", goldenPaths, "codex", "working", single)
	must("takeover", text, err)
	text, err = resumeAgentPrompt(task, "continue the work", goldenPaths, "working", single)
	must("resume", text, err)
	text, err = SelfMoveInstruction(goldenPaths, task, "review")
	must("self move", text, err)
	for _, kind := range []string{"fix", "sync", "wrap-up"} {
		input := board.DispatchInput{ID: "dispatch-1", TaskID: task, Kind: kind}
		if kind == "wrap-up" {
			// The wrap-up prompt names the full completion command, so its command line is checked too.
			input.Evidence.WrapUp = &board.DispatchWrapUpBinding{Git: board.DispatchIntegration{SourceCommit: strings.Repeat("a", 40)}}
		}
		text, err = DispatchInstruction(goldenPaths, board.Dispatch{
			Input:         input,
			Authorization: board.ExecutionAuthorization{DispatchID: "dispatch-1", Epoch: 2},
		})
		must("dispatch "+kind, text, err)
	}
	text, err = orchestratorAgentPrompt([]OrchestrateTask{{TaskID: task, State: "todo", TaskGroup: "20260101-golden-group"}}, []string{member}, "plan notes", goldenPaths)
	must("orchestrate", text, err)
	repository := issue.Repository{Host: "github.com", Owner: "owner", Name: "repo"}
	card := &board.TaskSummary{TaskID: task, State: "backlog", Document: single}
	launch := issue.TriageLaunch{Repository: repository, Number: 42, CardID: task, JSONPath: "/evidence/issue.json", MarkdownPath: "/evidence/issue.md", CardSnapshot: card}
	for name, request := range map[string]issue.TriageLaunch{
		"issue result": {ResultSync: true},
		"issue refine": {RefineCard: true},
		"issue triage": {},
	} {
		request.Repository, request.Number, request.CardID, request.JSONPath, request.MarkdownPath, request.CardSnapshot = launch.Repository, launch.Number, launch.CardID, launch.JSONPath, launch.MarkdownPath, launch.CardSnapshot
		text, err = triageAgentPrompt(request, goldenPaths)
		must(name, text, err)
	}
	unbound := launch
	unbound.CardID = ""
	text, err = triageAgentPrompt(unbound, goldenPaths)
	must("issue triage unbound", text, err)
	return prompts
}

// Every command line a prompt of Kander tells an agent to run is accepted by the command that
// would run it: the prompts come from the production renderers, and the command line goes
// through the parsing, the argument validation and the checks before the command body of the
// real command tree, with only the body replaced.
func TestRenderedPromptCommandLinesAreAccepted(t *testing.T) {
	seen, referenced := map[string]bool{}, map[string]bool{}
	for name, prompt := range renderedPrompts(t) {
		for _, line := range promptCommandLines(t, name, prompt, referenced) {
			words := strings.Fields(line)
			root := cli.NewRoot()
			target, _, err := root.Find(words)
			if err != nil || target == root {
				t.Errorf("%s: kander %s names no command", name, line)
				continue
			}
			t.Run(name+"/"+line, func(t *testing.T) {
				commandtest.Stub(root, func(*cobra.Command, []string) {})
				code, _, stderr := commandtest.Capture(func() int { return command.Execute(root, words) })
				if code != 0 {
					t.Errorf("kander %s: exit=%d %s", line, code, stderr)
					return
				}
				seen[target.CommandPath()] = true
			})
		}
	}
	for _, reference := range promptReferences {
		testassert.CheckTrue(t, referenced[reference], "no prompt contains the reference %q any more", reference)
	}
	for _, name := range []string{"kander config", "kander show", "kander move", "kander issue result", "kander issue import"} {
		testassert.CheckTrue(t, seen[name], "no prompt names %q any more", name)
	}
}

// Every prompt template that names a command is rendered by a production renderer above, so its
// command lines are tested: a template added without a renderer in this test fails here.
func TestEveryPromptTemplateThatNamesACommandIsRendered(t *testing.T) {
	rendered := map[string]bool{
		"dispatch.md": true, "refine.md": true, "reporting.md": true, "result.md": true, "resume.md": true, "rule-loading.md": true,
		"self-move-review.md": true, "start.md": true, "takeover.md": true, "triage.md": true, "orchestrate.md": true,
	}
	files, err := filepath.Glob(filepath.Join("..", "..", "rules", "templates", "prompt", "*.md"))
	testassert.False(t, err != nil || len(files) == 0, "prompt templates: %v %v", files, err)
	for _, file := range files {
		data := []byte(testkit.ReadFile(t, file))
		name := filepath.Base(file)
		if !strings.Contains(string(data), "{{.Command}}") && !strings.Contains(string(data), "kander ") {
			continue
		}
		testassert.CheckTrue(t, rendered[name], "%s names a command but no test renders it", name)
	}
}

// TestStartPromptNeverCarriesCardBodies pins the handoff boundary: the card is
// the trusted place for the source-attachment requirement, while the task file
// keeps only the task ID and the fixed launch contract. Private issue text and
// attachment paths must not travel through the prompt, argv or environment.
func TestStartPromptNeverCarriesCardBodies(t *testing.T) {
	config.ApplyLanguageArgument(nil)
	config.BindConfigLanguage(nil)
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
	t.Setenv(config.EnvLangCLI, "")
	paths := config.InstallPaths{RulesDir: filepath.Join(t.TempDir(), "rules")}
	card := "# Secret issue title\n\n" +
		"- LANGUAGE: en\n- SIZE: small\n\n" +
		"## GOAL\n\nRead source/github-issue.md first. PRIVATE-ISSUE-BODY\n\n" +
		"## DISCUSSION\n\nATTACHMENT source/github-issue.json COMMENT-SECRET\n"
	prompt, err := startAgentPrompt("task-1", paths, "", card)
	testassert.NoErr(t, err)
	for _, secret := range []string{"Secret issue title", "PRIVATE-ISSUE-BODY", "ATTACHMENT", "COMMENT-SECRET"} {
		testassert.NotContains(t, prompt, secret, "card body")
	}
	testassert.Contains(t, prompt, "task-1", "task ID missing from the prompt")
}

// Each binding change is followed by a real start and delivery. Complete the
// first card through integration so it cannot block the return to local mode.
func TestReboundProjectStartsAndDeliversInBothModes(t *testing.T) {
	f, _ := localLaunchFixture(t)
	bare := filepath.Join(t.TempDir(), "origin.git")
	lifecycleGit(t, f.cwd, "clone", "--bare", f.cwd, bare)
	lifecycleGit(t, f.cwd, "remote", "add", "origin", bare)
	lifecycleGit(t, f.cwd, "branch", "main", f.commits["v2"])
	lifecycleGit(t, f.cwd, "push", "origin", "main", "develop", "v2")
	for _, mode := range []string{"origin", "local"} {
		args := []string{"--rebind", "--yes", "--json"}
		if mode == "local" {
			args = append(args, "--local")
		}
		code, out, errOut := commandtest.Capture(func() int { return commandtest.Run(remote.NewInitCommand(), args...) })
		testassert.Eq(t, code, 0, "rebind %s: %d %s %s", mode, code, out, errOut)
		session, err := remote.Open(t.Context(), f.cfg, f.cwd)
		testassert.NoErr(t, err)
		f.session = session
		testassert.Eq(t, api.IsLocalRemote(session.Info.Remote), (mode == "local"), "binding")
		card := f.todo(t, "rebound-"+mode, "- INTEGRATION_TARGET: v2")
		base := f.commits["v2"]
		f.start(t, card.TaskID, base)
		dir := f.worktree(t, card.TaskID)
		lifecycleGit(t, dir, "commit", "--allow-empty", "-m", "Deliver after rebinding")
		head := lifecycleGit(t, dir, "rev-parse", "HEAD")
		credential, found, err := session.Credential(card.TaskID)
		testassert.False(t, err != nil || !found, "credential %t %v", found, err)
		localLaunchClosePlan(t, session, card, base, head, credential)
		testassert.NoErr(t, testassert.ErrOf(session.MoveTask(t.Context(), card.TaskID, api.Move{State: "review", DeliveryCommit: head})))
		session.WorkerStarter = func(string) error { return nil }
		testassert.NoErr(t, testassert.ErrOf(session.Integrate(t.Context(), dir, remote.IntegrationOptions{OperationID: "rebound-" + mode, Purpose: "deliver", TargetRef: "refs/heads/v2", Commit: head, TaskID: card.TaskID, Decision: "rebind lifecycle test"})))
		testassert.NoErr(t, testassert.ErrOf3(session.MoveTaskCleaningEvidence(t.Context(), card.TaskID, api.Move{State: "done", Result: "completed"})))
		if mode == "origin" {
			lifecycleGit(t, f.cwd, "fetch", "origin", "v2:v2")
		}
		f.commits["v2"] = head
	}
}
