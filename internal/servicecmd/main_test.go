package servicecmd

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	procenv "github.com/dualface/kander/v2/internal/process"
)

const (
	envTestServiceRunHelper = "KANDER_TEST_SERVICE_RUN_HELPER"
	envTestServiceRunResult = "KANDER_TEST_SERVICE_RUN_RESULT"
	envTestServiceRunExit   = "KANDER_TEST_SERVICE_RUN_EXIT"
	envTestServiceRunReady  = "KANDER_TEST_SERVICE_RUN_READY"
	envTestServiceRunHold   = "KANDER_TEST_SERVICE_RUN_HOLD"
)

type testServiceRunReport struct {
	Args        []string `json:"args"`
	Managed     string   `json:"managed"`
	ManagedSet  bool     `json:"managed_set"`
	ClientHome  string   `json:"client_home"`
	ClientSet   bool     `json:"client_set"`
	ExecutionID string   `json:"execution_id"`
	StartOrder  string   `json:"start_order"`
	WorkDir     string   `json:"work_dir"`
}

func TestMain(m *testing.M) {
	if os.Getenv(envTestMSIXChildHelper) == "1" {
		os.Exit(runTestMSIXChildHelper())
	}
	if os.Getenv(envTestServiceRunHelper) == "1" {
		os.Exit(runTestServiceHelper())
	}
	langtest.Clear()
	os.Exit(m.Run())
}

func runTestServiceHelper() int {
	if len(os.Args) > 1 && os.Args[1] == "service" {
		root := command.NewRoot()
		root.AddCommand(NewCommand())
		return command.Execute(root, os.Args[1:])
	}
	cwd, _ := os.Getwd()
	managed, managedSet := os.LookupEnv(procenv.EnvManaged)
	clientHome, clientSet := os.LookupEnv(config.EnvClientHome)
	report := testServiceRunReport{
		Args:        append([]string(nil), os.Args[1:]...),
		Managed:     managed,
		ManagedSet:  managedSet,
		ClientHome:  clientHome,
		ClientSet:   clientSet,
		ExecutionID: os.Getenv(procenv.EnvExecutionID),
		StartOrder:  os.Getenv(procenv.EnvStartOrder),
		WorkDir:     cwd,
	}
	fmt.Fprintln(os.Stdout, "helper-stdout-line")
	fmt.Fprintln(os.Stderr, "helper-stderr-line")
	if resultPath := os.Getenv(envTestServiceRunResult); resultPath != "" {
		data, err := json.Marshal(report)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 99
		}
		if err := os.WriteFile(resultPath, data, 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 99
		}
	}
	if readyPath := os.Getenv(envTestServiceRunReady); readyPath != "" {
		_ = os.WriteFile(readyPath, []byte("ready"), 0o600)
	}
	if holdPath := os.Getenv(envTestServiceRunHold); holdPath != "" {
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(holdPath); os.IsNotExist(err) {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if raw := os.Getenv(envTestServiceRunExit); raw != "" {
		if code, err := strconv.Atoi(raw); err == nil {
			return code
		}
	}
	return 0
}
