package board

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	dispatchkernel "github.com/dualface/kander/v2/internal/statemachine/dispatch"
)

func (r *ReadTx) CurrentExecution(taskID string) (ExecutionRecord, bool, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return ExecutionRecord{}, false, err
	}
	var rec ExecutionRecord
	found, err := r.readGroupJSON(taskStartGroup, id+"/current.json", &rec)
	if err != nil || !found {
		return ExecutionRecord{}, found, err
	}
	if rec.Kind == "" {
		rec.Kind = ExecutionStart
	}
	if rec.Schema == 0 {
		rec.Schema = 1
	}
	return rec, true, nil
}

func (r *ReadTx) ReadExecutionStanding(taskID string, recordID string, expectedRevision uint64) (ExecutionStanding, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return ExecutionStanding{}, err
	}
	s, err := r.Snapshot(id)
	if err != nil {
		return ExecutionStanding{}, err
	}
	rec, found, err := r.CurrentExecution(id)
	if err != nil {
		return ExecutionStanding{}, err
	}
	superseded := found && recordID != "" && rec.ID != recordID
	evidence := s.Revision > expectedRevision
	return ExecutionStanding{
		Superseded: superseded,
		Evidence:   evidence,
	}, nil
}

func (tx *Tx) putExecutionRecordTx(rec ExecutionRecord) error {
	if err := tx.putGroupJSON(taskStartGroup, rec.TaskID+"/current.json", rec); err != nil {
		return err
	}
	file := "pending.json"
	switch rec.Status {
	case ExecutionRunning:
		file = "result.json"
	case ExecutionUnresolved:
		file = "unresolved.json"
	case ExecutionRolledBack:
		file = "result.json"
	case ExecutionHandedOff:
		file = "handed-off.json"
	}
	return tx.putGroupJSON(taskStartGroup, rec.TaskID+"/"+rec.ID+"/"+file, rec)
}

func (tx *Tx) appendExecutionTransitionTx(t ExecutionTransition) error {
	paths, err := tx.ListGroupDocuments(taskStartGroup, t.TaskID+"/transitions/")
	if err != nil {
		return err
	}
	t.Schema = transitionSchema
	t.Seq = uint64(len(paths) + 1)
	name := t.TaskID + "/transitions/" + padSeq(t.Seq) + ".json"
	return tx.putGroupJSON(taskStartGroup, name, t)
}

func padSeq(seq uint64) string {
	s := strconv.FormatUint(seq, 10)
	if len(s) < 6 {
		return strings.Repeat("0", 6-len(s)) + s
	}
	return s
}

func (tx *Tx) BeginTaskStart(taskID string, input TaskStartInput) (Snapshot, ExecutionRecord, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return Snapshot{}, ExecutionRecord{}, err
	}
	s, err := tx.Snapshot(id)
	if err != nil {
		return Snapshot{}, ExecutionRecord{}, err
	}
	if s.Entry.State != "todo" {
		return Snapshot{}, ExecutionRecord{}, kanbanError("board.move_not_allowed", s.Entry.State, "working")
	}
	owner := strings.TrimSpace(input.Owner)
	if owner == "" {
		return Snapshot{}, ExecutionRecord{}, kanbanError("board.transaction_invalid", FieldOwner)
	}
	prev, hadPrev, err := tx.CurrentExecution(id)
	if err != nil {
		return Snapshot{}, ExecutionRecord{}, err
	}
	moved, err := tx.MoveTask(id, "working", MoveOptions{
		Owner: owner,
		start: &input,
	})
	if err != nil {
		return Snapshot{}, ExecutionRecord{}, err
	}
	recID := tx.opID
	rec := ExecutionRecord{
		Schema:   executionSchema,
		ID:       recID,
		TaskID:   id,
		Cycle:    planCycle(moved),
		Kind:     ExecutionStart,
		Status:   ExecutionPending,
		Owner:    owner,
		Session:  MetadataFrom(moved.Text, FieldSession),
		Window:   MetadataFrom(moved.Text, FieldWindow),
		Revision: moved.Revision,
	}
	if hadPrev {
		rec.PreviousID = prev.ID
	}
	if err := tx.putExecutionRecordTx(rec); err != nil {
		return Snapshot{}, ExecutionRecord{}, err
	}
	if err := tx.appendExecutionTransitionTx(ExecutionTransition{
		TaskID:     id,
		Kind:       TransitionStart,
		FromRecord: prev.ID,
		ToRecord:   rec.ID,
		FromStatus: prev.Status,
		FromCycle:  prev.Cycle,
		ToCycle:    rec.Cycle,
		OldOwner:   prev.Owner,
		NewOwner:   rec.Owner,
		OldSession: prev.Session,
		NewSession: rec.Session,
	}); err != nil {
		return Snapshot{}, ExecutionRecord{}, err
	}
	return moved, rec, nil
}

func (tx *Tx) ConfirmTaskStart(taskID, recordID, window string, process *ExecutionProcess) (ExecutionRecord, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return ExecutionRecord{}, err
	}
	rec, found, err := tx.CurrentExecution(id)
	if err != nil {
		return ExecutionRecord{}, err
	}
	if !found || (recordID != "" && rec.ID != recordID) {
		return ExecutionRecord{}, coordinatorError("execution start record mismatch")
	}
	if rec.Status != ExecutionPending && rec.Status != ExecutionRunning {
		return ExecutionRecord{}, coordinatorError("execution record cannot be confirmed")
	}
	prevStatus := rec.Status
	rec.Status = ExecutionRunning
	if window != "" {
		rec.Window = window
	}
	if process != nil {
		rec.Process = process
	}
	if s, err := tx.Snapshot(id); err == nil {
		rec.FinishedRevision = s.Revision
	}
	if err := tx.putExecutionRecordTx(rec); err != nil {
		return ExecutionRecord{}, err
	}
	if process != nil {
		if err := tx.putGroupJSON(taskStartGroup, id+"/"+rec.ID+"/process.json", process); err != nil {
			return ExecutionRecord{}, err
		}
	}
	if err := tx.appendExecutionTransitionTx(ExecutionTransition{
		TaskID:     id,
		Kind:       TransitionConfirm,
		FromRecord: rec.ID,
		ToRecord:   rec.ID,
		FromStatus: prevStatus,
		FromCycle:  rec.Cycle,
		ToCycle:    rec.Cycle,
		OldOwner:   rec.Owner,
		NewOwner:   rec.Owner,
		OldSession: rec.Session,
		NewSession: rec.Session,
	}); err != nil {
		return ExecutionRecord{}, err
	}
	return rec, nil
}

func (tx *Tx) UnresolveExecution(taskID, recordID, reason string) (ExecutionRecord, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return ExecutionRecord{}, err
	}
	rec, found, err := tx.CurrentExecution(id)
	if err != nil {
		return ExecutionRecord{}, err
	}
	if !found || (recordID != "" && rec.ID != recordID) {
		return ExecutionRecord{}, coordinatorError("execution record mismatch")
	}
	prevStatus := rec.Status
	rec.Status = ExecutionUnresolved
	rec.Failure = reason
	if err := tx.putExecutionRecordTx(rec); err != nil {
		return ExecutionRecord{}, err
	}
	if err := tx.appendExecutionTransitionTx(ExecutionTransition{
		TaskID:     id,
		Kind:       TransitionUnresolve,
		FromRecord: rec.ID,
		ToRecord:   rec.ID,
		FromStatus: prevStatus,
		FromCycle:  rec.Cycle,
		ToCycle:    rec.Cycle,
		OldOwner:   rec.Owner,
		NewOwner:   rec.Owner,
		OldSession: rec.Session,
		NewSession: rec.Session,
	}); err != nil {
		return ExecutionRecord{}, err
	}
	return rec, nil
}

func (tx *Tx) AdoptExecution(taskID, owner, session, window, decision string) (Snapshot, ExecutionRecord, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return Snapshot{}, ExecutionRecord{}, err
	}
	s, err := tx.Snapshot(id)
	if err != nil {
		return Snapshot{}, ExecutionRecord{}, err
	}
	if err := requireNotArchived(s); err != nil {
		return Snapshot{}, ExecutionRecord{}, err
	}
	prev, _, err := tx.CurrentExecution(id)
	if err != nil {
		return Snapshot{}, ExecutionRecord{}, err
	}
	text := s.Text
	if owner != "" {
		if text, err = setMetadata(text, FieldOwner, owner); err != nil {
			return Snapshot{}, ExecutionRecord{}, err
		}
	}
	if session != "" {
		if text, err = setMetadata(text, FieldSession, session); err != nil {
			return Snapshot{}, ExecutionRecord{}, err
		}
	}
	if window != "" {
		if text, err = setMetadata(text, FieldWindow, window); err != nil {
			return Snapshot{}, ExecutionRecord{}, err
		}
	}
	if err := tx.PutDocument(id, "spec.md", []byte(text)); err != nil {
		return Snapshot{}, ExecutionRecord{}, err
	}
	nextSnap, err := tx.Snapshot(id)
	if err != nil {
		return Snapshot{}, ExecutionRecord{}, err
	}
	rec := ExecutionRecord{
		Schema:     executionSchema,
		ID:         tx.opID,
		TaskID:     id,
		PreviousID: prev.ID,
		Cycle:      planCycle(nextSnap),
		Kind:       ExecutionClaim,
		Status:     ExecutionRunning,
		Owner:      MetadataFrom(nextSnap.Text, FieldOwner),
		Session:    MetadataFrom(nextSnap.Text, FieldSession),
		Window:     MetadataFrom(nextSnap.Text, FieldWindow),
		Revision:   nextSnap.Revision,
	}
	if err := tx.putExecutionRecordTx(rec); err != nil {
		return Snapshot{}, ExecutionRecord{}, err
	}
	if err := tx.appendExecutionTransitionTx(ExecutionTransition{
		TaskID:     id,
		Kind:       TransitionAdopt,
		FromRecord: prev.ID,
		ToRecord:   rec.ID,
		FromStatus: prev.Status,
		FromCycle:  prev.Cycle,
		ToCycle:    rec.Cycle,
		OldOwner:   prev.Owner,
		NewOwner:   rec.Owner,
		OldSession: prev.Session,
		NewSession: rec.Session,
	}); err != nil {
		return Snapshot{}, ExecutionRecord{}, err
	}
	return nextSnap, rec, nil
}

func (tx *Tx) BeginTakeover(taskID string, input TakeoverInput) (Snapshot, ExecutionRecord, error) {
	return tx.AdoptExecution(taskID, input.Owner, input.Session, input.Window, input.Decision)
}

func (tx *Tx) RecordExecutionSession(taskID, recordID, session string) (ExecutionRecord, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return ExecutionRecord{}, err
	}
	s, err := tx.Snapshot(id)
	if err != nil {
		return ExecutionRecord{}, err
	}
	if err := requireNotArchived(s); err != nil {
		return ExecutionRecord{}, err
	}
	text, err := setMetadata(s.Text, FieldSession, session)
	if err != nil {
		return ExecutionRecord{}, err
	}
	if err := tx.PutDocument(id, "spec.md", []byte(text)); err != nil {
		return ExecutionRecord{}, err
	}
	rec, found, err := tx.CurrentExecution(id)
	if err != nil {
		return ExecutionRecord{}, err
	}
	if !found {
		return ExecutionRecord{}, nil
	}
	if recordID != "" && rec.ID != recordID {
		return ExecutionRecord{}, coordinatorError("execution record mismatch")
	}
	oldSession := rec.Session
	rec.Session = session
	if err := tx.putExecutionRecordTx(rec); err != nil {
		return ExecutionRecord{}, err
	}
	if err := tx.appendExecutionTransitionTx(ExecutionTransition{
		TaskID:     id,
		Kind:       TransitionSessionRepair,
		FromRecord: rec.ID,
		ToRecord:   rec.ID,
		FromStatus: rec.Status,
		FromCycle:  rec.Cycle,
		ToCycle:    rec.Cycle,
		OldOwner:   rec.Owner,
		NewOwner:   rec.Owner,
		OldSession: oldSession,
		NewSession: session,
	}); err != nil {
		return ExecutionRecord{}, err
	}
	return rec, nil
}

func (tx *Tx) RecordExecutionWindow(taskID, recordID, window string) (ExecutionRecord, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return ExecutionRecord{}, err
	}
	s, err := tx.Snapshot(id)
	if err != nil {
		return ExecutionRecord{}, err
	}
	if err := requireNotArchived(s); err != nil {
		return ExecutionRecord{}, err
	}
	text, err := setMetadata(s.Text, FieldWindow, window)
	if err != nil {
		return ExecutionRecord{}, err
	}
	if err := tx.PutDocument(id, "spec.md", []byte(text)); err != nil {
		return ExecutionRecord{}, err
	}
	rec, found, err := tx.CurrentExecution(id)
	if err != nil {
		return ExecutionRecord{}, err
	}
	if !found {
		return ExecutionRecord{}, nil
	}
	if recordID != "" && rec.ID != recordID {
		return ExecutionRecord{}, coordinatorError("execution record mismatch")
	}
	rec.Window = window
	if err := tx.putExecutionRecordTx(rec); err != nil {
		return ExecutionRecord{}, err
	}
	if err := tx.appendExecutionTransitionTx(ExecutionTransition{
		TaskID:     id,
		Kind:       TransitionWindowUpdate,
		FromRecord: rec.ID,
		ToRecord:   rec.ID,
		FromStatus: rec.Status,
		FromCycle:  rec.Cycle,
		ToCycle:    rec.Cycle,
		OldOwner:   rec.Owner,
		NewOwner:   rec.Owner,
		OldSession: rec.Session,
		NewSession: rec.Session,
	}); err != nil {
		return ExecutionRecord{}, err
	}
	return rec, nil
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

func (tx *Tx) stageExecutionRollbackTx(s Snapshot, originalText, targetState, reason string, fence ExecutionFence) error {
	rec, found, err := tx.CurrentExecution(s.Entry.TaskID)
	if err != nil || !found {
		return err
	}
	if fence.RecordID != "" && rec.ID != fence.RecordID {
		return coordinatorError("execution rollback fence mismatch")
	}
	prevStatus := rec.Status
	rec.Status = ExecutionRolledBack
	rec.Failure = reason
	rec.FinishedRevision = s.Revision + 1
	if err := tx.putExecutionRecordTx(rec); err != nil {
		return err
	}
	return tx.appendExecutionTransitionTx(ExecutionTransition{
		TaskID:     s.Entry.TaskID,
		Kind:       TransitionRollback,
		FromRecord: rec.ID,
		ToRecord:   rec.ID,
		FromStatus: prevStatus,
		FromCycle:  rec.Cycle,
		ToCycle:    rec.Cycle,
		OldOwner:   rec.Owner,
		NewOwner:   MetadataFrom(originalText, FieldOwner),
		OldSession: rec.Session,
		NewSession: MetadataFrom(originalText, FieldSession),
	})
}

func (r *ReadTx) ReadDispatch(taskID, dispatchID string) (Dispatch, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return Dispatch{}, err
	}
	if !validDispatchID(dispatchID) {
		return Dispatch{}, dispatchError(dispatchID)
	}
	var d Dispatch
	found, err := r.readGroupJSON(dispatchRegistry, dispatchID+".json", &d)
	if err != nil {
		return Dispatch{}, err
	}
	if !found {
		return Dispatch{}, dispatchError(dispatchID)
	}
	if d.Input.TaskID != id {
		return Dispatch{}, dispatchError(dispatchID)
	}
	return d, nil
}

func (r *ReadTx) ListDispatches(taskID string) ([]Dispatch, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return nil, err
	}
	paths, err := r.ListGroupDocuments(dispatchRegistry, "")
	if err != nil {
		return nil, err
	}
	var out []Dispatch
	for _, p := range paths {
		if !strings.HasSuffix(p, ".json") || strings.Contains(p, "/") {
			continue
		}
		var d Dispatch
		found, err := r.readGroupJSON(dispatchRegistry, p, &d)
		if err != nil || !found {
			continue
		}
		if d.Input.TaskID == id {
			out = append(out, d)
		}
	}
	slices.SortFunc(out, func(a, b Dispatch) int {
		return strings.Compare(a.Input.ID, b.Input.ID)
	})
	return out, nil
}

func (tx *Tx) putDispatchTx(d Dispatch) error {
	if err := tx.putGroupJSON(dispatchRegistry, d.Input.ID+".json", d); err != nil {
		return err
	}
	data, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	return tx.PutDocumentNoBump(d.Input.TaskID, dispatchPath(d.Input.ID, "state"), append(data, '\n'))
}

func (tx *Tx) PrepareDispatch(input DispatchInput) (Dispatch, error) {
	id, err := NormalizeTaskID(input.TaskID)
	if err != nil {
		return Dispatch{}, err
	}
	input.TaskID = id
	if !validDispatchID(input.ID) {
		return Dispatch{}, dispatchError(input.ID)
	}
	if _, ok := kernelDispatchKinds[input.Kind]; !ok {
		return Dispatch{}, dispatchError(input.Kind)
	}
	if strings.TrimSpace(input.Message) == "" {
		return Dispatch{}, dispatchError("message")
	}
	s, err := tx.Snapshot(id)
	if err != nil {
		return Dispatch{}, err
	}
	if err := requireNotArchived(s); err != nil {
		return Dispatch{}, err
	}
	if _, exists, err := tx.ReadGroupDocument(dispatchRegistry, input.ID+".json"); err != nil {
		return Dispatch{}, err
	} else if exists {
		return Dispatch{}, dispatchError(input.ID)
	}
	now := tx.now
	if input.CreatedAt.IsZero() {
		input.CreatedAt = now
	}
	if input.ConfirmBy.IsZero() {
		input.ConfirmBy = input.CreatedAt.Add(10 * time.Minute)
	}
	v := projectDispatch(s, nil)
	if s.Entry.State != "review" {
		return Dispatch{}, dispatchError(id)
	}
	if v.state.Bound {
		prev, err := tx.ReadDispatch(id, v.binding.DispatchID)
		if err != nil {
			return Dispatch{}, err
		}
		if DispatchInProgress(prev.State) {
			return Dispatch{}, dispatchError(prev.Input.ID)
		}
	}
	nextEpoch := v.epoch + 1
	d := Dispatch{
		Schema:        dispatchSchema,
		Input:         input,
		Cycle:         planCycle(s),
		PreviousID:    v.binding.DispatchID,
		MessageHash:   messageHash(input.Message),
		Authorization: ExecutionAuthorization{DispatchID: input.ID, Epoch: nextEpoch},
		Revision:      1,
		State:         DispatchPrepared,
	}
	updated, err := bindDispatchMetadata(s.Text, d.Authorization)
	if err != nil {
		return Dispatch{}, err
	}
	if err := tx.putDispatchTx(d); err != nil {
		return Dispatch{}, err
	}
	intentBytes, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return Dispatch{}, err
	}
	if err := tx.PutDocumentNoBump(id, dispatchPath(input.ID, "intent"), append(intentBytes, '\n')); err != nil {
		return Dispatch{}, err
	}
	if err := tx.PutDocument(id, "spec.md", []byte(updated)); err != nil {
		return Dispatch{}, err
	}
	return d, nil
}

func bindDispatchMetadata(text string, auth ExecutionAuthorization) (string, error) {
	updated, err := setMetadata(text, "DISPATCH_ID", auth.DispatchID)
	if err != nil {
		return "", err
	}
	return setMetadata(updated, "EXECUTION_EPOCH", strconv.FormatUint(auth.Epoch, 10))
}

func (tx *Tx) BeginDispatchAttempt(taskID, dispatchID string, expectedRevision uint64) (Dispatch, error) {
	d, err := tx.ReadDispatch(taskID, dispatchID)
	if err != nil {
		return Dispatch{}, err
	}
	if d.Revision != expectedRevision {
		return Dispatch{}, dispatchError(dispatchID)
	}
	if d.State != DispatchPrepared && d.State != DispatchUnknown {
		return Dispatch{}, dispatchError(dispatchID)
	}
	d.Attempts++
	d.Revision++
	d.State = DispatchUnknown
	if err := tx.putDispatchTx(d); err != nil {
		return Dispatch{}, err
	}
	return d, nil
}

func (tx *Tx) EndDispatch(taskID, dispatchID string, expectedRevision uint64, state DispatchState, reason, decision string) (Dispatch, error) {
	d, err := tx.ReadDispatch(taskID, dispatchID)
	if err != nil {
		return Dispatch{}, err
	}
	if d.Revision != expectedRevision {
		return Dispatch{}, dispatchError(dispatchID)
	}
	if state != DispatchFailed && state != DispatchCancelled {
		return Dispatch{}, dispatchError(string(state))
	}
	if !DispatchInProgress(d.State) {
		return Dispatch{}, dispatchError(dispatchID)
	}
	d.State = state
	d.Reason = reason
	d.Revision++
	if err := tx.putDispatchTx(d); err != nil {
		return Dispatch{}, err
	}
	return d, nil
}

func (tx *Tx) SettleDispatch(taskID, dispatchID string, expectedRevision uint64) (Dispatch, error) {
	d, err := tx.ReadDispatch(taskID, dispatchID)
	if err != nil {
		return Dispatch{}, err
	}
	if d.Revision != expectedRevision {
		return Dispatch{}, dispatchError(dispatchID)
	}
	if d.State != DispatchFailed && d.State != DispatchCancelled {
		return Dispatch{}, dispatchError(dispatchID)
	}
	s, err := tx.Snapshot(taskID)
	if err != nil {
		return Dispatch{}, err
	}
	d.Settlement = &DispatchSettlement{
		Authorization: d.Authorization,
		Cycle:         planCycle(s),
		CardRevision:  s.Revision,
		At:            tx.nowText(),
	}
	d.Revision++
	if err := tx.putDispatchTx(d); err != nil {
		return Dispatch{}, err
	}
	if authFrom(s.Text) == d.Authorization {
		cleared, err := clearDispatchBinding(s.Text)
		if err != nil {
			return Dispatch{}, err
		}
		if err := tx.PutDocument(taskID, "spec.md", []byte(cleared)); err != nil {
			return Dispatch{}, err
		}
	}
	return d, nil
}

func (tx *Tx) AuthorizeDispatchWrapUp(taskID, dispatchID string, auth WrapUpAuthority) (Dispatch, error) {
	d, err := tx.ReadDispatch(taskID, dispatchID)
	if err != nil {
		return Dispatch{}, err
	}
	if d.Input.Kind != "wrap-up" || !DispatchInProgress(d.State) {
		return Dispatch{}, dispatchError(dispatchID)
	}
	d.WrapUpAuthority = &auth
	d.Revision++
	if err := tx.putDispatchTx(d); err != nil {
		return Dispatch{}, err
	}
	return d, nil
}

func (tx *Tx) ReauthorizeDispatch(taskID, dispatchID string, expectedRevision uint64, input TakeoverInput) (Dispatch, error) {
	d, err := tx.ReadDispatch(taskID, dispatchID)
	if err != nil {
		return Dispatch{}, err
	}
	if d.Revision != expectedRevision {
		return Dispatch{}, dispatchError(dispatchID)
	}
	if !DispatchInProgress(d.State) {
		return Dispatch{}, dispatchError(dispatchID)
	}
	s, err := tx.Snapshot(taskID)
	if err != nil {
		return Dispatch{}, err
	}
	d.Authorization.Epoch++
	d.Accepted = nil
	d.Completed = nil
	d.State = DispatchPrepared
	d.Revision++
	updated, err := bindDispatchMetadata(s.Text, d.Authorization)
	if err != nil {
		return Dispatch{}, err
	}
	if err := tx.putDispatchTx(d); err != nil {
		return Dispatch{}, err
	}
	if err := tx.PutDocument(taskID, "spec.md", []byte(updated)); err != nil {
		return Dispatch{}, err
	}
	return d, nil
}

func (tx *Tx) requireExecutionTx(s Snapshot, auth ExecutionAuthorization, authorWrite bool) error {
	v := projectDispatch(s, nil)
	round, epoch := v.pair(auth)
	fence := v.state
	if fence.Bound {
		fence.Phase = dispatchkernel.PhaseAccepted
	}
	if !v.allows(fence, dispatchkernel.Exec{AuthRound: round, AuthEpoch: epoch, Rec: true, Before: true}) {
		return dispatchError(auth.DispatchID)
	}
	if !v.state.Bound {
		return nil
	}
	d, err := tx.ReadDispatchFull(s.Entry.TaskID, auth.DispatchID)
	if err != nil {
		return err
	}
	v = projectDispatch(s, &d)
	if _, ok := v.next(dispatchkernel.Exec{AuthRound: round, AuthEpoch: epoch, Rec: d.Authorization == auth, Before: dispatchBefore(d), Author: authorWrite}); !ok {
		return dispatchError(auth.DispatchID)
	}
	return nil
}

func (tx *Tx) validateWrapUpUpdateTx(s Snapshot, o UpdateOptions) error {
	v := projectDispatch(s, nil)
	if !v.state.Bound {
		return nil
	}
	d, err := tx.ReadDispatchFull(s.Entry.TaskID, v.binding.DispatchID)
	if err != nil {
		return err
	}
	if d.WrapUpAuthority == nil {
		return nil
	}
	if o.Document != "spec.md" && o.Document != "report.md" {
		return dispatchError(d.Input.ID)
	}
	return nil
}

func (tx *Tx) stageDispatchMoveTx(s Snapshot, target string, options MoveOptions) (replayed, settled bool, err error) {
	v := projectDispatch(s, nil)
	if !v.state.Bound {
		if options.Authorization != (ExecutionAuthorization{}) {
			return false, false, dispatchError(options.Authorization.DispatchID)
		}
		return false, false, nil
	}
	d, err := tx.ReadDispatchFull(s.Entry.TaskID, v.binding.DispatchID)
	if err != nil {
		return false, false, err
	}
	v = projectDispatch(s, &d)
	if options.Authorization == (ExecutionAuthorization{}) {
		if target == "archived" || target == "trash" {
			return false, true, nil
		}
		if d.State == DispatchCompleted || d.State == DispatchFailed || d.State == DispatchCancelled {
			return false, true, nil
		}
		return false, false, dispatchError(d.Input.ID)
	}
	if options.Authorization != d.Authorization {
		return false, false, dispatchError(options.Authorization.DispatchID)
	}
	switch {
	case target == "working" && (s.Entry.State == "review" || s.Entry.State == "working"):
		if d.State == DispatchAccepted && s.Entry.State == "working" {
			return true, false, nil
		}
		if d.State != DispatchPrepared && d.State != DispatchUnknown {
			return false, false, dispatchError(d.Input.ID)
		}
		d.State = DispatchAccepted
		d.Accepted = &DispatchReceipt{At: tx.now, CardRevision: s.Revision + 1, State: "working"}
		d.Revision++
		if raw, err := json.MarshalIndent(*d.Accepted, "", "  "); err != nil {
			return false, false, err
		} else if err := tx.PutDocumentNoBump(d.Input.TaskID, dispatchPath(d.Input.ID, "accepted-"+strconv.FormatUint(d.Authorization.Epoch, 10)), append(raw, '\n')); err != nil {
			return false, false, err
		}
		return false, false, tx.putDispatchTx(d)
	case (target == "review" || target == "done") && s.Entry.State == "working":
		if d.State == DispatchCompleted {
			return true, false, nil
		}
		if d.State != DispatchAccepted {
			return false, false, dispatchError(d.Input.ID)
		}
		d.State = DispatchCompleted
		d.Completed = &DispatchReceipt{
			At:             tx.now,
			CardRevision:   s.Revision + 1,
			State:          target,
			DeliveryCommit: options.DeliveryCommit,
			Disposition:    options.Disposition,
		}
		d.Revision++
		if raw, err := json.MarshalIndent(*d.Completed, "", "  "); err != nil {
			return false, false, err
		} else if err := tx.PutDocumentNoBump(d.Input.TaskID, dispatchPath(d.Input.ID, "completed-"+strconv.FormatUint(d.Authorization.Epoch, 10)), append(raw, '\n')); err != nil {
			return false, false, err
		}
		return false, true, tx.putDispatchTx(d)
	default:
		return false, false, dispatchError(d.Input.ID)
	}
}
