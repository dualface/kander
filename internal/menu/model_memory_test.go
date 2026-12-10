package menu

import (
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

// switchPosition drives one position of the options panel through the same
// entry points the form uses.
type switchPosition struct {
	name      string
	setAgent  func(*Session, string)
	fields    func(*Session) []ModelField
	effective func(*config.Config) (model, effort string)
}

func executionPosition() switchPosition {
	return switchPosition{
		name:     "execution",
		setAgent: func(s *Session, agent string) { s.SetExecutionAgent("large", agent) },
		fields:   func(s *Session) []ModelField { return s.ExecutionModelFieldsFor("large") },
		effective: func(cfg *config.Config) (string, string) {
			entry := cfg.Models.Kanban[cfg.KanbanAgents["large"]]
			return config.KanbanModelFor(entry, "large"), entry["large_effort"]
		},
	}
}

func reviewPosition() switchPosition {
	return switchPosition{
		name:     "review",
		setAgent: func(s *Session, agent string) { s.SetReviewer("large", "PMQA", agent) },
		fields:   func(s *Session) []ModelField { return s.ReviewModelFieldsFor("PMQA", "large") },
		effective: func(cfg *config.Config) (string, string) {
			return config.ReviewModelFor(cfg, config.ReviewerFor(cfg, "large", "PMQA"), "PMQA", "large")
		},
	}
}

func chatPosition() switchPosition {
	return switchPosition{
		name:     "chat",
		setAgent: func(s *Session, agent string) { s.SetChatAgent(agent) },
		fields:   func(s *Session) []ModelField { return s.ChatModelFieldsFor() },
		effective: func(cfg *config.Config) (string, string) {
			_, model, effort := config.ResolveChat(cfg)
			return model, effort
		},
	}
}

func typeModel(s *Session, position switchPosition, index int, value string) {
	field := position.fields(s)[index]
	field.Set(value)
	s.NoteModelOverride(field, value)
}

func wantShown(t *testing.T, s *Session, position switchPosition, model, effort string) {
	t.Helper()
	fields := position.fields(s)
	if got := fields[0].Value(); got != model {
		t.Fatalf("shown model=%q want %q", got, model)
	}
	if len(fields) > 1 {
		if got := fields[1].Value(); got != effort {
			t.Fatalf("shown effort=%q want %q", got, effort)
		}
	}
	if gotModel, gotEffort := position.effective(s.Config); gotModel != model || gotEffort != effort {
		t.Fatalf("effective=%q/%q want %q/%q", gotModel, gotEffort, model, effort)
	}
}

// savedConfig reloads what a save of the session would put in force.
func savedConfig(t *testing.T, s *Session, overlayPath string) *config.Config {
	t.Helper()
	if _, err := s.Save(); err != nil {
		t.Fatal(err)
	}
	if !s.EditingOverlay() {
		cfg, err := config.LoadScope(false)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	raw, err := config.LoadScopeDocument(false)
	if err != nil {
		t.Fatal(err)
	}
	overlay, err := config.ReadOverlayFile(overlayPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.MergeOverlayOnRaw(raw, overlay)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// sessionWith saves a config changed by edit and opens a session on it.
func sessionWith(t *testing.T, target string, edit func(*config.Config), overlay map[string]any) (*Session, string) {
	t.Helper()
	base, path := tempOverlaySession(t)
	cfg := base.Config
	if edit != nil {
		edit(cfg)
	}
	if _, err := config.Save(cfg); err != nil {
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
	if err := s.SetTarget(target); err != nil {
		t.Fatal(err)
	}
	return s, path
}

func TestSwitchingBackRestoresTheTypedModel(t *testing.T) {
	for _, target := range []string{config.TargetScope, config.TargetOverlay} {
		for _, position := range []switchPosition{executionPosition(), reviewPosition(), chatPosition()} {
			t.Run(target+"/"+position.name, func(t *testing.T) {
				s, path := sessionWith(t, target, nil, nil)
				position.setAgent(s, "claude")
				position.setAgent(s, "grok")
				position.setAgent(s, "claude")
				typeModel(s, position, 0, "m1")
				typeModel(s, position, 1, "low")
				position.setAgent(s, "grok")
				position.setAgent(s, "claude")
				wantShown(t, s, position, "m1", "low")
				if target == config.TargetOverlay {
					keys := map[string][]string{
						"execution": {"models", "kanban", "claude", "large_model"},
						"review":    {"models", "review_roles", "PMQA", "large_model"},
						"chat":      {"models", "chat", "claude", "model"},
					}
					if got, _ := config.OverlayGet(s.overlayRaw, keys[position.name]...); got != "m1" {
						t.Fatalf("overlay model=%v", got)
					}
					if position.name == "review" {
						if got, _ := config.OverlayGet(s.overlayRaw, "models", "review_roles", "PMQA", "large_agent"); got != "claude" {
							t.Fatalf("overlay owner=%v", got)
						}
					}
				}
				loaded := savedConfig(t, s, path)
				if model, effort := position.effective(loaded); model != "m1" || effort != "low" {
					t.Fatalf("saved=%q/%q", model, effort)
				}
			})
		}
	}
}

func TestSwitchingBackKeepsAChosenCLIDefault(t *testing.T) {
	cases := []struct {
		position switchPosition
		target   string
		edit     func(*config.Config)
	}{
		{executionPosition(), config.TargetScope, nil},
		{executionPosition(), config.TargetOverlay, nil},
		{chatPosition(), config.TargetScope, nil},
		// A review role can hold the CLI default only while its reviewer has no
		// saved model; the built-in default must still not replace the choice.
		{reviewPosition(), config.TargetScope, func(cfg *config.Config) { cfg.Models.Review["claude"]["model"] = "" }},
	}
	for _, tc := range cases {
		t.Run(tc.target+"/"+tc.position.name, func(t *testing.T) {
			s, _ := sessionWith(t, tc.target, tc.edit, nil)
			tc.position.setAgent(s, "claude")
			tc.position.setAgent(s, "grok")
			tc.position.setAgent(s, "claude")
			typeModel(s, tc.position, 0, "")
			tc.position.setAgent(s, "grok")
			tc.position.setAgent(s, "claude")
			if got := tc.position.fields(s)[0].Value(); got != "" {
				t.Fatalf("chosen CLI default was replaced by %q", got)
			}
		})
	}
}

func TestSwitchFallsBackToSavedThenBuiltinThenEmpty(t *testing.T) {
	setModel := map[string]func(*config.Config, string, string){
		"execution": func(cfg *config.Config, agent, value string) { cfg.Models.Kanban[agent]["large_model"] = value },
		"review":    func(cfg *config.Config, agent, value string) { cfg.Models.Review[agent]["model"] = value },
		"chat": func(cfg *config.Config, agent, value string) {
			cfg.Models.Chat[agent]["model"] = value
		},
	}
	builtin := map[string]string{
		"execution": config.DefaultModels().Kanban["claude"]["large_model"],
		"review":    config.DefaultModels().Review["claude"]["model"],
		"chat":      config.DefaultModels().Chat["claude"]["model"],
	}
	for _, position := range []switchPosition{executionPosition(), reviewPosition(), chatPosition()} {
		cases := []struct{ name, agent, saved, want string }{
			{"saved", "claude", "saved-model", "saved-model"},
			{"builtin", "claude", "", builtin[position.name]},
			{"empty", "grok", "", ""},
		}
		for _, tc := range cases {
			t.Run(position.name+"/"+tc.name, func(t *testing.T) {
				if tc.name == "builtin" && tc.want == "" {
					t.Fatal("fixture needs a built-in model")
				}
				s, path := sessionWith(t, config.TargetScope, func(cfg *config.Config) {
					// Start every position away from the agent under test.
					cfg.KanbanAgents["large"], cfg.ChatAgent, cfg.Reviewers["large"]["PMQA"] = "codex", "codex", "codex"
					setModel[position.name](cfg, tc.agent, tc.saved)
				}, nil)
				position.setAgent(s, tc.agent)
				if got := position.fields(s)[0].Value(); got != tc.want {
					t.Fatalf("shown model=%q want %q", got, tc.want)
				}
				if got, _ := position.effective(savedConfig(t, s, path)); got != tc.want {
					t.Fatalf("saved model=%q want %q", got, tc.want)
				}
			})
		}
	}
}

func TestSwitchPrefersTheRoleValuesBoundToTheAgent(t *testing.T) {
	s, _ := sessionWith(t, config.TargetScope, func(cfg *config.Config) {
		entry := cfg.Models.ReviewRoles["PMQA"]
		entry["large_agent"], entry["large_model"] = "claude", "bound-model"
	}, nil)
	position := reviewPosition()
	position.setAgent(s, "claude")
	wantShown(t, s, position, "bound-model", s.Config.Models.Review["claude"]["effort"])
}

func TestOpeningThePanelDoesNotApplyBuiltinDefaults(t *testing.T) {
	s, _ := sessionWith(t, config.TargetScope, func(cfg *config.Config) {
		cfg.KanbanAgents["large"], cfg.ChatAgent, cfg.Reviewers["large"]["PMQA"] = "claude", "claude", "claude"
		cfg.Models.Kanban["claude"]["large_model"] = ""
		cfg.Models.Review["claude"]["model"] = ""
		cfg.Models.Chat["claude"]["model"] = ""
	}, nil)
	for _, position := range []switchPosition{executionPosition(), reviewPosition(), chatPosition()} {
		if got := position.fields(s)[0].Value(); got != "" {
			t.Fatalf("%s opened with %q", position.name, got)
		}
		// Selecting the current agent again is not a switch.
		position.setAgent(s, "claude")
		if got := position.fields(s)[0].Value(); got != "" {
			t.Fatalf("%s reselect changed the model to %q", position.name, got)
		}
	}
}

func TestSwitchToAnAgentWithoutEffortLeavesEffortEmpty(t *testing.T) {
	for _, target := range []string{config.TargetScope, config.TargetOverlay} {
		for _, position := range []switchPosition{executionPosition(), reviewPosition(), chatPosition()} {
			t.Run(target+"/"+position.name, func(t *testing.T) {
				s, path := sessionWith(t, target, nil, nil)
				position.setAgent(s, "claude")
				typeModel(s, position, 1, "low")
				position.setAgent(s, "cursor")
				if fields := position.fields(s); len(fields) != 1 {
					t.Fatalf("cursor shows %d fields", len(fields))
				}
				if _, effort := position.effective(s.Config); effort != "" {
					t.Fatalf("effort=%q", effort)
				}
				if _, effort := position.effective(savedConfig(t, s, path)); effort != "" {
					t.Fatalf("saved effort=%q", effort)
				}
			})
		}
	}
}

func TestProjectChatSwitchWritesOnlyValuesThatDifferFromInherited(t *testing.T) {
	t.Run("inherited value stays inherited", func(t *testing.T) {
		s, _ := sessionWith(t, config.TargetOverlay, func(cfg *config.Config) { cfg.ChatAgent = "codex" }, nil)
		s.SetChatAgent("claude")
		if config.OverlayHas(s.overlayRaw, "models", "chat") {
			t.Fatalf("inherited values were written: %#v", s.overlayRaw)
		}
	})
	t.Run("a different value is written", func(t *testing.T) {
		s, _ := sessionWith(t, config.TargetOverlay, func(cfg *config.Config) {
			cfg.ChatAgent = "codex"
			cfg.Models.Chat["claude"]["model"] = ""
		}, nil)
		s.SetChatAgent("claude")
		want := config.DefaultModels().Chat["claude"]["model"]
		if got, _ := config.OverlayGet(s.overlayRaw, "models", "chat", "claude", "model"); got != want {
			t.Fatalf("overlay model=%v want %q", got, want)
		}
		if s.FieldOverridden("models", "chat", "claude", "effort") {
			t.Fatalf("unchanged effort was written: %#v", s.overlayRaw)
		}
	})
	t.Run("a redundant override is dropped", func(t *testing.T) {
		overlay := map[string]any{}
		config.OverlaySet(overlay, "project-model", "models", "chat", "claude", "model")
		s, _ := sessionWith(t, config.TargetScope, func(cfg *config.Config) {
			cfg.ChatAgent = "claude"
			cfg.Models.Chat["claude"]["model"] = "global-model"
		}, overlay)
		// A model typed on the Global tab is session input for both tabs.
		typeModel(s, chatPosition(), 0, "global-model")
		s.SetChatAgent("codex")
		if err := s.SetTarget(config.TargetOverlay); err != nil {
			t.Fatal(err)
		}
		s.SetChatAgent("claude")
		wantShown(t, s, chatPosition(), "global-model", s.Config.Models.Chat["claude"]["effort"])
		if config.OverlayHas(s.overlayRaw, "models", "chat") {
			t.Fatalf("override equal to the inherited value remained: %#v", s.overlayRaw)
		}
	})
}

func TestSessionModelMemoryIsNotPersisted(t *testing.T) {
	s, path := sessionWith(t, config.TargetOverlay, nil, nil)
	position := executionPosition()
	position.setAgent(s, "claude")
	typeModel(s, position, 0, "session-only")
	position.setAgent(s, "codex")
	savedConfig(t, s, path)
	overlay, err := config.ReadOverlayFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if config.OverlayHas(overlay, "models", "kanban", "claude") {
		t.Fatalf("memory reached the overlay: %#v", overlay)
	}
	stored, err := config.LoadScope(false)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := NewSessionForTest(stored)
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.AttachOverlay(s.OverlayLocation, overlay); err != nil {
		t.Fatal(err)
	}
	if err := reopened.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	position.setAgent(reopened, "claude")
	if got := position.fields(reopened)[0].Value(); got != stored.Models.Kanban["claude"]["large_model"] {
		t.Fatalf("reopened panel shows %q", got)
	}
}

// A tab that only showed a value must not replace what the user typed on the
// other tab.
func TestShownValueDoesNotReplaceTypedInputOnTheOtherTab(t *testing.T) {
	for _, position := range []switchPosition{executionPosition(), reviewPosition(), chatPosition()} {
		t.Run(position.name, func(t *testing.T) {
			s, path := sessionWith(t, config.TargetOverlay, func(cfg *config.Config) {
				cfg.KanbanAgents["large"], cfg.ChatAgent, cfg.Reviewers["large"]["PMQA"] = "claude", "claude", "claude"
			}, nil)
			typeModel(s, position, 0, "typed-model")
			position.setAgent(s, "codex")
			setTarget(t, s, config.TargetScope)
			position.setAgent(s, "codex")
			setTarget(t, s, config.TargetOverlay)
			position.setAgent(s, "claude")
			if got := position.fields(s)[0].Value(); got != "typed-model" {
				t.Fatalf("shown model=%q", got)
			}
			if got, _ := position.effective(savedConfig(t, s, path)); got != "typed-model" {
				t.Fatalf("saved model=%q", got)
			}
		})
	}
}

// Without typed input, what one tab showed stays on that tab.
func TestShownValueStaysOnItsTab(t *testing.T) {
	for _, position := range []switchPosition{executionPosition(), reviewPosition(), chatPosition()} {
		t.Run(position.name, func(t *testing.T) {
			overlay := map[string]any{}
			var path []string
			switch position.name {
			case "execution":
				path = []string{"models", "kanban", "claude", "large_model"}
			case "review":
				path = []string{"models", "review_roles", "PMQA", "large_model"}
				config.OverlaySet(overlay, "claude", "models", "review_roles", "PMQA", "large_agent")
			case "chat":
				path = []string{"models", "chat", "claude", "model"}
			}
			config.OverlaySet(overlay, "project-model", path...)
			s, _ := sessionWith(t, config.TargetOverlay, func(cfg *config.Config) {
				cfg.KanbanAgents["large"], cfg.ChatAgent, cfg.Reviewers["large"]["PMQA"] = "claude", "claude", "claude"
			}, overlay)
			position.setAgent(s, "codex")
			setTarget(t, s, config.TargetScope)
			position.setAgent(s, "codex")
			setTarget(t, s, config.TargetOverlay)
			position.setAgent(s, "claude")
			if got := position.fields(s)[0].Value(); got != "project-model" {
				t.Fatalf("shown model=%q", got)
			}
			if got, _ := config.OverlayGet(s.overlayRaw, path...); got != "project-model" {
				t.Fatalf("overlay model=%v", got)
			}
		})
	}
}

// A models.chat section without the target agent has nothing saved for it, so the
// built-in Chat default comes before the large execution values Chat runs with.
func TestChatSwitchWithoutASavedEntryUsesTheBuiltinDefault(t *testing.T) {
	builtin := config.DefaultModels().Chat["claude"]
	for _, target := range []string{config.TargetScope, config.TargetOverlay} {
		t.Run(target, func(t *testing.T) {
			s, path := sessionWith(t, target, func(cfg *config.Config) {
				cfg.ChatAgent = "codex"
				delete(cfg.Models.Chat, "claude")
				cfg.Models.Kanban["claude"]["large_model"] = "custom-large"
				cfg.Models.Kanban["claude"]["large_effort"] = "low"
			}, nil)
			s.SetChatAgent("claude")
			wantShown(t, s, chatPosition(), builtin["model"], builtin["effort"])
			model, effort := chatPosition().effective(savedConfig(t, s, path))
			if model != builtin["model"] || effort != builtin["effort"] {
				t.Fatalf("saved=%q/%q", model, effort)
			}
		})
	}
	t.Run("a saved field of a partial entry wins", func(t *testing.T) {
		s, _ := sessionWith(t, config.TargetScope, func(cfg *config.Config) {
			cfg.ChatAgent = "codex"
			cfg.Models.Chat["claude"] = map[string]string{"model": "saved-chat"}
			cfg.Models.Kanban["claude"]["large_effort"] = "low"
		}, nil)
		s.SetChatAgent("claude")
		wantShown(t, s, chatPosition(), "saved-chat", builtin["effort"])
	})
	// A custom agent has no built-in default: model and effort are the CLI default,
	// while Chat on it without a switch still runs the large execution values.
	installGlobalAgentDefs(t, map[string]map[string]any{
		"helper": {
			"path":    "helper-cli",
			"args":    map[string]any{"start": []string{"--model", "{model}", "--effort", "{effort}", "--session-id", "{session}"}, "resume": []string{"--resume", "{session}"}},
			"session": map[string]any{"mode": "generated"},
		},
	})
	for _, target := range []string{config.TargetScope, config.TargetOverlay} {
		t.Run("custom agent/"+target, func(t *testing.T) {
			s, path := sessionWith(t, target, func(cfg *config.Config) {
				cfg.ChatAgent = "codex"
				cfg.Models.Kanban["helper"] = map[string]string{
					"large_model": "helper-large", "small_model": "helper-small",
					"large_effort": "low", "small_effort": "low",
				}
				delete(cfg.Models.Chat, "helper")
			}, nil)
			unswitched := config.Clone(s.Config)
			unswitched.ChatAgent = "helper"
			if _, model, effort := config.ResolveChat(unswitched); model != "helper-large" || effort != "low" {
				t.Fatalf("unswitched=%q/%q", model, effort)
			}
			s.SetChatAgent("helper")
			wantShown(t, s, chatPosition(), "", "")
			if target == config.TargetOverlay {
				for _, field := range []string{"model", "effort"} {
					if got, ok := config.OverlayGet(s.overlayRaw, "models", "chat", "helper", field); !ok || got != "" {
						t.Fatalf("overlay %s=%v present=%v", field, got, ok)
					}
				}
			}
			model, effort := chatPosition().effective(savedConfig(t, s, path))
			if model != "" || effort != "" {
				t.Fatalf("saved=%q/%q", model, effort)
			}
		})
	}
}

func setTarget(t *testing.T, s *Session, target string) {
	t.Helper()
	if err := s.SetTarget(target); err != nil {
		t.Fatal(err)
	}
}
