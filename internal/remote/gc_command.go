package remote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/servicectl"
)

type GCReport struct {
	DryRun     bool        `json:"dry_run"`
	Projects   []GCProject `json:"projects"`
	Unmatched  []string    `json:"unmatched,omitempty"`
	Unverified []GCEntry   `json:"unverified,omitempty"`
	Server     GCServer    `json:"server"`
	Errors     []string    `json:"errors,omitempty"`
}

type GCServer struct {
	Skipped string              `json:"skipped,omitempty"`
	Refused string              `json:"refused,omitempty"`
	Error   string              `json:"error,omitempty"`
	Report  *api.ServerGCReport `json:"report,omitempty"`
}

func (r GCReport) Incomplete() bool {
	if len(r.Errors) > 0 || len(r.Unverified) > 0 || r.Server.Refused != "" || r.Server.Error != "" || r.Server.Report != nil && r.Server.Report.Incomplete() {
		return true
	}
	return slices.ContainsFunc(r.Projects, GCProject.Incomplete)
}

func (r GCReport) Empty() bool {
	if s := r.Server.Report; s != nil {
		if s.Log != nil && (s.Log.Bytes > 0 || s.Log.Recovered > 0) || s.Events != nil && s.Events.Pruned > 0 || slices.ContainsFunc(s.Projects, api.ServerGCProject.HasWork) {
			return false
		}
	}
	return !slices.ContainsFunc(r.Projects, func(p GCProject) bool { return !p.Empty() })
}

func (r GCReport) status() int {
	if r.Incomplete() {
		return 1
	}
	return 0
}

type serverGC func(context.Context, api.ServerGCRequest) (api.ServerGCReport, error)

var (
	gcPromptIn  io.Reader = os.Stdin
	gcPromptOut io.Writer = os.Stderr
	gcTerminal            = func() bool {
		return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stderr.Fd()))
	}
	gcNow = time.Now

	gcInterrupt = func() (context.Context, context.CancelFunc) {
		return signal.NotifyContext(context.Background(), os.Interrupt)
	}

	gcOpen = func(ctx context.Context) (*Session, *config.Config, error) {
		openCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		return openGC(servicectl.WithCancelParent(openCtx, ctx))
	}

	resolveServerGC = func(ctx context.Context, target string) (serverGC, string, error) {
		if !servicectl.Local(target) {
			return nil, config.Text("gc.client_server_remote", target), nil
		}
		info, err := servicectl.Info(ctx, target)
		if err != nil {
			return nil, "", err
		}
		if err := servicectl.CheckAdminToken(info.DataDir); err != nil {
			return nil, config.Text("gc.client_server_no_key", info.DataDir, err.Error()), nil
		}
		return func(ctx context.Context, req api.ServerGCRequest) (api.ServerGCReport, error) {
			return servicectl.GC(ctx, info, req)
		}, "", nil
	}
)

type clientGCFlags struct {
	olderThan                            string
	dryRun, yes, allProjects, clientOnly bool
}

func NewGCCommand(probe ExecutorProbe) *cobra.Command {
	o := clientGCFlags{olderThan: "7d"}
	c := command.RequireProject(&cobra.Command{
		Use:  "gc",
		Args: command.Args(0, 0),
		RunE: func(*cobra.Command, []string) error { return command.Exit(runClientGC(o, probe, os.Stdout)) },
	})
	flags := c.Flags()
	command.Checked(flags, &o.olderThan, "older-than", "", func(raw string) error {
		_, err := command.ParseRetention("older-than", raw)
		return err
	})
	flags.BoolVar(&o.dryRun, "dry-run", false, "")
	flags.BoolVar(&o.yes, "yes", false, "")
	flags.BoolVar(&o.allProjects, "all-projects", false, "")
	flags.BoolVar(&o.clientOnly, "client-only", false, "")
	return c
}

type clientGC struct {
	flags    clientGCFlags
	opts     GCOptions
	sessions []*Session
	checkout string
	server   serverGC
	request  api.ServerGCRequest
}

func runClientGC(o clientGCFlags, probe ExecutorProbe, stdout io.Writer) int {
	if !o.yes && !o.dryRun {
		if command.JSON() {
			return command.FailStatus(2, command.Interactive(config.Text("gc.client_requires_yes")))
		}
		if !gcTerminal() {
			fmt.Fprintln(os.Stderr, config.Text("gc.client_requires_yes"))
			return 2
		}
	}
	olderThan, err := command.ParseRetention("older-than", o.olderThan)
	if err != nil {
		return command.FailStatus(2, err)
	}
	ctx, stop := gcInterrupt()
	defer stop()
	s, cfg, err := gcOpen(ctx)
	if err != nil {
		return command.Fail(err)
	}
	g := &clientGC{flags: o, sessions: []*Session{s}, request: api.ServerGCRequest{OlderThan: olderThan.String(), LogKeep: command.DefaultLogKeep}}
	g.checkout, _ = os.Getwd()
	g.opts = GCOptions{OlderThan: olderThan, Probe: probe, Mainline: config.MainlineBranch(cfg), Unidentified: s.Client.ClientID() == gcUnidentifiedClient}
	if !o.allProjects {
		g.request.Project = s.Info.Name
	}
	plan := g.pass(ctx, true, nil)
	if o.dryRun {
		return gcClientOutput(stdout, plan)
	}

	if !command.JSON() {
		printClientGC(stdout, plan)
		if plan.Empty() {
			return plan.status()
		}
	}
	if !o.yes {
		confirmed, err := askClientGC(ctx)
		if err != nil {
			return command.Fail(err)
		}
		if !confirmed || ctx.Err() != nil {
			fmt.Fprintln(os.Stderr, config.Text("gc.cancelled"))
			return 1
		}
	}
	return gcClientOutput(stdout, g.pass(ctx, false, &plan))
}

func (g *clientGC) pass(ctx context.Context, dryRun bool, plan *GCReport) GCReport {
	report := GCReport{DryRun: dryRun}
	if plan == nil {
		g.planServer(ctx, &report)
		g.selectProjects(ctx, &report)
	} else {
		report.Server = GCServer{Skipped: plan.Server.Skipped, Refused: plan.Server.Refused, Error: plan.Server.Error}
		report.Unmatched, report.Unverified, report.Errors = plan.Unmatched, plan.Unverified, plan.Errors
	}
	opts := g.opts
	opts.DryRun, opts.Now = dryRun, gcNow()
	for i, s := range g.sessions {
		opts.Checkout = ""
		if i == 0 {
			opts.Checkout = g.checkout
		}
		opts.ScanCheckout = opts.Checkout
		if opts.ScanCheckout == "" {
			opts.ScanCheckout = registeredRoot(s)
		}
		report.Projects = append(report.Projects, s.CollectGarbage(ctx, opts))
	}
	if len(g.sessions) > 0 && len(report.Projects) > 0 {
		collectAuthTerminals(g.sessions[0].Home, opts.Now, opts.OlderThan, dryRun, &report.Projects[0].Journal, nil)
	}
	if !dryRun && g.server != nil && plan.Server.Report != nil {
		g.callServer(ctx, &report, false)
	}
	return report
}

func (g *clientGC) planServer(ctx context.Context, report *GCReport) {
	if g.flags.clientOnly {
		report.Server.Skipped = config.Text("gc.client_server_client_only")
		return
	}
	call, skipped, err := resolveServerGC(ctx, g.sessions[0].ServerURL)
	switch {
	case err != nil:
		report.Server.Error = err.Error()
	case call == nil:
		report.Server.Skipped = skipped
	default:
		g.server = call
		g.callServer(ctx, report, true)
	}
}

func (g *clientGC) callServer(ctx context.Context, report *GCReport, dryRun bool) {
	request := g.request
	request.DryRun = dryRun
	result, err := g.server(ctx, request)
	var refused *api.Error
	switch {
	case err == nil:
		report.Server.Report = &result
	case errors.As(err, &refused) && refused.Status == http.StatusForbidden:
		report.Server.Refused = config.Text("gc.refused")
	case errors.As(err, &refused) && refused.Code == api.CodeGCRunning:
		report.Server.Refused = config.Text("gc.running")
	default:
		report.Server.Error = err.Error()
	}
}

func (g *clientGC) selectProjects(ctx context.Context, report *GCReport) {
	if !g.flags.allProjects {
		return
	}
	bound := g.sessions[0]
	root := filepath.Join(bound.Home, "projects")
	entries, err := fs.ListDirectory(bound.Home, root)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		report.Errors = append(report.Errors, err.Error())
		return
	}
	own := projectNamespace(bound.ServerURL, bound.Info.ID)
	var names []string
	for _, entry := range entries {
		if entry.Kind == fs.KindDirectory && entry.Name != own {
			names = append(names, entry.Name)
		}
	}
	slices.Sort(names)

	planned := map[string]string{}
	if plan := report.Server.Report; plan != nil {
		for _, project := range plan.Projects {
			planned[projectNamespace(bound.ServerURL, api.ProjectID(project.Name))] = project.Name
		}
	}
	for _, name := range names {
		ids, foreign, err := directoryProjects(bound.Home, bound.ServerURL, name)
		switch {
		case err != nil:
			report.Unverified = append(report.Unverified, GCEntry{ID: name, Reason: err.Error()})
			continue
		case len(ids) != 1 && foreign:
			report.Unmatched = append(report.Unmatched, name)
			continue
		case len(ids) != 1 && planned[name] != "":
			info, err := bound.Client.ProjectByName(ctx, planned[name])
			if err != nil || projectNamespace(bound.ServerURL, info.ID) != name {
				report.Unverified = append(report.Unverified, GCEntry{ID: name, Reason: errors.Join(err, errors.New(config.Text("gc.client_directory_unidentified"))).Error()})
				continue
			}
			ids = []string{info.ID}
		case len(ids) != 1:
			report.Unverified = append(report.Unverified, GCEntry{ID: name, Reason: config.Text("gc.client_directory_unidentified")})
			continue
		}
		info, err := bound.Client.Project(ids[0]).Info(ctx)
		switch {
		case api.IsCode(err, api.CodeNotFound):
			report.Unmatched = append(report.Unmatched, name)
			continue
		case err != nil:
			report.Unverified = append(report.Unverified, GCEntry{ID: name, Reason: err.Error()})
			continue
		case info.ID != ids[0]:
			report.Unverified = append(report.Unverified, GCEntry{ID: name, Reason: config.Text("gc.client_directory_unidentified")})
			continue
		}
		g.sessions = append(g.sessions, &Session{ServerURL: bound.ServerURL, Client: bound.Client, Project: bound.Client.Project(info.ID), Info: info, Home: bound.Home})
	}
}

func gcClientOutput(stdout io.Writer, r GCReport) int {
	for _, project := range r.Projects {
		for _, id := range project.journalRemoved {
			key := "gc.launch_failure_removed"
			if r.DryRun {
				key = "gc.launch_failure_planned"
			}
			command.Notify("gc_journal", config.Text(key, id))
		}
	}
	if command.JSON() {
		return command.ResultStatus(r, r.status())
	}
	printClientGC(stdout, r)
	return r.status()
}

func printClientGC(w io.Writer, r GCReport) {
	header := "gc.result_header"
	if r.DryRun {
		header = "gc.plan_header"
	}
	fmt.Fprintln(w, config.Text(header))
	for _, p := range r.Projects {
		fmt.Fprintln(w, config.Text("gc.client_project_line", p.Name,
			p.Worktrees.Count, command.FormatBytes(p.Worktrees.Bytes), p.Branches.Count, command.FormatBytes(p.Branches.Bytes),
			p.ReviewRuntime.Count, command.FormatBytes(p.ReviewRuntime.Bytes), p.Journal.Count, command.FormatBytes(p.Journal.Bytes),
			p.EvidenceRefs.Count, command.FormatBytes(p.EvidenceRefs.Bytes), p.TrackingRefs.Count, command.FormatBytes(p.TrackingRefs.Bytes)))
		for _, c := range []struct {
			key      string
			category GCCategory
		}{{"gc.client_kept_worktree", p.Worktrees}, {"gc.client_kept_branch", p.Branches}, {"gc.client_kept_runtime", p.ReviewRuntime}, {"gc.client_kept_journal", p.Journal}, {"gc.client_kept_ref", p.EvidenceRefs}, {"gc.client_kept_tracking", p.TrackingRefs}} {
			for _, kept := range c.category.Kept {
				fmt.Fprintln(w, config.Text(c.key, kept.ID, oneLine(kept.Reason)))
			}
		}
		for _, deferred := range p.Worktrees.Deferred {
			fmt.Fprintln(w, config.Text("gc.client_deferred", deferred.ID, oneLine(deferred.Reason)))
		}
		for _, skipped := range p.Skipped {
			fmt.Fprintln(w, config.Text("gc.client_skipped", oneLine(skipped)))
		}
		for _, e := range p.Errors {
			fmt.Fprintln(w, config.Text("gc.error", oneLine(e)))
		}
	}
	if len(r.Unmatched) > 0 {
		fmt.Fprintln(w, config.Text("gc.client_unmatched"))
		for _, name := range r.Unmatched {
			fmt.Fprintln(w, "  "+name)
		}
	}
	if len(r.Unverified) > 0 {
		fmt.Fprintln(w, config.Text("gc.client_unverified"))
		for _, entry := range r.Unverified {
			fmt.Fprintln(w, "  "+entry.ID+": "+oneLine(entry.Reason))
		}
	}
	printServerPart(w, r.Server)
	for _, e := range r.Errors {
		fmt.Fprintln(w, config.Text("gc.error", oneLine(e)))
	}
	if r.Empty() && !r.Incomplete() {
		fmt.Fprintln(w, config.Text("gc.nothing"))
	}
}

func registeredRoot(s *Session) string {
	record, err := ReadHostRecord(s.Home)
	if err != nil {
		return ""
	}
	registration, _ := record.Registration(s.ServerURL, s.Info.Name)
	return registration.Root
}

func printServerPart(w io.Writer, s GCServer) {
	switch {
	case s.Skipped != "":
		fmt.Fprintln(w, config.Text("gc.client_server_skipped", oneLine(s.Skipped)))
	case s.Refused != "":
		fmt.Fprintln(w, config.Text("gc.client_server_refused", oneLine(s.Refused)))
	case s.Error != "":
		fmt.Fprintln(w, config.Text("gc.client_server_error", oneLine(s.Error)))
	}
	if s.Report == nil {
		return
	}
	fmt.Fprintln(w, config.Text("gc.client_server_header"))
	for _, p := range s.Report.Projects {
		fmt.Fprintln(w, config.Text("gc.project_line",
			p.Name,
			p.Compaction.Runs, p.Compaction.Files, command.FormatBytes(p.Compaction.Bytes),
			p.Receipts.Files, command.FormatBytes(p.Receipts.Bytes),
			p.Rosters.Rosters, p.Rosters.Files, command.FormatBytes(p.Rosters.Bytes)))
		for _, kept := range []struct {
			key   string
			items []api.ServerGCKept
		}{{"gc.kept_run", p.Compaction.Kept}, {"gc.kept_receipt", p.Receipts.Kept}, {"gc.kept_roster", p.Rosters.Kept}} {
			for _, item := range kept.items {
				fmt.Fprintln(w, config.Text(kept.key, item.ID, oneLine(item.Reason)))
			}
			if kept.key == "gc.kept_run" && p.Receipts.Settled > 0 {
				fmt.Fprintln(w, config.Text("gc.receipts_settled", p.Receipts.Settled))
			}
		}
		for _, warning := range p.Warnings {
			fmt.Fprintln(w, config.Text("gc.warning", oneLine(warning)))
		}
		for _, e := range p.Errors {
			fmt.Fprintln(w, config.Text("gc.error", oneLine(e)))
		}
	}
	if s.Report.Log != nil {
		fmt.Fprintln(w, config.Text("gc.log_line", s.Report.Log.Path, command.FormatBytes(s.Report.Log.Size), command.FormatBytes(s.Report.Log.Bytes)))
		if s.Report.Log.Recovered > 0 {
			key := "gc.log_recovered"
			if s.Report.DryRun {
				key = "gc.log_recover"
			}
			fmt.Fprintln(w, config.Text(key, command.FormatBytes(s.Report.Log.Recovered)))
		}
		if s.Report.Log.Kept != "" {
			fmt.Fprintln(w, config.Text("gc.kept_log", oneLine(s.Report.Log.Kept)))
		}
	}
	if s.Report.Events != nil {
		fmt.Fprintln(w, config.Text("gc.events_line", s.Report.Events.Pruned, s.Report.Events.PrunedThrough))
		for _, kept := range s.Report.Events.Kept {
			fmt.Fprintln(w, config.Text("gc.kept_events", kept.ID, oneLine(kept.Reason)))
		}
	}
	for _, e := range s.Report.Errors {
		fmt.Fprintln(w, config.Text("gc.error", oneLine(e)))
	}
}

func oneLine(text string) string { return command.Escape(strings.TrimSpace(text)) }

func askClientGC(ctx context.Context) (bool, error) {
	return askYesNo(ctx, gcPromptIn, gcPromptOut, config.Text("gc.question"), true)
}
