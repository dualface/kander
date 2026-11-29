//go:build unix

package fs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// A private write replaces a wider file with one that is 0600, and the replacement is 0600
// before the rename publishes it.
func TestWriteTextAtomicPrivateNarrowsBeforeRename(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "secret.json")
	if err := os.WriteFile(path, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	var seen []uint32
	beforePublish = func(parentFD int, tempName string) {
		var st unix.Stat_t
		if err := unix.Fstatat(parentFD, tempName, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			t.Errorf("stat temp: %v", err)
			return
		}
		seen = append(seen, uint32(st.Mode&0o777))
	}
	t.Cleanup(func() { beforePublish = nil })
	if err := WriteTextAtomicPrivate(root, path, "new\n", true); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 1 || seen[0] != 0o600 {
		t.Fatalf("modes before the rename: %o", seen)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode=%o", st.Mode().Perm())
	}
	// The ordinary private write keeps the mode of the file it replaces.
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteTextAtomic(root, path, "kept\n", true); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o644 {
		t.Fatalf("WriteTextAtomic changed the mode to %o", st.Mode().Perm())
	}
}

// A new private file is 0600, an exclusive write refuses an existing file, and a symlink at the
// path is refused without writing through it.
func TestWriteTextAtomicPrivateCreatesAndRefusesSymlink(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "key")
	if err := WriteTextAtomicPrivate(root, path, "k\n", false); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode=%o", st.Mode().Perm())
	}
	if err := WriteTextAtomicPrivate(root, path, "other\n", false); !errors.Is(err, os.ErrExist) {
		t.Fatalf("exclusive write over an existing file: %v", err)
	}
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("target\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := WriteTextAtomicPrivate(root, link, "x\n", true); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("write through a symlink: %v", err)
	}
	if data, _ := os.ReadFile(target); string(data) != "target\n" {
		t.Fatalf("the symlink target changed: %q", data)
	}
}
