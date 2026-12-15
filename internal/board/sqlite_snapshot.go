package board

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
	"path/filepath"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
	"modernc.org/sqlite/vfs"
)

const (
	boardSQLiteHeaderMagic    = "SQLite format 3\x00"
	boardSQLiteHeaderSize     = 100
	boardWALHeaderSize        = 32
	boardWALFrameHdrSize      = 24
	boardWALMagicLE           = 0x377f0682
	boardWALMagicBE           = 0x377f0683
	boardWALFormatVersion     = 3007000
	boardJournalHeaderMinSize = 28
	snapshotMaxAttempts       = 8
	boardOverlayVirtualName   = "project.sqlite"
)

var boardRollbackJournalMagic = [8]byte{0xd9, 0xd5, 0x05, 0xf9, 0x20, 0xa1, 0x63, 0xd7}

var (
	beforeBoardOverlayWALOpenHook  func()
	afterBoardSnapshotCallbackHook func()
)

func WithReadOnlySnapshot(dbPath string, fn func(*ReadTx) error) error {
	return WithReadOnlySnapshotContext(context.Background(), dbPath, fn)
}

func WithReadOnlySnapshotContext(ctx context.Context, dbPath string, fn func(*ReadTx) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(dbPath) == "" {
		return errors.New("board: database path is required")
	}
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		return err
	}
	absDir := filepath.Dir(absPath)
	exists, err := fs.DirectoryExists(absDir, absDir)
	if err != nil {
		return err
	}
	if !exists {
		return os.ErrNotExist
	}

	var lastErr error
	for attempt := range snapshotMaxAttempts {
		if err := ctx.Err(); err != nil {
			return err
		}
		files, err := inspectStoreFiles(absDir, absPath)
		if err != nil {
			return err
		}
		if !files.main && files.anySidecar() {
			return storeCorruptError(absPath, "database file is missing while SQLite sidecar files exist")
		}
		if !files.main {
			return os.ErrNotExist
		}
		err = withBoardReadOnlySnapshotOnce(ctx, absDir, absPath, files, func(q storeQueryRunner) error {
			if err := verifyProjectStoreSchema(ctx, q, absPath); err != nil {
				return err
			}
			return fn(&ReadTx{ctx: ctx, q: q})
		})
		if err == nil {
			return nil
		}
		if !errors.Is(err, ErrSnapshotChanged) {
			return err
		}
		lastErr = err
		if attempt+1 < snapshotMaxAttempts {
			timer := time.NewTimer(time.Duration(attempt+1) * 10 * time.Millisecond)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			}
		}
	}
	return lastErr
}

func withBoardReadOnlySnapshotOnce(ctx context.Context, absDir, path string, files storeFilePresence, fn func(storeQueryRunner) error) error {
	if !files.wal && !files.journal {
		return withBoardImmutableSnapshot(ctx, absDir, path, fn)
	}
	return withBoardOverlaySnapshot(ctx, absDir, path, fn)
}

func withBoardImmutableSnapshot(ctx context.Context, absDir, path string, fn func(storeQueryRunner) error) error {
	pre, err := captureBoardDBStamp(absDir, path)
	if err != nil {
		return err
	}
	if !pre.main.exists {
		return fmt.Errorf("%w: %s disappeared before read-only inspection", ErrSnapshotChanged, path)
	}
	if pre.wal.exists || pre.journal.exists {
		return fmt.Errorf("%w: %s sidecar appeared before immutable read", ErrSnapshotChanged, path)
	}

	db, err := openStoreReaderDB(path, true)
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

	if afterBoardSnapshotCallbackHook != nil {
		afterBoardSnapshotCallbackHook()
	}

	post, postErr := captureBoardDBStamp(absDir, path)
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

func withBoardOverlaySnapshot(ctx context.Context, absDir, path string, fn func(storeQueryRunner) error) error {
	pre, err := captureBoardDBStamp(absDir, path)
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

	if beforeBoardOverlayWALOpenHook != nil {
		beforeBoardOverlayWALOpenHook()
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

	mid, err := captureBoardDBStamp(absDir, path)
	if err != nil {
		return err
	}
	if !pre.equal(mid) {
		return fmt.Errorf("%w: %s changed between reading main database and sidecars", ErrSnapshotChanged, path)
	}

	overlay, err := buildBoardOverlayFS(boardOverlayVirtualName, mainFile, walFile, journalFile)
	if err != nil {
		return err
	}

	vfsName, vfsFS, err := vfs.New(overlay)
	if err != nil {
		return err
	}
	defer vfsFS.Close()

	dsn := "file:" + boardOverlayVirtualName + "?vfs=" + vfsName + "&mode=ro&immutable=1&_pragma=query_only(1)"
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

	if afterBoardSnapshotCallbackHook != nil {
		afterBoardSnapshotCallbackHook()
	}

	post, postErr := captureBoardDBStamp(absDir, path)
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

type boardFileStamp struct {
	exists bool
	info   os.FileInfo
	size   int64
	modNS  int64
	prefix []byte
}

func (a boardFileStamp) equal(b boardFileStamp) bool {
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

type boardDBStamp struct {
	main    boardFileStamp
	wal     boardFileStamp
	journal boardFileStamp
}

func (a boardDBStamp) equal(b boardDBStamp) bool {
	return a.main.equal(b.main) && a.wal.equal(b.wal) && a.journal.equal(b.journal)
}

func captureBoardDBStamp(absDir, path string) (boardDBStamp, error) {
	mainStamp, err := captureBoardFileStamp(absDir, path, boardSQLiteHeaderSize)
	if err != nil {
		return boardDBStamp{}, err
	}
	walStamp, err := captureBoardFileStamp(absDir, path+"-wal", boardWALHeaderSize)
	if err != nil {
		return boardDBStamp{}, err
	}
	journalStamp, err := captureBoardFileStamp(absDir, path+"-journal", boardWALHeaderSize)
	if err != nil {
		return boardDBStamp{}, err
	}
	return boardDBStamp{main: mainStamp, wal: walStamp, journal: journalStamp}, nil
}

func captureBoardFileStamp(absDir, path string, prefixLimit int) (boardFileStamp, error) {
	f, err := fs.OpenSharedRegularFileIfExists(absDir, path)
	if err != nil {
		return boardFileStamp{}, err
	}
	if f == nil {
		return boardFileStamp{exists: false}, nil
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return boardFileStamp{}, err
	}
	readLen := int(min(info.Size(), int64(prefixLimit)))
	var prefix []byte
	if readLen > 0 {
		prefix = make([]byte, readLen)
		n, err := f.ReadAt(prefix, 0)
		if err != nil && !errors.Is(err, io.EOF) {
			return boardFileStamp{}, err
		}
		prefix = prefix[:n]
	}
	return boardFileStamp{
		exists: true,
		info:   info,
		size:   info.Size(),
		modNS:  info.ModTime().UnixNano(),
		prefix: prefix,
	}, nil
}

type boardOverlayPage struct {
	file   *os.File
	offset int64
}

type boardOverlayFS struct {
	name           string
	mainFile       *os.File
	pageSize       int64
	totalSize      int64
	modTime        time.Time
	pages          map[uint32]boardOverlayPage
	patchWALHeader bool
}

func buildBoardOverlayFS(name string, mainFile, walFile, journalFile *os.File) (*boardOverlayFS, error) {
	mainInfo, err := mainFile.Stat()
	if err != nil {
		return nil, err
	}
	mainSize := mainInfo.Size()
	overlay := &boardOverlayFS{
		name:      name,
		mainFile:  mainFile,
		totalSize: mainSize,
		modTime:   mainInfo.ModTime(),
	}

	var mainHdr [boardSQLiteHeaderSize]byte
	var mainPageSize int64
	if mainSize >= boardSQLiteHeaderSize {
		if _, err := mainFile.ReadAt(mainHdr[:], 0); err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		if string(mainHdr[:16]) == boardSQLiteHeaderMagic {
			mainPageSize = parseBoardSQLitePageSize(mainHdr[16:18])
		}
	}

	pageSize := mainPageSize
	pages := make(map[uint32]boardOverlayPage)

	if journalFile != nil {
		journalInfo, err := journalFile.Stat()
		if err != nil {
			return nil, err
		}
		jPages, dbPages, hasHot, jPageSize, err := parseBoardHotRollbackJournal(journalFile, journalInfo.Size(), mainPageSize)
		if err != nil {
			return nil, err
		}
		if hasHot {
			pageSize = jPageSize
			overlay.totalSize = int64(dbPages) * pageSize
			for pgno, off := range jPages {
				pages[pgno] = boardOverlayPage{file: journalFile, offset: off}
			}
		}
	}

	if pageSize == 0 && mainSize == 0 && walFile != nil {
		var walHdr [boardWALHeaderSize]byte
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

	if walFile != nil {
		walInfo, err := walFile.Stat()
		if err != nil {
			return nil, err
		}
		walPages, committedDBPages, err := parseBoardCommittedWALFrames(walFile, walInfo.Size(), pageSize)
		if err != nil {
			return nil, err
		}
		if committedDBPages > 0 {
			overlay.totalSize = int64(committedDBPages) * pageSize
			maps.DeleteFunc(pages, func(k uint32, _ boardOverlayPage) bool {
				return k > committedDBPages
			})
		}
		for pgno, off := range walPages {
			pages[pgno] = boardOverlayPage{file: walFile, offset: off}
		}
	}
	overlay.pages = pages

	if overlay.totalSize >= boardSQLiteHeaderSize {
		var page1Hdr [20]byte
		if src, ok := overlay.pages[1]; ok {
			if _, err := src.file.ReadAt(page1Hdr[:], src.offset); err == nil {
				overlay.patchWALHeader = string(page1Hdr[:16]) == boardSQLiteHeaderMagic && page1Hdr[18] == 2 && page1Hdr[19] == 2
			}
		} else if mainSize >= boardSQLiteHeaderSize {
			overlay.patchWALHeader = string(mainHdr[:16]) == boardSQLiteHeaderMagic && mainHdr[18] == 2 && mainHdr[19] == 2
		}
	}
	return overlay, nil
}

func parseBoardHotRollbackJournal(journalFile *os.File, journalSize, mainPageSize int64) (map[uint32]int64, uint32, bool, int64, error) {
	if journalSize < boardJournalHeaderMinSize {
		return nil, 0, false, mainPageSize, nil
	}
	var hdr [boardJournalHeaderMinSize]byte
	if _, err := journalFile.ReadAt(hdr[:], 0); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, 0, false, mainPageSize, nil
		}
		return nil, 0, false, mainPageSize, err
	}
	if !bytes.Equal(hdr[:8], boardRollbackJournalMagic[:]) {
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
			if !bytes.Equal(segHdr[:8], boardRollbackJournalMagic[:]) {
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
			if boardRollbackJournalChecksum(cksumInit, pageData) != wantCksum {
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

func boardRollbackJournalChecksum(cksumInit uint32, page []byte) uint32 {
	sum := cksumInit
	for i := len(page) - 200; i > 0; i -= 200 {
		sum += uint32(page[i])
	}
	return sum
}

func parseBoardSQLitePageSize(raw []byte) int64 {
	v := int64(binary.BigEndian.Uint16(raw))
	if v == 1 {
		return 65536
	}
	if v < 512 || v > 65536 || v&(v-1) != 0 {
		return 0
	}
	return v
}

func parseBoardCommittedWALFrames(walFile *os.File, walSize, pageSize int64) (map[uint32]int64, uint32, error) {
	if walSize < boardWALHeaderSize {
		return nil, 0, nil
	}
	var hdr [boardWALHeaderSize]byte
	if _, err := walFile.ReadAt(hdr[:], 0); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, 0, nil
		}
		return nil, 0, err
	}

	var bigEndian bool
	switch binary.BigEndian.Uint32(hdr[0:4]) {
	case boardWALMagicLE:
		bigEndian = false
	case boardWALMagicBE:
		bigEndian = true
	default:
		return nil, 0, nil
	}
	if binary.BigEndian.Uint32(hdr[4:8]) != boardWALFormatVersion {
		return nil, 0, nil
	}
	if int64(binary.BigEndian.Uint32(hdr[8:12])) != pageSize {
		return nil, 0, nil
	}

	salt1 := binary.BigEndian.Uint32(hdr[16:20])
	salt2 := binary.BigEndian.Uint32(hdr[20:24])
	hdrCk1 := binary.BigEndian.Uint32(hdr[24:28])
	hdrCk2 := binary.BigEndian.Uint32(hdr[28:32])
	s0, s1 := boardWALChecksum(hdr[0:24], 0, 0, bigEndian)
	if s0 != hdrCk1 || s1 != hdrCk2 {
		return nil, 0, nil
	}

	frameSize := boardWALFrameHdrSize + pageSize
	buf := make([]byte, frameSize)
	committed := make(map[uint32]int64)
	pending := make(map[uint32]int64)
	var committedDBPages uint32

	for offset := int64(boardWALHeaderSize); offset+frameSize <= walSize; offset += frameSize {
		if _, err := walFile.ReadAt(buf, offset); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, 0, err
		}
		fh := buf[:boardWALFrameHdrSize]
		pd := buf[boardWALFrameHdrSize:]
		pgno := binary.BigEndian.Uint32(fh[0:4])
		dbSize := binary.BigEndian.Uint32(fh[4:8])
		fSalt1 := binary.BigEndian.Uint32(fh[8:12])
		fSalt2 := binary.BigEndian.Uint32(fh[12:16])
		fCk1 := binary.BigEndian.Uint32(fh[16:20])
		fCk2 := binary.BigEndian.Uint32(fh[20:24])

		if pgno == 0 || fSalt1 != salt1 || fSalt2 != salt2 {
			break
		}
		s0, s1 = boardWALChecksum(fh[0:8], s0, s1, bigEndian)
		s0, s1 = boardWALChecksum(pd, s0, s1, bigEndian)
		if s0 != fCk1 || s1 != fCk2 {
			break
		}

		pending[pgno] = offset + boardWALFrameHdrSize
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

func boardWALChecksum(data []byte, s0, s1 uint32, bigEndian bool) (uint32, uint32) {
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

func (o *boardOverlayFS) Open(name string) (iofs.File, error) {
	if name != o.name {
		return nil, &iofs.PathError{Op: "open", Path: name, Err: iofs.ErrNotExist}
	}
	return &boardOverlayFile{overlay: o}, nil
}

type boardOverlayFile struct {
	overlay *boardOverlayFS
	offset  int64
}

func (f *boardOverlayFile) Stat() (iofs.FileInfo, error) {
	return boardOverlayFileInfo{
		name:    f.overlay.name,
		size:    f.overlay.totalSize,
		modTime: f.overlay.modTime,
	}, nil
}

func (f *boardOverlayFile) Close() error { return nil }

func (f *boardOverlayFile) Seek(offset int64, whence int) (int64, error) {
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

func (f *boardOverlayFile) Read(p []byte) (int, error) {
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

type boardOverlayFileInfo struct {
	name    string
	size    int64
	modTime time.Time
}

func (fi boardOverlayFileInfo) Name() string        { return fi.name }
func (fi boardOverlayFileInfo) Size() int64         { return fi.size }
func (fi boardOverlayFileInfo) Mode() iofs.FileMode { return 0o400 }
func (fi boardOverlayFileInfo) ModTime() time.Time  { return fi.modTime }
func (fi boardOverlayFileInfo) IsDir() bool         { return false }
func (fi boardOverlayFileInfo) Sys() any            { return nil }
