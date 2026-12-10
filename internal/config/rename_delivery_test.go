package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRenameCommandValidation(t *testing.T) {
	data, err := embeddedAgentFS.ReadFile("agents/claude.json")
	if err != nil {
		t.Fatal(err)
	}
	var embedded map[string]any
	if err := json.Unmarshal(data, &embedded); err != nil {
		t.Fatal(err)
	}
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
			if err != nil {
				t.Fatal(err)
			}
			_, result := parseAgentDefinitionFile("claude.json", "claude", b)
			if tc.ok && result != nil || !tc.ok && (result == nil || !strings.Contains(result.Error(), "rename_command")) {
				t.Errorf("rename_command=%#v: %v", tc.value, result)
			}
		})
	}
}

func TestRenameReadyRuleIsOnlyAccepted(t *testing.T) {
	for _, name := range []string{"claude", "codex", "cursor"} {
		def, ok := embeddedByName(name)
		if !ok || def.RenameCommand == "" || def.RenameDelivery == nil {
			t.Fatalf("%s: built-in rename configuration missing", name)
		}
		if def.RenameDelivery.Ready != nil {
			t.Errorf("%s: built-in rename_delivery.ready = %+v", name, *def.RenameDelivery.Ready)
		}
	}
	doc := minimalExternalAgentDoc("renamer")
	doc["rename_delivery"] = map[string]any{"ready": map[string]any{"match": "regex:^> $", "timeout_ms": 5000}}
	data, _ := json.Marshal(doc)
	if _, err := parseAgentDefinitionFile("renamer.json", "renamer", data); err != nil {
		t.Fatalf("rename_delivery.ready refused: %v", err)
	}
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
		if tc.ok != (err == nil) || err != nil && !strings.Contains(err.Error(), "blocked.remedy") {
			t.Fatalf("remedy %q: err=%v", tc.remedy, err)
		}
	}
}
