package config

import "testing"

// A saved legacy shared model must not be hidden by a built-in size default,
// neither on load nor after a doctor repair.
func TestSavedSharedModelWinsOverSizeDefaults(t *testing.T) {
	payload := func() map[string]any {
		return minimalPayload(map[string]any{
			"kanban_agent": "agy",
			"chat_agent":   "agy",
			"models": map[string]any{"kanban": map[string]any{
				"agy":    map[string]any{"model": "gemini-4-carbon"},
				"codex":  map[string]any{"model": "shared", "large_model": "explicit"},
				"cursor": map[string]any{"model": "ignored"},
			}},
		})
	}
	for name, load := range map[string]func() (*Config, error){
		"validate": func() (*Config, error) { return Validate(payload()) },
		"repair":   func() (*Config, error) { return repairValues(payload()) },
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := load()
			if err != nil {
				t.Fatal(err)
			}
			for _, tier := range ExecutionTiers {
				if got := KanbanModelFor(cfg.Models.Kanban["agy"], tier); got != "gemini-4-carbon" {
					t.Fatalf("agy %s=%q", tier, got)
				}
			}
			if _, model, _ := ResolveChat(cfg); model != "gemini-4-carbon" {
				t.Fatalf("chat=%q", model)
			}
			codex := cfg.Models.Kanban["codex"]
			if hard, frontier, standard, routine := KanbanModelFor(codex, "hard"), KanbanModelFor(codex, "frontier"), KanbanModelFor(codex, "standard"), KanbanModelFor(codex, "routine"); hard != "explicit" || frontier != "explicit" || standard != "shared" || routine != "shared" {
				t.Fatalf("codex hard=%q frontier=%q standard=%q routine=%q", hard, frontier, standard, routine)
			}
			want := DefaultModels().Kanban["cursor"]["hard_model"]
			if got := cfg.Models.Kanban["cursor"]["hard_model"]; got != want {
				t.Fatalf("cursor hard=%q want %q", got, want)
			}
		})
	}
}
