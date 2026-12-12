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
		if name == "codex" {
			want := []string{"gpt-6.3-astra", "gpt-6.2-sol", "gpt-6.1-sol"}
			if !slices.Equal(ids, want) {
				t.Fatalf("%s: model_choices=%v, want %v", name, ids, want)
			}
		} else if !slices.IsSorted(ids) {
			t.Fatalf("%s: model_choices are not sorted: %v", name, ids)
		}
		var d AgentModelDefaults
		var effortChoices []string
		if emb.Models != nil {
			d = emb.Models.Defaults
			effortChoices = emb.Models.EffortChoices
		}
		if name == "codex" && (d.LargeModel != "gpt-6.2-sol" || d.SmallModel != "gpt-6.2-sol" || d.ReviewModel != "gpt-6.2-sol") {
			t.Fatalf("%s: unexpected default models: %+v", name, d)
		}
		// droid has no list, so its model field stays free text.
		for _, model := range []string{d.LargeModel, d.SmallModel, d.ReviewModel} {
			if len(ids) > 0 && model != "" && !slices.Contains(ids, model) {
				t.Fatalf("%s: default model %q is not in model_choices %v", name, model, ids)
			}
		}
		if !emb.effectiveSupportsEffort() {
			if len(effortChoices) > 0 {
				t.Fatalf("%s: effort_choices without supports_effort", name)
			}
			continue
		}
		for _, effort := range []string{d.LargeEffort, d.SmallEffort, d.ReviewEffort} {
			if effort != "" && !slices.Contains(effortChoices, effort) {
				t.Fatalf("%s: default effort %q is not in effort_choices %v", name, effort, effortChoices)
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
			if err != nil {
				t.Fatal(err)
			}
			var definition map[string]any
			if err := json.Unmarshal(data, &definition); err != nil {
				t.Fatal(err)
			}
			modelsObj := definition["models"].(map[string]any)
			modelsObj[test.field] = test.value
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
	modelsObj := definition["models"].(map[string]any)
	delete(modelsObj, "choices")
	delete(modelsObj, "effort_choices")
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
	if err != nil {
		t.Fatal(err)
	}
	reported := false
	for _, item := range cfg.Ignored {
		if item.Kind == IgnoredField && item.PathString() == "agents.claude.model_choices" {
			reported = true
		}
	}
	if !reported || !HasAgent("claude") {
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
		if _, err := Load(false); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}
