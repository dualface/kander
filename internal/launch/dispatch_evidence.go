package launch

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/liveness"
	"github.com/dualface/kander/v2/internal/remote"
)

func readDispatchEvidence(path string) (board.DispatchEvidence, error) {
	var evidence board.DispatchEvidence
	if path == "" {
		return evidence, nil
	}
	data, err := command.ReadInput(path, command.MaxJSONInputBytes)
	if err != nil {
		return evidence, err
	}
	err = board.DecodeReviewJSON(data, &evidence)
	return evidence, err
}

func observedDispatchExit(ctx context.Context, s board.Snapshot, dispatchID string) (board.WrapUpExitEvidence, error) {
	start := time.Now()
	observed := DispatchObservation(ctx, s)
	if err := ctx.Err(); err != nil {
		return board.WrapUpExitEvidence{}, err
	}
	if board.MetadataFrom(s.Text, board.FieldSession) == "" || !observed.ValidFor(s.Entry, s.Text) || observed.Status != liveness.Stopped || observed.ObservedAt.Before(start) || observed.ObservedAt.After(time.Now()) || time.Since(observed.ObservedAt) > 30*time.Second {
		return board.WrapUpExitEvidence{}, launchError("launch.dispatch_recovery_unproven", dispatchID, observed.Detail)
	}
	return board.WrapUpExitEvidence{Outcome: "stopped", CardRevision: s.Revision, Session: observed.Identity.Session, Window: observed.Identity.Window, Owner: observed.Identity.Owner, StartedAt: observed.Identity.StartedAt, ObservedAt: observed.ObservedAt}, nil
}

func verifyDispatchRebase(ctx context.Context, g board.DispatchIntegration) error {
	diff := func(base, target string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", "-C", g.CWD, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--binary", "--full-index", "--no-renames", base, target, "--")
		raw, err := cmd.Output()
		if err != nil {
			return "", launchError("board.dispatch_evidence_invalid", "rebase diff: "+err.Error())
		}
		return remote.NormalizePatch(string(raw)), nil
	}
	before, err := diff(g.ReviewBase, g.ReviewTarget)
	if err != nil {
		return err
	}
	after, err := diff(g.RebasedBase, g.SourceCommit)
	if err != nil {
		return err
	}
	if before != after {
		return launchError("board.dispatch_evidence_invalid", "rebased delivery does not preserve the reviewed patch")
	}
	return nil
}

func verifyDispatchIntegration(ctx context.Context, g board.DispatchIntegration) error {
	return verifyIntegrationTarget(ctx, g, "")
}

func verifyIntegrationTarget(ctx context.Context, g board.DispatchIntegration, target string) error {
	return checkIntegrationTarget(ctx, g, target, nil, false)
}

func checkIntegrationTarget(ctx context.Context, g board.DispatchIntegration, target string, snapshot *api.BranchSnapshot, beforePublication bool) error {
	if !filepath.IsAbs(g.CWD) {
		return launchError("board.dispatch_evidence_invalid", "integration CWD or target ref")
	}
	branch, err := integrationMainline(g.CWD, snapshot)
	if err != nil {
		return err
	}
	if target != "" {
		if target == "main" && branch == "develop" {
			return launchError("board.dispatch_evidence_invalid", "integration CWD or target ref")
		}
		branch = target
	}
	if g.TargetRef != "refs/heads/"+branch && g.TargetRef != "refs/remotes/origin/"+branch {
		return launchError("board.dispatch_evidence_invalid", "integration CWD or target ref")
	}
	if target != "" && exec.CommandContext(ctx, "git", "-C", g.CWD, "check-ref-format", "--branch", target).Run() != nil {
		return launchError("board.dispatch_evidence_invalid", "integration CWD or target ref")
	}
	for _, commit := range []string{g.SourceCommit, g.TargetCommit, g.ReviewTarget, g.ReviewBase} {
		if len(commit) != 40 || strings.Trim(commit, "0123456789abcdef") != "" {
			return launchError("board.dispatch_evidence_invalid", "integration commit")
		}
	}
	git := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", g.CWD}, args...)...)
		data, err := cmd.CombinedOutput()
		if err != nil {
			return "", launchError("board.dispatch_evidence_invalid", strings.TrimSpace(string(data))+": "+err.Error())
		}
		return strings.TrimSpace(string(data)), nil
	}
	resolve := func() (string, error) {
		if target == "" {
			return git("rev-parse", "--verify", g.TargetRef+"^{commit}")
		}
		exact, err := git("show-ref", "--verify", "--hash", g.TargetRef)
		if err != nil {
			return "", err
		}
		return git("rev-parse", "--verify", exact+"^{commit}")
	}
	head, err := resolve()
	if err != nil {
		return err
	}
	publication := [2]string{g.TargetCommit, head}
	if beforePublication {
		publication = [2]string{head, g.TargetCommit}
	}
	edges := [][2]string{{g.ReviewBase, g.ReviewTarget}, {g.SourceCommit, g.TargetCommit}, publication}
	if g.RebasedBase == "" {
		if g.SourceCommit != g.ReviewTarget {
			return launchError("board.dispatch_evidence_invalid", "source must equal the closed target or provide an explicit rebase mapping")
		}
		edges = append(edges, [2]string{g.ReviewTarget, g.SourceCommit})
	} else {
		if len(g.RebasedBase) != 40 || strings.Trim(g.RebasedBase, "0123456789abcdef") != "" {
			return launchError("board.dispatch_evidence_invalid", "rebased base")
		}
		edges = append(edges, [2]string{g.ReviewBase, g.RebasedBase}, [2]string{g.RebasedBase, g.SourceCommit})
		if err := verifyDispatchRebase(ctx, g); err != nil {
			return err
		}
	}
	for _, edge := range edges {
		if _, err = git("merge-base", "--is-ancestor", edge[0], edge[1]); err != nil {
			return fmt.Errorf("git merge-base --is-ancestor %s %s: %w", edge[0], edge[1], err)
		}
	}
	after, err := resolve()
	if err != nil {
		return err
	}
	if after != head {
		return launchError("board.dispatch_evidence_invalid", "integration target changed during verification")
	}
	return nil
}

func verifyPortableWrapUpTarget(cwd, target, ref string, snapshot *api.BranchSnapshot) error {
	if target == "" {
		if snapshot != nil && ref != "refs/heads/"+config.MainlineBranchFor(snapshot.BranchMode) {
			return launchError("board.dispatch_evidence_invalid", "integration CWD or target ref")
		}
		return nil
	}
	if ref != "refs/heads/"+target {
		return launchError("board.dispatch_evidence_invalid", "integration binding")
	}
	if target == "main" {
		mainline, err := integrationMainline(cwd, snapshot)
		if err != nil {
			return err
		}
		if mainline == "develop" {
			return launchError("board.dispatch_evidence_invalid", "integration CWD or target ref")
		}
	}
	return nil
}

func portableTargetNeedsSnapshot(target string) bool { return target == "" || target == "main" }

func integrationMainline(cwd string, snapshot *api.BranchSnapshot) (string, error) {
	if snapshot != nil {
		return config.MainlineBranchFor(snapshot.BranchMode), nil
	}
	cfg, err := config.LoadFor(cwd)
	if err != nil {
		return "", err
	}
	return config.MainlineBranch(cfg), nil
}

type WrapUpRequest struct {
	TaskID           string               `json:"task_id"`
	DispatchID       string               `json:"dispatch_id"`
	ExpectedRevision uint64               `json:"expected_revision"`
	Intent           *board.DispatchInput `json:"intent,omitempty"`
	Author           string               `json:"author"`
	Reason           string               `json:"reason"`
	ReclaimDecision  string               `json:"reclaim_decision,omitempty"`
}

func NewDispatchCommand() *cobra.Command {
	var decision string
	run := func(action string) func(*cobra.Command, []string) error {
		return func(_ *cobra.Command, args []string) error {
			cfg, err := config.Load(false)
			if err != nil {
				return command.Exit(fail(err))
			}
			if err := remote.RequireBinding(cfg); err != nil {
				return command.Exit(fail(err))
			}
			return command.Exit(runRemoteDispatch(dispatchArguments{action: action, args: args, decision: decision}, cfg))
		}
	}
	sub := func(use string, args int) *cobra.Command {
		name, _, _ := strings.Cut(use, " ")
		return command.RequireProject(&cobra.Command{Use: use, Args: command.Args(args, args), RunE: run(name)})
	}
	subSchema := func(use string) *cobra.Command {
		name, _, _ := strings.Cut(use, " ")
		var schema bool
		c := command.RequireProject(&cobra.Command{
			Use: use,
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
				return nil
			},
			RunE: func(c *cobra.Command, args []string) error {
				if schema {
					return command.Exit(PrintSchema("dispatch " + name))
				}
				return run(name)(c, args)
			},
		}, "schema")
		c.Flags().BoolVar(&schema, "schema", false, "")
		return c
	}
	end := func(use string) *cobra.Command {
		c := sub(use+" <task-id> <dispatch-id> <dispatch-revision> <reason>", 4)
		c.Flags().StringVar(&decision, "decision", "", "")
		return c
	}
	return command.Group("dispatch",
		subSchema("prepare <intent.json>"),
		subSchema("authorize-wrap-up <request.json>"),
		sub("show <task-id> <dispatch-id>", 2),
		end("fail"),
		end("cancel"),
		sub("settle <task-id> <dispatch-id> <dispatch-revision>", 3),
	)
}
