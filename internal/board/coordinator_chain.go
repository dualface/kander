package board

import (
	"context"
	"slices"

	"github.com/dualface/kander/v2/internal/statemachine/coordinatorevidence"
	"github.com/dualface/kander/v2/internal/workflow"
)

// coordinatorWalk is what one member's chain says since its mirror was written.
type coordinatorWalk struct {
	cycle    string
	awaiting bool
	attempt  string
	seq      uint64
	segment  []ExecutionTransition
}

// startAttempt names the newest launcher record of the chain. A reclaim is not
// one: it neither starts nor replaces a launcher.
func (l executionLedger) startAttempt() string {
	for _, t := range slices.Backward(l.chain) {
		if t.Kind == TransitionStart || t.Kind == TransitionHandoff {
			return t.ToRecord
		}
	}
	return ""
}

// coordinatorChainPosition finds where a mirror sits on the chain. A schema 1
// checkpoint has no position, so its facts select one. No match is the same
// refusal the snapshot comparison gave.
func coordinatorChainPosition(l executionLedger, old CoordinatorMember) (uint64, error) {
	k := newMirrorKernel(old)
	if old.TransitionSeq != 0 {
		if err := k.chainError(l, false); err != nil {
			return 0, err
		}
		if err := k.chainError(l, !old.AwaitingStart && l.chain[old.TransitionSeq-1].ToCycle != old.Cycle); err != nil {
			return 0, err
		}
		return old.TransitionSeq, nil
	}
	if old.StartAttempt != "" && !slices.ContainsFunc(l.chain, func(t ExecutionTransition) bool { return t.ToRecord == old.StartAttempt }) {
		return 0, coordinatorError("observed start missing from retry lineage")
	}
	if workflow.CoordinatorAllows(coordinatorevidence.LookupAttempt{Awaiting: old.AwaitingStart, EmptyCycle: old.Cycle == emptyCycle(l.task)}) {
		for i, t := range l.chain {
			if t.ToRecord == old.StartAttempt {
				return uint64(i), nil
			}
		}
		return 0, nil
	}
	for i, t := range slices.Backward(l.chain) {
		if t.ToCycle == old.Cycle {
			return uint64(i) + 1, nil
		}
	}
	return 0, k.chainError(l, true)
}

// verifyChainOriginals requires the immutable original each stored link
// published. A link without its original is damage, not a shorter history.
func verifyChainOriginals(tx *Transaction, l executionLedger) error {
	for _, t := range l.chain[l.synthesized:] {
		record, name := t.ToRecord, "result"
		switch t.Kind {
		case TransitionStart:
			name = "pending"
		case TransitionHandoff:
			name = "pending"
			if t.FromRecord == "" {
				return coordinatorError("start attempt original")
			}
			if _, ok, err := readRecordJSON(tx, executionPath(l.task, t.FromRecord, statusOriginal(ExecutionHandedOff))); err != nil {
				return err
			} else if !ok {
				return coordinatorError("start attempt original")
			}
		case TransitionRollback:
			record = t.FromRecord
		case TransitionUnresolve:
			name = statusOriginal(ExecutionUnresolved)
		case TransitionConfirm, TransitionAdopt, TransitionClaim, TransitionReclaim, TransitionRecover:
		default:
			continue
		}
		if _, ok, err := readRecordJSON(tx, executionPath(l.task, record, name)); err != nil {
			return err
		} else if !ok {
			return coordinatorError("start attempt original")
		}
	}
	return nil
}

// coordinatorWalkChain replaces the rules that guessed transitions from
// snapshots. Producers record every change, so any change the chain carries is
// legal however many reconciles it skipped, and the card must end where the chain
// ends. A missed reconcile can no longer strand a member.
func coordinatorWalkChain(ctx context.Context, tx *Transaction, s Snapshot, old CoordinatorMember) (l executionLedger, w coordinatorWalk, err error) {
	if err = ctx.Err(); err != nil {
		return l, w, err
	}
	if l, err = readExecutionLedger(tx, s); err != nil {
		return l, w, err
	}
	if err = l.assertCard(s); err != nil {
		return l, w, err
	}
	if err = verifyChainOriginals(tx, l); err != nil {
		return l, w, err
	}
	position, err := coordinatorChainPosition(l, old)
	if err != nil {
		return l, w, err
	}
	w = coordinatorWalk{cycle: planCycle(s), attempt: l.startAttempt(), seq: l.end(), segment: l.chain[position:]}
	for _, t := range w.segment {
		// A checkpoint from before the ledger can hold the cycle of a start that
		// was only ever pending. Only the exact rollback revokes such a cursor.
		if workflow.CoordinatorAllows(coordinatorevidence.RollbackConflict{
			Rollback:  t.Kind == TransitionRollback,
			FromOld:   t.FromCycle == old.Cycle,
			ToOld:     t.ToCycle == old.Cycle,
			Awaiting:  old.AwaitingStart,
			Review:    old.Review != nil,
			Dispatch:  old.Dispatch != nil,
			Delivered: old.DeliveryCommit != "",
		}) {
			return l, w, coordinatorError("rollback cannot replace confirmed cycle")
		}
	}
	empty := emptyCycle(l.task)
	cur := l.current
	switch {
	case cur == nil:
		w.cycle, w.awaiting = empty, true
	case cur.ExecutionTerminal():
		w.cycle, w.awaiting = empty, true
	case cur.Status == ExecutionPending || cur.Status == ExecutionUnresolved:
		// Metadata is only an attempt: the mirror keeps the cycle it confirmed,
		// and a first start keeps the unbound cycle until a durable result exists.
		w.awaiting = true
		if !workflow.CoordinatorAllows(coordinatorevidence.RetainCycle{Same: old.Cycle == cur.Cycle, Awaiting: old.AwaitingStart}) {
			w.cycle = empty
		}
	}
	return l, w, nil
}

// reclaimHandoffs collects the protected records of the reclaims a walk crossed.
func reclaimHandoffs(tx *Transaction, s Snapshot, l executionLedger, w coordinatorWalk) ([]lifecycleHandoff, error) {
	at := slices.IndexFunc(w.segment, func(t ExecutionTransition) bool { return t.Kind == TransitionReclaim })
	if at < 0 {
		return nil, nil
	}
	return lifecycleHandoffs(tx, s, w.segment[at].FromCycle, l.unrecordedReclaims())
}

// mirrorUnrecorded copies the marked links of a chain into a checkpoint mirror. It
// reads the whole prefix, so a checkpoint claimed after the reclaim shows it too.
func mirrorUnrecorded(l executionLedger) []CoordinatorUnrecordedReclaim {
	var marks []CoordinatorUnrecordedReclaim
	for _, t := range l.unrecordedReclaims() {
		marks = append(marks, CoordinatorUnrecordedReclaim{FromCycle: t.FromCycle, ToCycle: t.ToCycle, Record: t.ToRecord})
	}
	return marks
}

// verifyTerminalExit accepts the end of a member only from what the move wrote. A
// member archived after done keeps the facts of done. A legacy member has only its
// result. Any other member needs the exclusion record of that same move.
func verifyTerminalExit(tx *Transaction, s Snapshot, l executionLedger) error {
	id, result := s.Entry.TaskID, MetadataFrom(s.Text, FieldResult)
	if workflow.CoordinatorAllows(coordinatorevidence.CompletedArchive{Archive: s.Entry.State == "archived", Completed: result == "completed"}) {
		if !HistoricalDelivery(s.Entry.State, s.Text) {
			return coordinatorError("completed member has no finish time: " + id)
		}
		return nil
	}
	e, excluded, err := readMemberExclusion(tx, id)
	if err != nil {
		return err
	}
	if !excluded {
		if !workflow.CoordinatorAllows(coordinatorevidence.TerminalOriginal{Excluded: excluded, Durable: len(l.chain) > l.synthesized}) {
			return coordinatorError("terminal member has no exclusion record: " + id)
		}
		return nil
	}
	if !workflow.CoordinatorAllows(coordinatorevidence.TerminalRecord{
		State:  e.State == s.Entry.State,
		Result: e.Result == result,
		Cycle:  e.Cycle == planCycle(s),
	}) {
		return coordinatorError("member exclusion does not match the card: " + id)
	}
	return nil
}

// reconcileTerminalMember is the branch of a member that ended in archived or
// trash. No later round can start there, so it checks the end the move recorded
// and the chain. Start facts and dispatch rounds no longer matter. Archive cleanup
// may have removed the records of a card; its receipt stands in for them.
func reconcileTerminalMember(ctx context.Context, tx *Transaction, s Snapshot, old CoordinatorMember, o CoordinatorObservation) (m CoordinatorMember, err error) {
	var hasRounds bool
	if m, err = walkTerminalMember(ctx, tx, s, old, o, &hasRounds); err != nil {
		return m, err
	}
	if _, ok := newMirrorKernel(old).acceptTerminal(s, old, m, hasRounds); !ok {
		return m, coordinatorError("member mirror refused: " + s.Entry.TaskID)
	}
	return m, nil
}

// walkTerminalMember builds the mirror of a terminal member; hasRounds reports
// whether the card has dispatch rounds, which move the mirror's round position.
func walkTerminalMember(ctx context.Context, tx *Transaction, s Snapshot, old CoordinatorMember, o CoordinatorObservation, hasRounds *bool) (m CoordinatorMember, err error) {
	id := s.Entry.TaskID
	if MetadataFrom(s.Text, FieldResult) == "" {
		return m, coordinatorError("terminal member has no result: " + id)
	}
	if authFrom(s.Text) != (ExecutionAuthorization{DispatchID: o.DispatchID, Epoch: o.Epoch}) {
		return m, roundRefusal("wrong dispatch round: ", s, o, false)
	}
	if o.DeliveryCommit != "" && o.DeliveryCommit != old.DeliveryCommit {
		return m, coordinatorError("delivery has no completed receipt: " + id)
	}
	m = old
	m.State, m.Revision, m.AwaitingStart, m.Blocked = s.Entry.State, s.Revision, false, nil
	if s.Entry.State == "archived" {
		receipt, e := readPruneReceipt(tx.root, id)
		if e != nil || receipt.TaskID == id {
			return m, e
		}
	}
	l, w, err := coordinatorWalkChain(ctx, tx, s, old)
	if err != nil {
		return m, err
	}
	if err = verifyTerminalExit(tx, s, l); err != nil {
		return m, err
	}
	handoffs, err := reclaimHandoffs(tx, s, l, w)
	if err != nil {
		return m, err
	}
	m.Cycle, m.StartAttempt, m.TransitionSeq, m.UnrecordedReclaims = planCycle(s), w.attempt, l.end(), mirrorUnrecorded(l)
	if m.Cycle != old.Cycle {
		m.DeliveryCommit = ""
	}
	m.Handoffs = append(slices.Clone(old.Handoffs), handoffs...)
	// The mirror keeps the last round as a record. Nothing here validates it.
	rounds, err := dispatchRounds(tx, s)
	if err != nil || len(rounds) == 0 {
		return m, err
	}
	*hasRounds = true
	last := rounds[len(rounds)-1]
	m.Dispatch, m.DispatchSeq = mirrorDispatch(id, last), uint64(len(rounds))
	if workflow.CoordinatorAllows(coordinatorevidence.LastReceipt{
		Completed: last.Completed != nil,
		Legacy:    last.Cycle == "",
		SameCycle: last.Cycle == m.Cycle,
	}) {
		m.DeliveryCommit = last.Completed.DeliveryCommit
	}
	return m, nil
}

// coordinatorAdvanceRounds walks the card's rounds from the mirror up to, but not
// including, the bound round. Every walked round must be over: released, settled,
// or replaced by the round after it. A round no reconcile saw counts the same.
func coordinatorAdvanceRounds(tx *Transaction, s Snapshot, m *CoordinatorMember, old CoordinatorMember, rounds []Dispatch, bound string) error {
	id := s.Entry.TaskID
	position := int(old.DispatchSeq)
	if old.Dispatch != nil {
		at := slices.IndexFunc(rounds, func(d Dispatch) bool { return d.Input.ID == old.Dispatch.ID })
		if at < 0 {
			return coordinatorError("unbound member lacks dispatch termination and release originals")
		}
		if d := rounds[at]; !workflow.CoordinatorAllows(coordinatorevidence.RoundOriginal{Base: d.Input.Base == old.Dispatch.Base, Kind: d.Input.Kind == old.Dispatch.Kind}) {
			return coordinatorError("released dispatch facts changed")
		}
		if err := coordinatorDispatchAdvance(tx, id, *old.Dispatch, rounds[at]); err != nil {
			return err
		}
		position = at
	}
	if position > len(rounds) {
		return coordinatorError("dispatch chain regressed: " + id)
	}
	for i := position; i < len(rounds); i++ {
		d := rounds[i]
		if d.Input.ID == bound {
			if i != len(rounds)-1 {
				return coordinatorError("unfinished previous dispatch: " + id)
			}
			break
		}
		switch {
		case d.Release != nil:
			if err := verifyCardRelease(tx, s, *d.Release); err != nil {
				return err
			}
			m.ReleasedDispatches = appendReference(m.ReleasedDispatches, ArtifactReference{id, dispatchPath(d.Input.ID, "release")})
		case d.Settlement != nil:
			m.ReleasedDispatches = appendReference(m.ReleasedDispatches, ArtifactReference{id, dispatchPath(d.Input.ID, "settlement")})
		case workflow.CoordinatorAllows(coordinatorevidence.MaySkipRound{Successor: i+1 < len(rounds), Terminal: coordinatorDispatchTerminal(d.State)}):
		default:
			return coordinatorError("unbound member lacks dispatch termination and release originals")
		}
		if workflow.CoordinatorAllows(coordinatorevidence.CurrentReceipt{Completed: d.Completed != nil, SameCycle: d.Cycle == m.Cycle}) {
			m.DeliveryCommit = d.Completed.DeliveryCommit
		}
	}
	// An open round is not passed yet, so the next walk starts at it.
	m.DispatchSeq = uint64(len(rounds))
	if bound != "" {
		m.DispatchSeq--
	}
	return nil
}

func appendReference(refs []ArtifactReference, ref ArtifactReference) []ArtifactReference {
	if slices.Contains(refs, ref) {
		return refs
	}
	return append(refs, ref)
}
