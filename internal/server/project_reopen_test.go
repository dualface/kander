package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

type reopenLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *reopenLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *reopenLog) records(t *testing.T) []map[string]any {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	var records []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(l.b.String()), "\n") {
		if line == "" {
			continue
		}
		var r map[string]any
		testassert.NoErr(t, json.Unmarshal([]byte(line), &r))

		records = append(records, r)
	}
	return records
}

type reopenFixture struct {
	data, conflict string
	alpha          api.Project
	betaTask       string
	clock          *gcClock
	log            *reopenLog
	options        Options
}

func newReopenFixture(t *testing.T, conflict bool) *reopenFixture {
	t.Helper()
	f := &reopenFixture{data: FastTempDir(t), clock: &gcClock{}, log: &reopenLog{}}
	f.clock.at.Store(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).UnixNano())
	f.options = Options{DataDir: f.data, Now: f.clock.now, Logger: slog.New(slog.NewJSONHandler(f.log, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	s, err := Open(f.options)
	testassert.NoErr(t, err)

	h := httptest.NewServer(s.Handler())
	defer h.Close()
	defer s.Close()
	c, _ := client.New(h.URL, "gc-host")
	c.Retries = 0
	for _, name := range []string{"alpha", "beta"} {
		info, err := c.Register(t.Context(), name, "https://example.com/"+name+".git")
		testassert.NoErr(t, err)

		task := gcTodoTask(t, c.Project(info.ID), name, "")
		if name == "alpha" {
			f.alpha = info
		} else {
			f.betaTask = task.TaskID
		}
	}

	s.mu.Lock()
	s.bindingRevisions[f.alpha.ID] = 7
	err = s.writeRegistry()
	s.mu.Unlock()
	testassert.NoErr(t, err)
	testassert.NoErr(t, s.Close())

	if conflict {
		f.conflict = filepath.Join(projectRoot(f.data, "alpha"), "open-conflict.flag")
		testassert.NoErr(t, os.WriteFile(f.conflict, []byte("conflict"), 0o600))

		f.options.openFault = func(p *project) error {
			if p.info.Name != "alpha" {
				return nil
			}
			if data, err := os.ReadFile(f.conflict); err == nil && string(data) == "conflict" {
				return &board.Error{Code: "board.transaction_conflict", Message: "injected open conflict"}
			}
			return nil
		}
	}
	return f
}

func waitReopen(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for project open worker")
	}
}
func assertUnopened(t *testing.T, err error) {
	t.Helper()
	var e *api.Error
	testassert.False(t, !errors.As(err, &e) || e.Code != api.CodeNotReady || !strings.Contains(e.Message, "alpha") || strings.Contains(e.Message, "transaction_conflict") || strings.Contains(e.Message, "/projects/") || e.BoardCode != "", "unopened project answer: %v", err)
}
func (f *reopenFixture) registry(t *testing.T) registry {
	t.Helper()
	var reg registry
	testassert.NoErr(t, testassert.ErrOf(readJSON(f.data, "projects.json", &reg)))

	return reg
}
func registeredAlpha(t *testing.T, reg registry) api.Project {
	t.Helper()
	for _, p := range reg.Projects {
		if p.Name == "alpha" {
			return p
		}
	}
	t.Fatal("registry lost alpha")
	return api.Project{}
}

func TestProjectOpenIsolation(t *testing.T) {
	t.Parallel()
	f := newReopenFixture(t, true)
	first, third, releaseFirst, releaseThird := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer close(releaseThird)
	f.options.openRetryDelay = func(attempt int, _ time.Duration) time.Duration {
		switch attempt {
		case 1:
			close(first)
			<-releaseFirst
		case 3:
			close(third)
			<-releaseThird
		}
		return time.Millisecond
	}
	s, err := Open(f.options)
	if err != nil {
		close(releaseFirst)
		t.Fatal(err)
	}

	t.Cleanup(func() { s.Close() })
	waitReopen(t, first)
	before := dataFiles(t, projectRoot(f.data, "alpha"))
	regBefore := f.registry(t)
	close(releaseFirst)
	waitReopen(t, third)
	testassert.True(t, maps.Equal(before, dataFiles(t, projectRoot(f.data, "alpha"))), "failed open retries modified alpha's tree")

	h := httptest.NewServer(s.Handler())
	defer h.Close()
	c, _ := client.New(h.URL, "gc-host")
	c.Retries = 0
	beta := c.Project(api.ProjectID("beta"))
	task, err := beta.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "healthy", Title: "Healthy", Language: "en"})
	testassert.NoErr(t, err)

	for _, path := range []string{"/api/v1/projects/" + api.ProjectID("beta") + "/tasks", "/api/v1/projects/" + api.ProjectID("beta") + "/tasks/" + task.TaskID} {
		status, body := requestOnce(t, s.Handler(), http.MethodGet, path, "", nil)
		testassert.Eq(t, status, 200, "healthy beta: %d %s", status, body)
	}
	testassert.NoErr(t, testassert.ErrOf(c.Heartbeat(t.Context(), api.HostHeartbeat{ClientID: "gc-host", Name: "host", WorkerID: "worker", Version: "test", Accepting: true, OrderProtocol: api.StartOrderProtocol}, 0)))

	for _, path := range []string{"/api/v1/projects/" + f.alpha.ID, "/api/v1/projects/" + f.alpha.ID + "/events", "/api/v1/projects?name=alpha"} {
		status, body := requestOnce(t, s.Handler(), http.MethodGet, path, "", nil)
		var e api.Error
		_ = json.Unmarshal(body, &e)
		testassert.Eq(t, status, 503, "%s: %d %s", path, status, body)

		assertUnopened(t, &e)
	}
	listedBefore, err := c.Projects(t.Context())
	testassert.NoErr(t, err)
	testassert.Eq(t, len(listedBefore.Projects), 1)
	testassert.Eq(t, listedBefore.Projects[0].Name, "beta")
	_, _, err = s.register(api.RegisterProject{Name: "alpha"})
	assertUnopened(t, err)
	status, body := requestOnce(t, s.Handler(), http.MethodPost, "/api/v1/projects", "", api.RegisterProject{Name: "alpha"})
	var e api.Error
	_ = json.Unmarshal(body, &e)
	testassert.Eq(t, status, 503, "register: %d %s", status, body)

	assertUnopened(t, &e)
	_, err = s.Import("alpha", "", v1Board(t))
	assertUnopened(t, err)
	testassert.True(t, maps.Equal(before, dataFiles(t, projectRoot(f.data, "alpha"))), "refused import modified alpha")

	_, err = s.TaskAccess(t.Context(), f.alpha.ID, "irrelevant")
	assertUnopened(t, err)
	_, err = Subscribe(t.Context(), s, f.alpha.ID, "", func(api.Event, string, bool) bool { return true })
	assertUnopened(t, err)
	_, err = c.ServerGC(t.Context(), s.adminToken, api.ServerGCRequest{Project: "alpha", OlderThan: "1h", LogKeep: 1 << 20, DryRun: true})
	assertUnopened(t, err)
	_, err = c.Register(t.Context(), "gamma", "")
	testassert.NoErr(t, err)

	regAfter := f.registry(t)
	testassert.False(t, len(regAfter.Projects) != 3 || !reflect.DeepEqual(registeredAlpha(t, regBefore), registeredAlpha(t, regAfter)) || regAfter.BindingRevisions[f.alpha.ID] != 7, "registry changed alpha: %+v", regAfter)

	errors, ready := 0, false
	for _, r := range f.log.records(t) {
		if r["msg"] == "unfinished board transaction cannot be replayed; the service operator must inspect the evidence" && r["project"] == f.alpha.ID && r["level"] == "ERROR" {
			errors++
		}
		if r["msg"] == "server ready" && r["projects"] == float64(2) && r["unavailable"] == float64(1) {
			ready = true
		}
	}
	testassert.False(t, errors != 1 || !ready, "isolation logs: errors=%d ready=%v", errors, ready)
}

func TestProjectReopensWithoutServerRestart(t *testing.T) {
	t.Parallel()
	f := newReopenFixture(t, true)
	failed, release := make(chan struct{}), make(chan struct{})
	f.options.openRetryDelay = func(attempt int, _ time.Duration) time.Duration {
		if attempt == 1 {
			close(failed)
			<-release
		}
		return time.Millisecond
	}
	s, err := Open(f.options)
	if err != nil {
		close(release)
		t.Fatal(err)
	}
	defer s.Close()
	waitReopen(t, failed)
	since := f.clock.now()
	if err := os.WriteFile(f.conflict, []byte("after"), 0o600); err != nil {
		close(release)
		t.Fatal(err)
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, _ := requestOnce(t, s.Handler(), http.MethodGet, "/api/v1/projects/"+f.alpha.ID, "", nil)
		if status == 200 {
			break
		}
		testassert.False(t, time.Now().After(deadline), "project did not reopen")

		time.Sleep(time.Millisecond)
	}

	for {
		for _, r := range f.log.records(t) {
			if r["msg"] == "project opened" && r["project"] == f.alpha.ID {
				testassert.False(t, r["attempts"].(float64) < 2 || r["failing_since"] != since.UTC().Format(time.RFC3339), "success log: %+v", r)

				return
			}
		}
		testassert.False(t, time.Now().After(deadline), "no success log")

		time.Sleep(time.Millisecond)
	}
}

func TestProjectReopenLogBounds(t *testing.T) {
	t.Parallel()
	f := newReopenFixture(t, false)
	var attempts atomic.Int32
	f.options.openFault = func(p *project) error {
		if p.info.Name != "alpha" {
			return nil
		}
		n := attempts.Add(1)
		if n <= 35 {
			return errors.New("E1")
		}
		if n <= 37 {
			return errors.New("E2")
		}
		return nil
	}
	f.options.openRetryDelay = func(_ int, _ time.Duration) time.Duration { f.clock.advance(time.Minute); return time.Millisecond }
	s, err := Open(f.options)
	testassert.NoErr(t, err)

	defer s.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := s.projectByName("alpha"); err == nil {
			break
		}
		testassert.False(t, time.Now().After(deadline), "project did not open")

		time.Sleep(time.Millisecond)
	}
	testassert.NoErr(t, s.Close())

	counts := map[string]int{}
	for _, r := range f.log.records(t) {
		msg, _ := r["msg"].(string)
		if strings.HasPrefix(msg, "project ") && r["project"] == f.alpha.ID {
			counts[msg]++
			testassert.False(t, msg == "project opened" && (r["attempts"] != float64(38) || r["failing_since"] != time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)), "success summary: %+v", r)
		}
	}

	for msg, want := range map[string]int{"project failed to open": 2, "project still failing to open": 3, "project open retry failed": 32, "project opened": 1} {
		testassert.CheckEq(t, counts[msg], want, "%s: got %d want %d", msg, counts[msg], want)
	}
}

func TestProjectReopenBackoff(t *testing.T) {
	t.Parallel()
	f := newReopenFixture(t, false)
	var attempts atomic.Int32
	var mu sync.Mutex
	var delays []time.Duration
	f.options.openFault = func(p *project) error {
		if p.info.Name != "alpha" {
			return nil
		}
		n := attempts.Add(1)
		if n == 16 {
			return nil
		}
		if n == 13 {
			return errors.New("E2")
		}
		return errors.New("E1")
	}
	f.options.openRetryDelay = func(_ int, d time.Duration) time.Duration {
		mu.Lock()
		delays = append(delays, d)
		mu.Unlock()
		f.clock.advance(d)
		return time.Millisecond
	}
	s, err := Open(f.options)
	testassert.NoErr(t, err)

	defer s.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := s.projectByName("alpha"); err == nil {
			break
		}
		testassert.False(t, time.Now().After(deadline), "project did not open")

		time.Sleep(time.Millisecond)
	}
	s.Close()
	mu.Lock()
	defer mu.Unlock()
	want := []time.Duration{1, 2, 4, 8, 16, 32, 64, 128, 256, 512, 600, 600, 60, 60, 120}
	for i := range want {
		want[i] *= time.Second
	}
	testassert.DeepEq(t, delays, want, "delays = %v; want %v", delays, want)

	found := false
	for _, r := range f.log.records(t) {
		if r["msg"] == "project opened" && r["attempts"] == float64(16) {
			found = true
		}
	}
	testassert.True(t, found, "missing 16-attempt success summary")
}

func TestProjectReopenClose(t *testing.T) {
	t.Parallel()
	for _, inFlight := range []bool{false, true} {
		name := "waiting"
		if inFlight {
			name = "opening"
		}
		t.Run(name, func(t *testing.T) {
			f := newReopenFixture(t, false)
			var attempts atomic.Int32
			entered, release := make(chan struct{}), make(chan struct{})
			f.options.openFault = func(p *project) error {
				if p.info.Name != "alpha" {
					return nil
				}
				n := attempts.Add(1)
				if n == 1 {
					return errors.New("first open failed")
				}
				close(entered)
				<-release
				return nil
			}
			f.options.openRetryDelay = func(_ int, _ time.Duration) time.Duration {
				if inFlight {
					return time.Millisecond
				}
				return time.Hour
			}
			s, err := Open(f.options)
			testassert.NoErr(t, err)

			if inFlight {
				waitReopen(t, entered)
			}
			closed := make(chan struct{})
			go func() { s.Close(); close(closed) }()
			if inFlight {
				deadline := time.Now().Add(5 * time.Second)
				for !s.closing.Load() {
					if time.Now().After(deadline) {
						close(release)
						t.Fatal("Close did not start")
					}
					time.Sleep(time.Millisecond)
				}
				close(release)
			}
			waitReopen(t, closed)
			if _, ok := s.projects[f.alpha.ID]; ok {
				t.Fatal("published a project during Close")
			}
			n := attempts.Load()
			time.Sleep(10 * time.Millisecond)
			testassert.Eq(t, attempts.Load(), n, "attempt after Close")

			next, err := Open(Options{DataDir: f.data, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
			testassert.NoErr(t, err)

			next.Close()
		})
	}
}

func TestProjectOpenOfflineMaintenanceIsolation(t *testing.T) {
	t.Parallel()
	f := newReopenFixture(t, true)
	var calls atomic.Int32
	f.options.openRetryDelay = func(_ int, _ time.Duration) time.Duration { calls.Add(1); return time.Millisecond }
	testassert.NoErr(t, testassert.ErrOf(Maintain(f.options, "beta", false)), "healthy target")

	_, err := Maintain(f.options, "alpha", false)
	var e *board.Error
	testassert.False(t, !errors.As(err, &e) || e.Code != "board.transaction_conflict", "failed target: %v", err)
	testassert.Eq(t, calls.Load(), 0, "offline maintenance started reopen workers")
}

func TestProjectOpenOfflineImportIsolation(t *testing.T) {
	f := newReopenFixture(t, true)
	var calls atomic.Int32
	before := f.registry(t)
	original := importOpen
	defer func() { importOpen = original }()
	importOpen = func(o Options) (*Server, error) {
		o.openRetryDelay = func(_ int, _ time.Duration) time.Duration { calls.Add(1); return time.Millisecond }
		o.openFault = f.options.openFault
		o.Logger = f.options.Logger
		return Open(o)
	}
	source := v1Board(t)
	for _, name := range []string{"beta", "gamma"} {
		remote := ""
		if name == "beta" {
			remote = "https://example.com/beta.git"
		}
		_, online, err := importBoard(t.Context(), "http://127.0.0.1:1", f.data, api.ImportRequest{Project: name, Remote: remote, From: source}, importRun{logger: f.options.Logger})
		testassert.False(t, err != nil || online, "offline import %s: online=%v %v", name, online, err)
	}
	after := f.registry(t)
	testassert.False(t, len(after.Projects) != 3 || !reflect.DeepEqual(registeredAlpha(t, before), registeredAlpha(t, after)) || after.BindingRevisions[f.alpha.ID] != 7, "offline import changed alpha: %+v", after)

	tree := dataFiles(t, projectRoot(f.data, "alpha"))
	_, _, err := importBoard(t.Context(), "http://127.0.0.1:1", f.data, api.ImportRequest{Project: "alpha", From: source}, importRun{logger: f.options.Logger})
	var e *board.Error
	testassert.False(t, !errors.As(err, &e) || e.Code != "board.transaction_conflict" || api.IsCode(err, api.CodeNotReady), "offline target did not retain original error: %v", err)
	testassert.True(t, maps.Equal(tree, dataFiles(t, projectRoot(f.data, "alpha"))), "failed offline target modified alpha")
	testassert.Eq(t, calls.Load(), 0, "offline import started reopen workers")
}

func waitForUnopenedRetry(t *testing.T, o Options, name string) *Server {
	t.Helper()
	retried := make(chan struct{})
	o.openRetryDelay = func(attempt int, _ time.Duration) time.Duration {
		if attempt == 2 {
			close(retried)
			return time.Hour
		}
		return time.Millisecond
	}
	s, err := Open(o)
	testassert.NoErr(t, err, "one project failure refused the server")

	t.Cleanup(func() { s.Close() })
	waitReopen(t, retried)
	expectCode(t, testassert.ErrOf(s.projectByName(name)), api.CodeNotReady)

	return s
}
