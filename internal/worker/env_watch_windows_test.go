//go:build windows

package worker

import (
	"context"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// The registration outlives the thread that made it, and the watcher ends with its context.
func TestRegistryWatcherIsThreadAgnosticAndStops(t *testing.T) {
	if registryNotifyFilter&windows.REG_NOTIFY_THREAD_AGNOSTIC == 0 {
		t.Fatal("the registry notification is tied to its thread")
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- watchRegistryEnvironment(ctx, func() {}) }()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("watcher: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the watcher did not stop")
	}
}
