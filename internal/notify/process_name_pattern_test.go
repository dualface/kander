package notify

import (
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/liveness"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestNotifyClaudeVersionProcessName(t *testing.T) {
	_, _ = setupBoard(t)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))

	session := liveness.TaskSession{Agent: "claude", Reference: "session-1"}

	t.Run("ready and target accepted for version process name", func(t *testing.T) {
		t.Setenv("KANBAN_TMUX_CURRENT_COMMAND", "2.1.358")
		t.Setenv("KANBAN_TMUX_PANE_SESSION", "session-1")
		got := ProcessNotifyProbe(tmuxBackend(t), "tmux", "%9", session, 0)
		testassert.Eq(t, got.State, "ready", "probe=%+v", got)
		testassert.NoErr(t, ProcessNotifyTarget(tmuxBackend(t), "tmux", "%9", session))
	})

	t.Run("session marker mismatch refused even when version process name matches", func(t *testing.T) {
		t.Setenv("KANBAN_TMUX_CURRENT_COMMAND", "2.1.358")
		t.Setenv("KANBAN_TMUX_PANE_SESSION", "session-other")
		got := ProcessNotifyProbe(tmuxBackend(t), "tmux", "%9", session, 0)
		testassert.Eq(t, got.State, "stale", "probe=%+v", got)
		testassert.True(t, got.Session, "expected session mismatch flag")
		testassert.Err(t, ProcessNotifyTarget(tmuxBackend(t), "tmux", "%9", session))
	})

	t.Run("non-version process names rejected", func(t *testing.T) {
		t.Setenv("KANBAN_TMUX_PANE_SESSION", "session-1")
		for _, actual := range []string{"2.1", "v2.1.358", "zsh", "node", "2.1.358 x"} {
			t.Setenv("KANBAN_TMUX_CURRENT_COMMAND", actual)
			got := ProcessNotifyProbe(tmuxBackend(t), "tmux", "%9", session, 0)
			testassert.Eq(t, got.State, "stale", "actual=%q probe=%+v", actual, got)
			testassert.Err(t, ProcessNotifyTarget(tmuxBackend(t), "tmux", "%9", session), "actual=%q", actual)
		}
	})
}
