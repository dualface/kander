package terminal

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/terminal/terminaltest"
	"github.com/dualface/kander/v2/internal/testassert"
)

func writeTestConfig(t *testing.T) {
	t.Helper()
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
}

// writeSessionJSONL writes a pi-style session file: the first line is a
// session header and later lines are arbitrary records.
func writeSessionJSONL(t *testing.T, id string, firstLine string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if firstLine == "" {
		firstLine = `{"type":"session","version":3,"id":"` + id + `","timestamp":"2026-09-19T00:00:00Z","cwd":"/tmp"}`
	}
	content := firstLine + "\n{\"type\":\"message\",\"id\":\"m1\"}\n"
	testassert.NoErr(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func TestMatchAgentSessionDirectKinds(t *testing.T) {
	resetLanguage(t)
	writeTestConfig(t)
	ctx := context.Background()
	for name, tc := range map[string]struct {
		agent, kind, value, reference string
		want                          SessionMatch
	}{
		"id match":          {"pi", "id", "s1", "s1", SessionMatches},
		"legacy no kind":    {"pi", "", "s1", "s1", SessionMatches},
		"id differ":         {"pi", "id", "s1", "s2", SessionDiffers},
		"non-uuid id match": {"pi", "id", "chat-42", "chat-42", SessionMatches},
		"empty value":       {"pi", "id", "", "s1", SessionUncertain},
		"empty both":        {"pi", "", "", "s1", SessionUncertain},
		"unknown kind":      {"pi", "url", "x", "s1", SessionUncertain},
		"kind alone":        {"pi", "path", "", "s1", SessionUncertain},
	} {
		t.Run(name, func(t *testing.T) {
			got, _ := MatchAgentSession(ctx, tc.agent, tc.kind, tc.value, tc.reference)
			testassert.Eq(t, got, tc.want, "verdict=%v want=%v", got, tc.want)
		})
	}
}

func TestMatchAgentSessionPathResolution(t *testing.T) {
	resetLanguage(t)
	writeTestConfig(t)
	ctx := context.Background()
	good := writeSessionJSONL(t, "s1", "")
	for name, tc := range map[string]struct {
		agent, value, reference string
		want                    SessionMatch
	}{
		"path match":           {"pi", good, "s1", SessionMatches},
		"path differ":          {"pi", good, "s2", SessionDiffers},
		"missing file":         {"pi", filepath.Join(t.TempDir(), "none.jsonl"), "s1", SessionUncertain},
		"directory not file":   {"pi", t.TempDir(), "s1", SessionUncertain},
		"relative path":        {"pi", "relative/session.jsonl", "s1", SessionUncertain},
		"agent without format": {"codex", good, "s1", SessionUncertain},
		"unknown agent":        {"not-an-agent", good, "s1", SessionUncertain},
	} {
		t.Run(name, func(t *testing.T) {
			got, detail := MatchAgentSession(ctx, tc.agent, "path", tc.value, tc.reference)
			testassert.Eq(t, got, tc.want, "verdict=%v detail=%s want=%v", got, detail, tc.want)
			testassert.False(t, got == SessionUncertain && detail == "", "uncertain verdict must carry a diagnosable detail")
		})
	}
}

func TestMatchAgentSessionHeaderValidation(t *testing.T) {
	resetLanguage(t)
	writeTestConfig(t)
	ctx := context.Background()
	longHeader := `{"type":"session","version":3,"id":"` + strings.Repeat("x", 9000) + `"}`
	for name, tc := range map[string]struct {
		firstLine string
		want      SessionMatch
	}{
		"header exceeds bound": {firstLine: longHeader, want: SessionUncertain},
		"header not json":      {firstLine: "not json", want: SessionUncertain},
		"header wrong type":    {firstLine: `{"type":"message","id":"s1"}`, want: SessionUncertain},
		"header missing id":    {firstLine: `{"type":"session","version":3}`, want: SessionUncertain},
		"header id not string": {firstLine: `{"type":"session","id":42}`, want: SessionUncertain},
		"header array":         {firstLine: `[1,2]`, want: SessionUncertain},
		"header empty line":    {firstLine: ` `, want: SessionUncertain},
	} {
		t.Run(name, func(t *testing.T) {
			path := writeSessionJSONL(t, "s1", tc.firstLine)
			got, detail := MatchAgentSession(ctx, "pi", "path", path, "s1")
			testassert.False(t, got != tc.want || (tc.want == SessionUncertain && detail == ""), "verdict=%v detail=%s want=%v", got, detail, tc.want)
		})
	}
	// A single header line without a trailing newline is a complete header.
	path := filepath.Join(t.TempDir(), "nonl.jsonl")
	testassert.NoErr(t, os.WriteFile(path, []byte(`{"type":"session","id":"s1"}`), 0o600))
	if got, _ := MatchAgentSession(ctx, "pi", "path", path, "s1"); got != SessionMatches {
		t.Fatalf("verdict=%v", got)
	}
}

func TestMatchAgentSessionCancelled(t *testing.T) {
	resetLanguage(t)
	writeTestConfig(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	path := writeSessionJSONL(t, "s1", "")
	if got, detail := MatchAgentSession(ctx, "pi", "path", path, "s1"); got != SessionUncertain || detail == "" {
		t.Fatalf("verdict=%v detail=%s", got, detail)
	}
}

// sessionLookupDef mirrors the session-aware reverse_lookup rows of the
// embedded herdr definition, with a template-fake list step.
const sessionLookupDef = `{
	"steps": [{"store": "list", "argv": ["pane", "list"], "output": {"source": "stdout", "parse": "json_field:result"}}],
	"rows": {
		"from": "list",
		"split": "json_array:panes",
		"fields": {
			"tab": "json_field:tab_id",
			"pane": "json_field:pane_id",
			"agent": "json_field:agent",
			"kind": "json_field:agent_session.kind",
			"reference": "json_field:agent_session.value",
			"bad_agent": "regex:\"agent\":([^\"n])",
			"bad_session": "regex:\"agent_session\":([^{n])",
			"bad_kind": "regex:\"kind\":([^\"n])",
			"bad_reference": "regex:\"value\":([^\"n])",
			"valid_tab": "regex:\"tab_id\":\"([^:\\s\"\\\\]+:[^:\\s\"\\\\]+)\"",
			"valid_pane": "regex:\"pane_id\":\"([^:\\s\"\\\\]+:[^:\\s\"\\\\]+)\""
		},
		"expect": [["!field_missing:row.valid_tab", "!field_missing:row.valid_pane", "field_missing:row.bad_agent", "field_missing:row.bad_session", "field_missing:row.bad_kind", "field_missing:row.bad_reference"]],
		"match": [["field:row.agent={agent}"]],
		"session": {"kind": "kind", "value": "reference"},
		"result": {"container": "{row.tab}", "pane": "{row.pane}"},
		"messages": {"missing": "pane list has no panes", "invalid": "pane list contains an invalid pane", "incomplete": "lookup could not decide: {detail}"}
	}
}`

func sessionLookupBackend(t *testing.T) *DeclarativeBackend {
	t.Helper()
	return declarativeOp(t, OpReverseLookup, sessionLookupDef, nil)
}

func paneRow(tab, pane, agent, session string) string {
	return `{"pane_id":"` + pane + `","tab_id":"` + tab + `","agent":"` + agent + `","agent_session":` + session + `}`
}

func TestSessionRowLookupOutcomes(t *testing.T) {
	resetLanguage(t)
	writeTestConfig(t)
	backend := sessionLookupBackend(t)
	identity := Identity{Agent: "pi", Reference: "s1"}
	good := writeSessionJSONL(t, "s1", "")
	other := writeSessionJSONL(t, "s2", "")
	missing := filepath.Join(t.TempDir(), "gone.jsonl")
	for name, tc := range map[string]struct {
		list    string
		address Address
		matches int
		err     bool
	}{
		"id match": {
			list:    `{"result":{"panes":[` + paneRow("w1:t1", "w1:p1", "pi", `{"kind":"id","value":"s1"}`) + `]}}`,
			address: Address{Container: "w1:t1", Pane: "w1:p1"},
		},
		"path match": {
			list:    `{"result":{"panes":[` + paneRow("w1:t2", "w1:p2", "pi", `{"kind":"path","value":"`+jsonPath(good)+`"}`) + `]}}`,
			address: Address{Container: "w1:t2", Pane: "w1:p2"},
		},
		"cross-workspace path match": {
			list:    `{"result":{"panes":[` + paneRow("w9:t9", "w9:p9", "pi", `{"kind":"path","value":"`+jsonPath(good)+`"}`) + `]}}`,
			address: Address{Container: "w9:t9", Pane: "w9:p9"},
		},
		"decided zero match": {
			list: `{"result":{"panes":[` + paneRow("w1:t1", "w1:p1", "pi", `{"kind":"id","value":"s2"}`) + `,` +
				paneRow("w1:t2", "w1:p2", "pi", `{"kind":"path","value":"`+jsonPath(other)+`"}`) + `]}}`,
			matches: 0,
		},
		"decided ambiguous": {
			list: `{"result":{"panes":[` + paneRow("w1:t1", "w1:p1", "pi", `{"kind":"id","value":"s1"}`) + `,` +
				paneRow("w1:t2", "w1:p2", "pi", `{"kind":"path","value":"`+jsonPath(good)+`"}`) + `]}}`,
			matches: 2,
		},
		"unrelated agent never blocks": {
			list: `{"result":{"panes":[` + paneRow("w1:t1", "w1:p1", "claude", `{"kind":"path","value":"`+jsonPath(missing)+`"}`) + `,` +
				paneRow("w1:t2", "w1:p2", "pi", `{"kind":"id","value":"s1"}`) + `]}}`,
			address: Address{Container: "w1:t2", Pane: "w1:p2"},
		},
		"null session is undecidable": {
			list: `{"result":{"panes":[` + paneRow("w1:t1", "w1:p1", "pi", `null`) + `]}}`,
			err:  true,
		},
		"match plus undecidable is incomplete": {
			list: `{"result":{"panes":[` + paneRow("w1:t1", "w1:p1", "pi", `{"kind":"id","value":"s1"}`) + `,` +
				paneRow("w1:t2", "w1:p2", "pi", `{"kind":"path","value":"`+jsonPath(missing)+`"}`) + `]}}`,
			err: true,
		},
		"undecidable path is incomplete": {
			list: `{"result":{"panes":[` + paneRow("w1:t1", "w1:p1", "pi", `{"kind":"path","value":"`+jsonPath(missing)+`"}`) + `]}}`,
			err:  true,
		},
		"unknown kind is incomplete": {
			list: `{"result":{"panes":[` + paneRow("w1:t1", "w1:p1", "pi", `{"kind":"url","value":"https://x"}`) + `]}}`,
			err:  true,
		},
		"other agent path never resolves": {
			list:    `{"result":{"panes":[` + paneRow("w1:t1", "w1:p1", "codex", `{"kind":"path","value":"`+jsonPath(good)+`"}`) + `]}}`,
			matches: 0,
		},
	} {
		t.Run(name, func(t *testing.T) {
			fake := terminaltest.New(t, reply(tc.list, "pane", "list"))
			got, err := backend.ReverseLookup(context.Background(), fakeConn(fake), identity)
			if tc.err {
				var incomplete *IncompleteLookupError
				testassert.True(t, errors.As(err, &incomplete), "err=%v is not an incomplete lookup", err)
				testassert.False(t, incomplete.Candidates == 0 || err.Error() == "", "incomplete=%+v", incomplete)
				return
			}
			if tc.address.Pane != "" {
				testassert.False(t, err != nil || got != tc.address, "address=%+v err=%v", got, err)
				return
			}
			var matchErr *MatchError
			testassert.False(t, !errors.As(err, &matchErr) || matchErr.Matches != tc.matches, "err=%v matches=%v", err, tc.matches)
		})
	}
}

// jsonPath escapes a native path for embedding in a JSON string literal.
func jsonPath(p string) string {
	return strings.ReplaceAll(p, `\`, `\\`)
}

func withBaseEnvironment(t *testing.T, extra ...string) {
	t.Helper()
	process.SetBaseEnvironment(append(os.Environ(), extra...))
	t.Cleanup(func() { process.SetBaseEnvironment(nil) })
}

// Every runner gives its command the base environment of the worker.
func TestRunnersUseTheBaseEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the command is a POSIX shell")
	}
	withBaseEnvironment(t, "ANDROID_HOME=/x", "KANDER_BASE_DROP=gone")
	script := []string{"-c", `printf '%s|%s' "$ANDROID_HOME" "$KANDER_BASE_DROP"`}
	ctx := context.Background()
	runs := map[string]func() (string, error){
		"ProbeRunner": func() (string, error) { r, err := ProbeRunner(ctx, "/bin/sh", script); return r.Stdout, err },
		"ProbeInputRunner": func() (string, error) {
			r, err := ProbeInputRunner(ctx, "/bin/sh", script, "")
			return r.Stdout, err
		},
		"SpawnRunner":   func() (string, error) { r, err := SpawnRunner(ctx, "/bin/sh", script); return r.Stdout, err },
		"VersionOutput": func() (string, error) { return VersionOutput("/bin/sh", script) },
	}
	for name, run := range runs {
		if out, err := run(); err != nil || out != "/x|gone" {
			t.Errorf("%s: %q, %v", name, out, err)
		}
	}
	r, err := ProbeEnvRunner(ctx, "/bin/sh", script, []string{"KANDER_BASE_DROP"})
	testassert.CheckFalse(t, err != nil || r.Stdout != "/x|", "ProbeEnvRunner: %q, %v", r.Stdout, err)
}

// The {env.NAME} placeholders of a loaded definition read the base environment.
func TestLoadedDefinitionPlaceholdersReadTheBaseEnvironment(t *testing.T) {
	resetLanguage(t)
	backend := declarativeOp(t, OpReadOutput, `{"steps": [{"store": "out", "argv": ["read"]}], "result": {"text": "{step.out.text}"}}`, func(root map[string]any) {
		object(root, "ops", "create_container")["steps"] = []any{map[string]any{
			"store": "new", "argv": []any{"new", "{env.KANDER_BASE_WORKSPACE}"},
			"output": map[string]any{"source": "stdout", "parse": "json_field:result.id"},
			"fields": map[string]any{"container": "regex:^([^/]+)/", "pane": "regex:/(.+)$"},
		}}
	})
	fake := terminaltest.New(t, reply(`{"result":{"id":"w1/p1"}}`, "new"))
	withBaseEnvironment(t, "KANDER_BASE_WORKSPACE=from-base")
	loaded, err := newLoadedDefinition("test", "faketerm.json", backend.def)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(loaded.backends[0].CreateContainer(fakeConn(fake), Target{}, "/w", "l")))
	if calls := fake.Calls(t); len(calls) != 1 || calls[0][1] != "from-base" {
		t.Fatalf("calls %q", calls)
	}
}

const agentListOp = `{
	"steps":[{"argv":["agent","list"],"store":"list","output":{"source":"stdout","parse":"json_field:result"}}],
	"rows":{"from":"list","split":"json_array:agents",
		"fields":{"pane":"json_field:pane_id","agent":"json_field:agent","status":"json_field:agent_status",
			"kind":"json_field:agent_session.kind","reference":"json_field:agent_session.value"},
		"expect":[["!field_missing:row.pane"]],
		"match":[["!field_missing:row.pane"]],
		"result":{"pane":"{row.pane}","agent":"{row.agent}","agent_status":"{row.status}",
			"agent_session":"{row.reference}","agent_session_kind":"{row.kind}"}}}`

func withAgentIdentity(root map[string]any) {
	object(root, "capabilities")["agent_identity"] = true
}

func TestDeclarativeAgentList(t *testing.T) {
	resetLanguage(t)
	backend := declarativeOp(t, OpAgentList, agentListOp, withAgentIdentity)
	for _, tc := range []struct {
		name, output string
		want         []AgentPane
		ok           bool
	}{
		{"rows", `{"result":{"agents":[
			{"pane_id":"w1:p1","agent":"claude","agent_status":"working","agent_session":{"kind":"id","value":"s1"}},
			{"pane_id":"w1:p2","agent":"codex","agent_status":"blocked"}]}}`,
			[]AgentPane{
				{Pane: "w1:p1", Agent: "claude", AgentStatus: "working", AgentSession: "s1", AgentSessionKind: "id"},
				{Pane: "w1:p2", Agent: "codex", AgentStatus: "blocked"},
			}, true},
		{"empty", `{"result":{"agents":[]}}`, []AgentPane{}, true},
		{"missing-array", `{"result":{}}`, nil, false},
		{"row-without-pane", `{"result":{"agents":[{"agent":"claude"}]}}`, nil, false},
		{"duplicate-pane", `{"result":{"agents":[{"pane_id":"w1:p1"},{"pane_id":"w1:p1"}]}}`, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := terminaltest.New(t, reply(tc.output, "agent", "list"))
			panes, err := backend.AgentList(t.Context(), fakeConn(fake))
			testassert.Eq(t, (err == nil), tc.ok, "panes=%+v err=%v", panes, err)
			if !tc.ok {
				return
			}
			testassert.Eq(t, len(panes), len(tc.want), "panes=%+v", panes)
			for index := range panes {
				if panes[index] != tc.want[index] {
					t.Fatalf("pane %d=%+v; want %+v", index, panes[index], tc.want[index])
				}
			}
		})
	}
	testassert.ErrIs(t, testassert.ErrOf(fixtureBackend(t, noEnv).AgentList(t.Context(), Conn{})), ErrUnsupported, "undeclared agent_list")
}

func TestValidateAgentList(t *testing.T) {
	for _, tc := range []struct {
		name   string
		body   string
		change func(root map[string]any)
		want   string
	}{
		{"needs-agent-identity", agentListOp, nil, "agent_identity is false"},
		{"needs-rows", `{"steps":[{"argv":["agent","list"],"store":"list"}]}`, withAgentIdentity, "require rows"},
		{"no-operation-result", strings.Replace(agentListOp, `"steps":`, `"result":{"pane":"x"},"steps":`, 1), withAgentIdentity, "is not a result field"},
		{"no-session-identity", strings.Replace(agentListOp, `"match":`, `"session":{"kind":"kind","value":"reference"},"match":`, 1), withAgentIdentity, "only reverse_lookup declares a session"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := mutateFixture(t, func(root map[string]any) {
				var decoded any
				testassert.NoErr(t, jsonUnmarshal(tc.body, &decoded))
				object(root, "ops")[OpAgentList] = decoded
				if tc.change != nil {
					tc.change(root)
				}
			})
			if _, err := DecodeDefinition("faketerm.json", data); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v; want %q", err, tc.want)
			}
		})
	}
}

func TestDeclarativeProcessFacts(t *testing.T) {
	backend := declarativeOp(t, OpProcessFacts, `{
		"steps":[{"argv":["process","{pane}"],"store":"job",
		"output":{"source":"stdout","parse":"json_field:result"},
		"fields":{"pane":"json_field:pane_id","processes":"json_field:foreground_processes"}}],
		"result":{"pane":"{step.job.pane}","processes":"{step.job.processes}"}}`, nil)
	for _, tc := range []struct {
		name, output string
		ok           bool
	}{
		{"valid", `{"result":{"pane_id":"p1","foreground_processes":[{"pid":42,"name":"codex","argv":[]}]}}`, true},
		{"empty", `{"result":{"pane_id":"p1","foreground_processes":[]}}`, true},
		{"wrong-pane", `{"result":{"pane_id":"p2","foreground_processes":[{"pid":42,"name":"codex"}]}}`, false},
		{"duplicate-pid", `{"result":{"pane_id":"p1","foreground_processes":[{"pid":42,"name":"codex"},{"pid":42,"name":"codex"}]}}`, false},
		{"invalid-pid", `{"result":{"pane_id":"p1","foreground_processes":[{"pid":0,"name":"codex"}]}}`, false},
		{"missing-processes", `{"result":{"pane_id":"p1"}}`, false},
		{"invalid-array", `{"result":{"pane_id":"p1","foreground_processes":"invalid"}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := terminaltest.New(t, reply(tc.output, "process", "p1"))
			facts, err := backend.ProcessFacts(t.Context(), fakeConn(fake), "p1")
			testassert.Eq(t, (err == nil), tc.ok, "facts=%+v err=%v", facts, err)
			testassert.False(t, tc.name == "valid" && (len(facts) != 1 || facts[0].PID != 42 || facts[0].Name != "codex"), "facts=%+v", facts)
		})
	}
	testassert.ErrIs(t, testassert.ErrOf(fixtureBackend(t, noEnv).ProcessFacts(t.Context(), Conn{}, "p1")), ErrUnsupported, "old definition")
}

func TestPaneFactsMatchAgent(t *testing.T) {
	resetLanguage(t)
	writeTestConfig(t)
	reported := func(app string) PaneFacts { return PaneFacts{ProgramStatus: true, AgentApp: app} }
	for name, tc := range map[string]struct {
		facts PaneFacts
		agent string
		want  AgentMatch
	}{
		"agent name match":         {PaneFacts{Agent: "claude"}, "claude", AgentMatches},
		"agent name differs":       {PaneFacts{Agent: "codex"}, "claude", AgentDiffers},
		"no agent":                 {PaneFacts{}, "claude", AgentDiffers},
		"declared app":             {reported("claude-code"), "claude", AgentMatches},
		"other app":                {reported("codex"), "claude", AgentDiffers},
		"agent that never reports": {reported("cursor"), "cursor", AgentDiffers},
		"not reported yet":         {reported(""), "claude", AgentUndecided},
		"unknown agent":            {reported("claude-code"), "missing-agent", AgentUndecided},
		"unknown agent unreported": {reported(""), "missing-agent", AgentUndecided},
		"agent without reports":    {reported(""), "cursor", AgentUnreported},
		"agy declared app":         {reported("antigravity"), "agy", AgentMatches},
		"agy other app":            {reported("claude-code"), "agy", AgentDiffers},
		"agy not reported yet":     {reported(""), "agy", AgentUndecided},
	} {
		t.Run(name, func(t *testing.T) {
			testassert.Eq(t, tc.facts.MatchAgent(tc.agent), tc.want, "MatchAgent")
		})
	}
}

// A custom agent declares its own app and is matched by it, not by name.
func TestPaneFactsMatchAgentCustomDeclaration(t *testing.T) {
	resetLanguage(t)
	writeTestConfig(t)
	dir := t.TempDir()
	defJSON := `{"schema_version":2,"name":"claude-work","path":"claude","args":{"start":["--session-id","{session}"],"resume":["--resume","{session}"]},"session":{"mode":"generated"},"program_status":{"reports":true,"app":"claude-work-app"}}`
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "claude-work.json"), []byte(defJSON), 0o600))
	prev := config.AgentDefinitionDirs
	config.AgentDefinitionDirs = func() []config.AgentDefinitionDir {
		return []config.AgentDefinitionDir{{Source: config.AgentSourceGlobal, Path: dir}}
	}
	config.ReloadAgentDefinitions()
	t.Cleanup(func() {
		config.AgentDefinitionDirs = prev
		config.ReloadAgentDefinitions()
	})
	facts := PaneFacts{ProgramStatus: true, AgentApp: "claude-work-app"}
	testassert.False(t, facts.MatchAgent("claude-work") != AgentMatches || facts.MatchAgent("claude") != AgentDiffers, "custom declaration not honored")
}

func TestLabelName(t *testing.T) {
	shape := regexp.MustCompile(`^[a-z0-9-]{1,23}-[0-9a-f]{8}$`)
	for label, prefix := range map[string]string{
		"kb-Add herdr-core launcher backed by hc status": "kb-add-herdr-core-launc",
		"kb-修复 启动":              "kb",
		"中文":                    "kander",
		"chat-20261103-142500":  "chat-20261103-142500",
		"--Lead__and  spaces--": "lead-and-spaces",
	} {
		name := LabelName(label)
		testassert.False(t, !shape.MatchString(name) || len(name) > 32 || name[:len(name)-9] != prefix, "LabelName(%q)=%q, want prefix %q", label, name, prefix)
	}
}

// hanging outlasts every deadline of these tests, so a command ends early only
// when SpawnRunner kills it.
var hanging = terminaltest.Reply{Sleep: 10 * time.Second}

func TestSpawnRunnerExpiredDeadlineDoesNotStart(t *testing.T) {
	fake := terminaltest.New(t, hanging)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()

	started := time.Now()
	_, err := SpawnRunner(ctx, fake.Program, []string{"run"})
	if elapsed := time.Since(started); elapsed >= time.Second {
		t.Errorf("returned after %v, want under 1s", elapsed)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want context.DeadlineExceeded", err)
	}
	if calls := fake.Calls(t); len(calls) != 0 {
		t.Errorf("the program was started: %v", calls)
	}
}

// A remaining time shorter than the process start once made the kill timer fire
// before cmd.Process existed and crashed the whole process.
func TestSpawnRunnerDeadlineShorterThanStart(t *testing.T) {
	fake := terminaltest.New(t, hanging)
	for _, remaining := range []time.Duration{100 * time.Microsecond, 300 * time.Microsecond, 600 * time.Microsecond, time.Millisecond} {
		t.Run(remaining.String(), func(t *testing.T) {
			for range 100 {
				ctx, cancel := context.WithTimeout(context.Background(), remaining)
				res, err := SpawnRunner(ctx, fake.Program, []string{"run"})
				cancel()
				expired := errors.Is(err, context.DeadlineExceeded)
				killed := err == nil && res.Code != 0
				testassert.False(t, !expired && !killed, "code = %d, err = %v, want an expired or killed command", res.Code, err)
			}
		})
	}
}

func TestSpawnRunnerKillsAtDeadline(t *testing.T) {
	fake := terminaltest.New(t, hanging)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	started := time.Now()
	res, err := SpawnRunner(ctx, fake.Program, []string{"run"})
	if elapsed := time.Since(started); elapsed >= 5*time.Second {
		t.Errorf("returned after %v, want under 5s", elapsed)
	}
	testassert.CheckFalse(t, err != nil || res.Code == 0, "code = %d, err = %v, want a non-zero code without error", res.Code, err)
}

func TestSpawnRunnerWithoutDeadlineRunsToCompletion(t *testing.T) {
	fake := terminaltest.New(t, terminaltest.Reply{Sleep: 100 * time.Millisecond, Stdout: "out", Stderr: "err", Code: 7})
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, ctx := range map[string]context.Context{"background": context.Background(), "canceled": canceled} {
		t.Run(name, func(t *testing.T) {
			res, err := SpawnRunner(ctx, fake.Program, []string{"run"})
			testassert.CheckFalse(t, err != nil || res.Code != 7 || res.Stdout != "out" || res.Stderr != "err", "result = %+v, err = %v", res, err)
		})
	}
}

func TestPowerShellQuote(t *testing.T) {
	for value, want := range map[string]string{
		"":              "''",
		`C:\a b\中文`:     `'C:\a b\中文'`,
		"O'Brien":       "'O''Brien'",
		"a\u2018b":      "'a\u2018\u2018b'",
		"a\u2019; b":    "'a\u2019\u2019; b'",
		"a\u201ab":      "'a\u201a\u201ab'",
		"a\u201bb":      "'a\u201b\u201bb'",
		"\u2019'\u2019": "'\u2019\u2019''\u2019\u2019'",
	} {
		testassert.CheckEq(t, PowerShellQuote(value), want, "PowerShellQuote(%q)", value)
	}
}
