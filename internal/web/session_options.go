package web

import (
	"context"
	"encoding/json"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/remote"
)

func (b *sessionBackend) OpenOptionsSession() (*menu.Session, error) {
	exists, err := config.Exists()
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, newStatusError(409, "config_missing", "kander is not configured yet; run kander in a terminal to finish the setup")
	}
	existing, _, _, _, err := config.LoadOptionsLayers()
	if err != nil {
		return nil, err
	}
	return menu.NewSession(existing, true)
}

func (b *sessionBackend) OptionsPolicy(ctx context.Context) (config.PolicySnapshot, error) {
	policy, _, err := b.session.FetchPolicy(ctx)
	if err != nil {
		if client.IsUnreachable(err) || api.IsCode(err, remote.CodePolicyUnsupported) {
			return remote.PolicySnapshot(b.session.CurrentPolicy()), nil
		}
		return config.PolicySnapshot{}, err
	}
	b.session.AdoptPolicy(policy)
	return remote.PolicySnapshot(policy), nil
}

func (b *sessionBackend) WriteOptionsPolicy(ctx context.Context, expected uint64, values json.RawMessage) (config.PolicySnapshot, error) {
	written, _, err := b.session.WritePolicy(ctx, api.PolicyWrite{ExpectedRevision: expected, Values: values})
	if err != nil {
		return config.PolicySnapshot{}, err
	}
	b.session.AdoptPolicy(written)
	return remote.PolicySnapshot(written), nil
}

func (b *sessionBackend) FlowConfig(_ context.Context, scope string) (*config.Config, error) {
	if scope == optionScopeGlobal {
		return config.LoadScope(true)
	}
	cfg, err := config.Load(true)
	if err != nil {
		return nil, err
	}
	config.ApplyServerPolicy(cfg, remote.PolicySnapshot(b.session.CurrentPolicy()))
	return cfg, nil
}
