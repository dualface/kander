package servicecmd

import (
	"testing"
	"time"
)

// SetReadyTimeoutForTest shortens the service readiness wait for t.
// Tests using it must not run in parallel.
func SetReadyTimeoutForTest(t testing.TB, d time.Duration) {
	t.Helper()
	previous := readyTimeout
	readyTimeout = d
	t.Cleanup(func() { readyTimeout = previous })
}
