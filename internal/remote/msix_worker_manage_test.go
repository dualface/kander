package remote

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/svcinstall"
)

type msixWorkerTestStartupAPI struct {
	state svcinstall.MSIXStartupState
}

func (a *msixWorkerTestStartupAPI) State(context.Context, string) (svcinstall.MSIXStartupState, error) {
	return a.state, nil
}

func (a *msixWorkerTestStartupAPI) Enable(context.Context, string) (svcinstall.MSIXStartupState, error) {
	a.state = svcinstall.MSIXStartupEnabled
	return a.state, nil
}

func (a *msixWorkerTestStartupAPI) Disable(context.Context, string) error {
	a.state = svcinstall.MSIXStartupDisabled
	return nil
}

func TestEnsureWorkerMSIXRoutingBackoffAndIsolation(t *testing.T) {
	base := t.TempDir()
	homeA := filepath.Join(base, "home-a")
	homeB := filepath.Join(base, "home-b")
	exe := filepath.Join(base, "kander.exe")
	for _, d := range []string{homeA, homeB} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(exe, []byte("kander"), 0o700); err != nil {
		t.Fatal(err)
	}

	var supSpawns atomic.Int32
	mgr := &svcinstall.MSIXManager{
		RootDir:           filepath.Join(base, "msix-services"),
		PackageFamilyName: func() (string, bool) { return "Kander.LocalTest_workerroute", true },
		Executable:        func() (string, error) { return exe, nil },
		DefaultClientHome: func() (string, error) { return homeA, nil },
		StartupAPI:        &msixWorkerTestStartupAPI{state: svcinstall.MSIXStartupDisabled},
		SupervisorSpawner: func(context.Context, string, svcinstall.Kind, uint64) error {
			supSpawns.Add(1)
			return nil
		},
	}
	svcinstall.UseMSIXForTest(t, mgr)
	install.SetPackagedForTest(t, true)

	var unmanagedCalls atomic.Int32
	var unmanagedExe string
	if _, err := ensureWorker(homeA, func(_ string, executable string) error {
		unmanagedCalls.Add(1)
		unmanagedExe = executable
		return nil
	}); err != nil {
		t.Fatalf("uninstalled MSIX ensureWorker failed: %v", err)
	}
	selfExe, _ := os.Executable()
	if unmanagedCalls.Load() != 1 || supSpawns.Load() != 0 || unmanagedExe != selfExe {
		t.Fatalf("uninstalled MSIX must fall back to packaged os.Executable: unmanaged=%d spawns=%d exe=%q want=%q", unmanagedCalls.Load(), supSpawns.Load(), unmanagedExe, selfExe)
	}

	if _, err := mgr.InstallWorker(t.Context(), svcinstall.MSIXWorkerConfig{
		ClientHome: homeA,
		LogPath:    filepath.Join(homeA, "worker.log"),
	}, false); err != nil {
		t.Fatal(err)
	}

	if _, err := ensureWorker(homeA, func(string, string) error {
		unmanagedCalls.Add(1)
		return nil
	}); err != nil {
		t.Fatalf("installed MSIX ensureWorker failed: %v", err)
	}
	if supSpawns.Load() != 1 || unmanagedCalls.Load() != 1 {
		t.Fatalf("installed MSIX must route through MSIXManager.StartRole: spawns=%d unmanaged=%d", supSpawns.Load(), unmanagedCalls.Load())
	}

	supLockDir := filepath.Join(base, "msix-services", "Kander.LocalTest_workerroute")
	supLockFile, err := fs.OpenLockFile(supLockDir, filepath.Join(supLockDir, "supervisor-worker.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer supLockFile.Close()
	held, locked, err := fs.TryLockExclusive(supLockFile)
	if err != nil || !locked {
		t.Fatalf("simulate active backoff supervisor lock: locked=%v err=%v", locked, err)
	}
	defer held.Unlock()

	if _, err := ensureWorker(homeA, func(string, string) error {
		unmanagedCalls.Add(1)
		return nil
	}); err != nil {
		t.Fatalf("ensureWorker during active backoff failed: %v", err)
	}
	if supSpawns.Load() != 1 || unmanagedCalls.Load() != 1 {
		t.Fatalf("ensureWorker during backoff must not spawn duplicate supervisor or unmanaged worker: spawns=%d unmanaged=%d", supSpawns.Load(), unmanagedCalls.Load())
	}

	if _, err := ensureWorker(homeB, func(string, string) error {
		unmanagedCalls.Add(1)
		return nil
	}); err != nil {
		t.Fatalf("other homeB ensureWorker failed: %v", err)
	}
	if unmanagedCalls.Load() != 2 || supSpawns.Load() != 1 {
		t.Fatalf("other KANDER_CLIENT_HOME must stay isolated and use unmanaged fallback: unmanaged=%d spawns=%d", unmanagedCalls.Load(), supSpawns.Load())
	}
}
