package board

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/memberdelivery"
	"github.com/dualface/kander/v2/internal/workflow"
)

// recoverArchivedWithdrawals carries forward the original exclusion of an
// archive move made by a version that could prune it without a receipt. The
// caller holds exclusive board access and already loaded the retained journal.
func recoverArchivedWithdrawals(root string, records []OperationRecord) error {
	for _, record := range records {
		if record.Phase != "committed" {
			continue
		}
		for _, move := range record.Entries {
			if filepath.Dir(move.To) != "archived" || move.From == "" || filepath.Base(move.To) != filepath.Base(move.From) {
				continue
			}
			id := strings.TrimSuffix(filepath.Base(move.To), ".md")
			if !taskIDRe.MatchString(id) || record.Revisions[id] == 0 {
				continue
			}
			path := filepath.Join(".kander", "groups", reviewControlGroup, exclusionName(id))
			for _, file := range record.Files {
				if filepath.Clean(file.Path) == path {
					if err := recoverArchivedWithdrawal(root, id, move, record, file); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func recoverArchivedWithdrawal(root, id string, move EntryChange, record OperationRecord, file FileChange) error {
	original, err := fs.RegularFileExists(root, filepath.Join(root, file.Path))
	if err != nil || original {
		return err
	}
	receipt, err := readPruneReceipt(root, id)
	if err != nil || receipt.Withdrawal != nil {
		return err
	}
	version, err := readVersion(root, id)
	if err != nil {
		return err
	}
	if !workflow.Allows(memberdelivery.ArchiveVersion{Operation: version.OperationID == record.ID, Revision: version.Revision == record.Revisions[id]}) {
		return nil
	}
	var e ReviewExclusion
	if err := json.Unmarshal([]byte(file.After), &e); err != nil {
		// An unreadable historical payload cannot establish a withdrawal.
		return nil
	}
	if !workflow.Allows(memberdelivery.RetainWithdrawal{Grouped: e.TaskGroup != "", Archived: e.State == "archived"}) {
		return nil
	}
	cards, _ := scanTargetsOnce(root, []string{id})
	entry, err := Locate(cards, id)
	if err != nil {
		return err
	}
	if entry.State != "archived" || entry.Path != filepath.Join(root, move.To) {
		return nil
	}
	text, err := readDocument(entry)
	if err != nil {
		return err
	}
	s := Snapshot{Entry: entry, Text: text}
	if !workflow.Allows(memberdelivery.ArchiveOriginal{Image: text == move.Text, Schema: e.Schema == 1, Task: e.TaskID == id, Write: e.ExclusionID == record.ID, Source: e.FromState == filepath.Dir(move.From)}) ||
		!archiveDecisionMatches(text, e) ||
		!exclusionMatchesCard(s, ReviewPlan{PlanID: e.PlanID}, e) {
		return nil
	}
	plan := &prunePlan{receipts: map[string]*pruneReceipt{id: {Schema: 1, TaskID: id, Withdrawal: &e}}}
	return writePruneReceipts(root, plan)
}

func archiveDecisionMatches(text string, e ReviewExclusion) bool {
	body, ok := SectionBody(text, "LIFECYCLE_DECISION")
	lines := strings.Split(strings.TrimSpace(body), "\n")
	var decision struct {
		Reason    string
		Reference string `json:"decision_reference"`
	}
	return ok && json.Unmarshal([]byte(lines[len(lines)-1]), &decision) == nil &&
		workflow.Allows(memberdelivery.ArchiveDecision{Reason: e.Reason != "", SameReason: e.Reason == decision.Reason, Reference: e.Decision != "", SameReference: e.Decision == decision.Reference})
}
