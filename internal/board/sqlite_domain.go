package board

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/dualface/kander/v2/internal/statemachine/completionevidence"
	"github.com/dualface/kander/v2/internal/workflow"
)

func (tx *Tx) MoveEntry(entry Entry, target string, options MoveOptions) (Entry, error) {
	moved, err := tx.moveEntryTx(entry, target, options)
	if err == nil && moved.State == "archived" && entry.State != "archived" {
		report, e := tx.PruneArchived()
		report.Err = e
		if options.Pruned != nil {
			*options.Pruned = report
		}
	}
	return moved, err
}

func (r *ReadTx) CurrentExecutionFull(task string) (ExecutionRecord, bool, error) {
	view, err := r.readExecutionView(task)
	return view.Record, view.Exists, err
}

func (tx *Tx) BeginTaskStartEntry(entry Entry, in TaskStartInput) (Entry, ExecutionRecord, error) {
	moved, err := tx.beginTaskStart(entry, in)
	if err != nil {
		return moved, ExecutionRecord{}, err
	}
	rec, _, err := tx.CurrentExecutionFull(entry.TaskID)
	return moved, rec, err
}

func (tx *Tx) BeginTakeoverEntry(entry Entry, in TakeoverInput) (ExecutionResult, ExecutionRecord, error) {
	res, err := tx.beginTakeover(entry, in)
	if err != nil {
		return res, ExecutionRecord{}, err
	}
	rec, _, err := tx.CurrentExecutionFull(entry.TaskID)
	return res, rec, err
}

func (tx *Tx) CreateReviewPlanFull(plan ReviewPlan, attest BatchAttestations) error {
	return tx.createReviewPlan(plan, true, attest)
}

func (tx *Tx) CreateHistoricalReviewPlan(p ReviewPlan) error {
	return tx.createReviewPlan(p, false, nil)
}

func (tx *Tx) PrepareReviewRunFull(input ReviewInput, requirements map[string]string, attest BatchAttestations, advance *ReviewAdvance, originals map[string][]byte, version string) (ReviewRun, bool, error) {
	return tx.prepareReviewRun(tx, input, requirements, attest, advance, originals, version, false)
}

func (r *ReadTx) RetryPreparedReviewRun(input ReviewInput, requirements map[string]string, advance *ReviewAdvance, originals map[string][]byte) (ReviewRun, error) {
	run, _, err := r.prepareReviewRun(nil, input, requirements, nil, advance, originals, "", true)
	return run, err
}

func (r *ReadTx) ScanDispatches(values []string) (Board, error) {
	var selected map[string]struct{}
	if values != nil {
		selected = make(map[string]struct{}, len(values))
		for _, v := range values {
			id, err := NormalizeTaskID(v)
			if err != nil {
				return Board{}, err
			}
			selected[id] = struct{}{}
		}
	}
	b, err := r.BoardView()
	if err != nil {
		return Board{}, err
	}
	if selected != nil {
		filtered := Board{
			Entries: map[string]Entry{}, Blocked: map[string]string{}, revisions: map[string]uint64{},
			documents: map[string]string{}, documentErrors: map[string]error{},
			dispatches: map[string]*DispatchSummary{}, dispatchErrors: map[string]error{},
		}
		for id := range selected {
			if e, ok := b.Entries[id]; ok {
				filtered.Entries[id], filtered.revisions[id] = e, b.revisions[id]
				if doc, ok := b.documents[id]; ok {
					filtered.documents[id] = doc
				}
				if derr, ok := b.documentErrors[id]; ok {
					filtered.documentErrors[id] = derr
				}
			}
		}
		b = filtered
	} else {
		b.dispatches, b.dispatchErrors = map[string]*DispatchSummary{}, map[string]error{}
	}
	err = r.runBoardReadTx(func(tx *Transaction) error {
		for id := range b.Entries {
			text, ok := b.documents[id]
			if !ok {
				continue
			}
			if summary, derr := snapshotDispatch(tx, id, text, b.revisions[id]); derr != nil {
				b.dispatchErrors[id] = derr
			} else {
				b.dispatches[id] = summary
			}
		}
		return nil
	})
	return b, err
}

func (r *ReadTx) IntegrationReview(id string) (ReviewProgress, error) {
	var progress ReviewProgress
	err := r.runBoardReadTx(func(tx *Transaction) error { var e error; progress, e = IntegrationReview(tx, id); return e })
	return progress, err
}

func (r *ReadTx) GroupMembership() (Membership, error) {
	b, err := r.BoardView()
	if err != nil {
		return Membership{}, err
	}
	return b.GroupMembership(), nil
}

func (r *ReadTx) GroupEvidenceSettlement(group string) (GroupEvidenceSettlement, error) {
	var out GroupEvidenceSettlement
	if !ValidTaskGroup(group) {
		return out, recordConflict("invalid task group: " + group)
	}
	b, err := r.BoardView()
	if err != nil {
		return out, err
	}
	membership := b.GroupMembership()
	members := membership.Groups[group]
	if !workflow.CompletionAllows(completionevidence.KnownGroup{Readable: membership.ErrFor(group) == nil, Members: len(members) > 0}) {
		return out, nil
	}
	for _, id := range members {
		state := b.Entries[id].State
		next, _ := completionevidence.Step(completionevidence.State{}, completionevidence.EvidenceMember{
			Done: state == "done", Archive: state == "archived", Trash: state == "trash",
		}, completionevidence.Params{})
		switch next.Settlement {
		case completionevidence.SettlementDone:
			out.Done = append(out.Done, id)
		case completionevidence.SettlementEnded:
			out.Terminated = append(out.Terminated, id)
		default:
			return GroupEvidenceSettlement{}, nil
		}
	}
	slices.Sort(out.Done)
	slices.Sort(out.Terminated)
	err = r.runBoardReadTx(func(tx *Transaction) error {
		_, exists, err := readCheckpoint(tx, group)
		if err != nil || !exists {
			out.Settled = err == nil
			return err
		}
		for _, id := range out.Done {
			if witnessed, err := wrapUpsWitnessed(tx, group, id); err != nil || !witnessed {
				return err
			}
		}
		out.Settled = true
		return nil
	})
	if err != nil {
		return GroupEvidenceSettlement{}, err
	}
	return out, nil
}

func (r *ReadTx) CheckBoard(taskIDs []string, includeAll bool) (int, string, []string, []string, error) {
	return r.checkBoardSQLite(taskIDs, includeAll, false)
}

func (r *ReadTx) CheckBoardForImport() (int, string, []string, error) {
	code, output, diagnostics, _, err := r.checkBoardSQLite(nil, true, true)
	return code, output, diagnostics, err
}

func (r *ReadTx) CheckBoardForImportProblems() (ImportCheck, error) {
	fullBoard, _, allProblems, err := r.collectBoardProblemsSQLite(nil, true, true)
	if err != nil {
		return ImportCheck{}, err
	}
	legacyProblems, err := r.collectLegacyGroupImportProblems(fullBoard)
	if err != nil {
		return ImportCheck{}, err
	}
	allProblems = append(allProblems, legacyProblems...)
	return classifyImportProblems(fullBoard, allProblems), nil
}

func (r *ReadTx) SnapshotDigest() (string, error) {
	h := sha256.New()
	rows, err := r.q.QueryContext(r.ctx, `SELECT task_id, state, revision, contract_frozen FROM tasks ORDER BY task_id`)
	if err != nil {
		return "", err
	}
	for rows.Next() {
		var id, state, rev string
		var frozen int
		if err := rows.Scan(&id, &state, &rev, &frozen); err != nil {
			rows.Close()
			return "", err
		}
		fmt.Fprintf(h, "task\x00%s\x00%s\x00%s\x00%d\n", id, state, rev, frozen)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return "", err
	}
	rows.Close()
	hashDocs := func(prefix, query string) error {
		drows, err := r.q.QueryContext(r.ctx, query)
		if err != nil {
			return err
		}
		defer drows.Close()
		for drows.Next() {
			var owner, path string
			var content []byte
			if err := drows.Scan(&owner, &path, &content); err != nil {
				return err
			}
			fmt.Fprintf(h, "%s\x00%s\x00%s\x00%x\n", prefix, owner, path, sha256.Sum256(content))
		}
		return drows.Err()
	}
	if err := hashDocs("doc", `SELECT task_id, path, content FROM task_documents ORDER BY task_id, path`); err != nil {
		return "", err
	}
	if err := hashDocs("group", `SELECT group_id, path, content FROM group_documents WHERE group_id != '00000000-service-group' ORDER BY group_id, path`); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (r *ReadTx) collectBoardProblemsSQLite(taskIDs []string, includeAll, importHistory bool) (Board, Board, []Problem, error) {
	fullBoard, err := r.BoardView()
	if err != nil {
		return Board{}, Board{}, nil, err
	}
	skipStates := map[string]struct{}{}
	if !includeAll {
		skipStates = deferredCheckStates
	}
	b := fullBoard
	var selected map[string]struct{}
	if len(taskIDs) > 0 {
		selected = make(map[string]struct{}, len(taskIDs))
		b = Board{
			Entries: map[string]Entry{}, Blocked: map[string]string{}, revisions: map[string]uint64{},
			documents: map[string]string{}, documentErrors: map[string]error{},
		}
		for _, raw := range taskIDs {
			id, e := NormalizeTaskID(raw)
			if e != nil {
				return Board{}, Board{}, nil, e
			}
			selected[id] = struct{}{}
			if entry, ok := fullBoard.Entries[id]; ok {
				b.Entries[id], b.revisions[id] = entry, fullBoard.revisions[id]
				if doc, ok := fullBoard.documents[id]; ok {
					b.documents[id] = doc
				}
				if derr, ok := fullBoard.documentErrors[id]; ok {
					b.documentErrors[id] = derr
				}
			} else {
				b.Problems = append(b.Problems, Problem{Path: id, Message: t("board.task_does_not_exist", id)})
			}
		}
	}

	var allProblems []Problem
	allProblems = append(allProblems, b.Problems...)
	var reviewTasks []string
	for id, entry := range b.Entries {
		if len(taskIDs) == 0 && !includeAll {
			if _, skip := deferredCheckStates[entry.State]; skip {
				continue
			}
		}
		text, e := b.Document(id)
		if e != nil {
			continue
		}
		reviewTasks = append(reviewTasks, id)
		if _, e = taskSize(entry, text); e != nil {
			allProblems = append(allProblems, Problem{Path: entry.Path, Message: e.Error()})
		} else if len(fieldLines(text, FieldSize)) == 0 {
			allProblems = append(allProblems, Problem{Path: entry.Path, Message: t("board.size_missing", entry.TaskID)})
		}
	}
	slices.Sort(reviewTasks)
	tx := r.boardReadTx().reviewReadView()
	tx.reviewReads.verified = make(map[checkedPublication]bool)
	if !importHistory {
		tx.reviewReads.mismatches = make(map[string]*batchError)
	}
	reviewProblems, reviewErr := tx.checkReviewEvidenceSQLite(reviewTasks)
	tx.reviewReads.mismatches = nil
	if reviewErr != nil {
		allProblems = append(allProblems, Problem{Path: "", Message: reviewErr.Error()})
	}
	allProblems = append(allProblems, reviewProblems...)
	allProblems = append(allProblems, tx.checkReviewGateSQLite(reviewTasks, importHistory)...)
	allProblems = append(allProblems, dependencyProblems(fullBoard, selected, skipStates)...)
	allProblems = append(allProblems, contractProblems(b)...)
	allProblems = append(allProblems, integrationTargetProblems(b, fullBoard, includeAll || len(taskIDs) > 0)...)
	return fullBoard, b, allProblems, nil
}

func (r *ReadTx) checkBoardSQLite(taskIDs []string, includeAll, importHistory bool) (int, string, []string, []string, error) {
	fullBoard, b, allProblems, err := r.collectBoardProblemsSQLite(taskIDs, includeAll, importHistory)
	if err != nil {
		return 1, "", nil, nil, err
	}
	var warnings []string
	if !importHistory {
		allProblems, warnings = splitTargetMismatches(fullBoard, allProblems)
	}
	checked := 0
	if len(taskIDs) > 0 || includeAll {
		checked = len(b.Entries)
	} else {
		for _, entry := range b.Entries {
			if _, skip := deferredCheckStates[entry.State]; !skip {
				checked++
			}
		}
	}
	notes, noteErr := r.compactionNotesSQLite(b, taskIDs, includeAll)
	if noteErr != nil && !slices.ContainsFunc(allProblems, func(p Problem) bool { return p.Message == noteErr.Error() }) {
		allProblems = append(allProblems, Problem{Path: "", Message: noteErr.Error()})
	}
	if len(warnings) > 0 {
		notes = t("check.warning_count", itoa(len(warnings))) + "\n" + notes
	}
	var stderr []string
	for _, problem := range allProblems {
		stderr = append(stderr, t("board.invalid", problem.Message))
	}
	if len(allProblems) > 0 {
		return 1, t("board.checked_valid_invalid", itoa(checked), itoa(len(allProblems))) + "\n" + notes, stderr, warnings, nil
	}
	return 0, t("board.ok_tasks", itoa(checked)) + "\n" + notes, nil, warnings, nil
}

func (tx *Transaction) checkReviewEvidenceSQLite(ids []string) (problems []Problem, err error) {
	if len(ids) == 0 {
		return nil, nil
	}
	ids = slices.Clone(ids)
	sort.Strings(ids)
	add := func(id string, e error) { problems = append(problems, reviewProblem(tx, id, id+": "+e.Error(), e)) }
	receiverRuns := map[string]ReviewRun{}
	runs := map[string]ReviewRun{}
	byTask := map[string][]string{}
	legacyRunOwners := map[string][]string{}
	for _, id := range ids {
		s, e := tx.Snapshot(id)
		if e != nil || !IsLegacyGroupCard(s.Text) {
			continue
		}
		runIDs, _ := legacyReviewRefsFromSpec(s.Text)
		for _, runID := range runIDs {
			legacyRunOwners[runID] = append(legacyRunOwners[runID], id)
		}
		if entries, e := tx.listTaskSubdir(s, "reviews"); e == nil {
			for _, entry := range entries {
				if entry.IsDir && ValidReviewID(entry.Name) {
					legacyRunOwners[entry.Name] = append(legacyRunOwners[entry.Name], id)
				}
			}
		}
	}
	markLegacyRunProblem := func(p *Problem, runID string, run ReviewRun) {
		if run.TaskGroup != "" {
			p.legacyGroup = true
			p.RelatedPaths = append(p.RelatedPaths, run.TaskIDs...)
		}
		if owners := legacyRunOwners[runID]; len(owners) > 0 {
			p.legacyGroup = true
			p.RelatedPaths = append(p.RelatedPaths, owners...)
		}
		if !p.legacyGroup {
			if raw, ok, e := tx.ReadGroup(reviewControlGroup, "runs/"+runID+"/sidecar.json"); e == nil && ok {
				var sidecar ReviewRun
				if json.Unmarshal(raw, &sidecar) == nil && sidecar.TaskGroup != "" {
					p.legacyGroup = true
					p.RelatedPaths = append(p.RelatedPaths, sidecar.TaskIDs...)
				}
			}
		}
	}
	index := tx.reviewRuns()
	if index.err != nil && !isNotExist(index.err) {
		return nil, index.err
	}
	for i := range index.entries {
		entry := &index.entries[i]
		if !entry.valid {
			add(entry.name, reviewError("invalid run entry"))
			continue
		}
		entry.load(tx)
		if entry.err != nil {
			p := reviewProblem(tx, entry.name, entry.name+": "+entry.err.Error(), entry.err)
			markLegacyRunProblem(&p, entry.name, entry.run)
			problems = append(problems, p)
			continue
		}
		run := entry.run
		if !entry.exists || run.Schema != 1 || run.RunID != entry.name {
			p := reviewProblem(tx, entry.name, entry.name+": "+reviewError("invalid intent").Error(), reviewError("invalid intent"))
			markLegacyRunProblem(&p, entry.name, run)
			problems = append(problems, p)
			continue
		}
		runs[entry.name] = run
		for _, id := range run.TaskIDs {
			list := byTask[id]
			if len(list) == 0 || list[len(list)-1] != run.RunID {
				byTask[id] = append(list, run.RunID)
			}
		}
	}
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
		receipt, e := tx.readPruneReceiptTx(id)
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
		archiveEntries, e := tx.listTaskSubdir(s, "reviews")
		if e != nil && !isNotExist(e) {
			add(id, e)
		}
		for _, entry := range archiveEntries {
			if entry.Name == "plan.json" && !entry.IsDir || entry.Name == "batches" && entry.IsDir {
				continue
			}
			if !entry.IsDir || !indexed[entry.Name] {
				add(id, reviewError(entry.Name+": unindexed archive"))
			}
		}
		for _, runID := range byTask[id] {
			run := runs[runID]
			if pruned[runID] {
				continue
			}
			if _, _, e = tx.sqliteRead.readCompactionReceiptTx(runID, run.TaskIDs); e != nil {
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
			if mismatch := tx.deferredTargetMismatch(run.BatchID); mismatch != nil {
				add(id, fmt.Errorf("%s: %w", runID, mismatch))
			}
			if e != nil {
				add(id, e)
				continue
			}
			if TaskGroupFrom(s.Text) != run.TaskGroup {
				add(id, reviewError(runID+": card group mismatch"))
				continue
			}
			if language := MetadataFrom(s.Text, FieldLanguage); language != "" && language != run.ReportLanguage {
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
			if e = checkCardPublication(tx, id, manifest, sidecar); e != nil {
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
	for _, run := range receiverRuns {
		if _, e := reviewNeedsInterpretation(tx, run); e != nil {
			for _, id := range ids {
				if containsID(run.TaskIDs, id) {
					problems = append(problems, reviewProblem(nil, id, id+": "+e.Error(), e))
				}
			}
		}
	}
	sort.Slice(problems, func(i, j int) bool {
		return problems[i].Path < problems[j].Path || (problems[i].Path == problems[j].Path && problems[i].Message < problems[j].Message)
	})
	return problems, nil
}

func (r *ReadTx) CheckReviewGate(ids []string) []Problem {
	return r.boardReadTx().reviewReadView().checkReviewGateSQLite(ids, false)
}

func (tx *Transaction) checkReviewGateSQLite(ids []string, importHistory bool) []Problem {
	var problems []Problem
	if !importHistory {
		tx = tx.reviewReadView()
		defer func() { tx.reviewReads.mismatches = nil }()
	}
	for _, id := range ids {
		if !importHistory {
			tx.reviewReads.mismatches = make(map[string]*batchError)
		}
		_, err := validateTaskReviewMode(tx, id, false, importHistory)
		if !importHistory {
			for _, batchID := range slices.Sorted(maps.Keys(tx.reviewReads.mismatches)) {
				mismatch := tx.reviewReads.mismatches[batchID]
				problems = append(problems, Problem{Path: id, Message: mismatch.Error(), mismatch: readTargetMismatch(tx, id, mismatch)})
			}
		}
		if err != nil {
			if importHistory {
				problems = append(problems, reviewProblem(tx, id, err.Error(), err))
			} else {
				problems = append(problems, Problem{Path: id, Message: err.Error(), mismatch: readTargetMismatch(tx, id, err)})
			}
		}
	}
	return problems
}

func (r *ReadTx) compactionNotesSQLite(b Board, taskIDs []string, includeAll bool) (string, error) {
	wanted := map[string]bool{}
	for id, entry := range b.Entries {
		if _, skip := deferredCheckStates[entry.State]; skip && len(taskIDs) == 0 && !includeAll {
			continue
		}
		wanted[id] = true
	}
	compacted := map[string][]string{}
	paths, err := r.ListGroupDocuments(pruneControlGroup, "compactions/")
	if err != nil {
		return "", err
	}
	var firstErr error
	for _, p := range paths {
		if !strings.HasSuffix(p, ".json") {
			continue
		}
		raw, ok, e := r.ReadGroupDocument(pruneControlGroup, p)
		if e != nil || !ok {
			if e != nil && firstErr == nil {
				firstErr = e
			}
			continue
		}
		var rec compactionReceipt
		if json.Unmarshal(raw, &rec) != nil || rec.Schema != 1 || !ValidReviewID(rec.RunID) {
			if firstErr == nil {
				firstErr = invalidCompactionReceipt(strings.TrimSuffix(strings.TrimPrefix(p, "compactions/"), ".json"))
			}
			continue
		}
		for _, taskID := range rec.TaskIDs {
			if wanted[taskID] {
				compacted[taskID] = append(compacted[taskID], rec.RunID)
			}
		}
	}
	var notes strings.Builder
	for _, id := range sortedKeys(compacted) {
		slices.Sort(compacted[id])
		notes.WriteString(t("board.check_review_compacted", id, strings.Join(compacted[id], ", ")) + "\n")
	}
	return notes.String(), firstErr
}
