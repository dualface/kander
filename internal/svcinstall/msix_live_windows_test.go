//go:build windows

package svcinstall

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/process"
)

var flagMSIXLiveOut = flag.String("msix-live-out", "", "")

func TestMSIXLiveWindowsStartupTaskTransitions(t *testing.T) {
	if os.Getenv("KANDER_MSIX_LIVE_TEST") != "1" && *flagMSIXLiveOut == "" {
		t.Skip("set KANDER_MSIX_LIVE_TEST=1 or -msix-live-out inside an installed Kander.LocalTest MSIX package to run live StartupTask test")
	}
	var lines []string
	record := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		lines = append(lines, msg)
		t.Log(msg)
	}
	defer func() {
		if *flagMSIXLiveOut != "" {
			status := "PASS"
			if t.Failed() {
				status = "FAIL"
			}
			lines = append(lines, "STATUS="+status)
			_ = os.WriteFile(*flagMSIXLiveOut, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
		}
	}()

	if !process.Packaged() {
		record("ERROR: process.Packaged() is false")
		t.Fatal("process.Packaged() is false; must run inside MSIX package identity")
	}
	pfn, ok := process.PackageFamilyName()
	if !ok || pfn == "" {
		record("ERROR: process.PackageFamilyName() returned empty")
		t.Fatal("process.PackageFamilyName() returned empty")
	}
	fullName, _ := process.PackageFullName()
	record("PACKAGED=true PFN=%s FULL_NAME=%s", pfn, fullName)

	exe, err := os.Executable()
	if err != nil {
		record("ERROR: os.Executable: %v", err)
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "msix-services")
	clientHome := filepath.Join(t.TempDir(), "client")
	serverData := filepath.Join(t.TempDir(), "server")

	mgr := &MSIXManager{
		RootDir:           root,
		DefaultClientHome: func() (string, error) { return clientHome, nil },
		Executable:        func() (string, error) { return exe, nil },
	}
	ctx := t.Context()

	api := defaultMSIXStartupAPI()
	initialState, err := api.State(ctx, MSIXStartupTaskID)
	if err != nil {
		record("ERROR: initial StartupTask.State: %v", err)
		t.Fatalf("initial StartupTask.State failed: %v", err)
	}
	record("STATE_INITIAL=%s", initialState)
	if initialState != MSIXStartupDisabled {
		record("ERROR: expected initial disabled, got %s", initialState)
		t.Fatalf("expected initial StartupTask state disabled, got %s", initialState)
	}

	srvCfg := MSIXServerConfig{
		DataDir:    serverData,
		Listen:     "127.0.0.1:19878",
		TTL:        "1m30s",
		Renew:      "30s",
		ClientHome: clientHome,
		LogPath:    filepath.Join(serverData, "server.log"),
	}
	wrkCfg := MSIXWorkerConfig{
		ClientHome: clientHome,
		LogPath:    filepath.Join(clientHome, "worker.log"),
	}

	t.Cleanup(func() {
		_, _ = mgr.RemoveRole(ctx, KindServer)
		_, _ = mgr.RemoveRole(ctx, KindWorker)
	})

	resSrv, err := mgr.InstallServer(ctx, srvCfg, false)
	if err != nil {
		record("ERROR: InstallServer: %v", err)
		t.Fatalf("InstallServer failed: %v", err)
	}
	record("AFTER_INSTALL_SERVER=%s SYNCED=%v", resSrv.StartupState, resSrv.StartupSynced)
	if resSrv.StartupState != MSIXStartupEnabled || !resSrv.StartupSynced {
		t.Fatalf("expected enabled after InstallServer, got %+v", resSrv)
	}

	resWrk, err := mgr.InstallWorker(ctx, wrkCfg, false)
	if err != nil {
		record("ERROR: InstallWorker: %v", err)
		t.Fatalf("InstallWorker failed: %v", err)
	}
	record("AFTER_INSTALL_WORKER=%s SYNCED=%v", resWrk.StartupState, resWrk.StartupSynced)
	if resWrk.StartupState != MSIXStartupEnabled || !resWrk.StartupSynced {
		t.Fatalf("expected enabled after InstallWorker, got %+v", resWrk)
	}

	rmSrv, err := mgr.RemoveRole(ctx, KindServer)
	if err != nil {
		record("ERROR: RemoveRole(server): %v", err)
		t.Fatalf("RemoveRole(server) failed: %v", err)
	}
	record("AFTER_REMOVE_SERVER=%s OTHER_ACTIVE=%v", rmSrv.StartupState, rmSrv.OtherRoleActive)
	if !rmSrv.OtherRoleActive || rmSrv.StartupState != MSIXStartupEnabled {
		t.Fatalf("expected StartupTask still enabled while worker active: %+v", rmSrv)
	}

	rmWrk, err := mgr.RemoveRole(ctx, KindWorker)
	if err != nil {
		record("ERROR: RemoveRole(worker): %v", err)
		t.Fatalf("RemoveRole(worker) failed: %v", err)
	}
	record("AFTER_REMOVE_WORKER=%s OTHER_ACTIVE=%v SYNCED=%v", rmWrk.StartupState, rmWrk.OtherRoleActive, rmWrk.StartupSynced)
	if rmWrk.OtherRoleActive || rmWrk.StartupState != MSIXStartupDisabled || !rmWrk.StartupSynced {
		t.Fatalf("expected disabled after removing last role: %+v", rmWrk)
	}

	finalState, err := api.State(ctx, MSIXStartupTaskID)
	if err != nil || finalState != MSIXStartupDisabled {
		record("ERROR: final state=%s err=%v", finalState, err)
		t.Fatalf("final StartupTask state=%s err=%v", finalState, err)
	}
	record("STATE_FINAL=%s", finalState)
}
