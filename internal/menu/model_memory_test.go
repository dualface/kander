package menu

import (
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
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
	gotModel, gotEffort := position.effective(s.Config)
	testassert.Eq(t, gotModel, model, "effective model")
	testassert.Eq(t, gotEffort, effort, "effective effort")
}

// savedConfig reloads what a save of the session would put in force.
func savedConfig(t *testing.T, s *Session, overlayPath string) *config.Config {
	t.Helper()
	saveSession(t, s)
	if !s.EditingOverlay() {
		return mustLoadScope(t, false)
	}
	raw, err := config.LoadScopeDocument(false)
	testassert.NoErr(t, err)
	cfg, err := config.MergeOverlayOnRaw(raw, mustReadOverlay(t, overlayPath))
	return testassert.Must(t, cfg, err)
}

// sessionWith saves a config changed by edit and opens a session on it.
func sessionWith(t *testing.T, target string, edit func(*config.Config), overlay map[string]any) (*Session, string) {
	t.Helper()
	base, path := tempOverlaySession(t)
	cfg := base.Config
	if edit != nil {
		edit(cfg)
	}
	saveConfig(t, cfg)
	s := mustSession(t, mustLoadScope(t, false))
	testassert.NoErr(t, s.AttachOverlay(base.OverlayLocation, overlay))
	testassert.NoErr(t, s.SetTarget(target))
	return s, path
}

func setTarget(t *testing.T, s *Session, target string) {
	t.Helper()
	testassert.NoErr(t, s.SetTarget(target))
}

func TestSwitchingBackRestoresTheTypedModel(t *testing.T) {
	keys := map[string][]string{
		"execution": {"models", "kanban", "claude", "hard_model"},
		"review":    {"models", "review_roles", "PMQA", "large_model"},
		"chat":      {"models", "chat", "claude", "model"},
	}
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
					assertOverlayEq(t, s.overlayRaw, "m1", keys[position.name]...)
					if position.name == "review" {
						assertOverlayEq(t, s.overlayRaw, "claude", "models", "review_roles", "PMQA", "large_agent")
					}
				}
				model, effort := position.effective(savedConfig(t, s, path))
				testassert.Eq(t, model, "m1")
				testassert.Eq(t, effort, "low")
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
			testassert.Eq(t, tc.position.fields(s)[0].Value(), "", "chosen CLI default was replaced")
		})
	}
}

func TestSwitchFallsBackToSavedThenBuiltinThenEmpty(t *testing.T) {
	setModel := map[string]func(*config.Config, string, string){
		"execution": func(cfg *config.Config, agent, value string) { cfg.Models.Kanban[agent]["hard_model"] = value },
		"review":    func(cfg *config.Config, agent, value string) { cfg.Models.Review[agent]["model"] = value },
		"chat":      func(cfg *config.Config, agent, value string) { cfg.Models.Chat[agent]["model"] = value },
	}
	builtin := map[string]string{
		"execution": config.DefaultModels().Kanban["claude"]["hard_model"],
		"review":    config.DefaultModels().Review["claude"]["model"],
		"chat":      config.DefaultModels().Chat["claude"]["model"],
	}
	for _, position := range []switchPosition{executionPosition(), reviewPosition(), chatPosition()} {
		for _, tc := range []struct{ name, agent, saved, want string }{
			{"saved", "claude", "saved-model", "saved-model"},
			{"builtin", "claude", "", builtin[position.name]},
			{"empty", "grok", "", ""},
		} {
			t.Run(position.name+"/"+tc.name, func(t *testing.T) {
				testassert.False(t, tc.name == "builtin" && tc.want == "", "fixture needs a built-in model")
				s, path := sessionWith(t, config.TargetScope, func(cfg *config.Config) {
					// Start every position away from the agent under test.
					cfg.KanbanAgents["hard"], cfg.ChatAgent, cfg.Reviewers["large"]["PMQA"] = "codex", "codex", "codex"
					setModel[position.name](cfg, tc.agent, tc.saved)
				}, nil)
				position.setAgent(s, tc.agent)
				testassert.Eq(t, position.fields(s)[0].Value(), tc.want, "shown model")
				got, _ := position.effective(savedConfig(t, s, path))
				testassert.Eq(t, got, tc.want, "saved model")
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
		testassert.Eq(t, position.fields(s)[0].Value(), "", "%s opened with value", position.name)
		// Selecting the current agent again is not a switch.
		position.setAgent(s, "claude")
		testassert.Eq(t, position.fields(s)[0].Value(), "", "%s reselect changed the model", position.name)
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
				testassert.Len(t, position.fields(s), 1, "cursor fields")
				_, effort := position.effective(s.Config)
				testassert.Eq(t, effort, "")
				_, effort = position.effective(savedConfig(t, s, path))
				testassert.Eq(t, effort, "")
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
		assertOverlayEq(t, s.overlayRaw, config.DefaultModels().Chat["claude"]["model"], "models", "chat", "claude", "model")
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
		setTarget(t, s, config.TargetOverlay)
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
	overlay := mustReadOverlay(t, path)
	testassert.False(t, config.OverlayHas(overlay, "models", "kanban", "claude"), "memory reached the overlay: %#v", overlay)
	stored := mustLoadScope(t, false)
	reopened := mustSession(t, stored)
	testassert.NoErr(t, reopened.AttachOverlay(s.OverlayLocation, overlay))
	setTarget(t, reopened, config.TargetOverlay)
	position.setAgent(reopened, "claude")
	testassert.Eq(t, position.fields(reopened)[0].Value(), stored.Models.Kanban["claude"]["hard_model"])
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
			got, _ := position.effective(savedConfig(t, s, path))
			testassert.Eq(t, got, "typed-model", "saved model")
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
			assertOverlayEq(t, s.overlayRaw, "project-model", path...)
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
			testassert.Eq(t, model, builtin["model"])
			testassert.Eq(t, effort, builtin["effort"])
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
			_, model, effort := config.ResolveChat(unswitched)
			testassert.Eq(t, model, "helper-large")
			testassert.Eq(t, effort, "low")
			s.SetChatAgent("helper")
			wantShown(t, s, chatPosition(), "", "")
			if target == config.TargetOverlay {
				for _, field := range []string{"model", "effort"} {
					assertOverlayEq(t, s.overlayRaw, "", "models", "chat", "helper", field)
				}
			}
			model, effort = chatPosition().effective(savedConfig(t, s, path))
			testassert.Eq(t, model, "")
			testassert.Eq(t, effort, "")
		})
	}
}

func TestProjectTabHardSwitchMirrorsKanbanAgentAndRestores(t *testing.T) {
	s, path := projectSession(t, allTiers("claude"), "")

	s.SetExecutionAgent("hard", "codex")
	testassert.Eq(t, s.Config.KanbanAgent, "codex")
	saved := savedOverlay(t, s, path)
	assertOverlayEq(t, saved, "codex", "kanban_agent")
	reloaded, err := config.MergeOverlayOnRaw(s.scopeRaw, saved)
	testassert.NoErr(t, err)
	testassert.Eq(t, reloaded.KanbanAgent, "codex")
	testassert.Eq(t, reloaded.KanbanAgents["hard"], "codex")

	// Restoring hard inheritance clears the mirrored kanban_agent too.
	testassert.NoErr(t, s.RestoreInherit("kanban_agents", "hard"))
	testassert.False(t, config.OverlayHas(s.overlayRaw, "kanban_agent"), "RestoreInherit left kanban_agent in overlay: %#v", s.overlayRaw)
	testassert.Eq(t, s.Config.KanbanAgent, "claude")

	// Restoring the execution section also clears kanban_agent.
	s.SetExecutionAgent("hard", "codex")
	testassert.NoErr(t, s.RestoreSection("execution"))
	testassert.False(t, config.OverlayHas(s.overlayRaw, "kanban_agent"), "RestoreSection left kanban_agent in overlay: %#v", s.overlayRaw)
	testassert.Eq(t, s.Config.KanbanAgent, "claude")
}

func TestProjectTabEditingHardPreservesInheritedFrontierOnSparseConfig(t *testing.T) {
	dir := t.TempDir()
	globalPath := filepath.Join(dir, "config.json")
	projectPath := filepath.Join(dir, ".kander-config.json")
	testkit.WriteConfig(t, globalPath, `{
  "schema_version": 1,
  "welcome_complete": true,
  "kanban_agent": "claude",
  "kanban_agents": { "routine": "claude", "standard": "claude" },
  "launcher": "foreground",
  "reviewers": {
    "large": {"PMQA": "codex", "Security": "codex"},
    "small": {"PMQA": "codex", "Security": "codex"}
  }
}
`, testkit.SetConfigEnv())
	testkit.WriteConfig(t, projectPath, `{
  "kanban_agents": { "hard": "claude" },
  "models": { "kanban": { "claude": { "hard_model": "claude-opus-custom", "hard_effort": "high" } } }
}
`)

	cfg := mustLoad(t, false)
	openOverlay := func(path string) *Session {
		t.Helper()
		s, err := NewSession(cfg, false)
		testassert.NoErr(t, err)
		testassert.NoErr(t, s.AttachOverlay(config.OverlayLocation{Path: path, Exists: true}, mustReadOverlay(t, path)))
		setTarget(t, s, config.TargetOverlay)
		return s
	}
	checkFrontier := func(c *config.Config) {
		t.Helper()
		testassert.Eq(t, c.KanbanAgents["frontier"], "claude")
		testassert.Eq(t, c.Models.Kanban["claude"]["frontier_model"], "claude-opus-custom")
		testassert.Eq(t, c.Models.Kanban["claude"]["frontier_effort"], "high")
	}

	s := openOverlay(projectPath)
	// Before editing hard, frontier inherits claude + claude-opus-custom + high from hard.
	checkFrontier(s.Config)

	// Switching hard to codex must preserve frontier's agent, model, and effort.
	s.SetExecutionAgent("hard", "codex")
	testassert.Eq(t, s.Config.KanbanAgents["hard"], "codex")
	checkFrontier(s.Config)

	reloaded, err := config.MergeOverlayOnRaw(s.scopeRaw, savedOverlay(t, s, projectPath))
	testassert.NoErr(t, err)
	testassert.Eq(t, reloaded.KanbanAgents["hard"], "codex")
	testassert.Eq(t, reloaded.KanbanAgent, "codex")
	checkFrontier(reloaded)

	// Also verify editing hard's model directly when frontier shares the same agent and inherits model.
	projectPath2 := filepath.Join(dir, ".kander-config-2.json")
	testkit.WriteConfig(t, projectPath2, `{"kanban_agents":{"hard":"codex"},"models":{"kanban":{"codex":{"hard_model":"codex-m1"}}}}`)
	s2 := openOverlay(projectPath2)
	testassert.Eq(t, s2.Config.Models.Kanban["codex"]["frontier_model"], "codex-m1")
	for _, f := range s2.ExecutionModelFieldsFor("hard") {
		if f.field == "hard_model" {
			s2.NoteModelOverride(f, "codex-m2")
		}
	}
	reloaded2, err := config.MergeOverlayOnRaw(s2.scopeRaw, savedOverlay(t, s2, projectPath2))
	testassert.NoErr(t, err)
	testassert.Eq(t, reloaded2.Models.Kanban["codex"]["hard_model"], "codex-m2")
	testassert.Eq(t, reloaded2.Models.Kanban["codex"]["frontier_model"], "codex-m1")
}

func TestRestoreExecutionSectionPreservesUnknownKanbanAgentAndClearsKnownMirror(t *testing.T) {
	t.Run("preserves unknown kanban_agent reference", func(t *testing.T) {
		s, path := projectSession(t, allTiers("claude"), `{"kanban_agent":"custom-host-agent","launcher":"foreground"}`)
		testassert.True(t, s.SectionHasOverrides("execution"), "expected launcher override to make execution section restorable")
		testassert.NoErr(t, s.RestoreSection("execution"))
		testassert.False(t, s.SectionHasOverrides("execution"), "unknown kanban_agent alone must not count as a restorable execution override")
		saved := savedOverlay(t, s, path)
		assertOverlayEq(t, saved, "custom-host-agent", "kanban_agent")
		testassert.False(t, config.OverlayHas(saved, "launcher"), "launcher override should have been removed: %#v", saved)
		reloaded, err := config.MergeOverlayOnRaw(s.scopeRaw, saved)
		testassert.NoErr(t, err)
		testassert.Eq(t, reloaded.KanbanAgent, "custom-host-agent")
	})

	t.Run("clears known mirrored kanban_agent", func(t *testing.T) {
		s, path := projectSession(t, allTiers("claude"), "")
		s.SetExecutionAgent("hard", "codex")
		testassert.NoErr(t, s.RestoreSection("execution"))
		saved := savedOverlay(t, s, path)
		testassert.False(t, config.OverlayHas(saved, "kanban_agent"), "known mirrored kanban_agent should be cleared: %#v", saved)
		reloaded, err := config.MergeOverlayOnRaw(s.scopeRaw, saved)
		testassert.NoErr(t, err)
		testassert.Eq(t, reloaded.KanbanAgent, "claude")
		testassert.Eq(t, reloaded.KanbanAgents["hard"], "claude")
	})
}

// Saving the options of a config that still holds the retired rules key drops
// the key and keeps the edit, the other values, and unknown content.
func TestOptionsSaveDropsTheRetiredRulesKey(t *testing.T) {
	isolateOverlay(t)
	path := filepath.Join(t.TempDir(), "config.json")
	doc := defaultConfigDoc(t)
	doc["launcher"] = "tmux"
	doc["rules"] = map[string]any{"git": false, "task_groups": false, "review": false}
	doc["future_section"] = map[string]any{"enabled": true}
	testkit.WriteConfig(t, path, doc, testkit.SetConfigEnv())
	session := mustSession(t, mustLoad(t, false))
	testassert.NoErr(t, session.SetGitBranchMode("main-only"))
	saveSession(t, session)
	saved := testkit.ReadJSON[map[string]any](t, path)
	testassert.NoKey(t, saved, "rules", "the retired rules key survived the save")
	assertOverlayEq(t, saved, "main-only", "git", "branch_mode")
	testassert.Eq[any](t, saved["launcher"], "tmux")
	assertOverlayEq(t, saved, true, "future_section", "enabled")
}

func TestSessionPreservesReviewRoleModels(t *testing.T) {
	isolateOverlay(t)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Models.ReviewRoles["PMQA"] = map[string]string{"model": "role-model", "effort": "xhigh"}
	session := mustSession(t, cfg)
	testassert.Eq(t, session.Config.Models.ReviewRoles["PMQA"]["model"], "role-model")
	testassert.Eq(t, session.Config.Models.ReviewRoles["PMQA"]["effort"], "xhigh")
	session.Config.Models.ReviewRoles["PMQA"]["model"] = "changed"
	testassert.Eq(t, cfg.Models.ReviewRoles["PMQA"]["model"], "role-model", "session shares review role model map with source config")
	saveSession(t, session)
	loaded := mustLoad(t, false)
	testassert.Eq(t, loaded.Models.ReviewRoles["PMQA"]["model"], "changed")
	testassert.Eq(t, loaded.Models.ReviewRoles["PMQA"]["effort"], "xhigh")
}
