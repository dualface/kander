//go:build unix

package hooks

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
)

func TestExecDriverTimeoutKillsGrandchildProcessGroup(t *testing.T) {
	ctx := t.Context()
	defDir := t.TempDir()
	pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
	helperName := copyTestBinaryToDefDir(t, defDir, "tree-helper")

	baseEnv := []string{
		"PATH=" + os.Getenv("PATH"),
		execHelperModeEnv + "=spawn-grandchild",
	}
	driver := NewExecDriver(ExecDriverOptions{BaseEnv: func() []string { return baseEnv }})
	def := Definition{
		Name:          "timeout-tree",
		Mode:          ModeExec,
		DefinitionDir: defDir,
		Exec: &ExecConfig{
			Command: []string{"{def_dir}/" + helperName, pidFile},
			Timeout: "1s",
		},
	}
	ev := api.Event{EventID: "ep1:9", Seq: 9, Type: api.EventTypeTaskMoved}

	res := driver.Deliver(ctx, def, DeliveryInput{DeliveryID: 9, Attempt: 1, MaxAttempts: 1, Event: ev})
	if res.Succeeded || res.Retryable || !strings.Contains(res.Error, "timed out") {
		t.Fatalf("timeout result = %+v, want timed out & non-retryable", res)
	}

	rawPID, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("grandchild pid file was not written before timeout: %v", err)
	}
	grandPID, err := strconv.Atoi(strings.TrimSpace(string(rawPID)))
	if err != nil || grandPID <= 0 {
		t.Fatalf("invalid grandchild pid %q: %v", string(rawPID), err)
	}

	// Poll briefly for OS reaping; grandchild in the killed process group must be gone.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(grandPID, 0); err == syscall.ESRCH {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = syscall.Kill(grandPID, syscall.SIGKILL)
	t.Fatalf("grandchild process %d survived process-group timeout termination", grandPID)
}
