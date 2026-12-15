package server_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/server"
)

type remarkLog struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (l *remarkLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buffer.Write(p)
}

type loggedRemark struct {
	Level string `json:"level"`
	Msg   string `json:"msg"`
	Code  string `json:"code"`
	Text  string `json:"text"`
}

func (l *remarkLog) remarks(t *testing.T) []loggedRemark {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	var records []loggedRemark
	for line := range strings.SplitSeq(l.buffer.String(), "\n") {
		if line == "" {
			continue
		}
		var r loggedRemark
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("decode log entry: %v", err)
		}
		if r.Msg == "board remark" {
			records = append(records, r)
		}
	}
	return records
}

func TestEmbeddedBoardRemarksAreScopedToTheInstance(t *testing.T) {
	var fallback []string
	old := board.Remark
	board.Remark = func(code, _ string) { fallback = append(fallback, code) }
	t.Cleanup(func() { board.Remark = old })

	aLog, bLog := &remarkLog{}, &remarkLog{}
	aOpts := server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewJSONHandler(aLog, nil))}
	a := openEmbedded(t, aOpts)
	b := openEmbedded(t, server.Options{Logger: slog.New(slog.NewJSONHandler(bLog, nil))})
	const registration = `{"name":"logged"}`
	p := request[api.Project](t, a.Handler(), http.MethodPost, "/api/v1/projects", registration, http.StatusCreated)
	q := request[api.Project](t, b.Handler(), http.MethodPost, "/api/v1/projects", registration, http.StatusCreated)
	if p.ID != q.ID || p.BoardPath == q.BoardPath {
		t.Fatalf("expected the same project ID in two boards: %+v and %+v", p, q)
	}
	if filepath.Base(p.BoardPath) != board.ProjectStoreFilename || filepath.Base(q.BoardPath) != board.ProjectStoreFilename {
		t.Fatalf("expected project.sqlite board paths: %q and %q", p.BoardPath, q.BoardPath)
	}
	path := "/api/v1/projects/" + p.ID + "/tasks/20261126-missing-task/move"
	request[api.Error](t, a.Handler(), http.MethodPost, path, `{"state":"todo"}`, http.StatusNotFound)
	if len(aLog.remarks(t)) != 0 || len(bLog.remarks(t)) != 0 || len(fallback) != 0 {
		t.Fatalf("unexpected remarks on sqlite boards: first %v, second %v, fallback %v", aLog.remarks(t), bLog.remarks(t), fallback)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openEmbedded(t, aOpts)
	got := request[api.Project](t, reopened.Handler(), http.MethodGet, "/api/v1/projects?name=logged", "", http.StatusOK)
	if got.BoardPath != p.BoardPath {
		t.Fatalf("reopened project = %+v, want board path %q", got, p.BoardPath)
	}
}
