package config

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
)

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
			if (err != nil) != tc.bad {
				t.Fatalf("err=%v want bad=%v", err, tc.bad)
			}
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
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"trustedWorkspaces": []any{"/work/tree", "other"},
		"{cwd}":             "prefix-/work/tree-suffix",
		"flag":              true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got=%#v want=%#v", got, want)
	}
	if !TemplateUsesSessionSettings([]string{"--settings", "{session_settings}"}) {
		t.Fatal("TemplateUsesSessionSettings missed placeholder")
	}
	if got := ExpandAgentArgs([]string{"--settings", "{session_settings}"}, AgentArgValues{}); !slices.Equal(got, []string(nil)) {
		t.Fatalf("empty session_settings should drop flag: %q", got)
	}
}
