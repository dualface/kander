package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
)

// These argv values are the herdr Go backend's contract at 2de9628.
func TestHerdrDefinitionArgvMatchesGoBackend(t *testing.T) {
	backend, err := DefinitionBackend("herdr", "herdr", envOf(map[string]string{"HERDR_ENV": "1", "HERDR_WORKSPACE_ID": "w1"}))
	testassert.NoErr(t, err)
	ctx := context.Background()
	address := terminal.Address{Container: "w1:t1", Pane: "w1:p1"}
	cases := []struct {
		name  string
		run   func(terminal.Conn) error
		reply string
		want  [][]string
	}{
		{"create", func(c terminal.Conn) error {
			got, e := backend.CreateContainer(c, terminal.Target{}, "/project path", "task name")
			testassert.False(t, e == nil && got != address, "address=%+v", got)
			return e
		}, `{"result":{"tab":{"tab_id":"w1:t1"},"root_pane":{"pane_id":"w1:p1"}}}`, [][]string{{"tab", "create", "--workspace", "w1", "--cwd", "/project path", "--label", "task name", "--no-focus"}}},
		{"ready", func(c terminal.Conn) error { return backend.WaitReady(c, address.Pane, 15000) }, "", [][]string{{"pane", "wait-output", "w1:p1", "--regex", `\S`, "--source", "visible", "--timeout", "15000"}}},
		{"ready extended", func(c terminal.Conn) error { return backend.WaitReady(c, address.Pane, 120000) }, "", [][]string{{"pane", "wait-output", "w1:p1", "--regex", `\S`, "--source", "visible", "--timeout", "120000"}}},
		{"run", func(c terminal.Conn) error {
			return backend.RunCommand(c, address.Pane, "/work", "agent 'task file'", true)
		}, "", [][]string{{"pane", "run", "w1:p1", "agent 'task file'"}}},
		{"facts", func(c terminal.Conn) error { _, e := backend.PaneFacts(ctx, c, address.Pane); return e }, `{"result":{"pane":{"pane_id":"w1:p1"}}}`, [][]string{{"pane", "get", "w1:p1"}}},
		{"read", func(c terminal.Conn) error {
			got, e := backend.ReadOutput(ctx, c, address.Pane)
			testassert.False(t, e == nil && got != "output", "output=%q", got)
			return e
		}, "output", [][]string{{"pane", "read", "w1:p1"}}},
		{"literal wait", func(c terminal.Conn) error { return backend.WaitOutput(ctx, c, address.Pane, "marker.*", 123) }, "", [][]string{{"pane", "wait-output", "w1:p1", "--match", "marker.*", "--source", "recent", "--timeout", "123"}}},
		{"regex wait", func(c terminal.Conn) error { return backend.WaitOutput(ctx, c, address.Pane, `regex:READY\s+NOW`, 123) }, "", [][]string{{"pane", "wait-output", "w1:p1", "--regex", `READY\s+NOW`, "--source", "recent", "--timeout", "123"}}},
		{"notify", func(c terminal.Conn) error {
			return backend.DeliverText(ctx, c, address.Pane, "# kander-notify: /tmp/task file")
		}, "", [][]string{{"agent", "prompt", "w1:p1", "# kander-notify: /tmp/task file"}}},
		{"dismiss", func(c terminal.Conn) error { return backend.DeliverText(ctx, c, address.Pane, "/exit") }, "", [][]string{{"agent", "prompt", "w1:p1", "/exit"}}},
		{"close", func(c terminal.Conn) error { return backend.CloseContainer(ctx, c, address) }, "", [][]string{{"tab", "close", "w1:t1"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &recorder{reply: func([]string) probe.Result { return probe.Result{Stdout: tc.reply} }}
			testassert.NoErr(t, tc.run(r.conn()))
			assertCalls(t, r.calls, tc.want)
		})
	}
}

func TestHerdrDefinitionErrorsAndIdentity(t *testing.T) {
	backend := herdrBackendForTest()
	for _, tc := range []struct {
		name, stdout, stderr string
		code                 int
		gone                 bool
		kind                 terminal.ErrorKind
		detail               string
	}{
		{"stdout gone", `{"error":{"code":"pane_not_found"}}`, "", 1, true, 0, "exit 1"},
		{"stderr priority", `{"error":{"code":"pane_not_found"}}`, `{"error":{"code":"permission_denied"}}`, 1, false, terminal.KindExit, ""},
		{"stdout fallback", `{"error":{"code":"pane_not_found"}}`, `{"error":{"code":""}}`, 1, true, 0, `{"error":{"code":""}}`},
		{"plain failure", "", "pane not found", 1, false, terminal.KindExit, ""},
		{"invalid JSON", "not-json", "", 0, false, terminal.KindNotJSON, ""},
		{"non-object", "[]", "", 0, false, terminal.KindNotObject, ""},
		{"missing result", "{}", "", 0, false, terminal.KindMissingResult, ""},
		{"different pane", `{"result":{"pane":{"pane_id":"w1:p2"}}}`, "", 0, false, terminal.KindInvalidResponse, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &recorder{reply: func([]string) probe.Result { return probe.Result{Code: tc.code, Stdout: tc.stdout, Stderr: tc.stderr} }}
			got, err := backend.PaneFacts(context.Background(), r.conn(), "w1:p1")
			testassert.False(t, got.Gone != tc.gone || got.GoneDetail != tc.detail, "facts=%+v", got)
			if tc.gone {
				testassert.NoErr(t, err)
				return
			}
			command, ok := terminal.AsCommandError(err)
			testassert.False(t, !ok || command.Kind != tc.kind, "error=%v; kind=%v", err, tc.kind)
		})
	}
	r := &recorder{reply: func([]string) probe.Result {
		return probe.Result{Stdout: `{"result":{"pane":{"pane_id":"w1:p1","tab_id":"w1:t1","agent":"codex","agent_status":"blocked","agent_session":{"value":"s1"}}}}`}
	}}
	got, err := backend.PaneFacts(context.Background(), r.conn(), "w1:p1")
	testassert.False(t, err != nil || got != (terminal.PaneFacts{Agent: "codex", AgentStatus: "blocked", AgentSession: "s1", Container: "w1:t1"}), "facts=%+v error=%v", got, err)
}

func TestHerdrDefinitionCreateMissingPaneClosesTab(t *testing.T) {
	backend := herdrBackendForTest()
	for _, closeFails := range []bool{false, true} {
		t.Run(map[bool]string{false: "closed", true: "close failed"}[closeFails], func(t *testing.T) {
			r := &recorder{reply: func(args []string) probe.Result {
				if args[1] == "create" {
					return probe.Result{Stdout: `{"result":{"tab":{"tab_id":"w1:t1"}}}`}
				}
				if closeFails {
					return probe.Result{Code: 1, Stderr: "cannot close"}
				}
				return probe.Result{}
			}}
			_, err := backend.CreateContainer(r.conn(), terminal.Target{}, "/project", "task")
			testassert.Err(t, err, "missing pane accepted")
			testassert.False(t, len(r.calls) != 2 || strings.Join(r.calls[1], " ") != "tab close w1:t1", "calls=%q", r.calls)
			testassert.False(t, closeFails && !strings.Contains(err.Error(), "cannot close"), "cleanup failure lost: %v", err)
		})
	}
}

func TestHerdrDefinitionFocusHookOutcomes(t *testing.T) {
	for _, status := range []terminal.HookStatus{terminal.HookOK, terminal.HookDegraded, terminal.HookFailed} {
		name := t.TempDir()
		calls := 0
		var r *recorder
		terminal.RegisterHook(name, func(ctx context.Context, call terminal.HookCall) terminal.HookResult {
			calls++
			testassert.False(t, r == nil || len(r.calls) != 2, "pane hook ran before container focus")
			testassert.False(t, call.Point != terminal.HookPointFocusPane || call.Values["pane"] != "w1:p1", "call=%+v", call)
			return terminal.HookResult{Status: status, Note: "socket unavailable", Err: errors.New("hook failed")}
		})
		def, err := Definition("herdr")
		testassert.NoErr(t, err)
		def.Hooks[terminal.HookPointFocusPane] = name
		backend, err := terminal.NewDeclarativeBackend(def, "herdr", os.Getenv)
		testassert.NoErr(t, err)
		r = &recorder{reply: func(args []string) probe.Result {
			if args[0] == "pane" {
				return probe.Result{Stdout: `{"result":{"pane":{"pane_id":"w1:p1"}}}`}
			}
			return probe.Result{}
		}}
		got := backend.Focus(context.Background(), r.conn(), terminal.Address{Container: "w1:t1", Pane: "w1:p1"})
		want := map[terminal.HookStatus]string{terminal.HookOK: "focus.success", terminal.HookDegraded: "focus.tab_only", terminal.HookFailed: "focus.switch_failed"}[status]
		testassert.False(t, got.ID != want || got.Success != (status != terminal.HookFailed) || calls != 1, "status=%v result=%+v calls=%d", status, got, calls)
		assertCalls(t, r.calls, [][]string{{"pane", "get", "w1:p1"}, {"tab", "focus", "w1:t1"}})
	}
}

func TestHerdrDefinitionUnknownHooksAndInventory(t *testing.T) {
	registered, ok := terminal.Lookup(Herdr)
	testassert.True(t, ok, "herdr not registered")
	if _, ok := registered.(*terminal.DeclarativeBackend); !ok {
		t.Fatalf("herdr registered as %T", registered)
	}
	for _, point := range []string{terminal.HookPointFocusPane, terminal.HookPointReportSession} {
		def, err := Definition("herdr")
		testassert.NoErr(t, err)
		def.Hooks[point] = "unregistered-herdr-hook"
		source := filepath.Join(t.TempDir(), "herdr.json")
		err = terminal.ValidateDefinition(source, def)
		for _, part := range []string{source, "hooks." + point, "unregistered-herdr-hook"} {
			if err == nil || !strings.Contains(err.Error(), part) {
				t.Fatalf("error=%v; missing %q", err, part)
			}
		}
	}
	docs, err := os.ReadFile("../../../docs/terminal-definitions.md")
	testassert.NoErr(t, err)
	for _, entry := range builtinHooks() {
		testassert.True(t, testassert.OkOf(terminal.LookupHook(entry.name)), "hook %s not registered", entry.name)
		testassert.CheckContains(t, string(docs), "| `"+entry.name+"`", "hook %s absent from inventory", entry.name)
	}
}

func TestHerdrDefinitionAddressAndLookupPatterns(t *testing.T) {
	backend := herdrBackendForTest()
	for _, tc := range []struct {
		address string
		valid   bool
	}{
		{"herdr:w1:t1:w1:p1", true},
		{"herdr:workspace:tabs:workspace:panes", true},
		{"herdr:w1:t1:w1:p ", false},
		{"herdr:w1:t1:w1:p\t", false},
		{"herdr:w1:t1:w1:p\n", false},
		{"herdr:t1:p1", false},
	} {
		if _, valid := backend.ParseAddress(tc.address); valid != tc.valid {
			t.Errorf("address=%q valid=%v; want=%v", tc.address, valid, tc.valid)
		}
	}
	for _, tc := range []struct {
		panes string
		valid bool
	}{
		{"[{\"tab_id\":\"workspace:tabs\",\"pane_id\":\"workspace:panes\",\"agent\":\"codex\",\"agent_session\":{\"value\":\"s1\"}}]", true},
		{"[{\"tab_id\":\"w1:t1\",\"pane_id\":\"w1:p \",\"agent\":\"codex\",\"agent_session\":{\"value\":\"s1\"}}]", false},
		{"[{\"tab_id\":\"w1:t1\",\"pane_id\":\"w1:p1\",\"agent\":\"codex\",\"agent_session\":42}]", false},
	} {
		r := &recorder{reply: func([]string) probe.Result {
			return probe.Result{Stdout: "{\"result\":{\"panes\":" + tc.panes + "}}"}
		}}
		got, err := backend.ReverseLookup(context.Background(), r.conn(), terminal.Identity{Agent: "codex", Reference: "s1"})
		testassert.Eq(t, (err == nil), tc.valid, "panes=%s address=%+v error=%v", tc.panes, got, err)
	}
	r := &recorder{reply: func([]string) probe.Result { return probe.Result{Stdout: "{\"result\":{\"pane\":{}}}"} }}
	testassert.Err(t, testassert.ErrOf(backend.PaneFacts(context.Background(), r.conn(), "")), "empty requested and returned identities accepted")
}

func herdrPaneFactsWithin(conn terminal.Conn, pane string, timeout time.Duration) (terminal.PaneFacts, error) {
	ctx, cancel := probe.TimeoutContext(timeout)
	defer cancel()
	return herdrBackendForTest().PaneFacts(ctx, conn, pane)
}

func TestHerdrGonePreservesDetail(t *testing.T) {
	resetLang(t)
	detail := `{"error":{"code":"pane_not_found","message":"gone"}}`
	conn := fakeConn(func(ctx context.Context, program string, args []string) (probe.Result, error) {
		return probe.Result{Code: 1, Stderr: detail}, nil
	})
	facts, err := herdrPaneFactsWithin(conn, "w1:p9", 0)
	testassert.NoErr(t, err)
	testassert.False(t, !facts.Gone || facts.GoneDetail != detail, "%+v", facts)
}

func TestHerdrOtherFailureRaises(t *testing.T) {
	resetLang(t)
	conn := fakeConn(func(ctx context.Context, program string, args []string) (probe.Result, error) {
		return probe.Result{Code: 1, Stderr: "fake pane not found"}, nil
	})
	_, err := herdrPaneFactsWithin(conn, "w1:p9", 0)
	testassert.ErrContains(t, err, "pane 不存在")
}

func TestHerdrProbePreservesDeadline(t *testing.T) {
	resetLang(t)
	conn := fakeConn(func(ctx context.Context, program string, args []string) (probe.Result, error) {
		return probe.Result{}, context.DeadlineExceeded
	})
	_, err := herdrPaneFactsWithin(conn, "w1:p9", time.Millisecond)
	testassert.ErrIs(t, err, context.DeadlineExceeded)
}

func TestHerdrProbePreservesCancellation(t *testing.T) {
	conn := fakeConn(func(context.Context, string, []string) (probe.Result, error) { return probe.Result{}, context.Canceled })
	_, err := herdrBackendForTest().PaneFacts(context.Background(), conn, "w1:p1")
	testassert.ErrIs(t, err, context.Canceled)
}

func herdrBackendForTest() terminal.Backend {
	backend, err := DefinitionBackend("herdr", "herdr", os.Getenv)
	if err != nil {
		panic(err)
	}
	return backend
}

// Expected messages are the operation diagnostics at the pre-migration 2de9628.
func TestHerdrDefinitionFailureMessages(t *testing.T) {
	resetLang(t)
	backend := herdrBackendForTest()
	ctx := context.Background()
	address := terminal.Address{Container: "w1:t1", Pane: "w1:p1"}
	var value any
	invalidJSON := json.Unmarshal([]byte("not-json"), &value).Error()
	invocation := config.Text("launch.herdr_invocation_failed", "spawn failed")
	missingResult := config.Text("probe.herdr_response_is_missing_result")
	type failure struct {
		name, stdout, stderr string
		code                 int
		cause                error
	}
	failures := []failure{
		{"exec", "", "", 0, errors.New("spawn failed")},
		{"exit", "", " rejected \n", 1, nil},
		{"not-json", "not-json", "", 0, nil},
		{"not-object", "[]", "", 0, nil},
		{"missing-result", "{}", "", 0, nil},
	}
	operations := []struct {
		name string
		run  func(terminal.Conn) error
		want []string
	}{
		{"facts", func(c terminal.Conn) error { _, err := backend.PaneFacts(ctx, c, address.Pane); return err }, []string{
			invocation, config.Text("launch.pane_does_not_exist", address.Pane, "rejected"),
			config.Text("probe.herdr_pane_get_failed_response_is_not_json", invalidJSON),
			config.Text("probe.herdr_pane_get_failed_response_is_not_a_json"),
			config.Text("probe.herdr_pane_get_failed_response_is_missing_result"),
		}},
		{"create", func(c terminal.Conn) error {
			_, err := backend.CreateContainer(c, terminal.Target{}, "/project", "task")
			return err
		}, []string{
			invocation, config.Text("launch.herdr_failed", "tab create", "rejected"),
			config.Text("launch.herdr_failed_response_is_not_json", "tab create", invalidJSON),
			config.Text("launch.herdr_failed_response_is_not_a_json_object", "tab create"),
			config.Text("launch.herdr_failed_response_is_missing_result", "tab create"),
		}},
		{"lookup", func(c terminal.Conn) error {
			_, err := backend.ReverseLookup(ctx, c, terminal.Identity{Agent: "codex", Reference: "s1"})
			return err
		}, []string{
			"spawn failed", "rejected", invalidJSON, missingResult, missingResult,
		}},
		{"topology", func(c terminal.Conn) error { _, err := backend.Topology(ctx, c, address); return err }, []string{
			"spawn failed", config.Text("takeover.herdr_pane_list_failed", "rejected"),
			config.Text("takeover.herdr_pane_list_failed", invalidJSON),
			config.Text("takeover.herdr_pane_list_failed", missingResult),
			config.Text("takeover.herdr_pane_list_failed", missingResult),
		}},
	}
	for _, op := range operations {
		for index, fail := range failures {
			t.Run(op.name+"/"+fail.name, func(t *testing.T) {
				conn := terminal.Conn{Run: func(context.Context, string, []string) (probe.Result, error) {
					return probe.Result{Stdout: fail.stdout, Stderr: fail.stderr, Code: fail.code}, fail.cause
				}}
				err := op.run(conn)
				if err == nil || probe.FailureDetail(err) != op.want[index] {
					t.Fatalf("error=%v; want=%s", err, op.want[index])
				}
			})
		}
	}
	for _, cleanup := range []bool{false, true} {
		for _, fail := range failures[:2] {
			name := "close/"
			if cleanup {
				name = "create-cleanup/"
			}
			t.Run(name+fail.name, func(t *testing.T) {
				conn := terminal.Conn{Run: func(_ context.Context, _ string, args []string) (probe.Result, error) {
					if args[1] == "create" {
						return probe.Result{Stdout: "{\"result\":{\"tab\":{\"tab_id\":\"w1:t1\"}}}"}, nil
					}
					return probe.Result{Stderr: fail.stderr, Code: fail.code}, fail.cause
				}}
				detail := "rejected"
				if fail.cause != nil {
					detail = invocation
				}
				want := config.Text("launch.failed_to_close_tab", address.Container, detail)
				var err error
				if cleanup {
					_, err = backend.CreateContainer(conn, terminal.Target{}, "/project", "task")
					want = config.Text("launch.herdr_tab_create_failed_response_is_missing_tab_or", want)
				} else {
					err = backend.CloseContainer(ctx, conn, address)
				}
				testassert.False(t, err == nil || probe.FailureDetail(err) != want, "error=%v; want=%s", err, want)
			})
		}
	}
}

// Preserve the assertions from the blocked review's prerequisite reproduction.
func TestHerdrDefinitionPrepareAndTopologyMessages(t *testing.T) {
	resetLang(t)
	for _, tc := range []struct {
		name, inside, workspace, message string
		binary                           bool
		lookups                          int
	}{
		{"outside-before-path", "", "", "launch.not_currently_in_herdr_the_herdr_launcher_requires_herdr", false, 0},
		{"missing-binary-before-workspace", "1", "", "launch.herdr_is_not_in_path_run_kander_welcome_to", false, 1},
		{"missing-workspace", "1", "", "launch.herdr_workspace_id_is_missing_cannot_create_a_tab", true, 1},
		{"blank-workspace", "1", " \t\n", "launch.herdr_workspace_id_is_missing_cannot_create_a_tab", true, 1},
		{"trimmed-workspace", "1", " w1 \n", "", true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			getenv := envOf(map[string]string{"HERDR_ENV": tc.inside, "HERDR_WORKSPACE_ID": tc.workspace})
			backend, err := DefinitionBackend("herdr", "herdr", getenv)
			testassert.NoErr(t, err)
			testassert.Eq(t, backend.AutoDetect(getenv), (tc.inside == "1"), "auto")
			lookups := 0
			target, err := backend.Prepare(terminal.PrepareRequest{
				Getenv: getenv, Project: "/project",
				LookPath: func(string) (string, error) {
					lookups++
					if !tc.binary {
						return "", errors.New("not found")
					}
					return "/bin/herdr", nil
				},
			})
			testassert.CheckEq(t, lookups, tc.lookups, "PATH lookups=%d; want=%d", lookups, tc.lookups)
			if tc.message != "" {
				want := config.Text(tc.message)
				testassert.False(t, err == nil || probe.FailureDetail(err) != want, "error=%v; want=%s", err, want)
			} else if err != nil || target.Workspace != "w1" {
				t.Fatalf("target=%+v error=%v; want normalized workspace w1", target, err)
			} else {
				r := &recorder{reply: func([]string) probe.Result {
					return probe.Result{Stdout: "{\"result\":{\"tab\":{\"tab_id\":\"w1:t1\"},\"root_pane\":{\"pane_id\":\"w1:p1\"}}}"}
				}}
				testassert.NoErr(t, testassert.ErrOf(backend.CreateContainer(r.conn(), target, "/project", "task")))
				assertCalls(t, r.calls, [][]string{{"tab", "create", "--workspace", "w1", "--cwd", "/project", "--label", "task", "--no-focus"}})
			}
		})
	}
	t.Run("non-object-topology-row", func(t *testing.T) {
		backend := herdrBackendForTest()
		conn := terminal.Conn{Run: func(context.Context, string, []string) (probe.Result, error) {
			return probe.Result{Stdout: "{\"result\":{\"panes\":[42]}}"}, nil
		}}
		_, err := backend.Topology(context.Background(), conn, terminal.Address{Container: "w1:t1"})
		want := config.Text("takeover.herdr_pane_list_response_contains_an_invalid_pane")
		testassert.False(t, err == nil || probe.FailureDetail(err) != want, "error=%v; want=%s", err, want)
	})
	t.Run("topology-row-check-order", func(t *testing.T) {
		backend := herdrBackendForTest()
		for _, tc := range []struct {
			row, message string
		}{
			{"null", "takeover.herdr_pane_list_response_contains_an_invalid_pane"},
			{"[]", "takeover.herdr_pane_list_response_contains_an_invalid_pane"},
			{"{}", "takeover.a_pane_in_the_herdr_pane_list_response_has"},
			{"{\"tab_id\":\"w1:t1\"}", "takeover.a_pane_in_the_herdr_pane_list_response_has"},
			{"{\"tab_id\":\"w1:t1\",\"pane_id\":\"w1:p1\"}", ""},
		} {
			conn := terminal.Conn{Run: func(context.Context, string, []string) (probe.Result, error) {
				return probe.Result{Stdout: "{\"result\":{\"panes\":[" + tc.row + "]}}"}, nil
			}}
			got, err := backend.Topology(context.Background(), conn, terminal.Address{Container: "w1:t1"})
			if tc.message != "" {
				if err == nil || probe.FailureDetail(err) != config.Text(tc.message) {
					t.Fatalf("row=%s error=%v; want=%s", tc.row, err, config.Text(tc.message))
				}
			} else if err != nil || len(got.Panes) != 1 || got.Panes[0] != "w1:p1" {
				t.Fatalf("row=%s topology=%+v error=%v", tc.row, got, err)
			}
		}
	})
}

func writeSessionTestConfig(t *testing.T) {
	t.Helper()
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
}

func writeSessionHeader(t *testing.T, id string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	content := `{"type":"session","version":3,"id":"` + id + `","timestamp":"2026-09-19T00:00:00Z","cwd":"/tmp"}` + "\n"
	testassert.NoErr(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func listConn(stdout string) terminal.Conn {
	return terminal.Conn{Program: "herdr", Run: func(context.Context, string, []string) (probe.Result, error) {
		return probe.Result{Stdout: stdout}, nil
	}}
}

// The embedded herdr definition resolves a reported path-kind session
// identity through the agent's declared session file before matching.
func TestHerdrSessionAwareReverseLookup(t *testing.T) {
	resetLang(t)
	writeSessionTestConfig(t)
	backend := herdrBackendForTest()
	identity := terminal.Identity{Agent: "pi", Reference: "s1"}
	good := writeSessionHeader(t, "s1")
	other := writeSessionHeader(t, "s2")
	missing := filepath.Join(t.TempDir(), "gone.jsonl")
	row := func(tab, pane, agent, session string) string {
		return `{"pane_id":"` + pane + `","tab_id":"` + tab + `","agent":"` + agent + `","agent_session":` + session + `}`
	}
	list := func(rows ...string) string {
		return `{"result":{"panes":[` + joinRows(rows) + `]}}`
	}
	for name, tc := range map[string]struct {
		list    string
		address terminal.Address
		matches int
		err     bool
	}{
		"path resolves to same session": {
			list:    list(row("w9:t9", "w9:p9", "pi", `{"kind":"path","value":"`+jsonPath(good)+`"}`)),
			address: terminal.Address{Container: "w9:t9", Pane: "w9:p9"},
		},
		"id still matches directly": {
			list:    list(row("w1:t1", "w1:p1", "pi", `{"kind":"id","value":"s1"}`)),
			address: terminal.Address{Container: "w1:t1", Pane: "w1:p1"},
		},
		"legacy value without kind": {
			list:    list(row("w1:t1", "w1:p1", "pi", `{"value":"s1"}`)),
			address: terminal.Address{Container: "w1:t1", Pane: "w1:p1"},
		},
		"path to another session is decided": {
			list:    list(row("w1:t1", "w1:p1", "pi", `{"kind":"path","value":"`+jsonPath(other)+`"}`)),
			matches: 0,
		},
		"unresolvable candidate stays incomplete": {
			list: list(row("w1:t1", "w1:p1", "pi", `{"kind":"path","value":"`+jsonPath(missing)+`"}`)),
			err:  true,
		},
		"match plus unresolvable stays incomplete": {
			list: list(
				row("w1:t1", "w1:p1", "pi", `{"kind":"id","value":"s1"}`),
				row("w1:t2", "w1:p2", "pi", `{"kind":"path","value":"`+jsonPath(missing)+`"}`),
			),
			err: true,
		},
		"empty same-agent session stays incomplete": {
			list: list(row("w1:t1", "w1:p1", "pi", `null`)),
			err:  true,
		},
		"ambiguous decided matches": {
			list: list(
				row("w1:t1", "w1:p1", "pi", `{"kind":"id","value":"s1"}`),
				row("w2:t2", "w2:p2", "pi", `{"kind":"path","value":"`+jsonPath(good)+`"}`),
			),
			matches: 2,
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := backend.ReverseLookup(context.Background(), listConn(tc.list), identity)
			if tc.err {
				var incomplete *terminal.IncompleteLookupError
				testassert.True(t, errors.As(err, &incomplete), "err=%v is not an incomplete lookup", err)
				return
			}
			if tc.address.Pane != "" {
				testassert.False(t, err != nil || got != tc.address, "address=%+v err=%v", got, err)
				return
			}
			var matchErr *terminal.MatchError
			testassert.False(t, !errors.As(err, &matchErr) || matchErr.Matches != tc.matches, "err=%v matches=%v", err, tc.matches)
		})
	}
}

func joinRows(rows []string) string {
	out := ""
	for index, row := range rows {
		if index > 0 {
			out += ","
		}
		out += row
	}
	return out
}

// pane_facts carries the reported kind so consumers share the same identity.
func TestHerdrPaneFactsCarriesSessionKind(t *testing.T) {
	resetLang(t)
	r := &recorder{reply: func([]string) probe.Result {
		return probe.Result{Stdout: `{"result":{"pane":{"pane_id":"w1:p1","tab_id":"w1:t1","agent":"pi","agent_status":"idle","agent_session":{"kind":"path","value":"/tmp/s.jsonl"}}}}`}
	}}
	facts, err := herdrBackendForTest().PaneFacts(context.Background(), r.conn(), "w1:p1")
	testassert.NoErr(t, err)
	testassert.False(t, facts.AgentSession != "/tmp/s.jsonl" || facts.AgentSessionKind != "path", "facts=%+v", facts)
}

// jsonPath escapes a native path for embedding in a JSON string literal.
func jsonPath(p string) string {
	return strings.ReplaceAll(p, `\`, `\\`)
}
