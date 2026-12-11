package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/internal/config"
)

func TestExecutionSectionOrderPutsChatBeforeLauncher(t *testing.T) {
	app, panel := openPanel(t)
	app.Height = 80
	pumpPanel(panel, panel.openSection(sectionExecution))
	_, view := panel.view()
	plain := ansi.Strip(view)
	frontier := optionTitle(uiText("tiers.agent_frontier"))
	hard := optionTitle(uiText("tiers.agent_hard"))
	standard := optionTitle(uiText("tiers.agent_standard"))
	routine := optionTitle(uiText("tiers.agent_routine"))
	chat := optionTitle(uiText("tui.titles.chat"))
	launcher := optionTitle(uiText("menu.launcher"))
	fi, hi, si, ri, ci, lai := strings.Index(plain, frontier), strings.Index(plain, hard), strings.Index(plain, standard), strings.Index(plain, routine), strings.Index(plain, chat), strings.Index(plain, launcher)
	if fi < 0 || hi < 0 || si < 0 || ri < 0 || ci < 0 || lai < 0 {
		t.Fatalf("missing titles:\n%s", plain)
	}
	if !(fi < hi && hi < si && si < ri && ri < ci && ci < lai) {
		t.Fatalf("order frontier=%d hard=%d standard=%d routine=%d chat=%d launcher=%d\n%s", fi, hi, si, ri, ci, lai, plain)
	}
	indentModel := optionTitle(modelIndent + uiText("menu.field_model"))
	if !strings.Contains(plain, indentModel) {
		t.Fatalf("chat/execution model title is not indented:\n%s", plain)
	}
}

func TestChatAgentSwitchRebuildsFieldsAndKeepsFocus(t *testing.T) {
	_, panel := openPanel(t)
	pumpPanel(panel, panel.openSection(sectionExecution))
	if panel.bind == nil {
		t.Fatal("no bind")
	}
	before := panel.bind.chat
	next := "claude"
	if before == next {
		next = "grok"
	}
	panel.bind.chat = next
	panel.bind.apply(panel)
	if panel.rebuildFocus != chatFocusKey() {
		t.Fatalf("rebuildFocus=%q", panel.rebuildFocus)
	}
	if panel.session.Config.ChatAgent != next {
		t.Fatalf("chat_agent=%s", panel.session.Config.ChatAgent)
	}
	pumpPanel(panel, panel.rebuildSection())
	if panel.bind.chat != next {
		t.Fatalf("bind.chat=%s", panel.bind.chat)
	}
	fields := panel.session.ChatModelFieldsFor()
	if len(fields) == 0 || fields[0].Agent != next {
		t.Fatalf("fields=%+v", fields)
	}
}

func TestCursorChatOmitsEffortInput(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.ChatAgent = "cursor"
	_, panel := openPanel(t, cfg)
	pumpPanel(panel, panel.openSection(sectionExecution))
	for _, field := range panel.bind.modelFields {
		if field.Kind() == "chat" && field.FieldName() == "effort" {
			t.Fatalf("cursor chat created effort: %+v", field)
		}
	}
	var chatFields int
	for _, field := range panel.bind.modelFields {
		if field.Kind() == "chat" {
			chatFields++
		}
	}
	if chatFields != 1 {
		t.Fatalf("chat fields=%d", chatFields)
	}
}

// A kanban_agent that names an agent this version does not know has no control of its
// own, so the execution page shows it as a note.
func TestExecutionSectionShowsAnUnknownKanbanAgent(t *testing.T) {
	_, panel := openPanel(t)
	panel.session.Config.KanbanAgent = "newagent"
	pumpPanel(panel, panel.openSection(sectionExecution))
	_, view := panel.view()
	if plain := ansi.Strip(view); !strings.Contains(plain, "kanban_agent: newagent") {
		t.Fatalf("the unknown kanban_agent is not shown:\n%s", plain)
	}
	panel.session.Config.KanbanAgent = "codex"
	pumpPanel(panel, panel.openSection(sectionExecution))
	_, view = panel.view()
	if plain := ansi.Strip(view); strings.Contains(plain, "newagent") {
		t.Fatalf("the note stayed for a known agent:\n%s", plain)
	}
}
