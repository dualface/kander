package board

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/formmigration"
)

// Schema-1 records without explicit names use these operation-bound defaults.
// Arbitrary atomic-write leftovers are never adopted based on their filename.
func migrationWriteNames(id string, m FormMigration) (string, string) {
	rewrite, original := m.Rewrite, m.Original
	if rewrite == "" {
		rewrite = "spec.write-" + id
	}
	if original == "" {
		original = "spec.original-" + id
	}
	return rewrite, original
}

// rewriteMigrationDocument publishes through named redo steps, not an atomic
// writer with an unrecorded scratch path. The original remains intact until the
// full replacement is synced. Partial writes are resumed only when they match
// an exact prefix of the journal's after image, under exclusive board access.
func rewriteMigrationDocument(root, stage, id string, m FormMigration, checkpoint func(string) error) error {
	rewriteName, originalName := migrationWriteNames(id, m)
	spec := filepath.Join(stage, "spec.md")
	rewrite := filepath.Join(stage, rewriteName)
	original := filepath.Join(stage, originalName)
	current, currentExists, err := fs.ReadRegularFileIfExists(root, spec)
	if err != nil {
		return err
	}
	before, beforeExists, err := fs.ReadRegularFileIfExists(root, original)
	if err != nil {
		return err
	}
	output, outputExists, err := fs.ReadRegularFileIfExists(root, rewrite)
	if err != nil {
		return err
	}
	// Match m.After before m.Before so After == Before selects the no-op fast path.
	specState := formmigration.SpecStateAbsent
	if currentExists {
		switch string(current) {
		case m.After:
			specState = formmigration.SpecStateAfter
		case m.Before:
			specState = formmigration.SpecStateBefore
		default:
			specState = formmigration.SpecStateOther
		}
	}
	origState := formmigration.OrigStateAbsent
	if beforeExists {
		if string(before) == m.Before {
			origState = formmigration.OrigStateBefore
		} else {
			origState = formmigration.OrigStateOther
		}
	}
	rewriteState := formmigration.RewriteStateAbsent
	if outputExists {
		if string(output) == m.After {
			rewriteState = formmigration.RewriteStateFullAfter
		} else if strings.HasPrefix(m.After, string(output)) {
			rewriteState = formmigration.RewriteStatePrefix
		} else {
			rewriteState = formmigration.RewriteStateOther
		}
	}
	action := formMigrationAction(formmigration.RewriteDecision{
		Spec:     specState,
		Rewrite:  rewriteState,
		Original: origState,
	})
	switch action {
	case formmigration.MigrationActionDone:
		return nil
	case formmigration.MigrationActionRemoveOriginal:
		if _, err := fs.RemoveRegularFileIfExists(root, original); err != nil {
			return err
		}
		return nil
	case formmigration.MigrationActionAppendAndSave, formmigration.MigrationActionAppendAndPublish:
		// Proceed with named redo steps below.
	default:
		if origState == formmigration.OrigStateOther {
			return kanbanError("board.transaction_conflict", original)
		}
		if specState == formmigration.SpecStateAfter && rewriteState != formmigration.RewriteStateAbsent {
			return kanbanError("board.transaction_conflict", rewrite)
		}
		if specState == formmigration.SpecStateOther ||
			(specState == formmigration.SpecStateBefore && origState == formmigration.OrigStateBefore) ||
			(specState == formmigration.SpecStateAbsent && origState == formmigration.OrigStateAbsent) {
			return kanbanError("board.transaction_conflict", spec)
		}
		return kanbanError("board.transaction_conflict", rewrite)
	}
	file, err := fs.OpenAppendFile(root, rewrite)
	if err != nil {
		return err
	}
	if err := checkpoint("migration-write-created"); err != nil {
		return errors.Join(err, file.Close())
	}
	// Appending the remainder also handles a process killed during WriteString.
	if _, err := file.WriteString(m.After[len(output):]); err != nil {
		return errors.Join(err, file.Close())
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := checkpoint("migration-write-synced"); err != nil {
		return err
	}
	if action == formmigration.MigrationActionAppendAndSave {
		if err := fs.Rename(root, spec, original); err != nil {
			return err
		}
	}
	if err := checkpoint("migration-original-saved"); err != nil {
		return err
	}
	if err := fs.Rename(root, rewrite, spec); err != nil {
		return err
	}
	if err := checkpoint("migration-write-published"); err != nil {
		return err
	}
	if _, err := fs.RemoveRegularFileIfExists(root, original); err != nil {
		return err
	}
	return checkpoint("migration-original-removed")
}
