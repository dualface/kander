package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestEmbeddedPiDeclaresSessionFile(t *testing.T) {
	agent, ok := embeddedByName("pi")
	testassert.True(t, ok, "pi definition missing")
	file := agent.Session.File
	testassert.NotNil(t, file, "pi must declare session.file")
	testassert.False(t, file.Format != "jsonl_header" || file.IDField != "id" || file.TypeField != "type" || file.TypeValue != "session", "file=%+v", file)
}

func TestSessionFileValidation(t *testing.T) {
	for name, tc := range map[string]struct {
		file any
		bad  bool
	}{
		"valid minimal":    {file: map[string]any{"format": "jsonl_header", "id_field": "id"}},
		"valid full":       {file: map[string]any{"format": "jsonl_header", "id_field": "id", "type_field": "type", "type_value": "session", "max_bytes": 4096}},
		"unknown format":   {file: map[string]any{"format": "yaml", "id_field": "id"}, bad: true},
		"empty id_field":   {file: map[string]any{"format": "jsonl_header", "id_field": ""}, bad: true},
		"type unpaired":    {file: map[string]any{"format": "jsonl_header", "id_field": "id", "type_field": "type"}, bad: true},
		"value unpaired":   {file: map[string]any{"format": "jsonl_header", "id_field": "id", "type_value": "session"}, bad: true},
		"max_bytes over":   {file: map[string]any{"format": "jsonl_header", "id_field": "id", "max_bytes": MaxSessionFileMaxBytes + 1}, bad: true},
		"max_bytes minus":  {file: map[string]any{"format": "jsonl_header", "id_field": "id", "max_bytes": -1}, bad: true},
		"max_bytes zero":   {file: map[string]any{"format": "jsonl_header", "id_field": "id", "max_bytes": 0}},
		"no file is valid": {file: nil},
	} {
		t.Run(name, func(t *testing.T) {
			doc := minimalExternalAgentDoc("custom")
			session := map[string]any{"mode": "generated"}
			if tc.file != nil {
				session["file"] = tc.file
			}
			doc["session"] = session
			data, _ := json.Marshal(doc)
			_, err := parseAgentDefinitionFile("custom.json", "custom", data)
			testassert.Eq(t, (err != nil), tc.bad, "err=%v bad=%v", err, tc.bad)
			testassert.False(t, tc.bad && err != nil && !strings.Contains(err.Error(), "session.file"), "error must name session.file: %v", err)
		})
	}
}

func TestSessionFileClonesIndependently(t *testing.T) {
	src := AgentSessionDefinition{Mode: "generated", File: &SessionFile{Format: "jsonl_header", IDField: "id"}}
	out := cloneSessionValue(src)
	testassert.NotEq(t, out.File, src.File, "file declaration must be cloned")
	out.File.IDField = "other"
	testassert.Eq(t, src.File.IDField, "id", "clone aliases the source")
}

func TestRegisteredSessionHooksDocumented(t *testing.T) {
	root := repoRootForHooks(t)
	doc, err := os.ReadFile(filepath.Join(root, "docs", "agent-definitions.md"))
	testassert.NoErr(t, err)
	body := string(doc)
	_, catalog, found := strings.Cut(body, "## Hook Catalog\n")
	testassert.True(t, found, "docs/agent-definitions.md is missing the hook catalog heading")
	catalog, _, _ = strings.Cut(catalog, "\n## ")
	for _, hook := range RegisteredSessionHooks() {
		testassert.Contains(t, catalog, "| `"+hook.Name+"` |", "docs/agent-definitions.md does not list hook %q", hook.Name)
	}
}

func repoRootForHooks(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	testassert.NoErr(t, err)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		testassert.NotEq(t, parent, dir, "go.mod not found")
		dir = parent
	}
}

func TestSessionSettingsValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		args map[string]any
		val  any
		set  bool
		bad  bool
	}{
		{
			name: "valid nested cwd and literal keys",
			args: map[string]any{"start": []string{"--settings", "{session_settings}"}, "resume": []string{}},
			val: map[string]any{
				"trustedWorkspaces": []any{"{cwd}"},
				"nested":            map[string]any{"dir": "prefix-{cwd}-suffix", "enabled": true, "count": 2, "nil": nil},
				"{cwd}":             "literal-key-not-checked",
				"{other}":           "{cwd}",
				"lone{key":          "ok",
			},
			set: true,
		},
		{
			name: "empty object accepted",
			args: map[string]any{"start": []string{"--settings", "{session_settings}"}, "resume": []string{}},
			val:  map[string]any{},
			set:  true,
		},
		{
			name: "array rejected",
			args: map[string]any{"start": []string{}, "resume": []string{}},
			val:  []any{"{cwd}"},
			set:  true,
			bad:  true,
		},
		{
			name: "string rejected",
			args: map[string]any{"start": []string{}, "resume": []string{}},
			val:  "{cwd}",
			set:  true,
			bad:  true,
		},
		{
			name: "unknown placeholder rejected",
			args: map[string]any{"start": []string{}, "resume": []string{}},
			val:  map[string]any{"dir": "{model}"},
			set:  true,
			bad:  true,
		},
		{
			name: "nested unknown placeholder rejected",
			args: map[string]any{"start": []string{}, "resume": []string{}},
			val:  map[string]any{"nested": map[string]any{"items": []any{"{cwd}", "{foo}"}}},
			set:  true,
			bad:  true,
		},
		{
			name: "lone open brace rejected",
			args: map[string]any{"start": []string{}, "resume": []string{}},
			val:  map[string]any{"dir": "a{b"},
			set:  true,
			bad:  true,
		},
		{
			name: "double braces rejected",
			args: map[string]any{"start": []string{}, "resume": []string{}},
			val:  map[string]any{"dir": "{{cwd}}"},
			set:  true,
			bad:  true,
		},
		{
			name: "start placeholder without session_settings rejected",
			args: map[string]any{"start": []string{"--settings", "{session_settings}"}, "resume": []string{}},
			bad:  true,
		},
		{
			name: "resume placeholder without session_settings rejected",
			args: map[string]any{"start": []string{}, "resume": []string{"--settings", "{session_settings}"}},
			bad:  true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := minimalExternalAgentDoc("helper")
			doc["args"] = tc.args
			doc["models"] = nil
			if tc.set {
				doc["session_settings"] = tc.val
			}
			data, _ := json.Marshal(doc)
			_, err := parseAgentDefinitionFile("helper.json", "helper", data)
			testassert.Eq(t, (err != nil), tc.bad, "err=%v want bad=%v", err, tc.bad)
		})
	}
}

func TestRenderSessionSettingsExpandsCWDAndKeepsLiteralKeys(t *testing.T) {
	settings := map[string]any{
		"trustedWorkspaces": []any{"{cwd}", "other"},
		"{cwd}":             "prefix-{cwd}-suffix",
		"flag":              true,
	}
	raw, err := RenderSessionSettings(settings, "/work/tree")
	testassert.NoErr(t, err)
	var got map[string]any
	testassert.NoErr(t, json.Unmarshal(raw, &got))
	want := map[string]any{
		"trustedWorkspaces": []any{"/work/tree", "other"},
		"{cwd}":             "prefix-/work/tree-suffix",
		"flag":              true,
	}
	testassert.DeepEq(t, got, want, "got=%#v want=%#v", got, want)
	testassert.True(t, TemplateUsesSessionSettings([]string{"--settings", "{session_settings}"}), "TemplateUsesSessionSettings missed placeholder")
	if got := ExpandAgentArgs([]string{"--settings", "{session_settings}"}, AgentArgValues{}); !slices.Equal(got, []string(nil)) {
		t.Fatalf("empty session_settings should drop flag: %q", got)
	}
}

func TestRenameCommandValidation(t *testing.T) {
	data, err := embeddedAgentFS.ReadFile("agents/claude.json")
	testassert.NoErr(t, err)
	var embedded map[string]any
	testassert.NoErr(t, json.Unmarshal(data, &embedded))
	for _, tc := range []struct {
		name  string
		value any
		ok    bool
	}{
		{"empty", "", true},
		{"template", "/rename {name}", true},
		{"missing-placeholder", "/rename title", false},
		{"newline", "/rename {name}\n/other", false},
		{"control", "/rename {name}\t", false},
		{"format", "/rename {name}\u202e", false},
		{"line-separator", "/rename {name}\u2028", false},
		{"not-string", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			embedded["rename_command"] = tc.value
			b, err := json.Marshal(embedded)
			testassert.NoErr(t, err)
			_, result := parseAgentDefinitionFile("claude.json", "claude", b)
			testassert.CheckFalse(t, tc.ok && result != nil || !tc.ok && (result == nil || !strings.Contains(result.Error(), "rename_command")), "rename_command=%#v: %v", tc.value, result)
		})
	}
}

func TestRenameReadyRuleIsOnlyAccepted(t *testing.T) {
	for _, name := range []string{"claude", "codex", "cursor"} {
		def, ok := embeddedByName(name)
		testassert.False(t, !ok || def.RenameCommand == "" || def.RenameDelivery == nil, "%s: built-in rename configuration missing", name)
		if def.RenameDelivery.Ready != nil {
			t.Errorf("%s: built-in rename_delivery.ready = %+v", name, *def.RenameDelivery.Ready)
		}
	}
	doc := minimalExternalAgentDoc("renamer")
	doc["rename_delivery"] = map[string]any{"ready": map[string]any{"match": "regex:^> $", "timeout_ms": 5000}}
	data, _ := json.Marshal(doc)
	testassert.NoErr(t, testassert.ErrOf(parseAgentDefinitionFile("renamer.json", "renamer", data)), "rename_delivery.ready refused")
}

func TestRenameBlockedRemedyValidation(t *testing.T) {
	for _, tc := range []struct {
		remedy string
		ok     bool
	}{{"", true}, {"Run it once with the variable set.", true}, {"  ", false}, {"first\nsecond", false}} {
		blocked := map[string]any{"match": "DIALOG", "reason": "a dialog"}
		if tc.remedy != "" {
			blocked["remedy"] = tc.remedy
		}
		doc := minimalExternalAgentDoc("renamer")
		doc["rename_delivery"] = map[string]any{"blocked": []any{blocked}}
		data, _ := json.Marshal(doc)
		_, err := parseAgentDefinitionFile("renamer.json", "renamer", data)
		testassert.False(t, tc.ok != (err == nil) || err != nil && !strings.Contains(err.Error(), "blocked.remedy"), "remedy %q: err=%v", tc.remedy, err)
	}
}
