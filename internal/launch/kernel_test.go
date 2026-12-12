package launch

import (
	"bytes"
	"os"
	"reflect"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/remote"
	receipt "github.com/dualface/kander/v2/internal/statemachine/clientlaunchreceipt"
)

func TestLaunchReceiptRefusalLeavesJournalUntouched(t *testing.T) {
	s := &remote.Session{Home: t.TempDir(), ServerURL: "https://example.invalid", Info: api.Project{ID: "project"}}
	j, _, err := s.BeginAction("task-launch", "executor")
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	checkRefusal := func(fn func() error) {
		t.Helper()
		before := j.Value
		raw, err := os.ReadFile(j.Path)
		if err != nil {
			t.Fatal(err)
		}
		if err := fn(); err == nil {
			t.Fatal("expected kernel refusal")
		}
		after, err := os.ReadFile(j.Path)
		if err != nil || !reflect.DeepEqual(before, j.Value) || !bytes.Equal(raw, after) {
			t.Fatalf("refusal mutated journal in %s: %v", before.Phase, err)
		}
	}
	step := func(event receipt.Event) {
		t.Helper()
		if err := saveLaunchTransition(j, event, true); err != nil {
			t.Fatalf("%T: %v", event, err)
		}
	}
	refuse := func(event receipt.Event) {
		t.Helper()
		checkRefusal(func() error { return saveLaunchTransition(j, event, true) })
	}
	refuse(receipt.MarkCommandSent{})
	claim := func() error {
		return freezeRemoteLaunch(j, "task", api.ClaimRequest{ExecutionID: j.Value.ExecutionID}, nil, false, "")
	}
	if err := claim(); err != nil {
		t.Fatal(err)
	}
	checkRefusal(claim)
	step(receipt.BeginDeferred{})
	refuse(receipt.BeginDeferred{})
	refuse(receipt.EnterLaunching{})
	step(receipt.ReadyDeferred{})
	refuse(receipt.BeginDeferred{})
	step(receipt.EnterLaunching{})
	refuse(receipt.EnterPromptAttempted{})
	refuse(receipt.Complete{})
	if stopped, err := restartLaunchDecision(j); err != nil || !stopped {
		t.Fatalf("pre-send restart: %v %v", stopped, err)
	}
	step(receipt.MarkCommandSent{})
	refuse(receipt.AutoFail{})
	refuse(receipt.MarkCommandSent{})
	if stopped, err := restartLaunchDecision(j); err != nil || stopped {
		t.Fatalf("post-send restart: %v %v", stopped, err)
	}
	step(receipt.EnterPromptAttempted{})
	refuse(receipt.EnterPromptAttempted{})
	step(receipt.Complete{})
	refuse(receipt.Unresolve{})
	refuse(receipt.Prepare{})
	checkRefusal(claim)
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := restartLaunchDecision(j); err == nil {
		t.Fatal("accepted a released journal handle")
	}
}

func TestLaunchReceiptDecisionMatrix(t *testing.T) {
	for _, phase := range []string{"prepared", "allocating-session", "session-ready", "claim-pending", "launching", "prompt-attempted", "failed", "complete", "unresolved", "unknown"} {
		for _, command := range []string{"", remote.AgentCommandPending, remote.AgentCommandSent, "unknown"} {
			for _, window := range []string{"", "tmux:window"} {
				for _, allocation := range []string{"", remote.AllocationPending, remote.AllocationReady} {
					action := remote.LocalAction{Phase: phase, AgentCommand: command, Window: window, AllocationState: allocation}
					proof := action.LaunchStopProof()
					want := (phase == "claim-pending" || phase == "launching") && command == remote.AgentCommandPending && window == ""
					if proof.Stopped != want {
						t.Fatalf("%s/%s/%s/%s: %+v", phase, command, window, allocation, proof)
					}
				}
			}
		}
	}
}

func TestLaunchReceiptLiveJudgment(t *testing.T) {
	for i := 0; i < 16; i++ {
		superseded, known, evidence, attempted := i&1 != 0, i&2 != 0, i&4 != 0, i&8 != 0
		want := verdictKeep
		if superseded {
			want = verdictSuperseded
		} else if known && !evidence && !attempted {
			want = verdictCleanup
		}
		got := judgeLaunchPlan(superseded, known, evidence, attempted)
		if got != want {
			t.Fatalf("judgment %04b: %v want %v", i, got, want)
		}
		for _, unknown := range []bool{false, true} {
			for _, closeErr := range []string{"", "failed"} {
				failure := LaunchFailure{Verdict: got, DeliveryUnknown: unknown, CloseError: closeErr}
				if liveLaunchCleanup(&failure) != (want == verdictCleanup && !unknown && closeErr == "") {
					t.Fatalf("unsafe settlement: %+v", failure)
				}
			}
		}
	}
}
