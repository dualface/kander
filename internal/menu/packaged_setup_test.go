package menu

import (
	"context"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/servicecmd"
	"github.com/dualface/kander/v2/internal/svcinstall"
	"github.com/dualface/kander/v2/internal/testassert"
)

func stubInspectServices(t *testing.T, statuses []servicecmd.Status) {
	t.Helper()
	prev := inspectServices
	inspectServices = func(context.Context, []svcinstall.Kind) []servicecmd.Status {
		return statuses
	}
	t.Cleanup(func() { inspectServices = prev })
}

func boolRef(v bool) *bool { return &v }

func TestPackagedSetupCompletesWithoutServices(t *testing.T) {
	_, f := startupEnv(t)
	f.defined = nil
	f.worker = []processVersion{{Running: true, Version: "2.0.0-dev+8df9c3d", PID: 9}}
	install.SetPackagedForTest(t, true)
	stubInspectServices(t, []servicecmd.Status{
		{Service: "server", Manager: svcinstall.MSIXManagerName, StartupTaskID: svcinstall.MSIXStartupTaskID, StartupState: string(svcinstall.MSIXStartupDisabled), LoginStartAllowed: boolRef(false)},
		{Service: "worker", Manager: svcinstall.MSIXManagerName, StartupTaskID: svcinstall.MSIXStartupTaskID, StartupState: string(svcinstall.MSIXStartupDisabled), LoginStartAllowed: boolRef(false)},
	})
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
	stubInspectServices(t, []servicecmd.Status{
		{Service: "server", Manager: svcinstall.MSIXManagerName, StartupTaskID: svcinstall.MSIXStartupTaskID, StartupState: string(svcinstall.MSIXStartupDisabled), LoginStartAllowed: boolRef(false)},
		{Service: "worker", Manager: svcinstall.MSIXManagerName, StartupTaskID: svcinstall.MSIXStartupTaskID, StartupState: string(svcinstall.MSIXStartupDisabled), LoginStartAllowed: boolRef(false)},
	})
	result := RunInstallSteps(SetupOptions{Source: SetupDoctor, Server: otherServer})
	testassert.Len(t, result.Failures, 0, "doctor: %v", result.Failures)
	testassert.True(t, len(result.Services) > 0 && result.Services[0].Remote && result.Services[0].Server.Protocol != 0, "remote check: %+v", result.Services)
	testassert.Len(t, f.installed, 0, "registered services: %v", f.installed)
}

func TestPackagedDoctorReportsMSIXServiceStates(t *testing.T) {
	cases := []struct {
		name        string
		statuses    []servicecmd.Status
		wantHealthy bool
		wantText    string
	}{
		{
			name: "uninstalled stays healthy with opt-in hint",
			statuses: []servicecmd.Status{
				{Service: "server", Manager: svcinstall.MSIXManagerName, StartupTaskID: svcinstall.MSIXStartupTaskID, StartupState: string(svcinstall.MSIXStartupDisabled), LoginStartAllowed: boolRef(false)},
				{Service: "worker", Manager: svcinstall.MSIXManagerName, StartupTaskID: svcinstall.MSIXStartupTaskID, StartupState: string(svcinstall.MSIXStartupDisabled), LoginStartAllowed: boolRef(false)},
			},
			wantHealthy: true,
			wantText:    "kander service install",
		},
		{
			name: "installed running managed server is healthy",
			statuses: []servicecmd.Status{
				{
					Service:           "server",
					Manager:           svcinstall.MSIXManagerName,
					Location:          `C:\Users\u\.local\share\kander\msix-services\pkg\services.json`,
					Installed:         true,
					State:             "enabled",
					StartupTaskID:     svcinstall.MSIXStartupTaskID,
					StartupState:      string(svcinstall.MSIXStartupEnabled),
					LoginStartAllowed: boolRef(true),
					Running:           true,
					Managed:           true,
					PID:               4123,
				},
				{Service: "worker", Manager: svcinstall.MSIXManagerName, StartupTaskID: svcinstall.MSIXStartupTaskID, StartupState: string(svcinstall.MSIXStartupEnabled), LoginStartAllowed: boolRef(false)},
			},
			wantHealthy: true,
			wantText:    "4123",
		},
		{
			name: "installed role disabled by user is unhealthy with hint",
			statuses: []servicecmd.Status{
				{
					Service:              "server",
					Manager:              svcinstall.MSIXManagerName,
					Location:             `C:\Users\u\.local\share\kander\msix-services\pkg\services.json`,
					Installed:            true,
					State:                "disabled_by_user",
					StartupTaskID:        svcinstall.MSIXStartupTaskID,
					StartupState:         string(svcinstall.MSIXStartupDisabledByUser),
					LoginStartAllowed:    boolRef(false),
					StartupBlockedReason: "user",
					Warnings:             []string{"Windows startup task KanderServicesStartup is disabled by the user"},
				},
				{Service: "worker", Manager: svcinstall.MSIXManagerName, StartupTaskID: svcinstall.MSIXStartupTaskID, StartupState: string(svcinstall.MSIXStartupDisabledByUser), LoginStartAllowed: boolRef(false)},
			},
			wantHealthy: false,
			wantText:    "disabled by the user",
		},
		{
			name: "corrupt config makes doctor unhealthy",
			statuses: []servicecmd.Status{
				{
					Service:           "server",
					Manager:           svcinstall.MSIXManagerName,
					StartupTaskID:     svcinstall.MSIXStartupTaskID,
					StartupState:      string(svcinstall.MSIXStartupUnknown),
					LoginStartAllowed: boolRef(false),
					ConfigError:       "malformed configuration",
					Warnings:          []string{"MSIX service configuration is invalid: malformed configuration"},
				},
			},
			wantHealthy: false,
			wantText:    "malformed configuration",
		},
		{
			name: "crash limit reached makes doctor unhealthy",
			statuses: []servicecmd.Status{
				{
					Service:             "worker",
					Manager:             svcinstall.MSIXManagerName,
					Location:            `C:\Users\u\.local\share\kander\msix-services\pkg\services.json`,
					Installed:           true,
					State:               "enabled",
					StartupTaskID:       svcinstall.MSIXStartupTaskID,
					StartupState:        string(svcinstall.MSIXStartupEnabled),
					LoginStartAllowed:   boolRef(true),
					SupervisorPhase:     string(svcinstall.MSIXSupervisorCrashLimitReached),
					ConsecutiveFailures: 5,
					TotalRestarts:       4,
					Warnings:            []string{"the worker supervisor stopped after 5 consecutive failures"},
				},
			},
			wantHealthy: false,
			wantText:    "crash_limit_reached",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _ = startupEnv(t)
			install.SetPackagedForTest(t, true)
			stubInspectServices(t, tc.statuses)
			var healthy bool
			lines := CaptureReport(func() {
				healthy = reportPackagedServices(tc.statuses)
			})
			testassert.Eq(t, healthy, tc.wantHealthy)
			var joined strings.Builder
			for _, line := range lines {
				joined.WriteString(line.Text)
				joined.WriteByte('\n')
			}
			testassert.True(t, strings.Contains(joined.String(), tc.wantText), "report missing %q:\n%s", tc.wantText, joined.String())
		})
	}
}
