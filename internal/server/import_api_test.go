package server

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestRunImportOfflineSuccessAndRepeat(t *testing.T) {
	data := FastTempDir(t)
	source := filepath.Join(FastTempDir(t), "kanban")
	for _, state := range []string{"backlog", "todo", "working", "review", "done", "archived", "trash"} {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(source, state), 0o755), "mkdir %s", state)
	}
	taskDir := filepath.Join(source, "todo", "20261223-sample-v1-task")
	testassert.NoErr(t, os.MkdirAll(taskDir, 0o755), "mkdir task")
	spec := `# Sample v1 task

- TYPE: Feature
- SIZE: small
- LANGUAGE: en
- CREATED_AT: 2026-12-23 10:00
- OWNER:
- SESSION:
- WINDOW:
- STARTED_AT:
- FINISHED_AT:
- TASK_BRANCH:
- RESULT:

## GOAL

Test programmatic v1 import.

## EXPECTED_OUTCOME

Imported cleanly.

## ACCEPTANCE_CRITERIA

- [ ] Imported

## OUT_OF_SCOPE

None.

## DISCUSSION

- SELF_REVIEW: ok

## IMPLEMENTATION

## SUMMARY
`
	testassert.NoErr(t, os.WriteFile(filepath.Join(taskDir, "spec.md"), []byte(spec), 0o600), "write spec")

	var progress bytes.Buffer
	outcome, err := RunImport(t.Context(), ImportOptions{
		Target:  "http://127.0.0.1:7878",
		DataDir: data,
		Project: "demo-v1",
		From:    source,
		Stderr:  &progress,
		TTY:     false,
	})
	testassert.NoErr(t, err, "first RunImport")
	testassert.False(t, outcome.Online, "offline import")
	testassert.False(t, outcome.Uploaded, "not remote upload")
	testassert.False(t, outcome.Cancelled, "not cancelled")
	testassert.Eq(t, outcome.Result.Tasks, 1, "imported task count")
	testassert.False(t, outcome.Result.Existing, "first import not existing")
	testassert.NotEq(t, progress.Len(), 0, "progress written to stderr")

	repeat, err := RunImport(t.Context(), ImportOptions{
		Target:  "http://127.0.0.1:7878",
		DataDir: data,
		Project: "demo-v1",
		From:    source,
	})
	testassert.NoErr(t, err, "repeat RunImport")
	testassert.True(t, repeat.Result.Existing, "repeat matches snapshot receipt")
}
