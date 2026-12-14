package builtin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
)

const dshHomeSocket = "/home/u/.dsh/kander/mux.sock"

func dshBackendForTest(t *testing.T, env map[string]string) terminal.Backend {
	t.Helper()
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "1")
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})
	if env == nil {
		env = map[string]string{"HOME": "/home/u"}
	}
	backend, err := DefinitionBackend("dsh", "dsh", envOf(env))
	testassert.NoErr(t, err)
	return backend
}

// curlCall is the argv the definition gives curl for one socket operation.
func curlCall(socket []string, op string, fields ...string) []string {
	argv := append([]string{"-sS", "--fail-with-body", "--max-time", "10"}, socket...)
	if len(fields) == 0 {
		argv = append(argv, "-X", "POST")
	}
	for _, field := range fields {
		argv = append(argv, "--data-urlencode", field)
	}
	return append(argv, "http://dsh/op/"+op)
}

var homeSocket = []string{"--unix-socket", dshHomeSocket}

// Every operation is one curl call on the plugin socket; dsh never takes part
// in auto, and the launcher is POSIX only.
func TestDshDefinitionShape(t *testing.T) {
	def, err := Definition("dsh")
	testassert.NoErr(t, err)
	testassert.False(t, def.Binary != "curl" || len(def.Hooks) != 0, "binary=%q hooks=%v", def.Binary, def.Hooks)
	caps := def.Capabilities
	testassert.False(t, !caps.Container || !caps.Focus || !caps.PaneMetadata || !caps.ForegroundProcess || caps.AgentIdentity || caps.WaitOutput || caps.SessionReport, "capabilities=%+v", caps)
	launcher := def.Launchers["dsh"]
	testassert.False(t, launcher.Requires.Platform != "posix" || !dshBackendForTest(t, nil).Capabilities().POSIXOnly, "platform=%q", launcher.Requires.Platform)
	testassert.Eq(t, launcher.AutoPriority, 0, "auto_priority=%d", launcher.AutoPriority)
	for name, op := range def.Ops {
		for index, step := range op.Steps {
			if len(step.Argv) == 0 {
				continue
			}
			testassert.False(t, !slices.Contains(step.Argv, "--unix-socket") || !slices.Contains(step.Argv, "--fail-with-body"), "%s step %d does not call the plugin socket: %q", name, index, step.Argv)
		}
	}
	env := envOf(map[string]string{"HOME": "/home/u", "DSH_HOME": "/d", "TMUX": "/tmp/tmux-1/default,1,0"})
	for _, inside := range []bool{false, true} {
		if backend, ok := terminal.ResolveAuto(inside, env); ok && backend.Name() == "dsh" {
			t.Fatal("auto resolved to dsh")
		}
	}
}

// DSH_HOME names the socket directory; without it the socket is under
// ~/.dsh. curl uses the last --unix-socket, and an empty DSH_HOME drops that
// pair.
func TestDshDefinitionSocketPath(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want []string
	}{
		{"home", map[string]string{"HOME": "/home/u"}, homeSocket},
		{"empty DSH_HOME", map[string]string{"HOME": "/home/u", "DSH_HOME": ""}, homeSocket},
		{"DSH_HOME", map[string]string{"HOME": "/home/u", "DSH_HOME": "/srv/dsh"},
			[]string{"--unix-socket", dshHomeSocket, "--unix-socket", "/srv/dsh/kander/mux.sock"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &recorder{reply: func([]string) probe.Result {
				return probe.Result{Stdout: `{"command":"claude","in_mode":"0","dead":"0","session_marker":"s1"}`}
			}}
			testassert.NoErr(t, testassert.ErrOf(dshBackendForTest(t, tc.env).PaneFacts(context.Background(), r.conn(), "p1-9")))
			assertCalls(t, r.calls, [][]string{curlCall(tc.want, "pane_facts", "pane=p1-9")})
		})
	}
}

func TestDshDefinitionCreateChecksTheProtocolFirst(t *testing.T) {
	backend := dshBackendForTest(t, nil)
	r := &recorder{reply: func(args []string) probe.Result {
		if args[len(args)-1] == "http://dsh/op/hello" {
			return probe.Result{Stdout: `{"protocol":"1","upgrade":"","pid":42}`}
		}
		return probe.Result{Stdout: `{"container":"c7-42","pane":"p7-42"}`}
	}}
	got, err := backend.CreateContainer(r.conn(), terminal.Target{Project: "/work"}, "/work/dir", "kb-card")
	testassert.NoErr(t, err)
	testassert.Eq(t, got, (terminal.Address{Container: "c7-42", Pane: "p7-42"}), "address=%+v", got)
	assertCalls(t, r.calls, [][]string{
		curlCall(homeSocket, "hello", "protocol=1"),
		curlCall(homeSocket, "create_container", "cwd=/work/dir", "label=kb-card", "project=/work"),
	})
	testassert.Eq(t, terminal.FormatAddress(backend, got), "dsh:c7-42:p7-42", "WINDOW")
	if parsed, address, ok := terminal.ParseWindow("dsh:c7-42:p7-42"); !ok || parsed.Name() != "dsh" || address != got {
		t.Fatalf("WINDOW parsed as %+v ok=%v", address, ok)
	}
}

// A protocol mismatch or an unreachable host fails before create_container,
// and the error names the side to upgrade or the host to start.
func TestDshDefinitionProtocolFailures(t *testing.T) {
	cases := []struct {
		name  string
		reply probe.Result
		want  string
	}{
		{"newer plugin", probe.Result{Stdout: `{"protocol":"2","upgrade":"kander","pid":42}`}, "speaks dsh launcher protocol 2, but this kander speaks protocol 1: upgrade kander"},
		{"older plugin", probe.Result{Stdout: `{"protocol":"0","upgrade":"plugin","pid":42}`}, "protocol 0, but this kander speaks protocol 1: upgrade the kander-dsh plugin"},
		{"plugin without verdict", probe.Result{Stdout: `{"protocol":"3"}`}, "upgrade the kander-dsh plugin"},
		{"no host", probe.Result{Code: 7, Stderr: "curl: (7) Failed to connect to dsh port 80"}, "no dsh host with the kander-dsh plugin answers"},
		{"plugin without hello", probe.Result{Code: 22, Stdout: `{"error":"unknown op"}`, Stderr: "curl: (22) The requested URL returned error: 404"}, `answers on $DSH_HOME/kander/mux.sock (~/.dsh/kander/mux.sock without DSH_HOME): {"error":"unknown op"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &recorder{reply: func([]string) probe.Result { return tc.reply }}
			_, err := dshBackendForTest(t, nil).CreateContainer(r.conn(), terminal.Target{}, "/work", "kb-card")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v, want %q", err, tc.want)
			}
			testassert.Eq(t, len(r.calls), 1, "calls after a failed hello: %q", r.calls)
		})
	}
}

// The plugin answers a missing pane or container with 404 {"error":"gone"}:
// pane facts report gone and the container does not exist. A host that does
// not answer is an ordinary failure, never gone.
func TestDshDefinitionGone(t *testing.T) {
	backend := dshBackendForTest(t, nil)
	ctx := context.Background()
	address := terminal.Address{Container: "c7-42", Pane: "p7-42"}
	gone := &recorder{reply: func([]string) probe.Result {
		return probe.Result{Code: 22, Stdout: `{"error":"gone"}`, Stderr: "curl: (22) The requested URL returned error: 404"}
	}}
	facts, err := backend.PaneFacts(ctx, gone.conn(), "p7-42")
	testassert.False(t, err != nil || !facts.Gone, "facts=%+v err=%v", facts, err)
	if exists, err := backend.ContainerExists(ctx, gone.conn(), address); err != nil || exists {
		t.Fatalf("exists=%v err=%v", exists, err)
	}
	down := &recorder{reply: func([]string) probe.Result {
		return probe.Result{Code: 7, Stderr: "curl: (7) Failed to connect to dsh port 80"}
	}}
	facts, err = backend.PaneFacts(ctx, down.conn(), "p7-42")
	var commandErr *terminal.CommandError
	testassert.False(t, facts.Gone || !errors.As(err, &commandErr) || !strings.Contains(err.Error(), "kander-dsh pane_facts failed"), "facts=%+v err=%v", facts, err)
}

func TestDshDefinitionOperations(t *testing.T) {
	backend := dshBackendForTest(t, nil)
	ctx := context.Background()
	address := terminal.Address{Container: "c7-42", Pane: "p7-42"}
	cases := []struct {
		name  string
		run   func(terminal.Conn) error
		reply string
		want  [][]string
	}{
		{"run", func(c terminal.Conn) error {
			return backend.RunCommand(c, "p7-42", "'/work dir'", "/abs/claude 'task file'", true)
		}, `{}`, [][]string{curlCall(homeSocket, "run_command", "pane=p7-42", "cwd_quoted='/work dir'", "command=/abs/claude 'task file'", "posix=true")}},
		{"marker", func(c terminal.Conn) error { return backend.SetSessionMarker(c, "p7-42", "s1") },
			`{}`, [][]string{curlCall(homeSocket, "set_session_marker", "pane=p7-42", "value=s1")}},
		{"facts", func(c terminal.Conn) error {
			got, e := backend.PaneFacts(ctx, c, "p7-42")
			testassert.False(t, e == nil && got != (terminal.PaneFacts{Command: "claude", InMode: "0", Dead: "0", SessionMarker: "s1"}), "facts=%+v", got)
			return e
		}, `{"command":"claude","in_mode":"0","dead":"0","session_marker":"s1"}`, [][]string{curlCall(homeSocket, "pane_facts", "pane=p7-42")}},
		{"read", func(c terminal.Conn) error {
			got, e := backend.ReadOutput(ctx, c, "p7-42")
			testassert.False(t, e == nil && got != "line one\nready> ", "output=%q", got)
			return e
		}, `{"text":"line one\nready> "}`, [][]string{curlCall(homeSocket, "read_output", "pane=p7-42")}},
		{"deliver", func(c terminal.Conn) error { return backend.DeliverText(ctx, c, "p7-42", "/exit") },
			`{}`, [][]string{curlCall(homeSocket, "deliver_text", "pane=p7-42", "text=/exit"), curlCall(homeSocket, "enter", "pane=p7-42")}},
		{"topology", func(c terminal.Conn) error {
			got, e := backend.Topology(ctx, c, address)
			testassert.False(t, e == nil && (got.Container != "c7-42" || got.PaneCount != "1"), "topology=%+v", got)
			return e
		}, `{"container":"c7-42","pane_count":"1"}`, [][]string{curlCall(homeSocket, "topology", "pane=p7-42")}},
		{"exists", func(c terminal.Conn) error {
			got, e := backend.ContainerExists(ctx, c, address)
			testassert.False(t, e == nil && !got, "live container reported missing")
			return e
		}, `{"container":"c7-42"}`, [][]string{curlCall(homeSocket, "container_exists", "container=c7-42")}},
		{"reverse lookup", func(c terminal.Conn) error {
			got, e := backend.ReverseLookup(ctx, c, terminal.Identity{Agent: "claude", Reference: "s1", ProcessName: func() (string, error) { return "claude", nil }})
			testassert.False(t, e == nil && got != address, "address=%+v", got)
			return e
		}, `{"panes":[{"pane":"p6-42","container":"c6-42","command":"claude","dead":"1","marker":"s1"},` +
			`{"pane":"p7-42","container":"c7-42","command":"claude","dead":"0","marker":"s1"},` +
			`{"pane":"p8-42","container":"c8-42","command":"claude","dead":"0","marker":"s2"}]}`,
			[][]string{curlCall(homeSocket, "list")}},
		{"close", func(c terminal.Conn) error { return backend.CloseContainer(ctx, c, address) },
			`{}`, [][]string{curlCall(homeSocket, "close_container", "container=c7-42")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &recorder{reply: func([]string) probe.Result { return probe.Result{Stdout: tc.reply} }}
			testassert.NoErr(t, tc.run(r.conn()))
			assertCalls(t, r.calls, tc.want)
		})
	}
}

func luvusBackendForTest(t *testing.T) terminal.Backend {
	t.Helper()
	backend, err := DefinitionBackend("luvus", Luvus, envOf(map[string]string{"LUVUS_ENV": "1", "LUVUS_PANE_ID": "3"}))
	testassert.NoErr(t, err)
	return backend
}

// luvusReply answers the luvus CLI for a split that opens pane 7, whose
// agent get reports the working directory cwd.
func luvusReply(cwd string) func(args []string) probe.Result {
	return func(args []string) probe.Result {
		switch strings.Join(args[:2], " ") {
		case "pane split":
			return probe.Result{Stdout: `{"id":"1","result":{"type":"pane","pane":"7","workspace":"0","tab":"1"}}`}
		case "agent get":
			return probe.Result{Stdout: `{"id":"1","result":{"type":"agent","pane":"7","agent":"zsh","status":"idle","session":null,"cwd":"` + jsonPath(cwd) + `"}}`}
		}
		return probe.Result{Stdout: `{"id":"1","result":{}}`}
	}
}

func luvusCreateCalls(cwd string) [][]string {
	return [][]string{
		{"pane", "split", "3", "--no-focus", "--cwd", cwd},
		{"agent", "get", "7"},
		{"pane", "move", "7", "--new-tab"},
		{"pane", "name", "--pane", "7", "task name"},
		{"pane", "focus", "3"},
	}
}

func TestLuvusDefinitionArgvAndParsing(t *testing.T) {
	backend := luvusBackendForTest(t)
	ctx := context.Background()
	address := terminal.Address{Container: "7", Pane: "7"}
	cases := []struct {
		name  string
		run   func(terminal.Conn) error
		reply string
		want  [][]string
	}{
		{"ready", func(c terminal.Conn) error { return backend.WaitReady(c, "7", 15000) },
			`{"id":"1","result":{"type":"pane_read","pane":"7","text":"\n$ "}}`, [][]string{{"pane", "read", "7"}}},
		{"run", func(c terminal.Conn) error { return backend.RunCommand(c, "7", "/work", "agent 'task file'", true) },
			`{"id":"1","result":{}}`, [][]string{{"pane", "run", "7", "agent 'task file'"}}},
		{"facts", func(c terminal.Conn) error {
			got, e := backend.PaneFacts(ctx, c, "7")
			testassert.False(t, e == nil && got != (terminal.PaneFacts{Agent: "codex", AgentStatus: "blocked", AgentSession: "s1", Container: "7"}), "facts=%+v", got)
			return e
		}, `{"id":"1","result":{"type":"agent","pane":"7","agent":"codex","status":"blocked","session":"s1","cwd":"/p"}}`, [][]string{{"agent", "get", "7"}}},
		{"read", func(c terminal.Conn) error {
			got, e := backend.ReadOutput(ctx, c, "7")
			testassert.False(t, e == nil && got != "line one\nline two", "output=%q", got)
			return e
		}, `{"id":"1","result":{"type":"pane_read","pane":"7","text":"line one\nline two"}}`, [][]string{{"pane", "read", "7"}}},
		{"deliver", func(c terminal.Conn) error {
			return backend.DeliverText(ctx, c, "7", "--flag # kander-notify: /tmp/task file")
		}, `{"id":"1","result":{}}`, [][]string{{"agent", "prompt", "7", "--", "--flag # kander-notify: /tmp/task file"}}},
		{"topology", func(c terminal.Conn) error {
			got, e := backend.Topology(ctx, c, address)
			testassert.False(t, e == nil && (got.Container != "7" || len(got.Panes) != 1 || got.Panes[0] != "7"), "topology=%+v", got)
			return e
		}, `{"id":"1","result":{"type":"pane_list","panes":[{"pane":"3"},{"pane":"7"}]}}`, [][]string{{"pane", "list"}}},
		{"reverse lookup", func(c terminal.Conn) error {
			got, e := backend.ReverseLookup(ctx, c, terminal.Identity{Agent: "codex", Reference: "s1"})
			testassert.False(t, e == nil && got != address, "address=%+v", got)
			return e
		}, `{"id":"1","result":{"type":"agent_list","agents":[{"pane":"3","agent":"claude","session":"s1"},{"pane":"5","agent":"codex","session":"s2"},{"pane":"7","agent":"codex","session":"s1"}]}}`, [][]string{{"agent", "list"}}},
		{"close", func(c terminal.Conn) error { return backend.CloseContainer(ctx, c, address) },
			`{"id":"1","result":{}}`, [][]string{{"pane", "close", "7"}}},
		{"exists", func(c terminal.Conn) error {
			got, e := backend.ContainerExists(ctx, c, address)
			testassert.False(t, e == nil && !got, "live pane reported missing")
			return e
		}, `{"id":"1","result":{"type":"pane_status","pane":"7"}}`, [][]string{{"pane", "status", "7"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &recorder{reply: func([]string) probe.Result { return probe.Result{Stdout: tc.reply} }}
			testassert.NoErr(t, tc.run(r.conn()))
			assertCalls(t, r.calls, tc.want)
		})
	}
}

func TestLuvusDefinitionCreateVerifiesCwd(t *testing.T) {
	backend := luvusBackendForTest(t)
	cwd := t.TempDir()
	r := &recorder{reply: luvusReply(cwd)}
	got, err := backend.CreateContainer(r.conn(), terminal.Target{}, cwd, "task name")
	testassert.NoErr(t, err)
	testassert.Eq(t, got, (terminal.Address{Container: "7", Pane: "7"}), "address=%+v", got)
	assertCalls(t, r.calls, luvusCreateCalls(cwd))
	testassert.Eq(t, backend.OpaqueAddress(got), "7:7", "address")
	if parsed, address, ok := terminal.ParseWindow("luvus:7:7"); !ok || parsed.Name() != Luvus || address != got {
		t.Fatalf("WINDOW luvus:7:7 parsed as %+v ok=%v", address, ok)
	}
}

// luvus may report the directory with symbolic links resolved or without the
// trailing slash of the requested path; neither is a mismatch.
func TestLuvusDefinitionCreateAcceptsEquivalentCwd(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symbolic links unavailable: %v", err)
	}
	canonical, err := filepath.EvalSymlinks(real)
	testassert.NoErr(t, err)
	for _, tc := range []struct{ name, requested, reported string }{
		{"symbolic link", link, canonical},
		{"trailing slash", canonical + string(filepath.Separator), canonical},
		{"literal", link, link},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &recorder{reply: luvusReply(tc.reported)}
			testassert.NoErr(t, testassert.ErrOf(luvusBackendForTest(t).CreateContainer(r.conn(), terminal.Target{}, tc.requested, "task name")))
			assertCalls(t, r.calls, luvusCreateCalls(tc.requested))
		})
	}
}

// A pane whose directory is not reported yet is read again until it is.
// The ready poll waits for the budget WaitReady passes, not a fixed one.
func TestLuvusDefinitionReadyHonorsTimeout(t *testing.T) {
	r := &recorder{reply: func([]string) probe.Result {
		return probe.Result{Stdout: `{"id":"1","result":{"type":"pane_read","pane":"7","text":"\n"}}`}
	}}
	start := time.Now()
	testassert.Err(t, luvusBackendForTest(t).WaitReady(r.conn(), "7", 300), "blank pane reported ready")
	if elapsed := time.Since(start); elapsed < 300*time.Millisecond || elapsed > 1500*time.Millisecond {
		t.Fatalf("ready waited %v for a 300ms budget", elapsed)
	}
}

func TestLuvusDefinitionCreatePollsForCwd(t *testing.T) {
	cwd := t.TempDir()
	reads := 0
	reply := luvusReply(cwd)
	r := &recorder{reply: func(args []string) probe.Result {
		if args[0] == "agent" && args[1] == "get" {
			reads++
			if reads < 3 {
				return probe.Result{Stdout: `{"id":"1","result":{"type":"agent","pane":"7","cwd":""}}`}
			}
		}
		return reply(args)
	}}
	testassert.NoErr(t, testassert.ErrOf(luvusBackendForTest(t).CreateContainer(r.conn(), terminal.Target{}, cwd, "task name")))
	testassert.Eq(t, reads, 3, "agent get ran %d times", reads)
}

// An older luvus CLI ignores --cwd, and an older server ignores the cwd a
// newer CLI sends: both open the pane in the anchor's directory. The
// definition closes that pane and fails with the upgrade hint before the
// pane is moved, named or handed a command.
func TestLuvusDefinitionCreateRejectsIgnoredCwd(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})
	cwd := t.TempDir()
	anchor := t.TempDir()
	for _, closeFails := range []bool{false, true} {
		t.Run(map[bool]string{false: "closed", true: "close failed"}[closeFails], func(t *testing.T) {
			reply := luvusReply(anchor)
			r := &recorder{reply: func(args []string) probe.Result {
				if closeFails && args[0] == "pane" && args[1] == "close" {
					return probe.Result{Code: 1, Stdout: `{"id":"1","error":{"code":"internal","message":"cannot close"}}`}
				}
				return reply(args)
			}}
			_, err := luvusBackendForTest(t).CreateContainer(r.conn(), terminal.Target{}, cwd, "task name")
			testassert.Err(t, err, "a pane in the wrong directory was accepted")
			assertCalls(t, r.calls, [][]string{
				{"pane", "split", "3", "--no-focus", "--cwd", cwd},
				{"agent", "get", "7"},
				{"pane", "close", "7"},
			})
			want := config.Text("luvus.cwd_mismatch", "7", anchor, cwd)
			if closeFails {
				want = "cannot close"
			}
			testassert.Contains(t, err.Error(), want, "error=%v; want %q", err, want)
			testassert.False(t, !closeFails && !strings.Contains(err.Error(), "--cwd"), "error lacks the upgrade hint: %v", err)
		})
	}
}

func TestLuvusDefinitionCreateClosesPaneWithUnreadableCwd(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})
	cwd := t.TempDir()
	reply := luvusReply(cwd)
	r := &recorder{reply: func(args []string) probe.Result {
		if args[0] == "agent" && args[1] == "get" {
			return probe.Result{Code: 1, Stderr: "server gone"}
		}
		return reply(args)
	}}
	_, err := luvusBackendForTest(t).CreateContainer(r.conn(), terminal.Target{}, cwd, "task name")
	testassert.ErrContains(t, err, config.Text("luvus.cwd_unreadable", "7", cwd, "server gone"), "error")
	assertCalls(t, r.calls, [][]string{
		{"pane", "split", "3", "--no-focus", "--cwd", cwd},
		{"agent", "get", "7"},
		{"pane", "close", "7"},
	})
}

func TestLuvusDefinitionCreateRejectsSplitWithoutPane(t *testing.T) {
	r := &recorder{reply: func([]string) probe.Result { return probe.Result{Stdout: `{"id":"1","result":{"type":"pane"}}`} }}
	testassert.Err(t, testassert.ErrOf(luvusBackendForTest(t).CreateContainer(r.conn(), terminal.Target{}, t.TempDir(), "task")), "split without a pane id accepted")
	testassert.Eq(t, len(r.calls), 1, "calls=%q", r.calls)
}

func TestLuvusDefinitionNotFoundIsGone(t *testing.T) {
	backend := luvusBackendForTest(t)
	address := terminal.Address{Container: "7", Pane: "7"}
	notFound := probe.Result{Code: 1, Stdout: `{"id":"1","error":{"code":"not_found","message":"no pane 7"}}`}
	r := &recorder{reply: func([]string) probe.Result { return notFound }}
	facts, err := backend.PaneFacts(context.Background(), r.conn(), "7")
	testassert.False(t, err != nil || !facts.Gone, "facts=%+v error=%v", facts, err)
	exists, err := backend.ContainerExists(context.Background(), r.conn(), address)
	testassert.False(t, err != nil || exists, "exists=%v error=%v", exists, err)
	other := probe.Result{Code: 1, Stdout: `{"id":"1","error":{"code":"internal","message":"boom"}}`}
	r = &recorder{reply: func([]string) probe.Result { return other }}
	testassert.Err(t, testassert.ErrOf(backend.ContainerExists(context.Background(), r.conn(), address)), "an ordinary failure was reported as gone")
	r = &recorder{reply: func([]string) probe.Result {
		return probe.Result{Stdout: `{"id":"1","result":{"type":"agent","pane":"8"}}`}
	}}
	testassert.Err(t, testassert.ErrOf(backend.PaneFacts(context.Background(), r.conn(), "7")), "facts of another pane accepted")
}

func TestLuvusDefinitionReverseLookupOutcomes(t *testing.T) {
	backend := luvusBackendForTest(t)
	lookup := func(stdout string) error {
		r := &recorder{reply: func([]string) probe.Result { return probe.Result{Stdout: stdout} }}
		_, err := backend.ReverseLookup(context.Background(), r.conn(), terminal.Identity{Agent: "codex", Reference: "s1"})
		return err
	}
	var match *terminal.MatchError
	if err := lookup(`{"result":{"agents":[{"pane":"7","agent":"codex","session":"s2"}]}}`); !errors.As(err, &match) || match.Matches != 0 {
		t.Fatalf("no match: %v", err)
	}
	if err := lookup(`{"result":{"agents":[{"pane":"5","agent":"codex","session":"s1"},{"pane":"7","agent":"codex","session":"s1"}]}}`); !errors.As(err, &match) || match.Matches != 2 {
		t.Fatalf("ambiguous: %v", err)
	}
	// An agent pane without a reported session cannot be decided.
	var incomplete *terminal.IncompleteLookupError
	if err := lookup(`{"result":{"agents":[{"pane":"7","agent":"codex","session":null}]}}`); !errors.As(err, &incomplete) {
		t.Fatalf("unbound session: %v", err)
	}
	testassert.Err(t, lookup(`{"result":{"agents":[{"agent":"codex","session":"s1"}]}}`), "a row without a pane id was accepted")
}

func TestLuvusDefinitionFocus(t *testing.T) {
	backend := luvusBackendForTest(t)
	r := &recorder{reply: func(args []string) probe.Result {
		if args[0] == "agent" {
			return probe.Result{Stdout: `{"id":"1","result":{"type":"agent","pane":"7","agent":"codex","status":"idle"}}`}
		}
		return probe.Result{Stdout: `{"id":"1","result":{}}`}
	}}
	result := backend.Focus(context.Background(), r.conn(), terminal.Address{Container: "7", Pane: "7"})
	testassert.True(t, result.Success, "focus=%+v", result)
	assertCalls(t, r.calls, [][]string{{"agent", "get", "7"}, {"pane", "focus", "7"}})

	outside, err := DefinitionBackend("luvus", Luvus, envOf(nil))
	testassert.NoErr(t, err)
	r = &recorder{}
	if result := outside.Focus(context.Background(), r.conn(), terminal.Address{Container: "7", Pane: "7"}); result.Success {
		t.Fatalf("focus outside luvus=%+v", result)
	}
	testassert.Eq(t, len(r.calls), 0, "calls=%q", r.calls)
}

func TestLuvusAutoPriority(t *testing.T) {
	// Only the embedded definitions take part, never a user's share directory.
	saved := terminal.DefinitionDirs
	terminal.DefinitionDirs = func() []terminal.DefinitionDir { return nil }
	terminal.ReloadDefinitions()
	t.Cleanup(func() {
		terminal.DefinitionDirs = saved
		terminal.ReloadDefinitions()
	})
	for _, tc := range []struct {
		name string
		env  map[string]string
		want string
	}{
		{"luvus", map[string]string{"LUVUS_ENV": "1"}, Luvus},
		{"herdr wins", map[string]string{"LUVUS_ENV": "1", "HERDR_ENV": "1"}, Herdr},
		{"luvus over tmux", map[string]string{"LUVUS_ENV": "1", "TMUX": "/tmp/tmux-1000/default,1,0"}, Luvus},
		{"tmux only", map[string]string{"TMUX": "/tmp/tmux-1000/default,1,0"}, Tmux},
		{"luvus env not 1", map[string]string{"LUVUS_ENV": "0", "TMUX": "/tmp/tmux-1000/default,1,0"}, Tmux},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend, ok := terminal.ResolveAuto(false, envOf(tc.env))
			if !ok || backend.Name() != tc.want {
				name := ""
				if ok {
					name = backend.Name()
				}
				t.Fatalf("auto=%q ok=%v; want %q", name, ok, tc.want)
			}
		})
	}
	if backend, ok := terminal.ResolveAuto(true, envOf(map[string]string{"LUVUS_ENV": "1"})); ok {
		t.Fatalf("native Windows resolved auto to %q", backend.Name())
	}
}
