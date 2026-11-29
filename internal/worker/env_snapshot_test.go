package worker

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
)

// writeSnapshot writes the interactive snapshot of home as a terminal entry would.
func writeSnapshot(t *testing.T, home, command string, at time.Time, env ...string) {
	t.Helper()
	data, err := json.Marshal(remote.InteractiveEnv{Schema: 1, RecordedAt: at, Command: command, CwdIsHome: true, Env: env})
	if err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteTextAtomicPrivate(home, remote.InteractiveEnvPath(home), string(data)+"\n", true); err != nil {
		t.Fatal(err)
	}
}

func (r *envRig) record() remote.WorkerRecord {
	var record remote.WorkerRecord
	r.e.describe(&record)
	return record
}

func pathList(dirs ...string) string { return strings.Join(dirs, string(os.PathListSeparator)) }

// A successful resolution never uses the snapshot, also when the snapshot changes later.
func TestResolvedEnvironmentIgnoresTheSnapshot(t *testing.T) {
	login := filepath.Join(t.TempDir(), "login")
	r := newEnvRig(t, resolvedWith(login))
	writeSnapshot(t, r.home, remote.InteractiveEnvDoctor, r.now(), "PATH="+filepath.Join(t.TempDir(), "snap"), "SNAPSHOT_ONLY=a")
	r.start()
	if r.e.source() != envSourceLoginShell || process.Getenv("SNAPSHOT_ONLY") != "" {
		t.Fatalf("source %q, SNAPSHOT_ONLY=%q", r.e.source(), process.Getenv("SNAPSHOT_ONLY"))
	}
	base := process.Environ()
	writeSnapshot(t, r.home, remote.InteractiveEnvTUI, r.now(), "PATH="+filepath.Join(t.TempDir(), "other"), "SNAPSHOT_ONLY=bb")
	r.settle()
	if r.e.source() != envSourceLoginShell || !slices.Equal(process.Environ(), base) || r.writes.Load() != 0 {
		t.Fatalf("a snapshot change after a resolution: source %q, %d writes", r.e.source(), r.writes.Load())
	}
}

// A failed first resolution with a valid snapshot uses it: the snapshot's PATH comes first, the
// scan follows, and worker.json names the snapshot.
func TestFailedFirstResolutionUsesTheSnapshot(t *testing.T) {
	r := newEnvRig(t, failingWith("no shell"))
	snapA, snapB, scan := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b"), filepath.Join(t.TempDir(), "scan")
	writeScanPath(t, r.home, scan)
	at := time.Date(2026, 11, 30, 7, 0, 0, 0, time.UTC)
	writeSnapshot(t, r.home, remote.InteractiveEnvInstall, at, "PATH="+pathList(snapA, snapB), "SNAPSHOT_ONLY=a")
	r.start()
	if r.e.source() != envSourceSnapshot || process.Getenv("SNAPSHOT_ONLY") != "a" {
		t.Fatalf("source %q", r.e.source())
	}
	if path := process.Getenv("PATH"); !strings.HasPrefix(path, pathList(snapA, snapB, scan)) {
		t.Fatalf("PATH %q", path)
	}
	record := r.record()
	if record.EnvSource != envSourceSnapshot || !record.EnvSnapshotRecordedAt.Equal(at) || record.EnvSnapshotCommand != remote.InteractiveEnvInstall || record.EnvPathPrimary != 2 {
		t.Fatalf("record %+v", record)
	}
	if record.EnvPath[2] != scan {
		t.Fatalf("env_path %v", record.EnvPath)
	}
	if n := r.count("WARN", "interactive snapshot"); n != 1 {
		t.Fatalf("%d fallback warnings naming the snapshot", n)
	}
	// A refresh that fails again keeps the snapshot; the snapshot is used only while no
	// resolution succeeded.
	r.e.trigger()
	r.waitCalls(2)
	if r.e.source() != envSourceSnapshot {
		t.Fatalf("source after a failed refresh %q", r.e.source())
	}
}

// The snapshot is completed with the variables the worker kind keeps from its service
// environment: TMUX for a worker no service manager started, SSH_AUTH_SOCK for a managed one.
func TestSnapshotKeepsTheServiceVariables(t *testing.T) {
	for _, tc := range []struct {
		managed bool
		name    string
	}{{false, "TMUX"}, {true, "SSH_AUTH_SOCK"}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.name, "/service/"+tc.name)
			r := newEnvRig(t, failingWith("no shell"))
			r.o.Managed = tc.managed
			writeSnapshot(t, r.home, remote.InteractiveEnvDoctor, r.now(), "PATH="+filepath.Join(t.TempDir(), "snap"))
			r.start()
			if r.e.source() != envSourceSnapshot || process.Getenv(tc.name) != "/service/"+tc.name {
				t.Fatalf("source %q, %s=%q", r.e.source(), tc.name, process.Getenv(tc.name))
			}
		})
	}
}

// Without a usable snapshot a failed first resolution keeps the rules before it: scan_path with
// a scan, inherited without.
func TestFailedFirstResolutionWithoutAUsableSnapshot(t *testing.T) {
	for name, content := range map[string]string{"missing": "", "invalid": `{"schema":2}`, "no PATH": `{"schema":1,"recorded_at":"2026-11-30T07:00:00Z","command":"doctor","env":["A=b"]}`} {
		t.Run(name, func(t *testing.T) {
			r := newEnvRig(t, failingWith("no shell"))
			if content != "" {
				if err := os.WriteFile(remote.InteractiveEnvPath(r.home), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			r.start()
			if r.e.source() != envSourceInherited {
				t.Fatalf("source %q", r.e.source())
			}
		})
	}
	r := newEnvRig(t, failingWith("no shell"))
	writeScanPath(t, r.home, filepath.Join(t.TempDir(), "scan"))
	r.start()
	if r.e.source() != envSourceScanPath {
		t.Fatalf("source with a scan %q", r.e.source())
	}
}

// A refresh that fails after a successful resolution keeps that resolution, never the snapshot.
func TestFailedRefreshDoesNotSwitchToTheSnapshot(t *testing.T) {
	r := newEnvRig(t, resolvedWith(filepath.Join(t.TempDir(), "login")))
	r.start()
	writeSnapshot(t, r.home, remote.InteractiveEnvDoctor, r.now(), "PATH="+filepath.Join(t.TempDir(), "snap"), "SNAPSHOT_ONLY=a")
	r.use(failingWith("rc failed"))
	r.e.trigger()
	r.waitCalls(2)
	if r.e.source() != envSourceLoginShell || process.Getenv("SNAPSHOT_ONLY") != "" {
		t.Fatalf("source %q after a failed refresh", r.e.source())
	}
}

// While the snapshot is the source, a new scan PATH merges after the snapshot's PATH, a new
// snapshot replaces the base environment at the supervisor's next check, and a fallback without
// one switches to a snapshot that appears.
func TestSupervisorFollowsTheSnapshot(t *testing.T) {
	r := newEnvRig(t, failingWith("no shell"))
	r.start()
	if r.e.source() != envSourceInherited {
		t.Fatalf("source %q", r.e.source())
	}
	snap := filepath.Join(t.TempDir(), "snap")
	writeSnapshot(t, r.home, remote.InteractiveEnvDoctor, r.now(), "PATH="+snap, "SNAPSHOT_PROBE=first")
	waitFor(t, "the snapshot source", func() bool { return r.e.source() == envSourceSnapshot })
	if process.Getenv("SNAPSHOT_PROBE") != "first" || r.writes.Load() != 1 {
		t.Fatalf("SNAPSHOT_PROBE=%q, %d writes", process.Getenv("SNAPSHOT_PROBE"), r.writes.Load())
	}
	scan := filepath.Join(t.TempDir(), "scan")
	writeScan(t, r.home, remote.HostScan{Path: scan})
	waitFor(t, "the merged scan", func() bool { return strings.HasPrefix(process.Getenv("PATH"), pathList(snap, scan)) })
	if r.e.source() != envSourceSnapshot {
		t.Fatalf("source after the scan %q", r.e.source())
	}
	next := filepath.Join(t.TempDir(), "next")
	writeSnapshot(t, r.home, remote.InteractiveEnvTUI, r.now().Add(time.Minute), "PATH="+next, "SNAPSHOT_PROBE=second-one")
	waitFor(t, "the new snapshot", func() bool { return process.Getenv("SNAPSHOT_PROBE") == "second-one" })
	if !strings.HasPrefix(process.Getenv("PATH"), pathList(next, scan)) || r.record().EnvSnapshotCommand != remote.InteractiveEnvTUI {
		t.Fatalf("PATH %q", process.Getenv("PATH"))
	}
	if strings.Contains(r.sink.text(), "second-one") {
		t.Fatal("the log holds a snapshot value")
	}
}

// Only the refresh supervisor checks the snapshot file.
func TestOnlyTheSupervisorChecksTheSnapshot(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		calls := strings.Count(string(data), ".checkSnapshot()")
		if want := map[bool]int{true: 1, false: 0}[file == "env_refresh.go"]; calls != want {
			t.Fatalf("%s checks the snapshot %d times", file, calls)
		}
	}
}

// worker.json names the variables of the base environment with keyed digests and lists its
// PATH entries with the count of the source's own; the key is private and never replaced.
func TestRecordDescribesTheBaseEnvironment(t *testing.T) {
	login, scan := filepath.Join(t.TempDir(), "login"), filepath.Join(t.TempDir(), "scan")
	r := newEnvRig(t, resolvedWith(pathList(login, login+"2"), "ZED=1", "ALPHA=secret-4b1e"))
	writeScanPath(t, r.home, scan)
	r.start()
	record := r.record()
	if !slices.IsSorted(record.EnvNames) || !slices.Contains(record.EnvNames, "ALPHA") || !slices.Contains(record.EnvNames, "PATH") {
		t.Fatalf("env_names %v", record.EnvNames)
	}
	key, err := remote.LoadEnvDigestKey(r.home, false)
	if err != nil {
		t.Fatal(err)
	}
	if record.EnvDigestKeyID != remote.EnvDigestKeyID(key) || record.EnvDigest["ALPHA"] != remote.EnvDigest(key, "ALPHA=secret-4b1e") {
		t.Fatalf("digests %v, key id %q", record.EnvDigest, record.EnvDigestKeyID)
	}
	plain := sha256.Sum256([]byte("ALPHA=secret-4b1e"))
	if record.EnvDigest["ALPHA"] == hex.EncodeToString(plain[:8]) {
		t.Fatal("the digest is an unkeyed hash")
	}
	if record.EnvPathPrimary != 2 || len(record.EnvPath) < 3 || record.EnvPath[2] != scan {
		t.Fatalf("env_path %v, primary %d", record.EnvPath, record.EnvPathPrimary)
	}
	data, _ := json.Marshal(record)
	if strings.Contains(string(data), "secret-4b1e") {
		t.Fatal("worker.json holds a value")
	}
	keyPath := filepath.Join(r.home, remote.EnvDigestKeyName)
	if info, err := os.Stat(keyPath); err != nil || (info.Mode().Perm() != 0o600 && os.PathSeparator == '/') {
		t.Fatalf("key file: %v %v", info, err)
	}
	// A second worker of the home reads the key; it never writes another.
	before, _ := os.ReadFile(keyPath)
	newEnvironment(r.o, nativeEnvPlatform)
	if after, _ := os.ReadFile(keyPath); string(after) != string(before) {
		t.Fatal("the key was replaced")
	}
}

// An inherited environment counts its whole PATH as its own.
func TestInheritedRecordCountsTheWholePath(t *testing.T) {
	a, b := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
	t.Setenv("PATH", pathList(a, b))
	r := newEnvRig(t, failingWith("no shell"))
	r.start()
	record := r.record()
	if record.EnvSource != envSourceInherited || record.EnvPathPrimary != len(record.EnvPath) || len(record.EnvPath) != 2 {
		t.Fatalf("record %+v", record)
	}
}
