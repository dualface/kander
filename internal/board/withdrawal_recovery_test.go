package board

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// This fixture contains the card move and exclusion originally written by
// v2 at 5a1c1453. Other writes in the same transaction are immaterial here.
func TestRecoverLegacyGroupWithdrawal(t *testing.T) {
	for _, tc := range []struct {
		name    string
		change  func(*OperationRecord, *ReviewExclusion)
		recover bool
	}{
		{name: "original", recover: true},
		{name: "wrong group", change: func(_ *OperationRecord, e *ReviewExclusion) { e.TaskGroup = "20261209-other-group" }},
		{name: "wrong decision", change: func(_ *OperationRecord, e *ReviewExclusion) { e.Decision = "elsewhere" }},
		{name: "wrong cycle", change: func(_ *OperationRecord, e *ReviewExclusion) { e.Cycle = "other" }},
		{name: "wrong result", change: func(_ *OperationRecord, e *ReviewExclusion) { e.Result = "completed" }},
		{name: "another operation", change: func(_ *OperationRecord, e *ReviewExclusion) { e.ExclusionID = "different" }},
		{name: "missing original", change: func(r *OperationRecord, _ *ReviewExclusion) { r.Files = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := tempBoard(t)
			data, err := os.ReadFile(filepath.Join("testdata", "reopened-group-archive.json"))
			if err != nil {
				t.Fatal(err)
			}
			var r OperationRecord
			if err = json.Unmarshal(data, &r); err != nil {
				t.Fatal(err)
			}
			orig := &r.Entries[0]
			orig.From, orig.To = filepath.FromSlash(orig.From), filepath.FromSlash(orig.To)
			f := &r.Files[0]
			f.Path = filepath.FromSlash(f.Path)
			var e ReviewExclusion
			if err = json.Unmarshal([]byte(f.After), &e); err != nil {
				t.Fatal(err)
			}
			id := e.TaskID
			writeControl(t, filepath.Join(root, orig.To, "spec.md"), orig.Text)
			if err = ensureControl(root); err != nil {
				t.Fatal(err)
			}
			if err = writeJSON(root, control(root, "versions", id+".json"), versionRecord{Revision: r.Revisions[id], OperationID: r.ID, ContractFrozen: true}, true); err != nil {
				t.Fatal(err)
			}
			if tc.change != nil {
				tc.change(&r, &e)
			}
			b, err := json.Marshal(e)
			if err != nil {
				t.Fatal(err)
			}
			f.After = string(b)
			if err = writeJSON(root, control(root, "operations", "committed", r.ID+".json"), r, true); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err = RecoverTransactions(root); err != nil {
					t.Fatal(err)
				}
				p, err := IntegrationReviewProgress(root, id)
				if tc.recover {
					if err != nil || p.Status != "excluded" || p.Exclusion == nil || p.Exclusion.Decision != "withdraw-old" {
						t.Fatalf("original not recovered: %+v %v", p, err)
					}
				} else if err == nil || p.Status == "excluded" || !strings.Contains(err.Error(), id) {
					t.Fatalf("invalid withdrawal accepted or unnamed: %+v, %v", p, err)
				}
			}
		})
	}
}

func TestGroupWithdrawalAfterPlanPruning(t *testing.T) {
	root := tempBoard(t)
	id := pruneCard(t, root, "closed-plan-member", "20261209-reopened-group")
	plan := gatePlan(t, root, []string{id}, archiveRequirements())
	report := archiveWithReport(t, root, id)
	if report.Err != nil || len(report.Plans) != 1 || report.Plans[0] != plan.PlanID {
		t.Fatalf("prune did not remove the plan: %+v", report)
	}
	receipt, err := readPruneReceipt(root, id)
	if err != nil || receipt.Withdrawal == nil || receipt.Withdrawal.PlanID != plan.PlanID {
		t.Fatalf("prune receipt: %+v %v", receipt, err)
	}
	original := *receipt.Withdrawal
	for _, cut := range []string{"complete", "original still present"} {
		if cut == "original still present" {
			if err = writeJSON(root, reviewPath(root, "exclusions", id+".json"), original, true); err != nil {
				t.Fatal(err)
			}
		}
		p, err := IntegrationReviewProgress(root, id)
		if err != nil || p.Status != "excluded" || p.Exclusion.PlanID != plan.PlanID {
			t.Fatalf("%s: %+v %v", cut, p, err)
		}
	}
	conflict := original
	conflict.Reason = "different decision basis"
	if err := writeJSON(root, reviewPath(root, "exclusions", id+".json"), conflict, true); err != nil {
		t.Fatal(err)
	}
	if p, err := IntegrationReviewProgress(root, id); err == nil || p.Status == "excluded" {
		t.Fatalf("accepted conflicting copies at the cleanup cut: %+v, %v", p, err)
	}
	if err := writeJSON(root, reviewPath(root, "exclusions", id+".json"), original, true); err != nil {
		t.Fatal(err)
	}
	if _, err = PruneArchived(root); err != nil {
		t.Fatal(err)
	}
	receipt.Withdrawal.Decision = "unrelated"
	if err = writeJSON(root, control(root, "groups", pruneControlGroup, pruneReceiptName(id)), receipt, true); err != nil {
		t.Fatal(err)
	}
	if p, err := IntegrationReviewProgress(root, id); err == nil || p.Status == "excluded" {
		t.Fatalf("accepted an unrelated cancellation: %+v %v", p, err)
	}
}
