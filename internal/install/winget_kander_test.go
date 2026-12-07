package install

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

// A running WinGet kander checks its own channel and announces the update with winget; a package
// that does not publish the running channel never checks.
func TestWingetUpdateCheck(t *testing.T) {
	if _, ok := updateAssetName(runtime.GOOS, runtime.GOARCH); !ok {
		t.Skipf("no release asset for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	stableRoot, stable := wingetFixture(t, WingetPackageStable)
	betaRoot, beta := wingetFixture(t, WingetPackageBeta)
	body := releaseList("v2.1.0", "v2.0.0", "v2.1.0-beta.2 pre", "v2.1.0-beta.1 pre")
	cases := []struct {
		name, current, exe, wantVersion, wantPackage string
		wantRequests                                 int
	}{
		{"release package", "2.0.0", stable, "2.1.0", WingetPackageStable, 1},
		{"beta package", "2.1.0-beta.1", beta, "2.1.0-beta.2", WingetPackageBeta, 1},
		{"prerelease in the release package", "2.1.0-beta.1", stable, "", "", 0},
		{"release in the beta package", "2.0.0", beta, "", "", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			requests := stubUpdateCheck(t, tc.current, tc.exe, body)
			SetWingetPackageRootsForTest(t, stableRoot, betaRoot)
			info, err := CheckUpdate(t.Context())
			if err != nil || *requests != tc.wantRequests {
				t.Fatalf("err=%v requests=%d", err, *requests)
			}
			if tc.wantVersion == "" {
				if info != nil {
					t.Fatalf("info=%+v, want no update", info)
				}
				return
			}
			if info == nil || info.Version != tc.wantVersion || info.Winget != tc.wantPackage || info.Brew || info.UpgradeWithBrew != "" {
				t.Fatalf("info=%+v", info)
			}
		})
	}
}

// A running WinGet kander never replaces itself: ApplyUpdate refuses before any download.
func TestWingetRefusesApplyUpdate(t *testing.T) {
	asset, ok := updateAssetName(runtime.GOOS, runtime.GOARCH)
	if !ok {
		t.Skipf("no release asset for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	root, exe := wingetFixture(t, WingetPackageStable)
	stubUpdateCheck(t, "2.0.0", exe, releaseList())
	SetWingetPackageRootsForTest(t, root)
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})
	oldClient, oldRun := updateDownloadHTTPClient, runBrew
	t.Cleanup(func() { updateDownloadHTTPClient, runBrew = oldClient, oldRun })
	var requests int
	updateDownloadHTTPClient = &http.Client{Transport: updateRoundTrip(func(*http.Request) (*http.Response, error) {
		requests++
		return nil, errors.New("must not download")
	})}
	runBrew = func(context.Context, string, io.Writer, ...string) error {
		t.Error("ran brew")
		return errors.New("must not run brew")
	}
	result, err := ApplyUpdate(t.Context(), UpdateInfo{Current: "2.0.0", Version: "2.1.0", AssetName: asset, Winget: WingetPackageStable})
	if err == nil || !strings.Contains(err.Error(), "winget upgrade --id Dualface.Kander") {
		t.Fatalf("err=%v", err)
	}
	if result != (UpdateResult{}) || requests != 0 {
		t.Fatalf("result=%+v requests=%d", result, requests)
	}
}
