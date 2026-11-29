package remote

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
)

// interactiveTerminalForTest makes this process a terminal without the execution variables of an
// agent session, which the session that runs the tests may have set.
func interactiveTerminalForTest(t *testing.T, terminal bool) {
	t.Helper()
	for _, name := range executionVariables {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(UseInteractiveTerminalForTest(func() bool { return terminal }))
}

func TestRecordInteractiveEnvConditions(t *testing.T) {
	home := filepath.Join(t.TempDir(), "client")
	interactiveTerminalForTest(t, false)
	if recorded, err := RecordInteractiveEnv(home, InteractiveEnvDoctor); recorded || err != nil {
		t.Fatalf("without a terminal: recorded=%v err=%v", recorded, err)
	}
	if _, err := os.Stat(InteractiveEnvPath(home)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a snapshot without a terminal: %v", err)
	}
	interactiveTerminalForTest(t, true)
	for _, name := range executionVariables {
		t.Run(name, func(t *testing.T) {
			// Set counts, also when empty.
			t.Setenv(name, "")
			if recorded, err := RecordInteractiveEnv(home, InteractiveEnvTUI); recorded || err != nil {
				t.Fatalf("with %s: recorded=%v err=%v", name, recorded, err)
			}
		})
	}
	if recorded, err := RecordInteractiveEnv(home, InteractiveEnvInstall); !recorded || err != nil {
		t.Fatalf("in a terminal: recorded=%v err=%v", recorded, err)
	}
	snapshot, ok, err := ReadInteractiveEnv(home)
	if !ok || err != nil || snapshot.Command != InteractiveEnvInstall || snapshot.RecordedAt.IsZero() {
		t.Fatalf("snapshot %+v ok=%v err=%v", snapshot, ok, err)
	}
}

// The snapshot drops the variables of the exclusion table through the one filter of the worker
// and keeps PATH exactly as the terminal has it.
func TestInteractiveEnvFiltersAndKeepsPath(t *testing.T) {
	home := t.TempDir()
	interactiveTerminalForTest(t, true)
	sep := string(os.PathListSeparator)
	path := strings.Join([]string{"relative", "", filepath.Join(home, "venv", "bin"), filepath.Join(home, "venv", "bin")}, sep)
	t.Setenv("PATH", path)
	t.Setenv("SSH_AUTH_SOCK", "/tmp/agent.sock")
	t.Setenv("DISPLAY", ":1")
	t.Setenv("INTERACTIVE_SNAPSHOT_PROBE", "kept")
	if _, err := RecordInteractiveEnv(home, InteractiveEnvDoctor); err != nil {
		t.Fatal(err)
	}
	snapshot, ok, err := ReadInteractiveEnv(home)
	if !ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if !slices.Contains(snapshot.Env, "PATH="+path) || !slices.Contains(snapshot.Env, "INTERACTIVE_SNAPSHOT_PROBE=kept") {
		t.Fatalf("snapshot env %v", snapshot.Env)
	}
	for _, entry := range snapshot.Env {
		name, _, _ := strings.Cut(entry, "=")
		if process.ExcludedVariable(name, runtime.GOOS == "windows") {
			t.Fatalf("an excluded variable in the snapshot: %s", name)
		}
	}
	if want := process.FilterResolvedEnvironment(os.Environ(), runtime.GOOS == "windows"); !slices.Equal(snapshot.Env, want) {
		t.Fatalf("the snapshot is not the filtered environment")
	}
}

func TestInteractiveEnvFileIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes; the Windows DACL has its own test")
	}
	home := t.TempDir()
	interactiveTerminalForTest(t, true)
	if _, err := RecordInteractiveEnv(home, InteractiveEnvDoctor); err != nil {
		t.Fatal(err)
	}
	path := InteractiveEnvPath(home)
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("new file mode %o", info.Mode().Perm())
	}
	if _, open := InteractiveEnvTooOpen(home); open {
		t.Fatal("a 0600 file reported as too open")
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if mode, open := InteractiveEnvTooOpen(home); !open || mode != 0o644 {
		t.Fatalf("a 0644 file: mode %o open %v", mode, open)
	}
	if _, err := RecordInteractiveEnv(home, InteractiveEnvDoctor); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("rewritten file mode %o", info.Mode().Perm())
	}
}

// A symlink at the snapshot path is refused on write and counts as no snapshot on read.
func TestInteractiveEnvRefusesSymlink(t *testing.T) {
	home := t.TempDir()
	interactiveTerminalForTest(t, true)
	target := filepath.Join(t.TempDir(), "elsewhere.json")
	if _, err := RecordInteractiveEnv(t.TempDir(), InteractiveEnvDoctor); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte(`{"schema":1,"recorded_at":"2026-11-30T07:00:00Z","command":"doctor","env":["PATH=/bin"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, InteractiveEnvPath(home)); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}
	if _, ok, _ := ReadInteractiveEnv(home); ok {
		t.Fatal("a symlinked snapshot was read")
	}
	if _, err := RecordInteractiveEnv(home, InteractiveEnvDoctor); !errors.Is(err, fs.ErrUnsafe) {
		t.Fatalf("write through a symlink: %v", err)
	}
}

// The digest key is created once and never replaced; a digest depends on the key.
func TestEnvDigestKey(t *testing.T) {
	home := t.TempDir()
	if _, err := LoadEnvDigestKey(home, false); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a missing key without create: %v", err)
	}
	key, err := LoadEnvDigestKey(home, true)
	if err != nil || len(key) != 32 {
		t.Fatalf("key %x err %v", key, err)
	}
	again, err := LoadEnvDigestKey(home, true)
	if err != nil || string(again) != string(key) {
		t.Fatal("a second load created another key")
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(filepath.Join(home, EnvDigestKeyName)); info.Mode().Perm() != 0o600 {
			t.Fatalf("key mode %o", info.Mode().Perm())
		}
	}
	other := make([]byte, 32)
	if EnvDigest(key, "A=b") == EnvDigest(other, "A=b") || EnvDigestKeyID(key) == EnvDigestKeyID(other) || len(EnvDigest(key, "A=b")) != 16 || len(EnvDigestKeyID(key)) != 8 {
		t.Fatal("digests do not depend on the key")
	}
	// A file that holds no valid key is an error and stays as it is.
	path := filepath.Join(home, EnvDigestKeyName)
	if err := os.WriteFile(path, []byte("broken\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadEnvDigestKey(home, true); err == nil {
		t.Fatal("a broken key was accepted")
	}
	if data, _ := os.ReadFile(path); string(data) != "broken\n" {
		t.Fatal("a broken key was replaced")
	}
}

// Only doctor and install (the install steps) and bare kander (its startup check) record the
// snapshot; no other command calls the recorder.
func TestOnlyThreeEntriesRecordTheSnapshot(t *testing.T) {
	var callers []string
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && (entry.Name() == ".git" || entry.Name() == "worktrees" || entry.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), "RecordInteractiveEnv(") && !strings.HasSuffix(path, "interactive_env.go") {
			rel, _ := filepath.Rel(root, path)
			callers = append(callers, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(callers)
	if want := []string{"internal/menu/doctor_env_diff.go", "internal/tui/cmd.go"}; !slices.Equal(callers, want) {
		t.Fatalf("callers %v, want %v", callers, want)
	}
}
