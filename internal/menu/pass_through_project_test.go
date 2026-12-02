package menu

import (
	"os"
	"reflect"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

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
	if err := os.WriteFile(path, []byte(overlayJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	overlay, err := config.ReadOverlayFile(path)
	if err != nil {
		t.Fatal(err)
	}
	location := s.OverlayLocation
	location.Exists = true
	if err := s.AttachOverlay(location, overlay); err != nil {
		t.Fatal(err)
	}
}

// savedOverlay saves the active tab and reads the project file back.
func savedOverlay(t *testing.T, s *Session, path string) map[string]any {
	t.Helper()
	if _, err := s.Save(); err != nil {
		t.Fatal(err)
	}
	overlay, err := config.ReadOverlayFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return overlay
}

func wantSameObject(t *testing.T, got, want map[string]any, path ...string) {
	t.Helper()
	gotValue, gotPresent := config.OverlayGet(got, path...)
	wantValue, wantPresent := config.OverlayGet(want, path...)
	if gotPresent != wantPresent || !reflect.DeepEqual(gotValue, wantValue) {
		t.Fatalf("%v: saved %#v (present=%v), want %#v (present=%v)", path, gotValue, gotPresent, wantValue, wantPresent)
	}
}

func readProjectFile(t *testing.T, path string) map[string]any {
	t.Helper()
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return map[string]any{}
	}
	overlay, err := config.ReadOverlayFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return overlay
}

func codexLargeAndSmall(cfg *config.Config) {
	cfg.KanbanAgent, cfg.KanbanAgents["large"], cfg.KanbanAgents["small"] = "codex", "codex", "codex"
}

func TestProjectTabPassingKeepsHandWrittenExecutionModels(t *testing.T) {
	cases := map[string]map[string]string{
		"large": {
			"a hand-written model":            `{"large_model":"hand-model","small_model":"keep-small"}`,
			"a hand-written model and effort": `{"large_model":"hand-model","large_effort":"low","small_model":"keep-small"}`,
			"explicit CLI defaults":           `{"large_model":"","large_effort":"","small_model":"keep-small"}`,
		},
		"small": {
			"a hand-written model":            `{"small_model":"hand-model","large_model":"keep-large"}`,
			"a hand-written model and effort": `{"small_model":"hand-model","small_effort":"low","large_model":"keep-large"}`,
			"explicit CLI defaults":           `{"small_model":"","small_effort":"","large_model":"keep-large"}`,
		},
	}
	for scale, fixtures := range cases {
		for name, entry := range fixtures {
			t.Run(scale+"/"+name, func(t *testing.T) {
				s, path := projectSession(t, codexLargeAndSmall, `{"models":{"kanban":{"claude":`+entry+`}}}`)
				before := readProjectFile(t, path)
				s.SetExecutionAgent(scale, "claude")
				s.SetExecutionAgent(scale, "grok")
				after := savedOverlay(t, s, path)
				wantSameObject(t, after, before, "models", "kanban", "claude")
				if got, _ := config.OverlayGet(after, "kanban_agents", scale); got != "grok" {
					t.Fatalf("kanban_agents.%s=%v", scale, got)
				}
			})
		}
	}
}

func TestProjectTabPassingAddsNoExecutionEntry(t *testing.T) {
	s, path := projectSession(t, codexLargeAndSmall, "")
	s.SetExecutionAgent("large", "claude")
	s.SetExecutionAgent("large", "grok")
	if after := savedOverlay(t, s, path); config.OverlayHas(after, "models", "kanban", "claude") {
		t.Fatalf("passing left an entry: %#v", after)
	}
}

// Both scales write below one agent entry, so the scale left last decides whether
// that entry stays: only one the project file held as empty may.
func TestProjectTabPassingOnBothScalesKeepsTheExecutionEntryAsItWas(t *testing.T) {
	for name, fixture := range map[string]string{
		"no entry":       "",
		"an empty entry": `{"models":{"kanban":{"claude":{}}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			s, path := projectSession(t, codexLargeAndSmall, fixture)
			before := readProjectFile(t, path)
			for _, agent := range []string{"claude", "grok"} {
				for _, scale := range config.TaskScales {
					s.SetExecutionAgent(scale, agent)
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
		cfg.Models.Kanban["claude"]["large_model"] = ""
		cfg.Models.Kanban["grok"]["large_model"] = "grok-large"
	}, nil, "models", "chat")
	setTarget(t, s, config.TargetOverlay)
	s.SetChatAgent("claude")
	s.SetChatAgent("grok")
	if _, model, _ := config.ResolveChat(s.Config); model != "grok-large" || config.OverlayHas(s.overlayRaw, "models") {
		t.Fatalf("chat model=%q overlay=%#v", model, s.overlayRaw)
	}
}

func TestProjectTabSelectedExecutionAgentTakesTheBuiltinDefault(t *testing.T) {
	s, path := projectSession(t, claudeWithCLIDefaults, "")
	for _, agent := range []string{"claude", "grok", "claude"} {
		s.SetExecutionAgent("large", agent)
	}
	got, _ := config.OverlayGet(savedOverlay(t, s, path), "models", "kanban", "claude", "large_model")
	if want := config.DefaultModels().Kanban["claude"]["large_model"]; got != want {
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

func TestProjectTabLeavingAnAgentItDidNotPassDropsItsScaleKeys(t *testing.T) {
	s, path := projectSession(t, nil, `{"kanban_agents":{"large":"codex"},"models":{"kanban":{"codex":{"large_model":"codex-hand"}}}}`)
	s.SetExecutionAgent("large", "grok")
	if after := savedOverlay(t, s, path); config.OverlayHas(after, "models", "kanban", "codex", "large_model") {
		t.Fatalf("override of the left agent remained: %#v", after)
	}
}

func TestProjectTabEditingAnAgentEndsItsPassing(t *testing.T) {
	s, path := projectSession(t, codexLargeAndSmall, `{"models":{"kanban":{"claude":{"large_model":"hand-model"}}}}`)
	position := executionPosition()
	position.setAgent(s, "claude")
	typeModel(s, position, 0, "m1")
	position.setAgent(s, "grok")
	if after := savedOverlay(t, s, path); config.OverlayHas(after, "models", "kanban", "claude", "large_model") {
		t.Fatalf("override of the edited agent remained: %#v", after)
	}
}

func TestProjectTabSaveEndsPassing(t *testing.T) {
	s, path := projectSession(t, codexChatWithClaudeDefaults, "")
	s.SetChatAgent("claude")
	first := savedOverlay(t, s, path)
	if !config.OverlayHas(first, "models", "chat", "claude") {
		t.Fatalf("fixture needs a written Chat entry: %#v", first)
	}
	s.SetChatAgent("grok")
	wantSameObject(t, savedOverlay(t, s, path), first, "models", "chat", "claude")
}

func TestGlobalSaveKeepsTheProjectTabPassing(t *testing.T) {
	s, path := projectSession(t, codexLargeAndSmall, `{"models":{"kanban":{"claude":{"large_model":"hand-model","small_model":"keep-small"}}}}`)
	before := readProjectFile(t, path)
	s.SetExecutionAgent("large", "claude")
	setTarget(t, s, config.TargetScope)
	s.SetLauncher("foreground")
	if _, err := s.Save(); err != nil {
		t.Fatal(err)
	}
	setTarget(t, s, config.TargetOverlay)
	s.SetExecutionAgent("large", "grok")
	wantSameObject(t, savedOverlay(t, s, path), before, "models", "kanban", "claude")
}

func TestProjectSaveKeepsTheGlobalTabPassing(t *testing.T) {
	s, _ := sessionWith(t, config.TargetScope, claudeWithCLIDefaults, nil)
	wantUnchanged(t, s, func() {
		s.SetExecutionAgent("large", "claude")
		setTarget(t, s, config.TargetOverlay)
		s.SetLauncher("foreground")
		if _, err := s.Save(); err != nil {
			t.Fatal(err)
		}
		setTarget(t, s, config.TargetScope)
		s.SetExecutionAgent("large", "grok")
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
			if err := s.SetTUIField("theme", "dark"); err == nil {
				t.Fatal("fixture needs an invalid draft")
			}
			position.setAgent(s, "grok")
			if err := s.RestoreSection("interface"); err != nil {
				t.Fatal(err)
			}
			overlay := savedOverlay(t, s, s.OverlayLocation.Path)
			for _, kind := range []string{"kanban", "chat"} {
				if config.OverlayHas(overlay, "models", kind, "claude") {
					t.Fatalf("passed keys reached the file: %#v", overlay)
				}
			}
			cfg, err := config.MergeOverlayOnRaw(s.scopeRaw, overlay)
			if err != nil {
				t.Fatal(err)
			}
			selected := cfg.ChatAgent
			if position.name == "execution" {
				selected = cfg.KanbanAgents["large"]
			}
			if selected != "grok" {
				t.Fatalf("selected=%q overlay=%#v", selected, overlay)
			}
		})
	}
}

func TestRestoringInheritanceEndsPassing(t *testing.T) {
	restores := map[string]func(*Session) error{
		"one field": func(s *Session) error { return s.RestoreInherit("kanban_agents", "large") },
		"the page":  func(s *Session) error { return s.RestoreSection("execution") },
	}
	for name, restore := range restores {
		t.Run(name, func(t *testing.T) {
			s, path := projectSession(t, func(cfg *config.Config) {
				cfg.KanbanAgent, cfg.KanbanAgents["large"] = "claude", "claude"
			}, `{"kanban_agents":{"large":"codex"},"models":{"kanban":{"claude":{"large_model":"hand-model"}}}}`)
			s.SetExecutionAgent("large", "claude")
			if err := restore(s); err != nil {
				t.Fatal(err)
			}
			s.SetExecutionAgent("large", "grok")
			if after := savedOverlay(t, s, path); config.OverlayHas(after, "models", "kanban", "claude", "large_model") {
				t.Fatalf("restored override came back: %#v", after)
			}
		})
	}
}

// untabledProjectSession opens the Project tab on codex at both scales over a
// config.json without a tui section, where a TUI key edited there does not merge.
func untabledProjectSession(t *testing.T, overlayJSON string) *Session {
	t.Helper()
	s := sessionOnTrimmedConfig(t, codexLargeAndSmall, nil, "tui")
	attachProjectFile(t, s, s.OverlayLocation.Path, overlayJSON)
	setTarget(t, s, config.TargetOverlay)
	return s
}

func makeInvalidDraft(t *testing.T, s *Session) {
	t.Helper()
	if err := s.SetTUIField("theme", "dark"); err == nil {
		t.Fatal("fixture needs an invalid draft")
	}
}

func pinnedCodexOverlay(scale string) string {
	return `{"kanban_agents":{"` + scale + `":"codex"},"models":{"kanban":{"codex":{"` + scale + `_model":"codex-hand"}}}}`
}

func TestProjectTabShowsTheExecutionAgentChosenInAnInvalidDraft(t *testing.T) {
	for _, scale := range config.TaskScales {
		t.Run(scale, func(t *testing.T) {
			s := untabledProjectSession(t, pinnedCodexOverlay(scale))
			makeInvalidDraft(t, s)
			s.SetExecutionAgent(scale, "grok")
			if got := s.Config.KanbanAgents[scale]; got != "grok" {
				t.Fatalf("shown agent=%q overlay=%#v", got, s.overlayRaw)
			}
		})
	}
}

func TestProjectTabSwitchInAnInvalidDraftSavesAsInAValidOne(t *testing.T) {
	cases := []struct{ name, scale, overlay string }{
		{"pinned large", "large", pinnedCodexOverlay("large")},
		{"pinned small", "small", pinnedCodexOverlay("small")},
		{"unpinned large", "large", `{"models":{"kanban":{"codex":{"large_model":"codex-hand"}}}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			valid := untabledProjectSession(t, tc.overlay)
			valid.SetExecutionAgent(tc.scale, "grok")
			want := savedOverlay(t, valid, valid.OverlayLocation.Path)

			s := untabledProjectSession(t, tc.overlay)
			makeInvalidDraft(t, s)
			s.SetExecutionAgent(tc.scale, "grok")
			if err := s.RestoreInherit("tui", "theme"); err != nil {
				t.Fatal(err)
			}
			if got := savedOverlay(t, s, s.OverlayLocation.Path); !reflect.DeepEqual(got, want) {
				t.Fatalf("saved %#v, want %#v", got, want)
			}
		})
	}
}

func TestProjectTabSwitchLeavesAnInvalidDraftUnsaved(t *testing.T) {
	s := untabledProjectSession(t, pinnedCodexOverlay("large"))
	before := readProjectFile(t, s.OverlayLocation.Path)
	makeInvalidDraft(t, s)
	s.SetExecutionAgent("large", "grok")
	if _, err := s.Save(); err == nil {
		t.Fatal("invalid draft reported saved")
	}
	if after := readProjectFile(t, s.OverlayLocation.Path); !reflect.DeepEqual(after, before) {
		t.Fatalf("project file changed: %#v, want %#v", after, before)
	}
}
