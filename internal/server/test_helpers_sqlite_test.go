package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
)

func quietIndexLogger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(io.Discard, nil))
}

func containsErrorCode(w *httptest.ResponseRecorder, code string) bool {
	var e api.Error
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		return false
	}
	return e.Code == code
}

func openCreationServer(t *testing.T, dir string, now func() time.Time) (*Server, *httptest.Server, *client.Project) {
	t.Helper()
	srv, err := Open(Options{DataDir: dir, Now: now, Logger: quietIndexLogger()})
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(srv.Handler())
	c, err := client.New(httpServer.URL, "creation-test")
	if err != nil {
		httpServer.Close()
		_ = srv.Close()
		t.Fatal(err)
	}
	c.Backoff = time.Millisecond
	info, err := c.Register(t.Context(), "demo", "")
	if err != nil {
		httpServer.Close()
		_ = srv.Close()
		t.Fatal(err)
	}
	return srv, httpServer, c.Project(info.ID)
}

func gcProject(t *testing.T, f *gcFixture, name string) *project {
	t.Helper()
	info, err := f.s.projectByName(name)
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.s.project(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func gcArchivedCard(t *testing.T, p *client.Project, slug, group string) string {
	t.Helper()
	task := gcTodoTask(t, p, slug, group)
	if _, err := p.Move(t.Context(), "", task.TaskID, api.Move{State: "archived", Result: "cancelled", Reason: "test", Decision: "user"}, nil); err != nil {
		t.Fatal(err)
	}
	return task.TaskID
}

func (s *Server) IndexDifferentialHandler(*testing.T) http.Handler {
	return s.Handler()
}

func (s *Server) ReconcileIndexForSeed(string) error {
	return nil
}

func (p *project) checkIndex(context.Context) error {
	return nil
}

func scanTree(root string, count func(done, total int, bytes int64)) (treeScan, error) {
	return scanImportTree(context.Background(), root, count, false)
}

func requestOnce(t *testing.T, h http.Handler, method, path, clientID string, body any) (int, []byte) {
	t.Helper()
	var r io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r = bytes.NewReader(raw)
	}
	req := httptest.NewRequestWithContext(t.Context(), method, path, r)
	req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if clientID != "" {
		req.Header.Set(api.HeaderClientID, clientID)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w.Code, w.Body.Bytes()
}

type indexTestClock struct {
	seconds atomic.Int64
}

func (c *indexTestClock) now() time.Time {
	return time.Unix(c.seconds.Load(), 0).UTC()
}

func (c *indexTestClock) advance(d time.Duration) {
	c.seconds.Add(int64(d / time.Second))
}

func configuredImportTarget() (string, error) {
	cfg, err := config.Load(true)
	if err != nil {
		return "", err
	}
	return config.ServerURL(cfg), nil
}

func loadProjectBoard(t *testing.T, p *project) board.Board {
	t.Helper()
	var view board.Board
	if err := p.readTx(t.Context(), func(r *board.ReadTx) error {
		var err error
		view, err = r.BoardView()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return view
}

func projectSnapshotDigest(t *testing.T, p *project) string {
	t.Helper()
	var digest string
	if err := p.readTx(t.Context(), func(r *board.ReadTx) error {
		var err error
		digest, err = r.SnapshotDigest()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return digest
}

func readProjectDoc(t *testing.T, p *project, taskID, docPath string) ([]byte, bool) {
	t.Helper()
	var data []byte
	var found bool
	if err := p.readTx(t.Context(), func(r *board.ReadTx) error {
		var err error
		data, found, err = r.ReadDocument(taskID, docPath)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return data, found
}

func idleCardDir(t *testing.T, source string) string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(source, "backlog", "*"))
	if err != nil || len(matches) == 0 {
		t.Fatalf("backlog card in %s: %v %v", source, matches, err)
	}
	return "backlog/" + filepath.Base(matches[0])
}

func openRecoveryTest(t *testing.T, logger *slog.Logger) (*Server, *httptest.Server, *indexTestClock) {
	t.Helper()
	clock := &indexTestClock{}
	clock.seconds.Store(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC).Unix())
	s, err := Open(Options{DataDir: t.TempDir(), Now: clock.now, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s.Handler())
	t.Cleanup(func() { h.Close(); _ = s.Close() })
	return s, h, clock
}

func writeSQLitePendingReceipt(t *testing.T, p *project, at receiptAt, r receipt) {
	t.Helper()
	if err := p.writeTx(t.Context(), func(tx *board.Tx) error {
		return p.writeReceiptTx(tx, at, r)
	}); err != nil {
		t.Fatal(err)
	}
}

func makeTempFileOrDir(path string) error {
	return os.MkdirAll(path, 0o700)
}
