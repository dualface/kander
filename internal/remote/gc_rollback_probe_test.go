package remote_test

import (
	"testing"

	"github.com/dualface/kander/v2/internal/liveness"
	"github.com/dualface/kander/v2/internal/remote"
)

func TestGCRolledBackBeforePane(t *testing.T) {
	remote.ExerciseRollbackBeforePane(t, liveness.ObserveExecutors)
	remote.ExerciseDeferredRollback(t, liveness.ObserveExecutors)
}
