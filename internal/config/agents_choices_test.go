package config

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// Every built-in model default must be offered by the options panel, so the
// panel never shows a built-in default as a foreign value.
func TestModelChoicesCoverBuiltinDefaults(t *testing.T) {
	listed := []string{"claude", "codex", "opencode", "grok", "pi", "cursor", "devin", "kimi", "agy"}
	for _, name := range ExecutionAgents {
		emb, _ := embeddedByName(name)
		choices := ModelChoices(name)
		if slices.Contains(listed, name) != (len(choices) > 0) {
			t.Fatalf("%s: model_choices=%v", name, choices)
		}
		ids := make([]string, 0, len(choices))
		for _, choice := range choices {
			ids = append(ids, choice.ID)
		}
		// The panel keeps the definition order, so each list is sorted by ID.
		if !slices.IsSorted(ids) {
			t.Fatalf("%s: model_choices are not sorted: %v", name, ids)
		}
		// droid has no list, so its model field stays free text.
		for _, model := range []string{emb.LargeModel, emb.SmallModel, emb.Model} {
			if len(ids) > 0 && model != "" && !slices.Contains(ids, model) {
				t.Fatalf("%s: default model %q is not in model_choices %v", name, model, ids)
			}
		}
		if !emb.SupportsEffort {
			if len(emb.EffortChoices) > 0 {
				t.Fatalf("%s: effort_choices without supports_effort", name)
			}
			continue
		}
		for _, effort := range []string{emb.LargeEffort, emb.SmallEffort, emb.Effort} {
			if effort != "" && !slices.Contains(emb.EffortChoices, effort) {
				t.Fatalf("%s: default effort %q is not in effort_choices %v", name, effort, emb.EffortChoices)
			}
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
	if got := EffortChoices("devin", ""); got != nil {
		t.Fatalf("devin efforts=%v", got)
	}
}

func TestChoicesBelongToTheBuiltinNameOnly(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Agents = map[string]AgentDefinition{"my-claude": {Path: "claude", Dialect: "claude"}}
	if !AgentSupportsEffort(cfg, "my-claude") {
		t.Fatal("the dialect still decides effort support")
	}
	if ModelChoices("my-claude") != nil || EffortChoices("my-claude", "opus[1m]") != nil {
		t.Fatal("a custom agent must not take the lists of its dialect")
	}
	// Returned lists are copies.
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
		{"empty id", "codex", "model_choices", []any{map[string]any{"id": ""}}, "model_choices.id"},
		{"padded id", "codex", "model_choices", []any{map[string]any{"id": " gpt"}}, "model_choices.id"},
		{"duplicate id", "codex", "model_choices", []any{map[string]any{"id": "a"}, map[string]any{"id": "a"}}, "model_choices.id"},
		{"empty model effort", "codex", "model_choices", []any{map[string]any{"id": "a", "efforts": []any{""}}}, "model_choices.efforts"},
		{"duplicate model effort", "codex", "model_choices", []any{map[string]any{"id": "a", "efforts": []any{"low", "low"}}}, "model_choices.efforts"},
		{"unknown choice key", "codex", "model_choices", []any{map[string]any{"id": "a", "label": "A"}}, "label"},
		{"multi-line effort", "codex", "effort_choices", []any{"lo\nw"}, "effort_choices"},
		{"duplicate effort", "codex", "effort_choices", []any{"low", "low"}, "effort_choices"},
		{"efforts without effort support", "cursor", "effort_choices", []any{"low"}, "effort_choices"},
		{"model efforts without effort support", "cursor", "model_choices", []any{map[string]any{"id": "a", "efforts": []any{"low"}}}, "model_choices.efforts"},
	} {
		t.Run(test.name, func(t *testing.T) {
			data, err := embeddedAgentFS.ReadFile("agents/" + test.agent + ".json")
			if err != nil {
				t.Fatal(err)
			}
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
				"index.json":         {Data: []byte(`["` + test.agent + `"]`)},
				test.agent + ".json": {Data: invalid},
			})
			if err == nil || !strings.Contains(err.Error(), test.agent+".json") || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("missing file or field: %v", err)
			}
		})
	}
}

func TestDefinitionWithoutChoicesLoads(t *testing.T) {
	data, err := embeddedAgentFS.ReadFile("agents/codex.json")
	if err != nil {
		t.Fatal(err)
	}
	var definition map[string]any
	if err := json.Unmarshal(data, &definition); err != nil {
		t.Fatal(err)
	}
	delete(definition, "model_choices")
	delete(definition, "effort_choices")
	plain, err := json.Marshal(definition)
	if err != nil {
		t.Fatal(err)
	}
	_, agents, err := loadEmbeddedAgentsFrom(fstest.MapFS{
		"index.json": {Data: []byte(`["codex"]`)},
		"codex.json": {Data: plain},
	})
	if err != nil {
		t.Fatal(err)
	}
	if agents["codex"].ModelChoices != nil || agents["codex"].EffortChoices != nil {
		t.Fatalf("choices=%v %v", agents["codex"].ModelChoices, agents["codex"].EffortChoices)
	}
}

// The lists are built-in data only: a user agents entry that writes them gets
// no list, and the key is reported like any key this version does not know.
func TestUserAgentEntryDoesNotTakeChoices(t *testing.T) {
	setupHome(t)
	doc := scopeDocument(t)
	doc["agents"] = map[string]any{"claude": map[string]any{
		"model_choices": []any{map[string]any{"id": "mine"}},
	}}
	writeScope(t, doc)
	cfg, err := Load(false)
	if err != nil {
		t.Fatal(err)
	}
	reported := false
	for _, item := range cfg.Ignored {
		if item.Kind == IgnoredField && item.PathString() == "agents.claude.model_choices" {
			reported = true
		}
	}
	if !reported || !HasAgent(cfg, "claude") {
		t.Fatalf("the user model_choices key was not reported as an ignored key: %v", cfg.Ignored)
	}
	for _, choice := range ModelChoices("claude") {
		if choice.ID == "mine" {
			t.Fatal("a user entry changed the built-in list")
		}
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
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := cfg.Models.Kanban["codex"]["large_effort"]; !ok || got != "" {
		t.Fatalf("kanban effort=%q %v", got, ok)
	}
	cfg.ChatAgent = "codex"
	if _, _, effort := ResolveChat(cfg); effort != "" {
		t.Fatalf("chat effort=%q", effort)
	}
	if got := ExpandAgentArgs([]string{"--model", "{model}", "--effort", "{effort}"}, "gpt-6-luna", "", "", ""); !slices.Equal(got, []string{"--model", "gpt-6-luna"}) {
		t.Fatalf("argv=%q", got)
	}
	for name, models := range map[string]map[string]any{
		"spaces":       {"kanban": map[string]any{"codex": map[string]any{"large_effort": " "}}},
		"review empty": {"review": map[string]any{"codex": map[string]any{"effort": ""}}},
	} {
		doc := scopeDocument(t)
		doc["models"] = models
		writeScope(t, doc)
		if _, err := Load(false); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}
