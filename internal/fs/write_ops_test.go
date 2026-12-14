package fs

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestDirectoryWriterCreatesNewFilesOnly(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "stage", "cards")
	testassert.NoErr(t, os.MkdirAll(dir, 0o700))
	w, err := OpenDirectoryWriter(root, dir)
	testassert.NoErr(t, err)
	defer w.Close()
	testassert.NoErr(t, w.CreateInherited("spec.md", []byte("spec")))
	if data, err := os.ReadFile(filepath.Join(dir, "spec.md")); err != nil || string(data) != "spec" {
		t.Fatalf("written file: %q %v", data, err)
	}
	testassert.ErrIs(t, w.CreateInherited("spec.md", []byte("other")), os.ErrExist, "replaced an existing file")
	invalid := []string{"", ".", "..", "a/b"}
	if runtime.GOOS == "windows" {
		invalid = append(invalid, `a\b`)
	} else if err := w.CreateInherited(`run\output.txt`, []byte("posix")); err != nil {
		t.Fatalf("a backslash is an ordinary POSIX name character: %v", err)
	}
	for _, name := range invalid {
		testassert.Err(t, w.CreateInherited(name, nil), "created %q", name)
	}
	testassert.NoErr(t, SyncTree(root, filepath.Join(root, "stage"), []string{"cards/spec.md"}, []string{"cards"}))
}

func TestDirectoryWriterRefusesALinkedDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need a privilege on Windows; reparse points are covered by the shared path checks")
	}
	root := t.TempDir()
	outside := t.TempDir()
	testassert.NoErr(t, os.Symlink(outside, filepath.Join(root, "linked")))
	if w, err := OpenDirectoryWriter(root, filepath.Join(root, "linked")); err == nil {
		w.Close()
		t.Fatal("opened a directory through a link")
	}
}

func TestPrivateStreamingFileIsExclusiveAndReadIsBounded(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "archive-member")
	f, err := CreatePrivateRegularFile(root, path)
	testassert.NoErr(t, err)
	_, writeErr := io.WriteString(f, "abcdef")
	testassert.NoErr(t, errors.Join(writeErr, f.Close()))
	if f, err := CreatePrivateRegularFile(root, path); !errors.Is(err, os.ErrExist) {
		if f != nil {
			f.Close()
		}
		t.Fatalf("created existing file: %v", err)
	}
	var got bytes.Buffer
	if n, err := CopyRegularFile(&got, root, path, 3); n != 3 || err != nil || got.String() != "abc" {
		t.Fatalf("bounded copy = %d %q %v", n, got.String(), err)
	}
}

func TestInheritedStreamingFileIsExclusiveAndFollowsTheUmask(t *testing.T) {
	old := unixUmask(0o022)
	defer unixUmask(old)
	root := t.TempDir()
	path := filepath.Join(root, "received-member")
	f, err := CreateInheritedRegularFile(root, path)
	testassert.NoErr(t, err)
	_, writeErr := io.WriteString(f, "abc")
	testassert.NoErr(t, errors.Join(writeErr, f.Close()))
	if f, err := CreateInheritedRegularFile(root, path); !errors.Is(err, os.ErrExist) {
		if f != nil {
			f.Close()
		}
		t.Fatalf("created existing file: %v", err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	info, err := os.Stat(path)
	testassert.False(t, err != nil || info.Mode().Perm() != 0o644, "inherited file mode: %v %v", info, err)
}

func TestReplaceRegularFile(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "data")
	testassert.NoErr(t, os.Mkdir(dir, 0o700))
	source, target := filepath.Join(dir, "new.tmp"), filepath.Join(dir, "current")
	write := func(path, text string) {
		t.Helper()
		testassert.NoErr(t, os.WriteFile(path, []byte(text), 0o600))
	}
	// A missing target is created.
	write(source, "first")
	testassert.NoErr(t, ReplaceRegularFile(root, source, target))
	// An existing regular file is replaced in one step.
	write(source, "second")
	testassert.NoErr(t, ReplaceRegularFile(root, source, target))
	if data, err := os.ReadFile(target); err != nil || string(data) != "second" {
		t.Fatalf("target = %q, %v", data, err)
	}
	if _, err := os.Stat(source); !os.IsNotExist(err) {
		t.Fatalf("the source must be gone: %v", err)
	}
	// A directory at the target, or a source that is not a regular file, is refused.
	write(source, "third")
	blocked := filepath.Join(dir, "blocked")
	testassert.NoErr(t, os.Mkdir(blocked, 0o700))
	testassert.Err(t, ReplaceRegularFile(root, source, blocked), "a directory target must be refused")
	testassert.Err(t, ReplaceRegularFile(root, blocked, target), "a directory source must be refused")
	if runtime.GOOS != "windows" {
		link := filepath.Join(dir, "link")
		testassert.NoErr(t, os.Symlink(target, link))
		testassert.Err(t, ReplaceRegularFile(root, source, link), "a link target must be refused")
	}
	if data, _ := os.ReadFile(target); string(data) != "second" {
		t.Fatalf("a refused replacement must leave the target alone: %q", data)
	}
}

func TestOpenRegularFileIfExists(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "file")
	t.Run("missing file and parent", func(t *testing.T) {
		for _, missing := range []string{path, filepath.Join(root, "absent", "file")} {
			file, err := OpenRegularFileIfExists(root, missing)
			testassert.False(t, file != nil || err != nil, "%s: (nil, nil) expected: %v, %v", missing, file, err)
		}
		if entries, _ := os.ReadDir(root); len(entries) != 0 {
			t.Fatalf("nothing is created: %v", entries)
		}
	})
	t.Run("directory", func(t *testing.T) {
		directory := filepath.Join(root, "directory")
		testassert.NoErr(t, os.Mkdir(directory, 0o700))
		file, err := OpenRegularFileIfExists(root, directory)
		if file != nil {
			_ = file.Close()
		}
		testassert.Err(t, err, "a directory is not a regular file")
	})
	t.Run("regular file", func(t *testing.T) {
		testassert.NoErr(t, os.WriteFile(path, []byte("content"), 0o600))
		file, err := OpenRegularFileIfExists(root, path)
		testassert.False(t, err != nil || file == nil, "open: %v, %v", file, err)
		defer file.Close()
		buf := make([]byte, 7)
		if n, err := file.Read(buf); err != nil || string(buf[:n]) != "content" {
			t.Fatalf("read: %q, %v", buf[:n], err)
		}
		// On Windows the handle does not share write: another write open
		// fails while it lives, and a read open succeeds. POSIX shares both.
		writer, writeErr := os.OpenFile(path, os.O_WRONLY, 0)
		if writer != nil {
			_ = writer.Close()
		}
		reader, readErr := os.Open(path)
		if reader != nil {
			_ = reader.Close()
		}
		testassert.NoErr(t, readErr, "a read open succeeds")
		testassert.False(t, runtime.GOOS == "windows" && writeErr == nil, "a write open must fail while the handle lives")
		testassert.False(t, runtime.GOOS != "windows" && writeErr != nil, "a write open succeeds: %v", writeErr)
	})
}

func TestNextRenameWait(t *testing.T) {
	var total time.Duration
	for _, wait := range renameBackoff {
		total += wait
	}
	testassert.False(t, total > time.Second, "backoff adds up to %v, want at most 1s", total)

	backoff := []time.Duration{time.Millisecond, 2 * time.Millisecond}
	for attempt, want := range backoff {
		wait, retry := nextRenameWait(backoff, attempt, true)
		testassert.False(t, !retry || wait != want, "busy attempt %d: got (%v, %v), want (%v, true)", attempt, wait, retry, want)
	}
	testassert.False(t, testassert.OkOf(nextRenameWait(backoff, len(backoff), true)), "a busy failure after the last wait must not be retried")
	for attempt := 0; attempt <= len(backoff); attempt++ {
		testassert.False(t, testassert.OkOf(nextRenameWait(backoff, attempt, false)), "a non-busy failure at attempt %d must not be retried", attempt)
	}
}

func TestSyncFileFlushesARegularFileAndRefusesOthers(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "dir", "file.json")
	testassert.NoErr(t, os.Mkdir(filepath.Join(root, "dir"), 0o700))
	testassert.NoErr(t, WriteTextAtomic(root, path, "{}", true))
	testassert.NoErr(t, SyncFile(root, path))
	testassert.Err(t, SyncFile(root, filepath.Join(root, "dir", "missing.json")), "SyncFile accepted a missing file")
	testassert.NoErr(t, os.Mkdir(filepath.Join(root, "dir", "sub"), 0o700))
	testassert.Err(t, SyncFile(root, filepath.Join(root, "dir", "sub")), "SyncFile accepted a directory")
}
