package install

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestWriteBinaryConsecutiveBusyRenameFallback(t *testing.T) {
	home := setupInstallHome(t)
	binDir := filepath.Join(home, ".local", "bin")
	dest := testkit.WriteExecutable(t, binDir, binaryName(), "v1")
	primary := dest + ".old"

	origAside, origBusy, origWrite, origRemove, origRemoveStale := asideOnBusy, fileIsBusy, writeExec, removeAside, removeStaleFile
	t.Cleanup(func() {
		asideOnBusy, fileIsBusy, writeExec, removeAside, removeStaleFile = origAside, origBusy, origWrite, origRemove, origRemoveStale
	})

	busyErr := errors.New("sharing violation")
	asideOnBusy = func() bool { return true }
	fileIsBusy = func(err error) bool { return errors.Is(err, busyErr) }

	writeExec = func(root, path string, data []byte, replace bool) error {
		if replace {
			return busyErr
		}
		return origWrite(root, path, data, replace)
	}

	testassert.NoErr(t, writeBinary(dest, []byte("v2")))
	testassert.Eq(t, testkit.ReadFile(t, dest), "v2")
	testassert.Eq(t, testkit.ReadFile(t, primary), "v1")

	removeAside = func(root, path string) (bool, error) {
		if path == primary {
			return false, busyErr
		}
		return origRemove(root, path)
	}
	removeStaleFile = func(root, path string) (bool, error) {
		if path == primary {
			return false, busyErr
		}
		return origRemoveStale(root, path)
	}

	testassert.NoErr(t, writeBinary(dest, []byte("v3")))
	testassert.Eq(t, testkit.ReadFile(t, dest), "v3")
	testassert.Eq(t, testkit.ReadFile(t, primary), "v1")

	entries, err := os.ReadDir(binDir)
	testassert.NoErr(t, err)
	prefix := fmt.Sprintf("%s.old.%d-", filepath.Base(dest), os.Getpid())
	var fallbacks []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), prefix) {
			fallbacks = append(fallbacks, filepath.Join(binDir, entry.Name()))
		}
	}
	testassert.Eq(t, len(fallbacks), 1, "expected one unique fallback file, got %v", fallbacks)
	testassert.Eq(t, testkit.ReadFile(t, fallbacks[0]), "v2")
}

func TestWriteBinaryFallbackRollbackOnReplacementFailure(t *testing.T) {
	home := setupInstallHome(t)
	binDir := filepath.Join(home, ".local", "bin")
	dest := testkit.WriteExecutable(t, binDir, binaryName(), "v2")
	primary := testkit.WriteExecutable(t, binDir, binaryName()+".old", "v1")

	origAside, origBusy, origWrite, origRemove, origRemoveStale := asideOnBusy, fileIsBusy, writeExec, removeAside, removeStaleFile
	t.Cleanup(func() {
		asideOnBusy, fileIsBusy, writeExec, removeAside, removeStaleFile = origAside, origBusy, origWrite, origRemove, origRemoveStale
	})

	busyErr := errors.New("sharing violation")
	diskErr := errors.New("disk full")
	asideOnBusy = func() bool { return true }
	fileIsBusy = func(err error) bool { return errors.Is(err, busyErr) }
	removeAside = func(root, path string) (bool, error) {
		if path == primary {
			return false, busyErr
		}
		return origRemove(root, path)
	}
	removeStaleFile = func(root, path string) (bool, error) {
		if path == primary {
			return false, busyErr
		}
		return origRemoveStale(root, path)
	}
	writeExec = func(root, path string, data []byte, replace bool) error {
		if replace {
			return busyErr
		}
		return diskErr
	}

	err := writeBinary(dest, []byte("v3"))
	testassert.ErrIs(t, err, diskErr)
	testassert.Eq(t, testkit.ReadFile(t, dest), "v2")
	testassert.Eq(t, testkit.ReadFile(t, primary), "v1")

	entries, err := os.ReadDir(binDir)
	testassert.NoErr(t, err)
	prefix := filepath.Base(dest) + ".old."
	for _, entry := range entries {
		testassert.False(t, strings.HasPrefix(entry.Name(), prefix), "leftover fallback file after rollback: %s", entry.Name())
	}
}

func TestMoveBusyAsideCollisionRetryAndNonBusyError(t *testing.T) {
	t.Run("skips existing unique candidate and notifies observer", func(t *testing.T) {
		home := setupInstallHome(t)
		binDir := filepath.Join(home, ".local", "bin")
		dest := testkit.WriteExecutable(t, binDir, binaryName(), "current")
		primary := testkit.WriteExecutable(t, binDir, binaryName()+".old", "locked-old")

		origBusy, origRemove := fileIsBusy, removeAside
		t.Cleanup(func() { fileIsBusy, removeAside = origBusy, origRemove })
		busyErr := errors.New("locked")
		fileIsBusy = func(err error) bool { return errors.Is(err, busyErr) }
		removeAside = func(root, path string) (bool, error) {
			if path == primary {
				return false, busyErr
			}
			return origRemove(root, path)
		}

		nextSeq := busyAsideSeq.Load() + 1
		colliding := fmt.Sprintf("%s.old.%d-%d", dest, os.Getpid(), nextSeq)
		testkit.WriteFile(t, colliding, "preexisting")

		anchor, err := fileAnchor(dest)
		testassert.NoErr(t, err)
		var observed []string
		aside, err := moveBusyAside(anchor, dest, func(p string) { observed = append(observed, p) })
		testassert.NoErr(t, err)

		expected := fmt.Sprintf("%s.old.%d-%d", dest, os.Getpid(), nextSeq+1)
		testassert.Eq(t, aside, expected)
		testassert.DeepEq(t, observed, []string{primary, expected})
		testassert.Eq(t, testkit.ReadFile(t, expected), "current")
		testassert.Eq(t, testkit.ReadFile(t, colliding), "preexisting")
	})

	t.Run("does not fall back on non-busy non-exist error", func(t *testing.T) {
		home := setupInstallHome(t)
		binDir := filepath.Join(home, ".local", "bin")
		dest := testkit.WriteExecutable(t, binDir, binaryName(), "current")

		origBusy, origRename := fileIsBusy, renameAnchored
		t.Cleanup(func() { fileIsBusy, renameAnchored = origBusy, origRename })
		ioErr := errors.New("i/o error")
		fileIsBusy = func(error) bool { return false }
		var targets []string
		renameAnchored = func(root, src, dst string) error {
			targets = append(targets, dst)
			return ioErr
		}

		anchor, err := fileAnchor(dest)
		testassert.NoErr(t, err)
		_, err = moveBusyAside(anchor, dest, nil)
		testassert.ErrIs(t, err, ioErr)
		testassert.DeepEq(t, targets, []string{dest + ".old"})
	})
}

func TestCleanupStaleBinaryInDir(t *testing.T) {
	home := setupInstallHome(t)
	binDir := filepath.Join(home, ".local", "bin")
	testassert.NoErr(t, os.MkdirAll(binDir, 0o755))

	staleFiles := []string{
		filepath.Join(binDir, "kander.exe.old"),
		filepath.Join(binDir, "kander.exe.old.100-1"),
		filepath.Join(binDir, "kander.exe.old.200-2"),
		filepath.Join(binDir, "kander-server.exe.old"),
		filepath.Join(binDir, "kander-server.exe.old.300-1"),
	}
	for _, p := range staleFiles {
		testkit.WriteFile(t, p, "stale")
	}

	locked := filepath.Join(binDir, "kander.exe.old.999-1")
	testkit.WriteFile(t, locked, "locked")

	staleDir := filepath.Join(binDir, "kander.exe.old.dir")
	testassert.NoErr(t, os.Mkdir(staleDir, 0o755))

	outsideTarget := filepath.Join(home, "outside-keep.txt")
	testkit.WriteFile(t, outsideTarget, "keep-target")
	symlinkPath := filepath.Join(binDir, "kander.exe.old.link")
	symlinkCreated := os.Symlink(outsideTarget, symlinkPath) == nil

	unrelated := []string{
		filepath.Join(binDir, "kander.exe"),
		filepath.Join(binDir, "kander-server.exe"),
		filepath.Join(binDir, "kander.exe.oldextra"),
		filepath.Join(binDir, "unrelated.txt"),
	}
	for _, p := range unrelated {
		testkit.WriteFile(t, p, "keep")
	}

	origRemoveStale := removeStaleFile
	t.Cleanup(func() { removeStaleFile = origRemoveStale })
	removeStaleFile = func(root, path string) (bool, error) {
		if path == locked {
			return false, errors.New("in use")
		}
		return origRemoveStale(root, path)
	}

	removed := cleanupStaleBinaryInDir(binDir, []string{"kander.exe", "kander-server.exe"})
	slices.Sort(staleFiles)
	slices.Sort(removed)
	testassert.DeepEq(t, removed, staleFiles)

	for _, p := range staleFiles {
		_, err := os.Lstat(p)
		testassert.True(t, errors.Is(err, os.ErrNotExist), "stale file still exists: %s", p)
	}
	testassert.Eq(t, testkit.ReadFile(t, locked), "locked")
	info, err := os.Lstat(staleDir)
	testassert.NoErr(t, err)
	testassert.True(t, info.IsDir(), "expected directory to remain")
	if symlinkCreated {
		linkInfo, err := os.Lstat(symlinkPath)
		testassert.NoErr(t, err)
		testassert.True(t, linkInfo.Mode()&os.ModeSymlink != 0, "expected symlink to remain")
		testassert.Eq(t, testkit.ReadFile(t, outsideTarget), "keep-target")
	}
	for _, p := range unrelated {
		testassert.Eq(t, testkit.ReadFile(t, p), "keep")
	}
}
