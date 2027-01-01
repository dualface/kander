//go:build windows

package install

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestWriteBinaryOccupiedExecutableRenameAside(t *testing.T) {
	home := setupInstallHome(t)
	dest := filepath.Join(home, ".local", "bin", binaryName())
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(dest), 0o755))
	build := exec.Command("go", "build", "-o", dest, filepath.Join("testdata", "hold.go"))
	if out, err := build.CombinedOutput(); err != nil {
		t.Skipf("go build helper: %v\n%s", err, out)
	}
	old := testkit.ReadFile(t, dest)
	proc := exec.Command(dest)
	testassert.NoErr(t, proc.Start())
	defer func() {
		_ = proc.Process.Kill()
		_ = proc.Wait()
	}()
	time.Sleep(200 * time.Millisecond)
	testassert.NoErr(t, writeBinary(dest, []byte("new-bytes")))
	testassert.Eq(t, testkit.ReadFile(t, dest), "new-bytes")
	testassert.Eq(t, testkit.ReadFile(t, dest+".old"), old, "aside did not keep the occupied executable")
}

func TestWriteBinaryConsecutiveOccupiedUpgradesAndCleanup(t *testing.T) {
	home := setupInstallHome(t)
	binDir := filepath.Join(home, ".local", "bin")
	dest := filepath.Join(binDir, binaryName())
	testassert.NoErr(t, os.MkdirAll(binDir, 0o755))

	build := exec.CommandContext(t.Context(), "go", "build", "-o", dest, filepath.Join("testdata", "hold.go"))
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build helper: %v\n%s", err, out)
	}
	exeBytes, err := os.ReadFile(dest)
	testassert.NoErr(t, err)

	proc1 := exec.Command(dest)
	testassert.NoErr(t, proc1.Start())
	stopProc := func(cmd *exec.Cmd) {
		if cmd == nil || cmd.Process == nil {
			return
		}
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	defer func() { stopProc(proc1) }()
	time.Sleep(200 * time.Millisecond)

	testassert.NoErr(t, writeBinary(dest, exeBytes))
	_, err = os.Stat(dest + ".old")
	testassert.NoErr(t, err)

	proc2 := exec.Command(dest)
	testassert.NoErr(t, proc2.Start())
	defer func() { stopProc(proc2) }()
	time.Sleep(200 * time.Millisecond)

	testassert.NoErr(t, writeBinary(dest, []byte("v3-bytes")))
	testassert.Eq(t, testkit.ReadFile(t, dest), "v3-bytes")

	entries, err := os.ReadDir(binDir)
	testassert.NoErr(t, err)
	prefix := fmt.Sprintf("%s.old.%d-", filepath.Base(dest), os.Getpid())
	var fallbackPath string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), prefix) {
			fallbackPath = filepath.Join(binDir, entry.Name())
		}
	}
	testassert.True(t, fallbackPath != "", "expected unique fallback aside file in %s", binDir)

	unlocked1 := filepath.Join(binDir, "kander-server.exe.old")
	unlocked2 := filepath.Join(binDir, "kander-server.exe.old.42-1")
	testkit.WriteFile(t, unlocked1, "stale-server-1")
	testkit.WriteFile(t, unlocked2, "stale-server-2")

	staleDir := filepath.Join(binDir, "kander.exe.old.dir")
	testassert.NoErr(t, os.Mkdir(staleDir, 0o755))

	outsideDir := filepath.Join(home, "outside-junction-target")
	testassert.NoErr(t, os.MkdirAll(outsideDir, 0o755))
	outsideFile := filepath.Join(outsideDir, "keep.txt")
	testkit.WriteFile(t, outsideFile, "keep-junction")
	junctionPath := filepath.Join(binDir, "kander.exe.old.junction")
	mklink := exec.CommandContext(t.Context(), "cmd.exe", "/d", "/c", "mklink", "/J", junctionPath, outsideDir)
	if out, err := mklink.CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v\n%s", err, out)
	}
	t.Cleanup(func() { _ = os.Remove(junctionPath) })

	keepFile := filepath.Join(binDir, "unrelated.exe")
	testkit.WriteFile(t, keepFile, "keep-unrelated")

	paths := config.InstallPaths{BinDir: binDir}
	removedLocked := CleanupStaleBinary(paths)
	slices.Sort(removedLocked)
	wantUnlocked := []string{unlocked1, unlocked2}
	slices.Sort(wantUnlocked)
	testassert.DeepEq(t, removedLocked, wantUnlocked)

	_, err = os.Stat(dest + ".old")
	testassert.NoErr(t, err)
	_, err = os.Stat(fallbackPath)
	testassert.NoErr(t, err)

	stopProc(proc1)
	proc1 = nil
	stopProc(proc2)
	proc2 = nil

	removedAfterExit := CleanupStaleBinary(paths)
	slices.Sort(removedAfterExit)
	wantLocked := []string{dest + ".old", fallbackPath}
	slices.Sort(wantLocked)
	testassert.DeepEq(t, removedAfterExit, wantLocked)

	for _, gone := range []string{dest + ".old", fallbackPath, unlocked1, unlocked2} {
		_, err := os.Lstat(gone)
		testassert.True(t, errors.Is(err, os.ErrNotExist), "stale file still exists: %s", gone)
	}
	info, err := os.Lstat(staleDir)
	testassert.NoErr(t, err)
	testassert.True(t, info.IsDir())
	_, err = os.Lstat(junctionPath)
	testassert.NoErr(t, err)
	testassert.Eq(t, testkit.ReadFile(t, outsideFile), "keep-junction")
	testassert.Eq(t, testkit.ReadFile(t, keepFile), "keep-unrelated")
}

func TestDefaultHandoffWindowsSignalMaskExitAndStartError(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	code := `package main

import (
	"encoding/json"
	"os"
	"strconv"
)

func main() {
	if out := os.Getenv("KANDER_TEST_HANDOFF_ARGS_FILE"); out != "" {
		data, err := json.Marshal(os.Args)
		if err != nil {
			os.Exit(98)
		}
		if err := os.WriteFile(out, data, 0o600); err != nil {
			os.Exit(97)
		}
	}
	if len(os.Args) > 1 {
		if n, err := strconv.Atoi(os.Args[1]); err == nil {
			os.Exit(n)
		}
	}
}
`
	testassert.NoErr(t, os.WriteFile(src, []byte(code), 0o600))
	helper := filepath.Join(dir, "exit-helper.exe")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", helper, src)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build exit helper: %v\n%s", err, out)
	}

	origExit, origNotify, origStop := handoffExit, handoffSignalNotify, handoffSignalStop
	t.Cleanup(func() {
		handoffExit, handoffSignalNotify, handoffSignalStop = origExit, origNotify, origStop
	})

	runCase := func(dest string, argv []string) (exitCalled bool, exitCode int, notifyCh, stopCh chan<- os.Signal, notified []os.Signal, err error) {
		handoffExit = func(code int) {
			exitCalled = true
			exitCode = code
		}
		handoffSignalNotify = func(c chan<- os.Signal, sig ...os.Signal) {
			notifyCh = c
			notified = slices.Clone(sig)
			signal.Notify(c, sig...)
		}
		handoffSignalStop = func(c chan<- os.Signal) {
			stopCh = c
			signal.Stop(c)
		}
		err = defaultHandoff(dest, argv, os.Environ())
		return
	}

	t.Run("propagates zero exit code and masks interrupt", func(t *testing.T) {
		exitCalled, exitCode, notifyCh, stopCh, notified, err := runCase(helper, []string{helper, "0"})
		testassert.NoErr(t, err)
		testassert.True(t, exitCalled, "expected handoffExit to be called")
		testassert.Eq(t, exitCode, 0)
		testassert.DeepEq(t, notified, []os.Signal{os.Interrupt})
		testassert.True(t, notifyCh != nil && notifyCh == stopCh, "signal.Stop did not receive notified channel")
	})

	t.Run("propagates non-zero exit code", func(t *testing.T) {
		exitCalled, exitCode, notifyCh, stopCh, notified, err := runCase(helper, []string{helper, "42"})
		testassert.NoErr(t, err)
		testassert.True(t, exitCalled, "expected handoffExit to be called")
		testassert.Eq(t, exitCode, 42)
		testassert.DeepEq(t, notified, []os.Signal{os.Interrupt})
		testassert.True(t, notifyCh != nil && notifyCh == stopCh, "signal.Stop did not receive notified channel")
	})

	t.Run("preserves explicit argv[0] via HandoffProcess", func(t *testing.T) {
		argsFile := filepath.Join(dir, "args.json")
		t.Setenv("KANDER_TEST_HANDOFF_ARGS_FILE", argsFile)
		var exitCalled bool
		var exitCode int
		handoffExit = func(code int) {
			exitCalled = true
			exitCode = code
		}
		handoffSignalNotify = signal.Notify
		handoffSignalStop = signal.Stop
		err := HandoffProcess(helper, []string{"handoff-alias", "tui"}, nil)
		testassert.NoErr(t, err)
		testassert.True(t, exitCalled, "expected handoffExit to be called")
		testassert.Eq(t, exitCode, 0)
		raw, err := os.ReadFile(argsFile)
		testassert.NoErr(t, err)
		var gotArgs []string
		testassert.NoErr(t, json.Unmarshal(raw, &gotArgs))
		testassert.DeepEq(t, gotArgs, []string{"handoff-alias", "tui"})
	})

	t.Run("returns start error without exiting parent", func(t *testing.T) {
		missing := filepath.Join(dir, "missing.exe")
		exitCalled, _, notifyCh, stopCh, notified, err := runCase(missing, []string{missing})
		testassert.Err(t, err)
		testassert.False(t, exitCalled, "handoffExit must not be called when child failed to start")
		testassert.DeepEq(t, notified, []os.Signal{os.Interrupt})
		testassert.True(t, notifyCh != nil && notifyCh == stopCh, "signal.Stop did not run on start error")
	})
}
