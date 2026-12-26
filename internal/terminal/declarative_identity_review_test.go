package terminal

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/terminal/terminaltest"
	"github.com/dualface/kander/v2/internal/testassert"
)

// agentPaneFacts reads the herdr style pane get response: agent identity,
// status, session reference and owning tab, with the requested pane ID checked.
const agentPaneFacts = `{
	"steps": [{
		"store": "pane",
		"argv": ["pane", "get", "{pane}"],
		"fields": {
			"id": "json_field:result.pane.pane_id",
			"agent": "json_field:result.pane.agent",
			"status": "json_field:result.pane.agent_status",
			"session": "json_field:result.pane.agent_session.value",
			"tab": "json_field:result.pane.tab_id"
		},
		"expect": "field:step.pane.id={pane}",
		"messages": {"invalid": "pane get returned another pane than {pane}"}
	}],
	"result": {"agent": "{step.pane.agent}", "agent_status": "{step.pane.status}", "agent_session": "{step.pane.session}", "container": "{step.pane.tab}"}
}`

// paneListRows scan the herdr style pane list JSON array: every element is
// validated, an agent that is neither a string nor absent invalidates the
// response, and identity decides the match.
const paneListRows = `{
	"from": "list",
	"split": "json_array:result.panes",
	"fields": {
		"tab": "json_field:tab_id",
		"pane": "json_field:pane_id",
		"agent": "json_field:agent",
		"session": "json_field:agent_session.value",
		"bad_agent": "regex:\"agent\":([^\"n])"
	},
	"expect": [["!field_missing:row.tab", "!field_missing:row.pane", "field_missing:row.bad_agent"]],
	"match": "MATCH",
	"result": {"container": "{row.tab}", "pane": "{row.pane}"},
	"messages": {"missing": "pane list has no panes", "invalid": "pane list contains an invalid pane"}
}`

func identityBackend(t *testing.T) *DeclarativeBackend {
	t.Helper()
	return declarativeOp(t, OpPaneFacts, agentPaneFacts, func(root map[string]any) {
		object(root, "capabilities")["agent_identity"] = true
		object(root, "errors")["gone"] = []any{"stdout_json:error.code=pane_not_found", "stderr_json:error.code=pane_not_found"}
		ops := object(root, "ops")
		topology := mustJSON(t, `{"steps": [{"store": "list", "argv": ["pane", "list"]}], "rows": `+
			replaceMatch(paneListRows, `"field:row.tab={container}"`)+`, "result": {"container": "{container}"}}`)
		// Topology rows only collect pane IDs.
		delete(object(topology, "rows", "result"), "container")
		ops["topology"] = topology
		ops["reverse_lookup"] = mustJSON(t, `{"steps": [{"store": "list", "argv": ["pane", "list"]}], "rows": `+
			replaceMatch(paneListRows, `[["field:row.agent={agent}", "field:row.session={reference}"]]`)+`}`)
	})
}

func replaceMatch(rows, match string) string {
	return strings.Replace(rows, `"MATCH"`, match, 1)
}

func mustJSON(t *testing.T, text string) any {
	t.Helper()
	var decoded any
	if err := jsonUnmarshal(text, &decoded); err != nil {
		t.Fatalf("%v: %s", err, text)
	}
	return decoded
}

func TestDeclarativeAgentIdentityFacts(t *testing.T) {
	resetLanguage(t)
	backend := identityBackend(t)
	testassert.True(t, backend.Capabilities().AgentIdentity, "agent_identity capability not exposed")
	fake := terminaltest.New(t, reply(`{"result":{"pane":{"pane_id":"w1:p1","tab_id":"w1:t1","agent":"codex","agent_status":"idle","agent_session":{"value":"session-1"}}}}`, "pane", "get", "w1:p1"),
		terminaltest.Reply{Args: []string{"pane", "get", "w1:p9"}, Code: 1, Stderr: `{"error":{"code":"pane_not_found","message":"gone"}}`},
		reply(`{"result":{"pane":{"pane_id":"w1:p2"}}}`, "pane", "get", "w1:p3"),
	)
	facts, err := backend.PaneFacts(context.Background(), fakeConn(fake), "w1:p1")
	want := PaneFacts{Agent: "codex", AgentStatus: "idle", AgentSession: "session-1", Container: "w1:t1"}
	testassert.False(t, err != nil || facts != want, "facts=%+v err=%v", facts, err)
	if facts, err := backend.PaneFacts(context.Background(), fakeConn(fake), "w1:p9"); err != nil || !facts.Gone {
		t.Fatalf("stderr json gone: facts=%+v err=%v", facts, err)
	}
	if _, err := backend.PaneFacts(context.Background(), fakeConn(fake), "w1:p3"); err == nil || err.Error() != "pane get returned another pane than w1:p3" {
		t.Fatalf("pane id mismatch: %v", err)
	}
}

func TestDeclarativeJSONArrayRows(t *testing.T) {
	resetLanguage(t)
	backend := identityBackend(t)
	list := `{"result":{"panes":[` +
		`{"pane_id":"w1:p1","tab_id":"w1:t1","agent":"codex","agent_session":{"value":"s1"}},` +
		`{"pane_id":"w1:p2","tab_id":"w1:t2","agent":"claude","agent_session":{"value":"s2"}},` +
		`{"pane_id":"w1:p3","tab_id":"w1:t1","agent_session":null}]}}`
	fake := terminaltest.New(t, reply(list, "pane", "list"))
	topology, err := backend.Topology(context.Background(), fakeConn(fake), Address{Container: "w1:t1"})
	testassert.False(t, err != nil || !reflect.DeepEqual(topology, Topology{Container: "w1:t1", Panes: []string{"w1:p1", "w1:p3"}}), "topology=%+v err=%v", topology, err)
	found, err := backend.ReverseLookup(context.Background(), fakeConn(fake), Identity{Agent: "claude", Reference: "s2"})
	testassert.False(t, err != nil || found != (Address{Container: "w1:t2", Pane: "w1:p2"}), "lookup=%+v err=%v", found, err)
	var matchErr *MatchError
	if _, err := backend.ReverseLookup(context.Background(), fakeConn(fake), Identity{Agent: "claude", Reference: "other"}); !errors.As(err, &matchErr) || matchErr.Matches != 0 {
		t.Fatalf("no match: %v", err)
	}

	fake.SetReplies(t, reply(`{"result":{"panes":[{"pane_id":"w1:p1","tab_id":"w1:t1","agent":5}]}}`, "pane", "list"))
	if _, err := backend.ReverseLookup(context.Background(), fakeConn(fake), Identity{Agent: "codex", Reference: "s1"}); err == nil || err.Error() != "pane list contains an invalid pane" {
		t.Fatalf("non-string agent: %v", err)
	}
	fake.SetReplies(t, reply(`{"result":{}}`, "pane", "list"))
	if _, err := backend.Topology(context.Background(), fakeConn(fake), Address{Container: "w1:t1"}); err == nil || err.Error() != "pane list has no panes" {
		t.Fatalf("missing array: %v", err)
	}
}

// herdrStyleBackend declares herdr-like pane facts, error codes, native
// marker waiting and a prefixed address.
func herdrStyleBackend(t *testing.T) *DeclarativeBackend {
	t.Helper()
	return declarativeOp(t, OpPaneFacts, `{
		"steps": [{
			"store": "pane",
			"argv": ["pane", "get", "{pane}"],
			"output": {"source": "stdout", "parse": "json_field:result"},
			"fields": {"id": "json_field:pane.pane_id", "agent": "json_field:pane.agent"},
			"expect": "field:step.pane.id={pane}",
			"messages": {"not_json": "not json: {detail}", "not_object": "not an object", "missing_result": "no result", "invalid": "wrong pane"}
		}],
		"result": {"agent": "{step.pane.agent}"}
	}`, func(root map[string]any) {
		root["address"] = []any{
			map[string]any{"name": "container", "pattern": `[^:\s]+:[^:\s]+`},
			map[string]any{"name": "pane", "pattern": `[^:\s]+:[^:\s]+`},
		}
		object(root, "errors")["gone"] = []any{"stderr_json:error.code=pane_not_found", "stdout_json:error.code=pane_not_found"}
		object(root, "ops")["wait_output"] = mustJSON(t, `{"steps": [{"argv": ["pane", "wait-output", "{pane}", "--match", "{marker_literal}", "--regex", "{marker_regex}", "--source", "recent", "--timeout", "{timeout_ms}"]}]}`)
	})
}

func TestDeclarativeErrorCodePrecedence(t *testing.T) {
	resetLanguage(t)
	backend := herdrStyleBackend(t)
	for name, tc := range map[string]struct {
		stdout, stderr string
		gone           bool
		detail         string
	}{
		"stderr code":                  {stderr: `{"error":{"code":"pane_not_found"}}`, gone: true, detail: `{"error":{"code":"pane_not_found"}}`},
		"stdout code keeps exit":       {stdout: `{"error":{"code":"pane_not_found"}}`, gone: true, detail: "exit 1"},
		"stderr code decides":          {stdout: `{"error":{"code":"pane_not_found"}}`, stderr: `{"error":{"code":"permission_denied"}}`},
		"empty stderr code falls back": {stdout: `{"error":{"code":"pane_not_found"}}`, stderr: `{"error":{"code":""}}`, gone: true, detail: `{"error":{"code":""}}`},
	} {
		t.Run(name, func(t *testing.T) {
			conn := Conn{Run: func(context.Context, string, []string) (probe.Result, error) {
				return probe.Result{Code: 1, Stdout: tc.stdout, Stderr: tc.stderr}, nil
			}}
			facts, err := backend.PaneFacts(context.Background(), conn, "w1:p1")
			testassert.False(t, facts.Gone != tc.gone || facts.GoneDetail != tc.detail || (err == nil) != tc.gone, "facts=%+v err=%v", facts, err)
		})
	}
}

func TestDeclarativeGoneWhenDetail(t *testing.T) {
	resetLanguage(t)
	for name, tc := range map[string]struct {
		message string
		detail  string
	}{
		"neutral default":  {"", "the terminal reported the target as gone"},
		"declared message": {`, "messages": {"gone": "pane {pane} closed"}`, "pane p1 closed"},
	} {
		t.Run(name, func(t *testing.T) {
			backend := declarativeOp(t, OpPaneFacts, `{
				"steps": [{"store": "facts", "argv": ["facts", "{pane}"], "fields": {"state": "json_field:state"}, "gone_when": "field:step.facts.state=closed"`+tc.message+`}],
				"result": {"command": "{step.facts.state}"}
			}`, nil)
			conn := Conn{Run: func(context.Context, string, []string) (probe.Result, error) {
				return probe.Result{Stdout: `{"state":"closed"}`}, nil
			}}
			facts, err := backend.PaneFacts(context.Background(), conn, "p1")
			testassert.False(t, err != nil || !facts.Gone || facts.GoneDetail != tc.detail, "facts=%+v err=%v", facts, err)
		})
	}
}

func TestDeclarativeJSONOutputKinds(t *testing.T) {
	resetLanguage(t)
	backend := herdrStyleBackend(t)
	for output, want := range map[string]struct {
		kind    ErrorKind
		message string
	}{
		"not-json":          {KindNotJSON, "not json: invalid character 'o' in literal null (expecting 'u')"},
		"[]":                {KindNotObject, "not an object"},
		"{}":                {KindMissingResult, "no result"},
		`{"result":"text"}`: {KindInvalidResponse, "wrong pane"},
		`{"result":{"pane":{"pane_id":"w1:p2"}}}`: {KindInvalidResponse, "wrong pane"},
	} {
		conn := Conn{Run: func(context.Context, string, []string) (probe.Result, error) {
			return probe.Result{Stdout: output}, nil
		}}
		_, err := backend.PaneFacts(context.Background(), conn, "w1:p1")
		commandErr, ok := AsCommandError(err)
		testassert.False(t, !ok || commandErr.Kind != want.kind || commandErr.Error() != want.message, "output %q: err=%v kind=%v", output, err, commandErr)
	}
	conn := Conn{Run: func(context.Context, string, []string) (probe.Result, error) {
		return probe.Result{Stdout: `{"result":{"pane":{"pane_id":"w1:p1","agent":"codex"}}}`}, nil
	}}
	if facts, err := backend.PaneFacts(context.Background(), conn, "w1:p1"); err != nil || facts.Agent != "codex" {
		t.Fatalf("sub-document output: facts=%+v err=%v", facts, err)
	}
}

func TestDeclarativeNativeMarkerFlags(t *testing.T) {
	resetLanguage(t)
	backend := herdrStyleBackend(t)
	for marker, want := range map[string][]string{
		"READY":             {"pane", "wait-output", "w1:p1", "--match", "READY", "--source", "recent", "--timeout", "15000"},
		`regex:READY\s+NOW`: {"pane", "wait-output", "w1:p1", "--regex", `READY\s+NOW`, "--source", "recent", "--timeout", "15000"},
	} {
		var got []string
		if err := backend.WaitOutput(context.Background(), recordingConn(&got), "w1:p1", marker, 15000); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("marker %q: argv=%q err=%v", marker, got, err)
		}
	}
}

func TestDeclarativeFocusAddressAcceptsPlainSegments(t *testing.T) {
	resetLanguage(t)
	backend := herdrStyleBackend(t)
	for window, want := range map[string]Address{
		"faketerm:w1:t2:w1:p3": {Container: "w1:t2", Pane: "w1:p3"},
		"faketerm:t2:p3":       {Container: "t2", Pane: "p3"},
	} {
		if got, ok := backend.ParseFocusAddress(strings.Split(window, ":")); !ok || got != want {
			t.Fatalf("focus %s: %+v ok=%v", window, got, ok)
		}
	}
	for _, window := range []string{"faketerm:w1:t2:p3", "other:t2:p3"} {
		testassert.False(t, testassert.OkOf(backend.ParseFocusAddress(strings.Split(window, ":"))), "focus %s accepted", window)
	}
	testassert.False(t, testassert.OkOf(backend.ParseAddress("faketerm:t2:p3")), "WINDOW parsing stays strict")
}

// Preconditions keep a declared order and per-variable diagnostics: a
// before_binary variable is checked before the binary lookup, trim ignores
// surrounding whitespace, and skip_auto keeps a variable out of auto.
func TestDeclarativePrepareEnvOrderMessagesAndTrim(t *testing.T) {
	resetLanguage(t)
	backend := declarativeOp(t, OpReadOutput, `{"steps": [{"store": "out", "argv": ["read"]}], "result": {"text": "{step.out.text}"}}`, func(root map[string]any) {
		requires := object(root, "launchers", "faketerm", "requires")
		requires["env"] = []any{
			map[string]any{"name": "FAKE_ENV", "value": "1", "before_binary": true, "message": "not inside fake"},
			map[string]any{"name": "FAKE_WORKSPACE", "trim": true, "skip_auto": true, "message": "workspace {name} missing"},
		}
		object(root, "ops", "create_container")["steps"] = []any{map[string]any{
			"store": "new", "argv": []any{"new", "{env.FAKE_WORKSPACE}"},
			"output": map[string]any{"source": "stdout", "parse": "json_field:result.id"},
			"fields": map[string]any{"container": "regex:^([^/]+)/", "pane": "regex:/(.+)$"},
		}}
	})
	env := map[string]string{}
	getenv := func(name string) string { return env[name] }
	lookups := 0
	request := PrepareRequest{Getenv: getenv, LookPath: func(string) (string, error) {
		lookups++
		return "", errors.New("missing")
	}}
	if _, err := backend.Prepare(request); err == nil || err.Error() != "not inside fake" || lookups != 0 {
		t.Fatalf("before_binary: err=%v lookups=%d", err, lookups)
	}
	env["FAKE_ENV"] = "1"
	if _, err := backend.Prepare(request); err == nil || err.Error() != "faketerm is not on PATH; launcher faketerm cannot start" {
		t.Fatalf("binary after before_binary env: %v", err)
	}
	fake := terminaltest.New(t, reply(`{"result":{"id":"w1/p1"}}`, "new"))
	request.LookPath = func(string) (string, error) { return fake.Program, nil }
	env["FAKE_WORKSPACE"] = "  \t"
	if _, err := backend.Prepare(request); err == nil || err.Error() != "workspace FAKE_WORKSPACE missing" {
		t.Fatalf("trimmed emptiness: %v", err)
	}
	testassert.True(t, backend.AutoDetect(getenv), "skip_auto variable must not block auto detection")
	env["FAKE_WORKSPACE"] = " w1 "
	withEnv, err := NewDeclarativeBackend(backend.def, "faketerm", getenv)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(withEnv.Prepare(request)))
	testassert.NoErr(t, testassert.ErrOf(withEnv.CreateContainer(fakeConn(fake), Target{}, "/w", "l")))
	if calls := fake.Calls(t); len(calls) != 1 || calls[0][1] != "w1" {
		t.Fatalf("trimmed placeholder: %q", calls)
	}
}

// Focus steps use the full step machinery: fail steps, messages, prev_ok,
// on_error degradation and the focus step diagnostic.
func TestDeclarativeFocusStepsUseStepMachinery(t *testing.T) {
	resetLanguage(t)
	focusWith := func(t *testing.T, steps string) *DeclarativeBackend {
		t.Helper()
		return declarativeOp(t, OpFocus, `{"steps": `+steps+`}`, nil)
	}
	facts := []terminaltest.Reply{reply(`{"command":"codex","dead":"0","mode":"0"}`, "facts"), reply("s1", "meta")}
	address := Address{Container: "w1", Pane: "p1"}
	cases := []struct {
		name    string
		steps   string
		replies []terminaltest.Reply
		want    FocusResult
		calls   int
	}{
		{"fail step", `[{"when": "field:container=w1", "fail": "cannot focus {container}"}]`, nil,
			FocusResult{ID: "focus.switch_failed", Args: []any{"cannot focus w1"}}, 2},
		{"default diagnostic", `[{"argv": ["tab", "{container}"]}]`, []terminaltest.Reply{{Args: []string{"tab"}, Code: 1, Stdout: "rejected"}},
			FocusResult{ID: "focus.switch_failed", Args: []any{"tab: rejected"}}, 3},
		{"default diagnostic exit status", `[{"argv": ["tab", "{container}"]}]`, []terminaltest.Reply{{Args: []string{"tab"}, Code: 7}},
			FocusResult{ID: "focus.switch_failed", Args: []any{"tab: exit 7"}}, 3},
		{"declared message", `[{"argv": ["tab", "{container}"], "messages": {"exit": "tab {container} failed: {detail}"}}]`, []terminaltest.Reply{{Args: []string{"tab"}, Code: 2}},
			FocusResult{ID: "focus.switch_failed", Args: []any{"tab w1 failed: exit 2"}}, 3},
		{"degraded by on_error", `[{"argv": ["tab", "{container}"]}, {"argv": ["pane", "{pane}"], "on_error": "continue"}, {"when": "prev_failed", "argv": ["fallback"]}]`,
			[]terminaltest.Reply{{Args: []string{"pane"}, Code: 1, Stderr: "no pane focus"}},
			FocusResult{Success: true, ID: "focus.tab_only", Args: []any{"pane: no pane focus"}}, 5},
		{"prev_ok", `[{"argv": ["tab", "{container}"]}, {"when": "prev_ok", "argv": ["pane", "{pane}"]}]`, nil,
			FocusResult{Success: true, ID: "focus.success"}, 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withEnv := focusWith(t, tc.steps)
			fake := terminaltest.New(t, append(append([]terminaltest.Reply{}, tc.replies...), facts...)...)
			got := withEnv.Focus(context.Background(), fakeConn(fake), address)
			testassert.False(t, got.Success != tc.want.Success || got.ID != tc.want.ID || len(got.Args) != len(tc.want.Args) || (len(got.Args) > 0 && got.Args[0] != tc.want.Args[0]), "focus=%+v want %+v", got, tc.want)
			if calls := fake.Calls(t); len(calls) != tc.calls {
				t.Fatalf("calls=%q", calls)
			}
		})
	}
}

func TestDeclarativeRowChecksAndLazyProcessName(t *testing.T) {
	resetLanguage(t)
	backend := declarativeOp(t, OpReverseLookup, `{
		"steps": [{"store": "list", "argv": ["list"]}],
		"rows": {
			"from": "list",
			"fields": {"object": "regex:^(\\{)", "pane": "regex:\"pane\":\"([^\"]+)\""},
			"checks": [
				{"when": "!field_missing:row.object", "message": "row is not an object"},
				{"when": "!field_missing:row.pane", "message": "row has no pane"}
			],
			"match": "field:row.pane={reference}",
			"result": {"container": "{row.pane}", "pane": "{row.pane}"}
		}
	}`, nil)
	identity := Identity{Reference: "p1", ProcessName: func() (string, error) { return "", errors.New("agent definition missing") }}
	for stdout, want := range map[string]string{"[1]\n": "row is not an object", `{"id":1}` + "\n": "row has no pane"} {
		fake := terminaltest.New(t, reply(stdout, "list"))
		if _, err := backend.ReverseLookup(context.Background(), fakeConn(fake), identity); err == nil || err.Error() != want {
			t.Fatalf("stdout %q: %v", stdout, err)
		}
	}
	fake := terminaltest.New(t, reply(`{"pane":"p1"}`+"\n", "list"))
	if found, err := backend.ReverseLookup(context.Background(), fakeConn(fake), identity); err != nil || found.Pane != "p1" {
		t.Fatalf("unreferenced process name must not load: %+v %v", found, err)
	}

	// A process name used only by a row message is still resolved.
	messaged := declarativeOp(t, OpReverseLookup, `{
		"steps": [{"store": "list", "argv": ["list"]}],
		"rows": {
			"from": "list",
			"fields": {"pane": "regex:\"pane\":\"([^\"]+)\""},
			"match": "field:row.pane={reference}",
			"result": {"container": "{row.pane}", "pane": "{row.pane}"},
			"messages": {"none": {"or": ["no {process_name} pane"]}}
		}
	}`, nil)
	named := Identity{Reference: "p9", ProcessName: func() (string, error) { return "codex", nil }}
	if _, err := messaged.ReverseLookup(context.Background(), fakeConn(fake), named); err == nil || err.Error() != "no codex pane" {
		t.Fatalf("message process name: %v", err)
	}
}

func TestDeclarativeRejectedValueFollowsOnError(t *testing.T) {
	resetLanguage(t)
	backend := declarativeOp(t, OpDeliverText, `{"steps": [{"argv": ["type", "{text}"], "on_error": "continue"}, {"argv": ["key", "{pane}"]}]}`, nil)
	fake := terminaltest.New(t)
	testassert.NoErr(t, backend.DeliverText(context.Background(), fakeConn(fake), "p1", "two\nlines"))
	if calls := fake.Calls(t); len(calls) != 1 || strings.Join(calls[0], " ") != "key p1" {
		t.Fatalf("calls=%q", calls)
	}
}

func TestScopedJSONFieldValidation(t *testing.T) {
	fields := map[string]string{
		"local":  `json_regex:address:^"(t[0-9a-z]+)"$`,
		"app":    `json_regex:status.app:^(null|"(?:[^"\\]|\\.)*")$`,
		"status": `json_regex:status:^(null|\{.*\})$`,
	}
	for _, tc := range []struct {
		name, text, local, app, status string
	}{
		{"nested-name", `{"address":"remote/t8","labels":{"address":"t8","status":42},"status":{"app":"claude"}}`, "", `"claude"`, `{"app":"claude"}`},
		{"formatted", "{\n\"address\": \"t8\", \"status\": {\"app\": \"a\\\"b\"}}", "t8", `"a\"b"`, `{"app":"a\"b"}`},
		{"missing", `{"address":"t8"}`, "t8", "null", "null"},
		{"null", `{"address":"t8","status":null}`, "t8", "null", "null"},
		{"wrong-type", `{"address":8,"status":{"app":42}}`, "", "", `{"app":42}`},
		{"invalid-parent", `{"address":"t8","status":[]}`, "t8", "", ""},
		{"invalid-root", `[]`, "", "", ""},
		{"invalid-json", `{"address":"t8"} trailing`, "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := parseFields(fields, process.SourceStdout, tc.text)
			testassert.False(t, got["local"] != tc.local || got["app"] != tc.app || got["status"] != tc.status, "fields=%q; want local=%q app=%q status=%q", got, tc.local, tc.app, tc.status)
		})
	}
}

func TestScopedJSONFieldEscapedPath(t *testing.T) {
	fields := map[string]string{
		"session": `json_regex:labels.kander\.session:^(null|"(?:[^"\\]|\\.)*")$`,
		"nested":  `json_regex:kander.session:^(null|".*")$`,
	}
	for _, tc := range []struct {
		name, text, session, nested string
	}{
		{"flat-key", `{"labels":{"kander.session":"s1"}}`, `"s1"`, "null"},
		{"old-label", `{"labels":{"kander-session":"s1"}}`, "null", "null"},
		{"nested-object", `{"kander":{"session":"s2"},"labels":{}}`, "null", `"s2"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := parseFields(fields, process.SourceStdout, tc.text)
			testassert.False(t, got["session"] != tc.session || got["nested"] != tc.nested, "fields=%q; want session=%q nested=%q", got, tc.session, tc.nested)
		})
	}
}

func TestDeclarativeRowsEscapedPath(t *testing.T) {
	resetLanguage(t)
	op := strings.NewReplacer(
		`json_array:agents`, `json_array:a\\.b.agents`,
		`json_field:agent_session.value`, `json_field:agent_session.v\\.x`,
	).Replace(agentListOp)
	backend := declarativeOp(t, OpAgentList, op, withAgentIdentity)
	fake := terminaltest.New(t, reply(`{"result":{"a.b":{"agents":[{"pane_id":"w1:p1","agent":"claude","agent_session":{"v.x":"s1"}}]}}}`, "agent", "list"))
	panes, err := backend.AgentList(t.Context(), fakeConn(fake))
	testassert.False(t, err != nil || len(panes) != 1 || panes[0].Pane != "w1:p1" || panes[0].AgentSession != "s1", "panes=%+v err=%v", panes, err)
	missing := terminaltest.New(t, reply(`{"result":{"a":{"b":{"agents":[]}}}}`, "agent", "list"))
	testassert.Err(t, testassert.ErrOf(backend.AgentList(t.Context(), fakeConn(missing))), "rows path a.b matched the nested objects instead of the key a.b")
}

func TestScopedJSONFieldDefinitionValidation(t *testing.T) {
	for _, tc := range []struct {
		parse string
		valid bool
	}{
		{`json_regex:labels.kander\.session:^(null|".*")$`, true},
		{`json_regex:labels.kander\x:(x)`, false},
		{`json_regex:labels.kander\:(x)`, false},
		{`json_regex:address:^"(t[0-9a-z]+)"$`, true},
		{`json_regex::(x)`, false},
		{`json_regex:a..b:(x)`, false},
		{`json_regex:address`, false},
		{`json_regex:address:[`, false},
		{`json_regex:address:.*`, false},
		{`json_regex:address:(a)(b)`, false},
	} {
		t.Run(tc.parse, func(t *testing.T) {
			definition := mutateFixture(t, func(root map[string]any) {
				firstStep(root, "topology")["fields"].(map[string]any)["count"] = tc.parse
			})
			_, err := DecodeDefinition("faketerm.json", definition)
			testassert.Eq(t, (err == nil), tc.valid, "valid=%v err=%v", tc.valid, err)
		})
	}
}
