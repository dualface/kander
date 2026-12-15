package board

import (
	"context"
	"errors"
	"os"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/fs"
)

func openOptionalSnapshotLock(ctx context.Context, root, path string, shared bool) (held heldLock, ok bool, err error) {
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
	return heldLock{file: f, lock: l}, true, nil
}

func existingJournalFiles(root string, partitions ...string) ([]journalFile, error) {
	var files []journalFile
	for _, partition := range partitions {
		partFiles, err := journalFilesIn(root, partition)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) && !errors.Is(err, fs.ErrUnsafe) {
				continue
			}
			return nil, err
		}
		files = append(files, partFiles...)
	}
	return files, nil
}

func readExistingPendingRecords(root string) ([]OperationRecord, error) {
	files, err := existingJournalFiles(root, "", "pending")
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

func WithImportSnapshot(ctx context.Context, root string, fn func() error) (err error) {
	var locks lockSet
	if bl, ok, err := openOptionalSnapshotLock(ctx, root, control(root, "locks", "board.lock"), false); err != nil {
		return err
	} else if ok {
		locks = append(locks, bl)
	}
	defer func() { err = errors.Join(err, locks.close()) }()
	var journal lockSet
	if jl, ok, err := openOptionalSnapshotLock(ctx, root, control(root, "locks", "journal.lock"), true); err != nil {
		return err
	} else if ok {
		journal = append(journal, jl)
	}
	records, readErr := readExistingPendingRecords(root)
	if err := errors.Join(readErr, journal.close()); err != nil {
		return err
	}
	for _, record := range records {
		if record.Phase == "prepared" {
			return kanbanError("board.transaction_pending", record.ID)
		}
	}
	return fn()
}

func InspectImportCards(root string) (Board, error) { return scan(root) }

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
	files, err := existingJournalFiles(root, "", "pending", "committed")
	if err != nil {
		return err
	}
	for _, file := range files {
		if file.partition != "committed" {
			return errors.New("import journal was not recovered before upload")
		}
		if _, err := readJournalRecord(root, file); err != nil {
			return err
		}
	}
	return nil
}
