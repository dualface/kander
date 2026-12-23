package server

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

var v1SevenStates = []string{
	"backlog",
	"todo",
	"working",
	"review",
	"done",
	"archived",
	"trash",
}

func v1CardSpec(state string) string {
	owner := ""
	startedAt := ""
	finishedAt := ""
	taskBranch := ""
	result := ""
	summary := ""
	discussion := ""

	switch state {
	case "backlog":
	case "todo":
		discussion = "SELF_REVIEW: PASS\n"
	case "working":
		owner = " claude"
		startedAt = " 2026-12-23 10:00"
		taskBranch = " feat-working"
		discussion = "SELF_REVIEW: PASS\n"
	case "review":
		owner = " claude"
		startedAt = " 2026-12-23 10:00"
		taskBranch = " feat-review"
		discussion = "SELF_REVIEW: PASS\n"
	case "done":
		owner = " claude"
		startedAt = " 2026-12-23 10:00"
		finishedAt = " 2026-12-23 11:00"
		taskBranch = " feat-done"
		result = " completed"
		discussion = "SELF_REVIEW: PASS\n"
		summary = "Completed in v1.\n"
	case "archived":
		finishedAt = " 2026-12-23 11:00"
		result = " archived"
		summary = "Archived in v1.\n"
	case "trash":
		finishedAt = " 2026-12-23 11:00"
		result = " trashed"
		summary = "Trashed in v1.\n"
	}

	return fmt.Sprintf(`# Card in %s

- TYPE: Feature
- SIZE: small
- DIFFICULTY: standard
- RISK: low
- SCALE: S
- LANGUAGE: en
- CREATED_AT: 2026-12-23 09:00
- OWNER:%s
- STARTED_AT:%s
- FINISHED_AT:%s
- TASK_BRANCH:%s
- RESULT:%s

## GOAL

Goal for %s card.

## USER_DECISIONS

None.

## EXPECTED_OUTCOME

Outcome for %s card.

## ACCEPTANCE_CRITERIA

- [ ] Criterion for %s card.

## THREAT_MODEL

N/A

## OUT_OF_SCOPE

None.

## DISCUSSION

%s
## IMPLEMENTATION

Plan for %s card.

## SUMMARY

%s`, state, owner, startedAt, finishedAt, taskBranch, result, state, state, state, discussion, state, summary)
}

func v1SevenStateBoard(t *testing.T) (string, map[string]string, map[string]string) {
	t.Helper()
	root := filepath.Join(FastTempDir(t), "kanban")
	wantState := make(map[string]string, len(v1SevenStates))
	wantSpec := make(map[string]string, len(v1SevenStates))
	for _, state := range v1SevenStates {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(root, state), 0o755))
		id := fmt.Sprintf("20261223-v1-%s-task", state)
		spec := v1CardSpec(state)
		cardDir := filepath.Join(root, state, id)
		testassert.NoErr(t, os.MkdirAll(cardDir, 0o755))
		testassert.NoErr(t, os.WriteFile(filepath.Join(cardDir, "spec.md"), []byte(spec), 0o600))
		wantState[id] = state
		wantSpec[id] = spec
	}
	lockDir := filepath.Join(root, ".kander", "locks")
	testassert.NoErr(t, os.MkdirAll(lockDir, 0o700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(lockDir, "board.lock"), nil, 0o600))
	return root, wantState, wantSpec
}

func assertImportedV1SevenCards(t *testing.T, url, projectID string, wantState, wantSpec map[string]string) {
	t.Helper()
	c, err := client.New(url, "host-v1-test")
	testassert.NoErr(t, err)
	p := c.Project(projectID)
	list, err := p.List(t.Context(), "")
	testassert.NoErr(t, err)
	testassert.Eq(t, len(list.Tasks), len(wantState), "imported task count")

	for _, task := range list.Tasks {
		expectedState, ok := wantState[task.TaskID]
		testassert.True(t, ok, "unexpected task %s", task.TaskID)
		testassert.Eq(t, task.State, expectedState, "task %s state", task.TaskID)
		shown, err := p.Show(t.Context(), task.TaskID)
		testassert.NoErr(t, err)
		testassert.Eq(t, shown.Text, wantSpec[task.TaskID], "task %s spec", task.TaskID)
	}
}

func TestImportLocalV1BoardWithoutHandedOff(t *testing.T) {
	t.Parallel()
	source, wantState, wantSpec := v1SevenStateBoard(t)
	before, err := scanImportTree(t.Context(), source, nil, false)
	testassert.NoErr(t, err)
	testassert.False(t, slices.Contains(before.dirs, "handed_off"), "fixture must not contain handed_off")

	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()

	result, err := s.Import("demo", "", source)
	testassert.NoErr(t, err)
	testassert.Eq(t, result.Tasks, len(v1SevenStates), "imported task count")
	testassert.False(t, result.Existing, "first import must not be existing")

	assertImportedV1SevenCards(t, h.URL, result.Project.ID, wantState, wantSpec)

	after, err := scanImportTree(t.Context(), source, nil, false)
	testassert.NoErr(t, err)
	testassert.Eq(t, after.digest, before.digest, "source board file digest changed")
	testassert.True(t, slices.Equal(after.dirs, before.dirs), "source board directories changed: before=%v after=%v", before.dirs, after.dirs)
	testassert.True(t, slices.Equal(after.files, before.files), "source board files changed: before=%v after=%v", before.files, after.files)

	again, err := s.Import("demo", "", source)
	testassert.NoErr(t, err)
	testassert.True(t, again.Existing, "repeated import must return existing=true")
	testassert.Eq(t, again.Snapshot, result.Snapshot, "repeated import snapshot")
}

func TestImportUploadV1BoardWithoutHandedOff(t *testing.T) {
	t.Parallel()
	source, wantState, wantSpec := v1SevenStateBoard(t)
	before, err := scanImportTree(t.Context(), source, nil, false)
	testassert.NoErr(t, err)
	testassert.False(t, slices.Contains(before.dirs, "handed_off"), "fixture must not contain handed_off")

	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()

	req := api.ImportRequest{Project: "demo", From: source}
	got, err := uploadTestBoard(t, h.URL, req)
	testassert.NoErr(t, err)
	testassert.Eq(t, got.Tasks, len(v1SevenStates), "uploaded task count")
	testassert.False(t, got.Existing, "first upload must not be existing")

	local, localHTTP := openTest(t, FastTempDir(t), nil)
	defer localHTTP.Close()
	defer local.Close()
	expected, err := local.Import("demo", "", source)
	testassert.NoErr(t, err)
	sameImportOutcome(t, expected, got)

	assertImportedV1SevenCards(t, h.URL, got.Project.ID, wantState, wantSpec)

	after, err := scanImportTree(t.Context(), source, nil, false)
	testassert.NoErr(t, err)
	testassert.Eq(t, after.digest, before.digest, "source board file digest changed")
	testassert.True(t, slices.Equal(after.dirs, before.dirs), "source board directories changed: before=%v after=%v", before.dirs, after.dirs)
	testassert.True(t, slices.Equal(after.files, before.files), "source board files changed: before=%v after=%v", before.files, after.files)

	again, err := uploadTestBoard(t, h.URL, req)
	testassert.NoErr(t, err)
	testassert.True(t, again.Existing, "repeated upload must return existing=true")
	got.Existing = true
	sameImportOutcome(t, got, again)
	assertUploadClean(t, s.data, "demo")
}

func TestImportRejectsMissingV1RequiredStateDirectory(t *testing.T) {
	t.Parallel()
	for _, missing := range v1SevenStates {
		t.Run(missing, func(t *testing.T) {
			t.Parallel()
			source := filepath.Join(FastTempDir(t), "kanban")
			for _, state := range v1SevenStates {
				if state == missing {
					continue
				}
				testassert.NoErr(t, os.MkdirAll(filepath.Join(source, state), 0o755))
			}

			s, h := openTest(t, FastTempDir(t), nil)
			defer h.Close()
			defer s.Close()

			_, localErr := s.Import("demo", "", source)
			expectServerCode(t, localErr, api.CodeBoardRejected)
			testassert.Contains(t, localErr.Error(), missing)

			_, uploadErr := uploadTestBoard(t, h.URL, api.ImportRequest{Project: "demo", From: source})
			expectServerCode(t, uploadErr, api.CodeBoardRejected)
			testassert.Contains(t, uploadErr.Error(), missing)
		})
	}
}
