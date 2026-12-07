package remote

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/dualface/kander/v2/internal/install"
)

func TestDetachedWorkerExecutableHonorsHostHomebrewPolicy(t *testing.T) {
	install.RestoreHostInstallPolicyForTest(t)
	brew := install.BrewKander{Link: "/test-brew/bin/kander"}
	install.SetBrewKanderForTest(t, brew, true)
	if got, err := detachedWorkerExecutable(); err != nil || got != brew.Link {
		t.Fatalf("default executable=%q %v", got, err)
	}
	install.SetHostInstallPolicy(install.HostInstallPolicy{IgnoreHomebrewKander: true})
	want, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := detachedWorkerExecutable(); err != nil || got != want {
		t.Fatalf("host executable=%q %v, want %s", got, err, want)
	}
}

// Without a Homebrew kander, a detached worker runs the package executable of a WinGet kander
// rather than the running binary, as the worker service would.
func TestDetachedWorkerExecutablePrefersWingetKander(t *testing.T) {
	install.RestoreHostInstallPolicyForTest(t)
	install.SetBrewKanderForTest(t, install.BrewKander{}, false)
	root := t.TempDir()
	dir := filepath.Join(root, install.WingetPackageStable+"_Microsoft.Winget.Source_8wekyb3d8bbwe")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	name := "kander"
	if runtime.GOOS == "windows" {
		name = "kander.exe"
	}
	exe := filepath.Join(dir, name)
	if err := os.WriteFile(exe, []byte("fake"), 0o755); err != nil {
		t.Fatal(err)
	}
	running, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := detachedWorkerExecutable(); err != nil || got != running {
		t.Fatalf("without WinGet: %q %v, want %s", got, err, running)
	}
	install.SetWingetPackageRootsForTest(t, root)
	if got, err := detachedWorkerExecutable(); err != nil || got != exe {
		t.Fatalf("with WinGet: %q %v, want %s", got, err, exe)
	}
}
