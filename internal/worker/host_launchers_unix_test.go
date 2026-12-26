//go:build unix

package worker

import (
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func listenFakeHerdrCore(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "hc-*")
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "c.sock")
	listener, err := net.Listen("unix", sock)
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	return sock
}

func TestHostBeatDiscoversLiveBackgroundLaunchers(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: logger})
	testassert.NoErr(t, err)
	defer srv.Close()

	var mu sync.Mutex
	var captured []api.HostHeartbeat
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == api.HostHeartbeatRoute {
			body, err := io.ReadAll(r.Body)
			testassert.NoErr(t, err)
			var hb api.HostHeartbeat
			testassert.NoErr(t, json.Unmarshal(body, &hb))
			mu.Lock()
			captured = append(captured, hb)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.HostHeartbeatResult{Host: api.Host{ClientID: hb.ClientID, Name: hb.Name}})
			return
		}
		srv.Handler().ServeHTTP(w, r)
	}))
	defer hs.Close()

	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	testassert.NoErr(t, testassert.ErrOf(config.Save(config.DefaultConfig())))

	home := filepath.Join(t.TempDir(), "client")
	id, err := remote.ClientID(home)
	testassert.NoErr(t, err)
	c, err := client.New(hs.URL, id)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(c.Register(t.Context(), "app", "https://example.invalid/app.git")))

	repo := filepath.Join(t.TempDir(), "app")
	for _, args := range [][]string{{"init", "-q", repo}, {"-C", repo, "remote", "add", "origin", "https://example.invalid/app.git"}} {
		out, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput()
		testassert.NoErr(t, err, "git %v: %s", args, out)
	}
	testkit.WriteFile(t, filepath.Join(repo, config.OverlayFilename), `{"server":{"url":"`+hs.URL+`"},"project":{"name":"app"}}`)
	testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(home, hs.URL, api.ProjectID("app"), "app", repo, time.Now())))

	gitBin, err := exec.LookPath("git")
	testassert.NoErr(t, err)
	fakeBin := t.TempDir()
	hcMarker := filepath.Join(t.TempDir(), "hc-called")
	testkit.WriteExecutable(t, fakeBin, "hc", "#!/bin/sh\n: > '"+hcMarker+"'\nexit 9\n")
	testkit.WriteExecutable(t, fakeBin, "tmux", "#!/bin/sh\nexit 0\n")
	fakePath := fakeBin + string(os.PathListSeparator) + filepath.Dir(gitBin)

	savedDirs := terminal.DefinitionDirs
	terminal.DefinitionDirs = func() []terminal.DefinitionDir { return nil }
	terminal.ReloadDefinitions()
	t.Cleanup(func() {
		terminal.DefinitionDirs = savedDirs
		terminal.ReloadDefinitions()
		process.SetBaseEnvironment(nil)
	})

	lastBeat := func() api.HostHeartbeat {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		testassert.True(t, len(captured) > 0, "no heartbeat captured")
		return captured[len(captured)-1]
	}

	agent := &hostAgent{
		o: Options{
			Home:          home,
			Logger:        logger,
			Version:       func() string { return "test" },
			HeartbeatWait: time.Second,
		},
		env:      &environment{state: environmentState{source: envSourceLoginShell}},
		workerID: "w-test",
		log:      logger,
	}

	t.Run("live herdr-core and tmux-session reported without prior doctor scan", func(t *testing.T) {
		sock := listenFakeHerdrCore(t)
		process.SetBaseEnvironment([]string{"PATH=" + fakePath, "HC_SOCKET=" + sock})

		_, _, err := agent.beat(t.Context(), hs.URL)
		testassert.NoErr(t, err)
		hb := lastBeat()
		testassert.Len(t, hb.Projects, 1)
		testassert.DeepEq(t, hb.Projects[0].Launchers, []string{"herdr-core", "tmux-session"})
		_, statErr := os.Stat(hcMarker)
		testassert.True(t, os.IsNotExist(statErr), "POSIX probe must not invoke hc")
	})

	t.Run("stopped herdr-core is excluded while tmux-session stays reported", func(t *testing.T) {
		absentSock := filepath.Join(t.TempDir(), "absent.sock")
		process.SetBaseEnvironment([]string{"PATH=" + fakePath, "HC_SOCKET=" + absentSock})

		_, _, err := agent.beat(t.Context(), hs.URL)
		testassert.NoErr(t, err)
		hb := lastBeat()
		testassert.Len(t, hb.Projects, 1)
		testassert.DeepEq(t, hb.Projects[0].Launchers, []string{"tmux-session"})
		_, statErr := os.Stat(hcMarker)
		testassert.True(t, os.IsNotExist(statErr), "POSIX probe must not invoke hc")
	})

	t.Run("falls back to host scan Path when worker PATH is unresolved", func(t *testing.T) {
		sock := listenFakeHerdrCore(t)
		testassert.NoErr(t, remote.StoreHostScan(home, remote.HostScan{
			ScannedAt: time.Now().UTC(),
			Path:      fakePath,
			Projects:  []remote.ProjectScan{{ServerURL: hs.URL, Project: "app"}},
		}))
		process.SetBaseEnvironment([]string{"PATH=" + filepath.Dir(gitBin), "HC_SOCKET=" + sock})
		fallbackAgent := &hostAgent{
			o:        agent.o,
			env:      &environment{state: environmentState{source: envSourceInherited}},
			workerID: "w-test",
			log:      logger,
		}

		_, _, err := fallbackAgent.beat(t.Context(), hs.URL)
		testassert.NoErr(t, err)
		hb := lastBeat()
		testassert.Len(t, hb.Projects, 1)
		testassert.DeepEq(t, hb.Projects[0].Launchers, []string{"herdr-core", "tmux-session"})
	})

	t.Run("includes custom background definition on PATH", func(t *testing.T) {
		absentSock := filepath.Join(t.TempDir(), "absent.sock")
		share := t.TempDir()
		dir := filepath.Join(share, terminal.DefinitionsDirName)
		customDef := `{
  "schema_version": 1,
  "name": "custombg",
  "binary": "custombg",
  "capabilities": {"container": true},
  "address": [{"name": "pane"}],
  "errors": {},
  "launchers": {"custombg": {"background": true, "requires": {"platform": "posix", "binary": true, "inside_session": false}}},
  "ops": {
    "create_container": {"steps": [{"store": "new", "argv": ["new"]}], "result": {"container": "{step.new.text}", "pane": "{step.new.text}"}},
    "run_command": {"steps": [{"argv": ["run", "{pane}", "{command}"]}]},
    "pane_facts": {"steps": [{"argv": ["facts", "{pane}"]}]},
    "read_output": {"steps": [{"argv": ["read", "{pane}"]}]},
    "deliver_text": {"steps": [{"argv": ["send", "{pane}", "{text}"]}]},
    "topology": {"steps": [{"argv": ["topo", "{pane}"]}]},
    "container_exists": {"steps": [{"argv": ["exists", "{pane}"]}]},
    "reverse_lookup": {"steps": [{"store": "list", "argv": ["ls"]}], "rows": {"from": "list", "fields": {"pane": "raw"}, "match": "field:row.pane={reference}", "result": {"container": "{row.pane}", "pane": "{row.pane}"}}},
    "close_container": {"steps": [{"argv": ["close", "{pane}"]}]}
  }
}`
		testkit.WriteFile(t, filepath.Join(dir, "custombg.json"), customDef)
		testkit.WriteExecutable(t, fakeBin, "custombg", "#!/bin/sh\nexit 0\n")
		terminal.DefinitionDirs = func() []terminal.DefinitionDir {
			return []terminal.DefinitionDir{{Source: terminal.SourceGlobal, Root: share, Path: dir}}
		}
		terminal.ReloadDefinitions()
		t.Cleanup(func() {
			terminal.DefinitionDirs = func() []terminal.DefinitionDir { return nil }
			terminal.ReloadDefinitions()
		})

		process.SetBaseEnvironment([]string{"PATH=" + fakePath, "HC_SOCKET=" + absentSock})
		_, _, err := agent.beat(t.Context(), hs.URL)
		testassert.NoErr(t, err)
		hb := lastBeat()
		testassert.Len(t, hb.Projects, 1)
		testassert.True(t, slices.Contains(hb.Projects[0].Launchers, "custombg"), "launchers=%v", hb.Projects[0].Launchers)
		testassert.True(t, slices.Contains(hb.Projects[0].Launchers, "tmux-session"), "launchers=%v", hb.Projects[0].Launchers)
		testassert.False(t, slices.Contains(hb.Projects[0].Launchers, "herdr-core"), "launchers=%v", hb.Projects[0].Launchers)
	})
}
