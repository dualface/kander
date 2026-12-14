package menu

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

// storedObject reads one object of the saved config.json document, and reports
// whether it is there.
func storedObject(t *testing.T, path ...string) (any, bool) {
	t.Helper()
	raw, err := config.LoadScopeDocument(false)
	testassert.NoErr(t, err)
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
	testassert.NoErr(t, testassert.ErrOf(s.Save()))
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
	testassert.Eq(t, savedConfig(t, s, path).Models.Kanban["claude"]["hard_model"], want, "saved model")
}

func TestAnEditedPassingAgentKeepsWhatItShowed(t *testing.T) {
	s, path := sessionWith(t, config.TargetScope, claudeWithCLIDefaults, nil)
	position := executionPosition()
	position.setAgent(s, "claude")
	typeModel(s, position, 0, "m1")
	shownEffort := position.fields(s)[1].Value()
	testassert.NotEq(t, shownEffort, "", "fixture needs a built-in effort")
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
	testassert.NoErr(t, err)
	config.OverlayDelete(raw, path...)
	data, err := json.Marshal(raw)
	testassert.NoErr(t, err)
	file, err := config.ConfigPath()
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(file, data, 0o600))
	stored, err := config.LoadScope(false)
	testassert.NoErr(t, err)
	s, err := NewSessionForTest(stored)
	testassert.NoErr(t, err)
	testassert.NoErr(t, s.AttachOverlay(base.OverlayLocation, overlay))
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
	testassert.Eq(t, savedConfig(t, s, path).Models.Kanban["claude"]["hard_model"], want, "saved model")
}

// projectSession opens the Project tab on a config.json changed by edit and on a
// project file holding overlayJSON; "" means there is no project file.
func projectSession(t *testing.T, edit func(*config.Config), overlayJSON string) (*Session, string) {
	t.Helper()
	s, path := sessionWith(t, config.TargetScope, edit, nil)
	if overlayJSON != "" {
		attachProjectFile(t, s, path, overlayJSON)
	}
	setTarget(t, s, config.TargetOverlay)
	return s, path
}

// attachProjectFile writes overlayJSON as the project file and attaches it to s.
func attachProjectFile(t *testing.T, s *Session, path, overlayJSON string) {
	t.Helper()
	testassert.NoErr(t, os.WriteFile(path, []byte(overlayJSON), 0o600))
	overlay, err := config.ReadOverlayFile(path)
	testassert.NoErr(t, err)
	location := s.OverlayLocation
	location.Exists = true
	testassert.NoErr(t, s.AttachOverlay(location, overlay))
}

// savedOverlay saves the active tab and reads the project file back.
func savedOverlay(t *testing.T, s *Session, path string) map[string]any {
	t.Helper()
	testassert.NoErr(t, testassert.ErrOf(s.Save()))
	overlay, err := config.ReadOverlayFile(path)
	testassert.NoErr(t, err)
	return overlay
}

func wantSameObject(t *testing.T, got, want map[string]any, path ...string) {
	t.Helper()
	gotValue, gotPresent := config.OverlayGet(got, path...)
	wantValue, wantPresent := config.OverlayGet(want, path...)
	testassert.False(t, gotPresent != wantPresent || !reflect.DeepEqual(gotValue, wantValue), "%v: saved %#v (present=%v), want %#v (present=%v)", path, gotValue, gotPresent, wantValue, wantPresent)
}

func readProjectFile(t *testing.T, path string) map[string]any {
	t.Helper()
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return map[string]any{}
	}
	overlay, err := config.ReadOverlayFile(path)
	testassert.NoErr(t, err)
	return overlay
}

func codexAllTiers(cfg *config.Config) {
	cfg.KanbanAgent = "codex"
	for _, tier := range config.ExecutionTiers {
		cfg.KanbanAgents[tier] = "codex"
	}
}

func TestProjectTabPassingKeepsHandWrittenExecutionModels(t *testing.T) {
	cases := map[string]map[string]string{
		"hard": {
			"a hand-written model":            `{"hard_model":"hand-model","standard_model":"keep-standard"}`,
			"a hand-written model and effort": `{"hard_model":"hand-model","hard_effort":"low","standard_model":"keep-standard"}`,
			"explicit CLI defaults":           `{"hard_model":"","hard_effort":"","standard_model":"keep-standard"}`,
		},
		"standard": {
			"a hand-written model":            `{"standard_model":"hand-model","hard_model":"keep-hard"}`,
			"a hand-written model and effort": `{"standard_model":"hand-model","standard_effort":"low","hard_model":"keep-hard"}`,
			"explicit CLI defaults":           `{"standard_model":"","standard_effort":"","hard_model":"keep-hard"}`,
		},
	}
	for tier, fixtures := range cases {
		for name, entry := range fixtures {
			t.Run(tier+"/"+name, func(t *testing.T) {
				s, path := projectSession(t, codexAllTiers, `{"models":{"kanban":{"claude":`+entry+`}}}`)
				before := readProjectFile(t, path)
				s.SetExecutionAgent(tier, "claude")
				s.SetExecutionAgent(tier, "grok")
				after := savedOverlay(t, s, path)
				wantSameObject(t, after, before, "models", "kanban", "claude")
				if got, _ := config.OverlayGet(after, "kanban_agents", tier); got != "grok" {
					t.Fatalf("kanban_agents.%s=%v", tier, got)
				}
			})
		}
	}
}

func TestProjectTabPassingAddsNoExecutionEntry(t *testing.T) {
	s, path := projectSession(t, codexAllTiers, "")
	s.SetExecutionAgent("hard", "claude")
	s.SetExecutionAgent("hard", "grok")
	if after := savedOverlay(t, s, path); config.OverlayHas(after, "models", "kanban", "claude") {
		t.Fatalf("passing left an entry: %#v", after)
	}
}

// All tiers write below one agent entry, so the tier left last decides whether
// that entry stays: only one the project file held as empty may.
func TestProjectTabPassingOnAllTiersKeepsTheExecutionEntryAsItWas(t *testing.T) {
	for name, fixture := range map[string]string{
		"no entry":       "",
		"an empty entry": `{"models":{"kanban":{"claude":{}}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			s, path := projectSession(t, codexAllTiers, fixture)
			before := readProjectFile(t, path)
			for _, agent := range []string{"claude", "grok"} {
				for _, tier := range config.ExecutionTiers {
					s.SetExecutionAgent(tier, agent)
				}
			}
			wantSameObject(t, savedOverlay(t, s, path), before, "models", "kanban", "claude")
		})
	}
}

func codexChatWithClaudeDefaults(cfg *config.Config) {
	cfg.ChatAgent = "codex"
	cfg.Models.Chat["claude"] = map[string]string{"model": "", "effort": ""}
}

func TestProjectTabPassingOverTheChatAgentRemovesWhatItWrote(t *testing.T) {
	for name, fixture := range map[string]string{
		"no models":         "",
		"empty models.chat": `{"models":{"chat":{}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			s, path := projectSession(t, codexChatWithClaudeDefaults, fixture)
			before := readProjectFile(t, path)
			s.SetChatAgent("claude")
			s.SetChatAgent("grok")
			after := savedOverlay(t, s, path)
			wantSameObject(t, after, before, "models")
			if got, _ := config.OverlayGet(after, "chat_agent"); got != "grok" {
				t.Fatalf("chat_agent=%v", got)
			}
		})
	}
}

func TestProjectTabPassingKeepsAHandWrittenEmptyChatValue(t *testing.T) {
	s, path := projectSession(t, func(cfg *config.Config) {
		cfg.ChatAgent = "codex"
		cfg.Models.Chat["claude"]["model"] = config.DefaultModels().Chat["claude"]["model"]
	}, `{"models":{"chat":{"claude":{"model":""}}}}`)
	before := readProjectFile(t, path)
	s.SetChatAgent("claude")
	s.SetChatAgent("grok")
	wantSameObject(t, savedOverlay(t, s, path), before, "models", "chat", "claude")
}

// A config.json without a models.chat section derives every Chat entry, and the
// override written for a passed agent must not end that for the next one.
func TestProjectTabPassingLeavesTheNextChatAgentItsDerivedValues(t *testing.T) {
	s := sessionOnTrimmedConfig(t, func(cfg *config.Config) {
		cfg.ChatAgent = "codex"
		cfg.Models.Kanban["claude"]["hard_model"] = ""
		cfg.Models.Kanban["grok"]["hard_model"] = "grok-hard"
	}, nil, "models", "chat")
	setTarget(t, s, config.TargetOverlay)
	s.SetChatAgent("claude")
	s.SetChatAgent("grok")
	if _, model, _ := config.ResolveChat(s.Config); model != "grok-hard" || config.OverlayHas(s.overlayRaw, "models") {
		t.Fatalf("chat model=%q overlay=%#v", model, s.overlayRaw)
	}
}

func TestProjectTabSelectedExecutionAgentTakesTheBuiltinDefault(t *testing.T) {
	s, path := projectSession(t, claudeWithCLIDefaults, "")
	for _, agent := range []string{"claude", "grok", "claude"} {
		s.SetExecutionAgent("hard", agent)
	}
	got, _ := config.OverlayGet(savedOverlay(t, s, path), "models", "kanban", "claude", "hard_model")
	if want := config.DefaultModels().Kanban["claude"]["hard_model"]; got != want {
		t.Fatalf("saved model=%v want %q", got, want)
	}
}

func TestProjectTabSelectedChatAgentTakesTheBuiltinDefault(t *testing.T) {
	s, path := projectSession(t, codexChatWithClaudeDefaults, "")
	for _, agent := range []string{"claude", "grok", "claude"} {
		s.SetChatAgent(agent)
	}
	got, _ := config.OverlayGet(savedOverlay(t, s, path), "models", "chat", "claude", "model")
	if want := config.DefaultModels().Chat["claude"]["model"]; got != want {
		t.Fatalf("saved model=%v want %q", got, want)
	}
}

func TestProjectTabLeavingAnAgentItDidNotPassDropsItsTierKeys(t *testing.T) {
	s, path := projectSession(t, nil, `{"kanban_agents":{"hard":"codex"},"models":{"kanban":{"codex":{"hard_model":"codex-hand"}}}}`)
	s.SetExecutionAgent("hard", "grok")
	if after := savedOverlay(t, s, path); config.OverlayHas(after, "models", "kanban", "codex", "hard_model") {
		t.Fatalf("override of the left agent remained: %#v", after)
	}
}

func TestProjectTabEditingAnAgentEndsItsPassing(t *testing.T) {
	s, path := projectSession(t, codexAllTiers, `{"models":{"kanban":{"claude":{"hard_model":"hand-model"}}}}`)
	position := executionPosition()
	position.setAgent(s, "claude")
	typeModel(s, position, 0, "m1")
	position.setAgent(s, "grok")
	if after := savedOverlay(t, s, path); config.OverlayHas(after, "models", "kanban", "claude", "hard_model") {
		t.Fatalf("override of the edited agent remained: %#v", after)
	}
}

func TestProjectTabSaveEndsPassing(t *testing.T) {
	s, path := projectSession(t, codexChatWithClaudeDefaults, "")
	s.SetChatAgent("claude")
	first := savedOverlay(t, s, path)
	testassert.True(t, config.OverlayHas(first, "models", "chat", "claude"), "fixture needs a written Chat entry: %#v", first)
	s.SetChatAgent("grok")
	wantSameObject(t, savedOverlay(t, s, path), first, "models", "chat", "claude")
}

func TestGlobalSaveKeepsTheProjectTabPassing(t *testing.T) {
	s, path := projectSession(t, codexAllTiers, `{"models":{"kanban":{"claude":{"hard_model":"hand-model","standard_model":"keep-standard"}}}}`)
	before := readProjectFile(t, path)
	s.SetExecutionAgent("hard", "claude")
	setTarget(t, s, config.TargetScope)
	s.SetLauncher("foreground")
	testassert.NoErr(t, testassert.ErrOf(s.Save()))
	setTarget(t, s, config.TargetOverlay)
	s.SetExecutionAgent("hard", "grok")
	wantSameObject(t, savedOverlay(t, s, path), before, "models", "kanban", "claude")
}

func TestProjectSaveKeepsTheGlobalTabPassing(t *testing.T) {
	s, _ := sessionWith(t, config.TargetScope, claudeWithCLIDefaults, nil)
	wantUnchanged(t, s, func() {
		s.SetExecutionAgent("hard", "claude")
		setTarget(t, s, config.TargetOverlay)
		s.SetLauncher("foreground")
		testassert.NoErr(t, testassert.ErrOf(s.Save()))
		setTarget(t, s, config.TargetScope)
		s.SetExecutionAgent("hard", "grok")
	}, []string{"models", "kanban", "claude"})
}

// A Project overlay that does not merge stays a draft until it is repaired, and a
// selector that leaves a passed agent meanwhile must still take its keys back.
func TestProjectTabTakesPassedKeysBackFromAnInvalidDraft(t *testing.T) {
	for _, position := range []switchPosition{executionPosition(), chatPosition()} {
		t.Run(position.name, func(t *testing.T) {
			// A TUI key edited over a config.json without a tui section does not merge.
			s := sessionOnTrimmedConfig(t, func(cfg *config.Config) {
				codexChatWithClaudeDefaults(cfg)
				claudeWithCLIDefaults(cfg)
			}, nil, "tui")
			setTarget(t, s, config.TargetOverlay)
			position.setAgent(s, "claude")
			testassert.Err(t, s.SetTUIField("theme", "dark"), "fixture needs an invalid draft")
			position.setAgent(s, "grok")
			testassert.NoErr(t, s.RestoreSection("interface"))
			overlay := savedOverlay(t, s, s.OverlayLocation.Path)
			for _, kind := range []string{"kanban", "chat"} {
				testassert.False(t, config.OverlayHas(overlay, "models", kind, "claude"), "passed keys reached the file: %#v", overlay)
			}
			cfg, err := config.MergeOverlayOnRaw(s.scopeRaw, overlay)
			testassert.NoErr(t, err)
			selected := cfg.ChatAgent
			if position.name == "execution" {
				selected = cfg.KanbanAgents["hard"]
			}
			testassert.Eq(t, selected, "grok", "selected=%q overlay=%#v", selected, overlay)
		})
	}
}

func TestRestoringInheritanceEndsPassing(t *testing.T) {
	restores := map[string]func(*Session) error{
		"one field": func(s *Session) error { return s.RestoreInherit("kanban_agents", "hard") },
		"the page":  func(s *Session) error { return s.RestoreSection("execution") },
	}
	for name, restore := range restores {
		t.Run(name, func(t *testing.T) {
			s, path := projectSession(t, func(cfg *config.Config) {
				cfg.KanbanAgent, cfg.KanbanAgents["hard"] = "claude", "claude"
			}, `{"kanban_agents":{"hard":"codex"},"models":{"kanban":{"claude":{"hard_model":"hand-model"}}}}`)
			s.SetExecutionAgent("hard", "claude")
			testassert.NoErr(t, restore(s))
			s.SetExecutionAgent("hard", "grok")
			if after := savedOverlay(t, s, path); config.OverlayHas(after, "models", "kanban", "claude", "hard_model") {
				t.Fatalf("restored override came back: %#v", after)
			}
		})
	}
}

// untabledProjectSession opens the Project tab on codex at all tiers over a
// config.json without a tui section, where a TUI key edited there does not merge.
func untabledProjectSession(t *testing.T, overlayJSON string) *Session {
	t.Helper()
	s := sessionOnTrimmedConfig(t, codexAllTiers, nil, "tui")
	attachProjectFile(t, s, s.OverlayLocation.Path, overlayJSON)
	setTarget(t, s, config.TargetOverlay)
	return s
}

func makeInvalidDraft(t *testing.T, s *Session) {
	t.Helper()
	testassert.Err(t, s.SetTUIField("theme", "dark"), "fixture needs an invalid draft")
}

func pinnedCodexOverlay(tier string) string {
	return `{"kanban_agents":{"` + tier + `":"codex"},"models":{"kanban":{"codex":{"` + tier + `_model":"codex-hand"}}}}`
}

func TestProjectTabShowsTheExecutionAgentChosenInAnInvalidDraft(t *testing.T) {
	for _, tier := range config.ExecutionTiers {
		t.Run(tier, func(t *testing.T) {
			s := untabledProjectSession(t, pinnedCodexOverlay(tier))
			makeInvalidDraft(t, s)
			s.SetExecutionAgent(tier, "grok")
			testassert.Eq(t, s.Config.KanbanAgents[tier], "grok", "shown agent")
		})
	}
}

func TestProjectTabSwitchInAnInvalidDraftSavesAsInAValidOne(t *testing.T) {
	cases := []struct{ name, tier, overlay string }{
		{"pinned hard", "hard", pinnedCodexOverlay("hard")},
		{"pinned standard", "standard", pinnedCodexOverlay("standard")},
		{"unpinned hard", "hard", `{"models":{"kanban":{"codex":{"hard_model":"codex-hand"}}}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			valid := untabledProjectSession(t, tc.overlay)
			valid.SetExecutionAgent(tc.tier, "grok")
			want := savedOverlay(t, valid, valid.OverlayLocation.Path)

			s := untabledProjectSession(t, tc.overlay)
			makeInvalidDraft(t, s)
			s.SetExecutionAgent(tc.tier, "grok")
			testassert.NoErr(t, s.RestoreInherit("tui", "theme"))
			if got := savedOverlay(t, s, s.OverlayLocation.Path); !reflect.DeepEqual(got, want) {
				t.Fatalf("saved %#v, want %#v", got, want)
			}
		})
	}
}

func TestProjectTabSwitchLeavesAnInvalidDraftUnsaved(t *testing.T) {
	s := untabledProjectSession(t, pinnedCodexOverlay("hard"))
	before := readProjectFile(t, s.OverlayLocation.Path)
	makeInvalidDraft(t, s)
	s.SetExecutionAgent("hard", "grok")
	testassert.Err(t, testassert.ErrOf(s.Save()), "invalid draft reported saved")
	testassert.DeepEq(t, readProjectFile(t, s.OverlayLocation.Path), before, "project file changed")
}
