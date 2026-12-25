package liveness

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestClaudeVersionProcessNameLivenessAndReverseLookup(t *testing.T) {
	installPOSIXFakes(t, true)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))

	cardText := "- SESSION: claude session-1\n- WINDOW: tmux:$1:@1:%1\n"
	entry := board.Entry{TaskID: "20261225-claude-version-task"}

	t.Run("alive with version process name", func(t *testing.T) {
		t.Setenv("KANBAN_TMUX_CURRENT_COMMAND", "2.1.358")
		t.Setenv("KANBAN_TMUX_PANE_SESSION", "session-1")
		rep := ClassifyTaskLookupContext(t.Context(), entry, cardText, false)
		testassert.Eq(t, rep.Status, Alive, "report=%+v", rep)
	})

	t.Run("mismatched session marker rejected with version process name", func(t *testing.T) {
		t.Setenv("KANBAN_TMUX_CURRENT_COMMAND", "2.1.358")
		t.Setenv("KANBAN_TMUX_PANE_SESSION", "session-other")
		rep := ClassifyTaskLookupContext(t.Context(), entry, cardText, false)
		testassert.Eq(t, rep.Status, Stopped, "report=%+v", rep)
	})

	t.Run("non-version process name rejected", func(t *testing.T) {
		for _, actual := range []string{"2.1", "v2.1.358", "zsh", "node", "2.1.358 x", ""} {
			t.Setenv("KANBAN_TMUX_CURRENT_COMMAND", actual)
			t.Setenv("KANBAN_TMUX_PANE_SESSION", "session-1")
			rep := ClassifyTaskLookupContext(t.Context(), entry, cardText, false)
			testassert.Eq(t, rep.Status, Stopped, "actual=%q report=%+v", actual, rep)
		}
	})

	t.Run("tmux reverse lookup matches version process name", func(t *testing.T) {
		t.Setenv("KANBAN_TMUX_LIST_PANES", "%9\t$9\tnine\t@9\t2.1.358\t0\tsession-1\t")
		got, err := ReverseLookup(t.Context(), backendFor(t, "tmux"), "tmux", TaskSession{Agent: "claude", Reference: "session-1"})
		testassert.NoErr(t, err)
		testassert.Eq(t, got.Pane, "%9")
	})

	t.Run("tmux-session reverse lookup matches version process name", func(t *testing.T) {
		t.Setenv("KANBAN_TMUX_LIST_PANES", "%9\t$9\tnine\t@9\t2.1.358\t0\tsession-1\t")
		got, err := ReverseLookup(t.Context(), backendFor(t, "tmux-session"), "tmux", TaskSession{Agent: "claude", Reference: "session-1"})
		testassert.NoErr(t, err)
		testassert.Eq(t, got.Pane, "%9")
		testassert.Eq(t, got.Session, "nine")
	})

	t.Run("tmux reverse lookup rejects mismatched marker with version process name", func(t *testing.T) {
		t.Setenv("KANBAN_TMUX_LIST_PANES", "%9\t$9\tnine\t@9\t2.1.358\t0\tsession-other\t")
		_, err := ReverseLookup(context.Background(), backendFor(t, "tmux"), "tmux", TaskSession{Agent: "claude", Reference: "session-1"})
		testassert.Err(t, err)
	})
}
