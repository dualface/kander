//go:build windows

package fs

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

type PinnedDir struct {
	path   string
	handle windows.Handle
	id     Identity
}

func StatIdentity(path string) (Identity, error) {
	h, err := createVolumeHandle(path, windows.FILE_READ_ATTRIBUTES, kindDirectory)
	if err != nil {
		return Identity{}, err
	}
	defer closeHandle(h)
	return handleIdentity(h, path)
}

func OpenPinnedAnchor(anchor string) (*PinnedDir, error) {
	abs, err := absolutePath(anchor)
	if err != nil {
		return nil, err
	}
	h, err := createVolumeHandle(abs, windows.FILE_READ_ATTRIBUTES, kindDirectory)
	if err != nil {
		return nil, err
	}
	id, err := handleIdentity(h, abs)
	if err != nil {
		closeHandle(h)
		return nil, err
	}
	return &PinnedDir{path: abs, handle: h, id: id}, nil
}

func (d *PinnedDir) Close() error {
	if d == nil || d.handle == 0 || d.handle == windows.InvalidHandle {
		return nil
	}
	h := d.handle
	d.handle = 0
	return windows.CloseHandle(h)
}

func (d *PinnedDir) Path() string { return d.path }

func (d *PinnedDir) Identity() Identity { return d.id }

func (d *PinnedDir) OpenSubdir(name string) (*PinnedDir, error) {
	child := filepath.Join(d.path, name)
	if err := validateComponent(name, child); err != nil {
		return nil, err
	}
	h, err := openRelative(d.handle, name, child, windows.FILE_LIST_DIRECTORY|windows.FILE_READ_ATTRIBUTES, false, kindDirectory, true, true, kindAny)
	if err != nil && hasWinErrno(err, windows.ERROR_ACCESS_DENIED, windows.ERROR_ACCESS_DENIED) {
		h, err = openRelative(d.handle, name, child, windows.FILE_READ_ATTRIBUTES, false, kindDirectory, true, true, kindAny)
	}
	if err != nil {
		return nil, err
	}
	id, err := handleIdentity(h, child)
	if err != nil {
		closeHandle(h)
		return nil, err
	}
	return &PinnedDir{path: child, handle: h, id: id}, nil
}

func (d *PinnedDir) createSubdir(name string, private bool) (*PinnedDir, error) {
	child := filepath.Join(d.path, name)
	if err := validateComponent(name, child); err != nil {
		return nil, err
	}
	access := uint32(windows.FILE_LIST_DIRECTORY | windows.FILE_READ_ATTRIBUTES | windows.DELETE)
	priv := kindAny
	if private {
		access |= windows.READ_CONTROL | windows.WRITE_DAC
		priv = kindDirectory
	}
	h, err := openRelative(d.handle, name, child, access, true, kindDirectory, true, true, priv)
	if err != nil {
		if isExistWin(err) || isExist(err) {
			return nil, existError("mkdir", child, "protected directory already exists")
		}
		return nil, err
	}
	if private {
		if err := tightenPrivateHandle(h, child, kindDirectory); err != nil {
			_ = deleteHandle(h, child, true)
			closeHandle(h)
			return nil, err
		}
	}
	id, err := handleIdentity(h, child)
	if err != nil {
		_ = deleteHandle(h, child, true)
		closeHandle(h)
		return nil, err
	}
	return &PinnedDir{path: child, handle: h, id: id}, nil
}

func (d *PinnedDir) CreatePrivateSubdir(name string) (*PinnedDir, error) {
	return d.createSubdir(name, true)
}

func (d *PinnedDir) CreateInheritedSubdir(name string) (*PinnedDir, error) {
	return d.createSubdir(name, false)
}

func (d *PinnedDir) ListWithLinks() ([]DirEntry, error) {
	names, err := listNames(d.handle, d.path, -1)
	if err != nil {
		return nil, err
	}
	entries := make([]DirEntry, 0, len(names))
	for _, name := range names {
		child := filepath.Join(d.path, name)
		h, err := tryOpenLeaf(d.handle, name, child, windows.FILE_READ_ATTRIBUTES, kindAnyWithReparse, true, false)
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

func (d *PinnedDir) ReadRegularFile(name string) ([]byte, error) {
	child := filepath.Join(d.path, name)
	if err := validateComponent(name, child); err != nil {
		return nil, err
	}
	h, err := openRelative(d.handle, name, child, windows.GENERIC_READ|windows.FILE_READ_ATTRIBUTES, false, kindFile, true, true, kindAny)
	if err != nil {
		return nil, err
	}
	defer closeHandle(h)
	return readHandle(h, child)
}

func (d *PinnedDir) WritePrivateFileExclusive(name string, data []byte) error {
	child := filepath.Join(d.path, name)
	if err := validateComponent(name, child); err != nil {
		return err
	}
	h, err := openRelative(
		d.handle, name, child,
		windows.GENERIC_WRITE|windows.DELETE|windows.READ_CONTROL|windows.WRITE_DAC|windows.FILE_READ_ATTRIBUTES,
		true, kindFile, false, false, kindFile,
	)
	if err != nil {
		if isExistWin(err) || isExist(err) {
			return existError("create", child, "protected file already exists")
		}
		return err
	}
	cleanup := func(cause error) error {
		_ = deleteHandle(h, child, true)
		closeHandle(h)
		return cause
	}
	if err := tightenPrivateHandle(h, child, kindFile); err != nil {
		return cleanup(err)
	}
	if err := writeAllHandle(h, child, data); err != nil {
		return cleanup(err)
	}
	if err := windows.FlushFileBuffers(h); err != nil {
		return cleanup(wrap("fsync", child, err))
	}
	if err := windows.CloseHandle(h); err != nil {
		return wrap("close", child, err)
	}
	return nil
}

func (d *PinnedDir) moveFile(srcName string, dstDir *PinnedDir, dstName string, replace bool) error {
	srcPath := filepath.Join(d.path, srcName)
	dstPath := filepath.Join(dstDir.path, dstName)
	if err := validateComponent(srcName, srcPath); err != nil {
		return err
	}
	if err := validateComponent(dstName, dstPath); err != nil {
		return err
	}
	if !replace {
		probe, err := tryOpenLeaf(dstDir.handle, dstName, dstPath, windows.FILE_READ_ATTRIBUTES, kindAnyWithReparse, true, true)
		if err != nil {
			return err
		}
		if probe != 0 {
			closeHandle(probe)
			return existError("rename", dstPath, "rename target already exists")
		}
	} else {
		probe, err := tryOpenLeaf(dstDir.handle, dstName, dstPath, windows.FILE_READ_ATTRIBUTES, kindFile, true, true)
		if err != nil {
			return err
		}
		if probe != 0 {
			closeHandle(probe)
		}
	}
	srcH, err := openRelative(d.handle, srcName, srcPath, windows.DELETE|windows.FILE_READ_ATTRIBUTES, false, kindFile, false, true, kindAny)
	if err != nil {
		return err
	}
	defer closeHandle(srcH)
	return renameHandle(srcH, dstDir.handle, dstPath, replace)
}

func (d *PinnedDir) MoveFileNoReplace(srcName string, dstDir *PinnedDir, dstName string) error {
	return d.moveFile(srcName, dstDir, dstName, false)
}

func (d *PinnedDir) ReplaceRegularFile(srcName string, dstDir *PinnedDir, dstName string) error {
	return d.moveFile(srcName, dstDir, dstName, true)
}

func (d *PinnedDir) removeChildIfExists(name string, kind objectKind) (bool, error) {
	child := filepath.Join(d.path, name)
	if err := validateComponent(name, child); err != nil {
		return false, err
	}
	h, err := tryOpenLeaf(d.handle, name, child, windows.DELETE|windows.FILE_READ_ATTRIBUTES, kind, true, true)
	if err != nil {
		return false, err
	}
	if h == 0 {
		return false, nil
	}
	defer closeHandle(h)
	if err := deleteHandle(h, child, true); err != nil {
		if isMissingWin(err) || isNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (d *PinnedDir) RemoveRegularFileIfExists(name string) (bool, error) {
	return d.removeChildIfExists(name, kindFile)
}

func (d *PinnedDir) RemoveEmptySubdirIfExists(name string) (bool, error) {
	return d.removeChildIfExists(name, kindDirectory)
}

func (d *PinnedDir) RemovePrivateTreeIfExists(name string) error {
	sub, err := d.OpenSubdir(name)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	entries, listErr := sub.ListWithLinks()
	if listErr != nil {
		_ = sub.Close()
		return listErr
	}
	for _, entry := range entries {
		if entry.Kind == KindDirectory {
			if err := sub.RemovePrivateTreeIfExists(entry.Name); err != nil {
				_ = sub.Close()
				return err
			}
			continue
		}
		if entry.Kind != KindFile {
			_ = sub.Close()
			return failClosed("cleanup", filepath.Join(sub.path, entry.Name), "unexpected non-file entry in private tree")
		}
		if _, err := sub.RemoveRegularFileIfExists(entry.Name); err != nil {
			_ = sub.Close()
			return err
		}
	}
	_ = sub.Close()
	_, err = d.RemoveEmptySubdirIfExists(name)
	return err
}
