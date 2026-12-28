package servicectl

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/svcinstall"
)

type msixRouteStartupAPI struct {
	mu          sync.Mutex
	state       svcinstall.MSIXStartupState
	enableCalls int
}

func (a *msixRouteStartupAPI) State(_ context.Context, _ string) (svcinstall.MSIXStartupState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state, nil
}

func (a *msixRouteStartupAPI) Enable(_ context.Context, _ string) (svcinstall.MSIXStartupState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.enableCalls++
	if a.state == svcinstall.MSIXStartupDisabled {
		a.state = svcinstall.MSIXStartupEnabled
	}
	return a.state, nil
}

func (a *msixRouteStartupAPI) Disable(_ context.Context, _ string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state == svcinstall.MSIXStartupEnabled {
		a.state = svcinstall.MSIXStartupDisabled
	}
	return nil
}

func TestMSIXServiceRoutingConflictsStopAndIsolation(t *testing.T) {
	base := t.TempDir()
	clientHome := filepath.Join(base, "client-home")
	dataDir := filepath.Join(base, "server-data")
	exe := filepath.Join(base, "kander.exe")
	for _, d := range []string{clientHome, dataDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(exe, []byte("kander"), 0o700); err != nil {
		t.Fatal(err)
	}

	var (
		ready      atomic.Bool
		startCalls atomic.Int32
		stopCalls  atomic.Int32
	)
	const pfn = "Kander.LocalTest_ctlroute"
	var listenAddr string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !ready.Load() {
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
					return
				}
			}
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/health":
			_, _ = w.Write([]byte(`{"ready":true}`))
		case "/api/v1/server":
			_ = json.NewEncoder(w).Encode(api.ServerInfo{
				Version: "2.0.5",
				DataDir: dataDir,
				Listen:  listenAddr,
				PID:     9100,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	listenAddr = strings.TrimPrefix(srv.URL, "http://")

	startupAPI := &msixRouteStartupAPI{state: svcinstall.MSIXStartupDisabled}
	mgr := &svcinstall.MSIXManager{
		RootDir:           filepath.Join(base, "msix-services"),
		PackageFamilyName: func() (string, bool) { return pfn, true },
		Executable:        func() (string, error) { return exe, nil },
		DefaultClientHome: func() (string, error) { return clientHome, nil },
		StartupAPI:        startupAPI,
		Runtime: map[svcinstall.Kind]svcinstall.MSIXRoleRuntime{
			svcinstall.KindServer: {
				Probe: func(context.Context, svcinstall.Spec) (svcinstall.MSIXProcessStatus, error) {
					if !ready.Load() {
						return svcinstall.MSIXProcessStatus{}, nil
					}
					return svcinstall.MSIXProcessStatus{Running: true, Managed: true, MSIXOwner: pfn, PID: 9100}, nil
				},
				Stop: func(context.Context, svcinstall.Spec) error {
					stopCalls.Add(1)
					ready.Store(false)
					return nil
				},
			},
		},
		SupervisorSpawner: func(context.Context, string, svcinstall.Kind, uint64) error {
			startCalls.Add(1)
			ready.Store(true)
			return nil
		},
	}
	svcinstall.UseMSIXForTest(t, mgr)
	t.Setenv("KANDER_CLIENT_HOME", clientHome)

	if _, ok, err := svcinstall.ManagedFor(t.Context(), svcinstall.KindServer); err != nil || ok {
		t.Fatalf("unregistered MSIX role must not claim ManagedFor: ok=%v err=%v", ok, err)
	}

	if _, err := mgr.InstallServer(t.Context(), svcinstall.MSIXServerConfig{
		DataDir:    dataDir,
		Listen:     listenAddr,
		TTL:        "1m30s",
		Renew:      "30s",
		ClientHome: clientHome,
		LogPath:    filepath.Join(dataDir, "server.log"),
	}, false); err != nil {
		t.Fatal(err)
	}

	ctl := Controller{Executable: "/nonexistent/kander", Timeout: 2 * time.Second}
	if _, err := ctl.Start(t.Context(), StartOptions{DataDir: filepath.Join(base, "other-data"), ExplicitData: true, Listen: listenAddr, TTL: time.Minute, Renew: 10 * time.Second}); err == nil || !strings.Contains(err.Error(), "--data") {
		t.Fatalf("expected --data conflict error, got %v", err)
	}
	if _, err := ctl.Start(t.Context(), StartOptions{DataDir: dataDir, Listen: "127.0.0.1:19999", ExplicitListen: true, TTL: time.Minute, Renew: 10 * time.Second}); err == nil || !strings.Contains(err.Error(), "--listen") {
		t.Fatalf("expected --listen conflict error, got %v", err)
	}

	startupAPI.mu.Lock()
	startupAPI.state = svcinstall.MSIXStartupDisabledByUser
	enablesBefore := startupAPI.enableCalls
	startupAPI.mu.Unlock()

	info, err := ctl.Start(t.Context(), StartOptions{DataDir: dataDir, Listen: listenAddr, TTL: 90 * time.Second, Renew: 30 * time.Second})
	if err != nil || info.PID != 9100 || startCalls.Load() != 1 {
		t.Fatalf("managed start failed: info=%+v starts=%d err=%v", info, startCalls.Load(), err)
	}
	startupAPI.mu.Lock()
	if startupAPI.enableCalls != enablesBefore || startupAPI.state != svcinstall.MSIXStartupDisabledByUser {
		t.Fatalf("Start must not re-enable user-disabled StartupTask: calls=%d state=%s", startupAPI.enableCalls, startupAPI.state)
	}
	startupAPI.mu.Unlock()

	running, err := ctl.Stop(t.Context(), srv.URL)
	if err != nil || !running || stopCalls.Load() != 1 {
		t.Fatalf("managed stop failed: running=%v stops=%d err=%v", running, stopCalls.Load(), err)
	}
	st, err := mgr.InspectRole(t.Context(), svcinstall.KindServer)
	if err != nil || !st.Registered {
		t.Fatalf("Stop must preserve login registration intent: %+v %v", st, err)
	}

	t.Setenv("KANDER_CLIENT_HOME", filepath.Join(base, "another-client"))
	if _, ok, err := svcinstall.ManagedFor(t.Context(), svcinstall.KindServer); err != nil || ok {
		t.Fatalf("other KANDER_CLIENT_HOME must stay isolated: ok=%v err=%v", ok, err)
	}
}
