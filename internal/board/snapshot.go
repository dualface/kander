package board

import (
	"context"

	"github.com/dualface/kander/v2/internal/statemachine/cardlifecycle"
)

// Scan reads a coordinated committed view with blocking lock acquisition.
func Scan(root string) (Board, error) { return ScanContext(context.Background(), root) }

// ScanWithWarnings captures a board and routes journal advisories to the log.
// Entries retain this operation-local log through their version cursors.
func ScanWithWarnings(root string, warnings *WarningLog) (Board, error) {
	return scanContext(context.Background(), root, nil, false, warnings)
}

// ScanTargets reads only selected identities with blocking lock acquisition.
func ScanTargets(root string, values []string) (Board, error) {
	return ScanTargetsContext(context.Background(), root, values)
}

// ReadDocument reads a committed revision and rejects an Entry invalidated by a
// concurrent mutation. Relocate through ReadSnapshot when retrying a conflict.
func ReadDocument(entry Entry) (string, error) {
	return readPinnedDocument(nil, entry)
}

// ReadDocumentContext bounds board lock contention while retaining the cursor's
// revision check. Kernel file operations retain their existing limits.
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

// RollbackDocument restores the original document and optional state only while
// this operation still owns the current revision; it cannot erase newer work. A
// card that moved past the cursor refuses the rollback even when a later
// entrance call caught the cursor up.
func RollbackDocumentWithTransaction(root string, entry Entry, text, state string, extensions ...TransactionExtension) error {
	return RollbackDocumentWithReason(root, entry, text, state, "", extensions...)
}

// RollbackDocumentWithReason records the launcher failure with the rollback.
// Callers supply a sanitized, bounded summary without terminal screen content.
func RollbackDocumentWithReason(root string, entry Entry, text, state, reason string, extensions ...TransactionExtension) error {
	v := entry.Version
	if v == nil {
		return kanbanError("board.transaction_conflict", entry.TaskID)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	err := withTransaction(nil, root, LockScope{Groups: []string{taskStartGroup}, Tasks: []string{entry.TaskID}, ExclusiveBoard: state != "" && state != entry.State, warnings: entryWarningLog(entry)}, func(tx *Transaction) error {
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
			// The cursor is exact and unadvanced, so this caller owns the card
			// it restores; the kernel decides the column it may return to.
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

// MoveOptions are the dedicated managed-field entrances. A decision reference
// records the user's authorization basis; the tool cannot verify user intent.
type MoveOptions struct {
	Transaction TransactionExtension
	// ResidualActivation is the activation time of the project's residual
	// ledger (ResidualActivation.ActivatedAt). A move into done with it checks
	// the completion record and copies the review snapshot; empty skips both.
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
	// ServiceCompletion marks a move made by the service, which proves a
	// wrap-up through its published integration receipt and never runs Git.
	// The process-wide wrap-up Git verifier serves client checkouts only, so a
	// binary that links both sides must not run it for the service.
	ServiceCompletion bool
	// Pruned receives the cleanup that follows a committed move into
	// archived; its Err never turns the move into a failure.
	Pruned *PruneReport
	// start makes the claim a launcher start; only BeginTaskStart sets it.
	start *TaskStartInput
	// confirmation admits a request card to todo; only ConfirmRequest sets it.
	confirmation *ConfirmInput
}

// MoveEntry preserves the existing API for callers already holding a snapshot.
func MoveEntry(entry Entry, root, target string) (Entry, error) {
	return MoveWithOptions(entry, root, target, MoveOptions{})
}

// MoveWithOptions validates and publishes state, result and timestamps together.
func MoveWithOptions(entry Entry, root, target string, options MoveOptions) (Entry, error) {
	return moveWithOptions(entry, root, target, options, options.Transaction)
}

func moveWithOptions(entry Entry, root, target string, options MoveOptions, extensions ...TransactionExtension) (moved Entry, err error) {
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
		// Git runs here, before any lock of this move is taken.
		if !options.ServiceCompletion {
			if wrapUp, err = verifyWrapUpCompletion(root, entry, options); err != nil {
				return moved, err
			}
		}
		scope, err = reviewGateScope(root, entry.TaskID, true, entryWarningLog(entry))
		if err != nil {
			return moved, err
		}
		if wrapUp != nil {
			scope.Groups = append(scope.Groups, wrapUp.group)
		}
		scope.Groups = append(scope.Groups, ResidualControlGroup)
	}
	scope.warnings = entryWarningLog(entry)
	err = WithTransaction(root, scope, func(tx *Transaction) error {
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
		} else if entry.State == "backlog" && target == "todo" && IsRequestCard(s.Text) {
			return kanbanError("board.confirmation_required")
		}
		// Report the final state before dispatch staging can fail with a less
		// specific error.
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
		if e = validateTarget(s.Entry, target, updated); e != nil {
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
		moved.Path = joinBoard(root, target, baseEntryName(entry))
		moved.Document = moved.Path
		if moved.IsDirectory() {
			moved.Document = joinBoard(moved.Path, "spec.md")
		}
		moved.Version = &Version{revision: s.Revision + 1, authorization: authFrom(updated), warnings: entryWarningLog(entry), fence: ExecutionFence{RecordID: tx.record.ID, Cycle: planCycle(Snapshot{Entry: s.Entry, Text: updated})}, record: tx.record.ID, pinned: true}
		return nil
	}, extensions...)
	if err == nil && moved.State == "archived" && entry.State != "archived" {
		report, e := pruneArchived(root, entryWarningLog(entry))
		report.Err = e
		if options.Pruned != nil {
			*options.Pruned = report
		}
	}
	return moved, err
}

// Document returns the immutable body captured by Scan/ScanTargets under the
// same shared locks as Entries. Display and subscription consumers can finish
// reading that committed snapshot even if a later mutation moves the card.
// Mutations still use ReadSnapshot/Expect and never treat this text as current.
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
