//go:build windows

package worker

import (
	"context"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"golang.org/x/sys/windows"
)

// The registration outlives the thread that made it, and the watcher ends with its context.
func TestRegistryWatcherIsThreadAgnosticAndStops(t *testing.T) {
	testassert.NotEq(t, registryNotifyFilter&windows.REG_NOTIFY_THREAD_AGNOSTIC, 0, "the registry notification is tied to its thread")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- watchRegistryEnvironment(ctx, func() {}) }()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		testassert.NoErr(t, err, "watcher")
	case <-time.After(5 * time.Second):
		t.Fatal("the watcher did not stop")
	}
}

// TestWriteExecutableWaitsForABusyHandle pins the race behind the intermittent
// "Access is denied" of the replacement helper: the worker opens the
// executable without sharing DELETE, and a rename that lands in that window is
// refused until the handle closes.
//
// The test runs in a synctest bubble so the release is tied to the helper's
// own wait. The fake clock moves only while every goroutine of the bubble is
// blocked, and file system calls do not move it, so the first rename always
// meets the open handle at time zero. The handle closes 100ms of fake time
// later, between two retries of internal/fs, and a helper that does not wait
// for it fails.
func TestWriteExecutableWaitsForABusyHandle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &rig{harness: &harness{t: t}}
		r.exe = filepath.Join(t.TempDir(), "kander")
		r.writeExecutable("v1")
		handle, err := windows.CreateFile(
			windows.StringToUTF16Ptr(r.exe),
			windows.GENERIC_READ,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
			nil,
			windows.OPEN_EXISTING,
			windows.FILE_ATTRIBUTE_NORMAL,
			0,
		)
		testassert.NoErr(t, err)
		go func() {
			time.Sleep(100 * time.Millisecond)
			testassert.CheckNoErr(t, windows.CloseHandle(handle))
		}()
		started := time.Now()
		r.writeExecutable("v2")
		waited := time.Since(started)
		testassert.False(t, waited < 100*time.Millisecond, "the replacement returned after %v, before the handle closed", waited)
		got := []byte(testkit.ReadFile(t, r.exe))
		testassert.Eq(t, string(got), "v2")
	})
}
