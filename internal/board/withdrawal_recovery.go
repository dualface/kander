package board

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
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
		if !workflow.Allows(memberdelivery.ArchiveJournal{Committed: record.Phase == "committed", Schema: record.Schema == 1,
			Identity: record.ID != "", OwnsReview: slices.Contains(record.Groups, reviewControlGroup)}) {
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
					if err := recoverArchivedWithdrawal(root, id, move, record, file, records); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func recoverArchivedWithdrawal(root, id string, move EntryChange, record OperationRecord, file FileChange, history []OperationRecord) error {
	original, present, err := fs.ReadRegularFileIfExists(root, filepath.Join(root, file.Path))
	if err != nil {
		return err
	}
	receipt, err := readPruneReceipt(root, id)
	if err != nil {
		// An unreadable individual receipt stays intact. Readers of this
		// member still receive its diagnostic, while other cards can open.
		var bad *Error
		if errors.As(err, &bad) && bad.Code == "board.review_evidence_invalid" {
			return nil
		}
		return err
	}
	if receipt.Withdrawal != nil {
		return nil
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
	var live ReviewExclusion
	if !workflow.Allows(memberdelivery.LegacyWithdrawal{
		Present: present, Receipt: len(receipt.Plans) > 0,
		SameOriginal: present && json.Unmarshal(original, &live) == nil && live == e,
	}) {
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
	planID, known := archivePlanIdentity(id, record.Revisions[id], receipt.Plans, history)
	if !known || planID != e.PlanID {
		return nil
	}
	s := Snapshot{Entry: entry, Text: text}
	if !workflow.Allows(memberdelivery.ArchiveOriginal{Image: text == move.Text, Schema: e.Schema == 1, Task: e.TaskID == id, Write: e.ExclusionID == record.ID, Source: e.FromState == filepath.Dir(move.From)}) ||
		!archiveDecisionMatches(text, e) ||
		!exclusionMatchesCard(s, ReviewPlan{PlanID: planID}, e) {
		return nil
	}
	receipt.Schema, receipt.TaskID, receipt.Withdrawal = 1, id, &e
	if planID != "" && len(receipt.Plans) == 0 {
		receipt.Plans = []string{planID}
	}
	plan := &prunePlan{receipts: map[string]*pruneReceipt{id: &receipt}}
	return writePruneReceipts(root, plan)
}

// A retired plan receipt names the member independently of its exclusion.
// Without one, prove the history starts at creation and covers every revision.
func archivePlanIdentity(id string, revision uint64, plans []string, history []OperationRecord) (string, bool) {
	if len(plans) > 0 {
		return plans[0], workflow.Allows(memberdelivery.ArchivePlanHistory{HasReceipt: true, UniqueValidPlan: len(plans) == 1 && ValidReviewID(plans[0])})
	}
	seen := map[uint64]bool{}
	created := false
	var plan string
	pointer := filepath.Join(".kander", "groups", reviewControlGroup, taskPlanName(id))
	for _, previous := range history {
		v := previous.Revisions[id]
		if previous.Phase != "committed" || v == 0 || v >= revision {
			continue
		}
		if previous.Schema != 1 || previous.ID == "" || seen[v] {
			return "", false
		}
		if v == 1 {
			created = slices.ContainsFunc(previous.Entries, func(entry EntryChange) bool {
				return entry.From == "" && (entry.Kind == "large" && entry.To == filepath.Join("backlog", id) ||
					entry.Kind == "small" && entry.To == filepath.Join("backlog", id+".md"))
			})
		}
		seen[v] = true
		for _, file := range previous.Files {
			if filepath.Clean(file.Path) != pointer {
				continue
			}
			var bound struct {
				PlanID string `json:"plan_id"`
			}
			if !slices.Contains(previous.Groups, reviewControlGroup) || json.Unmarshal([]byte(file.After), &bound) != nil || !ValidReviewID(bound.PlanID) || plan != "" && plan != bound.PlanID {
				return "", false
			}
			plan = bound.PlanID
		}
	}
	return plan, workflow.Allows(memberdelivery.ArchivePlanHistory{Created: created, Complete: revision > 1 && uint64(len(seen)) == revision-1})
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
