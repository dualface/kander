package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"

	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
)

func uploadTestBoard(t *testing.T, url string, req api.ImportRequest) (api.ImportResult, error) {
	t.Helper()
	return uploadImport(t.Context(), url, req, importRun{})
}

func assertUploadClean(t *testing.T, data, project string) {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(projectRoot(data, project), uploadPrefix+"*"))
	testassert.False(t, err != nil || len(matches) != 0, "upload staging remains: %v (%v)", matches, err)
}

func TestRemoteImportCommandUsesOnlyTheBoundServer(t *testing.T) {
	s, httpServer := openTest(t, FastTempDir(t), nil)
	defer s.Close()
	defer httpServer.Close()
	source := v1Board(t)
	var requests atomic.Int32
	transport := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		requests.Add(1)
		var dial net.Dialer
		return dial.DialContext(ctx, network, httpServer.Listener.Addr().String())
	}}
	defer transport.CloseIdleConnections()
	client.SetDefaultTransport(transport)
	t.Cleanup(func() { client.SetDefaultTransport(nil) })
	t.Chdir(FastTempDir(t))
	configPath := filepath.Join(FastTempDir(t), "config.json")
	testassert.NoErr(t, testassert.ErrOf(config.UpdateAt(configPath, func(cfg *config.Config) error {
		cfg.Server.URL = "http://boards.example.invalid"
		return nil
	})))

	t.Setenv("KANDER_CONFIG", configPath)
	prevTarget := importTarget
	importTarget = configuredImportTarget
	t.Cleanup(func() { importTarget = prevTarget })
	xdg := FastTempDir(t)
	t.Setenv("XDG_DATA_HOME", xdg)
	prev := importOpen
	importOpen = func(Options) (*Server, error) {
		t.Error("remote import attempted to open the local data directory")
		return nil, errors.New("unexpected local open")
	}
	t.Cleanup(func() { importOpen = prev })

	run := func(extra ...string) (int, string, string) {
		return commandtest.Capture(func() int {
			return commandtest.Run(NewImportCommand(), append([]string{"--project", "demo", "--from", source}, extra...)...)
		})
	}
	for _, value := range []string{"", filepath.Join(xdg, "explicit")} {
		code, stdout, stderr := run("--data=" + value)
		testassert.False(t, code != 2 || stdout != "" || requests.Load() != 0 || !strings.Contains(stderr, "--data"), "--data refusal: code=%d requests=%d stdout=%q stderr=%q", code, requests.Load(), stdout, stderr)
	}
	code, stdout, stderr := run()
	var out api.ImportResult
	if err := json.Unmarshal([]byte(stdout), &out); code != 0 || err != nil || out.Source != source || out.Tasks != 2 || out.Project.BoardPath != "" {
		t.Fatalf("remote import: code=%d, result=%+v, stdout=%q, stderr=%q, err=%v", code, out, stdout, stderr, err)
	}
	testassert.False(t, requests.Load() == 0 || !strings.Contains(stderr, config.Text("server.import_progress_upload", "0 B", formatImportBytes(scanImportTestTree(t, source).bytes))), "no request or progress: %d, %q", requests.Load(), stderr)

	entries, err := os.ReadDir(xdg)
	testassert.False(t, err != nil || len(entries) != 0, "remote import touched the local data directory: %v %v", entries, err)

	assertUploadClean(t, s.data, "demo")
}

func sameImportOutcome(t *testing.T, local, uploaded api.ImportResult) {
	t.Helper()
	local.Project, uploaded.Project = api.Project{}, api.Project{}
	testassert.DeepEq(t, local, uploaded, "local result differs from upload:\nlocal  %+v\nupload %+v", local, uploaded)
}

func TestUploadEmptyProjectMatchesLocalImportAndReplays(t *testing.T) {
	t.Parallel()
	source := v1Board(t)
	defaults := stripSize(t, source)
	closed := addClosedCard(t, source, "done", "history", true)
	dotFiles := map[string]string{"backlog/.gitkeep": "", ".gitignore": "/local-cache/\n", "done/.DS_Store": "historical Finder metadata"}

	for path, contents := range dotFiles {
		writeImportFixture(t, source, path, contents)
	}
	local, localHTTP := openTest(t, FastTempDir(t), nil)
	defer local.Close()
	defer localHTTP.Close()
	s, h := openTest(t, FastTempDir(t), nil)
	defer s.Close()
	defer h.Close()
	expected, err := local.Import("demo", "", source)
	testassert.NoErr(t, err)

	req := api.ImportRequest{Project: "demo", From: source}
	got, err := uploadTestBoard(t, h.URL, req)
	testassert.False(t, err != nil || got.Project.BoardPath != "" || !slices.Equal(got.DefaultedSize, defaults) || len(got.Warnings) != 1 || !slices.Contains(got.Warnings[0].TaskIDs, closed), "upload result: %+v %v", got, err)

	sameImportOutcome(t, expected, got)
	again, err := uploadTestBoard(t, h.URL, req)
	testassert.False(t, err != nil || !again.Existing, "repeated upload: %+v %v", again, err)

	got.Existing = true
	sameImportOutcome(t, got, again)
	p, err := s.project(got.Project.ID)
	testassert.NoErr(t, err)

	if view := loadProjectBoard(t, p); len(view.Entries) != 3 {
		t.Fatalf("imported entries = %d, want 3", len(view.Entries))
	}
	record, err := p.readImportRecord(got.Snapshot)
	testassert.False(t, err != nil || record.Source != source || record.Snapshot != got.Snapshot, "import record: %+v %v", record, err)

	assertUploadClean(t, s.data, "demo")
}

func TestUploadMergeMatchesLocalIncludingConflicts(t *testing.T) {
	t.Parallel()
	initial, conflict := newImportFixture(t, "conflict")
	same := addImportTask(t, initial, "same")
	source := filepath.Join(FastTempDir(t), "kanban")
	testassert.NoErr(t, os.CopyFS(source, os.DirFS(initial)))

	editSpec(t, source, "backlog", conflict, func(text string) string { return text + "\nchanged\n" })
	addImportTask(t, source, "new")
	local, localHTTP := openTest(t, FastTempDir(t), nil)
	defer local.Close()
	defer localHTTP.Close()
	s, h := openTest(t, FastTempDir(t), nil)
	defer s.Close()
	defer h.Close()
	importProject(t, local, initial)
	target, _ := importProject(t, s, initial)
	beforeDigest := projectSnapshotDigest(t, target)
	req := api.ImportRequest{Project: "demo", From: source}
	_, wantErr := local.Import("demo", "", source)
	_, gotErr := uploadTestBoard(t, h.URL, req)
	testassert.False(t, !api.IsCode(gotErr, api.CodeBoardRejected) || wantErr == nil || wantErr.Error() != gotErr.Error(), "conflict: local=%v upload=%v", wantErr, gotErr)
	testassert.Eq(t, projectSnapshotDigest(t, target), beforeDigest, "rejected upload changed the destination")

	req.SkipConflicts = true
	want, err := local.importV1Board(t.Context(), req, nil)
	testassert.NoErr(t, err)

	got, err := uploadTestBoard(t, h.URL, req)
	testassert.False(t, err != nil || !slices.Equal(got.ExistingTasks, []string{same}) || !slices.Equal(got.SkippedConflicts, []api.ImportConflict{{Kind: "task", ID: conflict}}) || got.AddedTasks != 1, "merge upload: %+v %v", got, err)

	sameImportOutcome(t, want, got)
	if _, found := readProjectDoc(t, target, conflict, "spec.md"); !found {
		t.Fatal("existing conflict task missing after skip-conflicts merge")
	}
	assertUploadClean(t, s.data, "demo")
}

type uploadResponseRecorder struct{ *httptest.ResponseRecorder }

func (*uploadResponseRecorder) SetReadDeadline(time.Time) error { return nil }

func uploadRequest(t *testing.T, url string, body io.Reader) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url+"/api/v1/projects/demo/import", body)
	testassert.NoErr(t, err)

	req.Header.Set("Content-Type", api.ImportUploadType)
	req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	return req
}

func packUpload(t *testing.T, manifest any, rest string) []byte {
	t.Helper()
	data, err := json.Marshal(manifest)
	testassert.NoErr(t, err)

	wire := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	wire = append(wire, data...)
	return append(wire, rest...)
}

func uploadFixtureManifest(path, contents string) api.ImportUploadManifest {
	sum := sha256.Sum256([]byte(contents))
	hash := sha256.New()
	hashImportEntry(hash, path, sum)
	return api.ImportUploadManifest{
		ImportRequest: api.ImportRequest{Project: "demo", From: `C:\Users\client\kanban`},
		Snapshot:      hex.EncodeToString(hash.Sum(nil)),
		Directories:   slices.Sorted(slices.Values(board.States)),
		Files:         []api.ImportUploadFile{{Path: path, Size: int64(len(contents)), SHA256: hex.EncodeToString(sum[:])}},
	}
}

func TestUploadRejectsInvalidArchivesWithoutPublishing(t *testing.T) {
	t.Parallel()
	s, h := openTest(t, FastTempDir(t), nil)
	defer s.Close()
	defer h.Close()

	type caseData struct {
		body    []byte
		code    string
		status  int
		limited func(*uploadLimits)
		message string
	}
	reject := func(manifest any, suffix string) caseData {
		return caseData{body: packUpload(t, manifest, suffix), code: api.CodeBoardRejected, status: http.StatusUnprocessableEntity}
	}
	const marker = api.ImportUploadComplete
	m := uploadFixtureManifest("backlog/fixture.md", "abc")
	const journal = `{"schema":1,"id":"example","phase":"prepared"}`
	badJournal := uploadFixtureManifest(".kander/operations/committed/example.json", journal)
	badJournal.Directories = append(badJournal.Directories, ".kander", ".kander/operations", ".kander/operations/committed")
	slices.Sort(badJournal.Directories)
	badSnapshot := m
	badSnapshot.Snapshot = strings.Repeat("a", 64)
	badSize := uploadFixtureManifest("backlog/fixture.md", "abc")
	badSize.Files[0].Size--
	repeated := m
	repeated.Files = append(slices.Clone(m.Files), m.Files[0])
	cases := map[string]caseData{
		"unrecovered journal": reject(badJournal, journal+marker),
		"snapshot":            reject(badSnapshot, "abc"+marker),
		"size mismatch":       reject(badSize, "abc"+marker),
		"body digest":         reject(m, "abd"+marker),
		"missing marker":      reject(m, "abc"),
		"truncated payload":   reject(m, "a"),
		"trailing bytes":      reject(m, "abc"+marker+"x"),
		"duplicate":           reject(repeated, "abcabc"+marker),
		"link metadata":       reject(map[string]any{"project": "demo", "files": []map[string]any{{"path": "backlog/regular.md", "type": "symlink"}}}, marker),
		"special entry":       reject(map[string]any{"project": "demo", "files": []map[string]any{{"path": "backlog/regular.md", "type": "directory"}}}, marker),
	}
	for _, rel := range []string{"/absolute", "backlog/../outside", "backlog/./fixture", "backlog//fixture", `backlog\fixture.md`, "backlog/fixture:stream", "backlog/fixture."} {
		cases[rel] = reject(uploadFixtureManifest(rel, "abc"), "abc"+marker)
	}
	manifestBytes, err := json.Marshal(m)
	testassert.NoErr(t, err)

	dirs := len(m.Directories)
	for name, limit := range map[string]struct {
		set     func(*uploadLimits)
		message string
	}{
		"files":          {func(l *uploadLimits) { l.files = 0 }, "the files limit: declared 1, limit 0"},
		"directories":    {func(l *uploadLimits) { l.dirs = dirs - 1 }, fmt.Sprintf("the directories limit: declared %d, limit %d", dirs, dirs-1)},
		"total bytes":    {func(l *uploadLimits) { l.bytes = 2 }, "the total bytes limit: declared 3, limit 2"},
		"file bytes":     {func(l *uploadLimits) { l.fileBytes = 2 }, "the file bytes limit: declared 3, limit 2"},
		"manifest bytes": {func(l *uploadLimits) { l.manifest = 3 }, fmt.Sprintf("the manifest bytes limit: declared %d, limit 3", len(manifestBytes))},
	} {
		cases[name] = caseData{body: packUpload(t, m, "abc"+marker), code: api.CodeInvalidRequest, status: http.StatusRequestEntityTooLarge, limited: limit.set, message: "board upload exceeds " + limit.message}
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			request := uploadRequest(t, h.URL, bytes.NewReader(tc.body))
			out := &uploadResponseRecorder{httptest.NewRecorder()}
			if tc.limited != nil {
				limits := defaultUploadLimits()
				tc.limited(&limits)
				s.handleImportUpload(out, request, "demo", limits)
			} else {
				s.Handler().ServeHTTP(out, request)
			}
			testassert.False(t, out.Code != tc.status || !containsErrorCode(out.ResponseRecorder, tc.code) || strings.Contains(out.Body.String(), s.data) || !strings.Contains(out.Body.String(), tc.message), "upload refusal = %d %s", out.Code, out.Body)

			expectCode(t, testassert.ErrOf(s.projectByName("demo")), api.CodeNotFound)

			assertUploadClean(t, s.data, "demo")
		})
	}
}

func TestUploadRouteIsAReadyAuthorizedDomainRoute(t *testing.T) {
	t.Parallel()
	var log bytes.Buffer
	var scopes []Request
	s, err := Open(Options{DataDir: FastTempDir(t), Logger: slog.New(slog.NewJSONHandler(&log, nil)), Hooks: Hooks{
		Authorize: func(_ context.Context, scope Request) error { scopes = append(scopes, scope); return nil },
	}})
	testassert.NoErr(t, err)

	defer s.Close()
	m := uploadFixtureManifest("backlog/fixture.md", "private-text")
	payload := packUpload(t, m, "private-text-bad")
	for _, tc := range []struct {
		protocol string
		ready    bool
		status   int
	}{
		{"", true, http.StatusPreconditionFailed},
		{strconv.Itoa(api.ProtocolVersion), false, http.StatusServiceUnavailable},
		{strconv.Itoa(api.ProtocolVersion), true, http.StatusUnprocessableEntity},
	} {
		s.ready.Store(tc.ready)
		r := uploadRequest(t, "http://server", bytes.NewReader(payload))
		r.Header.Set(api.HeaderProtocol, tc.protocol)
		out := &uploadResponseRecorder{httptest.NewRecorder()}
		s.Handler().ServeHTTP(out, r)
		testassert.False(t, out.Code != tc.status || strings.Contains(out.Body.String(), "private-text"), "status=%d body=%s", out.Code, out.Body)
	}
	testassert.False(t, len(scopes) != 1 || scopes[0].Project != "demo" || scopes[0].ProjectID != api.ProjectID("demo"), "authorization scopes: %+v", scopes)
	testassert.False(t, strings.Count(log.String(), `"path":"/api/v1/projects/demo/import"`) != 3 || strings.Contains(log.String(), "private-text"), "unexpected access log: %s", log.String())
}

func TestUploadValidationRefusalDoesNotExposeBoardContent(t *testing.T) {
	t.Parallel()
	source := v1Board(t)
	snap, err := board.ReadV1Directory(t.Context(), source, nil)
	testassert.NoErr(t, err)

	for id, card := range snap.Cards {
		if card.State == "working" {
			editSpec(t, source, card.State, id, func(text string) string {
				return strings.Replace(text, "- RESULT:", "- INTEGRATION_TARGET: private-invalid-target!\n- RESULT:", 1)
			})
		}
	}
	var log bytes.Buffer
	s, err := Open(Options{DataDir: FastTempDir(t), Logger: slog.New(slog.NewJSONHandler(&log, nil))})
	testassert.NoErr(t, err)

	defer s.Close()
	h := httptest.NewServer(s.Handler())
	defer h.Close()
	_, err = uploadTestBoard(t, h.URL, api.ImportRequest{Project: "demo", From: source})
	testassert.False(t, !api.IsCode(err, api.CodeBoardRejected) || !strings.Contains(err.Error(), quotedPath(source)) || strings.Contains(err.Error(), s.data) || strings.Contains(err.Error(), "private-invalid-target"), "validation refusal: %v", err)

	h.Close()
	testassert.NotContains(t, log.String(), "private-invalid-target", "source text in server logs")

	assertUploadClean(t, s.data, "demo")
	if _, err := os.Stat(filepath.Join(projectRoot(s.data, "demo"), "board.import")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("merge staging after refusal: %v", err)
	}
}

func TestUploadDisconnectBeforeEOFDoesNotPublishAndCanRetry(t *testing.T) {
	t.Parallel()
	source := v1Board(t)
	s, err := Open(Options{DataDir: FastTempDir(t), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)

	defer s.Close()
	done := make(chan struct{}, 1)
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.Handler().ServeHTTP(w, r)
		done <- struct{}{}
	}))
	defer h.Close()
	var archive bytes.Buffer
	request := api.ImportRequest{Project: "demo", From: source}
	testassert.NoErr(t, writeBoardUpload(t.Context(), &archive, request, nil, nil))

	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	peer, _ := client.New(h.URL, "uploader")
	result := make(chan error, 1)
	go func() {
		_, err := peer.UploadImport(ctx, "demo", reader, nil, nil)
		result <- err
	}()
	testassert.NoErr(t, testassert.ErrOf(writer.Write(archive.Bytes())))

	deadline := time.Now().Add(5 * time.Second)
	for {
		matches, _ := filepath.Glob(filepath.Join(projectRoot(s.data, "demo"), uploadPrefix+"*"))
		if len(matches) != 0 {
			break
		}
		testassert.False(t, time.Now().After(deadline), "upload never entered staging")

		time.Sleep(time.Millisecond)
	}
	cancel()
	testassert.Err(t, waitFor(t, result, "upload cancellation"), "interrupted upload got a result")

	waitFor(t, done, "staging cleanup")
	expectCode(t, testassert.ErrOf(s.projectByName("demo")), api.CodeNotFound)

	assertUploadClean(t, s.data, "demo")
	if out, err := uploadTestBoard(t, h.URL, request); err != nil || out.Existing || out.Tasks != 2 {
		t.Fatalf("retry: %+v %v", out, err)
	}
	waitFor(t, done, "successful staging cleanup")
	assertUploadClean(t, s.data, "demo")
}

func TestServerStartupRemovesAbandonedUploads(t *testing.T) {
	t.Parallel()
	data := FastTempDir(t)
	testassert.NoErr(t, writeRegistryState(data, registry{}, true))
	stage := filepath.Join(projectRoot(data, "abandoned"), uploadPrefix+"crashed")
	testassert.NoErr(t, os.MkdirAll(stage, 0700))

	writeImportFixture(t, stage, "backlog/discard.md", "unfinished")
	s, h := openTest(t, data, nil)
	defer s.Close()
	defer h.Close()
	assertUploadClean(t, data, "abandoned")
	expectCode(t, testassert.ErrOf(s.projectByName("abandoned")), api.CodeNotFound)
}

func TestUploadOldServerReportsUpgrade(t *testing.T) {
	t.Parallel()
	source := v1Board(t)
	for _, status := range []int{http.StatusNotFound, http.StatusMethodNotAllowed} {
		h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			testassert.CheckEq(t, r.URL.Path, "/api/v1/projects/demo/import", "unexpected path %s", r.URL.Path)

			writeJSONResponse(w, status, api.Error{Code: api.CodeNotFound})
		}))
		_, err := uploadTestBoard(t, h.URL, api.ImportRequest{Project: "demo", From: source})
		h.Close()
		testassert.False(t, err == nil || err.Error() != config.Text("server.import_upload_unsupported", h.URL), "status %d: %v", status, err)
	}
}

func bareV1Source(t *testing.T) string {
	t.Helper()
	root := filepath.Join(FastTempDir(t), "bare-v1")
	for _, st := range board.States {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(root, st), 0o700))
	}
	spec := strings.Join([]string{
		"# Bare card",
		"",
		"- TYPE: chore",
		"- SIZE: small",
		"- DIFFICULTY: standard",
		"- RISK: low",
		"- SCALE: S",
		"- LANGUAGE: en",
		"- TASK_GROUP:",
		"- OWNER:",
		"- RESULT:",
		"",
		"## GOAL",
		"Verify zero-write snapshot acquisition.",
		"",
		"## EXPECTED_OUTCOME",
		"Source stays untouched.",
		"",
		"## ACCEPTANCE_CRITERIA",
		"- [ ] No .kander directory is created.",
		"",
		"## OUT_OF_SCOPE",
		"- None.",
		"",
		"## DISCUSSION",
		"",
		"## IMPLEMENTATION",
		"",
		"## SUMMARY",
		"",
	}, "\n")
	cardDir := filepath.Join(root, "backlog", "20261215-bare-card-task")
	testassert.NoErr(t, os.MkdirAll(cardDir, 0o700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(cardDir, "spec.md"), []byte(spec), 0o600))

	return root
}

func TestImportDoesNotModifyV1SourceAndRejectsPendingInSnapshot(t *testing.T) {
	t.Parallel()
	t.Run("uninitialized source never writes lock files", func(t *testing.T) {
		source := bareV1Source(t)
		pendingPath := filepath.Join(source, ".kander", "operations", "pending", "op-pending.json")
		testassert.NoErr(t, os.MkdirAll(filepath.Dir(pendingPath), 0o700))

		pendingBytes := []byte(`{"id":"op-pending","phase":"recording"}`)
		testassert.NoErr(t, os.WriteFile(pendingPath, pendingBytes, 0o600))

		locksDir := filepath.Join(source, ".kander", "locks")
		s, h := openTest(t, FastTempDir(t), nil)
		defer h.Close()
		defer s.Close()
		testassert.Err(t, testassert.ErrOf(s.Import("bare-local", "", source)), "local import with pending op must fail closed")

		if _, err := os.Stat(locksDir); !os.IsNotExist(err) {
			t.Fatalf("local import must not create .kander/locks on source: %v", err)
		}
		testassert.Err(t, testassert.ErrOf(uploadTestBoard(t, h.URL, api.ImportRequest{Project: "bare-upload", From: source})), "upload import with pending op must fail closed")

		if _, err := os.Stat(locksDir); !os.IsNotExist(err) {
			t.Fatalf("upload import must not create .kander/locks on source: %v", err)
		}
		testassert.NoErr(t, os.RemoveAll(filepath.Join(source, ".kander")))

		if res, err := s.Import("bare-clean-local", "", source); err != nil || res.Tasks != 1 {
			t.Fatalf("clean bare local import: %+v %v", res, err)
		}
		if _, err := os.Stat(filepath.Join(source, ".kander")); !os.IsNotExist(err) {
			t.Fatalf("clean local import created .kander on source: %v", err)
		}
		if res, err := uploadTestBoard(t, h.URL, api.ImportRequest{Project: "bare-clean-upload", From: source}); err != nil || res.Tasks != 1 {
			t.Fatalf("clean bare upload import: %+v %v", res, err)
		}
		if _, err := os.Stat(filepath.Join(source, ".kander")); !os.IsNotExist(err) {
			t.Fatalf("clean upload import created .kander on source: %v", err)
		}
	})

	for _, phase := range []string{"recording", "prepared"} {
		t.Run("barrier_after_precheck_"+phase, func(t *testing.T) {
			source := v1Board(t)
			lockPath := filepath.Join(source, ".kander", "locks", "board.lock")
			pendingPath := filepath.Join(source, ".kander", "operations", "pending", "op-late.json")
			pendingBytes := []byte(`{"id":"op-late","phase":"` + phase + `"}`)

			s, h := openTest(t, FastTempDir(t), nil)
			defer h.Close()
			defer s.Close()

			lockFile, err := fs.OpenExistingLockFile(source, lockPath)
			testassert.False(t, err != nil || lockFile == nil, "open board.lock: file=%v err=%v", lockFile, err)

			held, err := fs.LockExclusive(lockFile)
			if err != nil {
				_ = lockFile.Close()
				t.Fatal(err)
			}

			passedPrecheck := make(chan struct{})
			s.importFault = func(step string) error {
				if step == "recovered" {
					close(passedPrecheck)
				}
				return nil
			}
			localErr := make(chan error, 1)
			go func() {
				_, err := s.ImportWithProgress(t.Context(), "barrier-local", "", source, nil)
				localErr <- err
			}()
			<-passedPrecheck
			time.Sleep(30 * time.Millisecond)
			if err := os.MkdirAll(filepath.Dir(pendingPath), 0o700); err != nil {
				_ = held.Unlock()
				_ = lockFile.Close()
				t.Fatal(err)
			}
			if err := os.WriteFile(pendingPath, pendingBytes, 0o600); err != nil {
				_ = held.Unlock()
				_ = lockFile.Close()
				t.Fatal(err)
			}
			if err := held.Unlock(); err != nil {
				_ = lockFile.Close()
				t.Fatal(err)
			}
			_ = lockFile.Close()
			s.importFault = nil
			testassert.Err(t, <-localErr, "local import must reject %s pending op appearing after precheck", phase)

			if raw, err := os.ReadFile(pendingPath); err != nil || !bytes.Equal(raw, pendingBytes) {
				t.Fatalf("local import mutated pending op: err=%v raw=%q", err, raw)
			}
			testassert.NoErr(t, os.Remove(pendingPath))

			lockFile2, err := fs.OpenExistingLockFile(source, lockPath)
			testassert.False(t, err != nil || lockFile2 == nil, "reopen board.lock: file=%v err=%v", lockFile2, err)

			held2, err := fs.LockExclusive(lockFile2)
			if err != nil {
				_ = lockFile2.Close()
				t.Fatal(err)
			}
			uploadLocked := make(chan struct{})
			uploadErr := make(chan error, 1)
			go func() {
				var buf bytes.Buffer
				uploadErr <- writeBoardUpload(t.Context(), &buf, api.ImportRequest{Project: "barrier-upload", From: source}, nil, func(p api.ImportProgress) {
					if p.Phase == api.ImportPhaseLock {
						select {
						case <-uploadLocked:
						default:
							close(uploadLocked)
						}
					}
				})
			}()
			<-uploadLocked
			time.Sleep(30 * time.Millisecond)
			if err := os.WriteFile(pendingPath, pendingBytes, 0o600); err != nil {
				_ = held2.Unlock()
				_ = lockFile2.Close()
				t.Fatal(err)
			}
			if err := held2.Unlock(); err != nil {
				_ = lockFile2.Close()
				t.Fatal(err)
			}
			_ = lockFile2.Close()
			testassert.Err(t, <-uploadErr, "upload import must reject %s pending op appearing after lock phase began", phase)

			if raw, err := os.ReadFile(pendingPath); err != nil || !bytes.Equal(raw, pendingBytes) {
				t.Fatalf("upload import mutated pending op: err=%v raw=%q", err, raw)
			}
		})
	}
}

func TestImportRejectionDoesNotPersistProjectOrBinding(t *testing.T) {
	t.Parallel()
	t.Run("new_project_local_and_loopback", func(t *testing.T) {
		source := v1Board(t)
		pendingPath := filepath.Join(source, ".kander", "operations", "pending", "op-block.json")
		testassert.NoErr(t, os.MkdirAll(filepath.Dir(pendingPath), 0o700))
		testassert.NoErr(t, os.WriteFile(pendingPath, []byte(`{"id":"op-block","phase":"recording"}`), 0o600))

		s, h := openTest(t, FastTempDir(t), nil)
		defer h.Close()
		defer s.Close()
		testassert.Err(t, testassert.ErrOf(s.Import("new-local", "git@example.invalid:first.git", source)), "expected pending source rejection for new local project")

		expectCode(t, testassert.ErrOf(s.projectByName("new-local")), api.CodeNotFound)

		if projects, err := readRegistry(s.data); err != nil || len(projects) != 0 {
			t.Fatalf("rejected import wrote projects.json: %+v err=%v", projects, err)
		}
		testassert.Err(t, testassert.ErrOf(onlineImport(t, s, h.URL, api.ImportRequest{Project: "new-loopback", Remote: "git@example.invalid:first.git", From: source})), "expected pending source rejection for loopback import")

		expectCode(t, testassert.ErrOf(s.projectByName("new-loopback")), api.CodeNotFound)
		testassert.NoErr(t, os.Remove(pendingPath))

		res, err := s.Import("new-local", "git@example.invalid:second.git", source)
		testassert.False(t, err != nil || res.Project.Remote != "git@example.invalid:second.git" || res.Tasks != 2, "retry with different origin after fixing source must succeed: %+v err=%v", res, err)
	})

	t.Run("existing_unbound_project_keeps_unbound_remote", func(t *testing.T) {
		source := v1Board(t)
		pendingPath := filepath.Join(source, ".kander", "operations", "pending", "op-block.json")
		testassert.NoErr(t, os.MkdirAll(filepath.Dir(pendingPath), 0o700))
		testassert.NoErr(t, os.WriteFile(pendingPath, []byte(`{"id":"op-block","phase":"prepared"}`), 0o600))

		s, h := openTest(t, FastTempDir(t), nil)
		defer h.Close()
		defer s.Close()
		testassert.NoErr(t, testassert.ErrOf3(s.register(api.RegisterProject{Name: "unbound"})))
		testassert.Err(t, testassert.ErrOf(s.Import("unbound", "git@example.invalid:first.git", source)), "expected pending source rejection for existing unbound project")

		info, err := s.projectByName("unbound")
		testassert.False(t, err != nil || info.Remote != "", "rejected import persisted first binding: info=%+v err=%v", info, err)
		testassert.NoErr(t, os.Remove(pendingPath))

		res, err := s.Import("unbound", "git@example.invalid:second.git", source)
		testassert.False(t, err != nil || res.Project.Remote != "git@example.invalid:second.git" || res.Tasks != 2, "retry with different origin on unbound project must succeed: %+v err=%v", res, err)
	})
}
