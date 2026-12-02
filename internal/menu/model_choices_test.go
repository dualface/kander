package menu

import (
	"slices"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

func choiceValues(choices []Choice) []string {
	out := make([]string, 0, len(choices))
	for _, choice := range choices {
		out = append(out, choice.Value)
	}
	return out
}

func TestModelChoicesOrderForEveryPosition(t *testing.T) {
	for _, position := range []switchPosition{executionPosition(), reviewPosition(), chatPosition()} {
		t.Run(position.name, func(t *testing.T) {
			s, _ := sessionWith(t, config.TargetScope, nil, nil)
			position.setAgent(s, "codex")
			typeModel(s, position, 0, "gpt-6-luna")
			fields := position.fields(s)
			want := []string{"", "gpt-6.2-astra", "gpt-6.2-sol", "gpt-6-luna", "gpt-5.6-sol", CustomChoiceValue}
			efforts := []string{"", "low", "medium", "high", "xhigh", "max", CustomChoiceValue}
			if position.name == "review" {
				// An empty role value inherits the reviewer's, so review offers no CLI default.
				want, efforts = want[1:], efforts[1:]
			}
			if got := choiceValues(fields[0].Choices()); !slices.Equal(got, want) {
				t.Fatalf("model choices=%q", got)
			}
			if fields[0].IsEffort() || !fields[1].IsEffort() {
				t.Fatal("field kinds")
			}
			choices := fields[0].Choices()
			if (position.name != "review" && choices[0].Label != config.Text("config.cli_default")) || choices[len(choices)-1].Label != config.Text("menu.custom_value") {
				t.Fatalf("labels=%v", choices)
			}
			// gpt-6-luna lists its own efforts, without ultra.
			if got := choiceValues(fields[1].Choices()); !slices.Equal(got, efforts) {
				t.Fatalf("effort choices=%q", got)
			}
			// A model outside the list is offered as the current value, and the
			// effort falls back to the agent's general list.
			typeModel(s, position, 0, "my-model")
			typeModel(s, position, 1, "turbo")
			fields = position.fields(s)
			model := choiceValues(fields[0].Choices())
			if model[len(model)-2] != "my-model" || slices.Index(model, "my-model") != len(model)-2 {
				t.Fatalf("model choices=%q", model)
			}
			agentEfforts := []string{"", "low", "medium", "high", "xhigh", "max", "ultra", "turbo", CustomChoiceValue}
			if position.name == "review" {
				agentEfforts = agentEfforts[1:]
			}
			if got := choiceValues(fields[1].Choices()); !slices.Equal(got, agentEfforts) {
				t.Fatalf("effort choices=%q", got)
			}
			// The current effort survives a model change.
			typeModel(s, position, 0, "gpt-6.2-sol")
			if got := position.fields(s)[1].Value(); got != "turbo" {
				t.Fatalf("effort=%q", got)
			}
		})
	}
}

// A review field belongs to a role; its lists come from the reviewer.
func TestReviewChoicesUseTheReviewer(t *testing.T) {
	s, _ := sessionWith(t, config.TargetScope, nil, nil)
	s.SetReviewer("large", "PMQA", "claude")
	fields := s.ReviewModelFieldsFor("PMQA", "large")
	if fields[0].Agent != "PMQA" || !slices.Contains(choiceValues(fields[0].Choices()), "opus[1m]") {
		t.Fatalf("review choices=%q", choiceValues(fields[0].Choices()))
	}
}

func TestFieldsWithoutListsHaveNoChoices(t *testing.T) {
	edit := func(cfg *config.Config) {
		cfg.Agents = map[string]config.AgentDefinition{"my-claude": {Path: "claude", Dialect: "claude"}}
	}
	for _, agent := range []string{"devin", "my-claude"} {
		for _, position := range []switchPosition{executionPosition(), chatPosition()} {
			t.Run(agent+"/"+position.name, func(t *testing.T) {
				s, _ := sessionWith(t, config.TargetScope, edit, nil)
				position.setAgent(s, agent)
				fields := position.fields(s)
				if len(fields) == 0 {
					t.Fatal("no fields")
				}
				for _, field := range fields {
					if choices := field.Choices(); choices != nil {
						t.Fatalf("%s: choices=%v", field.FieldName(), choices)
					}
				}
			})
		}
	}
}

// An empty review role value inherits the reviewer's value, so the review
// fields offer the CLI default only where the inherited value is empty too.
func TestReviewChoicesOfferTheCLIDefaultOnlyWhenItRuns(t *testing.T) {
	s, _ := sessionWith(t, config.TargetScope, nil, nil)
	s.SetReviewer("large", "PMQA", "claude")
	fields := s.ReviewModelFieldsFor("PMQA", "large")
	if s.Config.Models.Review["claude"]["model"] == "" {
		t.Fatal("setup: the claude review default must be a model")
	}
	for _, field := range fields {
		if slices.Contains(choiceValues(field.Choices()), "") {
			t.Fatalf("%s offers a CLI default that resolves to the reviewer's value", field.FieldName())
		}
	}
	s.SetReviewer("large", "PMQA", "grok")
	fields = s.ReviewModelFieldsFor("PMQA", "large")
	if s.Config.Models.Review["grok"]["model"] != "" || fields[0].Value() != "" {
		t.Fatalf("setup: grok review model=%q", fields[0].Value())
	}
	if got := choiceValues(fields[0].Choices()); got[0] != "" {
		t.Fatalf("model choices=%q", got)
	}
	if model, _ := config.ReviewModelFor(s.Config, "grok", "PMQA", "large"); model != "" {
		t.Fatalf("an empty grok role model resolves to %q", model)
	}
}
