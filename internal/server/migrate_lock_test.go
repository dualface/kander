package server

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/dualface/kander/v2/internal/fs"
)

func TestImportSnapshotPreservesFilesWhileTheSourceLockIsHeld(t *testing.T) {
	root := t.TempDir()
	v1InitDir(t, root)
	lockDir := filepath.Join(root, ".kander", "locks")
	if err := os.MkdirAll(lockDir, 0o700); err != nil {
		t.Fatal(err)
	}
	boardLockPath := filepath.Join(lockDir, "board.lock")
	if err := os.WriteFile(boardLockPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	const other = ".kander/locks/evidence.lock"
	if err := fs.WriteTextAtomic(root, filepath.Join(root, filepath.FromSlash(other)), "original bytes\n", false); err != nil {
		t.Fatal(err)
	}
	before, digest, err := snapshotTree(root)
	if err != nil {
		t.Fatal(err)
	}
	f, err := fs.OpenLockFile(root, boardLockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	lock, err := fs.LockExclusive(f)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Unlock() }()
	after, actual, err := snapshotTree(root)
	if err != nil {
		t.Fatal(err)
	}
	if actual != digest || !slices.Equal(after, before) || !slices.Contains(after, ".kander/locks/board.lock") {
		t.Fatalf("locked snapshot lost a file or changed its digest: %v", after)
	}
	for rel, expected := range map[string]string{".kander/locks/board.lock": "", other: "original bytes\n"} {
		data, err := fs.ReadRegularFile(root, filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil || string(data) != expected {
			t.Fatalf("copy %s while locked: %q %v", rel, data, err)
		}
	}
}
