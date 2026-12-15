package board

import (
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/internal/statemachine/executionledger"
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
	recID, err := operationID()
	if err != nil {
		return Snapshot{}, ExecutionRecord{}, err
	}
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
		OldWindow:  prev.Window,
		NewWindow:  rec.Window,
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
	oldWindow := rec.Window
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
		OldWindow:  oldWindow,
		NewWindow:  rec.Window,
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
		OldWindow:  rec.Window,
		NewWindow:  rec.Window,
	}); err != nil {
		return ExecutionRecord{}, err
	}
	return rec, nil
}

func (tx *Tx) putRetiredExecutionRecordTx(rec ExecutionRecord) error {
	return tx.putGroupJSON(taskStartGroup, rec.TaskID+"/"+rec.ID+"/"+statusOriginal(rec.Status)+".json", rec)
}

func (tx *Tx) AdoptExecution(observed Snapshot, decision string, fence ExecutionFence) (Snapshot, ExecutionRecord, error) {
	if strings.TrimSpace(decision) == "" {
		return Snapshot{}, ExecutionRecord{}, kanbanError("board.adopt_decision_required", observed.Entry.TaskID)
	}
	id, err := NormalizeTaskID(observed.Entry.TaskID)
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
	l, err := tx.readExecutionLedgerTx(s)
	if err != nil {
		return Snapshot{}, ExecutionRecord{}, err
	}
	if l.current == nil {
		return Snapshot{}, ExecutionRecord{}, coordinatorError("start adoption binding")
	}
	cur := l.current
	owner, session, window := cardExecutionFacts(observed)
	adoptable := CheckAdoptable(s, *cur)
	o, ses, w := cardExecutionFacts(s)
	same := o == owner && ses == session && w == window
	var refusal error
	switch {
	case !cur.StartUnfinished():
		refusal = kanbanError("board.adopt_needs_unfinished_start", l.task, cur.Status)
	case adoptable != nil:
		refusal = adoptable
	case !same:
		refusal = coordinatorError("start adoption binding")
	}
	v := &Version{revision: observed.Revision, fence: fence, record: fence.RecordID, pinned: fence.RecordID != ""}
	k, kfence, err := fencedLedger(s, &l, v)
	if err != nil {
		return Snapshot{}, ExecutionRecord{}, err
	}
	if !k.step(executionledger.Adopt{Fence: kfence, Decision: true, Identity: adoptable == nil && same}) {
		return Snapshot{}, ExecutionRecord{}, firstError(refusal, coordinatorError("start adoption binding"))
	}
	rec := *cur
	rec.Schema = executionSchema
	rec.Status = ExecutionRunning
	rec.FinishedRevision = s.Revision
	rec.Failure = ""
	if err := tx.putExecutionRecordTx(rec); err != nil {
		return Snapshot{}, ExecutionRecord{}, err
	}
	tr := transitionFrom(TransitionAdopt, s, cur).withCard(s, s.Text, s.Revision)
	tr.TaskID = id
	tr.FromStatus = cur.Status
	tr.Decision = decision
	if err := tx.appendExecutionTransitionTx(tr); err != nil {
		return Snapshot{}, ExecutionRecord{}, err
	}
	return s, rec, nil
}

func (tx *Tx) BeginTakeover(taskID string, input TakeoverInput, fence ExecutionFence) (Snapshot, ExecutionRecord, ExecutionFence, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return Snapshot{}, ExecutionRecord{}, ExecutionFence{}, err
	}
	s, err := tx.Snapshot(id)
	if err != nil {
		return Snapshot{}, ExecutionRecord{}, ExecutionFence{}, err
	}
	if err := requireNotArchived(s); err != nil {
		return Snapshot{}, ExecutionRecord{}, ExecutionFence{}, err
	}
	l, err := tx.readExecutionLedgerTx(s)
	if err != nil {
		return Snapshot{}, ExecutionRecord{}, ExecutionFence{}, err
	}
	if l.current == nil {
		return Snapshot{}, ExecutionRecord{}, ExecutionFence{}, coordinatorError("start success binding")
	}
	cur := l.current
	v := &Version{revision: s.Revision, fence: fence, record: fence.RecordID, pinned: fence.RecordID != ""}
	k, kfence, err := fencedLedger(s, &l, v)
	if err != nil {
		return Snapshot{}, ExecutionRecord{}, ExecutionFence{}, err
	}
	decided := strings.TrimSpace(input.Decision) != ""
	var refusal error
	if cur.ExecutionTerminal() {
		refusal = coordinatorError("start success binding")
	} else if cur.StartUnfinished() && !decided {
		refusal = kanbanError("board.takeover_decision_required", l.task, cur.Status)
	}
	if probe := *k; refusal != nil && !probe.step(executionledger.Takeover{Fence: kfence, Decision: decided}) {
		return Snapshot{}, ExecutionRecord{}, ExecutionFence{}, refusal
	}
	source, _, err := tx.stageTakeoverDispatchTx(s, input.Dispatch, input.Decision)
	if err != nil {
		return Snapshot{}, ExecutionRecord{}, ExecutionFence{}, err
	}
	text, err := renderTakeover(source, input)
	if err != nil {
		return Snapshot{}, ExecutionRecord{}, ExecutionFence{}, err
	}
	revision := s.Revision
	if text != s.Text {
		revision++
	}
	if !k.step(executionledger.Takeover{Fence: kfence, Decision: decided, Changes: text != s.Text}) {
		return Snapshot{}, ExecutionRecord{}, ExecutionFence{}, firstError(refusal, coordinatorError("start success binding"))
	}
	retired := *cur
	retired.Schema = executionSchema
	retired.Status = ExecutionHandedOff
	retired.FinishedRevision = revision
	if err := tx.putRetiredExecutionRecordTx(retired); err != nil {
		return Snapshot{}, ExecutionRecord{}, ExecutionFence{}, err
	}
	nextID, err := operationID()
	if err != nil {
		return Snapshot{}, ExecutionRecord{}, ExecutionFence{}, err
	}
	nextRec := ExecutionRecord{
		Schema:     executionSchema,
		ID:         nextID,
		TaskID:     id,
		PreviousID: cur.ID,
		Cycle:      cur.Cycle,
		Kind:       ExecutionTakeover,
		Status:     ExecutionPending,
		Owner:      input.Owner,
		Session:    input.Session,
		Window:     input.Window,
		Revision:   revision,
	}
	if err := tx.putExecutionRecordTx(nextRec); err != nil {
		return Snapshot{}, ExecutionRecord{}, ExecutionFence{}, err
	}
	if text != s.Text {
		if err := tx.PutDocument(id, "spec.md", []byte(text)); err != nil {
			return Snapshot{}, ExecutionRecord{}, ExecutionFence{}, err
		}
	}
	tr := transitionFrom(TransitionHandoff, s, cur).withCard(s, text, revision)
	tr.TaskID = id
	tr.ToRecord = nextRec.ID
	tr.FromStatus = cur.Status
	tr.Decision = input.Decision
	if err := tx.appendExecutionTransitionTx(tr); err != nil {
		return Snapshot{}, ExecutionRecord{}, ExecutionFence{}, err
	}
	nextSnap, err := tx.Snapshot(id)
	if err != nil {
		return Snapshot{}, ExecutionRecord{}, ExecutionFence{}, err
	}
	nextFence := ExecutionFence{RecordID: nextRec.ID, Cycle: nextRec.Cycle, launcher: true}
	return nextSnap, nextRec, nextFence, nil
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
		OldWindow:  rec.Window,
		NewWindow:  rec.Window,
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
	oldWindow := rec.Window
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
		OldWindow:  oldWindow,
		NewWindow:  window,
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
		OldWindow:  rec.Window,
		NewWindow:  MetadataFrom(originalText, FieldWindow),
	})
}
