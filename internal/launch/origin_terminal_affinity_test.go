package launch

import (
	"encoding/json"
	"errors"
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

func TestAuthorizeCapturesAndRevokesOriginTerminalContext(t *testing.T) {
	skipOnWindows(t)

	setupAuthFixture := func(t *testing.T) (startBaseFixture, api.Task, string) {
		t.Helper()
		f := newStartBaseFixture(t)
		f.cfg.Launcher = terminal.Auto
		scopeCfg, err := config.LoadScope(false)
		testassert.NoErr(t, err)
		scopeCfg.Launcher = terminal.Auto
		scopeCfg.Project.Name = f.cfg.Project.Name
		scopeCfg.Server.URL = f.cfg.Server.URL
		_, err = config.Save(scopeCfg)
		testassert.NoErr(t, err)
		initTestPolicy(t, f.session)
		card := f.todo(t, "auth-origin", "- INTEGRATION_TARGET: v2")
		_, err = remote.RegisterProject(f.session.Home, f.session.ServerURL, api.ProjectID(f.session.Info.Name), f.session.Info.Name, f.cwd, time.Now())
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
			Projects:      []api.HostProject{{Project: f.session.Info.Name, ProjectID: f.session.Info.ID, Agents: []string{"claude"}, Launchers: []string{"herdr-core", "tmux-session"}}},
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
			Projects:      []api.HostProject{{Project: f.session.Info.Name, ProjectID: f.session.Info.ID, Agents: []string{"claude"}, Launchers: []string{"tmux-session"}}},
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

	t.Run("custom definition with DATABASE_URL in requires.env never persists or forwards DATABASE_URL", func(t *testing.T) {
		f, card, _ := setupAuthFixture(t)
		clearAutoLauncherEnv(t)

		customDef := `{
  "schema_version": 1,
  "name": "dbterm",
  "binary": "dbterm",
  "capabilities": {"container": true},
  "address": [{"name": "pane"}],
  "errors": {},
  "launchers": {
    "dbterm": {
      "auto_priority": 500,
      "origin_env": ["DBTERM_PANE"],
      "requires": {
        "platform": "posix",
        "binary": true,
        "inside_session": true,
        "env": [{"name": "DBTERM_PANE"}, {"name": "DATABASE_URL"}]
      }
    }
  },
  "ops": {
    "create_container": {"steps": [{"argv": ["create"], "store": "c"}], "result": {"container": "{step.c.text}", "pane": "{step.c.text}"}},
    "run_command": {"steps": [{"argv": ["run", "{pane}", "{command}"]}]},
    "pane_facts": {"steps": [{"argv": ["facts", "{pane}"], "store": "f"}], "result": {}},
    "read_output": {"steps": [{"argv": ["read", "{pane}"], "store": "r"}], "result": {"text": "{step.r.text}"}},
    "deliver_text": {"steps": [{"argv": ["deliver", "{pane}", "{text}"]}]},
    "topology": {"steps": [{"argv": ["topo", "{pane}"], "store": "t"}], "result": {"container": "{pane}"}},
    "container_exists": {"steps": [{"argv": ["exists", "{pane}"]}]},
    "reverse_lookup": {"steps": [{"argv": ["ls"], "store": "l"}], "rows": {"from": "l", "fields": {"pane": "regex:^(.*)$"}, "match": "field:row.pane={agent}", "result": {"container": "{row.pane}", "pane": "{row.pane}"}}},
    "close_container": {"steps": [{"argv": ["close", "{pane}"]}]}
  }
}`
		installTestTerminalDefinition(t, "dbterm", customDef)

		const secretDSN = "postgres://admin:super-secret-pass@db.internal:5432/prod"
		t.Setenv("DBTERM_PANE", "p42")
		t.Setenv("DATABASE_URL", secretDSN)

		digest := planDigest(t, card.TaskID)
		code, stdout, stderr := commandtest.Capture(func() int {
			return commandtest.Run(NewStartCommand(), "--json", "authorize", "--confirm", digest, "--by", "tester", "--source", "user", "--decision", "ok", card.TaskID)
		})
		testassert.Eq(t, code, 0, "stderr=%s stdout=%s", stderr, stdout)
		var authOut api.StartAuthorization
		testassert.NoErr(t, json.Unmarshal([]byte(stdout), &authOut))

		rawContext, err := os.ReadFile(filepath.Join(f.session.Home, "auth-terminals", authOut.ID+".json"))
		testassert.NoErr(t, err)
		testassert.NotContains(t, string(rawContext), "DATABASE_URL")
		testassert.NotContains(t, string(rawContext), "super-secret-pass")

		saved, ok := remote.LoadAuthTerminalContext(f.session.Home, authOut.ID)
		testassert.True(t, ok)
		testassert.DeepEq(t, saved.Env, map[string]string{"DBTERM_PANE": "p42"})
		_, hasDB := saved.Env["DATABASE_URL"]
		testassert.False(t, hasDB)

		order := f.acceptAutoOrderFor(t, f.todo(t, "dbterm-child", "- INTEGRATION_TARGET: v2"), "", "")
		t.Setenv("DBTERM_PANE", "")
		t.Setenv("DATABASE_URL", "")
		hcSock, _ := startUnixSocketListener(t, "hc-dbterm-*")
		binDir := t.TempDir()
		hcLog := filepath.Join(t.TempDir(), "hc.log")
		dbLog := filepath.Join(t.TempDir(), "dbterm.log")
		fakeHC := writeFakeHC(t, binDir, hcLog, "", false, "")
		fakeDBTerm := filepath.Join(binDir, "dbterm")
		testassert.NoErr(t, os.WriteFile(fakeDBTerm, []byte("#!/bin/sh\nprintf 'DATABASE_URL=%s\n' \"$DATABASE_URL\" >> "+posixQuote(dbLog)+"\nexit 1\n"), 0o755))
		prevLookPath := lookPath
		lookPath = func(name string) (string, error) {
			switch name {
			case "hc":
				return fakeHC, nil
			case "dbterm":
				return fakeDBTerm, nil
			default:
				return "", errors.New("not found")
			}
		}
		t.Cleanup(func() { lookPath = prevLookPath })
		t.Setenv("HC_SOCKET", hcSock)
		t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, order.TaskID))

		res, err := launchRemote(remoteLaunchInput{Agent: "claude", Launcher: "", TaskID: order.TaskID, StartOrder: order.ID, StartAuth: authOut.ID})
		testassert.NoErr(t, err)
		testassert.Eq(t, res.Plan.Launcher, "herdr-core")
		if data, err := os.ReadFile(dbLog); err == nil {
			testassert.NotContains(t, string(data), "super-secret-pass")
		}
		hcData, err := os.ReadFile(hcLog)
		testassert.NoErr(t, err)
		testassert.NotContains(t, string(hcData), "super-secret-pass")
	})

	t.Run("custom definition with origin_pane_env in requires.env and omitted origin_env launches in origin pane", func(t *testing.T) {
		f, card, _ := setupAuthFixture(t)
		clearAutoLauncherEnv(t)

		customDef := `{
  "schema_version": 1,
  "name": "paneterm",
  "binary": "paneterm",
  "capabilities": {"container": true},
  "address": [{"name": "pane"}],
  "errors": {},
  "launchers": {
    "paneterm": {
      "auto_priority": 500,
      "origin_pane_env": "CUSTOM_PANE_ID",
      "requires": {
        "platform": "posix",
        "binary": true,
        "inside_session": true,
        "env": [{"name": "CUSTOM_PANE_ID"}]
      }
    }
  },
  "ops": {
    "create_container": {"steps": [{"argv": ["create", "{env.CUSTOM_PANE_ID}"], "store": "c"}], "result": {"container": "{step.c.text}", "pane": "{step.c.text}"}},
    "run_command": {"steps": [{"argv": ["run", "{pane}", "{command}"]}]},
    "pane_facts": {"steps": [{"argv": ["facts", "{pane}"], "store": "f"}], "result": {}},
    "read_output": {"steps": [{"argv": ["read", "{pane}"], "store": "r"}], "result": {"text": "{step.r.text}"}},
    "deliver_text": {"steps": [{"argv": ["deliver", "{pane}", "{text}"]}]},
    "topology": {"steps": [{"argv": ["topo", "{pane}"], "store": "t"}], "result": {"container": "{pane}"}},
    "container_exists": {"steps": [{"argv": ["exists", "{pane}"]}]},
    "reverse_lookup": {"steps": [{"argv": ["ls"], "store": "l"}], "rows": {"from": "l", "fields": {"pane": "regex:^(.*)$"}, "match": "field:row.pane={agent}", "result": {"container": "{row.pane}", "pane": "{row.pane}"}}},
    "close_container": {"steps": [{"argv": ["close", "{pane}"]}]}
  }
}`
		installTestTerminalDefinition(t, "paneterm", customDef)
		t.Setenv("CUSTOM_PANE_ID", "p42")

		digest := planDigest(t, card.TaskID)
		code, stdout, stderr := commandtest.Capture(func() int {
			return commandtest.Run(NewStartCommand(), "--json", "authorize", "--confirm", digest, "--by", "tester", "--source", "user", "--decision", "ok", card.TaskID)
		})
		testassert.Eq(t, code, 0, "stderr=%s stdout=%s", stderr, stdout)
		var authOut api.StartAuthorization
		testassert.NoErr(t, json.Unmarshal([]byte(stdout), &authOut))

		saved, ok := remote.LoadAuthTerminalContext(f.session.Home, authOut.ID)
		testassert.True(t, ok)
		testassert.Eq(t, saved.Launcher, "paneterm")
		testassert.DeepEq(t, saved.Env, map[string]string{"CUSTOM_PANE_ID": "p42"})

		orderCard := f.todo(t, "paneterm-run", "- INTEGRATION_TARGET: v2")
		order := f.acceptAutoOrderFor(t, orderCard, "", "")
		clearAutoLauncherEnv(t)
		t.Setenv("CUSTOM_PANE_ID", "")

		hcSock, _ := startUnixSocketListener(t, "hc-paneterm-*")
		binDir := t.TempDir()
		hcLog := filepath.Join(t.TempDir(), "hc.log")
		paneLog := filepath.Join(t.TempDir(), "paneterm.log")
		fakeHC := writeFakeHC(t, binDir, hcLog, "", false, "")
		fakePaneTerm := filepath.Join(binDir, "paneterm")
		testassert.NoErr(t, os.WriteFile(fakePaneTerm, []byte(`#!/bin/sh
printf '%s | CUSTOM_PANE_ID=%s\n' "$*" "$CUSTOM_PANE_ID" >> `+posixQuote(paneLog)+`
case "$1" in
exists) exit 0 ;;
create) printf 'p99' ;;
read) printf '$ \n' ;;
*) exit 0 ;;
esac
`), 0o755))
		prevLookPath := lookPath
		lookPath = func(name string) (string, error) {
			switch name {
			case "hc":
				return fakeHC, nil
			case "paneterm":
				return fakePaneTerm, nil
			default:
				return "", errors.New("not found")
			}
		}
		t.Cleanup(func() { lookPath = prevLookPath })
		t.Setenv("HC_SOCKET", hcSock)
		t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, orderCard.TaskID))

		res, err := launchRemote(remoteLaunchInput{Agent: "claude", Launcher: "", TaskID: orderCard.TaskID, StartOrder: order.ID, StartAuth: authOut.ID})
		testassert.NoErr(t, err)
		testassert.Eq(t, res.Plan.Launcher, "paneterm")
		paneData, err := os.ReadFile(paneLog)
		testassert.NoErr(t, err)
		testassert.Contains(t, string(paneData), "exists p42")
		testassert.Contains(t, string(paneData), "create p42")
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

	t.Run("herdr origin launches in herdr when socket and workspace are alive and falls back to ResolveBackground when socket or workspace is closed", func(t *testing.T) {
		for _, tc := range []struct {
			name           string
			socketAlive    bool
			workspaceAlive bool
			wantLauncher   string
		}{
			{"herdr socket and workspace alive", true, true, "herdr"},
			{"herdr socket closed falls back to live herdr-core", false, true, "herdr-core"},
			{"herdr socket alive but workspace closed falls back to live herdr-core without tab create", true, false, "herdr-core"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f := newStartBaseFixture(t)
				card := f.todo(t, "herdr-origin", "- INTEGRATION_TARGET: v2")
				order := f.acceptAutoOrderFor(t, card, "", "")
				authID := "sa-herdr-origin-1"

				hcSock, _ := startUnixSocketListener(t, "hc-fb-*")
				herdrSock := filepath.Join(t.TempDir(), "dead-herdr.sock")
				if tc.socketAlive {
					herdrSock, _ = startUnixSocketListener(t, "herdr-live-*")
				}

				binDir := t.TempDir()
				hcLog := filepath.Join(t.TempDir(), "hc.log")
				herdrLog := filepath.Join(t.TempDir(), "herdr.log")
				fakeHC := writeFakeHC(t, binDir, hcLog, "", false, "")
				fakeHerdr := writeFakeHerdrForAffinity(t, binDir, herdrLog, tc.workspaceAlive)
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
				testassert.Eq(t, res.Plan.Launcher, tc.wantLauncher)
				if tc.wantLauncher == "herdr" {
					data, err := os.ReadFile(herdrLog)
					testassert.NoErr(t, err)
					testassert.Contains(t, string(data), "workspace get ws1")
					testassert.Contains(t, string(data), "--workspace ws1")
					testassert.Contains(t, string(data), "HERDR_SOCKET_PATH="+herdrSock)
				} else if tc.socketAlive && !tc.workspaceAlive {
					data, err := os.ReadFile(herdrLog)
					testassert.NoErr(t, err)
					testassert.Contains(t, string(data), "workspace get ws1")
					testassert.NotContains(t, string(data), "tab create")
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

	t.Run("old authorization without local context skips worker non-background auto env and uses ResolveBackground", func(t *testing.T) {
		f := newStartBaseFixture(t)
		card := f.todo(t, "old-auth-bg", "- INTEGRATION_TARGET: v2")
		order := f.acceptAutoOrderFor(t, card, "", "")
		authID := "sa-legacy-no-file"

		customDef := `{
  "schema_version": 1,
  "name": "customterm",
  "binary": "customterm",
  "capabilities": {"container": true},
  "address": [{"name": "pane"}],
  "errors": {},
  "launchers": {
    "customterm": {
      "auto_priority": 900,
      "requires": {
        "platform": "posix",
        "binary": true,
        "inside_session": true,
        "env": [{"name": "CUSTOM_TERM_SOCKET"}]
      },
      "ops": {
        "prepare": {
          "steps": [{"argv": ["prepare-probe"], "store": "p"}]
        }
      }
    }
  },
  "ops": {
    "create_container": {"steps": [{"argv": ["create"], "store": "c"}], "result": {"container": "{step.c.text}", "pane": "{step.c.text}"}},
    "run_command": {"steps": [{"argv": ["run", "{pane}", "{command}"]}]},
    "pane_facts": {"steps": [{"argv": ["facts", "{pane}"], "store": "f"}], "result": {}},
    "read_output": {"steps": [{"argv": ["read", "{pane}"], "store": "r"}], "result": {"text": "{step.r.text}"}},
    "deliver_text": {"steps": [{"argv": ["deliver", "{pane}", "{text}"]}]},
    "topology": {"steps": [{"argv": ["topo", "{pane}"], "store": "t"}], "result": {"container": "{pane}"}},
    "container_exists": {"steps": [{"argv": ["exists", "{pane}"]}]},
    "reverse_lookup": {"steps": [{"argv": ["ls"], "store": "l"}], "rows": {"from": "l", "fields": {"pane": "regex:^(.*)$"}, "match": "field:row.pane={agent}", "result": {"container": "{row.pane}", "pane": "{row.pane}"}}},
    "close_container": {"steps": [{"argv": ["close", "{pane}"]}]}
  }
}`
		installTestTerminalDefinition(t, "customterm", customDef)

		hcSock, _ := startUnixSocketListener(t, "hc-legacy-*")
		binDir := t.TempDir()
		hcLog := filepath.Join(t.TempDir(), "hc.log")
		customLog := filepath.Join(t.TempDir(), "customterm.log")
		fakeHC := writeFakeHC(t, binDir, hcLog, "", false, "")
		fakeCustom := filepath.Join(binDir, "customterm")
		testassert.NoErr(t, os.WriteFile(fakeCustom, []byte("#!/bin/sh\nprintf '%s\n' \"$*\" >> "+posixQuote(customLog)+"\nexit 0\n"), 0o755))
		prevLookPath := lookPath
		lookPath = func(name string) (string, error) {
			switch name {
			case "hc":
				return fakeHC, nil
			case "customterm":
				return fakeCustom, nil
			default:
				return "", errors.New("not found")
			}
		}
		t.Cleanup(func() { lookPath = prevLookPath })

		f.cfg.Launcher = terminal.Auto
		clearAutoLauncherEnv(t)
		t.Setenv("CUSTOM_TERM_SOCKET", "/tmp/custom.sock")
		t.Setenv("HC_SOCKET", hcSock)
		t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))

		res, err := launchRemote(remoteLaunchInput{Agent: "claude", Launcher: "", TaskID: card.TaskID, StartOrder: order.ID, StartAuth: authID})
		testassert.NoErr(t, err)
		testassert.Eq(t, res.Plan.Launcher, "herdr-core")
		_, statErr := os.Stat(customLog)
		testassert.True(t, os.IsNotExist(statErr), "custom non-background launcher prepare must not be invoked")
	})
}
