package servicectl

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/svcinstall"
)

func (c Controller) service(ctx context.Context) (svcinstall.Installed, bool, error) {
	if c.Unmanaged {
		return svcinstall.Installed{}, false, nil
	}
	svcCtx, cancel := FreshTimeoutContext(ctx, c.timeout())
	defer cancel()
	return svcinstall.ManagedFor(svcCtx, svcinstall.KindServer)
}

func (c Controller) direct() Controller {
	c.Unmanaged = true
	return c
}

func serviceTarget(svc svcinstall.Installed) (string, error) {
	listen, _ := svc.Spec.Flag("--listen")
	return ProbeURL(listen)
}

func ServiceListen(spec svcinstall.Spec) string {
	listen, _ := spec.Flag("--listen")
	return listen
}

func ServiceDataDir(spec svcinstall.Spec) string {
	dir, _ := spec.Flag("--data")
	return dir
}

func resolveServiceDataDir(spec svcinstall.Spec) (string, error) {
	return DataDir(ServiceDataDir(spec))
}

func (c Controller) startService(ctx context.Context, svc svcinstall.Installed, o StartOptions) (api.ServerInfo, error) {
	data, listen := ServiceDataDir(svc.Spec), ServiceListen(svc.Spec)
	if o.ExplicitData {
		dir, err := DataDir(o.DataDir)
		if err != nil {
			return api.ServerInfo{}, err
		}
		if !sameDirectory(dir, data) {
			return api.ServerInfo{}, errors.New(config.Text("service.server_flag_conflict", "--data", dir, data, svc.Location))
		}
	}
	if o.ExplicitListen && o.Listen != listen {
		return api.ServerInfo{}, errors.New(config.Text("service.server_flag_conflict", "--listen", o.Listen, listen, svc.Location))
	}
	dir, err := resolveServiceDataDir(svc.Spec)
	if err != nil {
		return api.ServerInfo{}, err
	}
	target, err := ProbeURL(listen)
	if err != nil {
		return api.ServerInfo{}, err
	}
	probeCtx, probeCancel := CancelOnlyContext(ctx)
	info, ok := c.probeReady(probeCtx, target)
	probeCancel()
	if ok {
		return info, nil
	}
	held, lockErr := DataLockHeld(dir)
	if lockErr != nil {
		return api.ServerInfo{}, lockErr
	}
	if held {
		if prog, found, readErr := ReadStartupProgress(dir); readErr == nil && found && !prog.IsFinal() {
			refTime, _ := prog.StartedTime()
			return c.waitForStartup(ctx, startupWaitOptions{
				dir:             dir,
				target:          target,
				logPath:         svc.Spec.LogPath,
				refTime:         refTime,
				initialProgress: &prog,
			})
		}
		probeCtx, probeCancel := CancelOnlyContext(ctx)
		info, ok := c.probeReady(probeCtx, target)
		probeCancel()
		if ok {
			return info, nil
		}
		return api.ServerInfo{}, errors.New(config.Text("remote.server_lock_held", filepath.Join(dir, DataLockName)))
	}
	refTime := c.now().UTC()
	startCtx, startCancel := FreshTimeoutContext(ctx, c.timeout())
	err = svcinstall.Start(startCtx, svcinstall.KindServer)
	startCancel()
	if err != nil {
		return api.ServerInfo{}, err
	}
	return c.waitForStartup(ctx, startupWaitOptions{
		dir:     dir,
		target:  target,
		logPath: svc.Spec.LogPath,
		refTime: refTime,
	})
}

func (c Controller) stopService(ctx context.Context, svc svcinstall.Installed) (bool, error) {
	target, err := serviceTarget(svc)
	if err != nil {
		return false, err
	}
	_, probe := Info(ctx, target)
	running := !client.IsUnreachable(probe)
	err = svcinstall.Stop(ctx, svcinstall.KindServer)
	if errors.Is(err, svcinstall.ErrProtocolStop) {
		return c.direct().Stop(ctx, target)
	}
	if err != nil {
		return running, err
	}
	return running, c.awaitGone(ctx, target)
}

func (c Controller) awaitGone(ctx context.Context, target string) error {
	p, err := peer(target)
	if err != nil {
		return err
	}
	wait, cancel := context.WithTimeout(ctx, c.timeout())
	defer cancel()
	for {
		probe, done := context.WithTimeout(wait, 300*time.Millisecond)
		_, err := p.Health(probe)
		done()
		if client.IsUnreachable(err) && wait.Err() == nil {
			return nil
		}
		select {
		case <-wait.Done():
			return errors.New(config.Text("server.stop_timeout"))
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (c Controller) restartService(ctx context.Context, svc svcinstall.Installed) (api.ServerInfo, error) {
	dir, err := resolveServiceDataDir(svc.Spec)
	if err != nil {
		return api.ServerInfo{}, err
	}
	target, err := serviceTarget(svc)
	if err != nil {
		return api.ServerInfo{}, err
	}
	refTime := c.now().UTC()
	cmdCtx, cmdCancel := FreshTimeoutContext(ctx, c.timeout())
	err = svcinstall.Restart(cmdCtx, svcinstall.KindServer)
	cmdCancel()
	if errors.Is(err, svcinstall.ErrProtocolStop) {
		stopCtx, stopCancel := FreshTimeoutContext(ctx, c.timeout())
		_, err = c.direct().Stop(stopCtx, target)
		stopCancel()
		if err != nil {
			return api.ServerInfo{}, err
		}
		refTime = c.now().UTC()
		startCtx, startCancel := FreshTimeoutContext(ctx, c.timeout())
		err = svcinstall.Start(startCtx, svcinstall.KindServer)
		startCancel()
	}
	if err != nil {
		return api.ServerInfo{}, err
	}
	return c.waitForStartup(ctx, startupWaitOptions{
		dir:     dir,
		target:  target,
		logPath: svc.Spec.LogPath,
		refTime: refTime,
	})
}
