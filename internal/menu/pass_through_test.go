package menu

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

// storedObject reads one object of the saved config.json document, and reports
// whether it is there.
func storedObject(t *testing.T, path ...string) (any, bool) {
	t.Helper()
	raw, err := config.LoadScopeDocument(false)
	if err != nil {
		t.Fatal(err)
	}
	return config.OverlayGet(raw, path...)
}

// wantUnchanged saves the session and requires every object to be what the
// config.json held before the panel changed anything.
func wantUnchanged(t *testing.T, s *Session, act func(), paths ...[]string) {
	t.Helper()
	type stored struct {
		value   any
		present bool
	}
	before := make([]stored, len(paths))
	for i, path := range paths {
		before[i].value, before[i].present = storedObject(t, path...)
	}
	act()
	if _, err := s.Save(); err != nil {
		t.Fatal(err)
	}
	for i, path := range paths {
		value, present := storedObject(t, path...)
		if present != before[i].present || !reflect.DeepEqual(value, before[i].value) {
			t.Fatalf("%v: saved %#v (present=%v), was %#v (present=%v)", path, value, present, before[i].value, before[i].present)
		}
	}
}

func claudeWithCLIDefaults(cfg *config.Config) {
	cfg.KanbanAgents["large"], cfg.KanbanAgents["small"], cfg.ChatAgent = "codex", "codex", "codex"
	for _, scale := range config.TaskScales {
		cfg.Models.Kanban["claude"][scale+"_model"] = ""
		cfg.Models.Kanban["claude"][scale+"_effort"] = ""
	}
	cfg.Models.Chat["claude"] = map[string]string{"model": "", "effort": ""}
}

func TestPassingOverAnExecutionAgentKeepsItsSavedModels(t *testing.T) {
	for _, scale := range config.TaskScales {
		t.Run(scale, func(t *testing.T) {
			s, _ := sessionWith(t, config.TargetScope, claudeWithCLIDefaults, nil)
			wantUnchanged(t, s, func() {
				s.SetExecutionAgent(scale, "claude")
				s.SetExecutionAgent(scale, "grok")
			}, []string{"models", "kanban", "claude"})
			if got, _ := storedObject(t, "kanban_agents", scale); got != "grok" {
				t.Fatalf("kanban_agents.%s=%v", scale, got)
			}
		})
	}
}

func TestPassingOverTheChatAgentKeepsItsEntry(t *testing.T) {
	cases := map[string]func(*config.Config){
		"explicit CLI default": claudeWithCLIDefaults,
		"no entry": func(cfg *config.Config) {
			claudeWithCLIDefaults(cfg)
			delete(cfg.Models.Chat, "claude")
		},
		"partial entry": func(cfg *config.Config) {
			claudeWithCLIDefaults(cfg)
			cfg.Models.Chat["claude"] = map[string]string{"model": "saved-chat"}
		},
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			s, _ := sessionWith(t, config.TargetScope, edit, nil)
			if _, present := storedObject(t, "models", "chat", "claude"); present != (name != "no entry") {
				t.Fatalf("fixture entry present=%v", present)
			}
			wantUnchanged(t, s, func() {
				s.SetChatAgent("claude")
				s.SetChatAgent("grok")
			}, []string{"models", "chat", "claude"})
			if got, _ := storedObject(t, "chat_agent"); got != "grok" {
				t.Fatalf("chat_agent=%v", got)
			}
		})
	}
}

func TestTheSelectedExecutionAgentTakesTheBuiltinDefault(t *testing.T) {
	s, path := sessionWith(t, config.TargetScope, claudeWithCLIDefaults, nil)
	for _, agent := range []string{"claude", "grok", "claude"} {
		s.SetExecutionAgent("large", agent)
	}
	want := config.DefaultModels().Kanban["claude"]["large_model"]
	if got := savedConfig(t, s, path).Models.Kanban["claude"]["large_model"]; got != want {
		t.Fatalf("saved model=%q want %q", got, want)
	}
}

func TestAnEditedPassingAgentKeepsWhatItShowed(t *testing.T) {
	s, path := sessionWith(t, config.TargetScope, claudeWithCLIDefaults, nil)
	position := executionPosition()
	position.setAgent(s, "claude")
	typeModel(s, position, 0, "m1")
	shownEffort := position.fields(s)[1].Value()
	if shownEffort == "" {
		t.Fatal("fixture needs a built-in effort")
	}
	position.setAgent(s, "grok")
	entry := savedConfig(t, s, path).Models.Kanban["claude"]
	if entry["large_model"] != "m1" || entry["large_effort"] != shownEffort {
		t.Fatalf("saved=%q/%q want m1/%q", entry["large_model"], entry["large_effort"], shownEffort)
	}
}

func TestReturningToTheOriginalAgentChangesNothing(t *testing.T) {
	s, _ := sessionWith(t, config.TargetScope, claudeWithCLIDefaults, nil)
	wantUnchanged(t, s, func() {
		for _, agent := range []string{"claude", "codex"} {
			s.SetExecutionAgent("large", agent)
		}
	}, []string{"models", "kanban", "claude"}, []string{"models", "kanban", "codex"})
}

// A config.json without models.chat derives every Chat entry from the execution
// models, project overrides included. Passing over an agent must leave the
// Project tab, before any save, deriving them still.
func TestPassingOverKeepsTheProjectTabInheritingTheChatModel(t *testing.T) {
	for name, globalModel := range map[string]string{"nothing written": "opus", "a value written and taken back": ""} {
		t.Run(name, func(t *testing.T) {
			base, _ := sessionWith(t, config.TargetScope, func(cfg *config.Config) {
				cfg.ChatAgent = "codex"
				cfg.Models.Kanban["claude"]["large_model"] = globalModel
			}, nil)
			raw, err := config.LoadScopeDocument(false)
			if err != nil {
				t.Fatal(err)
			}
			config.OverlayDelete(raw, "models", "chat")
			data, err := json.Marshal(raw)
			if err != nil {
				t.Fatal(err)
			}
			path, err := config.ConfigPath()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			stored, err := config.LoadScope(false)
			if err != nil {
				t.Fatal(err)
			}
			s, err := NewSessionForTest(stored)
			if err != nil {
				t.Fatal(err)
			}
			overlay := map[string]any{}
			config.OverlaySet(overlay, "claude", "chat_agent")
			config.OverlaySet(overlay, "sonnet", "models", "kanban", "claude", "large_model")
			if err := s.AttachOverlay(base.OverlayLocation, overlay); err != nil {
				t.Fatal(err)
			}
			s.SetChatAgent("claude")
			s.SetChatAgent("grok")
			setTarget(t, s, config.TargetOverlay)
			if _, model, _ := config.ResolveChat(s.Config); model != "sonnet" {
				t.Fatalf("project chat model=%q want sonnet", model)
			}
			if config.OverlayHas(s.scopeRaw, "models", "chat") {
				t.Fatalf("project base gained %#v", s.scopeRaw["models"])
			}
		})
	}
}

// A save commits what the selector shows, so a later switch does not take the
// saved values back.
func TestASavedSelectionIsNoLongerPassedOver(t *testing.T) {
	s, path := sessionWith(t, config.TargetScope, claudeWithCLIDefaults, nil)
	s.SetExecutionAgent("large", "claude")
	savedConfig(t, s, path)
	s.SetExecutionAgent("large", "grok")
	want := config.DefaultModels().Kanban["claude"]["large_model"]
	if got := savedConfig(t, s, path).Models.Kanban["claude"]["large_model"]; got != want {
		t.Fatalf("saved model=%q want %q", got, want)
	}
}
