package launch

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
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
	claim := api.ClaimView{ExecutionID: "exec-1", Generation: 2, ClientID: "host-a"}

	runCase := func(t *testing.T, dispatchID string, cred remote.Credential, serverRecord board.ExecutionRecord) (board.Dispatch, *api.DispatchCommand, bool, bool, error) {
		t.Helper()
		var execQueried atomic.Bool
		var authCalled atomic.Bool
		var mu sync.Mutex
		var captured *api.DispatchCommand

		task := api.Task{TaskID: taskID, State: "review", Revision: 7, Text: spec, Claim: &claim}
		prepared := board.Dispatch{
			Input:    board.DispatchInput{ID: dispatchID, TaskID: taskID, Kind: "wrap-up"},
			Revision: 3,
			State:    board.DispatchPrepared,
		}
		hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			p := r.URL.Path
			switch {
			case r.Method == http.MethodGet && strings.HasSuffix(p, "/dispatches/"+dispatchID+"/validate"):
				_ = json.NewEncoder(w).Encode(map[string]bool{"valid": true})
			case r.Method == http.MethodGet && strings.HasSuffix(p, "/dispatches/"+dispatchID):
				_ = json.NewEncoder(w).Encode(prepared)
			case r.Method == http.MethodGet && strings.HasSuffix(p, "/tasks/"+taskID):
				_ = json.NewEncoder(w).Encode(task)
			case r.Method == http.MethodGet && strings.HasSuffix(p, "/tasks/"+taskID+"/execution"):
				execQueried.Store(true)
				_ = json.NewEncoder(w).Encode(api.ExecutionState{Task: task, Record: serverRecord})
			case r.Method == http.MethodPost && strings.HasSuffix(p, "/dispatches/actions/authorize-wrap-up"):
				var cmd api.DispatchCommand
				if err := json.NewDecoder(r.Body).Decode(&cmd); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				mu.Lock()
				captured = &cmd
				mu.Unlock()
				authCalled.Store(true)
				resp := prepared
				resp.Revision++
				if cmd.Exit != nil {
					resp.WrapUpAuthority = &board.WrapUpAuthority{Author: cmd.Author, Reason: cmd.Reason, Exit: *cmd.Exit}
				}
				_ = json.NewEncoder(w).Encode(resp)
			default:
				http.NotFound(w, r)
			}
		}))
		defer hs.Close()

		c, err := client.New(hs.URL, claim.ClientID)
		testassert.NoErr(t, err)
		c.Retries = 0
		home := t.TempDir()
		session := &remote.Session{
			Client:    c,
			Project:   c.Project("p-test"),
			Info:      api.Project{ID: "p-test", Name: "demo"},
			ServerURL: hs.URL,
			Home:      home,
		}
		cred.ServerURL = hs.URL
		cred.ProjectID = "p-test"
		cred.ClientID = claim.ClientID
		if cred.Token == "" {
			cred.Token = "tok-wrapup"
		}
		testassert.NoErr(t, session.SaveCredential(cred))
		out, callErr := authorizeRemoteWrapUp(t.Context(), session, t.TempDir(), WrapUpRequest{
			TaskID:           taskID,
			DispatchID:       dispatchID,
			ExpectedRevision: prepared.Revision,
			Author:           "coordinator",
			Reason:           "executor stopped",
		})
		mu.Lock()
		cmdCopy := captured
		mu.Unlock()
		return out, cmdCopy, execQueried.Load(), authCalled.Load(), callErr
	}

	t.Run("stopped process via credential reaches authorize-wrap-up with Stopped evidence", func(t *testing.T) {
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
		resp, captured, execQueried, authCalled, err := runCase(t, "wrap-1", cred, board.ExecutionRecord{})
		testassert.NoErr(t, err)
		testassert.True(t, execQueried, "authorizeRemoteWrapUp must query ExecutionState")
		testassert.True(t, authCalled, "authorize-wrap-up must be invoked")
		testassert.True(t, captured != nil && captured.Exit != nil, "authorize-wrap-up payload must include exit evidence")
		testassert.Eq(t, captured.Exit.Outcome, "stopped")
		testassert.Eq(t, captured.Exit.CardRevision, uint64(7))
		testassert.Eq(t, captured.Exit.Session, "claude wrap-sess")
		testassert.Eq(t, captured.Exit.Window, direct.Foreground)
		testassert.Eq(t, captured.Exit.Owner, "claude")
		testassert.True(t, resp.WrapUpAuthority != nil && resp.WrapUpAuthority.Exit.Outcome == "stopped")
	})

	t.Run("stopped process via server execution record reaches authorize-wrap-up with Stopped evidence", func(t *testing.T) {
		rec := board.ExecutionRecord{
			ID:     "rec-1",
			TaskID: taskID,
			Owner:  "claude",
			Cycle:  board.ExecutionCycle(board.Entry{TaskID: taskID, State: "review"}, spec),
			Window: direct.Foreground,
			Process: &board.ExecutionProcess{
				Launcher:   direct.Foreground,
				BootID:     "different-previous-boot-id",
				AgentPID:   424242,
				AgentStart: "12345",
				Executable: "/usr/bin/claude",
			},
		}
		cred := remote.Credential{
			TaskID:      taskID,
			ExecutionID: claim.ExecutionID,
			Generation:  claim.Generation,
		}
		resp, captured, execQueried, authCalled, err := runCase(t, "wrap-2", cred, rec)
		testassert.NoErr(t, err)
		testassert.True(t, execQueried, "authorizeRemoteWrapUp must query ExecutionState")
		testassert.True(t, authCalled, "authorize-wrap-up must be invoked")
		testassert.True(t, captured != nil && captured.Exit != nil)
		testassert.Eq(t, captured.Exit.Outcome, "stopped")
		testassert.True(t, resp.WrapUpAuthority != nil && resp.WrapUpAuthority.Exit.Outcome == "stopped")
	})

	t.Run("alive process is refused before authorize-wrap-up", func(t *testing.T) {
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
		_, _, execQueried, authCalled, err := runCase(t, "wrap-alive", cred, board.ExecutionRecord{})
		testassert.Err(t, err)
		testassert.True(t, execQueried, "authorizeRemoteWrapUp must query ExecutionState before probing")
		testassert.False(t, authCalled, "authorize-wrap-up must not be called for alive process")
	})

	t.Run("mismatched generation credential is refused before authorize-wrap-up", func(t *testing.T) {
		cred := remote.Credential{
			TaskID:      taskID,
			ExecutionID: claim.ExecutionID,
			Generation:  claim.Generation - 1,
			AgentPID:    424242,
			AgentStart:  "12345",
			BootID:      "different-previous-boot-id",
		}
		_, _, execQueried, authCalled, err := runCase(t, "wrap-stale-gen", cred, board.ExecutionRecord{})
		testassert.Err(t, err)
		testassert.True(t, execQueried)
		testassert.False(t, authCalled, "authorize-wrap-up must not be called with stale generation credential")
	})
}
