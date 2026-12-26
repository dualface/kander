package servicecmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	procenv "github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/servicectl"
)

func execServiceCommand(args ...string) int {
	root := command.NewRoot()
	root.AddCommand(NewCommand())
	return command.Execute(root, args)
}

func TestServiceRunRejectsInvalidInvocations(t *testing.T) {
	absLog := filepath.Join(t.TempDir(), "sub", "worker.log")
	absHome := filepath.Join(t.TempDir(), "client")
	cases := []struct {
		name string
		args []string
	}{
		{"json before flags", []string{"--json", "service", "run", "--log", absLog, "--", "worker"}},
		{"json after run", []string{"service", "run", "--json", "--log", absLog, "--", "worker"}},
		{"missing log", []string{"service", "run", "--", "worker"}},
		{"relative log", []string{"service", "run", "--log", "worker.log", "--", "worker"}},
		{"trailing slash log", []string{"service", "run", "--log", filepath.Dir(absLog) + string(filepath.Separator), "--", "worker"}},
		{"relative client home", []string{"service", "run", "--log", absLog, "--client-home", "client", "--", "worker"}},
		{"empty target", []string{"service", "run", "--log", absLog, "--"}},
		{"arbitrary command", []string{"service", "run", "--log", absLog, "--", "doctor"}},
		{"worker extra arg", []string{"service", "run", "--log", absLog, "--", "worker", "--json"}},
		{"server stop", []string{"service", "run", "--log", absLog, "--", "server", "stop"}},
		{"server without foreground", []string{"service", "run", "--log", absLog, "--", "server", "start", "--data", absHome}},
		{"server unknown flag", []string{"service", "run", "--log", absLog, "--", "server", "start", "--foreground", "--json"}},
		{"server missing flag value", []string{"service", "run", "--log", absLog, "--", "server", "start", "--foreground", "--data"}},
		{"server extra positional", []string{"service", "run", "--log", absLog, "--", "server", "start", "--foreground", "extra"}},
		{"control char in log", []string{"service", "run", "--log", absLog + "\n", "--", "worker"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if code := execServiceCommand(tc.args...); code == 0 {
				t.Fatalf("expected non-zero exit for %v", tc.args)
			}
		})
	}
}

func TestServiceRunExecutesWorkerAndServerTargets(t *testing.T) {
	base := t.TempDir()
	specialHome := filepath.Join(base, "a & b", "100% ok")
	workerLog := filepath.Join(specialHome, "worker.log")
	serverDir := filepath.Join(base, "srv & data", "50% run")
	serverLog := filepath.Join(serverDir, "server.log")

	t.Setenv(envTestServiceRunHelper, "1")
	t.Setenv(procenv.EnvManaged, "1 ")
	t.Setenv(procenv.EnvExecutionID, "exec-leak")
	t.Setenv(procenv.EnvStartOrder, "order-leak")
	t.Setenv(config.EnvClientHome, filepath.Join(base, "stale-home"))

	t.Run("worker with special client home", func(t *testing.T) {
		resultPath := filepath.Join(t.TempDir(), "report.json")
		t.Setenv(envTestServiceRunResult, resultPath)
		t.Setenv(envTestServiceRunExit, "0")
		code := execServiceCommand("service", "run", "--log", workerLog, "--client-home", specialHome, "--", "worker")
		if code != 0 {
			t.Fatalf("exit=%d want 0", code)
		}
		var rep testServiceRunReport
		raw, err := os.ReadFile(resultPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &rep); err != nil {
			t.Fatal(err)
		}
		if !rep.ManagedSet || rep.Managed != "1" {
			t.Fatalf("managed=%q set=%v want \"1\"", rep.Managed, rep.ManagedSet)
		}
		if !rep.ClientSet || rep.ClientHome != specialHome {
			t.Fatalf("client_home=%q set=%v want %q", rep.ClientHome, rep.ClientSet, specialHome)
		}
		if rep.ExecutionID != "" || rep.StartOrder != "" {
			t.Fatalf("leaked execution env: exec=%q order=%q", rep.ExecutionID, rep.StartOrder)
		}
		if !slices.Equal(rep.Args, []string{"worker"}) {
			t.Fatalf("args=%v", rep.Args)
		}
		if !samePath(rep.WorkDir, specialHome) {
			t.Fatalf("cwd=%q want %q", rep.WorkDir, specialHome)
		}
		logBytes, err := os.ReadFile(workerLog)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(logBytes), "helper-stdout-line") || !strings.Contains(string(logBytes), "helper-stderr-line") {
			t.Fatalf("log missing child output: %q", string(logBytes))
		}
	})

	t.Run("server target and non-zero exit propagation", func(t *testing.T) {
		resultPath := filepath.Join(t.TempDir(), "report.json")
		t.Setenv(envTestServiceRunResult, resultPath)
		t.Setenv(envTestServiceRunExit, "7")
		target := []string{"server", "start", "--foreground", "--data", serverDir, "--listen", "127.0.0.1:7878", "--ttl", "1m30s", "--renew", "30s"}
		args := append([]string{"service", "run", "--log", serverLog, "--"}, target...)
		code := execServiceCommand(args...)
		if code != 7 {
			t.Fatalf("exit=%d want 7", code)
		}
		var rep testServiceRunReport
		raw, err := os.ReadFile(resultPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &rep); err != nil {
			t.Fatal(err)
		}
		if !rep.ManagedSet || rep.Managed != "1" {
			t.Fatalf("managed=%q set=%v want \"1\"", rep.Managed, rep.ManagedSet)
		}
		if !slices.Equal(rep.Args, target) {
			t.Fatalf("args=%v want %v", rep.Args, target)
		}
		if !samePath(rep.WorkDir, serverDir) {
			t.Fatalf("cwd=%q want %q", rep.WorkDir, serverDir)
		}
	})
}

func TestServiceRunSharesLogForConcurrentAppendAndTrim(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "srv data")
	logPath := filepath.Join(dir, "server.log")
	readyPath := filepath.Join(t.TempDir(), "ready")
	holdPath := filepath.Join(t.TempDir(), "hold")
	if err := os.WriteFile(holdPath, []byte("hold"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	seed := strings.Repeat("old-log-line-0123456789\n", 100)
	if err := os.WriteFile(logPath, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv(envTestServiceRunHelper, "1")
	t.Setenv(envTestServiceRunReady, readyPath)
	t.Setenv(envTestServiceRunHold, holdPath)
	t.Setenv(envTestServiceRunExit, "0")

	done := make(chan int, 1)
	go func() {
		done <- runService(logPath, "", []string{"server", "start", "--foreground", "--data", dir})
	}()

	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(readyPath); err == nil {
			break
		}
		if time.Now().After(deadline) {
			_ = os.Remove(holdPath)
			t.Fatal("child helper did not signal readiness")
		}
		time.Sleep(10 * time.Millisecond)
	}

	af, err := fs.OpenAppendFile(dir, logPath)
	if err != nil {
		_ = os.Remove(holdPath)
		t.Fatalf("concurrent OpenAppendFile failed: %v", err)
	}
	if err := af.Close(); err != nil {
		_ = os.Remove(holdPath)
		t.Fatal(err)
	}

	trimmed, err := servicectl.TrimLog(dir, 256, false)
	if err != nil {
		_ = os.Remove(holdPath)
		t.Fatalf("concurrent TrimLog failed: %v", err)
	}
	if trimmed.Bytes == 0 {
		_ = os.Remove(holdPath)
		t.Fatalf("expected TrimLog to trim bytes, got %+v", trimmed)
	}

	_ = os.Remove(holdPath)
	if code := <-done; code != 0 {
		t.Fatalf("runService exit=%d want 0", code)
	}
}

func TestServiceRunFailsWhenLogCannotBeOpened(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "work")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	dirAsLog := filepath.Join(dir, "worker.log")
	if err := os.Mkdir(dirAsLog, 0o700); err != nil {
		t.Fatal(err)
	}
	if code := runService(dirAsLog, "", []string{"worker"}); code == 0 {
		t.Fatal("expected non-zero exit when log path is a directory")
	}

	if runtime.GOOS != "windows" {
		outside := filepath.Join(base, "outside.log")
		if err := os.WriteFile(outside, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		linkLog := filepath.Join(dir, "link.log")
		if err := os.Symlink(outside, linkLog); err != nil {
			t.Skip("symlink unavailable:", err)
		}
		if code := runService(linkLog, "", []string{"worker"}); code == 0 {
			t.Fatal("expected non-zero exit when log path is a symlink")
		}
	}
}
