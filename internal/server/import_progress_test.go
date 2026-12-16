package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

func editSpec(t *testing.T, source, state, id string, edit func(string) string) {
	t.Helper()
	path := filepath.Join(source, state, id, "spec.md")
	data, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(path, []byte(edit(string(data))), 0o600))
}

func stripSize(t *testing.T, source string) []string {
	t.Helper()
	var ids []string
	specs, err := filepath.Glob(filepath.Join(source, "*", "*", "spec.md"))
	testassert.False(t, err != nil || len(specs) == 0, "fixture cards: %v %v", specs, err)

	for _, spec := range specs {
		data, err := os.ReadFile(spec)
		testassert.NoErr(t, err)

		out := strings.Replace(string(data), "- SIZE: small\n", "", 1)
		testassert.NotEq(t, out, string(data), "%s has no small SIZE line", spec)
		testassert.NoErr(t, os.WriteFile(spec, []byte(out), 0o600))

		ids = append(ids, filepath.Base(filepath.Dir(spec)))
	}
	slices.Sort(ids)
	return ids
}

func badPrerequisites(text string) string {
	text = strings.Replace(text, "- TASK_GROUP:\n", "- TASK_GROUP: 20261117-fixture-group\n", 1)
	return strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nPREREQUISITES: N/A\n", 1)
}

func addClosedCard(t *testing.T, source, state, slug string, bad bool) string {
	t.Helper()
	id := v1NewTask(t, source, "feature", slug, "Closed "+slug, "en", false)
	editSpec(t, source, "backlog", id, func(text string) string {
		text = strings.ReplaceAll(text, "<FILL_IN>", "filled")
		if bad {
			text = badPrerequisites(text)
		}
		return text
	})
	testassert.NoErr(t, os.Rename(filepath.Join(source, "backlog", id), filepath.Join(source, state, id)))

	return id
}

func collectProgress() (func(api.ImportProgress), *[]api.ImportProgress) {
	var got []api.ImportProgress
	return func(p api.ImportProgress) { got = append(got, p) }, &got
}

func phasesOf(progress []api.ImportProgress) []string {
	var phases []string
	for _, p := range progress {
		if len(phases) == 0 || phases[len(phases)-1] != p.Phase {
			phases = append(phases, p.Phase)
		}
	}
	return phases
}

var allImportPhases = []string{api.ImportPhaseLock, api.ImportPhaseScan, api.ImportPhaseCopy, api.ImportPhaseVerify, api.ImportPhaseCheck, api.ImportPhasePublish}

func TestImportReportsEveryPhaseInOrder(t *testing.T) {
	t.Parallel()
	source := v1Board(t)
	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	report, got := collectProgress()
	result, err := s.ImportWithProgress(t.Context(), "demo", "", source, report)
	testassert.False(t, err != nil || result.Tasks != 2, "import: %+v %v", result, err)

	if phases := phasesOf(*got); !slices.Equal(phases, allImportPhases) {
		t.Fatalf("phases %v, want %v", phases, allImportPhases)
	}
	var copying []api.ImportProgress
	for _, p := range *got {
		if p.Phase == api.ImportPhaseCopy {
			copying = append(copying, p)
		}
	}
	testassert.False(t, len(copying) < 2 || copying[0].Done != 0 || copying[0].Total != result.Files || copying[0].TotalBytes == 0, "copy start: %+v", copying)

	last := copying[len(copying)-1]
	testassert.False(t, last.Done != last.Total || last.Bytes != last.TotalBytes, "copy end: %+v", last)

	for i := 1; i < len(copying); i++ {
		testassert.False(t, copying[i].Done < copying[i-1].Done || copying[i].Bytes < copying[i-1].Bytes, "copy counts went back: %+v then %+v", copying[i-1], copying[i])
	}

	again, got2 := collectProgress()
	if r, err := s.ImportWithProgress(t.Context(), "demo", "", source, again); err != nil || !r.Existing {
		t.Fatalf("repeat: %+v %v", r, err)
	}
	if phases := phasesOf(*got2); phases[0] != api.ImportPhaseLock || slices.Contains(phases, api.ImportPhaseCopy) {
		t.Fatalf("a repeated import copied: %v", phases)
	}
}

func TestImportDefaultsAMissingSizeAndKeepsTheSource(t *testing.T) {
	t.Parallel()
	source := v1Board(t)
	ids := stripSize(t, source)
	_, before, err := snapshotTree(source)
	testassert.NoErr(t, err)

	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	result, err := s.Import("demo", "", source)
	testassert.False(t, err != nil || result.Tasks != 2 || result.Existing || len(result.Warnings) != 0, "import: %+v %v", result, err)
	testassert.True(t, slices.Equal(result.DefaultedSize, ids), "defaulted %v, want %v", result.DefaultedSize, ids)

	if _, after, _ := snapshotTree(source); after != before || result.Snapshot != before {
		t.Fatal("the source board must stay byte-identical and the snapshot is the source digest")
	}
	p, err := s.project(result.Project.ID)
	testassert.NoErr(t, err)

	for _, id := range ids {
		state := filepath.Base(filepath.Dir(filepath.Dir(mustFind(t, source, id))))
		original, err := os.ReadFile(filepath.Join(source, state, id, "spec.md"))
		testassert.NoErr(t, err)

		published, found := readProjectDoc(t, p, id, "spec.md")
		testassert.True(t, found, "%s: spec.md missing", id)
		testassert.False(t, string(published) != board.DefaultedSizeText(string(original)) || strings.Count(string(published), "- SIZE: large\n") != 1 || len(published) != len(original)+len("- SIZE: large\n"), "%s: published text differs from the source by more than one SIZE line", id)
	}
	again, err := s.Import("demo", "", source)
	testassert.False(t, err != nil || !again.Existing || !slices.Equal(again.DefaultedSize, ids) || again.Snapshot != result.Snapshot, "the same snapshot answers with the same defaults: %+v %v", again, err)

	moved := filepath.Join(FastTempDir(t), "kanban")
	testassert.NoErr(t, os.CopyFS(moved, os.DirFS(source)))

	if elsewhere, err := s.Import("demo", "", moved); err != nil || !elsewhere.Existing || !slices.Equal(elsewhere.DefaultedSize, ids) {
		t.Fatalf("copy of the source: %+v %v", elsewhere, err)
	}
}

func mustFind(t *testing.T, source, id string) string {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(source, "*", id, "spec.md"))
	testassert.Eq(t, len(matches), 1, "card %s: %v", id, matches)

	return matches[0]
}

func TestImportAcceptsProblemsOfClosedCardsAsWarnings(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"done", "archived", "trash"} {
		t.Run(state, func(t *testing.T) {
			source := v1Board(t)
			closed := addClosedCard(t, source, state, "history", true)
			s, h := openTest(t, FastTempDir(t), nil)
			defer h.Close()
			defer s.Close()
			result, err := s.Import("demo", "", source)
			testassert.False(t, err != nil || result.Tasks != 3 || len(result.Warnings) != 1, "import: %+v %v", result, err)

			w := result.Warnings[0]
			testassert.False(t, !slices.Equal(w.TaskIDs, []string{closed}) || !strings.Contains(w.Message, closed), "warning: %+v", w)

			again, err := s.Import("demo", "", source)
			testassert.False(t, err != nil || !again.Existing || len(again.Warnings) != 1 || again.Warnings[0].Message != w.Message, "the same snapshot answers with the same warnings: %+v %v", again, err)

			p, _ := s.project(result.Project.ID)
			published, found := readProjectDoc(t, p, closed, "spec.md")
			original, err := os.ReadFile(filepath.Join(source, state, closed, "spec.md"))
			testassert.False(t, err != nil || !found || !bytes.Equal(published, original), "a warned card is imported as it is: found=%v err=%v", found, err)
		})
	}
}

func TestImportRejectsTheSameProblemOnAnActiveCard(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"backlog", "working"} {
		t.Run(state, func(t *testing.T) {
			source := v1Board(t)
			active := addClosedCard(t, source, "done", "history", true)
			ids, _ := filepath.Glob(filepath.Join(source, state, "*"))
			editSpec(t, source, state, filepath.Base(ids[0]), badPrerequisites)
			s, h := openTest(t, FastTempDir(t), nil)
			defer h.Close()
			defer s.Close()
			result, err := s.Import("demo", "", source)
			testassert.False(t, err == nil || !strings.Contains(err.Error(), "staged board fails check; nothing was published") || !strings.Contains(err.Error(), filepath.Base(ids[0])), "an active card with the problem must be refused: %+v %v", result, err)
			testassert.NotContains(t, err.Error(), active, "the refusal lists only blocking problems: %v", err)

			p, _ := s.project(mustProject(t, s, "demo"))
			if view := loadProjectBoard(t, p); len(view.Entries) != 0 {
				t.Fatalf("nothing is published: %+v", view.Entries)
			}
			if _, err := os.Lstat(filepath.Join(p.root, "control", "import.json")); !os.IsNotExist(err) {
				t.Fatalf("no import record: %v", err)
			}
		})
	}
}

func mustProject(t *testing.T, s *Server, name string) string {
	t.Helper()
	info, err := s.projectByName(name)
	testassert.NoErr(t, err)

	return info.ID
}

func TestImportFaultRollsBackSQLiteTransactionCleanly(t *testing.T) {
	t.Parallel()
	for _, step := range []string{"copying", "copied", "prepared"} {
		t.Run(step, func(t *testing.T) {
			source := v1Board(t)
			stripSize(t, source)
			data := FastTempDir(t)
			srv, err := Open(Options{DataDir: data})
			testassert.NoErr(t, err)

			interrupted := fmt.Errorf("interrupted at %s", step)
			srv.importFault = func(current string) error {
				if current == step {
					return interrupted
				}
				return nil
			}
			if _, err := srv.Import("rolledback", "", source); !errors.Is(err, interrupted) {
				t.Fatalf("boundary %s: %v", step, err)
			}
			p, err := srv.project(mustProject(t, srv, "rolledback"))
			testassert.NoErr(t, err)

			if view := loadProjectBoard(t, p); len(view.Entries) != 0 {
				t.Fatalf("rolled back import left tasks: %+v", view.Entries)
			}
			srv.importFault = nil
			res, err := srv.Import("rolledback", "", source)
			testassert.False(t, err != nil || res.Existing || res.Tasks != 2 || len(res.DefaultedSize) != 2, "retry after rollback: %+v %v", res, err)

			_ = srv.Close()
		})
	}
}

func streamImport(t *testing.T, url, token, body string) (int, string, []api.ImportStreamLine, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url+"/api/v1/server/import", strings.NewReader(body))
	testassert.NoErr(t, err)

	req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	req.Header.Set(api.HeaderAdminToken, token)
	req.Header.Set("Accept", api.ImportStreamType)
	resp, err := http.DefaultClient.Do(req)
	testassert.NoErr(t, err)

	defer resp.Body.Close()
	var raw bytes.Buffer
	var lines []api.ImportStreamLine
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		raw.Write(scanner.Bytes())
		raw.WriteByte('\n')
		var line api.ImportStreamLine
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			t.Fatalf("stream line %q: %v", scanner.Text(), err)
		}
		lines = append(lines, line)
	}
	return resp.StatusCode, resp.Header.Get("Content-Type"), lines, raw.String()
}

func TestImportRouteStreamsProgressThenTheResult(t *testing.T) {
	t.Parallel()
	source := v1Board(t)
	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	body := fmt.Sprintf(`{"project":"demo","from":%q}`, source)
	status, contentType, lines, raw := streamImport(t, h.URL, s.adminToken, body)
	testassert.False(t, status != http.StatusOK || contentType != api.ImportStreamType, "status=%d type=%q", status, contentType)
	testassert.NotContains(t, raw, s.adminToken, "the stream carries the administration token")

	var progress []api.ImportProgress
	for i, line := range lines[:len(lines)-1] {
		testassert.False(t, line.Progress == nil || line.Result != nil || line.Error != nil, "line %d is not a progress line: %+v", i, line)

		progress = append(progress, *line.Progress)
	}
	if phases := phasesOf(progress); !slices.Equal(phases, allImportPhases) {
		t.Fatalf("streamed phases %v, want %v", phases, allImportPhases)
	}
	last := lines[len(lines)-1]
	testassert.False(t, last.Result == nil || last.Result.Tasks != 2 || last.Error != nil, "last line: %+v", last)
	testassert.NoErr(t, testassert.ErrOf(s.projectByName("demo")))
}

func TestImportRouteStreamsAnErrorWithItsStatus(t *testing.T) {
	t.Parallel()
	source := v1Board(t)
	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	testassert.NoErr(t, testassert.ErrOf(s.Import("demo", "", source)))

	snap, err := board.ReadV1Directory(t.Context(), source, nil)
	testassert.NoErr(t, err)

	for id, card := range snap.Cards {
		editSpec(t, source, card.State, id, func(text string) string { return text + "\nconflict\n" })
	}
	status, _, lines, _ := streamImport(t, h.URL, s.adminToken, fmt.Sprintf(`{"project":"demo","from":%q}`, source))
	last := lines[len(lines)-1]
	testassert.False(t, status != http.StatusOK || last.Error == nil || last.Error.Code != api.CodeBoardRejected || last.Status != http.StatusUnprocessableEntity, "status=%d last=%+v", status, last)

	c, _ := client.New(h.URL, "host-b")
	_, err = c.ImportWithProgress(t.Context(), s.adminToken, api.ImportRequest{Project: "demo", From: source}, func(api.ImportProgress) {})
	var apiErr *api.Error
	testassert.False(t, !errors.As(err, &apiErr) || apiErr.Code != api.CodeBoardRejected || apiErr.Status != http.StatusUnprocessableEntity, "the client restores the status of a streamed error: %v", err)
}

func TestImportRouteRefusesBeforeItStreams(t *testing.T) {
	t.Parallel()
	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	for name, tc := range map[string]struct {
		token, body string
		status      int
	}{
		"token":    {strings.Repeat("a", 64), `{"project":"demo","from":"/x"}`, http.StatusForbidden},
		"relative": {s.adminToken, `{"project":"demo","from":"x"}`, http.StatusBadRequest},
		"body":     {s.adminToken, `{`, http.StatusBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			status, contentType, lines, raw := streamImport(t, h.URL, tc.token, tc.body)
			testassert.False(t, status != tc.status || !strings.HasPrefix(contentType, "application/json") || len(lines) != 1 || lines[0].Progress != nil, "status=%d type=%q body=%s", status, contentType, raw)
		})
	}
}

func TestImportRouteWithoutAcceptAnswersWithOneJSON(t *testing.T) {
	t.Parallel()
	source := v1Board(t)
	stripSize(t, source)
	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	c, _ := client.New(h.URL, "host-b")
	result, err := c.Import(t.Context(), s.adminToken, api.ImportRequest{Project: "demo", From: source})
	testassert.False(t, err != nil || result.Tasks != 2 || len(result.DefaultedSize) != 2, "single response: %+v %v", result, err)
}

func TestImportRepeatsTheLatestReportWhileOneStepRunsLong(t *testing.T) {
	previous := importProgressInterval
	importProgressInterval = 20 * time.Millisecond
	t.Cleanup(func() { importProgressInterval = previous })
	source := v1Board(t)
	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	var mu sync.Mutex
	var copies []api.ImportProgress
	report := func(p api.ImportProgress) {
		mu.Lock()
		defer mu.Unlock()
		if p.Phase == api.ImportPhaseCopy {
			copies = append(copies, p)
		}
	}
	copied := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(copies)
	}
	fired := false
	s.importFault = func(step string) error {
		if step != "copying" || fired {
			return nil
		}
		fired = true

		before := copied()
		deadline := time.Now().Add(10 * time.Second)
		for copied() < before+3 {
			if time.Now().After(deadline) {
				return errors.New("no report while the copy was held")
			}
			time.Sleep(5 * time.Millisecond)
		}
		return nil
	}
	if result, err := s.ImportWithProgress(t.Context(), "demo", "", source, report); err != nil || result.Tasks != 2 {
		t.Fatalf("import: %+v %v", result, err)
	}
	mu.Lock()
	defer mu.Unlock()
	held := 0
	for _, p := range copies {
		if p.Done == 0 && p.Total > 0 {
			held++
		}
	}
	testassert.False(t, held < 3, "the unchanged count was repeated %d times: %+v", held, copies)
}

func TestImportRepeatsTheNewestCountsWhileTheNextFileRunsLong(t *testing.T) {
	previous := importProgressInterval
	importProgressInterval = 50 * time.Millisecond
	t.Cleanup(func() { importProgressInterval = previous })
	source := v1Board(t)
	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	var mu sync.Mutex
	var copies []api.ImportProgress
	report := func(p api.ImportProgress) {
		mu.Lock()
		defer mu.Unlock()
		if p.Phase == api.ImportPhaseCopy {
			copies = append(copies, p)
		}
	}
	repeats := func(done int) (n int) {
		mu.Lock()
		defer mu.Unlock()
		for _, p := range copies {
			if p.Done == done {
				n++
			}
		}
		return n
	}
	files := 0
	s.importFault = func(step string) error {
		if step != "copying" {
			return nil
		}
		files++
		if files != 2 {
			return nil
		}

		deadline := time.Now().Add(10 * time.Second)
		for repeats(1) < 3 {
			if time.Now().After(deadline) {
				return errors.New("the timer never repeated the newest count")
			}
			time.Sleep(5 * time.Millisecond)
		}
		return nil
	}
	if result, err := s.ImportWithProgress(t.Context(), "demo", "", source, report); err != nil || result.Tasks != 2 {
		t.Fatalf("import: %+v %v", result, err)
	}
	testassert.False(t, files < 2, "copying checkpoint hit %d times, want >= 2", files)

	mu.Lock()
	defer mu.Unlock()
	sawNonZeroIntermediate := false
	for _, p := range copies {
		if p.Done > 0 && p.Done < p.Total && p.Bytes > 0 {
			sawNonZeroIntermediate = true
			break
		}
	}
	testassert.True(t, sawNonZeroIntermediate, "expected non-zero intermediate byte progress during copying, got %+v", copies)
}

func TestImportCancelAtPreparedRollsBackEverything(t *testing.T) {
	t.Parallel()
	source := v1Board(t)
	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()

	ctx, cancel := context.WithCancel(t.Context())
	s.importFault = func(step string) error {
		if step == "prepared" {
			cancel()
		}
		return nil
	}
	if _, err := s.ImportWithProgress(ctx, "demo", "", source, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("import cancel at prepared = %v, want context.Canceled", err)
	}
	s.importFault = nil

	p, err := s.project(mustProject(t, s, "demo"))
	testassert.NoErr(t, err)
	testassert.NoErr(t, p.readTx(t.Context(), func(r *board.ReadTx) error {
		v, err := r.BoardView()
		if err != nil {
			return err
		}
		if len(v.Entries) != 0 {
			t.Fatalf("rolled back import left %d tasks", len(v.Entries))
		}
		recs, err := r.ListImportRecords()
		if err != nil {
			return err
		}
		if len(recs) != 0 {
			t.Fatalf("rolled back import left %d import records", len(recs))
		}
		outbox, err := r.ListOutbox(10)
		if err != nil {
			return err
		}
		if len(outbox) != 0 {
			t.Fatalf("rolled back import left %d outbox entries", len(outbox))
		}
		return nil
	}))

	res, err := s.Import("demo", "", source)
	testassert.False(t, err != nil || res.Existing || res.Tasks != 2, "clean rerun after prepared rollback: %+v %v", res, err)
}

func TestImportCopyProgressIsMonotonicAndBoundedWithoutSize(t *testing.T) {
	t.Parallel()
	source := filepath.Join(FastTempDir(t), "bare-no-size")
	for _, st := range board.States {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(source, st), 0o700))
	}
	for _, id := range []string{"20261215-first-nosize-task", "20261215-second-nosize-task"} {
		dir := filepath.Join(source, "backlog", id)
		testassert.NoErr(t, os.MkdirAll(dir, 0o700))

		spec := "# " + id + "\n\n- TYPE: chore\n- LANGUAGE: en\n- TASK_GROUP:\n- OWNER:\n- RESULT:\n\n## GOAL\nTest monotonic copy progress.\n\n## EXPECTED_OUTCOME\nBounded bytes.\n\n## ACCEPTANCE_CRITERIA\n- [ ] Pass.\n\n## OUT_OF_SCOPE\n- None.\n\n## DISCUSSION\n\n## IMPLEMENTATION\n\n## SUMMARY\n"
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "spec.md"), []byte(spec), 0o600))
	}

	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()

	var copies []api.ImportProgress
	res, err := s.ImportWithProgress(t.Context(), "demo", "", source, func(p api.ImportProgress) {
		if p.Phase == api.ImportPhaseCopy {
			copies = append(copies, p)
		}
	})
	testassert.False(t, err != nil || res.Tasks != 2 || len(res.DefaultedSize) != 2, "import: %+v err=%v", res, err)
	testassert.False(t, len(copies) < 3, "expected >= 3 copy progress reports, got %+v", copies)

	prevDone := -1
	var prevBytes int64 = -1
	for i, p := range copies {
		testassert.False(t, p.Total != res.Files || p.TotalBytes <= 0, "copy[%d] invalid totals: %+v (res.Files=%d)", i, p, res.Files)
		testassert.False(t, p.Done < 0 || p.Done > p.Total || p.Bytes < 0 || p.Bytes > p.TotalBytes, "copy[%d] out of bounds: %+v", i, p)
		testassert.False(t, p.Done < prevDone || p.Bytes < prevBytes, "copy[%d] regressed: prev=(%d,%d) cur=(%d,%d) all=%+v", i, prevDone, prevBytes, p.Done, p.Bytes, copies)

		prevDone, prevBytes = p.Done, p.Bytes
	}
	last := copies[len(copies)-1]
	testassert.False(t, last.Done != last.Total || last.Bytes != last.TotalBytes, "final copy progress did not reach total: %+v", last)
}
