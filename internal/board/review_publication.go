package board

import (
	"encoding/json"
	"reflect"

	"github.com/dualface/kander/v2/internal/statemachine/reviewrun"
)

func (tx *Tx) PublishReviewRunFull(runID string) (ReviewRun, error) {
	run, err := tx.ReadReviewRun(runID)
	if err != nil {
		return run, err
	}
	err = tx.runBoardTx(func(tx *Transaction) error {
		var current ReviewRun
		ok, err := readReviewJSON(tx, reviewRunName(runID), &current)
		if err != nil {
			return err
		}
		if !ok || !reviewRunFinal(current, true) || !reflect.DeepEqual(current.ReviewInput, run.ReviewInput) {
			return reviewError("intent conflict")
		}
		for _, id := range run.TaskIDs {
			if err := stageReviewRunCard(tx, &current, run, id); err != nil {
				return err
			}
		}
		run = current
		return tx.PutGroup(reviewControlGroup, reviewRunName(runID), reviewJSON(run))
	})
	return run, err
}

func stageReviewRunCard(tx *Transaction, current *ReviewRun, run ReviewRun, id string) error {
	runID := run.RunID

	s, e := tx.Snapshot(id)
	if e != nil {
		return e
	}
	if TaskGroupFrom(s.Text) != run.TaskGroup {
		return reviewError("card group binding")
	}
	state := projectReviewRun(*current, true, id)
	action := reviewrun.SelectCopy(state, reviewrun.Params{})
	if action == reviewrun.CopyActionKeepSkip {
		if _, ok := stepReviewRun(state, reviewrun.PassSkipped{SameInput: true, GroupOk: true}); !ok {
			if state.Abandoned {
				return abandonedRunError(runID)
			}
			return reviewError("intent conflict")
		}
		return nil
	}
	if action == reviewrun.CopyActionInspectMember {
		excluded, e := memberExcluded(tx, id)
		if e != nil {
			return e
		}
		if excluded {

			next, ok := stepReviewRun(state, reviewrun.Skip{SameInput: true, GroupOk: true, Excluded: true})
			if !ok {
				return reviewError("intent conflict")
			}
			current.Published[id] = next.Published
			current.SkippedMembers = append(current.SkippedMembers, id)
			return nil
		}
		if _, e = reviewCards(tx, []string{id}, run.ReportLanguage, run.ReportLanguage); e != nil {
			return e
		}
	}
	var batch ReviewBatch
	ok, e := readReviewJSON(tx, reviewBatchName(run.BatchID), &batch)
	if e != nil {
		return e
	}
	if !ok || batch.Base != run.Base || batch.ReportLanguage != run.ReportLanguage {
		return reviewError("publication batch binding")
	}
	if e = requireRunMembers(tx, batch, run.TaskIDs); e != nil {
		return e
	}
	ancestors, e := reviewAncestors(tx, *current)
	if e != nil {
		return e
	}
	if e = checkRunStructure(tx, *current, ancestors); e != nil {
		return e
	}
	originals, e := reviewOriginals(tx, runID, true)
	if e != nil {
		return e
	}
	compacted, e := tx.compactionLookupTx(run)
	if e != nil {
		return e
	}
	if e = verifyReviewHashes(originals, run.Hashes, func(name string) bool { return compacted(compactedOriginals, name) }); e != nil {
		return e
	}
	sidecar, ok, e := tx.ReadGroup(reviewControlGroup, "runs/"+runID+"/sidecar.json")
	if e != nil {
		return e
	}
	if !ok {
		return reviewError("missing sidecar")
	}
	manifest := ReviewManifest{Schema: 1, Input: run.ReviewInput, SidecarHash: ReviewDigest(sidecar), Hashes: run.Hashes}
	prefix := "reviews/" + runID + "/"
	if action == reviewrun.CopyActionVerify {
		verified := verifyCardReview(tx, id, manifest, sidecar)
		if _, ok := stepReviewRun(state, reviewrun.Verify{SameInput: true, GroupOk: true, Integrity: true, Verified: verified == nil}); !ok {
			return firstError(verified, reviewError("intent conflict"))
		}
		return nil
	}

	if e = tx.requireNotCompactedTx(run); e != nil {
		return e
	}
	next, ok := stepReviewRun(state, reviewrun.Stage{SameInput: true, GroupOk: true, MemberOk: true, Integrity: true})
	if !ok {
		return reviewError("intent conflict")
	}
	for name, data := range originals {
		if e = putImmutableReview(tx, id, prefix+name, data); e != nil {
			return e
		}
	}
	if e = putImmutableReview(tx, id, prefix+"sidecar.json", sidecar); e != nil {
		return e
	}
	if e = putImmutableReview(tx, id, prefix+"manifest.json", []byte(reviewJSON(manifest))); e != nil {
		return e
	}
	index := reviewIndex(run)
	indexes, e := ParseReviewIndexes(s.Text)
	if e != nil {
		return e
	}
	for _, existing := range indexes {
		if existing.RunID == runID {
			return reviewError("index exists without receipt")
		}
	}
	line, _ := json.Marshal(index)
	text, e := appendReviewIndex(s.Text, string(line))
	if e != nil {
		return e
	}
	if _, e = ParseReviewIndexes(text); e != nil {
		return e
	}
	if run.Resolved != "" {

		if text, e = WithResolvedRecord(text, ReviewResolvedField(run.Role), run.Resolved); e != nil {
			return e
		}
	}
	if e = tx.Put(id, "spec.md", text); e != nil {
		return e
	}
	current.Published[id] = next.Published
	return nil
}
