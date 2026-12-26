//go:build unix

package terminal

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
	"golang.org/x/sys/unix"
)

func TestMatchAgentSessionSpecialFiles(t *testing.T) {
	resetLanguage(t)
	writeTestConfig(t)
	ctx := context.Background()
	fifo := filepath.Join(t.TempDir(), "fifo")
	if err := unix.Mkfifo(fifo, 0o600); err != nil {
		t.Skip(err)
	}
	done := make(chan SessionMatch, 1)
	go func() {
		got, _ := MatchAgentSession(ctx, "pi", "path", fifo, "s1")
		done <- got
	}()
	select {
	case got := <-done:
		testassert.Eq(t, got, SessionUncertain, "verdict=%v", got)
	case <-time.After(5 * time.Second):
		t.Fatal("FIFO open blocked past the bound")
	}
}
