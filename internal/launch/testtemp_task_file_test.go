package launch

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/process"
)

const (
	taskFileChildEnv  = "KANDER_LAUNCH_TEST_TASK_FILE_CHILD"
	testTempMarkerEnv = "TESTTEMP_DIR" // Same marker name as internal/testtemp.
	testTempDirPrefix = "ktmp-"        // Same directory prefix as internal/testtemp.
	taskFileEvidence  = "kander-task-file-evidence "
)

type taskFileChildEvidence struct {
	PrivateDir string
	TempDir    string
	TaskFile   string
	Exists     bool
}

func TestStartTaskFileIsRemovedWithPrivateTempDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("testtemp does not redirect on Windows, and the tmux fake is POSIX")
	}
	if os.Getenv(taskFileChildEnv) != "" {
		runTaskFileChild(t)
		return
	}

	base, err := filepath.EvalSymlinks("/tmp")
	if err != nil {
		t.Fatal(err)
	}
	inherited := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestStartTaskFileIsRemovedWithPrivateTempDir$", "-test.count=1", "-test.timeout=5m")
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case "TMPDIR", testTempMarkerEnv, taskFileChildEnv:
			continue
		}
		cmd.Env = append(cmd.Env, entry)
	}
	cmd.Env = append(cmd.Env, "TMPDIR="+inherited, taskFileChildEnv+"="+inherited)
	out, runErr := cmd.CombinedOutput()

	var directory taskFileChildEvidence
	var files []taskFileChildEvidence
	// Register before parsing so even a failed child can leave enough evidence
	// to remove only the paths that belong to this invocation.
	t.Cleanup(func() {
		private := directory.PrivateDir
		if private != "" && filepath.Dir(private) == base && strings.HasPrefix(filepath.Base(private), testTempDirPrefix) && private != os.Getenv(testTempMarkerEnv) {
			if info, err := os.Lstat(private); err == nil && info.IsDir() {
				if err := os.RemoveAll(private); err != nil {
					t.Errorf("remove child private directory %q: %v", private, err)
				}
			}
		}
		for _, file := range files {
			if info, err := os.Lstat(file.TaskFile); err == nil && info.Mode().IsRegular() {
				if err := os.Remove(file.TaskFile); err != nil {
					t.Errorf("remove child task file %q: %v", file.TaskFile, err)
				}
			}
		}
	})
	for line := range strings.SplitSeq(string(out), "\n") {
		data, ok := strings.CutPrefix(line, taskFileEvidence)
		if !ok {
			continue
		}
		var evidence taskFileChildEvidence
		if err := json.Unmarshal([]byte(data), &evidence); err != nil {
			t.Errorf("decode child evidence %q: %v", line, err)
			continue
		}
		if evidence.TaskFile != "" {
			files = append(files, evidence)
		} else {
			directory = evidence
		}
	}
	if runErr != nil {
		t.Fatalf("child test failed: %v\n%s", runErr, out)
	}

	private := directory.PrivateDir
	t.Logf("child private directory: %q; child os.TempDir(): %q", private, directory.TempDir)
	if private == "" {
		t.Error("child private directory is empty")
	}
	if private != directory.TempDir {
		t.Errorf("child private directory %q differs from child os.TempDir() %q", private, directory.TempDir)
	}
	if filepath.Dir(private) != base {
		t.Errorf("child private directory %q is not a direct child of %q", private, base)
	}
	if !strings.HasPrefix(filepath.Base(private), testTempDirPrefix) {
		t.Errorf("child private directory %q does not have prefix %q", private, testTempDirPrefix)
	}
	if private == os.Getenv(testTempMarkerEnv) {
		t.Errorf("child private directory %q reuses the parent's private directory", private)
	}
	if len(files) == 0 {
		t.Errorf("child reported no task files\n%s", out)
	}
	for _, file := range files {
		t.Logf("child task file: %q; exists after Start: %t", file.TaskFile, file.Exists)
		if !file.Exists {
			t.Errorf("task file %q did not exist after Start", file.TaskFile)
		}
		rel, err := filepath.Rel(private, file.TaskFile)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			t.Errorf("task file %q is outside child private directory %q (relative path %q, error %v)", file.TaskFile, private, rel, err)
		}
		if _, err := os.Lstat(file.TaskFile); !os.IsNotExist(err) {
			t.Errorf("task file %q still exists after child exit or cannot be inspected: %v", file.TaskFile, err)
		}
	}
	if private != "" {
		if _, err := os.Lstat(private); !os.IsNotExist(err) {
			t.Errorf("child private directory %q still exists after child exit or cannot be inspected: %v", private, err)
		}
	}
	entries, err := os.ReadDir(inherited)
	if err != nil {
		t.Errorf("read inherited TMPDIR %q: %v", inherited, err)
	} else if len(entries) != 0 {
		t.Errorf("inherited TMPDIR %q is not empty: %v", inherited, entries)
	}
}

func runTaskFileChild(t *testing.T) {
	t.Helper()
	reportTaskFileEvidence(t, taskFileChildEvidence{
		PrivateDir: os.Getenv(testTempMarkerEnv),
		TempDir:    os.TempDir(),
	})
	previous := createTaskFile
	t.Cleanup(func() { createTaskFile = previous })
	var paths []string
	createTaskFile = func(body, prefix string, trailer process.TaskFileTrailer) (string, error) {
		path, err := process.CreateTaskFile(body, prefix, trailer)
		if err == nil {
			paths = append(paths, path)
		}
		return path, err
	}
	root, _, _ := setupBoard(t)
	id, _ := makeTodo(t, root, "testtemp-task-file")
	_, _, err := capture(t, func() error {
		_, err := localStart(root, "claude", "tmux", id)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		_, err := os.Lstat(path)
		reportTaskFileEvidence(t, taskFileChildEvidence{TaskFile: path, Exists: err == nil})
	}
}

func reportTaskFileEvidence(t *testing.T, evidence taskFileChildEvidence) {
	t.Helper()
	data, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Println(taskFileEvidence + string(data)); err != nil {
		t.Fatal(err)
	}
}
