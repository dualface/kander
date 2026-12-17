package eventcmd

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

const listRequestTimeout = 30 * time.Second

type listOptions struct {
	server      string
	projects    []string
	allProjects bool
	types       []string
	task        string
	group       string
	since       *time.Time
	until       *time.Time
	afterSeq    uint64
	beforeSeq   uint64
	order       string
	limit       int
}

func newListCommand() *cobra.Command {
	opts := listOptions{
		order: "desc",
		limit: api.DefaultEventHistoryLimit,
	}
	cmd := &cobra.Command{
		Use:  "list",
		Args: command.Args(0, 0),
		PreRunE: func(c *cobra.Command, _ []string) error {
			return validateListOptions(c, opts)
		},
		RunE: func(c *cobra.Command, _ []string) error {
			return runList(c, opts)
		},
	}
	f := cmd.Flags()
	registerCheckedOnce(f, &opts.server, "server", func(raw string) error {
		_, err := validateServerURL(raw)
		return err
	})
	registerProjectFlag(f, &opts.projects)
	f.BoolVar(&opts.allProjects, "all-projects", false, "")
	registerTypeFlag(f, &opts.types)
	command.OnceNonEmpty(f, &opts.task, "task", "")
	command.OnceNonEmpty(f, &opts.group, "group", "")
	registerTimestampFlag(f, &opts.since, "since")
	registerTimestampFlag(f, &opts.until, "until")
	f.Var(&uint64FlagValue{dst: &opts.afterSeq, flag: "--after-seq", minVal: 0, errCode: "events.invalid_after_seq"}, "after-seq", "")
	f.Var(&uint64FlagValue{dst: &opts.beforeSeq, flag: "--before-seq", minVal: 1, errCode: "events.invalid_before_seq"}, "before-seq", "")
	registerCheckedOnce(f, &opts.order, "order", func(raw string) error {
		if raw != "asc" && raw != "desc" {
			return command.Usage("events.invalid_order", command.Escape(raw))
		}
		return nil
	})
	f.Var(&intFlagValue{dst: &opts.limit, flag: "--limit", minVal: 1, maxVal: api.MaxEventLimit, errCode: "events.invalid_list_limit"}, "limit", "")
	return command.RequireProject(cmd, "project", "all-projects")
}

func validateListOptions(c *cobra.Command, opts listOptions) error {
	if opts.allProjects && len(opts.projects) > 0 {
		return command.Usage("events.project_all_conflict")
	}
	hasAfter := c.Flags().Changed("after-seq")
	hasBefore := c.Flags().Changed("before-seq")
	if hasAfter && hasBefore {
		return command.Usage("events.seq_bounds_conflict")
	}
	if hasAfter && opts.order != "asc" {
		return command.Usage("events.after_seq_requires_asc")
	}
	if hasBefore && opts.order != "desc" {
		return command.Usage("events.before_seq_requires_desc")
	}
	if opts.since != nil && opts.until != nil && opts.since.After(*opts.until) {
		return command.Usage("events.since_after_until")
	}
	return nil
}

func runList(_ *cobra.Command, opts listOptions) error {
	scope, err := openReadOnlyScope(opts.server, opts.projects, opts.allProjects)
	if err != nil {
		return command.Exit(command.Fail(err))
	}
	sigCtx, stop := tailSignalContext()
	defer stop()
	ctx, cancel := context.WithTimeout(sigCtx, listRequestTimeout)
	defer cancel()

	page, err := scope.history(ctx, api.EventHistoryOptions{
		TaskID:    opts.task,
		GroupID:   opts.group,
		Types:     opts.types,
		Since:     opts.since,
		Until:     opts.until,
		AfterSeq:  opts.afterSeq,
		BeforeSeq: opts.beforeSeq,
		Order:     opts.order,
		Limit:     opts.limit,
	})
	if err != nil {
		return command.Exit(command.Fail(err))
	}
	if page.Events == nil {
		page.Events = []api.Event{}
	}
	if command.JSON() {
		return command.Exit(command.Result(page))
	}
	if len(page.Events) == 0 {
		fmt.Fprintln(os.Stdout, config.Text("events.list_empty"))
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "SEQ\tAT\tTYPE\tPROJECT\tSUBJECT\tACTOR\tSOURCE")
	for _, ev := range page.Events {
		fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\t%s\n",
			ev.Seq,
			formatEventTime(ev.At),
			formatEventType(ev),
			formatEventProject(ev),
			formatEventSubject(ev),
			cmp.Or(ev.Actor, "-"),
			cmp.Or(ev.Source, "-"),
		)
	}
	if err := w.Flush(); err != nil {
		return command.Exit(command.Fail(err))
	}
	if page.HasMore {
		if opts.order == "asc" && page.NextAfterSeq > 0 {
			fmt.Fprintln(os.Stdout, config.Text("events.list_more_after", page.NextAfterSeq))
		} else if page.NextBeforeSeq > 0 {
			fmt.Fprintln(os.Stdout, config.Text("events.list_more_before", page.NextBeforeSeq))
		}
	}
	return nil
}
