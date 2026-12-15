package board

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/executionledger"
	"github.com/dualface/kander/v2/internal/statemachine/residualledger"
	"github.com/dualface/kander/v2/internal/testassert"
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
	testStoreMu    sync.Mutex
	testStoreCache = map[string]*Store{}
)

func testStoreForRoot(root string) (*Store, error) {
	key := filepath.Clean(root)
	testStoreMu.Lock()
	defer testStoreMu.Unlock()
	if s, ok := testStoreCache[key]; ok {
		return s, nil
	}
	s, err := OpenStore(filepath.Join(key, ProjectStoreFilename))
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

func LoadBoard(root string) (Board, error) {
	var b Board
	err := testStoreRead(root, func(r *ReadTx) error { var e error; b, e = r.BoardView(); return e })
	return b, err
}

func Scan(root string) (Board, error)                           { return LoadBoard(root) }
func ScanContext(_ context.Context, root string) (Board, error) { return LoadBoard(root) }
func ScanTargets(root string, ids []string) (Board, error)      { return LoadBoard(root) }
func ScanDispatchesContext(_ context.Context, root string, ids []string) (Board, error) {
	var b Board
	err := testStoreRead(root, func(r *ReadTx) error { var e error; b, e = r.ScanDispatches(ids); return e })
	return b, err
}

func ReadSnapshot(root, id string) (Snapshot, error) {
	var s Snapshot
	err := testStoreRead(root, func(r *ReadTx) error { var e error; s, e = r.Snapshot(id); return e })
	return s, err
}

func ReadCardFile(entry Entry, name string) ([]byte, bool, error) {
	root := os.Getenv(EnvBoardDir)
	var data []byte
	var found bool
	err := testStoreRead(root, func(r *ReadTx) error {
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
	var data []byte
	err := testStoreRead(root, func(r *ReadTx) error {
		b, found, e := r.ReadDocument(id, name)
		if e != nil {
			return e
		}
		if !found {
			return os.ErrNotExist
		}
		data = b
		return nil
	})
	return data, err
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
	var res ExecutionResult
	err := testStoreWrite(root, func(tx *Tx) error {
		var e error
		res, e = tx.executionWrite(entry, func(btx *Transaction, s Snapshot, l *executionLedger) (string, error) {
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
		return e
	})
	return res, err
}

func ReadExecutionSnapshot(root, task string, auth ExecutionAuthorization) (Snapshot, error) {
	var s Snapshot
	err := testStoreRead(root, func(r *ReadTx) error {
		return r.runBoardReadTx(func(tx *Transaction) error {
			var e error
			s, e = tx.Snapshot(task)
			if e != nil {
				return e
			}
			return tx.requireExecution(s, auth, false)
		})
	})
	return s, err
}

func readExecutionView(_ context.Context, root, task string) (ExecutionView, error) {
	var v ExecutionView
	err := testStoreRead(root, func(r *ReadTx) error { var e error; v, e = r.readExecutionView(task); return e })
	return v, err
}

func readVersion(root, id string) (versionRecord, error) {
	var v versionRecord
	err := testStoreRead(root, func(r *ReadTx) error {
		row, found, e := r.GetTaskRow(id)
		if e != nil {
			return e
		}
		if !found {
			return os.ErrNotExist
		}
		v = versionRecord{Revision: row.Revision, OperationID: row.OperationID, ContractFrozen: row.ContractFrozen}
		return nil
	})
	return v, err
}

func memberConfirmed(s Snapshot, old CoordinatorMember) bool {
	return newMirrorKernel(old).confirmed(s, old)
}

func BoardPayloadContext(_ context.Context, root string) (BoardView, error) {
	var out BoardView
	err := testStoreRead(root, func(r *ReadTx) error {
		rows, _, e := r.ListTasks(TaskListQuery{}, nil)
		if e != nil {
			return e
		}
		tasks := make([]TaskSummary, 0, len(rows))
		for _, row := range rows {
			tasks = append(tasks, row.Summary)
		}
		out = BoardView{GeneratedAt: time.Now().UTC().Format(time.RFC3339), Root: root, Tasks: tasks}
		return nil
	})
	return out, err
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
	_, ok := stepResidualLedger(residualledger.PruneGroupEligible{
		ValidTaskGroup: taskGroupRe.MatchString(name),
		ReservedPrefix: strings.HasPrefix(name, residualReservedPrefix),
	})
	return ok
}

func readPruneReceipt(root, id string) (pruneReceipt, error) {
	var r pruneReceipt
	err := testStoreRead(root, func(rd *ReadTx) error {
		return rd.runBoardReadTx(func(tx *Transaction) error {
			var e error
			r, e = tx.readPruneReceiptTx(id)
			return e
		})
	})
	return r, err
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

func writeJSON(_, path string, value any, _ ...bool) error {
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o600)
}

func DefaultMissingSize(root string) ([]string, error) { return nil, nil }

func FixProposalScope(root string, fix *DispatchFixBinding) LockScope {
	var out LockScope
	if fix == nil {
		return out
	}
	_ = testStoreRead(root, func(r *ReadTx) error {
		b, found, err := r.LookupReviewBatch(fix.BatchID)
		if err == nil && found && b.BatchID == fix.BatchID {
			out.Tasks = b.TaskIDs
		}
		return nil
	})
	return out
}

func checkUnplannedReviewRuns(tx *Transaction, p ReviewPlan) error {
	return checkUnplannedReviewRunsGate(tx, p, false, false)
}

func checkImportReviewGate(root string, ids []string) []Problem {
	var out []Problem
	_ = testStoreRead(root, func(r *ReadTx) error { out = r.checkReviewGateSQLite(ids, true); return nil })
	return out
}

func reviewGateProblemsWithView(tx *Transaction, ids []string, importHistory bool) []Problem {
	var out []Problem
	for _, id := range ids {
		if _, err := validateTaskReviewMode(tx, id, false, importHistory); err != nil {
			out = append(out, Problem{Path: id, Message: err.Error()})
		}
	}
	return out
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

func (tx *Transaction) OperationResult() any { return nil }

func newResidualLedger(tx *Transaction) *sqliteResidualLedger {
	if tx.sqliteTx != nil {
		return newSQLiteResidualLedger(tx.sqliteTx)
	}
	return newSQLiteResidualReader(tx.sqliteRead)
}

func NewTask(root, kind, slug, title, language string, large bool) (string, error) {
	var s Snapshot
	err := testStoreWrite(root, func(tx *Tx) error {
		var e error
		s, e = tx.NewTask(NewTaskInput{Kind: kind, Slug: slug, Title: title, Language: language, Large: large})
		return e
	})
	return filepath.Join(root, filepath.FromSlash(s.Entry.Path)), err
}

func NewTaskWithTransaction(root string, input NewTaskInput, _ ...TransactionExtension) (string, error) {
	var s Snapshot
	err := testStoreWrite(root, func(tx *Tx) error { var e error; s, e = tx.NewTask(input); return e })
	return filepath.Join(root, filepath.FromSlash(s.Entry.Path)), err
}

func ImportTask(root string, req ImportRequest) (ImportResult, error) {
	var res ImportResult
	err := testStoreWrite(root, func(tx *Tx) error { var e error; res, e = tx.ImportTask(req); return e })
	return res, err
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
	var moved Entry
	err := testStoreWrite(root, func(tx *Tx) error { var e error; moved, e = tx.MoveEntry(entry, target, opts); return e })
	return moved, err
}

func Assign(root, id, assignee string, expected *uint64, _ ...TransactionExtension) error {
	return testStoreWrite(root, func(tx *Tx) error { _, err := tx.Assign(id, assignee, expected); return err })
}

func ConfirmRequest(root, id string, input ConfirmInput, _ ...TransactionExtension) error {
	return testStoreWrite(root, func(tx *Tx) error { _, err := tx.ConfirmRequest(id, input); return err })
}

func Decisions(root, id string) ([]DecisionRecord, error) {
	var out []DecisionRecord
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, e = r.Decisions(id); return e })
	return out, err
}

func CreateReviewPlan(root string, p ReviewPlan) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.CreateReviewPlanFull(p, nil) })
}

func CreateReviewPlanWithTransaction(root string, p ReviewPlan, attest BatchAttestations, _ ...TransactionExtension) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.CreateReviewPlanFull(p, attest) })
}

func CreateHistoricalReviewPlan(root string, p ReviewPlan) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.CreateHistoricalReviewPlan(p) })
}

func ExtendReviewPlan(root string, x ReviewPlanExtension) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.ExtendReviewPlanFull(x, nil) })
}

func ExtendReviewPlanWithTransaction(root string, x ReviewPlanExtension, attest BatchAttestations, _ ...TransactionExtension) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.ExtendReviewPlanFull(x, attest) })
}

func ResolveReviewBatch(root string, x ReviewPlanExtension, git ReviewResolutionGit) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.ResolveReviewBatch(x, git) })
}

func PrepareReviewRun(root string, input ReviewInput, requirements map[string]string, advance *ReviewAdvance, originals map[string][]byte, version string) (ReviewRun, bool, error) {
	var run ReviewRun
	var fresh bool
	err := testStoreWrite(root, func(tx *Tx) error {
		var e error
		run, fresh, e = tx.PrepareReviewRunFull(input, requirements, nil, advance, originals, version)
		return e
	})
	return run, fresh, err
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
	var out ReviewRun
	err := testStoreWrite(root, func(tx *Tx) error {
		var e error
		out, e = tx.FinalizeUploadedReview(run, report, nil)
		return e
	})
	return out, err
}

func FinalizeUploadedReview(root string, run ReviewRun, report []byte, files map[string][]byte) (ReviewRun, error) {
	var out ReviewRun
	err := testStoreWrite(root, func(tx *Tx) error { var e error; out, e = tx.FinalizeUploadedReview(run, report, files); return e })
	return out, err
}

func PublishReviewRun(root, runID string) (ReviewRun, map[string]error, error) {
	var out ReviewRun
	err := testStoreWrite(root, func(tx *Tx) error { var e error; out, e = tx.PublishReviewRunFull(runID); return e })
	return out, map[string]error{}, err
}

func PublishReviewRunAtomic(root, runID string, extensions ...TransactionExtension) (ReviewRun, error) {
	var out ReviewRun
	err := testStoreWrite(root, func(tx *Tx) error {
		return tx.runBoardTx(func(btx *Transaction) error {
			for _, ext := range extensions {
				if ext.Before != nil {
					if e := ext.Before(btx); e != nil {
						return e
					}
				}
			}
			var e error
			out, e = tx.PublishReviewRunFull(runID)
			if e != nil {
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
	})
	return out, err
}

func ReadReviewPlan(root, planID string) (ReviewPlan, error) {
	var out ReviewPlan
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, e = r.ReadReviewPlan(planID); return e })
	return out, err
}

func ReadReviewBatch(root, batchID string) (ReviewBatch, error) {
	var out ReviewBatch
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, e = r.ReadReviewBatch(batchID); return e })
	return out, err
}

func ReadReviewBatchView(root, batchID string) (ReviewBatchView, error) {
	var out ReviewBatchView
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, e = r.ReadReviewBatchView(batchID); return e })
	return out, err
}

func ReadReviewRun(root, runID string) (ReviewRun, error) {
	var out ReviewRun
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, e = r.ReadReviewRun(runID); return e })
	return out, err
}

func LookupReviewRun(root, runID string) (ReviewRun, bool, error) {
	var out ReviewRun
	var found bool
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, found, e = r.LookupReviewRun(runID); return e })
	return out, found, err
}

func ReadReviewInput(root, runID, name string) ([]byte, error) {
	var out []byte
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, e = r.ReadReviewInputFull(runID, name); return e })
	return out, err
}

func ReadReviewOriginal(root, runID, name string) ([]byte, error) {
	var out []byte
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, e = r.ReadReviewOriginalFull(runID, name); return e })
	return out, err
}

func ReviewRunCompacted(root, runID string) (bool, error) {
	var out bool
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, e = r.ReviewRunCompacted(runID); return e })
	return out, err
}

func AssignReviewFindings(root string, a ReviewAssignment) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.AssignReviewFindings(a) })
}

func SubmitReviewDisposition(root string, d ReviewDisposition, expected uint64) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.SubmitReviewDispositionFull(d, expected) })
}

func PublishReviewDisposition(root, batchID string) (ReviewBatchView, error) {
	var out ReviewBatchView
	err := testStoreWrite(root, func(tx *Tx) error { var e error; out, e = tx.PublishReviewDisposition(batchID); return e })
	return out, err
}

func MapLegacyReview(root string, m LegacyFindingMap) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.MapLegacyReview(m) })
}

func InterpretReview(root string, m ReviewInterpretation) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.InterpretReviewFull(m) })
}

func ReviewNeedsInterpretation(root, runID string) (bool, error) {
	var out bool
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, e = r.ReviewNeedsInterpretation(runID); return e })
	return out, err
}

func AdvanceReviewBatch(root string, x ReviewBatchAdvance) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.AdvanceReviewBatchFull(x) })
}

func CloseReviewBatch(root string, r ReviewCloseRequest, evidence ReviewGitEvidence) (ReviewClosure, error) {
	var out ReviewClosure
	err := testStoreWrite(root, func(tx *Tx) error { var e error; out, e = tx.CloseReviewBatchFull(r, evidence); return e })
	return out, err
}

func AbandonReviewRunWithTransaction(root string, req ReviewAbandonRequest, _ ...TransactionExtension) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.AbandonReviewRunFull(req) })
}

func ReviewTaskProgress(root, id string) (ReviewProgress, error) {
	var out ReviewProgress
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, e = r.ReviewTaskProgress(id); return e })
	return out, err
}

func IntegrationReviewProgress(root, id string) (ReviewProgress, error) {
	var out ReviewProgress
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, e = r.IntegrationReview(id); return e })
	return out, err
}

func ReviewRemainingMembers(root string, ids []string) ([]string, error) {
	var out []string
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, e = r.ReviewRemainingMembers(ids); return e })
	return out, err
}

func ReviewIncrementalContext(root, runID string) ([]byte, error) {
	var out []byte
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, e = r.ReviewIncrementalContext(runID); return e })
	return out, err
}

func ReviewPublicationComplete(root, runID string) error {
	return testStoreRead(root, func(r *ReadTx) error { return r.ReviewPublicationComplete(runID) })
}

func ReviewBatchResolutionEdges(root string, x ReviewPlanExtension) ([]ReviewGitEdge, error) {
	var out ReviewResolutionFacts
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, e = r.ReviewBatchResolutionFacts(x); return e })
	return out.Edges, err
}

func CheckReviewEvidence(root string, ids []string) ([]Problem, error) {
	var out []Problem
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, e = r.checkReviewEvidenceSQLite(ids); return e })
	return out, err
}

func CheckReviewGate(root string, ids []string) []Problem {
	var out []Problem
	_ = testStoreRead(root, func(r *ReadTx) error { out = r.checkReviewGateSQLite(ids, false); return nil })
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
	var out ImportCheck
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, e = r.CheckBoardForImportProblems(); return e })
	return out, err
}

func PrepareDispatch(root string, in DispatchInput) (Dispatch, error) {
	var out Dispatch
	err := testStoreWrite(root, func(tx *Tx) error { var e error; out, e = tx.PrepareDispatchFull(in); return e })
	return out, err
}

func ReadDispatch(root, task, id string) (Dispatch, error) {
	var out Dispatch
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, e = r.ReadDispatchFull(task, id); return e })
	return out, err
}

func BeginDispatchAttempt(root, task, id string, expected uint64, cardRev ...uint64) (Dispatch, error) {
	var out Dispatch
	err := testStoreWrite(root, func(tx *Tx) error {
		var e error
		out, e = tx.BeginDispatchAttemptFull(task, id, expected, cardRev...)
		return e
	})
	return out, err
}

func EndDispatch(root, task, id string, expected uint64, state DispatchState, reason string, decisions ...string) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.EndDispatchFull(task, id, expected, state, reason, decisions...) })
}

func SettleDispatch(root, task, id string, expected uint64) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.SettleDispatchFull(task, id, expected) })
}

func AuthorizeDispatchWrapUp(root, task, id string, expected uint64, author, reason string, exit WrapUpExitEvidence) (Dispatch, error) {
	var out Dispatch
	err := testStoreWrite(root, func(tx *Tx) error {
		var e error
		out, e = tx.AuthorizeDispatchWrapUpFull(task, id, expected, author, reason, exit)
		return e
	})
	return out, err
}

func ReauthorizeDispatch(root, task, id string, expected uint64, stopped ...WrapUpExitEvidence) (Dispatch, error) {
	var out Dispatch
	err := testStoreWrite(root, func(tx *Tx) error {
		var e error
		out, e = tx.ReauthorizeDispatchFull(task, id, expected, stopped)
		return e
	})
	return out, err
}

func ValidateDispatchEvidence(root, task, id string) error {
	return testStoreRead(root, func(r *ReadTx) error { return r.ValidateDispatchEvidence(task, id) })
}

func DispatchReviewRange(root, task string) (ReviewGitEdge, error) {
	var out ReviewGitEdge
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, e = r.DispatchReviewRange(task); return e })
	return out, err
}

func ClaimCoordinator(_ context.Context, root string, r CoordinatorClaim) (CoordinatorCheckpoint, error) {
	var out CoordinatorCheckpoint
	err := testStoreWrite(root, func(tx *Tx) error { var e error; out, e = tx.ClaimCoordinatorFull(r); return e })
	return out, err
}

func ReconcileCoordinator(ctx context.Context, root string, r CoordinatorReconcile, verify func(context.Context, CoordinatorGitFacts) error) (CoordinatorCheckpoint, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ids := make([]string, 0, len(r.Members))
	for id := range r.Members {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	if len(ids) == 0 {
		return CoordinatorCheckpoint{}, coordinatorError("members required")
	}
	var checked []checkedGitFact
	var collect, compare func(context.Context, CoordinatorGitFacts) error
	if verify != nil {
		collect = func(_ context.Context, f CoordinatorGitFacts) error {
			checked = append(checked, checkedGitFact{facts: f})
			return nil
		}
		compare = func(_ context.Context, f CoordinatorGitFacts) error {
			for _, v := range checked {
				if reflect.DeepEqual(v.facts, f) {
					return v.err
				}
			}
			return errGitFactsChanged
		}
	}
	if err := testStoreRead(root, func(rd *ReadTx) error {
		return rd.runBoardReadTxMutable(func(tx *Transaction) error {
			_, _, e := reconcileCheckpoint(ctx, tx, r, ids, &coordinatorPass{group: r.GroupID, verify: collect})
			return e
		})
	}); err != nil {
		return CoordinatorCheckpoint{}, err
	}
	for i := range checked {
		checked[i].err = verify(ctx, checked[i].facts)
		if err := ctx.Err(); err != nil {
			return CoordinatorCheckpoint{}, err
		}
	}
	var out CoordinatorCheckpoint
	err := testStoreWrite(root, func(tx *Tx) error {
		return tx.runBoardTx(func(btx *Transaction) error {
			pass := &coordinatorPass{group: r.GroupID, verify: compare}
			var changed bool
			var e error
			out, changed, e = reconcileCheckpoint(ctx, btx, r, ids, pass)
			if e != nil {
				return e
			}
			for _, ev := range pass.evidence {
				if e = putWrapUpEvidence(btx, r.GroupID, ev); e != nil {
					return e
				}
			}
			if !changed {
				return nil
			}
			return putCheckpoint(btx, &out)
		})
	})
	if err != nil {
		return out, err
	}
	if allBlocked(out) {
		return out, &CoordinatorBlockedError{Group: out.GroupID, Reason: out.Members[out.BlockedMembers()[0]].Blocked.Reason}
	}
	return out, nil
}

func RecoverCoordinator(_ context.Context, root string, r CoordinatorRecover, observed uint64) (CoordinatorCheckpoint, error) {
	var out CoordinatorCheckpoint
	err := testStoreWrite(root, func(tx *Tx) error { var e error; out, e = tx.RecoverCoordinatorFull(r, observed); return e })
	return out, err
}

func RemoveCoordinatorMember(_ context.Context, root string, r CoordinatorRemoveMember) (CoordinatorCheckpoint, error) {
	var out CoordinatorCheckpoint
	err := testStoreWrite(root, func(tx *Tx) error { var e error; out, e = tx.RemoveCoordinatorMemberFull(r); return e })
	return out, err
}

func ReadCoordinatorCheckpoint(root, group string) (CoordinatorCheckpoint, error) {
	var out CoordinatorCheckpoint
	err := testStoreRead(root, func(r *ReadTx) error {
		return r.runBoardReadTx(func(tx *Transaction) error {
			c, exists, e := readCheckpoint(tx, group)
			if e != nil {
				return e
			}
			if !exists {
				return os.ErrNotExist
			}
			out = c
			return nil
		})
	})
	return out, err
}

func BeginTaskStart(entry Entry, root string, in TaskStartInput) (Entry, error) {
	var out Entry
	err := testStoreWrite(root, func(tx *Tx) error { var e error; out, _, e = tx.BeginTaskStartEntry(entry, in); return e })
	return out, err
}

func ConfirmTaskStart(root string, entry Entry) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.ConfirmTaskStartEntry(entry) })
}

func ConfirmTaskStartSession(root string, entry Entry, before, after string) error {
	return testStoreWrite(root, func(tx *Tx) error { return tx.ConfirmTaskStartSessionEntry(entry, before, after) })
}

func BeginTakeover(root string, entry Entry, in TakeoverInput) (ExecutionResult, error) {
	var out ExecutionResult
	err := testStoreWrite(root, func(tx *Tx) error { var e error; out, _, e = tx.BeginTakeoverEntry(entry, in); return e })
	return out, err
}

func UnresolveExecution(root string, entry Entry, window, reason string) (ExecutionResult, error) {
	var out ExecutionResult
	err := testStoreWrite(root, func(tx *Tx) error { var e error; out, e = tx.UnresolveExecutionEntry(entry, window, reason); return e })
	return out, err
}

func AdoptExecution(root string, observed Snapshot, decision string) (ExecutionResult, error) {
	var out ExecutionResult
	err := testStoreWrite(root, func(tx *Tx) error { var e error; out, e = tx.AdoptExecutionEntry(observed, decision); return e })
	return out, err
}

func RecordExecutionWindow(root string, entry Entry, window, resolved string) (ExecutionResult, error) {
	var out ExecutionResult
	err := testStoreWrite(root, func(tx *Tx) error {
		var e error
		out, e = tx.RecordExecutionWindowEntry(entry, window, resolved)
		return e
	})
	return out, err
}

func RecordExecutionSession(_ context.Context, root string, entry Entry, before, after string) (ExecutionResult, error) {
	var out ExecutionResult
	err := testStoreWrite(root, func(tx *Tx) error {
		var e error
		out, e = tx.RecordExecutionSessionEntry(entry, before, after)
		return e
	})
	return out, err
}

func ReadExecutionStanding(root string, entry Entry) (ExecutionStanding, error) {
	var out ExecutionStanding
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, e = r.ReadExecutionStandingEntry(entry); return e })
	return out, err
}

func BindExecutionCursor(root string, entry Entry) (ExecutionRecord, error) {
	var out ExecutionRecord
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, e = r.BindExecutionCursor(entry); return e })
	return out, err
}

func CurrentExecution(root, task string) (ExecutionRecord, bool, error) {
	var rec ExecutionRecord
	var ok bool
	err := testStoreRead(root, func(r *ReadTx) error { var e error; rec, ok, e = r.CurrentExecutionFull(task); return e })
	return rec, ok, err
}

func ListResiduals(root string, filter ResidualFilter) ([]ResidualView, error) {
	var out []ResidualView
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, e = r.ListResiduals(filter); return e })
	return out, err
}

func ReadResidual(root, itemID string) (ResidualDetail, error) {
	var out ResidualDetail
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, e = r.ReadResidual(itemID); return e })
	return out, err
}

func GroupEvidenceSettled(_ context.Context, root, group string) (GroupEvidenceSettlement, error) {
	var out GroupEvidenceSettlement
	err := testStoreRead(root, func(r *ReadTx) error { var e error; out, e = r.GroupEvidenceSettlement(group); return e })
	return out, err
}

func CompactReviewRuns(root string, opts CompactionOptions) CompactionReport {
	s, err := testStoreForRoot(root)
	if err != nil {
		return CompactionReport{Err: err}
	}
	rep, _ := s.CompactReviewRuns(context.Background(), opts)
	return rep
}

func transactionCard(t *testing.T, root, slug string, large bool) Snapshot {
	t.Helper()
	path, err := NewTask(root, "chore", slug, "测试事务", "zh-CN", large)
	testassert.NoErr(t, err)
	return mustReadSnapshot(t, root, strings.TrimSuffix(filepath.Base(path), ".md"))
}

func transactionSnapshot(t *testing.T, root, id string) Snapshot {
	t.Helper()
	return mustReadSnapshot(t, root, id)
}

func readyText(s Snapshot) string {
	text := s.Text
	for _, h := range readySections {
		body, _ := SectionBody(text, h)
		value := "已确定的任务范围"
		if h == SectionAcceptanceCriteria {
			value = "- [ ] 验证任务行为"
		}
		text = strings.Replace(text, body, value, 1)
	}
	text = strings.Replace(text, "## DISCUSSION", "## DISCUSSION\n\nSELF_REVIEW: 通过\nCARD_REVIEW: 通过", 1)
	return text
}

func updateSnapshot(t *testing.T, root string, s Snapshot, text string) {
	t.Helper()
	testassert.NoErr(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision}))
}

func parseBoardTestPath(path string) (root, kind, scope, state, rel string, ok bool) {
	cleaned := filepath.ToSlash(filepath.Clean(path))
	if idx := strings.Index(cleaned, "/.kander/groups/"); idx >= 0 {
		root = filepath.FromSlash(cleaned[:idx])
		rest := cleaned[idx+len("/.kander/groups/"):]
		group, r, hasRel := strings.Cut(rest, "/")
		if hasRel && group != "" && r != "" {
			return root, "group", group, "", r, true
		}
	}
	for _, st := range States {
		needle := "/" + st + "/"
		if idx := strings.LastIndex(cleaned, needle); idx >= 0 {
			root = filepath.FromSlash(cleaned[:idx])
			rest := cleaned[idx+len(needle):]
			taskID, r, hasRel := strings.Cut(rest, "/")
			if hasRel && taskIDRe.MatchString(taskID) && r != "" {
				return root, "task", taskID, st, r, true
			}
		}
		prefix := st + "/"
		if strings.HasPrefix(cleaned, prefix) {
			root = os.Getenv(EnvBoardDir)
			if root != "" {
				rest := cleaned[len(prefix):]
				taskID, r, hasRel := strings.Cut(rest, "/")
				if hasRel && taskIDRe.MatchString(taskID) && r != "" {
					return root, "task", taskID, st, r, true
				}
			}
		}
	}
	return "", "", "", "", "", false
}

func boardReadJSON[T any](t testing.TB, path string) T {
	t.Helper()
	var out T
	testassert.NoErr(t, json.Unmarshal([]byte(boardReadPath(t, path)), &out), "decode %s", path)
	return out
}

func boardWriteJSON(t testing.TB, path string, value any) {
	t.Helper()
	b, err := json.MarshalIndent(value, "", "  ")
	testassert.NoErr(t, err)
	boardWritePath(t, path, string(b)+"\n")
}

func boardStatErr(path string) error {
	if _, _, _, _, _, ok := parseBoardTestPath(path); ok {
		_, err := boardReadPathBytes(path)
		return err
	}
	_, err := os.Stat(path)
	return err
}

func boardReadPathBytes(path string) ([]byte, error) {
	if root, kind, scope, state, rel, ok := parseBoardTestPath(path); ok {
		var data []byte
		var found bool
		err := testStoreRead(root, func(r *ReadTx) error {
			var e error
			if kind == "group" {
				data, found, e = r.ReadGroupDocument(scope, rel)
				return e
			}
			row, rowFound, e := r.GetTaskRow(scope)
			if e != nil || !rowFound || row.Summary.State != state {
				found = false
				return e
			}
			data, found, e = r.ReadDocument(scope, rel)
			return e
		})
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, os.ErrNotExist
		}
		return data, nil
	}
	return os.ReadFile(path)
}

func boardReadPath(t testing.TB, path string) string {
	t.Helper()
	b, err := boardReadPathBytes(path)
	testassert.NoErr(t, err, "read %s", path)
	return string(b)
}

func boardWritePathBytes(path string, data []byte) error {
	if root, kind, scope, state, rel, ok := parseBoardTestPath(path); ok {
		return testStoreWrite(root, func(tx *Tx) error {
			if kind == "group" {
				return tx.PutGroupDocument(scope, rel, data)
			}
			if rel == "spec.md" {
				exists, err := tx.TaskExists(scope)
				if err != nil {
					return err
				}
				if !exists {
					return tx.PutTaskRaw(scope, state, 1, "test-seed", state != "backlog", string(data), "null")
				}
			}
			return tx.PutDocumentNoBump(scope, rel, data)
		})
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

func boardWritePath(t testing.TB, path, content string) {
	t.Helper()
	testassert.NoErr(t, boardWritePathBytes(path, []byte(content)), "write %s", path)
}

func boardWriteFile(path string, data []byte, _ os.FileMode) error {
	return boardWritePathBytes(path, data)
}

func boardRemovePath(path string) error {
	if root, kind, scope, _, rel, ok := parseBoardTestPath(path); ok {
		return testStoreWrite(root, func(tx *Tx) error {
			if kind == "group" {
				_, err := tx.DeleteGroupDocument(scope, rel)
				return err
			}
			_, err := tx.DeleteDocument(scope, rel)
			return err
		})
	}
	return os.Remove(path)
}

func parseBoardTaskDirPath(path string) (root, state, taskID string, ok bool) {
	cleaned := filepath.ToSlash(filepath.Clean(path))
	for _, st := range States {
		needle := "/" + st + "/"
		if idx := strings.LastIndex(cleaned, needle); idx >= 0 {
			rest := cleaned[idx+len(needle):]
			if !strings.Contains(rest, "/") && taskIDRe.MatchString(rest) {
				return filepath.FromSlash(cleaned[:idx]), st, rest, true
			}
		}
	}
	return "", "", "", false
}

func boardRenamePath(oldPath, newPath string) error {
	if r1, _, id1, ok1 := parseBoardTaskDirPath(oldPath); ok1 {
		if r2, st2, id2, ok2 := parseBoardTaskDirPath(newPath); ok2 && r1 == r2 && id1 == id2 {
			return testStoreWrite(r1, func(tx *Tx) error {
				row, found, err := tx.GetTaskRow(id1)
				if err != nil {
					return err
				}
				if !found {
					return os.ErrNotExist
				}
				spec, _, err := tx.ReadDocument(id1, "spec.md")
				if err != nil {
					return err
				}
				return tx.PutTaskRaw(id1, st2, row.Revision, row.OperationID, row.ContractFrozen || st2 != "backlog", string(spec), row.ClaimJSON)
			})
		}
	}
	data, err := boardReadPathBytes(oldPath)
	if err != nil {
		return err
	}
	if err := boardWritePathBytes(newPath, data); err != nil {
		return err
	}
	return boardRemovePath(oldPath)
}

func boardPathExists(path string) bool {
	_, err := boardReadPathBytes(path)
	return err == nil
}

func boardPathOrPrefixExists(path string) bool {
	if root, kind, scope, _, rel, ok := parseBoardTestPath(path); ok {
		if boardPathExists(path) {
			return true
		}
		var has bool
		_ = testStoreRead(root, func(r *ReadTx) error {
			prefix := strings.TrimSuffix(rel, "/") + "/"
			var paths []string
			var err error
			if kind == "group" {
				paths, err = r.ListGroupDocuments(scope, prefix)
			} else {
				paths, err = r.ListDocumentsWithPrefix(scope, prefix)
			}
			if err == nil && len(paths) > 0 {
				has = true
			}
			return nil
		})
		return has
	}
	_, err := os.Lstat(path)
	return err == nil
}
