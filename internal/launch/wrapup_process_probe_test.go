package launch

import (
	"context"
	"os/exec"
	"runtime"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/liveness"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal/direct"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestWrapUpContainerlessProcessProbeProducesStoppedEvidence(t *testing.T) {
	if !process.ProcessIdentitySupported || runtime.GOOS == "windows" {
		t.Skip("POSIX process identity probe required")
	}
	boot, err := process.BootIdentity()
	testassert.NoErr(t, err)

	taskID := "20261216-containerless-wrapup-task"
	spec := "# Containerless wrap-up\n\n- TYPE: Chore\n- SIZE: small\n- OWNER: claude\n- SESSION: claude wrap-sess\n- WINDOW: " + direct.Foreground + "\n- STARTED_AT: 2026-12-16 01:00\n"
	snap := board.Snapshot{
		Entry:    board.Entry{TaskID: taskID, State: "working"},
		Text:     spec,
		Revision: 7,
	}
	claim := api.ClaimView{ExecutionID: "exec-1", Generation: 2, ClientID: "host-a"}

	t.Run("stopped process via credential produces wrap-up exit evidence", func(t *testing.T) {
		cmd := exec.CommandContext(t.Context(), "sleep", "60")
		testassert.NoErr(t, cmd.Start())
		facts, err := process.ObserveProcess(t.Context(), cmd.Process.Pid)
		testassert.NoErr(t, err)
		testassert.NoErr(t, cmd.Process.Kill())
		_ = cmd.Wait()

		cred := remote.Credential{
			TaskID:      taskID,
			ExecutionID: claim.ExecutionID,
			Generation:  claim.Generation,
			AgentPID:    facts.PID,
			AgentStart:  facts.Start,
			BootID:      boot,
		}
		view := wrapUpExecutionView(snap, board.ExecutionRecord{}, cred, claim)
		obsCtx := liveness.WithExecutionReader(t.Context(), func(_ context.Context, entry board.Entry) (board.ExecutionView, error) {
			if entry.TaskID != taskID {
				return board.ExecutionView{}, nil
			}
			return view, nil
		})
		exit, err := observedDispatchExit(obsCtx, snap, "wrap-1")
		testassert.NoErr(t, err)
		testassert.Eq(t, exit.Outcome, "stopped")
		testassert.Eq(t, exit.CardRevision, uint64(7))
		testassert.Eq(t, exit.Session, "claude wrap-sess")
		testassert.Eq(t, exit.Window, direct.Foreground)
		testassert.Eq(t, exit.Owner, "claude")
	})

	t.Run("stopped process via server execution record produces wrap-up exit evidence", func(t *testing.T) {
		rec := board.ExecutionRecord{
			ID:     "rec-1",
			TaskID: taskID,
			Owner:  "claude",
			Cycle:  board.ExecutionCycle(snap.Entry, snap.Text),
			Window: direct.Foreground,
			Process: &board.ExecutionProcess{
				Launcher:   direct.Foreground,
				BootID:     "different-previous-boot-id",
				AgentPID:   424242,
				AgentStart: "12345",
				Executable: "/usr/bin/claude",
			},
		}
		view := wrapUpExecutionView(snap, rec, remote.Credential{}, claim)
		obsCtx := liveness.WithExecutionView(t.Context(), view)
		exit, err := observedDispatchExit(obsCtx, snap, "wrap-2")
		testassert.NoErr(t, err)
		testassert.Eq(t, exit.Outcome, "stopped")
	})

	t.Run("alive process is refused", func(t *testing.T) {
		cmd := exec.CommandContext(t.Context(), "sleep", "60")
		testassert.NoErr(t, cmd.Start())
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		facts, err := process.ObserveProcess(t.Context(), cmd.Process.Pid)
		testassert.NoErr(t, err)

		cred := remote.Credential{
			TaskID:      taskID,
			ExecutionID: claim.ExecutionID,
			Generation:  claim.Generation,
			AgentPID:    facts.PID,
			AgentStart:  facts.Start,
			BootID:      boot,
		}
		view := wrapUpExecutionView(snap, board.ExecutionRecord{}, cred, claim)
		obsCtx := liveness.WithExecutionView(t.Context(), view)
		_, err = observedDispatchExit(obsCtx, snap, "wrap-alive")
		testassert.Err(t, err)
	})

	t.Run("mismatched generation credential is ignored and refused", func(t *testing.T) {
		cred := remote.Credential{
			TaskID:      taskID,
			ExecutionID: claim.ExecutionID,
			Generation:  claim.Generation - 1,
			AgentPID:    424242,
			AgentStart:  "12345",
			BootID:      "different-previous-boot-id",
		}
		view := wrapUpExecutionView(snap, board.ExecutionRecord{}, cred, claim)
		testassert.False(t, view.Exists)
		obsCtx := liveness.WithExecutionView(t.Context(), view)
		_, err := observedDispatchExit(obsCtx, snap, "wrap-stale-gen")
		testassert.Err(t, err)
	})
}
