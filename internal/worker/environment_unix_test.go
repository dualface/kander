//go:build !windows

package worker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/process"
)

// fakeShell writes a login shell that runs body and then, unless body exits, the resolution
// script it was given, the way `sh -c` would.
func fakeShell(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "shell")
	script := "#!/bin/sh\n" + body + "\nshift 3\nexec /bin/sh -c \"$1\"\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// shellService is a worker environment for a fake shell: the PATH of the test, a home, and the
// directory the shell writes its observations to.
func shellService(t *testing.T) (service []string, home, facts string) {
	home, facts = t.TempDir(), t.TempDir()
	return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "FACTS=" + facts}, home, facts
}

func readFact(t *testing.T, facts, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(facts, name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

// requireGroupGone waits until no process of the group the shell led is left.
func requireGroupGone(t *testing.T, facts string) {
	t.Helper()
	pgid, err := strconv.Atoi(readFact(t, facts, "pid"))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH) {
		if time.Now().After(deadline) {
			t.Fatalf("process group %d is still there", pgid)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestLoginShellResolvesAndIsolatesTheShell(t *testing.T) {
	shell := fakeShell(t, `echo $$ > "$FACTS/pid"
if [ -t 0 ]; then echo tty > "$FACTS/stdin"; elif read -r line; then echo data > "$FACTS/stdin"; else echo eof > "$FACTS/stdin"; fi
if (exec 3</dev/tty) 2>/dev/null; then echo yes > "$FACTS/ctty"; else echo no > "$FACTS/ctty"; fi
[ "$(uname)" = Linux ] && readlink /proc/$$/fd/0 > "$FACTS/stdin_path"
echo "$KANDER_RESOLVING_ENVIRONMENT" > "$FACTS/resolving"
echo "$TERM" > "$FACTS/term"
pwd -P > "$FACTS/cwd"
export ANDROID_HOME=/x DSH_HOME=/dsh KANDER_WORKER_UNIQUE_VALUE=kander-unique-4b1d
export PATH="/login/bin:$PATH"`)
	service, home, facts := shellService(t)
	r, err := loginShellResolver{shell: shell}.resolve(t.Context(), service)
	if err != nil {
		t.Fatal(err)
	}
	if r.Source != envSourceLoginShell || r.Shell != shell {
		t.Fatalf("resolution %+v", r)
	}
	requireValue(t, r.Env, "ANDROID_HOME", "/x")
	requireValue(t, r.Env, "DSH_HOME", "/dsh")
	if path, _ := lookupEnv(r.Env, "PATH", false); !strings.HasPrefix(path, "/login/bin:") {
		t.Fatalf("PATH %q", path)
	}
	if got := readFact(t, facts, "stdin"); got != "eof" {
		t.Fatalf("stdin %s", got)
	}
	if runtime.GOOS == "linux" {
		if got := readFact(t, facts, "stdin_path"); got != os.DevNull {
			t.Fatalf("stdin is %s", got)
		}
	}
	if got := readFact(t, facts, "ctty"); got != "no" {
		t.Fatalf("the shell has a controlling terminal: %s", got)
	}
	if got := readFact(t, facts, "resolving"); got != "1" {
		t.Fatalf("%s=%q", EnvResolving, got)
	}
	if got := readFact(t, facts, "term"); got != "dumb" {
		t.Fatalf("TERM=%q", got)
	}
	wantHome, _ := filepath.EvalSymlinks(home)
	if got := readFact(t, facts, "cwd"); got != wantHome {
		t.Fatalf("cwd %s, want %s", got, wantHome)
	}
}

// The resolved PATH finds a program the worker's own PATH does not, and a terminal runner gives
// commands the resolved variables.
func TestResolvedEnvironmentReachesLookupAndRunners(t *testing.T) {
	dir := t.TempDir()
	program := filepath.Join(dir, "kander-resolved-probe")
	if err := os.WriteFile(program, []byte("#!/bin/sh\necho \"ANDROID_HOME=$ANDROID_HOME\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	shell := fakeShell(t, `export ANDROID_HOME=/x PATH="`+dir+`:$PATH"`)
	service, _, _ := shellService(t)
	r, err := loginShellResolver{shell: shell}.resolve(t.Context(), service)
	if err != nil {
		t.Fatal(err)
	}
	process.SetBaseEnvironment(baseFromResolution(nativeEnvPlatform, r.Env, []string{"PATH=/usr/bin:/bin"}, "", true))
	t.Cleanup(func() { process.SetBaseEnvironment(nil) })
	found, err := process.LookPath("kander-resolved-probe")
	if err != nil || found != program {
		t.Fatalf("LookPath = %q, %v", found, err)
	}
	if !slices.Contains(process.Environ(), "ANDROID_HOME=/x") {
		t.Fatal("ANDROID_HOME is not in the base environment")
	}
}

func TestLoginShellResolutionOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		ok         bool
	}{
		{"startup output before the mark", `printf 'starship says hi'`, true},
		{"non-zero exit after a complete output", `/bin/sh -c "$4"; exit 3`, true},
		{"no second mark", `printf '\0%s\0PATH=/x\0' "$KANDER_ENV_MARK"; exit 0`, false},
		{"no PATH", `printf '\0%s\0A=1\0\0%s\0' "$KANDER_ENV_MARK" "$KANDER_ENV_MARK"; exit 0`, false},
		{"more than 1 MiB", `printf '\0%s\0' "$KANDER_ENV_MARK"; head -c 2000000 /dev/zero | tr '\0' a; exit 0`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, _, _ := shellService(t)
			_, err := loginShellResolver{shell: fakeShell(t, tc.body)}.resolve(t.Context(), service)
			if (err == nil) != tc.ok {
				t.Fatalf("err %v", err)
			}
		})
	}
}

// What a startup file prints on stderr can hold a value of the environment; it never reaches
// the error that worker.json and the log record.
func TestLoginShellErrorKeepsNoStderr(t *testing.T) {
	service, _, _ := shellService(t)
	_, err := loginShellResolver{shell: fakeShell(t, `echo "+ export GITHUB_TOKEN=secret-7d1f" >&2; exit 1`)}.resolve(t.Context(), service)
	if err == nil || strings.Contains(err.Error(), "secret-7d1f") {
		t.Fatalf("err %v", err)
	}
}

func TestLoginShellTimeoutKillsTheGroup(t *testing.T) {
	if resolveTimeout != 10*time.Second {
		t.Fatalf("the resolution budget is %s", resolveTimeout)
	}
	shell := fakeShell(t, `echo $$ > "$FACTS/pid"; sleep 60 & sleep 60`)
	service, _, facts := shellService(t)
	// The budget of the worker is resolveTimeout; a shorter deadline exercises the same path.
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	begun := time.Now()
	_, err := loginShellResolver{shell: shell}.resolve(ctx, service)
	if err == nil || !strings.Contains(err.Error(), "did not finish") {
		t.Fatalf("err %v", err)
	}
	if elapsed := time.Since(begun); elapsed > 5*time.Second {
		t.Fatalf("the resolution took %s", elapsed)
	}
	requireGroupGone(t, facts)
}

// A stop request or a signal cancels the resolution and the group goes with it.
func TestLoginShellCancellationKillsTheGroup(t *testing.T) {
	shell := fakeShell(t, `echo $$ > "$FACTS/pid"; sleep 60 & sleep 60`)
	service, _, facts := shellService(t)
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(300*time.Millisecond, cancel)
	if _, err := (loginShellResolver{shell: shell}).resolve(ctx, service); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	requireGroupGone(t, facts)
}

// A daemon a startup file starts in a session of its own keeps the output open; the resolution
// still ends once the second mark was read.
func TestLoginShellDescendantHoldingTheOutput(t *testing.T) {
	setsid, err := process.LookPath("setsid")
	if err != nil {
		t.Skip("setsid is not available")
	}
	shell := fakeShell(t, setsid+` sh -c 'echo $$ > "$FACTS/daemon"; exec sleep 60' & sleep 0.2; /bin/sh -c "$4"; exit 0`)
	service, _, facts := shellService(t)
	t.Cleanup(func() {
		if data, err := os.ReadFile(filepath.Join(facts, "daemon")); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	begun := time.Now()
	r, err := loginShellResolver{shell: shell}.resolve(t.Context(), service)
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(begun); elapsed > 4*time.Second {
		t.Fatalf("the resolution took %s", elapsed)
	}
	if _, ok := lookupEnv(r.Env, "PATH", false); !ok {
		t.Fatal("no PATH")
	}
	if readFact(t, facts, "daemon") == "" {
		t.Fatal("the daemon did not start before the environment was printed")
	}
}
