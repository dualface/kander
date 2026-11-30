package menu

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/svcinstall"
)

func TestHostNoServerSkipsProbesWizardQuestionsAndScopeWrites(t *testing.T) {
	newSetupEnv(t)
	quietWizardLanguage(t)
	f := &fakeServices{}
	stubServices(t, f)
	install.RestoreHostInstallPolicyForTest(t)
	install.SetHostInstallPolicy(install.HostInstallPolicy{NoServer: true})
	for _, original := range []string{"", "http://192.0.2.1:7878"} {
		cfg := config.DefaultConfig()
		cfg.Server.URL = original
		if _, err := config.Save(cfg); err != nil {
			t.Fatal(err)
		}
		probes, processes := 0, 0
		probeServer = func(string) (api.VersionInfo, error) {
			probes++
			return api.VersionInfo{}, nil
		}
		readServerProcess = func(string) processVersion {
			processes++
			return processVersion{}
		}
		if got := ConfiguredServer(); got.Mode != ServerModeNone || got.URL != "" {
			t.Fatalf("configured server=%+v", got)
		}
		in := wizardInput()
		if !in.NoServer || in.TestServer != nil || in.ServerURL != "" {
			t.Fatalf("wizard input=%+v", in)
		}
		flowSeams(t)
		var received ServerChoice
		installDoctor = func(run doctorRun, _ func(ReportLine)) doctorOutcome {
			received = run.Server
			return doctorOutcome{}
		}
		ui := newScriptUI(t, "", "")
		if _, confirmed := runInstallFlow(ui, false); !confirmed {
			t.Fatal("wizard not confirmed")
		}
		if received.Mode != ServerModeNone || len(ui.shown) != 3 {
			t.Fatalf("server=%+v pages=%v", received, ui.shown)
		}
		// Even an explicit local/remote choice passed by a caller cannot override NoServer.
		result := RunInstallSteps(SetupOptions{Source: SetupInstall, Server: otherServer})
		if len(result.Failures) != 0 || probes != 0 || processes != 0 {
			t.Fatalf("failures=%v probes=%d processes=%d", result.Failures, probes, processes)
		}
		stored, err := config.LoadScope(false)
		if err != nil || stored.Server.URL != original {
			t.Fatalf("server.url changed: %+v %v, want %q", stored, err, original)
		}
		if slices.Contains(f.installed, svcinstall.KindServer) || slices.Contains(f.stopped, svcinstall.KindServer) {
			t.Fatalf("server operations: %+v", f)
		}
	}
}

func TestHostStartupChecksOnlyExpectedServices(t *testing.T) {
	for _, tc := range []struct {
		name   string
		policy install.HostInstallPolicy
		remote bool
		enter  bool
	}{
		{"both disabled with old worker", install.HostInstallPolicy{NoServer: true, NoWorkerService: true}, false, false},
		{"worker disabled remote server", install.HostInstallPolicy{NoWorkerService: true}, true, false},
		{"server disabled expects worker", install.HostInstallPolicy{NoServer: true}, false, true},
		{"worker disabled expects local server", install.HostInstallPolicy{NoWorkerService: true}, false, true},
		{"brew only keeps standard rule", install.HostInstallPolicy{IgnoreHomebrewKander: true}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, f := startupEnv(t)
			markInstalled(t, env)
			install.RestoreHostInstallPolicyForTest(t)
			install.SetHostInstallPolicy(tc.policy)
			f.defined = nil
			if tc.policy.NoWorkerService {
				f.worker = []processVersion{{Running: true, Version: "2.0.0-dev+old", PID: 9}}
			}
			if tc.remote {
				cfg := config.DefaultConfig()
				cfg.Server.URL = "http://192.0.2.1:7878"
				if _, err := config.Save(cfg); err != nil {
					t.Fatal(err)
				}
			}
			if got := CheckStartupInstall(); got.Enter != tc.enter || got.NoServices != tc.enter || got.StepsPending || len(got.Upgrades) != 0 {
				t.Fatalf("startup=%+v want enter=%v", got, tc.enter)
			}
		})
	}
}

func TestHostUnmanagedServiceReportsMissingGlobalEntry(t *testing.T) {
	env := newSetupEnv(t)
	stubServices(t, &fakeServices{})
	install.RestoreHostInstallPolicyForTest(t)
	install.SetHostInstallPolicy(install.HostInstallPolicy{NoServer: true, NoWorkerService: true})
	old := filepath.Join(env.home, "old-kander")
	lookupService = func(_ context.Context, kind svcinstall.Kind) (svcinstall.Installed, bool, error) {
		return svcinstall.Installed{Kind: kind, Managed: true, Spec: svcinstall.Spec{Executable: old}}, true, nil
	}
	var result SetupResult
	lines := CaptureReport(func() { reportServiceOutcomes(setupServices(ServerChoice{}, &result)) })
	var messages []string
	for _, line := range lines {
		messages = append(messages, line.Text)
	}
	if strings.Count(strings.Join(messages, "\n"), config.Text("setup.service_unmanaged_no_entry", old)) != 2 {
		t.Fatalf("missing global entry guidance: %v", messages)
	}
	if _, err := os.Stat(filepath.Join(env.paths.BinDir, "kander")); !os.IsNotExist(err) {
		t.Fatalf("unexpected global entry: %v", err)
	}
}
