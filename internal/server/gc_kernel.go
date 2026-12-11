package server

import (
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

// receiptDueWithKernel evaluates receipt expiration through
// servergcreceipt.CheckDue using the proved two-probe lazy short-circuit
// (checkDue_short_circuit_sound): facts.scan() is called only when the kernel
// outcome actually depends on TargetState.
func receiptDueWithKernel(r receipt, now time.Time, olderThan time.Duration, facts *bindingFacts) (bool, error) {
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
	init := servergcreceipt.Initial(serverGCReceiptParams)
	_, low := stepServerGCReceipt(init, ev)

	permissive := servergcreceipt.TargetStatusArchived
	if opKind == servergcreceipt.ReceiptOpKindGroupRelease {
		permissive = servergcreceipt.TargetStatusGroupEnded
	}
	evHigh := ev
	evHigh.TargetState = permissive
	_, high := stepServerGCReceipt(init, evHigh)
	if low == high {
		return low, nil
	}

	targetState, err := facts.targetStatus(opKind, targetID)
	if err != nil {
		return false, err
	}
	ev.TargetState = targetState
	_, due := stepServerGCReceipt(init, ev)
	return due, nil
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
