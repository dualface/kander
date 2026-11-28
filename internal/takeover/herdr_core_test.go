package takeover

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/liveness"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/terminal/builtin"
)

// writeFakeHC installs an hc whose terminal t8 runs claude with session s1
// until the agent receives /exit; then the --rm terminal is gone. status
// sets the reported OSC 7501 status of the live terminal.
func writeFakeHC(t *testing.T, fakeBin, root, status string) string {
	t.Helper()
	log := filepath.Join(root, "hc.log")
	exited := filepath.Join(root, "hc.exited")
	live := `{"address":"t8","labels":{"kander.session":"s1"},"state":"live","status":` + status + `}`
	script := `#!/bin/sh
printf '%s\n' "$*" >> ` + log + `
gone() { printf '%s\n' '{"error":{"kind":"not_found","message":"no terminal"}}' >&2; exit 3; }
case "$1" in
get) [ -f ` + exited + ` ] && gone; printf '%s\n' '` + live + `' ;;
ls) if [ -f ` + exited + ` ]; then printf '%s\n' '{"terminals":[]}'; else printf '%s\n' '{"terminals":[{"address":"t8","state":"live"}]}'; fi ;;
send) case "$4" in /exit|/quit) : > ` + exited + ` ;; esac; printf '{}\n' ;;
kill|rm) : > ` + exited + `; gone ;;
*) printf '{}\n' ;;
esac
`
	if err := os.WriteFile(filepath.Join(fakeBin, "hc"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return log
}

// After a takeover, the old herdr-core terminal is closed through the
// dismiss gates: the old agent gets its exit command and its terminal goes.
func TestCleanupClosesOldHerdrCoreTerminal(t *testing.T) {
	root, fakeBin := setupBoard(t)
	log := writeFakeHC(t, fakeBin, root, `{"app":"claude-code","state":"idle"}`)
	result := Cleanup("herdr-core:t8", launch.AgentSession{Agent: "claude", Reference: "s1"}, "herdr-core:t9", 61)
	if !result.Cleaned || result.Channel != "herdr-core" || result.Container != "t8" {
		t.Fatalf("result=%+v\n%s", result, mustReadFile(t, log))
	}
	calls := mustReadFile(t, log)
	if !strings.Contains(calls, "send --json t8 /exit") {
		t.Fatalf("calls:\n%s", calls)
	}
}

// An old terminal that has not reported its program status is kept: Kander
// cannot tell which agent runs there.
func TestCleanupKeepsUnreportedHerdrCoreTerminal(t *testing.T) {
	root, fakeBin := setupBoard(t)
	log := writeFakeHC(t, fakeBin, root, "null")
	result := Cleanup("herdr-core:t8", launch.AgentSession{Agent: "claude", Reference: "s1"}, "herdr-core:t9", 61)
	if result.Cleaned || strings.Contains(mustReadFile(t, log), "send") || strings.Contains(mustReadFile(t, log), "kill") {
		t.Fatalf("result=%+v\n%s", result, mustReadFile(t, log))
	}
}

// An agent that never reports (cursor) is proved by its session marker: the old
// terminal gets the exit command without a status check and closes once the
// terminal is gone; a terminal of another session is kept untouched.
func TestCleanupUnreportedAgentTerminalByMarker(t *testing.T) {
	for _, tc := range []struct {
		reference string
		cleaned   bool
	}{{"s1", true}, {"other", false}} {
		root, fakeBin := setupBoard(t)
		log := writeFakeHC(t, fakeBin, root, "null")
		result := Cleanup("herdr-core:t8", launch.AgentSession{Agent: "cursor", Reference: tc.reference}, "herdr-core:t9", 61)
		calls := mustReadFile(t, log)
		if result.Cleaned != tc.cleaned || strings.Contains(calls, "send --json t8 /quit") != tc.cleaned {
			t.Fatalf("reference %s: result=%+v\n%s", tc.reference, result, calls)
		}
		if !tc.cleaned && strings.Contains(calls, "kill") {
			t.Fatalf("a terminal of another session was closed:\n%s", calls)
		}
	}
}

// While the marker of an agent that never reports still matches, the exit
// wait keeps waiting until its timeout.
func TestAgentWaitExitKeepsWaitingForUnreportedAgent(t *testing.T) {
	root, fakeBin := setupBoard(t)
	writeFakeHC(t, fakeBin, root, "null")
	backend, ok := terminal.Lookup(builtin.HerdrCore)
	if !ok {
		t.Fatal("herdr-core is not registered")
	}
	address := terminal.Address{Container: "t8", Pane: "t8"}
	_, err := agentWaitExit(backend, filepath.Join(fakeBin, "hc"), address, launch.AgentSession{Agent: "cursor", Reference: "s1"}, 0.3, nil)
	if want := takeoverError("takeover.timed_out_waiting_for_the_agent_to_exit", "t8"); err == nil || err.Error() != want.Error() {
		t.Fatalf("err=%v, want %v", err, want)
	}
}

// A cleared session marker means the agent that never reports left its pane:
// the exit wait ends with the pane still there.
func TestAgentWaitExitEndsWhenUnreportedMarkerIsCleared(t *testing.T) {
	root, fakeBin := setupBoard(t)
	writeFakeHC(t, fakeBin, root, "null")
	program := filepath.Join(fakeBin, "hc")
	script := mustReadFile(t, program)
	cleared := strings.ReplaceAll(script, `"labels":{"kander.session":"s1"}`, `"labels":{}`)
	if cleared == script {
		t.Fatal("the fake hc carries no session label to clear")
	}
	if err := os.WriteFile(program, []byte(cleared), 0o755); err != nil {
		t.Fatal(err)
	}
	backend, ok := terminal.Lookup(builtin.HerdrCore)
	if !ok {
		t.Fatal("herdr-core is not registered")
	}
	address := terminal.Address{Container: "t8", Pane: "t8"}
	paneExists, err := agentWaitExit(backend, program, address, launch.AgentSession{Agent: "cursor", Reference: "s1"}, 5, nil)
	if err != nil || !paneExists {
		t.Fatalf("paneExists=%v err=%v", paneExists, err)
	}
}

// The dismiss checks accept the pane of an agent that never reports by its
// session marker, without a status, and refuse a pane of another session;
// they send nothing either way.
func TestDismissChecksUnreportedAgentByMarker(t *testing.T) {
	root, fakeBin := setupBoard(t)
	log := writeFakeHC(t, fakeBin, root, "null")
	backend, ok := terminal.Lookup(builtin.HerdrCore)
	if !ok {
		t.Fatal("herdr-core is not registered")
	}
	address := terminal.Address{Container: "t8", Pane: "t8"}
	exit, err := checkAgentPaneAt(backend, address, true, liveness.TaskSession{Agent: "cursor", Reference: "s1"}, false)
	if err != nil || !exit.agentAware || exit.target != address {
		t.Fatalf("exit=%+v err=%v", exit, err)
	}
	if _, err := checkAgentPaneAt(backend, address, true, liveness.TaskSession{Agent: "cursor", Reference: "other"}, false); err == nil {
		t.Fatal("a pane of another session passed the dismiss checks")
	}
	if calls := mustReadFile(t, log); strings.Contains(calls, "send") || strings.Contains(calls, "kill") {
		t.Fatalf("the checks ran a terminal operation:\n%s", calls)
	}
}

func mustReadFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
