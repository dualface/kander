package board

import (
	"github.com/dualface/kander/v2/internal/statemachine/coordinatorevidence"

	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/dualface/kander/v2/internal/workflow"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	dispatchkernel "github.com/dualface/kander/v2/internal/statemachine/dispatch"
)

// DispatchState separates durable business receipts from uncertain transport.
type DispatchState string

const (
	DispatchPrepared  DispatchState = "prepared"
	DispatchUnknown   DispatchState = "delivery-unknown"
	DispatchAccepted  DispatchState = "accepted"
	DispatchCompleted DispatchState = "completed"
	DispatchFailed    DispatchState = "failed"
	DispatchCancelled DispatchState = "cancelled"
)

// DispatchInProgress reports whether a dispatch in state is still in progress:
// prepared, delivery-unknown or accepted. Every other state, including one
// this version does not know, is not in progress. A caller that cannot read
// the dispatch decides on its own how to treat it.
func DispatchInProgress(state DispatchState) bool {
	return workflow.CoordinatorAllows(coordinatorevidence.InProgress{
		Prepared:  state == DispatchPrepared,
		Uncertain: state == DispatchUnknown,
		Accepted:  state == DispatchAccepted,
	})
}

// ArtifactReference survives card moves; Path is relative to the named card.
// Evidence producers, not this storage layer, interpret the referenced content.
type ArtifactReference struct {
	TaskID string `json:"task_id"`
	Path   string `json:"path"`
}

// DispatchInput is immutable. Empty timestamps select defaults only on creation.
type DispatchInput struct {
	ID         string              `json:"dispatch_id"`
	TaskID     string              `json:"task_id"`
	Kind       string              `json:"kind"`
	Message    string              `json:"message"`
	Base       string              `json:"base"`
	Evidence   DispatchEvidence    `json:"evidence,omitempty"`
	References []ArtifactReference `json:"references,omitempty"`
	CreatedAt  time.Time           `json:"created_at"`
	ConfirmBy  time.Time           `json:"confirm_by"`
}

// ExecutionAuthorization is explicit on author writes, never inferred from the
// latest snapshot. It is a fencing token, not a malicious-local-user boundary.
type ExecutionAuthorization struct {
	DispatchID string `json:"dispatch_id"`
	Epoch      uint64 `json:"epoch"`
}

// DispatchReceipt binds the state transition and its evidence to one revision.
type DispatchReceipt struct {
	At             time.Time          `json:"at"`
	CardRevision   uint64             `json:"card_revision"`
	State          string             `json:"state"`
	DeliveryCommit string             `json:"delivery_commit,omitempty"`
	Disposition    *ArtifactReference `json:"disposition,omitempty"`
}

// Dispatch is the committed protocol state. Transport never supplies Accepted.
type Dispatch struct {
	Execution       *DispatchExecution `json:"execution,omitempty"`
	WrapUpAuthority *WrapUpAuthority   `json:"wrap_up_authority,omitempty"`
	Schema          int                `json:"schema"`
	Input           DispatchInput      `json:"intent"`
	// Cycle and PreviousID are empty only on schema 1 records.
	Cycle         string                 `json:"cycle,omitempty"`
	PreviousID    string                 `json:"previous_dispatch_id,omitempty"`
	MessageHash   string                 `json:"message_hash"`
	Authorization ExecutionAuthorization `json:"authorization"`
	Revision      uint64                 `json:"revision"`
	State         DispatchState          `json:"state"`
	Attempts      uint64                 `json:"attempts"`
	Accepted      *DispatchReceipt       `json:"accepted,omitempty"`
	Completed     *DispatchReceipt       `json:"completed,omitempty"`
	Reason        string                 `json:"reason,omitempty"`
	Release       *DispatchRelease       `json:"release,omitempty"`
	Settlement    *DispatchSettlement    `json:"settlement,omitempty"`
}

const (
	dispatchRegistry = "00000000-dispatch-group"
	dispatchSchema   = 2
)

var dispatchIDPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
var dispatchCommitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

// NewDispatchID allocates a printable identity before any external send.
func NewDispatchID() (string, error)      { return operationID() }
func validDispatchID(id string) bool      { return len(id) <= 128 && dispatchIDPattern.MatchString(id) }
func dispatchError(id string) error       { return kanbanError("board.dispatch_conflict", id) }
func dispatchPath(id, name string) string { return "dispatches/" + id + "/" + name + ".json" }
func messageHash(s string) string         { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func authFrom(text string) ExecutionAuthorization {
	epoch, _ := strconv.ParseUint(MetadataFrom(text, "EXECUTION_EPOCH"), 10, 64)
	return ExecutionAuthorization{MetadataFrom(text, "DISPATCH_ID"), epoch}
}
func validReference(r ArtifactReference) bool {
	if _, err := NormalizeTaskID(r.TaskID); err != nil {
		return false
	}
	_, err := documentPath(Entry{Path: "card", Kind: "large"}, r.Path)
	return err == nil
}
func validateDispatchInput(in DispatchInput) error {
	if !workflow.CoordinatorAllows(coordinatorevidence.IntentKind{Fix: in.Kind == "fix", Sync: in.Kind == "sync", Wrap: in.Kind == "wrap-up"}) || !workflow.CoordinatorAllows(coordinatorevidence.IntentInput{
		Round:   validDispatchID(in.ID),
		Task:    taskIDRe.MatchString(in.TaskID),
		Message: strings.TrimSpace(in.Message) != "",
		Utf:     utf8.ValidString(in.Message),
		Base:    dispatchCommitPattern.MatchString(in.Base),
	}) {
		return dispatchError(in.ID)
	}
	for _, ref := range in.References {
		if !validReference(ref) {
			return dispatchError(in.ID)
		}
	}
	return nil
}
func sameDispatchInput(a, b DispatchInput) bool {
	// Retry defaults must not reset durable creation or acknowledgement deadlines.
	if a.CreatedAt.IsZero() {
		a.CreatedAt = b.CreatedAt
	}
	if a.ConfirmBy.IsZero() {
		a.ConfirmBy = b.ConfirmBy
	}
	// Section is a prepare-time stamp; callers may omit it on same-ID retries.
	return reflect.DeepEqual(dispatchInputForCompare(a), dispatchInputForCompare(b))
}

func dispatchInputForCompare(in DispatchInput) DispatchInput {
	if in.Evidence.Fix == nil {
		return in
	}
	fix := *in.Evidence.Fix
	findings := append([]DispatchFindingReference(nil), fix.Findings...)
	for i := range findings {
		findings[i].Section = ""
	}
	fix.Findings = findings
	in.Evidence.Fix = &fix
	return in
}
func putDispatch(tx *Transaction, d Dispatch) error {
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	tx.SetOperationResult(d)
	return tx.Put(d.Input.TaskID, dispatchPath(d.Input.ID, "state"), string(b)+"\n")
}
func readDispatch(tx *Transaction, task, id string) (Dispatch, error) {
	var d Dispatch
	if !validDispatchID(id) {
		return d, dispatchError(id)
	}
	raw, err := tx.Read(task, dispatchPath(id, "state"))
	if err != nil {
		return d, err
	}
	if err = json.Unmarshal([]byte(raw), &d); err != nil {
		return d, err
	}
	intent, err := tx.Read(task, dispatchPath(id, "intent"))
	if err != nil {
		return d, err
	}
	var original Dispatch
	if err = json.Unmarshal([]byte(intent), &original); err != nil {
		return d, err
	}
	if !workflow.CoordinatorAllows(coordinatorevidence.DispatchSchema{Legacy: d.Schema == 1, Current: d.Schema == dispatchSchema, Cycle: d.Cycle != ""}) || !workflow.CoordinatorAllows(coordinatorevidence.DispatchSubject{
		SameCycle: original.Cycle == d.Cycle,
		Previous:  original.PreviousID == d.PreviousID,
		Member:    d.Input.TaskID == task,
		Round:     d.Input.ID == id,
		Input:     validateDispatchInput(d.Input) == nil,
	}) || !workflow.CoordinatorAllows(coordinatorevidence.ImmutableIntent{
		Hash:         d.MessageHash == messageHash(d.Input.Message),
		Input:        reflect.DeepEqual(original.Input, d.Input),
		OriginalHash: original.MessageHash == d.MessageHash,
	}) || !workflow.CoordinatorAllows(coordinatorevidence.RoundGrant{
		Round:    d.Authorization.DispatchID == id,
		Epoch:    d.Authorization.Epoch != 0,
		Revision: d.Revision != 0,
		Created:  !d.Input.CreatedAt.IsZero(),
		Deadline: d.Input.ConfirmBy.After(d.Input.CreatedAt),
	}) {
		return d, dispatchError(id)
	}
	switch d.State {
	case DispatchPrepared, DispatchUnknown, DispatchAccepted, DispatchCompleted, DispatchFailed, DispatchCancelled:
	default:
		return d, dispatchError(id)
	}
	for name, receipt := range map[string]*DispatchReceipt{"accepted": d.Accepted, "completed": d.Completed} {
		if receipt == nil {
			continue
		}
		raw, err := tx.Read(task, dispatchPath(id, name+"-"+strconv.FormatUint(d.Authorization.Epoch, 10)))
		if err != nil {
			return d, err
		}
		var stored DispatchReceipt
		if json.Unmarshal([]byte(raw), &stored) != nil || !reflect.DeepEqual(stored, *receipt) {
			return d, dispatchError(id)
		}
	}
	if !workflow.CoordinatorAllows(coordinatorevidence.StateReceipts{
		Accepted:         d.State == DispatchAccepted,
		Completed:        d.State == DispatchCompleted,
		AcceptedReceipt:  d.Accepted != nil,
		CompletedReceipt: d.Completed != nil,
	}) {
		return d, dispatchError(id)
	}
	if err := validateDispatchExecution(tx, d); err != nil {
		return d, err
	}
	if err := validateWrapUpAuthority(tx, d); err != nil {
		return d, err
	}
	if err := validateDispatchRelease(tx, d); err != nil {
		return d, err
	}
	if err := validateDispatchSettlement(tx, d); err != nil {
		return d, err
	}
	return d, nil
}

// requireDispatchCycle refuses to act on a round of an earlier execution. A
// schema 1 record has no cycle and stays usable, so a dispatch in flight across
// the upgrade does not become a dead end.
func requireDispatchCycle(d Dispatch, s Snapshot) error {
	if !workflow.CoordinatorAllows(coordinatorevidence.DispatchCycle{Legacy: d.Cycle == "", Matches: d.Cycle == planCycle(s)}) {
		return kanbanError("board.dispatch_cycle_changed", d.Input.ID)
	}
	return nil
}

// ReadDispatch reads intent and receipts under one shared card lock.
func ReadDispatch(root, task, id string) (d Dispatch, err error) {
	err = WithTransaction(root, LockScope{Tasks: []string{task}, ReadOnly: true}, func(tx *Transaction) error { var e error; d, e = readDispatch(tx, task, id); return e })
	return
}

// PrepareDispatch publishes a globally unique immutable intent and fences the
// previous completed execution. Only one nonterminal intent can own a card.
func PrepareDispatchWithTransaction(root string, in DispatchInput, extensions ...TransactionExtension) (d Dispatch, err error) {
	if in.ID == "" {
		in.ID, err = NewDispatchID()
		if err != nil {
			return
		}
	}
	in.CreatedAt = in.CreatedAt.UTC()
	in.ConfirmBy = in.ConfirmBy.UTC()
	if len(in.References) == 0 {
		in.References = nil
	}
	if err = validateDispatchInput(in); err != nil {
		return
	}
	scope, e := dispatchEvidenceScope(root, in)
	if e != nil {
		return d, e
	}
	err = WithTransaction(root, scope, func(tx *Transaction) error {
		defer func() { tx.SetOperationResult(d) }()
		return tx.prepareDispatch(in, &d)
	}, extensions...)
	return
}

func (tx *Transaction) prepareDispatch(in DispatchInput, d *Dispatch) error {
	// Copy fix evidence before stamping section so caller-owned bindings stay intact.
	if in.Evidence.Fix != nil {
		fix := *in.Evidence.Fix
		fix.Findings = append([]DispatchFindingReference(nil), fix.Findings...)
		fix.Authors = append([]DispatchAuthorReference(nil), fix.Authors...)
		in.Evidence.Fix = &fix
	}
	if e := refuseBlockedWrapUp(tx, in); e != nil {
		return e
	}
	registered, exists, e := tx.ReadGroup(dispatchRegistry, in.ID+".json")
	if e != nil {
		return e
	}
	if exists {
		var old DispatchInput
		if !dispatchRetryAllowed(json.Unmarshal(registered, &old) == nil && sameDispatchInput(in, old)) {
			return dispatchError(in.ID)
		}
		*d, e = readDispatch(tx, in.TaskID, in.ID)
		return e
	}
	if e = validateDispatchEvidence(tx, in, true); e != nil {
		return e
	}
	s, e := tx.Snapshot(in.TaskID)
	if e != nil {
		return e
	}
	// The kernel decides the column, the unfinished start, the binding, and the
	// epoch ceiling. The checks that precede the binding run on a card with
	// none, so each keeps its place in the order and its error.
	prepare := func(free, room bool) dispatchkernel.Prepare {
		return dispatchkernel.Prepare{Kind: kernelDispatchKinds[in.Kind], Col: kernelDispatchCol(s.Entry.State), Free: free, Room: room}
	}
	empty := emptyDispatchView()
	if !empty.allows(empty.state, prepare(true, true)) {
		return dispatchError(in.ID)
	}
	ledger, e := readExecutionLedger(tx, s)
	if e != nil {
		return e
	}
	unfinished := ledger.current != nil && ledger.current.StartUnfinished()
	if !empty.allows(empty.state, prepare(!unfinished, true)) {
		return kanbanError("board.dispatch_start_unfinished", in.TaskID, ledger.current.Status)
	}
	current := authFrom(s.Text)
	var previous *Dispatch
	if current.DispatchID != "" {
		p, e := readDispatch(tx, in.TaskID, current.DispatchID)
		if e != nil {
			return e
		}
		previous = &p
	}
	v := projectDispatch(s, previous)
	created, ok := v.next(prepare(true, current.Epoch != ^uint64(0)))
	if !ok {
		return dispatchError(in.ID)
	}
	if in.CreatedAt.IsZero() {
		in.CreatedAt = time.Now().UTC()
	}
	if in.ConfirmBy.IsZero() {
		in.ConfirmBy = in.CreatedAt.Add(120 * time.Second)
	}
	if !in.ConfirmBy.After(in.CreatedAt) {
		return dispatchError(in.ID)
	}
	rounds, e := dispatchRounds(tx, s)
	if e != nil {
		return e
	}
	*d = Dispatch{Schema: dispatchSchema, Input: in, Cycle: planCycle(s), MessageHash: messageHash(in.Message), Authorization: ExecutionAuthorization{in.ID, v.real(created.Epoch)}, Revision: 1, State: DispatchPrepared}
	if len(rounds) > 0 {
		d.PreviousID = rounds[len(rounds)-1].Input.ID
	}
	text, e := setMetadata(s.Text, "DISPATCH_ID", in.ID)
	if e != nil {
		return e
	}
	text, e = setMetadata(text, "EXECUTION_EPOCH", strconv.FormatUint(d.Authorization.Epoch, 10))
	if e != nil {
		return e
	}
	b, _ := json.Marshal(in)
	if e = tx.PutGroup(dispatchRegistry, in.ID+".json", string(b)+"\n"); e != nil {
		return e
	}
	if w := in.Evidence.WrapUp; w != nil {
		if e = tx.Put(in.TaskID, w.Artifact.Path, reviewJSON(w.Git)); e != nil {
			return e
		}
	}
	original, _ := json.Marshal(d)
	if e = tx.Put(in.TaskID, dispatchPath(in.ID, "intent"), string(original)+"\n"); e != nil {
		return e
	}
	if e = putDispatch(tx, *d); e != nil {
		return e
	}
	return tx.Put(in.TaskID, "spec.md", text)
}

// BeginDispatchAttempt CASes an uncertain send before invoking any external
// transport. Retries require a new observation and the same intent revision.
func BeginDispatchAttemptWithTransaction(root, task, id string, expected uint64, cardRevision []uint64, extensions ...TransactionExtension) (d Dispatch, err error) {
	d, err = ReadDispatch(root, task, id)
	if err != nil {
		return
	}
	scope, err := dispatchEvidenceScope(root, d.Input)
	if err != nil {
		return d, err
	}
	err = WithTransaction(root, scope, func(tx *Transaction) error {
		defer func() { tx.SetOperationResult(d) }()
		var e error
		d, e = readDispatch(tx, task, id)
		if e != nil {
			return e
		}
		s, e := tx.Snapshot(task)
		if e != nil {
			return e
		}
		v := projectDispatch(s, &d)
		round, epoch := v.pair(d.Authorization)
		attempt := func(cas, cycle, before bool) dispatchkernel.Attempt {
			return dispatchkernel.Attempt{AuthRound: round, AuthEpoch: epoch, Cas: cas, Cycle: cycle, Evidence: true, Before: before}
		}
		// A wrap-up grant never launches or delivers: the first check, before the
		// coordinator and the cycle. The probe holds the grant and no other refusal.
		granted := v.permissive(d.Authorization, dispatchkernel.PhasePrepared, v.state.Kind)
		granted.Grant = v.state.Grant
		if !v.allows(granted, attempt(true, true, true)) {
			return dispatchEvidenceError("wrap-up-only grant cannot launch or deliver")
		}
		if e = refuseBlockedWrapUp(tx, d.Input); e != nil {
			return e
		}
		cycleErr := requireDispatchCycle(d, s)
		if !v.allows(v.permissive(d.Authorization, dispatchkernel.PhasePrepared, v.state.Kind), attempt(true, cycleErr == nil, true)) {
			return cycleErr
		}
		if e = validateDispatchEvidence(tx, d.Input, false); e != nil {
			return e
		}
		cas := (len(cardRevision) == 0 || s.Revision == cardRevision[0]) && d.Revision == expected
		next, ok := v.next(attempt(cas, true, dispatchBefore(d)))
		if !ok {
			return dispatchRefusal(id, d, s, expected, cardRevision...)
		}
		d.State = dispatchStates[next.Phase]
		d.Revision++
		d.Attempts++
		return putDispatch(tx, d)
	}, extensions...)
	return
}

// ReauthorizeDispatch fences the previous executor on an explicitly authorized
// takeover. Old receipts remain immutable in their epoch-specific paths.
// Accepted work needs fresh stopped evidence and gets a new acceptance deadline.
// Pending work retains its current deadline.
func ReauthorizeDispatchWithTransaction(root, task, id string, expected uint64, stopped []WrapUpExitEvidence, extensions ...TransactionExtension) (d Dispatch, err error) {
	err = WithTransaction(root, LockScope{Tasks: []string{task}}, func(tx *Transaction) error {
		defer func() { tx.SetOperationResult(d) }()
		var e error
		d, e = readDispatch(tx, task, id)
		if e != nil {
			return e
		}
		s, e := tx.Snapshot(task)
		if e != nil {
			return e
		}
		v := projectDispatch(s, &d)
		round, epoch := v.pair(d.Authorization)
		reauthorize := func(cycle, fresh, before bool) dispatchkernel.Reauthorize {
			return dispatchkernel.Reauthorize{AuthRound: round, AuthEpoch: epoch, Cas: d.Revision == expected,
				Room: d.Authorization.Epoch != ^uint64(0), Cycle: cycle, Fresh: fresh, Before: before}
		}
		// The first check holds the grant too: a wrap-up grant is never upgraded to
		// full execution, and it returns the same error as the other refusals.
		if !v.allows(v.state, reauthorize(true, true, true)) {
			return dispatchRefusal(id, d, s, expected)
		}
		cycleErr := requireDispatchCycle(d, s)
		if !v.allows(v.state, reauthorize(cycleErr == nil, true, true)) {
			return cycleErr
		}
		now := time.Now().UTC()
		execution := DispatchExecution{Epoch: d.Authorization.Epoch + 1, IssuedAt: now, ConfirmBy: d.AcceptBefore()}
		fresh := len(stopped) == 1 && stopped[0].Outcome == "stopped" && validDispatchExit(s, stopped[0], now)
		if _, ok := v.next(reauthorize(true, fresh, now.Before(execution.ConfirmBy))); !ok {
			if d.State == DispatchAccepted {
				return dispatchEvidenceError("fresh confirmed exit required")
			}
			return dispatchRefusal(id, d, s, expected)
		}
		if d.State == DispatchAccepted {
			execution.Exit = &stopped[0]
			execution.ConfirmBy = now.Add(120 * time.Second)
		}
		b, _ := json.Marshal(d)
		if e = tx.Put(task, dispatchPath(id, "execution-"+strconv.FormatUint(d.Authorization.Epoch, 10)), string(b)+"\n"); e != nil {
			return e
		}
		d.Execution = &execution
		d.Authorization.Epoch++
		d.Revision++
		d.State = DispatchPrepared
		d.Accepted = nil
		d.Completed = nil
		d.Attempts = 0
		text, e := setMetadata(s.Text, "EXECUTION_EPOCH", strconv.FormatUint(d.Authorization.Epoch, 10))
		if e != nil {
			return e
		}
		if e = tx.Put(task, "spec.md", text); e != nil {
			return e
		}
		if e = tx.Put(task, dispatchPath(id, "execution-"+strconv.FormatUint(d.Authorization.Epoch, 10)), reviewJSON(d)); e != nil {
			return e
		}
		return putDispatch(tx, d)
	}, extensions...)
	return
}
