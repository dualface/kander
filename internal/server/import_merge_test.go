package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/testassert"
)

func newImportFixture(t *testing.T, slug string) (root, id string) {
	t.Helper()
	root = filepath.Join(FastTempDir(t), "kanban")
	v1InitDir(t, root)
	return root, addImportTask(t, root, slug)
}

func addImportTask(t *testing.T, root, slug string) string {
	t.Helper()
	return v1NewTask(t, root, "feature", slug, slug, "en", false)
}

func importProject(t *testing.T, s *Server, source string) (*project, api.ImportResult) {
	t.Helper()
	result, err := s.Import("demo", "", source)
	testassert.NoErr(t, err)

	p, err := s.project(result.Project.ID)
	testassert.NoErr(t, err)

	return p, result
}

func scanImportTestTree(t *testing.T, path string) treeScan {
	t.Helper()
	tree, err := scanTree(path, nil)
	testassert.NoErr(t, err)

	return tree
}

func assertOriginalImportFiles(t *testing.T, before, after treeScan) {
	t.Helper()
	for path, want := range before.sums {
		testassert.CheckEq(t, after.sums[path], want, "original file changed: %s", path)
	}
}

func writeImportFixture(t *testing.T, root, rel, text string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(path), 0700))
	testassert.NoErr(t, os.WriteFile(path, []byte(text), 0600))
}

func TestImportMergeOfflineMatchesOnlineAndPreservesTheTarget(t *testing.T) {
	initial, first := newImportFixture(t, "target")
	source := v1Board(t)
	const lock = ".kander/locks/source-only.lock"
	const cache = ".kander/caches/test/source-only.json"
	writeImportFixture(t, source, lock, "runtime lock")
	writeImportFixture(t, source, cache, "runtime cache")
	writeImportFixture(t, initial, ".kander/caches/test/target.json", "existing cache")
	writeImportFixture(t, initial, "backlog/"+first+"/attachments/original.md", "preserved attachment")
	var want api.ImportResult
	var wantDigest string
	for _, online := range []bool{false, true} {
		dir := FastTempDir(t)
		s, h := openTest(t, dir, nil)
		defer h.Close()
		defer s.Close()
		p, _ := importProject(t, s, initial)
		beforeDigest := projectSnapshotDigest(t, p)
		if online {
			useImportTarget(t, h.URL)
		} else {
			testassert.NoErr(t, s.Close())
		}

		code, stdout, stderr := runImportCommand(t, dir, source, make(chan os.Signal, 1))
		testassert.Eq(t, code, 0, "online=%v exit=%d: %s", online, code, stderr.String())

		var got api.ImportResult
		testassert.NoErr(t, json.Unmarshal([]byte(stdout.String()), &got))

		got.Project = api.Project{}
		if !online {
			var err error
			s, err = Open(Options{DataDir: dir})
			testassert.NoErr(t, err)

			defer s.Close()
			p, err = s.project(mustProject(t, s, "demo"))
			testassert.NoErr(t, err)
		}
		afterDigest := projectSnapshotDigest(t, p)
		testassert.False(t, got.AddedTasks != 2 || got.Tasks != 2 || got.Existing || got.Files != len(scanImportTestTree(t, source).files), "merge: %+v", got)
		testassert.NotEq(t, afterDigest, beforeDigest, "merge did not update project store")

		if _, found := readProjectDoc(t, p, first, "attachments/original.md"); !found {
			t.Fatal("original attachment lost after merge")
		}
		if online {
			testassert.False(t, !reflect.DeepEqual(want, got) || wantDigest != afterDigest, "online differs from offline: %+v vs %+v, %s vs %s", want, got, wantDigest, afterDigest)
		} else {
			want, wantDigest = got, afterDigest
		}
	}
}

func TestImportMergeMatchesCardsAfterDefaultingSize(t *testing.T) {
	t.Parallel()
	for _, missingSize := range []bool{false, true} {
		name := "same bytes"
		if missingSize {
			name = "source without SIZE"
		}
		t.Run(name, func(t *testing.T) {
			source, id := newImportFixture(t, "original")
			if missingSize {
				stripSize(t, source)
			}
			s, h := openTest(t, FastTempDir(t), nil)
			defer h.Close()
			defer s.Close()
			p, first := importProject(t, s, source)
			beforeSpec, _ := readProjectDoc(t, p, id, "spec.md")
			addImportTask(t, source, "added")
			result, err := s.Import("demo", "", source)
			testassert.False(t, err != nil || result.Snapshot == first.Snapshot || !slices.Equal(result.ExistingTasks, []string{id}) || result.AddedTasks != 1 || len(result.DefaultedSize) != 0, "same card was not skipped: %+v %v", result, err)

			afterSpec, _ := readProjectDoc(t, p, id, "spec.md")
			testassert.Eq(t, string(afterSpec), string(beforeSpec), "existing card spec changed during merge")

			again, err := s.Import("demo", "", source)
			result.Existing = true
			testassert.False(t, err != nil || !reflect.DeepEqual(result, again), "receipt changed: got %+v want %+v: %v", again, result, err)
		})
	}
}

func TestImportMergeRejectsOrSkipsWholeConflictingCards(t *testing.T) {
	t.Parallel()
	target, old := newImportFixture(t, "in-both")
	old2 := addImportTask(t, target, "also-in-both")
	source := filepath.Join(FastTempDir(t), "kanban")
	testassert.NoErr(t, os.CopyFS(source, os.DirFS(target)))

	for _, id := range []string{old, old2} {
		editSpec(t, source, "backlog", id, func(text string) string { return text + "\nsource-only edit\n" })
	}
	sharedOwner := addImportTask(t, source, "owns-different-dispatch")
	added := addImportTask(t, source, "safe-to-add")
	otherOld := addImportTask(t, target, "dispatch-already-owned")
	const registry = ".kander/groups/00000000-dispatch-group/"
	const competing = registry + "shared-dispatch.json"
	const skippedOnly = registry + "skipped-only.json"
	const incomingOnly = registry + "incoming-only.json"
	const group = "20261126-shared-record-group"
	const groupPath = ".kander/groups/" + group + "/checkpoint.json"
	writeImportFixture(t, target, competing, `{"task_id":"`+otherOld+`"}`)
	writeImportFixture(t, source, competing, `{"task_id":"`+sharedOwner+`"}`)
	writeImportFixture(t, source, skippedOnly, `{"task_id":"`+old+`"}`)
	writeImportFixture(t, source, incomingOnly, `{"task_id":"`+added+`"}`)
	writeImportFixture(t, source, groupPath, `{"members":{"`+old2+`":{}}}`)
	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	p, _ := importProject(t, s, target)
	beforeDigest := projectSnapshotDigest(t, p)
	req := api.ImportRequest{Project: "demo", From: source}
	_, err := onlineImport(t, s, h.URL, req)
	var failure *api.Error
	testassert.False(t, !errors.As(err, &failure) || failure.Code != api.CodeBoardRejected || failure.Status != http.StatusUnprocessableEntity, "expected board rejection, got %v", err)

	for _, id := range []string{old, old2, sharedOwner, "shared-dispatch"} {
		testassert.CheckContains(t, failure.Message, id, "rejection omits %s: %s", id, failure.Message)
	}
	testassert.Eq(t, projectSnapshotDigest(t, p), beforeDigest, "rejected merge changed destination")

	req.SkipConflicts = true
	result, err := onlineImport(t, s, h.URL, req)
	want := []api.ImportConflict{{Kind: "dispatch", ID: "shared-dispatch"}, {Kind: "task", ID: old2}, {Kind: "task", ID: old}, {Kind: "task", ID: sharedOwner}}
	testassert.False(t, err != nil || result.AddedTasks != 1 || !slices.Equal(want, result.SkippedConflicts), "skip conflicts: %+v %v", result, err)
	testassert.NoErr(t, p.readTx(t.Context(), func(r *board.ReadTx) error {
		if ok, err := r.TaskExists(sharedOwner); err != nil || ok {
			t.Errorf("copied rejected card %s: ok=%v err=%v", sharedOwner, ok, err)
		}
		if ok, err := r.TaskExists(added); err != nil || !ok {
			t.Errorf("missing accepted card %s: ok=%v err=%v", added, ok, err)
		}
		if _, found, err := r.ReadGroupDocument("00000000-dispatch-group", "skipped-only.json"); err != nil || found {
			t.Errorf("copied rejected dispatch skipped-only.json: found=%v err=%v", found, err)
		}
		if _, found, err := r.ReadGroupDocument(group, "checkpoint.json"); err != nil || found {
			t.Errorf("copied rejected group checkpoint: found=%v err=%v", found, err)
		}
		if _, found, err := r.ReadGroupDocument("00000000-dispatch-group", "incoming-only.json"); err != nil || !found {
			t.Errorf("missing accepted dispatch incoming-only.json: found=%v err=%v", found, err)
		}
		return nil
	}))
}

func TestImportCommandPassesSkipConflictsToTheServer(t *testing.T) {
	target, id := newImportFixture(t, "target")
	source := filepath.Join(FastTempDir(t), "kanban")
	testassert.NoErr(t, os.CopyFS(source, os.DirFS(target)))

	editSpec(t, source, "backlog", id, func(text string) string { return text + "\nchanged\n" })
	addImportTask(t, source, "new")
	dir := FastTempDir(t)
	s, h := openTest(t, dir, nil)
	defer h.Close()
	defer s.Close()
	importProject(t, s, target)
	useImportTarget(t, h.URL)
	code, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewImportCommand(), "--data", dir, "--project", "demo", "--from", source, "--skip-conflicts")
	})
	var result api.ImportResult
	if err := json.Unmarshal([]byte(stdout), &result); code != 0 || err != nil || result.AddedTasks != 1 ||
		!slices.Equal(result.SkippedConflicts, []api.ImportConflict{{Kind: "task", ID: id}}) {
		t.Fatalf("CLI merge returned %d: %+v %v\n%s", code, result, err, stderr)
	}
}

func TestImportMergeRefusesUnknownPrivateFiles(t *testing.T) {
	t.Parallel()
	target, _ := newImportFixture(t, "target")
	source, _ := newImportFixture(t, "incoming")
	const unknown = ".kander/groups/00000000-unknown-group/payload.json"
	writeImportFixture(t, source, unknown, "unclassified file")
	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	p, _ := importProject(t, s, target)
	beforeDigest := projectSnapshotDigest(t, p)
	_, err := s.importV1Board(t.Context(), api.ImportRequest{Project: "demo", From: source, SkipConflicts: true}, nil)
	testassert.False(t, !api.IsCode(err, api.CodeBoardRejected) || !strings.Contains(err.Error(), unknown), "unknown file: %v", err)
	testassert.Eq(t, projectSnapshotDigest(t, p), beforeDigest, "unrecognized import changed destination")
}

func TestImportMergeChecksTheWholeBoard(t *testing.T) {
	t.Parallel()
	target, old := newImportFixture(t, "target")
	source, incoming := newImportFixture(t, "incoming")
	closed := addClosedCard(t, source, "archived", "closed", true)
	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	p, first := importProject(t, s, target)
	c, _ := client.New(h.URL, "checker")
	remote := c.Project(first.Project.ID)
	baseline, err := remote.Check(t.Context(), api.CheckQuery{})
	testassert.False(t, err != nil || baseline.Code != 0, "check before: %+v %v", baseline, err)

	restoreOld, found := readProjectDoc(t, p, old, "spec.md")
	testassert.True(t, found, "old spec missing")
	testassert.NoErr(t, p.writeTx(t.Context(), func(tx *board.Tx) error {
		return tx.PutDocumentNoBump(old, "spec.md", []byte(badPrerequisites(string(restoreOld))))
	}))

	beforeDigest := projectSnapshotDigest(t, p)
	_, err = s.Import("demo", "", source)
	wantRejection(t, err, old)
	testassert.Eq(t, projectSnapshotDigest(t, p), beforeDigest, "blocked target was changed")
	testassert.NoErr(t, p.writeTx(t.Context(), func(tx *board.Tx) error {
		return tx.PutDocumentNoBump(old, "spec.md", restoreOld)
	}))

	restoreIncoming, err := os.ReadFile(filepath.Join(source, "backlog", incoming, "spec.md"))
	testassert.NoErr(t, err)

	editSpec(t, source, "backlog", incoming, badPrerequisites)
	_, err = s.Import("demo", "", source)
	wantRejection(t, err, incoming)
	writeImportFixture(t, source, "backlog/"+incoming+"/spec.md", string(restoreIncoming))
	result, err := s.Import("demo", "", source)
	testassert.False(t, err != nil || len(result.Warnings) != 1 || !slices.Equal(result.Warnings[0].TaskIDs, []string{closed}), "closed-card warning: %+v %v", result, err)

	after, err := remote.Check(t.Context(), api.CheckQuery{})
	testassert.False(t, err != nil || after.Code != baseline.Code || !slices.Equal(after.Diagnostics, baseline.Diagnostics), "new check failures: before %+v after %+v: %v", baseline, after, err)
}
