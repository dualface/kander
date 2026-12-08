package board

import (
	"strings"
	"testing"
)

func TestHistoricalWrapRequiresTargetInOriginalPlan(t *testing.T) {
	root, in := bindTargetFixture(t, "history-plan-target", "", false)
	check := func() error {
		return WithTransaction(root, LockScope{Tasks: []string{in.TaskID}, Groups: []string{reviewControlGroup}, ReadOnly: true}, func(tx *Transaction) error {
			return validateDispatchWrapUp(tx, in, false, true)
		})
	}
	if err := check(); err != nil {
		t.Fatalf("recorded history: %v", err)
	}
	g := &in.Evidence.WrapUp.Git
	in.Base = strings.Repeat("c", 40)
	g.ReviewBase, g.ReviewTarget, g.SourceCommit = "", in.Base, in.Base
	if err := check(); err == nil || !strings.Contains(err.Error(), "historical review target") {
		t.Fatalf("target absent from the original plan: %v", err)
	}
}
