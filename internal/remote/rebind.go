package remote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/clientrebind"
)

type rebindProtocol struct{ state clientrebind.State }

func (r *rebindProtocol) advance(event clientrebind.Event) bool {
	next, ok := clientrebind.Step(r.state, event, clientrebind.Params{})
	if ok {
		r.state = next
	}
	return ok
}

func (r *rebindProtocol) rebindCheckout(ctx context.Context, cfg *config.Config, dir string, local, yes bool) error {
	if err := RequireBinding(cfg); err != nil {
		return err
	}
	home, err := Home()
	if err != nil {
		return err
	}
	id, err := existingClientID(home)
	if err != nil {
		return err
	}
	if id == "" {
		id = client.NewKey()
	}
	c, err := client.New(config.ServerURL(cfg), id)
	if err != nil {
		return err
	}
	// Rebinding must never register first: registration would reject the target
	// repository or automatically bind an unbound project before confirmation.
	v, err := c.CheckCompatible(ctx)
	if v.Protocol > 0 && v.Protocol < 6 {
		return errors.New(config.Text("remote.rebind_server_old"))
	}
	if err != nil {
		return unreachableWithSources(err, cfg, dir)
	}
	repository, err := ResolveRepositoryBinding(ctx, home, dir, true)
	if err != nil && !(local && errors.Is(err, ErrUnsafeOrigin)) {
		return err
	}
	target := repository.Origin
	if local {
		target = repository.Local
		if _, ok := RegistrationRoot(dir); !ok {
			return errors.New(config.Text("remote.local_requires_checkout"))
		}
	} else if target == "" {
		return errors.New(config.Text("remote.rebind_no_origin"))
	}
	info, err := c.ProjectByName(ctx, cfg.Project.Name)
	if api.IsCode(err, api.CodeNotFound) {
		return errors.New(config.Text("remote.rebind_project_missing", cfg.Project.Name))
	}
	if err != nil {
		return err
	}
	if !r.advance(clientrebind.Inspect{Compatible: v.Protocol >= 6, Repository: local || target != "", Bound: info.Remote != ""}) {
		return errors.New(config.Text("remote.rebind_project_unbound"))
	}
	if r.advance(clientrebind.Unchanged{SameTarget: target != "" && target == info.Remote}) {
		return nil
	}
	if !r.advance(clientrebind.Prompt{Yes: yes, Interactive: !yes && policyInteractive()}) {
		return command.Interactive(config.Text("remote.rebind_needs_yes"))
	}
	// Create a local identity only after the interactive gate. An origin target
	// can be inspected without writing anything in a new client home.
	if local && target == "" {
		repository, err = ResolveRepositoryBinding(ctx, home, dir, false)
		if err != nil && !errors.Is(err, ErrUnsafeOrigin) {
			return err
		}
		target = repository.Local
		if target == "" {
			return errors.New(config.Text("remote.local_requires_checkout"))
		}
	}
	id, err = ClientID(home)
	if err != nil {
		return err
	}
	c, err = client.New(config.ServerURL(cfg), id)
	if err != nil {
		return err
	}
	// Use the policy from this lookup, never a stale local branch-mode value.
	if info.Policy != nil {
		config.ApplyServerPolicy(cfg, PolicySnapshot(*info.Policy))
	}
	rebindWarnings(ctx, dir, repository.Local, info.Remote, target, cfg.Git.BranchMode)
	remark("binding_change", config.Text("remote.rebind_preview", readableBinding(info.Remote), readableBinding(target)))
	if !yes {
		fmt.Fprint(stderr, config.Text("remote.rebind_confirm"))
	}
	confirmed := yes || confirmRebind(policyPromptIn)
	if !r.advance(clientrebind.CompareSwap{Confirmed: confirmed, TargetValid: target != "" && target != info.Remote, NotCancelled: !errors.Is(ctx.Err(), context.Canceled)}) {
		if ctx.Err() != nil && confirmed {
			return ctx.Err()
		}
		return command.Exit(1)
	}
	if !yes {
		// A human question gets a fresh bounded request budget, while explicit
		// cancellation still prevents the write.
		fresh, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		ctx = fresh
	}
	_, err = c.Project(info.ID).Rebind(ctx, client.NewKey(), api.ProjectBindingUpdate{ExpectedRemote: info.Remote, Remote: target})
	if !r.advance(clientrebind.Committed{Accepted: err == nil}) {
		if err != nil {
			return err
		}
		return command.Exit(1)
	}
	return nil
}

func readableBinding(remote string) string {
	if id, digest, local := api.ParseLocalRemote(remote); local {
		return config.Text("remote.rebind_local", id, digest[:12])
	}
	if remote == "" {
		return config.Text("remote.rebind_unbound")
	}
	return remote
}

// Read one line without buffering the policy confirmation that follows it.
func confirmRebind(reader io.Reader) bool {
	var line strings.Builder
	var b [1]byte
	for line.Len() < 1024 {
		if _, err := io.ReadFull(reader, b[:]); err != nil {
			return false
		}
		if b[0] == '\n' {
			answer := strings.TrimSpace(line.String())
			return answer == "y" || answer == "Y"
		}
		line.WriteByte(b[0])
	}
	return false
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
		// A local identity names its client and common directory, not whichever
		// checkout happens to be running this comparison.
		if remote != checkoutLocal {
			return "", errors.New(config.Text("remote.rebind_ref_unavailable"))
		}
		return gitCommand(ctx, dir, "rev-parse", "--verify", ref+"^{commit}")
	}
	return (originTransport{expected: remote, git: gitCommand}).ReadRef(ctx, dir, ref)
}
