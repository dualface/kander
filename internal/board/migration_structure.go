package board

import (
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/formmigration"
)

// Only ordinary non-card files are harmless to init when there is no migration.
// Missing specs, conflicting IDs, reparse points and migration artifacts retain
// their failure semantics; none is selected, removed or silently ignored.
func migrationStructure(root string, b Board, changes bool) error {
	allHarmless := true
	messages := make([]string, 0, len(b.Problems))
	for _, problem := range b.Problems {
		messages = append(messages, problem.Message)
		regular, err := fs.RegularFileExists(root, problem.Path)
		if err != nil || !regular || strings.HasSuffix(filepath.Base(problem.Path), "-task.md") {
			allHarmless = false
		}
	}
	switch formMigrationAction(formmigration.StructureDecision{
		HasProblems:      len(b.Problems) > 0,
		HasChanges:       changes,
		HasBlocked:       len(b.Blocked) > 0,
		AllHarmlessFiles: allHarmless,
	}) {
	case formmigration.MigrationActionAllow:
		return nil
	case formmigration.MigrationActionWarnIgnore:
		remark(root, "board_invalid_entries", t("board.kander_warning_ignored_invalid_entries_run_kander_check_for", itoa(len(b.Problems))))
		return nil
	default:
		return kanbanError("board.migration_structure", strings.Join(messages, "\n"))
	}
}
