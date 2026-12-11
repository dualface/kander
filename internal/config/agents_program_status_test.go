package config

import (
	"encoding/json"
	"strings"
	"testing"
)

// Every built-in agent declares OSC 7501; only agents whose report was
// observed in herdr-core declare that they send it.
func TestEmbeddedAgentsDeclareProgramStatus(t *testing.T) {
	want := map[string]ProgramStatus{
		"claude":   {Reports: true, App: "claude-code"},
		"codex":    {Reports: true, App: "codex"},
		"cursor":   {Reports: false},
		"pi":       {Reports: true, App: "pi"},
		"grok":     {Reports: true, App: "grok-build"},
		"kimi":     {Reports: true, App: "kimi-code"},
		"devin":    {Reports: true, App: "devin"},
		"opencode": {Reports: false},
		"droid":    {Reports: false},
		"agy":      {Reports: true, App: "antigravity"},
	}
	for _, name := range EmbeddedAgentNames() {
		got := AgentFor(name).ProgramStatus
		expected, listed := want[name]
		if got == nil || !listed || *got != expected {
			t.Fatalf("%s program_status=%+v, want %+v (listed %v)", name, got, expected, listed)
		}
	}
}

func TestCustomAgentProgramStatus(t *testing.T) {
	_, dir := withTempAgentDir(t)
	doc := minimalExternalAgentDoc("claude-work")
	doc["program_status"] = map[string]any{"reports": true, "app": "claude-work"}
	writeAgentJSON(t, dir, "claude-work", doc)

	if got, ok := ProgramStatusApp(AgentFor("claude-work")); !ok || got != "claude-work" {
		t.Fatalf("claude-work app=%q ok=%v, want claude-work", got, ok)
	}
	for _, invalid := range []map[string]any{
		{"reports": true},
		{"reports": true, "app": " "},
		{"reports": false, "app": "x"},
	} {
		bad := minimalExternalAgentDoc("bad")
		bad["program_status"] = invalid
		data, _ := json.Marshal(bad)
		_, err := parseAgentDefinitionFile("bad.json", "bad", data)
		if err == nil || !strings.Contains(err.Error(), "program_status") {
			t.Fatalf("program_status %v accepted: %v", invalid, err)
		}
	}
}
