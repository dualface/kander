package remote

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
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
