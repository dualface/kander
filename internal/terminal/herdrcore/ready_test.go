package herdrcore

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestResolveSocket(t *testing.T) {
	for _, tc := range []struct {
		name   string
		env    map[string]string
		config string
		runDir bool
		want   string
		fails  bool
	}{
		{"explicit socket", map[string]string{"HC_SOCKET": "/s/core.sock", "HOME": "/h"}, `socket = "/cfg.sock"`, true, "/s/core.sock", false},
		{"config socket", map[string]string{"HOME": "/h", "XDG_RUNTIME_DIR": "/run/x"}, "socket = \"/cfg.sock\"\n[machines]\nsocket = \"/other\"", true, "/cfg.sock", false},
		{"unreadable config socket", map[string]string{"HOME": "/h"}, `socket = "/a\"b"`, false, "", true},
		{"runtime dir", map[string]string{"HOME": "/h", "XDG_RUNTIME_DIR": "/run/x", "HC_SESSION": " work "}, "", false, "/run/x/herdr-core/work.sock", false},
		{"uid runtime dir", map[string]string{"HOME": "/h"}, "", true, "/run/user/1000/herdr-core/default.sock", false},
		{"state dir", map[string]string{"HOME": "/h", "XDG_STATE_HOME": "/st"}, "", false, "/st/herdr-core/default/default.sock", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := SocketEnv{
				Getenv: func(name string) string { return tc.env[name] },
				ReadFile: func(path string) ([]byte, error) {
					if tc.config == "" || filepath.ToSlash(path) != "/h/.config/herdr-core/config.toml" {
						return nil, os.ErrNotExist
					}
					return []byte(tc.config), nil
				},
				IsDir: func(path string) bool { return tc.runDir && path == "/run/user/1000" },
				UID:   1000,
			}
			got, err := ResolveSocket(env)
			testassert.Eq(t, err != nil, tc.fails, "err=%v", err)
			testassert.Eq(t, filepath.ToSlash(got), tc.want)
		})
	}
}

func TestBackgroundReadyPOSIX(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket probe is POSIX-only")
	}
	neverRun := func(context.Context, string, []string) (probe.Result, error) {
		t.Fatalf("POSIX background_ready must never spawn hc")
		return probe.Result{}, nil
	}

	t.Run("live unix socket returns HookOK", func(t *testing.T) {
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

		res := BackgroundReady(t.Context(), terminal.HookCall{
			Launcher: "herdr-core",
			Point:    terminal.HookPointBackgroundReady,
			Conn:     terminal.Conn{Program: "hc", Run: neverRun},
			Getenv:   func(k string) string { return map[string]string{"HC_SOCKET": sock}[k] },
			Values:   map[string]string{"windows": "false"},
		})
		testassert.Eq(t, res.Status, terminal.HookOK, "%+v", res)
	})

	t.Run("absent socket returns HookDegraded without invoking hc", func(t *testing.T) {
		sock := filepath.Join(t.TempDir(), "missing.sock")
		res := BackgroundReady(t.Context(), terminal.HookCall{
			Launcher: "herdr-core",
			Point:    terminal.HookPointBackgroundReady,
			Conn:     terminal.Conn{Program: "hc", Run: neverRun},
			Getenv:   func(k string) string { return map[string]string{"HC_SOCKET": sock}[k] },
			Values:   map[string]string{"windows": "false"},
		})
		testassert.Eq(t, res.Status, terminal.HookDegraded, "%+v", res)
		testassert.NotEq(t, res.Note, "")
	})

	t.Run("unreadable config.toml socket returns HookDegraded", func(t *testing.T) {
		cfgHome := t.TempDir()
		cfgDir := filepath.Join(cfgHome, "herdr-core")
		testassert.NoErr(t, os.MkdirAll(cfgDir, 0o755))
		testassert.NoErr(t, os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(`socket = "/bad\"escape"`), 0o600))
		env := map[string]string{"HOME": cfgHome, "XDG_CONFIG_HOME": cfgHome}
		res := BackgroundReady(t.Context(), terminal.HookCall{
			Launcher: "herdr-core",
			Point:    terminal.HookPointBackgroundReady,
			Conn:     terminal.Conn{Program: "hc", Run: neverRun},
			Getenv:   func(k string) string { return env[k] },
			Values:   map[string]string{"windows": "false"},
		})
		testassert.Eq(t, res.Status, terminal.HookDegraded, "%+v", res)
		testassert.NotEq(t, res.Note, "")
	})
}

func TestBackgroundReadyWindows(t *testing.T) {
	cases := []struct {
		name       string
		run        terminal.Runner
		wantStatus terminal.HookStatus
	}{
		{
			name: "numeric pid returns HookOK",
			run: func(_ context.Context, program string, args []string) (probe.Result, error) {
				testassert.Eq(t, program, `C:\hc.exe`)
				testassert.DeepEq(t, args, []string{"server", "status", "--json"})
				return probe.Result{Stdout: `{"pid":42,"version":"0.1.21"}`}, nil
			},
			wantStatus: terminal.HookOK,
		},
		{
			name: "unavailable on stderr returns HookDegraded",
			run: func(context.Context, string, []string) (probe.Result, error) {
				return probe.Result{Code: 5, Stderr: `{"error":{"kind":"unavailable","message":"no core"}}`}, nil
			},
			wantStatus: terminal.HookDegraded,
		},
		{
			name: "unavailable on stdout returns HookDegraded",
			run: func(context.Context, string, []string) (probe.Result, error) {
				return probe.Result{Code: 5, Stdout: `{"error":{"kind":"unavailable","message":"no core"}}`}, nil
			},
			wantStatus: terminal.HookDegraded,
		},
		{
			name: "missing pid returns HookDegraded",
			run: func(context.Context, string, []string) (probe.Result, error) {
				return probe.Result{Stdout: `{"version":"0.1.21"}`}, nil
			},
			wantStatus: terminal.HookDegraded,
		},
		{
			name: "string pid returns HookDegraded",
			run: func(context.Context, string, []string) (probe.Result, error) {
				return probe.Result{Stdout: `{"pid":"42"}`}, nil
			},
			wantStatus: terminal.HookDegraded,
		},
		{
			name: "runner error returns HookDegraded",
			run: func(context.Context, string, []string) (probe.Result, error) {
				return probe.Result{}, errors.New("spawn failed")
			},
			wantStatus: terminal.HookDegraded,
		},
		{
			name: "timeout returns HookDegraded",
			run: func(ctx context.Context, _ string, _ []string) (probe.Result, error) {
				<-ctx.Done()
				return probe.Result{}, ctx.Err()
			},
			wantStatus: terminal.HookDegraded,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "timeout" {
				saved := WindowsStatusTimeout
				WindowsStatusTimeout = 50 * time.Millisecond
				t.Cleanup(func() { WindowsStatusTimeout = saved })
			}
			res := BackgroundReady(t.Context(), terminal.HookCall{
				Launcher: "herdr-core",
				Point:    terminal.HookPointBackgroundReady,
				Conn:     terminal.Conn{Program: `C:\hc.exe`, Run: tc.run},
				Values:   map[string]string{"windows": "true"},
			})
			testassert.Eq(t, res.Status, tc.wantStatus, "%+v", res)
			if tc.wantStatus == terminal.HookDegraded {
				testassert.NotEq(t, res.Note, "")
			}
		})
	}
}
