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
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
	"modernc.org/sqlite/vfs"
)

const (
	sqliteHeaderMagic = "SQLite format 3\x00"
	sqliteHeaderSize  = 100
	walHeaderSize     = 32
	walFrameHdrSize   = 24
	walMagicLE        = 0x377f0682
	walMagicBE        = 0x377f0683
	walFormatVersion  = 3007000
)

// Test hooks for deterministic checkpoint interleaving tests (nil in production).
var (
	beforeOverlayWALOpenHook func()
	afterLiveSnapshotTxHook  func()
)

// withReadOnlySnapshot runs fn against a read-only view of events.sqlite that
// never creates temporary files and never writes to, checkpoints, or creates
// sidecars in absDir.
//
// When allowLiveReader is true and both -wal and -shm already exist (an active
// WAL database), fn runs inside a single SQLite read-only snapshot transaction
// pinned against the source database so concurrent checkpoints cannot hide
// already-committed events.
//
// When -wal is absent, path is opened directly with mode=ro&immutable=1.
// When -wal is present on an offline copy (or during Open probing where even
// an existing -shm must remain byte-identical), a pure-Go read-only SQLite VFS
// overlays committed WAL frames directly over the read-only file handles. Both
// offline paths verify pre/post file stability and return ErrSnapshotChanged
// if the underlying database or WAL mutated while being read.
func withReadOnlySnapshot(ctx context.Context, absDir, path string, files dbFilePresence, allowLiveReader bool, fn func(q queryRunner) error) error {
	if allowLiveReader && files.wal && files.shm {
		err := withLiveSQLiteReadSnapshot(ctx, path, fn)
		if err == nil || !isSQLiteReadOnlyError(err) {
			return err
		}
		// Fall back to pure read-only WAL overlay if -shm sits on a read-only mount.
		return withWALOverlayReadSnapshot(ctx, absDir, path, fn)
	}
	if !files.wal && !files.journal {
		return withImmutableReadSnapshot(ctx, absDir, path, fn)
	}
	return withWALOverlayReadSnapshot(ctx, absDir, path, fn)
}

func isSQLiteReadOnlyError(err error) bool {
	if err == nil {
		return false
	}
	type sqliteCoder interface{ Code() int }
	var coded sqliteCoder
	if errors.As(err, &coded) && coded.Code()&0xff == 8 { // SQLITE_READONLY
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "readonly")
}

func withLiveSQLiteReadSnapshot(ctx context.Context, path string, fn func(q queryRunner) error) error {
	db, err := openReaderDB(path, false)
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

	// Issue an immediate read inside tx so SQLite acquires and pins its WAL
	// read-mark before any subsequent checkpoint or closure can proceed.
	var pinned int
	if err := tx.QueryRowContext(ctx, "SELECT 1 FROM sqlite_master LIMIT 1").Scan(&pinned); err != nil && !errors.Is(err, sql.ErrNoRows) {
		if isSQLiteCorruptError(err) {
			return corruptError(path, err.Error())
		}
		return err
	}
	if afterLiveSnapshotTxHook != nil {
		afterLiveSnapshotTxHook()
	}

	if err := fn(tx); err != nil {
		return err
	}
	return nil
}

func withImmutableReadSnapshot(ctx context.Context, absDir, path string, fn func(q queryRunner) error) error {
	pre, err := captureDBStamp(absDir, path)
	if err != nil {
		return err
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

func withWALOverlayReadSnapshot(ctx context.Context, absDir, path string, fn func(q queryRunner) error) error {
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

	// Verify stability immediately after opening both files so a checkpoint
	// between opening mainFile and walFile is caught before querying.
	mid, err := captureDBStamp(absDir, path)
	if err != nil {
		return err
	}
	if !pre.equal(mid) {
		return fmt.Errorf("%w: %s changed between reading main database and WAL", ErrSnapshotChanged, path)
	}

	overlay, err := buildWALOverlayFS(mainFile, walFile)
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
		return fmt.Errorf("%w: %s changed while reading WAL snapshot", ErrSnapshotChanged, path)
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

type walOverlayFS struct {
	mainFile       *os.File
	walFile        *os.File
	pageSize       int64
	totalSize      int64
	modTime        time.Time
	pages          map[uint32]int64
	patchWALHeader bool
}

func buildWALOverlayFS(mainFile, walFile *os.File) (*walOverlayFS, error) {
	mainInfo, err := mainFile.Stat()
	if err != nil {
		return nil, err
	}
	mainSize := mainInfo.Size()
	overlay := &walOverlayFS{
		mainFile:  mainFile,
		walFile:   walFile,
		totalSize: mainSize,
		modTime:   mainInfo.ModTime(),
	}

	var mainHdr [sqliteHeaderSize]byte
	var pageSize int64
	if mainSize == 0 && walFile != nil {
		var walHdr [walHeaderSize]byte
		if _, err := walFile.ReadAt(walHdr[:], 0); err == nil {
			ps := int64(binary.BigEndian.Uint32(walHdr[8:12]))
			if ps >= 512 && ps <= 65536 && ps&(ps-1) == 0 {
				pageSize = ps
			}
		}
		if pageSize == 0 {
			return overlay, nil
		}
	} else {
		if mainSize < sqliteHeaderSize {
			return overlay, nil
		}
		if _, err := mainFile.ReadAt(mainHdr[:], 0); err != nil {
			if errors.Is(err, io.EOF) {
				return overlay, nil
			}
			return nil, err
		}
		if string(mainHdr[:16]) != sqliteHeaderMagic {
			return overlay, nil
		}
		pageSize = parseSQLitePageSize(mainHdr[16:18])
		if pageSize == 0 {
			return overlay, nil
		}
	}
	overlay.pageSize = pageSize

	if walFile != nil {
		walInfo, err := walFile.Stat()
		if err != nil {
			return nil, err
		}
		pages, committedDBPages, err := parseCommittedWALFrames(walFile, walInfo.Size(), pageSize)
		if err != nil {
			return nil, err
		}
		overlay.pages = pages
		if committedDBPages > 0 {
			overlay.totalSize = int64(committedDBPages) * pageSize
		}
	}

	// Determine the effective page-1 header after WAL overlay; only convert
	// WAL format markers (2, 2) to rollback markers (1, 1) so the read-only
	// iVersion=1 VFS reads the pre-overlaid view without requesting -shm.
	var page1Hdr [20]byte
	if walOff, ok := overlay.pages[1]; ok {
		if _, err := walFile.ReadAt(page1Hdr[:], walOff); err == nil {
			overlay.patchWALHeader = string(page1Hdr[:16]) == sqliteHeaderMagic && page1Hdr[18] == 2 && page1Hdr[19] == 2
		}
	} else {
		overlay.patchWALHeader = mainHdr[18] == 2 && mainHdr[19] == 2
	}
	return overlay, nil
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

func (o *walOverlayFS) Open(name string) (iofs.File, error) {
	if name != filename {
		return nil, &iofs.PathError{Op: "open", Path: name, Err: iofs.ErrNotExist}
	}
	return &walOverlayFile{overlay: o}, nil
}

type walOverlayFile struct {
	overlay *walOverlayFS
	offset  int64
}

func (f *walOverlayFile) Stat() (iofs.FileInfo, error) {
	return walOverlayFileInfo{
		name:    filename,
		size:    f.overlay.totalSize,
		modTime: f.overlay.modTime,
	}, nil
}

func (f *walOverlayFile) Close() error { return nil }

func (f *walOverlayFile) Seek(offset int64, whence int) (int64, error) {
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

func (f *walOverlayFile) Read(p []byte) (int, error) {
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

		if walOff, ok := o.pages[pgno]; ok {
			if _, err := o.walFile.ReadAt(dst, walOff+pageOff); err != nil {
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

type walOverlayFileInfo struct {
	name    string
	size    int64
	modTime time.Time
}

func (fi walOverlayFileInfo) Name() string        { return fi.name }
func (fi walOverlayFileInfo) Size() int64         { return fi.size }
func (fi walOverlayFileInfo) Mode() iofs.FileMode { return 0o400 }
func (fi walOverlayFileInfo) ModTime() time.Time  { return fi.modTime }
func (fi walOverlayFileInfo) IsDir() bool         { return false }
func (fi walOverlayFileInfo) Sys() any            { return nil }
