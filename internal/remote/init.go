package remote

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/clientrebind"
)

// NewInitCommand builds kander init, which binds a checkout to a service project. It never
// creates a local board.
func NewInitCommand() *cobra.Command {
	var url, name string
	var local, rebind, yes bool
	c := &cobra.Command{
		Use:  "init [project-path]",
		Args: command.Args(0, 1),
	}
	c.RunE = func(_ *cobra.Command, args []string) error {
		if c.Flags().Changed("yes") && !rebind {
			return command.Usage("remote.rebind_yes_requires_rebind")
		}
		return runInit(args, url, c.Flags().Changed("server"), name, c.Flags().Changed("project"), local, rebind, yes)
	}
	c.Flags().StringVar(&url, "server", "", "")
	c.Flags().StringVar(&name, "project", "", "")
	c.Flags().BoolVar(&local, "local", false, "")
	c.Flags().BoolVar(&rebind, "rebind", false, "")
	c.Flags().BoolVar(&yes, "yes", false, "")
	return c
}

func runInit(args []string, url string, urlGiven bool, name string, nameGiven bool, local, rebind, yes bool) error {
	dir, err := os.Getwd()
	if err != nil {
		return fail(err)
	}
	if len(args) == 1 {
		dir, err = filepath.Abs(args[0])
		if err != nil {
			return fail(err)
		}
	}
	location, err := config.ResolveOverlayLocation(dir)
	if err != nil {
		return fail(err)
	}
	baseline, err := config.ReadOverlayFile(location.Path)
	if err != nil {
		return fail(err)
	}
	overlay := config.CloneOverlay(baseline)
	if urlGiven {
		config.OverlaySet(overlay, url, "server", "url")
	}
	if nameGiven {
		config.OverlaySet(overlay, name, "project", "name")
	}
	raw, err := config.LoadScopeDocument(false)
	if err != nil {
		return fail(err)
	}
	cfg, err := config.MergeOverlayOnRaw(raw, overlay)
	if err != nil {
		return fail(err)
	}
	ctx, cancel := commandContext()
	defer cancel()
	protocol := rebindProtocol{state: clientrebind.Initial(clientrebind.Params{})}
	if rebind {
		if err := protocol.rebindCheckout(ctx, cfg, dir, local, yes); err != nil {
			return fail(err)
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			return fail(ctx.Err())
		}
		var finish context.CancelFunc
		ctx, finish = commandContext()
		defer finish()
	}
	if !protocol.advance(clientrebind.Register{Requested: rebind}) {
		return fail(errors.New(config.Text("remote.rebind_project_unbound")))
	}
	session, err := OpenWith(ctx, cfg, dir, OpenOptions{QuietPolicy: true, LocalBinding: local})
	if err != nil {
		return fail(err)
	}
	if session.localBindingDeferred {
		remark("local_binding_deferred", config.Text("remote.local_binding_deferred"))
	}
	// Registration is idempotent by project identity. A concurrent configuration
	// edit must not be overwritten even when registration has already succeeded.
	if urlGiven || nameGiven {
		if _, err := config.SaveOverlayIfUnchanged(location.Path, overlay, baseline); err != nil {
			return fail(err)
		}
	}
	registration, err := registerCheckout(session, dir)
	if err != nil {
		return fail(err)
	}
	if command.JSON() {
		rules := writeProjectReferences(dir, cfg)
		rules.report(bindingKind(session.Info.Remote) != "origin")
		initPolicyStep(ctx, session, cfg)
		return command.Exit(command.Result(bindResult{Binding: bindingKind(session.Info.Remote), ProjectName: session.Info.Name, ProjectID: session.Info.ID, ServerURL: session.ServerURL, BoardPath: session.Info.BoardPath, RulesFiles: rules.Written, Registration: &registration}))
	}
	fmt.Fprintln(stdout, config.Text("remote.project_bound", session.Info.Name, session.Info.ID, session.ServerURL))
	fmt.Fprintln(stdout, config.Text("remote.project_repository_binding", readableBinding(session.Info.Remote)))
	if session.Info.BoardPath != "" {
		fmt.Fprintln(stdout, config.Text("remote.project_board_path", session.Info.BoardPath))
	}
	registration.report()
	writeProjectReferences(dir, cfg).report(bindingKind(session.Info.Remote) != "origin")
	initPolicyStep(ctx, session, cfg)
	return nil
}

// registerCheckout records the main worktree of the checkout at dir as the
// directory of the bound project in host.json, replacing a registration of
// another directory. A directory outside a Git checkout is not registered.
func registerCheckout(session *Session, dir string) (registrationResult, error) {
	root, ok := RegistrationRoot(dir)
	if !ok {
		return registrationResult{Skipped: config.Text("host.registration_not_git", dir)}, nil
	}
	previous, err := RegisterProject(session.Home, session.ServerURL, session.Info.Name, root, time.Now())
	if err != nil {
		return registrationResult{}, err
	}
	return registrationResult{Root: root, Replaced: previous}, nil
}

// report prints the registration of kander init.
func (r registrationResult) report() {
	switch {
	case r.Skipped != "":
		remark("host_registration_skipped", r.Skipped)
	case r.Replaced != "":
		fmt.Fprintln(stdout, config.Text("host.registration_replaced", r.Root, r.Replaced))
	default:
		fmt.Fprintln(stdout, config.Text("host.registration_written", r.Root))
	}
}

// initPolicyStep offers the policy initialization of kander policy init when
// the bound project has no policy: a person at a terminal sees the values and
// confirms; any other caller gets the project_policy_unset remark and nothing
// is written. A failed initialization is a remark: the binding stands.
func initPolicyStep(ctx context.Context, session *Session, cfg *config.Config) {
	policy := session.Info.Policy
	if policy != nil && policy.Revision > 0 {
		return
	}
	if policy == nil || !policyInteractive() {
		remark(config.NoticePolicyUnset, config.Text("policy.unset"))
		return
	}
	written, err := initializePolicy(ctx, session, config.LocalPolicyValues(cfg), true)
	switch {
	case err != nil:
		remark("project_policy_init_failed", config.Text("policy.init_failed", err.Error()))
	case written != nil:
		fmt.Fprintln(stdout, config.Text("policy.written", written.Revision, written.Epoch))
	}
}
