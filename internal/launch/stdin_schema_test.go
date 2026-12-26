package launch

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestResumeRejectsDuplicateStdin(t *testing.T) {
	code, _, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewResumeCommand(), "--message-file", "-", "--evidence-file", "-", "20261217-sample-task")
	})
	testassert.Eq(t, code, 2, "stderr=%q", stderr)
}

func TestReadTaskMessageReadsStdin(t *testing.T) {
	restore := command.SetStdin(strings.NewReader("  hello from stdin  \n"))
	defer restore()

	var got string
	var readErr error
	c := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error {
		got, readErr = readTaskMessage("", false, "-", "orchestrate")
		return nil
	}}
	code, _, _ := commandtest.Capture(func() int { return commandtest.Run(c) })
	testassert.Eq(t, code, 0)
	testassert.NoErr(t, readErr)
	testassert.Eq(t, got, "hello from stdin")
}
