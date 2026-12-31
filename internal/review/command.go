package review

import (
	"errors"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/cli"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

func init() { cli.Register(NewCommand) }

func NewCommand() *cobra.Command { return newCommand(runReview) }

func newCommand(run func(cfg *config.Config, options archiveOptions, args []string) int) *cobra.Command {
	var flags archiveFlags
	var schema bool
	c := command.RequireProject(&cobra.Command{
		Use: "review [agent] <CWD> <base-commit> <commit> <role> <task-goal|absolute-spec-path> [review-context] [reviewed-commit]",
		Args: func(c *cobra.Command, args []string) error {
			if schema {
				return command.SchemaUsage(c, args)
			}
			return reviewArgs(c, flags.positionals(args))
		},
		PreRunE: func(c *cobra.Command, args []string) error {
			if schema {
				return command.SchemaUsage(c, args)
			}
			return command.ValidateSingleStdin(flags.requirementsFile, flags.advanceFile)
		},
	}, "schema")
	c.RunE = func(c *cobra.Command, args []string) error {
		if schema {
			return command.Exit(printReviewRootSchema())
		}
		resetJSONRun()
		cfg, err := config.Load(false)
		if err != nil {
			userError(err.Error())
			return command.Exit(reviewExit(1))
		}
		options, err := flags.options(c)
		if err != nil {
			return err
		}
		args = flags.positionals(args)
		_, rest, err := splitAgentArgs(args)
		var gate *gateError
		if errors.As(err, &gate) {
			userError(gate.message)
			return command.Exit(reviewExit(gate.code))
		}
		if err := command.Args(5, 7)(c, rest); err != nil {
			return err
		}
		return command.Exit(reviewExit(run(cfg, options, args)))
	}
	flags.register(c)
	c.Flags().BoolVar(&schema, "schema", false, "")
	c.AddCommand(
		newJobBootstrapCommand(),
		newEvidenceCommand("plan", "<absolute-CWD> <absolute-plan.json>", 2),
		newEvidenceCommand("extend-plan", "<absolute-CWD> <absolute-extension.json>", 2),
		newEvidenceCommand("assign", "<absolute-CWD> <absolute-assignment.json>", 2),
		newEvidenceCommand("disposition", "<absolute-CWD> <absolute-author-record.json> <expected-card-revision>", 3),
		newEvidenceCommand("interpret", "<absolute-CWD> <absolute-interpretation.json>", 2),
		newEvidenceCommand("map-legacy", "<absolute-CWD> <absolute-map.json>", 2),
		newEvidenceCommand("abandon", "<absolute-CWD> <absolute-abandon.json>", 2),
		newEvidenceCommand("aggregate", "<absolute-CWD> <batch-id>", 2),
		newEvidenceCommand("advance", "<absolute-CWD> <absolute-advance-request.json>", 2),
		newEvidenceCommand("close", "<absolute-CWD> <absolute-close-request.json>", 2),
		newEvidenceCommand("progress", "<absolute-CWD> <task-id>", 2),
		newEvidenceCommand("publication", "<absolute-CWD> <publication-id>", 2),
		newEvidenceCommand("confirm", "<absolute-CWD> <publication-id> <task-id>", 3),
		newOpenCommand(),
		newDisposeCommand(),
		newFinishCommand(),
		newSkipCommand(),
	)
	return c
}

func reviewArgs(c *cobra.Command, args []string) error {
	if err := command.Args(5, 8)(c, args); err != nil {
		return err
	}
	_, rest, err := splitAgentArgs(args)
	var gate *gateError
	if errors.As(err, &gate) {
		return nil
	}
	if err := command.Args(5, 7)(c, rest); err != nil {
		return err
	}
	if _, ok := parseReviewRole(rest[3]); !ok {
		return command.Usage("review.unsupported_role", command.Escape(rest[3]))
	}
	return nil
}

func newEvidenceCommand(name, use string, arity int) *cobra.Command {
	var schema, seal bool
	c := &cobra.Command{Use: name + " " + use}
	if schemaCommand(name) {
		command.RequireProject(c, "schema")
	} else {
		command.RequireProject(c)
	}
	c.Args = func(c *cobra.Command, args []string) error {
		if schema {
			return command.SchemaUsage(c, args)
		}
		return command.Args(arity, arity)(c, args)
	}
	c.PreRunE = func(c *cobra.Command, args []string) error {
		if schema {
			return command.SchemaUsage(c, args)
		}
		return nil
	}
	c.RunE = func(_ *cobra.Command, args []string) error {
		if schema {
			return command.Exit(printEvidenceSchema(name))
		}
		if seal {
			return runSealCommand(args[0], args[1])
		}
		return command.Exit(runDispositionMode(name, args))
	}
	if schemaCommand(name) {
		c.Flags().BoolVar(&schema, "schema", false, "")
	}
	if name == "extend-plan" {
		c.Flags().BoolVar(&seal, "seal", false, "")
	}
	return c
}

func newJobBootstrapCommand() *cobra.Command {
	return &cobra.Command{
		Use:                windowsJobBootstrap,
		Hidden:             true,
		DisableFlagParsing: true,
		RunE:               func(_ *cobra.Command, args []string) error { return command.Exit(windowsJobBootstrapMain(args)) },
	}
}
