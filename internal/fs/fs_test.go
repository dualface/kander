package fs

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestExclusiveLockBlocksAnotherProcess(t *testing.T) {
	if os.Getenv("KANDER_FS_LOCK_HELPER") == "1" {
		lockHelper()
		os.Exit(0)
	}
	dir := t.TempDir()
	lockPath := filepath.Join(dir, "lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	testassert.NoErr(t, err)
	defer f.Close()
	lock, err := LockExclusive(f)
	testassert.NoErr(t, err)
	marker := filepath.Join(dir, "acquired")
	cmd := exec.Command(os.Args[0], "-test.run=TestExclusiveLockBlocksAnotherProcess", "-test.v=false")
	cmd.Env = append(os.Environ(),
		"KANDER_FS_LOCK_HELPER=1",
		"KANDER_FS_LOCK_PATH="+lockPath,
		"KANDER_FS_LOCK_MARKER="+marker,
	)
	testassert.NoErr(t, cmd.Start())
	time.Sleep(250 * time.Millisecond)
	testassert.False(t, cmd.ProcessState != nil && cmd.ProcessState.Exited(), "exclusive lock did not block")
	testassert.Err(t, testassert.ErrOf(os.Stat(marker)), "helper acquired lock while parent still holds it")
	testassert.NoErr(t, lock.Unlock())
	testassert.NoErr(t, cmd.Wait())
	data, err := os.ReadFile(marker)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(data), "acquired", "marker=%q", data)
}

func lockHelper() {
	path := os.Getenv("KANDER_FS_LOCK_PATH")
	marker := os.Getenv("KANDER_FS_LOCK_MARKER")
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		os.Exit(2)
	}
	defer f.Close()
	lock, err := LockExclusive(f)
	if err != nil {
		os.Exit(3)
	}
	_ = os.WriteFile(marker, []byte("acquired"), 0o600)
	_ = lock.Unlock()
	os.Exit(0)
}

func TestPosixAtomicCreateIsPrivateAndRejectsSymlinkRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX no-follow backend only")
	}
	base := t.TempDir()
	root := filepath.Join(base, "board")
	state := filepath.Join(root, "backlog")
	testassert.NoErr(t, os.MkdirAll(state, 0o755))
	document := filepath.Join(state, "20260823-private-task.md")
	testassert.NoErr(t, WriteTextAtomic(root, document, "private\n", false))
	st, err := os.Stat(document)
	testassert.NoErr(t, err)
	testassert.Eq(t, st.Mode().Perm(), 0o600, "mode=%o", st.Mode().Perm())
	rootLink := filepath.Join(base, "board-link")
	testassert.NoErr(t, os.Symlink(root, rootLink))
	_, err = ReadRegularFile(rootLink, filepath.Join(rootLink, "backlog", filepath.Base(document)))
	testassert.ErrIs(t, err, ErrUnsafe, "expected unsafe")
}

func TestOpenWritableRegularFileAndMakeReadOnly(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "runtime.log")
	testassert.NoErr(t, WriteTextAtomic(root, path, "old\n", false))
	f, err := OpenWritableRegularFile(root, path)
	testassert.NoErr(t, err)
	if err := f.Truncate(0); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if _, err := f.WriteString("new\n"); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	testassert.NoErr(t, f.Close())
	data, err := ReadRegularFile(root, path)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(data), "new\n", "data=%q", data)
	testassert.NoErr(t, MakeRegularFileReadOnly(root, path))
	if runtime.GOOS != "windows" {
		st, err := os.Stat(path)
		testassert.NoErr(t, err)
		testassert.Eq(t, st.Mode().Perm(), 0o400, "mode=%o", st.Mode().Perm())
	}
}

func TestRemoveRegularFileIfExists(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "prefs.json")
	testassert.NoErr(t, os.WriteFile(path, []byte("{}\n"), 0o600))
	removed, err := RemoveRegularFileIfExists(root, path)
	testassert.False(t, err != nil || !removed, "removed=%v err=%v", removed, err)
	removed, err = RemoveRegularFileIfExists(root, path)
	testassert.False(t, err != nil || removed, "second removed=%v err=%v", removed, err)
	target := filepath.Join(root, "target")
	testassert.NoErr(t, os.WriteFile(target, []byte("keep\n"), 0o600))
	link := filepath.Join(root, "link")
	testassert.NoErr(t, os.Symlink(target, link))
	testassert.ErrIs(t, testassert.ErrOf(RemoveRegularFileIfExists(root, link)), ErrUnsafe, "expected unsafe symlink error")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(target)), "target was removed")
}

func TestPosixNeutralAppendAndInheritedDirectories(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX no-follow backend only")
	}
	root := t.TempDir()
	gitDir := filepath.Join(root, ".git")
	testassert.NoErr(t, os.Mkdir(gitDir, 0o755))
	info := filepath.Join(gitDir, "info")
	old := unixUmask(0o022)
	defer unixUmask(old)
	testassert.NoErr(t, EnsureInheritedDirectoryPath(info))
	st, err := os.Stat(info)
	testassert.NoErr(t, err)
	testassert.Eq(t, st.Mode().Perm(), 0o755, "inherited dir mode=%o", st.Mode().Perm())
	exclude := filepath.Join(info, "exclude")
	testassert.NoErr(t, AppendUniqueLine(gitDir, exclude, "/kanban/"))
	testassert.NoErr(t, AppendUniqueLine(gitDir, exclude, "/kanban/"))
	data, err := os.ReadFile(exclude)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(data), "/kanban/\n", "exclude=%q", data)
	st, err = os.Stat(exclude)
	testassert.NoErr(t, err)
	testassert.Eq(t, st.Mode().Perm(), 0o644, "exclude mode=%o", st.Mode().Perm())
}

func TestPosixPrivateDirectoryCreateIsStrict(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX no-follow backend only")
	}
	root := t.TempDir()
	private := filepath.Join(root, "private")
	testassert.NoErr(t, CreatePrivateDirectory(root, private))
	st, err := os.Stat(private)
	testassert.NoErr(t, err)
	testassert.Eq(t, st.Mode().Perm(), 0o700, "mode=%o", st.Mode().Perm())
	testassert.ErrIs(t, CreatePrivateDirectory(root, private), os.ErrExist, "expected exist")
	nested := filepath.Join(root, "a", "b")
	testassert.ErrIs(t, EnsurePrivateDirectory(root, nested, false), os.ErrNotExist, "expected not exist")
	testassert.NoErr(t, EnsurePrivateDirectory(root, nested, true))
	st, err = os.Stat(nested)
	testassert.NoErr(t, err)
	testassert.Eq(t, st.Mode().Perm(), 0o700, "nested mode=%o", st.Mode().Perm())
}

func TestPosixPrivateRuntimeCleanupNeverFollowsSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX no-follow backend only")
	}
	base := t.TempDir()
	parent := filepath.Join(base, "runtime-parent")
	testassert.NoErr(t, os.Mkdir(parent, 0o755))
	victim := filepath.Join(base, "victim.txt")
	testassert.NoErr(t, os.WriteFile(victim, []byte("outside\n"), 0o644))
	temp, err := CreatePrivateTempDir(parent, "codex-review.")
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.Symlink(victim, filepath.Join(temp.Path, "planted-link")))
	locked := filepath.Join(temp.Path, "locked")
	testassert.NoErr(t, os.Mkdir(locked, 0o700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(locked, "inside.txt"), []byte("inside\n"), 0o600))
	testassert.NoErr(t, os.Chmod(locked, 0o000))
	testassert.NoErr(t, os.Chmod(temp.Path, 0o500))
	testassert.NoErr(t, temp.Close())
	testassert.ErrIs(t, testassert.ErrOf(os.Lstat(temp.Path)), os.ErrNotExist, "temp still exists")
	data, err := os.ReadFile(victim)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(data), "outside\n", "victim=%q", data)
}

func TestReadWriteRenameAndEscape(t *testing.T) {
	root := t.TempDir()
	todo := filepath.Join(root, "todo")
	working := filepath.Join(root, "working")
	testassert.NoErr(t, os.Mkdir(todo, 0o755))
	testassert.NoErr(t, os.Mkdir(working, 0o755))
	source := filepath.Join(todo, "20260823-safe-task.md")
	testassert.NoErr(t, os.WriteFile(source, []byte("old\n"), 0o644))
	data, err := ReadRegularFile(root, source)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(data), "old\n", "read=%q", data)
	emptyPath := filepath.Join(todo, "empty.md")
	testassert.NoErr(t, os.WriteFile(emptyPath, nil, 0o644))
	empty, err := ReadRegularFile(root, emptyPath)
	testassert.NoErr(t, err)
	testassert.Eq(t, len(empty), 0, "empty=%q", empty)
	large := make([]byte, (32<<10)+64)
	for i := range large {
		large[i] = byte('A' + i%26)
	}
	largePath := filepath.Join(todo, "large.md")
	testassert.NoErr(t, os.WriteFile(largePath, large, 0o644))
	gotLarge, err := ReadRegularFile(root, largePath)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(gotLarge), string(large), "large file truncated: got %d want %d", len(gotLarge), len(large))
	overMeg := make([]byte, (1<<20)+17)
	for i := range overMeg {
		overMeg[i] = byte(i)
	}
	overPath := filepath.Join(todo, "over-meg.md")
	testassert.NoErr(t, os.WriteFile(overPath, overMeg, 0o644))
	gotOver, err := ReadRegularFile(root, overPath)
	testassert.NoErr(t, err)
	testassert.False(t, len(gotOver) != len(overMeg) || gotOver[len(gotOver)-1] != overMeg[len(overMeg)-1] || gotOver[0] != overMeg[0], "1MiB-plus file truncated: got %d want %d", len(gotOver), len(overMeg))
	got, ok, err := ReadRegularFileIfExists(root, source)
	testassert.False(t, err != nil || !ok || string(got) != "old\n", "if-exists %q %v %v", got, ok, err)
	missing, ok, err := ReadRegularFileIfExists(root, filepath.Join(todo, "missing.md"))
	testassert.False(t, err != nil || ok || missing != nil, "missing %v %v %v", missing, ok, err)
	testassert.NoErr(t, WriteTextAtomic(root, source, "new\n", true))
	target := filepath.Join(working, filepath.Base(source))
	testassert.NoErr(t, Rename(root, source, target))
	testassert.ErrIs(t, testassert.ErrOf(os.Lstat(source)), os.ErrNotExist, "source still exists")
	data, err = ReadRegularFile(root, target)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(data), "new\n", "moved=%q", data)
	outside := filepath.Join(filepath.Dir(root), "outside.txt")
	testassert.NoErr(t, os.WriteFile(outside, []byte("nope"), 0o644))
	testassert.ErrIs(t, WriteTextAtomic(root, outside, "x", true), ErrUnsafe, "escape write")
}

func TestIsReparsePointSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("covered by junction tests on Windows")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "t")
	link := filepath.Join(dir, "l")
	testassert.NoErr(t, os.Mkdir(target, 0o755))
	testassert.NoErr(t, os.Symlink(target, link))
	testassert.True(t, IsReparsePoint(link), "expected symlink")
	testassert.False(t, IsReparsePoint(target), "plain dir")
	testassert.False(t, IsReparsePoint(filepath.Join(dir, "missing")), "missing")
}

// The creator keeps a handle on the private temporary directory the whole time. On Windows that handle's share mode must allow
// later writes and deletes, otherwise the review runtime can neither write nor read back files in its own directory.
func TestPrivateTempDirSupportsProtectedIO(t *testing.T) {
	temp, err := CreatePrivateTempDir(t.TempDir(), "codex-review.")
	testassert.NoErr(t, err)
	defer func() {
		testassert.CheckNoErr(t, temp.Close(), "cleanup")
	}()
	evidence := filepath.Join(temp.Path, "evidence.txt")
	errorLog := filepath.Join(temp.Path, "error.log")
	for _, path := range []string{evidence, errorLog} {
		testassert.NoErr(t, WriteTextAtomic(temp.Path, path, "body\n", false), "write %s", path)
	}
	stream, err := OpenWritableRegularFile(temp.Path, errorLog)
	testassert.NoErr(t, err, "open writable")
	defer stream.Close()
	data, err := ReadRegularFile(temp.Path, evidence)
	testassert.NoErr(t, err, "read")
	testassert.Eq(t, string(data), "body\n", "data=%q", data)
	// The finalAccess of ListDirectory includes FILE_LIST_DIRECTORY, which really does trigger the sharing check on the directory leaf.
	entries, err := ListDirectory(temp.Path, temp.Path)
	testassert.NoErr(t, err, "list")
	testassert.Eq(t, len(entries), 2, "entries=%v", entries)
	testassert.NoErr(t, testassert.ErrOf(RemoveRegularFileIfExists(temp.Path, evidence)), "remove")
}

func TestWriteExecutableAtomicInherited(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "kander")
	testassert.NoErr(t, WriteExecutableAtomicInherited(root, path, []byte("#!/bin/sh\n"), false))
	st, err := os.Stat(path)
	testassert.NoErr(t, err)
	testassert.False(t, runtime.GOOS != "windows" && st.Mode()&0o111 == 0, "missing execute bits: %o", st.Mode().Perm())
	testassert.NoErr(t, WriteExecutableAtomicInherited(root, path, []byte("#!/bin/sh\necho 1\n"), true))
	got, err := os.ReadFile(path)
	testassert.False(t, err != nil || string(got) != "#!/bin/sh\necho 1\n", "got %q err=%v", got, err)
}

func TestRemoveEmptyDirectoryIfExists(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "reviews")
	testassert.NoErr(t, os.MkdirAll(filepath.Join(dir, "run"), 0o700))
	testassert.Err(t, testassert.ErrOf(RemoveEmptyDirectoryIfExists(root, dir)), "non-empty directory removed")
	if ok, err := RemoveEmptyDirectoryIfExists(root, filepath.Join(dir, "run")); err != nil || !ok {
		t.Fatalf("remove empty: ok=%v err=%v", ok, err)
	}
	if ok, err := RemoveEmptyDirectoryIfExists(root, filepath.Join(dir, "run")); err != nil || ok {
		t.Fatalf("missing: ok=%v err=%v", ok, err)
	}
	file := filepath.Join(dir, "plan.json")
	testassert.NoErr(t, os.WriteFile(file, []byte("{}"), 0o600))
	testassert.Err(t, testassert.ErrOf(RemoveEmptyDirectoryIfExists(root, file)), "file removed as a directory")
	target := filepath.Join(root, "target")
	testassert.NoErr(t, os.Mkdir(target, 0o700))
	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err == nil {
		testassert.Err(t, testassert.ErrOf(RemoveEmptyDirectoryIfExists(root, link)), "symlink followed")
		testassert.NoErr(t, testassert.ErrOf(os.Stat(target)), "link target removed")
	}
}

func TestRemoveNonDirectoryIfExists(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "KANDER-AGENTS.md")
	testassert.NoErr(t, WriteBytesAtomicInherited(root, target, []byte("# rules\n"), false))
	link := filepath.Join(root, "AGENTS.md")
	if err := os.Symlink("KANDER-AGENTS.md", link); err != nil {
		testassert.
			// Symlink creation needs privileges on Windows; a regular file removes the same way.
			NoErr(t, os.WriteFile(link, []byte("# rules\n"), 0o644))
	}
	ok, err := RemoveNonDirectoryIfExists(root, link)
	testassert.False(t, err != nil || !ok, "remove link: ok=%v err=%v", ok, err)
	testassert.NoErr(t, testassert.ErrOf(os.Lstat(target)), "link target removed")
	ok, err = RemoveNonDirectoryIfExists(root, filepath.Join(root, "missing"))
	testassert.False(t, err != nil || ok, "missing: ok=%v err=%v", ok, err)
	dir := filepath.Join(root, "sub")
	testassert.NoErr(t, os.Mkdir(dir, 0o755))
	testassert.Err(t, testassert.ErrOf(RemoveNonDirectoryIfExists(root, dir)), "directory removal must be refused")
}
