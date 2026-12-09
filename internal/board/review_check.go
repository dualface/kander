package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/reviewadvance"
)

// CheckReviewEvidence checks both indexes and intents, so a run that failed
// before the first card publication cannot disappear from check's view.
func CheckReviewEvidence(root string, ids []string) (problems []Problem, err error) {
	if len(ids) == 0 {
		return nil, nil
	}
	ids = append([]string(nil), ids...)
	sort.Strings(ids)
	var active *Transaction
	add := func(id string, e error) {
		problems = append(problems, reviewProblem(active, id, id+": "+e.Error(), e))
	}
	receiverRuns := map[string]ReviewRun{}
	err = WithTransaction(root, reviewScope(ids, true), func(tx *Transaction) error {
		active = tx
		defer func() { active = nil }()
		runs := map[string]ReviewRun{}
		entries, e := fs.ListDirectory(root, control(root, "groups", reviewControlGroup, "runs"))
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return e
		}
		for _, entry := range entries {
			if !ValidReviewID(entry.Name) || entry.Kind != fs.KindDirectory {
				add(entry.Name, reviewError("invalid run entry"))
				continue
			}
			var run ReviewRun
			_, ok, e := readListedReviewRun(tx, entry.Name, &run)
			if e != nil {
				add(entry.Name, e)
				continue
			}
			if !ok || run.Schema != 1 || run.RunID != entry.Name {
				add(entry.Name, reviewError("invalid intent"))
				continue
			}
			runs[entry.Name] = run
		}
		runIDs := slices.Sorted(maps.Keys(runs))
		for _, id := range ids {
			s, e := tx.Snapshot(id)
			if e != nil {
				add(id, e)
				continue
			}
			indexes, e := ParseReviewIndexes(s.Text)
			if e != nil {
				add(id, e)
				continue
			}
			// Evidence an archive cleanup removed is recorded, not damaged.
			receipt, e := readPruneReceipt(root, id)
			if e != nil {
				add(id, e)
				continue
			}
			pruned := map[string]bool{}
			for _, runID := range receipt.Runs {
				pruned[runID] = true
			}
			indexed := map[string]bool{}
			for _, index := range indexes {
				indexed[index.RunID] = true
				if pruned[index.RunID] {
					continue
				}
				if run, ok := runs[index.RunID]; !ok || !containsID(run.TaskIDs, id) {
					add(id, reviewError(index.RunID+": missing intent or membership"))
				}
			}
			var archiveEntries []fs.DirEntry
			if s.Entry.IsDirectory() {
				archiveEntries, e = fs.ListDirectory(root, filepath.Join(s.Entry.Path, "reviews"))
			}
			if e != nil && !errors.Is(e, os.ErrNotExist) {
				add(id, e)
			}
			for _, entry := range archiveEntries {
				if entry.Name == "plan.json" && entry.Kind == fs.KindFile || entry.Name == "batches" && entry.Kind == fs.KindDirectory {
					continue
				}
				if entry.Kind != fs.KindDirectory || !indexed[entry.Name] {
					add(id, reviewError(entry.Name+": unindexed archive"))
				}
			}
			for _, runID := range runIDs {
				run := runs[runID]
				if !containsID(run.TaskIDs, id) || pruned[runID] {
					continue
				}
				// A compaction receipt binds the run even when no member holds
				// a copy, so it is validated before any branch skips the run.
				if _, _, e = runCompaction(root, runID, run.TaskIDs); e != nil {
					add(id, e)
					continue
				}
				if !reviewRunComplete(run) {
					add(id, incompletePublication(run))
					continue
				}
				if slices.Contains(run.SkippedMembers, id) {
					continue
				}
				e = checkRunStructure(tx, run, runs)
				if e != nil {
					add(id, e)
					continue
				}
				if TaskGroupFrom(s.Text) != run.TaskGroup {
					add(id, reviewError(runID+": card group mismatch"))
					continue
				}
				language := MetadataFrom(s.Text, FieldLanguage)
				if language != "" && language != run.ReportLanguage {
					add(id, reviewError(runID+": card language mismatch"))
					continue
				}
				sidecar, ok, e := tx.ReadGroup(reviewControlGroup, "runs/"+runID+"/sidecar.json")
				if e != nil {
					add(id, fmt.Errorf("%s: %w", runID, e))
					continue
				}
				if !ok {
					add(id, reviewError(runID+": missing sidecar"))
					continue
				}
				manifest := ReviewManifest{Schema: 1, Input: run.ReviewInput, SidecarHash: ReviewDigest(sidecar), Hashes: run.Hashes}
				if e = verifyCardReview(tx, id, manifest, sidecar); e != nil {
					add(id, e)
				}
				if run.FindingsSchema == FindingsSchemaReceiver && run.ExecutionStatus == "ok" {
					receiverRuns[runID] = run
				} else if run.FindingsSchema > 0 && run.ExecutionStatus == "ok" {
					if _, e := runFindings(tx, run); e != nil {
						add(id, e)
					}
				}
			}
		}
		return nil
	})
	// A targeted check may hold only one card lock. Interpretation copies need
	// every member lock, so validate them in their own bounded transaction.
	if err == nil {
		for _, run := range receiverRuns {
			if _, e := ReviewNeedsInterpretation(root, run.RunID); e != nil {
				for _, id := range ids {
					if containsID(run.TaskIDs, id) {
						add(id, e)
					}
				}
			}
		}
	}
	sort.Slice(problems, func(i, j int) bool {
		if problems[i].Path != problems[j].Path {
			return problems[i].Path < problems[j].Path
		}
		return problems[i].Message < problems[j].Message
	})
	return
}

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
		if e != nil {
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
	files, e := reviewOriginals(tx, run.RunID, true)
	if e != nil {
		return e
	}
	compacted, e := compactionLookup(tx.root, run)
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

// reviewBatchTargets lists the batch's recorded targets, oldest first. It reads
// batch records only, so no Git or worktree state can extend the chain.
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
	entries, err := fs.ListDirectory(tx.root, control(tx.root, "groups", reviewControlGroup, "runs"))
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

// The caller holds every member's shared or exclusive lock. Predecessors share
// the same fixed batch membership; validate their archives, not only receipts.
func verifyPublishedReview(tx *Transaction, run ReviewRun) error {
	ancestors, err := reviewAncestors(tx, run)
	if err != nil {
		return err
	}
	// The first failure is the one reported: walk the chain in a fixed order so
	// one board state names one run.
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
			// An archived member keeps its copies, and damage to them still counts.
			excluded, err := memberExcluded(tx, id)
			if err != nil {
				return err
			}
			if excluded || slices.Contains(ancestor.SkippedMembers, id) {
				continue
			}
			if err = verifyCardReview(tx, id, manifest, sidecar); err != nil {
				return err
			}
		}
	}
	return nil
}
