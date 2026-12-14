package config

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestAgentDefinitionFallbacksAndClone(t *testing.T) {
	_, dir := withTempAgentDir(t)
	claudeOverride := minimalExternalAgentDoc("claude")
	claudeOverride["path"] = filepath.Join(t.TempDir(), "wrapper")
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
		testassert.False(t, d.Path != test.path || d.ProcessName != test.process || d.Session.Mode != test.mode, "%s: %+v", test.name, d)
	}
	raw, _ := json.Marshal(DefaultConfig())
	testassert.NotContains(t, string(raw), `"agents"`, "changed legacy JSON")
}

func TestDevinDiscoveryBudget(t *testing.T) {
	d := AgentFor("devin")
	testassert.False(t, d.Session.Discovery == nil || d.Session.Discovery.TimeoutMS != 30000, "session=%+v", d.Session)
}

func TestAgentDefinitionValidation(t *testing.T) {
	executable, err := os.Executable()
	testassert.NoErr(t, err)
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
			testassert.Eq(t, (err != nil), test.bad, "def=%+v err=%v", got, err)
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
	testassert.NoErr(t, err)
	testassert.False(t, got.Models.Kanban["helper"]["hard_model"] != "custom-large" || got.Models.Kanban["plain"] == nil, got.Models)
	testassert.Eq(t, len(AgentWarnings()), 1, AgentWarnings())
	raw, _ := decodeJSON(data)
	repaired, err := repairValues(raw)
	testassert.False(t, err != nil || repaired.KanbanAgents["standard"] != "plain", "%+v %v", repaired, err)
	root := raw.(map[string]any)
	root["reviewers"].(map[string]any)["large"].(map[string]any)["PMQA"] = "plain"
	testassert.Err(t, testassert.ErrOf(Validate(root)), "start-only reviewer accepted")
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
			testassert.DeepEq(t, got, test.want, "%q != %q", got, test.want)
		})
	}
}

func TestLoadAgentReadsFromRegistry(t *testing.T) {
	got, err := LoadAgent("codex")
	testassert.NoErr(t, err)
	testassert.False(t, got.Name != "codex" || got.Path != "codex", "%+v", got)
	testassert.Err(t, testassert.ErrOf(LoadAgent("no-such-agent")), "unknown agent must fail")
}

// Every built-in model default must be offered by the options panel, so the
// panel never shows a built-in default as a foreign value.
func TestModelChoicesCoverBuiltinDefaults(t *testing.T) {
	listed := []string{"claude", "codex", "opencode", "grok", "pi", "cursor", "devin", "kimi", "agy"}
	for _, name := range ExecutionAgents {
		emb, _ := embeddedByName(name)
		choices := ModelChoices(name)
		testassert.Eq(t, slices.Contains(listed, name), (len(choices) > 0), "%s: model_choices=%v", name, choices)
		ids := make([]string, 0, len(choices))
		for _, choice := range choices {
			ids = append(ids, choice.ID)
		}
		if name == "codex" {
			want := []string{"gpt-6.3-astra", "gpt-6.2-sol", "gpt-6.1-sol"}
			testassert.True(t, slices.Equal(ids, want), "%s: model_choices=%v, want %v", name, ids, want)
		} else if !slices.IsSorted(ids) {
			t.Fatalf("%s: model_choices are not sorted: %v", name, ids)
		}
		var d AgentModelDefaults
		var effortChoices []string
		if emb.Models != nil {
			d = emb.Models.Defaults
			effortChoices = emb.Models.EffortChoices
		}
		testassert.False(t, name == "codex" && (d.LargeModel != "gpt-6.2-sol" || d.SmallModel != "gpt-6.2-sol" || d.ReviewModel != "gpt-6.2-sol"), "%s: unexpected default models: %+v", name, d)
		// droid has no list, so its model field stays free text.
		for _, model := range []string{d.LargeModel, d.SmallModel, d.ReviewModel} {
			testassert.False(t, len(ids) > 0 && model != "" && !slices.Contains(ids, model), "%s: default model %q is not in model_choices %v", name, model, ids)
		}
		if !emb.effectiveSupportsEffort() {
			testassert.False(t, len(effortChoices) > 0, "%s: effort_choices without supports_effort", name)
			continue
		}
		for _, effort := range []string{d.LargeEffort, d.SmallEffort, d.ReviewEffort} {
			testassert.False(t, effort != "" && !slices.Contains(effortChoices, effort), "%s: default effort %q is not in effort_choices %v", name, effort, effortChoices)
		}
	}
}

func TestEffortChoicesFollowTheModel(t *testing.T) {
	if got := EffortChoices("agy", "gemini-4-carbon"); !slices.Equal(got, []string{"low", "medium", "high"}) {
		t.Fatalf("listed model efforts=%v", got)
	}
	if got := EffortChoices("codex", "gpt-6.2-sol"); !slices.Contains(got, "ultra") {
		t.Fatalf("listed model efforts=%v", got)
	}
	// A listed model without efforts and an unlisted model use the agent list.
	if got := EffortChoices("claude", "sonnet"); !slices.Equal(got, []string{"low", "medium", "high", "xhigh", "max"}) {
		t.Fatalf("listed model without efforts=%v", got)
	}
	for _, model := range []string{"someone-else", ""} {
		if got := EffortChoices("codex", model); !slices.Equal(got, []string{"low", "medium", "high", "xhigh", "max", "ultra"}) {
			t.Fatalf("%q: efforts=%v", model, got)
		}
	}
	testassert.Nil(t, EffortChoices("devin", ""), "devin efforts")
}

func TestChoicesReturnedAsCopies(t *testing.T) {
	choices := ModelChoices("claude")
	choices[0].ID = "changed"
	choices[0].Efforts[0] = "changed"
	if again := ModelChoices("claude"); again[0].ID == "changed" || again[0].Efforts[0] == "changed" {
		t.Fatal("ModelChoices exposed the definition")
	}
}

func TestEmbeddedChoicesValidation(t *testing.T) {
	for _, test := range []struct {
		name  string
		agent string
		field string
		value any
		want  string
	}{
		{"empty id", "codex", "choices", []any{map[string]any{"id": ""}}, "models.choices.id"},
		{"padded id", "codex", "choices", []any{map[string]any{"id": " gpt"}}, "models.choices.id"},
		{"duplicate id", "codex", "choices", []any{map[string]any{"id": "a"}, map[string]any{"id": "a"}}, "models.choices.id"},
		{"empty model effort", "codex", "choices", []any{map[string]any{"id": "a", "efforts": []any{""}}}, "models.choices.efforts"},
		{"duplicate model effort", "codex", "choices", []any{map[string]any{"id": "a", "efforts": []any{"low", "low"}}}, "models.choices.efforts"},
		{"unknown choice key", "codex", "choices", []any{map[string]any{"id": "a", "label": "A"}}, "label"},
		{"multi-line effort", "codex", "effort_choices", []any{"lo\nw"}, "models.effort_choices"},
		{"duplicate effort", "codex", "effort_choices", []any{"low", "low"}, "models.effort_choices"},
		{"efforts without effort support", "cursor", "effort_choices", []any{"low"}, "models.effort_choices"},
		{"model efforts without effort support", "cursor", "choices", []any{map[string]any{"id": "a", "efforts": []any{"low"}}}, "models.choices.efforts"},
	} {
		t.Run(test.name, func(t *testing.T) {
			data, err := embeddedAgentFS.ReadFile("agents/" + test.agent + ".json")
			testassert.NoErr(t, err)
			var definition map[string]any
			testassert.NoErr(t, json.Unmarshal(data, &definition))
			modelsObj := definition["models"].(map[string]any)
			modelsObj[test.field] = test.value
			invalid, err := json.Marshal(definition)
			testassert.NoErr(t, err)
			_, _, err = loadEmbeddedAgentsFrom(fstest.MapFS{
				"index.json":         {Data: []byte(`["` + test.agent + `"]`)},
				test.agent + ".json": {Data: invalid},
			})
			testassert.False(t, err == nil || !strings.Contains(err.Error(), test.agent+".json") || !strings.Contains(err.Error(), test.want), "missing file or field: %v", err)
		})
	}
}

func TestDefinitionWithoutChoicesLoads(t *testing.T) {
	data, err := embeddedAgentFS.ReadFile("agents/codex.json")
	testassert.NoErr(t, err)
	var definition map[string]any
	testassert.NoErr(t, json.Unmarshal(data, &definition))
	modelsObj := definition["models"].(map[string]any)
	delete(modelsObj, "choices")
	delete(modelsObj, "effort_choices")
	plain, err := json.Marshal(definition)
	testassert.NoErr(t, err)
	_, agents, err := loadEmbeddedAgentsFrom(fstest.MapFS{
		"index.json": {Data: []byte(`["codex"]`)},
		"codex.json": {Data: plain},
	})
	testassert.NoErr(t, err)
	if agents["codex"].Models.Choices != nil || agents["codex"].Models.EffortChoices != nil {
		t.Fatalf("choices=%v %v", agents["codex"].Models.Choices, agents["codex"].Models.EffortChoices)
	}
}

func TestUserAgentEntryDoesNotTakeChoices(t *testing.T) {
	setupHome(t)
	doc := scopeDocument(t)
	doc["agents"] = map[string]any{"claude": map[string]any{
		"model_choices": []any{map[string]any{"id": "mine"}},
	}}
	writeScope(t, doc)
	cfg, err := Load(false)
	testassert.NoErr(t, err)
	reported := false
	for _, item := range cfg.Ignored {
		if item.Kind == IgnoredField && item.PathString() == "agents.claude.model_choices" {
			reported = true
		}
	}
	testassert.False(t, !reported || !HasAgent("claude"), "the user model_choices key was not reported as an ignored key: %v", cfg.Ignored)
	for _, choice := range ModelChoices("claude") {
		testassert.NotEq(t, choice.ID, "mine", "a user entry changed the built-in list")
	}
}

// The CLI default of an execution or Chat effort is an empty value: it loads,
// and the launch drops the effort flag. Review efforts stay non-empty because
// the review runner replaces an empty one.
func TestEmptyEffortIsTheCLIDefault(t *testing.T) {
	setupHome(t)
	doc := scopeDocument(t)
	doc["models"] = map[string]any{
		"kanban": map[string]any{"codex": map[string]any{"large_effort": "", "small_effort": "high"}},
		"chat":   map[string]any{"codex": map[string]any{"model": "gpt-6-luna", "effort": ""}},
	}
	writeScope(t, doc)
	cfg, err := Load(false)
	testassert.NoErr(t, err)
	if got, ok := cfg.Models.Kanban["codex"]["hard_effort"]; !ok || got != "" {
		t.Fatalf("kanban hard_effort=%q %v", got, ok)
	}
	if got, ok := cfg.Models.Kanban["codex"]["frontier_effort"]; !ok || got != "" {
		t.Fatalf("kanban frontier_effort=%q %v", got, ok)
	}
	cfg.ChatAgent = "codex"
	if _, _, effort := ResolveChat(cfg); effort != "" {
		t.Fatalf("chat effort=%q", effort)
	}
	if got := ExpandAgentArgs([]string{"--model", "{model}", "--effort", "{effort}"}, AgentArgValues{Model: "gpt-6-luna"}); !slices.Equal(got, []string{"--model", "gpt-6-luna"}) {
		t.Fatalf("argv=%q", got)
	}
	for name, models := range map[string]map[string]any{
		"spaces":       {"kanban": map[string]any{"codex": map[string]any{"large_effort": " "}}},
		"review empty": {"review": map[string]any{"codex": map[string]any{"effort": ""}}},
	} {
		doc := scopeDocument(t)
		doc["models"] = models
		writeScope(t, doc)
		testassert.Err(t, testassert.ErrOf(Load(false)), "%s: accepted", name)
	}
}

func TestDefaultConfigJSONMatchesPinnedSnapshot(t *testing.T) {
	cfg := DefaultConfig()
	got, err := json.MarshalIndent(cfg, "", "  ")
	testassert.NoErr(t, err)
	raw, err := os.ReadFile("testdata/default-config.json")
	testassert.NoErr(t, err)
	var pinned Config
	testassert.NoErr(t, json.Unmarshal(raw, &pinned))
	pinned.Launcher = DefaultLauncher()
	expected, err := json.MarshalIndent(&pinned, "", "  ")
	testassert.NoErr(t, err)
	testassert.Eq(t, string(got), string(expected), "default config JSON drifted\ngot:\n%s\nwant:\n%s", got, expected)
}

func TestMinimalCursorFixtureJSONRoundTrip(t *testing.T) {
	raw := minimalPayload(nil)
	cfg, err := Validate(raw)
	testassert.NoErr(t, err)
	data, err := json.MarshalIndent(cfg, "", "  ")
	testassert.NoErr(t, err)
	// Captured from minimalPayload(nil), then updated for two review roles.
	want, err := os.ReadFile("testdata/minimal-cursor-config.json")
	testassert.NoErr(t, err)
	testassert.Eq(t, string(data), strings.TrimSuffix(string(want), "\n"), "fixture JSON differs from the pinned output\ngot:\n%s\nwant:\n%s", data, want)
	again, err := ValidateJSON(data)
	testassert.NoErr(t, err)
	second, err := json.MarshalIndent(again, "", "  ")
	testassert.NoErr(t, err)
	testassert.Eq(t, string(data), string(second), "fixture JSON is not stable\n%s\n%s", data, second)
}

func TestEmbeddedDefinitionsLoadWithoutLookPath(t *testing.T) {
	t.Setenv("PATH", filepath.Join(t.TempDir(), "empty-path"))
	testassert.Eq(t, AgentExecutableName("cursor"), "cursor-agent", AgentExecutableName("cursor"))
	d := AgentFor("codex")
	testassert.False(t, d.Session.Mode != "hook:codex-rollout" || d.PromptDelivery.Mode != "argv", "%+v", d)
	data, err := json.MarshalIndent(DefaultConfig(), "", "  ")
	testassert.False(t, err != nil || !strings.Contains(string(data), `"kanban_agent"`), "%s %v", data, err)
}

func TestEmbeddedUnknownSessionHookNamesAgentAndHook(t *testing.T) {
	raw, err := embeddedAgentFS.ReadFile("agents/codex.json")
	testassert.NoErr(t, err)
	raw = []byte(strings.Replace(string(raw), "hook:codex-rollout", "hook:missing-hook", 1))
	_, err = parseAgentDefinitionFile("codex.json", "codex", raw)
	testassert.False(t, err == nil || !strings.Contains(err.Error(), "codex") || !strings.Contains(err.Error(), "missing-hook"), "error must name the agent and unknown hook: %v", err)
}

func TestPromptDeliveryValidation(t *testing.T) {
	exe, err := os.Executable()
	testassert.NoErr(t, err)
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
			testassert.Eq(t, (err != nil), test.bad, "err=%v", err)
			testassert.False(t, err != nil && !strings.Contains(err.Error(), "helper"), "error missing agent name: %v", err)
		})
	}
}

func TestExpandAgentArgsKeepsEmptySessionEquals(t *testing.T) {
	got := ExpandAgentArgs([]string{"--resume", "{session=}"}, AgentArgValues{})
	testassert.DeepEq(t, got, []string{"--resume", ""}, "%q", got)
	dropped := RewriteKeepSession([]string{"--resume", "{session=}"}, true)
	got = ExpandAgentArgs(dropped, AgentArgValues{})
	testassert.DeepEq(t, got, []string{}, "%q", got)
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
	testassert.False(t, err == nil || !strings.Contains(err.Error(), "demo.json") || !strings.Contains(err.Error(), "schema_version"), "err=%v", err)
}

func TestEmbeddedInvalidStructureNamesFileAndField(t *testing.T) {
	data, err := embeddedAgentFS.ReadFile("agents/codex.json")
	testassert.NoErr(t, err)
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
			testassert.NoErr(t, json.Unmarshal(data, &definition))
			definition[test.field] = test.value
			invalid, err := json.Marshal(definition)
			testassert.NoErr(t, err)
			_, _, err = loadEmbeddedAgentsFrom(fstest.MapFS{
				"index.json": {Data: []byte(`["codex"]`)},
				"codex.json": {Data: invalid},
			})
			testassert.False(t, err == nil || !strings.Contains(err.Error(), "codex.json") || !strings.Contains(err.Error(), test.want), "missing file or field: %v", err)
		})
	}
}

func TestAgentSupportsEffortUsesDefinition(t *testing.T) {
	testassert.False(t, AgentSupportsEffort("cursor"), "cursor should hide effort")
	testassert.True(t, AgentSupportsEffort("claude"), "claude should show effort")
	testassert.False(t, !ReviewModelSupportsEffort(nil, "claude") || ReviewModelSupportsEffort(nil, "cursor"), "embedded review effort keys")
}

// TestEmbeddedFilesUseLF keeps carriage returns out of the binary. A Windows
// checkout that converted line endings embedded CRLF files, and an installed
// rules extension then read as modified against the copy of an LF build.
func TestEmbeddedFilesUseLF(t *testing.T) {
	count := 0
	err := fs.WalkDir(embeddedAgentFS, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(embeddedAgentFS, name)
		if err != nil {
			return err
		}
		count++
		testassert.CheckFalse(t, bytes.IndexByte(data, '\r') >= 0, "%s contains a carriage return", name)
		return nil
	})
	testassert.NoErr(t, err)
	testassert.NotEq(t, count, 0, "no embedded file found")
}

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
		testassert.False(t, got == nil || !listed || *got != expected, "%s program_status=%+v, want %+v (listed %v)", name, got, expected, listed)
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
		testassert.ErrContains(t, err, "program_status", "program_status %v accepted", invalid)
	}
}

func TestReviewTemplateValidation(t *testing.T) {
	executable, err := os.Executable()
	testassert.NoErr(t, err)
	validOutput := map[string]any{"source": "file", "parse": "raw"}
	validReview := map[string]any{
		"cwd": "runtime", "output_name": "out.txt", "output": validOutput, "stdin": "instruction",
	}
	for _, test := range []struct {
		name string
		def  map[string]any
		bad  bool
		want string
	}{
		{"pair-args-only", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--x"}}, "session": map[string]any{"mode": "none"}}, true, "together"},
		{"pair-review-only", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}}, "session": map[string]any{"mode": "none"}, "review": validReview}, true, "together"},
		{"cwd", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--x"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "home", "output_name": "out.txt", "output": validOutput}}, true, "review.cwd"},
		{"home-policy", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--x"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "runtime", "home_policy": "maybe", "output_name": "out.txt", "output": validOutput}}, true, "review.home_policy"},
		{"stderr", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--x"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "runtime", "output_name": "out.txt", "output": map[string]any{"source": "stderr", "parse": "raw"}}}, true, "stderr"},
		{"empty-arg", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{""}}, "session": map[string]any{"mode": "none"}, "review": validReview}, true, "args.review"},
		{"unknown-placeholder", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"{shell}"}}, "session": map[string]any{"mode": "none"}, "review": validReview}, true, "placeholder"},
		{"stdin-none-missing", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--x"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "runtime", "output_name": "out.txt", "output": validOutput, "stdin": "none"}}, true, "instruction"},
		{"stdin-dup", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"{instruction}"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "runtime", "output_name": "out.txt", "output": validOutput, "stdin": "instruction"}}, true, "instruction"},
		{"output-reserved", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--x"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "runtime", "output_name": "REVIEW-CONTRACT.MD", "output": validOutput}}, true, ReviewContractFilename},
		{"prompt-traverse", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--file", "{prompt_file:guide}"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "runtime", "output_name": "out.txt", "output": validOutput, "prompt_files": []any{map[string]any{"name": "guide", "path": "../x", "template": "{prompt}"}}}}, true, "path"},
		{"prompt-reserved", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--file", "{prompt_file:guide}"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "runtime", "output_name": "out.txt", "output": validOutput, "prompt_files": []any{map[string]any{"name": "guide", "path": "review-contract.md", "template": "{prompt}"}}}}, true, ReviewContractFilename},
		{"prompt-reserved-child", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--file", "{prompt_file:guide}"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "runtime", "output_name": "out.txt", "output": validOutput, "prompt_files": []any{map[string]any{"name": "guide", "path": "Review-Contract.md/guide.txt", "template": "{prompt}"}}}}, true, ReviewContractFilename},
		{"prompt-unknown-ref", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"{prompt_file:missing}"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "runtime", "output_name": "out.txt", "output": validOutput}}, true, "prompt"},
		{"review-path-missing", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"{instruction}"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"path": filepath.Join(t.TempDir(), "missing-review"), "cwd": "runtime", "output_name": "out.txt", "output": validOutput, "stdin": "none"}}, false, ""},
		{"review-path-relative", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"{instruction}"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"path": "bin/review", "cwd": "runtime", "output_name": "out.txt", "output": validOutput, "stdin": "none"}}, true, Text("config.agent_path", "bin/review")},
		{"rules-dir-argv", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--add-dir", "{rules_dir}", "{instruction}"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "runtime", "output_name": "out.txt", "stdin": "none", "output": validOutput}}, false, ""},
		{"rules-dir-env", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"{instruction}"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "runtime", "output_name": "out.txt", "stdin": "none", "env": map[string]any{"RULES": "{rules_dir}"}, "output": validOutput}}, true, "placeholder"},
		{"ok", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--file", "{prompt_file:guide}", "{instruction}"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "runtime", "home_policy": "optional", "output_name": "out.txt", "stdin": "none", "snapshot_spec": true, "spawns_helpers": false, "output": validOutput, "prompt_files": []any{map[string]any{"name": "guide", "path": "guide.md", "template": "{inspection}\n{prompt}"}}}}, false, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			doc := map[string]any{
				"schema_version": 2,
				"name":           "helper",
				"path":           executable,
			}
			for k, v := range test.def {
				doc[k] = v
			}
			data, _ := json.Marshal(doc)
			_, err := parseAgentDefinitionFile("helper.json", "helper", data)
			testassert.Eq(t, (err != nil), test.bad, "err=%v", err)
			if test.bad && err != nil {
				msg := err.Error()
				testassert.False(t, !strings.Contains(msg, "helper") || !strings.Contains(msg, test.want), "error %q missing helper or %q", msg, test.want)
			}
		})
	}
}

func TestStartOnlyReviewerRejectedAndDoctorLeavesIt(t *testing.T) {
	_, dir := withTempAgentDir(t)
	writeAgentJSON(t, dir, "plain", minimalExternalAgentDoc("plain"))
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(EnvConfig, path)
	cfg := DefaultConfig()
	cfg.WelcomeComplete = true
	for _, scale := range TaskScales {
		cfg.Reviewers[scale]["PMQA"] = "plain"
	}
	data, err := json.Marshal(cfg)
	testassert.NoErr(t, err)
	testassert.ErrContains(t, testassert.ErrOf(ValidateJSON(data)), "args.review", "validate")
	testassert.NoErr(t, os.WriteFile(path, data, 0o600))
	before, _ := os.ReadFile(path)
	_, _, err = Repair(nil)
	testassert.ErrContains(t, err, "args.review", "repair")
	after, _ := os.ReadFile(path)
	testassert.Eq(t, string(before), string(after), "doctor rewrote start-only reviewer")
}

func TestReviewAgentNamesFollowsDefinitions(t *testing.T) {
	testassert.False(t, !HasReviewTemplate("codex") || !contains(ReviewAgentNames(), "cursor"), ReviewAgentNames())
	_, dir := withTempAgentDir(t)
	writeAgentJSON(t, dir, "plain", minimalExternalAgentDoc("plain"))
	reviewer := minimalExternalAgentDoc("reviewer")
	reviewer["args"].(map[string]any)["review"] = []string{"--x", "{instruction}"}
	reviewer["review"] = map[string]any{
		"cwd": "root", "output_name": "out.txt", "stdin": "none",
		"output": map[string]any{"source": "stdout", "parse": "raw"},
	}
	writeAgentJSON(t, dir, "reviewer", reviewer)
	testassert.False(t, HasReviewTemplate("plain") || contains(ReviewAgentNames(), "plain"), "start-only should not be a reviewer")
	testassert.False(t, !HasReviewTemplate("reviewer") || !contains(ReviewAgentNames(), "reviewer"), "declared reviewer missing")
	testassert.True(t, HasReviewTemplate("claude"), "builtin claude should be a reviewer")
}

// The text for an agent without a restorable session points at kander resume and
// no longer promises that notify starts a process through a recovery channel.
func TestAgentNoResumeTextPointsAtResumeAndNoRecoveryChannel(t *testing.T) {
	for _, tc := range []struct {
		lang, absent string
	}{
		{"en", "recovery"},
		{"cn", "恢复通道"},
		{"ja", "復旧"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			text := i18n.Text(tc.lang, "config.agent_no_resume", "opencode")
			for _, want := range []string{"opencode", "kander resume", "kander resume --agent"} {
				testassert.CheckContains(t, text, want, "the text lacks %q: %s", want, text)
			}
			testassert.CheckNotContains(t, text, tc.absent, "the text must not contain %q: %s", tc.absent, text)
		})
	}
}
