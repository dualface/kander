package tui

import (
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

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
)

func TestOverviewSwitchRejectsDifferentServerOriginSameProjectName(t *testing.T) {
	home := t.TempDir()
	t.Setenv(remote.EnvClientHome, home)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	serverA, connA, projACur, _ := newTwoProjectTestServer(t)
	sharedA, err := connA.Register(t.Context(), "shared-proj", "")
	testassert.NoErr(t, err)

	var serverBHits atomic.Int32
	serverBBase, connB, _, _ := newTwoProjectTestServer(t)
	sharedB, err := connB.Register(t.Context(), "shared-proj", "")
	testassert.NoErr(t, err)
	testassert.Eq(t, sharedA.ID, sharedB.ID, "same project name derives identical project ID across servers")

	countingB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverBHits.Add(1)
		http.Error(w, "unexpected request to server B", http.StatusInternalServerError)
	}))
	t.Cleanup(countingB.Close)

	cfgPath := filepath.Join(home, ".config", "kander", "config.json")
	cfg := config.DefaultConfig()
	cfg.Server.URL = serverA.URL
	cfg.Project.Name = projACur.Name
	testkit.WriteConfig(t, cfgPath, cfg, testkit.SetConfigEnv())

	reboundDir := t.TempDir()
	overlayB := `{"server":{"url":"` + countingB.URL + `"},"project":{"name":"shared-proj"}}`
	testassert.NoErr(t, os.WriteFile(filepath.Join(reboundDir, config.OverlayFilename), []byte(overlayB), 0o600))

	err = remote.UpdateHostRecord(home, func(r *remote.HostRecord) error {
		r.Projects = []remote.ProjectRegistration{
			{ServerURL: serverA.URL, Project: "shared-proj", Root: reboundDir, RegisteredAt: time.Now().UTC()},
		}
		return nil
	})
	testassert.NoErr(t, err)

	restoreQuestions := remote.SuspendServerQuestions()
	t.Cleanup(restoreQuestions)

	sessionA := makeRemoteSession(serverA, connA, projACur, home)
	app := newOverviewTestApp(t, nil)
	app.Width, app.Height = 140, 24
	attachRemoteBoard(app, sessionA)
	app.OpenProjectSession = defaultOverviewProjectOpener

	chdirCalls := 0
	app.ChangeWorkDir = func(string) error {
		chdirCalls++
		return nil
	}

	app.HandleKey("p")
	m := program{app: app}
	_, _ = m.Update(runSingleCmd(t, app.takePending()))

	for i, p := range app.Overview.snapshot.Projects {
		if p.Name == "shared-proj" {
			app.Overview.selected = i
			app.Overview.selectedID = p.ID
			break
		}
	}
	sel, ok := app.overviewSelectedProject()
	testassert.True(t, ok)
	testassert.Eq(t, sel.Name, "shared-proj")
	testassert.Eq(t, sel.LocalRoot, reboundDir)

	app.HandleKey("enter")
	testassert.NotNil(t, app.Overview.dialog)
	app.HandleKey("enter")
	_, _ = m.Update(runSingleCmd(t, app.takePending()))

	testassert.Eq(t, serverBHits.Load(), int32(0), "opener must reject different server origin before contacting server B")
	testassert.Eq(t, chdirCalls, 0, "workdir must not change on server origin mismatch")
	testassert.Eq(t, app.remoteSession, sessionA, "old session must remain attached")
	testassert.Eq(t, app.projectName, projACur.Name)
	testassert.NotNil(t, app.Overview, "overview must stay open on server origin mismatch")
	testassert.Contains(t, ansi.Strip(app.View()), config.Text("tui.overview_switch_server_mismatch"))

	sessionB := makeRemoteSession(serverBBase, connB, sharedB, home)
	app.OpenProjectSession = func(context.Context, string, string, string) (*remote.Session, []string, error) {
		return sessionB, nil, nil
	}
	app.HandleKey("enter")
	testassert.NotNil(t, app.Overview.dialog)
	app.HandleKey("enter")
	_, _ = m.Update(runSingleCmd(t, app.takePending()))

	testassert.Eq(t, chdirCalls, 0, "applyOverviewSwitch must also reject returned session from different server origin")
	testassert.Eq(t, app.remoteSession, sessionA, "old session must remain attached when returned session origin differs")
	testassert.NotNil(t, app.Overview)
	testassert.Contains(t, ansi.Strip(app.View()), config.Text("tui.overview_switch_server_mismatch"))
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
	l, err := net.Listen("tcp", d.addr)
	if err != nil {
		d.mu.Unlock()
		return api.ServerInfo{}, err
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

func newLateStartTestHandler(projID, projName string, versionHits, registerHits *atomic.Int32) http.Handler {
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
				ID:   projID,
				Name: projName,
				Policy: &api.ProjectPolicy{
					Epoch:    "e-1",
					Revision: 1,
				},
			})
		default:
			http.NotFound(w, r)
		}
	})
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

func setupUnreachableLocalServerFixture(t *testing.T, projName string) (home, rootDir, serverURL string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv(remote.EnvClientHome, home)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	testassert.NoErr(t, err)
	addr := ln.Addr().String()
	_ = ln.Close()
	serverURL = "http://" + addr

	dataDir, err := servicectl.DataDir("")
	testassert.NoErr(t, err)
	projStoreDir := filepath.Join(dataDir, "projects", api.ProjectDirName(projName))
	testassert.NoErr(t, os.MkdirAll(projStoreDir, 0o700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(projStoreDir, board.ProjectStoreFilename), []byte("stub"), 0o600))
	testassert.NoErr(t, os.WriteFile(filepath.Join(dataDir, "projects.json"), []byte(`{"projects":[{"id":"`+api.ProjectID(projName)+`","name":"`+projName+`","dir":"`+api.ProjectDirName(projName)+`"}]}`), 0o600))

	cfgPath := filepath.Join(home, ".config", "kander", "config.json")
	cfg := config.DefaultConfig()
	cfg.Server.URL = serverURL
	cfg.Project.Name = projName
	testkit.WriteConfig(t, cfgPath, cfg, testkit.SetConfigEnv())

	rootDir = t.TempDir()
	overlay := `{"server":{"url":"` + serverURL + `"},"project":{"name":"` + projName + `"}}`
	testassert.NoErr(t, os.WriteFile(filepath.Join(rootDir, config.OverlayFilename), []byte(overlay), 0o600))

	return home, rootDir, serverURL
}

func TestOverviewSwitchBudgetCancelsLocalServerStartupWaitAndReleasesWorkInFlight(t *testing.T) {
	restoreQuestions := remote.SuspendServerQuestions()
	t.Cleanup(restoreQuestions)

	t.Run("timeout ends wait without killing starting local server and releases counter", func(t *testing.T) {
		_, rootDir, serverURL := setupUnreachableLocalServerFixture(t, "timeout-wait-proj")
		projID := config.ProjectIDForName("timeout-wait-proj")

		oldTimeout := overviewSwitchTimeout
		overviewSwitchTimeout = 3 * time.Second
		t.Cleanup(func() { overviewSwitchTimeout = oldTimeout })

		started := make(chan struct{})
		releaseServer := make(chan struct{})
		closeRelease := sync.OnceFunc(func() { close(releaseServer) })
		t.Cleanup(closeRelease)
		var starterCanceled atomic.Bool
		restoreStarter := remote.UseServerStarterForTest(func(ctx context.Context, _ servicectl.StartOptions) (api.ServerInfo, error) {
			close(started)
			select {
			case <-ctx.Done():
				starterCanceled.Store(true)
				return api.ServerInfo{}, ctx.Err()
			case <-releaseServer:
				return api.ServerInfo{}, errors.New("released")
			}
		})
		t.Cleanup(restoreStarter)

		oldSession := &remote.Session{Info: api.Project{ID: "p-cur", Name: "alpha"}, ServerURL: serverURL}
		app := openOverviewWithSnapshot(t, 120, 24, OverviewSnapshot{
			ServerURL:   serverURL,
			GeneratedAt: time.Date(2026, 12, 19, 17, 0, 0, 0, time.UTC),
			Projects: []OverviewProject{
				{ID: "p-cur", Name: "alpha", Current: true, LocalRoot: t.TempDir()},
				{ID: projID, Name: "timeout-wait-proj", Current: false, LocalRoot: rootDir},
			},
		})
		app.remoteSession = oldSession
		app.projectName = "alpha"
		app.OpenProjectSession = defaultOverviewProjectOpener
		chdirCalls := 0
		app.ChangeWorkDir = func(string) error { chdirCalls++; return nil }

		app.HandleKey("tab")
		app.HandleKey("enter")
		testassert.NotNil(t, app.Overview.dialog)
		app.HandleKey("enter")
		cmd := app.takePending()
		testassert.Eq(t, app.workInFlight, 1)

		done := make(chan tea.Msg, 1)
		go func() { done <- cmd() }()

		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("local server starter was not entered")
		}

		var msg tea.Msg
		select {
		case msg = <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("switch command did not return when budget expired")
		}

		m := program{app: app}
		_, _ = m.Update(msg)

		testassert.Eq(t, app.workInFlight, 0, "workInFlight must be released after timeout")
		testassert.Eq(t, chdirCalls, 0, "workdir must not change on timeout")
		testassert.Eq(t, app.remoteSession, oldSession)
		testassert.NotNil(t, app.Overview)
		testassert.NotNil(t, app.Overview.dialog)
		testassert.Contains(t, ansi.Strip(app.View()), context.DeadlineExceeded.Error())

		time.Sleep(100 * time.Millisecond)
		testassert.False(t, starterCanceled.Load(), "timeout must not cancel the standalone local server startup context")
		app.HandleKey("esc")
		app.HandleKey("esc")
		time.Sleep(50 * time.Millisecond)
		testassert.False(t, starterCanceled.Load(), "Esc after timeout must not kill the background local server startup")
		closeRelease()
	})

	t.Run("esc cancels real startup wait and releases counter", func(t *testing.T) {
		_, rootDir, serverURL := setupUnreachableLocalServerFixture(t, "esc-wait-proj")
		projID := config.ProjectIDForName("esc-wait-proj")

		oldTimeout := overviewSwitchTimeout
		overviewSwitchTimeout = 5 * time.Second
		t.Cleanup(func() { overviewSwitchTimeout = oldTimeout })

		started := make(chan struct{})
		canceled := make(chan struct{})
		restoreStarter := remote.UseServerStarterForTest(func(ctx context.Context, _ servicectl.StartOptions) (api.ServerInfo, error) {
			close(started)
			<-ctx.Done()
			close(canceled)
			return api.ServerInfo{}, ctx.Err()
		})
		t.Cleanup(restoreStarter)

		oldSession := &remote.Session{Info: api.Project{ID: "p-cur", Name: "alpha"}, ServerURL: serverURL}
		app := openOverviewWithSnapshot(t, 120, 24, OverviewSnapshot{
			ServerURL:   serverURL,
			GeneratedAt: time.Date(2026, 12, 19, 17, 5, 0, 0, time.UTC),
			Projects: []OverviewProject{
				{ID: "p-cur", Name: "alpha", Current: true, LocalRoot: t.TempDir()},
				{ID: projID, Name: "esc-wait-proj", Current: false, LocalRoot: rootDir},
			},
		})
		app.remoteSession = oldSession
		app.projectName = "alpha"
		app.OpenProjectSession = defaultOverviewProjectOpener
		chdirCalls := 0
		app.ChangeWorkDir = func(string) error { chdirCalls++; return nil }

		app.HandleKey("tab")
		app.HandleKey("enter")
		testassert.NotNil(t, app.Overview.dialog)
		app.HandleKey("enter")
		cmd := app.takePending()
		testassert.Eq(t, app.workInFlight, 1)

		done := make(chan tea.Msg, 1)
		go func() { done <- cmd() }()

		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("local server starter was not entered")
		}

		app.HandleKey("esc")
		testassert.NotNil(t, app.Overview)
		testassert.NotNil(t, app.Overview.dialog)
		testassert.Nil(t, app.Overview.switching)

		select {
		case <-canceled:
		case <-time.After(2 * time.Second):
			t.Fatal("Esc did not cancel local server startup wait")
		}

		var msg tea.Msg
		select {
		case msg = <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("switch command did not return after Esc cancel")
		}

		m := program{app: app}
		_, _ = m.Update(msg)
		testassert.Eq(t, app.workInFlight, 0, "workInFlight must be released after Esc cancel")
		testassert.Eq(t, chdirCalls, 0)
		testassert.Eq(t, app.remoteSession, oldSession)
	})

	t.Run("budget expiry rejects late successful open with matching ID and origin", func(t *testing.T) {
		serverURL := "http://127.0.0.1:7979"
		proj := api.Project{
			ID:   config.ProjectIDForName("late-success-proj"),
			Name: "late-success-proj",
		}
		matchingSession := &remote.Session{
			Info:      proj,
			ServerURL: serverURL,
		}

		accepted, acceptedRemarks, acceptedErr := validateOverviewSwitchOutcome(
			t.Context(),
			t.Context(),
			proj.ID,
			serverURL,
			overviewOpenOutcome{session: matchingSession, remarks: []string{"ok remark"}},
		)
		testassert.NoErr(t, acceptedErr)
		testassert.Eq(t, accepted, matchingSession, "active budget must accept matching same-origin session")
		testassert.True(t, slices.Equal(acceptedRemarks, []string{"ok remark"}))

		expiredCtx, cancelExpired := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		defer cancelExpired()
		testassert.ErrIs(t, expiredCtx.Err(), context.DeadlineExceeded)

		rejected, rejectedRemarks, rejectedErr := validateOverviewSwitchOutcome(
			t.Context(),
			expiredCtx,
			proj.ID,
			serverURL,
			overviewOpenOutcome{session: matchingSession, remarks: []string{"late remark"}},
		)
		testassert.Nil(t, rejected, "result branch must deterministically reject matching session once budget expired")
		testassert.ErrIs(t, rejectedErr, context.DeadlineExceeded)
		testassert.True(t, slices.Equal(rejectedRemarks, []string{"late remark"}))

		canceledUserCtx, cancelUser := context.WithCancel(t.Context())
		cancelUser()
		canceledSess, _, canceledErr := validateOverviewSwitchOutcome(
			canceledUserCtx,
			expiredCtx,
			proj.ID,
			serverURL,
			overviewOpenOutcome{session: matchingSession},
		)
		testassert.Nil(t, canceledSess)
		testassert.ErrIs(t, canceledErr, context.Canceled)

		loadCfg := func(string) (*config.Config, error) {
			cfg := config.DefaultConfig()
			cfg.Server.URL = serverURL
			cfg.Project.Name = proj.Name
			return cfg, nil
		}

		observedDeadline := make(chan error, 1)
		returnedSuccess := make(chan struct{}, 1)
		lateSuccessOpener := func(ctx context.Context, _ *config.Config, _ string, _ remote.OpenOptions) (*remote.Session, error) {
			<-ctx.Done()
			observedDeadline <- ctx.Err()
			returnedSuccess <- struct{}{}
			return matchingSession, nil
		}

		session, _, err := openOverviewProjectWith(t.Context(), "/tmp/late", proj.ID, serverURL, 20*time.Millisecond, loadCfg, lateSuccessOpener)
		testassert.Nil(t, session, "expired budget must reject late successful session")
		testassert.ErrIs(t, err, context.DeadlineExceeded)

		select {
		case openErr := <-observedDeadline:
			testassert.ErrIs(t, openErr, context.DeadlineExceeded, "budget expiry must pass DeadlineExceeded rather than Canceled")
		case <-time.After(2 * time.Second):
			t.Fatal("controlled opener did not observe budget expiry")
		}
		select {
		case <-returnedSuccess:
		case <-time.After(2 * time.Second):
			t.Fatal("controlled opener did not return its matching session")
		}
	})

	t.Run("late local server startup success after timeout does not register project or refresh policy", func(t *testing.T) {
		home, rootDir, serverURL := setupUnreachableLocalServerFixture(t, "late-start-no-reg")
		projID := config.ProjectIDForName("late-start-no-reg")
		addr := strings.TrimPrefix(serverURL, "http://")

		oldTimeout := overviewSwitchTimeout
		overviewSwitchTimeout = 3 * time.Second
		t.Cleanup(func() { overviewSwitchTimeout = oldTimeout })

		var versionHits atomic.Int32
		var registerHits atomic.Int32
		late := newLateStartDouble(addr, newLateStartTestHandler(projID, "late-start-no-reg", &versionHits, &registerHits))

		fallbackCtx, cancelFallback := context.WithCancel(context.Background())
		t.Cleanup(cancelFallback)

		var (
			openMu     sync.Mutex
			openClosed bool
			openWG     sync.WaitGroup
			cmdWG      sync.WaitGroup
		)
		waitBackground := func() {
			openMu.Lock()
			openClosed = true
			openMu.Unlock()
			cmdWG.Wait()
			openWG.Wait()
		}

		restoreStarter := remote.UseServerStarterForTest(late.Start)
		registerLateStartCleanup(t, late, waitBackground, cancelFallback, restoreStarter)

		openDone := make(chan error, 1)
		oldSession := &remote.Session{Info: api.Project{ID: "p-cur", Name: "alpha"}, ServerURL: serverURL}
		app := openOverviewWithSnapshot(t, 120, 24, OverviewSnapshot{
			ServerURL:   serverURL,
			GeneratedAt: time.Date(2026, 12, 19, 17, 6, 0, 0, time.UTC),
			Projects: []OverviewProject{
				{ID: "p-cur", Name: "alpha", Current: true, LocalRoot: t.TempDir()},
				{ID: projID, Name: "late-start-no-reg", Current: false, LocalRoot: rootDir},
			},
		})
		app.remoteSession = oldSession
		app.projectName = "alpha"
		app.OpenProjectSession = func(ctx context.Context, root, expectedProjectID, expectedServerURL string) (*remote.Session, []string, error) {
			stopForward := context.AfterFunc(ctx, cancelFallback)
			defer stopForward()
			return openOverviewProjectWith(fallbackCtx, root, expectedProjectID, expectedServerURL, overviewSwitchTimeout, config.LoadFor, func(openCtx context.Context, cfg *config.Config, dir string, options remote.OpenOptions) (*remote.Session, error) {
				openMu.Lock()
				if openClosed {
					openMu.Unlock()
					return nil, context.Canceled
				}
				openWG.Add(1)
				openMu.Unlock()
				defer openWG.Done()
				s, err := remote.OpenWith(openCtx, cfg, dir, options)
				openDone <- err
				return s, err
			})
		}

		app.HandleKey("tab")
		app.HandleKey("enter")
		testassert.NotNil(t, app.Overview.dialog)
		app.HandleKey("enter")
		cmd := app.takePending()
		testassert.Eq(t, app.workInFlight, 1)

		done := make(chan tea.Msg, 1)
		cmdWG.Go(func() { done <- cmd() })

		select {
		case <-late.started:
		case <-time.After(5 * time.Second):
			t.Fatal("local server starter was not entered")
		}

		var msg tea.Msg
		select {
		case msg = <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("switch command did not return when budget expired")
		}

		m := program{app: app}
		_, _ = m.Update(msg)
		testassert.Eq(t, app.workInFlight, 0)
		testassert.NotNil(t, app.Overview)
		testassert.Contains(t, ansi.Strip(app.View()), context.DeadlineExceeded.Error())
		testassert.False(t, late.starterCanceled.Load(), "timeout must not cancel standalone local server startup")

		late.Release()

		var bgErr error
		select {
		case bgErr = <-openDone:
		case <-time.After(5 * time.Second):
			t.Fatal("background remote.OpenWith did not finish after late server startup")
		}

		testassert.ErrIs(t, bgErr, context.DeadlineExceeded)
		testassert.Eq(t, versionHits.Load(), int32(0), "late server startup must not trigger post-timeout version check")
		testassert.Eq(t, registerHits.Load(), int32(0), "late server startup must not send POST /api/v1/projects")
		_, policyDirErr := os.Stat(filepath.Join(home, "policies"))
		testassert.True(t, os.IsNotExist(policyDirErr), "late server startup must not write policy cache")
	})

	t.Run("late local server startup early exit before release cleans up starter and listener", func(t *testing.T) {
		_, rootDir, serverURL := setupUnreachableLocalServerFixture(t, "late-start-early-exit")
		projID := config.ProjectIDForName("late-start-early-exit")
		addr := strings.TrimPrefix(serverURL, "http://")

		oldTimeout := overviewSwitchTimeout
		overviewSwitchTimeout = 5 * time.Second
		t.Cleanup(func() { overviewSwitchTimeout = oldTimeout })

		var versionHits atomic.Int32
		var registerHits atomic.Int32
		handler := newLateStartTestHandler(projID, "late-start-early-exit", &versionHits, &registerHits)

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

		openDone := make(chan error, 1)
		done := make(chan tea.Msg, 1)
		var openExited atomic.Bool
		var cmdExited atomic.Bool
		var restored atomic.Bool
		var exitedBeforeRestore atomic.Bool
		var cleanupDone <-chan struct{}

		t.Run("early return before release triggers automatic cleanup", func(t *testing.T) {
			var (
				openMu     sync.Mutex
				openClosed bool
				openWG     sync.WaitGroup
				cmdWG      sync.WaitGroup
			)
			waitBackground := func() {
				openMu.Lock()
				openClosed = true
				openMu.Unlock()
				cmdWG.Wait()
				openWG.Wait()
			}

			restoreStarter := remote.UseServerStarterForTest(late.Start)
			cleanupDone = registerLateStartCleanup(t, late, waitBackground, cancelFallback, func() {
				exitedBeforeRestore.Store(openExited.Load() && cmdExited.Load())
				restoreStarter()
				restored.Store(true)
			})

			oldSession := &remote.Session{Info: api.Project{ID: "p-cur", Name: "alpha"}, ServerURL: serverURL}
			app := openOverviewWithSnapshot(t, 120, 24, OverviewSnapshot{
				ServerURL:   serverURL,
				GeneratedAt: time.Date(2026, 12, 19, 17, 7, 0, 0, time.UTC),
				Projects: []OverviewProject{
					{ID: "p-cur", Name: "alpha", Current: true, LocalRoot: t.TempDir()},
					{ID: projID, Name: "late-start-early-exit", Current: false, LocalRoot: rootDir},
				},
			})
			app.remoteSession = oldSession
			app.projectName = "alpha"
			app.OpenProjectSession = func(ctx context.Context, root, expectedProjectID, expectedServerURL string) (*remote.Session, []string, error) {
				stopForward := context.AfterFunc(ctx, cancelFallback)
				defer stopForward()
				return openOverviewProjectWith(fallbackCtx, root, expectedProjectID, expectedServerURL, overviewSwitchTimeout, config.LoadFor, func(openCtx context.Context, cfg *config.Config, dir string, options remote.OpenOptions) (*remote.Session, error) {
					openMu.Lock()
					if openClosed {
						openMu.Unlock()
						return nil, context.Canceled
					}
					openWG.Add(1)
					openMu.Unlock()
					defer openWG.Done()
					defer openExited.Store(true)
					s, err := remote.OpenWith(openCtx, cfg, dir, options)
					openDone <- err
					return s, err
				})
			}

			app.HandleKey("tab")
			app.HandleKey("enter")
			testassert.NotNil(t, app.Overview.dialog)
			app.HandleKey("enter")
			cmd := app.takePending()
			cmdWG.Go(func() {
				defer cmdExited.Store(true)
				done <- cmd()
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
		testassert.True(t, exitedBeforeRestore.Load(), "cleanup must wait for background switch and OpenWith before restoring global starter")
		testassert.False(t, late.starterCanceled.Load(), "early-exit cleanup must unblock starter via release, not fallback cancel")
		select {
		case <-openDone:
		default:
			t.Fatal("background remote.OpenWith did not exit before automatic cleanup returned")
		}
		select {
		case <-done:
		default:
			t.Fatal("switch command did not exit before automatic cleanup returned")
		}
		assertTCPAddrNotListening(t, addr)
		testassert.Eq(t, versionHits.Load(), int32(0))
		testassert.Eq(t, registerHits.Load(), int32(0))
	})

	t.Run("timeout preserves already collected remarks in overview preview", func(t *testing.T) {
		serverURL := "http://127.0.0.1:7980"
		proj := api.Project{
			ID:   config.ProjectIDForName("remark-timeout-proj"),
			Name: "remark-timeout-proj",
		}
		loadCfg := func(string) (*config.Config, error) {
			cfg := config.DefaultConfig()
			cfg.Server.URL = serverURL
			cfg.Project.Name = proj.Name
			return cfg, nil
		}

		remarkSent := make(chan struct{})
		releaseOpener := make(chan struct{})
		closeRelease := sync.OnceFunc(func() { close(releaseOpener) })
		t.Cleanup(closeRelease)
		openerExited := make(chan struct{})

		controlledOpener := func(_ context.Context, _ *config.Config, _ string, options remote.OpenOptions) (*remote.Session, error) {
			defer close(openerExited)
			if options.OnRemark != nil {
				options.OnRemark("worker_start_failed", "worker failed before register")
			}
			close(remarkSent)
			<-releaseOpener
			if options.OnRemark != nil {
				options.OnRemark("late_remark", "late diagnostic after timeout")
			}
			return nil, context.DeadlineExceeded
		}

		app := openOverviewWithSnapshot(t, 140, 24, OverviewSnapshot{
			ServerURL:   serverURL,
			GeneratedAt: time.Date(2026, 12, 19, 17, 8, 0, 0, time.UTC),
			Projects: []OverviewProject{
				{ID: "p-cur", Name: "alpha", Current: true, LocalRoot: t.TempDir()},
				{ID: proj.ID, Name: proj.Name, Current: false, LocalRoot: t.TempDir()},
			},
		})
		app.OpenProjectSession = func(ctx context.Context, root, expectedProjectID, expectedServerURL string) (*remote.Session, []string, error) {
			return openOverviewProjectWith(ctx, root, expectedProjectID, expectedServerURL, 50*time.Millisecond, loadCfg, controlledOpener)
		}

		app.HandleKey("tab")
		app.HandleKey("enter")
		testassert.NotNil(t, app.Overview.dialog)
		app.HandleKey("enter")
		cmd := app.takePending()
		testassert.Eq(t, app.workInFlight, 1)

		done := make(chan tea.Msg, 1)
		go func() { done <- cmd() }()

		select {
		case <-remarkSent:
		case <-time.After(2 * time.Second):
			t.Fatal("controlled opener did not emit remark")
		}

		var msg tea.Msg
		select {
		case msg = <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("switch command did not return on timeout")
		}

		m := program{app: app}
		_, _ = m.Update(msg)

		testassert.Eq(t, app.workInFlight, 0)
		testassert.NotNil(t, app.Overview)
		plain := ansi.Strip(app.View())
		testassert.Contains(t, plain, context.DeadlineExceeded.Error())
		testassert.Contains(t, plain, "worker failed before register")

		closeRelease()
		select {
		case <-openerExited:
		case <-time.After(2 * time.Second):
			t.Fatal("controlled opener did not exit")
		}
	})
}

func TestOverviewUnregisteredNarrow20ColsPreservesProjectNamesAndShortTag(t *testing.T) {
	snap := OverviewSnapshot{
		GeneratedAt: time.Date(2026, 12, 19, 17, 10, 0, 0, time.UTC),
		Projects: []OverviewProject{
			{ID: "p-alpha", Name: "alpha-service", Current: false, LocalRoot: ""},
			{ID: "p-beta", Name: "beta-worker", Current: false, LocalRoot: ""},
		},
	}

	for _, lang := range []string{"en", "cn"} {
		t.Run(lang, func(t *testing.T) {
			t.Cleanup(func() { config.BindConfigLanguage(nil) })
			config.BindConfigLanguage(&config.Config{Language: lang})

			app := openOverviewWithSnapshot(t, 20, 20, snap)
			plain := ansi.Strip(app.View())
			var topBorders []string
			for _, line := range strings.Split(plain, "\n") {
				if strings.HasPrefix(line, borderTopLeft) {
					topBorders = append(topBorders, line)
				}
			}
			testassert.Eq(t, len(topBorders), 2)
			testassert.NotEq(t, topBorders[0], topBorders[1], "two unregistered idle projects at 20 cols must have distinguishable headers")

			shortTag := "[" + config.Text("tui.overview_project_unregistered_short") + "]"
			testassert.Contains(t, topBorders[0], "alph", "first project name must stay recognizable at 20 cols: %q", topBorders[0])
			testassert.Contains(t, topBorders[0], shortTag, "first project must display short unregistered marker: %q", topBorders[0])

			testassert.Contains(t, topBorders[1], "beta", "second project name must stay recognizable at 20 cols: %q", topBorders[1])
			testassert.Contains(t, topBorders[1], shortTag, "second project must display short unregistered marker: %q", topBorders[1])

			for i, border := range topBorders {
				testassert.Eq(t, displayWidth(border), 20, "border %d must fit exact 20-column width: %q", i, border)
			}
		})
	}
}
