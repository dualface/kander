package tui

import (
	"github.com/dualface/kander/v2/internal/config"
	"testing"
)

func TestExecutionModelInputSavesWhenAgentsMatch(t *testing.T) {
	// This scope-save assertion must not inherit the developer project overlay.
	t.Chdir(t.TempDir())
	_, panel := openPanel(t, freeTextConfig(t))
	pumpPanel(panel, panel.dispatch(sectionExecution))
	frontier := panel.session.Config.KanbanAgents["frontier"]
	routine := panel.session.Config.KanbanAgents["routine"]
	if frontier == "" || frontier != routine {
		t.Fatalf("need the same agent for frontier and routine, got frontier=%q routine=%q", frontier, routine)
	}
	if len(panel.bind.modelFields) < 2 {
		t.Fatal("need multiple model fields so later appends can grow the binding slice")
	}
	before := panel.session.Config.Models.Kanban[frontier]["frontier_model"]
	drivePanel(panel, keyMsg("down"))
	if panel.form.GetFocusedField() != panel.bind.formFields[1] {
		t.Fatal("down should focus the frontier-task model input")
	}
	typeRune(panel, 'X')
	want := before + "X"
	assertTypedIntoView(t, panel, want)
	if got := panel.session.Config.Models.Kanban[frontier]["frontier_model"]; got != want {
		t.Fatalf("session frontier_model=%q want %q", got, want)
	}
	if !panel.dirty {
		t.Fatal("typing into the model input must mark unsaved changes")
	}
	drivePanel(panel, keyMsg("enter"))
	loaded, err := config.Load(true)
	if err != nil {
		t.Fatal(err)
	}
	if got := loaded.Models.Kanban[frontier]["frontier_model"]; got != want {
		t.Fatalf("disk frontier_model=%q want %q", got, want)
	}
}
