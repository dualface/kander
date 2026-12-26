package menu

import (
	"testing"

	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestPackagedSetupCompletesWithoutServices(t *testing.T) {
	_, f := startupEnv(t)
	f.defined = nil
	f.worker = []processVersion{{Running: true, Version: "2.0.0-dev+8df9c3d", PID: 9}}
	install.SetPackagedForTest(t, true)
	first := CheckStartupInstall()
	testassert.True(t, first.Enter && first.StepsPending, "first startup: %+v", first)
	in := wizardInput()
	if in.Manager != "" || len(in.Upgrades) != 0 {
		t.Errorf("offered service manager %q or restarts %v", in.Manager, in.Upgrades)
	}
	result := RunInstallSteps(SetupOptions{Source: SetupInstall, Language: "en", Server: thisHostServer})
	testassert.Len(t, result.Failures, 0, "setup: %v", result.Failures)
	if len(f.installed) != 0 {
		t.Errorf("registered services: %v", f.installed)
	}
	second := CheckStartupInstall()
	testassert.False(t, second.Enter || second.NoServices || second.StepsPending, "second startup: %+v", second)
}

func TestPackagedDoctorChecksRemoteWithoutInstallingWorker(t *testing.T) {
	_, f := startupEnv(t)
	install.SetPackagedForTest(t, true)
	result := RunInstallSteps(SetupOptions{Source: SetupDoctor, Server: otherServer})
	testassert.Len(t, result.Failures, 0, "doctor: %v", result.Failures)
	testassert.True(t, len(result.Services) > 0 && result.Services[0].Remote && result.Services[0].Server.Protocol != 0, "remote check: %+v", result.Services)
	testassert.Len(t, f.installed, 0, "registered services: %v", f.installed)
}
