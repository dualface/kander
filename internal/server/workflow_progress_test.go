package server_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestWorkflowCancellationReadsAuthorizedResult(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	host := f.project("executor")
	for _, tc := range []struct {
		name, result, reference string
		authorized              bool
	}{
		{"cancel", "cancelled", "withdraw-scope", true},
		{"different-result", "wontfix", "withdraw-scope", false},
		{"different-decision", "cancelled", "other-decision", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task := backlogTask(t, host, tc.name, "")
			move := api.Move{State: "archived", Result: tc.result, Reason: "scope withdrawn", Decision: tc.reference}
			testassert.NoErr(t, testassert.ErrOf(host.Move(t.Context(), "", task.TaskID, move, nil)))

			card, err := host.Show(t.Context(), task.TaskID)
			testassert.False(t, err != nil || card.State != "archived", "archive: %s, %v", card.State, err)

			body, ok := board.SectionBody(card.Text, "LIFECYCLE_DECISION")
			testassert.True(t, ok, "missing lifecycle decision")

			lines := strings.Split(strings.TrimSpace(body), "\n")
			var decision struct {
				Reference string `json:"decision_reference"`
				Reason    string `json:"reason"`
			}
			testassert.NoErr(t, json.Unmarshal([]byte(lines[len(lines)-1]), &decision))

			result := board.MetadataFrom(card.Text, board.FieldResult)
			testassert.False(t, result != tc.result || decision.Reference != tc.reference || decision.Reason != move.Reason, "stored result %q, decision %+v", result, decision)

			if got := result == "cancelled" && decision.Reference == "withdraw-scope"; got != tc.authorized {
				t.Fatalf("authorized cancellation: %t", got)
			}
		})
	}
}
