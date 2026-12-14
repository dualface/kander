package board

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
)

const modelChildEnv = "KANDER_MODEL_CHILD"

// modelSubprocess keeps the search's millions of file reads out of the testlog
// that go test reads into memory for its cache. It returns true in the parent.
func modelSubprocess(t *testing.T, name string) bool {
	t.Helper()
	if os.Getenv(modelChildEnv) == name {
		return false
	}
	// Child reads are invisible to the cache: register the search mode here.
	_ = os.Getenv(modelDepthEnv)
	executable, err := os.Executable()
	testassert.NoErr(t, err)
	args := []string{"-test.run=^" + name + "$", "-test.timeout=0"}
	ctx := t.Context()
	if deadline, ok := t.Deadline(); ok {
		remaining := time.Until(deadline)
		testassert.False(t, remaining <= 0, "model subprocess: parent deadline already expired")
		// Leave time for the child's timeout dump and the parent's failure report.
		// Cap the reserve so long CI searches keep almost their entire budget.
		reserve := min(time.Second, remaining/10)
		args[1] = "-test.timeout=" + (remaining - reserve).String()
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline.Add(-reserve/2))
		defer cancel()
	}
	if testing.Verbose() {
		args = append(args, "-test.v=true")
	}
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Env = append(os.Environ(), modelChildEnv+"="+name)
	// Direct forwarding preserves scenario logs even before the child exits.
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stdout
	testassert.Nil(t, cmd.Run(), "model subprocess failed")
	return true
}

const modelProbeEnv = "KANDER_MODEL_SUBPROCESS_PROBE"

// This fixture exercises the process boundary without repeating the search.
func TestModelSubprocessProbe(t *testing.T) {
	mode := os.Getenv(modelProbeEnv)
	if mode == "" {
		t.Skip("subprocess fixture")
	}
	if os.Getenv(modelChildEnv) != "TestModelSubprocessProbe" {
		if deadline, ok := t.Deadline(); ok {
			t.Setenv("KANDER_MODEL_PROBE_DEADLINE", deadline.Format(time.RFC3339Nano))
		}
	}
	if modelSubprocess(t, "TestModelSubprocessProbe") {
		return
	}
	testassert.Eq(t, flag.Lookup("test.testlogfile").Value.String(), "", "child inherited testlog")
	testassert.Eq(t, modelModeBounds(), modelFullBounds, "child lost full mode")
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		testassert.Eq(t, os.Getenv(key), os.Getenv("KANDER_MODEL_PROBE_TEMP"), "child lost %s", key)
	}
	_, deadline := t.Deadline()
	wantDeadline := mode != "no-deadline"
	testassert.Eq(t, deadline, wantDeadline, "child deadline does not match parent mode")
	if deadline {
		parent, err := time.Parse(time.RFC3339Nano, os.Getenv("KANDER_MODEL_PROBE_DEADLINE"))
		child, _ := t.Deadline()
		testassert.False(t, err != nil || !child.Before(parent), "child deadline %v is not before parent %v: %v", child, parent, err)
	}
	fmt.Println("model child output")
	switch mode {
	case "verdict":
		for _, failure := range modelVerdict([]modelRun{{violations: []string{"model verdict failure"}}}, nil) {
			t.Error(failure)
		}
	case "panic":
		panic("model child panic")
	case "timeout":
		time.Sleep(time.Minute)
	case "stream":
		// The caller releases us only after observing the forwarded output.
		for {
			if _, err := os.Stat(os.Getenv("KANDER_MODEL_PROBE_RELEASE")); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}

func modelProbeCommand(t *testing.T, mode string) *exec.Cmd {
	t.Helper()
	executable, err := os.Executable()
	testassert.NoErr(t, err)
	timeout := "20s"
	if mode == "no-deadline" {
		timeout = "0"
	} else if mode == "timeout" {
		timeout = "5s"
	}
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), executable, "-test.run=^TestModelSubprocessProbe$", "-test.v=true", "-test.timeout="+timeout, "-test.testlogfile="+filepath.Join(dir, "parent.testlog"))
	cmd.Env = append(os.Environ(), modelChildEnv+"=", modelProbeEnv+"="+mode, modelDepthEnv+"=full", "KANDER_MODEL_PROBE_TEMP="+dir, "TMPDIR="+dir, "TMP="+dir, "TEMP="+dir)
	return cmd
}

func TestModelSubprocessContract(t *testing.T) {
	for _, mode := range []string{"pass", "no-deadline", "verdict", "panic", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			cmd := modelProbeCommand(t, mode)
			output, err := cmd.CombinedOutput()
			failure := mode == "verdict" || mode == "panic" || mode == "timeout"
			testassert.Eq(t, (err != nil), failure, "exit: %v\n%s", err, output)
			for _, want := range []string{"model child output", map[string]string{"verdict": "model verdict failure", "panic": "model child panic", "timeout": "test timed out"}[mode]} {
				testassert.False(t, want != "" && !strings.Contains(string(output), want), "missing %q:\n%s", want, output)
			}
			testassert.False(t, failure && !strings.Contains(string(output), "model subprocess failed"), "parent did not report child failure:\n%s", output)
		})
	}
}

func TestModelSubprocessStreamsOutput(t *testing.T) {
	cmd := modelProbeCommand(t, "stream")
	release := filepath.Join(t.TempDir(), "release")
	cmd.Env = append(cmd.Env, "KANDER_MODEL_PROBE_RELEASE="+release)
	pipe, err := cmd.StdoutPipe()
	testassert.NoErr(t, err)
	cmd.Stderr = cmd.Stdout
	testassert.NoErr(t, cmd.Start())
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	})
	scanner := bufio.NewScanner(pipe)
	seen := false
	for scanner.Scan() {
		if scanner.Text() == "model child output" {
			seen = true
			testassert.NoErr(t, os.WriteFile(release, nil, 0o600))
		}
	}
	testassert.NoErr(t, cmd.Wait())
	testassert.NoErr(t, scanner.Err())
	testassert.True(t, seen, "child output was not forwarded before exit")
}
