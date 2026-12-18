package servicectl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
)

func ServerStartArguments(dir string, o StartOptions) []string {
	return []string{"server", "start", "--foreground", "--data", dir, "--listen", o.Listen, "--ttl", o.TTL.String(), "--renew", o.Renew.String()}
}

type Controller struct {
	Executable              string
	Timeout                 time.Duration
	Unmanaged               bool
	Progress                func(StartupProgress)
	ReadyPollInterval       time.Duration
	ProgressInterval        time.Duration
	LockFreeTimeout         time.Duration
	ReadyUnreachableTimeout time.Duration
	Now                     func() time.Time
	ReadyProbe              func(ctx context.Context, target string) (api.ServerInfo, bool)
}

type StartOptions struct {
	DataDir, Listen              string
	TTL, Renew                   time.Duration
	ExplicitData, ExplicitListen bool
}

func (c Controller) timeout() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return 10 * time.Second
}

func peer(target string) (*client.Client, error) {
	p, err := client.New(target, "server-control")
	if p != nil {
		p.Retries = 0
	}
	return p, err
}

func Info(ctx context.Context, target string) (api.ServerInfo, error) {
	p, err := peer(target)
	if err != nil {
		return api.ServerInfo{}, err
	}
	info, err := p.ServerInfo(ctx)
	info.URL = target
	return info, err
}

const DataLockName = "server.lock"

func healthy(ctx context.Context, target string) bool {
	ctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	p, err := peer(target)
	if err != nil {
		return false
	}
	h, err := p.Health(ctx)
	return err == nil && h.Ready
}

func serverCommand(exe, dir string, o StartOptions) *exec.Cmd {
	cmd := exec.Command(exe, ServerStartArguments(dir, o)...)
	cmd.Env = process.DaemonEnvironment()
	cmd.Dir = dir
	return cmd
}

func (c Controller) Start(ctx context.Context, o StartOptions) (api.ServerInfo, error) {
	if svc, ok, err := c.service(ctx); err != nil {
		return api.ServerInfo{}, err
	} else if ok {
		return c.startService(ctx, svc, o)
	}
	dir, err := DataDir(o.DataDir)
	if err != nil {
		return api.ServerInfo{}, err
	}
	target, err := ProbeURL(o.Listen)
	if err != nil {
		return api.ServerInfo{}, err
	}
	probeCtx, probeCancel := CancelOnlyContext(ctx)
	info, ok := c.probeReady(probeCtx, target)
	probeCancel()
	if ok {
		return info, nil
	}
	logPath := filepath.Join(dir, "server.log")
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
				logPath:         logPath,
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
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return api.ServerInfo{}, err
	}
	if err := fs.EnsurePrivateDirectory(filepath.Dir(dir), dir, true); err != nil {
		return api.ServerInfo{}, err
	}
	log, err := fs.OpenAppendFile(dir, logPath)
	if err != nil {
		return api.ServerInfo{}, err
	}
	defer log.Close()
	exe := c.Executable
	if exe == "" {
		exe, err = os.Executable()
		if err != nil {
			return api.ServerInfo{}, err
		}
	}
	refTime := c.now().UTC()
	cmd := serverCommand(exe, dir, o)
	cmd.Stdout, cmd.Stderr = log.File, log.File
	process.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return api.ServerInfo{}, err
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	return c.waitForStartup(ctx, startupWaitOptions{
		dir:         dir,
		target:      target,
		logPath:     logPath,
		refTime:     refTime,
		child:       cmd.Process,
		childExited: exited,
	})
}

func (c Controller) Stop(ctx context.Context, target string) (bool, error) {
	if svc, ok, err := c.service(ctx); err != nil {
		return false, err
	} else if ok {
		return c.stopService(ctx, svc)
	}
	if !Local(target) {
		return false, errors.New(config.Text("server.local_only"))
	}
	info, err := Info(ctx, target)
	if client.IsUnreachable(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	token, err := adminToken(info.DataDir)
	if err != nil {
		return true, err
	}
	p, err := peer(target)
	if err != nil {
		return true, err
	}
	if err := p.Shutdown(ctx, token); err != nil {
		return true, err
	}
	wait, cancel := context.WithTimeout(ctx, c.timeout())
	defer cancel()
	for {
		probe, done := context.WithTimeout(wait, 300*time.Millisecond)
		_, err := p.Health(probe)
		done()
		if client.IsUnreachable(err) && wait.Err() == nil {
			file, err := fs.OpenLockFile(info.DataDir, filepath.Join(info.DataDir, DataLockName))
			if err != nil {
				return true, err
			}
			defer file.Close()
			lock, err := fs.LockExclusiveContext(wait, file)
			if err != nil {
				return true, fmt.Errorf("%s: %w", config.Text("server.stop_timeout"), err)
			}
			return true, lock.Unlock()
		}
		select {
		case <-wait.Done():
			return true, errors.New(config.Text("server.stop_timeout"))
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (c Controller) Restart(ctx context.Context, target string) (api.ServerInfo, error) {
	if svc, ok, err := c.service(ctx); err != nil {
		return api.ServerInfo{}, err
	} else if ok {
		return c.restartService(ctx, svc)
	}
	if !Local(target) {
		return api.ServerInfo{}, errors.New(config.Text("server.local_only"))
	}
	infoCtx, infoCancel := FreshTimeoutContext(ctx, c.timeout())
	info, err := Info(infoCtx, target)
	infoCancel()
	if err != nil {
		return api.ServerInfo{}, err
	}
	stopCtx, stopCancel := FreshTimeoutContext(ctx, c.timeout())
	_, err = c.Stop(stopCtx, target)
	stopCancel()
	if err != nil {
		return api.ServerInfo{}, err
	}
	return c.Start(ctx, StartOptions{DataDir: info.DataDir, Listen: info.Listen, TTL: info.TTL.Std(), Renew: info.Renew.Std()})
}

func adminToken(dataDir string) (string, error) {
	data, err := fs.ReadRegularFile(dataDir, filepath.Join(dataDir, api.AdminTokenFile))
	if err != nil {
		return "", err
	}
	var record struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(data, &record); err != nil || len(record.Token) != 64 {
		return "", errors.New(config.Text("server.token_invalid"))
	}
	return record.Token, nil
}

func Import(ctx context.Context, target, dataDir string, req api.ImportRequest, progress func(api.ImportProgress)) (api.ImportResult, error) {
	if !Local(target) {
		return api.ImportResult{}, errors.New(config.Text("server.import_local_only", target))
	}
	info, err := Info(ctx, target)
	if client.IsUnreachable(err) {
		return api.ImportResult{}, errors.New(config.Text("server.import_no_server", dataDir, target))
	}
	if err != nil {
		return api.ImportResult{}, err
	}
	if !sameDirectory(info.DataDir, dataDir) {
		return api.ImportResult{}, errors.New(config.Text("server.import_data_mismatch", target, info.DataDir, dataDir))
	}
	token, err := adminToken(info.DataDir)
	if err != nil {
		return api.ImportResult{}, err
	}
	p, err := peer(target)
	if err != nil {
		return api.ImportResult{}, err
	}
	result, err := p.ImportWithProgress(ctx, token, req, progress)
	if errors.Is(err, client.ErrImportUnsupported) {
		return api.ImportResult{}, errors.New(config.Text("server.import_unsupported", target))
	}
	return result, err
}

func SameDirectory(a, b string) bool { return sameDirectory(a, b) }

func sameDirectory(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	first, err := os.Stat(a)
	if err != nil {
		return false
	}
	second, err := os.Stat(b)
	return err == nil && os.SameFile(first, second)
}
