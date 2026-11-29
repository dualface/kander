package takeover

import (
	"context"
	"os"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/process"
)

// The terminal programs are found through the base environment of the worker.
func TestTerminalProgramsAreFoundThroughTheBaseEnvironment(t *testing.T) {
	if reflect.ValueOf(lookPath).Pointer() != reflect.ValueOf(process.LookPath).Pointer() {
		t.Fatal("lookPath is not process.LookPath")
	}
}

// The pane probes of the exit wait run with the base environment.
func TestWaitRunnerUsesTheBaseEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the command is a POSIX shell")
	}
	process.SetBaseEnvironment(append(os.Environ(), "ANDROID_HOME=/x"))
	t.Cleanup(func() { process.SetBaseEnvironment(nil) })
	r, err := waitRunner(5*time.Second)(context.Background(), "/bin/sh", []string{"-c", `printf %s "$ANDROID_HOME"`})
	if err != nil || r.Stdout != "/x" {
		t.Fatalf("%q, %v", r.Stdout, err)
	}
}
