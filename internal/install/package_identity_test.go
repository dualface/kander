package install

import (
	"errors"
	"runtime"
	"testing"
)

// stubPackaged makes the process look like a Microsoft Store install.
func stubPackaged(t *testing.T, value bool) {
	t.Helper()
	previous := packaged
	packaged = func() bool { return value }
	t.Cleanup(func() { packaged = previous })
}

func TestPackagedIsFalseForTestProcess(t *testing.T) {
	// go test binaries never carry MSIX package identity on any platform.
	if Packaged() {
		t.Fatalf("Packaged() = true on %s test process", runtime.GOOS)
	}
}

func TestStoreInstallSkipsStartupCopy(t *testing.T) {
	previousInteractive := startupInteractive
	startupInteractive = func() error { return nil }
	t.Cleanup(func() { startupInteractive = previousInteractive })
	t.Setenv(EnvSkipInstall, "")
	previousLookup, previousConfirm := lookupExecutable, confirmCopy
	t.Cleanup(func() { lookupExecutable, confirmCopy = previousLookup, previousConfirm })
	var lookups int
	lookupExecutable = func() (string, error) {
		lookups++
		return "", errors.New("lookup stopped by test")
	}
	confirmCopy = func(pathCheck, string) (bool, error) {
		t.Fatal("store install asked to copy")
		return false, nil
	}

	// Control: without package identity the startup copy goes on to resolve
	// the running executable, so the zero count below comes from the gate.
	stubPackaged(t, false)
	CheckStartupCopy()
	if lookups == 0 {
		t.Fatal("unpackaged startup copy never resolved the executable")
	}

	lookups = 0
	stubPackaged(t, true)
	if handled, code := CheckStartupCopy(); handled || code != 0 || lookups != 0 {
		t.Fatalf("handled=%v code=%d lookups=%d", handled, code, lookups)
	}
}

func TestStoreInstallGlobalDefaultsDoNotCopy(t *testing.T) {
	source := stubBinary(t)
	mockCurrentBinary(t, source)
	// A mismatched PATH copies for an ordinary install; see
	// TestGlobalInstallDefaultsCopyAndDeleteWithoutPrompt.
	t.Setenv("PATH", t.TempDir())
	stubPackaged(t, true)
	req := InstallRequest()
	if req.CopyBinary || !req.DeleteLegacy {
		t.Fatalf("copy=%v delete=%v", req.CopyBinary, req.DeleteLegacy)
	}
}
