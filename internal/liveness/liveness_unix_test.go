//go:build unix

package liveness

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"
)

// A Codex card whose SESSION carries the discovered id, as a remote start on
// herdr-core now records it, is alive in the pane whose marker is that id and
// stopped in a pane that carries another session.
func TestHerdrCoreCodexSessionIsJudgedByThePaneMarker(t *testing.T) {
	resetLang(t)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	writeCompleteConfig(t)
	program, dir := writeFakeHCByPane(t)
	original := lookPath
	lookPath = func(string) (string, error) { return program, nil }
	t.Cleanup(func() { lookPath = original })
	const id = "01a20fe4-5f0f-7a42-a040-cd6e31cc675c"
	panes := map[string]string{"t1": id, "t2": "01a20d36-0000-7000-8000-000000000000"}
	var rows []json.RawMessage
	for pane, marker := range panes {
		body := `{"address":"` + pane + `","labels":{"kander.session":"` + marker + `"},"state":"live","status":{"app":"codex","state":"idle"}}`
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, pane+".json"), []byte(body), 0o600))
		rows = append(rows, json.RawMessage(body))
	}
	list := testkit.MarshalJSON(t, map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{"terminals": rows}})
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "list.json"), list, 0o600))
	reports := ObserveAgentStatus(t.Context(), []AgentStatusInput{
		{TaskID: "marked", Session: "codex " + id, Window: "herdr-core:t1"},
		{TaskID: "other-session", Session: "codex " + id, Window: "herdr-core:t2"},
	}, BatchOptions{})
	testassert.False(t, reports[0].Status != Alive || reports[0].RuntimeState != "idle", "pane with the recorded marker: %+v", reports[0])
	testassert.Eq(t, reports[1].Status, Stopped, "pane with another marker: %+v", reports[1])
}

// writeFakeHCByPane installs an hc whose get answers with <dir>/<terminal>.json,
// or not_found when that file is missing. connect returns a batch RPC fixture.
func writeFakeHCByPane(t *testing.T) (program, dir string) {
	t.Helper()
	dir = t.TempDir()
	program = filepath.Join(dir, "hc")
	script := `#!/bin/sh
printf '%s\n' "$*" >> "` + dir + `/calls"
if [ "$1" = connect ] && [ -f "` + dir + `/list.json" ]; then cat "` + dir + `/list.json"; exit 0; fi
if [ "$1" = get ] && [ -f "` + dir + `/$3.json" ]; then cat "` + dir + `/$3.json"; exit 0; fi
printf '%s\n' '{"error":{"kind":"not_found","message":"no terminal"}}' >&2
exit 3
`
	testassert.NoErr(t, os.WriteFile(program, []byte(script), 0o755))
	return program, dir
}

// One table holds the runtime rules of a herdr-core card: the terminal state
// decides first (finished or lost is lost whatever the status says); a live
// terminal passes Kander's state words through, reports error as blocked with
// the reason, and is unknown while its status is null. A card whose agent
// never reports (cursor) is proved by the session marker alone: alive in the
// unreported runtime state when the marker matches, stopped when it differs or
// another app reports, and unknown without a session reference.
func TestHerdrCoreRuntimeStateRules(t *testing.T) {
	resetLang(t)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	writeCompleteConfig(t)
	program, dir := writeFakeHCByPane(t)
	original := lookPath
	lookPath = func(string) (string, error) { return program, nil }
	t.Cleanup(func() { lookPath = original })
	cases := []struct {
		pane, state, status string
		want, runtime       string
		detail              string
		session             string
	}{
		{"t1", "finished", `{"app":"claude-code","state":"idle"}`, Stopped, Unknown, "", ""},
		{"t2", "lost", `{"app":"claude-code","state":"working"}`, Stopped, Unknown, "", ""},
		{"t3", "live", `{"app":"claude-code","state":"working"}`, Alive, "working", "", ""},
		{"t4", "live", `{"app":"claude-code","state":"blocked"}`, Alive, "blocked", "", ""},
		{"t5", "live", `{"app":"claude-code","state":"idle"}`, Alive, "idle", "", ""},
		{"t6", "live", `{"app":"claude-code","state":"done"}`, Alive, "done", "", ""},
		{"t7", "live", `{"app":"claude-code","state":"error"}`, Alive, "blocked", "error", ""},
		{"t8", "live", "null", Unknown, Unknown, config.Text("program_status.unreported"), ""},
		{"t9", "live", `{"app":"codex","state":"idle"}`, Stopped, Unknown, "", ""},
		{pane: "tu1", state: "live", status: "null", want: Alive, runtime: RuntimeUnreported, detail: config.Text("program_status.agent_alive_unreported"), session: "cursor s1"},
		{pane: "tu2", state: "live", status: "null", want: Stopped, runtime: Unknown, session: "cursor other"},
		{pane: "tu3", state: "finished", status: "null", want: Stopped, runtime: Unknown, session: "cursor s1"},
		{pane: "tu4", state: "live", status: `{"app":"claude-code","state":"idle"}`, want: Stopped, runtime: Unknown, session: "cursor s1"},
		{pane: "tu5", state: "live", status: "null", want: Unknown, runtime: Unknown, detail: config.Text("program_status.unreported_without_session"), session: "cursor"},
	}
	var inputs []AgentStatusInput
	var rows []json.RawMessage
	for _, tc := range cases {
		body := `{"address":"` + tc.pane + `","labels":{"kander.session":"s1"},"state":"` + tc.state + `","status":` + tc.status + `}`
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, tc.pane+".json"), []byte(body), 0o600))
		session := tc.session
		if session == "" {
			session = "claude s1"
		}
		inputs = append(inputs, AgentStatusInput{TaskID: tc.pane, Session: session, Window: "herdr-core:" + tc.pane})
		if tc.state == "live" {
			rows = append(rows, json.RawMessage(body))
		}
	}
	body := testkit.MarshalJSON(t, map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{"terminals": rows}})
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "list.json"), body, 0o600))
	inputs = append(inputs, AgentStatusInput{TaskID: "stale-session", Session: "claude other", Window: "herdr-core:t5"})
	reports := ObserveAgentStatus(t.Context(), inputs, BatchOptions{})
	for index, tc := range cases {
		rep := reports[index]
		testassert.False(t, rep.Status != tc.want || rep.RuntimeState != tc.runtime || !strings.Contains(rep.Detail, tc.detail), "%s %s %s: %+v; want %s/%s with %q", tc.pane, tc.state, tc.status, rep, tc.want, tc.runtime, tc.detail)
	}
	testassert.Eq(t, reports[len(cases)].Status, Stopped, "batch lost session mismatch: %+v", reports[len(cases)])
	calls := []byte(testkit.ReadFile(t, filepath.Join(dir, "calls")))
	testassert.False(t, strings.Count(string(calls), "connect --json") != 1 || strings.Count(string(calls), "get --json") != 3, "expected one list and confirmation only for the three missing panes: %s", calls)
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "list.json"), []byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"unavailable"}}`), 0o600))
	for _, rep := range ObserveAgentStatus(t.Context(), inputs, BatchOptions{}) {
		testassert.False(t, rep.Status != Unknown || rep.ObservationValid, "failed batch reported presence: %+v", rep)
	}
}

// The remarks held until the first event of a subscription are written through the bounded
// writer. With stdout and stderr on one full pipe, and the subscription's writer holding the
// shared description non-blocking, a plain stderr write would fail with EAGAIN and lose them.
func TestHeldStreamRemarksSurviveAFullMergedPipe(t *testing.T) {
	for _, bound := range []bool{true, false} {
		reader, writer := fullSubscriptionPipe(t)
		// Stderr is opened while the description is still blocking, like the descriptor 2 of a
		// process; the subscription's writer then makes the shared description non-blocking.
		duplicate, err := unix.Dup(int(writer.Fd()))
		testassert.NoErr(t, err)
		merged := os.NewFile(uintptr(duplicate), "merged-stderr")
		_, release, err := subscriptionFileWriter(writer)
		testassert.NoErr(t, err)
		c := command.Streaming(&cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error {
			if bound {
				defer bindStreamNotices(context.Background())()
			}
			os.Stderr = merged
			command.Notify("held", "the version differs")
			command.StreamStarted()
			return nil
		}})
		collected := make(chan string, 1)
		go func() {
			time.Sleep(150 * time.Millisecond)
			var buf bytes.Buffer
			deadline := time.Now().Add(1500 * time.Millisecond)
			chunk := make([]byte, 4096)
			_ = reader.SetReadDeadline(deadline)
			for {
				n, err := reader.Read(chunk)
				buf.Write(chunk[:n])
				if err != nil || strings.Contains(buf.String(), "the version differs") {
					break
				}
			}
			collected <- buf.String()
		}()
		commandtest.Capture(func() int { return commandtest.Run(c, "--json") })
		got := <-collected
		_ = release()
		_ = merged.Close()
		testassert.Eq(t, strings.Contains(got, `"message":"the version differs"`), bound, "bounded writer")
		_, _ = io.Copy(io.Discard, io.LimitReader(reader, 0))
	}
}

// A held remark written after the first event stops with the subscription: with the reader
// paused and the pipe full, canceling the subscription ends the write at once instead of
// after the write limit.
func TestHeldStreamRemarkWriteEndsWithTheSubscriptionContext(t *testing.T) {
	_, writer := fullSubscriptionPipe(t)
	duplicate, err := unix.Dup(int(writer.Fd()))
	testassert.NoErr(t, err)
	merged := os.NewFile(uintptr(duplicate), "merged-stderr")
	defer merged.Close()
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan time.Time, 1)
	finished := make(chan time.Duration, 1)
	c := command.Streaming(&cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error {
		defer bindStreamNotices(ctx)()
		os.Stderr = merged
		command.Notify("held", "the version differs")
		started <- time.Now()
		command.StreamStarted()
		finished <- time.Since(<-started)
		return nil
	}})
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()
	commandtest.Capture(func() int { return commandtest.Run(c, "--json") })
	took := <-finished
	testassert.False(t, took > subscriptionWriteTimeout/2, "the remark write outlived the canceled subscription: %s", took)
}
