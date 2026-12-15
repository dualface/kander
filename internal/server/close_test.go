package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

func TestServerCloseWithConcurrentTaskRequests(t *testing.T) {
	dir := t.TempDir()
	entered, release := make(chan struct{}), make(chan struct{})
	releaseWrite := sync.OnceFunc(func() { close(release) })
	var once sync.Once
	s, err := Open(Options{
		DataDir: dir,
		Logger:  quietIndexLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	s.createFault = func(api.Task) {
		once.Do(func() {
			close(entered)
			<-release
		})
	}
	t.Cleanup(func() { _ = s.Close() })
	defer releaseWrite()
	info, _, err := s.register(api.RegisterProject{Name: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	handler := s.Handler()
	request := func(method, key, body string) <-chan *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(t.Context(), method, "/api/v1/projects/"+info.ID+"/tasks", strings.NewReader(body))
		r.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		r.Header.Set(api.HeaderIdempotencyKey, key)
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			done <- w
		}()
		return done
	}
	active := request(http.MethodPost, "active-write", `{"type":"chore","slug":"active","title":"Active write"}`)
	waitFor(t, entered, "active write in authorize")
	closed := make(chan error, 2)
	go func() { closed <- s.Close() }()
	waitFor(t, s.shutdown.Done(), "Close starting")
	go func() { closed <- s.Close() }()
	other, err := Open(Options{DataDir: dir, Logger: quietIndexLogger()})
	if err == nil {
		_ = other.Close()
	}
	if !errors.Is(err, ErrDataDirInUse) {
		t.Fatalf("Open during Close: %v, want ErrDataDirInUse", err)
	}
	releaseWrite()
	for range 2 {
		if err := waitFor(t, closed, "Close after write release"); err != nil {
			t.Fatal(err)
		}
	}
	w := waitFor(t, active, "active write response")
	if w.Code != http.StatusCreated && w.Code != http.StatusServiceUnavailable {
		t.Fatalf("active request: %d %s", w.Code, w.Body)
	}
	if w.Code == http.StatusServiceUnavailable && !containsErrorCode(w, api.CodeNotReady) {
		t.Fatalf("unexpected error response: %d %s", w.Code, w.Body)
	}
	var count int
	err = board.WithReadOnlySnapshot(info.BoardPath, func(r *board.ReadTx) error {
		v, e := r.BoardView()
		count = len(v.Entries)
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	if w.Code == http.StatusCreated && count != 1 {
		t.Fatalf("expected 1 task in sqlite, got %d", count)
	}
}

func TestServerCloseRejectsDirectRegistration(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(Options{DataDir: dir, Logger: quietIndexLogger()})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.register(api.RegisterProject{Name: "late"}); !api.IsCode(err, api.CodeNotReady) {
		t.Fatalf("register after Close: %v", err)
	}
	if _, err := os.Stat(projectRoot(dir, "late")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("register after Close left a project directory: %v", err)
	}
}
