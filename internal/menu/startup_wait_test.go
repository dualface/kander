package menu

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/servicecmd"
	"github.com/dualface/kander/v2/internal/svcinstall"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestSetupServicesGivesWorkerFreshBudgetAfterSlowServerInstall(t *testing.T) {
	isolatedMenuHome(t)
	oldTimeout := serviceStepTimeout
	oldAvailable := serviceManagerAvailable
	oldLookup := lookupService
	oldInstall := installService
	oldReadServer := readServerProcess
	oldReadWorker := readWorkerProcess
	t.Cleanup(func() {
		serviceStepTimeout = oldTimeout
		serviceManagerAvailable = oldAvailable
		lookupService = oldLookup
		installService = oldInstall
		readServerProcess = oldReadServer
		readWorkerProcess = oldReadWorker
	})

	serviceStepTimeout = 60 * time.Millisecond
	serviceManagerAvailable = func(context.Context) error { return nil }
	lookupService = func(context.Context, svcinstall.Kind) (svcinstall.Installed, bool, error) {
		return svcinstall.Installed{}, false, nil
	}
	readServerProcess = func(string) processVersion { return processVersion{} }
	readWorkerProcess = func() processVersion { return processVersion{} }

	var (
		mu              sync.Mutex
		serverProgress  bool
		workerCtxErr    error
		workerCalled    bool
		serverElapsedOK bool
	)
	installService = func(ctx context.Context, kind svcinstall.Kind, opts servicecmd.ServerOptions) (servicecmd.InstallResult, error) {
		if kind == svcinstall.KindServer {
			time.Sleep(90 * time.Millisecond)
			mu.Lock()
			serverProgress = opts.Progress != nil
			serverElapsedOK = ctx.Err() != nil
			mu.Unlock()
			return servicecmd.InstallResult{Service: string(kind)}, nil
		}
		mu.Lock()
		workerCalled = true
		workerCtxErr = ctx.Err()
		mu.Unlock()
		return servicecmd.InstallResult{Service: string(kind)}, nil
	}

	var res SetupResult
	outcomes := setupServicesWith(ServerChoice{Mode: ServerModeLocal, URL: "http://127.0.0.1:7979", Listen: "127.0.0.1:7979"}, false, &res)
	testassert.Eq(t, len(outcomes), 2, "expected server and worker outcomes")
	testassert.NoErr(t, outcomes[0].Err)
	testassert.NoErr(t, outcomes[1].Err)
	testassert.True(t, serverElapsedOK, "server install should have outlived single step timeout")
	testassert.True(t, serverProgress, "non-quiet setup should attach startup progress display")
	testassert.True(t, workerCalled, "worker install should run after slow server install")
	testassert.Nil(t, workerCtxErr, "worker step must get a fresh non-expired context")
}

func TestSetupServicesQuietProgressSuppressesStderrProgress(t *testing.T) {
	isolatedMenuHome(t)
	oldAvailable := serviceManagerAvailable
	oldLookup := lookupService
	oldInstall := installService
	oldReadServer := readServerProcess
	oldReadWorker := readWorkerProcess
	t.Cleanup(func() {
		serviceManagerAvailable = oldAvailable
		lookupService = oldLookup
		installService = oldInstall
		readServerProcess = oldReadServer
		readWorkerProcess = oldReadWorker
	})

	serviceManagerAvailable = func(context.Context) error { return nil }
	lookupService = func(context.Context, svcinstall.Kind) (svcinstall.Installed, bool, error) {
		return svcinstall.Installed{}, false, nil
	}
	readServerProcess = func(string) processVersion { return processVersion{} }
	readWorkerProcess = func() processVersion { return processVersion{} }

	var gotProgress bool
	installService = func(_ context.Context, kind svcinstall.Kind, opts servicecmd.ServerOptions) (servicecmd.InstallResult, error) {
		if kind == svcinstall.KindServer {
			gotProgress = opts.Progress != nil
		}
		return servicecmd.InstallResult{Service: string(kind)}, nil
	}

	var res SetupResult
	outcomes := setupServicesWith(ServerChoice{Mode: ServerModeLocal, URL: "http://127.0.0.1:7979", Listen: "127.0.0.1:7979"}, true, &res)
	testassert.Eq(t, len(outcomes), 2, "expected server and worker outcomes")
	testassert.False(t, gotProgress, "quietProgress (TUI DoctorReport) must not attach stderr progress display")
}
