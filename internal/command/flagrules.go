package command

import (
	"strings"

	"github.com/spf13/cobra"
)

func Together(c *cobra.Command, names ...string) error {
	var given int
	labels := make([]string, len(names))
	for i, name := range names {
		labels[i] = "--" + name
		if c.Flags().Changed(name) {
			given++
		}
	}
	if given != 0 && given != len(names) {
		return Usage("cli.error_flags_together", strings.Join(labels, ", "))
	}
	return nil
}

func First(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func Required(c *cobra.Command, names ...string) error {
	for _, name := range names {
		switch f := c.Flags().Lookup(name); {
		case !f.Changed:
			return Usage("cli.error_flag_required", "--"+name)
		case f.Value.String() == "":
			return Usage("board.option_requires_a_value", "--"+name)
		}
	}
	return nil
}

func Exclusive(c *cobra.Command, names ...string) error {
	var given []string
	for _, name := range names {
		if c.Flags().Changed(name) {
			given = append(given, "--"+name)
		}
	}
	if len(given) > 1 {
		return Usage("cli.error_flags_exclusive", strings.Join(given, ", "))
	}
	return nil
}
