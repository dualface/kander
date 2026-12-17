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

func TestHookTestStdinAcceptsSingleEventHistoryPageAndRejectsInvalidPages(t *testing.T) {
	dataDir := t.TempDir()
	hooksDir := filepath.Join(dataDir, "hooks")
	testassert.NoErr(t, os.MkdirAll(hooksDir, 0o700))

	hookDef := `{
  "schema_version": 1,
  "name": "review-hook",
  "enabled": true,
  "mode": "webhook",
  "match": {
    "events": ["task.moved"],
    "projects": ["demo"],
    "states": ["review"]
  },
  "webhook": { "url": "http://127.0.0.1:19999/hook" }
}`
	testassert.NoErr(t, os.WriteFile(filepath.Join(hooksDir, "review-hook.json"), []byte(hookDef), 0o600))

	singlePage := `{
  "epoch": "ep-1",
  "pruned_through_seq": 0,
  "head_seq": 7,
  "has_more": true,
  "next_before_seq": 7,
  "events": [
    {
      "event_id": "ep-1:7",
      "seq": 7,
      "kind": "task_moved",
      "type": "task.moved",
      "project_id": "p-demo",
      "project_name": "demo",
      "task_id": "20261217-sample-task",
      "state": "review",
      "prev_state": "working",
      "actor": "agy-1",
      "at": "2026-12-17T12:00:00Z"
    }
  ],
  "notices": [{"code": "info", "message": "ok"}]
}`
	restore := command.SetStdin(strings.NewReader(singlePage))
	defer restore()

	code, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewCommand(), "test", "review-hook", "--scope", "server", "--data", dataDir, "--event-file", "-", "--json")
	})
	testassert.Eq(t, code, 0, "stderr=%q", stderr)
	testassert.Eq(t, stderr, "")
	var res testResult
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &res))
	testassert.True(t, res.Matched, "expected hook match from single-event history page: %+v", res)
	testassert.Eq(t, res.Event.EventID, "ep-1:7")
	testassert.Eq(t, res.Event.Seq, uint64(7))
	testassert.Eq(t, res.Event.Type, "task.moved")
	testassert.Eq(t, res.Event.ProjectName, "demo")
	testassert.Eq(t, res.Event.TaskID, "20261217-sample-task")
	testassert.Eq(t, res.Event.State, "review")
	testassert.Eq(t, res.Event.PrevState, "working")
	testassert.Eq(t, res.Event.Actor, "agy-1")

	nonMatchPage := `{"epoch":"ep-1","pruned_through_seq":0,"head_seq":8,"events":[{"event_id":"ep-1:8","seq":8,"type":"task.moved","project_name":"demo","task_id":"20261217-sample-task","state":"done"}]}`
	restore2 := command.SetStdin(strings.NewReader(nonMatchPage))
	defer restore2()
	code, stdout, stderr = commandtest.Capture(func() int {
		return commandtest.Run(NewCommand(), "test", "review-hook", "--scope", "server", "--data", dataDir, "--event-file", "-", "--json")
	})
	testassert.Eq(t, code, 0, "stderr=%q", stderr)
	var nonMatch testResult
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &nonMatch))
	testassert.False(t, nonMatch.Matched, "state=done should not match states=[review]")
	testassert.Eq(t, nonMatch.Event.State, "done")

	for _, tc := range []struct {
		name    string
		payload string
		wantErr string
	}{
		{"empty_page", `{"epoch":"ep-1","head_seq":0,"events":[]}`, "contains no events"},
		{"null_events", `{"epoch":"ep-1","head_seq":0,"events":null}`, "contains no events"},
		{"multi_event_page", `{"epoch":"ep-1","head_seq":2,"events":[{"type":"task.moved"},{"type":"task.created"}]}`, "contains 2 events"},
		{"invalid_events_type", `{"epoch":"ep-1","events":"not-an-array"}`, "parse event file"},
		{"null_document", `null`, "must be an object"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := command.SetStdin(strings.NewReader(tc.payload))
			defer r()
			code, stdout, stderr := commandtest.Capture(func() int {
				return commandtest.Run(NewCommand(), "test", "review-hook", "--scope", "server", "--data", dataDir, "--event-file", "-", "--json")
			})
			testassert.Eq(t, code, 1, "stdout=%q stderr=%q", stdout, stderr)
			testassert.Eq(t, stdout, "")
			var envelope struct {
				Error command.Notice `json:"error"`
			}
			testassert.NoErr(t, json.Unmarshal([]byte(stderr), &envelope), "stderr=%q", stderr)
			testassert.Contains(t, envelope.Error.Message, tc.wantErr)
		})
	}
}
