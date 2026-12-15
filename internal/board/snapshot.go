package board

import (
	"context"

	"github.com/dualface/kander/v2/internal/statemachine/cardlifecycle"
)

func Scan(root string) (Board, error) { return ScanContext(context.Background(), root) }

func ScanWithWarnings(root string, warnings *WarningLog) (Board, error) {
	return scanContext(context.Background(), root, nil, false, warnings)
}

func ScanTargets(root string, values []string) (Board, error) {
	return ScanTargetsContext(context.Background(), root, values)
}

func ReadDocument(entry Entry) (string, error) {
	return readPinnedDocument(nil, entry)
}

func ReadDocumentContext(ctx context.Context, entry Entry) (string, error) {
	return readPinnedDocument(ctx, entry)
}

func readPinnedDocument(ctx context.Context, entry Entry) (string, error) {
	if entry.Version != nil {
		entry.Version.mu.Lock()
		defer entry.Version.mu.Unlock()
	}
	var s Snapshot
	err := withTransaction(ctx, boardRootFromEntry(entry), LockScope{Tasks: []string{entry.TaskID}, ReadOnly: true, warnings: entryWarningLog(entry)}, func(tx *Transaction) error {
		var err error
		s, err = tx.Snapshot(entry.TaskID)
		return err
	})
	if err != nil {
		return "", err
	}
	if s.Entry.Path != entry.Path || (entry.Version != nil && entry.Version.revision != s.Revision) {
		return "", kanbanError("board.transaction_conflict", entry.TaskID)
	}
	return s.Text, nil
}

func RollbackDocumentWithTransaction(root string, entry Entry, text, state string, extensions ...TransactionExtension) error {
	return RollbackDocumentWithReason(root, entry, text, state, "", extensions...)
}

func RollbackDocumentWithReason(root string, entry Entry, text, state, reason string, extensions ...TransactionExtension) error {
	return rollbackDocumentWithRunner(fileTxRunner(root), entry, text, state, reason, extensions...)
}

func rollbackDocumentWithRunner(run txRunner, entry Entry, text, state, reason string, extensions ...TransactionExtension) error {
	v := entry.Version
	if v == nil {
		return kanbanError("board.transaction_conflict", entry.TaskID)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	err := run(nil, LockScope{Groups: []string{taskStartGroup}, Tasks: []string{entry.TaskID}, ExclusiveBoard: state != "" && state != entry.State, warnings: entryWarningLog(entry)}, func(tx *Transaction) error {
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
	}, extensions...)
	if err == nil {
		v.revision++
	}
	return err
}

type MoveOptions struct {
	Transaction TransactionExtension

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

	ServiceCompletion bool

	Pruned *PruneReport

	start *TaskStartInput

	confirmation *ConfirmInput
}

func MoveEntry(entry Entry, root, target string) (Entry, error) {
	return MoveWithOptions(entry, root, target, MoveOptions{})
}

func MoveWithOptions(entry Entry, root, target string, options MoveOptions) (Entry, error) {
	return moveWithOptions(entry, root, target, options, options.Transaction)
}

func moveWithOptions(entry Entry, root, target string, options MoveOptions, extensions ...TransactionExtension) (moved Entry, err error) {
	return moveWithRunner(fileTxRunner(root), entry, root, target, options, extensions...)
}

func moveWithRunner(run txRunner, entry Entry, root, target string, options MoveOptions, extensions ...TransactionExtension) (moved Entry, err error) {
	if entry.Version == nil {
		return moved, kanbanError("board.transaction_conflict", entry.TaskID)
	}
	if entry.Version != nil {
		entry.Version.mu.Lock()
		defer entry.Version.mu.Unlock()
	}
	scope := LockScope{Tasks: []string{entry.TaskID}, ExclusiveBoard: true}
	if target == "archived" {
		scope.Groups = []string{pruneControlGroup, reviewControlGroup}
	}
	if target == "trash" {
		scope.Groups = []string{reviewControlGroup}
	}
	if target == "working" {
		scope.Groups = []string{taskStartGroup}
	}
	var wrapUp *wrapUpCompletion
	if target == "done" {
		if !options.ServiceCompletion && root != "" {
			if wrapUp, err = verifyWrapUpCompletion(root, entry, options); err != nil {
				return moved, err
			}
		}
		scope, err = reviewGateScopeWithRunner(run, entry.TaskID, true, entryWarningLog(entry))
		if err != nil {
			return moved, err
		}
		if wrapUp != nil {
			scope.Groups = append(scope.Groups, wrapUp.group)
		}
		scope.Groups = append(scope.Groups, ResidualControlGroup)
	}
	scope.warnings = entryWarningLog(entry)
	err = run(nil, scope, func(tx *Transaction) error {
		s, e := tx.Snapshot(entry.TaskID)
		if e != nil {
			return e
		}
		if s.Entry.State != entry.State || s.Entry.Path != entry.Path || (entry.Version != nil && s.Revision != entry.Version.revision) || (options.ExpectedRevision != nil && s.Revision != *options.ExpectedRevision) {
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
		if wrapUp != nil {
			if e = wrapUp.stage(tx, entry.TaskID); e != nil {
				return e
			}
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
		if root == "" {
			moved.Path = target + "/" + entry.TaskID
			moved.Document = moved.Path + "/spec.md"
		} else {
			moved.Path = joinBoard(root, target, baseEntryName(entry))
			moved.Document = moved.Path
			if moved.IsDirectory() {
				moved.Document = joinBoard(moved.Path, "spec.md")
			}
		}
		moved.Version = &Version{revision: s.Revision + 1, authorization: authFrom(updated), warnings: entryWarningLog(entry), fence: ExecutionFence{RecordID: tx.record.ID, Cycle: planCycle(Snapshot{Entry: s.Entry, Text: updated})}, record: tx.record.ID, pinned: true}
		return nil
	}, extensions...)
	if err == nil && root != "" && moved.State == "archived" && entry.State != "archived" {
		report, e := pruneArchived(root, entryWarningLog(entry))
		report.Err = e
		if options.Pruned != nil {
			*options.Pruned = report
		}
	}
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
