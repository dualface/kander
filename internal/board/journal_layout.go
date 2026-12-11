package board

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/journaldecode"
	"github.com/dualface/kander/v2/internal/statemachine/journalpartition"
)

var journalPartitionStep = journalpartition.Step

func journalDecodeAction(event journaldecode.Event) journaldecode.EntryAction {
	next, _ := journaldecode.Step(journaldecode.State{}, event, journaldecode.Params{})
	return next.Action
}

func journalRecordPhase(phase string) journaldecode.RecordPhase {
	switch phase {
	case "prepared":
		return journaldecode.RecordPhasePrepared
	case "committed":
		return journaldecode.RecordPhaseCommitted
	default:
		return journaldecode.RecordPhaseOther
	}
}

func journalPartitionKind(partition string) journaldecode.PartitionKind {
	switch partition {
	case "":
		return journaldecode.PartitionKindLegacy
	case "pending":
		return journaldecode.PartitionKindPending
	default:
		return journaldecode.PartitionKindCommitted
	}
}

func journalSlotState(partition, phase string, staged bool) (journalpartition.State, bool) {
	var slot journalpartition.Slot
	published := false
	switch partition {
	case "":
		switch phase {
		case "prepared":
			slot = journalpartition.SlotLegacyPrepared
		case "committed":
			slot = journalpartition.SlotLegacyCommitted
			published = true
		default:
			return journalpartition.State{}, false
		}
	case "pending":
		switch phase {
		case "prepared":
			slot = journalpartition.SlotPendingPrepared
		case "committed":
			slot = journalpartition.SlotPendingCommitted
			published = true
		default:
			return journalpartition.State{}, false
		}
	case "committed":
		if phase != "committed" {
			return journalpartition.State{}, false
		}
		slot = journalpartition.SlotCommitted
		published = true
	default:
		return journalpartition.State{}, false
	}
	return journalpartition.State{
		Slot:            slot,
		StagedMigration: staged,
		Published:       published,
	}, true
}

func journalPartitionDir(slot journalpartition.Slot) string {
	switch slot {
	case journalpartition.SlotPendingPrepared, journalpartition.SlotPendingCommitted:
		return "pending"
	case journalpartition.SlotCommitted:
		return "committed"
	default:
		return ""
	}
}

func journalPartitionOfPath(root, path string) string {
	switch filepath.Dir(filepath.Clean(path)) {
	case control(root, "operations"):
		return ""
	case control(root, "operations", "committed"):
		return "committed"
	default:
		return "pending"
	}
}

var journalName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*\.json$`)
var journalTemporaryName = regexp.MustCompile(`^\.[A-Za-z0-9][A-Za-z0-9_-]*\.json\.[0-9]+\.[0-9]+\.tmp$`)

type journalFile struct {
	name      string
	partition string
}

func (f journalFile) path(root string) string {
	return control(root, "operations", f.partition, f.name)
}

// journalFiles checks names and object types without opening record contents.
// The caller holds journal.lock until every returned path has been consumed.
func journalFiles(root string) ([]journalFile, error) {
	return journalFilesIn(root, "", "pending", "committed")
}

// journalFilesIn is journalFiles for the named partitions only.
func journalFilesIn(root string, partitions ...string) ([]journalFile, error) {
	var files []journalFile
	seen := map[string]bool{}
	for _, partition := range partitions {
		entries, err := fs.ListDirectory(root, control(root, "operations", partition))
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			key := strings.ToLower(entry.Name)
			action := journalDecodeAction(journaldecode.EntryClassify{
				InRoot:         partition == "",
				IsPartitionDir: entry.Kind == fs.KindDirectory && (entry.Name == "pending" || entry.Name == "committed"),
				IsTempFile:     entry.Kind == fs.KindFile && journalTemporaryName.MatchString(entry.Name),
				IsRegularFile:  entry.Kind == fs.KindFile,
				NameValid:      journalName.MatchString(entry.Name),
				Duplicate:      seen[key],
			})
			switch action {
			case journaldecode.EntryActionSkipPartitionDir, journaldecode.EntryActionSkipTemp:
				continue
			case journaldecode.EntryActionAllow:
				seen[key] = true
				files = append(files, journalFile{entry.Name, partition})
			default:
				return nil, kanbanError("board.transaction_invalid", entry.Name)
			}
		}
	}
	return files, nil
}

func readJournalRecord(root string, file journalFile) (r OperationRecord, err error) {
	data, err := fs.ReadRegularFile(root, file.path(root))
	if err != nil {
		return r, err
	}
	return decodeJournalRecord(data, file)
}

func decodeJournalRecord(data []byte, file journalFile) (r OperationRecord, err error) {
	if err = json.Unmarshal(data, &r); err != nil {
		return r, err
	}
	action := journalDecodeAction(journaldecode.DecodeRecord{
		SchemaOk:    r.Schema == 1,
		NameMatches: r.ID+".json" == file.name,
		Phase:       journalRecordPhase(r.Phase),
		Partition:   journalPartitionKind(file.partition),
	})
	if action != journaldecode.EntryActionAllow {
		return r, kanbanError("board.transaction_invalid", file.name)
	}
	return r, nil
}

// RequirePublishedOperation checks an operation ID taken from a result staged
// inside that operation. A prepared record cannot leave the pending partition
// until it is marked committed. Absence is normal after partitioning or pruning
// a committed record, so old durable results remain replayable.
func RequirePublishedOperation(root, id string) error {
	file := journalFile{name: id + ".json", partition: "pending"}
	nameValid := journalName.MatchString(file.name)
	if !nameValid {
		// Preserve I/O short-circuit: ask the kernel before taking the lock or touching disk.
		if _, ok := journalPartitionStep(
			journalpartition.State{Slot: journalpartition.SlotAbsent},
			journalpartition.RequirePublished{NameValid: false, RecordValid: true},
			journalpartition.Params{},
		); !ok {
			return kanbanError("board.transaction_invalid", id)
		}
	}
	return withJournalLock(root, true, func() error {
		data, found, err := fs.ReadRegularFileIfExists(root, file.path(root))
		if err != nil {
			return err
		}
		state := journalpartition.State{Slot: journalpartition.SlotAbsent}
		recordValid := true
		var decodeErr error
		if found {
			r, decErr := decodeJournalRecord(data, file)
			if decErr != nil {
				decodeErr = decErr
				recordValid = false
			} else {
				var ok bool
				state, ok = journalSlotState(file.partition, r.Phase, false)
				if !ok {
					decodeErr = kanbanError("board.transaction_invalid", file.name)
					recordValid = false
				}
			}
		}
		if _, ok := journalPartitionStep(
			state,
			journalpartition.RequirePublished{NameValid: nameValid, RecordValid: recordValid},
			journalpartition.Params{},
		); !ok {
			if !nameValid {
				return kanbanError("board.transaction_invalid", id)
			}
			if decodeErr != nil {
				return decodeErr
			}
			return kanbanError("board.transaction_pending", id)
		}
		return nil
	})
}

// readUncommittedRecords reads the records of the legacy and pending
// partitions without listing the committed one.
func readUncommittedRecords(root string) ([]OperationRecord, error) {
	files, err := journalFilesIn(root, "", "pending")
	if err != nil {
		return nil, err
	}
	records := make([]OperationRecord, 0, len(files))
	for _, file := range files {
		r, err := readJournalRecord(root, file)
		if err != nil {
			return nil, err
		}
		records = append(records, r)
	}
	return records, nil
}

func readPendingRecords(root string, warnings ...*WarningLog) ([]OperationRecord, error) {
	files, err := journalFiles(root)
	if err != nil {
		return nil, err
	}
	var records []OperationRecord
	legacy := false
	for _, file := range files {
		if file.partition == "" {
			legacy = true
		}
	}
	if legacy {
		journalWarning(root, t("board.journal_legacy"), warnings...)
	}
	for _, file := range files {
		if file.partition == "committed" {
			continue
		}
		r, err := readJournalRecord(root, file)
		if err != nil {
			return nil, err
		}
		records = append(records, r)
	}
	return records, nil
}

// partitionJournal runs only under exclusive board access after recovery
// preflight. Rename preserves legacy bytes and timestamps, one record at a time.
func partitionJournal(root string, records []OperationRecord, options InitOptions) error {
	return partitionJournalWithCheckpoint(root, records, options, func(string) error { return nil })
}

func partitionJournalWithCheckpoint(root string, records []OperationRecord, options InitOptions, checkpoint func(string) error) error {
	var files []journalFile
	if err := withJournalLock(root, true, func() (err error) { files, err = journalFiles(root); return err }); err != nil {
		return err
	}
	phases := make(map[string]string, len(records))
	for _, record := range records {
		phases[record.ID+".json"] = record.Phase
	}
	legacy := false
	for _, file := range files {
		slot := journalpartition.SlotPendingPrepared
		if file.partition == "" {
			slot = journalpartition.SlotLegacyPrepared
		} else if file.partition == "committed" {
			slot = journalpartition.SlotCommitted
		}
		if journalpartition.IsLegacy(journalpartition.State{Slot: slot}, journalpartition.Params{}) {
			legacy = true
		}
	}
	if legacy && !options.Maintenance {
		b, err := scan(root)
		if err != nil {
			return err
		}
		var active []string
		for _, entry := range b.Entries {
			if maintenanceRequired(entry.State) {
				active = append(active, entry.TaskID)
			}
		}
		hasActive := len(active) > 0
		for _, file := range files {
			state, ok := journalSlotState(file.partition, phases[file.name], false)
			if !ok {
				if file.partition == "" {
					state = journalpartition.State{Slot: journalpartition.SlotLegacyPrepared}
				} else {
					continue
				}
			}
			if _, allowed := journalPartitionStep(
				state,
				journalpartition.PartitionWindowAllowed{Maintenance: options.Maintenance, ActiveCards: hasActive},
				journalpartition.Params{},
			); !allowed {
				slices.Sort(active)
				return kanbanError("board.migration_maintenance", strings.Join(active, ", "))
			}
		}
	}
	count := 0
	err := withJournalLock(root, false, func() error {
		for _, file := range files {
			state, ok := journalSlotState(file.partition, phases[file.name], false)
			if !ok {
				return kanbanError("board.transaction_invalid", file.name)
			}
			next, move := journalPartitionStep(state, journalpartition.PartitionMove{}, journalpartition.Params{})
			if !move {
				continue
			}
			partition := journalPartitionDir(next.Slot)
			if err := fs.Rename(root, file.path(root), control(root, "operations", partition, file.name)); err != nil {
				return err
			}
			count++
			if err := checkpoint("journal-partitioned"); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		remark(root, "board_journal_partitioned", t("board.journal_partitioned", itoa(count))+"\n")
	}
	return err
}

func commitOperation(root, path string, record *OperationRecord, checkpoint func(string) error, warnings ...*WarningLog) error {
	return withJournalLock(root, false, func() error {
		state, ok := journalSlotState(journalPartitionOfPath(root, path), record.Phase, false)
		if !ok {
			return kanbanError("board.transaction_invalid", record.ID)
		}
		if next, marked := journalPartitionStep(state, journalpartition.MarkCommitted{}, journalpartition.Params{}); marked {
			state = next
			record.Phase = "committed"
			if err := writeJSON(root, path, record, true); err != nil {
				return err
			}
			if err := checkpoint("journal-committed-phase"); err != nil {
				return err
			}
		}
		if _, rename := journalPartitionStep(state, journalpartition.FinishCommitRename{}, journalpartition.Params{}); rename {
			target := control(root, "operations", "committed", record.ID+".json")
			if filepath.Clean(path) != target {
				if err := fs.Rename(root, path, target); err != nil {
					return err
				}
			}
		}
		warnJournalCleanup(root, pruneCommitted(root, checkpoint), warnings...)
		return nil
	})
}
