package board

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/formmigration"
)

func formMigrationAction(event formmigration.Event) formmigration.MigrationAction {
	next, _ := formmigration.Step(formmigration.State{}, event, formmigration.Params{})
	return next.Action
}

// FormMigration is a redo operation owned by the normal board journal. Staging
// lives on the same volume under .kander/migrations/<operation>/<task>/spec.md.
// Source removal and target publication are separate, recoverable steps.
type FormMigration struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Before   string `json:"before"`
	After    string `json:"after"`
	Rewrite  string `json:"rewrite,omitempty"`
	Original string `json:"original,omitempty"`
}

// InitOptions records an operator's explicit maintenance-window acknowledgement.
// It cannot prove that arbitrary external editors or old agents have stopped.
type InitOptions struct {
	Maintenance bool
	// Pruned receives the archive cleanup init runs after migration, which
	// also resumes cleanups an interrupted archive left behind.
	Pruned *PruneReport
}

func maintenanceRequired(state string) bool { return state == "working" || state == "review" }

// MigrateCards takes exclusive board access before recovery, preflight and all
// publications. Cooperating readers/writers cannot observe the internal gap.
func MigrateCards(root string, options InitOptions) (count int, err error) {
	locks, err := acquire(root, LockScope{ExclusiveBoard: true})
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, locks.close()) }()
	count, err = recoverMigrationRecords(root, options)
	if err != nil {
		return count, err
	}
	b, err := scan(root)
	if err != nil {
		return count, err
	}
	record, err := planMigration(root, b)
	if err != nil {
		return count, err
	}
	if err := migrationStructure(root, b, len(record.Revisions) > 0); err != nil {
		return count, err
	}
	if len(record.Revisions) == 0 {
		return count, nil
	}
	// Even an unchanged active card can have an in-flight legacy writer. Require
	// the whole board's execution/delivery window to be quiet before migration.
	var active []string
	if !options.Maintenance {
		for _, e := range b.Entries {
			if maintenanceRequired(e.State) {
				active = append(active, e.TaskID)
			}
		}
	}
	if formMigrationAction(formmigration.WindowDecision{
		Acknowledged:   options.Maintenance,
		NeedsWindow:    len(record.Revisions) > 0,
		HasActiveCards: len(active) > 0,
	}) == formmigration.MigrationActionRejectMaintenance {
		slices.Sort(active)
		return count, kanbanError("board.migration_maintenance", strings.Join(active, ", "))
	}
	path := control(root, "operations", "pending", record.ID+".json")
	if err = validateRecord(root, &record); err != nil {
		return count, err
	}
	if err = writeOperation(root, path, record, false); err != nil {
		return count, err
	}
	if err = applyRecord(root, path, &record); err != nil {
		return count, err
	}
	count += len(record.Revisions)
	return count, nil
}

func applyMigration(root string, record *OperationRecord, m FormMigration, checkpoint func(string) error) error {
	from := filepath.Join(root, m.From)
	to := filepath.Join(root, m.To)
	stageParent := control(root, "migrations", record.ID)
	stage := filepath.Join(stageParent, filepath.Base(m.To))
	stagedSpec := filepath.Join(stage, "spec.md")
	rewrite, original := migrationWriteNames(record.ID, m)
	source, sourceExists, err := fs.ReadRegularFileIfExists(root, from)
	if err != nil {
		return err
	}
	targetExists, err := fs.DirectoryExists(root, to)
	if err != nil {
		return err
	}
	stageExists, err := fs.DirectoryExists(root, stage)
	if err != nil {
		return err
	}
	srcState := formmigration.SrcStateAbsent
	if sourceExists {
		if string(source) == m.Before {
			srcState = formmigration.SrcStateBefore
		} else {
			srcState = formmigration.SrcStateOther
		}
	}
	tgtState := formmigration.TgtStateAbsent
	if targetExists {
		if !sourceExists && !stageExists {
			text, err := fs.ReadRegularFile(root, filepath.Join(to, "spec.md"))
			if err != nil {
				return err
			}
			if string(text) == m.After {
				tgtState = formmigration.TgtStateAfter
			} else {
				tgtState = formmigration.TgtStateOther
			}
		} else {
			// Target coexists with source or stage; kernel refuses without reading to/spec.md.
			tgtState = formmigration.TgtStateOther
		}
	}
	stageState := formmigration.StageStateAbsent
	if stageExists {
		stageState = formmigration.StageStateValid
		if !targetExists && srcState != formmigration.SrcStateOther {
			items, err := fs.ListDirectory(root, stage)
			if err != nil {
				return err
			}
			for _, item := range items {
				if (item.Name != "spec.md" && item.Name != rewrite && item.Name != original) || item.Kind != fs.KindFile {
					stageState = formmigration.StageStateInvalid
					break
				}
			}
		}
	}
	switch formMigrationAction(formmigration.ApplyDecision{
		Source:       srcState,
		Target:       tgtState,
		Stage:        stageState,
		StageHasFile: false,
	}) {
	case formmigration.MigrationActionDone:
		return nil
	case formmigration.MigrationActionCreateStage:
		if err = fs.EnsurePrivateDirectory(root, stageParent, true); err != nil {
			return err
		}
		if err = fs.CreatePrivateDirectory(root, stage); err != nil {
			return err
		}
		stageState = formmigration.StageStateValid
	case formmigration.MigrationActionMoveSource, formmigration.MigrationActionRewrite:
		// Stage directory already exists and passed listing validation.
	default:
		if targetExists {
			return kanbanError("board.transaction_conflict", m.To)
		}
		if stageState == formmigration.StageStateInvalid {
			return kanbanError("board.transaction_conflict", stage)
		}
		return kanbanError("board.transaction_conflict", m.From)
	}
	if err := checkpoint("migration-stage"); err != nil {
		return err
	}
	_, specExists, err := fs.ReadRegularFileIfExists(root, stagedSpec)
	if err != nil {
		return err
	}
	stageHasFile := specExists
	if sourceExists && !stageHasFile {
		for _, name := range []string{rewrite, original} {
			if present, err := fs.RegularFileExists(root, filepath.Join(stage, name)); err != nil {
				return err
			} else if present {
				stageHasFile = true
				break
			}
		}
	}
	switch formMigrationAction(formmigration.ApplyDecision{
		Source:       srcState,
		Target:       formmigration.TgtStateAbsent,
		Stage:        stageState,
		StageHasFile: stageHasFile,
	}) {
	case formmigration.MigrationActionMoveSource:
		if err = fs.Rename(root, from, stagedSpec); err != nil {
			return err
		}
	case formmigration.MigrationActionRewrite:
		// Source was already moved into staging on an earlier attempt.
	default:
		return kanbanError("board.transaction_conflict", m.From)
	}
	if err := checkpoint("migration-source"); err != nil {
		return err
	}
	if err := rewriteMigrationDocument(root, stage, record.ID, m, checkpoint); err != nil {
		return err
	}

	if err := checkpoint("migration-size"); err != nil {
		return err
	}
	if err := fs.Rename(root, stage, to); err != nil {
		return err
	}
	return checkpoint("migration-publish")
}

func validateMigration(root string, record *OperationRecord, m FormMigration) error {
	if m.Rewrite != "" && m.Rewrite != "spec.write-"+record.ID || m.Original != "" && m.Original != "spec.original-"+record.ID {
		return kanbanError("board.transaction_invalid", m.To)
	}

	if filepath.Base(record.ID) != record.ID || strings.HasPrefix(record.ID, ".") || strings.ContainsAny(record.ID, "\\:/") {
		return kanbanError("board.transaction_invalid", record.ID)
	}

	if _, err := safeRecordPath(root, m.From); err != nil {
		return err
	}
	if _, err := safeRecordPath(root, m.To); err != nil {
		return err
	}
	parts := strings.Split(filepath.ToSlash(m.To), "/")
	if len(parts) != 2 || !taskIDRe.MatchString(parts[1]) || m.From != m.To+".md" || record.Revisions[parts[1]] == 0 {
		return kanbanError("board.transaction_invalid", m.From)
	}
	size, err := taskSize(Entry{Path: m.From, TaskID: parts[1]}, m.Before)
	if err != nil {
		return err
	}
	expected, err := relocateMarkdown(addSize(m.Before, size), filepath.Join(root, m.From), filepath.Join(root, m.To, "spec.md"), migrationPathMap(root, record))
	if err != nil {
		return err
	}
	if m.After != expected {
		return kanbanError("board.transaction_invalid", m.To)
	}
	return nil
}

func validateMigrationStaging(root string, records []OperationRecord) error {
	known := make(map[string]OperationRecord, len(records))
	for _, record := range records {
		known[record.ID] = record
	}
	items, err := fs.ListDirectory(root, control(root, "migrations"))
	if err != nil {
		return err
	}
	for _, item := range items {
		record, ok := known[item.Name]
		if formMigrationAction(formmigration.StagingParentDecision{
			RecordKnown:   ok,
			HasMigrations: ok && len(record.Migrations) > 0,
			IsDirectory:   item.Kind == fs.KindDirectory,
		}) != formmigration.MigrationActionAllow {
			return kanbanError("board.transaction_invalid", item.Name)
		}
		stages, err := fs.ListDirectory(root, control(root, "migrations", item.Name))
		if err != nil {
			return err
		}
		for _, stage := range stages {
			matchesTarget := false
			for _, migration := range record.Migrations {
				if stage.Name == filepath.Base(migration.To) {
					matchesTarget = true
					break
				}
			}
			if formMigrationAction(formmigration.StagingChildDecision{
				MatchesTarget:  matchesTarget,
				IsDirectory:    stage.Kind == fs.KindDirectory,
				RecordPrepared: record.Phase == "prepared",
			}) != formmigration.MigrationActionAllow {
				return kanbanError("board.transaction_conflict", stage.Name)
			}
		}
	}
	return nil
}

func requireMigrationWindow(root string, records []OperationRecord, acknowledged bool) error {
	needsWindow := false
	var active []string
	if !acknowledged {
		for _, record := range records {
			if record.Phase != "prepared" || (record.Purpose != "migration" && len(record.Migrations) == 0) {
				continue
			}
			needsWindow = true
			for _, migration := range record.Migrations {
				if maintenanceRequired(strings.Split(filepath.ToSlash(migration.From), "/")[0]) {
					active = append(active, migration.From)
				}
			}
			for _, file := range record.Files {
				if maintenanceRequired(strings.Split(filepath.ToSlash(file.Path), "/")[0]) {
					active = append(active, file.Path)
				}
			}
		}
	}
	if formMigrationAction(formmigration.WindowDecision{
		Acknowledged:   acknowledged,
		NeedsWindow:    needsWindow,
		HasActiveCards: true,
	}) == formmigration.MigrationActionAllow {
		return nil
	}
	b, err := scan(root)
	if err != nil {
		return err
	}
	for _, e := range b.Entries {
		if maintenanceRequired(e.State) {
			active = append(active, e.TaskID)
		}
	}
	if formMigrationAction(formmigration.WindowDecision{
		Acknowledged:   acknowledged,
		NeedsWindow:    needsWindow,
		HasActiveCards: len(active) > 0,
	}) == formmigration.MigrationActionRejectMaintenance {
		slices.Sort(active)
		return kanbanError("board.migration_maintenance", strings.Join(uniqueKeepOrder(active), ", "))
	}
	return nil
}
