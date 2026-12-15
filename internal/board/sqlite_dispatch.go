package board

import (
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/statemachine/completionevidence"
	"github.com/dualface/kander/v2/internal/statemachine/coordinatorevidence"
	dispatchkernel "github.com/dualface/kander/v2/internal/statemachine/dispatch"
	"github.com/dualface/kander/v2/internal/workflow"
)

func (r *ReadTx) ReadDispatch(taskID, dispatchID string) (Dispatch, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return Dispatch{}, err
	}
	if !validDispatchID(dispatchID) {
		return Dispatch{}, dispatchError(dispatchID)
	}
	raw, found, err := r.ReadDocument(id, dispatchPath(dispatchID, "state"))
	if err != nil {
		return Dispatch{}, err
	}
	if !found {
		return Dispatch{}, dispatchError(dispatchID)
	}
	var d Dispatch
	if err := json.Unmarshal(raw, &d); err != nil {
		return Dispatch{}, dispatchError(dispatchID)
	}
	intentRaw, found, err := r.ReadDocument(id, dispatchPath(dispatchID, "intent"))
	if err != nil {
		return Dispatch{}, err
	}
	if !found {
		return Dispatch{}, dispatchError(dispatchID)
	}
	var original Dispatch
	if err := json.Unmarshal(intentRaw, &original); err != nil {
		return Dispatch{}, dispatchError(dispatchID)
	}
	if !workflow.CoordinatorAllows(coordinatorevidence.DispatchSchema{
		Legacy:  d.Schema == 1,
		Current: d.Schema == dispatchSchema,
		Cycle:   d.Cycle != "",
	}) || !workflow.CoordinatorAllows(coordinatorevidence.DispatchSubject{
		SameCycle: original.Cycle == d.Cycle,
		Previous:  original.PreviousID == d.PreviousID,
		Member:    d.Input.TaskID == id,
		Round:     d.Input.ID == dispatchID,
		Input:     validateDispatchInput(d.Input) == nil,
	}) || !workflow.CoordinatorAllows(coordinatorevidence.ImmutableIntent{
		Hash:         d.MessageHash == messageHash(d.Input.Message),
		Input:        reflect.DeepEqual(original.Input, d.Input),
		OriginalHash: original.MessageHash == d.MessageHash,
	}) || !workflow.CoordinatorAllows(coordinatorevidence.RoundGrant{
		Round:    d.Authorization.DispatchID == dispatchID,
		Epoch:    d.Authorization.Epoch != 0,
		Revision: d.Revision != 0,
		Created:  !d.Input.CreatedAt.IsZero(),
		Deadline: d.Input.ConfirmBy.After(d.Input.CreatedAt),
	}) {
		return Dispatch{}, dispatchError(dispatchID)
	}
	switch d.State {
	case DispatchPrepared, DispatchUnknown, DispatchAccepted, DispatchCompleted, DispatchFailed, DispatchCancelled:
	default:
		return Dispatch{}, dispatchError(dispatchID)
	}
	for name, receipt := range map[string]*DispatchReceipt{"accepted": d.Accepted, "completed": d.Completed} {
		if receipt == nil {
			continue
		}
		receiptRaw, found, err := r.ReadDocument(id, dispatchPath(dispatchID, name+"-"+strconv.FormatUint(d.Authorization.Epoch, 10)))
		if err != nil {
			return Dispatch{}, err
		}
		if !found {
			return Dispatch{}, dispatchError(dispatchID)
		}
		var stored DispatchReceipt
		if json.Unmarshal(receiptRaw, &stored) != nil || !reflect.DeepEqual(stored, *receipt) {
			return Dispatch{}, dispatchError(dispatchID)
		}
	}
	if !workflow.CoordinatorAllows(coordinatorevidence.StateReceipts{
		Accepted:         d.State == DispatchAccepted,
		Completed:        d.State == DispatchCompleted,
		AcceptedReceipt:  d.Accepted != nil,
		CompletedReceipt: d.Completed != nil,
	}) {
		return Dispatch{}, dispatchError(dispatchID)
	}
	if err := r.validateDispatchExecutionTx(d); err != nil {
		return Dispatch{}, err
	}
	if err := r.validateWrapUpAuthorityTx(d); err != nil {
		return Dispatch{}, err
	}
	if err := r.validateDispatchReleaseTx(d); err != nil {
		return Dispatch{}, err
	}
	if err := r.validateDispatchSettlementTx(d); err != nil {
		return Dispatch{}, err
	}
	return d, nil
}

func (r *ReadTx) validateDispatchExecutionTx(d Dispatch) error {
	e := d.Execution
	if e == nil {
		return nil
	}
	if !workflow.CoordinatorAllows(coordinatorevidence.ExecutionDeadline{
		WrapGrant: d.WrapUpAuthority != nil,
		SameEpoch: e.Epoch == d.Authorization.Epoch,
		Issued:    !e.IssuedAt.IsZero(),
		Deadline:  e.ConfirmBy.After(e.IssuedAt),
	}) {
		return dispatchEvidenceError("execution deadline binding")
	}
	raw, found, err := r.ReadDocument(d.Input.TaskID, dispatchPath(d.Input.ID, "execution-"+strconv.FormatUint(e.Epoch, 10)))
	if err != nil {
		return err
	}
	if !found {
		return dispatchEvidenceError("execution original mismatch")
	}
	var original Dispatch
	decoded := json.Unmarshal(raw, &original) == nil
	if !workflow.CoordinatorAllows(coordinatorevidence.ExecutionOriginal{
		Decoded:       decoded,
		Authorization: original.Authorization == d.Authorization,
		Input:         reflect.DeepEqual(original.Input, d.Input),
		Execution:     reflect.DeepEqual(original.Execution, e),
	}) {
		return dispatchEvidenceError("execution original mismatch")
	}
	return nil
}

func (r *ReadTx) validateWrapUpAuthorityTx(d Dispatch) error {
	a := d.WrapUpAuthority
	if a == nil {
		return nil
	}
	if !workflow.CompletionAllows(completionevidence.AuthorityRound{
		Wrap:  d.Input.Kind == "wrap-up",
		Epoch: a.Epoch == d.Authorization.Epoch,
		Round: a.Previous.DispatchID == d.Input.ID,
		Room:  a.Previous.Epoch != ^uint64(0),
		Next:  a.Previous.Epoch+1 == a.Epoch,
	}) || !workflow.CompletionAllows(completionevidence.AuthorityStamp{
		Author:    a.Author != "",
		Reason:    a.Reason != "",
		Issued:    !a.IssuedAt.IsZero(),
		ConfirmBy: a.ConfirmBy.After(a.IssuedAt),
	}) {
		return dispatchEvidenceError("wrap-up authority binding")
	}
	raw, found, err := r.ReadDocument(d.Input.TaskID, dispatchPath(d.Input.ID, "wrap-up-authority-"+strconv.FormatUint(a.Epoch, 10)))
	if err != nil {
		return err
	}
	if !found || string(raw) != reviewJSON(a) {
		return dispatchEvidenceError("wrap-up authority original mismatch")
	}
	prevRaw, found, err := r.ReadDocument(d.Input.TaskID, dispatchPath(d.Input.ID, "execution-"+strconv.FormatUint(a.Previous.Epoch, 10)))
	if err != nil {
		return err
	}
	if !found {
		return dispatchEvidenceError("isolated epoch original mismatch")
	}
	var previous Dispatch
	decoded := json.Unmarshal(prevRaw, &previous) == nil
	if !workflow.CompletionAllows(completionevidence.EpochRecord{
		Decoded:       decoded,
		Authorization: previous.Authorization == a.Previous,
		Input:         reflect.DeepEqual(previous.Input, d.Input),
	}) {
		return dispatchEvidenceError("isolated epoch original mismatch")
	}
	return nil
}

func (r *ReadTx) validateDispatchReleaseTx(d Dispatch) error {
	rel := d.Release
	if rel == nil {
		return nil
	}
	t := rel.Termination
	if d.Cycle != "" && rel.Cycle != d.Cycle || (d.State != DispatchFailed && d.State != DispatchCancelled) || t.State != d.State || t.Authorization != d.Authorization || t.Reason != d.Reason || rel.Cycle == "" || rel.CardRevision == 0 || rel.At == "" || (!rel.Legacy && (t.Revision != d.Revision || t.Decision != rel.Decision)) || (rel.Legacy && (strings.TrimSpace(rel.Decision) == "" || t.Revision+1 != d.Revision)) {
		return dispatchError(d.Input.ID)
	}
	raw, found, err := r.ReadDocument(d.Input.TaskID, dispatchPath(d.Input.ID, "release"))
	if err != nil {
		return err
	}
	if !found {
		return dispatchError(d.Input.ID)
	}
	var stored DispatchRelease
	if DecodeReviewJSON(raw, &stored) != nil || !reflect.DeepEqual(stored, *rel) {
		return dispatchError(d.Input.ID)
	}
	if !rel.Legacy {
		termRaw, found, err := r.ReadDocument(d.Input.TaskID, dispatchPath(d.Input.ID, "termination"))
		if err != nil {
			return err
		}
		if !found {
			return dispatchError(d.Input.ID)
		}
		var original DispatchTermination
		if DecodeReviewJSON(termRaw, &original) != nil || original != t {
			return dispatchError(d.Input.ID)
		}
	}
	return nil
}

func (r *ReadTx) validateDispatchSettlementTx(d Dispatch) error {
	s := d.Settlement
	if s == nil {
		return nil
	}
	if d.State != DispatchCompleted || s.Authorization != d.Authorization || s.Cycle == "" || d.Cycle != "" && s.Cycle != d.Cycle || s.CardRevision == 0 || s.At == "" {
		return dispatchError(d.Input.ID)
	}
	raw, found, err := r.ReadDocument(d.Input.TaskID, dispatchPath(d.Input.ID, "settlement"))
	if err != nil {
		return err
	}
	if !found {
		return dispatchError(d.Input.ID)
	}
	var stored DispatchSettlement
	if DecodeReviewJSON(raw, &stored) != nil || !reflect.DeepEqual(stored, *s) {
		return dispatchError(d.Input.ID)
	}
	return nil
}

func (r *ReadTx) verifyCardReleaseTx(s Snapshot, rel DispatchRelease) error {
	d, err := r.ReadDispatch(s.Entry.TaskID, rel.Termination.Authorization.DispatchID)
	if err != nil {
		return err
	}
	if d.Release == nil || !reflect.DeepEqual(*d.Release, rel) || rel.CardRevision > s.Revision {
		return dispatchError(d.Input.ID)
	}
	return nil
}

func (r *ReadTx) ListDispatches(taskID string) ([]Dispatch, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return nil, err
	}
	docs, err := r.ListDocuments(id)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var ids []string
	for _, p := range docs {
		if !strings.HasPrefix(p, "dispatches/") {
			continue
		}
		rest := strings.TrimPrefix(p, "dispatches/")
		dispID, _, ok := strings.Cut(rest, "/")
		if !ok || dispID == "" || seen[dispID] {
			continue
		}
		seen[dispID] = true
		ids = append(ids, dispID)
	}
	slices.Sort(ids)
	out := make([]Dispatch, 0, len(ids))
	for _, dispID := range ids {
		d, err := r.ReadDispatch(id, dispID)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

func (r *ReadTx) dispatchRoundsTx(taskID string) ([]Dispatch, error) {
	all, err := r.ListDispatches(taskID)
	if err != nil || len(all) == 0 {
		return all, err
	}
	var legacy, linked []Dispatch
	for _, d := range all {
		if d.Schema == 1 {
			legacy = append(legacy, d)
		} else {
			linked = append(linked, d)
		}
	}
	ordered, err := orderLegacyDispatches(taskID, legacy)
	if err != nil {
		return nil, err
	}
	tail := ""
	if len(ordered) > 0 {
		tail = ordered[len(ordered)-1].Input.ID
	}
	for len(linked) > 0 {
		at := slices.IndexFunc(linked, func(d Dispatch) bool { return d.PreviousID == tail })
		if at < 0 {
			return nil, coordinatorError("dispatch chain broken: " + taskID)
		}
		ordered = append(ordered, linked[at])
		tail = linked[at].Input.ID
		linked = slices.Delete(linked, at, at+1)
	}
	return ordered, nil
}

func (tx *Tx) putDispatchTx(d Dispatch) error {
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
	if !input.CreatedAt.IsZero() {
		input.CreatedAt = input.CreatedAt.UTC()
	}
	if !input.ConfirmBy.IsZero() {
		input.ConfirmBy = input.ConfirmBy.UTC()
	}
	if len(input.References) == 0 {
		input.References = nil
	}
	if err := validateDispatchInput(input); err != nil {
		return Dispatch{}, err
	}
	if input.Evidence.Fix != nil {
		fix := *input.Evidence.Fix
		fix.Findings = append([]DispatchFindingReference(nil), fix.Findings...)
		fix.Authors = append([]DispatchAuthorReference(nil), fix.Authors...)
		input.Evidence.Fix = &fix
	}
	if err := tx.refuseBlockedWrapUpTx(input); err != nil {
		return Dispatch{}, err
	}
	registered, exists, err := tx.ReadGroupDocument(dispatchRegistry, input.ID+".json")
	if err != nil {
		return Dispatch{}, err
	}
	if exists {
		var old DispatchInput
		if !dispatchRetryAllowed(json.Unmarshal(registered, &old) == nil && sameDispatchInput(input, old)) {
			return Dispatch{}, dispatchError(input.ID)
		}
		return tx.ReadDispatch(input.TaskID, input.ID)
	}
	if err := tx.validateDispatchEvidenceTx(input, true); err != nil {
		return Dispatch{}, err
	}
	s, err := tx.Snapshot(id)
	if err != nil {
		return Dispatch{}, err
	}
	if err := requireNotArchived(s); err != nil {
		return Dispatch{}, err
	}
	prepare := func(free, room bool) dispatchkernel.Prepare {
		return dispatchkernel.Prepare{
			Kind: kernelDispatchKinds[input.Kind],
			Col:  kernelDispatchCol(s.Entry.State),
			Free: free,
			Room: room,
		}
	}
	empty := emptyDispatchView()
	if !empty.allows(empty.state, prepare(true, true)) {
		return Dispatch{}, dispatchError(input.ID)
	}
	ledger, err := tx.readExecutionLedgerTx(s)
	if err != nil {
		return Dispatch{}, err
	}
	unfinished := ledger.current != nil && ledger.current.StartUnfinished()
	if !empty.allows(empty.state, prepare(!unfinished, true)) {
		return Dispatch{}, kanbanError("board.dispatch_start_unfinished", input.TaskID, ledger.current.Status)
	}
	current := authFrom(s.Text)
	var previous *Dispatch
	if current.DispatchID != "" {
		p, err := tx.ReadDispatch(id, current.DispatchID)
		if err != nil {
			return Dispatch{}, err
		}
		previous = &p
	}
	v := projectDispatch(s, previous)
	created, ok := v.next(prepare(true, current.Epoch != ^uint64(0)))
	if !ok {
		return Dispatch{}, dispatchError(input.ID)
	}
	if input.CreatedAt.IsZero() {
		input.CreatedAt = tx.now.UTC()
	}
	if input.ConfirmBy.IsZero() {
		input.ConfirmBy = input.CreatedAt.Add(120 * time.Second)
	}
	if !input.ConfirmBy.After(input.CreatedAt) {
		return Dispatch{}, dispatchError(input.ID)
	}
	rounds, err := tx.dispatchRoundsTx(id)
	if err != nil {
		return Dispatch{}, err
	}
	d := Dispatch{
		Schema:        dispatchSchema,
		Input:         input,
		Cycle:         planCycle(s),
		MessageHash:   messageHash(input.Message),
		Authorization: ExecutionAuthorization{DispatchID: input.ID, Epoch: v.real(created.Epoch)},
		Revision:      1,
		State:         DispatchPrepared,
	}
	if len(rounds) > 0 {
		d.PreviousID = rounds[len(rounds)-1].Input.ID
	}
	updated, err := bindDispatchMetadata(s.Text, d.Authorization)
	if err != nil {
		return Dispatch{}, err
	}
	regBytes, err := json.Marshal(input)
	if err != nil {
		return Dispatch{}, err
	}
	if err := tx.PutGroupDocument(dispatchRegistry, input.ID+".json", append(regBytes, '\n')); err != nil {
		return Dispatch{}, err
	}
	if w := input.Evidence.WrapUp; w != nil {
		if err := tx.PutDocumentNoBump(id, w.Artifact.Path, []byte(reviewJSON(w.Git))); err != nil {
			return Dispatch{}, err
		}
	}
	originalBytes, err := json.Marshal(d)
	if err != nil {
		return Dispatch{}, err
	}
	if err := tx.PutDocumentNoBump(id, dispatchPath(input.ID, "intent"), append(originalBytes, '\n')); err != nil {
		return Dispatch{}, err
	}
	if err := tx.putDispatchTx(d); err != nil {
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

func (tx *Tx) dispatchBeforeTx(d Dispatch) bool {
	return tx.now.Before(d.AcceptBefore())
}

func (tx *Tx) EndDispatch(taskID, dispatchID string, expectedRevision uint64, state DispatchState, reason, decision string) (Dispatch, error) {
	if (state != DispatchFailed && state != DispatchCancelled) || strings.TrimSpace(reason) == "" || !utf8.ValidString(reason) || !utf8.ValidString(decision) {
		return Dispatch{}, dispatchError(dispatchID)
	}
	d, err := tx.ReadDispatch(taskID, dispatchID)
	if err != nil {
		return Dispatch{}, err
	}
	s, err := tx.Snapshot(taskID)
	if err != nil {
		return Dispatch{}, err
	}
	legacy := d.State == DispatchFailed || d.State == DispatchCancelled
	decided := strings.TrimSpace(decision) != ""
	v := projectDispatch(s, &d)
	round, epoch := v.pair(d.Authorization)
	end := func(cycle, decided, toFailed bool) dispatchkernel.End {
		return dispatchkernel.End{
			AuthRound: round,
			AuthEpoch: epoch,
			Cas:       d.Revision == expectedRevision,
			Room:      d.Revision != ^uint64(0),
			Cycle:     cycle,
			Decided:   decided,
			ToFailed:  toFailed,
		}
	}
	matching := state == DispatchFailed
	if legacy {
		matching = d.State == DispatchFailed
	}
	if !v.allows(v.state, end(true, true, matching)) {
		return Dispatch{}, dispatchRefusal(dispatchID, d, s, expectedRevision)
	}
	cycleErr := requireDispatchCycle(d, s)
	if !v.allows(v.state, end(cycleErr == nil, true, matching)) {
		return Dispatch{}, cycleErr
	}
	next, ok := v.next(end(true, decided, state == DispatchFailed))
	if !ok {
		if d.State == DispatchAccepted {
			return Dispatch{}, kanbanError("board.dispatch_end_decision_required", dispatchID)
		}
		return Dispatch{}, dispatchRefusal(dispatchID, d, s, expectedRevision)
	}
	terminal := DispatchTermination{
		Authorization: d.Authorization,
		State:         d.State,
		Revision:      d.Revision,
		Reason:        d.Reason,
	}
	d.Revision++
	if !legacy {
		d.State, d.Reason = dispatchStates[next.Phase], reason
		terminal = DispatchTermination{
			Authorization: d.Authorization,
			State:         state,
			Revision:      d.Revision,
			Reason:        reason,
			Decision:      decision,
		}
		if err := tx.PutDocumentNoBump(s.Entry.TaskID, dispatchPath(d.Input.ID, "termination"), []byte(reviewJSON(terminal))); err != nil {
			return Dispatch{}, err
		}
	}
	release := DispatchRelease{
		Termination:  terminal,
		Cycle:        planCycle(s),
		CardRevision: s.Revision + 1,
		Decision:     decision,
		At:           tx.nowText(),
		Legacy:       legacy,
	}
	d.Release = &release
	if err := tx.PutDocumentNoBump(s.Entry.TaskID, dispatchPath(d.Input.ID, "release"), []byte(reviewJSON(release))); err != nil {
		return Dispatch{}, err
	}
	if err := tx.putDispatchTx(d); err != nil {
		return Dispatch{}, err
	}
	cleared, err := clearDispatchBinding(s.Text)
	if err != nil {
		return Dispatch{}, err
	}
	cleared = appendLifecycleRecord(cleared, "DISPATCHES", lifecycleJSON(release))
	if err := tx.PutDocument(s.Entry.TaskID, "spec.md", []byte(cleared)); err != nil {
		return Dispatch{}, err
	}
	return d, nil
}

func (tx *Tx) stageDispatchSettlementTx(s Snapshot, d Dispatch, decision string) (Dispatch, error) {
	if d.Completed == nil || !workflow.CoordinatorAllows(coordinatorevidence.CompletionRecord{
		Commit: true,
		Valid:  dispatchCommitPattern.MatchString(d.Completed.DeliveryCommit),
		Review: d.Completed.State == "review",
		Done:   d.Completed.State == "done",
	}) {
		return Dispatch{}, dispatchError(d.Input.ID)
	}
	settlement := DispatchSettlement{
		Authorization: d.Authorization,
		Cycle:         planCycle(s),
		CardRevision:  s.Revision + 1,
		Decision:      decision,
		At:            tx.nowText(),
	}
	d.Settlement = &settlement
	d.Revision++
	if err := tx.PutDocumentNoBump(s.Entry.TaskID, dispatchPath(d.Input.ID, "settlement"), []byte(reviewJSON(settlement))); err != nil {
		return Dispatch{}, err
	}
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
	s, err := tx.Snapshot(taskID)
	if err != nil {
		return Dispatch{}, err
	}
	v := projectDispatch(s, &d)
	round, epoch := v.pair(d.Authorization)
	settle := dispatchkernel.Settle{
		AuthRound: round,
		AuthEpoch: epoch,
		Cas:       d.Revision == expectedRevision,
		Col:       kernelDispatchCol(s.Entry.State),
		Cycle:     true,
	}
	if !v.allows(v.state, settle) {
		return Dispatch{}, dispatchRefusal(dispatchID, d, s, expectedRevision)
	}
	cycleErr := requireDispatchCycle(d, s)
	settle.Cycle = cycleErr == nil
	if _, ok := v.next(settle); !ok {
		return Dispatch{}, cycleErr
	}
	d, err = tx.stageDispatchSettlementTx(s, d, "")
	if err != nil {
		return Dispatch{}, err
	}
	cleared, err := clearDispatchBinding(s.Text)
	if err != nil {
		return Dispatch{}, err
	}
	if err := tx.PutDocument(s.Entry.TaskID, "spec.md", []byte(cleared)); err != nil {
		return Dispatch{}, err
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
	if err := tx.PutDocumentNoBump(d.Input.TaskID, dispatchPath(d.Input.ID, "wrap-up-authority-"+strconv.FormatUint(auth.Epoch, 10)), []byte(reviewJSON(&auth))); err != nil {
		return Dispatch{}, err
	}
	if err := tx.putDispatchTx(d); err != nil {
		return Dispatch{}, err
	}
	return d, nil
}

func (tx *Tx) ReauthorizeDispatch(taskID, dispatchID string, expectedRevision uint64, stopped ...WrapUpExitEvidence) (Dispatch, error) {
	d, err := tx.ReadDispatch(taskID, dispatchID)
	if err != nil {
		return Dispatch{}, err
	}
	s, err := tx.Snapshot(taskID)
	if err != nil {
		return Dispatch{}, err
	}
	v := projectDispatch(s, &d)
	round, epoch := v.pair(d.Authorization)
	reauthorize := func(cycle, fresh, before bool) dispatchkernel.Reauthorize {
		return dispatchkernel.Reauthorize{
			AuthRound: round,
			AuthEpoch: epoch,
			Cas:       d.Revision == expectedRevision,
			Room:      d.Authorization.Epoch != ^uint64(0),
			Cycle:     cycle,
			Fresh:     fresh,
			Before:    before,
		}
	}
	if !v.allows(v.state, reauthorize(true, true, true)) {
		return Dispatch{}, dispatchRefusal(dispatchID, d, s, expectedRevision)
	}
	cycleErr := requireDispatchCycle(d, s)
	if !v.allows(v.state, reauthorize(cycleErr == nil, true, true)) {
		return Dispatch{}, cycleErr
	}
	now := tx.now.UTC()
	execution := DispatchExecution{
		Epoch:     d.Authorization.Epoch + 1,
		IssuedAt:  now,
		ConfirmBy: d.AcceptBefore(),
	}
	fresh := len(stopped) == 1 && stopped[0].Outcome == "stopped" && validDispatchExit(s, stopped[0], now)
	if _, ok := v.next(reauthorize(true, fresh, now.Before(execution.ConfirmBy))); !ok {
		if d.State == DispatchAccepted {
			return Dispatch{}, dispatchEvidenceError("fresh confirmed exit required")
		}
		return Dispatch{}, dispatchRefusal(dispatchID, d, s, expectedRevision)
	}
	if d.State == DispatchAccepted {
		exitCopy := stopped[0]
		execution.Exit = &exitCopy
		execution.ConfirmBy = now.Add(120 * time.Second)
	}
	if err := tx.archiveDispatchEpochTx(d); err != nil {
		return Dispatch{}, err
	}
	d.Execution = &execution
	d.Authorization.Epoch++
	d.Revision++
	d.State = DispatchPrepared
	d.Accepted = nil
	d.Completed = nil
	d.Attempts = 0
	updated, err := bindDispatchMetadata(s.Text, d.Authorization)
	if err != nil {
		return Dispatch{}, err
	}
	if err := tx.PutDocument(s.Entry.TaskID, "spec.md", []byte(updated)); err != nil {
		return Dispatch{}, err
	}
	if err := tx.PutDocumentNoBump(d.Input.TaskID, dispatchPath(d.Input.ID, "execution-"+strconv.FormatUint(d.Authorization.Epoch, 10)), []byte(reviewJSON(d))); err != nil {
		return Dispatch{}, err
	}
	if err := tx.putDispatchTx(d); err != nil {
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
	d, err := tx.ReadDispatch(s.Entry.TaskID, auth.DispatchID)
	if err != nil {
		return err
	}
	v = projectDispatch(s, &d)
	if _, ok := v.next(dispatchkernel.Exec{AuthRound: round, AuthEpoch: epoch, Rec: d.Authorization == auth, Before: tx.dispatchBeforeTx(d), Author: authorWrite}); !ok {
		return dispatchError(auth.DispatchID)
	}
	return nil
}

func (tx *Tx) validateWrapUpUpdateTx(s Snapshot, o UpdateOptions) error {
	v := projectDispatch(s, nil)
	if !v.state.Bound {
		return nil
	}
	d, err := tx.ReadDispatch(s.Entry.TaskID, v.binding.DispatchID)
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

func (tx *Tx) stageDispatchMoveTx(s Snapshot, target string, o MoveOptions) (replayed, settled bool, err error) {
	a := o.Authorization
	if target == "archived" || target == "trash" {
		settled, err = tx.stageDispatchTerminationTx(s, o)
		return false, settled, err
	}
	if a.DispatchID != "" && (o.Reason != "" || o.Decision != "" || o.DuplicateOf != "" || target != "done" && o.Result != "" || target == "done" && o.Result != "completed") {
		return false, false, dispatchError(a.DispatchID)
	}
	if authFrom(s.Text) == (ExecutionAuthorization{}) && a == (ExecutionAuthorization{}) {
		if o.DeliveryCommit != "" || o.Disposition != nil {
			return false, false, dispatchError(a.DispatchID)
		}
		return false, false, nil
	}
	v := projectDispatch(s, nil)
	round, epoch := v.pair(a)
	accept := func(rec, cycle, before bool) dispatchkernel.Accept {
		return dispatchkernel.Accept{AuthRound: round, AuthEpoch: epoch, Rec: rec, Cycle: cycle, Before: before}
	}
	fence := v.state
	fence.Phase = dispatchkernel.PhaseAccepted
	if o.Owner != "" || !v.allows(fence, accept(true, true, true)) {
		return false, false, dispatchError(a.DispatchID)
	}
	d, err := tx.ReadDispatch(s.Entry.TaskID, a.DispatchID)
	if err != nil {
		return false, false, err
	}
	v = projectDispatch(s, &d)
	probe := v.permissive(a, dispatchkernel.PhaseAccepted, v.state.Kind)
	if !v.allows(probe, accept(d.Authorization == a, true, true)) {
		return false, false, dispatchError(a.DispatchID)
	}
	cycleErr := requireDispatchCycle(d, s)
	if !v.allows(probe, accept(true, cycleErr == nil, true)) {
		return false, false, cycleErr
	}
	var name string
	receipt := DispatchReceipt{
		At:             tx.now,
		CardRevision:   s.Revision + 1,
		State:          target,
		DeliveryCommit: o.DeliveryCommit,
		Disposition:    o.Disposition,
	}
	switch target {
	case "working":
		if o.DeliveryCommit != "" || o.Disposition != nil {
			return false, false, dispatchError(a.DispatchID)
		}
		next, ok := v.next(accept(true, true, tx.dispatchBeforeTx(d)))
		if !ok {
			return false, false, dispatchError(a.DispatchID)
		}
		if next.Phase == v.state.Phase {
			return true, false, nil
		}
		d.State = dispatchStates[next.Phase]
		d.Accepted = &receipt
		name = "accepted"
	case "review", "done":
		complete := func(disp, same bool, col dispatchkernel.Col, commit bool) dispatchkernel.Complete {
			return dispatchkernel.Complete{
				AuthRound: round,
				AuthEpoch: epoch,
				Rec:       true,
				Cycle:     true,
				ToDone:    target == "done",
				Commit:    commit,
				Evidence:  true,
				Disp:      disp,
				Same:      same,
				Col:       col,
			}
		}
		commit := dispatchCommitPattern.MatchString(o.DeliveryCommit)
		if !v.allows(probe, complete(true, true, dispatchkernel.ColWorking, commit)) {
			return false, false, dispatchError(a.DispatchID)
		}
		if w := d.Input.Evidence.WrapUp; w != nil {
			if err := tx.validateDispatchWrapUpTx(d.Input, true, false); err != nil {
				return false, false, err
			}
			if err := wrapUpCompletionError(w.Git.SourceCommit, o); err != nil {
				return false, false, err
			}
		}
		disp := o.Disposition == nil || validReference(*o.Disposition) && o.Disposition.TaskID == s.Entry.TaskID
		if !v.allows(probe, complete(disp, true, dispatchkernel.ColWorking, commit)) {
			return false, false, dispatchError(a.DispatchID)
		}
		if o.Disposition != nil {
			if _, found, err := tx.ReadDocument(s.Entry.TaskID, o.Disposition.Path); err != nil {
				return false, false, err
			} else if !found {
				return false, false, dispatchError(a.DispatchID)
			}
		}
		old := d.Completed
		same := old != nil && old.State == target && old.DeliveryCommit == o.DeliveryCommit && reflect.DeepEqual(old.Disposition, o.Disposition)
		next, ok := v.next(complete(true, same, kernelDispatchCol(s.Entry.State), commit))
		if !ok {
			return false, false, dispatchError(a.DispatchID)
		}
		if next.Phase == v.state.Phase {
			return true, false, nil
		}
		d.State = dispatchStates[next.Phase]
		d.Completed = &receipt
		name = "completed"
	default:
		return false, false, dispatchError(a.DispatchID)
	}
	d.Revision++
	raw, err := json.Marshal(receipt)
	if err != nil {
		return false, false, err
	}
	if err := tx.PutDocumentNoBump(s.Entry.TaskID, dispatchPath(a.DispatchID, name+"-"+strconv.FormatUint(a.Epoch, 10)), append(raw, '\n')); err != nil {
		return false, false, err
	}
	return false, false, tx.putDispatchTx(d)
}

func (tx *Tx) stageDispatchTerminationTx(s Snapshot, o MoveOptions) (settled bool, err error) {
	current := authFrom(s.Text)
	if current.DispatchID == "" {
		return false, nil
	}
	v := projectDispatch(s, nil)
	cancel := func(cycle bool) dispatchkernel.Cancel {
		authOk := o.Authorization == (ExecutionAuthorization{}) || o.Authorization == current
		return dispatchkernel.Cancel{Reasoned: o.Reason != "" && o.Decision != "", AuthOk: authOk, Cycle: cycle}
	}
	open := v.state
	open.Phase = dispatchkernel.PhasePrepared
	if !v.allows(open, cancel(true)) {
		return false, dispatchError(current.DispatchID)
	}
	d, err := tx.ReadDispatch(s.Entry.TaskID, current.DispatchID)
	if err != nil {
		return false, err
	}
	cycleErr := requireDispatchCycle(d, s)
	if !v.allows(open, cancel(cycleErr == nil)) {
		return false, cycleErr
	}
	v = projectDispatch(s, &d)
	if v.state.Phase == dispatchkernel.PhaseCompleted {
		c := cancel(true)
		if _, ok := v.next(dispatchkernel.TerminateSettle{Reasoned: c.Reasoned, AuthOk: c.AuthOk, Cycle: true}); !ok {
			return false, dispatchError(current.DispatchID)
		}
		_, err = tx.stageDispatchSettlementTx(s, d, o.Decision)
		return true, err
	}
	next, ok := v.next(cancel(true))
	if !ok {
		return false, dispatchError(current.DispatchID)
	}
	if next.Phase == v.state.Phase {
		return false, nil
	}
	d.State = dispatchStates[next.Phase]
	d.Reason = o.Reason
	d.Revision++
	return false, tx.putDispatchTx(d)
}
