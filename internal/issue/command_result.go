package issue

import (
	"encoding/json"
	"errors"
	"io"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
)

type resultOptions struct {
	repository, card, agent, launcher, action, file, operationID string
	hasRepo, schema                                              bool
	number                                                       int
}

func newResultCommand(factory func() IssueProvider, stdout, stderr io.Writer) *cobra.Command {
	options := resultOptions{action: "start"}
	c := &cobra.Command{
		Use: "result NUMBER",
		Args: func(c *cobra.Command, args []string) error {
			if options.schema {
				return command.SchemaUsage(c, args, "action")
			}
			return numberArgs(c, args)
		},
	}
	c.PreRunE = func(c *cobra.Command, args []string) error {
		if options.schema {
			if err := command.SchemaUsage(c, args, "action"); err != nil {
				return err
			}
			if c.Flags().Changed("action") && options.action != "apply" && options.action != "decide" {
				return command.Usage("cli.error_flags_exclusive", "--schema, --action "+options.action)
			}
			return nil
		}
		if err := command.Required(c, "card"); err != nil {
			return err
		}
		if c.Flags().Changed("operation-id") && options.action != "start" {
			return command.Usage("cli.error_flag_needs", "--operation-id", "--action start")
		}
		return refuseIgnoredResultOptions(c, options.action)
	}
	c.RunE = func(c *cobra.Command, args []string) error {
		if options.schema {
			if c.Flags().Changed("action") {
				return command.Exit(printIssueResultActionSchema(options.action, stdout))
			}
			return command.Exit(printIssueResultSchema(stdout))
		}
		options.hasRepo, options.number = c.Flags().Changed("repo"), issueNumber(args)
		return command.Exit(runResult(factory, options, stdout, stderr))
	}
	addRepoFlag(c, &options.repository)
	command.Checked(c.Flags(), &options.card, "card", "", nonBlank("card"))
	command.Checked(c.Flags(), &options.agent, "agent", "", nonBlank("agent"))
	command.Checked(c.Flags(), &options.launcher, "launcher", "", nonBlank("launcher"))
	command.Checked(c.Flags(), &options.action, "action", "", func(value string) error {
		if value != "start" && value != "inspect" && value != "apply" && value != "decide" {
			return command.Usage("issue.error_invalid_value", "--action", value)
		}
		return nil
	})
	command.Checked(c.Flags(), &options.file, "file", "", nonBlank("file"))
	command.Checked(c.Flags(), &options.operationID, "operation-id", "", func(value string) error {
		if !api.ValidIdentity(value) {
			return command.Usage("issue.error_invalid_value", "--operation-id", value)
		}
		return nil
	})
	c.Flags().BoolVar(&options.schema, "schema", false, "")
	return c
}

func refuseIgnoredResultOptions(c *cobra.Command, action string) error {
	readsFile := action == "apply" || action == "decide"
	switch given := c.Flags().Changed("file"); {
	case given && !readsFile:
		return command.Usage("cli.error_flag_needs", "--file", "--action apply|decide")
	case !given && readsFile:
		return command.Usage("cli.error_flag_needs", "--action "+action, "--file")
	}
	if action != "start" {
		for _, name := range []string{"agent", "launcher"} {
			if c.Flags().Changed(name) {
				return command.Usage("cli.error_flag_needs", "--"+name, "--action start")
			}
		}
	}
	return nil
}

func readResultFile(path string) ([]byte, error) {
	data, err := command.ReadInput(path, command.MaxSmallJSONInputBytes)
	if errors.Is(err, command.ErrInputTooLarge) {
		return nil, resultError("input exceeds 64 KiB")
	}
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(data) {
		return nil, resultError("input is not valid UTF-8")
	}
	return data, nil
}

func runResult(factory func() IssueProvider, options resultOptions, stdout, stderr io.Writer) int {
	action, number := options.action, options.number
	if action == "start" {
		if err := gateLauncher(options.launcher); err != nil {
			return failTriage(stderr, err, 1)
		}
	}
	if (action == "apply" || action == "decide") && command.IsStdinPath(options.file) {
		if _, err := readResultFile(options.file); err != nil {
			return failTriage(stderr, err, 1)
		}
	}
	provider := factory()
	repository, code := resolveRepository(provider, options.repository, options.hasRepo, stderr)
	if code != 0 {
		return code
	}
	writer, ok := provider.(ResultProvider)
	if !ok {
		return failTriage(stderr, resultError("result provider unavailable"), 1)
	}
	ctx, cancel := commandContext()
	defer cancel()
	ctx, root, finishOperation, err := openResultBoard(ctx)
	defer finishOperation()
	if err != nil {
		return failTriage(stderr, err, 1)
	}
	var out any
	switch action {
	case "start":
		out, err = StartResult(ctx, writer, root, repository, number, TriageOptions{OperationID: options.operationID, CardID: options.card, Agent: options.agent, Launcher: options.launcher})
	case "inspect":
		out, err = InspectResult(ctx, writer, root, repository, number, options.card)
	case "apply", "decide":
		var data []byte
		data, err = readResultFile(options.file)
		if err == nil {
			if action == "apply" {
				var proposal ResultProposal
				err = board.DecodeReviewJSON(data, &proposal)
				if err == nil {
					out, err = ApplyResult(ctx, writer, root, repository, number, options.card, proposal)
				}
			} else {
				var decision ResultDecision
				err = board.DecodeReviewJSON(data, &decision)
				if err == nil {
					out, err = DecideResult(ctx, writer, root, repository, number, options.card, decision)
				}
			}
		}
	}
	if err != nil {
		return failTriage(stderr, err, 1)
	}
	if command.JSON() {
		return command.Result(out)
	}
	if err := json.NewEncoder(stdout).Encode(out); err != nil {
		return failTriage(stderr, err, 1)
	}
	return 0
}
