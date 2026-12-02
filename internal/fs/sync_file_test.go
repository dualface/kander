package fs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSyncFileFlushesARegularFileAndRefusesOthers(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "dir", "file.json")
	if err := os.Mkdir(filepath.Join(root, "dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := WriteTextAtomic(root, path, "{}", true); err != nil {
		t.Fatal(err)
	}
	if err := SyncFile(root, path); err != nil {
		t.Fatal(err)
	}
	if err := SyncFile(root, filepath.Join(root, "dir", "missing.json")); err == nil {
		t.Fatal("SyncFile accepted a missing file")
	}
	if err := os.Mkdir(filepath.Join(root, "dir", "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := SyncFile(root, filepath.Join(root, "dir", "sub")); err == nil {
		t.Fatal("SyncFile accepted a directory")
	}
}
