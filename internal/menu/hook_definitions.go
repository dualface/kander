package menu

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/hooks"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/svcinstall"
)

var (
	doctorUserHooksDir        = func() (string, error) { return hooks.UserHooksDir() }
	doctorServerDataDir       = func() (string, error) { return servicectl.DataDir("") }
	doctorWorkerServiceActive = func(ctx context.Context, home string) (bool, error) {
		_, managed, err := svcinstall.ManagedForHome(ctx, svcinstall.KindWorker, home)
		return managed, err
	}
	doctorHostInstallPolicy = install.CurrentHostInstallPolicy
)

func reportHookDefinitions() bool {
	healthy := true
	pathList := os.Getenv("PATH")
	enabledWorkerHooks := 0

	if userDir, err := doctorUserHooksDir(); err == nil && userDir != "" {
		reg := hooks.NewRegistry("", userDir, hooks.LoadOptions{
			Role:           hooks.HostRoleWorker,
			AllowExecHooks: true,
		})
		reports := reg.Load()
		ok, enabled := reportHookScope("worker", userDir, reports, pathList)
		if !ok {
			healthy = false
		}
		enabledWorkerHooks = enabled
	}

	if dataDir, err := doctorServerDataDir(); err == nil && dataDir != "" {
		serverDir := filepath.Join(dataDir, hooks.HooksDirName)
		if info, statErr := os.Lstat(serverDir); statErr == nil && info.IsDir() {
			reg := hooks.NewRegistry(dataDir, serverDir, hooks.LoadOptions{
				Role:           hooks.HostRoleServer,
				AllowExecHooks: true,
			})
			reports := reg.Load()
			ok, _ := reportHookScope("server", serverDir, reports, pathList)
			if !ok {
				healthy = false
			}
		}
	}

	if enabledWorkerHooks > 0 && !doctorHostInstallPolicy().NoWorkerService {
		if home, err := remote.Home(); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			managed, checkErr := doctorWorkerServiceActive(ctx, home)
			cancel()
			if checkErr == nil && !managed {
				warning(config.Text("doctor.hook_worker_service_hint"))
			}
		}
	}

	return healthy
}

func reportHookScope(scope, dir string, reports []hooks.LoadReport, pathList string) (bool, int) {
	if len(reports) == 0 {
		return true, 0
	}
	healthy := true
	validCount := 0
	enabledCount := 0
	for _, rep := range reports {
		if rep.Err != nil {
			healthy = false
			warning(config.Text("doctor.hook_invalid", scope, rep.Path, rep.Err.Error()))
			continue
		}
		if rep.Enabled {
			enabledCount++
		}
		if rep.Def != nil && rep.Def.Mode == hooks.ModeExec && rep.Def.Exec != nil {
			prog, err := hooks.ResolveExecProgram(rep.Def.DefinitionDir, rep.Def.Exec.Command[0], pathList)
			if err != nil {
				healthy = false
				warning(config.Text("doctor.hook_invalid", scope, rep.Path, err.Error()))
				continue
			}
			if prog == nil {
				healthy = false
				warning(config.Text("doctor.hook_exec_missing", scope, rep.Name, rep.Def.Exec.Command[0]))
				continue
			}
		}
		validCount++
	}
	if validCount > 0 {
		success(config.Text("doctor.hooks_loaded", scope, validCount, dir))
	}
	return healthy, enabledCount
}
