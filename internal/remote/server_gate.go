package remote

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/term"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/version"
)

var serverPromptInput io.Reader = os.Stdin

var serverTerminal = func() bool { return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stderr.Fd())) }

var startLocalServer = func(ctx context.Context, o servicectl.StartOptions) (api.ServerInfo, error) {
	ctl, finish := newServerController()
	defer finish()
	return ctl.Start(ctx, o)
}

var restartLocalServer = func(ctx context.Context, target string) (api.ServerInfo, error) {
	ctl, finish := newServerController()
	defer finish()
	return ctl.Restart(ctx, target)
}

var waitLocalServer = func(ctx context.Context, dir, target string, prog servicectl.StartupProgress) (api.ServerInfo, error) {
	ctl, finish := newServerController()
	defer finish()
	refTime, _ := prog.StartedTime()
	return ctl.WaitForStartup(ctx, dir, target, filepath.Join(dir, "server.log"), refTime, &prog)
}

func newServerController() (servicectl.Controller, func()) {
	if command.JSON() {
		return servicectl.Controller{}, func() {}
	}
	tty := false
	if f, ok := stderr.(*os.File); ok {
		tty = term.IsTerminal(int(f.Fd()))
	}
	display := servicectl.NewStartupDisplay(stderr, tty)
	return servicectl.Controller{Progress: display.Update}, display.Finish
}

var serverVersionChecks sync.Map

var serverQuestionsSuspended atomic.Bool

func SuspendServerQuestions() func() {
	previous := serverQuestionsSuspended.Swap(true)
	return func() { serverQuestionsSuspended.Store(previous) }
}

func interactiveSession(isTerminal func() bool) bool {
	_, execution := os.LookupEnv(EnvExecutionID)
	_, coordinator := os.LookupEnv(EnvCoordinatorExecutionID)
	return !command.JSON() && !execution && !coordinator && isTerminal()
}

func serverInteractive() bool {
	return !serverQuestionsSuspended.Load() && !command.StdinConsumed() && interactiveSession(serverTerminal)
}

func confirmServer(message string) bool {
	fmt.Fprint(stderr, message)
	line, err := bufio.NewReader(serverPromptInput).ReadString('\n')
	if err != nil {
		return false
	}
	switch strings.TrimSpace(line) {
	case "", "y", "Y":
		return true
	}
	return false
}

func prepareServer(ctx context.Context, c *client.Client, cfg *config.Config) (bool, error) {
	target := config.ServerURL(cfg)
	v, err := c.CheckCompatible(ctx)
	if !servicectl.Local(target) {
		return false, err
	}
	prompted := false

	if client.IsUnreachable(err) && ctx.Err() == nil {
		dir, pathErr := servicectl.DataDir("")
		if pathErr != nil {
			return false, pathErr
		}
		unavailable := command.Coded(CodeUnreachable, errors.New(config.Text("remote.server_not_running", target, dir)))
		projectDir := filepath.Join(dir, "projects", api.ProjectDirName(cfg.Project.Name))
		storePath := filepath.Join(projectDir, board.ProjectStoreFilename)
		legacyBoard := filepath.Join(projectDir, "board")

		selfStart, awaited := false, false
		hasStore, storeErr := fs.RegularFileExists(dir, storePath)
		hasLegacy, legacyErr := fs.DirectoryExists(dir, legacyBoard)
		if (storeErr == nil && hasStore) || (legacyErr == nil && hasLegacy) {
			selfStart = true
			if !serverStartAllowed() {
				return false, unavailable
			}
			held, lockErr := dataLockHeld(dir)
			if lockErr != nil {
				return false, dataLockUnavailable(unavailable, dir, lockErr)
			}
			if held {
				if prog, found, readErr := servicectl.ReadStartupProgress(dir); readErr == nil && found && !prog.IsFinal() {
					prompted = true
					waitCtx, cancel := startContext(ctx, true)
					defer cancel()
					if _, err := waitLocalServer(waitCtx, dir, target, prog); err != nil {
						if errors.Is(waitCtx.Err(), context.Canceled) {
							return true, waitCtx.Err()
						}
						return true, err
					}
					checkCtx, checkCancel := servicectl.FreshTimeoutContext(ctx, 30*time.Second)
					v, err = c.CheckCompatible(checkCtx)
					checkCancel()
					awaited = true
				} else {
					var reachable bool
					if v, reachable, err = awaitServer(ctx, c); !reachable {
						return false, dataLockUnavailable(unavailable, dir, nil)
					}
					awaited = true
				}
			}
		} else {
			if !serverInteractive() || !serverStartAllowed() {
				return false, unavailable
			}
			if !confirmServer(config.Text("remote.server_start_prompt", target, dir, storePath, filepath.Join(dir, "server.log"))) {
				return true, unavailable
			}
		}
		if !awaited {
			prompted = true
			fresh, cancel := startContext(ctx, selfStart)
			defer cancel()
			if _, err := startLocalServer(fresh, servicectl.StartOptions{DataDir: dir, Listen: servicectl.ListenAddress(target), TTL: api.DefaultTTL, Renew: api.DefaultRenewInterval}); err != nil {
				if selfStart && errors.Is(fresh.Err(), context.Canceled) {
					return true, fresh.Err()
				}
				return true, err
			}
			if selfStart {
				remark("server_self_started", config.Text("remote.server_self_started", target, dir, filepath.Join(dir, "server.log")))
			}
			checkCtx, checkCancel := servicectl.FreshTimeoutContext(fresh, 30*time.Second)
			v, err = c.CheckCompatible(checkCtx)
			checkCancel()
		}
	}
	incompatible := api.IsCode(err, api.CodeProtocolIncompatible)
	if err != nil && !incompatible {
		return prompted, err
	}
	if v.ServerVersion == version.String() && !incompatible {
		return prompted, nil
	}

	_, checked := serverVersionChecks.LoadOrStore(target, struct{}{})
	if checked || !serverInteractive() {
		if incompatible {
			return prompted, errors.New(config.Text("remote.server_restart_required", v.ServerVersion, version.String()))
		}
		if !checked {
			remark("server_version_warning", config.Text("remote.server_version_warning", v.ServerVersion, version.String()))
		}
		return prompted, nil
	}
	prompted = true
	if !confirmServer(config.Text("remote.server_restart_prompt", v.ServerVersion, version.String())) {
		return true, err
	}
	restartCtx, restartCancel := servicectl.CancelOnlyContext(ctx)
	defer restartCancel()
	if _, err := restartLocalServer(restartCtx, target); err != nil {
		return true, err
	}
	checkCtx, checkCancel := servicectl.FreshTimeoutContext(ctx, 30*time.Second)
	_, err = c.CheckCompatible(checkCtx)
	checkCancel()
	return true, err
}

var (
	serverStarterInjected atomic.Bool
	workerStarterInjected atomic.Bool
)

func serverStartAllowed() bool { return !testing.Testing() || serverStarterInjected.Load() }

func workerStartAllowed() bool { return !testing.Testing() || workerStarterInjected.Load() }

func dataLockHeld(dir string) (bool, error) {
	return servicectl.DataLockHeld(dir)
}

func lockHeld(root, path string) (bool, error) {
	return servicectl.LockHeld(root, path)
}

func startContext(ctx context.Context, followCancel bool) (context.Context, context.CancelFunc) {
	if !followCancel {
		return context.WithCancel(context.Background())
	}
	return servicectl.CancelOnlyContext(ctx)
}

const lockGrace = 750 * time.Millisecond

func awaitServer(ctx context.Context, c *client.Client) (v api.VersionInfo, reachable bool, err error) {

	probe := *c
	probe.Retries = 0
	ctx, cancel := context.WithTimeout(ctx, lockGrace)
	defer cancel()
	for {
		v, err = probe.CheckCompatible(ctx)
		if ctx.Err() != nil {
			return v, false, nil
		}
		if !client.IsUnreachable(err) {
			return v, true, err
		}
		select {
		case <-ctx.Done():
			return v, false, nil
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func dataLockUnavailable(unavailable error, dir string, probeErr error) error {
	lock := filepath.Join(dir, servicectl.DataLockName)
	if probeErr != nil {
		return command.Coded(CodeUnreachable, errors.New(unavailable.Error()+": "+probeErr.Error()))
	}
	return command.Coded(CodeUnreachable, errors.New(unavailable.Error()+"\n"+config.Text("remote.server_lock_held", lock)))
}

var startCredentialWorker = func(home, executable string) (*WorkerProcess, error) { return StartWorker(home, executable) }

func renewableCredential(home string) (bool, error) {
	credentials, err := Credentials(home)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(credentials, func(c Credential) bool { return !c.Lost }), nil
}

func ensureCredentialWorker(home string) error {
	if !workerStartAllowed() {
		return nil
	}
	renewable, err := renewableCredential(home)
	if err != nil || !renewable {
		return nil
	}
	held, err := lockHeld(home, filepath.Join(home, WorkerLockName))
	if err != nil || held {
		return err
	}
	return startWorkerFor(home, func(home, executable string) error {
		_, err := startCredentialWorker(home, executable)
		return err
	})
}

func UseServerStarterForTest(start func(context.Context, servicectl.StartOptions) (api.ServerInfo, error)) (restore func()) {
	previous := startLocalServer
	startLocalServer = start
	serverStarterInjected.Store(true)
	return func() {
		startLocalServer = previous
		serverStarterInjected.Store(false)
	}
}
