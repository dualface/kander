package next

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/rules"
)

const MaxStepBytes = 1500

type ReadTarget struct {
	File    string `json:"file"`
	Section string `json:"section"`
}

type Result struct {
	TaskID   string      `json:"task_id"`
	State    string      `json:"state"`
	Phase    string      `json:"phase"`
	Step     string      `json:"step"`
	Commands []string    `json:"commands"`
	Read     *ReadTarget `json:"read,omitempty"`
	ReadText string      `json:"read_text,omitempty"`
}

func NewCommand() *cobra.Command {
	var read bool
	c := &cobra.Command{
		Use:  "next <task-id>",
		Args: command.Args(1, 1),
		RunE: func(_ *cobra.Command, args []string) error {
			return command.Exit(runNextCommand(args[0], read))
		},
	}
	c.Flags().BoolVar(&read, "read", false, "")
	return command.RequireProject(c)
}

func runNextCommand(rawTaskID string, read bool) int {
	cfg, err := config.Load(false)
	if err != nil {
		return command.Fail(err)
	}
	if err := remote.RequireBinding(cfg); err != nil {
		return command.Fail(err)
	}
	taskID, err := board.NormalizeTaskID(rawTaskID)
	if err != nil {
		return command.Fail(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return command.Fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	session, err := remote.OpenWith(ctx, cfg, cwd, remote.OpenOptions{SkipWorkerStart: true})
	if err != nil {
		return command.Fail(err)
	}
	opCtx, finishOp := session.OperationContext(ctx)
	defer finishOp()

	snap, err := collectState(opCtx, session, cfg, execGitReader{}, cwd, taskID)
	if err != nil {
		return command.Fail(err)
	}
	res := Derive(snap)
	if read {
		if err := attachReadText(&res); err != nil {
			return command.Fail(err)
		}
	}
	return writeOutput(res)
}

func attachReadText(res *Result) error {
	if res.Read == nil {
		return nil
	}
	paths, err := config.CurrentInstallPaths()
	if err != nil {
		return err
	}
	text, _, err := rules.Section(paths.RulesDir, res.Read.File, res.Read.Section)
	if err != nil {
		return err
	}
	res.ReadText = text
	return nil
}

func writeOutput(res Result) int {
	if res.Commands == nil {
		res.Commands = []string{}
	}
	if command.JSON() {
		return command.Result(res)
	}
	fmt.Fprint(os.Stdout, formatText(res))
	return 0
}

func formatText(res Result) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Task: %s\n", res.TaskID)
	fmt.Fprintf(&b, "State: %s\n", res.State)
	fmt.Fprintf(&b, "Phase: %s\n", res.Phase)
	fmt.Fprintf(&b, "\n%s\n", res.Step)
	if len(res.Commands) > 0 {
		b.WriteString("\nCommands:\n")
		for _, cmd := range res.Commands {
			fmt.Fprintf(&b, "  %s\n", cmd)
		}
	}
	if res.Read != nil {
		fmt.Fprintf(&b, "\nRead: %s %q\n", res.Read.File, res.Read.Section)
	}
	if res.ReadText != "" {
		fmt.Fprintf(&b, "\n%s", res.ReadText)
	}
	return b.String()
}

func nextError(id string, args ...any) error {
	return &command.Failure{
		Code:    command.CodeFailed,
		Status:  1,
		Message: config.Text(id, args...),
	}
}
