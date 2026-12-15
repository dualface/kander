package board

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/journaldecode"
)

type importHeldLock struct {
	file *os.File
	lock *fs.ExclusiveLock
}

func closeImportLocks(locks []importHeldLock) error {
	var err error
	for i := len(locks) - 1; i >= 0; i-- {
		err = errors.Join(err, locks[i].lock.Unlock(), locks[i].file.Close())
	}
	return err
}

func openOptionalSnapshotLock(ctx context.Context, root, path string, shared bool) (held importHeldLock, ok bool, err error) {
	if err := ctx.Err(); err != nil {
		return held, false, err
	}
	f, err := fs.OpenExistingLockFile(root, path)
	if err != nil || f == nil {
		return held, false, err
	}
	var l *fs.ExclusiveLock
	if shared {
		l, err = fs.LockSharedContext(ctx, f)
	} else {
		l, err = fs.LockExclusiveContext(ctx, f)
	}
	if err != nil {
		return held, false, errors.Join(err, f.Close())
	}
	return importHeldLock{file: f, lock: l}, true, nil
}

type importJournalFile struct {
	name      string
	partition string
}

func (f importJournalFile) path(root string) string {
	if f.partition == "" {
		return control(root, "operations", f.name)
	}
	return control(root, "operations", f.partition, f.name)
}

var importJournalName = regexp.MustCompile(`^[A-Za-z0-9._-]+\.json$`)

func importJournalFilesIn(root string, partitions ...string) ([]importJournalFile, error) {
	var files []importJournalFile
	seen := map[string]bool{}
	for _, partition := range partitions {
		dir := control(root, "operations")
		if partition != "" {
			dir = control(root, "operations", partition)
		}
		entries, err := fs.ListDirectory(root, dir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) && !errors.Is(err, fs.ErrUnsafe) {
				continue
			}
			return nil, err
		}
		for _, entry := range entries {
			isPartDir := entry.Kind == fs.KindDirectory && (entry.Name == "pending" || entry.Name == "committed")
			isReg := entry.Kind == fs.KindFile
			isTemp := isReg && isAtomicTempName(entry.Name)
			nameValid := isReg && !isTemp && importJournalName.MatchString(entry.Name)
			dup := nameValid && seen[strings.ToLower(entry.Name)]
			next, _ := journaldecode.Step(journaldecode.State{}, journaldecode.EntryClassify{
				InRoot: partition == "", IsPartitionDir: isPartDir, IsRegularFile: isReg,
				IsTempFile: isTemp, NameValid: nameValid, Duplicate: dup,
			}, journaldecode.Params{})
			switch next.Action {
			case journaldecode.EntryActionSkipPartitionDir, journaldecode.EntryActionSkipTemp:
			case journaldecode.EntryActionAllow:
				seen[strings.ToLower(entry.Name)] = true
				files = append(files, importJournalFile{name: entry.Name, partition: partition})
			default:
				return nil, kanbanError("board.transaction_invalid", entry.Name)
			}
		}
	}
	return files, nil
}

func decodeImportJournalRecord(root string, file importJournalFile) (r OperationRecord, err error) {
	data, err := fs.ReadRegularFile(root, file.path(root))
	if err != nil {
		return r, err
	}
	if err = json.Unmarshal(data, &r); err != nil {
		return r, err
	}
	phase := journaldecode.RecordPhaseOther
	if r.Phase == "prepared" {
		phase = journaldecode.RecordPhasePrepared
	} else if r.Phase == "committed" {
		phase = journaldecode.RecordPhaseCommitted
	}
	part := journaldecode.PartitionKindCommitted
	if file.partition == "" {
		part = journaldecode.PartitionKindLegacy
	} else if file.partition == "pending" {
		part = journaldecode.PartitionKindPending
	}
	next, _ := journaldecode.Step(journaldecode.State{}, journaldecode.DecodeRecord{
		SchemaOk: r.Schema == 1, NameMatches: r.ID+".json" == file.name, Phase: phase, Partition: part,
	}, journaldecode.Params{})
	if next.Action != journaldecode.EntryActionAllow {
		return r, kanbanError("board.transaction_invalid", file.name)
	}
	return r, nil
}

func WithImportSnapshot(ctx context.Context, root string, fn func() error) (err error) {
	var locks []importHeldLock
	if bl, ok, err := openOptionalSnapshotLock(ctx, root, control(root, "locks", "board.lock"), false); err != nil {
		return err
	} else if ok {
		locks = append(locks, bl)
	}
	defer func() { err = errors.Join(err, closeImportLocks(locks)) }()
	var journal []importHeldLock
	if jl, ok, err := openOptionalSnapshotLock(ctx, root, control(root, "locks", "journal.lock"), true); err != nil {
		return err
	} else if ok {
		journal = append(journal, jl)
	}
	files, readErr := importJournalFilesIn(root, "", "pending")
	var records []OperationRecord
	if readErr == nil {
		for _, file := range files {
			r, e := decodeImportJournalRecord(root, file)
			if e != nil {
				readErr = e
				break
			}
			records = append(records, r)
		}
	}
	if err := errors.Join(readErr, closeImportLocks(journal)); err != nil {
		return err
	}
	for _, record := range records {
		if record.Phase == "prepared" {
			return kanbanError("board.transaction_pending", record.ID)
		}
	}
	return fn()
}

func ImportCardDetails(entry Entry, raw []byte) (group, defaulted string) {
	if !utf8.Valid(raw) {
		return "", ""
	}
	text := string(raw)
	normalized, _ := normalizeLegacyCard(text)
	if entry.IsDirectory() && len(fieldLines(text, FieldSize)) == 0 {
		defaulted = DefaultedSizeText(text)
	}
	return TaskGroupFrom(normalized), defaulted
}

func CheckRecoveredImportJournal(root string) error {
	files, err := importJournalFilesIn(root, "", "pending", "committed")
	if err != nil {
		return err
	}
	for _, file := range files {
		if file.partition != "committed" {
			return errors.New("import journal was not recovered before upload")
		}
		if _, err := decodeImportJournalRecord(root, file); err != nil {
			return err
		}
	}
	return nil
}

func isAtomicTempName(name string) bool {
	if !strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".tmp") {
		return false
	}
	body := strings.TrimSuffix(strings.TrimPrefix(name, "."), ".tmp")
	i := strings.LastIndexByte(body, '.')
	if i <= 0 {
		return false
	}
	j := strings.LastIndexByte(body[:i], '.')
	if j <= 0 {
		return false
	}
	return allDigits(body[j+1:i]) && allDigits(body[i+1:])
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
