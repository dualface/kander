package board

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The started members were archived by the service at 43850583. The fixtures
// preserve their archive image, exclusion, revisions, entry moves and plan
// pointer writes. The older backlog fixture contains only the archive record.
func TestRecoverLegacyGroupWithdrawal(t *testing.T) {
	for _, tc := range []struct {
		name            string
		history         string
		legacyOriginal  bool
		corruptOriginal bool
		dropRevision    uint64
		clearCreation   bool
		badReceipt      bool
		change          func(*OperationRecord, *ReviewExclusion)
		recover         bool
	}{
		{name: "unplanned original", recover: true},
		{name: "planned original", history: "planned", recover: true},
		{name: "legacy matching live original", history: "planned", legacyOriginal: true, recover: true},
		{name: "legacy conflicting live original", history: "planned", legacyOriginal: true, corruptOriginal: true},
		{name: "planned missing identity", history: "planned", change: func(_ *OperationRecord, e *ReviewExclusion) { e.PlanID = "" }},
		{name: "planned wrong identity", history: "planned", change: func(_ *OperationRecord, e *ReviewExclusion) { e.PlanID = "other-plan" }},
		{name: "absent earlier revision", dropRevision: 2},
		{name: "revision one lacks creation", clearCreation: true},
		{name: "archive alone", history: "backlog"},
		{name: "damaged compact receipt", badReceipt: true},
		{name: "invented plan", change: func(_ *OperationRecord, e *ReviewExclusion) { e.PlanID = "unrelated-plan" }},
		{name: "wrong group", change: func(_ *OperationRecord, e *ReviewExclusion) { e.TaskGroup = "20261209-other-group" }},
		{name: "wrong decision", change: func(_ *OperationRecord, e *ReviewExclusion) { e.Decision = "elsewhere" }},
		{name: "wrong cycle", change: func(_ *OperationRecord, e *ReviewExclusion) { e.Cycle = "other" }},
		{name: "wrong result", change: func(_ *OperationRecord, e *ReviewExclusion) { e.Result = "completed" }},
		{name: "another operation", change: func(_ *OperationRecord, e *ReviewExclusion) { e.ExclusionID = "different" }},
		{name: "missing original", change: func(r *OperationRecord, _ *ReviewExclusion) { r.Files = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := tempBoard(t)
			fixture := struct {
				Archive OperationRecord
				History []OperationRecord
			}{}
			name := "reopened-unplanned-history.json"
			if tc.history == "planned" {
				name = "reopened-planned-history.json"
			}
			if tc.history == "backlog" {
				name = "reopened-group-archive.json"
			}
			data, err := os.ReadFile(filepath.Join("testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			if tc.history == "backlog" {
				err = json.Unmarshal(data, &fixture.Archive)
			} else {
				err = json.Unmarshal(data, &fixture)
			}
			if err != nil {
				t.Fatal(err)
			}
			normalize := func(r *OperationRecord) {
				for i := range r.Entries {
					entry := &r.Entries[i]
					entry.From, entry.To = filepath.FromSlash(entry.From), filepath.FromSlash(entry.To)
				}
				for i := range r.Files {
					r.Files[i].Path = filepath.FromSlash(r.Files[i].Path)
				}
			}
			r := fixture.Archive
			normalize(&r)
			orig, f := &r.Entries[0], &r.Files[0]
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
			for i := range fixture.History {
				prior := &fixture.History[i]
				if prior.Revisions[id] == tc.dropRevision {
					continue
				}
				if tc.clearCreation && prior.Revisions[id] == 1 {
					prior.Entries = nil
				}
				normalize(prior)
				if err := writeJSON(root, control(root, "operations", "committed", prior.ID+".json"), prior, true); err != nil {
					t.Fatal(err)
				}
			}
			receiptPath := control(root, "groups", pruneControlGroup, pruneReceiptName(id))
			if tc.legacyOriginal {
				receipt := pruneReceipt{Schema: 1, TaskID: id, Plans: []string{"old-plan"}}
				writeControl(t, receiptPath, reviewJSON(receipt))
				live := e
				if tc.corruptOriginal {
					live.PlanID = ""
				}
				writeControl(t, filepath.Join(root, f.Path), reviewJSON(live))
			}
			if tc.badReceipt {
				writeControl(t, receiptPath, "{bad")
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
					if err != nil || p.Status != "excluded" || p.Exclusion == nil || (reviewJSON(p.Exclusion) != reviewJSON(e) || p.Exclusion.Decision != "withdraw-old") {
						t.Fatalf("original not recovered: %+v %v", p, err)
					}
				} else if err == nil || p.Status == "excluded" || !strings.Contains(err.Error(), id) {
					t.Fatalf("invalid withdrawal accepted or unnamed: %+v, %v", p, err)
				}
				if tc.badReceipt {
					raw, err := os.ReadFile(receiptPath)
					if err != nil || string(raw) != "{bad" {
						t.Fatalf("damaged receipt changed: %q %v", raw, err)
					}
				} else if !tc.recover && tc.legacyOriginal {
					saved, err := readPruneReceipt(root, id)
					if err != nil || saved.Withdrawal != nil || !slices.Equal(saved.Plans, []string{"old-plan"}) {
						t.Fatal("legacy conflicting receipt changed", err)
					}
				} else if !tc.recover {
					if _, err := os.Stat(receiptPath); !os.IsNotExist(err) {
						t.Fatalf("wrote an unverified withdrawal: %v", err)
					}
				}
				if tc.recover && tc.history == "planned" {
					saved, err := readPruneReceipt(root, id)
					if err != nil || !slices.Equal(saved.Plans, []string{"old-plan"}) {
						t.Fatalf("lost independently recovered plan: %v %v", saved.Plans, err)
					}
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
	for _, left := range []string{"pointer and marker", "marker only"} {
		pointer := reviewPath(root, "task-plans", id+".json")
		marker := reviewPath(root, "tracked-cycles", id+".json")
		if left == "pointer and marker" {
			writeControl(t, pointer, reviewJSON(map[string]string{"plan_id": plan.PlanID}))
		} else if err := os.Remove(pointer); err != nil {
			t.Fatal(err)
		}
		writeControl(t, marker, reviewJSON(map[string]string{"cycle": original.Cycle}))
		progress, err := IntegrationReviewProgress(root, id)
		if err != nil || progress.Status != "excluded" {
			t.Fatalf("%s blocked original withdrawal: %s, %v", left, progress.Status, err)
		}
		if err := os.Remove(marker); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ dir, name, text string }{
		{"task-plans", id, reviewJSON(map[string]string{"plan_id": "unrelated-plan"})},
		{"tracked-cycles", id, reviewJSON(map[string]string{"cycle": "stale-cycle"})},
		{"plans", plan.PlanID, reviewJSON(plan)},
	} {
		path := reviewPath(root, tc.dir, tc.name+".json")
		writeControl(t, path, tc.text)
		if p, err := IntegrationReviewProgress(root, id); err == nil || p.Status == "excluded" {
			t.Fatalf("accepted conflicting %s: %+v %v", tc.dir, p, err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	for _, change := range []func(*ReviewExclusion){
		func(e *ReviewExclusion) { e.PlanID = "" },
		func(e *ReviewExclusion) { e.ExclusionID = "another-operation" },
	} {
		edited := original
		change(&edited)
		receipt.Withdrawal = &edited
		if err := writeJSON(root, control(root, "groups", pruneControlGroup, pruneReceiptName(id)), receipt, true); err != nil {
			t.Fatal(err)
		}
		if p, err := IntegrationReviewProgress(root, id); err == nil || p.Status == "excluded" {
			t.Fatalf("accepted changed original %+v", edited)
		}
	}
	receipt.Withdrawal = &original
	if err := writeJSON(root, control(root, "groups", pruneControlGroup, pruneReceiptName(id)), receipt, true); err != nil {
		t.Fatal(err)
	}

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
