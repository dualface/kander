package board

import (
	"errors"
	"regexp"
	"strings"

	"github.com/dualface/kander/v2/internal/statemachine/executionledger"
)

var ErrExecutionSuperseded = errors.New("execution superseded")

type ExecutionFence struct {
	RecordID string
	Cycle    string

	launcher bool
}

type ExecutionResult struct {
	Advanced bool
}

type TaskStartInput struct {
	Owner   string
	Session string
	Window  string

	ExecResolved string
}

type TakeoverInput struct {
	Dispatch     *DispatchTakeover
	Owner        string
	Session      string
	Window       string
	ExecResolved string
	Decision     string
}

type ExecutionStanding struct {
	Superseded bool `json:"superseded"`

	Evidence bool `json:"evidence"`
}

func (r *ReadTx) ReadExecutionStandingEntry(entry Entry) (standing ExecutionStanding, err error) {
	v := entry.Version
	if v == nil {
		return standing, kanbanError("board.transaction_conflict", entry.TaskID)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	err = r.runBoardReadTx(func(tx *Transaction) error {
		s, e := tx.Snapshot(entry.TaskID)
		if e != nil {
			return e
		}
		l, e := readExecutionLedger(tx, s)
		if e != nil {
			return e
		}
		standing.Superseded = l.supersedes(v.fence)
		standing.Evidence = v.advanced || s.Revision != v.revision || s.Entry.State != entry.State
		return nil
	})
	return standing, err
}

func (e Entry) AdvancedPastCursor() bool {
	if e.Version == nil {
		return false
	}
	e.Version.mu.Lock()
	defer e.Version.mu.Unlock()
	return e.Version.advanced
}

type ExecutionView struct {
	Record ExecutionRecord
	Exists bool
	Stored bool
}

func (r *ReadTx) readExecutionView(task string) (view ExecutionView, err error) {
	task, err = NormalizeTaskID(task)
	if err != nil {
		return view, err
	}
	err = r.runBoardReadTx(func(tx *Transaction) error {
		s, e := tx.Snapshot(task)
		if e != nil {
			return e
		}
		l, e := readExecutionLedger(tx, s)
		if e != nil {
			return e
		}
		view.Stored = l.synthesized < len(l.chain)
		if l.current != nil {
			view.Record, view.Exists = *l.current, true
		}
		return nil
	})
	return view, err
}

func ExecutionCycle(entry Entry, text string) string {
	return planCycle(Snapshot{Entry: entry, Text: text})
}

func (tx *Transaction) storedRecordID(task string) (string, error) {
	return tx.sqliteRead.storedRecordID(task)
}

func (rd *ReadTx) BindExecutionCursor(entry Entry) (r ExecutionRecord, err error) {
	v := entry.Version
	if v == nil {
		return r, kanbanError("board.transaction_conflict", entry.TaskID)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.pinned {
		return r, kanbanError("board.transaction_conflict", entry.TaskID)
	}
	err = rd.runBoardReadTx(func(tx *Transaction) error {
		record, e := tx.storedRecordID(entry.TaskID)
		if e != nil {
			return e
		}
		if record != v.record && record != v.fence.RecordID {
			return kanbanError("board.transaction_conflict", entry.TaskID)
		}
		s, e := tx.Snapshot(entry.TaskID)
		if e != nil {
			return e
		}
		l, e := readExecutionLedger(tx, s)
		if e != nil {
			return e
		}
		if l.current == nil {
			return coordinatorError("start attempt missing")
		}
		r = *l.current
		return nil
	})
	if err == nil {
		v.fence = ExecutionFence{RecordID: r.ID, Cycle: r.Cycle}
	}
	return r, err
}

func (tx *Tx) beginTaskStart(entry Entry, in TaskStartInput) (Entry, error) {
	moved, err := tx.moveEntryTx(entry, "working", MoveOptions{Owner: in.Owner, start: &in})
	if err == nil {
		moved.Version.fence.launcher = true
	}
	return moved, err
}

func (tx *Tx) executionWrite(entry Entry, fn func(tx *Transaction, s Snapshot, l *executionLedger) (string, error)) (ExecutionResult, error) {
	return tx.executionWriteGuarded(entry, fn, requireIdentityWrite)
}

func (tx *Tx) executionWriteGuarded(entry Entry, fn func(tx *Transaction, s Snapshot, l *executionLedger) (string, error), identityGuard func(*Transaction, Snapshot, *Version) error) (result ExecutionResult, err error) {
	v := entry.Version
	if v == nil {
		return result, kanbanError("board.transaction_conflict", entry.TaskID)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	var revision uint64
	err = tx.runBoardTx(func(tx *Transaction) error {
		s, e := tx.Snapshot(entry.TaskID)
		if e != nil {
			return e
		}
		l, e := readExecutionLedger(tx, s)
		if e != nil {
			return e
		}
		if l.supersedes(v.fence) {
			return ErrExecutionSuperseded
		}
		if l.current == nil || v.fence.RecordID == "" || l.current.ID != v.fence.RecordID || l.current.Cycle != v.fence.Cycle || l.current.Cycle != planCycle(s) {
			return coordinatorError("start success binding")
		}
		text, e := fn(tx, s, &l)
		if e != nil {
			return e
		}
		result.Advanced = s.Revision != v.revision || s.Entry.State != entry.State
		revision = s.Revision
		if text == "" || text == s.Text {
			return nil
		}
		if e = identityGuard(tx, s, v); e != nil {
			return e
		}
		revision++
		return tx.Put(entry.TaskID, "spec.md", text)
	})
	if err == nil {
		v.revision, v.advanced = revision, v.advanced || result.Advanced
	}
	return result, err
}

func requireIdentityWrite(tx *Transaction, s Snapshot, v *Version) error {
	if s.Entry.State != "working" && s.Entry.State != "review" {
		return coordinatorError("start success binding")
	}
	if err := tx.requireExecution(s, v.authorization, false); err != nil {
		return err
	}
	return tx.requireFullExecution(s)
}

func fencedLedger(s Snapshot, l *executionLedger, v *Version) (*ledgerKernel, uint64, error) {
	k, err := projectLedger(s, *l)
	if err != nil {
		return nil, 0, err
	}
	return k, k.fence(*l, s, v.fence), nil
}

func applyExecResolved(text, resolved string) (string, error) {
	if resolved == "" {
		return text, nil
	}
	return WithResolvedRecord(text, FieldExecResolved, resolved)
}

func (tx *Tx) RecordExecutionWindowEntry(entry Entry, window, resolved string) (ExecutionResult, error) {
	return tx.executionWrite(entry, func(tx *Transaction, s Snapshot, l *executionLedger) (string, error) {
		text, err := setExecutionField(s.Text, FieldWindow, FieldSession, window)
		if err != nil {
			return "", err
		}
		if text, err = applyExecResolved(text, resolved); err != nil {
			return "", err
		}
		if MetadataFrom(s.Text, FieldWindow) == window {
			return text, nil
		}
		k, fence, err := fencedLedger(s, l, entry.Version)
		if err != nil {
			return "", err
		}
		if !k.step(executionledger.Field{Fence: fence, Text: true}) {
			return "", coordinatorError("start success binding")
		}
		updated := *l.current
		updated.Window = window
		if err = putCurrentRecord(tx, s, l, updated); err != nil {
			return "", err
		}
		return text, putTransition(tx, l, transitionFrom(TransitionWindowUpdate, s, l.current).withCard(s, text, s.Revision+1))
	})
}

func (tx *Tx) RecordExecutionSessionEntry(entry Entry, before, after string) (ExecutionResult, error) {
	if before == "" || after == "" || before == after {
		return ExecutionResult{}, coordinatorError("start discovered session binding")
	}
	return tx.executionWrite(entry, func(tx *Transaction, s Snapshot, l *executionLedger) (string, error) {
		current := MetadataFrom(s.Text, FieldSession)
		if current == after {
			return "", nil
		}
		if current != before {
			return "", coordinatorError("start success binding")
		}
		text, err := setMetadata(s.Text, FieldSession, after)
		if err != nil {
			return "", err
		}
		k, fence, err := fencedLedger(s, l, entry.Version)
		if err != nil {
			return "", err
		}
		if !k.step(executionledger.Field{Fence: fence, Text: true}) {
			return "", coordinatorError("start success binding")
		}
		updated := *l.current
		updated.Session = after
		if err = putCurrentRecord(tx, s, l, updated); err != nil {
			return "", err
		}
		return text, putTransition(tx, l, transitionFrom(TransitionSessionRepair, s, l.current).withCard(s, text, s.Revision+1))
	})
}

func (tx *Tx) beginTakeover(entry Entry, in TakeoverInput) (ExecutionResult, error) {
	v := entry.Version
	if v == nil {
		return ExecutionResult{}, kanbanError("board.transaction_conflict", entry.TaskID)
	}
	var fence ExecutionFence
	settled := false
	var nextAuthorization ExecutionAuthorization
	guard := func(tx *Transaction, s Snapshot, v *Version) error {
		if !settled {
			return requireIdentityWrite(tx, s, v)
		}
		if (s.Entry.State != "working" && s.Entry.State != "review") || v.authorization != authFrom(s.Text) {
			return dispatchError(v.authorization.DispatchID)
		}
		return tx.requireFullExecution(s)
	}
	result, err := tx.executionWriteGuarded(entry, func(tx *Transaction, s Snapshot, l *executionLedger) (string, error) {
		cur := l.current
		k, kfence, err := fencedLedger(s, l, v)
		if err != nil {
			return "", err
		}
		decided := strings.TrimSpace(in.Decision) != ""

		var refusal error
		if cur.ExecutionTerminal() {
			refusal = coordinatorError("start success binding")
		} else if cur.StartUnfinished() && !decided {
			refusal = kanbanError("board.takeover_decision_required", l.task, cur.Status)
		}
		if probe := *k; refusal != nil && !probe.step(executionledger.Takeover{Fence: kfence, Decision: decided}) {
			return "", refusal
		}
		source, released, err := stageTakeoverDispatch(tx, s, in.Dispatch, in.Decision)
		if err != nil {
			return "", err
		}
		settled = released
		text, err := renderTakeover(source, in)
		if err != nil {
			return "", err
		}

		nextAuthorization = authFrom(text)
		revision := s.Revision
		if text != s.Text {
			revision++
		}
		if !k.step(executionledger.Takeover{Fence: kfence, Decision: decided, Changes: text != s.Text}) {
			return "", firstError(refusal, coordinatorError("start success binding"))
		}
		if err = storeLegacyTakeover(tx, s, l); err != nil {
			return "", err
		}
		retired := *cur
		retired.Schema, retired.Status, retired.FinishedRevision = executionSchema, ExecutionHandedOff, revision
		if err = putRetiredOriginal(tx, retired, statusOriginal(ExecutionHandedOff)); err != nil {
			return "", err
		}
		next := ExecutionRecord{Schema: executionSchema, ID: tx.record.ID, TaskID: l.task, PreviousID: cur.ID, Cycle: cur.Cycle, Kind: ExecutionTakeover, Status: ExecutionPending, Owner: in.Owner, Session: in.Session, Window: in.Window, Revision: revision}
		if err = putRecordOriginal(tx, next, "pending"); err != nil {
			return "", err
		}
		t := transitionFrom(TransitionHandoff, s, cur).withCard(s, text, revision)
		t.ToRecord, t.FromStatus, t.Decision = next.ID, cur.Status, in.Decision
		fence = ExecutionFence{RecordID: next.ID, Cycle: next.Cycle, launcher: true}
		return text, putTransition(tx, l, t)
	}, guard)
	if err == nil {
		v.mu.Lock()
		v.fence, v.record, v.pinned = fence, fence.RecordID, true
		v.authorization = nextAuthorization
		v.mu.Unlock()
	}
	return result, err
}

func (tx *Tx) UnresolveExecutionEntry(entry Entry, window, reason string) (ExecutionResult, error) {
	if strings.TrimSpace(reason) == "" {
		return ExecutionResult{}, coordinatorError("start unresolved reason")
	}
	v := entry.Version
	if v == nil {
		return ExecutionResult{}, kanbanError("board.transaction_conflict", entry.TaskID)
	}
	return tx.executionWrite(entry, func(tx *Transaction, s Snapshot, l *executionLedger) (string, error) {
		cur := l.current
		k, fence, err := fencedLedger(s, l, v)
		if err != nil {
			return "", err
		}
		if !k.step(executionledger.Unresolve{Fence: fence, At: k.at(v.revision), Launcher: v.fence.launcher, Window: window != "" && window != MetadataFrom(s.Text, FieldWindow)}) {
			return "", coordinatorError("start unresolved binding")
		}
		text, revision := s.Text, s.Revision
		if window != "" && window != MetadataFrom(s.Text, FieldWindow) && (s.Entry.State == "working" || s.Entry.State == "review") {
			var err error
			if text, err = setExecutionField(s.Text, FieldWindow, FieldSession, window); err != nil {
				return "", err
			}
			revision++
		}
		r := *cur
		r.Schema, r.Status, r.FinishedRevision, r.Failure = executionSchema, ExecutionUnresolved, revision, reason
		r.Window = MetadataFrom(text, FieldWindow)
		if err := putRecordOriginal(tx, r, statusOriginal(ExecutionUnresolved)); err != nil {
			return "", err
		}
		t := transitionFrom(TransitionUnresolve, s, cur).withCard(s, text, revision)
		t.FromStatus = cur.Status
		return text, putTransition(tx, l, t)
	})
}

func StartIdentityChanged(s Snapshot, record ExecutionRecord) bool {
	owner, session, _ := cardExecutionFacts(s)
	return record.Owner != owner || record.Session != session
}

func CheckAdoptable(s Snapshot, record ExecutionRecord) error {
	if s.Entry.State != "working" && s.Entry.State != "review" || StartIdentityChanged(s, record) {
		return kanbanError("board.adopt_start_identity_changed", s.Entry.TaskID, record.Status)
	}
	return nil
}

func (tx *Tx) AdoptExecutionEntry(observed Snapshot, decision string) (ExecutionResult, error) {
	if strings.TrimSpace(decision) == "" {
		return ExecutionResult{}, kanbanError("board.adopt_decision_required", observed.Entry.TaskID)
	}
	owner, session, window := cardExecutionFacts(observed)
	return tx.executionWrite(observed.Entry, func(tx *Transaction, s Snapshot, l *executionLedger) (string, error) {
		cur := l.current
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
		k, fence, err := fencedLedger(s, l, observed.Entry.Version)
		if err != nil {
			return "", err
		}
		if !k.step(executionledger.Adopt{Fence: fence, Decision: true, Identity: adoptable == nil && same}) {
			return "", firstError(refusal, coordinatorError("start adoption binding"))
		}
		r := *cur
		r.Schema, r.Status, r.FinishedRevision, r.Failure = executionSchema, ExecutionRunning, s.Revision, ""
		if err := putRecordOriginal(tx, r, statusOriginal(ExecutionRunning)); err != nil {
			return "", err
		}
		t := transitionFrom(TransitionAdopt, s, cur).withCard(s, s.Text, s.Revision)
		t.FromStatus, t.Decision = cur.Status, decision
		return "", putTransition(tx, l, t)
	})
}

func (tx *Tx) ConfirmTaskStartEntry(entry Entry) error {
	return tx.confirmExecution(entry, false, func(Snapshot, *executionLedger) bool { return true }, func(tx *Transaction, s Snapshot, l *executionLedger) (string, error) {
		return "", finishConfirm(tx, s, s.Text, s.Revision, l)
	})
}

func (tx *Tx) ConfirmTaskStartSessionEntry(entry Entry, before, after string) error {
	if before == "" || after == "" || before == after {
		return coordinatorError("start discovered session binding")
	}
	return tx.confirmExecution(entry, true, func(s Snapshot, l *executionLedger) bool {
		if l.current.Status == ExecutionRunning {
			return l.current.Session == after
		}
		return MetadataFrom(s.Text, FieldSession) == before && l.current.Session == before
	}, func(tx *Transaction, s Snapshot, l *executionLedger) (string, error) {
		text, err := setMetadata(s.Text, FieldSession, after)
		if err != nil {
			return "", err
		}
		l.current.Session = after
		return text, finishConfirm(tx, s, text, s.Revision+1, l)
	})
}

func (tx *Tx) confirmExecution(entry Entry, session bool, matches func(Snapshot, *executionLedger) bool, confirm func(*Transaction, Snapshot, *executionLedger) (string, error)) error {
	if entry.Version == nil {
		return coordinatorError("start cursor missing")
	}
	_, err := tx.executionWrite(entry, func(tx *Transaction, s Snapshot, l *executionLedger) (string, error) {
		k, fence, err := fencedLedger(s, l, entry.Version)
		if err != nil {
			return "", err
		}
		match := l.current.Owner == MetadataFrom(s.Text, FieldOwner) && matches(s, l)
		if !k.step(executionledger.Confirm{Fence: fence, Match: match, Session: session}) {
			return "", coordinatorError("start success binding")
		}
		if l.current.Status == ExecutionRunning {
			return "", nil
		}
		return confirm(tx, s, l)
	})
	return err
}

func finishConfirm(tx *Transaction, s Snapshot, text string, revision uint64, l *executionLedger) error {
	r := *l.current
	r.Schema, r.Status, r.FinishedRevision = executionSchema, ExecutionRunning, revision
	if err := putRecordOriginal(tx, r, "result"); err != nil {
		return err
	}
	t := transitionFrom(TransitionConfirm, s, l.current)
	return putTransition(tx, l, t.withCard(s, text, revision))
}

func setExecutionField(text, field, anchor, value string) (string, error) {
	pattern := FieldLineRe(field)
	lines := pattern.FindAllString(CardHeader(text), -1)
	if len(lines) > 1 {
		return "", kanbanError("launch.task_document_must_contain_exactly_one_metadata_field", field)
	}
	if len(lines) == 1 {
		return replaceFieldLine(pattern, text, RenderField(field, value)), nil
	}
	anchorRe := FieldLineRe(anchor)
	anchors := anchorRe.FindAllString(CardHeader(text), -1)
	if len(anchors) != 1 {
		return "", kanbanError("launch.task_document_must_contain_exactly_one_metadata_field", anchor)
	}
	return replaceFieldLine(anchorRe, text, anchors[0]+"\n"+RenderField(field, value)), nil
}

func replaceFieldLine(pattern *regexp.Regexp, text, line string) string {
	return editHeader(text, func(header string) string {
		return pattern.ReplaceAllStringFunc(header, func(string) string { return line })
	})
}

func renderStart(text, owner string, in TaskStartInput) (string, error) {
	for _, field := range []string{FieldOwner, FieldStartedAt} {
		pattern := regexp.MustCompile(`(?m)^- ` + field + `:\s*$`)
		if len(pattern.FindAllStringIndex(CardHeader(text), -1)) != 1 {
			return "", kanbanError("launch.task_document_must_contain_exactly_one_metadata_field", field)
		}
		value := owner
		if field == FieldStartedAt {
			value = nowStamp()
		}
		text = replaceFieldLine(pattern, text, RenderField(field, value))
	}
	text, err := setExecutionField(text, FieldSession, FieldOwner, in.Session)
	if err != nil {
		return "", err
	}

	windowLine := regexp.MustCompile(`(?m)^- ` + FieldWindow + `:.*\n?`)
	if len(windowLine.FindAllStringIndex(CardHeader(text), -1)) > 1 {
		return "", kanbanError("launch.task_document_must_contain_exactly_one_metadata_field", FieldWindow)
	}
	text = editHeader(text, func(header string) string { return windowLine.ReplaceAllString(header, "") })
	if text, err = setExecutionField(text, FieldWindow, FieldSession, in.Window); err != nil {
		return "", err
	}
	if text, err = NewClaimMetadata(text); err != nil {
		return "", err
	}
	return applyExecResolved(text, in.ExecResolved)
}

func renderTakeover(text string, in TakeoverInput) (string, error) {
	for _, pair := range [][2]string{{FieldOwner, in.Owner}, {FieldSession, in.Session}} {
		pattern := FieldLineRe(pair[0])
		if len(pattern.FindAllStringIndex(CardHeader(text), -1)) != 1 {
			return "", kanbanError("launch.task_document_must_contain_exactly_one_metadata_field", pair[0])
		}
		text = replaceFieldLine(pattern, text, RenderField(pair[0], pair[1]))
	}
	text, err := setExecutionField(text, FieldWindow, FieldSession, in.Window)
	if err != nil {
		return "", err
	}
	return applyExecResolved(text, in.ExecResolved)
}
