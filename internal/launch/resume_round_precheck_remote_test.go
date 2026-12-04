package launch

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
)

func boundRoundStart(t *testing.T, slug string) (deadStart, string) {
	t.Helper()
	skipOnWindows(t)
	isolateExecutionDirTest(t)
	source, head := integrationGit(t)
	lifecycleGit(t, source, "branch", "v2", head)
	bare := filepath.Join(t.TempDir(), "common.git")
	lifecycleGit(t, source, "clone", "--bare", source, bare)
	d := newDeadStart(t, slug, nil, bare)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, d.task, "g2"))
	return d, head
}

func roundFile(t *testing.T, name, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func takeoverRoundArgs(d deadStart, head string) []string {
	return []string{d.task, "--agent", "claude", "--decision", "resume round test", "--base", head}
}

func assertRoundRefused(t *testing.T, d deadStart, args []string, want string) {
	t.Helper()
	assertRoundRefusedWith(t, d, args, func(code int, stdout, stderr string) {
		if code != 1 || !strings.Contains(stderr, want) {
			t.Fatalf("resume %q exit %d\nstdout=%s\nstderr=%s\nwant %q", args, code, stdout, stderr, want)
		}
	})
}

// assertRoundShapeRefusedJSON checks that a --json resume refuses a shape mismatch with the
// code notify gives for the same input, and with the resume text of key.
func assertRoundShapeRefusedJSON(t *testing.T, d deadStart, args []string, key string) {
	t.Helper()
	assertRoundRefusedWith(t, d, args, func(code int, stdout, stderr string) {
		if code != 1 || stdout != "" {
			t.Fatalf("resume %q exit %d\nstdout=%s\nstderr=%s", args, code, stdout, stderr)
		}
		if got := jsonError(t, stderr); got.Code != "board.dispatch_evidence_invalid" || got.Message != config.Text(key) {
			t.Fatalf("resume %q JSON error %+v, want board.dispatch_evidence_invalid with %q", args, got, config.Text(key))
		}
	})
}

// assertRoundRefusedWith runs a refused resume, passes its result to check, and checks that
// the refusal changed no card, request, agent launch or worktree.
func assertRoundRefusedWith(t *testing.T, d deadStart, args []string, check func(code int, stdout, stderr string)) {
	t.Helper()
	before := d.state(t)
	requests, err := d.session.Project.Requests(t.Context(), d.task)
	if err != nil {
		t.Fatal(err)
	}
	log := tmuxLog(t)
	check(commandtest.Capture(func() int { return RunResumeRemote(args) }))
	if after := d.state(t); !reflect.DeepEqual(before, after) {
		t.Fatalf("state changed: before %+v\nafter %+v", before, after)
	}
	after, err := d.session.Project.Requests(t.Context(), d.task)
	if err != nil || len(after) != len(requests) {
		t.Fatalf("requests: %+v %v", after, err)
	}
	if !bytes.Equal(log, tmuxLog(t)) {
		t.Fatal("the refused resume launched an agent")
	}
	if _, err := os.Stat(taskWorktreePath(t, d.task, "g2")); !os.IsNotExist(err) {
		t.Fatalf("g2 worktree: %v", err)
	}
}

func TestResumeRoundPrecheckDefaultFixBeforeHandoff(t *testing.T) {
	for _, entry := range []string{"takeover", "plain", "native", "dispatch-id"} {
		t.Run(entry, func(t *testing.T) {
			var d deadStart
			var head string
			if entry == "takeover" || entry == "dispatch-id" {
				d, head = boundRoundStart(t, "round-default-"+entry)
			} else {
				skipOnWindows(t)
				session, task, old, h := stoppedFirstGeneration(t, "round-default-"+entry)
				d, head = deadStart{session: session, task: task.TaskID, credential: old}, h
			}
			args := []string{d.task, "--base", head, "--message", "Continue this round"}
			if entry == "takeover" || entry == "dispatch-id" {
				args = append(args, "--agent", "claude", "--decision", "take over")
			} else if entry == "native" {
				args = append(args, "--decision", "continue natively")
			}
			if entry == "dispatch-id" {
				args = []string{d.task, "--dispatch-id", "round-new-id", "--agent", "claude", "--decision", "take over", "--message", "Continue this round"}
			}
			assertRoundRefused(t, d, args, config.Text("remote.resume_round_default_fix"))
			if entry == "plain" {
				assertRoundRefused(t, d, args, config.Text("remote.resume_round_default_fix"))
			}
			if entry == "plain" || entry == "native" {
				// With --json the launcher check runs first; a container launcher lets the
				// resume reach the round precheck.
				assertRoundShapeRefusedJSON(t, d, append(args, "--json"), "remote.resume_round_default_fix")
			}
		})
	}
}

func TestResumeRoundPrecheckInvalidInputsLeaveStateUnchanged(t *testing.T) {
	for _, tc := range []struct {
		name string
		args func(*testing.T) []string
		want string
	}{
		{"wrap-up", func(*testing.T) []string { return []string{"--kind", "wrap-up"} }, "remote.resume_round_shape_wrap-up"},
		{"sync-fix", func(t *testing.T) []string {
			return []string{"--kind", "sync", "--evidence-file", roundFile(t, "fix.json", `{"fix":{"batch_id":"missing"}}`)}
		}, "remote.resume_round_shape_sync"},
		{"fix-wrap", func(t *testing.T) []string {
			return []string{"--kind", "fix", "--evidence-file", roundFile(t, "wrap.json", `{"wrap_up":{}}`)}
		}, "remote.resume_round_shape_fix"},
		{"missing-file", func(t *testing.T) []string {
			return []string{"--kind", "sync", "--evidence-file", filepath.Join(t.TempDir(), "missing.json")}
		}, ""},
		{"invalid-json", func(t *testing.T) []string {
			return []string{"--kind", "sync", "--evidence-file", roundFile(t, "invalid.json", "invalid JSON")}
		}, ""},
		{"timeout", func(*testing.T) []string { return []string{"--kind", "sync", "--timeout", "90000"} }, "remote.request_timeout_bound"},
		{"long-message", func(t *testing.T) []string {
			return []string{"--kind", "sync", "--message-file", roundFile(t, "long.txt", strings.Repeat("x", api.MaxRequestMessage+1))}
		}, "remote.request_message_too_long"},
		{"utf8", func(t *testing.T) []string {
			return []string{"--kind", "sync", "--message-file", roundFile(t, "invalid.txt", "\xff\xfe")}
		}, "board.task_document_is_not_valid_utf_8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, head := boundRoundStart(t, "round-input-"+tc.name)
			extra := tc.args(t)
			args := append(takeoverRoundArgs(d, head), extra...)
			messageFile := ""
			for i, arg := range extra {
				if arg == "--message-file" {
					messageFile = extra[i+1]
				}
			}
			if messageFile == "" {
				args = append(args, "--message", "Take over")
			}
			want := config.Text(tc.want)
			switch tc.name {
			case "missing-file", "invalid-json":
				_, err := readDispatchEvidence(extra[3])
				if err == nil {
					t.Fatal("expected evidence error")
				}
				want = err.Error()
			case "long-message":
				want = config.Text(tc.want, api.MaxRequestMessage>>10)
			case "utf8":
				want = config.Text(tc.want, messageFile)
			}
			assertRoundRefused(t, d, args, want)
		})
	}
}

func TestResumeRoundPrecheckShapeRefusalJSONCode(t *testing.T) {
	for _, tc := range []struct {
		name  string
		extra []string
		key   string
	}{
		{"wrap-up", []string{"--kind", "wrap-up"}, "remote.resume_round_shape_wrap-up"},
		{"default-fix", nil, "remote.resume_round_default_fix"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, head := boundRoundStart(t, "round-json-"+tc.name)
			args := append(takeoverRoundArgs(d, head), tc.extra...)
			args = append(args, "--json", "--message", "Take over")
			assertRoundShapeRefusedJSON(t, d, args, tc.key)
		})
	}
}

func TestResumeRoundReplayOmitsKindWithoutAnotherHandoff(t *testing.T) {
	d, head := boundRoundStart(t, "round-replay")
	const id = "round-replay-sync"
	args := append(takeoverRoundArgs(d, head), "--dispatch-id", id, "--message", "Continue sync")
	if code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(append(args, "--kind", "sync")) }); code != 0 {
		t.Fatalf("first exit %d\n%s\n%s", code, stdout, stderr)
	}
	log := tmuxLog(t)
	if code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) }); code != 0 {
		t.Fatalf("replay exit %d\n%s\n%s", code, stdout, stderr)
	}
	if !bytes.Equal(log, tmuxLog(t)) {
		t.Fatal("replay launched an agent")
	}
	requests := requestsWithDispatch(t, d.session, d.task, id)
	if claimOf(t, d.session, d.task).Generation != 2 || len(requests) != 1 || requests[0].Kind != api.RequestSync {
		t.Fatalf("replay requests %+v", requests)
	}
}

func TestResumeRoundLiveExecutorStillQueuesWithoutPrecheck(t *testing.T) {
	skipOnWindows(t)
	session, task, _ := remoteGitFixture(t, "round-live")
	first := taskWorktreePath(t, task.TaskID, "g1")
	t.Setenv("KANBAN_LAUNCH_CWD", first)
	if _, err := StartRemote("claude", "tmux", task.TaskID); err != nil {
		t.Fatal(err)
	}
	credential, _, _ := session.Credential(task.TaskID)
	facts, err := process.ObserveProcess(t.Context(), os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	boot, err := process.BootIdentity()
	if err != nil {
		t.Fatal(err)
	}
	credential.AgentPID, credential.AgentStart, credential.BootID = facts.PID, facts.Start, boot
	if err := remote.WriteCredential(session.Home, credential); err != nil {
		t.Fatal(err)
	}
	head := lifecycleGit(t, first, "rev-parse", "HEAD")
	code, stdout, stderr := commandtest.Capture(func() int {
		return RunResumeRemote([]string{task.TaskID, "--json", "--base", head, "--message", "Continue"})
	})
	if code != 1 || !strings.Contains(stderr, `"code":"board.dispatch_evidence_invalid"`) || claimOf(t, session, task.TaskID).Generation != credential.Generation {
		t.Fatalf("exit %d\n%s\n%s", code, stdout, stderr)
	}
}

func TestResumeRoundUnqueuedRecoverySteps(t *testing.T) {
	for _, name := range []string{"semantic", "transport", "rejected", "lease", "json"} {
		t.Run(name, func(t *testing.T) {
			d, head := boundRoundStart(t, "round-unqueued-"+name)
			const id = "round-unqueued"
			args := append(takeoverRoundArgs(d, head), "--dispatch-id", id)
			messageFile := roundFile(t, "message with space.txt", "Continue this round")
			args = append(args, "--message-file", messageFile)
			var cause string
			semantic := name == "semantic" || name == "json"
			if semantic {
				args = append(args, "--kind", "fix", "--evidence-file", roundFile(t, "fix.json", `{"fix":{"batch_id":"missing-batch"}}`))
				cause = "board.dispatch_evidence_invalid"
			} else {
				args = append(args, "--kind", "sync")
				previous := queueResumeRequest
				t.Cleanup(func() { queueResumeRequest = previous })
				queueResumeRequest = func(task, message string, timeout float64, options DispatchOptions, execution string) (api.CollabRequest, uint64, error) {
					switch name {
					case "transport":
						return api.CollabRequest{}, 0, fmt.Errorf("queue transport failed")
					case "lease":
						return api.CollabRequest{}, 0, &api.Error{Code: api.CodeLeaseInvalid, Message: config.Text("remote.git_owner_changed")}
					default:
						return api.CollabRequest{ID: "rejected-request", TargetGeneration: 2, Status: api.RequestRejected}, 2, nil
					}
				}
				switch name {
				case "transport":
					args = append(args, "--timeout", "600")
					cause = "queue transport failed"
				case "lease":
					cause = config.Text("remote.git_owner_changed")
				case "rejected":
					cause = config.Text("remote.resume_request_not_current", "rejected-request", 2, api.RequestRejected, 2)
				}
			}
			if name == "json" {
				args = append(args, "--json")
			}
			code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) })
			if name == "json" {
				var result struct {
					Error struct{ Code, Message string }
				}
				if err := json.Unmarshal([]byte(stderr), &result); err != nil || result.Error.Code != "launch_unresolved" {
					t.Fatalf("JSON error: %s (%v)", stderr, err)
				}
				stdout = result.Error.Message
			}
			if code != 3 || claimOf(t, d.session, d.task).Generation != 2 || !strings.Contains(stdout, cause) {
				t.Fatalf("exit %d\n%s\n%s", code, stdout, stderr)
			}
			if name != "json" && !strings.HasPrefix(stdout, "started-unresolved: "+d.task+" ") {
				t.Fatalf("first line: %s", stdout)
			}
			_, steps, found := strings.Cut(stdout, config.Text("remote.resume_round_next_steps"))
			if !found {
				t.Fatalf("next steps missing: %s", stdout)
			}
			for _, absent := range []string{"--adopt", "--agent", "--dispatch-id"} {
				if strings.Contains(steps, absent) {
					t.Fatalf("steps contain %s: %s", absent, steps)
				}
			}
			if name == "lease" {
				for _, present := range []string{"kander show " + d.task, "kander check " + d.task, config.Text("remote.resume_round_claim_moved")} {
					if !strings.Contains(steps, present) {
						t.Fatalf("steps missing %s: %s", present, steps)
					}
				}
				for _, absent := range []string{"kander notify", "kander request show", "持有卡片并等待请求"} {
					if strings.Contains(steps, absent) {
						t.Fatalf("steps contain %s: %s", absent, steps)
					}
				}
				return
			}
			digest := sha256.Sum256([]byte(d.task + "\x00" + id))
			requestID := api.CollaborationRequestID("dispatch-proposal-" + hex.EncodeToString(digest[:]))
			kind := "sync"
			if semantic {
				kind = "fix"
			}
			for _, present := range []string{"kander request show " + d.task + " " + requestID, "kander notify " + d.task + " --kind " + kind, "--base " + head, "--message-file"} {
				if !strings.Contains(steps, present) {
					t.Fatalf("steps missing %s: %s", present, steps)
				}
			}
			if name != "json" && !strings.Contains(steps, posixQuote(messageFile)) {
				t.Fatalf("message file missing: %s", steps)
			}
			if strings.Contains(steps, "--evidence-file") != semantic {
				t.Fatalf("evidence option: %s", steps)
			}
			if strings.Contains(steps, "--timeout") != (name == "transport") {
				t.Fatalf("timeout option: %s", steps)
			}
			if name == "transport" && !strings.Contains(steps, "--timeout 600") {
				t.Fatalf("timeout value: %s", steps)
			}
		})
	}
}
