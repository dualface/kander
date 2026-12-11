package commands

import (
	"reflect"
	"testing"

	"github.com/dualface/kander/v2/internal/liveness"
	"github.com/dualface/kander/v2/internal/remote"
)

// Every program built from this command tree, the worker included, observes the
// executors of a card before it reclaims the card's worktrees.
func TestExecutorProbeIsRegistered(t *testing.T) {
	probe := remote.RegisteredExecutorProbe()
	if probe == nil || reflect.ValueOf(probe).Pointer() != reflect.ValueOf(liveness.ObserveExecutors).Pointer() {
		t.Fatal("the executor probe is not the one of liveness")
	}
}
