package launch

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/terminal/terminaltest"
	"github.com/dualface/kander/v2/internal/testassert"
)

func clearAutoLauncherEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"HC_TERMINAL_ID", "HERDR_ENV", "HERDR_WORKSPACE_ID", "HERDR_SOCKET_PATH", "LUVUS_ENV", "LUVUS_PANE_ID", "TMUX", "TMUX_PANE"} {
		t.Setenv(key, "")
	}
	t.Setenv("HC_SOCKET", filepath.Join(t.TempDir(), "absent-hc.sock"))
}

func TestWorkerAutoLauncherFallback(t *testing.T) {
	skipOnWindows(t)

	t.Run("worker order falls back to background launcher in json and text outputs", func(t *testing.T) {
		for _, mode := range []string{"json", "text"} {
			t.Run(mode, func(t *testing.T) {
				f := newStartBaseFixture(t)
				card := f.todo(t, "auto-bg-"+mode, "- INTEGRATION_TARGET: v2")
				order := f.acceptAutoOrderFor(t, card, "", "")
				testassert.Eq(t, order.Launcher, "")

				f.cfg.Launcher = terminal.Auto
				clearAutoLauncherEnv(t)
				captured := captureClaims(t, nil)
				t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))
				t.Setenv(process.EnvStartOrder, order.ID)

				args := []string{"--agent", "claude", card.TaskID}
				if mode == "json" {
					args = append([]string{"--json"}, args...)
				}
				code, stdout, stderr := commandtest.Capture(func() int {
					return RunStartRemote(args)
				})
				testassert.Eq(t, code, 0, "stderr=%s stdout=%s", stderr, stdout)
				testassert.Eq(t, len(captured.claims), 1)
				testassert.Eq(t, captured.claims[0].StartOrderID, order.ID)
				testassert.Eq(t, captured.claims[0].Launcher, "tmux-session")

				shown, err := f.session.Project.Show(t.Context(), card.TaskID)
				testassert.NoErr(t, err)
				window := board.MetadataFrom(shown.Text, board.FieldWindow)
				testassert.True(t, strings.HasPrefix(window, "tmux-session:"), "window=%q", window)

				afterOrder, err := f.session.Project.StartOrder(t.Context(), order.ID)
				testassert.NoErr(t, err)
				testassert.Eq(t, afterOrder.State, api.StartOrderStarted)
				testassert.True(t, strings.HasPrefix(afterOrder.Window, "tmux-session:"), "order window=%q", afterOrder.Window)

				if mode == "json" {
					var got launchResult
					testassert.NoErr(t, json.Unmarshal([]byte(stdout), &got), "stdout=%s", stdout)
					testassert.Eq(t, got.Launcher, "tmux-session")
					testassert.True(t, strings.HasPrefix(got.Address, "tmux-session:"), "address=%q", got.Address)
				} else {
					testassert.Contains(t, stdout, "tmux-session", "stdout=%s", stdout)
					testassert.Contains(t, stdout, "tmux attach -t ", "stdout=%s", stdout)
				}
			})
		}
	})

	t.Run("worker order prefers env-resolved auto launcher over background fallback", func(t *testing.T) {
		f := newStartBaseFixture(t)
		card := f.todo(t, "auto-env-wins", "- INTEGRATION_TARGET: v2")
		order := f.acceptAutoOrderFor(t, card, "", "")

		f.cfg.Launcher = terminal.Auto
		clearAutoLauncherEnv(t)
		t.Setenv("TMUX", "/tmp/tmux-worker-test,1,0")
		t.Setenv("TMUX_PANE", "%1")
		captured := captureClaims(t, nil)
		t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))

		res, err := launchRemote(remoteLaunchInput{Agent: "claude", Launcher: "", TaskID: card.TaskID, StartOrder: order.ID})
		testassert.NoErr(t, err)
		testassert.Eq(t, res.Plan.Launcher, "tmux")
		testassert.Eq(t, len(captured.claims), 1)
		testassert.Eq(t, captured.claims[0].Launcher, "tmux")
	})

	t.Run("worker order fails before claim with original error when no background launcher is ready", func(t *testing.T) {
		f := newStartBaseFixture(t)
		card := f.todo(t, "auto-no-bg", "- INTEGRATION_TARGET: v2")
		order := f.acceptAutoOrderFor(t, card, "", "")

		f.cfg.Launcher = terminal.Auto
		clearAutoLauncherEnv(t)
		prevLookPath := lookPath
		lookPath = func(string) (string, error) { return "", errors.New("not found") }
		t.Cleanup(func() { lookPath = prevLookPath })
		captured := captureClaims(t, nil)
		t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))

		_, err := launchRemote(remoteLaunchInput{Agent: "claude", Launcher: "", TaskID: card.TaskID, StartOrder: order.ID})
		testassert.Eq(t, len(captured.claims), 0)
		f.refused(t, card.TaskID, err, config.Text("launch.auto_cannot_be_resolved_not_currently_in_herdr_or"))
		afterOrder, err := f.session.Project.StartOrder(t.Context(), order.ID)
		testassert.NoErr(t, err)
		testassert.Eq(t, afterOrder.State, api.StartOrderAccepted)
	})

	t.Run("non-order starts never fall back to tmux-session", func(t *testing.T) {
		f := newStartBaseFixture(t)
		card := f.todo(t, "auto-direct-fail", "- INTEGRATION_TARGET: v2")
		f.cfg.Launcher = terminal.Auto
		clearAutoLauncherEnv(t)
		captured := captureClaims(t, nil)
		t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))
		want := config.Text("launch.auto_cannot_be_resolved_not_currently_in_herdr_or")

		_, err := StartRemote("claude", "", card.TaskID)
		testassert.Eq(t, len(captured.claims), 0)
		f.refused(t, card.TaskID, err, want)

		_, err = PreviewRemoteStart(t.Context(), f.session, card.TaskID)
		testassert.ErrContains(t, err, want)

		selfHost, err := remote.HostName(f.session.Home)
		testassert.NoErr(t, err)
		code, _, stderr := commandtest.Capture(func() int {
			return RunStartRemote([]string{"--host", selfHost, "--agent", "claude", card.TaskID})
		})
		testassert.Eq(t, code, 1)
		testassert.Contains(t, stderr, want)
		testassert.Eq(t, len(captured.claims), 0)
	})

	t.Run("non-auto launcher is unchanged for worker order", func(t *testing.T) {
		f := newStartBaseFixture(t)
		card := f.todo(t, "explicit-tmux-session", "- INTEGRATION_TARGET: v2")
		order := f.acceptAutoOrderFor(t, card, "", "tmux-session")
		f.cfg.Launcher = "tmux"
		clearAutoLauncherEnv(t)
		captured := captureClaims(t, nil)
		t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))

		res, err := launchRemote(remoteLaunchInput{Agent: "claude", Launcher: "tmux-session", TaskID: card.TaskID, StartOrder: order.ID})
		testassert.NoErr(t, err)
		testassert.Eq(t, res.Plan.Launcher, "tmux-session")
		testassert.Eq(t, len(captured.claims), 1)
		testassert.Eq(t, captured.claims[0].Launcher, "tmux-session")
	})

	t.Run("explicit auto launcher on worker order resolves to live herdr-core", func(t *testing.T) {
		f := newStartBaseFixture(t)
		card := f.todo(t, "explicit-auto-hc", "- INTEGRATION_TARGET: v2")
		order := f.acceptAutoOrderFor(t, card, "", terminal.Auto)
		testassert.Eq(t, order.Launcher, terminal.Auto)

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

		fakeDir := t.TempDir()
		fakeHC := filepath.Join(fakeDir, "hc")
		testassert.NoErr(t, os.WriteFile(fakeHC, []byte(`#!/bin/sh
case "$1" in
run) printf '%s\n' '{"address":"t8"}' ;;
connect) printf '%s\n' '{"jsonrpc":"2.0","id":1,"result":{"terminals":[]}}' ;;
read) printf '%s\n' '{"complete":true,"how":"screen","text":"$ "}' ;;
send) printf '%s\n' '{"started":true,"status":null,"turn":0}' ;;
label) printf '%s\n' '{}' ;;
get) printf '%s\n' '{"address":"t8","state":"live","status":null,"labels":{}}' ;;
*) printf '%s\n' '{}' ;;
esac
`), 0o755))
		prevLookPath := lookPath
		lookPath = func(name string) (string, error) {
			if name == "hc" {
				return fakeHC, nil
			}
			return "", errors.New("not found")
		}
		t.Cleanup(func() { lookPath = prevLookPath })

		f.cfg.Launcher = "tmux"
		clearAutoLauncherEnv(t)
		t.Setenv("HC_SOCKET", sock)
		captured := captureClaims(t, nil)
		t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))

		res, err := launchRemote(remoteLaunchInput{Agent: "claude", Launcher: terminal.Auto, TaskID: card.TaskID, StartOrder: order.ID})
		testassert.NoErr(t, err)
		testassert.Eq(t, res.Plan.Launcher, "herdr-core")
		testassert.Eq(t, len(captured.claims), 1)
		testassert.Eq(t, captured.claims[0].Launcher, "herdr-core")
	})
}

func TestResolveStartLauncherEnvironmentAndPlatform(t *testing.T) {
	savedWindows := runtimeWindows
	savedLookPath := lookPath
	t.Cleanup(func() {
		runtimeWindows = savedWindows
		lookPath = savedLookPath
		process.SetBaseEnvironment(nil)
	})

	t.Run("uses process base environment and launch lookPath", func(t *testing.T) {
		runtimeWindows = func() bool { return false }
		clearAutoLauncherEnv(t)
		process.SetBaseEnvironment([]string{"HC_TERMINAL_ID=t1"})
		lookPath = func(string) (string, error) { return "", errors.New("not found") }

		got, err := resolveStartLauncher(terminal.Auto, true)
		testassert.NoErr(t, err)
		testassert.Eq(t, got, "herdr-core")

		process.SetBaseEnvironment([]string{})
		lookPath = func(name string) (string, error) {
			if name == "tmux" {
				return "/usr/bin/tmux", nil
			}
			return "", errors.New("not found")
		}
		got, err = resolveStartLauncher(terminal.Auto, true)
		testassert.NoErr(t, err)
		testassert.Eq(t, got, "tmux-session")

		_, err = resolveStartLauncher(terminal.Auto, false)
		testassert.ErrContains(t, err, config.Text("launch.auto_cannot_be_resolved_not_currently_in_herdr_or"))
	})

	t.Run("windows returns original error when no background launcher exists", func(t *testing.T) {
		runtimeWindows = func() bool { return true }
		clearAutoLauncherEnv(t)
		process.SetBaseEnvironment([]string{})
		lookPath = func(name string) (string, error) {
			if name == "tmux" {
				return filepath.Join("/usr/bin", name), nil
			}
			return "", errors.New("not found")
		}

		_, err := resolveStartLauncher(terminal.Auto, true)
		testassert.ErrContains(t, err, config.Text("launch.auto_cannot_be_resolved_not_in_herdr_on_windows"))
	})

	t.Run("windows returns only-herdr error when herdr-core is posix-only", func(t *testing.T) {
		runtimeWindows = func() bool { return true }
		clearAutoLauncherEnv(t)
		process.SetBaseEnvironment([]string{})
		lookPath = func(string) (string, error) { return "", errors.New("not found") }

		raw, err := os.ReadFile(filepath.Join("..", "terminal", "builtin", "definitions", "herdr-core.json"))
		testassert.NoErr(t, err)
		var doc map[string]any
		testassert.NoErr(t, json.Unmarshal(raw, &doc))
		launchers := doc["launchers"].(map[string]any)
		hc := launchers["herdr-core"].(map[string]any)
		req := hc["requires"].(map[string]any)
		req["platform"] = "posix"
		patched, err := json.Marshal(doc)
		testassert.NoErr(t, err)

		global := t.TempDir()
		dir := filepath.Join(global, terminal.DefinitionsDirName)
		testassert.NoErr(t, os.MkdirAll(dir, 0o755))
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "herdr-core.json"), patched, 0o644))
		savedDirs := terminal.DefinitionDirs
		terminal.DefinitionDirs = func() []terminal.DefinitionDir {
			return []terminal.DefinitionDir{{Source: terminal.SourceGlobal, Root: global, Path: dir}}
		}
		t.Cleanup(func() {
			terminal.DefinitionDirs = savedDirs
			terminal.ReloadDefinitions()
		})
		terminal.ReloadDefinitions()

		_, err = resolveStartLauncher(terminal.Auto, true)
		testassert.ErrContains(t, err, config.Text("launch.auto_cannot_be_resolved_only_herdr_on_windows"))
	})

	t.Run("posix worker auto prefers live herdr-core over tmux-session and falls back when down", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("unix socket probe is POSIX-only")
		}
		runtimeWindows = func() bool { return false }
		clearAutoLauncherEnv(t)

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

		lookPath = func(name string) (string, error) {
			if name == "hc" || name == "tmux" {
				return "/usr/bin/" + name, nil
			}
			return "", errors.New("not found")
		}

		process.SetBaseEnvironment([]string{"HC_SOCKET=" + sock})
		got, err := resolveStartLauncher(terminal.Auto, true)
		testassert.NoErr(t, err)
		testassert.Eq(t, got, "herdr-core")

		process.SetBaseEnvironment([]string{"HC_SOCKET=" + filepath.Join(t.TempDir(), "missing.sock")})
		got, err = resolveStartLauncher(terminal.Auto, true)
		testassert.NoErr(t, err)
		testassert.Eq(t, got, "tmux-session")
	})

	t.Run("windows worker auto selects live herdr-core via hc server status and fails when down", func(t *testing.T) {
		runtimeWindows = func() bool { return true }
		clearAutoLauncherEnv(t)
		process.SetBaseEnvironment(nil)

		fakeLive := terminaltest.New(t, terminaltest.Reply{
			Args:   []string{"server", "status", "--json"},
			Stdout: `{"pid":42,"version":"0.1.21"}`,
		})
		lookPath = func(name string) (string, error) {
			if name == "hc" {
				return fakeLive.Program, nil
			}
			return "", errors.New("not found")
		}
		got, err := resolveStartLauncher(terminal.Auto, true)
		testassert.NoErr(t, err)
		testassert.Eq(t, got, "herdr-core")

		fakeDown := terminaltest.New(t, terminaltest.Reply{
			Args:   []string{"server", "status", "--json"},
			Code:   5,
			Stderr: `{"error":{"kind":"unavailable","message":"no core"}}`,
		})
		lookPath = func(name string) (string, error) {
			if name == "hc" {
				return fakeDown.Program, nil
			}
			return "", errors.New("not found")
		}
		_, err = resolveStartLauncher(terminal.Auto, true)
		testassert.ErrContains(t, err, config.Text("launch.auto_cannot_be_resolved_not_in_herdr_on_windows"))
	})
}
