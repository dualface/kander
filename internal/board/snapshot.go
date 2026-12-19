package board

import (
	"github.com/dualface/kander/v2/internal/statemachine/cardlifecycle"
)

func (tx *Tx) RollbackDocumentEntry(entry Entry, text, state, reason string) error {
	v := entry.Version
	if v == nil {
		return kanbanError("board.transaction_conflict", entry.TaskID)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	err := tx.runBoardTx(func(tx *Transaction) error {
		s, err := tx.Expect(entry.TaskID, entry.State, v.revision)
		if err != nil {
			return err
		}
		if v.advanced || s.Entry.Path != entry.Path {
			return kanbanError("board.transaction_conflict", entry.TaskID)
		}
		if err = tx.requireExecution(s, v.authorization, false); err != nil {
			return err
		}
		if err = tx.requireFullExecution(s); err != nil {
			return err
		}
		if authFrom(text) != authFrom(s.Text) {
			return dispatchError(entry.TaskID)
		}
		if state != "" && state != entry.State {
			k, _ := columnState(s.Entry.State)
			if _, ok := lifecycleStep(k, cardlifecycle.Rollback{ToTodo: state == "todo", Owns: true}); !ok || state != "todo" {
				return coordinatorError("start rollback binding")
			}
		}
		if err = stageExecutionRollback(tx, s, text, state, reason, v.fence); err != nil {
			return err
		}
		if err = tx.Put(entry.TaskID, "spec.md", text); err != nil {
			return err
		}
		if state != "" && state != entry.State {
			return tx.Relocate(entry.TaskID, state)
		}
		return nil
	})
	if err == nil {
		v.revision++
	}
	return err
}

type MoveOptions struct {
	ResidualActivation string
	Owner              string
	Result             string
	Reason             string
	Decision           string
	DuplicateOf        string
	ExpectedRevision   *uint64
	Authorization      ExecutionAuthorization
	DeliveryCommit     string
	Disposition        *ArtifactReference
	Replayed           *bool
	ServiceCompletion  bool
	HandoffTransition  bool
	Pruned             *PruneReport
	start              *TaskStartInput
	confirmation       *ConfirmInput
}

func (tx *Tx) moveEntryTx(entry Entry, target string, options MoveOptions) (moved Entry, err error) {
	if entry.Version == nil {
		return moved, kanbanError("board.transaction_conflict", entry.TaskID)
	}
	entry.Version.mu.Lock()
	defer entry.Version.mu.Unlock()
	err = tx.runBoardTx(func(tx *Transaction) error {
		s, e := tx.Snapshot(entry.TaskID)
		if e != nil {
			return e
		}
		if s.Entry.State != entry.State || s.Entry.Path != entry.Path || s.Revision != entry.Version.revision || (options.ExpectedRevision != nil && s.Revision != *options.ExpectedRevision) {
			return moveConflictError(entry, s, options)
		}
		if options.confirmation != nil {
			if e := checkConfirmation(s); e != nil {
				return e
			}
		} else if entry.State == "backlog" && target == "todo" {
			if e := checkPlainMoveToTodoGuard(s); e != nil {
				return e
			}
		}
		if e := requireNotArchived(s); e != nil {
			return e
		}
		replayed, settled, e := stageDispatchMove(tx, s, target, options)
		if e != nil {
			return e
		}
		if options.Replayed != nil {
			*options.Replayed = replayed
		}
		if replayed {
			moved = s.Entry
			return nil
		}
		sameColumn := options.Authorization.DispatchID != "" && target == "working" && entry.State == "working"
		if !allowedMove(entry.State, target) && !(sameColumn && allowedDispatchMove(entry.State, true)) {
			return kanbanError("board.move_not_allowed", entry.State, target)
		}
		if target == "handed_off" && !options.HandoffTransition {
			return kanbanError("board.handoff_transition_required", entry.TaskID)
		}
		if target == "done" && HandoffToFrom(s.Text) != "" {
			return kanbanError("board.handoff_non_tail_cannot_complete", entry.TaskID)
		}
		updated, e := moveMetadata(s.Text, entry.State, target, options)
		if e != nil {
			return e
		}
		if settled {
			if updated, e = clearDispatchBinding(updated); e != nil {
				return e
			}
		}
		updated, handoff, e := stageReclaim(tx, s, target, updated, options)
		if e != nil {
			return e
		}
		if e = tx.validateTargetTx(s.Entry, target, updated); e != nil {
			return e
		}
		if options.confirmation != nil {
			updated, e = appendConfirmation(updated, *options.confirmation)
			if e != nil {
				return e
			}
		}
		if target == "done" {
			if _, e = validateTaskReview(tx, entry.TaskID, true); e != nil {
				return e
			}
			if e = stageResidualCompletion(tx, entry.TaskID, updated, options.ResidualActivation); e != nil {
				return e
			}
			updated, e = completionMetadata(updated)
			if e != nil {
				return e
			}
		}
		if updated != s.Text {
			if e = tx.Put(entry.TaskID, "spec.md", updated); e != nil {
				return e
			}
		}
		if e = stageExecutionMove(tx, s, target, updated, options, handoff); e != nil {
			return e
		}
		if e = stageMemberExclusion(tx, s, target, updated, options); e != nil {
			return e
		}
		if e = tx.Relocate(entry.TaskID, target); e != nil {
			return e
		}
		if target == "archived" {
			if e = stageArchivePruneIntent(tx, entry.TaskID); e != nil {
				return e
			}
		}
		moved = s.Entry
		moved.State = target
		moved.Path = target + "/" + entry.TaskID
		moved.Document = moved.Path + "/spec.md"
		moved.Version = &Version{revision: s.Revision + 1, authorization: authFrom(updated), fence: ExecutionFence{RecordID: tx.record.ID, Cycle: planCycle(Snapshot{Entry: s.Entry, Text: updated})}, record: tx.record.ID, pinned: true}
		return nil
	})
	return moved, err
}

func (b Board) Document(id string) (string, error) {
	entry, err := Locate(b, id)
	if err != nil {
		return "", err
	}
	if err := b.documentErrors[entry.TaskID]; err != nil {
		return "", err
	}
	text, ok := b.documents[entry.TaskID]
	if !ok {
		return "", kanbanError("board.transaction_invalid", "missing document snapshot")
	}
	return text, nil
}
