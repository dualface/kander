package install

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/testassert"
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
	return root, writeFakeKander(t, filepath.Join(root, id+"_Microsoft.Winget.Source_8wekyb3d8bbwe"))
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
			testassert.False(t, id != tc.want || ok != (tc.want != ""), "wingetPackageOf(%s) = %q %v, want %q", tc.path, id, ok, tc.want)
		})
	}
}

// The scan finds an installed WinGet kander whatever runs, the release package first; the
// running binary wins when WinGet installed it.
func TestFindWingetKander(t *testing.T) {
	root, beta := wingetFixture(t, WingetPackageBeta)
	SetWingetPackageRootsForTest(t, root)
	setRunningExecutable(t, writeFakeKander(t, t.TempDir()))
	found, ok := FindWingetKander()
	testassert.True(t, ok, "beta only")
	testassert.Eq(t, found, WingetKander{Exe: beta, PackageID: WingetPackageBeta}, "beta only")
	stableDir := filepath.Join(root, WingetPackageStable+"_Microsoft.Winget.Source_8wekyb3d8bbwe")
	testassert.NoErr(t, os.MkdirAll(stableDir, 0o755))
	found, ok = FindWingetKander()
	testassert.False(t, !ok || found.PackageID != WingetPackageBeta, "a package directory without kander counts: %+v %v", found, ok)
	stable := writeFakeKander(t, stableDir)
	found, ok = FindWingetKander()
	testassert.True(t, ok, "both packages")
	testassert.Eq(t, found, WingetKander{Exe: stable, PackageID: WingetPackageStable}, "both packages")
	setRunningExecutable(t, beta)
	found, ok = FindWingetKander()
	testassert.False(t, !ok || found.Exe != beta, "running the beta package: %+v %v", found, ok)
	SetWingetPackageRootsForTest(t)
	setRunningExecutable(t, stable)
	testassert.False(t, testassert.OkOf(FindWingetKander()), "no package root")
}

// A WinGet kander is the global entry and is never copied: not by install, not by the startup
// prompt.
func TestWingetKanderIsGlobalEntryAndNeverCopied(t *testing.T) {
	home := setupInstallHome(t)
	isolateHostHomebrew(t)
	copied := writeFakeKander(t, filepath.Join(home, ".local", "bin"))
	t.Setenv("PATH", t.TempDir())
	stubPackaged(t, false)
	testassert.Eq(t, mustGlobalEntry(t), copied, "without WinGet")
	testassert.True(t, InstallRequest().CopyBinary, "control: a mismatched PATH does not copy")
	root, exe := wingetFixture(t, WingetPackageStable)
	SetWingetPackageRootsForTest(t, root)
	testassert.Eq(t, mustGlobalEntry(t), exe, "with WinGet")
	testassert.False(t, InstallRequest().CopyBinary, "install copies beside a WinGet kander")

	previousInteractive, previousConfirm := startupInteractive, confirmCopy
	t.Cleanup(func() { startupInteractive, confirmCopy = previousInteractive, previousConfirm })
	startupInteractive = func() error { return nil }
	t.Setenv(EnvSkipInstall, "")
	confirmCopy = func(pathCheck, string) (bool, error) {
		t.Fatal("startup asked to copy beside a WinGet kander")
		return false, nil
	}
	setRunningExecutable(t, copied)
	handled, code := CheckStartupCopy()
	testassert.False(t, handled || code != 0, "handled=%v code=%d", handled, code)
}

// Uninstall leaves a WinGet kander to winget.
func TestUninstallPlanSkipsWingetKander(t *testing.T) {
	setupInstallHome(t)
	isolateHostHomebrew(t)
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})
	paths := mustGlobalPaths(t)
	root, exe := wingetFixture(t, WingetPackageBeta)
	SetWingetPackageRootsForTest(t, root)
	items := planBinaryRemoval(paths)
	idx := slices.IndexFunc(items, func(item UninstallItem) bool { return item.Path == exe })
	testassert.NotEq(t, idx, -1, "plan: %+v", items)
	want := config.Text("install.uninstall_binary_winget", "winget uninstall --id Dualface.Kander.Beta")
	testassert.False(t, items[idx].Action != UninstallSkip || items[idx].Reason != want, "plan: %+v", items)
}
