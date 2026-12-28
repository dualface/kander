package servicecmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	procenv "github.com/dualface/kander/v2/internal/process"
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

func TestMSIXInstallCommandStillRefusesStoreInstalls(t *testing.T) {
	prev := packaged
	packaged = func() bool { return true }
	t.Cleanup(func() { packaged = prev })

	for _, kind := range svcinstall.Kinds {
		if _, err := spec(kind, ServerOptions{}); err == nil || !strings.Contains(err.Error(), config.Text("service.msix_refused")) {
			t.Fatalf("%s: expected service.msix_refused, got %v", kind, err)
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
	if rec.Attempt != 3 || !slices.Equal(rec.Args, []string{"worker"}) || rec.Managed != "1" || rec.ClientHome != clientHome {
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
