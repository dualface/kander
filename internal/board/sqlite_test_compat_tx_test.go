package board

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type LockScope struct {
	ExclusiveBoard  bool
	Tasks           []string
	Groups          []string
	ReadOnly        bool
	validateMutable bool
}

type TransactionExtension struct {
	Groups []string
	Tasks  []string
	Before func(*Transaction) error
	After  func(*Transaction) error
}

type InitOptions struct {
	Maintenance bool
	Pruned      *PruneReport
}

type V1ImportResult struct {
	AddedTasks       int
	ExistingTasks    []string
	SkippedConflicts []string
	ImportedFiles    int
}

var (
	testStoreMu        sync.Mutex
	testStoreCache     = map[string]*Store{}
	testFastModelStore atomic.Bool
)

func testOpenFastStore(dbPath string) (*Store, error) {
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(absPath), 0o700); err != nil {
		return nil, err
	}
	info, statErr := os.Stat(absPath)
	needsInit := os.IsNotExist(statErr) || (statErr == nil && info.Size() == 0)
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(absPath)}
	dsn := u.String() + "?_pragma=journal_mode(MEMORY)&_pragma=synchronous(OFF)&_pragma=temp_store(MEMORY)&_pragma=locking_mode(EXCLUSIVE)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if needsInit {
		if err := initProjectStoreSchema(context.Background(), db); err != nil {
			return nil, errors.Join(err, db.Close())
		}
	}
	return &Store{writer: db, reader: db, path: absPath, memory: true, now: time.Now}, nil
}

func testStoreForRoot(root string) (*Store, error) {
	key := filepath.Clean(root)
	testStoreMu.Lock()
	defer testStoreMu.Unlock()
	if s, ok := testStoreCache[key]; ok {
		return s, nil
	}
	dbPath := filepath.Join(key, ProjectStoreFilename)
	var (
		s   *Store
		err error
	)
	if testFastModelStore.Load() {
		s, err = testOpenFastStore(dbPath)
	} else {
		s, err = OpenStore(dbPath)
	}
	if err != nil {
		return nil, err
	}
	testStoreCache[key] = s
	return s, nil
}

func closeTestStoreForRoot(root string) {
	key := filepath.Clean(root)
	testStoreMu.Lock()
	s, ok := testStoreCache[key]
	delete(testStoreCache, key)
	testStoreMu.Unlock()
	if ok && s != nil {
		_ = s.Close()
	}
}

func testStoreWrite(root string, fn func(*Tx) error) error {
	s, err := testStoreForRoot(root)
	if err != nil {
		return err
	}
	return s.Write(context.Background(), fn)
}

func testStoreRead(root string, fn func(*ReadTx) error) error {
	s, err := testStoreForRoot(root)
	if err != nil {
		return err
	}
	return s.Read(context.Background(), fn)
}

func reviewScope(ids []string, readOnly bool) LockScope {
	return LockScope{Groups: []string{reviewControlGroup}, Tasks: ids, ReadOnly: readOnly}
}

func reviewLedgerScope(ids []string, readOnly bool) LockScope {
	return LockScope{Groups: []string{reviewControlGroup, taskStartGroup}, Tasks: ids, ReadOnly: readOnly}
}

func IntegrationScope(ids []string, group string) LockScope {
	return LockScope{Groups: []string{reviewControlGroup, taskStartGroup, group}, Tasks: ids, ExclusiveBoard: true}
}

func WithTransaction(root string, scope LockScope, fn func(*Transaction) error, extensions ...TransactionExtension) error {
	run := func(tx *Transaction) error {
		for _, ext := range extensions {
			if ext.Before != nil {
				if err := ext.Before(tx); err != nil {
					return err
				}
			}
		}
		if err := fn(tx); err != nil {
			return err
		}
		for _, ext := range extensions {
			if ext.After != nil {
				if err := ext.After(tx); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if scope.ReadOnly {
		return testStoreRead(root, func(r *ReadTx) error {
			if scope.validateMutable {
				return r.runBoardReadTxMutable(run)
			}
			return r.runBoardReadTx(run)
		})
	}
	return testStoreWrite(root, func(tx *Tx) error { return tx.runBoardTx(run) })
}

func (tx *Tx) UpdateDocument(taskID string, o UpdateOptions) (Snapshot, error) {
	if err := tx.UpdateDocumentFull(taskID, o); err != nil {
		return Snapshot{}, err
	}
	return tx.Snapshot(taskID)
}

func (tx *Tx) CreateReviewPlan(p ReviewPlan, attest BatchAttestations) (ReviewPlan, error) {
	if err := tx.CreateReviewPlanFull(p, attest); err != nil {
		return ReviewPlan{}, err
	}
	return tx.ReadReviewPlan(p.PlanID)
}

func (tx *Tx) ExtendReviewPlan(x ReviewPlanExtension, attest BatchAttestations) (ReviewPlan, error) {
	if err := tx.ExtendReviewPlanFull(x, attest); err != nil {
		return ReviewPlan{}, err
	}
	return tx.ReadReviewPlan(x.PlanID)
}

func (tx *Tx) PrepareReviewRun(input ReviewInput, originals map[string][]byte, version string) (ReviewRun, bool, error) {
	if input.Reviewer == "" {
		input.Reviewer = "codex"
	}
	if input.Model == "" {
		input.Model = "model"
	}
	if input.Effort == "" {
		input.Effort = "high"
	}
	if input.CWD == "" {
		input.CWD = "/repo"
	}
	if input.PreviousRunID != "" && input.ReviewedCommit == "" {
		input.ReviewedCommit = input.Commit
	}
	norm := map[string][]byte{
		"task-context.md":   []byte("task context\n"),
		"review-context.md": []byte("review context\n"),
	}
	if b, ok := originals["task-context.md"]; ok {
		norm["task-context.md"] = b
	}
	if b, ok := originals["review-context.md"]; ok {
		norm["review-context.md"] = b
	}
	run, fresh, err := tx.PrepareReviewRunFull(input, nil, nil, nil, norm, version)
	if err != nil {
		return run, fresh, err
	}
	for k, v := range originals {
		if k != "task-context.md" && k != "review-context.md" {
			_ = tx.PutGroupDocument(reviewControlGroup, "runs/"+run.RunID+"/inputs/"+k, v)
		}
	}
	return run, fresh, nil
}

func (tx *Tx) FinalizeReviewRun(run ReviewRun, report []byte, extras map[string][]byte) (ReviewRun, error) {
	if !ValidReviewID(run.RunID) {
		return ReviewRun{}, reviewError("run_id")
	}
	if run.Hashes == nil {
		run.Hashes = map[string]string{}
	}
	if run.Published == nil {
		run.Published = map[string]bool{}
	}
	if err := tx.PutGroupDocument(reviewControlGroup, "runs/"+run.RunID+"/originals/report.md", report); err != nil {
		return ReviewRun{}, err
	}
	run.Hashes["report.md"] = ReviewDigest(report)
	for _, name := range []string{"task-context.md", "review-context.md"} {
		data, found, err := tx.ReadGroupDocument(reviewControlGroup, "runs/"+run.RunID+"/inputs/"+name)
		if err != nil {
			return ReviewRun{}, err
		}
		if found {
			if err := tx.PutGroupDocument(reviewControlGroup, "runs/"+run.RunID+"/originals/"+name, data); err != nil {
				return ReviewRun{}, err
			}
			run.Hashes[name] = ReviewDigest(data)
		}
	}
	for _, name := range []string{"output.raw", "stdout.log", "error.log"} {
		if _, ok := extras[name]; ok {
			continue
		}
		data := []byte("ok\n")
		if err := tx.PutGroupDocument(reviewControlGroup, "runs/"+run.RunID+"/originals/"+name, data); err != nil {
			return ReviewRun{}, err
		}
		run.Hashes[name] = ReviewDigest(data)
	}
	for _, name := range sortedMapKeys(extras) {
		data := extras[name]
		if err := tx.PutGroupDocument(reviewControlGroup, "runs/"+run.RunID+"/originals/"+name, data); err != nil {
			return ReviewRun{}, err
		}
		run.Hashes[name] = ReviewDigest(data)
	}
	run.Phase = "finalized"
	if run.ExecutionStatus == "ok" {
		run.LaunchStatus = "started"
	}
	if run.FinishedAt == "" {
		run.FinishedAt = tx.now.UTC().Format(time.RFC3339Nano)
	}
	sidecar := run
	sidecar.Published = nil
	if err := tx.PutGroupDocument(reviewControlGroup, "runs/"+run.RunID+"/sidecar.json", []byte(reviewJSON(sidecar))); err != nil {
		return ReviewRun{}, err
	}
	if err := tx.putGroupJSON(reviewControlGroup, reviewRunName(run.RunID), run); err != nil {
		return ReviewRun{}, err
	}
	return run, nil
}

func (tx *Tx) PublishReviewRun(runID string) (ReviewRun, error) {
	run, err := tx.PublishReviewRunFull(runID)
	if err != nil {
		return run, err
	}
	if run.ExecutionStatus == "ok" {
		if _, hasLedger, lerr := tx.ReadGroupDocument(reviewControlGroup, ledgerName(run.RunID)); lerr == nil && !hasLedger {
			if raw, ok, rerr := tx.ReadGroupDocument(reviewControlGroup, "runs/"+run.RunID+"/originals/report.md"); rerr == nil && ok {
				if parsed, perr := ParseReviewFindings(raw); perr == nil && len(parsed.all()) == 0 {
					_ = tx.AssignReviewFindings(ReviewAssignment{
						RunID:   run.RunID,
						BatchID: run.BatchID,
						Author:  "coord",
						Basis:   "clean report",
						Items:   map[string][]string{},
					})
				}
			}
		}
	}
	return run, nil
}

func (tx *Tx) CloseReviewBatch(req ReviewCloseRequest, gitEvidence ReviewGitEvidence) (ReviewClosure, error) {
	return tx.CloseReviewBatchFull(req, gitEvidence)
}

func (tx *Tx) ClaimCoordinator(req CoordinatorClaim) (CoordinatorCheckpoint, error) {
	return tx.ClaimCoordinatorFull(req)
}

func (tx *Tx) ReconcileCoordinator(_ context.Context, req CoordinatorReconcile, verify func(context.Context, CoordinatorGitFacts) error) (CoordinatorCheckpoint, error) {
	cp, err := tx.ReconcileCoordinatorFull(req, verify)
	var blocked *CoordinatorBlockedError
	if errors.As(err, &blocked) {
		return cp, nil
	}
	return cp, err
}

func (tx *Tx) RecoverCoordinator(req CoordinatorRecover, observed uint64) (CoordinatorCheckpoint, error) {
	return tx.RecoverCoordinatorFull(req, observed)
}

func (tx *Tx) RemoveCoordinatorMember(req CoordinatorRemoveMember) (CoordinatorCheckpoint, error) {
	return tx.RemoveCoordinatorMemberFull(req)
}

func (tx *Tx) BeginTaskStart(taskID string, input TaskStartInput) (Snapshot, ExecutionRecord, error) {
	s, err := tx.Snapshot(taskID)
	if err != nil {
		return Snapshot{}, ExecutionRecord{}, err
	}
	_, rec, err := tx.BeginTaskStartEntry(s.Entry, input)
	if err != nil {
		return Snapshot{}, ExecutionRecord{}, err
	}
	next, err := tx.Snapshot(s.Entry.TaskID)
	return next, rec, err
}

func (tx *Tx) ConfirmTaskStart(taskID, recordID, window string, process *ExecutionProcess) (ExecutionRecord, error) {
	s, err := tx.Snapshot(taskID)
	if err != nil {
		return ExecutionRecord{}, err
	}
	if s.Entry.Version != nil {
		s.Entry.Version.fence = ExecutionFence{RecordID: recordID, Cycle: planCycle(s)}
	}
	if err := tx.ConfirmTaskStartEntry(s.Entry); err != nil {
		return ExecutionRecord{}, err
	}
	if window != "" {
		s2, err := tx.Snapshot(taskID)
		if err != nil {
			return ExecutionRecord{}, err
		}
		if s2.Entry.Version != nil {
			s2.Entry.Version.fence = ExecutionFence{RecordID: recordID, Cycle: planCycle(s2)}
		}
		_, _ = tx.RecordExecutionWindowEntry(s2.Entry, window, "")
	}
	rec, _, err := tx.CurrentExecutionFull(s.Entry.TaskID)
	return rec, err
}

func (tx *Tx) BeginTakeover(taskID string, in TakeoverInput, fence ExecutionFence) (Snapshot, ExecutionRecord, ExecutionFence, error) {
	s, err := tx.Snapshot(taskID)
	if err != nil {
		return Snapshot{}, ExecutionRecord{}, ExecutionFence{}, err
	}
	if s.Entry.Version != nil {
		s.Entry.Version.fence = fence
	}
	_, rec, err := tx.BeginTakeoverEntry(s.Entry, in)
	if err != nil {
		return Snapshot{}, ExecutionRecord{}, ExecutionFence{}, err
	}
	next, err := tx.Snapshot(s.Entry.TaskID)
	var nextFence ExecutionFence
	if s.Entry.Version != nil {
		nextFence = s.Entry.Version.fence
	}
	return next, rec, nextFence, err
}

func (tx *Tx) RecordExecutionBranch(taskID, branch string) (Snapshot, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return Snapshot{}, err
	}
	s, err := tx.Snapshot(id)
	if err != nil {
		return Snapshot{}, err
	}
	if err := requireNotArchived(s); err != nil {
		return Snapshot{}, err
	}
	text, err := setMetadata(s.Text, FieldTaskBranch, branch)
	if err != nil {
		return Snapshot{}, err
	}
	if err := tx.PutDocument(id, "spec.md", []byte(text)); err != nil {
		return Snapshot{}, err
	}
	return tx.Snapshot(id)
}

func (tx *Tx) RecordExecutionWindow(taskID, window, resolved string) (ExecutionResult, error) {
	s, err := tx.Snapshot(taskID)
	if err != nil {
		return ExecutionResult{}, err
	}
	return tx.RecordExecutionWindowEntry(s.Entry, window, resolved)
}

func (tx *Tx) RecordExecutionSession(taskID, before, after string) (ExecutionResult, error) {
	s, err := tx.Snapshot(taskID)
	if err != nil {
		return ExecutionResult{}, err
	}
	return tx.RecordExecutionSessionEntry(s.Entry, before, after)
}

func (tx *Tx) UnresolveExecution(taskID, window, reason string) (ExecutionResult, error) {
	s, err := tx.Snapshot(taskID)
	if err != nil {
		return ExecutionResult{}, err
	}
	return tx.UnresolveExecutionEntry(s.Entry, window, reason)
}

func (tx *Tx) AdoptExecution(observed Snapshot, decision string, fence ExecutionFence) (Snapshot, ExecutionRecord, error) {
	if observed.Entry.Version != nil {
		observed.Entry.Version.fence = fence
	}
	if _, err := tx.AdoptExecutionEntry(observed, decision); err != nil {
		return Snapshot{}, ExecutionRecord{}, err
	}
	next, err := tx.Snapshot(observed.Entry.TaskID)
	if err != nil {
		return Snapshot{}, ExecutionRecord{}, err
	}
	rec, _, err := tx.CurrentExecutionFull(observed.Entry.TaskID)
	return next, rec, err
}

func (r *ReadTx) ReadExecutionStanding(taskID string) (ExecutionStanding, error) {
	s, err := r.Snapshot(taskID)
	if err != nil {
		return ExecutionStanding{}, err
	}
	return r.ReadExecutionStandingEntry(s.Entry)
}

func (tx *Tx) appendExecutionTransitionTx(t ExecutionTransition) error {
	paths, err := tx.ListGroupDocuments(taskStartGroup, t.TaskID+"/transitions/")
	if err != nil {
		return err
	}
	t.Schema, t.Seq = transitionSchema, uint64(len(paths)+1)
	return tx.putGroupJSON(taskStartGroup, fmt.Sprintf("%s/transitions/%012d.json", t.TaskID, t.Seq), t)
}

func (tx *Tx) putDispatchTx(d Dispatch) error {
	data, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	return tx.PutDocumentNoBump(d.Input.TaskID, dispatchPath(d.Input.ID, "state"), append(data, '\n'))
}

func bindDispatchMetadata(text string, auth ExecutionAuthorization) (string, error) {
	updated, err := setMetadata(text, "DISPATCH_ID", auth.DispatchID)
	if err != nil {
		return "", err
	}
	return setMetadata(updated, "EXECUTION_EPOCH", strconv.FormatUint(auth.Epoch, 10))
}

func (tx *Tx) PrepareDispatch(in DispatchInput) (Dispatch, error) { return tx.PrepareDispatchFull(in) }
func (r *ReadTx) ReadDispatch(task, id string) (Dispatch, error)  { return r.ReadDispatchFull(task, id) }
func (tx *Tx) BeginDispatchAttempt(task, id string, expected uint64, cardRev ...uint64) (Dispatch, error) {
	return tx.BeginDispatchAttemptFull(task, id, expected, cardRev...)
}
func (tx *Tx) SettleDispatch(task, id string, expected uint64) (Dispatch, error) {
	if err := tx.SettleDispatchFull(task, id, expected); err != nil {
		return Dispatch{}, err
	}
	return tx.ReadDispatchFull(task, id)
}
func (tx *Tx) AuthorizeDispatchWrapUp(task, id string, expected uint64, author, reason string, exit WrapUpExitEvidence) (Dispatch, error) {
	return tx.AuthorizeDispatchWrapUpFull(task, id, expected, author, reason, exit)
}
func (tx *Tx) ReauthorizeDispatch(task, id string, expected uint64, stopped ...WrapUpExitEvidence) (Dispatch, error) {
	return tx.ReauthorizeDispatchFull(task, id, expected, stopped)
}
func (r *ReadTx) AggregateReviewBatch(batchID string) (ReviewBatchView, error) {
	return r.ReadReviewBatchView(batchID)
}
func (tx *Tx) SubmitReviewDisposition(d ReviewDisposition, expected uint64) error {
	return tx.SubmitReviewDispositionFull(d, expected)
}
func (tx *Tx) InterpretReview(m ReviewInterpretation) error { return tx.InterpretReviewFull(m) }
func (tx *Tx) AdvanceReviewBatch(x ReviewBatchAdvance) (ReviewBatch, error) {
	if err := tx.AdvanceReviewBatchFull(x); err != nil {
		return ReviewBatch{}, err
	}
	return tx.ReadReviewBatch(x.BatchID)
}
func (tx *Tx) UpdateReviewRun(run ReviewRun) error {
	_, err := tx.UpdateReviewRunFull(run)
	return err
}
func (tx *Tx) StoreReviewArtifact(runID, name string, data []byte) error {
	return tx.StoreReviewArtifactFull(runID, name, data)
}

func (tx *Tx) EndDispatch(taskID, dispatchID string, expected uint64, state DispatchState, reason string, decisions ...string) (Dispatch, error) {
	if err := tx.EndDispatchFull(taskID, dispatchID, expected, state, reason, decisions...); err != nil {
		return Dispatch{}, err
	}
	return tx.ReadDispatchFull(taskID, dispatchID)
}

func (r *ReadTx) ListDispatches(taskID string) ([]Dispatch, error) {
	var out []Dispatch
	err := r.runBoardReadTx(func(tx *Transaction) error {
		s, err := tx.Snapshot(taskID)
		if err != nil {
			return err
		}
		var e error
		out, e = dispatchRounds(tx, s)
		return e
	})
	return out, err
}

func (r *ReadTx) ValidateTaskReview(taskID string, completion bool) (ReviewProgress, error) {
	var p ReviewProgress
	err := r.runBoardReadTx(func(tx *Transaction) error { var e error; p, e = validateTaskReview(tx, taskID, completion); return e })
	return p, err
}

func (tx *Tx) ApplyV1Snapshot(snap V1DirectorySnapshot, skipConflicts bool) (V1ImportResult, error) {
	var res V1ImportResult
	skipped := map[string]bool{}
	for _, id := range sortedMapKeys(snap.Cards) {
		card := snap.Cards[id]
		exists, err := tx.TaskExists(id)
		if err != nil {
			return res, err
		}
		if exists {
			existingRow, _, err := tx.GetTaskRow(id)
			if err != nil {
				return res, err
			}
			existingSpec, _, err := tx.ReadDocument(id, "spec.md")
			if err != nil {
				return res, err
			}
			if existingRow.Summary.State == card.State && string(existingSpec) == card.Spec {
				res.ExistingTasks = append(res.ExistingTasks, id)
				continue
			}
			if !skipConflicts {
				return res, fmt.Errorf("import conflict for task %q", id)
			}
			skipped[id] = true
			res.SkippedConflicts = append(res.SkippedConflicts, id)
			continue
		}
		rev := max(card.Revision, uint64(1))
		if err := tx.PutTaskRaw(id, card.State, rev, card.OperationID, card.ContractFrozen, card.Spec, "null"); err != nil {
			return res, err
		}
		for _, docPath := range sortedMapKeys(card.Documents) {
			if docPath == "spec.md" {
				continue
			}
			if err := tx.PutDocumentNoBump(id, docPath, card.Documents[docPath]); err != nil {
				return res, err
			}
			res.ImportedFiles++
			if strings.HasPrefix(docPath, "dispatches/") && strings.HasSuffix(docPath, "/intent.json") {
				statePath := strings.TrimSuffix(docPath, "/intent.json") + "/state.json"
				if _, hasState := card.Documents[statePath]; !hasState {
					var d Dispatch
					if json.Unmarshal(card.Documents[docPath], &d) == nil && d.Input.TaskID == id && validDispatchID(d.Input.ID) {
						if err := tx.PutDocumentNoBump(id, statePath, card.Documents[docPath]); err != nil {
							return res, err
						}
					}
				}
			}
		}
		res.AddedTasks++
		res.ImportedFiles++
	}
	for _, rel := range sortedMapKeys(snap.SharedFiles) {
		key := classifyLegacyBoardRecord(rel)
		if key.Kind == "version" || key.Kind == "operation" || key.Kind == "runtime" {
			continue
		}
		if len(skipped) > 0 && slices.ContainsFunc(snap.RecordOwners[key], func(id string) bool { return skipped[id] }) {
			continue
		}
		if err := tx.applyLegacyControlRecordForTest(rel, key, snap.SharedFiles[rel]); err != nil {
			return res, err
		}
		res.ImportedFiles++
	}
	return res, nil
}

func (tx *Tx) applyLegacyControlRecordForTest(rel string, key ImportRecordKey, data []byte) error {
	fmtTime := func(ts time.Time) string {
		if ts.IsZero() {
			return ""
		}
		return ts.UTC().Format(time.RFC3339Nano)
	}
	switch key.Kind {
	case "service-claim":
		var rec struct {
			TaskID       string    `json:"task_id"`
			ClientID     string    `json:"client_id"`
			ExecutionID  string    `json:"execution_id"`
			Owner        string    `json:"owner"`
			Generation   uint64    `json:"generation"`
			Status       string    `json:"status"`
			ExpiresAt    time.Time `json:"expires_at"`
			RenewedAt    time.Time `json:"renewed_at"`
			StartOrderID string    `json:"start_order_id"`
		}
		if err := json.Unmarshal(data, &rec); err != nil {
			return err
		}
		if rec.TaskID == "" {
			rec.TaskID = key.ID
		}
		return tx.PutClaim(StoredClaim{TaskID: rec.TaskID, ClientID: rec.ClientID, ExecutionID: rec.ExecutionID, Owner: rec.Owner, Generation: rec.Generation, Status: rec.Status, ExpiresAt: fmtTime(rec.ExpiresAt), RenewedAt: fmtTime(rec.RenewedAt), StartOrderID: rec.StartOrderID, Payload: data, UpdatedAt: tx.nowText()})
	case "service-group-claim":
		var rec struct {
			GroupID     string    `json:"group_id"`
			TaskID      string    `json:"task_id"`
			ClientID    string    `json:"client_id"`
			ExecutionID string    `json:"execution_id"`
			Owner       string    `json:"owner"`
			Generation  uint64    `json:"generation"`
			Status      string    `json:"status"`
			ExpiresAt   time.Time `json:"expires_at"`
			RenewedAt   time.Time `json:"renewed_at"`
		}
		if err := json.Unmarshal(data, &rec); err != nil {
			return err
		}
		gid := rec.GroupID
		if gid == "" {
			gid = rec.TaskID
		}
		if gid == "" {
			gid = key.ID
		}
		return tx.PutGroupClaim(StoredGroupClaim{GroupID: gid, ClientID: rec.ClientID, ExecutionID: rec.ExecutionID, Owner: rec.Owner, Generation: rec.Generation, Status: rec.Status, ExpiresAt: fmtTime(rec.ExpiresAt), RenewedAt: fmtTime(rec.RenewedAt), Payload: data, UpdatedAt: tx.nowText()})
	case "service-start-order":
		var rec struct {
			ID             string    `json:"id"`
			OrderID        string    `json:"order_id"`
			TaskID         string    `json:"task_id"`
			TargetClientID string    `json:"target_client_id"`
			State          string    `json:"state"`
			Status         string    `json:"status"`
			ExpiresAt      time.Time `json:"expires_at"`
			UpdatedAt      time.Time `json:"updated_at"`
		}
		if err := json.Unmarshal(data, &rec); err != nil {
			return err
		}
		oid := rec.ID
		if oid == "" {
			oid = rec.OrderID
		}
		if oid == "" {
			oid = key.ID
		}
		st := rec.State
		if st == "" {
			st = rec.Status
		}
		return tx.PutStartOrder(StoredStartOrder{OrderID: oid, TaskID: rec.TaskID, TargetClientID: rec.TargetClientID, Status: st, ExpiresAt: fmtTime(rec.ExpiresAt), Payload: data, UpdatedAt: fmtTime(rec.UpdatedAt)})
	case "service-receipt":
		var rec struct {
			Key       string          `json:"key"`
			Operation string          `json:"operation"`
			Digest    string          `json:"digest"`
			Status    string          `json:"status"`
			HTTP      int             `json:"http"`
			Body      json.RawMessage `json:"body"`
			CreatedAt time.Time       `json:"created_at"`
		}
		if err := json.Unmarshal(data, &rec); err != nil {
			return err
		}
		return tx.PutReceipt(StoredReceipt{ReceiptKey: key.ID, IdempotencyKey: rec.Key, Operation: rec.Operation, Digest: rec.Digest, Status: rec.Status, IsLive: strings.HasPrefix(key.ID, "live/") || strings.HasPrefix(key.ID, "live-"), HTTPStatus: rec.HTTP, Body: rec.Body, Payload: data, CreatedAt: fmtTime(rec.CreatedAt)})
	case "service-outbox":
		var rec struct {
			OpID string `json:"op_id"`
		}
		if err := json.Unmarshal(data, &rec); err != nil {
			return err
		}
		if rec.OpID == "" {
			rec.OpID = key.ID
		}
		_, err := tx.EnqueueOutbox(rec.OpID, data)
		return err
	case "service-roster":
		parts := strings.Split(key.ID, "/")
		kind, file := parts[0], parts[len(parts)-1]
		var subj []string
		var idx int
		if file == "head.json" {
			subj, idx = parts[1:len(parts)-1], RosterHeadPartIndex
		} else if len(parts) >= 4 && parts[len(parts)-2] == "parts" {
			subj = parts[1 : len(parts)-2]
			idx, _ = strconv.Atoi(strings.TrimSuffix(file, ".json"))
		} else {
			subj = parts[1 : len(parts)-1]
			idx, _ = strconv.Atoi(strings.TrimPrefix(strings.TrimSuffix(file, ".json"), "part-"))
		}
		return tx.PutRosterPart(kind, strings.Join(subj, "/"), idx, data)
	case "residual":
		if key.ID == "activation.json" {
			_ = tx.SetMeta(metaKeyResidualActivation, strings.TrimSpace(string(data)))
		}
		return tx.PutGroupDocument(ResidualControlGroup, key.ID, data)
	}
	if rest, ok := strings.CutPrefix(rel, ".kander/groups/"); ok {
		groupID, docPath, ok := strings.Cut(rest, "/")
		if !ok {
			return errors.New("invalid v1 group record path: " + rel)
		}
		return tx.PutGroupDocument(groupID, docPath, data)
	}
	if rest, ok := strings.CutPrefix(rel, ".kander/issue-results/v1/"); ok {
		return tx.PutGroupDocument(V1IssueResultsGroup, rest, data)
	}
	return fmt.Errorf("unhandled legacy record %q", rel)
}
