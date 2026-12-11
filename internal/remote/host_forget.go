package remote

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/clientlocalguards"
)

type forgetOptions struct {
	dryRun, yes bool
	terminal    func() bool
	confirm     func(context.Context) (bool, error)
	probe       func(context.Context, string, time.Duration) ForgetProbe
	timeout     time.Duration
}

func newHostForgetCommand() *cobra.Command {
	o := forgetOptions{terminal: func() bool { return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stderr.Fd())) }, confirm: askForget, probe: probeForgetServer, timeout: 5 * time.Second}
	return hostForgetCommand(o)
}

func hostForgetCommand(o forgetOptions) *cobra.Command {
	c := &cobra.Command{
		Use: "forget <server-url>",
		Args: func(c *cobra.Command, args []string) error {
			if err := command.Args(1, 1)(c, args); err != nil {
				return err
			}
			if _, err := client.New(args[0], forgetProbeClientID); err != nil {
				return command.Usage("host.forget_invalid_url", command.Escape(args[0]))
			}
			return nil
		},
		RunE: func(c *cobra.Command, args []string) error {
			return command.Exit(runHostForget(c.Context(), args[0], o, stdout))
		},
	}
	c.Flags().BoolVar(&o.dryRun, "dry-run", false, "")
	c.Flags().BoolVar(&o.yes, "yes", false, "")
	return c
}

func runHostForget(ctx context.Context, target string, o forgetOptions, out io.Writer) int {
	jsonMode := command.JSON()
	isTerminal := false
	if !o.yes && !o.dryRun && !jsonMode {
		isTerminal = o.terminal()
	}
	if evalForgetRunGate(o.yes, o.dryRun, jsonMode, isTerminal, false, false) == clientlocalguards.ForgetGateVerdictRefuseInteractive {
		return command.FailStatus(2, command.Interactive(config.Text("host.forget_interactive")))
	}
	restoreOverlay := config.KeepEmptyOverlay()
	defer restoreOverlay()
	cfg, err := config.Load(false)
	if err != nil {
		return command.Fail(err)
	}
	config.BindConfigLanguage(cfg)
	targetConfigured := config.PolicyOrigin(config.ServerURL(cfg)) == config.PolicyOrigin(target)
	if evalForgetRunGate(o.yes, o.dryRun, jsonMode, isTerminal, targetConfigured, false) == clientlocalguards.ForgetGateVerdictRefuseConfigured {
		return command.Fail(command.Coded("server_configured", fmt.Errorf("%s", config.Text("host.forget_configured", target))))
	}
	home, err := Home()
	if err != nil {
		return command.Fail(err)
	}
	plan, err := PlanServerForget(home, target)
	if err != nil {
		return command.Fail(err)
	}
	plan.DryRun = o.dryRun
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	probe := func() bool {
		result := o.probe(ctx, target, o.timeout)
		plan.Probe = &result
		// A probe that returns after the user cancelled says nothing about the server: report
		// the cancellation, not a reachable server. The probe's own timeout never ends ctx.
		if ctx.Err() != nil {
			command.Fail(command.Coded("cancelled", fmt.Errorf("%s", config.Text("host.forget_cancelled"))))
			return false
		}
		if result.Result == "not_connected" {
			return true
		}
		command.Fail(command.Coded("server_reachable", fmt.Errorf("%s", config.Text("host.forget_reachable", target, result.Result, result.Error))))
		return false
	}
	gate := evalForgetRunGate(o.yes, o.dryRun, jsonMode, isTerminal, false, plan.empty())
	switch gate {
	case clientlocalguards.ForgetGateVerdictOutputEmpty:
		return outputForget(out, plan)
	case clientlocalguards.ForgetGateVerdictProbeThenOutput:
		if !probe() {
			return 1
		}
		return outputForget(out, plan)
	case clientlocalguards.ForgetGateVerdictProbeThenExecute:
		if !probe() {
			return 1
		}
		if !jsonMode {
			printForget(out, plan, true)
		}
	case clientlocalguards.ForgetGateVerdictProbeConfirmProbeExecute:
		if !probe() {
			return 1
		}
		if !jsonMode {
			printForget(out, plan, true)
		}
		yes, err := o.confirm(ctx)
		if err != nil {
			return command.Fail(err)
		}
		if !yes || ctx.Err() != nil {
			fmt.Fprintln(os.Stderr, config.Text("host.forget_cancelled"))
			return 1
		}
		if !probe() {
			return 1
		}
	}
	plan.Execute(ctx)
	return outputForget(out, plan)
}
func outputForget(w io.Writer, p *ServerForgetPlan) int {
	if command.JSON() {
		return command.ResultStatus(p, p.status())
	}
	printForget(w, p, p.DryRun)
	return p.status()
}
func printForget(w io.Writer, p *ServerForgetPlan, plan bool) {
	key := "host.forget_result"
	if plan {
		key = "host.forget_plan"
	}
	fmt.Fprintln(w, config.Text(key, oneLine(p.ServerURL), oneLine(p.CanonicalURL)))
	if p.Probe != nil {
		fmt.Fprintln(w, config.Text("host.forget_probe", p.Probe.Result, oneLine(p.Probe.Error)))
	}
	fmt.Fprintln(w, config.Text("host.forget_risk"))
	for _, c := range []struct {
		key   string
		value ForgetCategory
	}{{"credentials", p.Credentials}, {"host_scans", p.HostScans}, {"sessions", p.Sessions}, {"policy_cache", p.PolicyCache}, {"view_cache", p.ViewCache}} {
		fmt.Fprintln(w, config.Text("host.forget_category", config.Text("host.forget_"+c.key), c.value.Count, c.value.Removed))
		for _, e := range c.value.Entries {
			printForgetEntry(w, e)
		}
	}
	fmt.Fprintln(w, config.Text("host.forget_category", config.Text("host.forget_registrations"), p.HostRegistrations.Count, p.HostRegistrations.Removed))
	for _, r := range p.HostRegistrations.Entries {
		fmt.Fprintln(w, config.Text("host.forget_registration", oneLine(r.Project), oneLine(r.Root), r.StillBound, oneLine(r.Reason)))
		if r.StillBound {
			fmt.Fprintln(w, config.Text("host.forget_rebind", oneLine(r.Root)))
		}
	}
	for _, e := range p.Kept {
		fmt.Fprintln(w, config.Text("host.forget_kept"))
		printForgetEntry(w, e)
	}
	for _, d := range p.KeptDirectories {
		fmt.Fprintln(w, config.Text("host.forget_directory", oneLine(d.Path), d.Worktrees))
	}
	fmt.Fprintln(w, config.Text("host.forget_retained", p.RetainedExecutions))
	for _, err := range p.Errors {
		fmt.Fprintln(w, config.Text("host.forget_error", oneLine(err)))
	}
	if p.empty() {
		fmt.Fprintln(w, config.Text("host.forget_nothing"))
	}
}
func printForgetEntry(w io.Writer, e ForgetEntry) {
	fmt.Fprintln(w, "  "+oneLine(e.Path))
	if e.ExecutionID != "" {
		fmt.Fprintln(w, config.Text("host.forget_credential", oneLine(e.TaskID), e.ExecutionID, e.Generation, e.ResourceKind, e.Lost, oneLine(e.LostReason), e.StopTarget, oneLine(e.StopResult), oneLine(e.Worktree), oneLine(e.Branch), e.AgentPID, oneLine(e.Window)))
		if strings.HasPrefix(e.StopResult, "pending: ") {
			fmt.Fprintln(w, config.Text("host.forget_pending"))
		}
	}
	if e.Reason != "" {
		fmt.Fprintln(w, config.Text("host.forget_reason", oneLine(e.Reason)))
	}
	if e.NextStep != "" {
		fmt.Fprintln(w, config.Text("host.forget_next", oneLine(e.NextStep)))
	}
}
func askForget(ctx context.Context) (bool, error) {
	fmt.Fprint(os.Stderr, config.Text("host.forget_question"))
	type answer struct {
		line string
		err  error
	}
	answers := make(chan answer, 1)
	go func() { line, err := bufio.NewReader(os.Stdin).ReadString('\n'); answers <- answer{line, err} }()
	select {
	case <-ctx.Done():
		return false, nil
	case a := <-answers:
		if a.err != nil && a.err != io.EOF {
			return false, a.err
		}
		reply := strings.ToLower(strings.TrimSpace(a.line))
		return reply == "y" || reply == "yes", nil
	}
}
