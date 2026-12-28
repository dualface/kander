package servicecmd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	procenv "github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/svcinstall"
)

const (
	envTestMSIXChildHelper = "KANDER_TEST_MSIX_CHILD_HELPER"
	envTestMSIXCountFile   = "KANDER_TEST_MSIX_COUNT_FILE"
	envTestMSIXRecordFile  = "KANDER_TEST_MSIX_RECORD_FILE"
	envTestMSIXFailUntil   = "KANDER_TEST_MSIX_FAIL_UNTIL"
	envTestMSIXHoldFile    = "KANDER_TEST_MSIX_HOLD_FILE"
	envTestMSIXReadyFile   = "KANDER_TEST_MSIX_READY_FILE"
)

type testMSIXChildRecord struct {
	Attempt     int      `json:"attempt"`
	Args        []string `json:"args"`
	Managed     string   `json:"managed"`
	MSIXOwner   string   `json:"msix_owner"`
	ClientHome  string   `json:"client_home"`
	ExecutionID string   `json:"execution_id"`
	StartOrder  string   `json:"start_order"`
}

func runTestMSIXChildHelper() int {
	countPath := os.Getenv(envTestMSIXCountFile)
	recordPath := os.Getenv(envTestMSIXRecordFile)
	failUntil, _ := strconv.Atoi(os.Getenv(envTestMSIXFailUntil))
	holdPath := os.Getenv(envTestMSIXHoldFile)
	readyPath := os.Getenv(envTestMSIXReadyFile)

	attempt := 1
	if data, err := os.ReadFile(countPath); err == nil {
		if n, parseErr := strconv.Atoi(strings.TrimSpace(string(data))); parseErr == nil {
			attempt = n + 1
		}
	}
	_ = os.WriteFile(countPath, []byte(strconv.Itoa(attempt)), 0o600)

	rec := testMSIXChildRecord{
		Attempt:     attempt,
		Args:        os.Args[1:],
		Managed:     os.Getenv(procenv.EnvManaged),
		MSIXOwner:   os.Getenv(procenv.EnvMSIXOwner),
		ClientHome:  os.Getenv(config.EnvClientHome),
		ExecutionID: os.Getenv(procenv.EnvExecutionID),
		StartOrder:  os.Getenv(procenv.EnvStartOrder),
	}
	if raw, err := json.Marshal(rec); err == nil {
		_ = os.WriteFile(recordPath, raw, 0o600)
	}
	if attempt <= failUntil {
		return 3
	}
	if readyPath != "" {
		_ = os.WriteFile(readyPath, []byte(strconv.Itoa(os.Getpid())), 0o600)
	}
	for holdPath != "" {
		if _, err := os.Stat(holdPath); os.IsNotExist(err) {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	return 0
}

func TestMSIXHiddenCommandsRejectInvalidInvocations(t *testing.T) {
	cases := [][]string{
		{"--json", "service", "msix-startup"},
		{"service", "msix-startup", "--json"},
		{"service", "msix-startup", "extra"},
		{"--json", "service", "msix-supervise", "--role", "worker"},
		{"service", "msix-supervise", "--json", "--role", "worker"},
		{"service", "msix-supervise"},
		{"service", "msix-supervise", "--role", "unknown"},
		{"service", "msix-supervise", "--role", "worker", "extra"},
	}
	for _, args := range cases {
		if code := execServiceCommand(args...); code == 0 {
			t.Fatalf("expected non-zero exit for %v", args)
		}
	}
}

func TestMSIXInstallRequiresPackageIdentity(t *testing.T) {
	prev := packaged
	packaged = func() bool { return true }
	t.Cleanup(func() { packaged = prev })

	for _, kind := range svcinstall.Kinds {
		var notPkg *svcinstall.MSIXNotPackagedError
		opts := ServerOptions{Listen: "127.0.0.1:17878", DataDir: t.TempDir(), TTL: 90 * time.Second, Renew: 30 * time.Second}
		if _, err := Install(t.Context(), kind, opts); !errors.As(err, &notPkg) {
			t.Fatalf("%s: expected MSIXNotPackagedError, got %v", kind, err)
		}
	}
}

func TestMSIXStartupActivationDetection(t *testing.T) {
	prevPkg := packaged
	prevAct := msixStartupActivationTask
	t.Cleanup(func() {
		packaged = prevPkg
		msixStartupActivationTask = prevAct
	})

	packaged = func() bool { return false }
	msixStartupActivationTask = func() (string, bool) { return svcinstall.MSIXStartupTaskID, true }
	if IsMSIXStartupActivation() {
		t.Fatal("unpackaged process must not report MSIX startup activation")
	}

	packaged = func() bool { return true }
	msixStartupActivationTask = func() (string, bool) { return "OtherTask", true }
	if IsMSIXStartupActivation() {
		t.Fatal("mismatched TaskId must not report MSIX startup activation")
	}

	msixStartupActivationTask = func() (string, bool) { return svcinstall.MSIXStartupTaskID, true }
	if !IsMSIXStartupActivation() {
		t.Fatal("expected MSIX startup activation match")
	}
}

func TestMSIXSupervisorRealSubprocessCrashRecoveryAndCleanStop(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "msix-services")
	clientHome := filepath.Join(base, "client-home")
	logPath := filepath.Join(clientHome, "worker.log")
	countPath := filepath.Join(base, "count")
	recordPath := filepath.Join(base, "record.json")
	holdPath := filepath.Join(base, "hold")
	readyPath := filepath.Join(base, "ready")
	if err := os.WriteFile(holdPath, []byte("hold"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv(envTestMSIXChildHelper, "1")
	t.Setenv(envTestMSIXCountFile, countPath)
	t.Setenv(envTestMSIXRecordFile, recordPath)
	t.Setenv(envTestMSIXFailUntil, "2")
	t.Setenv(envTestMSIXHoldFile, holdPath)
	t.Setenv(envTestMSIXReadyFile, readyPath)
	t.Setenv(procenv.EnvExecutionID, "leaked-exec")
	t.Setenv(procenv.EnvStartOrder, "leaked-order")

	selfExe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	mgr := &svcinstall.MSIXManager{
		RootDir:           root,
		PackageFamilyName: func() (string, bool) { return "Kander.LocalTest_subproc", true },
		Executable:        func() (string, error) { return selfExe, nil },
		DefaultClientHome: func() (string, error) { return clientHome, nil },
		StartupAPI:        &noopTestStartupAPI{state: svcinstall.MSIXStartupDisabled},
		Backoff: svcinstall.MSIXBackoffPolicy{
			InitialBackoff:         20 * time.Millisecond,
			MaxBackoff:             60 * time.Millisecond,
			MaxConsecutiveFailures: 5,
			StableUptime:           time.Minute,
			ControlPollInterval:    10 * time.Millisecond,
			GracefulStopTimeout:    500 * time.Millisecond,
		},
		StopWaitTimeout: 5 * time.Second,
	}

	if _, err := mgr.InstallWorker(t.Context(), svcinstall.MSIXWorkerConfig{
		ClientHome: clientHome,
		LogPath:    logPath,
	}, false); err != nil {
		t.Fatal(err)
	}

	supDone := make(chan error, 1)
	go func() {
		supDone <- mgr.SuperviseRole(t.Context(), svcinstall.KindWorker, 0)
	}()

	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(readyPath); err == nil {
			break
		}
		if time.Now().After(deadline) {
			_ = os.Remove(holdPath)
			t.Fatal("supervised child did not recover by attempt 3")
		}
		time.Sleep(20 * time.Millisecond)
	}

	raw, err := os.ReadFile(recordPath)
	if err != nil {
		_ = os.Remove(holdPath)
		t.Fatal(err)
	}
	var rec testMSIXChildRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		_ = os.Remove(holdPath)
		t.Fatal(err)
	}
	if rec.Attempt != 3 || !slices.Equal(rec.Args, []string{"worker"}) || rec.Managed != "1" || rec.MSIXOwner != "Kander.LocalTest_subproc" || rec.ClientHome != clientHome {
		_ = os.Remove(holdPath)
		t.Fatalf("unexpected recovered child record: %+v", rec)
	}
	if rec.ExecutionID != "" || rec.StartOrder != "" {
		_ = os.Remove(holdPath)
		t.Fatalf("leaked execution environment into child: %+v", rec)
	}

	_ = os.Remove(holdPath)
	if err := <-supDone; err != nil {
		t.Fatalf("supervisor exited with error after clean exit: %v", err)
	}
	countRaw, err := os.ReadFile(countPath)
	if err != nil || strings.TrimSpace(string(countRaw)) != "3" {
		t.Fatalf("child restarted after normal exit: count=%q err=%v", string(countRaw), err)
	}
}

type noopTestStartupAPI struct {
	state svcinstall.MSIXStartupState
}

func (n *noopTestStartupAPI) State(_ context.Context, _ string) (svcinstall.MSIXStartupState, error) {
	return n.state, nil
}

func (n *noopTestStartupAPI) Enable(_ context.Context, _ string) (svcinstall.MSIXStartupState, error) {
	n.state = svcinstall.MSIXStartupEnabled
	return n.state, nil
}

func (n *noopTestStartupAPI) Disable(_ context.Context, _ string) error {
	n.state = svcinstall.MSIXStartupDisabled
	return nil
}

func TestMSIXForeignServiceRunInstanceConflictAndNoStop(t *testing.T) {
	const pfn = "Kander.LocalTest_foreign"
	stripped := serviceRunEnv([]string{"PATH=/bin", procenv.EnvMSIXOwner + "=" + pfn}, true, "")
	for _, entry := range stripped {
		if strings.HasPrefix(strings.ToUpper(entry), procenv.EnvMSIXOwner+"=") {
			t.Fatalf("serviceRunEnv leaked %s: %v", procenv.EnvMSIXOwner, stripped)
		}
	}

	t.Run("server", func(t *testing.T) {
		for _, sameDataDir := range []bool{true, false} {
			name := "same-data-dir"
			if !sameDataDir {
				name = "different-data-dir"
			}
			t.Run(name, func(t *testing.T) {
				base := t.TempDir()
				foreignData := filepath.Join(base, "foreign-data")
				msixData := foreignData
				if !sameDataDir {
					msixData = filepath.Join(base, "msix-data")
				}
				for _, d := range []string{foreignData, msixData} {
					if err := os.MkdirAll(d, 0o700); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(filepath.Join(foreignData, "admin.token"), []byte("secret-token\n"), 0o600); err != nil {
					t.Fatal(err)
				}

				var shutdownHits atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					switch r.URL.Path {
					case "/api/v1/server":
						_ = json.NewEncoder(w).Encode(api.ServerInfo{
							Version: "2.0.5",
							DataDir: foreignData,
							PID:     4242,
						})
					case "/api/v1/server/shutdown":
						shutdownHits.Add(1)
						w.WriteHeader(http.StatusOK)
						_, _ = w.Write([]byte(`{"stopped":true}`))
					default:
						http.NotFound(w, r)
					}
				}))
				defer srv.Close()

				listenAddr := strings.TrimPrefix(srv.URL, "http://")
				listenRec, err := json.Marshal(servicectl.ListenRecord{
					Listen:  listenAddr,
					PID:     4242,
					Managed: true,
				})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(foreignData, servicectl.ListenRecordName), listenRec, 0o600); err != nil {
					t.Fatal(err)
				}

				selfExe, err := os.Executable()
				if err != nil {
					t.Fatal(err)
				}
				clientHome := filepath.Join(base, "client-home")
				mgr := NewMSIXManager()
				mgr.RootDir = filepath.Join(base, "msix-services")
				mgr.PackageFamilyName = func() (string, bool) { return pfn, true }
				mgr.Executable = func() (string, error) { return selfExe, nil }
				mgr.DefaultClientHome = func() (string, error) { return clientHome, nil }
				mgr.StartupAPI = &noopTestStartupAPI{state: svcinstall.MSIXStartupDisabled}

				var spawns, childStarts int
				mgr.SupervisorSpawner = func(context.Context, string, svcinstall.Kind, uint64) error {
					spawns++
					return nil
				}
				mgr.ChildStarter = func(context.Context, svcinstall.Spec) (svcinstall.MSIXChildProcess, error) {
					childStarts++
					return nil, errors.New("unexpected child start")
				}

				cfg := svcinstall.MSIXServerConfig{
					DataDir:    msixData,
					Listen:     listenAddr,
					TTL:        "90s",
					Renew:      "30s",
					ClientHome: clientHome,
					LogPath:    filepath.Join(msixData, "server.log"),
				}

				res, installErr := mgr.InstallServer(t.Context(), cfg, true)
				var conflict *svcinstall.MSIXUnmanagedConflictError
				if !errors.As(installErr, &conflict) || conflict.PID != 4242 || res.Started || spawns != 0 {
					t.Fatalf("InstallServer(startNow=true): res=%+v spawns=%d err=%v", res, spawns, installErr)
				}

				started, startErr := mgr.StartRole(t.Context(), svcinstall.KindServer)
				if !errors.As(startErr, &conflict) || conflict.PID != 4242 || started || spawns != 0 {
					t.Fatalf("StartRole: started=%v spawns=%d err=%v", started, spawns, startErr)
				}

				supErr := mgr.SuperviseRole(t.Context(), svcinstall.KindServer, 0)
				if !errors.As(supErr, &conflict) || conflict.PID != 4242 || childStarts != 0 {
					t.Fatalf("SuperviseRole: starts=%d err=%v", childStarts, supErr)
				}

				st, inspectErr := mgr.InspectRole(t.Context(), svcinstall.KindServer)
				if inspectErr != nil || !st.Running || st.Managed || st.PID != 4242 {
					t.Fatalf("InspectRole expected Running=true Managed=false PID=4242: %+v err=%v", st, inspectErr)
				}

				stopped, stopErr := mgr.StopRole(t.Context(), svcinstall.KindServer)
				if stopErr != nil || stopped || shutdownHits.Load() != 0 {
					t.Fatalf("StopRole must not stop foreign server: stopped=%v hits=%d err=%v", stopped, shutdownHits.Load(), stopErr)
				}

				rmRes, rmErr := mgr.RemoveRole(t.Context(), svcinstall.KindServer)
				if rmErr != nil || !rmRes.Removed || rmRes.Stopped || shutdownHits.Load() != 0 {
					t.Fatalf("RemoveRole must not stop foreign server: res=%+v hits=%d err=%v", rmRes, shutdownHits.Load(), rmErr)
				}

				ownRec, err := json.Marshal(servicectl.ListenRecord{
					Listen:    listenAddr,
					PID:       4242,
					Managed:   true,
					MSIXOwner: pfn,
				})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(foreignData, servicectl.ListenRecordName), ownRec, 0o600); err != nil {
					t.Fatal(err)
				}
				if _, err := mgr.InstallServer(t.Context(), cfg, false); err != nil {
					t.Fatal(err)
				}
				ownStatus, err := mgr.InspectRole(t.Context(), svcinstall.KindServer)
				if err != nil {
					t.Fatal(err)
				}
				if sameDataDir && (!ownStatus.Running || !ownStatus.Managed || ownStatus.PID != 4242) {
					t.Fatalf("InspectRole should recognize own MSIX server with matching DataDir: %+v", ownStatus)
				}
				if !sameDataDir && (!ownStatus.Running || ownStatus.Managed) {
					t.Fatalf("InspectRole must not claim server with different DataDir: %+v", ownStatus)
				}
			})
		}
	})

	t.Run("worker", func(t *testing.T) {
		base := t.TempDir()
		clientHome := filepath.Join(base, "client-home")
		if err := os.MkdirAll(clientHome, 0o700); err != nil {
			t.Fatal(err)
		}
		lockFile, err := fs.OpenLockFile(clientHome, filepath.Join(clientHome, remote.WorkerLockName))
		if err != nil {
			t.Fatal(err)
		}
		defer lockFile.Close()
		lock, locked, err := fs.TryLockExclusive(lockFile)
		if err != nil || !locked {
			t.Fatalf("failed to lock worker: locked=%v err=%v", locked, err)
		}
		defer lock.Unlock()

		if err := remote.WriteWorkerRecord(clientHome, remote.WorkerRecord{
			Version:   "2.0.5",
			PID:       4243,
			Managed:   true,
			StartedAt: time.Now().UTC(),
		}); err != nil {
			t.Fatal(err)
		}

		selfExe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		mgr := NewMSIXManager()
		mgr.RootDir = filepath.Join(base, "msix-services")
		mgr.PackageFamilyName = func() (string, bool) { return pfn, true }
		mgr.Executable = func() (string, error) { return selfExe, nil }
		mgr.DefaultClientHome = func() (string, error) { return clientHome, nil }
		mgr.StartupAPI = &noopTestStartupAPI{state: svcinstall.MSIXStartupDisabled}

		var spawns, childStarts int
		mgr.SupervisorSpawner = func(context.Context, string, svcinstall.Kind, uint64) error {
			spawns++
			return nil
		}
		mgr.ChildStarter = func(context.Context, svcinstall.Spec) (svcinstall.MSIXChildProcess, error) {
			childStarts++
			return nil, errors.New("unexpected child start")
		}

		cfg := svcinstall.MSIXWorkerConfig{
			ClientHome: clientHome,
			LogPath:    filepath.Join(clientHome, "worker.log"),
		}

		res, installErr := mgr.InstallWorker(t.Context(), cfg, true)
		var conflict *svcinstall.MSIXUnmanagedConflictError
		if !errors.As(installErr, &conflict) || conflict.PID != 4243 || res.Started || spawns != 0 {
			t.Fatalf("InstallWorker(startNow=true): res=%+v spawns=%d err=%v", res, spawns, installErr)
		}

		started, startErr := mgr.StartRole(t.Context(), svcinstall.KindWorker)
		if !errors.As(startErr, &conflict) || conflict.PID != 4243 || started || spawns != 0 {
			t.Fatalf("StartRole: started=%v spawns=%d err=%v", started, spawns, startErr)
		}

		supErr := mgr.SuperviseRole(t.Context(), svcinstall.KindWorker, 0)
		if !errors.As(supErr, &conflict) || conflict.PID != 4243 || childStarts != 0 {
			t.Fatalf("SuperviseRole: starts=%d err=%v", childStarts, supErr)
		}

		st, inspectErr := mgr.InspectRole(t.Context(), svcinstall.KindWorker)
		if inspectErr != nil || !st.Running || st.Managed || st.PID != 4243 {
			t.Fatalf("InspectRole expected Running=true Managed=false PID=4243: %+v err=%v", st, inspectErr)
		}

		stopped, stopErr := mgr.StopRole(t.Context(), svcinstall.KindWorker)
		if stopErr != nil || stopped {
			t.Fatalf("StopRole must not stop foreign worker: stopped=%v err=%v", stopped, stopErr)
		}
		if _, found, err := remote.ReadWorkerStopRequest(clientHome); err != nil || found {
			t.Fatalf("StopRole must not write worker.stop for foreign worker: found=%v err=%v", found, err)
		}

		rmRes, rmErr := mgr.RemoveRole(t.Context(), svcinstall.KindWorker)
		if rmErr != nil || !rmRes.Removed || rmRes.Stopped {
			t.Fatalf("RemoveRole must not stop foreign worker: res=%+v err=%v", rmRes, rmErr)
		}
		if _, found, err := remote.ReadWorkerStopRequest(clientHome); err != nil || found {
			t.Fatalf("RemoveRole must not write worker.stop for foreign worker: found=%v err=%v", found, err)
		}

		if err := remote.WriteWorkerRecord(clientHome, remote.WorkerRecord{
			Version:   "2.0.5",
			PID:       4243,
			Managed:   true,
			MSIXOwner: pfn,
			StartedAt: time.Now().UTC(),
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := mgr.InstallWorker(t.Context(), cfg, false); err != nil {
			t.Fatal(err)
		}
		ownStatus, err := mgr.InspectRole(t.Context(), svcinstall.KindWorker)
		if err != nil || !ownStatus.Running || !ownStatus.Managed || ownStatus.PID != 4243 {
			t.Fatalf("InspectRole should recognize own MSIX worker: %+v err=%v", ownStatus, err)
		}
	})
}
