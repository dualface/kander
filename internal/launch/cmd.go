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
	cli.Register(NewOrchestrateCommand)
	// The issue command front end never imports this package; the takeover
	// starter is wired here so every binary that can start agents also supports
	// `kander issue triage` and the TUI's `s` confirmation.
	issue.SetTriageStarter(StartTriage)
	issue.SetLauncherGate(RefuseTerminalLauncher)
}

func fail(err error) int { return command.Fail(err) }

// AddAgentFlags registers --agent and --launcher, which name a configured execution agent and
// a launcher.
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

// AddDispatchFlags registers the flags that opt a notify or resume message into the durable
// dispatch protocol. Each may be given once and never empty.
func AddDispatchFlags(c *cobra.Command, o *DispatchOptions) {
	command.OnceNonEmpty(c.Flags(), &o.ID, "dispatch-id", "")
	command.OnceNonEmpty(c.Flags(), &o.Kind, "kind", "")
	command.OnceNonEmpty(c.Flags(), &o.Base, "base", "")
	command.OnceNonEmpty(c.Flags(), &o.EvidenceFile, "evidence-file", "")
}

// RequireMessage is the argument check of a command that takes its text from exactly one of
// --message and --message-file: giving neither, or both, an empty file path, or an inline text
// that is blank, is an argument error. Reading the file and judging its content is left to the
// command body.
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

// NewStartCommand builds kander start.
func NewStartCommand() *cobra.Command {
	var agent, launcher, host string
	var timeout float64
	c := command.RequireProject(&cobra.Command{
		Use:  "start [task-id]",
		Args: command.Args(0, 1),
	})
	// Choosing a task from a list needs a terminal; --json refuses it as an argument error.
	// A start on another host names its task, and only such a start waits.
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
	return c
}

// NewResumeCommand builds kander resume.
func NewResumeCommand() *cobra.Command {
	var o resumeOptions
	c := command.RequireProject(&cobra.Command{
		Use:  "resume <task-id>",
		Args: command.Args(1, 1),
	})
	c.PreRunE = func(_ *cobra.Command, args []string) error { return o.validate(c, args[0]) }
	c.RunE = func(_ *cobra.Command, args []string) error { return command.Exit(runResume(c, args[0], o)) }
	flags := c.Flags()
	flags.StringVar(&o.message, "message", "", "")
	flags.StringVar(&o.messageFile, "message-file", "", "")
	command.Seconds(flags, &o.timeout, "timeout", notifyDefaultTimeout, "", "launch.resume_timeout_must_be_a_finite_number_greater_than")
	flags.BoolVar(&o.adopt, "adopt", false, "")
	flags.BoolVar(&o.release, "release", false, "")
	flags.StringVar(&o.decision, "decision", "", "")
	AddAgentFlags(c, &o.agent, &o.launcher)
	AddDispatchFlags(c, &o.dispatch)
	return c
}

// resumeOptions are the flags of kander resume.
type resumeOptions struct {
	message, messageFile, decision, agent, launcher string
	timeout                                         float64
	adopt, release                                  bool
	dispatch                                        DispatchOptions
}

// validate applies the contract's rules for the three forms of resume: a message, --adopt, and
// --release, the last two of which take only a decision.
func (o resumeOptions) validate(c *cobra.Command, task string) error {
	if o.release && o.adopt {
		return command.Usage("remote.release_takes_only_a_decision")
	}
	if !o.release && !o.adopt {
		return RequireMessage(c, "resume")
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

// runStart implements kander start in server mode.
func runStart(agent, launcher string, rest []string) int {
	// The order of a worker's start leaves the environment before anything
	// else runs, so nothing this start launches inherits it.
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
		cwd, err := os.Getwd()
		if err != nil {
			return fail(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), remoteCall)
		defer cancel()
		session, err := remote.Open(ctx, cfg, cwd)
		if err != nil {
			return fail(err)
		}
		operationCtx, finishOperation := session.OperationContext(ctx)
		defer finishOperation()
		ctx = operationCtx
		selected, err := remote.SelectTask(ctx, session, "todo", os.Stdin, os.Stdout)
		if err != nil {
			return fail(err)
		}
		taskID = selected.TaskID
	} else {
		taskID = rest[0]
	}
	// The signal handling lasts until the command ends; a foreground agent keeps its SIGINT
	// caught until then, while every other signal gets its default disposition with the result.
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

// runResume implements kander resume against the server.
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

// resumeActionExit ends a resume that only released or adopted the execution of a card.
func resumeActionExit(action, task string) int {
	if command.JSON() {
		return command.Result(struct {
			Action string `json:"action"`
			TaskID string `json:"task_id"`
		}{action, task})
	}
	return 0
}
