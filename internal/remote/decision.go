package remote

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
)

const maxDecisionInput = command.MaxJSONInputBytes

func NewDecisionCommand() *cobra.Command {
	var kind, file string
	var schema bool
	record := &cobra.Command{
		Use: "record <task-id>",
		Args: func(c *cobra.Command, args []string) error {
			if schema {
				return command.SchemaUsage(c, args)
			}
			return command.Args(1, 1)(c, args)
		},
		PreRunE: func(c *cobra.Command, args []string) error {
			if schema {
				return command.SchemaUsage(c, args)
			}
			if err := command.Required(c, "kind", "file"); err != nil {
				return err
			}
			if !api.DecisionKind(kind).Valid() {
				return command.Usage("cli.error_invalid_value", "--kind", command.Escape(kind))
			}
			return nil
		},
		RunE: func(_ *cobra.Command, args []string) error {
			if schema {
				return command.Exit(printRemoteSchema("decision record"))
			}
			return runDecisionRecord(args[0], api.DecisionKind(kind), file)
		},
	}
	command.OnceNonEmpty(record.Flags(), &kind, "kind", "")
	command.OnceNonEmpty(record.Flags(), &file, "file", "")
	record.Flags().BoolVar(&schema, "schema", false, "")
	list := &cobra.Command{
		Use:  "list <task-id>",
		Args: command.Args(1, 1),
		RunE: func(_ *cobra.Command, args []string) error { return runDecisionList(args[0]) },
	}
	mode := &cobra.Command{
		Use: "mode <task-id> <leader|assignee>",
		Args: func(c *cobra.Command, args []string) error {
			if err := command.Args(2, 2)(c, args); err != nil {
				return err
			}
			if !api.DecisionMode(args[1]).Valid() {
				return command.Usage("cli.error_invalid_value", "<mode>", command.Escape(args[1]))
			}
			return nil
		},
		RunE: func(_ *cobra.Command, args []string) error {
			return runDecisionMode(args[0], api.DecisionMode(args[1]))
		},
	}
	return command.Group("decision", command.RequireProject(record, "schema"), command.RequireProject(list), command.RequireProject(mode))
}

func readDecisionInput(path string) (api.DecisionInput, error) {
	return decodeStrictJSONFile[api.DecisionInput](path, maxDecisionInput, errors.New(config.Text("remote.decision_input", maxDecisionInput)))
}

func runDecisionRecord(id string, kind api.DecisionKind, path string) error {
	input, err := readDecisionInput(path)
	if err != nil {
		return fail(err)
	}
	return withOperationSession(func(ctx context.Context, s *Session) error {
		if input.RecordedBy == "" {
			input.RecordedBy = GitSubmitter(ctx)
		}
		record, err := s.Project.RecordDecision(ctx, client.NewKey(), id, kind, input)
		if err != nil {
			return fail(err)
		}
		return jsonOrLine(record, record.ID)
	})
}

func runDecisionList(id string) error {
	return withOperationSession(func(ctx context.Context, s *Session) error {
		list, err := s.Project.Decisions(ctx, id)
		if err != nil {
			return fail(err)
		}
		if command.JSON() {
			return emitResult(list)
		}
		for _, r := range list.Decisions {
			if _, err := fmt.Fprintf(stdout, "%s\t%s\t%s\t%s\t%s\t%s\n", r.ID, r.Kind, r.CreatedAt.Format(time.RFC3339Nano),
				command.Escape(r.RecordedBy), command.Escape(r.Question), command.Escape(r.Answer)); err != nil {
				return err
			}
		}
		return nil
	})
}

func runDecisionMode(id string, mode api.DecisionMode) error {
	return withOperationSession(func(ctx context.Context, s *Session) error {
		changed, err := s.Project.SetDecisionMode(ctx, client.NewKey(), id, api.SetDecisionMode{Mode: mode})
		if err != nil {
			return fail(err)
		}
		return jsonOrLine(changed, changed.Revision)
	})
}

func GitSubmitter(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	res, err := probe.CaptureWithEnvDirLimit(ctx, "git", []string{"config", "--null", "--get", "user.name"}, process.NonInteractiveGitEnv(process.Environ()), "", 1<<20)
	if err != nil || res.Code != 0 || res.Overflow {
		return ""
	}
	return strings.TrimSuffix(res.Stdout, "\x00")
}

func NewAssignCommand() *cobra.Command {
	var revision uint64
	c := command.RequireProject(&cobra.Command{
		Use:  "assign <task-id> [<assignee>]",
		Args: command.Args(1, 2),
		RunE: func(c *cobra.Command, args []string) error {
			var req api.Assign
			if len(args) == 2 {
				req.Assignee = args[1]
			}
			if c.Flags().Changed("expect-revision") {
				req.ExpectedRevision = &revision
			}
			return runAssign(args[0], req)
		},
	})
	c.Flags().Uint64Var(&revision, "expect-revision", 0, "")
	return c
}

func runAssign(id string, req api.Assign) error {
	return withOperationSession(func(ctx context.Context, s *Session) error {
		t, err := s.Project.Assign(ctx, client.NewKey(), id, req)
		if err != nil {
			return fail(err)
		}
		return jsonOrLine(assignResult{
			TaskID: t.TaskID, Assignee: board.MetadataFrom(t.Text, board.FieldAssignee), Revision: t.Revision,
		}, t.Revision)
	})
}

type assignResult struct {
	TaskID   string `json:"task_id"`
	Assignee string `json:"assignee"`
	Revision uint64 `json:"revision"`
}

func NewConfirmCommand() *cobra.Command {
	var revision uint64
	c := command.RequireProject(&cobra.Command{
		Use:  "confirm <task-id>",
		Args: command.Args(1, 1),
		PreRunE: func(c *cobra.Command, _ []string) error {
			if err := command.Required(c, "expect-revision"); err != nil {
				return err
			}
			if revision == 0 {
				return command.Usage("remote.confirm_revision_required")
			}
			return nil
		},
		RunE: func(_ *cobra.Command, args []string) error { return runConfirm(args[0], revision) },
	})
	c.Flags().Uint64Var(&revision, "expect-revision", 0, "")
	return c
}

func runConfirm(id string, revision uint64) error {
	actorCtx, actorCancel := commandContext()
	actor := GitSubmitter(actorCtx)
	actorCancel()
	if strings.TrimSpace(actor) == "" {
		return fail(errors.New(config.Text("remote.confirm_git_name_required")))
	}
	return withOperationSession(func(ctx context.Context, s *Session) error {
		task, err := s.Project.Confirm(ctx, client.NewKey(), id, api.Confirm{ExpectedRevision: revision, ConfirmedBy: actor})
		if err != nil {
			return fail(err)
		}
		if !command.JSON() {
			return printTask(s, task)
		}
		confirmedBy, ok := board.LastConfirmer(task.Text)
		if !ok {
			return fail(errors.New(config.Text("remote.confirm_record_missing")))
		}
		return emitResult(struct {
			taskRef
			ConfirmedBy string `json:"confirmed_by"`
		}{newTaskRef(s, task), confirmedBy})
	})
}
