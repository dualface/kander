package eventstore

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	iofs "io/fs"
	"maps"
	"os"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
	"modernc.org/sqlite/vfs"
)

const (
	sqliteHeaderMagic    = "SQLite format 3\x00"
	sqliteHeaderSize     = 100
	walHeaderSize        = 32
	walFrameHdrSize      = 24
	walMagicLE           = 0x377f0682
	walMagicBE           = 0x377f0683
	walFormatVersion     = 3007000
	journalHeaderMinSize = 28
)

var rollbackJournalMagic = [8]byte{0xd9, 0xd5, 0x05, 0xf9, 0x20, 0xa1, 0x63, 0xd7}

// Test hook for deterministic checkpoint interleaving tests (nil in production).
var beforeOverlayWALOpenHook func()

// withReadOnlySnapshot runs fn against a read-only view of events.sqlite that
// never creates temporary files and never writes to, checkpoints, or opens/creates
// -shm or other sidecars in absDir.
//
// When neither -wal nor -journal exists, path is opened directly with
// mode=ro&immutable=1. When -wal or -journal is present (whether an active WAL
// database, an offline crash copy retaining -shm, or a database with a hot
// rollback journal), a pure-Go read-only SQLite VFS overlays rollback-journal
// pages and committed WAL frames directly over read-only file handles without
// ever opening -shm. Both paths verify pre/post file stability and return
// ErrSnapshotChanged if the underlying database or sidecars mutated while read.
func withReadOnlySnapshot(ctx context.Context, absDir, path string, files dbFilePresence, fn func(q queryRunner) error) error {
	if !files.wal && !files.journal {
		return withImmutableReadSnapshot(ctx, absDir, path, fn)
	}
	return withOverlayReadSnapshot(ctx, absDir, path, fn)
}

func withImmutableReadSnapshot(ctx context.Context, absDir, path string, fn func(q queryRunner) error) error {
	pre, err := captureDBStamp(absDir, path)
	if err != nil {
		return err
	}
	if !pre.main.exists {
		return fmt.Errorf("%w: %s disappeared before read-only inspection", ErrSnapshotChanged, path)
	}
	if pre.wal.exists || pre.journal.exists {
		return fmt.Errorf("%w: %s sidecar appeared before immutable read", ErrSnapshotChanged, path)
	}

	db, err := openReaderDB(path, true)
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	defer db.Close()

	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()

	fnErr := fn(tx)
	_ = tx.Rollback()
	closeErr := db.Close()

	post, postErr := captureDBStamp(absDir, path)
	if postErr != nil {
		if fnErr != nil {
			return fnErr
		}
		return postErr
	}
	if !pre.equal(post) {
		return fmt.Errorf("%w: %s changed during read-only inspection", ErrSnapshotChanged, path)
	}
	if fnErr != nil {
		return fnErr
	}
	return closeErr
}

func withOverlayReadSnapshot(ctx context.Context, absDir, path string, fn func(q queryRunner) error) error {
	pre, err := captureDBStamp(absDir, path)
	if err != nil {
		return err
	}

	mainFile, err := fs.OpenSharedRegularFileIfExists(absDir, path)
	if err != nil {
		return err
	}
	if mainFile == nil {
		return fmt.Errorf("%w: %s disappeared during read-only inspection", ErrSnapshotChanged, path)
	}
	defer mainFile.Close()

	if beforeOverlayWALOpenHook != nil {
		beforeOverlayWALOpenHook()
	}

	walFile, err := fs.OpenSharedRegularFileIfExists(absDir, path+"-wal")
	if err != nil {
		return err
	}
	if walFile != nil {
		defer walFile.Close()
	}

	journalFile, err := fs.OpenSharedRegularFileIfExists(absDir, path+"-journal")
	if err != nil {
		return err
	}
	if journalFile != nil {
		defer journalFile.Close()
	}

	// Verify stability immediately after opening main and sidecar files so a
	// checkpoint or rollback between opens is caught before querying.
	mid, err := captureDBStamp(absDir, path)
	if err != nil {
		return err
	}
	if !pre.equal(mid) {
		return fmt.Errorf("%w: %s changed between reading main database and sidecars", ErrSnapshotChanged, path)
	}

	overlay, err := buildSnapshotOverlayFS(mainFile, walFile, journalFile)
	if err != nil {
		return err
	}

	vfsName, vfsFS, err := vfs.New(overlay)
	if err != nil {
		return err
	}
	defer vfsFS.Close()

	dsn := "file:" + filename + "?vfs=" + vfsName + "&mode=ro&immutable=1&_pragma=query_only(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	defer db.Close()

	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()

	fnErr := fn(tx)
	_ = tx.Rollback()
	closeErr := db.Close()

	post, postErr := captureDBStamp(absDir, path)
	if postErr != nil {
		if fnErr != nil {
			return fnErr
		}
		return postErr
	}
	if !pre.equal(post) {
		return fmt.Errorf("%w: %s changed while reading snapshot", ErrSnapshotChanged, path)
	}
	if fnErr != nil {
		return fnErr
	}
	return closeErr
}

type fileStamp struct {
	exists bool
	info   os.FileInfo
	size   int64
	modNS  int64
	prefix []byte
}

func (a fileStamp) equal(b fileStamp) bool {
	if a.exists != b.exists {
		return false
	}
	if !a.exists {
		return true
	}
	return os.SameFile(a.info, b.info) &&
		a.size == b.size &&
		a.modNS == b.modNS &&
		bytes.Equal(a.prefix, b.prefix)
}

type dbStamp struct {
	main    fileStamp
	wal     fileStamp
	journal fileStamp
}

func (a dbStamp) equal(b dbStamp) bool {
	return a.main.equal(b.main) && a.wal.equal(b.wal) && a.journal.equal(b.journal)
}

func captureDBStamp(absDir, path string) (dbStamp, error) {
	mainStamp, err := captureFileStamp(absDir, path, sqliteHeaderSize)
	if err != nil {
		return dbStamp{}, err
	}
	walStamp, err := captureFileStamp(absDir, path+"-wal", walHeaderSize)
	if err != nil {
		return dbStamp{}, err
	}
	journalStamp, err := captureFileStamp(absDir, path+"-journal", walHeaderSize)
	if err != nil {
		return dbStamp{}, err
	}
	return dbStamp{main: mainStamp, wal: walStamp, journal: journalStamp}, nil
}

func captureFileStamp(absDir, path string, prefixLimit int) (fileStamp, error) {
	f, err := fs.OpenSharedRegularFileIfExists(absDir, path)
	if err != nil {
		return fileStamp{}, err
	}
	if f == nil {
		return fileStamp{exists: false}, nil
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return fileStamp{}, err
	}
	readLen := int(min(info.Size(), int64(prefixLimit)))
	var prefix []byte
	if readLen > 0 {
		prefix = make([]byte, readLen)
		n, err := f.ReadAt(prefix, 0)
		if err != nil && !errors.Is(err, io.EOF) {
			return fileStamp{}, err
		}
		prefix = prefix[:n]
	}
	return fileStamp{
		exists: true,
		info:   info,
		size:   info.Size(),
		modNS:  info.ModTime().UnixNano(),
		prefix: prefix,
	}, nil
}

type overlayPage struct {
	file   *os.File
	offset int64
}

type snapshotOverlayFS struct {
	mainFile       *os.File
	pageSize       int64
	totalSize      int64
	modTime        time.Time
	pages          map[uint32]overlayPage
	patchWALHeader bool
}

func buildSnapshotOverlayFS(mainFile, walFile, journalFile *os.File) (*snapshotOverlayFS, error) {
	mainInfo, err := mainFile.Stat()
	if err != nil {
		return nil, err
	}
	mainSize := mainInfo.Size()
	overlay := &snapshotOverlayFS{
		mainFile:  mainFile,
		totalSize: mainSize,
		modTime:   mainInfo.ModTime(),
	}

	var mainHdr [sqliteHeaderSize]byte
	var mainPageSize int64
	if mainSize >= sqliteHeaderSize {
		if _, err := mainFile.ReadAt(mainHdr[:], 0); err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		if string(mainHdr[:16]) == sqliteHeaderMagic {
			mainPageSize = parseSQLitePageSize(mainHdr[16:18])
		}
	}

	pageSize := mainPageSize
	pages := make(map[uint32]overlayPage)

	// Apply any hot rollback journal first to undo uncommitted pages that may
	// have spilled into the main database file prior to an unclean exit.
	if journalFile != nil {
		journalInfo, err := journalFile.Stat()
		if err != nil {
			return nil, err
		}
		jPages, dbPages, hasHot, jPageSize, err := parseHotRollbackJournal(journalFile, journalInfo.Size(), mainPageSize)
		if err != nil {
			return nil, err
		}
		if hasHot {
			pageSize = jPageSize
			overlay.totalSize = int64(dbPages) * pageSize
			for pgno, off := range jPages {
				pages[pgno] = overlayPage{file: journalFile, offset: off}
			}
		}
	}

	// If the main database is still 0 bytes with an uncheckpointed WAL, learn
	// the page size from the WAL header.
	if pageSize == 0 && mainSize == 0 && walFile != nil {
		var walHdr [walHeaderSize]byte
		if _, err := walFile.ReadAt(walHdr[:], 0); err == nil {
			ps := int64(binary.BigEndian.Uint32(walHdr[8:12]))
			if ps >= 512 && ps <= 65536 && ps&(ps-1) == 0 {
				pageSize = ps
			}
		}
	}

	if pageSize == 0 {
		return overlay, nil
	}
	overlay.pageSize = pageSize

	// Overlay committed WAL frames on top of the main/rolled-back pages.
	if walFile != nil {
		walInfo, err := walFile.Stat()
		if err != nil {
			return nil, err
		}
		walPages, committedDBPages, err := parseCommittedWALFrames(walFile, walInfo.Size(), pageSize)
		if err != nil {
			return nil, err
		}
		if committedDBPages > 0 {
			overlay.totalSize = int64(committedDBPages) * pageSize
			maps.DeleteFunc(pages, func(k uint32, _ overlayPage) bool {
				return k > committedDBPages
			})
		}
		for pgno, off := range walPages {
			pages[pgno] = overlayPage{file: walFile, offset: off}
		}
	}
	overlay.pages = pages

	// Determine the effective page-1 header after journal/WAL overlay; only
	// convert WAL format markers (2, 2) to rollback markers (1, 1) in memory
	// so the read-only iVersion=1 VFS reads the overlaid view without -shm.
	if overlay.totalSize >= sqliteHeaderSize {
		var page1Hdr [20]byte
		if src, ok := overlay.pages[1]; ok {
			if _, err := src.file.ReadAt(page1Hdr[:], src.offset); err == nil {
				overlay.patchWALHeader = string(page1Hdr[:16]) == sqliteHeaderMagic && page1Hdr[18] == 2 && page1Hdr[19] == 2
			}
		} else if mainSize >= sqliteHeaderSize {
			overlay.patchWALHeader = string(mainHdr[:16]) == sqliteHeaderMagic && mainHdr[18] == 2 && mainHdr[19] == 2
		}
	}
	return overlay, nil
}

// parseHotRollbackJournal parses a SQLite hot rollback journal in read-only
// mode, following SQLite's hot-journal playback semantics (magic, header fields,
// truncation size from the first header, checksum validation, and sector-aligned
// segments). Cold/zeroed or incomplete headers are ignored.
func parseHotRollbackJournal(journalFile *os.File, journalSize, mainPageSize int64) (map[uint32]int64, uint32, bool, int64, error) {
	if journalSize < journalHeaderMinSize {
		return nil, 0, false, mainPageSize, nil
	}
	var hdr [journalHeaderMinSize]byte
	if _, err := journalFile.ReadAt(hdr[:], 0); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, 0, false, mainPageSize, nil
		}
		return nil, 0, false, mainPageSize, err
	}
	if !bytes.Equal(hdr[:8], rollbackJournalMagic[:]) {
		return nil, 0, false, mainPageSize, nil
	}

	nRec := binary.BigEndian.Uint32(hdr[8:12])
	cksumInit := binary.BigEndian.Uint32(hdr[12:16])
	dbPages := binary.BigEndian.Uint32(hdr[16:20])
	sectorSize := binary.BigEndian.Uint32(hdr[20:24])
	jPageSize := binary.BigEndian.Uint32(hdr[24:28])
	if jPageSize == 0 {
		jPageSize = uint32(mainPageSize)
	}
	if jPageSize < 512 || jPageSize > 65536 || jPageSize&(jPageSize-1) != 0 {
		return nil, 0, false, mainPageSize, nil
	}
	if sectorSize < 32 || sectorSize > 65536 || sectorSize&(sectorSize-1) != 0 {
		return nil, 0, false, mainPageSize, nil
	}
	if mainPageSize > 0 && int64(jPageSize) != mainPageSize {
		return nil, 0, false, mainPageSize, nil
	}
	if int64(sectorSize) > journalSize {
		return nil, 0, false, mainPageSize, nil
	}

	effectivePageSize := int64(jPageSize)
	recSize := int64(4) + effectivePageSize + int64(4)
	pages := make(map[uint32]int64)
	buf := make([]byte, recSize)

	hdrOff := int64(0)
	for {
		if hdrOff > 0 {
			if hdrOff+int64(sectorSize) > journalSize {
				break
			}
			var segHdr [20]byte
			if _, err := journalFile.ReadAt(segHdr[:], hdrOff); err != nil {
				if errors.Is(err, io.EOF) {
					break
				}
				return nil, 0, false, mainPageSize, err
			}
			if !bytes.Equal(segHdr[:8], rollbackJournalMagic[:]) {
				break
			}
			nRec = binary.BigEndian.Uint32(segHdr[8:12])
			cksumInit = binary.BigEndian.Uint32(segHdr[12:16])
		}

		off := hdrOff + int64(sectorSize)
		noSync := nRec == 0xffffffff
		count := int64(nRec)
		if noSync {
			count = (journalSize - off) / recSize
		}

		stopped := false
		for range count {
			if off+recSize > journalSize {
				stopped = true
				break
			}
			if _, err := journalFile.ReadAt(buf, off); err != nil {
				if errors.Is(err, io.EOF) {
					stopped = true
					break
				}
				return nil, 0, false, mainPageSize, err
			}
			pgno := binary.BigEndian.Uint32(buf[0:4])
			if pgno == 0 {
				stopped = true
				break
			}
			pageData := buf[4 : 4+effectivePageSize]
			wantCksum := binary.BigEndian.Uint32(buf[4+effectivePageSize : recSize])
			if rollbackJournalChecksum(cksumInit, pageData) != wantCksum {
				stopped = true
				break
			}
			if pgno <= dbPages {
				if _, exists := pages[pgno]; !exists {
					pages[pgno] = off + 4
				}
			}
			off += recSize
		}
		if stopped || noSync {
			break
		}
		if rem := off % int64(sectorSize); rem != 0 {
			off += int64(sectorSize) - rem
		}
		hdrOff = off
	}
	return pages, dbPages, true, effectivePageSize, nil
}

func rollbackJournalChecksum(cksumInit uint32, page []byte) uint32 {
	sum := cksumInit
	for i := len(page) - 200; i > 0; i -= 200 {
		sum += uint32(page[i])
	}
	return sum
}

func parseSQLitePageSize(raw []byte) int64 {
	v := int64(binary.BigEndian.Uint16(raw))
	if v == 1 {
		return 65536
	}
	if v < 512 || v > 65536 || v&(v-1) != 0 {
		return 0
	}
	return v
}

func parseCommittedWALFrames(walFile *os.File, walSize, pageSize int64) (map[uint32]int64, uint32, error) {
	if walSize < walHeaderSize {
		return nil, 0, nil
	}
	var hdr [walHeaderSize]byte
	if _, err := walFile.ReadAt(hdr[:], 0); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, 0, nil
		}
		return nil, 0, err
	}

	var bigEndian bool
	switch binary.BigEndian.Uint32(hdr[0:4]) {
	case walMagicLE:
		bigEndian = false
	case walMagicBE:
		bigEndian = true
	default:
		return nil, 0, nil
	}
	if binary.BigEndian.Uint32(hdr[4:8]) != walFormatVersion {
		return nil, 0, nil
	}
	if int64(binary.BigEndian.Uint32(hdr[8:12])) != pageSize {
		return nil, 0, nil
	}

	salt1 := binary.BigEndian.Uint32(hdr[16:20])
	salt2 := binary.BigEndian.Uint32(hdr[20:24])
	hdrCk1 := binary.BigEndian.Uint32(hdr[24:28])
	hdrCk2 := binary.BigEndian.Uint32(hdr[28:32])
	s0, s1 := walChecksum(hdr[0:24], 0, 0, bigEndian)
	if s0 != hdrCk1 || s1 != hdrCk2 {
		return nil, 0, nil
	}

	frameSize := walFrameHdrSize + pageSize
	buf := make([]byte, frameSize)
	committed := make(map[uint32]int64)
	pending := make(map[uint32]int64)
	var committedDBPages uint32

	for offset := int64(walHeaderSize); offset+frameSize <= walSize; offset += frameSize {
		if _, err := walFile.ReadAt(buf, offset); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, 0, err
		}
		fh := buf[:walFrameHdrSize]
		pd := buf[walFrameHdrSize:]
		pgno := binary.BigEndian.Uint32(fh[0:4])
		dbSize := binary.BigEndian.Uint32(fh[4:8])
		fSalt1 := binary.BigEndian.Uint32(fh[8:12])
		fSalt2 := binary.BigEndian.Uint32(fh[12:16])
		fCk1 := binary.BigEndian.Uint32(fh[16:20])
		fCk2 := binary.BigEndian.Uint32(fh[20:24])

		if pgno == 0 || fSalt1 != salt1 || fSalt2 != salt2 {
			break
		}
		s0, s1 = walChecksum(fh[0:8], s0, s1, bigEndian)
		s0, s1 = walChecksum(pd, s0, s1, bigEndian)
		if s0 != fCk1 || s1 != fCk2 {
			break
		}

		pending[pgno] = offset + walFrameHdrSize
		if dbSize > 0 {
			maps.Copy(committed, pending)
			clear(pending)
			committedDBPages = dbSize
			maps.DeleteFunc(committed, func(k uint32, _ int64) bool {
				return k > dbSize
			})
		}
	}
	return committed, committedDBPages, nil
}

func walChecksum(data []byte, s0, s1 uint32, bigEndian bool) (uint32, uint32) {
	for i := 0; i+8 <= len(data); i += 8 {
		var x0, x1 uint32
		if bigEndian {
			x0 = binary.BigEndian.Uint32(data[i : i+4])
			x1 = binary.BigEndian.Uint32(data[i+4 : i+8])
		} else {
			x0 = binary.LittleEndian.Uint32(data[i : i+4])
			x1 = binary.LittleEndian.Uint32(data[i+4 : i+8])
		}
		s0 += x0 + s1
		s1 += x1 + s0
	}
	return s0, s1
}

func (o *snapshotOverlayFS) Open(name string) (iofs.File, error) {
	if name != filename {
		return nil, &iofs.PathError{Op: "open", Path: name, Err: iofs.ErrNotExist}
	}
	return &snapshotOverlayFile{overlay: o}, nil
}

type snapshotOverlayFile struct {
	overlay *snapshotOverlayFS
	offset  int64
}

func (f *snapshotOverlayFile) Stat() (iofs.FileInfo, error) {
	return snapshotOverlayFileInfo{
		name:    filename,
		size:    f.overlay.totalSize,
		modTime: f.overlay.modTime,
	}, nil
}

func (f *snapshotOverlayFile) Close() error { return nil }

func (f *snapshotOverlayFile) Seek(offset int64, whence int) (int64, error) {
	var next int64
	switch whence {
	case io.SeekStart:
		next = offset
	case io.SeekCurrent:
		next = f.offset + offset
	case io.SeekEnd:
		next = f.overlay.totalSize + offset
	default:
		return 0, errors.New("invalid seek whence")
	}
	if next < 0 {
		return 0, errors.New("negative seek position")
	}
	f.offset = next
	return next, nil
}

func (f *snapshotOverlayFile) Read(p []byte) (int, error) {
	o := f.overlay
	if f.offset >= o.totalSize {
		return 0, io.EOF
	}
	rem := o.totalSize - f.offset
	target := p
	if int64(len(target)) > rem {
		target = target[:rem]
	}

	if o.pageSize == 0 {
		n, err := o.mainFile.ReadAt(target, f.offset)
		f.offset += int64(n)
		if n < len(p) && err == nil {
			err = io.EOF
		}
		return n, err
	}

	totalRead := 0
	for totalRead < len(target) {
		curOff := f.offset
		pgno := uint32(curOff/o.pageSize) + 1
		pageOff := curOff % o.pageSize
		chunk := int(min(int64(len(target)-totalRead), o.pageSize-pageOff))
		dst := target[totalRead : totalRead+chunk]

		if src, ok := o.pages[pgno]; ok {
			if _, err := src.file.ReadAt(dst, src.offset+pageOff); err != nil {
				return totalRead, err
			}
		} else {
			n, err := o.mainFile.ReadAt(dst, curOff)
			if err != nil {
				if errors.Is(err, io.EOF) {
					clear(dst[n:])
				} else {
					return totalRead, err
				}
			}
		}

		if pgno == 1 && o.patchWALHeader {
			if pageOff <= 18 && 18 < pageOff+int64(chunk) {
				dst[18-pageOff] = 1
			}
			if pageOff <= 19 && 19 < pageOff+int64(chunk) {
				dst[19-pageOff] = 1
			}
		}

		f.offset += int64(chunk)
		totalRead += chunk
	}
	if totalRead < len(p) {
		return totalRead, io.EOF
	}
	return totalRead, nil
}

type snapshotOverlayFileInfo struct {
	name    string
	size    int64
	modTime time.Time
}

func (fi snapshotOverlayFileInfo) Name() string        { return fi.name }
func (fi snapshotOverlayFileInfo) Size() int64         { return fi.size }
func (fi snapshotOverlayFileInfo) Mode() iofs.FileMode { return 0o400 }
func (fi snapshotOverlayFileInfo) ModTime() time.Time  { return fi.modTime }
func (fi snapshotOverlayFileInfo) IsDir() bool         { return false }
func (fi snapshotOverlayFileInfo) Sys() any            { return nil }
