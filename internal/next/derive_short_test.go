package next

import (
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/testassert"
)

func allDeriveCases() []deriveCase {
	cases := append(deriveCases(), scheduledDeriveCases()...)
	return append(cases, handoffDeriveCases(cases)...)
}

func handoffDeriveCases(cases []deriveCase) []deriveCase {
	run := "kander review --task " + testTaskID + " --batch-id batch-1 "
	want := map[string][]string{
		"4a_working_no_review_plan":                   {"kander review plan " + testCWD + " <absolute-plan.json>", "kander review plan --schema"},
		"5_working_batch_missing_required_role":       {run + "--requirements-file <absolute-requirements.json> " + testCWD, "kander review --schema"},
		"6b_working_unassigned_finding":               {"kander review assign " + testCWD + " <absolute-assignment.json>"},
		"6c_working_undisposed_finding":               {"kander review disposition " + testCWD + " <absolute-author-record.json> 7"},
		"6d_working_fixed_on_head_needs_rereview":     {run + "--previous-run-id run-1 --advance-file <absolute-advance.json> " + testCWD},
		"7d_working_next_actions_rerun_current_cycle": {run + testCWD, " <task-goal|absolute-spec-path>"},
		"9_working_batches_closed_plan_unsealed":      {"kander review extend-plan " + testCWD + " <absolute-extension.json>"},
	}
	var out []deriveCase
	for _, tc := range cases {
		commands, ok := want[tc.name]
		if !ok {
			continue
		}
		tc.name = "handoff_" + tc.name
		tc.snap.Task.HandoffBase = testBase
		tc.wantCmdContains, tc.wantStepSubstr = commands, nil
		tc.wantCmdExcludes = []string{"review open", "review dispose", "--card-context", "--advance-reason", "--seal"}
		switch {
		case strings.HasSuffix(tc.name, "plan_unsealed"):
			tc.wantRead = &readReviewBatches
		case tc.wantPhase == "implement":
			tc.wantRead = &readScheduledCheckout
		}
		out = append(out, tc)
	}
	return out
}

func TestStandaloneReviewCommandsNeedNoHandWrittenEvidenceFields(t *testing.T) {
	for _, tc := range deriveCases() {
		if tc.snap.Task.HandoffBase != "" {
			continue
		}
		joined := strings.Join(Derive(tc.snap).Commands, "\n")
		for _, placeholder := range []string{"<absolute-plan.json>", "<absolute-requirements.json>", "<absolute-assignment.json>", "<absolute-advance.json>", "<frozen-task-context-path>"} {
			testassert.NotContains(t, joined, placeholder, tc.name)
		}
	}
}

func TestRunWithoutFindingsIsDisposedWithoutAFile(t *testing.T) {
	for _, tc := range deriveCases() {
		if tc.name != "6b_working_unassigned_finding" {
			continue
		}
		view := *tc.snap.BatchView
		view.Runs = []board.ReviewRunView{{Run: view.Runs[0].Run, Findings: &board.ReviewFindings{}}}
		tc.snap.BatchView = &view
		testassert.Eq(t, strings.Join(Derive(tc.snap).Commands, "\n"), "kander review dispose "+testCWD+" run-1")
		return
	}
	t.Fatal("case not found")
}
