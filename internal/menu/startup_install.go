package menu

import (
	"context"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/svcinstall"
)

// StartupInstall is the decision of bare kander before the board opens.
type StartupInstall struct {
	// NotGlobalEntry means the running binary is not the global entry: it never enters the
	// install flow and only reports a version mismatch through the version refresh.
	NotGlobalEntry bool
	// Enter means at least one condition holds and the install flow runs.
	Enter bool
	// StepsPending: the install steps of this version have not completed (host.json).
	StepsPending bool
	// Upgrades lists the local worker and server of an older or development version.
	Upgrades []install.ProcessUpgrade
	// NoServices: the service manager works and every expected service is undefined.
	NoServices bool
}

// CheckStartupInstall decides whether bare kander enters the install flow. Only the global entry
// does, and only while it holds the version refresh lock for the check: a process that finds the
// lock taken leaves the flow to the next start. A failed check enters nothing.
func CheckStartupInstall() StartupInstall {
	var out StartupInstall
	if testing.Testing() && !versionRefreshInjected.Load() {
		// A test of another package must never look at the real host.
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
	out.Upgrades = pendingUpgrades(ConfiguredServer().URL)
	out.NoServices = servicesMissing()
	out.Enter = out.StepsPending || len(out.Upgrades) > 0 || out.NoServices
	return out
}

// servicesMissing keeps the standard two-service rule unless the host opts out.
// With host controls it checks only services the install steps would install.
// An empty set or an unusable service manager never counts as missing.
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
	if serviceManagerAvailable(ctx) != nil {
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

// RunStartupInstall runs the install flow of bare kander in this process, without a handoff:
// the board opens afterwards either way. It reports whether the person confirmed.
func RunStartupInstall() bool {
	_, confirmed := runInstallFlow(install.TerminalWizardUI{}, false)
	return confirmed
}
