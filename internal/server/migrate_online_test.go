package server

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

func onlineImport(t *testing.T, s *Server, url string, req api.ImportRequest) (api.ImportResult, error) {
	t.Helper()
	c, err := client.New(url, "host-admin")
	testassert.NoErr(t, err)

	return c.Import(t.Context(), s.adminToken, req)
}

func pauseImport(t *testing.T, s *Server, step string) (reached <-chan struct{}, release func()) {
	t.Helper()
	at, gate := make(chan struct{}), make(chan struct{})
	released := false
	release = func() {
		if !released {
			released = true
			close(gate)
		}
	}
	fired := false
	s.importFault = func(current string) error {
		if current == step && !fired {
			fired = true
			close(at)
			<-gate
		}
		return nil
	}
	return at, release
}

func waitFor[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not happen", what)
		panic("unreachable")
	}
}

func rawRead(t *testing.T, method, url string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, nil)
	testassert.NoErr(t, err)

	req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Error(err)
		return 0
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestOnlineImportKeepsOtherProjectsServing(t *testing.T) {
	t.Parallel()
	source := v1Board(t)
	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	c, _ := client.New(h.URL, "host-a")
	demo, err := c.Register(t.Context(), "demo", "")
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(c.Project(demo.ID).NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "already-there", Title: "Already there", Language: "en"})))

	other, err := c.Register(t.Context(), "other", "")
	testassert.NoErr(t, err)

	reached, release := pauseImport(t, s, "copied")

	defer release()
	done := make(chan error, 1)
	var result api.ImportResult
	go func() {
		var err error
		result, err = onlineImport(t, s, h.URL, api.ImportRequest{Project: "demo", From: source})
		done <- err
	}()
	waitFor(t, reached, "import copy")
	served := make(chan error, 1)
	go func() {
		p := c.Project(other.ID)
		if _, err := p.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "side", Title: "Side", Language: "en"}); err != nil {
			served <- err
			return
		}
		list, err := p.List(t.Context(), "")
		if err == nil && len(list.Tasks) != 1 {
			err = errors.New("other project lost its task")
		}
		served <- err
	}()
	testassert.NoErr(t, waitFor(t, served, "other project requests"), "other project during import")

	release()
	testassert.NoErr(t, waitFor(t, done, "online import"))
	testassert.False(t, result.Tasks != 2 || result.AddedTasks != 2 || result.Existing || result.Source != source || result.Project.Name != "demo", "result=%+v", result)
	testassert.True(t, s.ready.Load(), "server left the ready state")

	list, err := c.Project(result.Project.ID).List(t.Context(), "")
	testassert.False(t, err != nil || len(list.Tasks) != 3, "imported tasks: %+v %v", list.Tasks, err)
}

func TestOnlineImportReadsWaitForPublicationAndEventsReset(t *testing.T) {
	t.Parallel()
	source := v1Board(t)
	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	c, _ := client.New(h.URL, "host-a")
	info, err := c.Register(t.Context(), "demo", "")
	testassert.NoErr(t, err)

	p := c.Project(info.ID)
	testassert.NoErr(t, testassert.ErrOf(p.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "original", Title: "Original", Language: "en"})))

	before, err := p.List(t.Context(), "")
	testassert.False(t, err != nil || len(before.Tasks) != 1, "non-empty project: %+v %v", before, err)

	polled := make(chan api.EventPage, 1)
	go func() {
		page, _ := p.Events(t.Context(), before.Cursor, 50*time.Second)
		polled <- page
	}()

	time.Sleep(200 * time.Millisecond)
	reached, release := pauseImport(t, s, "prepared")
	defer release()
	done := make(chan error, 1)
	go func() {
		_, err := onlineImport(t, s, h.URL, api.ImportRequest{Project: "demo", From: source})
		done <- err
	}()
	waitFor(t, reached, "publication window")
	project, err := s.project(info.ID)
	testassert.NoErr(t, err)

	read := make(chan api.TaskList, 1)
	go func() {
		list, _ := p.List(t.Context(), "")
		read <- list
	}()
	tasks := h.URL + "/api/v1/projects/" + info.ID + "/tasks"
	head, document := make(chan int, 1), make(chan int, 1)
	go func() { head <- rawRead(t, http.MethodHead, tasks) }()
	go func() { document <- rawRead(t, http.MethodGet, tasks+"/20261116-demo-task/documents/events") }()
	select {
	case list := <-read:
		t.Fatalf("a read returned inside the publication window: %+v", list)
	case status := <-head:
		t.Fatalf("a HEAD returned inside the publication window: %d", status)
	case status := <-document:
		t.Fatalf("a document named events returned inside the publication window: %d", status)
	case <-time.After(200 * time.Millisecond):
	}
	published := time.Now()
	release()
	testassert.NoErr(t, waitFor(t, done, "online import"))

	if list := waitFor(t, read, "queued read"); len(list.Tasks) != 3 {
		t.Fatalf("queued read: %+v", list)
	}
	testassert.NoErr(t, project.checkIndex(t.Context()), "index after online import")

	if status := waitFor(t, head, "queued HEAD"); status != http.StatusOK {
		t.Fatalf("queued HEAD: %d", status)
	}
	waitFor(t, document, "queued document read")
	if page := waitFor(t, polled, "long poll"); !page.Reset || time.Since(published) > 5*time.Second {
		t.Fatalf("long poll must answer reset at publication: %+v after %s", page, time.Since(published))
	}
	if page, err := p.Events(t.Context(), before.Cursor, 0); err != nil || !page.Reset {
		t.Fatalf("an old cursor must read reset: %+v %v", page, err)
	}
}

func TestOnlineImportFailureRollsBackAndKeepsProjectServing(t *testing.T) {
	t.Parallel()
	source := v1Board(t)
	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	failed := false
	s.importFault = func(step string) error {
		if step == "prepared" && !failed {
			failed = true
			return errors.New("publication step failed")
		}
		return nil
	}
	testassert.Err(t, testassert.ErrOf(onlineImport(t, s, h.URL, api.ImportRequest{Project: "demo", From: source})), "the failure must still be reported")

	again, err := onlineImport(t, s, h.URL, api.ImportRequest{Project: "demo", From: source})
	testassert.False(t, err != nil || again.Existing || again.Tasks != 2, "retry after rollback: %+v %v", again, err)
}

func TestImportRecognizesMultipleSnapshotReceiptsInSQLite(t *testing.T) {
	t.Parallel()
	source := v1Board(t)
	s, err := Open(Options{DataDir: FastTempDir(t)})
	testassert.NoErr(t, err)

	defer s.Close()
	first, err := s.Import("demo", "", source)
	testassert.NoErr(t, err)

	moved := filepath.Join(FastTempDir(t), "kanban")
	testassert.NoErr(t, os.CopyFS(moved, os.DirFS(source)))

	v1NewTask(t, moved, "chore", "later", "Later", "en", false)
	second, err := s.Import("demo", "", moved)
	testassert.False(t, err != nil || second.AddedTasks != 1 || second.Snapshot == first.Snapshot, "changed snapshot: %+v %v", second, err)

	otherPath := filepath.Join(FastTempDir(t), "kanban")
	testassert.NoErr(t, os.CopyFS(otherPath, os.DirFS(source)))

	again, err := s.Import("demo", "", otherPath)
	testassert.False(t, err != nil || !again.Existing || again.Source != otherPath || again.Snapshot != first.Snapshot, "earlier snapshot elsewhere: %+v %v", again, err)
}

func TestImportAfterAnEmptyBoardImportKeepsTheFullFlow(t *testing.T) {
	t.Parallel()
	empty := filepath.Join(FastTempDir(t), "kanban")
	v1InitDir(t, empty)
	s, err := Open(Options{DataDir: FastTempDir(t)})
	testassert.NoErr(t, err)

	defer s.Close()
	if result, err := s.Import("demo", "", empty); err != nil || result.Tasks != 0 {
		t.Fatalf("empty import: %+v %v", result, err)
	}
	source := v1Board(t)
	result, err := s.Import("demo", "", source)
	testassert.False(t, err != nil || result.Existing || result.Tasks != 2 || result.Source != source, "second import: %+v %v", result, err)
}

func TestImportRouteAuthenticationAndHandshake(t *testing.T) {
	t.Parallel()
	var log bytes.Buffer
	s, err := Open(Options{DataDir: FastTempDir(t), Logger: slog.New(slog.NewJSONHandler(&log, nil))})
	testassert.NoErr(t, err)

	defer s.Close()
	handler := s.Handler()
	send := func(peer, token, protocol, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/server/import", strings.NewReader(body))
		req.RemoteAddr = peer
		req.Header.Set(api.HeaderAdminToken, token)
		if protocol != "" {
			req.Header.Set(api.HeaderProtocol, protocol)
		}
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		return out
	}
	protocol := strconv.Itoa(api.ProtocolVersion)
	body := `{"project":"demo","from":"` + filepath.ToSlash(FastTempDir(t)) + `"}`
	for _, tc := range []struct{ peer, token string }{{"192.0.2.1:4567", s.adminToken}, {"127.0.0.1:4567", ""}, {"127.0.0.1:4567", strings.Repeat("a", 64)}} {
		out := send(tc.peer, tc.token, protocol, body)
		testassert.False(t, out.Code != http.StatusForbidden || strings.Contains(out.Body.String(), s.adminToken), "refusal %s=%d %s", tc.peer, out.Code, out.Body.String())
	}
	if out := send("127.0.0.1:4567", s.adminToken, "", body); out.Code != http.StatusPreconditionFailed || !strings.Contains(out.Body.String(), api.CodeProtocolIncompatible) {
		t.Fatalf("handshake=%d %s", out.Code, out.Body.String())
	}
	if out := send("127.0.0.1:4567", s.adminToken, protocol, `{"project":"demo","from":"kanban"}`); out.Code != http.StatusBadRequest {
		t.Fatalf("relative source=%d %s", out.Code, out.Body.String())
	}
	testassert.NotContains(t, log.String(), s.adminToken, "token logged")
	testassert.Err(t, testassert.ErrOf(s.projectByName("demo")), "a refused import registered a project")
}

func TestImportCommandUsesTheServingInstance(t *testing.T) {
	t.Parallel()
	source := v1Board(t)
	dir := FastTempDir(t)
	s, h := openTest(t, dir, nil)
	defer h.Close()
	defer s.Close()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	result, _, err := importBoard(t.Context(), h.URL, dir, api.ImportRequest{Project: "demo", From: source}, importRun{logger: logger})
	testassert.False(t, err != nil || result.Tasks != 2 || result.Source != source, "online command: %+v %v", result, err)
	testassert.NoErr(t, testassert.ErrOf(s.projectByName("demo")), "the serving instance did not import")
}

func TestImportCommandExplainsWhyItCannotImportOnline(t *testing.T) {
	source := v1Board(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	locked := FastTempDir(t)
	holder, err := Open(Options{DataDir: locked})
	testassert.NoErr(t, err)

	defer holder.Close()

	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	if _, _, err := importBoard(t.Context(), closed.URL, locked, api.ImportRequest{Project: "demo", From: source}, importRun{logger: logger}); err == nil || !strings.Contains(err.Error(), locked) || !strings.Contains(err.Error(), closed.URL) {
		t.Fatalf("no server: %v", err)
	}

	const remote = "http://example.invalid:7878"
	if _, _, err := importBoard(t.Context(), remote, locked, api.ImportRequest{Project: "demo", From: source}, importRun{logger: logger}); err == nil || !strings.Contains(err.Error(), remote) {
		t.Fatalf("non-loopback local control: %v", err)
	}

	serving, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer serving.Close()
	if _, _, err := importBoard(t.Context(), h.URL, locked, api.ImportRequest{Project: "demo", From: source}, importRun{logger: logger}); err == nil || !strings.Contains(err.Error(), locked) || !strings.Contains(err.Error(), serving.data) {
		t.Fatalf("other data directory: %v", err)
	}
	testassert.Err(t, testassert.ErrOf(serving.projectByName("demo")), "a mismatched server imported")

	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/server" {
			writeJSONResponse(w, http.StatusOK, api.ServerInfo{DataDir: locked})
			return
		}
		http.NotFound(w, r)
	}))
	defer old.Close()
	if _, _, err := importBoard(t.Context(), old.URL, locked, api.ImportRequest{Project: "demo", From: source}, importRun{logger: logger}); err == nil || !strings.Contains(err.Error(), "restart") {
		t.Fatalf("old server: %v", err)
	}
}

func useImportTarget(t *testing.T, url string) {
	t.Helper()
	previous := importTarget
	importTarget = func() (string, error) { return url, nil }
	t.Cleanup(func() { importTarget = previous })
}

func TestImportSourceLocation(t *testing.T) {
	t.Setenv(board.EnvBoardDir, "")
	repo := FastTempDir(t)
	if out, err := exec.Command("git", "-C", repo, "init", "-q").CombinedOutput(); err != nil {
		t.Skipf("git unavailable: %v %s", err, out)
	}
	kanban := filepath.Join(repo, "kanban")
	v1InitDir(t, kanban)
	sub := filepath.Join(repo, "nested", "dir")
	testassert.NoErr(t, os.MkdirAll(sub, 0o700))

	want, err := filepath.EvalSymlinks(kanban)
	testassert.NoErr(t, err)

	for _, cwd := range []string{repo, sub} {
		t.Chdir(cwd)
		got, err := importSource("")
		testassert.NoErr(t, err, "%s: %v", cwd, err)

		if resolved, _ := filepath.EvalSymlinks(got); resolved != want {
			t.Fatalf("%s: located %s, want %s", cwd, got, want)
		}
	}
	t.Chdir(sub)
	if got, err := importSource("../../kanban"); err != nil || !filepath.IsAbs(got) {
		t.Fatalf("relative --from: %s %v", got, err)
	}

	explicit := filepath.Join(FastTempDir(t), "kanban")
	v1InitDir(t, explicit)
	t.Setenv(board.EnvBoardDir, explicit)
	if got, err := importSource(""); err != nil || got != explicit {
		t.Fatalf("KANBAN_DIR: %s %v", got, err)
	}
	missing := filepath.Join(FastTempDir(t), "missing")
	t.Setenv(board.EnvBoardDir, missing)
	if _, err := importSource(""); err == nil || !strings.Contains(err.Error(), missing) || !strings.Contains(err.Error(), "--from") {
		t.Fatalf("missing KANBAN_DIR: %v", err)
	}

	t.Setenv(board.EnvBoardDir, "")
	t.Chdir(FastTempDir(t))
	if _, err := importSource(""); err == nil || !strings.Contains(err.Error(), "--from") {
		t.Fatalf("no board anywhere: %v", err)
	}
}

func TestDocumentReplayDuringOnlineImport(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"success", "shutdown"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			closing := mode == "shutdown"
			s, err := Open(Options{DataDir: FastTempDir(t), Logger: quietIndexLogger()})
			testassert.NoErr(t, err)

			defer s.Close()
			contended := make(chan struct{}, 1)
			publishing := make(chan struct{})
			s.documentLockWait = func() {
				select {
				case <-publishing:
					contended <- struct{}{}
				default:
				}
			}
			h := httptest.NewServer(s.Handler())
			defer h.Close()
			c, err := client.New(h.URL, "host-a")
			testassert.NoErr(t, err)

			c.Retries = 0
			info, err := c.Register(ctx, "demo", "")
			testassert.NoErr(t, err)

			p := c.Project(info.ID)
			task, err := p.NewTask(ctx, "", api.NewTask{Type: "feature", Slug: "receipt", Title: "Receipt", Language: "en"})
			testassert.NoErr(t, err)

			doc := api.Document{Path: "spec.md", Text: task.Text, ExpectedRevision: task.Revision}
			put := func() (api.Task, error) { return p.PutDocument(ctx, "original", task.TaskID, doc, nil) }
			first, err := put()
			testassert.NoErr(t, err)

			source := v1Board(t)
			paused, release := pauseImport(t, s, "prepared")
			defer release()
			imported := make(chan error, 1)
			go func() {
				_, err := c.Import(ctx, s.adminToken, api.ImportRequest{Project: "demo", From: source})
				imported <- err
			}()
			waitFor(t, paused, "publication with durable intent")
			close(publishing)

			type reply struct {
				task api.Task
				err  error
			}
			done := make(chan reply, 1)
			go func() {
				result, err := put()
				done <- reply{result, err}
			}()
			waitFor(t, contended, "PUT contending for the import lock")
			if closing {
				go func() { _ = s.Close() }()
				waitFor(t, s.shutdown.Done(), "shutdown while import holds the lock")
				late := make(chan error, 1)
				go func() { _, err := put(); late <- err }()
				requireImportUnavailable(t, waitFor(t, late, "new PUT during shutdown"))
			}

			select {
			case r := <-done:
				t.Fatalf("retry returned before settlement: %v", r.err)
			default:
			}
			release()
			if err := waitFor(t, imported, "import completion"); (err != nil) != closing {
				t.Fatalf("import error = %v, closing = %v", err, closing)
			}

			got := waitFor(t, done, "queued PUT")
			if closing {
				requireImportUnavailable(t, got.err)
			} else {
				testassert.False(t, got.err != nil || got.task.Revision != first.Revision || got.task.Text != first.Text, "want original revision %d, got %d, err=%v", first.Revision, got.task.Revision, got.err)
			}
		})
	}
}

func requireImportUnavailable(t *testing.T, err error) {
	t.Helper()
	var failure *api.Error
	testassert.False(t, !errors.As(err, &failure) || failure.Code != api.CodeNotReady || failure.Status != http.StatusServiceUnavailable, "want 503 not_ready, got %v", err)
}
