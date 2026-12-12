package server

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/servergcreceipt"
)

// Server GC receipt eligibility, lazy short-circuiting, batch intent staging,
// shard crash recovery, settled counting, and scan handoff are decided by the
// generated kernel in internal/statemachine/servergcreceipt
// (formal/KanderFormal/Machines/ServerGCReceipt.lean).

var (
	serverGCReceiptParams servergcreceipt.Params

	// Test hook allows refinement and guard negative-control tests to observe
	// or wrap production kernel transitions without duplicating shell logic.
	serverGCReceiptStepFunc = servergcreceipt.Step
)

func stepServerGCReceipt(s servergcreceipt.State, e servergcreceipt.Event) (servergcreceipt.State, bool) {
	return serverGCReceiptStepFunc(s, e, serverGCReceiptParams)
}

// admitReceiptPass isolates the two publication barriers from eligibility.
// Ask whether an otherwise due original could be staged or resumed. This
// also fences dry-run scans. Only the per-file transitions below can grant
// deletion after checking retention, identity and the actual dry-run flag.
func admitReceiptPass(importErr, txErr error, resume bool) error {
	if txErr != nil && board.LockBusy(txErr) {
		return txErr
	}
	st := servergcreceipt.Initial(serverGCReceiptParams)
	st.DueState = servergcreceipt.DueVerdictDue
	var ev servergcreceipt.Event = servergcreceipt.StageIntent{ImportPend: importErr != nil, TxPending: txErr != nil}
	if resume {
		st.InIntent = true
		ev = servergcreceipt.ResumeShardMember{ImportPend: importErr != nil, TxPending: txErr != nil}
	}
	if _, ok := stepServerGCReceipt(st, ev); !ok {
		if importErr != nil {
			return importErr
		}
		if txErr != nil {
			return txErr
		}
		return errors.New("idempotency receipts: kernel refused receipt pass")
	}
	if importErr != nil || txErr != nil {
		return errors.New("idempotency receipts: kernel admitted an unsettled publication")
	}
	return nil
}

func classifyReceiptOperation(operation string) (kind servergcreceipt.ReceiptOpKind, targetID string) {
	if livenessReceipt(operation) {
		return servergcreceipt.ReceiptOpKindLiveness, ""
	}
	if group, ok := strings.CutPrefix(operation, groupReleasePrefix); ok {
		if group == "" {
			return servergcreceipt.ReceiptOpKindUnbound, ""
		}
		return servergcreceipt.ReceiptOpKindGroupRelease, group
	}
	binding := bindingOf(operation)
	if binding.kind != "task" {
		return servergcreceipt.ReceiptOpKindUnbound, ""
	}
	prefix, _, _ := strings.Cut(operation, ":")
	if refusedOnceTerminal[prefix] {
		return servergcreceipt.ReceiptOpKindTaskRefusedTerminal, binding.id
	}
	return servergcreceipt.ReceiptOpKindTaskOther, binding.id
}

func (f *bindingFacts) targetStatus(kind servergcreceipt.ReceiptOpKind, targetID string) (servergcreceipt.TargetStatus, error) {
	if kind == servergcreceipt.ReceiptOpKindGroupRelease {
		ended, err := f.groupEnded(targetID)
		if err != nil {
			return servergcreceipt.TargetStatusUnknown, err
		}
		if ended {
			return servergcreceipt.TargetStatusGroupEnded, nil
		}
		return servergcreceipt.TargetStatusActive, nil
	}
	b, err := f.scan()
	if err != nil {
		return servergcreceipt.TargetStatusUnknown, err
	}
	id, err := board.NormalizeTaskID(targetID)
	if err != nil {
		return servergcreceipt.TargetStatusUnknown, nil
	}
	entry, ok := b.Entries[id]
	if !ok {
		return servergcreceipt.TargetStatusUnknown, nil
	}
	switch entry.State {
	case "done":
		return servergcreceipt.TargetStatusDone, nil
	case "archived":
		return servergcreceipt.TargetStatusArchived, nil
	case "trash":
		return servergcreceipt.TargetStatusTrash, nil
	default:
		return servergcreceipt.TargetStatusActive, nil
	}
}

// evaluateReceiptDue evaluates receipt expiration through
// servergcreceipt.CheckDue using the proved two-probe lazy short-circuit
// (checkDue_short_circuit_sound): facts.scan() is called only when the kernel
// outcome actually depends on TargetState. Returns the CheckDue-updated kernel
// state (with LastDue latched) so StageIntent, CanDeleteReceipt, RemoveInBatch,
// and ResumeShardMember consume the CheckDue verdict directly.
func evaluateReceiptDue(base servergcreceipt.State, r receipt, now time.Time, olderThan time.Duration, facts *bindingFacts) (servergcreceipt.State, bool, error) {
	opKind, targetID := classifyReceiptOperation(r.Operation)
	age := now.Sub(r.CreatedAt)
	ev := servergcreceipt.CheckDue{
		StatusDone:      r.Status == receiptDone,
		HasCreatedAt:    !r.CreatedAt.IsZero(),
		OpKind:          opKind,
		AgeLivenessDue:  age >= gcLivenessAge,
		AgeRetentionDue: age >= olderThan,
		HttpOK:          r.HTTP == http.StatusOK,
		TargetState:     servergcreceipt.TargetStatusUnknown,
	}
	lowSt, lowOk := stepServerGCReceipt(base, ev)
	low := lowOk && servergcreceipt.IsDue(lowSt, serverGCReceiptParams)

	permissive := servergcreceipt.TargetStatusArchived
	if opKind == servergcreceipt.ReceiptOpKindGroupRelease {
		permissive = servergcreceipt.TargetStatusGroupEnded
	}
	evHigh := ev
	evHigh.TargetState = permissive
	highSt, highOk := stepServerGCReceipt(base, evHigh)
	high := highOk && servergcreceipt.IsDue(highSt, serverGCReceiptParams)
	if lowOk && highOk && low == high {
		return lowSt, low, nil
	}

	targetState, err := facts.targetStatus(opKind, targetID)
	if err != nil {
		return base, false, err
	}
	ev.TargetState = targetState
	finalSt, ok := stepServerGCReceipt(base, ev)
	due := ok && servergcreceipt.IsDue(finalSt, serverGCReceiptParams)
	return finalSt, due, nil
}

// receiptDueWithKernel evaluates receipt expiration from Initial via CheckDue.
func receiptDueWithKernel(r receipt, now time.Time, olderThan time.Duration, facts *bindingFacts) (bool, error) {
	_, due, err := evaluateReceiptDue(servergcreceipt.Initial(serverGCReceiptParams), r, now, olderThan, facts)
	return due, err
}

// shardMemberOutcome pairs a member's pre-resume kernel state with its planned
// resume/drop event so finishReceiptIntent can finalize settled counting only
// after settleReceiptIntent succeeds (or report the dry-run plan count).
type shardMemberOutcome struct {
	state   servergcreceipt.State
	resume  *servergcreceipt.ResumeShardMember
	dropped *servergcreceipt.DropInvalidIntentMember
}

func finalizeShardOutcomes(outcomes []shardMemberOutcome, dryRun, rewriteOk bool) int {
	settled := 0
	for _, out := range outcomes {
		if out.dropped != nil {
			ev := *out.dropped
			ev.DryRun = dryRun
			ev.RewriteOk = rewriteOk
			after, ok := stepServerGCReceipt(out.state, ev)
			if ok && servergcreceipt.CanCountSettled(after, serverGCReceiptParams) {
				settled++
			}
			continue
		}
		if out.resume != nil {
			ev := *out.resume
			ev.DryRun = dryRun
			ev.RewriteOk = rewriteOk
			after, ok := stepServerGCReceipt(out.state, ev)
			if ok && servergcreceipt.CanCountSettled(after, serverGCReceiptParams) {
				settled++
			}
		}
	}
	return settled
}
