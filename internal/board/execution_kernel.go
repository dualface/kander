package board

import (
	"math"
	"slices"

	"github.com/dualface/kander/v2/internal/statemachine/executionledger"
)

var kernelStatuses = map[string]executionledger.Status{
	"": executionledger.StatusNone, ExecutionPending: executionledger.StatusPending,
	ExecutionRunning: executionledger.StatusRunning, ExecutionUnresolved: executionledger.StatusUnresolved,
	ExecutionRolledBack: executionledger.StatusRolledBack, ExecutionHandedOff: executionledger.StatusHandedOff,
}

var kernelKinds = map[string]executionledger.Kind{
	"": executionledger.KindNone, ExecutionStart: executionledger.KindStart, ExecutionClaim: executionledger.KindClaim,
	ExecutionTakeover: executionledger.KindTakeover, ExecutionReclaim: executionledger.KindReclaim,
	ExecutionRecover: executionledger.KindRecover,
}

func ledgerColumn(state string) executionledger.Col {
	switch state {
	case "working":
		return executionledger.ColWorking
	case "review":
		return executionledger.ColReview
	case "handed_off", "done", "archived", "trash":
		return executionledger.ColClosed
	}
	return executionledger.ColTodo
}

type ledgerKernel struct {
	state  executionledger.State
	params executionledger.Params
	ids    []string
	base   ledgerBase
}

const exactBelow = 1 << 31

type ledgerBase struct {
	record, seq, cycle, rev uint64
}

func counterBase(c uint64) uint64 {
	if c < exactBelow {
		return 0
	}
	return c
}

func revisionBase(rev uint64) uint64 {
	if rev < exactBelow {
		return 0
	}
	return rev - 1<<30
}

func shift(v, base uint64) uint64 {
	switch {
	case base == 0:
		return v
	case v < base:
		return 0
	}
	return v - base + 1
}

func (k *ledgerKernel) at(rev uint64) uint64 { return shift(rev, k.base.rev) }

func projectLedger(s Snapshot, l executionLedger) (*ledgerKernel, error) {
	return projectLedgerAt(s, l, nil)
}

func projectLedgerAt(s Snapshot, l executionLedger, base *ledgerBase) (*ledgerKernel, error) {
	k := &ledgerKernel{}
	for _, t := range l.chain {
		if t.FromRecord != "" && !slices.Contains(k.ids, t.FromRecord) {
			k.ids = append(k.ids, t.FromRecord)
		}
		if t.ToRecord != "" && !slices.Contains(k.ids, t.ToRecord) {
			k.ids = append(k.ids, t.ToRecord)
		}
	}
	seq := uint64(len(l.chain))
	if l.legacyTakeover() {
		seq++
	}
	var record, recRev uint64
	cur := l.current
	if cur != nil {
		if !slices.Contains(k.ids, cur.ID) {
			k.ids = append(k.ids, cur.ID)
		}
		record, recRev = uint64(slices.Index(k.ids, cur.ID)+1), cur.Revision
	}
	cycle := uint64(claimLines(s.Text))
	if base != nil {
		k.base = *base
	} else {
		k.base = ledgerBase{record: counterBase(record), seq: counterBase(seq), cycle: counterBase(cycle), rev: revisionBase(s.Revision)}
	}
	st := executionledger.State{
		Col: ledgerColumn(s.Entry.State), Seq: shift(seq, k.base.seq), Rev: k.at(s.Revision), Cycle: shift(cycle, k.base.cycle),
	}
	if cur != nil {
		var ok bool
		if st.Kind, ok = kernelKinds[cur.Kind]; !ok {
			return nil, coordinatorError("execution record kind")
		}
		if st.Status, ok = kernelStatuses[cur.Status]; !ok {
			return nil, coordinatorError("execution record status")
		}
		st.Record, st.RecRev = shift(record, k.base.record), k.at(recRev)
		if len(l.chain) == l.synthesized && st.Col == executionledger.ColTodo {
			st.Status = executionledger.StatusRolledBack
		}
	}
	k.state = st
	var ok bool
	if k.params, ok = ledgerParams(st); !ok {
		return nil, coordinatorError("execution ledger out of range")
	}
	return k, nil
}

func ledgerParams(st executionledger.State) (executionledger.Params, bool) {
	top := max(st.Record, st.Seq, st.Cycle) + 2
	rev := max(st.Rev, st.RecRev) + 2
	if top > math.MaxUint32 || rev > math.MaxUint32 {
		return executionledger.Params{}, false
	}
	return executionledger.Params{MaxSeq: uint32(top), MaxRev: uint32(rev)}, true
}

func (k *ledgerKernel) fence(l executionLedger, s Snapshot, f ExecutionFence) uint64 {
	cur := l.current
	if cur == nil || f.RecordID == "" || cur.ID != f.RecordID || cur.Cycle != f.Cycle || cur.Cycle != planCycle(s) {
		return 0
	}
	return k.state.Record
}

func (k *ledgerKernel) step(e executionledger.Event) bool {
	next, ok := executionledger.Step(k.state, e, k.params)
	if ok {
		k.state = next
	}
	return ok
}

func ledgerStep(s Snapshot, l executionLedger, event func(k *ledgerKernel) executionledger.Event) (bool, error) {
	k, err := projectLedger(s, l)
	if err != nil {
		return false, err
	}
	return k.step(event(k)), nil
}
