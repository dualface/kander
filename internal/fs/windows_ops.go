//go:build windows

package fs

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procNtQueryDirectoryFile = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQueryDirectoryFile")

// IsReparsePoint reports whether the path is a reparse point or a symlink, without following it.
func IsReparsePoint(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return false
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return true
	}
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return false
	}
	return data.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

// IsBusyFile reports whether err means the target executable is occupied and cannot be replaced in place.
func IsBusyFile(err error) bool {
	if err == nil {
		return false
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		switch errno {
		case windows.ERROR_SHARING_VIOLATION, windows.ERROR_LOCK_VIOLATION, windows.ERROR_ACCESS_DENIED:
			return true
		}
	}
	return false
}

// IsSharingViolation reports whether err means another open handle blocked this open through its share mode.
// Unlike IsBusyFile it excludes access-denied and lock violations, which can be real refusals.
func IsSharingViolation(err error) bool {
	// errors.Is walks every branch of a joined error, where errors.As would stop at the first errno.
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION)
}

func openWindowsParent(op, root, path string, allowMissing bool) (string, windows.Handle, func(), error) {
	rootAbs, candidate, parts, err := relativeParts(root, path)
	if err != nil {
		return "", 0, func() {}, err
	}
	if len(parts) == 0 {
		return "", 0, func() {}, failClosed(op, candidate, "protected path cannot be the root")
	}
	_, parent, cleanup, err := openChain(rootAbs, filepath.Dir(candidate), windows.FILE_READ_ATTRIBUTES, kindDirectory)
	if err != nil {
		if allowMissing && isNotExist(err) {
			return "", 0, func() {}, nil
		}
		return "", 0, func() {}, err
	}
	return candidate, parent, cleanup, nil
}

func ReadRegularFile(root, path string) ([]byte, error) {
	_, candidate, parts, err := relativeParts(root, path)
	if err != nil {
		return nil, err
	}
	if len(parts) == 0 {
		return nil, failClosed("read", candidate, "protected path cannot be the root")
	}
	candidate, handle, cleanup, err := openChain(root, path, windows.GENERIC_READ|windows.FILE_READ_ATTRIBUTES, kindFile)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	return readHandle(handle, candidate)
}

func openOptionalLeaf(op, root, path string, access uint32, shareWrite bool) (string, windows.Handle, error) {
	candidate, parent, cleanup, err := openWindowsParent(op, root, path, true)
	if err != nil || parent == 0 {
		return "", 0, err
	}
	defer cleanup()
	handle, err := tryOpenLeaf(parent, filepath.Base(candidate), candidate, access, kindFile, shareWrite, false)
	if err != nil {
		if isMissingWin(err) || isNotExist(err) {
			return "", 0, nil
		}
		return "", 0, err
	}
	return candidate, handle, nil
}

func RegularFileExists(root, path string) (bool, error) {
	_, handle, err := openOptionalLeaf("exists", root, path, windows.FILE_READ_ATTRIBUTES, true)
	if err != nil || handle == 0 {
		return false, err
	}
	closeHandle(handle)
	return true, nil
}

func OpenRegularFileIfExists(root, path string) (*os.File, error) {
	return openExistingRegular(root, path, windows.GENERIC_READ|windows.FILE_READ_ATTRIBUTES, false)
}

// openExistingRegular opens a regular file that may be absent through pinned
// handles and never creates anything. A missing file or parent directory
// returns (nil, nil). shareWrite decides whether other handles may keep or
// take write access while this one is open.
func openExistingRegular(root, path string, access uint32, shareWrite bool) (*os.File, error) {
	candidate, handle, err := openOptionalLeaf("open", root, path, access, shareWrite)
	if err != nil || handle == 0 {
		return nil, err
	}
	return os.NewFile(uintptr(handle), candidate), nil
}

// OpenSharedRegularFileIfExists is OpenRegularFileIfExists for a file that
// other handles keep open for writing, such as a log a running process appends
// to: the handle shares write access, which such a file needs to be opened.
func OpenSharedRegularFileIfExists(root, path string) (*os.File, error) {
	return openExistingRegular(root, path, windows.GENERIC_READ|windows.FILE_READ_ATTRIBUTES, true)
}

func OpenWritableRegularFile(root, path string) (*os.File, error) {
	return openWritableRegular(root, path, false)
}

// OpenSharedWritableRegularFile is OpenWritableRegularFile for a file that
// other handles keep open for writing: the handle shares write access.
func OpenSharedWritableRegularFile(root, path string) (*os.File, error) {
	return openWritableRegular(root, path, true)
}

func openWritableRegular(root, path string, shareWrite bool) (*os.File, error) {
	candidate, parent, cleanup, err := openWindowsParent("open", root, path, false)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	access := uint32(windows.GENERIC_WRITE | windows.FILE_READ_ATTRIBUTES)
	handle, err := tryOpenLeaf(parent, filepath.Base(candidate), candidate, access, kindFile, shareWrite, false)
	if err != nil {
		return nil, err
	}
	if handle == 0 {
		return nil, notExistError("open", candidate, "protected file does not exist")
	}
	return os.NewFile(uintptr(handle), candidate), nil
}

// MakeRegularFileReadOnly keeps the existing ACLs and attributes on Windows but still validates the object through a pinned handle.
func MakeRegularFileReadOnly(root, path string) error {
	_, _, cleanup, err := openChain(root, path, windows.FILE_READ_ATTRIBUTES, kindFile)
	if err != nil {
		return err
	}
	cleanup()
	return nil
}

// CopyRegularFile copies at most limit bytes without following reparse points.
func CopyRegularFile(dst io.Writer, root, path string, limit int64) (int64, error) {
	candidate, handle, cleanup, err := openChain(root, path, windows.GENERIC_READ|windows.FILE_READ_ATTRIBUTES, kindFile)
	if err != nil {
		return 0, err
	}
	defer cleanup()
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return 0, wrap("stat", candidate, err)
	}
	// Lock files can hold a Windows byte-range lock even while empty.
	if info.FileSizeHigh == 0 && info.FileSizeLow == 0 {
		return 0, nil
	}
	proc := windows.CurrentProcess()
	var copyHandle windows.Handle
	if err := windows.DuplicateHandle(proc, handle, proc, &copyHandle, 0, false, windows.DUPLICATE_SAME_ACCESS); err != nil {
		return 0, wrap("duplicate", candidate, err)
	}
	f := os.NewFile(uintptr(copyHandle), candidate)
	defer f.Close()
	return copyFileBytes(dst, f, limit)
}

// CreatePrivateRegularFile opens a new writable file with a protected DACL,
// through a pinned parent. The caller owns the returned file.
func CreatePrivateRegularFile(root, path string) (*os.File, error) {
	return createRegularFile(root, path, kindFile)
}

// CreateInheritedRegularFile is CreatePrivateRegularFile for a file that
// inherits the ACL of its directory, like DirectoryWriter.CreateInherited.
// The caller owns the returned file.
func CreateInheritedRegularFile(root, path string) (*os.File, error) {
	return createRegularFile(root, path, kindAny)
}

// createRegularFile creates a new file through a pinned parent; privateCreate
// is kindFile for a protected DACL and kindAny for the inherited ACL.
func createRegularFile(root, path string, privateCreate objectKind) (*os.File, error) {
	candidate, parent, cleanup, err := openWindowsParent("create", root, path, false)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	handle, err := openRelative(parent, filepath.Base(candidate), candidate, windows.GENERIC_WRITE|windows.FILE_READ_ATTRIBUTES,
		true, kindFile, false, false, privateCreate)
	if isExistWin(err) || isExist(err) {
		return nil, existError("create", candidate, "protected file already exists")
	}
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(handle), candidate), nil
}

func removeLeafIfExists(root, path string, kind objectKind) (bool, error) {
	var exists bool
	var err error
	if kind == kindDirectory {
		exists, err = DirectoryExists(root, path)
	} else {
		exists, err = RegularFileExists(root, path)
	}
	if err != nil || !exists {
		return false, err
	}
	abs, handle, cleanup, err := openChain(root, path, windows.DELETE|windows.FILE_READ_ATTRIBUTES, kind)
	if err != nil {
		if isMissingWin(err) || isNotExist(err) {
			return false, nil
		}
		return false, err
	}
	defer cleanup()
	if err := deleteHandle(handle, abs, true); err != nil {
		return false, err
	}
	return true, nil
}

// RemoveRegularFileIfExists deletes one regular file through a pinned leaf handle.
func RemoveRegularFileIfExists(root, path string) (bool, error) {
	return removeLeafIfExists(root, path, kindFile)
}

// RemoveEmptyDirectoryIfExists deletes one empty directory through a pinned
// leaf handle; reparse points and non-empty directories fail.
func RemoveEmptyDirectoryIfExists(root, path string) (bool, error) {
	return removeLeafIfExists(root, path, kindDirectory)
}

// RemoveNonDirectoryIfExists unlinks a regular file or reparse point. Directories are rejected.
func RemoveNonDirectoryIfExists(root, path string) (bool, error) {
	candidate, parent, cleanup, err := openWindowsParent("remove", root, path, false)
	if err != nil {
		return false, err
	}
	defer cleanup()
	handle, err := tryOpenLeaf(parent, filepath.Base(candidate), candidate, windows.DELETE|windows.FILE_READ_ATTRIBUTES, kindAnyWithReparse, true, false)
	if err != nil {
		if isMissingWin(err) || isNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if handle == 0 {
		return false, nil
	}
	defer closeHandle(handle)
	info, err := attributeInfo(handle, candidate)
	if err != nil {
		return false, err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 && info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 {
		return false, failClosed("remove", candidate, "refusing to remove a directory")
	}
	if err := deleteHandle(handle, candidate, true); err != nil {
		return false, err
	}
	return true, nil
}

func walkWindowsDirChain(rootAbs string, parts []string, access uint32, create, tighten bool, priv objectKind) error {
	_, parent, cleanup, err := openChain(rootAbs, rootAbs, windows.FILE_READ_ATTRIBUTES, kindDirectory)
	if err != nil {
		return err
	}
	defer cleanup()
	var opened []windows.Handle
	defer func() {
		for i := len(opened) - 1; i >= 0; i-- {
			closeHandle(opened[i])
		}
	}()
	current := rootAbs
	for _, part := range parts {
		current = filepath.Join(current, part)
		handle, err := tryOpenLeaf(parent, part, current, access, kindDirectory, true, false)
		if err != nil {
			return err
		}
		if handle == 0 {
			if !create {
				return notExistError("open", current, "protected directory does not exist")
			}
			handle, err = openRelative(parent, part, current, access, true, kindDirectory, true, false, priv)
			if err != nil {
				if !isExistWin(err) && !isExist(err) {
					return err
				}
				handle, err = tryOpenLeaf(parent, part, current, access, kindDirectory, true, false)
				if err != nil {
					return err
				}
				if handle == 0 {
					return notExistError("open", current, "protected directory does not exist")
				}
			}
		}
		if tighten {
			if err := tightenPrivateHandle(handle, current, kindDirectory); err != nil {
				closeHandle(handle)
				return err
			}
		}
		opened = append(opened, handle)
		parent = handle
	}
	return nil
}

func walkWindowsDirs(path string) error {
	candidate, err := absolutePath(path)
	if err != nil {
		return err
	}
	anchor, err := pathAnchor(candidate)
	if err != nil {
		return err
	}
	_, _, parts, err := relativeParts(anchor, candidate)
	if err != nil {
		return err
	}
	return walkWindowsDirChain(anchor, parts, windows.FILE_READ_ATTRIBUTES, true, false, kindAny)
}

func EnsureInheritedDirectoryPath(path string) error {
	return walkWindowsDirs(path)
}

func DirectoryIdentity(root, path string) (Identity, error) {
	candidate, handle, cleanup, err := openChain(root, path, windows.FILE_READ_ATTRIBUTES, kindDirectory)
	if err != nil {
		return Identity{}, err
	}
	defer cleanup()
	return handleIdentity(handle, candidate)
}

// DirectoryModTime pins the directory chain without following reparse points
// and returns the leaf directory's modification time.
func DirectoryModTime(root, path string) (time.Time, error) {
	candidate, handle, cleanup, err := openChain(root, path, windows.FILE_READ_ATTRIBUTES, kindDirectory)
	if err != nil {
		return time.Time{}, err
	}
	defer cleanup()
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return time.Time{}, wrap("stat", candidate, err)
	}
	return time.Unix(0, info.LastWriteTime.Nanoseconds()), nil
}

func ntQueryDirectory(handle windows.Handle, buf []byte, restart bool) (uint32, windows.NTStatus) {
	var iosb windows.IO_STATUS_BLOCK
	var restartFlag uintptr
	if restart {
		restartFlag = 1
	}
	r0, _, _ := procNtQueryDirectoryFile.Call(
		uintptr(handle),
		0, 0, 0,
		uintptr(unsafe.Pointer(&iosb)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
		uintptr(fileNamesInformation),
		0, 0,
		restartFlag,
	)
	return uint32(iosb.Information), windows.NTStatus(r0)
}

func listNames(handle windows.Handle, path string, remaining int) ([]string, error) {
	var names []string
	restart := true
	buf := make([]byte, 1<<16)
	for {
		used, status := ntQueryDirectory(handle, buf, restart)
		if status == statusNoMoreFiles {
			break
		}
		if status != 0 {
			return nil, mapNTError("readdir", path, status)
		}
		restart = false
		offset := 0
		for offset+12 <= int(used) {
			next := *(*uint32)(unsafe.Pointer(&buf[offset]))
			nameLen := *(*uint32)(unsafe.Pointer(&buf[offset+8]))
			end := offset + 12 + int(nameLen)
			if end > int(used) {
				return nil, failClosed("readdir", path, "invalid directory enumeration result")
			}
			u16 := unsafe.Slice((*uint16)(unsafe.Pointer(&buf[offset+12])), int(nameLen)/2)
			name := windows.UTF16ToString(u16)
			if name != "." && name != ".." {
				names = append(names, name)
				if remaining >= 0 && len(names) > remaining {
					return nil, failClosed("cleanup", path, "private temporary directory cleanup entry budget exceeded")
				}
			}
			if next == 0 {
				break
			}
			offset += int(next)
		}
	}
	return names, nil
}

func ListDirectory(root, path string) ([]DirEntry, error) {
	return listDirectory(root, path, false)
}

// ListDirectoryWithLinks reports any reparse point member (symlink, junction and the like) as KindLink instead of
// failing the whole listing. Members are probed for attributes only and opened without following reparse points.
func ListDirectoryWithLinks(root, path string) ([]DirEntry, error) {
	return listDirectory(root, path, true)
}

func listDirectory(root, path string, reportLinks bool) ([]DirEntry, error) {
	probeKind := kindAny
	if reportLinks {
		probeKind = kindAnyWithReparse
	}
	candidate, handle, cleanup, err := openChain(root, path, windows.FILE_LIST_DIRECTORY|windows.FILE_READ_ATTRIBUTES, kindDirectory)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	names, err := listNames(handle, candidate, -1)
	if err != nil {
		return nil, err
	}
	entries := make([]DirEntry, 0, len(names))
	for _, name := range names {
		child := filepath.Join(candidate, name)
		h, err := tryOpenLeaf(handle, name, child, windows.FILE_READ_ATTRIBUTES, probeKind, true, false)
		if err != nil {
			if isMissingWin(err) || isNotExist(err) {
				continue
			}
			return nil, err
		}
		if h == 0 {
			continue
		}
		info, err := attributeInfo(h, child)
		closeHandle(h)
		if err != nil {
			return nil, err
		}
		kind := KindFile
		if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			kind = KindLink
		} else if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
			kind = KindDirectory
		}
		entries = append(entries, DirEntry{Name: name, Kind: kind})
	}
	return entries, nil
}

func CreatePrivateDirectory(root, path string) error {
	candidate, parent, cleanup, err := openWindowsParent("mkdir", root, path, false)
	if err != nil {
		return err
	}
	defer cleanup()
	handle, err := openRelative(
		parent, filepath.Base(candidate), candidate,
		windows.DELETE|windows.READ_CONTROL|windows.WRITE_DAC|windows.FILE_READ_ATTRIBUTES,
		true, kindDirectory, true, false, kindDirectory,
	)
	if err != nil {
		if isExistWin(err) || isExist(err) {
			return existError("mkdir", candidate, "protected directory already exists")
		}
		return err
	}
	defer closeHandle(handle)
	if err := tightenPrivateHandle(handle, candidate, kindDirectory); err != nil {
		_ = deleteHandle(handle, candidate, true)
		return err
	}
	return nil
}

func EnsurePrivateDirectory(root, path string, create bool) error {
	rootAbs, _, parts, err := relativeParts(root, path)
	if err != nil {
		return err
	}
	access := uint32(windows.READ_CONTROL | windows.WRITE_DAC | windows.FILE_READ_ATTRIBUTES)
	return walkWindowsDirChain(rootAbs, parts, access, create, true, kindDirectory)
}

func OpenAppendFile(root, path string) (*AppendFile, error) {
	candidate, parent, cleanup, err := openWindowsParent("append", root, path, false)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	access := uint32(windows.GENERIC_READ | windows.FILE_APPEND_DATA | windows.FILE_READ_ATTRIBUTES)
	handle, err := openOrCreateFile(parent, filepath.Base(candidate), candidate, access, false)
	if err != nil {
		return nil, err
	}
	return &AppendFile{File: os.NewFile(uintptr(handle), candidate)}, nil
}

func verifyMovedIdentity(op string, parent windows.Handle, targetAbs string, expected objectKind, id Identity) error {
	moved, err := tryOpenLeaf(parent, filepath.Base(targetAbs), targetAbs, windows.FILE_READ_ATTRIBUTES, expected, true, true)
	if err != nil {
		return err
	}
	if moved == 0 {
		return failClosed(op, targetAbs, "moved path is missing after rename")
	}
	got, err := handleIdentity(moved, targetAbs)
	closeHandle(moved)
	if err != nil {
		return err
	}
	if !id.equal(got) {
		return failClosed(op, targetAbs, "moved path identity changed after rename")
	}
	return nil
}

func openWindowsRenameParents(op, root, source, target, rootMsg string) (sourceAbs, targetAbs string, srcParent, dstParent windows.Handle, cleanup func(), err error) {
	rootAbs, sourceAbs, sourceParts, err := relativeParts(root, source)
	if err != nil {
		return "", "", 0, 0, func() {}, err
	}
	_, targetAbs, targetParts, err := relativeParts(root, target)
	if err != nil {
		return "", "", 0, 0, func() {}, err
	}
	if len(sourceParts) == 0 || len(targetParts) == 0 {
		return "", "", 0, 0, func() {}, failClosed(op, sourceAbs, rootMsg)
	}
	_, srcParent, srcCleanup, err := openChain(rootAbs, filepath.Dir(sourceAbs), windows.FILE_READ_ATTRIBUTES, kindDirectory)
	if err != nil {
		return "", "", 0, 0, func() {}, err
	}
	_, dstParent, dstCleanup, err := openChain(rootAbs, filepath.Dir(targetAbs), windows.FILE_TRAVERSE|windows.FILE_READ_ATTRIBUTES, kindDirectory)
	if err != nil {
		srcCleanup()
		return "", "", 0, 0, func() {}, err
	}
	return sourceAbs, targetAbs, srcParent, dstParent, func() {
		dstCleanup()
		srcCleanup()
	}, nil
}

func writeBytesAtomic(root, path string, data []byte, replace bool, style writeStyle) error {
	private := style == writePrivate || style == writePrivateStrict
	candidate, parent, cleanup, err := openWindowsParent("write", root, path, false)
	if err != nil {
		return err
	}
	defer cleanup()
	existing, err := tryOpenLeaf(parent, filepath.Base(candidate), candidate, windows.FILE_READ_ATTRIBUTES, kindFile, true, false)
	if err != nil {
		return err
	}
	if existing != 0 {
		closeHandle(existing)
		if !replace {
			return existError("write", candidate, "protected file already exists")
		}
	}
	tempName := tempSiblingName(filepath.Base(candidate))
	tempPath := filepath.Join(filepath.Dir(candidate), tempName)
	access := uint32(windows.GENERIC_WRITE | windows.DELETE | windows.FILE_READ_ATTRIBUTES)
	creation := kindAny
	if private {
		access |= windows.READ_CONTROL | windows.WRITE_DAC
		creation = kindFile
	}
	temp, err := openRelative(parent, tempName, tempPath, access, true, kindFile, true, false, creation)
	if err != nil {
		return err
	}
	moved := false
	defer func() {
		if !moved {
			_ = deleteHandle(temp, tempPath, false)
		}
		closeHandle(temp)
	}()
	id, err := handleIdentity(temp, tempPath)
	if err != nil {
		return err
	}
	if private {
		if err := tightenPrivateHandle(temp, tempPath, kindFile); err != nil {
			return err
		}
	}
	if err := writeHandle(temp, tempPath, data); err != nil {
		return err
	}
	if err := renameHandle(temp, parent, candidate, replace); err != nil {
		return err
	}
	moved = true
	return verifyMovedIdentity("write", parent, candidate, kindFile, id)
}

// ReplaceRegularFile renames the regular file source over target in one
// atomic step under a protected root. Target may be missing; when it exists it
// must be a regular file, never a link or a directory. Readers see either the
// old or the new content at target, never neither.
func ReplaceRegularFile(root, source, target string) error {
	sourceAbs, targetAbs, srcParent, dstParent, cleanup, err := openWindowsRenameParents("replace", root, source, target, "cannot replace the protected root")
	if err != nil {
		return err
	}
	defer cleanup()
	sourceHandle, err := tryOpenLeaf(srcParent, filepath.Base(sourceAbs), sourceAbs, windows.DELETE|windows.FILE_READ_ATTRIBUTES, kindFile, true, false)
	if err != nil {
		return err
	}
	if sourceHandle == 0 {
		return notExistError("replace", sourceAbs, "protected path does not exist")
	}
	defer closeHandle(sourceHandle)
	id, err := handleIdentity(sourceHandle, sourceAbs)
	if err != nil {
		return err
	}
	existing, err := tryOpenLeaf(dstParent, filepath.Base(targetAbs), targetAbs, windows.FILE_READ_ATTRIBUTES, kindFile, true, true)
	if err != nil {
		return err
	}
	if existing != 0 {
		closeHandle(existing)
	}
	if err := renameHandle(sourceHandle, dstParent, targetAbs, true); err != nil {
		return err
	}
	return verifyMovedIdentity("replace", dstParent, targetAbs, kindFile, id)
}

func Rename(root, source, target string) error {
	sourceAbs, targetAbs, srcParent, dstParent, cleanup, err := openWindowsRenameParents("rename", root, source, target, "cannot rename the protected root")
	if err != nil {
		return err
	}
	defer cleanup()
	sourceHandle, err := tryOpenLeaf(srcParent, filepath.Base(sourceAbs), sourceAbs, windows.DELETE|windows.FILE_READ_ATTRIBUTES, kindAny, true, false)
	if err != nil {
		return err
	}
	if sourceHandle == 0 {
		return notExistError("rename", sourceAbs, "protected path does not exist")
	}
	defer closeHandle(sourceHandle)
	id, err := handleIdentity(sourceHandle, sourceAbs)
	if err != nil {
		return err
	}
	info, err := attributeInfo(sourceHandle, sourceAbs)
	if err != nil {
		return err
	}
	expected := kindFile
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
		expected = kindDirectory
	}
	collision, err := tryOpenLeaf(dstParent, filepath.Base(targetAbs), targetAbs, windows.FILE_READ_ATTRIBUTES, kindAny, true, false)
	if err != nil {
		return err
	}
	if collision != 0 {
		closeHandle(collision)
		return existError("rename", targetAbs, "rename target already exists")
	}
	if err := renameHandle(sourceHandle, dstParent, targetAbs, false); err != nil {
		return err
	}
	if err := verifyMovedIdentity("rename", dstParent, targetAbs, expected, id); err != nil {
		return err
	}
	leftover, err := tryOpenLeaf(srcParent, filepath.Base(sourceAbs), sourceAbs, windows.FILE_READ_ATTRIBUTES, kindAny, true, true)
	if err != nil {
		return err
	}
	if leftover != 0 {
		closeHandle(leftover)
		return failClosed("rename", sourceAbs, "source path still exists after move")
	}
	return nil
}

func lockFileEx(file *os.File, flags uint32) (*ExclusiveLock, error) {
	if file == nil {
		return nil, wrap("lock", "", os.ErrInvalid)
	}
	var ov windows.Overlapped
	if err := windows.LockFileEx(windows.Handle(file.Fd()), flags, 0, 0xFFFFFFFF, 0xFFFFFFFF, &ov); err != nil {
		return nil, wrap("lock", file.Name(), err)
	}
	return &ExclusiveLock{file: file}, nil
}

func LockExclusive(file *os.File) (*ExclusiveLock, error) {
	return lockFileEx(file, windows.LOCKFILE_EXCLUSIVE_LOCK)
}

// LockShared takes a blocking shared byte-range lock through the validated handle.
func LockShared(file *os.File) (*ExclusiveLock, error) {
	return lockFileEx(file, 0)
}

func (l *ExclusiveLock) Unlock() error {
	if l == nil || l.file == nil {
		return nil
	}
	var ov windows.Overlapped
	err := windows.UnlockFileEx(windows.Handle(l.file.Fd()), 0, 0xFFFFFFFF, 0xFFFFFFFF, &ov)
	l.file = nil
	if err != nil {
		return wrap("unlock", "", err)
	}
	return nil
}

func tryContextLock(file *os.File, shared bool) (bool, error) {
	var ov windows.Overlapped
	flags := uint32(windows.LOCKFILE_FAIL_IMMEDIATELY)
	if !shared {
		flags |= windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	err := windows.LockFileEx(windows.Handle(file.Fd()), flags, 0, 0xFFFFFFFF, 0xFFFFFFFF, &ov)
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return false, nil
	}
	return err == nil, err
}

// OpenLockFile opens or creates a stable private lock file through pinned handles.
func OpenLockFile(root, path string) (*os.File, error) {
	candidate, parent, cleanup, err := openWindowsParent("lock-open", root, path, false)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	handle, err := openOrCreateFile(parent, filepath.Base(candidate), candidate, windows.GENERIC_READ|windows.GENERIC_WRITE|windows.FILE_READ_ATTRIBUTES, true)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(handle), candidate), nil
}

// OpenExistingLockFile opens an existing lock file with the access and sharing
// of the handle OpenLockFile returns, and never creates it. A missing file or
// parent directory returns (nil, nil).
func OpenExistingLockFile(root, path string) (*os.File, error) {
	return openExistingRegular(root, path, windows.GENERIC_READ|windows.GENERIC_WRITE|windows.FILE_READ_ATTRIBUTES, true)
}

// SyncFile makes the regular file at path durable. NTFS journals directory entries, so the
// file's entry needs no flush of its own.
func SyncFile(root, path string) error {
	candidate, handle, cleanup, err := openChain(root, path, windows.GENERIC_WRITE|windows.FILE_READ_ATTRIBUTES, kindFile)
	if err != nil {
		return err
	}
	defer cleanup()
	if err := windows.FlushFileBuffers(handle); err != nil {
		return wrap("flush", candidate, err)
	}
	return nil
}

// SyncTree makes the files below dir durable, listed in files as
// slash-separated paths relative to dir. Windows has no file system wide
// flush for an unprivileged process, so every file is flushed, in parallel.
// Directory entries are journaled by NTFS; dirs is not used.
func SyncTree(root, dir string, files, dirs []string) error {
	return eachParallel(treePaths(dir, files), func(path string) error {
		return SyncFile(root, path)
	})
}

type directoryWriterImpl = *windowsDirectory

type windowsDirectory struct {
	handle  windows.Handle
	cleanup func()
}

func (d *windowsDirectory) close() error {
	if d != nil && d.cleanup != nil {
		d.cleanup()
		d.cleanup = nil
	}
	return nil
}

// OpenDirectoryWriter pins the directory path below root without following
// reparse points.
func OpenDirectoryWriter(root, path string) (*DirectoryWriter, error) {
	candidate, handle, cleanup, err := openChain(root, path, windows.FILE_READ_ATTRIBUTES, kindDirectory)
	if err != nil {
		return nil, err
	}
	return &DirectoryWriter{path: candidate, impl: &windowsDirectory{handle: handle, cleanup: cleanup}}, nil
}

// CreateInherited writes data to the new file name. The file inherits the
// ACL of its directory, like the other inherited writes of this package.
func (w *DirectoryWriter) CreateInherited(name string, data []byte) error {
	path := filepath.Join(w.path, name)
	if !validChildName(name) {
		return failClosed("create", path, "invalid file name")
	}
	handle, err := openRelative(w.impl.handle, name, path, windows.GENERIC_WRITE|windows.FILE_READ_ATTRIBUTES,
		true, kindFile, false, false, kindAny)
	if isExistWin(err) || isExist(err) {
		return existError("create", path, "protected file already exists")
	}
	if err != nil {
		return err
	}
	defer closeHandle(handle)
	return writeAllHandle(handle, path, data)
}

// validChildName accepts exactly one Windows path component; openRelative
// validates the rest of the component rules.
func validChildName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\\\x00")
}
