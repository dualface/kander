package install

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
)

// TestMain hides the WinGet kander of the host from every test of this package; a test that
// needs one installs a fixture root with SetWingetPackageRootsForTest.
func TestMain(m *testing.M) {
	HideWingetKanderForTests()
	os.Exit(m.Run())
}

// wingetFixture installs kander as WinGet package id below a new package root and returns the
// root and the package executable.
func wingetFixture(t *testing.T, id string) (root, exe string) {
	t.Helper()
	root = t.TempDir()
	dir := filepath.Join(root, id+"_Microsoft.Winget.Source_8wekyb3d8bbwe")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return root, writeFakeKander(t, dir)
}

func TestWingetPackageOf(t *testing.T) {
	root, stable := wingetFixture(t, WingetPackageStable)
	_, beta := wingetFixture(t, WingetPackageBeta)
	betaRoot := filepath.Dir(filepath.Dir(beta))
	SetWingetPackageRootsForTest(t, root, betaRoot)
	other := filepath.Join(root, "Someone.Kander_Microsoft.Winget.Source_8wekyb3d8bbwe", binaryName())
	nested := filepath.Join(root, "nested", WingetPackageStable+"_Microsoft.Winget.Source_8wekyb3d8bbwe", binaryName())
	lower := filepath.Join(root, "dualface.kander.beta_Microsoft.Winget.Source_8wekyb3d8bbwe", binaryName())
	cases := []struct {
		name, path, want string
	}{
		{"stable", stable, WingetPackageStable},
		{"beta", beta, WingetPackageBeta},
		{"directory name in another case", lower, WingetPackageBeta},
		{"another package", other, ""},
		{"not directly below a root", nested, ""},
		{"another file", filepath.Join(filepath.Dir(stable), "other.exe"), ""},
		{"outside every root", filepath.Join(t.TempDir(), WingetPackageStable+"_x", binaryName()), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id, ok := wingetPackageOf(tc.path)
			if id != tc.want || ok != (tc.want != "") {
				t.Fatalf("wingetPackageOf(%s) = %q %v, want %q", tc.path, id, ok, tc.want)
			}
		})
	}
}

// The scan finds an installed WinGet kander whatever runs, the release package first; the
// running binary wins when WinGet installed it.
func TestFindWingetKander(t *testing.T) {
	root, beta := wingetFixture(t, WingetPackageBeta)
	SetWingetPackageRootsForTest(t, root)
	setRunningExecutable(t, writeFakeKander(t, t.TempDir()))
	if found, ok := FindWingetKander(); !ok || found != (WingetKander{Exe: beta, PackageID: WingetPackageBeta}) {
		t.Fatalf("beta only: %+v %v", found, ok)
	}
	stableDir := filepath.Join(root, WingetPackageStable+"_Microsoft.Winget.Source_8wekyb3d8bbwe")
	if err := os.MkdirAll(stableDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if found, ok := FindWingetKander(); !ok || found.PackageID != WingetPackageBeta {
		t.Fatalf("a package directory without kander counts: %+v %v", found, ok)
	}
	stable := writeFakeKander(t, stableDir)
	if found, ok := FindWingetKander(); !ok || found != (WingetKander{Exe: stable, PackageID: WingetPackageStable}) {
		t.Fatalf("both packages: %+v %v", found, ok)
	}
	setRunningExecutable(t, beta)
	if found, ok := FindWingetKander(); !ok || found.Exe != beta {
		t.Fatalf("running the beta package: %+v %v", found, ok)
	}
	SetWingetPackageRootsForTest(t)
	setRunningExecutable(t, stable)
	if found, ok := FindWingetKander(); ok {
		t.Fatalf("no package root: %+v", found)
	}
}

// A WinGet kander is the global entry and is never copied: not by install, not by the startup
// prompt.
func TestWingetKanderIsGlobalEntryAndNeverCopied(t *testing.T) {
	home := setupInstallHome(t)
	isolateHostHomebrew(t)
	direct := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(direct, 0o755); err != nil {
		t.Fatal(err)
	}
	copied := writeFakeKander(t, direct)
	t.Setenv("PATH", t.TempDir())
	stubPackaged(t, false)
	if entry, err := GlobalEntry(); err != nil || entry != copied {
		t.Fatalf("without WinGet: %s %v", entry, err)
	}
	if !InstallRequest().CopyBinary {
		t.Fatal("control: a mismatched PATH does not copy")
	}
	root, exe := wingetFixture(t, WingetPackageStable)
	SetWingetPackageRootsForTest(t, root)
	if entry, err := GlobalEntry(); err != nil || entry != exe {
		t.Fatalf("with WinGet: %s %v, want %s", entry, err, exe)
	}
	if InstallRequest().CopyBinary {
		t.Fatal("install copies beside a WinGet kander")
	}

	previousInteractive, previousConfirm := startupInteractive, confirmCopy
	t.Cleanup(func() { startupInteractive, confirmCopy = previousInteractive, previousConfirm })
	startupInteractive = func() error { return nil }
	t.Setenv(EnvSkipInstall, "")
	confirmCopy = func(pathCheck, string) (bool, error) {
		t.Fatal("startup asked to copy beside a WinGet kander")
		return false, nil
	}
	setRunningExecutable(t, copied)
	if handled, code := CheckStartupCopy(); handled || code != 0 {
		t.Fatalf("handled=%v code=%d", handled, code)
	}
}

// Uninstall leaves a WinGet kander to winget.
func TestUninstallPlanSkipsWingetKander(t *testing.T) {
	setupInstallHome(t)
	isolateHostHomebrew(t)
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		t.Fatal(err)
	}
	root, exe := wingetFixture(t, WingetPackageBeta)
	SetWingetPackageRootsForTest(t, root)
	var skipped *UninstallItem
	for _, item := range planBinaryRemoval(paths) {
		if item.Path == exe {
			skipped = &item
		}
	}
	want := config.Text("install.uninstall_binary_winget", "winget uninstall --id Dualface.Kander.Beta")
	if skipped == nil || skipped.Action != UninstallSkip || skipped.Reason != want {
		t.Fatalf("plan: %+v", planBinaryRemoval(paths))
	}
}
