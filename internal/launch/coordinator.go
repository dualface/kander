package launch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/review"
)

func init() { board.SetWrapUpGitVerifier(verifyWrapUpCompletion) }

func verifyWrapUpGit(ctx context.Context, cwd string, facts board.CoordinatorGitFacts) error {
	g := facts.Integration
	if cwd != "" {
		g.CWD = cwd
	}
	if err := verifyIntegrationTarget(ctx, g, facts.IntegrationTarget); err != nil {
		return err
	}
	for _, c := range facts.Closures {
		if err := review.VerifyClosedReviewGit(ctx, g.CWD, c); err != nil {
			return err
		}
	}
	return verifyIntegrationTarget(ctx, g, facts.IntegrationTarget)
}

func verifyWrapUpCompletion(ctx context.Context, root string, facts board.CoordinatorGitFacts) error {
	working, err := os.Getwd()
	if err != nil {
		return err
	}
	for _, cwd := range []string{facts.Integration.CWD, working, filepath.Dir(root)} {
		if exec.CommandContext(ctx, "git", "-C", cwd, "cat-file", "-e", facts.Integration.TargetCommit+"^{commit}").Run() == nil {
			return verifyWrapUpGit(ctx, cwd, facts)
		}
	}
	return launchError("launch.wrap_up_needs_checkout", facts.Integration.TaskID, facts.Integration.TargetCommit)
}

const reconcileExitPartial = 3

const (
	reconcileComplete = "complete"
	reconcilePartial  = "partial"
	reconcileFailed   = "failed"
)

type reconcileOutput struct {
	board.CoordinatorCheckpoint
	Result string `json:"result"`
}

func finishReconcile(c board.CoordinatorCheckpoint, err error) int {
	var blocked *board.CoordinatorBlockedError
	output, status := reconcileOutput{CoordinatorCheckpoint: c, Result: reconcileComplete}, 0
	switch {
	case errors.As(err, &blocked):
		output.Result, status = reconcileFailed, 1
		if command.JSON() {
			command.Notify("reconcile_blocked", err.Error())
		} else {
			fmt.Fprintf(os.Stderr, "kander: %s\n", err)
		}
	case err != nil:
		return fail(err)
	case len(c.BlockedMembers()) > 0:
		output.Result, status = reconcilePartial, reconcileExitPartial
	}
	return command.ObjectStatus(output, status)
}

const releaseSyntax = "kander coordinator release --end-execution <absolute-release.json>"

type leadingFlag struct {
	flags *pflag.FlagSet
	given bool
}

func (f *leadingFlag) String() string { return strconv.FormatBool(f.given) }
func (f *leadingFlag) Type() string   { return "bool" }

func (f *leadingFlag) Set(value string) error {
	given, err := strconv.ParseBool(value)
	if err != nil {
		return err
	}
	if len(f.flags.Args()) > 0 {
		return command.Usage("remote.coordinator_end_execution_position")
	}
	f.given = given
	return nil
}

func NewCoordinatorCommand() *cobra.Command {
	sub := func(action, argument string, valid func(string) error) *cobra.Command {
		return command.RequireProject(&cobra.Command{
			Use: action + " " + argument,
			Args: func(c *cobra.Command, args []string) error {
				if err := command.Args(1, 1)(c, args); err != nil {
					return err
				}
				return valid(args[0])
			},
			RunE: func(_ *cobra.Command, args []string) error { return command.Exit(runCoordinator(action, args[0])) },
		})
	}
	anything := func(string) error { return nil }
	absolute := func(path string) error {
		if !command.IsStdinPath(path) && !filepath.IsAbs(path) {
			return command.Usage("cli.error_absolute_path", path)
		}
		return nil
	}
	subSchema := func(action, argument string, valid func(string) error) *cobra.Command {
		var schema bool
		c := command.RequireProject(&cobra.Command{
			Use: action + " " + argument,
			Args: func(c *cobra.Command, args []string) error {
				if schema {
					return command.SchemaUsage(c, args)
				}
				if err := command.Args(1, 1)(c, args); err != nil {
					return err
				}
				return valid(args[0])
			},
			PreRunE: func(c *cobra.Command, args []string) error {
				if schema {
					return command.SchemaUsage(c, args)
				}
				return nil
			},
			RunE: func(_ *cobra.Command, args []string) error {
				if schema {
					return command.Exit(PrintSchema("coordinator " + action))
				}
				return command.Exit(runCoordinator(action, args[0]))
			},
		}, "schema")
		c.Flags().BoolVar(&schema, "schema", false, "")
		return c
	}
	var endExecution leadingFlag
	release := subSchema("release", "<release.json>", func(path string) error {
		if !endExecution.given {
			return command.UsageText(config.Text("remote.coordinator_release_needs_end_execution") + "\n" + releaseSyntax)
		}
		return absolute(path)
	})
	endExecution.flags = release.Flags()
	release.Flags().Var(&endExecution, "end-execution", "")
	release.Flags().Lookup("end-execution").NoOptDefVal = "true"
	return command.Group("coordinator",
		sub("show", "<group-id>", anything),
		subSchema("claim", "<claim.json>", absolute),
		subSchema("reconcile", "<observations.json>", absolute),
		subSchema("recover", "<request.json>", absolute),
		subSchema("remove-member", "<request.json>", absolute),
		release,
		subSchema("integrate", "<integration.json>", absolute),
		sub("integration-show", "<target-ref>", func(ref string) error {
			if !api.IntegrationTarget(ref) {
				return command.Usage("cli.error_invalid_value", "<target-ref>", ref)
			}
			return nil
		}),
	)
}

func runCoordinator(action, argument string) int {
	args := []string{action, argument}
	cfg, err := config.Load(false)
	if err != nil {
		return fail(err)
	}
	if err := remote.RequireBinding(cfg); err != nil {
		return fail(err)
	}
	if action == "integrate" || action == "integration-show" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		return runRemoteIntegration(ctx, cfg, args)
	}
	return runRemoteCoordinator(context.Background(), cfg, args)
}
