package next

import (
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestDeriveHandedOffState(t *testing.T) {
	t.Parallel()
	taskText := baseCardText("- HANDOFF_TO: 20261218-demo-next-task\n", "- SELF_REVIEW: PASS\n", "")
	res := Derive(Snapshot{
		Task: api.Task{
			TaskID: testTaskID,
			State:  "handed_off",
			Text:   taskText,
		},
	})
	testassert.Eq(t, res.TaskID, testTaskID)
	testassert.Eq(t, res.State, "handed_off")
	testassert.Eq(t, res.Phase, "handed-off")
	testassert.Eq(t, len(res.Commands), 0, "handed_off must expose no completion or delivery commands")
}
