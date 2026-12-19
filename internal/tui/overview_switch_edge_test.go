package tui

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	_, _ = m.Update(runSingleCmd(t, app.takePending()))

	testassert.Eq(t, chdirCalls, 0, "applyOverviewSwitch must also reject returned session from different server origin")
	testassert.Eq(t, app.remoteSession, sessionA, "old session must remain attached when returned session origin differs")
	testassert.NotNil(t, app.Overview)
	testassert.Contains(t, ansi.Strip(app.View()), config.Text("tui.overview_switch_server_mismatch"))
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

		app.HandleKey("j")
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
		testassert.Contains(t, ansi.Strip(app.View()), context.DeadlineExceeded.Error())

		time.Sleep(100 * time.Millisecond)
		testassert.False(t, starterCanceled.Load(), "timeout must not cancel the standalone local server startup context")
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

		app.HandleKey("j")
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
		testassert.Nil(t, app.Overview)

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
			return &remote.Session{
				Info:      proj,
				ServerURL: serverURL,
			}, nil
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

		syncExpiredOpener := func(ctx context.Context, _ *config.Config, _ string, _ remote.OpenOptions) (*remote.Session, error) {
			<-ctx.Done()
			return &remote.Session{
				Info:      proj,
				ServerURL: serverURL,
			}, nil
		}
		for range 16 {
			s, _, openErr := openOverviewProjectWith(t.Context(), "/tmp/late", proj.ID, serverURL, 0, loadCfg, syncExpiredOpener)
			testassert.Nil(t, s, "already-expired budget must reject matching successful session even if done wins select")
			testassert.ErrIs(t, openErr, context.DeadlineExceeded)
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
			testassert.Contains(t, topBorders[0], " 0 ", "first project badge must remain visible: %q", topBorders[0])

			testassert.Contains(t, topBorders[1], "beta", "second project name must stay recognizable at 20 cols: %q", topBorders[1])
			testassert.Contains(t, topBorders[1], shortTag, "second project must display short unregistered marker: %q", topBorders[1])
			testassert.Contains(t, topBorders[1], " 0 ", "second project badge must remain visible: %q", topBorders[1])

			for i, border := range topBorders {
				testassert.Eq(t, displayWidth(border), 20, "border %d must fit exact 20-column width: %q", i, border)
			}
		})
	}
}
