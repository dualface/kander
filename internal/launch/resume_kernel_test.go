package launch

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/clientresume"
)

// Denied events must return before even the in-memory value or the file
// changes. A zero ActionJournal has no writer, so a write also panics.
func TestNativeResumeDeniedTransitionsDoNotWrite(t *testing.T) {
	for _, test := range []struct {
		phase string
		event clientresume.Event
	}{
		{"prepared", clientresume.Freeze{SameTask: true, Native: true, Confirmed: true}},
		{"pending", clientresume.Redecide{Handed: true}},
		{"pending", clientresume.Finish{SameInput: true, ChildMatches: false, ExecutionKnown: true, RoundReady: true}},
		{"complete", clientresume.Rotate{Stopped: true}},
		{"unknown", clientresume.Rotate{Stopped: true, SameExecution: true}},
	} {
		before := remote.LocalAction{ExecutionID: "original", Phase: test.phase, Result: json.RawMessage("{}")}
		j := &remote.ActionJournal{Value: before}
		if err := saveResumeStep(j, test.event, nil); err == nil || !reflect.DeepEqual(j.Value, before) {
			t.Fatalf("%#v altered journal or was allowed", test.event)
		}
	}
}

func TestNativeResumeRefusesMismatchedChild(t *testing.T) {
	opts := DispatchOptions{Decision: "native-resume:parent", ID: "round"}
	input := takeoverInput("task", "", "resume", nil, opts, true)
	data, err := json.Marshal(nativeResumeIntent{Input: input, Options: opts, NewRound: true})
	if err != nil {
		t.Fatal(err)
	}
	command := remote.LocalAction{ExecutionID: "parent", Phase: "pending", Result: data}
	result := StartResult{TaskID: "task", executionID: "new"}
	child := remote.LocalAction{TaskID: "task", ExecutionID: "new", Phase: "complete"}
	check := func() error {
		_, err := completedResumeChild(stubReceiptReader{child, true}, &command, input, opts, true, result)
		return err
	}
	if err := check(); err != nil {
		t.Fatal(err)
	}
	command.ExecutionID = "other-parent"
	if err := check(); err == nil {
		t.Fatal("accepted a different decision")
	}
	command.ExecutionID = "parent"
	child.ExecutionID = "old"
	if err := check(); err == nil {
		t.Fatal("accepted a stale child")
	}
	child.ExecutionID = "new"
	child.Phase = "launching"
	if err := check(); err == nil {
		t.Fatal("accepted an unfinished child")
	}
	child.Phase = "complete"
	opts.ID = "another-round"
	if err := check(); err == nil {
		t.Fatal("accepted a different round")
	}
}

func TestResumeRequiresStopAndCurrentRound(t *testing.T) {
	if sameResumeExecution(&api.ClaimView{ExecutionID: "e", Generation: 2}, remote.Credential{ExecutionID: "e", Generation: 1}) {
		t.Fatal("accepted a credential from an earlier generation")
	}
	for _, status := range []string{"alive", "unknown", ""} {
		obs := localObservation{Presence: api.AgentObservation{Status: status}}
		if refuseUnprovenStop("task", obs, false) == nil || resumeAllows(clientresume.Release{Found: true, Stopped: status == "stopped"}) {
			t.Fatalf("%s authorized restart or release", status)
		}
	}
	obs := localObservation{Presence: api.AgentObservation{Status: "stopped"}, ReceiptProof: true}
	if refuseUnprovenStop("task", obs, true) == nil || refuseUnprovenStop("task", obs, false) != nil {
		t.Fatal("incorrect receipt-only stop proof")
	}
	if checkResumeRequest(api.CollabRequest{Status: api.RequestOpen, TargetGeneration: 2}, 3) == nil {
		t.Fatal("accepted an earlier generation")
	}
}

func TestNativeResumeFlushFailureBeforeHandoff(t *testing.T) {
	skipOnWindows(t)
	session, task, _ := remoteGitFixture(t, "resume-flush")
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g1"))
	if _, err := StartRemote("claude", "tmux", task.TaskID); err != nil {
		t.Fatal(err)
	}
	before := markRemoteExecutorStopped(t, session, task.TaskID)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g2"))
	args := []string{task.TaskID, "--message", "continue after flush"}
	injected := false
	restore := remote.UseActionSyncForTest(func(root, path string) error {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var action remote.LocalAction
		if err := json.Unmarshal(data, &action); err != nil {
			return err
		}
		if action.Kind == "native-resume-command" && action.Phase == "pending" {
			injected = true
			return errors.New("injected flush failure")
		}
		return nil
	})
	defer restore()
	if RunResumeRemote(args) == 0 || !injected {
		t.Fatal("resume did not stop at the pending flush")
	}
	restore()
	current, err := session.Project.Show(t.Context(), task.TaskID)
	if err != nil || current.Claim.ExecutionID != before.ExecutionID {
		t.Fatalf("handoff before flush: %+v %v", current.Claim, err)
	}
	if RunResumeRemote(args) != 0 {
		t.Fatal("pending decision could not be retried")
	}
	current, err = session.Project.Show(t.Context(), task.TaskID)
	if err != nil || current.Claim.Generation != before.Generation+1 {
		t.Fatalf("retry: %+v %v", current.Claim, err)
	}
}
