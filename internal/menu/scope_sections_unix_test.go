//go:build unix

package menu

import (
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

// The product opens its session through NewSession and Session.prepare, which
// probe the agent executables. The probe runs against a PATH that holds only the
// harness's fake agents, so no real agent CLI is started.
func init() {
	extraOpeners = append(extraOpeners, sessionOpener{
		name: "NewSession",
		setup: func(t *testing.T) {
			h := newHarness(t)
			h.installFake(false)
			t.Setenv("PATH", h.fakeBin)
		},
		open: func(t *testing.T, existing *config.Config) *Session {
			t.Helper()
			session, err := NewSession(existing, true)
			if err != nil {
				t.Fatal(err)
			}
			return session
		},
	})
}
