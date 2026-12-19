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

func TestOpenWithStopAfterStartDeadlineSkipsRegistrationAfterLateStart(t *testing.T) {
	home := t.TempDir()
	t.Setenv(EnvClientHome, home)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	testassert.NoErr(t, err)
	addr := ln.Addr().String()
	_ = ln.Close()
	serverURL := "http://" + addr

	projName := "late-deadline-proj"
	dataDir, err := servicectl.DataDir("")
	testassert.NoErr(t, err)
	projStoreDir := filepath.Join(dataDir, "projects", api.ProjectDirName(projName))
	testassert.NoErr(t, os.MkdirAll(projStoreDir, 0o700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(projStoreDir, board.ProjectStoreFilename), []byte("stub"), 0o600))

	cfg := config.DefaultConfig()
	cfg.Server.URL = serverURL
	cfg.Project.Name = projName
	workDir := t.TempDir()

	restoreQuestions := SuspendServerQuestions()
	t.Cleanup(restoreQuestions)

	var versionHits atomic.Int32
	var registerHits atomic.Int32
	started := make(chan struct{})
	allowLateSuccess := make(chan struct{})
	closeAllow := sync.OnceFunc(func() { close(allowLateSuccess) })
	t.Cleanup(closeAllow)

	var lateSrv *http.Server
	var lateLn net.Listener
	t.Cleanup(func() {
		if lateSrv != nil {
			_ = lateSrv.Close()
		}
		if lateLn != nil {
			_ = lateLn.Close()
		}
	})

	restoreStarter := UseServerStarterForTest(func(ctx context.Context, _ servicectl.StartOptions) (api.ServerInfo, error) {
		close(started)
		select {
		case <-ctx.Done():
			return api.ServerInfo{}, ctx.Err()
		case <-allowLateSuccess:
		}
		l, listenErr := net.Listen("tcp", addr)
		if listenErr != nil {
			return api.ServerInfo{}, listenErr
		}
		lateLn = l
		lateSrv = &http.Server{
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			}),
		}
		go func() { _ = lateSrv.Serve(l) }()
		return api.ServerInfo{}, nil
	})
	t.Cleanup(restoreStarter)

	timeoutCtx, cancelTimeout := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancelTimeout()
	openCtx := servicectl.WithCancelParent(timeoutCtx, t.Context())

	type openResult struct {
		session *Session
		err     error
	}
	done := make(chan openResult, 1)
	go func() {
		s, openErr := OpenWith(openCtx, cfg, workDir, OpenOptions{StopAfterStartDeadline: true})
		done <- openResult{session: s, err: openErr}
	}()

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("local server starter was not entered")
	}

	<-timeoutCtx.Done()
	closeAllow()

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
