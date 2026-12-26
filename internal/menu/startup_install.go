package menu

import (
	"context"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/svcinstall"
)

type StartupInstall struct {
	NotGlobalEntry     bool
	Enter              bool
	StepsPending       bool
	V1MigrationPending bool
	Upgrades           []install.ProcessUpgrade
	NoServices         bool
}

func CheckStartupInstall() StartupInstall {
	var out StartupInstall
	if testing.Testing() && !versionRefreshInjected.Load() {
		return out
	}
	global, err := runningFromGlobalEntry()
	if err != nil {
		return out
	}
	if !global {
		out.NotGlobalEntry = true
		return out
	}
	home, err := remote.Home()
	if err != nil {
		return out
	}
	release, taken, err := remote.TryVersionRefreshLock(home)
	if err != nil || !taken {
		return out
	}
	defer release()
	out.StepsPending, _ = setupStepsNeeded(home)
	out.V1MigrationPending = v1MigrationPending(home)
	out.Upgrades = pendingUpgrades(ConfiguredServer().URL)
	out.NoServices = servicesMissing()
	out.Enter = out.StepsPending || out.V1MigrationPending || len(out.Upgrades) > 0 || out.NoServices
	return out
}

func v1MigrationPending(home string) bool {
	record, err := remote.ReadHostRecord(home)
	return err == nil && record.V1MigrationPending && record.V1MigrationGuidedAt == ""
}

func servicesMissing() bool {
	kinds := svcinstall.Kinds
	policy := install.CurrentHostInstallPolicy()
	if policy.NoServer || policy.NoWorkerService {
		kinds = nil
		if !policy.NoServer && ConfiguredServer().Mode == ServerModeLocal {
			kinds = append(kinds, svcinstall.KindServer)
		}
		if !policy.NoWorkerService {
			kinds = append(kinds, svcinstall.KindWorker)
		}
		if len(kinds) == 0 {
			return false
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if ServiceManagerAvailable(ctx) != nil {
		return false
	}
	for _, kind := range kinds {
		_, found, err := lookupService(ctx, kind)
		if err != nil || found {
			return false
		}
	}
	return true
}

func RunStartupInstall() bool {
	return RunStartupInstallResult().Confirmed
}

func RunStartupInstallResult() StartupInstallOutcome {
	_, outcome := runInstallFlowOutcome(install.TerminalWizardUI{}, false)
	return outcome
}
