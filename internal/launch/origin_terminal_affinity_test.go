package launch

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
)

func startUnixSocketListener(t *testing.T, prefix string) (string, func()) {
	t.Helper()
	dir, err := os.MkdirTemp("", prefix)
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s.sock")
	listener, err := net.Listen("unix", sock)
	testassert.NoErr(t, err)
	stop := func() { _ = listener.Close() }
	t.Cleanup(stop)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	return sock, stop
}

func writeFakeHC(t *testing.T, dir, logPath, callerSpace string, callerGone bool, liveTerminals string) string {
	t.Helper()
	script := filepath.Join(dir, "hc")
	callerReply := `{"address":"t3","state":"live","labels":{"herdr.space":"` + callerSpace + `"}}`
	callerExit := "0"
	if callerGone {
		callerReply = `{"error":{"kind":"not_found","message":"no terminal"}}`
		callerExit = "3"
	} else if callerSpace == "" {
		callerReply = `{"address":"t3","state":"live","labels":{}}`
	}
	if liveTerminals == "" {
		liveTerminals = `[]`
	}
	tabState := filepath.Join(dir, "labeled-tab")
	body := `#!/bin/sh
printf '%s | HC_SOCKET=%s HC_SESSION=%s KANDER_START_AUTH=%s\n' "$*" "$HC_SOCKET" "$HC_SESSION" "$KANDER_START_AUTH" >> ` + posixQuote(logPath) + `
case "$1" in
run)
  printf '%s\n' '{"address":"t9"}'
  ;;
get)
  if [ "$3" = "t3" ]; then
    if [ ` + callerExit + ` -ne 0 ]; then
      printf '%s\n' '` + callerReply + `' >&2
      exit ` + callerExit + `
    fi
    printf '%s\n' '` + callerReply + `'
  else
    printf '%s\n' '{"address":"t9","state":"live","status":null,"labels":{}}'
  fi
  ;;
label)
  for arg in "$@"; do
    case "$arg" in
    herdr.tab=*)
      printf '%s' "${arg#herdr.tab=}" > ` + posixQuote(tabState) + `
      ;;
    esac
  done
  printf '%s\n' '{}'
  ;;
connect)
  read -r req
  case "$req" in
  *'"method":"terminal.list"'*)
    printf '%s\n' '{"jsonrpc":"2.0","id":1,"result":{"terminals":` + liveTerminals + `}}'
    ;;
  *'"method":"doc.get"'*)
    NEW_TAB=""
    if [ -f ` + posixQuote(tabState) + ` ]; then
      NEW_TAB=$(cat ` + posixQuote(tabState) + `)
    fi
    if [ -n "$NEW_TAB" ]; then
      printf '{"jsonrpc":"2.0","id":1,"result":{"version":1,"value":{"spaces":[{"id":"sp1","folder":"/proj","tabs":[{"id":"tb0","name":"old","root":null},{"id":"%s","name":"","root":null}]},{"id":"sp2","folder":"/proj2","tabs":[{"id":"tb1","name":"other","root":null},{"id":"%s","name":"","root":null}]}]}}}\n' "$NEW_TAB" "$NEW_TAB"
    else
      printf '%s\n' '{"jsonrpc":"2.0","id":1,"result":{"version":1,"value":{"spaces":[{"id":"sp1","folder":"/proj","tabs":[{"id":"tb0","name":"old","root":null}]},{"id":"sp2","folder":"/proj2","tabs":[{"id":"tb1","name":"other","root":null}]}]}}}'
    fi
    ;;
  *'"method":"doc.set"'*)
    printf '%s\n' '{"jsonrpc":"2.0","id":1,"result":{"version":2}}'
    ;;
  *)
    printf '%s\n' '{"jsonrpc":"2.0","id":1,"result":{}}'
    ;;
  esac
  ;;
read)
  printf '%s\n' '{"complete":true,"how":"screen","text":"$ "}'
  ;;
send)
  printf '%s\n' '{"started":true,"status":null,"turn":0}'
  ;;
*)
  printf '%s\n' '{}'
  ;;
esac
`
	testassert.NoErr(t, os.WriteFile(script, []byte(body), 0o755))
	return script
}

func writeFakeTmuxForAffinity(t *testing.T, dir, logPath string, paneAlive bool) string {
	t.Helper()
	script := filepath.Join(dir, "tmux")
	paneBlock := `printf '$7\n'`
	if !paneAlive {
		paneBlock = `printf "can't find pane: %s\n" "$4" >&2; exit 1`
	}
	body := `#!/bin/sh
printf '%s | TMUX=%s KANDER_START_AUTH=%s\n' "$*" "$TMUX" "$KANDER_START_AUTH" >> ` + posixQuote(logPath) + `
case "$1" in
display-message)
  if [ "$2" = "-p" ] && [ "$3" = "-t" ]; then
    case "$5" in
    *session_id*)
      ` + paneBlock + `
      ;;
    *pane_current_command*)
      printf 'claude\t0\t0\n'
      ;;
    *pane_current_path*)
      printf '%s\n' "$KANBAN_LAUNCH_CWD"
      ;;
    esac
  fi
  ;;
has-session)
  exit 1
  ;;
new-session)
  printf '@9\t%%9\n'
  ;;
new-window)
  printf '@8\t%%8\n'
  ;;
respawn-pane|set-option|send-keys|kill-window|kill-pane)
  ;;
capture-pane)
  printf '$ \n'
  ;;
*)
  ;;
esac
`
	testassert.NoErr(t, os.WriteFile(script, []byte(body), 0o755))
	return script
}

func writeFakeHerdrForAffinity(t *testing.T, dir, logPath string) string {
	t.Helper()
	script := filepath.Join(dir, "herdr")
	body := `#!/bin/sh
printf '%s | HERDR_SOCKET_PATH=%s KANDER_START_AUTH=%s\n' "$*" "$HERDR_SOCKET_PATH" "$KANDER_START_AUTH" >> ` + posixQuote(logPath) + `
case "$1 $2" in
"tab create")
  printf '%s\n' '{"result":{"tab":{"tab_id":"ws1:t9"},"root_pane":{"pane_id":"ws1:p9"}}}'
  ;;
"pane wait-output"|"pane run"|"tab close")
  printf '%s\n' '{}'
  ;;
"pane get")
  printf '%s\n' '{"result":{"pane":{"pane_id":"ws1:p9","tab_id":"ws1:t9","agent":"claude","agent_status":"idle","agent_session":{"kind":"id","value":"s1"}}}}'
  ;;
"pane read")
  printf '$ \n'
  ;;
*)
  printf '%s\n' '{}'
  ;;
esac
`
	testassert.NoErr(t, os.WriteFile(script, []byte(body), 0o755))
	return script
}

func writeFakeLuvusForAffinity(t *testing.T, dir, logPath string, paneAlive bool) string {
	t.Helper()
	script := filepath.Join(dir, "luvus")
	statusBlock := `printf '%s\n' '{"id":"1","result":{"type":"pane","pane":"3"}}'`
	if !paneAlive {
		statusBlock = `printf '%s\n' '{"error":{"code":"not_found"}}'; exit 1`
	}
	body := `#!/bin/sh
printf '%s | LUVUS_PANE_ID=%s KANDER_START_AUTH=%s\n' "$*" "$LUVUS_PANE_ID" "$KANDER_START_AUTH" >> ` + posixQuote(logPath) + `
case "$1 $2" in
"pane status")
  ` + statusBlock + `
  ;;
"pane split")
  printf '%s\n' '{"id":"1","result":{"type":"pane","pane":"7","workspace":"0","tab":"1"}}'
  ;;
"agent get")
  printf '{"id":"1","result":{"type":"agent","pane":"7","agent":"zsh","status":"idle","session":null,"cwd":"%s"}}\n' "$KANBAN_LAUNCH_CWD"
  ;;
"pane read")
  printf '%s\n' '{"id":"1","result":{"text":"$ "}}'
  ;;
"pane run"|"pane move"|"pane name"|"pane focus"|"pane close")
  printf '%s\n' '{"id":"1","result":{}}'
  ;;
*)
  printf '%s\n' '{"id":"1","result":{}}'
  ;;
esac
`
	testassert.NoErr(t, os.WriteFile(script, []byte(body), 0o755))
	return script
}

func TestAuthorizeCapturesAndRevokesOriginTerminalContext(t *testing.T) {
	skipOnWindows(t)

	setupAuthFixture := func(t *testing.T) (startBaseFixture, api.Task, string) {
		t.Helper()
		f := newStartBaseFixture(t)
		scopeCfg, err := config.LoadScope(false)
		testassert.NoErr(t, err)
		scopeCfg.Launcher = terminal.Auto
		scopeCfg.Project.Name = f.cfg.Project.Name
		scopeCfg.Server.URL = f.cfg.Server.URL
		_, err = config.Save(scopeCfg)
		testassert.NoErr(t, err)
		initTestPolicy(t, f.session)
		card := f.todo(t, "auth-origin", "- INTEGRATION_TARGET: v2")
		_, err = remote.RegisterProject(f.session.Home, f.session.ServerURL, f.session.Info.Name, f.cwd, time.Now())
		testassert.NoErr(t, err)
		hostName, err := remote.HostName(f.session.Home)
		testassert.NoErr(t, err)
		_, err = f.session.Client.Heartbeat(t.Context(), api.HostHeartbeat{
			ClientID:      f.session.Client.ClientID(),
			Name:          hostName,
			WorkerID:      "w-self",
			Version:       "dev",
			Accepting:     true,
			OrderProtocol: api.StartOrderProtocol,
			Projects:      []api.HostProject{{Project: f.session.Info.Name, Agents: []string{"claude"}, Launchers: []string{"herdr-core", "tmux-session"}}},
		}, 0)
		testassert.NoErr(t, err)
		t.Chdir(f.cwd)
		return f, card, hostName
	}

	planDigest := func(t *testing.T, extra ...string) string {
		t.Helper()
		args := append([]string{"--json", "plan"}, extra...)
		code, stdout, stderr := commandtest.Capture(func() int {
			return commandtest.Run(NewStartCommand(), args...)
		})
		testassert.Eq(t, code, 0, "stderr=%s stdout=%s", stderr, stdout)
		var out StartPlan
		testassert.NoErr(t, json.Unmarshal([]byte(stdout), &out))
		return out.Digest
	}

	t.Run("same-host authorize without launcher captures herdr-core env and space and revoke deletes it", func(t *testing.T) {
		f, card, _ := setupAuthFixture(t)
		clearAutoLauncherEnv(t)

		sock, _ := startUnixSocketListener(t, "hc-auth-*")
		binDir := t.TempDir()
		logPath := filepath.Join(t.TempDir(), "hc.log")
		fakeHC := writeFakeHC(t, binDir, logPath, "sp1", false, "")
		prevLookPath := lookPath
		lookPath = func(name string) (string, error) {
			if name == "hc" {
				return fakeHC, nil
			}
			return "", errors.New("not found")
		}
		t.Cleanup(func() { lookPath = prevLookPath })

		t.Setenv("HC_TERMINAL_ID", "t3")
		t.Setenv("HC_SOCKET", sock)
		t.Setenv("HC_SESSION", "work")

		digest := planDigest(t, card.TaskID)
		code, stdout, stderr := commandtest.Capture(func() int {
			return commandtest.Run(NewStartCommand(), "--json", "authorize", "--confirm", digest, "--by", "tester", "--source", "user", "--decision", "ok", card.TaskID)
		})
		testassert.Eq(t, code, 0, "stderr=%s stdout=%s", stderr, stdout)

		var authOut api.StartAuthorization
		testassert.NoErr(t, json.Unmarshal([]byte(stdout), &authOut))
		testassert.NotEq(t, authOut.ID, "")

		saved, ok := remote.LoadAuthTerminalContext(f.session.Home, authOut.ID)
		testassert.True(t, ok)
		testassert.Eq(t, saved.Launcher, "herdr-core")
		testassert.Eq(t, saved.Space, "sp1")
		testassert.DeepEq(t, saved.Env, map[string]string{
			"HC_TERMINAL_ID": "t3",
			"HC_SOCKET":      sock,
			"HC_SESSION":     "work",
		})

		code, _, stderr = commandtest.Capture(func() int {
			return commandtest.Run(NewStartCommand(), "--json", "revoke", "--reason", "done", authOut.ID)
		})
		testassert.Eq(t, code, 0, "stderr=%s", stderr)
		_, ok = remote.LoadAuthTerminalContext(f.session.Home, authOut.ID)
		testassert.False(t, ok)
	})

	t.Run("same-host authorize write failure emits notice and still returns server authorization", func(t *testing.T) {
		f, card, _ := setupAuthFixture(t)
		clearAutoLauncherEnv(t)
		t.Setenv("TMUX", "/tmp/tmux-auth,1,0")
		t.Setenv("TMUX_PANE", "%1")
		testassert.NoErr(t, os.WriteFile(filepath.Join(f.session.Home, "auth-terminals"), []byte("blocker"), 0o600))

		digest := planDigest(t, card.TaskID)
		code, stdout, stderr := commandtest.Capture(func() int {
			return commandtest.Run(NewStartCommand(), "--json", "authorize", "--confirm", digest, "--by", "tester", "--source", "user", "--decision", "ok", card.TaskID)
		})
		testassert.Eq(t, code, 0, "stderr=%s stdout=%s", stderr, stdout)
		var authOut struct {
			ID      string `json:"id"`
			Notices []struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"notices"`
		}
		testassert.NoErr(t, json.Unmarshal([]byte(stdout), &authOut))
		testassert.NotEq(t, authOut.ID, "")
		foundWarning := false
		for _, n := range authOut.Notices {
			if n.Code == "launch_warning" && strings.Contains(n.Message, "origin terminal context") {
				foundWarning = true
			}
		}
		testassert.True(t, foundWarning, "expected launch_warning notice, got %+v", authOut.Notices)
	})

	t.Run("explicit launcher does not save local origin context", func(t *testing.T) {
		f, card, _ := setupAuthFixture(t)
		clearAutoLauncherEnv(t)
		t.Setenv("TMUX", "/tmp/tmux-auth,1,0")
		t.Setenv("TMUX_PANE", "%1")

		digest := planDigest(t, "--launcher", "tmux-session", card.TaskID)
		code, stdout, stderr := commandtest.Capture(func() int {
			return commandtest.Run(NewStartCommand(), "--json", "authorize", "--launcher", "tmux-session", "--confirm", digest, "--by", "tester", "--source", "user", "--decision", "ok", card.TaskID)
		})
		testassert.Eq(t, code, 0, "stderr=%s stdout=%s", stderr, stdout)
		var authOut api.StartAuthorization
		testassert.NoErr(t, json.Unmarshal([]byte(stdout), &authOut))
		_, ok := remote.LoadAuthTerminalContext(f.session.Home, authOut.ID)
		testassert.False(t, ok)
	})

	t.Run("cross-host authorize does not save local origin context", func(t *testing.T) {
		f, card, _ := setupAuthFixture(t)
		clearAutoLauncherEnv(t)
		t.Setenv("TMUX", "/tmp/tmux-auth,1,0")
		t.Setenv("TMUX_PANE", "%1")

		otherClient, err := client.New(f.session.ServerURL, "c-999999999999-remote")
		testassert.NoErr(t, err)
		_, err = otherClient.Heartbeat(t.Context(), api.HostHeartbeat{
			ClientID:      otherClient.ClientID(),
			Name:          "remote-box",
			WorkerID:      "w-remote",
			Version:       "dev",
			Accepting:     true,
			OrderProtocol: api.StartOrderProtocol,
			Projects:      []api.HostProject{{Project: f.session.Info.Name, Agents: []string{"claude"}, Launchers: []string{"tmux-session"}}},
		}, 0)
		testassert.NoErr(t, err)

		digest := planDigest(t, "--host", "remote-box", card.TaskID)
		code, stdout, stderr := commandtest.Capture(func() int {
			return commandtest.Run(NewStartCommand(), "--json", "authorize", "--host", "remote-box", "--confirm", digest, "--by", "tester", "--source", "user", "--decision", "ok", card.TaskID)
		})
		testassert.Eq(t, code, 0, "stderr=%s stdout=%s", stderr, stdout)
		var authOut api.StartAuthorization
		testassert.NoErr(t, json.Unmarshal([]byte(stdout), &authOut))
		_, ok := remote.LoadAuthTerminalContext(f.session.Home, authOut.ID)
		testassert.False(t, ok)
	})
}

func TestWorkerOriginTerminalAffinityAndFallbacks(t *testing.T) {
	skipOnWindows(t)

	t.Run("herdr-core origin launches in herdr-core with caller open and closed using snapshot and project fallback", func(t *testing.T) {
		for _, tc := range []struct {
			name          string
			callerGone    bool
			savedSpace    string
			liveTerminals string
			wantSpace     string
		}{
			{
				name:       "caller terminal open",
				callerGone: false,
				savedSpace: "sp1",
				wantSpace:  "sp1",
			},
			{
				name:       "caller terminal closed uses snapshotted space",
				callerGone: true,
				savedSpace: "sp1",
				wantSpace:  "sp1",
			},
			{
				name:          "caller terminal closed without snapshot uses project space fallback",
				callerGone:    true,
				savedSpace:    "",
				liveTerminals: `[{"address":"t1","state":"live","cwd":"PROJECT_DIR","labels":{"herdr.space":"sp2"}}]`,
				wantSpace:     "sp2",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f := newStartBaseFixture(t)
				card := f.todo(t, "hc-origin", "- INTEGRATION_TARGET: v2")
				order := f.acceptAutoOrderFor(t, card, "", "")
				authID := "sa-hc-origin-1"

				sock, _ := startUnixSocketListener(t, "hc-origin-*")
				binDir := t.TempDir()
				logPath := filepath.Join(t.TempDir(), "hc.log")
				terms := strings.ReplaceAll(tc.liveTerminals, "PROJECT_DIR", f.cwd)
				fakeHC := writeFakeHC(t, binDir, logPath, tc.savedSpace, tc.callerGone, terms)
				prevLookPath := lookPath
				lookPath = func(name string) (string, error) {
					if name == "hc" {
						return fakeHC, nil
					}
					return "", errors.New("not found")
				}
				t.Cleanup(func() { lookPath = prevLookPath })

				testassert.NoErr(t, remote.SaveAuthTerminalContext(f.session.Home, remote.AuthTerminalContext{
					AuthID:   authID,
					Launcher: "herdr-core",
					Env:      map[string]string{"HC_TERMINAL_ID": "t3", "HC_SOCKET": sock, "HC_SESSION": "custom"},
					Space:    tc.savedSpace,
				}))

				f.cfg.Launcher = terminal.Auto
				clearAutoLauncherEnv(t)
				t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))
				t.Setenv(process.EnvStartOrder, order.ID)
				t.Setenv(process.EnvStartAuth, authID)

				code, stdout, stderr := commandtest.Capture(func() int {
					return RunStartRemote([]string{"--json", "--agent", "claude", card.TaskID})
				})
				testassert.Eq(t, code, 0, "stderr=%s stdout=%s", stderr, stdout)
				testassert.Eq(t, os.Getenv(process.EnvStartAuth), "", "KANDER_START_AUTH must be unset by takeStartAuth")

				var got launchResult
				testassert.NoErr(t, json.Unmarshal([]byte(stdout), &got), "stdout=%s", stdout)
				testassert.Eq(t, got.Launcher, "herdr-core")

				logData, err := os.ReadFile(logPath)
				testassert.NoErr(t, err)
				logText := string(logData)
				testassert.Contains(t, logText, "HC_SOCKET="+sock)
				testassert.Contains(t, logText, "HC_SESSION=custom")
				testassert.Contains(t, logText, "herdr.space="+tc.wantSpace)
				testassert.NotContains(t, logText, "KANDER_START_AUTH="+authID)
			})
		}
	})

	t.Run("tmux origin beats live herdr-core when pane is alive and falls back to tmux-session when pane is closed", func(t *testing.T) {
		for _, paneAlive := range []bool{true, false} {
			name := "pane alive uses tmux"
			wantLauncher := "tmux"
			if !paneAlive {
				name = "pane closed falls back to same-family tmux-session"
				wantLauncher = "tmux-session"
			}
			t.Run(name, func(t *testing.T) {
				f := newStartBaseFixture(t)
				card := f.todo(t, "tmux-origin", "- INTEGRATION_TARGET: v2")
				order := f.acceptAutoOrderFor(t, card, "", "")
				authID := "sa-tmux-origin-1"

				hcSock, _ := startUnixSocketListener(t, "hc-live-*")
				binDir := t.TempDir()
				hcLog := filepath.Join(t.TempDir(), "hc.log")
				tmuxLog := filepath.Join(t.TempDir(), "tmux.log")
				fakeHC := writeFakeHC(t, binDir, hcLog, "sp1", false, "")
				fakeTmux := writeFakeTmuxForAffinity(t, binDir, tmuxLog, paneAlive)
				prevLookPath := lookPath
				lookPath = func(name string) (string, error) {
					switch name {
					case "hc":
						return fakeHC, nil
					case "tmux":
						return fakeTmux, nil
					default:
						return "", errors.New("not found")
					}
				}
				t.Cleanup(func() { lookPath = prevLookPath })

				testassert.NoErr(t, remote.SaveAuthTerminalContext(f.session.Home, remote.AuthTerminalContext{
					AuthID:   authID,
					Launcher: "tmux",
					Env:      map[string]string{"TMUX": "/tmp/origin-tmux,99,0", "TMUX_PANE": "%1"},
				}))

				f.cfg.Launcher = terminal.Auto
				clearAutoLauncherEnv(t)
				t.Setenv("HC_SOCKET", hcSock)
				t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))

				res, err := launchRemote(remoteLaunchInput{Agent: "claude", Launcher: "", TaskID: card.TaskID, StartOrder: order.ID, StartAuth: authID})
				testassert.NoErr(t, err)
				testassert.Eq(t, res.Plan.Launcher, wantLauncher)

				tmuxData, err := os.ReadFile(tmuxLog)
				testassert.NoErr(t, err)
				if paneAlive {
					testassert.Contains(t, string(tmuxData), "TMUX=/tmp/origin-tmux,99,0")
					testassert.Contains(t, string(tmuxData), "new-window")
				} else {
					testassert.Contains(t, string(tmuxData), "new-session")
				}
				testassert.NotContains(t, string(tmuxData), "KANDER_START_AUTH="+authID)
			})
		}
	})

	t.Run("herdr origin launches in herdr when socket is alive and falls back to ResolveBackground when closed", func(t *testing.T) {
		for _, alive := range []bool{true, false} {
			name := "herdr alive"
			wantLauncher := "herdr"
			if !alive {
				name = "herdr closed falls back to live herdr-core"
				wantLauncher = "herdr-core"
			}
			t.Run(name, func(t *testing.T) {
				f := newStartBaseFixture(t)
				card := f.todo(t, "herdr-origin", "- INTEGRATION_TARGET: v2")
				order := f.acceptAutoOrderFor(t, card, "", "")
				authID := "sa-herdr-origin-1"

				hcSock, _ := startUnixSocketListener(t, "hc-fb-*")
				herdrSock := filepath.Join(t.TempDir(), "dead-herdr.sock")
				if alive {
					herdrSock, _ = startUnixSocketListener(t, "herdr-live-*")
				}

				binDir := t.TempDir()
				hcLog := filepath.Join(t.TempDir(), "hc.log")
				herdrLog := filepath.Join(t.TempDir(), "herdr.log")
				fakeHC := writeFakeHC(t, binDir, hcLog, "", false, "")
				fakeHerdr := writeFakeHerdrForAffinity(t, binDir, herdrLog)
				prevLookPath := lookPath
				lookPath = func(name string) (string, error) {
					switch name {
					case "hc":
						return fakeHC, nil
					case "herdr":
						return fakeHerdr, nil
					default:
						return "", errors.New("not found")
					}
				}
				t.Cleanup(func() { lookPath = prevLookPath })

				testassert.NoErr(t, remote.SaveAuthTerminalContext(f.session.Home, remote.AuthTerminalContext{
					AuthID:   authID,
					Launcher: "herdr",
					Env:      map[string]string{"HERDR_ENV": "1", "HERDR_WORKSPACE_ID": "ws1", "HERDR_SOCKET_PATH": herdrSock},
				}))

				f.cfg.Launcher = terminal.Auto
				clearAutoLauncherEnv(t)
				t.Setenv("HC_SOCKET", hcSock)
				t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))

				res, err := launchRemote(remoteLaunchInput{Agent: "claude", Launcher: "", TaskID: card.TaskID, StartOrder: order.ID, StartAuth: authID})
				testassert.NoErr(t, err)
				testassert.Eq(t, res.Plan.Launcher, wantLauncher)
				if alive {
					data, err := os.ReadFile(herdrLog)
					testassert.NoErr(t, err)
					testassert.Contains(t, string(data), "--workspace ws1")
					testassert.Contains(t, string(data), "HERDR_SOCKET_PATH="+herdrSock)
				}
			})
		}
	})

	t.Run("luvus origin launches in luvus when pane is alive and falls back to ResolveBackground when closed", func(t *testing.T) {
		for _, alive := range []bool{true, false} {
			name := "luvus alive"
			wantLauncher := "luvus"
			if !alive {
				name = "luvus closed falls back to live herdr-core"
				wantLauncher = "herdr-core"
			}
			t.Run(name, func(t *testing.T) {
				f := newStartBaseFixture(t)
				card := f.todo(t, "luvus-origin", "- INTEGRATION_TARGET: v2")
				order := f.acceptAutoOrderFor(t, card, "", "")
				authID := "sa-luvus-origin-1"

				hcSock, _ := startUnixSocketListener(t, "hc-luvus-*")
				binDir := t.TempDir()
				hcLog := filepath.Join(t.TempDir(), "hc.log")
				luvusLog := filepath.Join(t.TempDir(), "luvus.log")
				fakeHC := writeFakeHC(t, binDir, hcLog, "", false, "")
				fakeLuvus := writeFakeLuvusForAffinity(t, binDir, luvusLog, alive)
				prevLookPath := lookPath
				lookPath = func(name string) (string, error) {
					switch name {
					case "hc":
						return fakeHC, nil
					case "luvus":
						return fakeLuvus, nil
					default:
						return "", errors.New("not found")
					}
				}
				t.Cleanup(func() { lookPath = prevLookPath })

				testassert.NoErr(t, remote.SaveAuthTerminalContext(f.session.Home, remote.AuthTerminalContext{
					AuthID:   authID,
					Launcher: "luvus",
					Env:      map[string]string{"LUVUS_ENV": "1", "LUVUS_PANE_ID": "3"},
				}))

				f.cfg.Launcher = terminal.Auto
				clearAutoLauncherEnv(t)
				t.Setenv("HC_SOCKET", hcSock)
				t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))

				res, err := launchRemote(remoteLaunchInput{Agent: "claude", Launcher: "", TaskID: card.TaskID, StartOrder: order.ID, StartAuth: authID})
				testassert.NoErr(t, err)
				testassert.Eq(t, res.Plan.Launcher, wantLauncher)
				if alive {
					data, err := os.ReadFile(luvusLog)
					testassert.NoErr(t, err)
					testassert.Contains(t, string(data), "pane split 3")
				}
			})
		}
	})

	t.Run("explicit launcher and non-auto host config override saved origin context", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			cfgLauncher string
			override    string
		}{
			{"explicit launcher override", terminal.Auto, "tmux-session"},
			{"non-auto host config", "tmux-session", ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f := newStartBaseFixture(t)
				card := f.todo(t, "override-origin", "- INTEGRATION_TARGET: v2")
				order := f.acceptAutoOrderFor(t, card, "", tc.override)
				authID := "sa-override-1"

				hcSock, _ := startUnixSocketListener(t, "hc-ov-*")
				binDir := t.TempDir()
				hcLog := filepath.Join(t.TempDir(), "hc.log")
				tmuxLog := filepath.Join(t.TempDir(), "tmux.log")
				fakeHC := writeFakeHC(t, binDir, hcLog, "sp1", false, "")
				fakeTmux := writeFakeTmuxForAffinity(t, binDir, tmuxLog, true)
				prevLookPath := lookPath
				lookPath = func(name string) (string, error) {
					switch name {
					case "hc":
						return fakeHC, nil
					case "tmux":
						return fakeTmux, nil
					default:
						return "", errors.New("not found")
					}
				}
				t.Cleanup(func() { lookPath = prevLookPath })

				testassert.NoErr(t, remote.SaveAuthTerminalContext(f.session.Home, remote.AuthTerminalContext{
					AuthID:   authID,
					Launcher: "herdr-core",
					Env:      map[string]string{"HC_TERMINAL_ID": "t3", "HC_SOCKET": hcSock},
					Space:    "sp1",
				}))

				f.cfg.Launcher = tc.cfgLauncher
				clearAutoLauncherEnv(t)
				t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))

				res, err := launchRemote(remoteLaunchInput{Agent: "claude", Launcher: tc.override, TaskID: card.TaskID, StartOrder: order.ID, StartAuth: authID})
				testassert.NoErr(t, err)
				testassert.Eq(t, res.Plan.Launcher, "tmux-session")
			})
		}
	})

	t.Run("missing, corrupt, symlinked, unknown launcher, or non-whitelisted env falls back to ResolveBackground", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			setup func(t *testing.T, home, authID string)
		}{
			{
				name:  "missing file",
				setup: func(t *testing.T, home, authID string) {},
			},
			{
				name: "corrupt JSON",
				setup: func(t *testing.T, home, authID string) {
					dir := filepath.Join(home, "auth-terminals")
					testassert.NoErr(t, os.MkdirAll(dir, 0o700))
					testassert.NoErr(t, os.WriteFile(filepath.Join(dir, authID+".json"), []byte("{bad"), 0o600))
				},
			},
			{
				name: "symlink",
				setup: func(t *testing.T, home, authID string) {
					dir := filepath.Join(home, "auth-terminals")
					testassert.NoErr(t, os.MkdirAll(dir, 0o700))
					target := filepath.Join(t.TempDir(), "real.json")
					testassert.NoErr(t, os.WriteFile(target, []byte(`{"schema":1,"auth_id":"`+authID+`","launcher":"tmux","env":{"TMUX":"/tmp/t,1,0","TMUX_PANE":"%1"},"created_at":"2026-12-22T00:00:00Z"}`), 0o600))
					testassert.NoErr(t, os.Symlink(target, filepath.Join(dir, authID+".json")))
				},
			},
			{
				name: "unknown launcher",
				setup: func(t *testing.T, home, authID string) {
					testassert.NoErr(t, remote.SaveAuthTerminalContext(home, remote.AuthTerminalContext{
						AuthID:   authID,
						Launcher: "no-such-launcher",
					}))
				},
			},
			{
				name: "non-whitelisted PATH key rejected and never injected",
				setup: func(t *testing.T, home, authID string) {
					testassert.NoErr(t, remote.SaveAuthTerminalContext(home, remote.AuthTerminalContext{
						AuthID:   authID,
						Launcher: "tmux",
						Env:      map[string]string{"TMUX": "/tmp/t,1,0", "TMUX_PANE": "%1", "PATH": "/evil/bin"},
					}))
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f := newStartBaseFixture(t)
				card := f.todo(t, "unsafe-origin", "- INTEGRATION_TARGET: v2")
				order := f.acceptAutoOrderFor(t, card, "", "")
				authID := "sa-unsafe-1"
				tc.setup(t, f.session.Home, authID)

				hcSock, _ := startUnixSocketListener(t, "hc-safe-*")
				binDir := t.TempDir()
				hcLog := filepath.Join(t.TempDir(), "hc.log")
				tmuxLog := filepath.Join(t.TempDir(), "tmux.log")
				fakeHC := writeFakeHC(t, binDir, hcLog, "", false, "")
				fakeTmux := writeFakeTmuxForAffinity(t, binDir, tmuxLog, true)
				prevLookPath := lookPath
				lookPath = func(name string) (string, error) {
					switch name {
					case "hc":
						return fakeHC, nil
					case "tmux":
						return fakeTmux, nil
					default:
						return "", errors.New("not found")
					}
				}
				t.Cleanup(func() { lookPath = prevLookPath })

				f.cfg.Launcher = terminal.Auto
				clearAutoLauncherEnv(t)
				t.Setenv("HC_SOCKET", hcSock)
				t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))

				res, err := launchRemote(remoteLaunchInput{Agent: "claude", Launcher: "", TaskID: card.TaskID, StartOrder: order.ID, StartAuth: authID})
				testassert.NoErr(t, err)
				testassert.Eq(t, res.Plan.Launcher, "herdr-core")
				testassert.NotContains(t, os.Getenv("PATH"), "/evil/bin")
			})
		}
	})
}
