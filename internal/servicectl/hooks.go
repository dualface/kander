package servicectl

import (
	"context"
	"errors"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
)

func ResolveLocalServer(ctx context.Context, dataDir, fallbackURL string) (api.ServerInfo, error) {
	recorded, err := RecordedURL(dataDir)
	if err != nil {
		return api.ServerInfo{}, err
	}
	if recorded != "" {
		info, err := ServerFor(ctx, recorded, dataDir)
		if err == nil {
			return info, nil
		}
		if !errors.Is(err, ErrNoServer) && !isDataMismatch(ctx, recorded, dataDir) {
			return api.ServerInfo{}, err
		}
	}
	if fallbackURL != "" && Local(fallbackURL) && fallbackURL != recorded {
		info, err := Info(ctx, fallbackURL)
		if err == nil && sameDirectory(info.DataDir, dataDir) {
			return info, nil
		}
		if err != nil && (!client.IsUnreachable(err) || TimedOut(err)) {
			return api.ServerInfo{}, err
		}
	}
	return api.ServerInfo{}, ErrNoServer
}

func isDataMismatch(ctx context.Context, target, dataDir string) bool {
	info, err := Info(ctx, target)
	return err == nil && !sameDirectory(info.DataDir, dataDir)
}

func Hooks(ctx context.Context, info api.ServerInfo) (api.ServerHookList, error) {
	token, p, err := adminPeer(info)
	if err != nil {
		return api.ServerHookList{}, err
	}
	out, err := p.ServerHooks(ctx, token)
	if errors.Is(err, client.ErrHooksUnsupported) {
		return out, errors.New(config.Text("hook.server_unsupported", info.URL))
	}
	return out, err
}

func HookDeliveries(ctx context.Context, info api.ServerInfo, opts client.ServerHookDeliveriesOptions) (api.ServerHookDeliveryPage, error) {
	token, p, err := adminPeer(info)
	if err != nil {
		return api.ServerHookDeliveryPage{}, err
	}
	out, err := p.ServerHookDeliveries(ctx, token, opts)
	if errors.Is(err, client.ErrHooksUnsupported) {
		return out, errors.New(config.Text("hook.server_unsupported", info.URL))
	}
	return out, err
}

func HookRetry(ctx context.Context, info api.ServerInfo, req api.ServerHookRetryRequest) (api.ServerHookRetryResult, error) {
	token, p, err := adminPeer(info)
	if err != nil {
		return api.ServerHookRetryResult{}, err
	}
	out, err := p.ServerHookRetry(ctx, token, req)
	if errors.Is(err, client.ErrHooksUnsupported) {
		return out, errors.New(config.Text("hook.server_unsupported", info.URL))
	}
	return out, err
}

func HookReload(ctx context.Context, info api.ServerInfo) (api.ServerHookReloadResult, error) {
	token, p, err := adminPeer(info)
	if err != nil {
		return api.ServerHookReloadResult{}, err
	}
	out, err := p.ServerHookReload(ctx, token)
	if errors.Is(err, client.ErrHooksUnsupported) {
		return out, errors.New(config.Text("hook.server_unsupported", info.URL))
	}
	return out, err
}

func adminPeer(info api.ServerInfo) (string, *client.Client, error) {
	token, err := adminToken(info.DataDir)
	if err != nil {
		return "", nil, err
	}
	p, err := peer(info.URL)
	if err != nil {
		return "", nil, err
	}
	return token, p, nil
}
