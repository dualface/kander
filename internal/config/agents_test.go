package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAgentDefinitionFallbacksAndClone(t *testing.T) {
	_, dir := withTempAgentDir(t)
	claudeOverride := minimalExternalAgentDoc("claude")
	claudeOverride["path"] = filepath.Join(string(filepath.Separator), "bin", "wrapper")
	claudeOverride["process_name"] = "node"
	writeAgentJSON(t, dir, "claude", claudeOverride)

	cursorOverride := minimalExternalAgentDoc("cursor")
	cursorOverride["path"] = "renamed"
	cursorOverride["session"] = map[string]any{
		"mode": "allocated",
		"allocate": map[string]any{
			"command": []string{"{path}", "create-chat"},
			"output":  map[string]any{"source": "stdout", "parse": "last_line"},
		},
	}
	writeAgentJSON(t, dir, "cursor", cursorOverride)

	for _, test := range []struct{ name, path, process, mode string }{
		{"claude", claudeOverride["path"].(string), "node", "generated"},
		{"cursor", "renamed", "renamed", "allocated"},
		{"codex", "codex", "codex", "hook:codex-rollout"},
		{"devin", "devin", "devin", "discovered"},
		{"opencode", "opencode", "opencode", "discovered"},
		{"kimi", "kimi", "kimi", "discovered"},
		{"droid", "droid", "droid", "hook:droid-sessions"},
		{"agy", "agy", "agy", "hook:agy-transcript"},
		{"unregistered", "unregistered", "unregistered", "generated"},
	} {
		d := AgentFor(test.name)
		if d.Path != test.path || d.ProcessName != test.process || d.Session.Mode != test.mode {
			t.Fatalf("%s: %+v", test.name, d)
		}
	}
	raw, _ := json.Marshal(DefaultConfig())
	if strings.Contains(string(raw), `"agents"`) {
		t.Fatal("changed legacy JSON")
	}
}

func TestDevinDiscoveryBudget(t *testing.T) {
	d := AgentFor("devin")
	if d.Session.Discovery == nil || d.Session.Discovery.TimeoutMS != 30000 {
		t.Fatalf("session=%+v", d.Session)
	}
}

func TestAgentDefinitionValidation(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	for _, test := range []struct {
		name  string
		patch func(map[string]any)
		bad   bool
	}{
		{"path", func(d map[string]any) { d["path"] = executable }, false},
		{"trampoline", func(d map[string]any) { d["process_name"] = "node" }, false},
		{"empty-path", func(d map[string]any) { d["path"] = "" }, true},
		{"missing", func(d map[string]any) { d["path"] = filepath.Join(t.TempDir(), "missing") }, false},
		{"missing-name", func(d map[string]any) { d["path"] = "kander-test-missing-agent" }, false},
		{"control", func(d map[string]any) { d["path"] = "bad\tvalue" }, true},
		{"process-control", func(d map[string]any) { d["process_name"] = "node\x7f" }, true},
		{"unknown", func(d map[string]any) { d["typo"] = "x" }, true},
		{"dialect", func(d map[string]any) { d["dialect"] = "claude" }, true},
		{"missing-start", func(d map[string]any) { d["args"] = map[string]any{"resume": []string{}} }, true},
		{"missing-resume", func(d map[string]any) { d["args"] = map[string]any{"start": []string{}} }, true},
		{"empty-arrays", func(d map[string]any) { d["args"] = map[string]any{"start": []string{}, "resume": []string{}} }, false},
		{"placeholder", func(d map[string]any) {
			d["args"] = map[string]any{"start": []string{"{unknown}"}, "resume": []string{}}
		}, true},
		{"none", func(d map[string]any) {
			d["session"] = map[string]any{"mode": "none"}
			d["args"] = map[string]any{"start": []string{}}
		}, false},
		{"discovered-missing", func(d map[string]any) { d["session"] = map[string]any{"mode": "discovered"} }, true},
		{"discovered-ok", func(d map[string]any) {
			d["session"] = map[string]any{"mode": "discovered", "discovery": map[string]any{"command": []string{"{path}", "list"}, "format": "json", "id_field": "id"}}
		}, false},
		{"hook-unknown", func(d map[string]any) { d["session"] = map[string]any{"mode": "hook:not-registered"} }, true},
		{"exit-ok", func(d map[string]any) { d["exit_command"] = "/bye" }, false},
		{"exit-empty", func(d map[string]any) { d["exit_command"] = "" }, false},
		{"exit-multiline", func(d map[string]any) { d["exit_command"] = "/bye\n/extra" }, true},
		{"exit-control", func(d map[string]any) { d["exit_command"] = "/bye\t" }, true},
		{"allocate-ok", func(d map[string]any) {
			d["session"] = map[string]any{
				"mode": "allocated",
				"allocate": map[string]any{
					"command": []string{executable, "allocate"},
					"output":  map[string]any{"source": "stdout", "parse": "json_field:id"},
				},
			}
		}, false},
		{"allocate-path-placeholder", func(d map[string]any) {
			d["session"] = map[string]any{
				"mode":     "allocated",
				"allocate": map[string]any{"command": []string{"{path}", "create-chat"}},
			}
		}, false},
		{"bad-allocate", func(d map[string]any) {
			d["session"] = map[string]any{"mode": "allocated", "allocate": map[string]any{"command": []string{executable, "bad\narg"}}}
		}, true},
		{"unneeded-allocate", func(d map[string]any) {
			d["session"] = map[string]any{"mode": "generated", "allocate": map[string]any{"command": []string{executable}}}
		}, true},
		{"relative-path", func(d map[string]any) { d["path"] = "./wrapper" }, true},
		{"relative-allocate", func(d map[string]any) {
			d["session"] = map[string]any{"mode": "allocated", "allocate": map[string]any{"command": []string{"bin/allocate"}}}
		}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			doc := minimalExternalAgentDoc("demo")
			doc["models"] = nil
			test.patch(doc)
			data, _ := json.Marshal(doc)
			got, err := parseAgentDefinitionFile("demo.json", "demo", data)
			if (err != nil) != test.bad {
				t.Fatalf("def=%+v err=%v", got, err)
			}
		})
	}
}

func TestCustomAgentsModelsAndRepair(t *testing.T) {
	_, dir := withTempAgentDir(t)
	writeAgentJSON(t, dir, "helper", minimalExternalAgentDoc("helper"))
	plain := minimalExternalAgentDoc("plain")
	plain["args"] = map[string]any{"start": []string{}}
	plain["session"] = map[string]any{"mode": "none"}
	plain["models"] = nil
	writeAgentJSON(t, dir, "plain", plain)

	cfg := DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.KanbanAgent = "helper"
	cfg.KanbanAgents["standard"] = "plain"
	cfg.KanbanAgents["hard"] = "helper"
	data, _ := json.Marshal(cfg)
	got, err := ValidateJSON(data)
	if err != nil {
		t.Fatal(err)
	}
	if got.Models.Kanban["helper"]["hard_model"] != "custom-large" || got.Models.Kanban["plain"] == nil {
		t.Fatal(got.Models)
	}
	if len(AgentWarnings()) != 1 {
		t.Fatal(AgentWarnings())
	}
	raw, _ := decodeJSON(data)
	repaired, err := repairValues(raw)
	if err != nil || repaired.KanbanAgents["standard"] != "plain" {
		t.Fatalf("%+v %v", repaired, err)
	}
	root := raw.(map[string]any)
	root["reviewers"].(map[string]any)["large"].(map[string]any)["PMQA"] = "plain"
	if _, err := Validate(root); err == nil {
		t.Fatal("start-only reviewer accepted")
	}
}

func TestExpandAgentArgs(t *testing.T) {
	for _, test := range []struct {
		name                   string
		args                   []string
		model, effort, session string
		want                   []string
	}{
		{"text", []string{"--model", "prefix-{model}", "--config", `effort="{effort}"`, "{session}"}, "model", "high", "id", []string{"--model", "prefix-model", "--config", `effort="high"`, "id"}},
		{"empty", []string{"start", "--model", "{model}", "--effort", "{effort}", "--resume", "{session}"}, "", "", "", []string{"start"}},
		{"adjacent-only", []string{"--flag", "literal", "{model}"}, "", "", "", []string{"--flag", "literal"}},
		{"mixed", []string{"--both", "{model}/{effort}"}, "model", "", "", []string{}},
		{"inline", []string{"--model={model}", "keep"}, "", "", "", []string{"keep"}},
		{"literal-injection", []string{"--model", "{model}", "{effort}"}, "$(touch /tmp/no); ' \" {effort}", "high", "", []string{"--model", "$(touch /tmp/no); ' \" {effort}", "high"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := ExpandAgentArgs(test.args, AgentArgValues{Model: test.model, Effort: test.effort, Session: test.session})
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("%q != %q", got, test.want)
			}
		})
	}
}

func TestLoadAgentReadsFromRegistry(t *testing.T) {
	got, err := LoadAgent("codex")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "codex" || got.Path != "codex" {
		t.Fatalf("%+v", got)
	}
	if _, err := LoadAgent("no-such-agent"); err == nil {
		t.Fatal("unknown agent must fail")
	}
}
