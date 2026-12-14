package server

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/importpublication"
)

// importPubProjection is the in-memory projection of one import publication
// cut. Disk directories are observed at most once on entry and advanced in
// memory after each atomic OS operation, avoiding repeated full-tree digests.
type importPubProjection struct {
	intentPresent bool
	intentValid   bool
	sameDigest    bool
	board         importpublication.BoardState
	staging       importpublication.StagingState
	backup        importpublication.BackupState
	receipt       importpublication.ReceiptState
}

func stepImportPublication(ev importpublication.Event) (importpublication.State, bool) {
	p := importpublication.Params{}
	return importpublication.Step(importpublication.Initial(p), ev, p)
}

func projectImportIntent(pending importPublication) importpublication.ValidateIntent {
	schema := importpublication.IntentSchemaOther
	switch pending.Schema {
	case 1:
		schema = importpublication.IntentSchemaSchema1
	case 2:
		schema = importpublication.IntentSchemaSchema2
	}
	countsValid := pending.Record.Files >= 0 && pending.Record.Tasks >= 0 &&
		pending.Record.AddedTasks >= 0 && pending.Record.AddedTasks <= pending.Record.Tasks
	return importpublication.ValidateIntent{
		Schema:              schema,
		SnapshotValid:       validImportDigest(pending.Record.Snapshot),
		EmptyDigestValid:    validImportDigest(pending.EmptyDigest),
		TargetDigestValid:   validImportDigest(pending.TargetDigest),
		StagedDigestPresent: pending.StagedDigest != "",
		StagedDigestValid:   validImportDigest(pending.StagedDigest),
		SourceNonEmpty:      pending.Record.Source != "",
		CountsValid:         countsValid,
	}
}

func validateImportPublicationIntent(pending importPublication) bool {
	_, ok := stepImportPublication(projectImportIntent(pending))
	return ok
}

func decideImportPublicationStep(proj importPubProjection) importpublication.PubAction {
	next, _ := stepImportPublication(importpublication.DecideStep{
		IntentPresent: proj.intentPresent,
		IntentValid:   proj.intentValid,
		SameDigest:    proj.sameDigest,
		Board:         proj.board,
		Staging:       proj.staging,
		Backup:        proj.backup,
		Receipt:       proj.receipt,
	})
	return next.Action
}

func decideImportSettleFailure(simulatedCrash, intentReadErr, intentPresent, recoverErr bool) importpublication.SettleAction {
	next, _ := stepImportPublication(importpublication.SettleFailure{
		SimulatedCrash: simulatedCrash,
		IntentReadErr:  intentReadErr,
		IntentPresent:  intentPresent,
		RecoverErr:     recoverErr,
	})
	return next.Settle
}

func (p *project) observeImportRecord(record importRecord) (importpublication.ReceiptState, error) {
	var present importRecord
	found, err := readJSON(p.root, importRecordPath(record.Snapshot), &present)
	if err != nil {
		return 0, err
	}
	if !found {
		return importpublication.ReceiptStateAbsent, nil
	}
	sameTime := record.ImportedAt.Equal(present.ImportedAt)
	present.ImportedAt = record.ImportedAt
	if !sameTime || !reflect.DeepEqual(record, present) {
		return importpublication.ReceiptStateConflicts, nil
	}
	return importpublication.ReceiptStateMatches, nil
}

// observeImportPublication projects the current disk state into an
// importPubProjection with at most one digest scan per existing directory.
// Early returns on invalid intent, mismatched board digest, conflicting
// receipt, or recorded-without-published rely on the kernel independence
// lemmas so error precedence matches pre-kernel behavior without extra scans.
// After the receipt matches, backup and staging are projected by presence only
// so partial post-recorded removals still converge.
func (p *project) observeImportPublication(pending importPublication) (importPubProjection, error) {
	proj := importPubProjection{
		intentPresent: true,
		intentValid:   validateImportPublicationIntent(pending),
	}
	if !proj.intentValid {
		return proj, nil
	}
	proj.sameDigest = pending.targetDigest() == pending.stagedDigest()
	staging, backup := filepath.Join(p.root, "board.import"), filepath.Join(p.root, "board.before-import")
	boardExists, err := importDirectoryExists(p.root, p.board)
	if err != nil {
		return importPubProjection{}, err
	}
	if boardExists {
		_, digest, err := snapshotTree(p.board)
		if err != nil {
			return importPubProjection{}, err
		}
		switch {
		case digest == pending.stagedDigest():
			// When targetDigest == stagedDigest (empty import or zero-add merge),
			// board projects as staged so the two directory renames are skipped.
			proj.board = importpublication.BoardStateStaged
		case digest == pending.targetDigest():
			proj.board = importpublication.BoardStateTarget
		default:
			proj.board = importpublication.BoardStateOther
			return proj, nil
		}
	}
	receipt, err := p.observeImportRecord(pending.Record)
	if err != nil {
		return importPubProjection{}, err
	}
	proj.receipt = receipt
	if receipt == importpublication.ReceiptStateConflicts ||
		(receipt == importpublication.ReceiptStateMatches && proj.board != importpublication.BoardStateStaged) {
		return proj, nil
	}
	backupExists, err := importDirectoryExists(p.root, backup)
	if err != nil {
		return importPubProjection{}, err
	}
	if backupExists {
		if receipt == importpublication.ReceiptStateMatches {
			proj.backup = importpublication.BackupStatePartial
		} else {
			_, digest, err := snapshotTree(backup)
			if err != nil {
				return importPubProjection{}, err
			}
			if digest == pending.targetDigest() {
				proj.backup = importpublication.BackupStateTarget
			} else {
				proj.backup = importpublication.BackupStateOther
			}
		}
	}
	stageExists, err := importDirectoryExists(p.root, staging)
	if err != nil {
		return importPubProjection{}, err
	}
	if stageExists {
		if receipt == importpublication.ReceiptStateMatches {
			proj.staging = importpublication.StagingStatePartial
		} else {
			_, digest, err := snapshotTree(staging)
			if err != nil {
				return importPubProjection{}, err
			}
			if digest == pending.stagedDigest() {
				proj.staging = importpublication.StagingStateStaged
			} else {
				proj.staging = importpublication.StagingStateOther
			}
		}
	}
	return proj, nil
}

func (p *project) executeImportPublication(pending importPublication, proj importPubProjection) error {
	staging, backup := filepath.Join(p.root, "board.import"), filepath.Join(p.root, "board.before-import")
	recordedCheckpointFired := false
	fireRecordedCheckpoint := func() error {
		if recordedCheckpointFired {
			return nil
		}
		recordedCheckpointFired = true
		return p.server.importCheckpoint("recorded")
	}
	for {
		switch decideImportPublicationStep(proj) {
		case importpublication.PubActionDone:
			return nil
		case importpublication.PubActionDiscardStaging:
			p.discardImportStaging()
			proj.staging = importpublication.StagingStateAbsent
		case importpublication.PubActionRenameBoardToBackup:
			if err := os.Rename(p.board, backup); err != nil {
				return err
			}
			proj.board = importpublication.BoardStateAbsent
			proj.backup = importpublication.BackupStateTarget
			if err := p.server.importCheckpoint("backup-renamed"); err != nil {
				return err
			}
		case importpublication.PubActionRenameStagingToBoard:
			if err := os.Rename(staging, p.board); err != nil {
				return err
			}
			proj.board = importpublication.BoardStateStaged
			proj.staging = importpublication.StagingStateAbsent
			if err := p.server.importCheckpoint("published"); err != nil {
				return err
			}
		case importpublication.PubActionWriteRecord:
			if err := writeJSON(p.root, importRecordPath(pending.Record.Snapshot), pending.Record); err != nil {
				return err
			}
			proj.receipt = importpublication.ReceiptStateMatches
			if err := fireRecordedCheckpoint(); err != nil {
				return err
			}
		case importpublication.PubActionRemoveStaging:
			if err := fireRecordedCheckpoint(); err != nil {
				return err
			}
			if err := removeImportDirectory(p.root, staging); err != nil {
				return err
			}
			proj.staging = importpublication.StagingStateAbsent
		case importpublication.PubActionRemoveBackup:
			if err := fireRecordedCheckpoint(); err != nil {
				return err
			}
			if err := removeImportDirectory(p.root, backup); err != nil {
				return err
			}
			proj.backup = importpublication.BackupStateAbsent
		case importpublication.PubActionRemoveIntent:
			if err := fireRecordedCheckpoint(); err != nil {
				return err
			}
			if err := p.recordImportReset(pending); err != nil {
				return err
			}
			if err := p.server.importCheckpoint("event-recorded"); err != nil {
				return err
			}
			if _, err := fs.RemoveRegularFileIfExists(p.root, filepath.Join(p.root, "control", "import-pending.json")); err != nil {
				return err
			}
			proj.intentPresent = false
		case importpublication.PubActionRejectInvalidIntent:
			return errors.New("invalid import publication intent")
		case importpublication.PubActionRejectBoardDigest:
			return errors.New("import destination differs from both the original board and the prepared snapshot")
		case importpublication.PubActionRejectRecordConflict:
			return errors.New("import record conflicts with the publication intent")
		case importpublication.PubActionRejectRecordedWithoutPublished:
			return errors.New("recorded import is missing its published board")
		case importpublication.PubActionRejectBackupConflict:
			return errors.New("import backup conflicts with the publication intent")
		case importpublication.PubActionRejectMissingStaging:
			return errors.New("prepared import staging directory is missing")
		case importpublication.PubActionRejectStagingDigest:
			return errors.New("prepared import staging digest changed")
		case importpublication.PubActionRejectMissingBoard:
			return errors.New("import lost its original board")
		default:
			return errors.New("unexpected import publication decision")
		}
	}
}
