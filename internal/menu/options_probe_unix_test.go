//go:build unix

package menu

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestOptionsProbeRunsAfterLoad(t *testing.T) {
	h := newHarness(t)
	t.Chdir(h.root)
	t.Setenv("PATH", h.fakeBin)
	t.Setenv(config.EnvConfig, h.configPath)
	t.Setenv("CLAUDE_REVIEW_BIN", "")
	marker := filepath.Join(h.root, "started")
	t.Setenv("PROBE_STARTED", marker)
	h.fakeCommand("claude", "#!/bin/sh\n: > \"$PROBE_STARTED\"\necho fixture-1\n")
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	saveConfig(t, cfg)
	s, err := NewOptionsSession(cfg, true)
	testassert.NoErr(t, err)
	_, err = os.Stat(marker)
	testassert.True(t, os.IsNotExist(err), "version command ran during configuration load")
	testassert.Eq(t, len(s.ReviewerChoicesFor("unknown")), 1)
	s.ApplyAgentSnapshot(ProbeAgents(t.Context()))
	testassert.NoErr(t, testassert.ErrOf(os.Stat(marker)))
	choices := s.ReviewerChoicesFor("unknown")
	testassert.Eq(t, len(choices), 2)
	testassert.Eq(t, choices[0].Value, "unknown")
	testassert.Eq(t, choices[1].Value, "claude")
	testassert.Contains(t, choices[1].Label, "fixture-1")
	cfg.WelcomeComplete = false
	h.fakeCommand("claude", "#!/bin/sh\nexit 1\n")
	_, err = NewOptionsSession(cfg, true)
	testassert.NotNil(t, err, "initial setup skipped the usability check")
}

func TestOptionsProbeCancellation(t *testing.T) {
	h := newHarness(t)
	t.Setenv("PATH", h.fakeBin)
	marker := filepath.Join(h.root, "started")
	t.Setenv("PROBE_STARTED", marker)
	h.fakeCommand("claude", "#!/bin/sh\n: > \"$PROBE_STARTED\"\nexec /bin/sleep 15\n")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		ProbeAgents(ctx)
		close(done)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !fileExists(marker) {
		if time.Now().After(deadline) {
			t.Fatal("probe did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("cancel did not stop the version command")
	}
}
