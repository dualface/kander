package takeover

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/internal/launch"
	"github.com/dualface/kander/internal/liveness"
	"github.com/dualface/kander/internal/terminal"
	"github.com/dualface/kander/internal/terminal/builtin"
)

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

func TestCleanupKeepsUnreportedHerdrCoreTerminal(t *testing.T) {
	root, fakeBin := setupBoard(t)
	log := writeFakeHC(t, fakeBin, root, "null")
	result := Cleanup("herdr-core:t8", launch.AgentSession{Agent: "claude", Reference: "s1"}, "herdr-core:t9", 61)
	if result.Cleaned || strings.Contains(mustReadFile(t, log), "send") || strings.Contains(mustReadFile(t, log), "kill") {
		t.Fatalf("result=%+v\n%s", result, mustReadFile(t, log))
	}
}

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

func TestAgentWaitExitKeepsWaitingForUnreportedAgent(t *testing.T) {
	root, fakeBin := setupBoard(t)
	log := writeFakeHC(t, fakeBin, root, "null")
	backend, ok := terminal.Lookup(builtin.HerdrCore)
	if !ok {
		t.Fatal("herdr-core is not registered")
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	prevNow, prevSleep := nowFn, sleepFn
	sleeps := 0
	nowFn = func() time.Time { return now }
	sleepFn = func(d time.Duration) {
		sleeps++
		if sleeps == 1 {
			now = now.Add(d)
			return
		}
		now = now.Add(time.Minute)
	}
	t.Cleanup(func() {
		nowFn = prevNow
		sleepFn = prevSleep
	})
	address := terminal.Address{Container: "t8", Pane: "t8"}
	_, err := agentWaitExit(backend, filepath.Join(fakeBin, "hc"), address, launch.AgentSession{Agent: "cursor", Reference: "s1"}, 60)
	if want := takeoverError("takeover.timed_out_waiting_for_the_agent_to_exit", "t8"); err == nil || err.Error() != want.Error() {
		t.Fatalf("err=%v, want %v", err, want)
	}
	if sleeps != 2 {
		t.Fatalf("sleeps=%d, want 2", sleeps)
	}
	if calls := mustReadFile(t, log); strings.Count("\n"+calls, "\nget ") != 2 {
		t.Fatalf("probes=%d, want 2\n%s", strings.Count("\n"+calls, "\nget "), calls)
	}
}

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
	paneExists, err := agentWaitExit(backend, program, address, launch.AgentSession{Agent: "cursor", Reference: "s1"}, 5)
	if err != nil || !paneExists {
		t.Fatalf("paneExists=%v err=%v", paneExists, err)
	}
}

func TestDismissUnreportedAgentByMarker(t *testing.T) {
	root, fakeBin := setupBoard(t)
	log := writeFakeHC(t, fakeBin, root, "null")
	backend, ok := terminal.Lookup(builtin.HerdrCore)
	if !ok {
		t.Fatal("herdr-core is not registered")
	}
	address := terminal.Address{Container: "t8", Pane: "t8"}
	channel, container, err := dismissAgentPane(
		backend, address, true,
		liveness.TaskSession{Agent: "cursor", Reference: "s1"},
		launch.AgentSession{Agent: "cursor", Reference: "s1"},
		"/quit", 61,
	)
	if err != nil || channel != builtin.HerdrCore || container != "t8" {
		t.Fatalf("channel=%q container=%q err=%v\n%s", channel, container, err, mustReadFile(t, log))
	}
	if calls := mustReadFile(t, log); !strings.Contains(calls, "send --json t8 /quit") {
		t.Fatalf("exit command not sent:\n%s", calls)
	}

	root2, fakeBin2 := setupBoard(t)
	log2 := writeFakeHC(t, fakeBin2, root2, "null")
	_, _, err = dismissAgentPane(
		backend, address, true,
		liveness.TaskSession{Agent: "cursor", Reference: "other"},
		launch.AgentSession{Agent: "cursor", Reference: "other"},
		"/quit", 61,
	)
	if err == nil {
		t.Fatal("mismatched session passed dismissAgentPane")
	}
	if calls := mustReadFile(t, log2); strings.Contains(calls, "send") || strings.Contains(calls, "kill") {
		t.Fatalf("mismatched dismiss ran terminal operation:\n%s", calls)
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
