package install

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

func TestHostInstallPolicyMergesConcurrentOptions(t *testing.T) {
	RestoreHostInstallPolicyForTest(t)
	var wg sync.WaitGroup
	for _, policy := range []HostInstallPolicy{{NoServer: true}, {NoWorkerService: true}, {IgnoreHomebrewKander: true}, {}} {
		wg.Go(func() { SetHostInstallPolicy(policy) })
	}
	wg.Wait()
	if got := CurrentHostInstallPolicy(); !got.NoServer || !got.NoWorkerService || !got.IgnoreHomebrewKander {
		t.Fatalf("lost policy fields: %+v", got)
	}
}

func TestHostIgnoreHomebrewAllowsCopyAndUninstall(t *testing.T) {
	setupInstallHome(t)
	RestoreHostInstallPolicyForTest(t)
	setRunningExecutable(t, stubBinary(t))
	t.Setenv("PATH", t.TempDir())
	t.Chdir(t.TempDir())
	t.Setenv(EnvSkipInstall, "")
	SetBrewKanderForTest(t, BrewKander{Link: "/brew/bin/kander", Resolved: "/brew/Cellar/kander/2.0.0/bin/kander"}, true)
	if !homebrewInstalled() || offerCopy() {
		t.Fatal("Homebrew must suppress the standard copy")
	}
	oldInteractive, oldConfirm, oldVersion := startupInteractive, confirmCopy, uninstallVersion
	startupInteractive = func() error { return nil }
	confirmed := 0
	confirmCopy = func(pathCheck, string) (bool, error) { confirmed++; return false, nil }
	uninstallVersion = func(string) (string, error) { return "kander 2.0.0", nil }
	t.Cleanup(func() { startupInteractive, confirmCopy, uninstallVersion = oldInteractive, oldConfirm, oldVersion })
	CheckStartupCopy()
	if confirmed != 0 {
		t.Fatal("Homebrew copy prompt was not suppressed")
	}
	SetHostInstallPolicy(HostInstallPolicy{IgnoreHomebrewKander: true})
	if homebrewInstalled() || !offerCopy() || brewEntry() != "" {
		t.Fatal("host policy did not suppress all Homebrew entry selection")
	}
	CheckStartupCopy()
	if confirmed != 1 {
		t.Fatalf("copy prompt count=%d", confirmed)
	}
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(paths.BinDir, 0o755); err != nil {
		t.Fatal(err)
	}
	entry := writeFakeKander(t, paths.BinDir)
	items := planBinaryRemoval(paths)
	if len(items) != 1 || items[0].Path != filepath.Join(paths.BinDir, binaryName()) || items[0].Path != entry || items[0].Action != UninstallRemove {
		t.Fatalf("uninstall plan=%+v", items)
	}
	if strings.Contains(items[0].Reason, "brew uninstall") {
		t.Fatalf("unexpected brew guidance: %+v", items)
	}
}

func TestHostWizardSkipsServerAndListsOnlyEnabledServices(t *testing.T) {
	isolateLanguage(t)
	useLanguage(t, "en")
	SetWizardLanguageForTest(t, func(string) {})
	for _, tc := range []struct {
		name               string
		noServer, noWorker bool
		services           string
		pages              int
	}{
		{"both disabled", true, true, config.Text("setup.wizard_summary_none"), 3},
		{"only server disabled", true, false, "worker (systemd)", 3},
		{"only worker disabled", false, true, "server (systemd)", 5},
		{"standard", false, false, "server, worker (systemd)", 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := WizardInput{Version: "dev", Language: "en", Manager: "systemd", NoServer: tc.noServer, NoWorkerService: tc.noWorker,
				TestServer: func(string) (ServerProbe, error) { t.Fatal("unexpected connection test"); return ServerProbe{}, nil }}
			ui := &recordingWizardUI{language: "en"}
			choice, err := RunWizard(ui, in)
			if err != nil || len(ui.pages) != tc.pages {
				t.Fatalf("wizard pages=%+v err=%v", ui.pages, err)
			}
			summary := ui.pages[len(ui.pages)-1].body
			want := PadLabel(config.Text("setup.wizard_summary_services"), summaryLabelWidth) + tc.services
			if !strings.Contains(summary, want) {
				t.Fatalf("missing service row %q:\n%s", want, summary)
			}
			if tc.noServer && (choice.Local || choice.URL != "" || choice.Listen != "" || strings.Contains(summary, "server")) {
				t.Fatalf("disabled server in choice=%+v summary=%s", choice, summary)
			}
		})
	}
}
