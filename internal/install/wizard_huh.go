package install

import (
	"errors"

	"github.com/charmbracelet/huh"
)

// TerminalWizardUI asks the wizard questions with Huh forms on the terminal.
type TerminalWizardUI struct{}

func runForm(field huh.Field) error {
	err := huh.NewForm(huh.NewGroup(field)).Run()
	if errors.Is(err, huh.ErrUserAborted) {
		return ErrWizardCancelled
	}
	return err
}

// Note shows title and body until the person continues.
func (TerminalWizardUI) Note(title, body string) error {
	return runForm(huh.NewNote().Title(title).Description(body).Next(true))
}

// Select asks for one of options.
func (TerminalWizardUI) Select(title, body string, options []WizardOption, value string) (string, error) {
	items := make([]huh.Option[string], 0, len(options))
	for _, option := range options {
		items = append(items, huh.NewOption(option.Label, option.Value))
	}
	field := huh.NewSelect[string]().Title(title).Options(items...).Value(&value)
	if body != "" {
		field = field.Description(body)
	}
	err := runForm(field)
	return value, err
}

// Input asks for a line of text.
func (TerminalWizardUI) Input(title, body, value string, validate func(string) error) (string, error) {
	field := huh.NewInput().Title(title).Value(&value).Validate(validate)
	if body != "" {
		field = field.Description(body)
	}
	err := runForm(field)
	return value, err
}
