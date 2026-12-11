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
	cfg.KanbanAgents["frontier"], cfg.KanbanAgents["hard"], cfg.KanbanAgents["standard"], cfg.KanbanAgents["routine"], cfg.ChatAgent = "codex", "codex", "codex", "codex", "codex"
	for _, tier := range config.ExecutionTiers {
		cfg.Models.Kanban["claude"][tier+"_model"] = ""
		cfg.Models.Kanban["claude"][tier+"_effort"] = ""
	}
	cfg.Models.Chat["claude"] = map[string]string{"model": "", "effort": ""}
}

func TestPassingOverAnExecutionAgentKeepsItsSavedModels(t *testing.T) {
	for _, tier := range config.ExecutionTiers {
		t.Run(tier, func(t *testing.T) {
			s, _ := sessionWith(t, config.TargetScope, claudeWithCLIDefaults, nil)
			wantUnchanged(t, s, func() {
				s.SetExecutionAgent(tier, "claude")
				s.SetExecutionAgent(tier, "grok")
			}, []string{"models", "kanban", "claude"})
			if got, _ := storedObject(t, "kanban_agents", tier); got != "grok" {
				t.Fatalf("kanban_agents.%s=%v", tier, got)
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
		s.SetExecutionAgent("hard", agent)
	}
	want := config.DefaultModels().Kanban["claude"]["hard_model"]
	if got := savedConfig(t, s, path).Models.Kanban["claude"]["hard_model"]; got != want {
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
	if entry["hard_model"] != "m1" || entry["hard_effort"] != shownEffort {
		t.Fatalf("saved=%q/%q want m1/%q", entry["hard_model"], entry["hard_effort"], shownEffort)
	}
}

func TestReturningToTheOriginalAgentChangesNothing(t *testing.T) {
	s, _ := sessionWith(t, config.TargetScope, claudeWithCLIDefaults, nil)
	wantUnchanged(t, s, func() {
		for _, agent := range []string{"claude", "codex"} {
			s.SetExecutionAgent("hard", agent)
		}
	}, []string{"models", "kanban", "claude"}, []string{"models", "kanban", "codex"})
}

// sessionOnTrimmedConfig opens a session on a config.json that lacks the section
// at path, as a hand-written or older file does.
func sessionOnTrimmedConfig(t *testing.T, edit func(*config.Config), overlay map[string]any, path ...string) *Session {
	t.Helper()
	base, _ := sessionWith(t, config.TargetScope, edit, nil)
	raw, err := config.LoadScopeDocument(false)
	if err != nil {
		t.Fatal(err)
	}
	config.OverlayDelete(raw, path...)
	data, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	file, err := config.ConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0o600); err != nil {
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
	if err := s.AttachOverlay(base.OverlayLocation, overlay); err != nil {
		t.Fatal(err)
	}
	return s
}

// A config.json without Chat entries derives them from the execution models,
// project overrides included. Passing over an agent must leave the Project tab,
// before any save, deriving them still.
func TestPassingOverKeepsTheProjectTabInheritingTheChatModel(t *testing.T) {
	codex := func(globalModel string) func(*config.Config) {
		return func(cfg *config.Config) {
			cfg.KanbanAgent, cfg.KanbanAgents["hard"], cfg.ChatAgent = "codex", "codex", "codex"
			cfg.Models.Kanban["claude"]["hard_model"] = globalModel
		}
	}
	overlay := func() map[string]any {
		out := map[string]any{}
		config.OverlaySet(out, "claude", "chat_agent")
		config.OverlaySet(out, "sonnet", "models", "kanban", "claude", "hard_model")
		return out
	}
	wantInherited := func(t *testing.T, s *Session) {
		t.Helper()
		setTarget(t, s, config.TargetOverlay)
		if _, model, _ := config.ResolveChat(s.Config); model != "sonnet" {
			t.Fatalf("project chat model=%q want sonnet", model)
		}
		if config.OverlayHas(s.scopeRaw, "models", "chat") {
			t.Fatalf("project base gained %#v", s.scopeRaw["models"])
		}
	}
	for name, globalModel := range map[string]string{"nothing written": "opus", "a value written and taken back": ""} {
		t.Run("Chat Agent/"+name, func(t *testing.T) {
			s := sessionOnTrimmedConfig(t, codex(globalModel), overlay(), "models", "chat")
			s.SetChatAgent("claude")
			s.SetChatAgent("grok")
			wantInherited(t, s)
		})
	}
	t.Run("execution agent/no models section", func(t *testing.T) {
		s := sessionOnTrimmedConfig(t, codex("opus"), overlay(), "models")
		// A model typed on the Project tab is what the Global switch writes.
		setTarget(t, s, config.TargetOverlay)
		s.SetExecutionAgent("hard", "claude")
		typeModel(s, executionPosition(), 0, "sonnet")
		setTarget(t, s, config.TargetScope)
		s.SetExecutionAgent("hard", "claude")
		s.SetExecutionAgent("hard", "codex")
		wantInherited(t, s)
	})
}

// A save commits what the selector shows, so a later switch does not take the
// saved values back.
func TestASavedSelectionIsNoLongerPassedOver(t *testing.T) {
	s, path := sessionWith(t, config.TargetScope, claudeWithCLIDefaults, nil)
	s.SetExecutionAgent("hard", "claude")
	savedConfig(t, s, path)
	s.SetExecutionAgent("hard", "grok")
	want := config.DefaultModels().Kanban["claude"]["hard_model"]
	if got := savedConfig(t, s, path).Models.Kanban["claude"]["hard_model"]; got != want {
		t.Fatalf("saved model=%q want %q", got, want)
	}
}
