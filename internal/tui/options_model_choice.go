package tui

import (
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"

	"github.com/dualface/kander/v2/internal/menu"
)

// customModel is the one model or effort field the user switched from its Select
// to free text by choosing the custom option. The typed text is applied only when
// the input loses focus or the page is submitted; Esc drops it.
type customModel struct {
	key      string
	original string
	value    *string
	input    *huh.Input
	// reached is set once the input of the current form held focus. A rebuild walks
	// focus to it field by field, and passing the fields before it is not leaving it.
	reached bool
}

// addModelInputs adds one indented field per model field. A field whose agent's
// built-in definition predefines values is a Select, any other field a text input.
// When one agent is shared by two scales or two roles they point at the same config
// entry, which is shown only once.
func (p *optionsPanel) addModelInputs(bind *formBinding, fields []menu.ModelField) {
	for _, field := range fields {
		if _, ok := bind.modelSeen[field.Key()]; ok {
			continue
		}
		bind.modelSeen[field.Key()] = struct{}{}
		bind.modelFields = append(bind.modelFields, field)
		bind.fieldIndex[modelFocusKey(field)] = bind.focusable
		value := field.Value()
		placeholder := field.Placeholder
		if placeholder == "" {
			placeholder = t("tui.empty_means_cli_default")
		}
		// Inline puts the title and the value on one line, compressing the block of one role/scale from 7 lines to 4.
		path := modelOverlayPath(field)
		title := optionTitle(modelIndent + field.Short)
		inherited := len(path) > 0 && p.session != nil && p.session.EditingOverlay() && !p.session.FieldOverridden(path...)
		if c := p.custom; c != nil && c.key == field.Key() {
			if c.input == nil {
				c.input = huh.NewInput().Value(c.value)
			}
			c.reached = false
			bind.modelSelects = append(bind.modelSelects, false)
			bind.modelValues = append(bind.modelValues, c.value)
			bind.modelApplied = append(bind.modelApplied, c.original)
			bind.addField(c.input.Title(title).Prompt("").Inline(true).Placeholder(placeholder))
			continue
		}
		if choices := field.Choices(); choices != nil {
			selected := value
			if inherited {
				// Selects annotate inheritance on the label, like the other Selects of the panel.
				title += "  " + p.session.FormatInherited(value)
			}
			bind.modelSelects = append(bind.modelSelects, true)
			bind.modelValues = append(bind.modelValues, &selected)
			bind.modelApplied = append(bind.modelApplied, value)
			bind.addField(huh.NewSelect[string]().
				Title(title).
				Options(toOptions(choices)...).
				Value(&selected).
				Inline(true))
			continue
		}
		display := value
		if inherited {
			// Inputs keep a plain label and put "(inherited …)" inside the field so the control itself shows the source.
			display = p.session.FormatInherited(value)
			placeholder = ""
		}
		input, ok := bind.reuseInputs[field.Key()]
		if !ok || *input.value != display {
			displayCopy := display
			input = modelInput{input: huh.NewInput().Value(&displayCopy), value: &displayCopy}
		}
		bind.modelSelects = append(bind.modelSelects, false)
		bind.modelValues = append(bind.modelValues, input.value)
		bind.modelApplied = append(bind.modelApplied, display)
		bind.modelInputs[field.Key()] = input
		bind.addField(input.input.Title(title).Prompt("").Inline(true).Placeholder(placeholder))
	}
}

// editingCustom reports whether field is the one being typed as a custom value.
func (p *optionsPanel) editingCustom(field menu.ModelField) bool {
	return p.custom != nil && p.custom.key == field.Key()
}

// startCustom turns field into a text input that starts from its current value
// and keeps focus on it.
func (p *optionsPanel) startCustom(field menu.ModelField, current string) {
	value := current
	p.custom = &customModel{key: field.Key(), original: current, value: &value}
	p.rebuildAt(modelFocusKey(field))
}

// commitCustom applies the custom text through the same path as any text input
// and returns the field to its Select on the next rebuild.
func (p *optionsPanel) commitCustom() {
	if p.custom == nil {
		return
	}
	p.custom = nil
	if p.bind != nil {
		p.bind.applyModels(p)
	}
}

// customFocused reports whether the custom input holds keyboard focus.
func (p *optionsPanel) customFocused() bool {
	return p.custom != nil && p.custom.input != nil && p.form != nil &&
		p.form.GetFocusedField() == huh.Field(p.custom.input)
}

// settleCustom applies a custom value whose input has lost focus and asks for a
// rebuild that keeps focus where it went. It reports whether it did.
func (p *optionsPanel) settleCustom() bool {
	if p.custom == nil || p.custom.input == nil {
		return false
	}
	if p.customFocused() {
		p.custom.reached = true
		return false
	}
	if !p.custom.reached {
		return false
	}
	p.commitCustom()
	p.rebuildAtFocus()
	return true
}

// cancelCustom handles Esc in the custom input: the input consumes it, the typed
// text is dropped, and the field returns to its Select with its value unchanged.
func (p *optionsPanel) cancelCustom() tea.Cmd {
	p.custom = nil
	p.rebuildAtFocus()
	return p.rebuildSection()
}

// rebuildAtFocus requests a rebuild that returns focus to the focused field,
// by its key when it has one and by its position otherwise.
func (p *optionsPanel) rebuildAtFocus() {
	key, index := p.currentFocus()
	if key == "" {
		key = rebuildByPosition
	}
	p.rebuildFocus = key
	p.rebuildFallback = index
}

// rebuildByPosition is the rebuild key of a field without a focus key.
const rebuildByPosition = "\x00position"
