package terminal

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/terminal/terminaltest"
	"github.com/dualface/kander/v2/internal/testassert"
)

func recordingConn(got *[]string) Conn {
	return Conn{Program: "faketerm", Run: func(_ context.Context, _ string, args []string) (probe.Result, error) {
		*got = append([]string{}, args...)
		return probe.Result{}, nil
	}}
}

func fakeConn(fake *terminaltest.Fake) Conn {
	return Conn{Program: fake.Program, Run: ProbeRunner}
}

func noEnv(string) string { return "" }

func wantCalls(t *testing.T, fake *terminaltest.Fake, want ...[]string) {
	t.Helper()
	testassert.DeepEq(t, fake.Calls(t), want, "calls")
}

func reply(stdout string, args ...string) terminaltest.Reply {
	return terminaltest.Reply{Args: args, Stdout: stdout}
}

// Every Backend operation of the fixture runs through the real process
// runners against the fake executable.
func TestDeclarativeBackendOperations(t *testing.T) {
	resetLanguage(t)
	ctx := context.Background()
	backend := fixtureBackend(t, noEnv)
	fake := terminaltest.New(t,
		reply(`{"result":{"id":"w1/p1"}}`, "new"),
		reply("prompt>", "ready"),
		reply(`{"command":"codex","dead":"0","mode":"0"}`, "facts"),
		reply("session-1 extra\n", "meta", "get"),
		reply("line one\nMARKER here\n", "read"),
		reply(`{"container":"w1","count":"2"}`, "topology"),
		reply("w1 p1 other codex\nw1 p2 session-1 codex\n", "list"),
	)
	conn := fakeConn(fake)
	spawn := Conn{Program: fake.Program, Run: SpawnRunner}

	address, err := backend.CreateContainer(spawn, Target{}, "/work dir", "task")
	testassert.False(t, err != nil || address != (Address{Container: "w1", Pane: "p1"}), "create=%+v err=%v", address, err)
	wantCalls(t, fake, []string{"new", "--cwd", "/work dir", "--label", "task"})
	testassert.NoErr(t, backend.WaitReady(spawn, "p1", 15000))
	wantCalls(t, fake, []string{"ready", "p1"})
	testassert.NoErr(t, backend.RunCommand(spawn, "p1", "/work", "codex --flag", true))
	wantCalls(t, fake, []string{"run", "p1", "codex --flag"})
	testassert.NoErr(t, backend.SetSessionMarker(spawn, "p1", "session-1"))
	wantCalls(t, fake, []string{"meta", "set", "p1", "session-1"})
	facts, err := backend.PaneFacts(ctx, conn, "p1")
	testassert.False(t, err != nil || facts != (PaneFacts{Command: "codex", Dead: "0", InMode: "0", SessionMarker: "session-1"}), "facts=%+v err=%v", facts, err)
	wantCalls(t, fake, []string{"facts", "p1"}, []string{"meta", "get", "p1"})
	text, err := backend.ReadOutput(ctx, conn, "p1")
	testassert.False(t, err != nil || text != "line one\nMARKER here\n", "text=%q err=%v", text, err)
	fake.Calls(t)
	testassert.NoErr(t, backend.WaitOutput(ctx, conn, "p1", "MARKER", 30000))
	testassert.NoErr(t, backend.WaitOutput(ctx, conn, "p1", `regex:MARK\w+`, 30000))
	fake.Calls(t)
	testassert.NoErr(t, backend.DeliverText(ctx, conn, "p1", "hello"))
	wantCalls(t, fake, []string{"type", "p1", "hello"}, []string{"key", "p1", "Enter"})
	topology, err := backend.Topology(ctx, conn, address)
	testassert.False(t, err != nil || !reflect.DeepEqual(topology, Topology{Container: "w1", PaneCount: "2"}), "topology=%+v err=%v", topology, err)
	exists, err := backend.ContainerExists(ctx, conn, address)
	testassert.False(t, err != nil || !exists, "exists=%v err=%v", exists, err)
	found, err := backend.ReverseLookup(ctx, conn, Identity{Reference: "session-1", ProcessName: func() (string, error) { return "codex", nil }})
	testassert.False(t, err != nil || found != (Address{Container: "w1", Pane: "p2"}), "lookup=%+v err=%v", found, err)
	fake.Calls(t)
	if result := backend.Focus(ctx, conn, address); !result.Success || result.ID != "focus.success" {
		t.Fatalf("focus=%+v", result)
	}
	wantCalls(t, fake, []string{"facts", "p1"}, []string{"meta", "get", "p1"}, []string{"focus", "w1", "p1"})
	testassert.NoErr(t, backend.CloseContainer(ctx, conn, address))
	wantCalls(t, fake, []string{"close", "w1"})
	testassert.DeepEq(t, backend.StartedLines("started", Target{}, address, noEnv), []string{"started pane=p1"}, "lines")
	testassert.Eq(t, FormatAddress(backend, address), "faketerm:w1:p1", "window")
	if parsed, ok := backend.ParseAddress("faketerm:w1:p1"); !ok || parsed != address {
		t.Fatalf("parsed=%+v ok=%v", parsed, ok)
	}
	testassert.ErrIs(t, backend.ReportSession(SessionReport{}), ErrUnsupported, "report")
}

// declarativeOp builds a backend whose read_output operation is replaced by
// the given JSON, for exercising one composition feature at a time.
func declarativeOp(t *testing.T, op string, body string, change func(root map[string]any)) *DeclarativeBackend {
	t.Helper()
	data := mutateFixture(t, func(root map[string]any) {
		var decoded any
		testassert.NoErr(t, jsonUnmarshal(body, &decoded))
		object(root, "ops")[op] = decoded
		if change != nil {
			change(root)
		}
	})
	def, err := DecodeDefinition("faketerm.json", data)
	testassert.NoErr(t, err)
	backend, err := NewDeclarativeBackend(def, "faketerm", noEnv)
	testassert.NoErr(t, err)
	return backend
}

func TestDeclarativeStepComposition(t *testing.T) {
	resetLanguage(t)
	ctx := context.Background()
	backend := declarativeOp(t, OpReadOutput, `{
		"steps": [
			{"store": "first", "argv": ["first"], "output": {"source": "stdout", "parse": "regex:id=(\\w+)"}},
			{"store": "optional", "argv": ["optional", "{step.first.text}"], "on_error": "continue"},
			{"when": "prev_failed", "argv": ["after-failure"]},
			{"when": "field:step.optional.ok=true", "argv": ["skipped-when-failed"]},
			{"store": "meta", "argv": ["meta"], "on_error": "meta_missing", "stop_on_success": true},
			{"store": "meta", "argv": ["legacy"], "on_error": "meta_missing", "stop_on_success": true},
			{"argv": ["never"]}
		],
		"result": {"text": "{step.first.text}/{step.optional.detail}/{step.meta.text}"}
	}`, nil)
	fake := terminaltest.New(t,
		reply("id=abc\n", "first"),
		terminaltest.Reply{Args: []string{"optional"}, Code: 1, Stderr: "boom\n"},
		terminaltest.Reply{Args: []string{"meta"}, Code: 4},
		reply("legacy-value", "legacy"),
	)
	text, err := backend.ReadOutput(ctx, fakeConn(fake), "p1")
	testassert.False(t, err != nil || text != "abc/boom/legacy-value", "text=%q err=%v", text, err)
	wantCalls(t, fake, []string{"first"}, []string{"optional", "abc"}, []string{"after-failure"}, []string{"meta"}, []string{"legacy"})

	// meta_missing only absorbs a failure its rules classify.
	fake.SetReplies(t, reply("id=abc", "first"), terminaltest.Reply{Args: []string{"meta"}, Code: 9, Stderr: "denied"})
	_, err = backend.ReadOutput(ctx, fakeConn(fake), "p1")
	var commandErr *CommandError
	testassert.False(t, !errors.As(err, &commandErr) || commandErr.Error() != "denied" || commandErr.Kind != KindExit || commandErr.Code != 9, "err=%v", err)
}

func TestDeclarativePoll(t *testing.T) {
	resetLanguage(t)
	backend := fixtureBackend(t, noEnv)
	fake := terminaltest.New(t,
		terminaltest.Reply{Args: []string{"read"}, Stdout: "starting", Times: 2},
		reply("READY now", "read"),
	)
	testassert.NoErr(t, backend.WaitOutput(context.Background(), fakeConn(fake), "p1", "READY", 30000))
	if calls := fake.Calls(t); len(calls) != 3 {
		t.Fatalf("polls=%d", len(calls))
	}
	fake.SetReplies(t, reply("still starting", "read"))
	start := time.Now()
	err := backend.WaitOutput(context.Background(), fakeConn(fake), "p1", "READY", 60)
	testassert.False(t, err == nil || !strings.Contains(err.Error(), "timed out waiting until matched") || time.Since(start) > 5*time.Second, "err=%v", err)
	fake.SetReplies(t, terminaltest.Reply{Args: []string{"ready"}, Stdout: "", Times: 1}, reply("{}", "ready"))
	testassert.NoErr(t, backend.WaitReady(Conn{Program: fake.Program, Run: SpawnRunner}, "p1", 15000), "nonempty poll")
	json := declarativeOp(t, OpWaitReady, `{"steps": [{"argv": ["state"], "poll": {"interval": "5ms", "timeout": "30s", "until": "json_field:state=ready"}}]}`, nil)
	fake.SetReplies(t, terminaltest.Reply{Args: []string{"state"}, Stdout: `{"state":"booting"}`, Times: 1}, reply(`{"state":"ready"}`, "state"))
	testassert.NoErr(t, json.WaitReady(Conn{Program: fake.Program, Run: SpawnRunner}, "p1", 15000), "json_field poll")
}

// timedConn records each argv with the time it ran and whether its context
// had already ended.
type timedCall struct {
	args  []string
	at    time.Time
	ended bool
}

func timedConn(calls *[]timedCall) Conn {
	return Conn{Program: "faketerm", Run: func(ctx context.Context, _ string, args []string) (probe.Result, error) {
		*calls = append(*calls, timedCall{args: append([]string{}, args...), at: time.Now(), ended: ctx.Err() != nil})
		return probe.Result{}, nil
	}}
}

func TestDeclarativeStepDelay(t *testing.T) {
	resetLanguage(t)
	backend := declarativeOp(t, OpDeliverText, `{"steps": [
		{"argv": ["type", "{text}"]},
		{"argv": ["key", "{pane}"], "delay": "80ms", "timeout": "40ms"},
		{"when": "prev_failed", "argv": ["skipped"], "delay": "5s"}
	]}`, nil)
	var calls []timedCall
	start := time.Now()
	testassert.NoErr(t, backend.DeliverText(context.Background(), timedConn(&calls), "p1", "hello"))
	testassert.False(t, len(calls) != 2 || calls[0].args[0] != "type" || calls[1].args[0] != "key", "calls=%+v", calls)
	if gap := calls[1].at.Sub(calls[0].at); gap < 80*time.Millisecond {
		t.Fatalf("key ran %s after type, want at least 80ms", gap)
	}
	testassert.
		// The delay is outside the step timeout, and a skipped step does not wait.
		False(t, calls[1].ended, "step timeout counted the delay")
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("skipped step waited: %s", elapsed)
	}

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	slow := declarativeOp(t, OpDeliverText, `{"steps": [{"argv": ["type", "{text}"]}, {"argv": ["key", "{pane}"], "delay": "5s"}]}`, nil)
	calls = nil
	start = time.Now()
	err := slow.DeliverText(ctx, timedConn(&calls), "p1", "hello")
	if !errors.Is(err, context.Canceled) || len(calls) != 1 || time.Since(start) > 3*time.Second {
		t.Fatalf("canceled delay: err=%v calls=%+v elapsed=%s", err, calls, time.Since(start))
	}
}

// TestDeclarativeWaitReadyTimeoutInput checks that WaitReady hands its budget
// to the definition as {timeout_ms}.
func TestDeclarativeWaitReadyTimeoutInput(t *testing.T) {
	fake := terminaltest.New(t, reply("", "ready"))
	backend := declarativeOp(t, OpWaitReady, `{"steps": [{"argv": ["ready", "{pane}", "{timeout_ms}"]}]}`, nil)
	testassert.NoErr(t, backend.WaitReady(Conn{Program: fake.Program, Run: SpawnRunner}, "p1", 120000))
	wantCalls(t, fake, []string{"ready", "p1", "120000"})
}

func TestDeclarativeCandidates(t *testing.T) {
	resetLanguage(t)
	backend := declarativeOp(t, OpPrepare, `{
		"candidates": {
			"values": ["main", "main-2", "main-3"],
			"steps": [
				{"store": "exists", "argv": ["has", "{candidate}"], "on_error": "continue"},
				{"store": "owner", "when": "field:step.exists.ok=true", "argv": ["owner", "{candidate}"]}
			],
			"select": [
				{"when": "field:step.exists.ok=false", "result": {"session": "{candidate}", "session_exists": "false"}},
				{"when": "field:step.owner.text={project}", "result": {"session": "{candidate}", "session_exists": "true"}}
			],
			"fallback": [{"fail": "no session for {project}"}]
		}
	}`, nil)
	request := func(fake *terminaltest.Fake) PrepareRequest {
		return PrepareRequest{Project: "/p", LookPath: func(string) (string, error) { return fake.Program, nil }, Getenv: func(name string) string {
			if name == "FAKETERM" {
				return "1"
			}
			return ""
		}}
	}
	fake := terminaltest.New(t, reply("", "has"), reply("/other", "owner", "main"), reply("/p", "owner", "main-2"))
	target, err := backend.Prepare(request(fake))
	testassert.False(t, err != nil || target.Session != "main-2" || !target.SessionExists, "hit on second candidate: %+v err=%v", target, err)
	wantCalls(t, fake, []string{"has", "main"}, []string{"owner", "main"}, []string{"has", "main-2"}, []string{"owner", "main-2"})

	fake.SetReplies(t, reply("", "has", "main"), terminaltest.Reply{Args: []string{"has"}, Code: 1}, reply("/other", "owner"))
	target, err = backend.Prepare(request(fake))
	testassert.False(t, err != nil || target.Session != "main-2" || target.SessionExists, "fresh candidate: %+v err=%v", target, err)
	fake.Calls(t)
	fake.SetReplies(t, reply("", "has"), reply("/other", "owner"))
	if _, err := backend.Prepare(request(fake)); err == nil || err.Error() != "no session for /p" {
		t.Fatalf("fallback: %v", err)
	}
	if calls := fake.Calls(t); len(calls) != 6 {
		t.Fatalf("calls=%q", calls)
	}
}

func TestDeclarativeRequiresRejectBeforeCommands(t *testing.T) {
	resetLanguage(t)
	backend := fixtureBackend(t, noEnv)
	fake := terminaltest.New(t)
	request := PrepareRequest{Project: "/p", LookPath: func(string) (string, error) { return fake.Program, nil }, Getenv: noEnv}
	if _, err := backend.Prepare(request); err == nil || err.Error() != "launcher faketerm requires the environment variable FAKETERM" {
		t.Fatalf("env: %v", err)
	}
	request.LookPath = func(string) (string, error) { return "", errors.New("missing") }
	if _, err := backend.Prepare(request); err == nil || err.Error() != "faketerm is not on PATH; launcher faketerm cannot start" {
		t.Fatalf("binary: %v", err)
	}
	posix := declarativeOp(t, OpReadOutput, `{"steps": [{"argv": ["read"]}]}`, func(root map[string]any) {
		object(root, "launchers", "faketerm", "requires")["platform"] = "posix"
	})
	request.Windows = true
	if _, err := posix.Prepare(request); err == nil || err.Error() != "launcher faketerm is not available on native Windows" {
		t.Fatalf("platform: %v", err)
	}
	testassert.True(t, posix.Capabilities().POSIXOnly, "posix platform must mark POSIXOnly")
	if calls := fake.Calls(t); len(calls) != 0 {
		t.Fatalf("commands ran before the preconditions held: %q", calls)
	}
	env := func(name string) string {
		if name == "FAKETERM" {
			return "1"
		}
		return ""
	}
	testassert.False(t, !backend.AutoDetect(env) || backend.AutoDetect(noEnv), "auto detection follows requires.env")
}

func TestDeclarativeErrorClassification(t *testing.T) {
	resetLanguage(t)
	ctx := context.Background()
	backend := fixtureBackend(t, noEnv)
	// The gone detail is the step detail: trimmed stderr, or the exit status.
	for name, tc := range map[string]struct {
		reply  terminaltest.Reply
		detail string
	}{
		"exit code":   {terminaltest.Reply{Args: []string{"facts"}, Code: 3, Stderr: "vanished"}, "vanished"},
		"stderr":      {terminaltest.Reply{Args: []string{"facts"}, Code: 1, Stderr: "No such pane: p1\n"}, "No such pane: p1"},
		"stdout json": {terminaltest.Reply{Args: []string{"facts"}, Code: 1, Stdout: `{"error":{"code":"pane_not_found"}}`}, "exit 1"},
	} {
		t.Run(name, func(t *testing.T) {
			fake := terminaltest.New(t, tc.reply)
			facts, err := backend.PaneFacts(ctx, fakeConn(fake), "p1")
			testassert.False(t, err != nil || !facts.Gone || facts.GoneDetail != tc.detail, "facts=%+v err=%v", facts, err)
			exists, err := backend.ContainerExists(ctx, fakeConn(fake), Address{Container: "w1"})
			testassert.False(t, err != nil || !exists, "an unrelated command must not borrow the gone fact: exists=%v err=%v", exists, err)
		})
	}
	fake := terminaltest.New(t, terminaltest.Reply{Args: []string{"exists"}, Code: 3})
	if exists, err := backend.ContainerExists(ctx, fakeConn(fake), Address{Container: "w1"}); err != nil || exists {
		t.Fatalf("container gone: exists=%v err=%v", exists, err)
	}
	fake.SetReplies(t, terminaltest.Reply{Args: []string{"topology"}, Code: 3, Stderr: "no such pane"})
	testassert.Err(t, testassert.ErrOf(backend.Topology(ctx, fakeConn(fake), Address{Pane: "p1"})), "gone classification applies only to pane facts and container existence")
	fake.SetReplies(t, terminaltest.Reply{Args: []string{"facts"}, Code: 1, Stderr: "permission denied"})
	if _, err := backend.PaneFacts(ctx, fakeConn(fake), "p1"); err == nil || err.Error() != "permission denied" {
		t.Fatalf("ordinary failure: %v", err)
	}

	timed := declarativeOp(t, OpReadOutput, `{"steps": [{"store": "out", "argv": ["read"], "timeout": "50ms"}], "result": {"text": "{step.out.text}"}}`, nil)
	fake.SetReplies(t, terminaltest.Reply{Args: []string{"read"}, Sleep: 5 * time.Second})
	_, err := timed.ReadOutput(ctx, fakeConn(fake), "p1")
	var commandErr *CommandError
	testassert.False(t, !errors.Is(err, context.DeadlineExceeded) || !errors.As(err, &commandErr) || commandErr.Kind != KindExec, "timeout: %v", err)
}

func TestDeclarativeReverseLookupRows(t *testing.T) {
	resetLanguage(t)
	backend := fixtureBackend(t, noEnv)
	identity := Identity{Reference: "s1", ProcessName: func() (string, error) { return "codex", nil }}
	for name, tc := range map[string]struct {
		stdout  string
		matches int
		invalid bool
	}{
		"none":      {stdout: "w1 p1 s2 codex\n", matches: 0},
		"ambiguous": {stdout: "w1 p1 s1 codex\nw1 p2 s1 codex\n", matches: 2},
		"invalid":   {stdout: "garbage\n", invalid: true},
	} {
		t.Run(name, func(t *testing.T) {
			fake := terminaltest.New(t, reply(tc.stdout, "list"))
			_, err := backend.ReverseLookup(context.Background(), fakeConn(fake), identity)
			var matchErr *MatchError
			if tc.invalid {
				testassert.False(t, err == nil || errors.As(err, &matchErr) || err.Error() != "lookup returned invalid output", "err=%v", err)
				return
			}
			testassert.False(t, !errors.As(err, &matchErr) || matchErr.Matches != tc.matches, "err=%v", err)
		})
	}
	fake := terminaltest.New(t, terminaltest.Reply{Args: []string{"list"}, Code: 1, Stderr: "server down"})
	failing := Identity{Reference: "s1", ProcessName: func() (string, error) { return "", errors.New("definition error") }}
	if _, err := backend.ReverseLookup(context.Background(), fakeConn(fake), failing); err == nil || err.Error() != "server down" {
		t.Fatalf("collection failure must precede the process name: %v", err)
	}
}

func TestDeclarativeHooks(t *testing.T) {
	resetLanguage(t)
	var status HookStatus
	var seen HookCall
	RegisterHook("test-report-hook", func(_ context.Context, call HookCall) HookResult {
		seen = call
		return HookResult{Status: status, Note: "socket unset", Err: errors.New("socket refused")}
	})
	RegisterHook("test-focus-hook", func(_ context.Context, call HookCall) HookResult {
		return HookResult{Status: status, Note: "pane focus skipped", Err: errors.New("pane focus refused")}
	})
	data := mutateFixture(t, func(root map[string]any) {
		object(root, "capabilities")["session_report"] = true
		root["hooks"] = map[string]any{"report_session": "test-report-hook", "focus_pane": "test-focus-hook"}
	})
	def, err := DecodeDefinition("faketerm.json", data)
	testassert.NoErr(t, err)
	backend, err := NewDeclarativeBackend(def, "faketerm", noEnv)
	testassert.NoErr(t, err)
	fake := terminaltest.New(t, reply(`{"command":"codex","dead":"0","mode":"0"}`, "facts"), reply("s1", "meta"))
	report := SessionReport{Pane: "p1", Agent: "claude", Reference: "s1"}

	status = HookOK
	if err := backend.ReportSession(report); err != nil || seen.Values["reference"] != "s1" || seen.Point != HookPointReportSession {
		t.Fatalf("ok: err=%v call=%+v", err, seen)
	}
	if result := backend.Focus(context.Background(), fakeConn(fake), Address{Container: "w1", Pane: "p1"}); !result.Success || result.ID != "focus.success" {
		t.Fatalf("focus ok=%+v", result)
	}
	status = HookDegraded
	if err := backend.ReportSession(report); !errors.Is(err, ErrNoReportChannel) || !strings.Contains(err.Error(), "socket unset") {
		t.Fatalf("degraded: %v", err)
	}
	if result := backend.Focus(context.Background(), fakeConn(fake), Address{Container: "w1", Pane: "p1"}); !result.Success || result.ID != "focus.tab_only" || result.Args[0] != "pane focus skipped" {
		t.Fatalf("focus degraded=%+v", result)
	}
	status = HookFailed
	if err := backend.ReportSession(report); err == nil || err.Error() != "socket refused" {
		t.Fatalf("failed: %v", err)
	}
	if result := backend.Focus(context.Background(), fakeConn(fake), Address{Container: "w1", Pane: "p1"}); result.Success || result.ID != "focus.switch_failed" {
		t.Fatalf("focus failed=%+v", result)
	}
	status = HookStatus(42)
	testassert.ErrContains(t, backend.ReportSession(report), "unknown status", "unknown status")
}

func TestDeclarativeFocusWithoutOperationIsUnsupported(t *testing.T) {
	def, err := DecodeDefinition("faketerm.json", mutateFixture(t, func(root map[string]any) {
		object(root, "capabilities")["focus"] = false
		delete(object(root, "ops"), OpFocus)
	}))
	testassert.NoErr(t, err)
	backend, err := NewDeclarativeBackend(def, "faketerm", noEnv)
	testassert.NoErr(t, err)
	fake := terminaltest.New(t)
	result := backend.Focus(context.Background(), fakeConn(fake), Address{Container: "c1", Pane: "p1"})
	testassert.False(t, result.Success || result.ID != "focus.unsupported", "focus=%+v", result)
	wantCalls(t, fake)
}

func TestDeclarativeFocusClosedAndUnavailable(t *testing.T) {
	resetLanguage(t)
	backend := declarativeOp(t, OpFocus, `{
		"unavailable": [{"when": "field_missing:env.FAKETERM", "message": "outside {pane}"}],
		"closed_when": "field:facts.dead=1",
		"steps": [{"argv": ["focus", "{pane}"]}]
	}`, nil)
	result := backend.Focus(context.Background(), Conn{}, Address{Pane: "p1"})
	testassert.False(t, result.Success || result.ID != "terminal.text" || result.Args[0] != "outside p1", "unavailable=%+v", result)
	withEnv, err := NewDeclarativeBackend(backend.def, "faketerm", func(string) string { return "1" })
	testassert.NoErr(t, err)
	fake := terminaltest.New(t, reply(`{"command":"codex","dead":"1","mode":"0"}`, "facts"), reply("s1", "meta"))
	if result := withEnv.Focus(context.Background(), fakeConn(fake), Address{Pane: "p1"}); result.ID != "focus.closed" {
		t.Fatalf("closed=%+v", result)
	}
	fake.SetReplies(t, reply(`{"command":"codex","dead":"0","mode":"0"}`, "facts"), reply("s1", "meta"), terminaltest.Reply{Args: []string{"focus"}, Code: 1, Stderr: "no client"})
	if result := withEnv.Focus(context.Background(), fakeConn(fake), Address{Pane: "p1"}); result.ID != "focus.switch_failed" || result.Args[0] != "focus: no client" {
		t.Fatalf("switch failed=%+v", result)
	}
}

func TestDeclarativeLiteralInput(t *testing.T) {
	backend := declarativeOp(t, OpReadOutput, `{
		"steps":[{"argv":["connect"],"stdin":"{\"literal\":\"{pane} $()\"}\n","store":"reply"}],
		"result":{"text":"{step.reply.text}"}}`, nil)
	for _, outcome := range []string{"ok", "overflow", "canceled"} {
		calls := 0
		conn := Conn{Program: "fake", Run: func(context.Context, string, []string) (probe.Result, error) {
			t.Fatal("stdin must not be discarded by the argv runner")
			return probe.Result{}, nil
		}, RunInput: func(_ context.Context, _ string, args []string, input string) (probe.Result, error) {
			calls++
			testassert.False(t, len(args) != 1 || args[0] != "connect" || input != "{\"literal\":\"{pane} $()\"}\n", "args=%q input=%q", args, input)
			if outcome == "canceled" {
				return probe.Result{}, context.Canceled
			}
			return probe.Result{Stdout: "reply", Overflow: outcome == "overflow"}, nil
		}}
		got, err := backend.ReadOutput(t.Context(), conn, "p1")
		testassert.False(t, calls != 1 || (outcome == "ok" && (err != nil || got != "reply")) || (outcome == "overflow" && err == nil) || (outcome == "canceled" && !errors.Is(err, context.Canceled)), "outcome=%s calls=%d output=%q err=%v", outcome, calls, got, err)
	}
}

func TestValidateLiteralInput(t *testing.T) {
	for _, input := range []string{strings.Repeat("x", (64<<10)+1), "a\x00b"} {
		data := mutateFixture(t, func(root map[string]any) {
			op := object(object(root, "ops"), OpReadOutput)
			op["steps"] = []any{map[string]any{"argv": []any{"read"}, "stdin": input}}
			delete(op, "result")
		})
		testassert.ErrContains(t, testassert.ErrOf(DecodeDefinition("faketerm.json", data)), "stdin")
	}
}

// A step with unset_env runs only through RunEnv: a Run that fails the test
// proves no runner can ignore the list.
func TestDeclarativeUnsetEnvUsesEnvRunner(t *testing.T) {
	backend := declarativeOp(t, OpReadOutput, `{
		"steps":[{"argv":["read","{pane}"],"unset_env":["HC_TERMINAL_ID","HC_OTHER"],"store":"reply"}],
		"result":{"text":"{step.reply.text}"}}`, nil)
	calls := 0
	conn := Conn{Program: "fake", Run: func(context.Context, string, []string) (probe.Result, error) {
		t.Fatal("an unset_env step must not use the plain runner")
		return probe.Result{}, nil
	}, RunEnv: func(_ context.Context, program string, args, unset []string) (probe.Result, error) {
		calls++
		testassert.False(t, program != "fake" || !slices.Equal(args, []string{"read", "p1"}) || !slices.Equal(unset, []string{"HC_TERMINAL_ID", "HC_OTHER"}), "program=%q args=%q unset=%q", program, args, unset)
		return probe.Result{Stdout: "reply"}, nil
	}}
	got, err := backend.ReadOutput(t.Context(), conn, "p1")
	testassert.False(t, err != nil || got != "reply" || calls != 1, "calls=%d output=%q err=%v", calls, got, err)
}

func TestValidateUnsetEnv(t *testing.T) {
	cases := []struct {
		name string
		step map[string]any
		want string
	}{
		{"bad name", map[string]any{"argv": []any{"read"}, "unset_env": []any{"1BAD"}}, "environment variable name"},
		{"name with equals", map[string]any{"argv": []any{"read"}, "unset_env": []any{"A=B"}}, "environment variable name"},
		{"duplicate", map[string]any{"argv": []any{"read"}, "unset_env": []any{"A", "A"}}, "listed twice"},
		{"empty list", map[string]any{"argv": []any{"read"}, "unset_env": []any{}}, "1 to 16"},
		{"too many", map[string]any{"argv": []any{"read"}, "unset_env": numberedNames(17)}, "1 to 16"},
		{"with stdin", map[string]any{"argv": []any{"read"}, "stdin": "x", "unset_env": []any{"A"}}, "stdin"},
		{"on fail step", map[string]any{"fail": map[string]any{"id": "terminal.output_does_not_match"}, "unset_env": []any{"A"}}, "fail"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := mutateFixture(t, func(root map[string]any) {
				op := object(object(root, "ops"), OpReadOutput)
				op["steps"] = []any{tc.step}
				delete(op, "result")
			})
			if _, err := DecodeDefinition("faketerm.json", data); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v want %q", err, tc.want)
			}
		})
	}
	valid := mutateFixture(t, func(root map[string]any) {
		op := object(object(root, "ops"), OpReadOutput)
		op["steps"] = []any{map[string]any{"argv": []any{"read"}, "unset_env": numberedNames(16)}}
		delete(op, "result")
	})
	testassert.NoErr(t, testassert.ErrOf(DecodeDefinition("faketerm.json", valid)), "16 names rejected")
}

func numberedNames(count int) []any {
	names := make([]any, count)
	for i := range names {
		names[i] = "VAR_" + strings.Repeat("X", i+1)
	}
	return names
}

func TestWithoutEnv(t *testing.T) {
	environ := []string{"HC_TERMINAL_ID=t2b", "HC_SCOPE=x", "EMPTY=", "NOEQUALS", "PATH=/bin:/usr/bin=ok"}
	got := withoutEnv(environ, []string{"HC_TERMINAL_ID", "NOEQUALS"}, false)
	want := []string{"HC_SCOPE=x", "EMPTY=", "PATH=/bin:/usr/bin=ok"}
	testassert.True(t, slices.Equal(got, want), "got=%q want=%q", got, want)
	if got := withoutEnv(environ, []string{"hc_terminal_id"}, false); len(got) != 5 {
		t.Fatalf("exact match removed a differently cased name: %q", got)
	}
	if got := withoutEnv(environ, []string{"hc_terminal_id"}, true); slices.Contains(got, "HC_TERMINAL_ID=t2b") || len(got) != 4 {
		t.Fatalf("case-insensitive match failed: %q", got)
	}
	testassert.False(t, len(environ) != 5 || environ[0] != "HC_TERMINAL_ID=t2b", "input was modified: %q", environ)
}

func placeBackend(t *testing.T, hook string, change func(root map[string]any)) *DeclarativeBackend {
	t.Helper()
	data := mutateFixture(t, func(root map[string]any) {
		if hook != "" {
			root["hooks"] = map[string]any{"place_container": hook}
		}
		firstStep(root, "create_container")["argv"] = []any{"new", "--cwd", "{cwd}", "--label", "{label}", "--title", "{title}"}
		if change != nil {
			change(root)
		}
	})
	def, err := DecodeDefinition("faketerm.json", data)
	testassert.NoErr(t, err)
	backend, err := NewDeclarativeBackend(def, "faketerm", noEnv)
	testassert.NoErr(t, err)
	return backend
}

// create_container sees the display title as {title}; an empty title is the
// container label.
func TestCreateContainerTitleVariable(t *testing.T) {
	resetLanguage(t)
	backend := placeBackend(t, "", nil)
	fake := terminaltest.New(t,
		reply(`{"result":{"id":"w1/p1"}}`, "new"),
		reply(`{"result":{"id":"w1/p1"}}`, "new"),
	)
	spawn := Conn{Program: fake.Program, Run: SpawnRunner}
	for _, target := range []Target{{Title: "Card title"}, {}} {
		testassert.NoErr(t, testassert.ErrOf(backend.CreateContainer(spawn, target, "/w", "kb-label")))
	}
	wantCalls(t, fake,
		[]string{"new", "--cwd", "/w", "--label", "kb-label", "--title", "Card title"},
		[]string{"new", "--cwd", "/w", "--label", "kb-label", "--title", "kb-label"},
	)
}

// PlaceContainer hands the hook the container, the pane, the title and the
// label, turns a degraded result into the note and a failed one into its
// error, and does nothing without a hook.
func TestPlaceContainerHook(t *testing.T) {
	resetLanguage(t)
	var seen []HookCall
	var outcome HookResult
	RegisterHook("place-test-hook", func(_ context.Context, call HookCall) HookResult {
		seen = append(seen, call)
		return outcome
	})
	backend := placeBackend(t, "place-test-hook", nil)
	address := Address{Container: "w1", Pane: "p1"}
	conn := Conn{Program: "faketerm"}
	for _, tc := range []struct {
		outcome HookResult
		target  Target
		want    string
		title   string
	}{
		{HookResult{Status: HookOK}, Target{Title: "Card"}, "", "Card"},
		{HookResult{Status: HookOK}, Target{}, "", "kb-label"},
		{HookResult{Status: HookDegraded, Note: "tab not named"}, Target{Title: "Card"}, "tab not named", "Card"},
		{HookResult{Status: HookFailed, Err: errors.New("hook broke")}, Target{}, "hook broke", "kb-label"},
	} {
		outcome, seen = tc.outcome, nil
		testassert.Eq(t, backend.PlaceContainer(conn, address, tc.target, "kb-label"), tc.want, "warning")
		testassert.False(t, len(seen) != 1 || seen[0].Point != HookPointPlaceContainer || seen[0].Launcher != "faketerm", "calls=%+v", seen)
		want := map[string]string{"container": "w1", "pane": "p1", "title": tc.title, "label": "kb-label"}
		if !reflect.DeepEqual(seen[0].Values, want) {
			t.Fatalf("values=%v, want %v", seen[0].Values, want)
		}
	}
	outcome, seen = HookResult{}, nil
	testassert.NotEq(t, backend.PlaceContainer(conn, address, Target{}, "kb-label"), "", "a hook without a status must not read as success")

	plain := placeBackend(t, "", nil)
	if got := plain.PlaceContainer(conn, address, Target{Title: "x"}, "l"); got != "" || len(seen) != 1 {
		t.Fatalf("a definition without the hook placed a container: %q", got)
	}
	var _ ContainerPlacer = plain
}

// place_container is a valid mount point; every definition has the container
// capability it needs, so no separate capability check exists.
func TestPlaceContainerHookValidation(t *testing.T) {
	resetLanguage(t)
	RegisterHook("place-validate-hook", func(context.Context, HookCall) HookResult { return HookResult{Status: HookOK} })
	placeBackend(t, "place-validate-hook", nil)
	data := mutateFixture(t, func(root map[string]any) { root["hooks"] = map[string]any{"place_container": "no-such-hook"} })
	testassert.ErrContains(t, testassert.ErrOf(DecodeDefinition("faketerm.json", data)), "field hooks.place_container")
}
