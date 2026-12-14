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

	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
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
		"mode":     "allocated",
		"allocate": map[string]any{"command": []string{"{path}", "create-chat"}, "output": map[string]any{"source": "stdout", "parse": "last_line"}},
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
	testassert.NotContains(t, string(testkit.MarshalJSON(t, DefaultConfig())), `"agents"`, "changed legacy JSON")
}

func TestDevinDiscoveryBudget(t *testing.T) {
	d := AgentFor("devin")
	testassert.NotNil(t, d.Session.Discovery)
	testassert.Eq(t, d.Session.Discovery.TimeoutMS, 30000)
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
			d["session"] = map[string]any{"mode": "allocated", "allocate": map[string]any{"command": []string{executable, "allocate"}, "output": map[string]any{"source": "stdout", "parse": "json_field:id"}}}
		}, false},
		{"allocate-path-placeholder", func(d map[string]any) {
			d["session"] = map[string]any{"mode": "allocated", "allocate": map[string]any{"command": []string{"{path}", "create-chat"}}}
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
			got, err := parseAgentDoc(t, "demo", doc)
			testassert.Eq(t, err != nil, test.bad, "def=%+v err=%v", got, err)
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

	cfg := completeDefaultConfig()
	cfg.KanbanAgent = "helper"
	cfg.KanbanAgents["standard"] = "plain"
	cfg.KanbanAgents["hard"] = "helper"
	data := testkit.MarshalJSON(t, cfg)
	got := mustValidateJSON(t, data)
	testassert.Eq(t, got.Models.Kanban["helper"]["hard_model"], "custom-large")
	testassert.NotNil(t, got.Models.Kanban["plain"])
	testassert.Len(t, AgentWarnings(), 1)

	raw, err := decodeJSON(data)
	testassert.NoErr(t, err)
	repaired, err := repairValues(raw)
	testassert.NoErr(t, err)
	testassert.Eq(t, repaired.KanbanAgents["standard"], "plain")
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
		{"empty-session-equals", []string{"--resume", "{session=}"}, "", "", "", []string{"--resume", ""}},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := ExpandAgentArgs(test.args, AgentArgValues{Model: test.model, Effort: test.effort, Session: test.session})
			testassert.DeepEq(t, got, test.want)
		})
	}
	dropped := RewriteKeepSession([]string{"--resume", "{session=}"}, true)
	testassert.DeepEq(t, ExpandAgentArgs(dropped, AgentArgValues{}), []string{})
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
		testassert.Eq(t, slices.Contains(listed, name), len(choices) > 0, "%s: model_choices=%v", name, choices)
		ids := make([]string, 0, len(choices))
		for _, choice := range choices {
			ids = append(ids, choice.ID)
		}
		if name == "codex" {
			testassert.DeepEq(t, ids, []string{"gpt-6.3-astra", "gpt-6.2-sol", "gpt-6.1-sol"}, name)
		} else {
			testassert.True(t, slices.IsSorted(ids), "%s: model_choices are not sorted: %v", name, ids)
		}
		var d AgentModelDefaults
		var effortChoices []string
		if emb.Models != nil {
			d, effortChoices = emb.Models.Defaults, emb.Models.EffortChoices
		}
		testassert.False(t, name == "codex" && (d.LargeModel != "gpt-6.2-sol" || d.SmallModel != "gpt-6.2-sol" || d.ReviewModel != "gpt-6.2-sol"), "%s: unexpected default models: %+v", name, d)
		// droid has no list, so its model field stays free text.
		for _, model := range []string{d.LargeModel, d.SmallModel, d.ReviewModel} {
			testassert.False(t, len(ids) > 0 && model != "" && !slices.Contains(ids, model), "%s: default model %q not in %v", name, model, ids)
		}
		if !emb.effectiveSupportsEffort() {
			testassert.Len(t, effortChoices, 0, "%s: effort_choices without supports_effort", name)
			continue
		}
		for _, effort := range []string{d.LargeEffort, d.SmallEffort, d.ReviewEffort} {
			testassert.False(t, effort != "" && !slices.Contains(effortChoices, effort), "%s: default effort %q not in %v", name, effort, effortChoices)
		}
	}
}

func TestEffortChoicesFollowTheModel(t *testing.T) {
	testassert.DeepEq(t, EffortChoices("agy", "gemini-4-carbon"), []string{"low", "medium", "high"})
	testassert.True(t, slices.Contains(EffortChoices("codex", "gpt-6.2-sol"), "ultra"), "codex gpt-6.2-sol missing ultra")
	// A listed model without efforts and an unlisted model use the agent list.
	testassert.DeepEq(t, EffortChoices("claude", "sonnet"), []string{"low", "medium", "high", "xhigh", "max"})
	for _, model := range []string{"someone-else", ""} {
		testassert.DeepEq(t, EffortChoices("codex", model), []string{"low", "medium", "high", "xhigh", "max", "ultra"}, "model %q", model)
	}
	testassert.Nil(t, EffortChoices("devin", ""), "devin efforts")
}

func TestChoicesReturnedAsCopies(t *testing.T) {
	choices := ModelChoices("claude")
	choices[0].ID = "changed"
	choices[0].Efforts[0] = "changed"
	again := ModelChoices("claude")
	testassert.NotEq(t, again[0].ID, "changed", "ModelChoices exposed the definition")
	testassert.NotEq(t, again[0].Efforts[0], "changed", "ModelChoices exposed efforts")
}

func TestEmbeddedChoicesValidation(t *testing.T) {
	for _, test := range []struct {
		name, agent, field string
		value              any
		want               string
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
			doc := readEmbeddedDoc(t, test.agent)
			doc["models"].(map[string]any)[test.field] = test.value
			_, err := loadEmbeddedDoc(t, test.agent, doc)
			testassert.ErrContains(t, err, test.agent+".json")
			testassert.ErrContains(t, err, test.want)
		})
	}
}

func TestDefinitionWithoutChoicesLoads(t *testing.T) {
	doc := readEmbeddedDoc(t, "codex")
	modelsObj := doc["models"].(map[string]any)
	delete(modelsObj, "choices")
	delete(modelsObj, "effort_choices")
	agents, err := loadEmbeddedDoc(t, "codex", doc)
	testassert.NoErr(t, err)
	testassert.Nil(t, agents["codex"].Models.Choices)
	testassert.Nil(t, agents["codex"].Models.EffortChoices)
}

func TestUserAgentEntryDoesNotTakeChoices(t *testing.T) {
	setupHome(t)
	doc := scopeDocument(t)
	doc["agents"] = map[string]any{"claude": map[string]any{"model_choices": []any{map[string]any{"id": "mine"}}}}
	writeScope(t, doc)
	cfg := mustLoad(t, false)
	reported := slices.ContainsFunc(cfg.Ignored, func(item Ignored) bool {
		return item.Kind == IgnoredField && item.PathString() == "agents.claude.model_choices"
	})
	testassert.True(t, reported && HasAgent("claude"), "model_choices not reported as ignored: %v", cfg.Ignored)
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
	cfg := mustLoad(t, false)
	testassert.Eq(t, testassert.HasKey(t, cfg.Models.Kanban["codex"], "hard_effort"), "")
	testassert.Eq(t, testassert.HasKey(t, cfg.Models.Kanban["codex"], "frontier_effort"), "")
	cfg.ChatAgent = "codex"
	_, _, effort := ResolveChat(cfg)
	testassert.Eq(t, effort, "")
	testassert.DeepEq(t, ExpandAgentArgs([]string{"--model", "{model}", "--effort", "{effort}"}, AgentArgValues{Model: "gpt-6-luna"}), []string{"--model", "gpt-6-luna"})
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

func TestPinnedConfigJSONSnapshots(t *testing.T) {
	t.Run("default config matches pinned snapshot", func(t *testing.T) {
		got, err := json.MarshalIndent(DefaultConfig(), "", "  ")
		testassert.NoErr(t, err)
		pinned := testkit.ReadJSON[Config](t, "testdata/default-config.json")
		pinned.Launcher = DefaultLauncher()
		expected, err := json.MarshalIndent(&pinned, "", "  ")
		testassert.NoErr(t, err)
		testassert.Eq(t, string(got), string(expected), "default config JSON drifted")
	})
	t.Run("minimal cursor fixture round-trip", func(t *testing.T) {
		data, err := json.MarshalIndent(mustValidate(t, minimalPayload(nil)), "", "  ")
		testassert.NoErr(t, err)
		// Captured from minimalPayload(nil), then updated for two review roles.
		want := strings.TrimSuffix(testkit.ReadFile(t, "testdata/minimal-cursor-config.json"), "\n")
		testassert.Eq(t, string(data), want, "fixture JSON differs from pinned output")
		second, err := json.MarshalIndent(mustValidateJSON(t, data), "", "  ")
		testassert.NoErr(t, err)
		testassert.Eq(t, string(data), string(second), "fixture JSON is not stable")
	})
}

func TestEmbeddedDefinitionsLoadWithoutLookPath(t *testing.T) {
	t.Setenv("PATH", filepath.Join(t.TempDir(), "empty-path"))
	testassert.Eq(t, AgentExecutableName("cursor"), "cursor-agent")
	d := AgentFor("codex")
	testassert.Eq(t, d.Session.Mode, "hook:codex-rollout")
	testassert.Eq(t, d.PromptDelivery.Mode, "argv")
	testassert.Contains(t, string(testkit.MarshalJSON(t, DefaultConfig())), `"kanban_agent"`)
}

func TestEmbeddedUnknownSessionHookNamesAgentAndHook(t *testing.T) {
	raw, err := embeddedAgentFS.ReadFile("agents/codex.json")
	testassert.NoErr(t, err)
	raw = []byte(strings.Replace(string(raw), "hook:codex-rollout", "hook:missing-hook", 1))
	err = testassert.ErrOf(parseAgentDefinitionFile("codex.json", "codex", raw))
	testassert.ErrContains(t, err, "codex")
	testassert.ErrContains(t, err, "missing-hook")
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
				"schema_version": 2, "name": "helper", "path": exe,
				"args":            map[string]any{"start": []string{}, "resume": []string{}},
				"session":         map[string]any{"mode": "generated"},
				"prompt_delivery": test.pd,
			}
			_, err := parseAgentDoc(t, "helper", doc)
			testassert.Eq(t, err != nil, test.bad, "err=%v", err)
			if err != nil {
				testassert.ErrContains(t, err, "helper")
			}
		})
	}
}

func TestEmbeddedUnknownSchemaRejected(t *testing.T) {
	doc := map[string]any{
		"schema_version": 99, "name": "demo", "path": "demo", "process_name": "demo",
		"args":    map[string]any{"start": []string{}, "resume": []string{}},
		"session": map[string]any{"mode": "generated"}, "display_name": "Demo",
	}
	_, err := loadEmbeddedDoc(t, "demo", doc)
	testassert.ErrContains(t, err, "demo.json")
	testassert.ErrContains(t, err, "schema_version")
}

func TestEmbeddedInvalidStructureNamesFileAndField(t *testing.T) {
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
			doc := readEmbeddedDoc(t, "codex")
			doc[test.field] = test.value
			_, err := loadEmbeddedDoc(t, "codex", doc)
			testassert.ErrContains(t, err, "codex.json")
			testassert.ErrContains(t, err, test.want)
		})
	}
}

func TestAgentSupportsEffortUsesDefinition(t *testing.T) {
	testassert.False(t, AgentSupportsEffort("cursor"), "cursor should hide effort")
	testassert.True(t, AgentSupportsEffort("claude"), "claude should show effort")
	testassert.True(t, ReviewModelSupportsEffort(nil, "claude"))
	testassert.False(t, ReviewModelSupportsEffort(nil, "cursor"))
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
		"claude": {Reports: true, App: "claude-code"}, "codex": {Reports: true, App: "codex"},
		"cursor": {Reports: false}, "pi": {Reports: true, App: "pi"},
		"grok": {Reports: true, App: "grok-build"}, "kimi": {Reports: true, App: "kimi-code"},
		"devin": {Reports: true, App: "devin"}, "opencode": {Reports: false},
		"droid": {Reports: false}, "agy": {Reports: true, App: "antigravity"},
	}
	for _, name := range EmbeddedAgentNames() {
		got := AgentFor(name).ProgramStatus
		expected := testassert.HasKey(t, want, name)
		testassert.NotNil(t, got, "%s program_status nil", name)
		testassert.Eq(t, *got, expected, "%s program_status", name)
	}
}

func TestCustomAgentProgramStatus(t *testing.T) {
	_, dir := withTempAgentDir(t)
	doc := minimalExternalAgentDoc("claude-work")
	doc["program_status"] = map[string]any{"reports": true, "app": "claude-work"}
	writeAgentJSON(t, dir, "claude-work", doc)

	got, ok := ProgramStatusApp(AgentFor("claude-work"))
	testassert.True(t, ok)
	testassert.Eq(t, got, "claude-work")
	for _, invalid := range []map[string]any{{"reports": true}, {"reports": true, "app": " "}, {"reports": false, "app": "x"}} {
		bad := minimalExternalAgentDoc("bad")
		bad["program_status"] = invalid
		testassert.ErrContains(t, testassert.ErrOf(parseAgentDoc(t, "bad", bad)), "program_status", "program_status %v accepted", invalid)
	}
}

func TestReviewTemplateValidation(t *testing.T) {
	executable, err := os.Executable()
	testassert.NoErr(t, err)
	validOutput := map[string]any{"source": "file", "parse": "raw"}
	rev := func(extra map[string]any) map[string]any {
		m := map[string]any{"cwd": "runtime", "output_name": "out.txt", "output": validOutput}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	validReview := rev(map[string]any{"stdin": "instruction"})
	guideFile := func(p, tmpl string) []any { return []any{map[string]any{"name": "guide", "path": p, "template": tmpl}} }
	for _, test := range []struct {
		name       string
		reviewArgs []string
		review     map[string]any
		bad        bool
		want       string
	}{
		{"pair-args-only", []string{"--x"}, nil, true, "together"},
		{"pair-review-only", nil, validReview, true, "together"},
		{"cwd", []string{"--x"}, rev(map[string]any{"cwd": "home"}), true, "review.cwd"},
		{"home-policy", []string{"--x"}, rev(map[string]any{"home_policy": "maybe"}), true, "review.home_policy"},
		{"stderr", []string{"--x"}, rev(map[string]any{"output": map[string]any{"source": "stderr", "parse": "raw"}}), true, "stderr"},
		{"empty-arg", []string{""}, validReview, true, "args.review"},
		{"unknown-placeholder", []string{"{shell}"}, validReview, true, "placeholder"},
		{"stdin-none-missing", []string{"--x"}, rev(map[string]any{"stdin": "none"}), true, "instruction"},
		{"stdin-dup", []string{"{instruction}"}, validReview, true, "instruction"},
		{"output-reserved", []string{"--x"}, rev(map[string]any{"output_name": "REVIEW-CONTRACT.MD"}), true, ReviewContractFilename},
		{"prompt-traverse", []string{"--file", "{prompt_file:guide}"}, rev(map[string]any{"prompt_files": guideFile("../x", "{prompt}")}), true, "path"},
		{"prompt-reserved", []string{"--file", "{prompt_file:guide}"}, rev(map[string]any{"prompt_files": guideFile("review-contract.md", "{prompt}")}), true, ReviewContractFilename},
		{"prompt-reserved-child", []string{"--file", "{prompt_file:guide}"}, rev(map[string]any{"prompt_files": guideFile("Review-Contract.md/guide.txt", "{prompt}")}), true, ReviewContractFilename},
		{"prompt-unknown-ref", []string{"{prompt_file:missing}"}, rev(nil), true, "prompt"},
		{"review-path-missing", []string{"{instruction}"}, rev(map[string]any{"path": filepath.Join(t.TempDir(), "missing-review"), "stdin": "none"}), false, ""},
		{"review-path-relative", []string{"{instruction}"}, rev(map[string]any{"path": "bin/review", "stdin": "none"}), true, Text("config.agent_path", "bin/review")},
		{"rules-dir-argv", []string{"--add-dir", "{rules_dir}", "{instruction}"}, rev(map[string]any{"stdin": "none"}), false, ""},
		{"rules-dir-env", []string{"{instruction}"}, rev(map[string]any{"stdin": "none", "env": map[string]any{"RULES": "{rules_dir}"}}), true, "placeholder"},
		{"ok", []string{"--file", "{prompt_file:guide}", "{instruction}"}, rev(map[string]any{"home_policy": "optional", "stdin": "none", "snapshot_spec": true, "spawns_helpers": false, "prompt_files": guideFile("guide.md", "{inspection}\n{prompt}")}), false, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			args := map[string]any{"start": []string{}, "resume": []string{}}
			if test.reviewArgs != nil {
				args["review"] = test.reviewArgs
			}
			doc := map[string]any{"schema_version": 2, "name": "helper", "path": executable, "args": args, "session": map[string]any{"mode": "none"}}
			if test.review != nil {
				doc["review"] = test.review
			}
			_, err := parseAgentDoc(t, "helper", doc)
			testassert.Eq(t, err != nil, test.bad, "err=%v", err)
			if test.bad && err != nil {
				testassert.ErrContains(t, err, "helper")
				testassert.ErrContains(t, err, test.want)
			}
		})
	}
}

func TestStartOnlyReviewerRejectedAndDoctorLeavesIt(t *testing.T) {
	_, dir := withTempAgentDir(t)
	writeAgentJSON(t, dir, "plain", minimalExternalAgentDoc("plain"))
	cfg := completeDefaultConfig()
	for _, scale := range TaskScales {
		cfg.Reviewers[scale]["PMQA"] = "plain"
	}
	data := testkit.MarshalJSON(t, cfg)
	testassert.ErrContains(t, testassert.ErrOf(ValidateJSON(data)), "args.review", "validate")
	path := writeRawScope(t, string(data))
	testassert.ErrContains(t, testassert.ErrOf3(Repair(nil)), "args.review", "repair")
	testassert.Eq(t, testkit.ReadFile(t, path), string(data), "doctor rewrote start-only reviewer")
}

func TestReviewAgentNamesFollowsDefinitions(t *testing.T) {
	testassert.True(t, HasReviewTemplate("codex") && contains(ReviewAgentNames(), "cursor"), "%v", ReviewAgentNames())
	_, dir := withTempAgentDir(t)
	writeAgentJSON(t, dir, "plain", minimalExternalAgentDoc("plain"))
	reviewer := minimalExternalAgentDoc("reviewer")
	reviewer["args"].(map[string]any)["review"] = []string{"--x", "{instruction}"}
	reviewer["review"] = map[string]any{"cwd": "root", "output_name": "out.txt", "stdin": "none", "output": map[string]any{"source": "stdout", "parse": "raw"}}
	writeAgentJSON(t, dir, "reviewer", reviewer)
	testassert.False(t, HasReviewTemplate("plain") || contains(ReviewAgentNames(), "plain"), "start-only should not be a reviewer")
	testassert.True(t, HasReviewTemplate("reviewer") && contains(ReviewAgentNames(), "reviewer"), "declared reviewer missing")
	testassert.True(t, HasReviewTemplate("claude"), "builtin claude should be a reviewer")
}

// The text for an agent without a restorable session points at kander resume and
// no longer promises that notify starts a process through a recovery channel.
func TestAgentNoResumeTextPointsAtResumeAndNoRecoveryChannel(t *testing.T) {
	for _, tc := range []struct{ lang, absent string }{{"en", "recovery"}, {"cn", "恢复通道"}, {"ja", "復旧"}} {
		t.Run(tc.lang, func(t *testing.T) {
			text := i18n.Text(tc.lang, "config.agent_no_resume", "opencode")
			for _, want := range []string{"opencode", "kander resume", "kander resume --agent"} {
				testassert.CheckContains(t, text, want)
			}
			testassert.CheckNotContains(t, text, tc.absent)
		})
	}
}
