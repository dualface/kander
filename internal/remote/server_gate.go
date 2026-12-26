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
	if command.JSON() || serverQuestionsSuspended.Load() {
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
	return prepareServerWith(ctx, c, cfg, OpenOptions{})
}

func prepareServerWith(ctx context.Context, c *client.Client, cfg *config.Config, options OpenOptions) (bool, error) {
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
		storePath := filepath.Join(dir, "projects")

		selfStart, awaited := false, false
		hasBoard := false
		if project, found, registryErr := servicectl.FindRegisteredProject(dir, cfg.Project.ID, cfg.Project.Name); registryErr == nil && found {
			projectDir := filepath.Join(storePath, project.Dir)
			storePath = filepath.Join(projectDir, board.ProjectStoreFilename)
			hasStore, storeErr := fs.RegularFileExists(dir, storePath)
			hasLegacy, legacyErr := fs.DirectoryExists(dir, filepath.Join(projectDir, "board"))
			hasBoard = storeErr == nil && hasStore || legacyErr == nil && hasLegacy
		}
		if hasBoard {
			selfStart = true
			if !serverStartAllowed() {
				return false, unavailable
			}
			held, lockErr := dataLockHeld(dir)
			if lockErr != nil {
				return false, dataLockUnavailable(unavailable, dir, lockErr)
			}
			if held {
				probe := *c
				probe.Retries = 0
				var probeV api.VersionInfo
				var probeErr error
				res, graceErr := servicectl.WaitHeldLockGrace(ctx, servicectl.LockHeldGraceOptions{
					Dir:          dir,
					Grace:        lockHeldGrace,
					PollInterval: lockHeldPollInterval,
					ProbeReady: func(probeCtx context.Context) bool {
						callCtx, cancel := context.WithTimeout(probeCtx, 2*time.Second)
						defer cancel()
						pv, perr := probe.CheckCompatible(callCtx)
						if probeCtx.Err() != nil {
							return false
						}
						if !client.IsUnreachable(perr) {
							probeV, probeErr = pv, perr
							return true
						}
						return false
					},
				})
				if graceErr != nil {
					if errors.Is(graceErr, context.Canceled) {
						return false, graceErr
					}
					return false, dataLockUnavailable(unavailable, dir, graceErr)
				}
				switch res.Outcome {
				case servicectl.LockHeldReady:
					prompted = true
					v, err = probeV, probeErr
					awaited = true
				case servicectl.LockHeldProgress:
					prompted = true
					waitCtx, cancel := startContext(ctx, true)
					defer cancel()
					if _, err := waitLocalServer(waitCtx, dir, target, res.Progress); err != nil {
						if errors.Is(waitCtx.Err(), context.Canceled) {
							return true, waitCtx.Err()
						}
						return true, err
					}
					if options.StopAfterStartDeadline {
						if ctx.Err() != nil {
							return true, ctx.Err()
						}
						v, err = c.CheckCompatible(ctx)
					} else {
						checkCtx, checkCancel := servicectl.FreshTimeoutContext(ctx, 30*time.Second)
						v, err = c.CheckCompatible(checkCtx)
						checkCancel()
					}
					awaited = true
				case servicectl.LockHeldReleased:
				default:
					return false, dataLockUnavailable(unavailable, dir, nil)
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
			if options.StopAfterStartDeadline && ctx.Err() != nil {
				return true, ctx.Err()
			}
			if selfStart {
				emitRemark(options.OnRemark, "server_self_started", config.Text("remote.server_self_started", target, dir, filepath.Join(dir, "server.log")))
			}
			if options.StopAfterStartDeadline {
				v, err = c.CheckCompatible(ctx)
			} else {
				checkCtx, checkCancel := servicectl.FreshTimeoutContext(fresh, 30*time.Second)
				v, err = c.CheckCompatible(checkCtx)
				checkCancel()
			}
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
			return prompted, &api.Error{Code: api.CodeProtocolIncompatible, Message: config.Text("remote.server_restart_required", v.ServerVersion, version.String())}
		}
		if !checked {
			emitRemark(options.OnRemark, "server_version_warning", config.Text("remote.server_version_warning", v.ServerVersion, version.String()))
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
	if options.StopAfterStartDeadline {
		if ctx.Err() != nil {
			return true, ctx.Err()
		}
		_, err = c.CheckCompatible(ctx)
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

var (
	lockHeldGrace        = servicectl.DefaultLockHeldGrace
	lockHeldPollInterval = servicectl.DefaultReadyPollInterval
)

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

func UseWorkerStarterForTest(start func(home, executable string) (*WorkerProcess, error)) (restore func()) {
	previous := startCredentialWorker
	startCredentialWorker = start
	workerStarterInjected.Store(true)
	return func() {
		startCredentialWorker = previous
		workerStarterInjected.Store(false)
	}
}
