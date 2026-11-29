package liveness

import (
	"reflect"
	"testing"

	"github.com/dualface/kander/v2/internal/process"
)

// The terminal programs are found through the base environment of the worker.
func TestTerminalProgramsAreFoundThroughTheBaseEnvironment(t *testing.T) {
	if reflect.ValueOf(lookPath).Pointer() != reflect.ValueOf(process.LookPath).Pointer() {
		t.Fatal("lookPath is not process.LookPath")
	}
}
