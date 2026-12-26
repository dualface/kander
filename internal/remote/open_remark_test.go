package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/version"
)

func TestOpenWithOnRemarkCapturesWithoutWritingStderr(t *testing.T) {
	home := t.TempDir()
	t.Setenv(EnvClientHome, home)

	proj := api.Project{
		ID:   config.ProjectIDForName("remark-proj"),
		Name: "remark-proj",
	}
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{
				Protocol:      api.ProtocolVersion,
				MinProtocol:   api.MinProtocolVersion,
				ServerVersion: version.String(),
			})
		case "/api/v1/projects":
			_ = json.NewEncoder(w).Encode(proj)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(httpServer.Close)

	cfg := config.DefaultConfig()
	cfg.Server.URL = httpServer.URL
	cfg.Project.Name = "remark-proj"
	workDir := t.TempDir()

	id, err := ClientID(home)
	testassert.NoErr(t, err)
	conn, err := client.New(httpServer.URL, id)
	testassert.NoErr(t, err)

	seed := &Session{ServerURL: httpServer.URL, Client: conn, Info: proj, Home: home}
	err = seed.SaveCredential(Credential{
		ServerURL:   httpServer.URL,
		ClientID:    id,
		ProjectID:   proj.ID,
		TaskID:      "20261219-seed-task",
		ExecutionID: "x-seed1234",
		Generation:  1,
		Token:       "tok-seed",
		TTL:         api.DurationOf(time.Minute),
		RenewedAt:   time.Now().UTC(),
	})
	testassert.NoErr(t, err)

	restoreWorker := UseWorkerStarterForTest(func(string, string) (*WorkerProcess, error) {
		return nil, errors.New("worker boom")
	})
	t.Cleanup(restoreWorker)

	var errBuf bytes.Buffer
	oldStderr := stderr
	stderr = &errBuf
	t.Cleanup(func() { stderr = oldStderr })

	var capturedCodes []string
	var capturedTexts []string
	session, err := OpenWith(t.Context(), cfg, workDir, OpenOptions{
		OnRemark: func(code, text string) {
			capturedCodes = append(capturedCodes, code)
			capturedTexts = append(capturedTexts, text)
		},
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, session.Info.ID, proj.ID)
	testassert.Eq(t, errBuf.String(), "", "OnRemark must prevent writing to stderr")
	testassert.True(t, slices.Contains(capturedCodes, "worker_start_failed"), "expected worker_start_failed remark, got %v", capturedCodes)
	testassert.Contains(t, strings.Join(capturedTexts, "\n"), "worker boom")

	_, err = Open(t.Context(), cfg, workDir)
	testassert.NoErr(t, err)
	testassert.Contains(t, errBuf.String(), "worker boom", "default Open must preserve CLI stderr remark output")
}

type lateStartDouble struct {
	addr    string
	handler http.Handler

	started   chan struct{}
	startOnce sync.Once

	allow       chan struct{}
	releaseOnce sync.Once

	starterCanceled atomic.Bool

	mu        sync.Mutex
	closing   bool
	srv       *http.Server
	ln        net.Listener
	starterWG sync.WaitGroup
	serveWG   sync.WaitGroup
}

func newLateStartDouble(addr string, handler http.Handler) *lateStartDouble {
	return &lateStartDouble{
		addr:    addr,
		handler: handler,
		started: make(chan struct{}),
		allow:   make(chan struct{}),
	}
}

func (d *lateStartDouble) Start(ctx context.Context, _ servicectl.StartOptions) (api.ServerInfo, error) {
	d.mu.Lock()
	if d.closing {
		d.mu.Unlock()
		return api.ServerInfo{}, context.Canceled
	}
	d.starterWG.Add(1)
	d.mu.Unlock()
	defer d.starterWG.Done()

	d.startOnce.Do(func() { close(d.started) })
	select {
	case <-ctx.Done():
		d.starterCanceled.Store(true)
		return api.ServerInfo{}, ctx.Err()
	case <-d.allow:
	}

	d.mu.Lock()
	if d.closing {
		d.mu.Unlock()
		return api.ServerInfo{}, context.Canceled
	}
	l, listenErr := net.Listen("tcp", d.addr)
	if listenErr != nil {
		d.mu.Unlock()
		return api.ServerInfo{}, listenErr
	}
	srv := &http.Server{Handler: d.handler}
	d.ln = l
	d.srv = srv
	d.serveWG.Go(func() {
		_ = srv.Serve(l)
	})
	d.mu.Unlock()
	return api.ServerInfo{}, nil
}

func (d *lateStartDouble) Release() {
	d.releaseOnce.Do(func() { close(d.allow) })
}

func (d *lateStartDouble) Close() {
	d.mu.Lock()
	d.closing = true
	srv := d.srv
	ln := d.ln
	d.srv = nil
	d.ln = nil
	d.mu.Unlock()

	d.Release()
	if srv != nil {
		_ = srv.Close()
	}
	if ln != nil {
		_ = ln.Close()
	}
	d.starterWG.Wait()
	d.serveWG.Wait()
}

func newLateStartTestHandler(projName string, versionHits, registerHits *atomic.Int32) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/version":
			versionHits.Add(1)
			_ = json.NewEncoder(w).Encode(api.VersionInfo{
				Protocol:      api.ProtocolVersion,
				MinProtocol:   api.MinProtocolVersion,
				ServerVersion: version.String(),
			})
		case "/api/v1/projects":
			registerHits.Add(1)
			_ = json.NewEncoder(w).Encode(api.Project{
				ID:   config.ProjectIDForName(projName),
				Name: projName,
			})
		default:
			http.NotFound(w, r)
		}
	})
}

func setupLateDeadlineFixture(t *testing.T, projName string) (home, workDir, addr string, cfg *config.Config) {
	t.Helper()
	home = t.TempDir()
	t.Setenv(EnvClientHome, home)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	testassert.NoErr(t, err)
	addr = ln.Addr().String()
	_ = ln.Close()
	serverURL := "http://" + addr

	dataDir, err := servicectl.DataDir("")
	testassert.NoErr(t, err)
	projStoreDir := filepath.Join(dataDir, "projects", api.ProjectDirName(projName))
	testassert.NoErr(t, os.MkdirAll(projStoreDir, 0o700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(projStoreDir, board.ProjectStoreFilename), []byte("stub"), 0o600))
	testassert.NoErr(t, os.WriteFile(filepath.Join(dataDir, "projects.json"), []byte(`{"projects":[{"id":"`+api.ProjectID(projName)+`","name":"`+projName+`","dir":"`+api.ProjectDirName(projName)+`"}]}`), 0o600))

	cfg = config.DefaultConfig()
	cfg.Server.URL = serverURL
	cfg.Project.Name = projName
	workDir = t.TempDir()
	return home, workDir, addr, cfg
}

func assertTCPAddrNotListening(t *testing.T, addr string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		t.Fatalf("expected %s to have no listener", addr)
	}
}

func registerLateStartCleanup(t *testing.T, late *lateStartDouble, waitBackground func(), fallbackCancel func(), restoreStarter func()) <-chan struct{} {
	t.Helper()
	done := make(chan struct{})
	t.Cleanup(sync.OnceFunc(func() {
		defer close(done)
		waiterDone := make(chan struct{})
		go func() {
			late.Close()
			waitBackground()
			close(waiterDone)
		}()
		select {
		case <-waiterDone:
			restoreStarter()
		case <-time.After(2 * time.Second):
			if fallbackCancel != nil {
				fallbackCancel()
			}
			select {
			case <-waiterDone:
				restoreStarter()
			case <-time.After(2 * time.Second):
			}
			t.Errorf("late start cleanup timed out before fallback cancel")
		}
	}))
	return done
}

func TestOpenWithStopAfterStartDeadlineSkipsRegistrationAfterLateStart(t *testing.T) {
	projName := "late-deadline-proj"
	home, workDir, addr, cfg := setupLateDeadlineFixture(t, projName)

	restoreQuestions := SuspendServerQuestions()
	t.Cleanup(restoreQuestions)

	var versionHits atomic.Int32
	var registerHits atomic.Int32
	late := newLateStartDouble(addr, newLateStartTestHandler(projName, &versionHits, &registerHits))

	fallbackCtx, cancelFallback := context.WithCancel(context.Background())
	t.Cleanup(cancelFallback)
	timeoutCtx, cancelTimeout := context.WithTimeout(t.Context(), 3*time.Second)
	t.Cleanup(cancelTimeout)
	openCtx := servicectl.WithCancelParent(timeoutCtx, fallbackCtx)

	var openWG sync.WaitGroup
	restoreStarter := UseServerStarterForTest(late.Start)
	registerLateStartCleanup(t, late, openWG.Wait, cancelFallback, restoreStarter)

	type openResult struct {
		session *Session
		err     error
	}
	done := make(chan openResult, 1)
	openWG.Go(func() {
		s, openErr := OpenWith(openCtx, cfg, workDir, OpenOptions{StopAfterStartDeadline: true})
		done <- openResult{session: s, err: openErr}
	})

	select {
	case <-late.started:
	case <-time.After(5 * time.Second):
		t.Fatal("local server starter was not entered")
	}

	<-timeoutCtx.Done()
	late.Release()

	var res openResult
	select {
	case res = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("OpenWith did not return after late server start")
	}

	testassert.Nil(t, res.session)
	testassert.ErrIs(t, res.err, context.DeadlineExceeded)
	testassert.Eq(t, versionHits.Load(), int32(0), "late start past deadline must not re-check version")
	testassert.Eq(t, registerHits.Load(), int32(0), "late start past deadline must not register project")
	_, policyDirErr := os.Stat(filepath.Join(home, "policies"))
	testassert.True(t, os.IsNotExist(policyDirErr), "late start past deadline must not write policy cache")
}

func TestOpenWithStopAfterStartDeadlineEarlyExitCleanup(t *testing.T) {
	projName := "late-deadline-early-exit"
	_, workDir, addr, cfg := setupLateDeadlineFixture(t, projName)

	restoreQuestions := SuspendServerQuestions()
	t.Cleanup(restoreQuestions)

	var versionHits atomic.Int32
	var registerHits atomic.Int32
	handler := newLateStartTestHandler(projName, &versionHits, &registerHits)

	unstarted := newLateStartDouble(addr, handler)
	unstarted.Close()
	unstarted.Close()
	_, unstartedErr := unstarted.Start(t.Context(), servicectl.StartOptions{})
	testassert.ErrIs(t, unstartedErr, context.Canceled)
	assertTCPAddrNotListening(t, addr)

	startedDouble := newLateStartDouble(addr, handler)
	t.Cleanup(startedDouble.Close)
	startedDone := make(chan error, 1)
	go func() {
		_, startErr := startedDouble.Start(context.Background(), servicectl.StartOptions{})
		startedDone <- startErr
	}()
	select {
	case <-startedDouble.started:
	case <-time.After(2 * time.Second):
		startedDouble.Close()
		t.Fatal("started double did not enter starter")
	}
	startedDouble.Release()
	startedDouble.Release()
	select {
	case startErr := <-startedDone:
		testassert.NoErr(t, startErr)
	case <-time.After(2 * time.Second):
		startedDouble.Close()
		t.Fatal("started double did not return after release")
	}
	conn, dialErr := net.DialTimeout("tcp", addr, time.Second)
	testassert.NoErr(t, dialErr)
	_ = conn.Close()
	startedDouble.Close()
	startedDouble.Close()
	assertTCPAddrNotListening(t, addr)

	late := newLateStartDouble(addr, handler)
	fallbackCtx, cancelFallback := context.WithCancel(context.Background())
	defer cancelFallback()

	done := make(chan error, 1)
	var openExited atomic.Bool
	var restored atomic.Bool
	var exitedBeforeRestore atomic.Bool
	var cleanupDone <-chan struct{}

	t.Run("early return before release triggers automatic cleanup", func(t *testing.T) {
		timeoutCtx, cancelTimeout := context.WithTimeout(context.Background(), 5*time.Second)
		t.Cleanup(cancelTimeout)
		openCtx := servicectl.WithCancelParent(timeoutCtx, fallbackCtx)

		var openWG sync.WaitGroup
		restoreStarter := UseServerStarterForTest(late.Start)
		cleanupDone = registerLateStartCleanup(t, late, openWG.Wait, cancelFallback, func() {
			exitedBeforeRestore.Store(openExited.Load())
			restoreStarter()
			restored.Store(true)
		})

		openWG.Go(func() {
			defer openExited.Store(true)
			_, openErr := OpenWith(openCtx, cfg, workDir, OpenOptions{StopAfterStartDeadline: true})
			done <- openErr
		})

		select {
		case <-late.started:
		case <-time.After(5 * time.Second):
			t.Fatal("local server starter was not entered")
		}
	})

	select {
	case <-cleanupDone:
	default:
		t.Fatal("automatic cleanup did not complete before early-return subtest ended")
	}
	testassert.True(t, restored.Load(), "cleanup must restore global starter")
	testassert.True(t, exitedBeforeRestore.Load(), "cleanup must wait for background OpenWith before restoring global starter")
	testassert.False(t, late.starterCanceled.Load(), "early-exit cleanup must unblock starter via release, not fallback cancel")
	select {
	case openErr := <-done:
		testassert.Err(t, openErr)
	default:
		t.Fatal("OpenWith did not exit before automatic cleanup returned")
	}
	assertTCPAddrNotListening(t, addr)
	testassert.Eq(t, versionHits.Load(), int32(0))
	testassert.Eq(t, registerHits.Load(), int32(0))
}
