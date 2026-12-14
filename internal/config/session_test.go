package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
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
			_, err := parseAgentDoc(t, "custom", doc)
			testassert.Eq(t, err != nil, tc.bad, "err=%v", err)
			if tc.bad {
				testassert.ErrContains(t, err, "session.file")
			}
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
	body := testkit.ReadFile(t, filepath.Join(repoRootForHooks(t), "docs", "agent-definitions.md"))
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
	startWithSettings := map[string]any{"start": []string{"--settings", "{session_settings}"}, "resume": []string{}}
	for _, tc := range []struct {
		name string
		args map[string]any // nil defaults to empty start and resume
		val  any
		set  bool
		bad  bool
	}{
		{
			name: "valid nested cwd and literal keys",
			args: startWithSettings,
			val: map[string]any{
				"trustedWorkspaces": []any{"{cwd}"},
				"nested":            map[string]any{"dir": "prefix-{cwd}-suffix", "enabled": true, "count": 2, "nil": nil},
				"{cwd}":             "literal-key-not-checked",
				"{other}":           "{cwd}",
				"lone{key":          "ok",
			},
			set: true,
		},
		{name: "empty object accepted", args: startWithSettings, val: map[string]any{}, set: true},
		{name: "array rejected", val: []any{"{cwd}"}, set: true, bad: true},
		{name: "string rejected", val: "{cwd}", set: true, bad: true},
		{name: "unknown placeholder rejected", val: map[string]any{"dir": "{model}"}, set: true, bad: true},
		{name: "nested unknown placeholder rejected", val: map[string]any{"nested": map[string]any{"items": []any{"{cwd}", "{foo}"}}}, set: true, bad: true},
		{name: "lone open brace rejected", val: map[string]any{"dir": "a{b"}, set: true, bad: true},
		{name: "double braces rejected", val: map[string]any{"dir": "{{cwd}}"}, set: true, bad: true},
		{name: "start placeholder without session_settings rejected", args: startWithSettings, bad: true},
		{name: "resume placeholder without session_settings rejected", args: map[string]any{"start": []string{}, "resume": []string{"--settings", "{session_settings}"}}, bad: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := minimalExternalAgentDoc("helper")
			if tc.args != nil {
				doc["args"] = tc.args
			} else {
				doc["args"] = map[string]any{"start": []string{}, "resume": []string{}}
			}
			doc["models"] = nil
			if tc.set {
				doc["session_settings"] = tc.val
			}
			_, err := parseAgentDoc(t, "helper", doc)
			testassert.Eq(t, err != nil, tc.bad, "err=%v", err)
		})
	}
}

func TestRenderSessionSettingsExpandsCWDAndKeepsLiteralKeys(t *testing.T) {
	raw, err := RenderSessionSettings(map[string]any{
		"trustedWorkspaces": []any{"{cwd}", "other"},
		"{cwd}":             "prefix-{cwd}-suffix",
		"flag":              true,
	}, "/work/tree")
	testassert.NoErr(t, err)
	var got map[string]any
	testassert.NoErr(t, json.Unmarshal(raw, &got))
	testassert.DeepEq(t, got, map[string]any{
		"trustedWorkspaces": []any{"/work/tree", "other"},
		"{cwd}":             "prefix-/work/tree-suffix",
		"flag":              true,
	})
	testassert.True(t, TemplateUsesSessionSettings([]string{"--settings", "{session_settings}"}))
	testassert.Len(t, ExpandAgentArgs([]string{"--settings", "{session_settings}"}, AgentArgValues{}), 0, "empty session_settings should drop flag")
}

func TestRenameCommandValidation(t *testing.T) {
	embedded := readEmbeddedDoc(t, "claude")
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
			_, result := parseAgentDoc(t, "claude", embedded)
			if tc.ok {
				testassert.CheckNoErr(t, result, "rename_command=%#v", tc.value)
			} else {
				testassert.CheckErrContains(t, result, "rename_command", "rename_command=%#v", tc.value)
			}
		})
	}
}

func TestRenameReadyRuleIsOnlyAccepted(t *testing.T) {
	for _, name := range []string{"claude", "codex", "cursor"} {
		def, ok := embeddedByName(name)
		testassert.True(t, ok && def.RenameCommand != "" && def.RenameDelivery != nil, "%s: built-in rename configuration missing", name)
		testassert.CheckNil(t, def.RenameDelivery.Ready, "%s: built-in rename_delivery.ready", name)
	}
	doc := minimalExternalAgentDoc("renamer")
	doc["rename_delivery"] = map[string]any{"ready": map[string]any{"match": "regex:^> $", "timeout_ms": 5000}}
	testassert.NoErr(t, testassert.ErrOf(parseAgentDoc(t, "renamer", doc)), "rename_delivery.ready refused")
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
		_, err := parseAgentDoc(t, "renamer", doc)
		if tc.ok {
			testassert.NoErr(t, err, "remedy %q", tc.remedy)
		} else {
			testassert.ErrContains(t, err, "blocked.remedy", "remedy %q", tc.remedy)
		}
	}
}
