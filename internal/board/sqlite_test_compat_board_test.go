package board

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/executionledger"
	"github.com/dualface/kander/v2/internal/statemachine/residualledger"
	"github.com/dualface/kander/v2/internal/testassert"
)

func LoadBoard(root string) (Board, error) {
	return storeRead(root, func(r *ReadTx) (Board, error) { return r.BoardView() })
}
func Scan(root string) (Board, error)                      { return LoadBoard(root) }
func ScanTargets(root string, ids []string) (Board, error) { return LoadBoard(root) }
func ScanDispatchesContext(_ context.Context, root string, ids []string) (Board, error) {
	return storeRead(root, func(r *ReadTx) (Board, error) { return r.ScanDispatches(ids) })
}
func ReadSnapshot(root, id string) (Snapshot, error) {
	return storeRead(root, func(r *ReadTx) (Snapshot, error) { return r.Snapshot(id) })
}
func ReadCardFile(entry Entry, name string) ([]byte, bool, error) {
	var data []byte
	var found bool
	err := testStoreRead(os.Getenv(EnvBoardDir), func(r *ReadTx) error {
		if err := validStoreDocumentPath(name); err != nil {
			return err
		}
		var e error
		data, found, e = r.ReadDocument(entry.TaskID, name)
		return e
	})
	return data, found, err
}
func ReadDocument(root, id, name string) ([]byte, error) {
	return storeRead(root, func(r *ReadTx) ([]byte, error) {
		b, found, err := r.ReadDocument(id, name)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, os.ErrNotExist
		}
		return b, nil
	})
}
func mustScan(t *testing.T, root string) Board {
	t.Helper()
	b, err := LoadBoard(root)
	testassert.NoErr(t, err)

	return b
}
func relocateCards(t *testing.T, root, state string, ids ...string) {
	t.Helper()
	testassert.NoErr(t, testStoreWrite(root, func(tx *Tx) error {
		return tx.runBoardTx(func(btx *Transaction) error {
			for _, id := range ids {
				if err := btx.Relocate(id, state); err != nil {
					return err
				}
			}
			return nil
		})
	}))
}
func requireNoReviewProblems(t *testing.T, root string, ids ...string) {
	t.Helper()
	problems, err := CheckReviewEvidence(root, ids)
	testassert.NoErr(t, err)
	testassert.Len(t, problems, 0, "review problems: %+v", problems)
}
func RecordExecutionProcess(root string, entry Entry, process ExecutionProcess) (ExecutionResult, error) {
	return storeWrite(root, func(tx *Tx) (ExecutionResult, error) {
		return tx.executionWrite(entry, func(btx *Transaction, s Snapshot, l *executionLedger) (string, error) {
			if l.current.Process != nil {
				return "", coordinatorError("immutable start original")
			}
			path := executionPath(l.task, l.current.ID, "process")
			if _, ok, err := btx.ReadGroup(taskStartGroup, path); err != nil {
				return "", err
			} else if ok {
				return "", coordinatorError("immutable start original")
			}
			k, fence, err := fencedLedger(s, l, entry.Version)
			if err != nil {
				return "", err
			}
			if !k.step(executionledger.Field{Fence: fence, Text: false}) {
				return "", coordinatorError("start success binding")
			}
			if err := btx.PutGroup(taskStartGroup, path, reviewJSON(process)); err != nil {
				return "", err
			}
			updated := *l.current
			updated.Process = &process
			if err := putCurrentRecord(btx, s, l, updated); err != nil {
				return "", err
			}
			return "", putTransition(btx, l, transitionFrom(TransitionProcessIdentity, s, l.current).withCard(s, s.Text, s.Revision))
		})
	})
}
func ReadExecutionSnapshot(root, task string, auth ExecutionAuthorization) (Snapshot, error) {
	return storeRead(root, func(r *ReadTx) (Snapshot, error) {
		var s Snapshot
		err := r.runBoardReadTx(func(tx *Transaction) error {
			var e error
			if s, e = tx.Snapshot(task); e != nil {
				return e
			}
			return tx.requireExecution(s, auth, false)
		})
		return s, err
	})
}
func readExecutionView(_ context.Context, root, task string) (ExecutionView, error) {
	return storeRead(root, func(r *ReadTx) (ExecutionView, error) { return r.readExecutionView(task) })
}
func readVersion(root, id string) (versionRecord, error) {
	return storeRead(root, func(r *ReadTx) (versionRecord, error) {
		row, found, err := r.GetTaskRow(id)
		if err != nil {
			return versionRecord{}, err
		}
		if !found {
			return versionRecord{}, os.ErrNotExist
		}
		return versionRecord{Revision: row.Revision, OperationID: row.OperationID, ContractFrozen: row.ContractFrozen}, nil
	})
}
func memberConfirmed(s Snapshot, old CoordinatorMember) bool {
	return newMirrorKernel(old).confirmed(s, old)
}
func BoardPayloadContext(_ context.Context, root string) (BoardView, error) {
	return storeRead(root, func(r *ReadTx) (BoardView, error) {
		rows, _, err := r.ListTasks(TaskListQuery{}, nil)
		if err != nil {
			return BoardView{}, err
		}
		tasks := make([]TaskSummary, len(rows))
		for i, row := range rows {
			tasks[i] = row.Summary
		}
		return BoardView{GeneratedAt: time.Now().UTC().Format(time.RFC3339), Root: root, Tasks: tasks}, nil
	})
}
func ReadBlockedMembers(_ context.Context, root, group string, into map[string]string) error {
	c, err := ReadCoordinatorCheckpoint(root, group)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for id, m := range c.Members {
		if m.Blocked != nil {
			into[id] = m.Blocked.Reason
		}
	}
	return nil
}
func (l *sqliteResidualLedger) touch(id string) { l.changed[id] = true }
func reviewGateScope(root, id string, exclusive bool) (LockScope, error) {
	return LockScope{Tasks: []string{id}, Groups: []string{reviewControlGroup, taskStartGroup}, ExclusiveBoard: exclusive}, nil
}
func dispatchEvidenceScope(root string, in DispatchInput) (LockScope, error) {
	return LockScope{Tasks: []string{in.TaskID}, Groups: []string{dispatchRegistry, reviewControlGroup, taskStartGroup}}, nil
}
func residualPruneGroupEligible(name string) bool {
	_, ok := stepResidualLedger(residualledger.PruneGroupEligible{ValidTaskGroup: taskGroupRe.MatchString(name), ReservedPrefix: strings.HasPrefix(name, residualReservedPrefix)})

	return ok
}
func readPruneReceipt(root, id string) (pruneReceipt, error) {
	return storeRead(root, func(rd *ReadTx) (pruneReceipt, error) {
		var r pruneReceipt
		err := rd.runBoardReadTx(func(tx *Transaction) error { var e error; r, e = tx.readPruneReceiptTx(id); return e })
		return r, err
	})
}
func InitBoard(project string) (string, string, string, error) {
	root := os.Getenv(EnvBoardDir)
	if root == "" {
		root = filepath.Join(project, "kanban")
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", "", "", err
	}
	_, err := testStoreForRoot(root)
	return root, "", "", err
}
func InitBoardWithOptions(project string, opts InitOptions) (string, string, string, int, error) {
	root, ex, r, err := InitBoard(project)
	if err != nil {
		return root, ex, r, 0, err
	}
	if opts.Pruned != nil {
		var rep PruneReport
		err = testStoreWrite(root, func(tx *Tx) error { var e error; rep, e = tx.PruneArchived(); return e })
		rep.Err = err
		*opts.Pruned = rep
	}
	return root, ex, r, 0, nil
}
func FixProposalScope(root string, fix *DispatchFixBinding) LockScope {
	var out LockScope
	if fix == nil {
		return out
	}
	_ = testStoreRead(root, func(r *ReadTx) error {
		if b, found, err := r.LookupReviewBatch(fix.BatchID); err == nil && found && b.BatchID == fix.BatchID {
			out.Tasks = b.TaskIDs
		}
		return nil
	})
	return out
}
func checkUnplannedReviewRuns(tx *Transaction, p ReviewPlan) error {
	return checkUnplannedReviewRunsGate(tx, p, false, false)
}
func createReviewPlan(root string, p ReviewPlan, restrictNewShape bool, attest BatchAttestations, _ ...TransactionExtension) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.createReviewPlan(p, restrictNewShape, attest) })
}
func (tx *Transaction) RecordDecision(taskID string, kind DecisionKind, in DecisionInput, now time.Time) (DecisionRecord, error) {
	return tx.sqliteTx.RecordDecision(taskID, kind, in, now)
}
func (tx *Transaction) SetDecisionMode(taskID string, mode DecisionMode) error {
	_, err := tx.sqliteTx.SetDecisionMode(taskID, mode)
	return err
}
func (tx *Transaction) RecordResiduals(taskID string, in ResidualRecordInput, now time.Time) ([]ResidualItem, error) {
	return tx.sqliteTx.RecordResiduals(taskID, in, now)
}
func (tx *Transaction) TriageResiduals(kind string, entries []ResidualTriageInput, author, decision string, now time.Time) ([]ResidualTriage, error) {
	return tx.sqliteTx.TriageResiduals(kind, entries, author, decision, now)
}
func (tx *Transaction) AcceptResidualProposals(kind string, filter ResidualFilter, author, decision string, now time.Time) ([]ResidualTriage, error) {
	return tx.sqliteTx.AcceptResidualProposals(kind, filter, author, decision, now)
}
func newResidualLedger(tx *Transaction) *sqliteResidualLedger {
	if tx.sqliteTx != nil {
		return newSQLiteResidualLedger(tx.sqliteTx)
	}
	return newSQLiteResidualReader(tx.sqliteRead)
}
func NewTask(root, kind, slug, title, language string, large bool) (string, error) {
	return NewTaskWithTransaction(root, NewTaskInput{Kind: kind, Slug: slug, Title: title, Language: language, Large: large})
}
func NewTaskWithTransaction(root string, input NewTaskInput, _ ...TransactionExtension) (string, error) {
	s, err := storeWrite(root, func(tx *Tx) (Snapshot, error) { return tx.NewTask(input) })
	return filepath.Join(root, filepath.FromSlash(s.Entry.Path)), err
}
func ImportTask(root string, req ImportRequest) (ImportResult, error) {
	return storeWrite(root, func(tx *Tx) (ImportResult, error) { return tx.ImportTask(req) })
}
func UpdateDocument(root, id string, o UpdateOptions) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.UpdateDocumentFull(id, o) })
}
func RollbackDocument(root string, entry Entry, text, state string, reason ...string) error {
	why := ""
	if len(reason) > 0 {
		why = reason[0]
	}
	return testStoreWrite(root, func(tx *Tx) error { return tx.RollbackDocumentEntry(entry, text, state, why) })
}
func MoveEntry(entry Entry, root, target string) (Entry, error) {
	return MoveWithOptions(entry, root, target, MoveOptions{})
}
func MoveWithOptions(entry Entry, root, target string, opts MoveOptions) (Entry, error) {
	return storeWrite(root, func(tx *Tx) (Entry, error) { return tx.MoveEntry(entry, target, opts) })
}
func Assign(root, id, assignee string, expected *uint64, _ ...TransactionExtension) error {
	return testStoreWrite(root, func(tx *Tx) error { _, err := tx.Assign(id, assignee, expected); return err })
}
func ConfirmRequest(root, id string, input ConfirmInput, _ ...TransactionExtension) error {
	return testStoreWrite(root, func(tx *Tx) error { _, err := tx.ConfirmRequest(id, input); return err })
}
func Decisions(root, id string) ([]DecisionRecord, error) {
	return storeRead(root, func(r *ReadTx) ([]DecisionRecord, error) { return r.Decisions(id) })
}
func CreateReviewPlan(root string, p ReviewPlan) error {
	return CreateReviewPlanWithTransaction(root, p, nil)
}
func CreateReviewPlanWithTransaction(root string, p ReviewPlan, attest BatchAttestations, _ ...TransactionExtension) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.CreateReviewPlanFull(p, attest) })
}
func CreateHistoricalReviewPlan(root string, p ReviewPlan) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.CreateHistoricalReviewPlan(p) })
}
func ExtendReviewPlan(root string, x ReviewPlanExtension) error {
	return ExtendReviewPlanWithTransaction(root, x, nil)
}
func ExtendReviewPlanWithTransaction(root string, x ReviewPlanExtension, attest BatchAttestations, _ ...TransactionExtension) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.ExtendReviewPlanFull(x, attest) })
}
func ResolveReviewBatch(root string, x ReviewPlanExtension, git ReviewResolutionGit) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.ResolveReviewBatch(x, git) })
}
func PrepareReviewRun(root string, input ReviewInput, requirements map[string]string, advance *ReviewAdvance, originals map[string][]byte, version string) (ReviewRun, bool, error) {
	return PrepareReviewRunWithTransaction(root, input, requirements, nil, advance, originals, version)
}
func PrepareReviewRunWithTransaction(root string, input ReviewInput, requirements map[string]string, attest BatchAttestations, advance *ReviewAdvance, originals map[string][]byte, version string, _ ...TransactionExtension) (ReviewRun, bool, error) {
	var run ReviewRun
	var fresh bool
	err := testStoreWrite(root, func(tx *Tx) error {
		var e error
		run, fresh, e = tx.PrepareReviewRunFull(input, requirements, attest, advance, originals, version)
		return e
	})
	return run, fresh, err
}
func UpdateReviewRun(root string, run ReviewRun) error {
	return testStoreWrite(root, func(tx *Tx) error { _, err := tx.UpdateReviewRunFull(run); return err })
}
func StoreReviewArtifact(root, runID, name string, data []byte) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.StoreReviewArtifactFull(runID, name, data) })
}
func FinalizeReviewRun(root string, run ReviewRun, report []byte) (ReviewRun, error) {
	return FinalizeUploadedReview(root, run, report, nil)
}
func FinalizeUploadedReview(root string, run ReviewRun, report []byte, files map[string][]byte) (ReviewRun, error) {
	return storeWrite(root, func(tx *Tx) (ReviewRun, error) { return tx.FinalizeUploadedReview(run, report, files) })
}
func PublishReviewRun(root, runID string) (ReviewRun, map[string]error, error) {
	out, err := storeWrite(root, func(tx *Tx) (ReviewRun, error) { return tx.PublishReviewRunFull(runID) })
	return out, map[string]error{}, err
}
func PublishReviewRunAtomic(root, runID string, extensions ...TransactionExtension) (ReviewRun, error) {
	return storeWrite(root, func(tx *Tx) (ReviewRun, error) {
		var out ReviewRun
		err := tx.runBoardTx(func(btx *Transaction) error {
			for _, ext := range extensions {
				if ext.Before != nil {
					if e := ext.Before(btx); e != nil {
						return e
					}
				}
			}
			var e error
			if out, e = tx.PublishReviewRunFull(runID); e != nil {
				return e
			}
			for _, ext := range extensions {
				if ext.After != nil {
					if e := ext.After(btx); e != nil {
						return e
					}
				}
			}
			return nil
		})
		return out, err
	})
}
func ReadReviewPlan(root, planID string) (ReviewPlan, error) {
	return storeRead(root, func(r *ReadTx) (ReviewPlan, error) { return r.ReadReviewPlan(planID) })
}
func ReadReviewBatch(root, batchID string) (ReviewBatch, error) {
	return storeRead(root, func(r *ReadTx) (ReviewBatch, error) { return r.ReadReviewBatch(batchID) })
}
func ReadReviewBatchView(root, batchID string) (ReviewBatchView, error) {
	return storeRead(root, func(r *ReadTx) (ReviewBatchView, error) { return r.ReadReviewBatchView(batchID) })
}
func ReadReviewRun(root, runID string) (ReviewRun, error) {
	return storeRead(root, func(r *ReadTx) (ReviewRun, error) { return r.ReadReviewRun(runID) })
}
func LookupReviewRun(root, runID string) (ReviewRun, bool, error) {
	var out ReviewRun
	var found bool
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, found, e = r.LookupReviewRun(runID); return e })
	return out, found, err
}
func ReadReviewOriginal(root, runID, name string) ([]byte, error) {
	return storeRead(root, func(r *ReadTx) ([]byte, error) { return r.ReadReviewOriginalFull(runID, name) })
}
func ReviewRunCompacted(root, runID string) (bool, error) {
	return storeRead(root, func(r *ReadTx) (bool, error) { return r.ReviewRunCompacted(runID) })
}
func AssignReviewFindings(root string, a ReviewAssignment) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.AssignReviewFindings(a) })
}
func SubmitReviewDisposition(root string, d ReviewDisposition, expected uint64) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.SubmitReviewDispositionFull(d, expected) })
}
func PublishReviewDisposition(root, batchID string) (ReviewBatchView, error) {
	return storeWrite(root, func(tx *Tx) (ReviewBatchView, error) { return tx.PublishReviewDisposition(batchID) })
}
func MapLegacyReview(root string, m LegacyFindingMap) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.MapLegacyReview(m) })
}
func InterpretReview(root string, m ReviewInterpretation) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.InterpretReviewFull(m) })
}
func ReviewNeedsInterpretation(root, runID string) (bool, error) {
	return storeRead(root, func(r *ReadTx) (bool, error) { return r.ReviewNeedsInterpretation(runID) })
}
func AdvanceReviewBatch(root string, x ReviewBatchAdvance) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.AdvanceReviewBatchFull(x) })
}
func CloseReviewBatch(root string, r ReviewCloseRequest, evidence ReviewGitEvidence) (ReviewClosure, error) {
	return storeWrite(root, func(tx *Tx) (ReviewClosure, error) { return tx.CloseReviewBatchFull(r, evidence) })
}
func AbandonReviewRunWithTransaction(root string, req ReviewAbandonRequest, _ ...TransactionExtension) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.AbandonReviewRunFull(req) })
}
func ReviewTaskProgress(root, id string) (ReviewProgress, error) {
	return storeRead(root, func(r *ReadTx) (ReviewProgress, error) { return r.ReviewTaskProgress(id) })
}
func IntegrationReviewProgress(root, id string) (ReviewProgress, error) {
	return storeRead(root, func(r *ReadTx) (ReviewProgress, error) { return r.IntegrationReview(id) })
}
func ReviewRemainingMembers(root string, ids []string) ([]string, error) {
	return storeRead(root, func(r *ReadTx) ([]string, error) { return r.ReviewRemainingMembers(ids) })
}
func ReviewIncrementalContext(root, runID string) ([]byte, error) {
	return storeRead(root, func(r *ReadTx) ([]byte, error) { return r.ReviewIncrementalContext(runID) })
}
func ReviewPublicationComplete(root, runID string) error {
	return testStoreRead(root, func(r *ReadTx) error { return r.ReviewPublicationComplete(runID) })
}
func ReviewBatchResolutionEdges(root string, x ReviewPlanExtension) ([]ReviewGitEdge, error) {
	out, err := storeRead(root, func(r *ReadTx) (ReviewResolutionFacts, error) { return r.ReviewBatchResolutionFacts(x) })
	return out.Edges, err
}
func CheckReviewEvidence(root string, ids []string) ([]Problem, error) {
	return storeRead(root, func(r *ReadTx) ([]Problem, error) { return r.checkReviewEvidenceSQLite(ids) })
}
func CheckReviewGate(root string, ids []string) []Problem {
	out, _ := storeRead(root, func(r *ReadTx) ([]Problem, error) { return r.checkReviewGateSQLite(ids, false), nil })
	return out
}
func CheckBoard(root string, ids []string, includeAll bool) (int, string, []string, error) {
	var code int
	var stdout string
	var stderr []string
	err := testStoreRead(root, func(r *ReadTx) error {
		var e error
		code, stdout, stderr, e = r.CheckBoard(ids, includeAll)
		return e
	})
	return code, stdout, stderr, err
}
func CheckBoardForImport(root string) (int, string, []string, error) {
	var code int
	var stdout string
	var stderr []string
	err := testStoreRead(root, func(r *ReadTx) error {
		var e error
		code, stdout, stderr, e = r.CheckBoardForImport()
		return e
	})
	return code, stdout, stderr, err
}
func CheckBoardForImportProblems(root string) (ImportCheck, error) {
	return storeRead(root, func(r *ReadTx) (ImportCheck, error) { return r.CheckBoardForImportProblems() })
}
