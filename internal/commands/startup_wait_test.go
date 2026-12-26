package commands

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestServerStartJSONSuppressesStartupProgressOnStderr(t *testing.T) {
	t.Setenv("KANDER_CONFIG", filepath.Join(t.TempDir(), "config.json"))
	dataDir := t.TempDir()

	probe, err := net.Listen("tcp", "127.0.0.1:0")
	testassert.NoErr(t, err)
	listen := probe.Addr().String()
	probe.Close()

	lockFile, err := fs.OpenLockFile(dataDir, filepath.Join(dataDir, servicectl.DataLockName))
	testassert.NoErr(t, err)
	defer lockFile.Close()
	lock, err := fs.LockExclusive(lockFile)
	testassert.NoErr(t, err)
	defer lock.Unlock()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	rawProg, err := json.Marshal(servicectl.StartupProgress{
		Schema: 1, PID: 404, StartedAt: now, UpdatedAt: now,
		Step: servicectl.StartupStepProjects, ProjectIndex: 1, ProjectTotal: 1, Project: "demo",
	})
	testassert.NoErr(t, err)
	testassert.NoErr(t, fs.WriteTextAtomicPrivate(dataDir, filepath.Join(dataDir, servicectl.StartupProgressName), string(rawProg)+"\n", true))

	var srv *httptest.Server
	t.Cleanup(func() {
		if srv != nil {
			srv.Close()
		}
	})
	go func() {
		time.Sleep(120 * time.Millisecond)
		l, err := net.Listen("tcp", listen)
		if err != nil {
			return
		}
		s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v1/server":
				_ = json.NewEncoder(w).Encode(api.ServerInfo{URL: "http://" + listen, Listen: listen, DataDir: dataDir, PID: 404, Version: "dev"})
			case "/api/v1/health":
				_ = json.NewEncoder(w).Encode(api.Health{Ready: true})
			}
		}))
		s.Listener.Close()
		s.Listener = l
		s.Start()
		srv = s
		doneProg, _ := json.Marshal(servicectl.StartupProgress{
			Schema: 1, PID: 404, StartedAt: now, UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano),
			Step: servicectl.StartupStepReady,
		})
		_ = fs.WriteTextAtomicPrivate(dataDir, filepath.Join(dataDir, servicectl.StartupProgressName), string(doneProg)+"\n", true)
	}()

	cmd := NewServerCommand(func(context.Context, server.Options, string) error { return nil })
	code, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(cmd, "--json", "start", "--data", dataDir, "--listen", listen)
	})
	testassert.Eq(t, code, 0, "exit code (stdout=%s stderr=%s)", stdout, stderr)
	testassert.Eq(t, stderr, "", "stderr must remain empty in --json mode")
	var got api.ServerInfo
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &got))
	testassert.Eq(t, got.PID, 404, "json result pid")
}
