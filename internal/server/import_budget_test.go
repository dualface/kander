package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
)

func openLogged(t *testing.T, dir string) (s *Server, url string, logs *syncBuffer, requestContext func() context.Context) {
	t.Helper()
	logs = &syncBuffer{}
	s, err := Open(Options{DataDir: dir, Logger: slog.New(slog.NewJSONHandler(logs, nil))})
	testassert.NoErr(t, err)

	var mu sync.Mutex
	request := context.Background()
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/server/import" {
			mu.Lock()
			request = r.Context()
			mu.Unlock()
		}
		s.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(func() { h.Close(); s.Close() })
	return s, h.URL, logs, func() context.Context {
		mu.Lock()
		defer mu.Unlock()
		return request
	}
}

func offlineServer(t *testing.T, setup func(*Server)) {
	t.Helper()
	previous := importOpen
	t.Cleanup(func() { importOpen = previous })
	importOpen = func(o Options) (*Server, error) {
		s, err := Open(o)
		if err == nil {
			setup(s)
		}
		return s, err
	}
}

func holdCopyPastLockWait(s *Server) {
	s.importLockWait = 50 * time.Millisecond
	fired := false
	s.importFault = func(step string) error {
		if step == "copying" && !fired {
			fired = true
			time.Sleep(3 * s.importLockWait)
		}
		return nil
	}
}

func assertNoStaging(t *testing.T, data, project string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(projectRoot(data, project), "board.import")); !os.IsNotExist(err) {
		t.Fatalf("board.import remains: %v", err)
	}
}

func assertNothingPublished(t *testing.T, s *Server, project string) {
	t.Helper()
	info, err := s.projectByName(project)
	if err != nil {
		return
	}
	p, err := s.project(info.ID)
	testassert.NoErr(t, err)

	var count int
	err = p.readTx(t.Context(), func(r *board.ReadTx) error {
		view, e := r.BoardView()
		count = len(view.Entries)
		return e
	})
	testassert.False(t, err != nil || count != 0, "a failed import published: count=%d err=%v", count, err)
}

func wantImportCanceled(t *testing.T, err error, reason string) {
	t.Helper()
	var e *api.Error
	testassert.False(t, !errors.As(err, &e) || e.Code != api.CodeImportCanceled || e.Status != http.StatusServiceUnavailable || !strings.Contains(e.Message, reason) || !strings.Contains(e.Message, "nothing was published; run the same command again"), "want import_canceled (%s), got %#v", reason, err)
}

func TestImportScanAndCopyOutlastTheLockWaitLimit(t *testing.T) {
	t.Run("in process", func(t *testing.T) {
		s, h := openTest(t, FastTempDir(t), nil)
		defer h.Close()
		defer s.Close()
		holdCopyPastLockWait(s)
		if result, err := s.Import("demo", "", v1Board(t)); err != nil || result.Tasks != 2 {
			t.Fatalf("import: %+v %v", result, err)
		}
	})
	t.Run("loopback", func(t *testing.T) {
		s, url, _, _ := openLogged(t, FastTempDir(t))
		holdCopyPastLockWait(s)
		if result, err := onlineImport(t, s, url, api.ImportRequest{Project: "demo", From: v1Board(t)}); err != nil || result.Tasks != 2 {
			t.Fatalf("import: %+v %v", result, err)
		}
	})
	t.Run("offline", func(t *testing.T) {
		offlineServer(t, holdCopyPastLockWait)
		if code, stdout, stderr := runImportCommand(t, FastTempDir(t), v1Board(t), make(chan os.Signal, 1)); code != 0 || !strings.Contains(stdout.String(), `"tasks": 2`) {
			t.Fatalf("exit %d stdout %q\n%s", code, stdout.String(), stderr.String())
		}
	})
}

func holdSourceLock(t *testing.T, s *Server, source string) {
	t.Helper()
	release := make(chan struct{})
	finished := make(chan struct{})
	t.Cleanup(func() {
		close(release)
		<-finished
	})
	s.importLockWait = 100 * time.Millisecond
	s.importFault = func(step string) error {
		if step != "recovered" {
			return nil
		}
		held := make(chan struct{})
		go func() {
			defer close(finished)
			lockDir := filepath.Join(source, ".kander", "locks")
			_ = os.MkdirAll(lockDir, 0o700)
			f, err := fs.OpenLockFile(source, filepath.Join(lockDir, "board.lock"))
			if err != nil {
				close(held)
				return
			}
			defer func() { _ = f.Close() }()
			lock, err := fs.LockExclusive(f)
			if err != nil {
				close(held)
				return
			}
			defer func() { _ = lock.Unlock() }()
			close(held)
			<-release
		}()
		<-held
		return nil
	}
}

func TestImportLockWaitEndsAsImportCanceled(t *testing.T) {
	t.Run("in process", func(t *testing.T) {
		data := FastTempDir(t)
		s, _, logs, _ := openLogged(t, data)
		source := v1Board(t)
		holdSourceLock(t, s, source)
		_, err := s.Import("demo", "", source)
		wantImportCanceled(t, err, "waiting for the source board lock took longer than 100ms")
		assertNothingPublished(t, s, "demo")
		assertNoStaging(t, data, "demo")
		logs.waitContains(t, `"msg":"board import canceled","project_name":"demo","reason":"waiting for the source board lock took longer than 100ms"`)
	})
	t.Run("offline", func(t *testing.T) {
		source := v1Board(t)
		offlineServer(t, func(s *Server) { holdSourceLock(t, s, source) })
		code, stdout, stderr := runImportCommand(t, FastTempDir(t), source, make(chan os.Signal, 1))
		testassert.False(t, code != 1 || stdout.String() != "" || !strings.Contains(stderr.String(), `"reason":"waiting for the source board lock took longer than 100ms"`) || !strings.Contains(stderr.String(), api.CodeImportCanceled), "exit %d stdout %q\n%s", code, stdout.String(), stderr.String())
	})
}

func TestLoopbackImportEndsAsImportCanceledWhenTheClientLeaves(t *testing.T) {
	t.Parallel()
	data := FastTempDir(t)
	s, url, logs, requestContext := openLogged(t, data)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.importFault = func(step string) error {
		if step == "copying" {
			cancel()
			<-requestContext().Done()
		}
		return nil
	}
	c, err := client.New(url, "host-admin")
	testassert.NoErr(t, err)
	testassert.Err(t, testassert.ErrOf(c.ImportWithProgress(ctx, s.adminToken, api.ImportRequest{Project: "demo", From: v1Board(t)}, func(api.ImportProgress) {
	})), "a canceled request answered")

	p, _ := s.project(mustProject(t, s, "demo"))
	waitFor(t, importSettled(p), "the server to end the canceled import")
	logs.waitContains(t, `"msg":"board import canceled","project_name":"demo","reason":"`+importCancelCaller+`"`)
	testassert.False(t, strings.Contains(logs.String(), "request failed") || strings.Contains(logs.String(), `"msg":"board import failed"`), "a canceled import was logged as internal:\n%s", logs.String())

	assertNothingPublished(t, s, "demo")
	assertNoStaging(t, data, "demo")
}

func shutDownWhileCopying(s *Server) { shutDownAt(s, "copying") }

func shutDownAt(s *Server, at string) {
	fired := false
	s.importFault = func(step string) error {
		if step == at && !fired {
			fired = true
			s.shutdownCancel()
			time.Sleep(200 * time.Millisecond)
		}
		return nil
	}
}

func TestLoopbackImportEndsAsImportCanceledWhenTheServerShutsDown(t *testing.T) {
	t.Parallel()
	data := FastTempDir(t)
	s, url, logs, _ := openLogged(t, data)
	shutDownWhileCopying(s)
	_, err := onlineImport(t, s, url, api.ImportRequest{Project: "demo", From: v1Board(t)})
	wantImportCanceled(t, err, importCancelShutdown)
	logs.waitContains(t, `"reason":"`+importCancelShutdown+`"`)
	assertNothingPublished(t, s, "demo")
	assertNoStaging(t, data, "demo")
}

func TestFailedImportRemovesItsStagingOnEveryPath(t *testing.T) {
	const failure = "injected copy failure 7f3c"
	failCopy := func(s *Server) {
		s.importFault = func(step string) error {
			if step == "copied" {
				return errors.New(failure)
			}
			return nil
		}
	}
	t.Run("in process", func(t *testing.T) {
		data := FastTempDir(t)
		s, _, logs, _ := openLogged(t, data)
		failCopy(s)
		if _, err := s.Import("demo", "", v1Board(t)); err == nil || !strings.Contains(err.Error(), failure) {
			t.Fatalf("import: %v", err)
		}
		assertNoStaging(t, data, "demo")
		logs.waitContains(t, failure)
	})
	t.Run("loopback", func(t *testing.T) {
		data := FastTempDir(t)
		s, url, logs, _ := openLogged(t, data)
		failCopy(s)
		testassert.Err(t, testassert.ErrOf(onlineImport(t, s, url, api.ImportRequest{Project: "demo", From: v1Board(t)})), "a failed import answered")

		assertNoStaging(t, data, "demo")
		logs.waitContains(t, failure)
	})
	t.Run("offline", func(t *testing.T) {
		data := FastTempDir(t)
		offlineServer(t, failCopy)
		code, _, stderr := runImportCommand(t, data, v1Board(t), make(chan os.Signal, 1))
		testassert.False(t, code != 1 || !strings.Contains(stderr.String(), `"msg":"board import failed","project_name":"demo","error":"`+failure), "exit %d\n%s", code, stderr.String())

		assertNoStaging(t, data, "demo")
	})
	t.Run("upload", func(t *testing.T) {
		data := FastTempDir(t)
		s, url, logs, _ := openLogged(t, data)
		failCopy(s)
		_, err := uploadTestBoard(t, url, api.ImportRequest{Project: "demo", From: v1Board(t)})
		var e *api.Error
		testassert.False(t, !errors.As(err, &e) || e.Code != api.CodeInternal || strings.Contains(e.Message, failure), "upload: %#v", err)

		assertNoStaging(t, data, "demo")
		assertUploadClean(t, data, "demo")
		logs.waitContains(t, `"msg":"board import failed","project_name":"demo","error":"`+failure)
	})
}

func TestServerStartRemovesStagingWithoutAPublicationIntent(t *testing.T) {
	t.Parallel()
	data := FastTempDir(t)
	s, h := openTest(t, data, nil)
	testassert.NoErr(t, testassert.ErrOf(s.Import("demo", "", v1Board(t))))

	h.Close()
	testassert.NoErr(t, s.Close())
}
