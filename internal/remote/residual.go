package remote

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

const maxResidualInput = command.MaxJSONInputBytes

type residualService interface {
	RecordResiduals(context.Context, string, string, api.ResidualRecord, *client.Claim) (api.ResidualRecordResult, error)
	Residuals(context.Context, client.ResidualFilter) (api.ResidualList, error)
	Residual(context.Context, string) (api.ResidualDetail, error)
	TriageResiduals(context.Context, string, string, api.ResidualTriageRequest) (api.ResidualTriageResult, error)
	AcceptResidualProposals(context.Context, string, string, api.ResidualAcceptRequest) (api.ResidualTriageResult, error)
}

var _ residualService = (*client.Project)(nil)

type residualRecordOptions struct {
	file, dispatchID string
	none, schema     bool
	epoch            uint64
}

type residualTriageOptions struct {
	file, kind, decision, task string
	proposal, accept, schema   bool
	categories                 []string
}

func NewResidualCommand() *cobra.Command {
	var ro residualRecordOptions
	record := &cobra.Command{
		Use: "record <task-id>",
		Args: func(c *cobra.Command, args []string) error {
			if ro.schema {
				return command.SchemaUsage(c, args)
			}
			return command.Args(1, 1)(c, args)
		},
		PreRunE: func(c *cobra.Command, args []string) error {
			if ro.schema {
				return command.SchemaUsage(c, args)
			}
			if c.Flags().Changed("file") == ro.none {
				return command.Usage("cli.error_flags_exclusive", "--file, --none")
			}
			return command.Together(c, "dispatch-id", "execution-epoch")
		},
		RunE: func(_ *cobra.Command, args []string) error {
			if ro.schema {
				return command.Exit(printRemoteSchema("residual record"))
			}
			return runResidualRecord(args[0], ro)
		},
	}
	command.OnceNonEmpty(record.Flags(), &ro.file, "file", "")
	record.Flags().BoolVar(&ro.none, "none", false, "")
	command.Once(record.Flags(), &ro.dispatchID, "dispatch-id", "")
	record.Flags().Uint64Var(&ro.epoch, "execution-epoch", 0, "")
	record.Flags().BoolVar(&ro.schema, "schema", false, "")

	var filter client.ResidualFilter
	list := &cobra.Command{
		Use:  "list",
		Args: command.Args(0, 0),
		RunE: func(_ *cobra.Command, _ []string) error { return runResidualList(filter) },
	}
	command.Once(list.Flags(), &filter.State, "state", "")
	command.Once(list.Flags(), &filter.Task, "task", "")
	command.Once(list.Flags(), &filter.Group, "group", "")
	list.Flags().StringArrayVar(&filter.Categories, "category", nil, "")
	command.Once(list.Flags(), &filter.Source, "source", "")
	list.Flags().BoolVar(&filter.IncludeDeferred, "include-deferred", false, "")

	show := &cobra.Command{
		Use:  "show <item-id>",
		Args: command.Args(1, 1),
		RunE: func(_ *cobra.Command, args []string) error { return runResidualShow(args[0]) },
	}

	var to residualTriageOptions
	triage := &cobra.Command{
		Use: "triage",
		Args: func(c *cobra.Command, args []string) error {
			if to.schema {
				return command.SchemaUsage(c, args)
			}
			return command.Args(0, 0)(c, args)
		},
		PreRunE: func(c *cobra.Command, args []string) error {
			if to.schema {
				return command.SchemaUsage(c, args)
			}
			return residualTriageUsage(c, to)
		},
		RunE: func(_ *cobra.Command, _ []string) error {
			if to.schema {
				return command.Exit(printRemoteSchema("residual triage"))
			}
			return runResidualTriage(to)
		},
	}
	command.OnceNonEmpty(triage.Flags(), &to.file, "file", "")
	triage.Flags().BoolVar(&to.proposal, "proposal", false, "")
	command.OnceNonEmpty(triage.Flags(), &to.kind, "kind", "")
	command.OnceNonEmpty(triage.Flags(), &to.decision, "decision", "")
	triage.Flags().BoolVar(&to.accept, "accept-proposed", false, "")
	triage.Flags().StringArrayVar(&to.categories, "category", nil, "")
	command.Once(triage.Flags(), &to.task, "task", "")
	triage.Flags().BoolVar(&to.schema, "schema", false, "")
	return command.Group("residual", command.RequireProject(record, "schema"), command.RequireProject(list), command.RequireProject(show), command.RequireProject(triage, "schema"))
}

func residualTriageUsage(c *cobra.Command, o residualTriageOptions) error {
	changed := c.Flags().Changed
	if o.kind != "" && o.kind != api.ResidualAuthorHuman && o.kind != api.ResidualAuthorLeader {
		return command.Usage("cli.error_invalid_value", "--kind", command.Escape(o.kind))
	}
	if changed("decision") != (o.kind == api.ResidualAuthorLeader) {
		if o.kind == api.ResidualAuthorLeader {
			return command.Usage("cli.error_flag_needs", "--kind leader", "--decision")
		}
		return command.Usage("cli.error_flag_needs", "--decision", "--kind leader")
	}
	if o.accept {
		switch {
		case changed("file") || o.proposal:
			return command.Usage("cli.error_flags_exclusive", "--accept-proposed, --file, --proposal")
		case o.kind == "":
			return command.Usage("cli.error_flag_needs", "--accept-proposed", "--kind")
		}
		return nil
	}
	switch {
	case changed("category") || changed("task"):
		return command.Usage("cli.error_flag_needs", "--category, --task", "--accept-proposed")
	case !changed("file"):
		return command.Usage("cli.error_flag_required", "--file")
	case o.proposal == (o.kind != ""):
		return command.Usage("cli.error_flags_exclusive", "--proposal, --kind")
	}
	return nil
}

func residualProject(s *Session) (residualService, error) {
	p, ok := s.Project.(residualService)
	if !ok {
		return nil, errors.New(config.Text("remote.residual_unsupported"))
	}
	return p, nil
}

func decodeResidualInput[T any](path string) (T, error) {
	return decodeStrictJSONFile[T](path, maxResidualInput, errors.New(config.Text("remote.residual_input", maxResidualInput)))
}

func withResidualSession(fn func(context.Context, *Session, residualService) error) error {
	return withOperationSession(func(ctx context.Context, s *Session) error {
		p, err := residualProject(s)
		if err != nil {
			return fail(err)
		}
		return fn(ctx, s, p)
	})
}

func runResidualRecord(id string, o residualRecordOptions) error {
	authorization, authErr := executionAuthorization(o.dispatchID, o.epoch)
	if authErr != nil {
		return command.UsageText(authErr.Error())
	}
	req := api.ResidualRecord{None: o.none, Authorization: authorization}
	if !o.none {
		file, err := decodeResidualInput[struct {
			Items []api.ResidualInput `json:"items"`
		}](o.file)
		if err != nil {
			return fail(err)
		}
		req.Items = file.Items
	}
	return withResidualSession(func(ctx context.Context, s *Session, p residualService) error {
		claim, err := claimFor(s, id)
		if err != nil {
			return fail(err)
		}
		req.RecordedBy = GitSubmitter(ctx)
		out, err := p.RecordResiduals(ctx, client.NewKey(), id, req, claim)
		if err != nil {
			return fail(err)
		}
		if command.JSON() {
			return emitResult(out)
		}
		if len(out.Items) == 0 {
			_, err = fmt.Fprintln(stdout, config.Text("remote.residual_recorded_none", id))
			return err
		}
		for _, item := range out.Items {
			if _, err := fmt.Fprintf(stdout, "%s\t%s\t%s\n", item.ItemID, item.Category, command.Escape(firstLine(item.Text))); err != nil {
				return err
			}
		}
		return nil
	})
}

func runResidualList(f client.ResidualFilter) error {
	return withResidualSession(func(ctx context.Context, _ *Session, p residualService) error {
		list, err := p.Residuals(ctx, f)
		if err != nil {
			return fail(err)
		}
		if command.JSON() {
			return emitResult(list)
		}
		if len(list.Items) == 0 {
			_, err = fmt.Fprintln(stdout, config.Text("remote.residual_empty"))
			return err
		}
		task := ""
		for _, v := range list.Items {
			if v.TaskID != task {
				task = v.TaskID
				if _, err := fmt.Fprintf(stdout, "%s\t%s\t%s\n", v.TaskID, v.TaskState, command.Escape(v.TaskTitle)); err != nil {
					return err
				}
			}
			if _, err := fmt.Fprintf(stdout, "  %s\t%s\t%s\t%s\n", v.ItemID, v.Category, residualStateText(v.EffectiveState, v.Decision), command.Escape(firstLine(v.Text))); err != nil {
				return err
			}
			if v.Proposal != nil {
				if _, err := fmt.Fprintf(stdout, "    %s\n", config.Text("remote.residual_proposal", residualStateText(v.Proposal.State, v.Proposal))); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func runResidualShow(item string) error {
	return withResidualSession(func(ctx context.Context, _ *Session, p residualService) error {
		d, err := p.Residual(ctx, item)
		if err != nil {
			return fail(err)
		}
		if command.JSON() {
			return emitResult(d)
		}
		v := d.Item
		state := residualStateText(v.EffectiveState, v.Decision)
		if v.Superseded {
			state += " (" + config.Text("remote.residual_superseded") + ")"
		}
		lines := []string{
			v.ItemID + "\t" + v.TaskID + "\t" + v.TaskState + "\t" + command.Escape(v.TaskTitle),
			v.Source.Kind + "\t" + v.Category + "\t" + state,
			command.Escape(v.Text),
		}
		for _, field := range []string{v.Impact, v.Reason, v.Evidence, v.Hint} {
			if field != "" {
				lines = append(lines, command.Escape(field))
			}
		}
		for _, r := range d.Records {
			lines = append(lines, fmt.Sprintf("%d\t%s\t%s\t%s\t%s", r.Seq, r.AuthorKind, command.Escape(r.Author), residualStateText(r.State, &r), command.Escape(firstLine(r.Reason))))
		}
		_, err = fmt.Fprintln(stdout, strings.Join(lines, "\n"))
		return err
	})
}

func runResidualTriage(o residualTriageOptions) error {
	var records []api.ResidualTriageInput
	if !o.accept {
		var err error
		if records, err = decodeResidualInput[[]api.ResidualTriageInput](o.file); err != nil {
			return fail(err)
		}
	}
	return withResidualSession(func(ctx context.Context, _ *Session, p residualService) error {
		author := GitSubmitter(ctx)
		var (
			out api.ResidualTriageResult
			err error
		)
		if o.accept {
			out, err = p.AcceptResidualProposals(ctx, client.NewKey(), o.kind, api.ResidualAcceptRequest{Categories: o.categories, Task: o.task, Decision: o.decision, RecordedBy: author})
		} else {
			kind := o.kind
			if o.proposal {
				kind = api.ResidualAuthorAgent
			}
			out, err = p.TriageResiduals(ctx, client.NewKey(), kind, api.ResidualTriageRequest{Records: records, Decision: o.decision, RecordedBy: author})
		}
		if err != nil {
			return fail(err)
		}
		if command.JSON() {
			return emitResult(out)
		}
		if o.accept {
			if _, err := fmt.Fprintln(stdout, config.Text("remote.residual_accepted", len(out.Records))); err != nil {
				return err
			}
		}
		for _, r := range out.Records {
			if _, err := fmt.Fprintf(stdout, "%s\t%s\t%s\n", r.ItemID, r.AuthorKind, residualStateText(r.State, &r)); err != nil {
				return err
			}
		}
		return nil
	})
}

func residualStateText(state string, r *api.ResidualTriage) string {
	if r == nil || r.Ref == "" {
		return state
	}
	return state + " " + command.Escape(r.Ref)
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	return line
}
