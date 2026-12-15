package board

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/reviewcompaction"
)

func (s *Store) CompactReviewRuns(ctx context.Context, options CompactionOptions) (report CompactionReport, err error) {
	defer func() { report.Err = err }()
	if !compactionPreflightAllowed(options.OlderThan > 0, false) {
		return report, reviewError("compaction retention must be positive")
	}
	if options.Now.IsZero() {
		options.Now = s.nowUTC()
	}
	if options.DryRun {
		err = s.Read(ctx, func(r *ReadTx) error {
			var e error
			report, e = planAndDryRunCompactionTx(r, options)
			return e
		})
		return report, err
	}
	err = s.Write(ctx, func(tx *Tx) error {
		var e error
		report, e = tx.CompactReviewRuns(options)
		return e
	})
	return report, err
}

type sqliteCompactionTarget struct {
	location string
	name     string
	taskID   string
	groupDoc string
	prefix   bool
	files    int
	bytes    int64
}

type sqliteCompactionPlan struct {
	runs       map[string]ReviewRun
	states     map[string]reviewcompaction.State
	skipped    map[string]*SkippedRun
	candidates map[string][]sqliteCompactionTarget
	warnings   []string
}

func (p *sqliteCompactionPlan) skip(id string, c CompactionCondition, reason string) {
	s := p.skipped[id]
	if s == nil {
		s = &SkippedRun{RunID: id}
		p.skipped[id] = s
	}
	if !slices.Contains(s.Conditions, c) {
		s.Conditions = append(s.Conditions, c)
		if s.Reason != "" {
			s.Reason += "; "
		}
		s.Reason += reason
	}
}

func buildSQLiteCompactionPlan(r *ReadTx, options CompactionOptions) (*sqliteCompactionPlan, error) {
	plan := &sqliteCompactionPlan{
		runs:       map[string]ReviewRun{},
		states:     map[string]reviewcompaction.State{},
		skipped:    map[string]*SkippedRun{},
		candidates: map[string][]sqliteCompactionTarget{},
	}
	view, err := r.BoardView()
	if err != nil {
		return nil, err
	}
	final := func(id string) bool {
		e, ok := view.Entries[id]
		_, unreadable := view.documentErrors[id]
		return ok && !unreadable && (e.State == "done" || e.State == "archived" || e.State == "trash")
	}
	memberGroup := func(id string) (string, bool) {
		text, ok := view.documents[id]
		if !ok {
			return "", false
		}
		g := TaskGroupFrom(text)
		return g, len(fieldLines(text, FieldTaskGroup)) <= 1 && (g == "" || taskGroupRe.MatchString(g))
	}
	settledGroups := map[string]bool{}
	groupSettled := func(g string) bool {
		if settled, known := settledGroups[g]; known {
			return settled
		}
		settled, err := r.GroupEvidenceSettled(g)
		if err != nil {
			plan.warnings = append(plan.warnings, "groups/"+g+": "+err.Error())
			settled = false
		}
		settledGroups[g] = settled
		return settled
	}

	paths, err := r.ListGroupDocuments(reviewControlGroup, "runs/")
	if err != nil {
		return nil, err
	}
	for _, p := range paths {
		if !strings.HasSuffix(p, "/run.json") {
			continue
		}
		parts := strings.Split(p, "/")
		if len(parts) != 3 || !ValidReviewID(parts[1]) {
			continue
		}
		var run ReviewRun
		found, err := r.readGroupJSON(reviewControlGroup, p, &run)
		if err != nil || !found || run.RunID != parts[1] {
			plan.warnings = append(plan.warnings, "runs/"+parts[1]+": invalid intent")
			continue
		}
		plan.runs[run.RunID] = run
	}

	for _, id := range sortedMapKeys(plan.runs) {
		run := plan.runs[id]
		runFinal, published, batchClosed := true, true, true
		membersFinal, groupOK, retention := true, true, true
		abandoned := run.Abandonment != nil
		if run.Phase != "finalized" && !abandoned {
			runFinal = false
			plan.skip(id, CompactionRunFinal, "run is neither finalized nor abandoned")
		}
		for _, task := range run.TaskIDs {
			if !run.Published[task] && !slices.Contains(run.SkippedMembers, task) {
				published = false
				plan.skip(id, CompactionPublished, "member "+task+" has no published copy")
				break
			}
		}
		if !abandoned {
			_, closed, err := r.ReadGroupDocument(reviewControlGroup, closureName(run.BatchID))
			if err != nil || !ValidReviewID(run.BatchID) || !closed {
				batchClosed = false
				plan.skip(id, CompactionBatchClosed, "batch "+run.BatchID+" is not closed")
			}
		}
		if len(run.TaskIDs) == 0 {
			membersFinal = false
			plan.skip(id, CompactionMembersFinal, "run has no members")
		}
		for _, task := range run.TaskIDs {
			if !final(task) {
				membersFinal = false
				plan.skip(id, CompactionMembersFinal, "member "+task+" is not in done, archived, or trash")
				break
			}
		}
		for _, task := range run.TaskIDs {
			g, known := memberGroup(task)
			if !known {
				groupOK = false
				plan.skip(id, CompactionGroupSettled, "task group of member "+task+" cannot be read")
				break
			}
			if g != "" && !groupSettled(g) {
				groupOK = false
				plan.skip(id, CompactionGroupSettled, "task group "+g+" is not settled")
				break
			}
		}
		finished := run.FinishedAt
		if finished == "" && abandoned {
			finished = run.Abandonment.AbandonedAt
		}
		at, err := time.Parse(time.RFC3339Nano, finished)
		switch {
		case finished == "" || err != nil:
			retention = false
			plan.skip(id, CompactionRetention, "run has no valid finish time")
		case !at.Before(options.Now.Add(-options.OlderThan)):
			retention = false
			plan.skip(id, CompactionRetention, "run finished at "+finished+", inside the retention period")
		}
		st, _ := stepReviewCompaction(reviewcompaction.Initial(reviewCompactionParams), reviewcompaction.EvalBase{
			RunFinal:     runFinal,
			Published:    published,
			BatchClosed:  batchClosed,
			MembersFinal: membersFinal,
			GroupSettled: groupOK,
			Retention:    retention,
		})
		plan.states[id] = st
	}

	for changed := true; changed; {
		changed = false
		for _, id := range sortedMapKeys(plan.runs) {
			prev := plan.runs[id].PreviousRunID
			if prev == "" {
				continue
			}
			prevState, hasPrev := plan.states[prev]
			if !hasPrev {
				continue
			}
			if !compactionBaseAndSuccessorOK(plan.states[id]) && compactionBaseAndSuccessorOK(prevState) {
				next, ok := stepReviewCompaction(prevState, reviewcompaction.MarkSuccessorUnsettled{})
				if ok && next != prevState {
					plan.states[prev] = next
					changed = true
					plan.skip(prev, CompactionSuccessor, "successor run "+id+" is not settled")
				}
			}
		}
	}

	for _, id := range sortedMapKeys(plan.runs) {
		if !compactionBaseAndSuccessorOK(plan.states[id]) {
			continue
		}
		run := plan.runs[id]
		if _, _, err := r.readCompactionReceiptTx(id, run.TaskIDs); err != nil {
			plan.skip(id, CompactionRemoval, err.Error())
			continue
		}
		targets, err := collectSQLiteCompactionTargets(r, run)
		if err != nil {
			plan.skip(id, CompactionRemoval, err.Error())
			continue
		}
		if len(targets) > 0 {
			plan.candidates[id] = targets
		}
	}
	return plan, nil
}

func collectSQLiteCompactionTargets(r *ReadTx, run ReviewRun) ([]sqliteCompactionTarget, error) {
	var targets []sqliteCompactionTarget
	for _, task := range run.TaskIDs {
		for _, name := range compactedNames {
			docPath := "reviews/" + run.RunID + "/" + name
			data, found, err := r.ReadDocument(task, docPath)
			if err != nil {
				return nil, err
			}
			if found {
				targets = append(targets, sqliteCompactionTarget{
					location: compactedCardPre + task,
					name:     name,
					taskID:   task,
					files:    1,
					bytes:    int64(len(data)),
				})
			}
		}
	}
	for _, name := range compactedNames {
		groupDoc := "runs/" + run.RunID + "/originals/" + name
		data, found, err := r.ReadGroupDocument(reviewControlGroup, groupDoc)
		if err != nil {
			return nil, err
		}
		if found {
			targets = append(targets, sqliteCompactionTarget{
				location: compactedOriginals,
				name:     name,
				groupDoc: groupDoc,
				files:    1,
				bytes:    int64(len(data)),
			})
		}
	}
	for _, loc := range []string{compactedInputs, compactedStaging} {
		prefix := "runs/" + run.RunID + "/" + loc + "/"
		docs, err := r.ListGroupDocuments(reviewControlGroup, prefix)
		if err != nil {
			return nil, err
		}
		if len(docs) > 0 {
			var totalBytes int64
			for _, d := range docs {
				data, found, err := r.ReadGroupDocument(reviewControlGroup, d)
				if err != nil {
					return nil, err
				}
				if found {
					totalBytes += int64(len(data))
				}
			}
			targets = append(targets, sqliteCompactionTarget{
				location: loc,
				name:     compactedTree,
				groupDoc: prefix,
				prefix:   true,
				files:    len(docs),
				bytes:    totalBytes,
			})
		}
	}
	return targets, nil
}

func planAndDryRunCompactionTx(r *ReadTx, options CompactionOptions) (CompactionReport, error) {
	plan, err := buildSQLiteCompactionPlan(r, options)
	if err != nil {
		return CompactionReport{}, err
	}
	var report CompactionReport
	for _, id := range sortedMapKeys(plan.candidates) {
		var cr CompactedRun
		cr.RunID = id
		for _, target := range plan.candidates[id] {
			cr.Files += target.files
			cr.Bytes += target.bytes
		}
		addCompactedRun(&report, cr)
	}
	for _, id := range sortedMapKeys(plan.skipped) {
		report.Skipped = append(report.Skipped, *plan.skipped[id])
	}
	report.Warnings = slices.Clone(plan.warnings)
	slices.Sort(report.Warnings)
	return report, nil
}

func (tx *Tx) CompactReviewRuns(options CompactionOptions) (CompactionReport, error) {
	if !compactionPreflightAllowed(options.OlderThan > 0, false) {
		return CompactionReport{}, reviewError("compaction retention must be positive")
	}
	if options.Now.IsZero() {
		options.Now = tx.now
	}
	plan, err := buildSQLiteCompactionPlan(&tx.ReadTx, options)
	if err != nil {
		return CompactionReport{}, err
	}
	var report CompactionReport
	for _, id := range sortedMapKeys(plan.candidates) {
		run := plan.runs[id]
		targets := plan.candidates[id]
		prev, _, err := tx.readCompactionReceiptTx(id, run.TaskIDs)
		if err != nil {
			return CompactionReport{}, err
		}
		files := slices.Clone(prev.Files)
		for _, target := range targets {
			if !prev.covers(target.location, target.name) {
				files = append(files, compactedFile{Location: target.location, Name: target.name, Bytes: target.bytes})
			}
		}
		slices.SortFunc(files, func(a, b compactedFile) int {
			return strings.Compare(a.Location+"/"+a.Name, b.Location+"/"+b.Name)
		})
		taskIDs := slices.Clone(run.TaskIDs)
		slices.Sort(taskIDs)
		receipt := compactionReceipt{
			Schema:        1,
			RunID:         id,
			TaskIDs:       taskIDs,
			Files:         files,
			CompactedAt:   options.Now.UTC().Format(time.RFC3339),
			KanderVersion: options.KanderVersion,
		}
		if err := tx.putGroupJSON(pruneControlGroup, compactionReceiptName(id), receipt); err != nil {
			return CompactionReport{}, err
		}
		cr := CompactedRun{RunID: id}
		for _, target := range targets {
			if target.taskID != "" {
				deleted, err := tx.DeleteDocument(target.taskID, "reviews/"+id+"/"+target.name)
				if err != nil {
					return CompactionReport{}, err
				}
				if deleted {
					cr.Files += target.files
					cr.Bytes += target.bytes
				}
			} else if target.prefix {
				n, b, err := tx.DeleteGroupPrefix(reviewControlGroup, target.groupDoc)
				if err != nil {
					return CompactionReport{}, err
				}
				cr.Files += n
				cr.Bytes += b
			} else {
				deleted, err := tx.DeleteGroupDocument(reviewControlGroup, target.groupDoc)
				if err != nil {
					return CompactionReport{}, err
				}
				if deleted {
					cr.Files += target.files
					cr.Bytes += target.bytes
				}
			}
		}
		addCompactedRun(&report, cr)
	}
	for _, id := range sortedMapKeys(plan.skipped) {
		report.Skipped = append(report.Skipped, *plan.skipped[id])
	}
	report.Warnings = slices.Clone(plan.warnings)
	slices.Sort(report.Warnings)
	return report, nil
}

func (tx *Tx) PruneArchived() (PruneReport, error) {
	var report PruneReport
	pendingPaths, err := tx.ListGroupDocuments(pruneControlGroup, "pending/")
	if err != nil {
		return report, err
	}
	for _, p := range pendingPaths {
		var intent pruneIntent
		data, ok, err := tx.ReadGroupDocument(pruneControlGroup, p)
		if err != nil || !ok {
			continue
		}
		if json.Unmarshal(data, &intent) != nil || intent.TaskID == "" {
			continue
		}
		row, found, err := tx.GetTaskRow(intent.TaskID)
		if err != nil || !found || row.Summary.State != "archived" {
			continue
		}
		n, b, err := tx.DeleteDocumentsWithPrefix(intent.TaskID, "reviews/")
		if err != nil {
			return report, err
		}
		report.Files += n
		report.Bytes += b
		n2, b2, err := tx.DeleteDocumentsWithPrefix(intent.TaskID, "dispatches/")
		if err != nil {
			return report, err
		}
		report.Files += n2
		report.Bytes += b2
		if _, err := tx.DeleteGroupDocument(pruneControlGroup, p); err != nil {
			return report, err
		}
		report.Tasks = append(report.Tasks, intent.TaskID)
	}
	slices.Sort(report.Tasks)
	return report, nil
}
