package notify_test

import (
	"testing"

	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/notify"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestNotifyRejectsRetiredInputs(t *testing.T) {
	code, _, _ := commandtest.Capture(func() int { return commandtest.Run(notify.NewCommand(), "--schema", "--json") })
	testassert.Eq(t, code, 2)
	code, _, _ = commandtest.Capture(func() int {
		return commandtest.Run(notify.NewCommand(), "--schema", "--message", "hi")
	})
	testassert.Eq(t, code, 2)

	code, _, _ = commandtest.Capture(func() int {
		return commandtest.Run(notify.NewCommand(), "--message-file", "-", "--evidence-file", "-", "20261217-sample-task")
	})
	testassert.Eq(t, code, 2)
}
