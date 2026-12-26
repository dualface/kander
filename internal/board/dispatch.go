package board

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type DispatchState string

const (
	DispatchPrepared  DispatchState = "prepared"
	DispatchUnknown   DispatchState = "delivery-unknown"
	DispatchAccepted  DispatchState = "accepted"
	DispatchCompleted DispatchState = "completed"
	DispatchFailed    DispatchState = "failed"
	DispatchCancelled DispatchState = "cancelled"
)

func DispatchInProgress(state DispatchState) bool {
	return ((state == DispatchPrepared) || (state == DispatchUnknown) || (state == DispatchAccepted))
}

type ArtifactReference struct {
	TaskID string `json:"task_id"`
	Path   string `json:"path"`
}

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

type ExecutionAuthorization struct {
	DispatchID string `json:"dispatch_id"`
	Epoch      uint64 `json:"epoch"`
}

type DispatchReceipt struct {
	At             time.Time          `json:"at"`
	CardRevision   uint64             `json:"card_revision"`
	State          string             `json:"state"`
	DeliveryCommit string             `json:"delivery_commit,omitempty"`
	Disposition    *ArtifactReference `json:"disposition,omitempty"`
}

type Dispatch struct {
	Execution       *DispatchExecution `json:"execution,omitempty"`
	WrapUpAuthority *WrapUpAuthority   `json:"wrap_up_authority,omitempty"`
	Schema          int                `json:"schema"`
	Input           DispatchInput      `json:"intent"`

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
	if !((in.Kind == "fix") || (in.Kind == "sync") || (in.Kind == "wrap-up")) || !((validDispatchID(in.ID)) && (taskIDRe.MatchString(in.TaskID)) && (strings.TrimSpace(in.Message) != "") && (utf8.ValidString(in.Message)) && (dispatchCommitPattern.MatchString(in.Base))) {
		return dispatchError(in.ID)
	}
	for _, ref := range in.References {
		if !validReference(ref) {
			return dispatchError(in.ID)
		}
	}
	return nil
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
	if !(((d.Schema == 1) || (d.Schema == dispatchSchema)) && (!(d.Schema == dispatchSchema) || (d.Cycle != ""))) || !((original.Cycle == d.Cycle) && (original.PreviousID == d.PreviousID) && (d.Input.TaskID == task) && (d.Input.ID == id) && (validateDispatchInput(d.Input) == nil)) || !((d.MessageHash == messageHash(d.Input.Message)) && (reflect.DeepEqual(original.Input, d.Input)) && (original.MessageHash == d.MessageHash)) || !((d.Authorization.DispatchID == id) && (d.Authorization.Epoch != 0) && (d.Revision != 0) && (!d.Input.CreatedAt.IsZero()) && (d.Input.ConfirmBy.After(d.Input.CreatedAt))) {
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
	if !((!(d.State == DispatchAccepted) && !(d.State == DispatchCompleted) || (d.Accepted != nil)) && (!(d.State == DispatchCompleted) || (d.Completed != nil))) {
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

func (r *ReadTx) ReadDispatchFull(task, id string) (d Dispatch, err error) {
	err = r.runBoardReadTx(func(tx *Transaction) error { var e error; d, e = readDispatch(tx, task, id); return e })
	return
}
