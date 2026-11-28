package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

const maxResidualInput = 1 << 20

// residualService is the part of the project service the residual commands
// use; the REST project implements it.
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
	none             bool
	epoch            uint64
}

type residualTriageOptions struct {
	file, kind, decision, task string
	proposal, accept           bool
	categories                 []string
}

// NewResidualCommand builds kander residual.
func NewResidualCommand() *cobra.Command {
	var ro residualRecordOptions
	record := &cobra.Command{
		Use:  "record <task-id>",
		Args: command.Args(1, 1),
		PreRunE: func(c *cobra.Command, _ []string) error {
			if c.Flags().Changed("file") == ro.none {
				return command.Usage("cli.error_flags_exclusive", "--file, --none")
			}
			return command.Together(c, "dispatch-id", "execution-epoch")
		},
		RunE: func(_ *cobra.Command, args []string) error { return runResidualRecord(args[0], ro) },
	}
	command.OnceNonEmpty(record.Flags(), &ro.file, "file", "")
	record.Flags().BoolVar(&ro.none, "none", false, "")
	command.Once(record.Flags(), &ro.dispatchID, "dispatch-id", "")
	record.Flags().Uint64Var(&ro.epoch, "execution-epoch", 0, "")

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
		Use:     "triage",
		Args:    command.Args(0, 0),
		PreRunE: func(c *cobra.Command, _ []string) error { return residualTriageUsage(c, to) },
		RunE:    func(_ *cobra.Command, _ []string) error { return runResidualTriage(to) },
	}
	command.OnceNonEmpty(triage.Flags(), &to.file, "file", "")
	triage.Flags().BoolVar(&to.proposal, "proposal", false, "")
	command.OnceNonEmpty(triage.Flags(), &to.kind, "kind", "")
	command.OnceNonEmpty(triage.Flags(), &to.decision, "decision", "")
	triage.Flags().BoolVar(&to.accept, "accept-proposed", false, "")
	triage.Flags().StringArrayVar(&to.categories, "category", nil, "")
	command.Once(triage.Flags(), &to.task, "task", "")
	return command.Group("residual", command.RequireProject(record), command.RequireProject(list), command.RequireProject(show), command.RequireProject(triage))
}

// residualTriageUsage checks the two forms of triage: a file of records with
// --proposal or --kind, or --accept-proposed with --kind and its filters.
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
		return nil, errors.New("the project service does not support the residual ledger")
	}
	return p, nil
}

// decodeResidualInput reads one JSON value of at most maxResidualInput bytes
// and refuses unknown fields and trailing values.
func decodeResidualInput(path string, value any) error {
	invalid := errors.New(config.Text("remote.residual_input", maxResidualInput))
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxResidualInput+1))
	if err != nil {
		return err
	}
	if len(data) > maxResidualInput || !utf8.Valid(data) {
		return invalid
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(value); err != nil {
		return invalid
	}
	if _, err := d.Token(); err != io.EOF {
		return invalid
	}
	return nil
}

func runResidualRecord(id string, o residualRecordOptions) error {
	authorization, authErr := executionAuthorization(o.dispatchID, o.epoch)
	if authErr != nil {
		return command.UsageText(authErr.Error())
	}
	req := api.ResidualRecord{None: o.none, Authorization: authorization}
	if !o.none {
		var file struct {
			Items []api.ResidualInput `json:"items"`
		}
		if err := decodeResidualInput(o.file, &file); err != nil {
			return fail(err)
		}
		req.Items = file.Items
	}
	ctx, s, release, err := openOperationSession()
	if err != nil {
		return fail(err)
	}
	defer release()
	p, err := residualProject(s)
	if err != nil {
		return fail(err)
	}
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
		return command.Exit(command.Result(out))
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
}

func runResidualList(f client.ResidualFilter) error {
	ctx, s, release, err := openOperationSession()
	if err != nil {
		return fail(err)
	}
	defer release()
	p, err := residualProject(s)
	if err != nil {
		return fail(err)
	}
	list, err := p.Residuals(ctx, f)
	if err != nil {
		return fail(err)
	}
	if command.JSON() {
		return command.Exit(command.Result(list))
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
}

func runResidualShow(item string) error {
	ctx, s, release, err := openOperationSession()
	if err != nil {
		return fail(err)
	}
	defer release()
	p, err := residualProject(s)
	if err != nil {
		return fail(err)
	}
	d, err := p.Residual(ctx, item)
	if err != nil {
		return fail(err)
	}
	if command.JSON() {
		return command.Exit(command.Result(d))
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
}

func runResidualTriage(o residualTriageOptions) error {
	var records []api.ResidualTriageInput
	if !o.accept {
		if err := decodeResidualInput(o.file, &records); err != nil {
			return fail(err)
		}
	}
	ctx, s, release, err := openOperationSession()
	if err != nil {
		return fail(err)
	}
	defer release()
	p, err := residualProject(s)
	if err != nil {
		return fail(err)
	}
	author := GitSubmitter(ctx)
	var out api.ResidualTriageResult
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
		return command.Exit(command.Result(out))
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
}

// residualStateText is a state with its reference, as in "covered 20261129-x-task".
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
