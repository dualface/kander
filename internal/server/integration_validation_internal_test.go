package server

import (
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
)

func TestClosedTargetMismatchFormatting(t *testing.T) {
	closed := strings.Repeat("a", 40)
	requested := strings.Repeat("b", 40)

	t.Run("non_closed_status_reports_plan_not_closed_remedy", func(t *testing.T) {
		msg := closedTargetMismatch("20261207-m1-task", "20261207-g-group", board.ReviewProgress{
			Status:      "pending",
			PlanID:      "plan-open",
			PlanMembers: []string{"20261207-m1-task", "20261207-m2-task"},
			PlanTarget:  closed,
		}, requested)
		for _, want := range []string{
			"integration requires the closed review target " + closed + " of member 20261207-m1-task; the request names " + requested + " (review status pending)",
			"review plan plan-open (members: 20261207-m1-task, 20261207-m2-task; closed target: " + closed + ")",
			"this plan is not closed yet; finish and close its open batches",
		} {
			if !strings.Contains(msg, want) {
				t.Fatalf("missing %q in %q", want, msg)
			}
		}
	})

	t.Run("rebind_cycles_reports_rebind_remedy", func(t *testing.T) {
		msg := closedTargetMismatch("20261207-m1-task", "20261207-g-group", board.ReviewProgress{
			Status:       "requirements-needed",
			PlanID:       "plan-rebind",
			PlanMembers:  []string{"20261207-m1-task", "20261207-m2-task"},
			PlanTarget:   closed,
			RebindCycles: map[string]string{"20261207-m2-task": "cycle-2"},
		}, requested)
		for _, want := range []string{
			"(review status requirements-needed)",
			"review plan plan-rebind",
			"rebind with `rebind_cycles` from `kander review progress`",
		} {
			if !strings.Contains(msg, want) {
				t.Fatalf("missing %q in %q", want, msg)
			}
		}
	})

	t.Run("standalone_closed_mismatch_omits_group_only_remedies", func(t *testing.T) {
		msg := closedTargetMismatch("20261207-solo-task", "", board.ReviewProgress{
			Status:      "closed",
			PlanID:      "plan-solo",
			PlanMembers: []string{"20261207-solo-task"},
			PlanTarget:  closed,
		}, requested)
		for _, want := range []string{
			"review plan plan-solo (members: 20261207-solo-task; closed target: " + closed + ")",
			"rerun delivery with commit " + closed,
			"kander review extend-plan",
		} {
			if !strings.Contains(msg, want) {
				t.Fatalf("missing %q in %q", want, msg)
			}
		}
		for _, forbid := range []string{"review status", "group delivery", "snippets/failure-recovery.md"} {
			if strings.Contains(msg, forbid) {
				t.Fatalf("unexpected %q in %q", forbid, msg)
			}
		}
	})
}
