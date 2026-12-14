package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/terminal/terminaltest"
	"github.com/dualface/kander/v2/internal/testassert"
)

func herdrCoreBackendForTest(t *testing.T, env map[string]string) terminal.Backend {
	t.Helper()
	backend, err := DefinitionBackend("herdr-core", HerdrCore, envOf(env))
	testassert.NoErr(t, err)
	return backend
}

const hcNotFound = `{"error":{"hint":"see ` + "`hc ls --all`" + `","kind":"not_found","message":"no terminal \"t8\""}}`

func hcGet(state, status string, labels string) string {
	return `{"address":"t8","argv":["/bin/sh"],"labels":` + labels + `,"reported":` + map[bool]string{true: "true", false: "false"}[status != "null"] +
		`,"state":"` + state + `","status":` + status + `,"turn":0}`
}

// Every operation calls only hc and reads its --json output; the only hook
// places a new terminal in a tab, no focus and no session report are
// declared, and the launcher runs on every platform.
func TestHerdrCoreDefinitionShape(t *testing.T) {
	def, err := Definition("herdr-core")
	testassert.NoErr(t, err)
	testassert.False(t, def.Binary != HerdrCoreExecutable || !reflect.DeepEqual(def.Hooks, map[string]string{terminal.HookPointPlaceContainer: "herdr-core-place-tab"}), "binary=%q hooks=%v", def.Binary, def.Hooks)
	caps := def.Capabilities
	testassert.False(t, caps.Focus || caps.SessionReport || !caps.AgentIdentity || !caps.ProgramStatus || caps.ForegroundProcess, "capabilities=%+v", caps)
	launcher := def.Launchers[HerdrCore]
	testassert.False(t, launcher.Requires.Platform != "any" || herdrCoreBackendForTest(t, nil).Capabilities().POSIXOnly, "platform=%q", launcher.Requires.Platform)
	testassert.Eq(t, launcher.AutoPriority, 250, "auto_priority=%d, want 250, above herdr (200)", launcher.AutoPriority)
	testassert.False(t, len(launcher.Requires.Env) != 1 || launcher.Requires.Env[0].Name != "HC_TERMINAL_ID" || !launcher.Requires.Env[0].AutoOnly, "env=%+v", launcher.Requires.Env)
	for name, op := range def.Ops {
		for index, step := range op.Steps {
			if len(step.Argv) == 0 {
				continue
			}
			testassert.True(t, slices.Contains(step.Argv, "--json"), "%s step %d does not read --json output: %q", name, index, step.Argv)
		}
	}
}

func TestHerdrCoreDefinitionArgvAndParsing(t *testing.T) {
	backend := herdrCoreBackendForTest(t, nil)
	ctx := context.Background()
	address := terminal.Address{Container: "t8", Pane: "t8"}
	cases := []struct {
		name  string
		run   func(terminal.Conn) error
		reply string
		want  [][]string
	}{
		{"ready", func(c terminal.Conn) error { return backend.WaitReady(c, "t8", 15000) },
			`{"complete":true,"how":"screen","text":"\n$ "}`, [][]string{{"read", "--json", "t8"}}},
		{"run", func(c terminal.Conn) error {
			return backend.RunCommand(c, "t8", "'/work dir'", "/abs/claude 'task file'", true)
		},
			`{"started":null,"status":null,"turn":0}`, [][]string{{"send", "--json", "t8", "cd -- '/work dir' && exec /abs/claude 'task file'"}}},
		{"marker", func(c terminal.Conn) error { return backend.SetSessionMarker(c, "t8", "s1") },
			`{}`, [][]string{{"label", "--json", "t8", "kander.session=s1"}}},
		{"facts", func(c terminal.Conn) error {
			got, e := backend.PaneFacts(ctx, c, "t8")
			want := terminal.PaneFacts{SessionMarker: "s1", AgentSession: "s1", AgentStatus: "idle", Container: "t8", ProgramStatus: true, AgentApp: "claude-code"}
			testassert.False(t, e == nil && got != want, "facts=%+v", got)
			return e
		}, hcGet("live", `{"app":"claude-code","state":"idle"}`, `{"kander.session":"s1"}`), [][]string{{"get", "--json", "t8"}}},
		{"read", func(c terminal.Conn) error {
			got, e := backend.ReadOutput(ctx, c, "t8")
			testassert.False(t, e == nil && got != "line one\nline two", "output=%q", got)
			return e
		}, `{"complete":true,"how":"screen","text":"line one\nline two"}`, [][]string{{"read", "--json", "t8"}}},
		{"deliver", func(c terminal.Conn) error { return backend.DeliverText(ctx, c, "t8", "/exit") },
			`{"started":true,"status":"idle","turn":1}`, [][]string{{"send", "--json", "t8", "/exit"}}},
		{"topology", func(c terminal.Conn) error {
			got, e := backend.Topology(ctx, c, address)
			testassert.False(t, e == nil && (got.Container != "t8" || !slices.Equal(got.Panes, []string{"t8"})), "topology=%+v", got)
			return e
		}, `{"hidden_finished":0,"terminals":[{"address":"t3","state":"live"},{"address":"t8","state":"live"}]}`, [][]string{{"ls", "--json"}}},
		{"reverse lookup", func(c terminal.Conn) error {
			got, e := backend.ReverseLookup(ctx, c, terminal.Identity{Agent: "claude", Reference: "s1"})
			testassert.False(t, e == nil && got != address, "address=%+v", got)
			return e
		}, `{"jsonrpc":"2.0","id":1,"result":{"hidden_finished":0,"terminals":[{"address":"t8","state":"live","labels":{"kander.session":"s1"}}]}}`, [][]string{{"connect", "--json"}}},
		{"exists", func(c terminal.Conn) error {
			got, e := backend.ContainerExists(ctx, c, address)
			testassert.False(t, e == nil && !got, "live terminal reported missing")
			return e
		}, hcGet("live", "null", `{}`), [][]string{{"get", "--json", "t8"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &recorder{reply: func([]string) probe.Result { return probe.Result{Stdout: tc.reply} }}
			testassert.NoErr(t, tc.run(r.conn()))
			assertCalls(t, r.calls, tc.want)
			testassert.Eq(t, tc.name == "deliver", (len(r.unset) == 1 && slices.Equal(r.unset[0], []string{"HC_TERMINAL_ID"})), "unset_env lists=%q", r.unset)
		})
	}
}

// The new terminal has no parent, is removed when its program exits, starts
// in the startup directory with a unique name and a label naming the card,
// and runs a POSIX shell that inherits the forwarded Kander environment; an
// unset variable is not forwarded.
func TestHerdrCoreDefinitionCreate(t *testing.T) {
	backend := herdrCoreBackendForTest(t, map[string]string{"PATH": "/usr/bin:/home/u/.local/bin", "KANDER_CONFIG": "/cfg/config.json"})
	r := &recorder{reply: func([]string) probe.Result {
		return probe.Result{Stdout: `{"address":"t8","agent":"sh","cwd":"/work","name":"kb-x-1a2b3c4d","state":"live","turn":0}`}
	}}
	got, err := backend.CreateContainer(r.conn(), terminal.Target{}, "/work", "kb-Add herdr-core 启动器")
	testassert.NoErr(t, err)
	testassert.Eq(t, got, (terminal.Address{Container: "t8", Pane: "t8"}), "address=%+v", got)
	testassert.Eq(t, len(r.calls), 1, "calls=%q", r.calls)
	argv := r.calls[0]
	name := argv[slices.Index(argv, "--name")+1]
	testassert.True(t, regexp.MustCompile(`^kb-add-herdr-core-[0-9a-f]{8}$`).MatchString(name), "name=%q", name)
	want := []string{"run", "--bg", "--no-parent", "--rm", "--json", "--cwd", "/work", "--name", name,
		"--label", "kander.window=kb-Add herdr-core 启动器", "--", "/usr/bin/env",
		"PATH=/usr/bin:/home/u/.local/bin", "KANDER_CONFIG=/cfg/config.json", "/bin/sh"}
	assertCalls(t, r.calls, [][]string{want})
	testassert.Eq(t, terminal.FormatAddress(backend, got), "herdr-core:t8", "WINDOW")
	if parsed, address, ok := terminal.ParseWindow("herdr-core:t8"); !ok || parsed.Name() != HerdrCore || address != got {
		t.Fatalf("WINDOW herdr-core:t8 parsed as %+v ok=%v", address, ok)
	}
	// A second launch of the same card gets another name: a takeover opens
	// its terminal while the old one still lives.
	second := &recorder{reply: r.reply}
	testassert.NoErr(t, testassert.ErrOf(backend.CreateContainer(second.conn(), terminal.Target{}, "/work", "kb-Add herdr-core 启动器")))
	testassert.NotEq(t, second.calls[0][slices.Index(second.calls[0], "--name")+1], name, "two launches share the name %q", name)
}

// Prepare does not require HC_TERMINAL_ID: an explicit --launcher herdr-core
// works outside an hc terminal, only auto needs it.
func TestHerdrCoreDefinitionPrepareOutsideTerminal(t *testing.T) {
	backend := herdrCoreBackendForTest(t, nil)
	request := terminal.PrepareRequest{Getenv: envOf(nil), LookPath: func(string) (string, error) { return "/bin/hc", nil }}
	target, err := backend.Prepare(request)
	testassert.False(t, err != nil || target.Program != "/bin/hc", "target=%+v err=%v", target, err)
	request.LookPath = func(string) (string, error) { return "", errors.New("missing") }
	testassert.ErrContains(t, testassert.ErrOf(backend.Prepare(request)), "hc", "missing hc")
	testassert.False(t, backend.AutoDetect(envOf(nil)) || !backend.AutoDetect(envOf(map[string]string{"HC_TERMINAL_ID": "t3"})), "auto detection does not follow HC_TERMINAL_ID")
}

// One table covers the OSC 7501 state rules of a herdr-core terminal: a
// finished or lost terminal is gone whatever its status says; a live one
// passes Kander's own state words through, reports error as blocked with the
// reason kept, and names no agent while its status is null.
func TestHerdrCoreDefinitionStatusRules(t *testing.T) {
	backend := herdrCoreBackendForTest(t, nil)
	cases := []struct {
		name, state, status string
		gone                bool
		app, agentStatus    string
		reason              string
	}{
		{"finished", "finished", `{"app":"claude-code","state":"idle"}`, true, "", "", ""},
		{"lost", "lost", `{"app":"claude-code","state":"working"}`, true, "", "", ""},
		{"working", "live", `{"app":"claude-code","state":"working"}`, false, "claude-code", "working", ""},
		{"blocked", "live", `{"app":"grok-build","state":"blocked","kind":"permission"}`, false, "grok-build", "blocked", ""},
		{"idle", "live", `{"app":"codex","state":"idle"}`, false, "codex", "idle", ""},
		{"done", "live", `{"app":"claude-code","state":"done"}`, false, "claude-code", "done", ""},
		{"error", "live", `{"app":"codex","state":"error"}`, false, "codex", "blocked", "error"},
		{"unreported", "live", "null", false, "", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &recorder{reply: func([]string) probe.Result { return probe.Result{Stdout: hcGet(tc.state, tc.status, `{}`)} }}
			facts, err := backend.PaneFacts(context.Background(), r.conn(), "t8")
			testassert.NoErr(t, err)
			testassert.Eq(t, facts.Gone, tc.gone, "gone=%v facts=%+v", facts.Gone, facts)
			if tc.gone {
				return
			}
			testassert.False(t, !facts.ProgramStatus || facts.AgentApp != tc.app || facts.AgentStatus != tc.agentStatus || facts.AgentStatusReason != tc.reason, "facts=%+v", facts)
		})
	}
}

// A removed terminal is gone, and closing it is not an error: an exited agent
// already took its --rm terminal away.
func TestHerdrCoreDefinitionRemovedTerminal(t *testing.T) {
	backend := herdrCoreBackendForTest(t, nil)
	ctx := context.Background()
	address := terminal.Address{Container: "t8", Pane: "t8"}
	r := &recorder{reply: func([]string) probe.Result { return probe.Result{Code: 3, Stderr: hcNotFound} }}
	facts, err := backend.PaneFacts(ctx, r.conn(), "t8")
	testassert.False(t, err != nil || !facts.Gone, "facts=%+v err=%v", facts, err)
	if exists, err := backend.ContainerExists(ctx, r.conn(), address); err != nil || exists {
		t.Fatalf("exists=%v err=%v", exists, err)
	}
	r.calls = nil
	testassert.NoErr(t, backend.CloseContainer(ctx, r.conn(), address))
	assertCalls(t, r.calls, [][]string{{"kill", "--json", "t8"}, {"rm", "--json", "t8"}})
	// Any other failure still fails the close.
	r = &recorder{reply: func([]string) probe.Result {
		return probe.Result{Code: 5, Stderr: `{"error":{"kind":"unavailable","message":"core is down"}}`}
	}}
	testassert.Err(t, backend.CloseContainer(ctx, r.conn(), address), "close succeeded while hc is unavailable")
}

// Without a recorded session the lookup completes with zero matches instead
// of matching every terminal.
func TestHerdrCoreDefinitionLookupWithoutReference(t *testing.T) {
	r := &recorder{reply: func([]string) probe.Result {
		return probe.Result{Stdout: `{"jsonrpc":"2.0","id":1,"result":{"hidden_finished":0,"terminals":[{"address":"t3","state":"live"},{"address":"t8","state":"live"}]}}`}
	}}
	_, err := herdrCoreBackendForTest(t, nil).ReverseLookup(context.Background(), r.conn(), terminal.Identity{Agent: "claude"})
	var match *terminal.MatchError
	testassert.False(t, !errors.As(err, &match) || match.Matches != 0, "err=%v", err)
}

// auto prefers herdr-core whenever HC_TERMINAL_ID is present, also for a
// herdr, luvus or tmux that runs inside an hc terminal.
func TestHerdrCoreAutoResolution(t *testing.T) {
	inHC := map[string]string{"HC_TERMINAL_ID": "t3"}
	with := func(extra map[string]string) map[string]string {
		out := map[string]string{"HC_TERMINAL_ID": "t3"}
		for key, value := range extra {
			out[key] = value
		}
		return out
	}
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"herdr-core only", inHC, HerdrCore},
		{"herdr only", map[string]string{"HERDR_ENV": "1", "HERDR_WORKSPACE_ID": "w1"}, Herdr},
		{"herdr too", with(map[string]string{"HERDR_ENV": "1", "HERDR_WORKSPACE_ID": "w1"}), HerdrCore},
		{"luvus too", with(map[string]string{"LUVUS_ENV": "1", "LUVUS_PANE_ID": "3"}), HerdrCore},
		{"tmux too", with(map[string]string{"TMUX": "/tmp/tmux-1/default,1,0"}), HerdrCore},
		{"all four", with(map[string]string{"HERDR_ENV": "1", "LUVUS_ENV": "1", "TMUX": "/tmp/tmux-1/default,1,0"}), HerdrCore},
		{"none", map[string]string{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			backend, ok := terminal.ResolveAuto(false, envOf(tc.env))
			got := ""
			if ok {
				got = backend.Name()
			}
			testassert.Eq(t, got, tc.want, "auto=%q, want %q", got, tc.want)
		})
	}
}

const hcCreated = `{"address":"t9","agent":"sh","cwd":"/work","name":"kb-x-1a2b3c4d","state":"live","turn":0}`

// create_container only creates the terminal: it neither reads the caller nor
// copies its placement labels or its where label; placement is the
// place_container hook's job.
func TestHerdrCoreDefinitionCreateDoesNotPlace(t *testing.T) {
	backend := herdrCoreBackendForTest(t, map[string]string{"HC_TERMINAL_ID": "t3"})
	r := &recorder{reply: func(args []string) probe.Result {
		testassert.Eq(t, args[0], "run", "unexpected hc %q", args)
		return probe.Result{Stdout: hcCreated}
	}}
	got, err := backend.CreateContainer(r.conn(), terminal.Target{Title: "A title"}, "/work", "kb-x")
	testassert.NoErr(t, err)
	testassert.False(t, got != (terminal.Address{Container: "t9", Pane: "t9"}) || len(r.calls) != 1, "address=%+v calls=%q", got, r.calls)
}

// PlaceContainer reaches the registered hook: the caller is read through hc get,
// the new terminal gets the caller's space and a tab of its own, and an empty
// title falls back to the container label. A caller without HC_TERMINAL_ID or
// without a space leaves the terminal unplaced and the warning empty.
func TestHerdrCorePlaceContainer(t *testing.T) {
	address := terminal.Address{Container: "t9", Pane: "t9"}
	const placed = `{"address":"t3","labels":{"herdr.space":"sp1","herdr.tab":"tbCaller","where":"kander / 1"}}`
	var labels []string
	layout := func(title string) string {
		return `{"id":1,"result":{"value":{"spaces":[{"id":"sp1","tabs":[{"id":"` + strings.TrimPrefix(labels[1], "herdr.tab=") + `","name":"` + title + `"}]}]},"version":3}}`
	}
	var stored string
	conn := terminal.Conn{
		Program: "hc",
		Run: func(_ context.Context, _ string, args []string) (probe.Result, error) {
			switch args[0] {
			case "get":
				return probe.Result{Stdout: placed}, nil
			case "label":
				labels = args[3:]
			}
			return probe.Result{Stdout: `{}`}, nil
		},
		RunInput: func(_ context.Context, _ string, _ []string, input string) (probe.Result, error) {
			if strings.Contains(input, "doc.set") {
				stored = input
				return probe.Result{Stdout: `{"id":1,"result":{"version":4}}`}, nil
			}
			return probe.Result{Stdout: layout("")}, nil
		},
	}
	placer, ok := herdrCoreBackendForTest(t, map[string]string{"HC_TERMINAL_ID": "t3"}).(terminal.ContainerPlacer)
	testassert.True(t, ok, "herdr-core does not place containers")
	testassert.Eq(t, placer.PlaceContainer(conn, address, terminal.Target{}, "kb-label"), "", "warning")
	testassert.False(t, len(labels) != 2 || labels[0] != "herdr.space=sp1" || labels[1] == "herdr.tab=tbCaller" || !strings.HasPrefix(labels[1], "herdr.tab="), "labels=%q", labels)
	testassert.Contains(t, stored, `"name":"kb-label"`, "empty title did not fall back to the label: %s", stored)
	stored = ""
	if warning := placer.PlaceContainer(conn, address, terminal.Target{Title: "Card title"}, "kb-label"); warning != "" || !strings.Contains(stored, `"name":"Card title"`) {
		t.Fatalf("warning=%q stored=%s", warning, stored)
	}

	calls := 0
	silent := terminal.Conn{Program: "hc", Run: func(context.Context, string, []string) (probe.Result, error) {
		calls++
		return probe.Result{}, nil
	}}
	outside, err := DefinitionBackend("herdr-core", HerdrCore, envOf(nil))
	testassert.NoErr(t, err)
	if warning := outside.(terminal.ContainerPlacer).PlaceContainer(silent, address, terminal.Target{}, "kb-label"); warning != "" || calls != 0 {
		t.Fatalf("warning=%q calls=%d", warning, calls)
	}
}

// A hook that degrades becomes the warning; a definition without a
// place_container hook returns none.
func TestPlaceContainerWarningAndNoHook(t *testing.T) {
	failing := terminal.Conn{Program: "hc", Run: func(context.Context, string, []string) (probe.Result, error) {
		return probe.Result{Code: 3, Stderr: hcNotFound}, nil
	}}
	backend, err := DefinitionBackend("herdr-core", HerdrCore, envOf(map[string]string{"HC_TERMINAL_ID": "t3"}))
	testassert.NoErr(t, err)
	warning := backend.(terminal.ContainerPlacer).PlaceContainer(failing, terminal.Address{Container: "t9", Pane: "t9"}, terminal.Target{}, "kb-x")
	testassert.NotEq(t, warning, "", "a failing caller read gave no warning")
	placer, ok := tmuxBackend(t, Tmux, envOf(map[string]string{"TMUX": "/tmp/tmux,1,0"})).(terminal.ContainerPlacer)
	testassert.True(t, ok, "declarative backends implement ContainerPlacer")
	testassert.Eq(t, placer.PlaceContainer(failing, terminal.Address{}, terminal.Target{Title: "x"}, "x"), "", "tmux placed a container")
}

// hc wraps text sent from inside an hc terminal in an <hc from="..."> tag,
// which turns an agent slash command such as /exit into plain prose. The fake
// rejects a send whose environment still names the sender terminal, as the
// tag would be added.
func TestHerdrCoreDeliveryDropsSenderTerminal(t *testing.T) {
	send := []string{"send", "--json", "t8", "/exit"}
	fake := terminaltest.New(t,
		terminaltest.Reply{Args: send, EnvSet: "HC_TERMINAL_ID", Code: 1, Stderr: "tagged as sent from a terminal"},
		terminaltest.Reply{Args: send, Stdout: `{"started":true,"status":"idle","turn":1}`},
	)
	t.Setenv("HC_TERMINAL_ID", "t2b")
	conn := terminal.Conn{Program: fake.Program, Run: terminal.ProbeRunner}
	testassert.NoErr(t, herdrCoreBackendForTest(t, nil).DeliverText(t.Context(), conn, "t8", "/exit"))
	if calls := fake.Calls(t); len(calls) != 1 || !slices.Equal(calls[0], send) {
		t.Fatalf("calls=%q", calls)
	}
}

func TestHerdrCoreListProtocol(t *testing.T) {
	backend := herdrCoreBackendForTest(t, nil).(terminal.AgentLister)
	for _, body := range []string{
		`{"jsonrpc":"2.0","id":2,"result":{"terminals":[]}}`,
		`{"jsonrpc":"1.0","id":1,"result":{"terminals":[]}}`,
		`{"jsonrpc":"2.0","id":1,"error":{"code":-32000},"result":{"terminals":[]}}`,
		`{"jsonrpc":"2.0","id":1,"result":{}}`,
		`{"jsonrpc":"2.0","id":1,"result":{"terminals":null}}`,
	} {
		conn := terminal.Conn{Program: "hc", RunInput: func(_ context.Context, _ string, args []string, input string) (probe.Result, error) {
			var request struct {
				JSONRPC string         `json:"jsonrpc"`
				ID      int            `json:"id"`
				Method  string         `json:"method"`
				Params  map[string]any `json:"params"`
			}
			if err := json.Unmarshal([]byte(input), &request); err != nil || request.JSONRPC != "2.0" || request.ID != 1 || request.Method != "terminal.list" || len(request.Params) != 0 || !slices.Equal(args, []string{"connect", "--json"}) {
				t.Fatalf("request=%q args=%q err=%v", input, args, err)
			}
			return probe.Result{Stdout: body}, nil
		}}
		if panes, err := backend.AgentList(t.Context(), conn); err == nil {
			t.Fatalf("invalid RPC response accepted: %s; panes=%+v", body, panes)
		}
	}
}

func TestHerdrCoreAgentList(t *testing.T) {
	backend := herdrCoreBackendForTest(t, nil).(terminal.AgentLister)
	for _, tc := range []struct {
		name, rows string
		ok         bool
	}{
		{"live-and-remote", `[{"address":"remote/t8","state":"live"},{"address":"t8","state":"live","status":{"app":"claude-code","state":"error"},"labels":{"kander.session":"s1"}},{"address":"t9","state":"finished"}]`, true},
		{"unreported", `[{"address":"t8","state":"live","status":null}]`, true},
		{"old-label-only", `[{"address":"t8","state":"live","status":{"app":"claude-code","state":"idle"},"labels":{"kander-session":"s1"}}]`, true},
		{"same-name-labels", `[{"address":"t8","state":"live","status":{"app":"claude-code","state":"idle"},"labels":{"status":"ready","app":"ignored","state":"lost","labels":"ignored","address":"remote/t8","kander.session":"s1"}}]`, true},
		{"remote-with-local-label", `[{"address":"remote/t8","state":"live","labels":{"address":"t8","kander.session":"s1"}},{"address":"t8","state":"live"}]`, true},
		{"duplicate", `[{"address":"t8","state":"live"},{"address":"t8","state":"live"}]`, false},
		{"missing-address", `[{"state":"live"}]`, false},
		{"bad-address", `[{"address":"t8:bad","state":"live"}]`, false},
		{"bad-status", `[{"address":"t8","state":"live","status":42}]`, false},
		{"bad-app", `[{"address":"t8","state":"live","status":{"app":42}}]`, false},
		{"bad-status-state", `[{"address":"t8","state":"live","status":{"state":42}}]`, false},
		{"invalid-masked-by-label", `[{"address":"bad","state":"bad","labels":{"address":"t8","state":"live"}}]`, false},
		{"bad-labels", `[{"address":"t8","state":"live","labels":[]}]`, false},
		{"bad-session", `[{"address":"t8","state":"live","labels":{"kander.session":42}}]`, false},
		{"missing-state", `[{"address":"t8"}]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &recorder{reply: func([]string) probe.Result {
				return probe.Result{Stdout: `{"jsonrpc":"2.0","id":1,"result":{"terminals":` + tc.rows + `}}`}
			}}
			panes, err := backend.AgentList(t.Context(), r.conn())
			testassert.Eq(t, (err == nil), tc.ok, "panes=%+v err=%v", panes, err)
			assertCalls(t, r.calls, [][]string{{"connect", "--json"}})
			if !tc.ok {
				return
			}
			testassert.False(t, len(panes) != 1 || panes[0].Pane != "t8", "panes=%+v", panes)
			facts := panes[0].Facts()
			testassert.True(t, facts.ProgramStatus, "lost OSC identity: %+v", facts)
			testassert.False(t, tc.name == "live-and-remote" && (facts.AgentApp != "claude-code" || facts.AgentStatus != "blocked" || facts.AgentStatusReason != "error" || facts.SessionMarker != "s1" || facts.AgentSession != "s1"), "lost OSC facts: %+v", facts)
			testassert.False(t, tc.name == "old-label-only" && (facts.SessionMarker != "" || facts.AgentSession != ""), "legacy kander-session label was read: %+v", facts)
			testassert.False(t, tc.name == "unreported" && facts.MatchAgent("claude") != terminal.AgentUndecided, "unreported agent decided: %+v", facts)
		})
	}
}

func TestHerdrCoreLookupFiltersRemoteAndStaleLabels(t *testing.T) {
	for _, extraLabels := range []string{"", `,"status":"ready","app":"ignored","state":"lost","labels":"ignored"`} {
		t.Run(extraLabels, func(t *testing.T) {
			r := &recorder{reply: func([]string) probe.Result {
				return probe.Result{Stdout: `{"jsonrpc":"2.0","id":1,"result":{"terminals":[
			{"address":"remote/t8","state":"live","labels":{"address":"t8","kander.session":"s1"}},
			{"address":"t1","state":"finished","labels":{"kander.session":"s1"}},
			{"address":"t2","state":"live","labels":{"kander.session":"other"}},
			{"address":"t8","state":"live","labels":{"kander.session":"s1"` + extraLabels + `}}]}}`}
			}}
			got, err := herdrCoreBackendForTest(t, nil).ReverseLookup(t.Context(), r.conn(), terminal.Identity{Agent: "claude", Reference: "s1"})
			testassert.False(t, err != nil || got.Pane != "t8" || got.Container != "t8", "lookup=%+v err=%v", got, err)
		})
	}
}

func TestHerdrCoreIgnoresLegacySessionLabel(t *testing.T) {
	backend := herdrCoreBackendForTest(t, nil)
	r := &recorder{reply: func([]string) probe.Result {
		return probe.Result{Stdout: `{"jsonrpc":"2.0","id":1,"result":{"terminals":[{"address":"t8","state":"live","labels":{"kander-session":"s1"}}]}}`}
	}}
	if got, err := backend.ReverseLookup(t.Context(), r.conn(), terminal.Identity{Agent: "claude", Reference: "s1"}); err == nil {
		t.Fatalf("legacy kander-session label matched: %+v", got)
	}
	r = &recorder{reply: func([]string) probe.Result {
		return probe.Result{Stdout: hcGet("live", `{"app":"claude-code","state":"idle"}`, `{"kander-session":"s1"}`)}
	}}
	facts, err := backend.PaneFacts(t.Context(), r.conn(), "t8")
	testassert.False(t, err != nil || facts.SessionMarker != "" || facts.AgentSession != "", "legacy kander-session label was read: %+v err=%v", facts, err)
}

func TestHerdrCoreProcessFacts(t *testing.T) {
	backend := herdrCoreBackendForTest(t, nil).(terminal.ProcessInspector)
	for _, tc := range []struct {
		name, body string
		want       []terminal.ForegroundProcess
		ok         bool
	}{
		{"live", `{"address":"t8","state":"live","foreground":{"pid":42,"name":"node","argv":["node","agent.js"],"cwd":"/work"}}`, []terminal.ForegroundProcess{{PID: 42, Name: "node"}}, true},
		{"unavailable", `{"address":"t8","state":"live","foreground":null}`, nil, true},
		{"old-core", `{"address":"t8","state":"live"}`, nil, true},
		{"wrong-pane", `{"address":"t9","state":"live","foreground":{"pid":42,"name":"node"}}`, nil, false},
		{"finished", `{"address":"t8","state":"finished","foreground":{"pid":42,"name":"node"}}`, nil, false},
		{"invalid-pid", `{"address":"t8","state":"live","foreground":{"pid":0,"name":"node"}}`, nil, false},
		{"missing-name", `{"address":"t8","state":"live","foreground":{"pid":42}}`, nil, false},
		{"invalid-object", `{"address":"t8","state":"live","foreground":[]}`, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &recorder{reply: func([]string) probe.Result { return probe.Result{Stdout: tc.body} }}
			got, err := backend.ProcessFacts(t.Context(), r.conn(), "t8")
			testassert.False(t, (err == nil) != tc.ok || (tc.ok && !slices.Equal(got, tc.want)), "processes=%+v err=%v", got, err)
		})
	}
}

// hc can hold a draft for 60 seconds. A shorter caller deadline still wins,
// and a cancelled send is never retried or converted to success.
func TestHerdrCoreDeliveryBudget(t *testing.T) {
	backend := herdrCoreBackendForTest(t, nil)
	for _, short := range []bool{false, true} {
		ctx := t.Context()
		if short {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, time.Millisecond)
			defer cancel()
		}
		calls := 0
		conn := terminal.Conn{Program: "hc", RunEnv: func(ctx context.Context, _ string, _ []string, _ []string) (probe.Result, error) {
			calls++
			deadline, ok := ctx.Deadline()
			testassert.False(t, !ok || (!short && time.Until(deadline) < 60*time.Second), "send deadline does not cover draft protection: %v", deadline)
			if short {
				<-ctx.Done()
				return probe.Result{}, ctx.Err()
			}
			// The text was delivered, but no working transition was observed.
			return probe.Result{Stdout: `{"started":false,"status":"idle","turn":1}`}, nil
		}}
		err := backend.DeliverText(ctx, conn, "t8", "task")
		testassert.False(t, (short && !errors.Is(err, context.DeadlineExceeded)) || (!short && err != nil) || calls != 1, "short=%v calls=%d err=%v", short, calls, err)
	}
}

func TestWindowsHerdrCoreAuto(t *testing.T) {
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
		{"herdr-core", map[string]string{"HC_TERMINAL_ID": "t3"}, HerdrCore},
		{"herdr-core over herdr", map[string]string{"HC_TERMINAL_ID": "t3", "HERDR_ENV": "1"}, HerdrCore},
		{"herdr", map[string]string{"HERDR_ENV": "1"}, Herdr},
		{"never luvus", map[string]string{"LUVUS_ENV": "1"}, ""},
		{"never tmux", map[string]string{"TMUX": "/tmp/tmux-1/default,1,0"}, ""},
		{"none", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ""
			if backend, ok := terminal.ResolveAuto(true, envOf(tc.env)); ok {
				got = backend.Name()
			}
			testassert.Eq(t, got, tc.want, "auto=%q, want %q", got, tc.want)
		})
	}
}

func TestWindowsHerdrCoreDefinition(t *testing.T) {
	const program = `C:\Programs\herdr-core\hc.exe`
	env := map[string]string{"PATH": `C:\bin`, "KANBAN_DIR": "C:\\work\\O\u2019Brien", "KANDER_LANG": ""}
	backend := herdrCoreBackendForTest(t, env)
	target, err := backend.Prepare(terminal.PrepareRequest{
		Project:  `C:\work`,
		Windows:  true,
		LookPath: func(string) (string, error) { return program, nil },
		Getenv:   envOf(env),
	})
	testassert.False(t, err != nil || !target.Windows || target.Program != program, "prepare=%+v err=%v", target, err)
	var calls [][]string
	conn := terminal.Conn{Program: program, Run: func(_ context.Context, _ string, args []string) (probe.Result, error) {
		calls = append(calls, args)
		return probe.Result{Stdout: `{"address":"t8"}`}, nil
	}}
	address, err := backend.CreateContainer(conn, target, `C:\work dir`, "kb-task")
	testassert.False(t, err != nil || address.Pane != "t8" || len(calls) != 1, "address=%+v err=%v calls=%q", address, err, calls)
	run := calls[0]
	if at := slices.Index(run, "--cwd"); at < 0 || run[at+1] != `C:\work dir` {
		t.Errorf("run lacks the startup directory: %q", run)
	}
	testassert.CheckTrue(t, slices.Contains(run, "--rm"), "run lacks --rm: %q", run)
	if at := slices.Index(run, "--"); at < 0 || !slices.Equal(run[at+1:], []string{"powershell.exe", "-NoLogo", "-NoProfile"}) {
		t.Errorf("container shell: %q", run)
	}
	calls = nil
	testassert.NoErr(t, backend.RunCommand(conn, "t8", "", "& 'agent'", false))
	want := []string{"send", "--json", "t8", "try { " +
		"$env:KANBAN_DIR='C:\\work\\O\u2019\u2019Brien'; " + // set: assigned
		"$env:KANDER_CONFIG=$null; " + // unset: removed
		"$env:KANDER_LANG=$null; " + // empty: removed
		"$env:KANDER_CLIENT_HOME=$null; " +
		"& 'agent' } finally { if ($null -eq $LASTEXITCODE) { exit 1 }; exit $LASTEXITCODE }"}
	testassert.False(t, len(calls) != 1 || !slices.Equal(calls[0], want), "send=%q\nwant %q", calls, want)

	calls = nil
	testassert.NoErr(t, testassert.ErrOf(backend.CreateContainer(conn, terminal.Target{}, "/work", "kb-task")))
	testassert.NoErr(t, backend.RunCommand(conn, "t8", "'/work'", "agent", true))
	testassert.False(t, len(calls) != 2 || !slices.Contains(calls[0], "/usr/bin/env") || !slices.Contains(calls[0], "/bin/sh") ||
		strings.Join(calls[1], " ") != "send --json t8 cd -- '/work' && exec agent", "a target without a platform is POSIX: %q", calls)
}
