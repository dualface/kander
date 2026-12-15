package board

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strconv"
)

func legacyRecordID(task string, seq int) string {
	return "legacy-" + ReviewDigest([]byte(task + "\n" + strconv.Itoa(seq)))[:16]
}

func legacyAttempts(tx *Transaction, task string) ([]ExecutionRecord, error) {
	entries, err := tx.listGroupSubdir(taskStartGroup, task)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	byPrevious := map[string]ExecutionRecord{}
	for _, entry := range entries {
		if entry.Name == "current.json" || entry.Name == "transitions" {
			continue
		}
		pending, ok, e := readRecordJSON(tx, executionPath(task, entry.Name, "pending"))
		if e != nil {
			return nil, e
		}
		if !ok || pending.Schema != 0 {
			continue
		}
		if _, dup := byPrevious[pending.PreviousID]; dup {
			return nil, coordinatorError("start lineage cycle")
		}
		byPrevious[pending.PreviousID] = pending
	}
	var ordered []ExecutionRecord
	for next, ok := byPrevious[""]; ok; next, ok = byPrevious[next.ID] {
		result, exists, e := readRecordJSON(tx, executionPath(task, next.ID, "result"))
		if e != nil {
			return nil, e
		}

		if exists && result.Schema == 0 {
			next = result
		}
		ordered = append(ordered, next)
	}
	if len(ordered) != len(byPrevious) {
		return nil, coordinatorError("start retry lacks rollback original")
	}
	for i := 1; i < len(ordered); i++ {
		if p := ordered[i-1]; p.Status != ExecutionRolledBack || p.FinishedRevision >= ordered[i].Revision {
			return nil, coordinatorError("start retry lacks rollback original")
		}
	}
	return ordered, nil
}

func legacyHandoffs(s Snapshot, stored []ExecutionTransition) []lifecycleHandoff {
	var result []lifecycleHandoff
	for _, line := range lifecycleJSONLines(s.Text) {
		var h lifecycleHandoff
		if json.Unmarshal([]byte(line), &h) != nil || h.Kind != "reclaim" {
			continue
		}
		if !slices.ContainsFunc(stored, func(t ExecutionTransition) bool { return t.Kind == TransitionReclaim && t.ToCycle == h.NewCycle }) {
			result = append(result, h)
		}
	}
	return result
}

func synthesizeChain(tx *Transaction, s Snapshot, stored []ExecutionTransition) ([]ExecutionTransition, error) {
	task := s.Entry.TaskID
	attempts, err := legacyAttempts(tx, task)
	if err != nil {
		return nil, err
	}
	handoffs := legacyHandoffs(s, stored)
	var chain []ExecutionTransition
	cycle, record := emptyCycle(task), ""
	add := func(kind, to, toCycle, owner, session string, revision uint64) {
		chain = append(chain, ExecutionTransition{Schema: transitionSchema, Seq: uint64(len(chain)) + 1, TaskID: task, Kind: kind, FromRecord: record, ToRecord: to, FromCycle: cycle, ToCycle: toCycle, NewOwner: owner, NewSession: session, CardRevision: revision})
		cycle, record = toCycle, to
	}
	unrecorded := func(toCycle, owner, session string, revision uint64) {
		add(TransitionReclaim, legacyRecordID(task, len(chain)), toCycle, owner, session, revision)
		chain[len(chain)-1].Unrecorded = true
	}
	active := false
	for _, a := range attempts {
		add(TransitionStart, a.ID, a.Cycle, a.Owner, a.Session, a.Revision)
		active = a.Status != ExecutionRolledBack
		if a.Status == ExecutionRunning {
			add(TransitionConfirm, a.ID, a.Cycle, a.Owner, a.Session, a.FinishedRevision)
		} else if a.Status == ExecutionRolledBack {
			add(TransitionRollback, a.ID, emptyCycle(task), "", "", a.FinishedRevision)
		}
	}

	owner, session, _ := cardExecutionFacts(s)
	revision, end := s.Revision, planCycle(s)
	if len(stored) > 0 {
		owner, session, revision, end = stored[0].OldOwner, stored[0].OldSession, stored[0].CardRevision, stored[0].FromCycle
	}
	for i, h := range handoffs {
		if i == 0 && cycle != h.OldCycle {
			if active {
				unrecorded(h.OldCycle, owner, session, h.CardRevision)
			} else {
				add(TransitionClaim, legacyRecordID(task, len(chain)), h.OldCycle, owner, session, h.CardRevision)
			}
		}
		if h.OldCycle != cycle {
			return nil, missingHandoffError()
		}
		add(TransitionReclaim, legacyRecordID(task, len(chain)), h.NewCycle, h.Owner, session, h.CardRevision)
	}
	if active || len(handoffs) > 0 {

		if end != cycle && claimLines(s.Text) > 1 {
			unrecorded(end, owner, session, revision)
		}
		return chain, nil
	}

	started := MetadataFrom(s.Text, FieldStartedAt) != "" || s.Entry.State == "working" || s.Entry.State == "review"
	if len(stored) > 0 {
		started = stored[0].FromRecord != record
	}
	if started {
		add(TransitionClaim, legacyRecordID(task, len(chain)), end, owner, session, revision)
	}
	return chain, nil
}

func synthesizeCurrent(s Snapshot, stored *ExecutionRecord, chain []ExecutionTransition) *ExecutionRecord {
	if len(chain) == 0 {
		return stored
	}
	last := chain[len(chain)-1]
	owner, session, window := cardExecutionFacts(s)
	if stored != nil && last.ToRecord == stored.ID && (stored.Status == ExecutionPending || stored.Status == ExecutionRolledBack) {
		r := *stored
		r.Window = window
		return &r
	}
	r := ExecutionRecord{Schema: executionSchema, ID: last.ToRecord, TaskID: s.Entry.TaskID, Cycle: last.ToCycle, Kind: ExecutionClaim, Status: ExecutionRunning, Owner: owner, Session: session, Window: window, Revision: max(last.CardRevision, 1)}
	switch {
	case stored != nil && last.ToRecord == stored.ID && stored.Owner != owner:
		r.ID, r.Kind, r.FinishedRevision = legacyRecordID(s.Entry.TaskID, len(chain)), ExecutionTakeover, r.Revision
	case stored != nil && last.ToRecord == stored.ID:
		r.Kind, r.Revision, r.PreviousID, r.FinishedRevision = ExecutionStart, stored.Revision, stored.PreviousID, stored.FinishedRevision
	case last.Kind == TransitionReclaim:
		r.Kind = ExecutionReclaim
	case session != "":

		r.Kind = ExecutionStart
	}
	if stored != nil && r.ID != stored.ID {
		r.PreviousID = stored.ID
	}
	return &r
}

func storeLegacyTakeover(tx *Transaction, s Snapshot, l *executionLedger) error {
	if !l.legacyTakeover() {
		return nil
	}
	cur := l.current
	attempt, ok, err := readRecordJSON(tx, executionPath(l.task, cur.PreviousID, statusOriginal(cur.Status)))
	if err != nil {
		return err
	}
	if !ok {
		return coordinatorError("start attempt original")
	}
	retired := attempt
	retired.Schema, retired.Status, retired.FinishedRevision = executionSchema, ExecutionHandedOff, s.Revision
	if err = putRetiredOriginal(tx, retired, statusOriginal(ExecutionHandedOff)); err != nil {
		return err
	}
	if _, err = putRecordOriginals(tx, *cur); err != nil {
		return err
	}
	t := transitionFrom(TransitionHandoff, s, cur).onChain(*l).withCard(s, s.Text, s.Revision)
	t.OldOwner, t.OldSession, t.OldWindow, t.FromStatus = attempt.Owner, attempt.Session, "", attempt.Status
	return putTransition(tx, l, t)
}
