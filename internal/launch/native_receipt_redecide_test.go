package launch

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

// refusedNativeFixture leaves a real command pending after requireAgentProgram refuses its
// launch, before freezeRemoteLaunch can send a claim.
func refusedNativeFixture(t *testing.T, launcher string) (*remote.Session, []string, nativeResumeReceipt, remote.LocalAction, nativeResumeIntent) {
	t.Helper()
	skipOnWindows(t)
	session, task, _ := remoteGitFixture(t, "native-redecide")
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g1"))
	if _, err := StartRemote("claude", "tmux", task.TaskID); err != nil {
		t.Fatal(err)
	}
	markRemoteExecutorStopped(t, session, task.TaskID)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g2"))
	missingDef := config.AgentFor("claude")
	missingPath := t.TempDir() + "/missing-agent"
	missingDef.Path = missingPath
	prevDirs := config.AgentDefinitionDirs
	installGlobalAgentDef(t, "claude", missingDef)
	logical := nativeResumeReceipt{Task: task.TaskID, Launcher: launcher, Message: "Retry the refused native continuation"}
	args := []string{task.TaskID, "--message", logical.Message}
	if launcher != "" {
		args = append(args, "--launcher", launcher)
	}
	before, recordBefore, requestsBefore := nativeRetrySnapshot(t, session, task.TaskID)
	code, _, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) })
	after, recordAfter, requestsAfter := nativeRetrySnapshot(t, session, task.TaskID)
	if !reflect.DeepEqual(before.Claim, after.Claim) || !reflect.DeepEqual(recordBefore, recordAfter) || !reflect.DeepEqual(requestsBefore, requestsAfter) {
		t.Fatal("pre-handoff refusal changed service state")
	}
	config.AgentDefinitionDirs = prevDirs
	config.ReloadAgentDefinitions()
	if code == 0 || !strings.Contains(stderr, missingPath) {
		t.Fatalf("missing agent: exit=%d stderr=%s", code, stderr)
	}
	command, found, err := session.PeekAction("native-resume-command", logical)
	if err != nil || !found || command.Phase != "pending" {
		t.Fatalf("command: %+v %t %v", command, found, err)
	}
	var saved nativeResumeIntent
	if err := json.Unmarshal(command.Result, &saved); err != nil {
		t.Fatal(err)
	}
	child, found, err := session.PeekAction("task-launch", launchReceiptInput{task.TaskID, saved.Input})
	if err != nil || !found || child.Phase != "prepared" {
		t.Fatalf("launch: %+v %t %v", child, found, err)
	}
	return session, args, logical, command, saved
}

func nativeRetrySnapshot(t *testing.T, session *remote.Session, task string) (api.Task, board.ExecutionRecord, []api.CollabRequest) {
	t.Helper()
	card, err := session.Project.Show(t.Context(), task)
	if err != nil {
		t.Fatal(err)
	}
	record, err := session.Project.ExecutionRecord(t.Context(), task)
	if err != nil {
		t.Fatal(err)
	}
	requests, err := session.Project.Requests(t.Context(), task)
	if err != nil {
		t.Fatal(err)
	}
	return card, record, requests
}

func TestRefusedNativeResumeDecidesAgain(t *testing.T) {
	for _, mode := range []string{"alive", "unknown", "launcher", "missing-launch", "native", "damaged-launch"} {
		t.Run(mode, func(t *testing.T) {
			launcher := ""
			if mode == "launcher" {
				launcher = "tmux"
			}
			session, args, logical, prior, saved := refusedNativeFixture(t, launcher)
			child, _, err := session.BeginActionGated("task-launch", launchReceiptInput{logical.Task, saved.Input}, false, nil)
			if err != nil {
				t.Fatal(err)
			}
			childPath, childExecution := child.Path, child.Value.ExecutionID
			if err := child.Close(); err != nil {
				t.Fatal(err)
			}
			if mode == "missing-launch" {
				if err := os.Remove(childPath); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "damaged-launch" {
				if err := os.WriteFile(childPath, []byte("invalid JSON"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			status := "alive"
			if mode == "unknown" {
				status = "unknown"
			}
			if mode == "native" {
				status = "stopped"
			}
			stubProbe(t, observedAs(status, false))
			before, recordBefore, requestsBefore := nativeRetrySnapshot(t, session, logical.Task)
			root, err := session.LocalDataRoot()
			if err != nil {
				t.Fatal(err)
			}
			receiptCount := len(receiptFiles(t, root))
			code, _, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) })
			after, recordAfter, requestsAfter := nativeRetrySnapshot(t, session, logical.Task)
			command, found, err := session.PeekAction("native-resume-command", logical)
			if err != nil || !found {
				t.Fatalf("command: %t %v", found, err)
			}
			if command.ExecutionID != prior.ExecutionID {
				t.Fatal("decision identity rotated")
			}
			switch mode {
			case "native":
				if len(receiptFiles(t, root)) != receiptCount {
					t.Fatal("native retry created another receipt")
				}
				if code != 0 || after.Claim.Generation != before.Claim.Generation+1 || after.Claim.ExecutionID != childExecution || command.Phase != "complete" {
					t.Fatalf("native: exit=%d claim=%+v command=%+v stderr=%s", code, after.Claim, command, stderr)
				}
				// The exact original child was completed, rather than a second launch receipt being used.
				var completed remote.LocalAction
				data, err := os.ReadFile(childPath)
				if err != nil || json.Unmarshal(data, &completed) != nil || completed.Phase != "complete" || completed.ExecutionID != childExecution {
					t.Fatalf("child: %+v %v", completed, err)
				}
			case "launcher", "damaged-launch":
				want := config.Text("remote.launcher_requires_takeover")
				if mode == "damaged-launch" {
					want = config.Text("remote.launch_receipt_damaged")
				}
				if code != 1 || strings.TrimSpace(stderr) != "kander: "+want {
					t.Fatalf("refusal: exit=%d stderr=%q want=%q", code, stderr, want)
				}
				if !reflect.DeepEqual(command, prior) || !reflect.DeepEqual(requestsAfter, requestsBefore) {
					t.Fatal("refusal changed command or requests")
				}
			default:
				if code != 0 || len(requestsAfter) != len(requestsBefore)+1 {
					t.Fatalf("queue: exit=%d requests=%+v stderr=%s", code, requestsAfter, stderr)
				}
			}
			if mode != "native" && (!reflect.DeepEqual(before.Claim, after.Claim) || !reflect.DeepEqual(recordBefore, recordAfter)) {
				t.Fatal("retry changed execution authority")
			}
		})
	}
}

func TestPendingNativeResumeReplaysHandedOffLaunchWithoutProbing(t *testing.T) {
	for _, phase := range []string{"claim-pending", "unresolved", "failed"} {
		t.Run(phase, func(t *testing.T) {
			session, args, logical, prior, saved := refusedNativeFixture(t, "")
			journal, _, err := session.BeginActionGated("task-launch", launchReceiptInput{logical.Task, saved.Input}, false, nil)
			if err != nil {
				t.Fatal(err)
			}
			journal.Value.Phase = phase
			if err := journal.Save(); err != nil {
				t.Fatal(err)
			}
			path := journal.Path
			if err := journal.Close(); err != nil {
				t.Fatal(err)
			}
			probe := stubProbe(t, observedAs("alive", false))
			before, recordBefore, requestsBefore := nativeRetrySnapshot(t, session, logical.Task)
			code, _, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) })
			key := "remote.launch_reconciliation_required"
			if phase == "failed" {
				key = "remote.native_attempt_settled"
			}
			if code != 1 || strings.TrimSpace(stderr) != "kander: "+config.Text(key, path) || probe.calls.Load() != 0 {
				t.Fatalf("replay: exit=%d probes=%d stderr=%s", code, probe.calls.Load(), stderr)
			}
			after, recordAfter, requestsAfter := nativeRetrySnapshot(t, session, logical.Task)
			command, _, err := session.PeekAction("native-resume-command", logical)
			if err != nil || !reflect.DeepEqual(command, prior) || !reflect.DeepEqual(before.Claim, after.Claim) || !reflect.DeepEqual(recordBefore, recordAfter) || !reflect.DeepEqual(requestsBefore, requestsAfter) {
				t.Fatal("replay changed authority, requests, or command")
			}
		})
	}
}

func TestPendingUnhandedNativeResumeRefusesSelfClaimWithoutWriting(t *testing.T) {
	f := newUnresumableFixture(t, "native-redecide-claim")
	f.claim(t, nil)
	logical := nativeResumeReceipt{Task: f.card.TaskID, Message: "Retry the unhanded command"}
	journal, _, err := f.session.BeginAction("native-resume-command", logical)
	if err != nil {
		t.Fatal(err)
	}
	saved := nativeResumeIntent{Input: takeoverInput(logical.Task, "", logical.Message, nil, DispatchOptions{Decision: "native-resume:" + journal.Value.ExecutionID}, false)}
	journal.Value.Result, err = json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	journal.Value.Phase = "pending"
	if err := journal.Save(); err != nil {
		t.Fatal(err)
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}
	child, _, err := f.session.BeginAction("task-launch", launchReceiptInput{logical.Task, saved.Input})
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Close(); err != nil {
		t.Fatal(err)
	}
	prior, _, err := f.session.PeekAction("native-resume-command", logical)
	if err != nil {
		t.Fatal(err)
	}
	probe := stubProbe(t, observedAs("stopped", false))
	code, _, stderr := commandtest.Capture(func() int { return RunResumeRemote([]string{logical.Task, "--message", logical.Message}) })
	if code != 1 || strings.TrimSpace(stderr) != "kander: "+config.Text("launch.self_claim_has_no_session", logical.Task, board.ExecutionClaim) || probe.calls.Load() != 0 {
		t.Fatalf("refusal: exit=%d probes=%d stderr=%s", code, probe.calls.Load(), stderr)
	}
	command, _, err := f.session.PeekAction("native-resume-command", logical)
	_, _, requests := nativeRetrySnapshot(t, f.session, logical.Task)
	if err != nil || !reflect.DeepEqual(command, prior) || len(requests) != 0 {
		t.Fatal("self-claim refusal changed command or requests")
	}
}

func TestNativeResumeWouldStartByHandoff(t *testing.T) {
	for _, phase := range []string{"absent", "prepared", "complete", "pending"} {
		for _, childPhase := range []string{"absent", "prepared", "session-ready", "claim-pending", "launching", "prompt-attempted", "unresolved", "complete", "failed", "future"} {
			for _, continuation := range []bool{false, true} {
				for _, native := range []bool{false, true} {
					name := fmt.Sprintf("%s/%s/continue=%t/native=%t", phase, childPhase, continuation, native)
					t.Run(name, func(t *testing.T) {
						var command, child *remote.LocalAction
						if phase != "absent" {
							data, err := json.Marshal(nativeResumeIntent{Input: remoteLaunchInput{Native: native}, CompletedExecution: "current"})
							if err != nil {
								t.Fatal(err)
							}
							command = &remote.LocalAction{Phase: phase, Result: data}
						}
						if childPhase != "absent" {
							child = &remote.LocalAction{Phase: childPhase}
						}
						want := continuation
						if phase == "pending" && childPhase != "absent" && childPhase != "prepared" && childPhase != "session-ready" {
							want = childPhase == "failed" && !native
						}
						if got := nativeResumeWouldStart(command, child, continuation, "current"); got != want {
							t.Fatalf("native=%t continue=%t got=%t want=%t", native, continuation, got, want)
						}
						if phase == "complete" && nativeResumeWouldStart(command, child, continuation, "later") {
							t.Fatal("completed older execution starts again")
						}
					})
				}
			}
		}
	}
}
