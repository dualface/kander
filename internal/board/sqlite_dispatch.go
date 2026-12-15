package board

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	dispatchkernel "github.com/dualface/kander/v2/internal/statemachine/dispatch"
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
	if d.Input.TaskID != id || d.Input.ID != dispatchID {
		return Dispatch{}, dispatchError(dispatchID)
	}
	return d, nil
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
	var out []Dispatch
	for _, p := range docs {
		if !strings.HasPrefix(p, "dispatches/") || !strings.HasSuffix(p, "/state.json") {
			continue
		}
		raw, found, err := r.ReadDocument(id, p)
		if err != nil || !found {
			continue
		}
		var d Dispatch
		if json.Unmarshal(raw, &d) != nil {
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
	if d.State == DispatchAccepted && strings.TrimSpace(decision) == "" {
		return Dispatch{}, dispatchError(dispatchID)
	}
	s, err := tx.Snapshot(taskID)
	if err != nil {
		return Dispatch{}, err
	}
	d.State = state
	d.Reason = reason
	term := DispatchTermination{
		Authorization: d.Authorization,
		State:         state,
		Revision:      d.Revision + 1,
		Reason:        reason,
		Decision:      decision,
	}
	d.Release = &DispatchRelease{
		Termination:  term,
		Cycle:        planCycle(s),
		CardRevision: s.Revision,
		Decision:     decision,
		At:           tx.nowText(),
	}
	d.Revision++
	relRaw, err := json.MarshalIndent(d.Release, "", "  ")
	if err != nil {
		return Dispatch{}, err
	}
	if err := tx.PutDocumentNoBump(taskID, dispatchPath(d.Input.ID, "release"), append(relRaw, '\n')); err != nil {
		return Dispatch{}, err
	}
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

func (tx *Tx) SettleDispatch(taskID, dispatchID string, expectedRevision uint64) (Dispatch, error) {
	d, err := tx.ReadDispatch(taskID, dispatchID)
	if err != nil {
		return Dispatch{}, err
	}
	if d.Revision != expectedRevision {
		return Dispatch{}, dispatchError(dispatchID)
	}
	if d.State != DispatchCompleted && d.State != DispatchFailed && d.State != DispatchCancelled {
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
	settlementRaw, err := json.MarshalIndent(d.Settlement, "", "  ")
	if err != nil {
		return Dispatch{}, err
	}
	if err := tx.PutDocumentNoBump(taskID, dispatchPath(d.Input.ID, "settlement"), append(settlementRaw, '\n')); err != nil {
		return Dispatch{}, err
	}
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
	if err := tx.archiveDispatchEpochTx(d); err != nil {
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
	d, err := tx.ReadDispatch(s.Entry.TaskID, auth.DispatchID)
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

func (tx *Tx) stageDispatchMoveTx(s Snapshot, target string, options MoveOptions) (replayed, settled bool, err error) {
	v := projectDispatch(s, nil)
	if !v.state.Bound {
		if options.Authorization != (ExecutionAuthorization{}) {
			return false, false, dispatchError(options.Authorization.DispatchID)
		}
		return false, false, nil
	}
	d, err := tx.ReadDispatch(s.Entry.TaskID, v.binding.DispatchID)
	if err != nil {
		return false, false, err
	}
	v = projectDispatch(s, &d)
	if options.Authorization == (ExecutionAuthorization{}) {
		if target == "archived" || target == "trash" {
			if d.State == DispatchCompleted {
				d.Settlement = &DispatchSettlement{
					Authorization: d.Authorization,
					Cycle:         planCycle(s),
					CardRevision:  s.Revision,
					Decision:      options.Decision,
					At:            tx.nowText(),
				}
				d.Revision++
				raw, err := json.MarshalIndent(d.Settlement, "", "  ")
				if err != nil {
					return false, false, err
				}
				if err := tx.PutDocumentNoBump(s.Entry.TaskID, dispatchPath(d.Input.ID, "settlement"), append(raw, '\n')); err != nil {
					return false, false, err
				}
				if err := tx.putDispatchTx(d); err != nil {
					return false, false, err
				}
				return false, true, nil
			}
			if DispatchInProgress(d.State) {
				d.State = DispatchCancelled
				d.Reason = options.Reason
				d.Release = &DispatchRelease{
					Termination: DispatchTermination{
						Authorization: d.Authorization,
						State:         DispatchCancelled,
						Revision:      d.Revision + 1,
						Reason:        options.Reason,
						Decision:      options.Decision,
					},
					Cycle:        planCycle(s),
					CardRevision: s.Revision,
					Decision:     options.Decision,
					At:           tx.nowText(),
				}
				d.Revision++
				raw, err := json.MarshalIndent(d.Release, "", "  ")
				if err != nil {
					return false, false, err
				}
				if err := tx.PutDocumentNoBump(s.Entry.TaskID, dispatchPath(d.Input.ID, "release"), append(raw, '\n')); err != nil {
					return false, false, err
				}
				if err := tx.putDispatchTx(d); err != nil {
					return false, false, err
				}
			}
			return false, true, nil
		}
		if d.State == DispatchCompleted || d.State == DispatchFailed || d.State == DispatchCancelled {
			if d.State == DispatchCompleted && d.Settlement == nil {
				return false, false, dispatchError(d.Input.ID)
			}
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
		receipt := DispatchReceipt{At: tx.now, CardRevision: s.Revision + 1, State: "working"}
		d.State = DispatchAccepted
		d.Accepted = &receipt
		d.Revision++
		raw, err := json.Marshal(receipt)
		if err != nil {
			return false, false, err
		}
		if err := tx.PutDocumentNoBump(s.Entry.TaskID, dispatchPath(d.Input.ID, "accepted-"+strconv.FormatUint(d.Authorization.Epoch, 10)), append(raw, '\n')); err != nil {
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
		receipt := DispatchReceipt{
			At:             tx.now,
			CardRevision:   s.Revision + 1,
			State:          target,
			DeliveryCommit: options.DeliveryCommit,
			Disposition:    options.Disposition,
		}
		d.State = DispatchCompleted
		d.Completed = &receipt
		d.Revision++
		raw, err := json.Marshal(receipt)
		if err != nil {
			return false, false, err
		}
		if err := tx.PutDocumentNoBump(s.Entry.TaskID, dispatchPath(d.Input.ID, "completed-"+strconv.FormatUint(d.Authorization.Epoch, 10)), append(raw, '\n')); err != nil {
			return false, false, err
		}
		return false, false, tx.putDispatchTx(d)
	default:
		return false, false, dispatchError(d.Input.ID)
	}
}
