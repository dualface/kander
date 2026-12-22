package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/board/boardtest"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func blockedSource(t *testing.T) (string, string) {
	t.Helper()
	source := v1Board(t)
	ids, _ := filepath.Glob(filepath.Join(source, "backlog", "*"))
	id := filepath.Base(ids[0])
	editSpec(t, source, "backlog", id, badPrerequisites)
	return source, id
}

func wantRejection(t *testing.T, err error, id string) {
	t.Helper()
	var apiErr *api.Error
	testassert.False(t, !errors.As(err, &apiErr) || apiErr.Code != api.CodeBoardRejected || apiErr.Status != http.StatusUnprocessableEntity, "a blocked import must be a board rejection: %v", err)
	testassert.False(t, !strings.Contains(apiErr.Message, "staged board fails check; nothing was published") || !strings.Contains(apiErr.Message, id) || !strings.Contains(apiErr.Message, importCheckHint), "the rejection must name the blocking card and the next step: %q", apiErr.Message)
}

func TestImportRejectsABlockedBoardWithItsReason(t *testing.T) {
	t.Parallel()
	source, id := blockedSource(t)
	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	_, err := s.Import("demo", "", source)
	wantRejection(t, err, id)
}

func TestImportRouteStreamsTheReasonOfABlockedBoard(t *testing.T) {
	t.Parallel()
	source, id := blockedSource(t)
	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	status, _, lines, raw := streamImport(t, h.URL, s.adminToken, fmt.Sprintf(`{"project":"demo","from":%q}`, source))
	last := lines[len(lines)-1]
	testassert.False(t, status != http.StatusOK || last.Error == nil || last.Status != http.StatusUnprocessableEntity || last.Error.Code != api.CodeBoardRejected || !strings.Contains(last.Error.Message, id), "status=%d body=%s", status, raw)

	c, _ := client.New(h.URL, "host-b")
	_, err := c.ImportWithProgress(t.Context(), s.adminToken, api.ImportRequest{Project: "demo", From: source}, func(api.ImportProgress) {})
	wantRejection(t, err, id)
}

func TestImportRouteAnswersTheReasonOfABlockedBoardInOneJSON(t *testing.T) {
	t.Parallel()
	source, id := blockedSource(t)
	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	c, _ := client.New(h.URL, "host-b")
	_, err := c.Import(t.Context(), s.adminToken, api.ImportRequest{Project: "demo", From: source})
	wantRejection(t, err, id)
}

func TestImportNamesTheSourceBoardInsteadOfTheStagingCopy(t *testing.T) {
	t.Parallel()
	source := v1Board(t)

	broken := filepath.Join(source, "backlog", "20261125-broken-task")
	testassert.NoErr(t, os.MkdirAll(broken, 0o700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(broken, "notes.md"), []byte("notes\n"), 0o600))

	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	_, err := s.Import("demo", "", source)
	testassert.False(t, !api.IsCode(err, api.CodeBoardRejected) || !strings.Contains(err.Error(), broken) || strings.Contains(err.Error(), s.data), "the refusal must name the source entry and never the data directory: %v", err)
}

func TestImportMergeKeepsImmutableReviewEvidence(t *testing.T) {
	t.Parallel()
	target, _ := newImportFixture(t, "existing")
	source := v1Board(t)
	id := workingImportTask(t, source)
	var review boardtest.Reviewed
	v1WithStore(t, source, func(tx *board.Tx) error {
		return nil
	})
	reviewStorePath := filepath.Join(FastTempDir(t), board.ProjectStoreFilename)
	{
		st, err := board.OpenStore(reviewStorePath)
		testassert.NoErr(t, err)

		snap, err := board.ReadV1Directory(t.Context(), source, nil)
		testassert.NoErr(t, err)
		testassert.NoErr(t, st.Write(t.Context(), func(tx *board.Tx) error {
			return applyV1SnapForTest(tx, snap)
		}))

		_ = st.Close()
		review = boardtest.ReviewedFinding(t, reviewStorePath, id)
		st2, err := board.OpenStore(reviewStorePath)
		testassert.NoErr(t, err)

		v1WriteFromStore(t, st2, source)
		_ = st2.Close()
	}
	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	project, _ := importProject(t, s, target)
	result, err := s.Import("demo", "", source)
	testassert.False(t, err != nil || result.AddedTasks != 2, "merge evidence: %+v %v", result, err)

	original := v1ReadReviewOriginal(t, source, review.RunID, "report.md")
	var merged []byte
	var checked board.ImportCheck
	testassert.NoErr(t, project.readTx(t.Context(), func(r *board.ReadTx) error {
		var found bool
		var err error
		merged, found, err = r.ReadGroupDocument("00000000-review-archive-group", "runs/"+review.RunID+"/originals/report.md")
		if err != nil {
			return err
		}
		if !found {
			t.Fatalf("missing merged original report.md")
		}
		checked, err = r.CheckBoardForImportProblems()
		return err
	}))
	testassert.True(t, bytes.Equal(original, merged), "imported report bytes differ")
	testassert.False(t, len(checked.Blocking) != 0 || len(checked.Warnings) != 0, "imported evidence did not check: %+v", checked)
}

func TestImportMergeDoesNotRewriteExistingClaims(t *testing.T) {
	t.Parallel()
	target := v1Board(t)
	source, _ := newImportFixture(t, "incoming")
	var now atomic.Int64
	now.Store(time.Now().UnixNano())
	s, h := openTest(t, FastTempDir(t), func() time.Time { return time.Unix(0, now.Load()) })
	defer h.Close()
	defer s.Close()
	project, initial := importProject(t, s, target)
	id := workingImportTask(t, target)
	c, _ := client.New(h.URL, "host-a")
	remote := c.Project(initial.Project.ID)
	testassert.NoErr(t, testassert.ErrOf(remote.Takeover(t.Context(), "", id, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-a", Owner: "codex", Decision: "user:test"})))

	var beforeClaim claimRecord
	testassert.NoErr(t, project.readTx(t.Context(), func(r *board.ReadTx) error {
		var found bool
		var err error
		beforeClaim, found, err = project.readClaimTx(r, id)
		if err != nil || !found {
			t.Fatalf("claim before merge: found=%v err=%v", found, err)
		}
		return nil
	}))

	now.Add(int64(time.Second))
	result, err := s.Import("demo", "", source)
	testassert.False(t, err != nil || result.AddedTasks != 1, "merge: %+v %v", result, err)

	var afterClaim claimRecord
	testassert.NoErr(t, project.readTx(t.Context(), func(r *board.ReadTx) error {
		var found bool
		var err error
		afterClaim, found, err = project.readClaimTx(r, id)
		if err != nil || !found {
			t.Fatalf("claim after merge: found=%v err=%v", found, err)
		}
		return nil
	}))
	testassert.DeepEq(t, afterClaim, beforeClaim, "merge modified existing claim: before=%+v after=%+v", beforeClaim, afterClaim)
}

func workingImportTask(t *testing.T, root string) string {
	t.Helper()
	snap, err := board.ReadV1Directory(t.Context(), root, nil)
	testassert.NoErr(t, err)

	for id, card := range snap.Cards {
		if card.State == "working" {
			return id
		}
	}
	t.Fatal("fixture has no working task")
	return ""
}

func TestImportKeepsANoDeliveryClosureOfAnUnfinishedCard(t *testing.T) {
	t.Parallel()
	source := v1Board(t)
	matches, err := filepath.Glob(filepath.Join(source, "working", "*"))
	testassert.False(t, err != nil || len(matches) != 1, "working fixture: %v %v", matches, err)

	id := filepath.Base(matches[0])
	target, observed := strings.Repeat("a", 40), strings.Repeat("c", 40)
	roles := map[string]string{"PMQA": "N/A: no delivery commit", "Security": "N/A: no delivery commit"}
	plan := board.ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan", Author: "coordinator", Basis: "the card has no delivery commit", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []board.ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: target, TargetCommit: target, Requirements: roles}}}
	v1WithStore(t, source, func(tx *board.Tx) error {
		if err := tx.CreateReviewPlanFull(plan, nil); err != nil {
			return err
		}
		view, err := tx.ReadReviewBatchView("batch")
		if err != nil {
			return err
		}
		request := board.ReviewCloseRequest{BatchID: "batch", ExpectedRevision: view.Batch.Revision, ViewHash: board.ReviewViewDigest(view), Author: "coordinator", Roles: map[string]board.ReviewRoleConclusion{}}
		edges, _, err := board.ReviewClosureEdges(view, request)
		if err != nil {
			return err
		}
		evidence := board.ReviewGitEvidence{CWD: "/repo", Head: target, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges, NoDelivery: true, ObservedHead: observed}
		_, err = tx.CloseReviewBatchFull(request, evidence)
		return err
	})
	v1CheckForImport(t, source)

	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	result, err := s.Import("demo", "", source)
	testassert.False(t, err != nil || result.Existing, "import: %+v %v", result, err)

	proj, err := s.project(result.Project.ID)
	testassert.NoErr(t, err)
	testassert.NoErr(t, proj.readTx(t.Context(), func(r *board.ReadTx) error {
		if code, _, problems, _, err := r.CheckBoard([]string{id}, false); err != nil || code != 0 {
			t.Fatalf("the imported board does not check: %d %v %v", code, problems, err)
		}
		progress, err := r.ReviewTaskProgress(id)
		if err != nil || progress.Status != "closed" {
			t.Fatalf("progress: %+v %v", progress, err)
		}
		closed, found, err := r.ReadDocument(id, "reviews/batches/batch/closed.json")
		if err != nil || !found || !strings.Contains(string(closed), `"no_delivery": true`) || !strings.Contains(string(closed), `"observed_head": "`+observed+`"`) {
			t.Fatalf("the imported closure lost its marker: found=%v err=%v\n%s", found, err, closed)
		}
		return nil
	}))
}

func remnantBoard(t *testing.T) (source string, remnants map[string]string, warnings []api.ImportWarning) {
	t.Helper()
	source = v1Board(t)
	card := idleCardDir(t, source)
	id := path.Base(card)
	versions, err := filepath.Glob(filepath.Join(source, ".kander", "versions", "*.json"))
	testassert.False(t, err != nil || len(versions) == 0, "versions: %v %v", versions, err)

	record := ".kander/versions/" + filepath.Base(versions[0])
	recordBytes, err := os.ReadFile(versions[0])
	testassert.NoErr(t, err)

	same := ".kander/versions/." + filepath.Base(versions[0]) + ".3727038.1789464141307356827.tmp"
	different := card + "/.spec.md.12.34.tmp"
	missing := card + "/attachments/.gone.md.5.6.tmp"
	remnants = map[string]string{same: string(recordBytes), different: "an older spec", missing: "never renamed"}
	for rel, text := range remnants {
		writeImportFixture(t, source, rel, text)
	}

	warnings = []api.ImportWarning{
		{TaskIDs: []string{}, Message: config.Text("server.import_remnant_same", same, record)},
		{TaskIDs: []string{id}, Message: config.Text("server.import_remnant_different", different, card+"/spec.md")},
		{TaskIDs: []string{id}, Message: config.Text("server.import_remnant_missing", missing, card+"/attachments/gone.md")},
	}
	return source, remnants, warnings
}

func assertRemnantsSkipped(t *testing.T, s *Server, project string, remnants map[string]string) {
	t.Helper()
	p, err := s.project(mustProject(t, s, project))
	testassert.NoErr(t, err)
	testassert.NoErr(t, p.readTx(t.Context(), func(r *board.ReadTx) error {
		view, err := r.BoardView()
		if err != nil {
			return err
		}
		for id := range view.Entries {
			docs, err := r.ListDocuments(id)
			if err != nil {
				return err
			}
			for _, d := range docs {
				if strings.HasSuffix(d, ".tmp") {
					t.Fatalf("remnant doc %s/%s was published", id, d)
				}
			}
		}
		return nil
	}))
}

func TestImportSkipsAtomicWriteRemnantsWithAWarningEach(t *testing.T) {
	t.Parallel()
	source, remnants, want := remnantBoard(t)
	s, url, _, _ := openLogged(t, FastTempDir(t))
	result, err := s.Import("demo", "", source)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, result.Warnings, want, "warnings:\n%+v\nwant\n%+v", result.Warnings, want)

	if encoded, _ := json.Marshal(result.Warnings[0]); !strings.Contains(string(encoded), `"task_ids":[]`) {
		t.Fatalf("a .kander remnant must encode an empty task list: %s", encoded)
	}
	testassert.Eq(t, result.Files, len(scanImportTestTree(t, source).files), "files %d must count the whole source", result.Files)

	assertRemnantsSkipped(t, s, "demo", remnants)
	for rel, text := range remnants {
		if data, err := os.ReadFile(filepath.Join(source, filepath.FromSlash(rel))); err != nil || string(data) != text {
			t.Fatalf("source remnant %s changed: %q %v", rel, data, err)
		}
	}
	again, err := s.Import("demo", "", source)
	testassert.False(t, err != nil || !again.Existing || !reflect.DeepEqual(again.Warnings, want), "repeated import: %+v %v", again, err)

	loopback, err := onlineImport(t, s, url, api.ImportRequest{Project: "loopback", From: source})
	testassert.NoErr(t, err)

	sameImportOutcome(t, result, loopback)
	assertRemnantsSkipped(t, s, "loopback", remnants)
	uploaded, err := uploadTestBoard(t, url, api.ImportRequest{Project: "uploaded", From: source})
	testassert.NoErr(t, err)

	sameImportOutcome(t, result, uploaded)
	assertRemnantsSkipped(t, s, "uploaded", remnants)
}

func TestMergeTreatsACardThatDiffersOnlyByARemnantAsExisting(t *testing.T) {
	t.Parallel()
	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	source := v1Board(t)
	testassert.NoErr(t, testassert.ErrOf(s.Import("demo", "", source)))

	card := idleCardDir(t, source)
	writeImportFixture(t, source, card+"/.spec.md.12.34.tmp", "an older spec")
	result, err := s.Import("demo", "", source)
	testassert.False(t, err != nil || result.Existing || !slices.Contains(result.ExistingTasks, path.Base(card)) || len(result.SkippedConflicts) != 0 || len(result.Warnings) != 1, "merge: %+v %v", result, err)
}

func TestNamesThatOnlyLookLikeRemnantsFollowTheExistingRules(t *testing.T) {
	t.Parallel()
	names := []string{".prompt.txt.tmp", ".prompt.txt.abc.123.tmp", "prompt.txt.1.2.tmp", ".prompt.txt.0.2.tmp", "..1.2.tmp"}
	for _, name := range names {
		t.Run("record "+name, func(t *testing.T) {
			s, h := openTest(t, FastTempDir(t), nil)
			defer h.Close()
			defer s.Close()
			source := v1Board(t)
			writeImportFixture(t, source, ".kander/versions/"+name, "x")
			if _, err := s.Import("demo", "", source); !api.IsCode(err, api.CodeBoardRejected) || !strings.Contains(err.Error(), "unrecognized or unrecovered v1 board record") {
				t.Fatalf("import: %v", err)
			}
		})
	}
	for _, name := range append(names, ".notes.md.1.2.tmp/inside.txt") {
		t.Run("card "+name, func(t *testing.T) {
			s, h := openTest(t, FastTempDir(t), nil)
			defer h.Close()
			defer s.Close()
			source := v1Board(t)
			rel := idleCardDir(t, source) + "/" + name
			writeImportFixture(t, source, rel, "x")
			assertImportedAsIs(t, s, source, rel)
		})
	}
	t.Run("board root", func(t *testing.T) {
		s, h := openTest(t, FastTempDir(t), nil)
		defer h.Close()
		defer s.Close()
		source := v1Board(t)
		writeImportFixture(t, source, ".notes.md.1.2.tmp", "x")
		assertImportedAsIs(t, s, source, ".notes.md.1.2.tmp")
	})
}

func assertImportedAsIs(t *testing.T, s *Server, source, rel string) {
	t.Helper()
	result, err := s.Import("demo", "", source)
	testassert.False(t, err != nil || len(result.Warnings) != 0, "import: %+v %v", result, err)

	p, _ := s.project(mustProject(t, s, "demo"))
	parts := strings.SplitN(rel, "/", 3)
	if len(parts) == 3 {
		if _, found := readProjectDoc(t, p, parts[1], parts[2]); !found {
			t.Fatalf("%s was not imported into project store", rel)
		}
	}
}

type afterUploadWrite struct {
	io.Writer
	after func([]byte)
}

func (w afterUploadWrite) Write(b []byte) (int, error) {
	n, err := w.Writer.Write(b)
	if err == nil && w.after != nil {
		w.after(b[:n])
	}
	return n, err
}

func TestUploadWithholdsCompletionWhenAnAlreadySentFileChanges(t *testing.T) {
	t.Parallel()
	source, id := newImportFixture(t, "changing")
	const contents = "the original body of a known test attachment"
	rel := "backlog/" + id + "/notes/input.txt"
	writeImportFixture(t, source, rel, contents)
	s, h := openTest(t, FastTempDir(t), nil)
	defer s.Close()
	defer h.Close()
	reader, writer := io.Pipe()
	defer reader.Close()
	peer, _ := client.New(h.URL, "host-a")
	finished := make(chan error, 1)
	go func() {
		_, err := peer.UploadImport(t.Context(), "demo", reader, nil, nil)
		finished <- err
	}()
	changed := false
	out := afterUploadWrite{Writer: writer, after: func(b []byte) {
		if string(b) == contents {
			writeImportFixture(t, source, rel, "changed after these original bytes were sent")
			changed = true
		}
	}}
	err := writeBoardUpload(t.Context(), out, api.ImportRequest{Project: "demo", From: source}, nil, nil)
	_ = writer.CloseWithError(err)
	testassert.False(t, !changed || !api.IsCode(err, api.CodeBoardRejected) || !strings.Contains(err.Error(), "changed during upload"), "changed=%v producer refused: %v", changed, err)
	testassert.Err(t, waitFor(t, finished, "upload refusal"), "client got a success for a changed source")

	h.Close()
	expectCode(t, testassert.ErrOf(s.projectByName("demo")), api.CodeNotFound)

	assertUploadClean(t, s.data, "demo")
}

func TestUploadManifestUsesSlashRelativePathsAndHasIndependentWindowsSource(t *testing.T) {
	t.Parallel()
	source, id := newImportFixture(t, "paths")
	expected := "backlog/" + id + "/notes/explanation.txt"
	native := filepath.Join("backlog", id, "notes", "explanation.txt")
	writeImportFixture(t, source, native, "hello")

	var archive bytes.Buffer
	testassert.NoErr(t, writeBoardUpload(t.Context(), &archive, api.ImportRequest{Project: "demo", From: source}, nil, nil))

	manifest, err := readUploadManifest(&archive, defaultUploadLimits())
	testassert.NoErr(t, err)
	testassert.False(t, manifest.From != source || !slices.Contains(uploadPaths(manifest), expected), "wrong archived paths: %q %v", manifest.From, uploadPaths(manifest))

	for _, name := range append(uploadPaths(manifest), manifest.Directories...) {
		testassert.False(t, strings.ContainsAny(name, `\:`), "archive contains a native or absolute path: %q", name)
	}

	manifest.From = `C:\Users\operator\workspace\kanban`
	s, h := openTest(t, FastTempDir(t), nil)
	defer s.Close()
	defer h.Close()
	var remote bytes.Buffer
	testassert.NoErr(t, writeUploadManifest(&remote, manifest, defaultUploadLimits()))

	remote.Write(archive.Bytes())
	peer, _ := client.New(h.URL, "host-a")
	got, err := peer.UploadImport(t.Context(), "demo", io.NopCloser(&remote), nil, nil)
	testassert.False(t, err != nil || got.Source != manifest.From || got.Project.BoardPath != "", "wrong remote source metadata: %+v %v", got, err)
}

func TestUploadUsesItsOwnBodyLimit(t *testing.T) {
	t.Parallel()
	source, id := newImportFixture(t, "large")

	const attachment = maxBody + 1
	writeImportFixture(t, source, "backlog/"+id+"/data.bin", strings.Repeat("x", attachment))
	s, h := openTest(t, FastTempDir(t), nil)
	defer s.Close()
	defer h.Close()
	result, err := uploadTestBoard(t, h.URL, api.ImportRequest{Project: "demo", From: source})
	testassert.False(t, err != nil || result.Tasks != 1, "attachment over ordinary route limit: %+v %v", result, err)

	assertUploadClean(t, s.data, "demo")
}

func TestUploadRefusesRatherThanWaitingWhenSlotsAreFull(t *testing.T) {
	t.Parallel()
	s, h := openTest(t, FastTempDir(t), nil)
	defer s.Close()
	defer h.Close()
	for range maxImportUploads {
		s.uploadSlots <- struct{}{}
	}
	m := uploadFixtureManifest("backlog/fixture.md", "abc")
	peer, _ := client.New(h.URL, "host-a")
	_, err := peer.UploadImport(t.Context(), "demo", io.NopCloser(bytes.NewReader(packUpload(t, m, "abc"+api.ImportUploadComplete))), nil, nil)
	var refusal *api.Error
	testassert.False(t, !errors.As(err, &refusal) || refusal.Code != api.CodeNotReady || refusal.Status != http.StatusServiceUnavailable || !strings.Contains(refusal.Message, "retry later"), "upload capacity refusal: %v", err)

	assertUploadClean(t, s.data, "demo")
}

func TestUploadBoundsAStalledRequest(t *testing.T) {
	t.Parallel()
	s, endpoint := openTest(t, FastTempDir(t), nil)
	defer s.Close()
	defer endpoint.Close()

	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limits := defaultUploadLimits()
		limits.timeout = 250 * time.Millisecond
		limits.deadline = func(int64) time.Duration { return 250 * time.Millisecond }
		s.handleImportUpload(w, r, "demo", limits)
	}))
	defer h.Close()
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	m := uploadFixtureManifest("backlog/fixture.md", "abc")
	req := uploadRequest(t, h.URL, reader)
	response := make(chan int, 1)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			response <- 0
			return
		}
		resp.Body.Close()
		response <- resp.StatusCode
	}()
	testassert.NoErr(t, testassert.ErrOf(writer.Write(packUpload(t, m, "abc"))))

	if status := waitFor(t, response, "upload read deadline"); status != http.StatusUnprocessableEntity {
		t.Fatalf("stalled request status %d", status)
	}
	assertUploadClean(t, s.data, "demo")
}

func TestRemoteImportUnreachableNamesServerURLSources(t *testing.T) {
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv(config.EnvLang, "en")
	const target = "http://boards.example.invalid"
	refused := errors.New("connect: connection refused")
	transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		command.Notify("upload_probe", "unreachable target")
		return nil, refused
	}}
	client.SetDefaultTransport(transport)
	t.Cleanup(func() { client.SetDefaultTransport(nil) })
	t.Chdir(FastTempDir(t))
	configPath := filepath.Join(FastTempDir(t), "config.json")
	testassert.NoErr(t, testassert.ErrOf(config.UpdateAt(configPath, func(cfg *config.Config) error {
		cfg.Server.URL = target
		return nil
	})))

	t.Setenv(config.EnvConfig, configPath)
	useImportTarget(t, target)
	t.Setenv("XDG_DATA_HOME", FastTempDir(t))
	source := v1Board(t)
	_, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewImportCommand(), "--json", "--project", "demo", "--from", source)
	})
	var out struct {
		Error   command.Notice
		Notices []command.Notice
	}
	if err := json.Unmarshal([]byte(stderr), &out); err != nil || stdout != "" {
		t.Fatalf("stdout=%q stderr=%q err=%v", stdout, stderr, err)
	}
	cause, _, found := strings.Cut(out.Error.Message, "\n")
	testassert.False(t, !found || !strings.Contains(cause, refused.Error()), "message:\n%s", out.Error.Message)

	want := config.WithServerURLSources(cause, target, "")
	code, _ := command.Describe(&client.TransportError{Err: refused})
	testassert.False(t, out.Error.Message != want || out.Error.Code != code, "code=%s want %s\nmessage:\n%s\nwant:\n%s", out.Error.Code, code, out.Error.Message, want)
	testassert.True(t, slices.ContainsFunc(out.Notices, func(n command.Notice) bool {
		return n.Code == "upload_probe"
	}), "notices=%+v", out.Notices)
	testassert.False(t, slices.ContainsFunc(out.Notices, func(n command.Notice) bool {
		return n.Code == "board_journal_partitioned"
	}), "read-only upload import emitted writable recovery remark: notices=%+v", out.Notices)
}
