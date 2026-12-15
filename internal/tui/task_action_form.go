package tui

import (
	"fmt"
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
		dialog.options.Result, f.step = "trashed", stepActionReason
		f.input.Focus()
	} else if dialog.source.snapshot.Entry.State == "done" {
		dialog.options.Result, f.step = "completed", stepActionReason
		f.input.Focus()
	} else {
		f.step, dialog.options.Result = stepActionResult, f.resultChoices[0].value
	}
	dialog.form = f
	a.resizeTaskActionForm()
	return nil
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
	title, desc := "", ""
	switch f.step {
	case stepActionResult:
		title = t("actions.result")
	case stepActionDuplicateOf:
		title = t("actions.duplicate_of")
	case stepActionReason:
		title = t("actions.reason")
		if f.action == actionArchive {
			desc = t("actions.archive_final_warning")
		}
	case stepActionDecision:
		title = t("actions.decision")
	}
	lines := appendWrapped(nil, gutter, title, contentW, p.ink(p.Dim))
	if desc != "" {
		lines = appendWrapped(lines, gutter, desc, contentW, p.ink(p.Separator))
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
		case "enter":
			dialog.options.Result, f.errText, f.step = f.resultChoices[f.resultCursor].value, "", stepActionReason
			if dialog.options.Result == "duplicate" {
				f.step = stepActionDuplicateOf
			}
			f.input.SetValue("")
			f.input.Focus()
			return nil
		}
		dialog.options.Result = f.resultChoices[f.resultCursor].value
		return nil
	}
	if key == "enter" {
		val := f.input.Value()
		if err := requireActionValue(val); err != nil {
			f.errText = err.Error()
			return nil
		}
		f.errText = ""
		switch f.step {
		case stepActionDuplicateOf:
			dialog.options.DuplicateOf, f.step = val, stepActionReason
			f.input.SetValue("")
		case stepActionReason:
			dialog.options.Reason, f.step = val, stepActionDecision
			f.input.SetValue("")
		case stepActionDecision:
			dialog.options.Decision, f.done = val, true
		}
		return nil
	}
	f.errText = ""
	var cmd tea.Cmd
	f.input, cmd = f.input.Update(keyMsg)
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
