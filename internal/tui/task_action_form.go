package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

type taskActionStep int

const (
	stepActionResult taskActionStep = iota
	stepActionDuplicateOf
	stepActionReason
	stepActionDecision
)

type taskActionForm struct {
	app           *App
	action        taskAction
	needsResult   bool
	step          taskActionStep
	resultCursor  int
	resultChoices []struct{ label, value string }
	input         textinput.Model
	errText       string
	width         int
	done          bool
}

func requireActionValue(value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s", t("actions.required"))
	}
	return nil
}

func (a *App) openTaskActionForm(action taskAction) tea.Cmd {
	dialog := a.TaskActions
	dialog.action = action
	f := &taskActionForm{
		app: a, action: action,
		resultChoices: []struct{ label, value string }{
			{t("actions.cancelled"), "cancelled"},
			{t("actions.duplicate"), "duplicate"},
			{t("actions.wontfix"), "wontfix"},
		},
		input: textinput.New(),
	}
	f.input.Prompt = ""
	if action == actionTrash {
		dialog.options.Result = "trashed"
	} else if dialog.source.snapshot.Entry.State == "done" {
		dialog.options.Result = "completed"
	} else {
		f.needsResult, dialog.options.Result = true, f.resultChoices[0].value
	}
	f.enterStep(dialog, f.steps(dialog)[0])
	dialog.form = f
	a.resizeTaskActionForm()
	return nil
}

func (f *taskActionForm) steps(dialog *taskActions) []taskActionStep {
	if !f.needsResult {
		return []taskActionStep{stepActionReason, stepActionDecision}
	}
	if dialog.options.Result == "duplicate" {
		return []taskActionStep{stepActionResult, stepActionDuplicateOf, stepActionReason, stepActionDecision}
	}
	return []taskActionStep{stepActionResult, stepActionReason, stepActionDecision}
}

func draftPtr(dialog *taskActions, step taskActionStep) *string {
	switch step {
	case stepActionDuplicateOf:
		return &dialog.options.DuplicateOf
	case stepActionReason:
		return &dialog.options.Reason
	case stepActionDecision:
		return &dialog.options.Decision
	}
	return nil
}

func (f *taskActionForm) saveDraft(dialog *taskActions) {
	if dst := draftPtr(dialog, f.step); dst != nil {
		*dst = f.input.Value()
	}
}

func (f *taskActionForm) enterStep(dialog *taskActions, next taskActionStep) {
	f.step, f.errText = next, ""
	dst := draftPtr(dialog, next)
	if dst == nil {
		f.input.Blur()
		return
	}
	f.input.SetValue(*dst)
	f.input.CursorEnd()
	f.input.Focus()
}

func (a *App) resizeTaskActionForm() {
	if dialog := a.TaskActions; dialog != nil && dialog.form != nil {
		h, w := a.size()
		dialog.form.width = (popup{Title: printableText(dialog.id), Hint: t("actions.form_hint"), TightFit: true}).inner(w, h, 64)
	}
}

func (f *taskActionForm) View() string {
	p := themePalette(f.app.themeName())
	contentW, gutter := max(1, max(10, f.width)-2), rowGutter(true, p)
	titles := [...]string{t("actions.result"), t("actions.duplicate_of"), t("actions.reason"), t("actions.decision")}
	lines := appendWrapped(nil, gutter, titles[f.step], contentW, p.ink(p.Dim))
	if f.step == stepActionReason && f.action == actionArchive {
		lines = appendWrapped(lines, gutter, t("actions.archive_final_warning"), contentW, p.ink(p.Separator))
	}
	if f.step == stepActionResult {
		for i, c := range f.resultChoices {
			if i == f.resultCursor {
				lines = append(lines, gutter+p.ink(p.Accent).Render(focusMarker+" ")+p.ink(p.Accent).Bold(true).Render(c.label))
			} else {
				lines = append(lines, gutter+p.ink(p.Base).Render("  "+c.label))
			}
		}
	} else {
		f.input.Width = max(1, contentW-1)
		f.input.TextStyle, f.input.PlaceholderStyle, f.input.PromptStyle = p.ink(p.Accent).Bold(true), p.ink(p.Dim), p.ink(p.Base)
		f.input.Cursor.TextStyle, f.input.Cursor.Style = p.ink(p.Accent).Bold(true), p.ink(p.Accent).Reverse(true)
		lines = append(lines, gutter+f.input.View())
	}
	if f.errText != "" {
		lines = appendWrapped(lines, gutter, f.errText, contentW, p.ink(p.Warn))
	}
	return strings.Join(lines, "\n")
}

func (f *taskActionForm) update(dialog *taskActions, msg tea.Msg) tea.Cmd {
	keyMsg, isKey := msg.(tea.KeyMsg)
	if !isKey {
		if f.step != stepActionResult {
			var cmd tea.Cmd
			f.input, cmd = f.input.Update(msg)
			return cmd
		}
		return nil
	}
	key := mapKey(keyMsg)
	if f.step == stepActionResult {
		switch key {
		case "up", "k":
			f.resultCursor = (f.resultCursor - 1 + len(f.resultChoices)) % len(f.resultChoices)
		case "down", "j":
			f.resultCursor = (f.resultCursor + 1) % len(f.resultChoices)
		case "enter", "tab":
			dialog.options.Result = f.resultChoices[f.resultCursor].value
			f.enterStep(dialog, f.steps(dialog)[1])
			return nil
		}
		dialog.options.Result = f.resultChoices[f.resultCursor].value
		return nil
	}
	steps := f.steps(dialog)
	idx := slices.Index(steps, f.step)
	if key == "shift-tab" {
		f.saveDraft(dialog)
		if idx > 0 {
			f.enterStep(dialog, steps[idx-1])
		}
		return nil
	}
	if key == "enter" || key == "tab" {
		if key == "tab" && (idx < 0 || idx+1 >= len(steps)) {
			return nil
		}
		if err := requireActionValue(f.input.Value()); err != nil {
			f.errText = err.Error()
			return nil
		}
		f.saveDraft(dialog)
		if idx >= 0 && idx+1 < len(steps) {
			f.enterStep(dialog, steps[idx+1])
		} else {
			f.errText, f.done = "", true
		}
		return nil
	}
	f.errText = ""
	var cmd tea.Cmd
	f.input, cmd = f.input.Update(keyMsg)
	f.saveDraft(dialog)
	return cmd
}

func (a *App) updateTaskActions(msg tea.Msg) tea.Cmd {
	dialog := a.TaskActions
	if dialog.running {
		return nil
	}
	if key, ok := msg.(tea.KeyMsg); ok && mapKey(key) == "esc" {
		a.TaskActions = nil
		return nil
	}
	if dialog.form == nil {
		if key, ok := msg.(tea.KeyMsg); ok {
			return a.handleTaskActionKey(mapKey(key))
		}
		return nil
	}
	cmd := dialog.form.update(dialog, msg)
	a.resizeTaskActionForm()
	if dialog.form.done {
		if dialog.options.Result != "duplicate" {
			dialog.options.DuplicateOf = ""
		}
		a.queueTaskAction()
	}
	return cmd
}
