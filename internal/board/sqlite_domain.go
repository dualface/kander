package board

import (
	"context"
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
	moved, err := moveWithRunner(tx.txRunner(), entry, "", target, options)
	if err == nil && moved.State == "archived" && entry.State != "archived" {
		report, e := tx.PruneArchived()
		report.Err = e
		if options.Pruned != nil {
			*options.Pruned = report
		}
	}
	return moved, err
}

func (tx *Tx) UpdateDocumentFull(id string, o UpdateOptions) error {
	return updateDocumentWithRunner(tx.txRunner(), id, o)
}

func (tx *Tx) RollbackDocumentEntry(entry Entry, text, state, reason string) error {
	return rollbackDocumentWithRunner(tx.txRunner(), entry, text, state, reason)
}

func (r *ReadTx) ReadExecutionStandingEntry(entry Entry) (ExecutionStanding, error) {
	return readExecutionStandingWithRunner(r.txRunner(), entry)
}

func (r *ReadTx) CurrentExecutionFull(task string) (ExecutionRecord, bool, error) {
	view, err := readExecutionViewWithRunner(r.ctx, r.txRunner(), task)
	return view.Record, view.Exists, err
}

func (r *ReadTx) BindExecutionCursor(entry Entry) (ExecutionRecord, error) {
	return bindExecutionCursorWithRunner(r.txRunner(), entry)
}

func (r *ReadTx) RestoreLauncherCursor(entry Entry, recordID string, revision uint64, evidence bool) error {
	return restoreLauncherCursorWithRunner(r.txRunner(), entry, recordID, revision, evidence)
}

func (tx *Tx) BeginTaskStartEntry(entry Entry, in TaskStartInput) (Entry, ExecutionRecord, error) {
	moved, err := beginTaskStartWithRunner(tx.txRunner(), entry, "", in)
	if err != nil {
		return moved, ExecutionRecord{}, err
	}
	rec, _, err := tx.CurrentExecutionFull(entry.TaskID)
	return moved, rec, err
}

func (tx *Tx) BeginTakeoverEntry(entry Entry, in TakeoverInput) (ExecutionResult, ExecutionRecord, error) {
	res, err := beginTakeoverWithRunner(tx.txRunner(), entry, in)
	if err != nil {
		return res, ExecutionRecord{}, err
	}
	rec, _, err := tx.CurrentExecutionFull(entry.TaskID)
	return res, rec, err
}

func (tx *Tx) ConfirmTaskStartEntry(entry Entry) error {
	return confirmTaskStartWithRunner(tx.txRunner(), entry)
}

func (tx *Tx) ConfirmTaskStartSessionEntry(entry Entry, before, after string) error {
	return confirmTaskStartSessionWithRunner(tx.txRunner(), entry, before, after)
}

func (tx *Tx) UnresolveExecutionEntry(entry Entry, window, reason string) (ExecutionResult, error) {
	return unresolveExecutionWithRunner(tx.txRunner(), entry, window, reason)
}

func (tx *Tx) AdoptExecutionEntry(observed Snapshot, decision string) (ExecutionResult, error) {
	return adoptExecutionWithRunner(tx.txRunner(), observed, decision)
}

func (tx *Tx) RecordExecutionWindowEntry(entry Entry, window, resolved string) (ExecutionResult, error) {
	return recordExecutionWindowWithRunner(tx.txRunner(), entry, window, resolved)
}

func (tx *Tx) RecordExecutionSessionEntry(entry Entry, before, after string) (ExecutionResult, error) {
	return recordExecutionSessionWithRunner(tx.ctx, tx.txRunner(), entry, before, after)
}

func (tx *Tx) RecordExecutionBranchEntry(entry Entry, branch string) (ExecutionResult, error) {
	return recordExecutionBranchWithRunner(tx.txRunner(), entry, branch)
}

func (r *ReadTx) ReadDispatchFull(task, id string) (Dispatch, error) {
	return readDispatchWithRunner(r.txRunner(), task, id)
}

func (tx *Tx) CreateHistoricalReviewPlan(p ReviewPlan) error {
	return createReviewPlanWithRunner(tx.txRunner(), p, false, nil)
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
			Entries:        map[string]Entry{},
			Blocked:        map[string]string{},
			revisions:      map[string]uint64{},
			documents:      map[string]string{},
			documentErrors: map[string]error{},
			dispatches:     map[string]*DispatchSummary{},
			dispatchErrors: map[string]error{},
		}
		for id := range selected {
			if e, ok := b.Entries[id]; ok {
				filtered.Entries[id] = e
				filtered.revisions[id] = b.revisions[id]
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
		b.dispatches = map[string]*DispatchSummary{}
		b.dispatchErrors = map[string]error{}
	}
	err = r.runBoardReadTx(func(tx *Transaction) error {
		for id := range b.Entries {
			text, ok := b.documents[id]
			if !ok {
				continue
			}
			summary, derr := snapshotDispatch(tx, id, text, b.revisions[id])
			if derr != nil {
				b.dispatchErrors[id] = derr
			} else {
				b.dispatches[id] = summary
			}
		}
		return nil
	})
	return b, err
}

func (r *ReadTx) CheckDispatchFixProposal(in DispatchInput) error {
	return r.runBoardReadTx(func(tx *Transaction) error {
		return CheckDispatchFixProposal(tx, in)
	})
}

func (r *ReadTx) ValidateDispatchEvidence(task, id string) error {
	return validateDispatchEvidenceWithRunner(r.txRunner(), task, id)
}

func (r *ReadTx) DispatchReviewRange(task string) (ReviewGitEdge, error) {
	return dispatchReviewRangeWithRunner(r.txRunner(), task)
}

func (tx *Tx) PrepareDispatchFull(in DispatchInput) (Dispatch, error) {
	return prepareDispatchWithRunner(tx.txRunner(), in)
}

func (tx *Tx) BeginDispatchAttemptFull(task, id string, expected uint64, cardRevision ...uint64) (Dispatch, error) {
	return beginDispatchAttemptWithRunner(tx.txRunner(), task, id, expected, cardRevision)
}

func (tx *Tx) EndDispatchFull(task, id string, expected uint64, state DispatchState, reason string, decisions ...string) error {
	return endDispatchWithRunner(tx.txRunner(), task, id, expected, state, reason, decisions)
}

func (tx *Tx) SettleDispatchFull(task, id string, expected uint64) error {
	return settleDispatchWithRunner(tx.txRunner(), task, id, expected)
}

func (tx *Tx) AuthorizeDispatchWrapUpFull(task, id string, expected uint64, author, reason string, exit WrapUpExitEvidence) (Dispatch, error) {
	return authorizeDispatchWrapUpWithRunner(tx.txRunner(), task, id, expected, author, reason, exit)
}

func (tx *Tx) ReauthorizeDispatchFull(task, id string, expected uint64, stopped []WrapUpExitEvidence) (Dispatch, error) {
	return reauthorizeDispatchWithRunner(tx.txRunner(), task, id, expected, stopped)
}

func (tx *Tx) CreateReviewPlanFull(plan ReviewPlan, attest BatchAttestations) error {
	return createReviewPlanWithRunner(tx.txRunner(), plan, true, attest)
}

func (tx *Tx) ExtendReviewPlanFull(x ReviewPlanExtension, attest BatchAttestations) error {
	return extendReviewPlanWithRunner(tx.txRunner(), x, attest)
}

func (tx *Tx) ResolveReviewBatch(x ReviewPlanExtension, git ReviewResolutionGit) error {
	return resolveReviewBatchWithRunner(tx.txRunner(), x, git)
}

func (tx *Tx) PrepareReviewRunFull(input ReviewInput, requirements map[string]string, attest BatchAttestations, advance *ReviewAdvance, originals map[string][]byte, version string) (ReviewRun, bool, error) {
	return prepareReviewRunWithRunner(tx.txRunner(), input, requirements, attest, advance, originals, version, false)
}

func (r *ReadTx) RetryPreparedReviewRun(input ReviewInput, requirements map[string]string, advance *ReviewAdvance, originals map[string][]byte) (ReviewRun, error) {
	run, _, err := prepareReviewRunWithRunner(r.txRunner(), input, requirements, nil, advance, originals, "", true)
	return run, err
}

func (tx *Tx) UpdateReviewRunFull(run ReviewRun) (ReviewRun, error) {
	return updateReviewRunWithRunner(tx.txRunner(), run)
}

func (tx *Tx) StoreReviewArtifactFull(runID, name string, data []byte) error {
	return storeReviewArtifactWithRunner(tx.txRunner(), runID, name, data)
}

func (tx *Tx) FinalizeUploadedReview(run ReviewRun, report []byte, files map[string][]byte) (ReviewRun, error) {
	return finalizeUploadedReviewWithRunner(tx.txRunner(), run, report, files)
}

func (tx *Tx) PublishReviewRunFull(runID string) (ReviewRun, error) {
	return publishReviewRunAtomicWithRunner(tx.txRunner(), runID)
}

func (tx *Tx) SubmitReviewDispositionFull(d ReviewDisposition, expectedRevision uint64) error {
	return submitReviewDispositionWithRunner(tx.txRunner(), d, expectedRevision)
}

func (tx *Tx) PublishReviewDisposition(batchID string) (ReviewBatchView, error) {
	return publishReviewDispositionWithRunner(tx.txRunner(), batchID)
}

func (tx *Tx) AssignReviewFindings(a ReviewAssignment) error {
	return assignReviewFindingsWithRunner(tx.txRunner(), a)
}

func (tx *Tx) MapLegacyReview(m LegacyFindingMap) error {
	return mapLegacyReviewWithRunner(tx.txRunner(), m)
}

func (tx *Tx) InterpretReviewFull(m ReviewInterpretation) error {
	return interpretReviewWithRunner(tx.txRunner(), m)
}

func (tx *Tx) AdvanceReviewBatchFull(x ReviewBatchAdvance) error {
	return advanceReviewBatchWithRunner(tx.txRunner(), x)
}

func (tx *Tx) CloseReviewBatchFull(r ReviewCloseRequest, evidence ReviewGitEvidence) (ReviewClosure, error) {
	return closeReviewBatchWithRunner(tx.txRunner(), r, evidence)
}

func (tx *Tx) AbandonReviewRunFull(req ReviewAbandonRequest) error {
	return abandonReviewRunWithRunner(tx.txRunner(), req)
}

func (r *ReadTx) ReadReviewBatchView(batchID string) (ReviewBatchView, error) {
	return readReviewBatchViewWithRunner(r.txRunner(), batchID)
}

func (r *ReadTx) ReviewTaskProgress(id string) (ReviewProgress, error) {
	return reviewTaskProgressWithRunner(r.txRunner(), id)
}

func (r *ReadTx) IntegrationReview(id string) (ReviewProgress, error) {
	var progress ReviewProgress
	err := r.runBoardReadTx(func(tx *Transaction) error {
		var e error
		progress, e = IntegrationReview(tx, id)
		return e
	})
	return progress, err
}

func (r *ReadTx) GroupIntegrationReview() func(string) (ReviewProgress, error) {
	btx := &Transaction{
		sqliteRead: r,
		scope:      LockScope{ExclusiveBoard: true, ReadOnly: true},
		record:     OperationRecord{Schema: 1, Revisions: map[string]uint64{}},
	}
	return GroupIntegrationReview(btx)
}

func (r *ReadTx) IntegrationGroupMembers(group string, ids []string) error {
	return r.runBoardReadTx(func(tx *Transaction) error {
		return IntegrationGroupMembers(tx, group, ids)
	})
}

func (r *ReadTx) ReviewBatchResolutionFacts(x ReviewPlanExtension) (ReviewResolutionFacts, error) {
	return reviewBatchResolutionFactsWithRunner(r.txRunner(), x)
}

func (r *ReadTx) ReviewRemainingMembers(ids []string) ([]string, error) {
	return reviewRemainingMembersWithRunner(r.txRunner(), ids)
}

func (r *ReadTx) ReviewIncrementalContext(runID string) ([]byte, error) {
	return reviewIncrementalContextWithRunner(r.txRunner(), runID)
}

func (r *ReadTx) ReviewNeedsInterpretation(runID string) (bool, error) {
	return reviewNeedsInterpretationWithRunner(r.txRunner(), runID)
}

func (r *ReadTx) ReviewPublicationComplete(runID string) error {
	return reviewPublicationCompleteWithRunner(r.txRunner(), runID)
}

func (r *ReadTx) ReadReviewInputFull(runID, name string) ([]byte, error) {
	return readReviewInputWithRunner(r.txRunner(), runID, name)
}

func (r *ReadTx) ReadReviewOriginalFull(runID, name string) ([]byte, error) {
	return readReviewOriginalWithRunner(r.txRunner(), runID, name)
}

func (tx *Tx) ClaimCoordinatorFull(r CoordinatorClaim) (CoordinatorCheckpoint, error) {
	return claimCoordinatorWithRunner(tx.ctx, tx.txRunner(), r)
}

func (tx *Tx) ReconcileCoordinatorFull(r CoordinatorReconcile, verify func(context.Context, CoordinatorGitFacts) error) (CoordinatorCheckpoint, error) {
	return reconcileCoordinatorWithRunner(tx.ctx, tx.txRunner(), r, verify)
}

func (tx *Tx) RecoverCoordinatorFull(r CoordinatorRecover, observed uint64) (CoordinatorCheckpoint, error) {
	return recoverCoordinatorWithRunner(tx.ctx, tx.txRunner(), r, observed)
}

func (tx *Tx) RemoveCoordinatorMemberFull(r CoordinatorRemoveMember) (CoordinatorCheckpoint, error) {
	return removeCoordinatorMemberWithRunner(tx.ctx, tx.txRunner(), r)
}

func (r *ReadTx) CollectCoordinatorGitFacts(req CoordinatorReconcile) ([]CoordinatorGitFacts, error) {
	return collectCoordinatorGitFactsWithRunner(r.ctx, r.txRunner(), req)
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
		return out, coordinatorError("invalid task group: " + group)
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
			witnessed, err := wrapUpsWitnessed(tx, group, id)
			if err != nil || !witnessed {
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

func (r *ReadTx) CheckBoard(taskIDs []string, includeAll bool) (code int, stdout string, stderr []string, err error) {
	return r.checkBoardSQLite(taskIDs, includeAll, false)
}

func (r *ReadTx) CheckBoardForImport() (code int, stdout string, stderr []string, err error) {
	return r.checkBoardSQLite(nil, true, true)
}

func (r *ReadTx) CheckBoardForImportProblems() (ImportCheck, error) {
	fullBoard, _, allProblems, err := r.collectBoardProblemsSQLite(nil, true, true)
	if err != nil {
		return ImportCheck{}, err
	}
	return classifyImportProblems(fullBoard, allProblems), nil
}

func (r *ReadTx) SnapshotDigest() (string, error) {
	h := sha256.New()
	rows, err := r.q.QueryContext(r.ctx, `SELECT task_id, state, revision, contract_frozen FROM tasks ORDER BY task_id`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var id, state, rev string
		var frozen int
		if err := rows.Scan(&id, &state, &rev, &frozen); err != nil {
			return "", err
		}
		fmt.Fprintf(h, "task\x00%s\x00%s\x00%s\x00%d\n", id, state, rev, frozen)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	docRows, err := r.q.QueryContext(r.ctx, `SELECT task_id, path, content FROM task_documents ORDER BY task_id, path`)
	if err != nil {
		return "", err
	}
	defer docRows.Close()
	for docRows.Next() {
		var id, path string
		var content []byte
		if err := docRows.Scan(&id, &path, &content); err != nil {
			return "", err
		}
		sum := sha256.Sum256(content)
		fmt.Fprintf(h, "doc\x00%s\x00%s\x00%x\n", id, path, sum)
	}
	if err := docRows.Err(); err != nil {
		return "", err
	}
	grpRows, err := r.q.QueryContext(r.ctx, `SELECT group_id, path, content FROM group_documents WHERE group_id != '00000000-service-group' ORDER BY group_id, path`)
	if err != nil {
		return "", err
	}
	defer grpRows.Close()
	for grpRows.Next() {
		var gid, path string
		var content []byte
		if err := grpRows.Scan(&gid, &path, &content); err != nil {
			return "", err
		}
		sum := sha256.Sum256(content)
		fmt.Fprintf(h, "group\x00%s\x00%s\x00%x\n", gid, path, sum)
	}
	if err := grpRows.Err(); err != nil {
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
			Entries:        map[string]Entry{},
			Blocked:        map[string]string{},
			revisions:      map[string]uint64{},
			documents:      map[string]string{},
			documentErrors: map[string]error{},
		}
		for _, raw := range taskIDs {
			id, e := NormalizeTaskID(raw)
			if e != nil {
				return Board{}, Board{}, nil, e
			}
			selected[id] = struct{}{}
			if entry, ok := fullBoard.Entries[id]; ok {
				b.Entries[id] = entry
				b.revisions[id] = fullBoard.revisions[id]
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
	for _, entry := range b.Entries {
		if len(taskIDs) == 0 && !includeAll {
			if _, skip := deferredCheckStates[entry.State]; skip {
				continue
			}
		}
		text, e := b.Document(entry.TaskID)
		if e != nil {
			continue
		}
		if _, e = taskSize(entry, text); e != nil {
			allProblems = append(allProblems, Problem{Path: entry.Path, Message: e.Error()})
		} else if len(fieldLines(text, FieldSize)) == 0 {
			allProblems = append(allProblems, Problem{Path: entry.Path, Message: t("board.size_missing", entry.TaskID)})
		}
	}

	var reviewTasks []string
	for id, entry := range b.Entries {
		if len(taskIDs) == 0 && !includeAll {
			if _, skip := deferredCheckStates[entry.State]; skip {
				continue
			}
		}
		if _, e := b.Document(id); e == nil {
			reviewTasks = append(reviewTasks, id)
		}
	}
	slices.Sort(reviewTasks)
	reviewProblems, reviewErr := r.checkReviewEvidenceSQLite(reviewTasks)
	if reviewErr != nil {
		allProblems = append(allProblems, Problem{Path: "", Message: reviewErr.Error()})
	}
	allProblems = append(allProblems, reviewProblems...)
	allProblems = append(allProblems, r.checkReviewGateSQLite(reviewTasks, importHistory)...)
	allProblems = append(allProblems, dependencyProblems(fullBoard, selected, skipStates)...)
	allProblems = append(allProblems, contractProblems(b)...)
	allProblems = append(allProblems, integrationTargetProblems(b, fullBoard, includeAll || len(taskIDs) > 0)...)
	return fullBoard, b, allProblems, nil
}

func (r *ReadTx) checkBoardSQLite(taskIDs []string, includeAll, importHistory bool) (code int, stdout string, stderr []string, err error) {
	_, b, allProblems, err := r.collectBoardProblemsSQLite(taskIDs, includeAll, importHistory)
	if err != nil {
		return 1, "", nil, err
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
	for _, problem := range allProblems {
		stderr = append(stderr, t("board.invalid", problem.Message))
	}
	if len(allProblems) > 0 {
		return 1, t("board.checked_valid_invalid", itoa(checked), itoa(len(allProblems))) + "\n" + notes, stderr, nil
	}
	return 0, t("board.ok_tasks", itoa(checked)) + "\n" + notes, nil, nil
}

func (r *ReadTx) checkReviewEvidenceSQLite(ids []string) (problems []Problem, err error) {
	if len(ids) == 0 {
		return nil, nil
	}
	ids = slices.Clone(ids)
	sort.Strings(ids)
	var active *Transaction
	add := func(id string, e error) {
		problems = append(problems, reviewProblem(active, id, id+": "+e.Error(), e))
	}
	receiverRuns := map[string]ReviewRun{}
	err = r.runBoardReadTx(func(tx *Transaction) error {
		active = tx
		defer func() { active = nil }()
		runs := map[string]ReviewRun{}
		entries, e := tx.listGroupSubdir(reviewControlGroup, "runs")
		if e != nil && !isNotExist(e) {
			return e
		}
		for _, entry := range entries {
			if !ValidReviewID(entry.Name) || !entry.IsDir {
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
			for _, runID := range runIDs {
				run := runs[runID]
				if !containsID(run.TaskIDs, id) || pruned[runID] {
					continue
				}
				if _, _, e = r.readCompactionReceiptTx(runID, run.TaskIDs); e != nil {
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
	if err == nil {
		for _, run := range receiverRuns {
			if _, e := r.ReviewNeedsInterpretation(run.RunID); e != nil {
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
	return problems, err
}

func (r *ReadTx) checkReviewGateSQLite(ids []string, importHistory bool) []Problem {
	var problems []Problem
	_ = r.runBoardReadTx(func(tx *Transaction) error {
		for _, id := range ids {
			if _, err := validateTaskReviewMode(tx, id, false, importHistory); err != nil {
				problem := Problem{Path: id, Message: err.Error()}
				if importHistory {
					problem = reviewProblem(tx, id, err.Error(), err)
				}
				problems = append(problems, problem)
			}
		}
		return nil
	})
	return problems
}

func (r *ReadTx) compactionNotesSQLite(b Board, taskIDs []string, includeAll bool) (string, error) {
	var ids []string
	for id, entry := range b.Entries {
		if _, skip := deferredCheckStates[entry.State]; skip && len(taskIDs) == 0 && !includeAll {
			continue
		}
		ids = append(ids, id)
	}
	compacted := map[string][]string{}
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	paths, err := r.ListGroupDocuments(pruneControlGroup, "compaction/")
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
				firstErr = invalidCompactionReceipt(strings.TrimSuffix(strings.TrimPrefix(p, "compaction/"), ".json"))
			}
			continue
		}
		for _, taskID := range rec.TaskIDs {
			if wanted[taskID] {
				compacted[taskID] = append(compacted[taskID], rec.RunID)
			}
		}
	}
	for id := range compacted {
		slices.Sort(compacted[id])
	}
	var notes strings.Builder
	for _, id := range sortedKeys(compacted) {
		notes.WriteString(t("board.check_review_compacted", id, strings.Join(compacted[id], ", ")) + "\n")
	}
	return notes.String(), firstErr
}
