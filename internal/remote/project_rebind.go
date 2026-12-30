package remote

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/statemachine/clientrebind"
)

const rebindProtocolVersion = 6

type rebindOptions struct {
	target       projectTarget
	remote       string
	remoteGiven  bool
	local, yes   bool
	updateOrigin bool
	dir          string
	explicitPath bool
}

type rebindResult struct {
	ProjectID     string              `json:"project_id"`
	ProjectName   string              `json:"project_name"`
	ServerURL     string              `json:"server_url"`
	OldRemote     string              `json:"old_remote"`
	Remote        string              `json:"remote"`
	Binding       string              `json:"binding"`
	Unchanged     bool                `json:"unchanged"`
	ServerChanged *bool               `json:"server_changed,omitempty"`
	OriginChanged *bool               `json:"origin_changed,omitempty"`
	OriginSync    *originSyncResult   `json:"origin_sync,omitempty"`
	Registration  *registrationResult `json:"registration,omitempty"`
}

func newProjectRebindCommand() *cobra.Command {
	var o rebindOptions
	c := &cobra.Command{Use: "rebind [project-path]", Args: command.Args(0, 1)}
	c.RunE = func(_ *cobra.Command, args []string) error {
		o.target.serverGiven, o.target.projectGiven = c.Flags().Changed("server"), c.Flags().Changed("project")
		o.remoteGiven, o.explicitPath = c.Flags().Changed("remote"), len(args) == 1
		if o.remoteGiven && o.local {
			return command.Usage("cli.error_flags_exclusive", "--remote, --local")
		}
		if o.updateOrigin {
			if o.local {
				return command.Usage("cli.error_flags_exclusive", "--update-origin, --local")
			}
			if o.target.projectGiven {
				return command.Usage("cli.error_flags_exclusive", "--update-origin, --project")
			}
			if o.target.serverGiven {
				return command.Usage("cli.error_flags_exclusive", "--update-origin, --server")
			}
		}
		if o.remoteGiven && !safeOriginRemote(o.remote) {
			return command.Usage("remote.rebind_invalid_remote")
		}
		dir, err := projectDirectory(args)
		if err != nil {
			return fail(err)
		}
		o.dir = dir
		if o.updateOrigin {
			return runProjectRebindUpdateOrigin(o)
		}
		return runProjectRebind(o)
	}
	flags := c.Flags()
	flags.StringVar(&o.target.server, "server", "", "")
	flags.StringVar(&o.target.project, "project", "", "")
	flags.StringVar(&o.remote, "remote", "", "")
	flags.BoolVar(&o.local, "local", false, "")
	flags.BoolVar(&o.updateOrigin, "update-origin", false, "")
	flags.BoolVar(&o.yes, "yes", false, "")
	return c
}

func runProjectRebind(o rebindOptions) error {
	cfg, err := config.LoadFor(o.dir)
	if err != nil {
		return fail(err)
	}
	if err := o.target.apply(cfg); err != nil {
		return err
	}
	if err := RequireBinding(cfg); err != nil {
		return fail(err)
	}
	p, err := openProjectClient(cfg, o.dir)
	if err != nil {
		return fail(err)
	}
	defer func() { p.release() }()
	protocol := rebindProtocol{state: clientrebind.Initial(clientrebind.Params{})}
	result, err := protocol.run(p, cfg, o)
	if err != nil {
		return fail(unreachableWithSources(err, cfg, o.dir))
	}
	return result.report()
}

type rebindProtocol struct{ state clientrebind.State }

func (r *rebindProtocol) advance(event clientrebind.Event) bool {
	next, ok := clientrebind.Step(r.state, event, clientrebind.Params{})
	if ok {
		r.state = next
	}
	return ok
}

func (r *rebindProtocol) run(p *projectClient, cfg *config.Config, o rebindOptions) (rebindResult, error) {
	repository, err := ResolveRepositoryBinding(p.ctx, p.home, o.dir, true)
	if err != nil && !((o.local || o.remoteGiven) && errors.Is(err, ErrUnsafeOrigin)) {
		return rebindResult{}, err
	}
	target := repository.Origin
	switch {
	case o.remoteGiven:
		target = o.remote
	case o.local:
		target = repository.Local
		if _, ok := RegistrationRoot(o.dir); !ok {
			return rebindResult{}, errors.New(config.Text("remote.local_requires_checkout"))
		}
	case target == "":
		return rebindResult{}, errors.New(config.Text("remote.rebind_no_origin"))
	}
	info, err := configuredProject(p.ctx, p.Client, cfg)
	if api.IsCode(err, api.CodeNotFound) && cfg.Project.ID == "" {
		return rebindResult{}, &api.Error{Code: api.CodeNotFound, Message: config.Text("remote.rebind_project_missing", cfg.Project.Name)}
	}
	if err != nil {
		return rebindResult{}, err
	}
	if !r.advance(clientrebind.Inspect{Compatible: p.Protocol() >= rebindProtocolVersion, TargetReady: o.local || target != "", Bound: info.Remote != ""}) {
		return rebindResult{}, errors.New(config.Text("remote.rebind_project_unbound"))
	}
	result := rebindResult{ProjectID: info.ID, ProjectName: info.Name, ServerURL: p.serverURL, OldRemote: info.Remote}
	if r.advance(clientrebind.Unchanged{SameTarget: target != "" && target == info.Remote}) {
		result.Unchanged = true
	} else if info, target, err = r.change(p, cfg, o, info, repository, target); err != nil {
		return rebindResult{}, err
	}
	result.Remote, result.Binding = info.Remote, bindingKind(info.Remote)
	result.Registration, err = o.register(p, info, target, repository.Origin, result.Unchanged)
	return result, err
}

func (r *rebindProtocol) change(p *projectClient, cfg *config.Config, o rebindOptions, info api.Project, repository RepositoryBinding, target string) (api.Project, string, error) {
	if err := confirmProjectAction(
		p.ctx,
		ProjectChangePrompt{
			Yes:              o.yes,
			NeedsYesText:     config.Text("remote.rebind_needs_yes"),
			ConfirmText:      config.Text("remote.rebind_confirm"),
			EmitPreviewOnYes: true,
			BeforePreview: func() error {
				if o.local && target == "" {
					resolved, err := ResolveRepositoryBinding(p.ctx, p.home, o.dir, false)
					if err != nil && !errors.Is(err, ErrUnsafeOrigin) {
						return err
					}
					repository, target = resolved, resolved.Local
					if target == "" {
						return errors.New(config.Text("remote.local_requires_checkout"))
					}
				}
				if info.Policy != nil {
					config.ApplyServerPolicy(cfg, PolicySnapshot(*info.Policy))
				}
				rebindWarnings(p.ctx, o.dir, repository.Local, info.Remote, target, cfg.Git.BranchMode)
				remark("binding_change", config.Text("remote.rebind_preview", ReadableBinding(info.Remote), ReadableBinding(target)))
				return nil
			},
		},
		func(yes, interactive bool) bool {
			return r.advance(clientrebind.Prompt{Yes: yes, Interactive: interactive})
		},
		func(confirmed, notCancelled bool) bool {
			return r.advance(clientrebind.CompareSwap{Confirmed: confirmed, TargetValid: target != "" && target != info.Remote, NotCancelled: notCancelled})
		},
	); err != nil {
		return info, target, err
	}
	if err := p.identify(); err != nil {
		return info, target, err
	}
	if !o.yes {
		p.renewBudget()
	}
	bound, err := p.Project(info.ID).Rebind(p.ctx, client.NewKey(), api.ProjectBindingUpdate{ExpectedRemote: info.Remote, Remote: target})
	if !r.advance(clientrebind.Committed{Accepted: err == nil}) {
		return info, target, err
	}
	return bound, target, nil
}

func (o rebindOptions) register(p *projectClient, info api.Project, target, origin string, unchanged bool) (*registrationResult, error) {
	if !o.local && !o.explicitPath {
		return nil, nil
	}
	root, ok := RegistrationRoot(o.dir)
	if ok && !o.local && origin != target {
		return &registrationResult{Skipped: config.Text("remote.rebind_registration_skipped", o.dir)}, nil
	}
	if ok {
		wanted := ProjectRegistration{ServerURL: p.serverURL, ProjectID: info.ID, Project: info.Name, Root: root}
		if _, err := registrationConfig(wanted); err != nil {
			return &registrationResult{Skipped: err.Error()}, nil
		}
		record, err := ReadHostRecord(p.home)
		if err != nil {
			return nil, registrationFailed(info, err)
		}
		known, _ := record.Registration(p.serverURL, info.ID)
		if known.Root == root && known.Project == info.Name {
			return &registrationResult{Root: root}, nil
		}
		if unchanged {
			if err := confirmProjectAction(
				p.ctx,
				ProjectChangePrompt{
					Yes:          o.yes,
					NeedsYesText: config.Text("remote.rebind_needs_yes"),
					PreviewCode:  "host_registration_change",
					PreviewText:  config.Text("remote.rebind_registration_preview", info.Name, cmp.Or(known.Root, "-"), root),
					ConfirmText:  config.Text("remote.rebind_registration_confirm"),
				},
				permitLocalPrompt,
				confirmLocalPrompt,
			); err != nil {
				return nil, err
			}
		}
	}
	registration, err := registerCheckout(p.home, p.serverURL, info, o.dir)
	if err != nil {
		return nil, registrationFailed(info, err)
	}
	return &registration, nil
}

func registrationFailed(info api.Project, err error) error {
	return command.Coded(codeProjectLocalSyncFailed, errors.New(config.Text("remote.rebind_registration_failed", info.Name, ReadableBinding(info.Remote), err.Error())))
}

func (r rebindResult) report() error {
	serverChanged := r.ServerChanged != nil && *r.ServerChanged
	if r.OriginSync != nil && serverChanged {
		remark("binding_origin_followup", config.Text("remote.rebind_origin_followup"))
	}
	if command.JSON() {
		return emitResult(r)
	}
	if r.OriginSync != nil {
		originChanged := r.OriginChanged != nil && *r.OriginChanged
		switch {
		case !serverChanged && !originChanged:
			fmt.Fprintln(stdout, config.Text("remote.rebind_origin_all_unchanged", r.ProjectName, r.ProjectID, r.OriginSync.Directory))
			fmt.Fprintln(stdout, config.Text("remote.project_repository_binding", ReadableBinding(r.Remote)))
		default:
			if serverChanged {
				fmt.Fprintln(stdout, config.Text("remote.rebind_done", r.ProjectName, r.ProjectID))
			} else {
				fmt.Fprintln(stdout, config.Text("remote.rebind_origin_server_unchanged", r.ProjectName, r.ProjectID))
			}
			fmt.Fprintln(stdout, config.Text("remote.project_repository_binding", ReadableBinding(r.Remote)))
			if originChanged {
				fmt.Fprintln(stdout, config.Text("remote.rebind_origin_local_updated", r.OriginSync.Directory, r.OriginSync.OldOrigin, r.OriginSync.Origin))
			} else {
				fmt.Fprintln(stdout, config.Text("remote.rebind_origin_local_unchanged", r.OriginSync.Directory, r.OriginSync.Origin))
			}
		}
		if r.Registration != nil {
			r.Registration.report()
		}
		return nil
	}
	id := "remote.rebind_done"
	if r.Unchanged {
		id = "remote.rebind_unchanged"
	}
	fmt.Fprintln(stdout, config.Text(id, r.ProjectName, r.ProjectID))
	fmt.Fprintln(stdout, config.Text("remote.project_repository_binding", ReadableBinding(r.Remote)))
	if r.Registration != nil {
		r.Registration.report()
	}
	return nil
}

func refusedChange(ctx context.Context, confirmed bool) error {
	if cancelled(ctx) || (confirmed && ctx.Err() != nil) {
		return ctx.Err()
	}
	return errors.New(config.Text("project.cancelled"))
}

func ReadableBinding(remote string) string {
	if id, digest, local := api.ParseLocalRemote(remote); local {
		return config.Text("remote.rebind_local", id, digest[:12])
	}
	if remote == "" {
		return config.Text("remote.rebind_unbound")
	}
	return remote
}

func isConfirmYes(line string) bool {
	answer := strings.TrimSpace(line)
	return answer == "y" || answer == "Y"
}

type readDeadlineSetter interface {
	SetReadDeadline(time.Time) error
}

func confirmAnswer(ctx context.Context, reader io.Reader) bool {
	waitCtx, stopWait := servicectl.CancelOnlyContext(ctx)
	defer stopWait()
	if waitCtx.Err() != nil {
		return false
	}
	if f, ok := reader.(*os.File); ok {
		if confirmed, handled := readConfirmLineFile(waitCtx, f); handled {
			return confirmed
		}
	}
	if dr, ok := reader.(readDeadlineSetter); ok {
		if err := dr.SetReadDeadline(time.Time{}); err == nil {
			return readConfirmLineDeadline(waitCtx, reader, dr)
		}
	}
	return readConfirmLineBlocking(waitCtx, reader)
}

func readConfirmLineDeadline(waitCtx context.Context, reader io.Reader, dr readDeadlineSetter) bool {
	done := make(chan struct{})
	cancelDone := make(chan struct{})
	stopCancel := context.AfterFunc(waitCtx, func() {
		defer close(cancelDone)
		for {
			_ = dr.SetReadDeadline(time.Now())
			select {
			case <-done:
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	})
	defer func() {
		close(done)
		if !stopCancel() {
			<-cancelDone
		}
		_ = dr.SetReadDeadline(time.Time{})
	}()

	var line strings.Builder
	var b [1]byte
	for line.Len() < 1024 {
		if waitCtx.Err() != nil {
			return false
		}
		n, err := reader.Read(b[:])
		if waitCtx.Err() != nil || err != nil || n != 1 {
			return false
		}
		if b[0] == '\n' {
			return isConfirmYes(line.String())
		}
		line.WriteByte(b[0])
	}
	return false
}

func readConfirmLineBlocking(waitCtx context.Context, reader io.Reader) bool {
	resultCh := make(chan bool, 1)
	go func() {
		var line strings.Builder
		var b [1]byte
		for line.Len() < 1024 {
			if waitCtx.Err() != nil {
				resultCh <- false
				return
			}
			n, err := reader.Read(b[:])
			if waitCtx.Err() != nil || err != nil || n != 1 {
				resultCh <- false
				return
			}
			if b[0] == '\n' {
				resultCh <- isConfirmYes(line.String())
				return
			}
			line.WriteByte(b[0])
		}
		resultCh <- false
	}()
	select {
	case ok := <-resultCh:
		return ok
	case <-waitCtx.Done():
		return false
	}
}

func rebindWarnings(ctx context.Context, dir, checkoutLocal, old, next, mode string) {
	if (api.IsLocalRemote(old) && api.IsLocalRemote(next)) || old == "" {
		return
	}
	branches := []string{"main"}
	if mode == "main-develop" {
		branches = []string{"develop", "main"}
	}
	for _, branch := range branches {
		oldTip, oldErr := rebindTip(ctx, dir, checkoutLocal, old, branch)
		newTip, newErr := rebindTip(ctx, dir, checkoutLocal, next, branch)
		if oldErr != nil || newErr != nil {
			remark("binding_sync_unchecked", config.Text("remote.rebind_unchecked", branch))
			continue
		}
		for _, tip := range []string{oldTip, newTip} {
			if _, err := gitCommand(ctx, dir, "cat-file", "-e", tip+"^{commit}"); err != nil {
				remark("binding_sync_unchecked", config.Text("remote.rebind_unchecked", branch))
				oldTip = ""
				break
			}
		}
		if oldTip == "" {
			continue
		}
		for _, direction := range []struct{ from, to, label string }{
			{oldTip, newTip, "target"}, {newTip, oldTip, "current"},
		} {
			if _, err := gitCommand(ctx, dir, "merge-base", "--is-ancestor", direction.from, direction.to); err != nil {
				remark("binding_sync_missing", config.Text("remote.rebind_missing_"+direction.label, branch))
			}
		}
	}
}

func rebindTip(ctx context.Context, dir, checkoutLocal, remote, branch string) (string, error) {
	ref := "refs/heads/" + branch
	if api.IsLocalRemote(remote) {

		if remote != checkoutLocal {
			return "", errors.New(config.Text("remote.rebind_ref_unavailable"))
		}
		return gitCommand(ctx, dir, "rev-parse", "--verify", ref+"^{commit}")
	}
	return (originTransport{expected: remote, git: gitCommand}).ReadRef(ctx, dir, ref)
}
