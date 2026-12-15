// Package terminalcheck runs observable conformance checks through Backend.
package terminalcheck

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/terminal"
)

// Options controls only destructive cleanup and optional focus. Each command
// and polling operation has a deadline; cleanup gets a fresh independent one.
type Options struct {
	Keep      bool
	SkipFocus bool
	// Step and Note, when set, receive every step result and every other report line instead
	// of the text lines going to the output writer.
	Step func(name, status, detail string)
	Note func(line string)
}

type checker struct {
	backend    terminal.Backend
	conn       terminal.Conn
	options    Options
	out        io.Writer
	cwd        string
	process    string
	nonce      string
	address    terminal.Address
	target     terminal.Target
	created    bool
	closed     bool
	writeErr   error
	lastStderr string
}

type step struct {
	method     string
	capability string
	check      func(*checker, bool) (string, error)
}

func (s step) execute(c *checker) (string, error) {
	supported, err := supports(c.backend.Capabilities(), s.capability)
	if err != nil {
		return "", err
	}
	return s.check(c, supported)
}

// supports evaluates the inventory's OR-of-AND capability requirements.
// An empty requirement is unconditional; an unknown name is a checker error.
func supports(c terminal.Capabilities, expression string) (bool, error) {
	if expression == "" {
		return true, nil
	}
	flags := map[string]bool{
		"Container": c.Container, "Focus": c.Focus,
		"PaneMetadata": c.PaneMetadata, "ForegroundProcess": c.ForegroundProcess,
		"AgentIdentity": c.AgentIdentity, "SessionReport": c.SessionReport,
		"WaitOutput": c.WaitOutput,
	}
	any := false
	for alternative := range strings.SplitSeq(expression, "|") {
		all := true
		for name := range strings.SplitSeq(alternative, "&") {
			enabled, ok := flags[name]
			if !ok {
				return false, fmt.Errorf("unknown conformance capability %q", name)
			}
			all = all && enabled
		}
		any = any || all
	}
	return any, nil
}

// methodSteps is also checked against the Backend interface by reflection.
// Checks with the same method (metadata/foreground and post-close facts) are
// supplemental assertions, rather than a second interface inventory. Optional
// capability expressions select success versus unsupported assertions in wait,
// metadata, report, facts, reverse and focus. Container is instead a prerequisite
// enforced by the Capabilities step: if absent, that step fails and later steps
// are not executed. Container checks therefore ignore their evaluated boolean;
// empty expressions impose no capability requirement. Metadata readback belongs
// to SetSessionMarker, not the PaneFacts step.
var methodSteps = []step{
	{"Name", "", func(c *checker, _ bool) (string, error) {
		if err := c.require(c.backend.Name() != "", "name", ""); err != nil {
			return "", err
		}
		c.print(c.backend.Name())
		return "", nil
	}},
	{"Capabilities", "", func(c *checker, _ bool) (string, error) {
		data, _ := json.Marshal(c.backend.Capabilities())
		c.print(string(data))
		if !c.backend.Capabilities().Container {
			return "", fmt.Errorf("%s", config.Text("terminal.test_unavailable"))
		}
		return "", nil
	}},
	{"Executable", "", func(c *checker, _ bool) (string, error) {
		if runtime.GOOS == "windows" {
			return "", fmt.Errorf("%s", config.Text("terminal.test_unavailable"))
		}
		path, err := exec.LookPath(c.backend.Executable())
		if err == nil {
			c.conn.Program = path
		}
		return "", err
	}},
	{"VersionArgs", "", func(c *checker, _ bool) (string, error) {
		args := c.backend.VersionArgs()
		if len(args) == 0 {
			return config.Text("terminal.test_no_version"), nil
		}
		res, err := c.conn.Run(context.Background(), c.conn.Program, args)
		if err == nil {
			err = c.require(res.Code == 0 && strings.TrimSpace(res.Stdout+res.Stderr) != "", "version, exit 0", res)
		}
		return "", err
	}},
	{"AutoDetect", "", func(c *checker, _ bool) (string, error) {
		c.print(fmt.Sprintf("auto=%t", c.backend.AutoDetect(os.Getenv)))
		return "", nil
	}},
	{"Prepare", "", (*checker).prepare},
	{"CreateContainer", "Container", (*checker).create},
	{"OpaqueAddress", "Container", func(c *checker, _ bool) (string, error) {
		return "", c.require(c.backend.OpaqueAddress(c.address) != "", "address", "")
	}},
	{"ParseAddress", "Container", func(c *checker, _ bool) (string, error) {
		address, ok := c.backend.ParseAddress(terminal.FormatAddress(c.backend, c.address))
		if err := c.require(ok && address == c.address, c.address, address); err != nil {
			return "", err
		}
		_, bad := c.backend.ParseAddress("invalid\naddress")
		return "", c.require(!bad, false, true)
	}},
	{"ParseFocusAddress", "Container", func(c *checker, _ bool) (string, error) {
		address, ok := c.backend.ParseFocusAddress(strings.Split(terminal.FormatAddress(c.backend, c.address), ":"))
		return "", c.require(ok && address == c.address, c.address, address)
	}},
	{"StartedLines", "Container", func(c *checker, _ bool) (string, error) {
		for _, line := range c.backend.StartedLines("kander-test", c.target, c.address, os.Getenv) {
			c.print(line)
		}
		return "", nil
	}},
	{"WaitReady", "Container", func(c *checker, _ bool) (string, error) {
		return "", c.backend.WaitReady(c.conn, c.address.Pane, int(terminal.DefaultReadyTimeout/time.Millisecond))
	}},
	{"RunCommand", "Container", (*checker).run},
	{"WaitOutput", "WaitOutput", func(c *checker, supported bool) (string, error) {
		err := c.backend.WaitOutput(context.Background(), c.conn, c.address.Pane, "kander-ready-"+c.nonce, 5000)
		if !supported {
			return c.unsupported(err)
		}
		return "", err
	}},
	{"ReadOutput", "Container", (*checker).read},
	{"SetSessionMarker", "PaneMetadata", (*checker).metadata},
	{"ReportSession", "SessionReport", (*checker).report},
	{"PaneFacts", "ForegroundProcess", (*checker).facts},
	{"Topology", "Container", func(c *checker, _ bool) (string, error) {
		topology, err := c.backend.Topology(context.Background(), c.conn, c.address)
		if err == nil {
			ok := topology.Container == c.address.Container && (topology.PaneCount == "1" || (len(topology.Panes) == 1 && topology.Panes[0] == c.address.Pane))
			err = c.require(ok, c.address, topology)
		}
		return "", err
	}},
	{"ContainerExists", "Container", func(c *checker, _ bool) (string, error) {
		exists, err := c.backend.ContainerExists(context.Background(), c.conn, c.address)
		if err == nil {
			err = c.require(exists, true, exists)
		}
		return "", err
	}},
	{"ReverseLookup", "PaneMetadata|AgentIdentity&SessionReport", (*checker).reverse},
	{"Focus", "Focus", (*checker).focus},
	{"DeliverText", "Container", func(c *checker, _ bool) (string, error) {
		text := "literal-" + c.nonce + ` $HOME; ' " \\`
		if err := c.backend.DeliverText(context.Background(), c.conn, c.address.Pane, text); err != nil {
			return "", err
		}
		return "", c.poll(func(ctx context.Context) (bool, error) {
			output, err := c.backend.ReadOutput(ctx, c.conn, c.address.Pane)
			return err == nil && strings.Contains(output, "kander-ack-"+text), err
		})
	}},
	{"CloseContainer", "Container", func(c *checker, _ bool) (string, error) {
		if c.options.Keep {
			return config.Text("terminal.test_keep_skip"), nil
		}
		return c.closeContainer()
	}},
}

// Check runs one prepared definition launcher. It stops at the first failure,
// reports unexecuted steps, and always attempts cleanup unless Keep is set.
func Check(backend terminal.Backend, options Options, out io.Writer) (result error) {
	var token [12]byte
	if _, err := rand.Read(token[:]); err != nil {
		return err
	}
	cwd, err := os.MkdirTemp("", "kander-terminal-test-")
	if err != nil {
		return err
	}
	c := &checker{backend: backend, options: options, out: out, cwd: cwd, nonce: hex.EncodeToString(token[:])}
	c.conn = terminal.Conn{
		Program: backend.Executable(),
		Run: func(ctx context.Context, p string, a []string) (probe.Result, error) {
			return c.traceCommand(ctx, p, a, "", nil)
		},
		RunInput: func(ctx context.Context, p string, a []string, in string) (probe.Result, error) {
			return c.traceCommand(ctx, p, a, in, nil)
		},
		RunEnv: func(ctx context.Context, p string, a, u []string) (probe.Result, error) {
			return c.traceCommand(ctx, p, a, "", u)
		},
	}
	defer func() {
		defer func() {
			if !c.created || c.closed {
				result = errors.Join(result, os.RemoveAll(cwd))
			}
		}()
		if c.created && !c.closed {
			if options.Keep {
				c.print(config.Text("terminal.test_kept", terminal.FormatAddress(backend, c.address), c.cwd))
			} else {
				_, err := c.closeContainer()
				c.status("cleanup", "", err)
				result = errors.Join(result, err)
				if err != nil {
					c.print(config.Text("terminal.test_kept", terminal.FormatAddress(backend, c.address), c.cwd))
				}
			}
		}
		result = errors.Join(result, c.writeErr)
	}()
	for _, s := range methodSteps {
		if result != nil {
			c.status(s.method, config.Text("terminal.test_after_failure"), nil)
			continue
		}
		note, err := s.execute(c)
		c.status(s.method, note, err)
		if err != nil {
			result = fmt.Errorf("%s: %w", s.method, err)
		}
		if c.writeErr != nil {
			result = errors.Join(result, c.writeErr)
		}
	}
	if result != nil {
		c.status("PaneFacts.gone", config.Text("terminal.test_after_failure"), nil)
	} else if options.Keep {
		c.status("PaneFacts.gone", config.Text("terminal.test_keep_skip"), nil)
	} else {
		_, err := c.gone()
		c.status("PaneFacts.gone", "", err)
		result = err
	}
	return result
}

func (c *checker) print(line string) {
	if c.options.Note != nil {
		c.options.Note(line)
		return
	}
	c.write(line)
}

func (c *checker) write(line string) {
	if c.writeErr == nil {
		_, c.writeErr = fmt.Fprintln(c.out, line)
	}
}

func (c *checker) status(name, skip string, err error) {
	state, detail := "pass", ""
	if skip != "" {
		state, detail = "skip", skip
	}
	if err != nil {
		state, detail = "fail", err.Error()
	}
	if c.options.Step != nil {
		c.options.Step(name, state, detail)
		return
	}
	c.write(config.Text("terminal.test_step", state, name, detail))
}

func (c *checker) traceCommand(ctx context.Context, program string, args []string, input string, unset []string) (probe.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var res probe.Result
	var err error
	switch {
	case len(unset) > 0:
		res, err = terminal.ProbeEnvRunner(ctx, program, args, unset)
	case input == "":
		res, err = terminal.ProbeRunner(ctx, program, args)
	default:
		res, err = terminal.ProbeInputRunner(ctx, program, args, input)
	}
	argv, _ := json.Marshal(append([]string{program}, args...))
	c.print(config.Text("terminal.test_trace", string(argv), res.Code, summary(res.Stdout), summary(res.Stderr), fmt.Sprint(err)))
	c.lastStderr = strings.TrimSpace(res.Stderr)
	return res, err
}

func summary(text string) string {
	const limit = 1024
	if runes := []rune(text); len(runes) > limit {
		text = string(runes[:limit]) + "…"
	}
	encoded, _ := json.Marshal(text)
	return string(encoded)
}

func (c *checker) mismatch(want, got any) error {
	return fmt.Errorf("%s", config.Text("terminal.test_mismatch", fmt.Sprint(want), fmt.Sprint(got)))
}

func (c *checker) require(ok bool, want, got any) error {
	if !ok {
		return c.mismatch(want, got)
	}
	return nil
}

func (c *checker) unsupported(err error) (string, error) {
	if err := c.require(errors.Is(err, terminal.ErrUnsupported), terminal.ErrUnsupported, err); err != nil {
		return "", err
	}
	return config.Text("terminal.test_unsupported"), nil
}

func (c *checker) assertPaneFacts(want any, match func(terminal.PaneFacts) (bool, any)) error {
	facts, err := c.backend.PaneFacts(context.Background(), c.conn, c.address.Pane)
	if err == nil {
		ok, got := match(facts)
		err = c.require(ok, want, got)
	}
	return err
}

func (c *checker) prepare(_ bool) (string, error) {
	request := terminal.PrepareRequest{Project: c.cwd, Command: "sh", Windows: runtime.GOOS == "windows", LookPath: exec.LookPath, Getenv: os.Getenv, TTY: func() bool { return true }}
	var err error
	if backend, ok := c.backend.(*terminal.DeclarativeBackend); ok {
		c.target, err = backend.PrepareWithRunner(request, c.conn.Run)
	} else {
		c.target, err = c.backend.Prepare(request)
	}
	if err == nil {
		c.conn.Program = c.target.Program
	}
	return "", err
}

func (c *checker) create(_ bool) (string, error) {
	var err error
	label := "kander-test-" + c.nonce
	c.address, err = c.backend.CreateContainer(c.conn, c.target, c.cwd, label)
	c.created = c.address.Container != ""
	if err == nil && (c.address.Container == "" || c.address.Pane == "") {
		err = c.mismatch("container/pane", c.address)
	}
	// Launches place the container right after creating it, so the check does
	// too; a placement problem is a warning, as it is for a launch.
	if placer, ok := c.backend.(terminal.ContainerPlacer); ok && err == nil {
		if warning := placer.PlaceContainer(c.conn, c.address, c.target, label); warning != "" {
			c.print("warning: " + warning)
		}
	}
	return "", err
}

// The marker is assembled inside the pane so a shell echo of RunCommand
// cannot satisfy the output check. The shell stays alive to acknowledge input.
func (c *checker) run(_ bool) (string, error) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		return "", err
	}
	script := `process=$(ps -p "$$" -o comm=) || exit; process=${process##*/}; printf '%s%s:%s\n' 'kander-process-' '` + c.nonce + `' "$process"; printf '%s%s\n' 'kander-ready-' '` + c.nonce + `'; while IFS= read -r line; do printf '%s%s\n' 'kander-ack-' "$line"; done`
	return "", c.backend.RunCommand(c.conn, c.address.Pane, quote(c.cwd), quote(shell)+" -c "+quote(script), true)
}

func quote(value string) string { return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'" }

func (c *checker) read(_ bool) (string, error) {
	return "", c.poll(func(ctx context.Context) (bool, error) {
		output, err := c.backend.ReadOutput(ctx, c.conn, c.address.Pane)
		if err != nil || !strings.Contains(output, "kander-ready-"+c.nonce) {
			return false, err
		}
		marker := "kander-process-" + c.nonce + ":"
		for line := range strings.SplitSeq(output, "\n") {
			if process, ok := strings.CutPrefix(strings.TrimSpace(line), marker); ok {
				if c.process = strings.TrimSpace(process); c.process != "" {
					return true, nil
				}
			}
		}
		return false, c.mismatch("shell process marker", output)
	})
}

func (c *checker) poll(check func(context.Context) (bool, error)) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		if ok, err := check(ctx); err != nil || ok {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (c *checker) metadata(supported bool) (string, error) {
	err := c.backend.SetSessionMarker(c.conn, c.address.Pane, c.nonce)
	if !supported {
		note, err := c.unsupported(err)
		if err != nil {
			return "", err
		}
		return note, c.assertPaneFacts("no session marker on a live pane", func(f terminal.PaneFacts) (bool, any) {
			return !f.Gone && f.SessionMarker == "", f
		})
	}
	if err != nil {
		return "", err
	}
	return "", c.assertPaneFacts(c.nonce, func(f terminal.PaneFacts) (bool, any) {
		return !f.Gone && f.SessionMarker == c.nonce, f.SessionMarker
	})
}

func (c *checker) report(supported bool) (string, error) {
	err := c.backend.ReportSession(terminal.SessionReport{Conn: c.conn, Pane: c.address.Pane, Agent: "codex", Reference: c.nonce, Deadline: time.Now().Add(5 * time.Second), Now: time.Now})
	if !supported {
		return c.unsupported(err)
	}
	if err != nil {
		return "", err
	}
	return "", c.assertPaneFacts(c.nonce, func(f terminal.PaneFacts) (bool, any) {
		return !f.Gone && f.AgentSession == c.nonce, f
	})
}

func (c *checker) facts(supported bool) (string, error) {
	if !supported {
		return config.Text("terminal.test_no_foreground"), c.assertPaneFacts("no foreground fields on a live pane", func(f terminal.PaneFacts) (bool, any) {
			return !f.Gone && f.Command == "" && f.Dead == "" && f.InMode == "", f
		})
	}
	if err := c.poll(func(ctx context.Context) (bool, error) {
		facts, err := c.backend.PaneFacts(ctx, c.conn, c.address.Pane)
		if err != nil {
			return false, err
		}
		if facts.Gone {
			return false, c.mismatch("live pane", facts)
		}
		return facts.Command == c.process && facts.Dead == "0" && facts.InMode == "0", nil
	}); err != nil {
		return "", err
	}
	return "", c.paneDirectory()
}

// paneDirectory confirms pane_directory reports the directory RunCommand entered.
func (c *checker) paneDirectory() error {
	reader, ok := c.backend.(terminal.PaneDirectoryReader)
	if !ok {
		return nil
	}
	want, err := os.Stat(c.cwd)
	if err != nil {
		return err
	}
	return c.poll(func(ctx context.Context) (bool, error) {
		directory, err := reader.PaneDirectory(ctx, c.conn, c.address.Pane)
		if errors.Is(err, terminal.ErrUnsupported) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		got, err := os.Stat(directory)
		return err == nil && os.SameFile(got, want), nil
	})
}

func (c *checker) reverse(supported bool) (string, error) {
	address, err := c.backend.ReverseLookup(context.Background(), c.conn, terminal.Identity{Agent: "codex", Reference: c.nonce, ProcessName: func() (string, error) { return c.process, nil }})
	if !supported {
		// Without a writable identity the lookup must complete with zero matches.
		var match *terminal.MatchError
		if !errors.As(err, &match) || match.Matches != 0 {
			return "", c.mismatch("zero matches", err)
		}
		return config.Text("terminal.test_no_identity"), nil
	}
	if err == nil && address != c.address {
		err = c.mismatch(c.address, address)
	}
	return "", err
}

func (c *checker) focus(supported bool) (string, error) {
	if c.options.SkipFocus && supported {
		return config.Text("terminal.test_focus_skip"), nil
	}
	c.lastStderr = ""
	result := c.backend.Focus(context.Background(), c.conn, c.address)
	if !supported {
		if result.Success || result.ID != "focus.unsupported" {
			return "", c.mismatch("unsupported focus", result)
		}
		return config.Text("terminal.test_unsupported"), nil
	}
	if result.Success {
		return "", nil
	}
	// FocusResult has no error kind. Only the backend's explicit outside-tmux
	// result and tmux's exact no-client diagnostic establish this environment skip.
	if result.ID == "focus.outside_tmux" || c.lastStderr == "no current client" || c.lastStderr == "no clients" {
		return config.Text("terminal.test_no_client"), nil
	}
	return "", fmt.Errorf("%s", config.Text(result.ID, result.Args...))
}

func (c *checker) closeContainer() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := c.backend.CloseContainer(ctx, c.conn, c.address)
	if err == nil {
		c.closed = true
	}
	return "", err
}

func (c *checker) gone() (string, error) {
	err := c.assertPaneFacts("gone", func(f terminal.PaneFacts) (bool, any) { return f.Gone, f })
	exists, existsErr := c.backend.ContainerExists(context.Background(), c.conn, c.address)
	if existsErr == nil && exists {
		existsErr = c.mismatch(false, exists)
	}
	return "", errors.Join(err, existsErr)
}
