//go:build windows

package servicecmd

import (
	"context"
	"encoding/json"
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

	"golang.org/x/sys/windows"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/svcinstall"
)

func windowsShortPath(t *testing.T, longPath string) string {
	t.Helper()
	src, err := windows.UTF16PtrFromString(longPath)
	if err != nil {
		t.Fatal(err)
	}
	n, err := windows.GetShortPathName(src, nil, 0)
	if err != nil || n == 0 {
		t.Skipf("8.3 short path unavailable for %s: %v", longPath, err)
	}
	buf := make([]uint16, n)
	if _, err := windows.GetShortPathName(src, &buf[0], n); err != nil {
		t.Skipf("8.3 short path failed for %s: %v", longPath, err)
	}
	short := windows.UTF16ToString(buf)
	if strings.EqualFold(filepath.Clean(short), filepath.Clean(longPath)) {
		t.Skipf("volume has 8.3 short names disabled for %s", longPath)
	}
	idLong, err := fs.DirectoryIdentity(filepath.Dir(longPath), longPath)
	if err != nil {
		t.Fatal(err)
	}
	idShort, err := fs.DirectoryIdentity(filepath.Dir(short), short)
	if err != nil || idLong != idShort {
		t.Fatalf("short path %q does not match long path %q identity: %v", short, longPath, err)
	}
	return short
}

func openExclusiveWriteLog(t *testing.T, logPath string) windows.Handle {
	t.Helper()
	p, err := windows.UTF16PtrFromString(logPath)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(p, windows.FILE_APPEND_DATA, windows.FILE_SHARE_READ, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestInstallWindowsSchema1UpgradeWith8dot3ShortName(t *testing.T) {
	t.Run("worker", func(t *testing.T) {
		longHome := filepath.Join(t.TempDir(), "KanderClientLongDirectory")
		if err := os.MkdirAll(longHome, 0o700); err != nil {
			t.Fatal(err)
		}
		shortHome := windowsShortPath(t, longHome)
		t.Setenv(config.EnvClientHome, shortHome)
		t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
		t.Setenv("KANDER_MANAGED", "")

		savedEntry, savedPackaged := globalEntry, packaged
		savedPoll, savedReadyPoll, savedReady := workerStopPoll, readyPoll, readyTimeout
		t.Cleanup(func() {
			globalEntry, packaged = savedEntry, savedPackaged
			workerStopPoll, readyPoll, readyTimeout = savedPoll, savedReadyPoll, savedReady
		})
		packaged = func() bool { return false }
		workerStopPoll = 2 * time.Millisecond
		readyPoll = 2 * time.Millisecond
		readyTimeout = 2 * time.Second

		entry := filepath.Join(t.TempDir(), "kander.exe")
		if err := os.WriteFile(entry, []byte("binary"), 0o755); err != nil {
			t.Fatal(err)
		}
		globalEntry = func() (string, error) { return entry, nil }

		var lockMu sync.Mutex
		var heldLock *fs.ExclusiveLock
		var heldFile *os.File
		hold := func(dir string, managed bool) {
			lockMu.Lock()
			defer lockMu.Unlock()
			file, err := fs.OpenLockFile(dir, filepath.Join(dir, remote.WorkerLockName))
			if err != nil {
				t.Fatal(err)
			}
			l, taken, err := fs.TryLockExclusive(file)
			if err != nil || !taken {
				_ = file.Close()
				t.Fatalf("worker.lock: %v %v", taken, err)
			}
			heldLock, heldFile = l, file
			if err := remote.WriteWorkerRecord(dir, remote.WorkerRecord{Version: "2.0.0-beta.30", PID: 4242, Executable: entry, Managed: managed}); err != nil {
				t.Fatal(err)
			}
		}
		release := func() {
			lockMu.Lock()
			defer lockMu.Unlock()
			if heldLock != nil {
				_ = heldLock.Unlock()
				heldLock = nil
			}
			if heldFile != nil {
				_ = heldFile.Close()
				heldFile = nil
			}
		}
		t.Cleanup(release)
		hold(longHome, false)

		logHandle := openExclusiveWriteLog(t, filepath.Join(longHome, "worker.log"))
		var logClosed atomic.Bool
		closeLog := func() {
			if logClosed.CompareAndSwap(false, true) {
				_ = windows.CloseHandle(logHandle)
			}
		}
		t.Cleanup(closeLog)

		legacyMarker, err := json.Marshal(struct {
			Schema int `json:"schema"`
			svcinstall.Spec
		}{
			Schema: 1,
			Spec: svcinstall.Spec{
				Kind:       svcinstall.KindWorker,
				Executable: entry,
				Args:       remote.WorkerArguments(),
				ClientHome: longHome,
				WorkDir:    longHome,
				LogPath:    filepath.Join(longHome, "worker.log"),
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		registered := []byte("<?xml version=\"1.0\" encoding=\"UTF-16\"?>\n<Task><RegistrationInfo><Description>Kander worker. kander-service: " + string(legacyMarker) + "</Description></RegistrationInfo></Task>\n")
		var mu sync.Mutex
		svcinstall.UseForTest(t, svcinstall.TestPlatform{
			GOOS: "windows",
			User: `HOST\alice`,
			Temp: t.TempDir(),
			Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
				line := strings.Join(append([]string{name}, args...), " ")
				switch {
				case strings.HasPrefix(line, "schtasks /Query /TN kander-worker /XML"):
					mu.Lock()
					defer mu.Unlock()
					return registered, nil
				case strings.HasPrefix(line, "schtasks /Create"):
					data, err := os.ReadFile(args[4])
					if err != nil {
						return nil, err
					}
					mu.Lock()
					registered = data
					mu.Unlock()
					return nil, nil
				case line == "schtasks /Run /TN kander-worker":
					hold(shortHome, true)
					return nil, nil
				}
				return nil, nil
			},
		})

		watchCtx, cancelWatch := context.WithCancel(t.Context())
		defer cancelWatch()
		stopped := make(chan struct{})
		go func() {
			defer close(stopped)
			for {
				if _, found, _ := remote.ReadWorkerStopRequest(longHome); found {
					closeLog()
					release()
					return
				}
				select {
				case <-watchCtx.Done():
					return
				case <-time.After(2 * time.Millisecond):
				}
			}
		}()

		result, err := Install(t.Context(), svcinstall.KindWorker, ServerOptions{})
		cancelWatch()
		<-stopped
		if err != nil {
			t.Fatalf("8.3 worker upgrade failed: %v", err)
		}
		if !result.Changed || !result.Restarted || !strings.Contains(result.Stopped, "4242") {
			t.Fatalf("result=%+v", result)
		}
		if recheck, err := svcinstall.Prepare(t.Context(), svcinstall.Spec{
			Kind:       svcinstall.KindWorker,
			Executable: entry,
			Args:       remote.WorkerArguments(),
			ClientHome: shortHome,
			WorkDir:    shortHome,
			LogPath:    filepath.Join(shortHome, "worker.log"),
		}); err != nil || !recheck.Found || recheck.Changed || recheck.PreviousSchema != 2 {
			t.Fatalf("schema 2 recheck: %+v %v", recheck, err)
		}
		if st, err := remote.InspectWorker(shortHome); err != nil || st.Run != remote.WorkerRunning || !st.Record.Managed {
			t.Fatalf("upgraded worker status: %+v %v", st, err)
		}
	})

	t.Run("server", func(t *testing.T) {
		longData := filepath.Join(t.TempDir(), "KanderServerDataLongDirectory")
		if err := os.MkdirAll(longData, 0o700); err != nil {
			t.Fatal(err)
		}
		shortData := windowsShortPath(t, longData)
		t.Setenv(config.EnvClientHome, filepath.Join(t.TempDir(), "client"))
		t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
		t.Setenv("KANDER_MANAGED", "")

		savedEntry, savedPackaged, savedAwait := globalEntry, packaged, awaitServerReady
		t.Cleanup(func() { globalEntry, packaged, awaitServerReady = savedEntry, savedPackaged, savedAwait })
		packaged = func() bool { return false }

		entry := filepath.Join(t.TempDir(), "kander.exe")
		if err := os.WriteFile(entry, []byte("binary"), 0o755); err != nil {
			t.Fatal(err)
		}
		globalEntry = func() (string, error) { return entry, nil }

		logHandle := openExclusiveWriteLog(t, filepath.Join(longData, "server.log"))
		var logClosed atomic.Bool
		closeLog := func() {
			if logClosed.CompareAndSwap(false, true) {
				_ = windows.CloseHandle(logHandle)
			}
		}
		t.Cleanup(closeLog)

		listen := freeListen(t)
		l, err := net.Listen("tcp", listen)
		if err != nil {
			t.Fatal(err)
		}
		var oldSrv *httptest.Server
		oldSrv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			switch req.URL.Path {
			case "/api/v1/server":
				_ = json.NewEncoder(w).Encode(api.ServerInfo{DataDir: longData, PID: 777})
			case "/api/v1/health":
				_ = json.NewEncoder(w).Encode(api.Health{Ready: true})
			case "/api/v1/server/shutdown":
				closeLog()
				w.WriteHeader(http.StatusAccepted)
				go oldSrv.Close()
			}
		}))
		oldSrv.Listener.Close()
		oldSrv.Listener = l
		oldSrv.Start()
		t.Cleanup(oldSrv.Close)

		if err := fs.WriteTextAtomic(longData, filepath.Join(longData, api.AdminTokenFile), `{"token":"`+strings.Repeat("a", 64)+`"}`, false); err != nil {
			t.Fatal(err)
		}
		rec, _ := json.Marshal(servicectl.ListenRecord{Listen: listen, PID: 777, Managed: false})
		if err := os.WriteFile(filepath.Join(longData, servicectl.ListenRecordName), rec, 0o600); err != nil {
			t.Fatal(err)
		}

		legacyMarker, err := json.Marshal(struct {
			Schema int `json:"schema"`
			svcinstall.Spec
		}{
			Schema: 1,
			Spec: svcinstall.Spec{
				Kind:       svcinstall.KindServer,
				Executable: entry,
				Args:       servicectl.ServerStartArguments(longData, servicectl.StartOptions{Listen: listen, TTL: api.DefaultTTL, Renew: api.DefaultRenewInterval}),
				WorkDir:    longData,
				LogPath:    filepath.Join(longData, "server.log"),
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		registered := []byte("<?xml version=\"1.0\" encoding=\"UTF-16\"?>\n<Task><RegistrationInfo><Description>Kander server. kander-service: " + string(legacyMarker) + "</Description></RegistrationInfo></Task>\n")
		var mu sync.Mutex
		var newSrv *fakeServer
		svcinstall.UseForTest(t, svcinstall.TestPlatform{
			GOOS: "windows",
			User: `HOST\alice`,
			Temp: t.TempDir(),
			Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
				line := strings.Join(append([]string{name}, args...), " ")
				switch {
				case strings.HasPrefix(line, "schtasks /Query /TN kander-server /XML"):
					mu.Lock()
					defer mu.Unlock()
					return registered, nil
				case strings.HasPrefix(line, "schtasks /Create"):
					data, err := os.ReadFile(args[4])
					if err != nil {
						return nil, err
					}
					mu.Lock()
					registered = data
					mu.Unlock()
					return nil, nil
				case line == "schtasks /Run /TN kander-server":
					newSrv = serveAt(t, listen, shortData, 778, true)
					return nil, nil
				}
				return nil, nil
			},
		})
		awaitServerReady = func(context.Context, svcinstall.Spec, time.Time, bool, func(servicectl.StartupProgress)) error {
			if newSrv == nil {
				return errors.New("server not started as managed")
			}
			return nil
		}

		result, err := Install(t.Context(), svcinstall.KindServer, ServerOptions{Listen: listen, DataDir: shortData, TTL: api.DefaultTTL, Renew: api.DefaultRenewInterval})
		if err != nil {
			t.Fatalf("8.3 server upgrade failed: %v", err)
		}
		if !result.Changed || !result.Restarted || !strings.Contains(result.Stopped, "777") {
			t.Fatalf("result=%+v", result)
		}
		if !logClosed.Load() {
			t.Fatal("legacy server was not stopped before ensureLog")
		}
		if recheck, err := svcinstall.Prepare(t.Context(), svcinstall.Spec{
			Kind:       svcinstall.KindServer,
			Executable: entry,
			Args:       servicectl.ServerStartArguments(shortData, servicectl.StartOptions{Listen: listen, TTL: api.DefaultTTL, Renew: api.DefaultRenewInterval}),
			ClientHome: os.Getenv(config.EnvClientHome),
			WorkDir:    shortData,
			LogPath:    filepath.Join(shortData, "server.log"),
		}); err != nil || !recheck.Found || recheck.Changed || recheck.PreviousSchema != 2 {
			t.Fatalf("schema 2 server recheck: %+v %v", recheck, err)
		}
		if st := Inspect(t.Context(), []svcinstall.Kind{svcinstall.KindServer})[0]; !st.Running || !st.Managed {
			t.Fatalf("upgraded server status: %+v", st)
		}
	})
}
