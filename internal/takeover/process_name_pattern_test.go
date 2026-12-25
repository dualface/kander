package takeover

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestDismissClaudeVersionProcessNameInTmux(t *testing.T) {
	t.Run("dismiss succeeds with matching version process name and session marker", func(t *testing.T) {
		d := newRemoteDismissAt(t, "claude-ver-ok", "tmux:$88:@8:%8")
		d.retain(t, nil)
		bindDismissProcess(t, "", "")
		t.Setenv("KANBAN_TMUX_CURRENT_COMMAND", "2.1.358")
		t.Setenv("KANBAN_TMUX_PANE_SESSION", "session-1")
		code, out, stderr := d.run(t)
		testassert.Eq(t, code, 0, "out=%s stderr=%s", out, stderr)
		testassert.Contains(t, out, t_("remote.execution_dismissed", d.task))
		sent, err := os.ReadFile(filepath.Join(d.root, "tmux.log.instruction"))
		testassert.NoErr(t, err)
		testassert.Contains(t, string(sent), "/exit")
		testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(d.root, "tmux.log.kill"))), "expected tmux window close")
	})

	t.Run("dismiss refuses mismatched session marker even when version process name matches", func(t *testing.T) {
		d := newRemoteDismissAt(t, "claude-ver-bad-marker", "tmux:$88:@8:%8")
		d.retain(t, nil)
		bindDismissProcess(t, "", "")
		t.Setenv("KANBAN_TMUX_CURRENT_COMMAND", "2.1.358")
		t.Setenv("KANBAN_TMUX_PANE_SESSION", "session-other")
		code, _, stderr := d.run(t)
		testassert.NotEq(t, code, 0, "dismiss unexpectedly succeeded")
		testassert.Contains(t, stderr, "pane process or session differs from the lost execution", "stderr=%s", stderr)
		_, err := os.Stat(filepath.Join(d.root, "tmux.log.kill"))
		testassert.True(t, os.IsNotExist(err), "dismiss closed pane with wrong session marker")
		_, err = os.Stat(filepath.Join(d.root, "tmux.log.instruction"))
		testassert.True(t, os.IsNotExist(err), "dismiss sent keys to pane with wrong session marker")
	})
}

type versionPatternProcessPane struct {
	terminal.Backend
	facts    []terminal.PaneFacts
	procName string
	calls    int
	sent     []string
}

func (*versionPatternProcessPane) Capabilities() terminal.Capabilities {
	return terminal.Capabilities{Container: true, PaneMetadata: true, ForegroundProcess: true}
}

func (b *versionPatternProcessPane) PaneFacts(context.Context, terminal.Conn, string) (terminal.PaneFacts, error) {
	idx := b.calls
	b.calls++
	if idx >= len(b.facts) {
		return b.facts[len(b.facts)-1], nil
	}
	return b.facts[idx], nil
}

func (*versionPatternProcessPane) Topology(context.Context, terminal.Conn, terminal.Address) (terminal.Topology, error) {
	return terminal.Topology{Session: "$1", Container: "@1", PaneCount: "1"}, nil
}

func (*versionPatternProcessPane) ContainerExists(context.Context, terminal.Conn, terminal.Address) (bool, error) {
	return false, nil
}

func (b *versionPatternProcessPane) ProcessFacts(context.Context, terminal.Conn, string) ([]terminal.ForegroundProcess, error) {
	if b.procName == "" {
		return nil, terminal.ErrUnsupported
	}
	return []terminal.ForegroundProcess{{PID: 777, Name: b.procName}}, nil
}

func (b *versionPatternProcessPane) DeliverText(_ context.Context, _ terminal.Conn, _ string, text string) error {
	b.sent = append(b.sent, text)
	return nil
}

func TestProcessWaitExitAndWorkerStopWithClaudeVersionProcessName(t *testing.T) {
	address := terminal.Address{Session: "$1", Container: "@1", Pane: "%1"}
	session := launch.AgentSession{Agent: "claude", Reference: "session-1"}

	t.Run("processWaitExit accepts version process name until pane exits", func(t *testing.T) {
		pane := &versionPatternProcessPane{
			facts: []terminal.PaneFacts{
				{Command: "2.1.358", Dead: "0", InMode: "0", SessionMarker: "session-1"},
				{Gone: true},
			},
		}
		exists, err := processWaitExit(pane, "tmux", address, session, 5, nil)
		testassert.NoErr(t, err)
		testassert.False(t, exists)
	})

	t.Run("sameWorkerPane and stopWorkerPane accept version process name and reject mismatched marker", func(t *testing.T) {
		pane := &versionPatternProcessPane{
			facts: []terminal.PaneFacts{
				{Container: "@1", Command: "2.1.358", Dead: "0", InMode: "0", SessionMarker: "session-1"},
				{Container: "@1", Command: "2.1.358", Dead: "0", InMode: "0", SessionMarker: "session-1"},
				{Gone: true},
			},
			procName: "2.1.358",
		}
		terminated := false
		ops := workerProcessOps{
			observe: func(_ context.Context, pid int) (process.ProcessFacts, error) {
				return process.ProcessFacts{PID: pid, Executable: "2.1.358", Start: "s1"}, nil
			},
			boot: func() (string, error) { return "boot-1", nil },
			terminate: func(_ context.Context, facts process.ProcessFacts, boot string) error {
				terminated = true
				testassert.Eq(t, facts.PID, 777)
				testassert.Eq(t, boot, "boot-1")
				return nil
			},
		}
		testassert.NoErr(t, stopWorkerPane(t.Context(), pane, "tmux", address, session, nil, ops))
		testassert.True(t, terminated, "expected process termination for version process name")
		testassert.Len(t, pane.sent, 0)

		badMarker := &versionPatternProcessPane{
			facts:    []terminal.PaneFacts{{Container: "@1", Command: "2.1.358", Dead: "0", InMode: "0", SessionMarker: "session-other"}},
			procName: "2.1.358",
		}
		stoppedBad := false
		badOps := workerProcessOps{
			observe: func(_ context.Context, pid int) (process.ProcessFacts, error) {
				return process.ProcessFacts{PID: pid, Executable: "2.1.358", Start: "s1"}, nil
			},
			boot: func() (string, error) { return "boot-1", nil },
			terminate: func(context.Context, process.ProcessFacts, string) error {
				stoppedBad = true
				return errors.New("should not terminate")
			},
		}
		err := stopWorkerPane(t.Context(), badMarker, "tmux", address, session, nil, badOps)
		testassert.Err(t, err)
		testassert.True(t, strings.Contains(err.Error(), "differs"), "err=%v", err)
		testassert.False(t, stoppedBad, "worker terminated pane with wrong session marker")
		testassert.Len(t, badMarker.sent, 0, "worker sent exit command to pane with wrong session marker")
	})

	t.Run("sameWorkerPane uses AgentLookup definition", func(t *testing.T) {
		lookup := func(string) (config.AgentDefinition, error) {
			return config.AgentDefinition{ProcessName: "claude", ProcessNamePattern: `[0-9]+\.[0-9]+\.[0-9]+`}, nil
		}
		pane := &versionPatternProcessPane{}
		err := sameWorkerPane(t.Context(), pane, terminal.PaneFacts{Command: "2.1.358", Dead: "0", InMode: "0", SessionMarker: "session-1"}, session, lookup)
		testassert.NoErr(t, err)
	})
}
