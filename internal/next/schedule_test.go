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
	testassert.Contains(t, result.Step, "Cleanup is complete")
	testassert.NotContains(t, result.Step, "Preserve the checkout")
	f.Finish, f.Outcome, f.Action = "", "pending", ""
	result = Derive(s)
	testassert.Eq(t, len(result.Commands), 0)
	testassert.NotContains(t, result.Step, "Cleanup .")
	s.Task.State = "done"
	f.Role, f.Finish, f.Outcome, f.Action = board.HandoffRoleTail, "complete", "delivered", "kander start report " + testTaskID
	result = Derive(s)
	testassert.Eq(t, result.Phase, "report")
	testassert.Eq(t, strings.Join(result.Commands, " "), f.Action)
	testassert.True(t, result.Read != nil && result.Read.File == "KANDER-REPORTING-RULES.md")
	s.Task.State = "todo"
	s.Task.Claim = nil
	s.Task.Flow = &api.TaskFlow{Role: board.HandoffRoleStandalone, Status: board.AuthorizationStatusRevoked}
	result = Derive(s)
	testassert.Eq(t, result.Phase, "start")
}

func scheduledDeriveCases() []deriveCase {
	return []deriveCase{
		{
			name: "extra_scheduled_todo_head",
			snap: Snapshot{
				Task: api.Task{
					TaskID:   testTaskID,
					State:    "todo",
					Revision: 4,
					Text:     validBacklogCard(),
					Flow:     &api.TaskFlow{Role: board.HandoffRoleHead, Next: "20261218-demo-next-task", Action: "kander start plan " + testTaskID + " 20261218-demo-next-task"},
				},
				CWD: testCWD,
			},
			wantPhase:       "schedule",
			wantRead:        &readScheduledCreate,
			wantCmdContains: []string{"kander start plan " + testTaskID + " 20261218-demo-next-task"},
		},
		{
			name: "extra_supervised_stage",
			snap: Snapshot{
				Task: api.Task{
					TaskID:   testTaskID,
					State:    "working",
					Revision: 5,
					Text:     validBacklogCard(),
					Claim:    standingClaim(),
					Flow:     &api.TaskFlow{Role: board.HandoffRoleHead, Next: "20261218-demo-next-task", Status: board.AuthorizationStatusActive},
				},
				CWD: testCWD,
			},
			wantPhase:     "handoff-stage",
			wantRead:      &readScheduledCheckout,
			wantEmptyCmds: true,
		},
		{
			name: "extra_supervised_recovery",
			snap: Snapshot{
				Task: api.Task{
					TaskID:   testTaskID,
					State:    "working",
					Revision: 5,
					Text:     validBacklogCard(),
					Claim:    standingClaim(),
					Flow:     &api.TaskFlow{Role: board.HandoffRoleHead, Next: "20261218-demo-next-task", Status: board.AuthorizationStatusActive, Action: "kander start recover " + testTaskID, Reason: api.CodeStopWriteRequired},
				},
				CWD: testCWD,
			},
			wantPhase:       "handoff-recovery",
			wantRead:        &readScheduledRecovery,
			wantCmdContains: []string{"kander start recover " + testTaskID},
		},
		{
			name: "extra_completed_chain_tail_done",
			snap: Snapshot{
				Task: api.Task{
					TaskID:   testTaskID,
					State:    "done",
					Revision: 12,
					Text:     validBacklogCard(),
					Flow:     &api.TaskFlow{Role: board.HandoffRoleTail, Finish: "complete", Outcome: "delivered", Action: "kander start report " + testTaskID},
				},
				CWD: testCWD,
			},
			wantPhase:       "report",
			wantRead:        &readReporting,
			wantCmdContains: []string{"kander start report " + testTaskID},
		},
	}
}
