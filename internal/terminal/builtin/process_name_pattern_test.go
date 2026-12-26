package builtin

import (
	"context"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestDshAndTmuxReverseLookupMatchesProcessNamePattern(t *testing.T) {
	claude, ok := config.LookupAgent("claude")
	testassert.True(t, ok)
	identity := terminal.Identity{
		Agent:        "claude",
		Reference:    "session-1",
		ProcessName:  func() (string, error) { return claude.ProcessName, nil },
		ProcessMatch: claude.MatchesProcessName,
	}

	t.Run("dsh matches version process name", func(t *testing.T) {
		backend := dshBackendForTest(t, map[string]string{"HOME": "/home/test"})
		conn := terminal.Conn{
			Program: "curl",
			Run: func(context.Context, string, []string) (probe.Result, error) {
				return probe.Result{Stdout: `{"panes":[{"pane":"p1","container":"w1","command":"2.1.358","dead":"0","marker":"session-1"},{"pane":"p2","container":"w2","command":"2.1.358","dead":"0","marker":"session-2"}]}`}, nil
			},
		}
		got, err := backend.ReverseLookup(t.Context(), conn, identity)
		testassert.NoErr(t, err)
		testassert.Eq(t, got.Pane, "p1")
		testassert.Eq(t, got.Container, "w1")
	})

	t.Run("dsh rejects mismatched session marker with version process name", func(t *testing.T) {
		backend := dshBackendForTest(t, map[string]string{"HOME": "/home/test"})
		conn := terminal.Conn{
			Program: "curl",
			Run: func(context.Context, string, []string) (probe.Result, error) {
				return probe.Result{Stdout: `{"panes":[{"pane":"p1","container":"w1","command":"2.1.358","dead":"0","marker":"session-other"}]}`}, nil
			},
		}
		_, err := backend.ReverseLookup(t.Context(), conn, identity)
		testassert.Err(t, err)
	})

	t.Run("tmux matches version process name", func(t *testing.T) {
		backend, ok := terminal.Lookup("tmux")
		testassert.True(t, ok, "tmux backend missing")
		conn := terminal.Conn{
			Program: "tmux",
			Run: func(context.Context, string, []string) (probe.Result, error) {
				return probe.Result{Stdout: "%7\t$1\tmain\t@2\t2.1.358\t0\tsession-1\t\n"}, nil
			},
		}
		got, err := backend.ReverseLookup(t.Context(), conn, identity)
		testassert.NoErr(t, err)
		testassert.Eq(t, got.Pane, "%7")
		testassert.Eq(t, got.Container, "@2")
		testassert.Eq(t, got.Session, "$1")
	})
}
