package launch

import (
	"net"
	"os"
	"path/filepath"
	"testing"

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

func installTestTerminalDefinition(t *testing.T, name, body string) {
	t.Helper()
	global := t.TempDir()
	termDir := filepath.Join(global, terminal.DefinitionsDirName)
	testassert.NoErr(t, os.MkdirAll(termDir, 0o755))
	testassert.NoErr(t, os.WriteFile(filepath.Join(termDir, name+".json"), []byte(body), 0o644))
	savedDirs := terminal.DefinitionDirs
	terminal.DefinitionDirs = func() []terminal.DefinitionDir {
		return []terminal.DefinitionDir{{Source: terminal.SourceGlobal, Root: global, Path: termDir}}
	}
	t.Cleanup(func() {
		terminal.DefinitionDirs = savedDirs
		terminal.ReloadDefinitions()
	})
	terminal.ReloadDefinitions()
	_, ok := terminal.Lookup(name)
	testassert.True(t, ok, "definition %s failed to load: %+v", name, terminal.DefinitionReports())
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

func writeFakeHerdrForAffinity(t *testing.T, dir, logPath string, workspaceAlive bool) string {
	t.Helper()
	script := filepath.Join(dir, "herdr")
	wsBlock := `printf '%s\n' '{"result":{"workspace":{"workspace_id":"ws1"}}}'`
	if !workspaceAlive {
		wsBlock = `printf '%s\n' '{"error":{"code":"workspace_not_found"}}' >&2; exit 1`
	}
	body := `#!/bin/sh
printf '%s | HERDR_SOCKET_PATH=%s KANDER_START_AUTH=%s\n' "$*" "$HERDR_SOCKET_PATH" "$KANDER_START_AUTH" >> ` + posixQuote(logPath) + `
case "$1 $2" in
"workspace get")
  ` + wsBlock + `
  ;;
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
