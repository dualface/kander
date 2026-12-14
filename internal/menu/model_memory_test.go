package menu

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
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
		setAgent: func(s *Session, agent string) { s.SetExecutionAgent("hard", agent) },
		fields:   func(s *Session) []ModelField { return s.ExecutionModelFieldsFor("hard") },
		effective: func(cfg *config.Config) (string, string) {
			entry := cfg.Models.Kanban[cfg.KanbanAgents["hard"]]
			return config.KanbanModelFor(entry, "hard"), config.KanbanEffortFor(entry, "hard")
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
	testassert.Eq(t, fields[0].Value(), model, "shown model")
	if len(fields) > 1 {
		testassert.Eq(t, fields[1].Value(), effort, "shown effort")
	}
	if gotModel, gotEffort := position.effective(s.Config); gotModel != model || gotEffort != effort {
		t.Fatalf("effective=%q/%q want %q/%q", gotModel, gotEffort, model, effort)
	}
}

// savedConfig reloads what a save of the session would put in force.
func savedConfig(t *testing.T, s *Session, overlayPath string) *config.Config {
	t.Helper()
	testassert.NoErr(t, testassert.ErrOf(s.Save()))
	if !s.EditingOverlay() {
		cfg, err := config.LoadScope(false)
		testassert.NoErr(t, err)
		return cfg
	}
	raw, err := config.LoadScopeDocument(false)
	testassert.NoErr(t, err)
	overlay, err := config.ReadOverlayFile(overlayPath)
	testassert.NoErr(t, err)
	cfg, err := config.MergeOverlayOnRaw(raw, overlay)
	testassert.NoErr(t, err)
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
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	stored, err := config.LoadScope(false)
	testassert.NoErr(t, err)
	s, err := NewSessionForTest(stored)
	testassert.NoErr(t, err)
	testassert.NoErr(t, s.AttachOverlay(base.OverlayLocation, overlay))
	testassert.NoErr(t, s.SetTarget(target))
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
						"execution": {"models", "kanban", "claude", "hard_model"},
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
		"execution": func(cfg *config.Config, agent, value string) { cfg.Models.Kanban[agent]["hard_model"] = value },
		"review":    func(cfg *config.Config, agent, value string) { cfg.Models.Review[agent]["model"] = value },
		"chat": func(cfg *config.Config, agent, value string) {
			cfg.Models.Chat[agent]["model"] = value
		},
	}
	builtin := map[string]string{
		"execution": config.DefaultModels().Kanban["claude"]["hard_model"],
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
				testassert.False(t, tc.name == "builtin" && tc.want == "", "fixture needs a built-in model")
				s, path := sessionWith(t, config.TargetScope, func(cfg *config.Config) {
					// Start every position away from the agent under test.
					cfg.KanbanAgents["hard"], cfg.ChatAgent, cfg.Reviewers["large"]["PMQA"] = "codex", "codex", "codex"
					setModel[position.name](cfg, tc.agent, tc.saved)
				}, nil)
				position.setAgent(s, tc.agent)
				testassert.Eq(t, position.fields(s)[0].Value(), tc.want, "shown model")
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
		cfg.KanbanAgents["hard"], cfg.ChatAgent, cfg.Reviewers["large"]["PMQA"] = "claude", "claude", "claude"
		cfg.Models.Kanban["claude"]["hard_model"] = ""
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
		testassert.False(t, config.OverlayHas(s.overlayRaw, "models", "chat"), "inherited values were written: %#v", s.overlayRaw)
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
		testassert.False(t, s.FieldOverridden("models", "chat", "claude", "effort"), "unchanged effort was written: %#v", s.overlayRaw)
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
		testassert.NoErr(t, s.SetTarget(config.TargetOverlay))
		s.SetChatAgent("claude")
		wantShown(t, s, chatPosition(), "global-model", s.Config.Models.Chat["claude"]["effort"])
		testassert.False(t, config.OverlayHas(s.overlayRaw, "models", "chat"), "override equal to the inherited value remained: %#v", s.overlayRaw)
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
	testassert.NoErr(t, err)
	testassert.False(t, config.OverlayHas(overlay, "models", "kanban", "claude"), "memory reached the overlay: %#v", overlay)
	stored, err := config.LoadScope(false)
	testassert.NoErr(t, err)
	reopened, err := NewSessionForTest(stored)
	testassert.NoErr(t, err)
	testassert.NoErr(t, reopened.AttachOverlay(s.OverlayLocation, overlay))
	testassert.NoErr(t, reopened.SetTarget(config.TargetOverlay))
	position.setAgent(reopened, "claude")
	if got := position.fields(reopened)[0].Value(); got != stored.Models.Kanban["claude"]["hard_model"] {
		t.Fatalf("reopened panel shows %q", got)
	}
}

// A tab that only showed a value must not replace what the user typed on the
// other tab.
func TestShownValueDoesNotReplaceTypedInputOnTheOtherTab(t *testing.T) {
	for _, position := range []switchPosition{executionPosition(), reviewPosition(), chatPosition()} {
		t.Run(position.name, func(t *testing.T) {
			s, path := sessionWith(t, config.TargetOverlay, func(cfg *config.Config) {
				cfg.KanbanAgents["hard"], cfg.ChatAgent, cfg.Reviewers["large"]["PMQA"] = "claude", "claude", "claude"
			}, nil)
			typeModel(s, position, 0, "typed-model")
			position.setAgent(s, "codex")
			setTarget(t, s, config.TargetScope)
			position.setAgent(s, "codex")
			setTarget(t, s, config.TargetOverlay)
			position.setAgent(s, "claude")
			testassert.Eq(t, position.fields(s)[0].Value(), "typed-model", "shown model")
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
				path = []string{"models", "kanban", "claude", "hard_model"}
			case "review":
				path = []string{"models", "review_roles", "PMQA", "large_model"}
				config.OverlaySet(overlay, "claude", "models", "review_roles", "PMQA", "large_agent")
			case "chat":
				path = []string{"models", "chat", "claude", "model"}
			}
			config.OverlaySet(overlay, "project-model", path...)
			s, _ := sessionWith(t, config.TargetOverlay, func(cfg *config.Config) {
				cfg.KanbanAgents["hard"], cfg.ChatAgent, cfg.Reviewers["large"]["PMQA"] = "claude", "claude", "claude"
			}, overlay)
			position.setAgent(s, "codex")
			setTarget(t, s, config.TargetScope)
			position.setAgent(s, "codex")
			setTarget(t, s, config.TargetOverlay)
			position.setAgent(s, "claude")
			testassert.Eq(t, position.fields(s)[0].Value(), "project-model", "shown model")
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
				cfg.Models.Kanban["claude"]["hard_model"] = "custom-large"
				cfg.Models.Kanban["claude"]["hard_effort"] = "low"
			}, nil)
			s.SetChatAgent("claude")
			wantShown(t, s, chatPosition(), builtin["model"], builtin["effort"])
			model, effort := chatPosition().effective(savedConfig(t, s, path))
			testassert.False(t, model != builtin["model"] || effort != builtin["effort"], "saved=%q/%q", model, effort)
		})
	}
	t.Run("a saved field of a partial entry wins", func(t *testing.T) {
		s, _ := sessionWith(t, config.TargetScope, func(cfg *config.Config) {
			cfg.ChatAgent = "codex"
			cfg.Models.Chat["claude"] = map[string]string{"model": "saved-chat"}
			cfg.Models.Kanban["claude"]["hard_effort"] = "low"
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
			testassert.False(t, model != "" || effort != "", "saved=%q/%q", model, effort)
		})
	}
}

func setTarget(t *testing.T, s *Session, target string) {
	t.Helper()
	testassert.NoErr(t, s.SetTarget(target))
}

func TestProjectTabHardSwitchMirrorsKanbanAgentAndRestores(t *testing.T) {
	s, path := projectSession(t, func(cfg *config.Config) {
		cfg.KanbanAgent = "claude"
		for _, tier := range config.ExecutionTiers {
			cfg.KanbanAgents[tier] = "claude"
		}
	}, "")

	s.SetExecutionAgent("hard", "codex")
	testassert.Eq(t, s.Config.KanbanAgent, "codex", "in-memory kanban_agent=%q want codex", s.Config.KanbanAgent)
	saved := savedOverlay(t, s, path)
	if got, _ := config.OverlayGet(saved, "kanban_agent"); got != "codex" {
		t.Fatalf("overlay kanban_agent=%v want codex", got)
	}
	reloaded, err := config.MergeOverlayOnRaw(s.scopeRaw, saved)
	testassert.NoErr(t, err)
	if reloaded.KanbanAgent != "codex" || reloaded.KanbanAgents["hard"] != "codex" {
		t.Fatalf("reloaded kanban_agent=%q hard=%q", reloaded.KanbanAgent, reloaded.KanbanAgents["hard"])
	}
	testassert.

		// Restoring hard inheritance clears the mirrored kanban_agent too.
		NoErr(t, s.RestoreInherit("kanban_agents", "hard"))
	testassert.False(t, config.OverlayHas(s.overlayRaw, "kanban_agent"), "RestoreInherit left kanban_agent in overlay: %#v", s.overlayRaw)
	testassert.Eq(t, s.Config.KanbanAgent, "claude", "after RestoreInherit kanban_agent=%q want claude", s.Config.KanbanAgent)

	// Restoring the execution section also clears kanban_agent.
	s.SetExecutionAgent("hard", "codex")
	testassert.NoErr(t, s.RestoreSection("execution"))
	testassert.False(t, config.OverlayHas(s.overlayRaw, "kanban_agent"), "RestoreSection left kanban_agent in overlay: %#v", s.overlayRaw)
	testassert.Eq(t, s.Config.KanbanAgent, "claude", "after RestoreSection kanban_agent=%q want claude", s.Config.KanbanAgent)
}

func TestProjectTabEditingHardPreservesInheritedFrontierOnSparseConfig(t *testing.T) {
	dir := t.TempDir()
	globalPath := filepath.Join(dir, "config.json")
	projectPath := filepath.Join(dir, ".kander-config.json")
	t.Setenv(config.EnvConfig, globalPath)
	sparseGlobal := `{
  "schema_version": 1,
  "welcome_complete": true,
  "kanban_agent": "claude",
  "kanban_agents": {
    "routine": "claude",
    "standard": "claude"
  },
  "launcher": "foreground",
  "reviewers": {
    "large": {"PMQA": "codex", "Security": "codex"},
    "small": {"PMQA": "codex", "Security": "codex"}
  }
}
`
	testassert.NoErr(t, os.WriteFile(globalPath, []byte(sparseGlobal), 0o600))
	sparseProject := `{
  "kanban_agents": {
    "hard": "claude"
  },
  "models": {
    "kanban": {
      "claude": {
        "hard_model": "claude-opus-custom",
        "hard_effort": "high"
      }
    }
  }
}
`
	testassert.NoErr(t, os.WriteFile(projectPath, []byte(sparseProject), 0o600))

	cfg, err := config.Load(false)
	testassert.NoErr(t, err)
	s, err := NewSession(cfg, false)
	testassert.NoErr(t, err)
	overlay, err := config.ReadOverlayFile(projectPath)
	testassert.NoErr(t, err)
	testassert.NoErr(t, s.AttachOverlay(config.OverlayLocation{Path: projectPath, Exists: true}, overlay))
	setTarget(t, s, config.TargetOverlay)

	// Before editing hard, frontier inherits claude + claude-opus-custom + high from hard.
	if s.Config.KanbanAgents["frontier"] != "claude" ||
		s.Config.Models.Kanban["claude"]["frontier_model"] != "claude-opus-custom" ||
		s.Config.Models.Kanban["claude"]["frontier_effort"] != "high" {
		t.Fatalf("unexpected initial frontier: agent=%q claude=%v", s.Config.KanbanAgents["frontier"], s.Config.Models.Kanban["claude"])
	}

	// Switching hard to codex must preserve frontier's agent, model, and effort.
	s.SetExecutionAgent("hard", "codex")
	if s.Config.KanbanAgents["hard"] != "codex" {
		t.Fatalf("hard=%q want codex", s.Config.KanbanAgents["hard"])
	}
	if s.Config.KanbanAgents["frontier"] != "claude" ||
		s.Config.Models.Kanban["claude"]["frontier_model"] != "claude-opus-custom" ||
		s.Config.Models.Kanban["claude"]["frontier_effort"] != "high" {
		t.Fatalf("frontier drifted after switching hard: agent=%q claude=%v", s.Config.KanbanAgents["frontier"], s.Config.Models.Kanban["claude"])
	}

	saved := savedOverlay(t, s, projectPath)
	reloaded, err := config.MergeOverlayOnRaw(s.scopeRaw, saved)
	testassert.NoErr(t, err)
	if reloaded.KanbanAgents["hard"] != "codex" || reloaded.KanbanAgent != "codex" {
		t.Fatalf("reloaded hard=%q kanban_agent=%q", reloaded.KanbanAgents["hard"], reloaded.KanbanAgent)
	}
	if reloaded.KanbanAgents["frontier"] != "claude" ||
		reloaded.Models.Kanban["claude"]["frontier_model"] != "claude-opus-custom" ||
		reloaded.Models.Kanban["claude"]["frontier_effort"] != "high" {
		t.Fatalf("reloaded frontier drifted: agent=%q claude=%v", reloaded.KanbanAgents["frontier"], reloaded.Models.Kanban["claude"])
	}

	// Also verify editing hard's model directly when frontier shares the same agent and inherits model.
	s2, err := NewSession(cfg, false)
	testassert.NoErr(t, err)
	sameAgentProject := `{"kanban_agents":{"hard":"codex"},"models":{"kanban":{"codex":{"hard_model":"codex-m1"}}}}`
	projectPath2 := filepath.Join(dir, ".kander-config-2.json")
	testassert.NoErr(t, os.WriteFile(projectPath2, []byte(sameAgentProject), 0o600))
	overlay2, err := config.ReadOverlayFile(projectPath2)
	testassert.NoErr(t, err)
	testassert.NoErr(t, s2.AttachOverlay(config.OverlayLocation{Path: projectPath2, Exists: true}, overlay2))
	setTarget(t, s2, config.TargetOverlay)
	if s2.Config.Models.Kanban["codex"]["frontier_model"] != "codex-m1" {
		t.Fatalf("initial frontier_model=%q want codex-m1", s2.Config.Models.Kanban["codex"]["frontier_model"])
	}
	for _, f := range s2.ExecutionModelFieldsFor("hard") {
		if f.field == "hard_model" {
			s2.NoteModelOverride(f, "codex-m2")
		}
	}
	saved2 := savedOverlay(t, s2, projectPath2)
	reloaded2, err := config.MergeOverlayOnRaw(s2.scopeRaw, saved2)
	testassert.NoErr(t, err)
	if reloaded2.Models.Kanban["codex"]["hard_model"] != "codex-m2" {
		t.Fatalf("hard_model=%q want codex-m2", reloaded2.Models.Kanban["codex"]["hard_model"])
	}
	if reloaded2.Models.Kanban["codex"]["frontier_model"] != "codex-m1" {
		t.Fatalf("frontier_model=%q want codex-m1", reloaded2.Models.Kanban["codex"]["frontier_model"])
	}
}

func TestRestoreExecutionSectionPreservesUnknownKanbanAgentAndClearsKnownMirror(t *testing.T) {
	t.Run("preserves unknown kanban_agent reference", func(t *testing.T) {
		s, path := projectSession(t, func(cfg *config.Config) {
			cfg.KanbanAgent = "claude"
			for _, tier := range config.ExecutionTiers {
				cfg.KanbanAgents[tier] = "claude"
			}
		}, `{"kanban_agent":"custom-host-agent","launcher":"foreground"}`)
		testassert.True(t, s.SectionHasOverrides("execution"), "expected launcher override to make execution section restorable")
		testassert.NoErr(t, s.RestoreSection("execution"))
		testassert.False(t, s.SectionHasOverrides("execution"), "unknown kanban_agent alone must not count as a restorable execution override")
		saved := savedOverlay(t, s, path)
		if got, ok := config.OverlayGet(saved, "kanban_agent"); !ok || got != "custom-host-agent" {
			t.Fatalf("saved kanban_agent=%v (present=%v), want custom-host-agent", got, ok)
		}
		testassert.False(t, config.OverlayHas(saved, "launcher"), "launcher override should have been removed: %#v", saved)
		reloaded, err := config.MergeOverlayOnRaw(s.scopeRaw, saved)
		testassert.NoErr(t, err)
		testassert.Eq(t, reloaded.KanbanAgent, "custom-host-agent", "reloaded kanban_agent=%q want custom-host-agent", reloaded.KanbanAgent)
	})

	t.Run("clears known mirrored kanban_agent", func(t *testing.T) {
		s, path := projectSession(t, func(cfg *config.Config) {
			cfg.KanbanAgent = "claude"
			for _, tier := range config.ExecutionTiers {
				cfg.KanbanAgents[tier] = "claude"
			}
		}, "")
		s.SetExecutionAgent("hard", "codex")
		testassert.NoErr(t, s.RestoreSection("execution"))
		saved := savedOverlay(t, s, path)
		testassert.False(t, config.OverlayHas(saved, "kanban_agent"), "known mirrored kanban_agent should be cleared: %#v", saved)
		reloaded, err := config.MergeOverlayOnRaw(s.scopeRaw, saved)
		testassert.NoErr(t, err)
		if reloaded.KanbanAgent != "claude" || reloaded.KanbanAgents["hard"] != "claude" {
			t.Fatalf("reloaded kanban_agent=%q hard=%q want claude", reloaded.KanbanAgent, reloaded.KanbanAgents["hard"])
		}
	})
}

// Saving the options of a config that still holds the retired rules key drops
// the key and keeps the edit, the other values, and unknown content.
func TestOptionsSaveDropsTheRetiredRulesKey(t *testing.T) {
	isolateOverlay(t)
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, path)
	base := config.DefaultConfig()
	base.WelcomeComplete = true
	base.Language = "en"
	base.Launcher = "tmux"
	data, err := json.Marshal(base)
	testassert.NoErr(t, err)
	var doc map[string]any
	testassert.NoErr(t, json.Unmarshal(data, &doc))
	doc["rules"] = map[string]any{"git": false, "task_groups": false, "review": false}
	doc["future_section"] = map[string]any{"enabled": true}
	writeDoc(t, path, doc)
	cfg, err := config.Load(false)
	testassert.NoErr(t, err)
	session, err := NewSessionForTest(cfg)
	testassert.NoErr(t, err)
	testassert.NoErr(t, session.SetGitBranchMode("main-only"))
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	saved := readDoc(t, path)
	if _, ok := saved["rules"]; ok {
		t.Fatalf("the retired rules key survived the save: %v", saved["rules"])
	}
	if got, _ := config.OverlayGet(saved, "git", "branch_mode"); got != "main-only" {
		t.Fatalf("the branch mode edit was lost: %v", got)
	}
	if saved["launcher"] != "tmux" {
		t.Fatalf("the launcher was lost: %v", saved["launcher"])
	}
	if got, _ := config.OverlayGet(saved, "future_section", "enabled"); got != true {
		t.Fatalf("the unknown section was lost: %v", saved["future_section"])
	}
}

func TestSessionPreservesReviewRoleModels(t *testing.T) {
	isolateOverlay(t)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Models.ReviewRoles["PMQA"] = map[string]string{"model": "role-model", "effort": "xhigh"}
	session, err := NewSessionForTest(cfg)
	testassert.NoErr(t, err)
	if got := session.Config.Models.ReviewRoles["PMQA"]; got["model"] != "role-model" || got["effort"] != "xhigh" {
		t.Fatalf("role model lost while opening session: %+v", got)
	}
	session.Config.Models.ReviewRoles["PMQA"]["model"] = "changed"
	testassert.Eq(t, cfg.Models.ReviewRoles["PMQA"]["model"], "role-model", "session shares review role model map with source config")
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	loaded, err := config.Load(false)
	testassert.NoErr(t, err)
	if loaded.Models.ReviewRoles["PMQA"]["model"] != "changed" || loaded.Models.ReviewRoles["PMQA"]["effort"] != "xhigh" {
		t.Fatalf("role model lost while saving session: %+v", loaded.Models.ReviewRoles["PMQA"])
	}
}
