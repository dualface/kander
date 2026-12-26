package launch

import (
	"context"
	"maps"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
)

const (
	originSpaceCaptureTimeout = 3 * time.Second
	originReadyCheckTimeout   = 5 * time.Second
)

type launchPrepareOptions struct {
	AllowBackground bool
	OriginHome      string
	OriginAuthID    string
}

func captureOriginTerminalContext(ctx context.Context, s *remote.Session, a api.StartAuthorization) {
	if s == nil || a.ID == "" || a.Launcher != "" || a.TargetClientID != s.Client.ClientID() {
		return
	}
	backend, ok := terminal.ResolveAuto(runtimeWindows(), process.Getenv)
	if !ok {
		return
	}
	env := map[string]string{}
	for _, key := range terminal.OriginEnvKeys(backend.Name()) {
		if value := process.Getenv(key); value != "" {
			env[key] = value
		}
	}
	spaceCtx, cancel := context.WithTimeout(ctx, originSpaceCaptureTimeout)
	space := terminal.SnapshotOriginSpace(spaceCtx, backend, lookPath, process.Getenv)
	cancel()
	if err := remote.SaveAuthTerminalContext(s.Home, remote.AuthTerminalContext{
		AuthID:   a.ID,
		Launcher: backend.Name(),
		Env:      env,
		Space:    space,
	}); err != nil {
		command.Notify("launch_warning", "origin terminal context was not saved: "+err.Error())
	}
}

func tryPrepareOriginAffinity(opts launchPrepareOptions, project, cmd string) (LaunchPlan, bool) {
	if opts.OriginHome == "" || opts.OriginAuthID == "" {
		return LaunchPlan{}, false
	}
	origin, ok := remote.LoadAuthTerminalContext(opts.OriginHome, opts.OriginAuthID)
	if !ok {
		return LaunchPlan{}, false
	}
	rawBackend, ok := terminal.Lookup(origin.Launcher)
	if !ok {
		return LaunchPlan{}, false
	}
	declarative, ok := rawBackend.(*terminal.DeclarativeBackend)
	if !ok || !terminal.SupportsPlatform(declarative, runtimeWindows()) || !declarative.Capabilities().Container {
		return LaunchPlan{}, false
	}
	filteredEnv, ok := terminal.FilterOriginEnv(origin.Launcher, origin.Env)
	if !ok {
		return LaunchPlan{}, false
	}
	if plan, ok := prepareOriginBackend(declarative, filteredEnv, origin.Space, project, cmd); ok {
		return plan, true
	}
	if family, ok := terminal.ResolveSameFamilyBackground(origin.Launcher, runtimeWindows(), process.Getenv, lookPath); ok {
		if plan, err := prepareResolvedLaunch(family.Name(), project, cmd); err == nil {
			return plan, true
		}
	}
	return LaunchPlan{}, false
}

func prepareOriginBackend(declarative *terminal.DeclarativeBackend, filteredEnv map[string]string, space, project, cmd string) (LaunchPlan, bool) {
	originBackend, ok := declarative.WithOriginEnv(filteredEnv)
	if !ok {
		return LaunchPlan{}, false
	}
	plan := LaunchPlan{
		Launcher:      declarative.Name(),
		originBackend: originBackend,
		originEnv:     maps.Clone(filteredEnv),
	}
	if err := refuseTerminalLauncher(plan); err != nil {
		return LaunchPlan{}, false
	}
	originGetenv := terminal.OverlayGetenv(process.Getenv, filteredEnv)
	target, err := originBackend.PrepareWithRunner(terminal.PrepareRequest{
		Project:  project,
		Command:  cmd,
		Windows:  runtimeWindows(),
		LookPath: lookPath,
		Getenv:   originGetenv,
		TTY:      func() bool { return stdinIsTTY() && stdoutIsTTY() && stderrIsTTY() },
	}, terminal.SpawnRunnerWithEnv(filteredEnv))
	if err != nil {
		return LaunchPlan{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), originReadyCheckTimeout)
	ready := originBackend.OriginReady(ctx, target, runtimeWindows(), originGetenv, filteredEnv)
	cancel()
	if !ready {
		return LaunchPlan{}, false
	}
	if terminal.ValidOriginSpace(space) {
		target.FallbackSpace = space
	}
	target.OriginFallback = true
	plan.Target = target
	return plan, true
}

func reprepareLaunch(existing LaunchPlan, project, cmd string) (LaunchPlan, error) {
	if existing.originBackend == nil && len(existing.originEnv) == 0 && existing.Target.FallbackSpace == "" && !existing.Target.OriginFallback {
		return prepareLaunch(existing.Launcher, project, cmd)
	}
	declarative, ok := existing.originBackend.(*terminal.DeclarativeBackend)
	if !ok {
		return prepareLaunch(existing.Launcher, project, cmd)
	}
	originGetenv := terminal.OverlayGetenv(process.Getenv, existing.originEnv)
	target, err := declarative.PrepareWithRunner(terminal.PrepareRequest{
		Project:  project,
		Command:  cmd,
		Windows:  runtimeWindows(),
		LookPath: lookPath,
		Getenv:   originGetenv,
		TTY:      func() bool { return stdinIsTTY() && stdoutIsTTY() && stderrIsTTY() },
	}, terminal.SpawnRunnerWithEnv(existing.originEnv))
	if err != nil {
		return LaunchPlan{}, err
	}
	target.FallbackSpace = existing.Target.FallbackSpace
	target.OriginFallback = existing.Target.OriginFallback
	return LaunchPlan{
		Launcher:      existing.Launcher,
		Target:        target,
		originBackend: existing.originBackend,
		originEnv:     maps.Clone(existing.originEnv),
	}, nil
}
