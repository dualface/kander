//go:build windows

package servicecmd

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
	procenv "github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/svcinstall"
)

func startConhostHeadless(t *testing.T, conhost, args string, env []string) (*exec.Cmd, func()) {
	t.Helper()
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(conhost)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine: syscall.EscapeArg(conhost) + " " + args,
	}
	cmd.Stdin = pr
	cmd.Env = env
	if err := cmd.Start(); err != nil {
		_ = pr.Close()
		_ = pw.Close()
		t.Fatal(err)
	}
	_ = pr.Close()
	return cmd, func() { _ = pw.Close() }
}

func TestConhostHeadlessServiceRunPreservesManagedEnvAndSharesLog(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	specialHome := filepath.Join(base, "a & b", "100% ok")
	workerLog := filepath.Join(specialHome, "worker.log")
	resultPath := filepath.Join(base, "report.json")
	readyPath := filepath.Join(base, "ready")
	holdPath := filepath.Join(base, "hold")
	if err := os.WriteFile(holdPath, []byte("hold"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(specialHome, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(workerLog, []byte(strings.Repeat("seed-line-0123456789\n", 80)), 0o600); err != nil {
		t.Fatal(err)
	}

	args := svcinstall.WindowsTaskArguments(svcinstall.Spec{
		Kind:       svcinstall.KindWorker,
		Executable: exe,
		Args:       []string{"worker"},
		ClientHome: specialHome,
		WorkDir:    specialHome,
		LogPath:    workerLog,
	})
	conhost := filepath.Join(os.Getenv("SystemRoot"), "System32", "conhost.exe")
	cmd, cleanup := startConhostHeadless(t, conhost, args, append(os.Environ(),
		envTestServiceRunHelper+"=1",
		envTestServiceRunResult+"="+resultPath,
		envTestServiceRunReady+"="+readyPath,
		envTestServiceRunHold+"="+holdPath,
		envTestServiceRunExit+"=0",
		procenv.EnvManaged+"=1 ",
	))
	defer cleanup()

	deadline := time.Now().Add(15 * time.Second)
	for {
		if _, err := os.Stat(readyPath); err == nil {
			break
		}
		if time.Now().After(deadline) {
			_ = os.Remove(holdPath)
			_ = cmd.Process.Kill()
			t.Fatal("conhost child helper did not become ready")
		}
		time.Sleep(20 * time.Millisecond)
	}

	af, err := fs.OpenAppendFile(specialHome, workerLog)
	if err != nil {
		_ = os.Remove(holdPath)
		_ = cmd.Wait()
		t.Fatalf("concurrent OpenAppendFile on Windows failed: %v", err)
	}
	_ = af.Close()

	_ = os.Remove(holdPath)
	if err := cmd.Wait(); err != nil {
		t.Fatalf("conhost service run failed: %v", err)
	}

	raw, err := os.ReadFile(resultPath)
	if err != nil {
		t.Fatal(err)
	}
	var rep testServiceRunReport
	if err := json.Unmarshal(raw, &rep); err != nil {
		t.Fatal(err)
	}
	if !rep.ManagedSet || rep.Managed != "1" {
		t.Fatalf("managed=%q set=%v want \"1\"", rep.Managed, rep.ManagedSet)
	}
	if !rep.ClientSet || rep.ClientHome != specialHome {
		t.Fatalf("client_home=%q set=%v want %q", rep.ClientHome, rep.ClientSet, specialHome)
	}
	if !slices.Equal(rep.Args, []string{"worker"}) {
		t.Fatalf("args=%v", rep.Args)
	}

	serverDir := filepath.Join(base, "srv & dir", "50% ok")
	serverLog := filepath.Join(serverDir, "server.log")
	serverResult := filepath.Join(base, "server-report.json")
	serverReady := filepath.Join(base, "server-ready")
	serverHold := filepath.Join(base, "server-hold")
	if err := os.WriteFile(serverHold, []byte("hold"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(serverDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(serverLog, []byte(strings.Repeat("server-seed-0123456789\n", 80)), 0o600); err != nil {
		t.Fatal(err)
	}
	serverTarget := []string{"server", "start", "--foreground", "--data", serverDir, "--listen", "127.0.0.1:7878", "--ttl", "1m30s", "--renew", "30s"}
	serverArgs := svcinstall.WindowsTaskArguments(svcinstall.Spec{
		Kind:       svcinstall.KindServer,
		Executable: exe,
		Args:       serverTarget,
		ClientHome: specialHome,
		WorkDir:    serverDir,
		LogPath:    serverLog,
	})
	srvCmd, srvCleanup := startConhostHeadless(t, conhost, serverArgs, append(os.Environ(),
		envTestServiceRunHelper+"=1",
		envTestServiceRunResult+"="+serverResult,
		envTestServiceRunReady+"="+serverReady,
		envTestServiceRunHold+"="+serverHold,
		envTestServiceRunExit+"=0",
	))
	defer srvCleanup()
	deadline = time.Now().Add(15 * time.Second)
	for {
		if _, err := os.Stat(serverReady); err == nil {
			break
		}
		if time.Now().After(deadline) {
			_ = os.Remove(serverHold)
			_ = srvCmd.Process.Kill()
			t.Fatal("conhost server helper did not become ready")
		}
		time.Sleep(20 * time.Millisecond)
	}
	trimmed, err := servicectl.TrimLog(serverDir, 256, false)
	if err != nil {
		_ = os.Remove(serverHold)
		_ = srvCmd.Wait()
		t.Fatalf("concurrent TrimLog on Windows failed: %v", err)
	}
	if trimmed.Bytes == 0 {
		_ = os.Remove(serverHold)
		_ = srvCmd.Wait()
		t.Fatalf("expected TrimLog to trim bytes: %+v", trimmed)
	}
	_ = os.Remove(serverHold)
	if err := srvCmd.Wait(); err != nil {
		t.Fatalf("conhost server service run failed: %v", err)
	}
	raw, err = os.ReadFile(serverResult)
	if err != nil {
		t.Fatal(err)
	}
	rep = testServiceRunReport{}
	if err := json.Unmarshal(raw, &rep); err != nil {
		t.Fatal(err)
	}
	if !rep.ManagedSet || rep.Managed != "1" {
		t.Fatalf("server managed=%q set=%v want \"1\"", rep.Managed, rep.ManagedSet)
	}
	if !rep.ClientSet || rep.ClientHome != specialHome {
		t.Fatalf("server client_home=%q set=%v want %q", rep.ClientHome, rep.ClientSet, specialHome)
	}
	if !slices.Equal(rep.Args, serverTarget) {
		t.Fatalf("server args=%v want %v", rep.Args, serverTarget)
	}
}

func TestLoginTaskLaunchesManagedChild(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(envTestServiceRunHelper, "1")
	oldExe, oldGlobal := serviceRunExecutable, globalEntry
	t.Cleanup(func() { serviceRunExecutable, globalEntry = oldExe, oldGlobal })
	serviceRunExecutable = func() (string, error) { return filepath.Join(t.TempDir(), "installer.exe"), nil }
	globalEntry = func() (string, error) { return exe, nil }
	for _, k := range svcinstall.Kinds {
		t.Run(string(k), func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "A & B")
			ready, result := filepath.Join(dir, "ready"), filepath.Join(dir, "result")
			t.Setenv(envTestServiceRunReady, ready)
			t.Setenv(envTestServiceRunResult, result)
			args := []string{string(k)}
			if k == svcinstall.KindServer {
				args = append(args, "start", "--foreground", "--listen", "127.0.0.1:9876", "--data", dir)
			}
			inst := svcinstall.Installed{Managed: true, Manager: svcinstall.LoginManager, Spec: svcinstall.Spec{Executable: exe, Kind: k, Args: args, ClientHome: dir, LogPath: filepath.Join(dir, string(k)+".log")}}
			if code := runLogin(k, inst, false); code != 0 {
				t.Fatalf("login exit %d", code)
			}
			deadline := time.Now().Add(10 * time.Second)
			for {
				if _, err := os.Stat(ready); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("child did not signal readiness")
				}
				time.Sleep(20 * time.Millisecond)
			}
			data, err := os.ReadFile(result)
			if err != nil {
				t.Fatal(err)
			}
			var r testServiceRunReport
			if err := json.Unmarshal(data, &r); err != nil {
				t.Fatal(err)
			}
			if r.Managed != "1" || r.ClientHome != dir || !slices.Equal(r.Args, args) || !strings.EqualFold(r.WorkDir, dir) {
				t.Fatalf("child %+v", r)
			}
		})
	}
}

func TestLoginTaskCheckRejectsDifferentInstallationBeforeLaunch(t *testing.T) {
	dir := t.TempDir()
	oldExe, oldGlobal := serviceRunExecutable, globalEntry
	t.Cleanup(func() { serviceRunExecutable, globalEntry = oldExe, oldGlobal })
	serviceRunExecutable = func() (string, error) { return filepath.Join(dir, "other.exe"), nil }
	globalEntry = serviceRunExecutable
	k := svcinstall.KindServer
	spec := svcinstall.Spec{Kind: k, Executable: filepath.Join(dir, "original.exe"), LogPath: filepath.Join(dir, "logs", "server.log"), Args: []string{"server", "start", "--foreground"}}
	inst := svcinstall.Installed{Kind: k, Manager: svcinstall.LoginManager, Managed: true, Spec: spec}
	if runLogin(k, inst, true) == 0 {
		t.Fatal("different installation passed preflight")
	}
	globalEntry = func() (string, error) { return spec.Executable, nil }
	if runLogin(k, inst, true) != 0 {
		t.Fatal("registered entry failed preflight")
	}
	if _, err := os.Stat(filepath.Dir(spec.LogPath)); !os.IsNotExist(err) {
		t.Fatalf("preflight touched log directory: %v", err)
	}
}
