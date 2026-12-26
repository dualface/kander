package command

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/config"
)

type ExitError struct{ Code int }

func (e *ExitError) Error() string { return fmt.Sprintf("exit status %d", e.Code) }

func Exit(code int) error {
	if code == 0 {
		return nil
	}
	return &ExitError{Code: code}
}

type UsageError struct{ Message string }

func (e *UsageError) Error() string { return e.Message }

func Usage(id string, args ...any) error {
	return &UsageError{Message: config.Text(id, args...)}
}

func UsageText(message string) error { return &UsageError{Message: message} }

func Report(c *cobra.Command, err error) int {
	var exit *ExitError
	var usage *UsageError
	var failure *Failure
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exit):
		return exit.Code
	case errors.As(err, &usage):
		if usage.Message != "" {
			fmt.Fprintln(os.Stderr, "kander: "+usage.Message)
		}
		fmt.Fprintln(os.Stderr, c.UsageString())
		return 2
	case errors.As(err, &failure) && failure.Status != 0:
		_, message := Describe(err)
		fmt.Fprintf(os.Stderr, "kander: %s\n", message)
		return failure.Status
	default:
		fmt.Fprintf(os.Stderr, "kander: %s\n", err)
		return 1
	}
}

func NewRoot() *cobra.Command {
	root := &cobra.Command{
		Use:           "kander",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          unknownCommand,
	}
	root.CompletionOptions.DisableDefaultCmd = true
	addJSONFlag(root)
	root.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		useProvisionalJSON()
		return flagError(c, err)
	})
	root.SetUsageFunc(func(c *cobra.Command) error {
		_, err := fmt.Fprint(c.ErrOrStderr(), usageText(c))
		return err
	})
	root.SetHelpFunc(func(c *cobra.Command, _ []string) { printHelp(c) })
	root.SetHelpCommand(helpCommand(root))
	return root
}

func helpCommand(root *cobra.Command) *cobra.Command {
	return &cobra.Command{
		Use:   "help [command]",
		Short: "Help about any command",
		RunE: func(_ *cobra.Command, args []string) error {
			target, rest, err := root.Find(args)
			if err != nil || len(rest) > 0 {
				name := ""
				if len(rest) > 0 {
					name = rest[0]
				}
				return Usage("cli.error_unknown_command", name)
			}
			return target.Help()
		},
	}
}

const (
	NeedsProject  = "kander/needs-project"
	ProjectUnless = "kander/project-unless-flag"
)

func RequireProject(c *cobra.Command, unless ...string) *cobra.Command {
	if c.Annotations == nil {
		c.Annotations = map[string]string{}
	}
	c.Annotations[NeedsProject] = "true"
	var names []string
	for _, name := range unless {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			names = append(names, trimmed)
		}
	}
	if len(names) > 0 {
		c.Annotations[ProjectUnless] = strings.Join(names, ",")
	}
	return c
}

func ProjectRequired(c *cobra.Command) bool {
	if c.Annotations[NeedsProject] != "true" {
		return false
	}
	raw := c.Annotations[ProjectUnless]
	if raw == "" {
		return true
	}
	for name := range strings.SplitSeq(raw, ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if on, err := c.Flags().GetBool(name); err == nil {
			if on {
				return false
			}
			continue
		}
		if c.Flags().Changed(name) {
			return false
		}
	}
	return true
}

func GateProject(root *cobra.Command, check func() int) {
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		if run := c.RunE; run != nil {
			c.RunE = func(c *cobra.Command, args []string) error {
				if ProjectRequired(c) {
					if err := Exit(check()); err != nil {
						return err
					}
				}
				return run(c, args)
			}
		}
		for _, child := range c.Commands() {
			walk(child)
		}
	}
	walk(root)
}

func BeforeRun(root *cobra.Command, hook func(c *cobra.Command)) {
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		if run := c.RunE; run != nil {
			c.RunE = func(c *cobra.Command, args []string) error {
				hook(c)
				return run(c, args)
			}
		}
		for _, child := range c.Commands() {
			walk(child)
		}
	}
	walk(root)
}

func VersionArguments() []string { return []string{"version"} }

func Execute(root *cobra.Command, args []string) int {
	begin(root, args)
	defer current.reset()
	if target, _, err := root.Find(args); err == nil {
		markStreaming(target)
	}
	root.SetArgs(args)
	c, err := root.ExecuteC()
	return finish(c, err)
}
