package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

func TestDefaultConfigJSONMatchesPinnedSnapshot(t *testing.T) {
	cfg := DefaultConfig()
	got, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("testdata/default-config.json")
	if err != nil {
		t.Fatal(err)
	}
	var pinned Config
	if err := json.Unmarshal(raw, &pinned); err != nil {
		t.Fatal(err)
	}
	pinned.Launcher = DefaultLauncher()
	expected, err := json.MarshalIndent(&pinned, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(expected) {
		t.Fatalf("default config JSON drifted\ngot:\n%s\nwant:\n%s", got, expected)
	}
}

func TestMinimalCursorFixtureJSONRoundTrip(t *testing.T) {
	raw := minimalPayload(nil)
	cfg, err := Validate(raw)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	// Captured from minimalPayload(nil), then updated for two review roles.
	want, err := os.ReadFile("testdata/minimal-cursor-config.json")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != strings.TrimSuffix(string(want), "\n") {
		t.Fatalf("fixture JSON differs from the pinned output\ngot:\n%s\nwant:\n%s", data, want)
	}
	again, err := ValidateJSON(data)
	if err != nil {
		t.Fatal(err)
	}
	second, err := json.MarshalIndent(again, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(second) {
		t.Fatalf("fixture JSON is not stable\n%s\n%s", data, second)
	}
}

func TestEmbeddedDefinitionsLoadWithoutLookPath(t *testing.T) {
	t.Setenv("PATH", filepath.Join(t.TempDir(), "empty-path"))
	if AgentExecutableName("cursor") != "cursor-agent" {
		t.Fatal(AgentExecutableName("cursor"))
	}
	d := AgentFor("codex")
	if d.Session.Mode != "hook:codex-rollout" || d.PromptDelivery.Mode != "argv" {
		t.Fatalf("%+v", d)
	}
	data, err := json.MarshalIndent(DefaultConfig(), "", "  ")
	if err != nil || !strings.Contains(string(data), `"kanban_agent"`) {
		t.Fatalf("%s %v", data, err)
	}
}

func TestEmbeddedUnknownSessionHookNamesAgentAndHook(t *testing.T) {
	raw, err := embeddedAgentFS.ReadFile("agents/codex.json")
	if err != nil {
		t.Fatal(err)
	}
	raw = []byte(strings.Replace(string(raw), "hook:codex-rollout", "hook:missing-hook", 1))
	_, err = parseAgentDefinitionFile("codex.json", "codex", raw)
	if err == nil || !strings.Contains(err.Error(), "codex") || !strings.Contains(err.Error(), "missing-hook") {
		t.Fatalf("error must name the agent and unknown hook: %v", err)
	}
}

func TestPromptDeliveryValidation(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		pd   map[string]any
		bad  bool
	}{
		{"argv", map[string]any{"mode": "argv"}, false},
		{"argv-ready", map[string]any{"mode": "argv", "ready": map[string]any{"match": "x", "timeout_ms": 1}}, true},
		{"pane", map[string]any{"mode": "pane", "ready": map[string]any{"match": "READY", "timeout_ms": 1000}}, false},
		{"pane-regex", map[string]any{"mode": "pane", "ready": map[string]any{"match": "regex:READY", "timeout_ms": 1000}, "blocked": []any{map[string]any{"match": "regex:TRUST", "reason": "trust"}}}, false},
		{"pane-bad-regex", map[string]any{"mode": "pane", "ready": map[string]any{"match": "regex:[", "timeout_ms": 1000}}, true},
		{"pane-timeout", map[string]any{"mode": "pane", "ready": map[string]any{"match": "READY", "timeout_ms": 0}}, true},
		{"pane-reason", map[string]any{"mode": "pane", "ready": map[string]any{"match": "READY", "timeout_ms": 1}, "blocked": []any{map[string]any{"match": "X", "reason": "bad\nline"}}}, true},
		{"bad-mode", map[string]any{"mode": "stdin"}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			doc := map[string]any{
				"schema_version":  2,
				"name":            "helper",
				"path":            exe,
				"args":            map[string]any{"start": []string{}, "resume": []string{}},
				"session":         map[string]any{"mode": "generated"},
				"prompt_delivery": test.pd,
			}
			data, _ := json.Marshal(doc)
			_, err := parseAgentDefinitionFile("helper.json", "helper", data)
			if (err != nil) != test.bad {
				t.Fatalf("err=%v", err)
			}
			if err != nil && !strings.Contains(err.Error(), "helper") {
				t.Fatalf("error missing agent name: %v", err)
			}
		})
	}
}

func TestExpandAgentArgsKeepsEmptySessionEquals(t *testing.T) {
	got := ExpandAgentArgs([]string{"--resume", "{session=}"}, AgentArgValues{})
	if !reflect.DeepEqual(got, []string{"--resume", ""}) {
		t.Fatalf("%q", got)
	}
	dropped := RewriteKeepSession([]string{"--resume", "{session=}"}, true)
	got = ExpandAgentArgs(dropped, AgentArgValues{})
	if !reflect.DeepEqual(got, []string{}) {
		t.Fatalf("%q", got)
	}
}

func TestEmbeddedUnknownSchemaRejected(t *testing.T) {
	_, _, err := loadEmbeddedAgentsFrom(fstest.MapFS{
		"index.json": {Data: []byte(`["demo"]`)},
		"demo.json": {Data: []byte(`{
  "schema_version": 99,
  "name": "demo",
  "path": "demo",
  "process_name": "demo",
  "args": {"start": [], "resume": []},
  "session": {"mode": "generated"},
  "display_name": "Demo"
}`)},
	})
	if err == nil || !strings.Contains(err.Error(), "demo.json") || !strings.Contains(err.Error(), "schema_version") {
		t.Fatalf("err=%v", err)
	}
}

func TestEmbeddedInvalidStructureNamesFileAndField(t *testing.T) {
	data, err := embeddedAgentFS.ReadFile("agents/codex.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		field string
		value any
		want  string
	}{
		{"path", "", "path"},
		{"process_name", "bad\nname", "process_name"},
		{"args", map[string]any{"resume": []string{}}, "args.start"},
		{"session", map[string]any{"mode": "unknown"}, "session.mode"},
		{"prompt_delivery", map[string]any{"mode": "pane"}, "prompt_delivery.ready"},
		{"rules", map[string]any{"project": "AGENTS.md", "integration": "shell"}, "rules.integration"},
		{"rules", map[string]any{"project": "AGENTS.md", "project_fallback": "AGENTS.md"}, "rules.project_fallback"},
		{"rules", map[string]any{"project_fallback": "AGENTS.md"}, "rules.project_fallback"},
	} {
		t.Run(test.field, func(t *testing.T) {
			var definition map[string]any
			if err := json.Unmarshal(data, &definition); err != nil {
				t.Fatal(err)
			}
			definition[test.field] = test.value
			invalid, err := json.Marshal(definition)
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = loadEmbeddedAgentsFrom(fstest.MapFS{
				"index.json": {Data: []byte(`["codex"]`)},
				"codex.json": {Data: invalid},
			})
			if err == nil || !strings.Contains(err.Error(), "codex.json") || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("missing file or field: %v", err)
			}
		})
	}
}

func TestAgentSupportsEffortUsesDefinition(t *testing.T) {
	if AgentSupportsEffort("cursor") {
		t.Fatal("cursor should hide effort")
	}
	if !AgentSupportsEffort("claude") {
		t.Fatal("claude should show effort")
	}
	if !ReviewModelSupportsEffort(nil, "claude") || ReviewModelSupportsEffort(nil, "cursor") {
		t.Fatal("embedded review effort keys")
	}
}
