package next

import (
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestScheduledNext(t *testing.T) {
	f := &api.TaskFlow{Role: board.HandoffRoleHead, Next: "successor", Action: "kander start plan " + testTaskID + " successor"}
	s := Snapshot{Task: api.Task{TaskID: testTaskID, State: "todo", Flow: f}}
	result := Derive(s)
	testassert.Eq(t, strings.Join(result.Commands, " "), f.Action)
	f.Status = "active"
	s.Task.State, s.Task.Claim = "working", standingClaim()
	result = Derive(s)
	testassert.Eq(t, result.Phase, "handoff-stage")
	testassert.Eq(t, len(result.Commands), 0)
	testassert.Contains(t, result.Step, "KANDER_HANDOFF_STAGE")
	f.Action = "kander start recover " + testTaskID
	f.Reason = api.CodeStopWriteRequired
	result = Derive(s)
	testassert.Eq(t, result.Phase, "handoff-recovery")
	testassert.Contains(t, result.Step, api.CodeStopWriteRequired)
	s.Task.State = "handed_off"
	f.Reason, f.Finish, f.Outcome, f.Action = "", "complete", "delivered", "kander start report successor"
	result = Derive(s)
	testassert.Eq(t, strings.Join(result.Commands, " "), f.Action)
	testassert.Contains(t, result.Step, "delivered")
}
