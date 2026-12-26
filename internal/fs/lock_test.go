package fs

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestOpenExistingLockFileNeverCreates(t *testing.T) {
	t.Run("missing file", func(t *testing.T) {
		root := t.TempDir()
		file, err := OpenExistingLockFile(root, filepath.Join(root, "worker.lock"))
		testassert.False(t, file != nil || err != nil, "a missing lock file is (nil, nil): %v, %v", file, err)
		if entries, _ := os.ReadDir(root); len(entries) != 0 {
			t.Fatalf("nothing is created: %v", entries)
		}
	})
	t.Run("missing parent", func(t *testing.T) {
		root := t.TempDir()
		path := filepath.Join(root, "absent", "worker.lock")
		file, err := OpenExistingLockFile(root, path)
		testassert.False(t, file != nil || err != nil, "a missing parent is (nil, nil): %v, %v", file, err)
		if entries, _ := os.ReadDir(root); len(entries) != 0 {
			t.Fatalf("no directory is created: %v", entries)
		}
	})
}

func TestOpenExistingLockFileOpensTheSameFile(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "worker.lock")
	testassert.NoErr(t, os.WriteFile(path, []byte("keep"), 0o600))
	file, err := OpenExistingLockFile(root, path)
	testassert.False(t, err != nil || file == nil, "open: %v, %v", file, err)
	opened, err := file.Stat()
	testassert.NoErr(t, err)
	testassert.NoErr(t, file.Close())
	if data, err := os.ReadFile(path); err != nil || string(data) != "keep" {
		t.Fatalf("the content is unchanged: %q, %v", data, err)
	}
	again, err := OpenLockFile(root, path)
	testassert.NoErr(t, err)
	defer again.Close()
	info, err := again.Stat()
	testassert.NoErr(t, err)
	testassert.True(t, os.SameFile(opened, info), "OpenLockFile reopens the file OpenExistingLockFile opened")
}

func TestOpenExistingLockFileRefusesWhatOpenLockFileRefuses(t *testing.T) {
	root := t.TempDir()
	directory := filepath.Join(root, "directory")
	testassert.NoErr(t, os.Mkdir(directory, 0o700))
	target := filepath.Join(root, "target")
	testassert.NoErr(t, os.WriteFile(target, []byte("preserve"), 0o600))
	link := filepath.Join(root, "link")
	linked := os.Symlink(target, link) == nil
	for name, path := range map[string]string{"directory": directory, "symlink": link} {
		t.Run(name, func(t *testing.T) {
			if name == "symlink" && !linked {
				t.Skip("symlink creation unavailable")
			}
			for open, fn := range map[string]func(string, string) (*os.File, error){
				"OpenLockFile":         OpenLockFile,
				"OpenExistingLockFile": OpenExistingLockFile,
			} {
				file, err := fn(root, path)
				if file != nil {
					_ = file.Close()
				}
				testassert.Err(t, err, "%s accepted a %s", open, name)
				testassert.False(t, name == "symlink" && !errors.Is(err, ErrUnsafe), "%s did not refuse the symlink as unsafe: %v", open, err)
			}
		})
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "preserve" {
		t.Fatal("opening changed the symlink target")
	}
}

// The handle must see a lock another handle holds: a worker holds worker.lock
// with OpenLockFile, and the probe opens it next to that handle.
func TestOpenExistingLockFileSeesAHeldLock(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "worker.lock")
	holder, err := OpenLockFile(root, path)
	testassert.NoErr(t, err)
	defer holder.Close()
	held, err := LockExclusive(holder)
	testassert.NoErr(t, err)
	probe, err := OpenExistingLockFile(root, path)
	testassert.False(t, err != nil || probe == nil, "a held lock file opens: %v, %v", probe, err)
	defer probe.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if lock, err := LockExclusiveContext(ctx, probe); err == nil {
		_ = lock.Unlock()
		t.Fatal("the probe took a lock another handle holds")
	}
	testassert.NoErr(t, held.Unlock())
	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	lock, err := LockExclusiveContext(ctx2, probe)
	testassert.NoErr(t, err, "the probe locks a free file")
	testassert.NoErr(t, lock.Unlock())
	testassert.NoErr(t, probe.Close())
	ctx3, cancel3 := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel3()
	again, err := LockExclusiveContext(ctx3, holder)
	testassert.NoErr(t, err, "the holder locks at once after the probe is closed")
	_ = again.Unlock()
}

func TestTryLockExclusiveNeverWaits(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "server.lock")
	holder, err := OpenLockFile(root, path)
	testassert.NoErr(t, err)
	defer holder.Close()
	probe, err := OpenLockFile(root, path)
	testassert.NoErr(t, err)
	defer probe.Close()
	lock, ok, err := TryLockExclusive(holder)
	testassert.False(t, err != nil || !ok || lock == nil, "a free lock is taken: %v, %v, %v", lock, ok, err)
	start := time.Now()
	if other, ok, err := TryLockExclusive(probe); err != nil || ok || other != nil {
		t.Fatalf("a held lock is reported held: %v, %v, %v", other, ok, err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("the probe waited %v", elapsed)
	}
	testassert.NoErr(t, lock.Unlock())
	again, ok, err := TryLockExclusive(probe)
	testassert.False(t, err != nil || !ok, "a released lock is taken: %v, %v", ok, err)
	_ = again.Unlock()
	if _, _, err := TryLockExclusive(nil); err == nil {
		t.Fatal("a nil file is refused")
	}
}

func TestSharedLockChild(t *testing.T) {
	root := os.Getenv("KANDER_TEST_LOCK_ROOT")
	if root == "" {
		return
	}
	f, err := OpenLockFile(root, filepath.Join(root, "access.lock"))
	testassert.NoErr(t, err)
	defer f.Close()
	fmt.Println("ready")
	var lock *ExclusiveLock
	if os.Getenv("KANDER_TEST_LOCK_SHARED") == "1" {
		lock, err = LockShared(f)
	} else {
		lock, err = LockExclusive(f)
	}
	testassert.NoErr(t, err)
	defer lock.Unlock()
	fmt.Println("locked")
}
func TestSharedLocksExcludeWriterAcrossProcesses(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "access.lock")
	first, err := OpenLockFile(root, path)
	testassert.NoErr(t, err)
	defer first.Close()
	second, err := OpenLockFile(root, path)
	testassert.NoErr(t, err)
	defer second.Close()
	one, err := LockShared(first)
	testassert.NoErr(t, err)
	defer one.Unlock()
	two, err := LockShared(second)
	testassert.NoErr(t, err)
	defer two.Unlock()
	reader := exec.Command(os.Args[0], "-test.run=^TestSharedLockChild$")
	reader.Env = append(os.Environ(), "KANDER_TEST_LOCK_ROOT="+root, "KANDER_TEST_LOCK_SHARED=1")
	if out, err := reader.CombinedOutput(); err != nil {
		t.Fatalf("concurrent reader failed: %v %s", err, out)
	}
	writer := exec.Command(os.Args[0], "-test.run=^TestSharedLockChild$")
	writer.Env = append(os.Environ(), "KANDER_TEST_LOCK_ROOT="+root)
	stdout, err := writer.StdoutPipe()
	testassert.NoErr(t, err)
	writer.Stderr = os.Stderr
	testassert.NoErr(t, writer.Start())
	defer func() {
		if writer.ProcessState == nil {
			_ = writer.Process.Kill()
			_ = writer.Wait()
		}
	}()
	scanner := bufio.NewScanner(stdout)
	testassert.False(t, !scanner.Scan() || scanner.Text() != "ready", "writer not ready")
	entered := make(chan bool, 1)
	go func() { entered <- scanner.Scan() && scanner.Text() == "locked" }()
	select {
	case <-entered:
		t.Fatal("writer entered while readers hold locks")
	case <-time.After(100 * time.Millisecond):
	}
	testassert.NoErr(t, one.Unlock())
	select {
	case <-entered:
		t.Fatal("writer entered while second reader holds lock")
	case <-time.After(100 * time.Millisecond):
	}
	testassert.NoErr(t, two.Unlock())
	select {
	case ok := <-entered:
		testassert.True(t, ok, "writer did not acquire lock")
	case <-time.After(10 * time.Second):
		t.Fatal("writer lock not released")
	}
	testassert.NoErr(t, writer.Wait())
}

func TestOpenLockFileConcurrentCreatorsKeepOneInode(t *testing.T) {
	root := t.TempDir()
	for round := range 8 {
		path := filepath.Join(root, fmt.Sprintf("lock-%d", round))
		type result struct {
			info os.FileInfo
			err  error
		}
		const contenders = 32
		start := make(chan struct{})
		results := make(chan result, contenders)
		var wait sync.WaitGroup
		for range contenders {
			wait.Go(func() {
				<-start
				file, err := OpenLockFile(root, path)
				var info os.FileInfo
				if err == nil {
					info, err = file.Stat()
					err = errors.Join(err, file.Close())
				}
				results <- result{info: info, err: err}
			})
		}
		close(start)
		wait.Wait()
		close(results)
		var first os.FileInfo
		for got := range results {
			testassert.Nil(t, got.err, "round %d: concurrent lock open: %v", round, got.err)
			if first == nil {
				first = got.info
			} else if !os.SameFile(first, got.info) {
				t.Fatalf("round %d: lock contenders acquired different inodes", round)
			}
		}
	}
}

func TestOpenLockFileRejectsSymlinkAndDirectory(t *testing.T) {
	root := t.TempDir()
	t.Run("directory", func(t *testing.T) {
		path := filepath.Join(root, "directory")
		testassert.NoErr(t, os.Mkdir(path, 0o700))
		file, err := OpenLockFile(root, path)
		if file != nil {
			_ = file.Close()
		}
		testassert.Err(t, err, "directory accepted as a lock")
	})
	t.Run("symlink", func(t *testing.T) {
		target := filepath.Join(root, "target")
		testassert.NoErr(t, os.WriteFile(target, []byte("preserve"), 0o600))
		path := filepath.Join(root, "link")
		if err := os.Symlink(target, path); err != nil {
			t.Skipf("symlink creation unavailable: %v", err)
		}
		file, err := OpenLockFile(root, path)
		if file != nil {
			_ = file.Close()
		}
		testassert.ErrIs(t, err, ErrUnsafe, "symlink lock was not refused")
		data, err := os.ReadFile(target)
		testassert.False(t, err != nil || string(data) != "preserve", "lock open changed the symlink target")
	})
}
