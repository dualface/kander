package notify

import (
	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/cli"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/remote"
)

func init() {
	cli.Register(NewCommand)
}

func fail(err error) int { return command.Fail(err) }

func NewCommand() *cobra.Command {
	var message, messageFile, pane string
	var timeout float64
	var dispatch launch.DispatchOptions
	var schema bool
	c := command.RequireProject(&cobra.Command{
		Use: "notify <task-id>",
		Args: func(c *cobra.Command, args []string) error {
			if schema {
				return command.SchemaUsage(c, args)
			}
			return command.Args(1, 1)(c, args)
		},
	}, "schema")
	c.PreRunE = func(c *cobra.Command, args []string) error {
		if schema {
			return command.SchemaUsage(c, args)
		}
		return command.First(
			launch.RequireMessage(c, "notify"),
			command.ValidateSingleStdin(messageFile, dispatch.EvidenceFile),
		)
	}
	c.RunE = func(_ *cobra.Command, args []string) error {
		if schema {
			return command.Exit(launch.PrintSchema("notify"))
		}
		return command.Exit(run(args[0], message, messageFile, pane, c.Flags().Changed("message"), timeout, dispatch))
	}
	c.Flags().StringVar(&message, "message", "", "")
	c.Flags().StringVar(&messageFile, "message-file", "", "")
	c.Flags().StringVar(&pane, "pane", "", "")
	c.Flags().BoolVar(&schema, "schema", false, "")
	command.Seconds(c.Flags(), &timeout, "timeout", 120, "", "notify.notify_timeout_must_be_a_finite_number_greater_than")
	launch.AddDispatchFlags(c, &dispatch)
	return c
}

func run(task, message, messageFile, pane string, messageSet bool, timeout float64, dispatch launch.DispatchOptions) int {
	cfg, err := config.Load(false)
	if err != nil {
		return fail(err)
	}
	if err := remote.RequireBinding(cfg); err != nil {
		return fail(err)
	}
	request, err := launch.NotifyRemote(task, message, messageFile, pane, messageSet, timeout, dispatch)
	if err != nil {
		return fail(err)
	}
	return command.Object(request)
}
