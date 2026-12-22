package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/statemachine/reviewadvance"
)

func checkRunStructure(tx *Transaction, run ReviewRun, runs map[string]ReviewRun) (err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("%s: %w", run.RunID, err)
		}
	}()

	if run.FindingsSchema < 0 || run.FindingsSchema > FindingsSchemaReceiver || run.Schema != 1 || !reviewRole(run.Role) || run.SemanticStatus != "unassessed" || run.ReportLanguage == "" {
		return reviewError("schema")
	}
	if run.ExecutionStatus != "ok" && run.ExecutionStatus != "failed" && run.ExecutionStatus != "interrupted" && run.ExecutionStatus != "not_started" {
		return reviewError("execution_status")
	}
	if run.ExecutionStatus == "ok" && (run.ExitCode != 0 || run.LaunchStatus != "started" || run.Hashes["report.md"] == "") {
		return reviewError("invalid ok")
	}
	if run.ExecutionStatus != "ok" && run.FailureReason == "" {
		return reviewError("missing failure reason")
	}
	var batch ReviewBatch
	ok, e := readReviewJSON(tx, reviewBatchName(run.BatchID), &batch)
	if e != nil {
		return e
	}
	if !ok || batch.Schema != 1 || batch.TaskContextHash != run.InputHashes["task-context.md"] || batch.BatchID != run.BatchID || batch.Base != run.Base || batch.ReportLanguage != run.ReportLanguage || batch.Requirements[run.Role] != "required" {
		return reviewError("batch mismatch")
	}
	if e = requireRunMembers(tx, batch, run.TaskIDs); e != nil {
		return e
	}
	if batch.PlanID != "" {
		p, e := batchPlan(tx, batch)
		if e != nil && !tx.deferTargetMismatch(e) {
			return e
		}
		if !SameReviewCWD(p.CWD, run.CWD) {
			return reviewError("run/plan worktree mismatch")
		}
	}
	if err := validateRequirements(batch.Requirements); err != nil {
		return err
	}
	if len(run.InputHashes) != 2 || run.InputHashes["task-context.md"] == "" || run.InputHashes["review-context.md"] == "" {
		return reviewError("input hash set")
	}
	for _, name := range []string{"task-context.md", "review-context.md", "output.raw", "stdout.log", "error.log"} {
		if run.Hashes[name] == "" {
			return reviewError("missing original: " + name)
		}
	}
	targets, err := reviewBatchTargets(batch)
	if err != nil {
		return err
	}
	if mismatch := tx.deferredTargetMismatch(batch.BatchID); mismatch != nil {
		targets = append(targets, mismatch.PlanTarget)
	}
	if !slices.Contains(targets, run.Commit) {
		return reviewError("target outside batch")
	}
	previous := run
	seen := map[string]bool{run.RunID: true}
	for previous.PreviousRunID != "" {
		p, ok := runs[previous.PreviousRunID]
		if ok && reviewRunAbandoned(p) {
			return abandonedRunError(p.RunID)
		}
		if !ok || seen[p.RunID] || p.Commit != previous.ReviewedCommit || p.BatchID != run.BatchID || p.Base != run.Base || p.Role != run.Role || !allPublished(p) {
			return reviewError("predecessor conflict")
		}
		seen[p.RunID] = true
		previous = p
	}
	if previous.ReviewedCommit != "" {
		return reviewError("missing predecessor")
	}
	sidecar, ok, e := tx.ReadGroup(reviewControlGroup, "runs/"+run.RunID+"/sidecar.json")
	if e != nil {
		return e
	}
	if !ok {
		return reviewError("missing sidecar")
	}
	var archived ReviewRun
	if json.Unmarshal(sidecar, &archived) != nil {
		return reviewError("sidecar schema")
	}
	expected := run
	expected.Published, expected.SkippedMembers, expected.Abandonment = nil, nil, nil
	if !reflect.DeepEqual(expected, archived) {
		return reviewError("sidecar/intent conflict")
	}
	key := checkedPublication{runID: run.RunID, originals: true}
	if tx.reviewReads != nil && tx.reviewReads.verified[key] {
		return nil
	}
	files, e := reviewOriginals(tx, run.RunID, true)
	if e != nil {
		return e
	}
	compacted, e := tx.compactionLookupTx(run)
	if e != nil {
		return e
	}
	if e = verifyReviewHashes(files, run.Hashes, func(name string) bool { return compacted(compactedOriginals, name) }); e != nil {
		return e
	}
	for name, hash := range run.InputHashes {
		if run.Hashes[name] != hash {
			return reviewError("input hash conflict")
		}
	}
	if tx.reviewReads != nil && tx.reviewReads.verified != nil {
		tx.reviewReads.verified[key] = true
	}
	return nil
}

func checkCardPublication(tx *Transaction, id string, manifest ReviewManifest, sidecar []byte) error {
	if tx.reviewReads == nil || tx.reviewReads.verified == nil {
		return verifyCardReview(tx, id, manifest, sidecar)
	}
	key := checkedPublication{runID: manifest.Input.RunID, taskID: id}
	if tx.reviewReads.verified[key] {
		return nil
	}
	if err := verifyCardReview(tx, id, manifest, sidecar); err != nil {
		return err
	}
	tx.reviewReads.verified[key] = true
	return nil
}

func reviewAncestors(tx *Transaction, run ReviewRun) (map[string]ReviewRun, error) {
	result := map[string]ReviewRun{run.RunID: run}
	previous := run.PreviousRunID
	for previous != "" {
		if _, seen := result[previous]; seen {
			return nil, reviewError("predecessor cycle")
		}
		var ancestor ReviewRun
		ok, err := readReviewJSON(tx, reviewRunName(previous), &ancestor)
		if err != nil {
			return nil, err
		}
		if !ok || ancestor.RunID != previous {
			return nil, reviewError("missing predecessor: " + previous)
		}
		result[previous] = ancestor
		previous = ancestor.PreviousRunID
	}
	return result, nil
}

func reviewBatchTargets(batch ReviewBatch) ([]string, error) {
	target := batch.TargetCommit
	targets := []string{target}
	for _, a := range slices.Backward(batch.Advances) {
		if !allowsReviewAdvance(reviewadvance.AdvanceHistory{MatchesTarget: a.Target == target, Reason: strings.TrimSpace(a.Reason) != ""}) {
			return nil, reviewError("batch advance chain")
		}
		if err := validateReviewAdvanceAttribution(a, batch.TaskIDs); err != nil {
			return nil, err
		}
		target = a.PreviousTarget
		targets = append(targets, target)
	}
	slices.Reverse(targets)
	return targets, nil
}

func settledReviewBatch(tx *Transaction, batchID string) error {
	entries, err := tx.listGroupSubdir(reviewControlGroup, "runs")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		var run ReviewRun
		ok, err := readReviewJSON(tx, reviewRunName(entry.Name), &run)
		if err != nil {
			return err
		}
		if !ok {
			return reviewError("missing run")
		}
		if run.BatchID == batchID && !reviewRunComplete(run) {
			return reviewError("unsettled batch run: " + run.RunID)
		}
	}
	return nil
}

func verifyPublishedReview(tx *Transaction, run ReviewRun) error {
	ancestors, err := reviewAncestors(tx, run)
	if err != nil {
		return err
	}

	for _, id := range slices.Sorted(maps.Keys(ancestors)) {
		ancestor := ancestors[id]
		if reviewRunAbandoned(ancestor) {
			return abandonedRunError(ancestor.RunID)
		}
		if !allPublished(ancestor) {
			return incompletePublication(ancestor)
		}
		if err = checkRunStructure(tx, ancestor, ancestors); err != nil {
			return err
		}
		sidecar, ok, err := tx.ReadGroup(reviewControlGroup, "runs/"+ancestor.RunID+"/sidecar.json")
		if err != nil {
			return err
		}
		if !ok {
			return reviewError("missing sidecar")
		}
		manifest := ReviewManifest{Schema: 1, Input: ancestor.ReviewInput, SidecarHash: ReviewDigest(sidecar), Hashes: ancestor.Hashes}
		for _, id := range ancestor.TaskIDs {

			excluded, err := memberExcluded(tx, id)
			if err != nil {
				return err
			}
			if excluded || slices.Contains(ancestor.SkippedMembers, id) {
				continue
			}
			if err = checkCardPublication(tx, id, manifest, sidecar); err != nil {
				return err
			}
		}
	}
	return nil
}
