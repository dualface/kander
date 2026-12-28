package servicecmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/svcinstall"
)

var (
	newMSIXManager            = NewMSIXManager
	msixStartupActivationTask = svcinstall.MSIXStartupActivationTaskID
)

func NewMSIXManager() *svcinstall.MSIXManager {
	runtimeHooks := map[svcinstall.Kind]svcinstall.MSIXRoleRuntime{
		svcinstall.KindServer: {
			Probe: probeMSIXRole,
			Stop:  stopMSIXRole,
		},
		svcinstall.KindWorker: {
			Probe: probeMSIXRole,
			Stop:  stopMSIXRole,
		},
	}
	return &svcinstall.MSIXManager{
		Runtime: runtimeHooks,
	}
}

func probeMSIXRole(ctx context.Context, s svcinstall.Spec) (svcinstall.MSIXProcessStatus, error) {
	p, running, err := findProcess(ctx, s)
	if err != nil {
		return svcinstall.MSIXProcessStatus{}, err
	}
	return svcinstall.MSIXProcessStatus{
		Running: running,
		Managed: running && p.managed,
		PID:     p.pid,
	}, nil
}

func stopMSIXRole(ctx context.Context, s svcinstall.Spec) error {
	return stopDirect(ctx, s)
}

func IsMSIXStartupActivation() bool {
	if !packaged() {
		return false
	}
	taskID, ok := msixStartupActivationTask()
	return ok && taskID == svcinstall.MSIXStartupTaskID
}

func RunMSIXStartup() int {
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	if _, err := newMSIXManager().StartupLogin(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "kander service msix-startup:", err)
		return 1
	}
	return 0
}

func newMSIXStartupCommand() *cobra.Command {
	c := &cobra.Command{
		Use:    "msix-startup",
		Hidden: true,
		Args: func(c *cobra.Command, args []string) error {
			if err := command.NoJSON(); err != nil {
				return err
			}
			return command.Args(0, 0)(c, args)
		},
		RunE: func(*cobra.Command, []string) error {
			return command.Exit(RunMSIXStartup())
		},
	}
	const description = "kander service msix-startup is a command Kander runs internally."
	c.SetHelpFunc(func(c *cobra.Command, _ []string) { fmt.Fprintln(c.OutOrStdout(), description) })
	c.SetUsageFunc(func(c *cobra.Command) error {
		_, err := fmt.Fprint(c.ErrOrStderr(), description)
		return err
	})
	return c
}

func newMSIXSuperviseCommand() *cobra.Command {
	var role string
	var seq uint64
	c := &cobra.Command{
		Use:    "msix-supervise",
		Hidden: true,
		Args: func(c *cobra.Command, args []string) error {
			if err := command.NoJSON(); err != nil {
				return err
			}
			if err := command.Args(0, 0)(c, args); err != nil {
				return err
			}
			if _, ok := svcinstall.ParseKind(role); !ok {
				return command.UsageText("kander service msix-supervise requires --role server or --role worker")
			}
			return nil
		},
		RunE: func(*cobra.Command, []string) error {
			kind, _ := svcinstall.ParseKind(role)
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			if err := newMSIXManager().SuperviseRole(ctx, kind, seq); err != nil {
				fmt.Fprintln(os.Stderr, "kander service msix-supervise:", err)
				return command.Exit(1)
			}
			return nil
		},
	}
	flags := c.Flags()
	flags.StringVar(&role, "role", "", "")
	flags.Uint64Var(&seq, "seq", 0, "")
	const description = "kander service msix-supervise is a command Kander runs internally."
	c.SetHelpFunc(func(c *cobra.Command, _ []string) { fmt.Fprintln(c.OutOrStdout(), description) })
	c.SetUsageFunc(func(c *cobra.Command) error {
		_, err := fmt.Fprint(c.ErrOrStderr(), description)
		return err
	})
	return c
}
