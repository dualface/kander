package hookcmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestHookTestSchemaCompleteAndStdinEventFile(t *testing.T) {
	doc, err := HookTestSchemaDocument()
	testassert.NoErr(t, err)
	testassert.Eq(t, doc.RootType, "object")
	testassert.True(t, len(doc.Fields) > 0, "empty hook test schema")

	code, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewCommand(), "test", "--schema", "--json")
	})
	testassert.Eq(t, code, 0, "stderr=%q", stderr)
	testassert.Eq(t, stderr, "")
	var got command.SchemaDocument
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &got))
	testassert.Eq(t, got.SchemaVersion, command.SchemaVersion)
	testassert.Eq(t, got.Command, "hook test")
	testassert.Eq(t, len(got.Fields), len(doc.Fields))

	code, _, _ = commandtest.Capture(func() int {
		return commandtest.Run(NewCommand(), "test", "--schema", "myhook")
	})
	testassert.Eq(t, code, 2)

	dataDir := t.TempDir()
	hooksDir := filepath.Join(dataDir, "hooks")
	testassert.NoErr(t, os.MkdirAll(hooksDir, 0o700))

	hookDef := `{
  "schema_version": 1,
  "name": "notify-hook",
  "enabled": true,
  "mode": "webhook",
  "match": { "events": ["task.moved"] },
  "webhook": { "url": "http://127.0.0.1:19999/hook" }
}`
	testassert.NoErr(t, os.WriteFile(filepath.Join(hooksDir, "notify-hook.json"), []byte(hookDef), 0o600))

	restore := command.SetStdin(strings.NewReader(`{"type":"task.moved","project_name":"demo","task_id":"20261217-sample-task","state":"review"}`))
	defer restore()

	code, stdout, stderr = commandtest.Capture(func() int {
		return commandtest.Run(NewCommand(), "test", "notify-hook", "--scope", "server", "--data", dataDir, "--event-file", "-", "--json")
	})
	testassert.Eq(t, code, 0, "stderr=%q", stderr)
	testassert.Eq(t, stderr, "")
	var res testResult
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &res))
	testassert.True(t, res.Matched, "expected hook match from stdin event")
	testassert.Eq(t, res.Event.TaskID, "20261217-sample-task")
	testassert.Eq(t, res.Event.State, "review")
}
