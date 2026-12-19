package worker

import (
	"testing"

	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestSharedWorktreeWorkerKeepsSession(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("shared-writer", true)
	c.SharedWorktreeID = "shared"
	testassert.NoErr(t, remote.WriteCredential(h.home, c))
	h.loop.renewOne(t.Context(), c)
	testassert.False(t, h.loop.takeOwed(keyOf(c)))
	c.Lost = true
	testassert.NoErr(t, remote.WriteCredential(h.home, c))
	h.loop.stopLost(t.Context(), h.loop.o.Logger, c)
	testassert.Eq(t, len(h.stopped), 0)
	saved := h.credential()
	testassert.Eq(t, saved.Session, c.Session)
	testassert.Eq(t, saved.Window, c.Window)
	testassert.Eq(t, len(saved.StopAttempts), 0)
}
