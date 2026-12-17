package notify_test

import (
	"encoding/json"
	"testing"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/notify"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestNotifySchemaAndDuplicateStdinRejection(t *testing.T) {
	code, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(notify.NewCommand(), "--schema", "--json")
	})
	testassert.Eq(t, code, 0, "stderr=%q", stderr)
	testassert.Eq(t, stderr, "")
	var doc command.SchemaDocument
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &doc))
	testassert.Eq(t, doc.SchemaVersion, command.SchemaVersion)
	testassert.Eq(t, doc.Command, "notify")
	testassert.Eq(t, doc.RootType, "object")
	testassert.True(t, len(doc.Fields) > 0, "empty notify schema")

	code, _, _ = commandtest.Capture(func() int {
		return commandtest.Run(notify.NewCommand(), "--schema", "--message", "hi")
	})
	testassert.Eq(t, code, 2)

	code, _, _ = commandtest.Capture(func() int {
		return commandtest.Run(notify.NewCommand(), "--message-file", "-", "--evidence-file", "-", "20261217-sample-task")
	})
	testassert.Eq(t, code, 2)
}
