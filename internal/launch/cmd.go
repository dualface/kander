package launch

import (
	"context"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/cli"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/remote"
)

func init() {
	cli.Register(NewStartCommand)
	cli.Register(NewResumeCommand)
	cli.Register(NewDispatchCommand)
	cli.Register(NewCoordinatorCommand)
	cli.Register(NewDeliverCommand)
	cli.Register(NewOrchestrateCommand)
	issue.SetTriageStarter(StartTriage)
	issue.SetLauncherGate(RefuseTerminalLauncher)
}

type StartResult struct {
	Authorization string
	executionID   string
	TaskID        string
	Size          string
	Tier          string
	Agent         string
	Plan          LaunchPlan
	Outcome       LaunchOutcome
	Superseded    bool
	Warnings      []string
}

type StartPreview struct {
	Schedule *StartPlan
	Warnings []string
	TaskID   string
	State    string
	Size     string
	Tier     string
	Agent    string
	Launcher string
}

func StartProblem(entry board.Entry, text string) error {
	if problem := board.ValidateTodoContract(entry.Kind, text); problem != nil {
		return problem
	}
	return board.ValidateMutable(entry, text)
}

func parentDir(p string) string {
	dir := p
	if i := lastSlash(dir); i >= 0 {
		return dir[:i]
	}
	return dir
}

func lastSlash(p string) int {
	i := strings.LastIndex(p, "/")
	j := strings.LastIndex(p, `\`)
	if j > i {
		return j
	}
	return i
}

func fail(err error) int { return command.Fail(err) }

func AddAgentFlags(c *cobra.Command, agent, launcher *string) {
	command.Checked(c.Flags(), agent, "agent", "", func(name string) error {
		if !config.ValidAgentName(name) {
			return command.Usage("launch.unknown_agent", name)
		}
		return nil
	})
	command.Checked(c.Flags(), launcher, "launcher", "", func(name string) error {
		if !config.ValidLauncherName(name) {
			return command.Usage("launch.unknown_launcher", name)
		}
		return nil
	})
}

func AddDispatchFlags(c *cobra.Command, o *DispatchOptions) {
	command.OnceNonEmpty(c.Flags(), &o.ID, "dispatch-id", "")
	command.OnceNonEmpty(c.Flags(), &o.Kind, "kind", "")
	command.OnceNonEmpty(c.Flags(), &o.Base, "base", "")
	command.OnceNonEmpty(c.Flags(), &o.EvidenceFile, "evidence-file", "")
}

func RequireMessage(c *cobra.Command, name string) error {
	flags := c.Flags()
	if flags.Changed("message") == flags.Changed("message-file") {
		return command.Usage("launch.requires_exactly_one_of_message_or_message_file", name)
	}
	if flags.Changed("message") {
		if text, _ := flags.GetString("message"); strings.TrimSpace(text) == "" {
			return command.Usage("launch.message_must_not_be_empty", name)
		}
		return nil
	}
	if path, _ := flags.GetString("message-file"); path == "" {
		return command.Usage("cli.error_invalid_value", "--message-file", "")
	}
	return nil
}

func NewStartCommand() *cobra.Command {
	var agent, launcher, host string
	var timeout float64
	c := command.RequireProject(&cobra.Command{
		Use:  "start [task-id]",
		Args: command.Args(0, 1),
	})
	c.PreRunE = func(_ *cobra.Command, args []string) error {
		if c.Flags().Changed("timeout") && !c.Flags().Changed("host") {
			return command.Usage("host.timeout_needs_host")
		}
		if len(args) == 0 && c.Flags().Changed("host") {
			return command.Usage("host.start_needs_task")
		}
		if len(args) == 0 && command.JSON() {
			return command.Interactive(t("launch.interactive_select_task"))
		}
		return nil
	}
	c.RunE = func(_ *cobra.Command, args []string) error {
		if c.Flags().Changed("host") {
			return command.Exit(runHostStart(host, agent, launcher, timeout, args[0]))
		}
		return command.Exit(runStart(agent, launcher, args))
	}
	AddAgentFlags(c, &agent, &launcher)
	command.Checked(c.Flags(), &host, "host", "", func(name string) error {
		if !config.ValidHostName(name) {
			return command.Usage("host.invalid_host_name", command.Escape(name))
		}
		return nil
	})
	command.Seconds(c.Flags(), &timeout, "timeout", hostStartDefaultTimeout, "", "host.timeout_invalid")
	addScheduleCommands(c)
	return c
}

func NewResumeCommand() *cobra.Command {
	var o resumeOptions
	c := command.RequireProject(&cobra.Command{
		Use: "resume <task-id>",
		Args: func(c *cobra.Command, args []string) error {
			if o.schema {
				return command.SchemaUsage(c, args)
			}
			return command.Args(1, 1)(c, args)
		},
	}, "schema")
	c.PreRunE = func(c *cobra.Command, args []string) error {
		if o.schema {
			return command.SchemaUsage(c, args)
		}
		return o.validate(c, args[0])
	}
	c.RunE = func(_ *cobra.Command, args []string) error {
		if o.schema {
			return command.Exit(PrintSchema("resume"))
		}
		return command.Exit(runResume(c, args[0], o))
	}
	flags := c.Flags()
	flags.StringVar(&o.message, "message", "", "")
	flags.StringVar(&o.messageFile, "message-file", "", "")
	command.Seconds(flags, &o.timeout, "timeout", notifyDefaultTimeout, "", "launch.resume_timeout_must_be_a_finite_number_greater_than")
	flags.BoolVar(&o.adopt, "adopt", false, "")
	flags.BoolVar(&o.release, "release", false, "")
	flags.StringVar(&o.decision, "decision", "", "")
	flags.BoolVar(&o.schema, "schema", false, "")
	AddAgentFlags(c, &o.agent, &o.launcher)
	AddDispatchFlags(c, &o.dispatch)
	return c
}

type resumeOptions struct {
	message, messageFile, decision, agent, launcher string
	timeout                                         float64
	adopt, release, schema                          bool
	dispatch                                        DispatchOptions
}

func (o resumeOptions) validate(c *cobra.Command, task string) error {
	if o.release && o.adopt {
		return command.Usage("remote.release_takes_only_a_decision")
	}
	if !o.release && !o.adopt {
		return command.First(
			RequireMessage(c, "resume"),
			command.ValidateSingleStdin(o.messageFile, o.dispatch.EvidenceFile),
		)
	}
	for _, name := range []string{"agent", "message", "message-file", "launcher", "timeout", "dispatch-id", "kind", "base", "evidence-file"} {
		if c.Flags().Changed(name) {
			if o.release {
				return command.Usage("remote.release_takes_only_a_decision")
			}
			return command.Usage("launch.adopt_takes_only_a_decision")
		}
	}
	switch {
	case strings.TrimSpace(o.decision) == "" && o.release:
		return command.Usage("remote.release_takes_only_a_decision")
	case strings.TrimSpace(o.decision) == "":
		return command.Usage("board.adopt_decision_required", task)
	}
	return nil
}

func runStart(agent, launcher string, rest []string) int {
	order := takeStartOrder()
	var taskID string
	if len(rest) == 0 && command.JSON() {
		return command.FailStatus(2, command.Interactive(t("launch.interactive_select_task")))
	}
	if len(rest) == 0 {
		cfg, err := config.Load(false)
		if err != nil {
			return fail(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), remoteCall)
		defer cancel()
		ctx, session, _, finishOperation, err := openRemoteOperation(ctx, cfg)
		if err != nil {
			return fail(err)
		}
		defer finishOperation()
		selected, err := remote.SelectTask(ctx, session, "todo", os.Stdin, os.Stdout)
		if err != nil {
			return fail(err)
		}
		taskID = selected.TaskID
	} else {
		taskID = rest[0]
	}
	if order != "" && launcher == "foreground" && !command.JSON() {
		if err := runSharedOrder(order, taskID, agent); err != nil {
			return exitLaunch(err)
		}
		return 0
	}
	interrupt := installLaunchInterrupt()
	defer interrupt.close()
	result, err := launchRemote(remoteLaunchInput{Agent: agent, Launcher: launcher, TaskID: taskID, StartOrder: order, Interrupt: interrupt})
	interrupt.finish()
	for _, warning := range result.Warnings {
		command.Notify("launch_warning", warning)
	}
	if err != nil {
		return exitLaunch(err)
	}
	if result.Superseded {
		return supersededExit("start", result.TaskID, result.Plan, result.Outcome)
	}
	return startedExit("start", board.Entry{TaskID: result.TaskID, Kind: result.Size}, result.Tier, result.Agent, result.Plan, result.Outcome, nil)
}

func runResume(c *cobra.Command, task string, o resumeOptions) int {
	dispatchOptions := o.dispatch
	dispatchOptions.Decision = o.decision
	cfg, err := config.Load(false)
	if err != nil {
		return fail(err)
	}
	if err := remote.RequireBinding(cfg); err != nil {
		return fail(err)
	}
	if o.release {
		if err := commandRemoteRelease(cfg, task, o.decision); err != nil {
			return fail(err)
		}
		return resumeActionExit("release", task)
	}
	if o.adopt {
		if err := commandRemoteAdopt(cfg, task, o.decision); err != nil {
			return fail(err)
		}
		return resumeActionExit("adopt", task)
	}
	var agentPtr *string
	if c.Flags().Changed("agent") {
		agentPtr = &o.agent
	}
	return runRemoteResume(cfg, agentPtr, o.launcher, task, o.message, o.messageFile, c.Flags().Changed("message"), o.timeout, dispatchOptions)
}

func resumeActionExit(action, task string) int {
	if command.JSON() {
		return command.Result(struct {
			Action string `json:"action"`
			TaskID string `json:"task_id"`
		}{action, task})
	}
	return 0
}
