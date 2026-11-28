package menu

import (
	"context"
	"errors"
	"testing"

	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/svcinstall"
	"github.com/dualface/kander/v2/internal/version"
)

// startupEnv is a setup environment in which the startup check may run: the running binary is
// the global entry, and both services are defined with a current worker unless a test changes it.
func startupEnv(t *testing.T) (setupEnv, *fakeServices) {
	t.Helper()
	env := newSetupEnv(t)
	versionRefreshInjected.Store(true)
	oldGlobal := runningFromGlobalEntry
	runningFromGlobalEntry = func() (bool, error) { return true, nil }
	t.Cleanup(func() {
		versionRefreshInjected.Store(false)
		runningFromGlobalEntry = oldGlobal
	})
	f := &fakeServices{
		defined: map[svcinstall.Kind]bool{svcinstall.KindServer: true, svcinstall.KindWorker: true},
		worker:  []processVersion{{Running: true, Version: version.String(), PID: 9}},
	}
	stubServices(t, f)
	return env, f
}

func markInstalled(t *testing.T, env setupEnv) {
	t.Helper()
	if err := remote.UpdateHostRecord(env.client, func(r *remote.HostRecord) error {
		r.InstalledVersion = version.String()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestStartupInstallEntersWhenOnlyTheStepsArePending(t *testing.T) {
	startupEnv(t)
	check := CheckStartupInstall()
	if !check.Enter || !check.StepsPending || len(check.Upgrades) != 0 || check.NoServices {
		t.Fatalf("check=%+v", check)
	}
}

// The version refresh of a subcommand records host.json's version but not the install
// completion, so bare kander still enters the install flow afterwards.
func TestStartupInstallStillPendingAfterTheVersionRefresh(t *testing.T) {
	env, _ := startupEnv(t)
	if got := RefreshForVersion(); got.Status != VersionRefreshDone {
		t.Fatalf("refresh=%+v", got)
	}
	record, err := remote.ReadHostRecord(env.client)
	if err != nil || record.Version != version.String() {
		t.Fatalf("record=%+v %v", record, err)
	}
	if check := CheckStartupInstall(); !check.Enter || !check.StepsPending {
		t.Fatalf("check=%+v", check)
	}
}

func TestStartupInstallEntersWhenOnlyAWorkerNeedsAnUpgrade(t *testing.T) {
	env, f := startupEnv(t)
	markInstalled(t, env)
	f.worker = []processVersion{{Running: true, Version: "2.0.0-dev+8df9c3d", PID: 9}}
	check := CheckStartupInstall()
	if !check.Enter || check.StepsPending || len(check.Upgrades) != 1 || check.NoServices {
		t.Fatalf("check=%+v", check)
	}
}

func TestStartupInstallEntersWhenOnlyTheServicesAreMissing(t *testing.T) {
	env, f := startupEnv(t)
	markInstalled(t, env)
	f.defined = nil
	check := CheckStartupInstall()
	if !check.Enter || check.StepsPending || len(check.Upgrades) != 0 || !check.NoServices {
		t.Fatalf("check=%+v", check)
	}
}

func TestStartupInstallOpensTheBoardWhenNothingHolds(t *testing.T) {
	env, _ := startupEnv(t)
	markInstalled(t, env)
	if check := CheckStartupInstall(); check.Enter {
		t.Fatalf("check=%+v", check)
	}
}

// Without a usable service manager, missing services never trigger the install flow.
func TestStartupInstallIgnoresMissingServicesWithoutAManager(t *testing.T) {
	env, f := startupEnv(t)
	markInstalled(t, env)
	f.defined = nil
	serviceManagerAvailable = func(context.Context) error { return errors.New("no systemd user instance") }
	if check := CheckStartupInstall(); check.Enter || check.NoServices {
		t.Fatalf("check=%+v", check)
	}
}

func TestStartupInstallSkipsABinaryThatIsNotTheGlobalEntry(t *testing.T) {
	startupEnv(t)
	runningFromGlobalEntry = func() (bool, error) { return false, nil }
	if check := CheckStartupInstall(); check.Enter || !check.NotGlobalEntry {
		t.Fatalf("check=%+v", check)
	}
}

// A cancelled install flow records nothing, so the next start enters it again.
func TestStartupInstallReturnsAfterACancel(t *testing.T) {
	startupEnv(t)
	quietWizardLanguage(t)
	flowSeams(t)
	if check := CheckStartupInstall(); !check.Enter {
		t.Fatalf("check=%+v", check)
	}
	if _, confirmed := runInstallFlow(newScriptUI(t, "", "local", "", "cancel"), false); confirmed {
		t.Fatal("confirmed")
	}
	if check := CheckStartupInstall(); !check.Enter || !check.StepsPending {
		t.Fatalf("check after the cancel=%+v", check)
	}
}
