package board

import (
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/completionevidence"
	"github.com/dualface/kander/v2/internal/workflow"
)

// stageResidualCompletion runs inside the transaction of a move into done. A
// move without an activation (the server passes the project's) skips both
// steps.
//
// The gate: a card started at or after the activation needs a completion
// record. A card started earlier, or whose STARTED_AT is empty or not in the
// board's stamp format, is not checked.
//
// The snapshot: the card's review findings whose latest disposition the
// selection rule picks are copied into the ledger, once per task, run and
// finding. The archive cleanup later deletes the dispositions; the copy keeps
// their text. The snapshot copies stored text as it is and never refuses the
// move because of that text.
func stageResidualCompletion(tx *Transaction, id, text, activation string) error {
	if activation == "" {
		return nil
	}
	if !validResidualStamp(activation) {
		return kanbanError("board.residual_corrupt", "activation")
	}
	l := newResidualLedger(tx)
	if residualGateApplies(MetadataFrom(text, FieldStartedAt), activation) {
		c, found, err := l.existing(id)
		if err != nil {
			return err
		}
		if !workflow.CompletionAllows(completionevidence.ResidualRecord{Found: found, Recorded: c != nil && c.Recorded}) {
			return kanbanError("board.residual_record_required", id)
		}
	}
	if err := snapshotReviewResiduals(l, id, TaskGroupFrom(text), time.Now()); err != nil {
		return err
	}
	return l.flush()
}

// residualGateApplies reports whether a card started at started needs a
// completion record under the activation at activated.
func residualGateApplies(started, activated string) bool {
	const layout = "2006-01-02 15:04"
	start, startErr := time.ParseInLocation(layout, strings.TrimSpace(started), time.Local)
	at, activationErr := time.ParseInLocation(layout, activated, time.Local)
	return workflow.CompletionAllows(completionevidence.ResidualApplies{
		StartValid:      startErr == nil,
		ActivationValid: activationErr == nil,
		Before:          start.Before(at),
	})
}

// ResidualReviewCategory is the selection rule of the review snapshot: it
// returns the category of a disposition the ledger keeps, or false.
func ResidualReviewCategory(d ReviewDisposition) (string, bool) {
	next, _ := completionevidence.Step(completionevidence.State{}, completionevidence.ResidualDisposition{
		Unverifiable: d.Status == "unverifiable", Waived: d.Status == "waived", Deferred: d.Status == "deferred",
		Rejected: d.Status == "rejected", Scope: d.Ground == DispositionGroundScope,
	}, completionevidence.Params{})
	switch next.Category {
	case completionevidence.CategoryUnverifiable:
		return ResidualCategoryReviewUnverifiable, true
	case completionevidence.CategoryWaived:
		return ResidualCategoryAcceptedRisk, true
	case completionevidence.CategoryDeferred:
		return ResidualCategoryReviewDeferred, true
	case completionevidence.CategoryOutOfScope:
		return ResidualCategoryOutOfScopeFinding, true
	}
	return "", false
}

// snapshotReviewResiduals copies the selected latest dispositions of the
// card's planned review runs. Closing a batch refuses a latest unverifiable
// disposition, so a done move normally finds none; the rule still names it.
func snapshotReviewResiduals(l *residualLedger, id, group string, now time.Time) error {
	tx := l.tx
	plan, exists, err := readTaskPlan(tx, id)
	if err != nil || !exists {
		return err
	}
	var c *residualCard
	stamp := now.UTC().Format(time.RFC3339Nano)
	for _, pb := range plan.Batches {
		var b ReviewBatch
		found, err := readReviewJSON(tx, reviewBatchName(pb.BatchID), &b)
		if err != nil {
			return err
		}
		if !found {
			continue
		}
		runs, err := batchRuns(tx, b)
		if err != nil {
			return err
		}
		for _, run := range withoutAbandonedRuns(runs) {
			var ledger dispositionLedger
			found, err := readReviewJSON(tx, ledgerName(run.RunID), &ledger)
			if err != nil {
				return err
			}
			if !found {
				continue
			}
			for _, d := range latestDispositions(ledger) {
				category, keep := ResidualReviewCategory(d)
				if d.TaskID != id || !keep {
					continue
				}
				if c == nil {
					if c, err = l.card(id); err != nil {
						return err
					}
				}
				if residualHasReview(c, d.RunID, d.FindingID) {
					continue
				}
				if err := checkResidualCounter(c.Next, residualCardName(id)); err != nil {
					return err
				}
				seq, err := l.nextSeq()
				if err != nil {
					return err
				}
				itemID, err := nextCardItem(c)
				if err != nil {
					return err
				}
				c.Items = append(c.Items, ResidualItem{
					ItemID: itemID, TaskID: id, GroupID: group,
					Source:   ResidualSource{Kind: ResidualSourceReview, RunID: d.RunID, FindingID: d.FindingID, RecordID: d.RecordID, DispositionStatus: d.Status},
					Category: category, Text: d.Original, Reason: d.Basis, Evidence: dispositionPath(d),
					RecordedBy: d.Author, RecordedAt: stamp, Seq: seq,
				})
				l.touch(id)
			}
		}
	}
	return nil
}

func residualHasReview(c *residualCard, run, finding string) bool {
	for _, item := range c.Items {
		if workflow.CompletionAllows(completionevidence.SameResidual{
			Review:  item.Source.Kind == ResidualSourceReview,
			Run:     item.Source.RunID == run,
			Finding: item.Source.FindingID == finding,
		}) {
			return true
		}
	}
	return false
}
