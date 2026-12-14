package liveness

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

const missingSessionIdentityKey = "liveness.session_identity_was_not_reported_direct_delivery_is_unavailable"

// The text points at the session marker and at the worker version, and no
// longer sends the user to reopen the container or promises that notify resumes.
func TestMissingSessionIdentityTextPointsAtTheMarkerAndTheWorker(t *testing.T) {
	for _, tc := range []struct {
		lang   string
		absent []string
	}{
		{"en", []string{"reopen", "resume"}},
		{"cn", []string{"重开容器", "恢复通道", "notify"}},
		{"ja", []string{"開き直", "resume", "notify"}},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			text := i18n.Text(tc.lang, missingSessionIdentityKey)
			for _, want := range []string{"kander.session", "kander doctor", "worker", "herdr-core"} {
				testassert.CheckContains(t, text, want, "the text lacks")
			}
			for _, bad := range tc.absent {
				testassert.CheckNotContains(t, text, bad, "the text must not contain")
			}
		})
	}
}

// An agent pane that reports no session identity is classified alive with the
// new text, whatever worker runs.
func TestClassifyAgentFactsReportsTheMissingSessionIdentityWithTheMarkerText(t *testing.T) {
	resetLang(t)
	pane := terminal.PaneFacts{Agent: "claude", AgentStatus: "idle"}
	report := classifyAgentFacts(context.Background(), board.Entry{TaskID: "no-identity"}, TaskSession{Agent: "claude", Reference: "wanted"},
		&resolvedLookupBackend{}, terminal.Address{Container: "t1", Pane: "p1"}, "herdr", pane, staleSearch{})
	testassert.False(t, report.Status != Alive || report.Detail != i18n.Text("cn", missingSessionIdentityKey), "report=%+v", report)
	testassert.False(t, !strings.Contains(report.Detail, "kander.session") || !strings.Contains(report.Detail, "kander doctor"), "the detail names the marker and the doctor command: %s", report.Detail)
}

// writePiSessionFile writes a pi-style session JSONL: a session header first
// line, then an arbitrary record.
func writePiSessionFile(t *testing.T, id string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	content := `{"type":"session","version":3,"id":"` + id + `","timestamp":"2026-09-19T00:00:00Z","cwd":"/tmp"}` + "\n{\"type\":\"message\"}\n"
	testassert.NoErr(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func classifyText(session, window string) string {
	return "- SESSION: " + session + "\n- WINDOW: " + window + "\n"
}

func listJSON(rows ...string) string {
	return `{"result":{"panes":[` + strings.Join(rows, ",") + `]}}`
}

func herdrRow(tab, pane, agent, session string) string {
	return `{"pane_id":"` + pane + `","tab_id":"` + tab + `","agent":"` + agent + `","agent_status":"idle","agent_session":` + session + `}`
}

// The reported path-kind identity resolves through the agent session file:
// the forward check proves the same session instead of calling it stale.
func TestHerdrPathIdentityForwardAlive(t *testing.T) {
	resetLang(t)
	installPOSIXFakes(t, true)
	file := writePiSessionFile(t, "wanted")
	t.Setenv("KANBAN_HERDR_SESSION_KIND", "path")
	t.Setenv("KANBAN_HERDR_AGENT", "pi")
	t.Setenv("KANBAN_HERDR_SESSION", file)
	report := ClassifyTask(board.Entry{TaskID: "fwd-path"}, classifyText("pi wanted", "herdr:w1:t1:w1:p1"))
	testassert.Eq(t, report.Status, Alive, "report")
}

// A path-kind pane resolving to a different session is a proven mismatch:
// the reverse lookup finds the real pane in another workspace.
func TestHerdrPathIdentityForwardMismatchDrifts(t *testing.T) {
	resetLang(t)
	installPOSIXFakes(t, true)
	other := writePiSessionFile(t, "other")
	file := writePiSessionFile(t, "wanted")
	t.Setenv("KANBAN_HERDR_SESSION_KIND", "path")
	t.Setenv("KANBAN_HERDR_AGENT", "pi")
	t.Setenv("KANBAN_HERDR_SESSION", other)
	// The re-probe of the drifted pane resolves the same path-kind identity.
	t.Setenv("KANBAN_HERDR_PANE2", "w9:p9")
	t.Setenv("KANBAN_HERDR_AGENT2", "pi")
	t.Setenv("KANBAN_HERDR_TAB_ID2", "w9:t9")
	t.Setenv("KANBAN_HERDR_SESSION_KIND2", "path")
	t.Setenv("KANBAN_HERDR_SESSION2", file)
	t.Setenv("KANBAN_HERDR_LIST_JSON", listJSON(
		herdrRow("w1:t1", "w1:p1", "pi", `{"kind":"path","value":"`+other+`"}`),
		herdrRow("w9:t9", "w9:p9", "pi", `{"kind":"path","value":"`+file+`"}`),
	))
	report := ClassifyTask(board.Entry{TaskID: "fwd-mismatch"}, classifyText("pi wanted", "herdr:w1:t1:w1:p1"))
	testassert.False(t, report.Status != Drifted || report.NewWindow != "herdr:w9:t9:w9:p9", "report=%+v", report)
}

// An unresolvable reported identity is undecidable, never stale evidence.
func TestHerdrPathIdentityForwardUnresolvableIsUnknown(t *testing.T) {
	resetLang(t)
	installPOSIXFakes(t, true)
	missing := filepath.Join(t.TempDir(), "gone.jsonl")
	t.Setenv("KANBAN_HERDR_SESSION_KIND", "path")
	t.Setenv("KANBAN_HERDR_AGENT", "pi")
	t.Setenv("KANBAN_HERDR_SESSION", missing)
	report := ClassifyTask(board.Entry{TaskID: "fwd-uncertain"}, classifyText("pi wanted", "herdr:w1:t1:w1:p1"))
	testassert.False(t, report.Status != Unknown || report.Detail == "", "report=%+v", report)
}

// Reverse lookup across the whole pane list resolves the path-kind identity
// of the only matching pane.
func TestHerdrPathIdentityReverseLookupDrifts(t *testing.T) {
	resetLang(t)
	installPOSIXFakes(t, true)
	file := writePiSessionFile(t, "wanted")
	t.Setenv("KANBAN_HERDR_STALE_PANE", "w1:p1")
	t.Setenv("KANBAN_HERDR_SESSION_KIND", "path")
	t.Setenv("KANBAN_HERDR_AGENT", "pi")
	t.Setenv("KANBAN_HERDR_SESSION", file)
	t.Setenv("KANBAN_HERDR_LIST_JSON", listJSON(
		herdrRow("w9:t9", "w9:p9", "pi", `{"kind":"path","value":"`+file+`"}`),
		herdrRow("w8:t8", "w8:p8", "claude", `{"kind":"id","value":"wanted"}`),
	))
	report := ClassifyTask(board.Entry{TaskID: "rev-path"}, classifyText("pi wanted", "herdr:w1:t1:w1:p1"))
	testassert.False(t, report.Status != Drifted || report.NewWindow != "herdr:w9:t9:w9:p9", "report=%+v", report)
}

// An unresolvable same-agent candidate makes the lookup incomplete: it is
// unknown, never a proven absence and never a unique match.
func TestHerdrPathIdentityLookupIncomplete(t *testing.T) {
	resetLang(t)
	installPOSIXFakes(t, true)
	file := writePiSessionFile(t, "wanted")
	missing := filepath.Join(t.TempDir(), "gone.jsonl")
	for name, list := range map[string]string{
		"only unresolvable": listJSON(
			herdrRow("w9:t9", "w9:p9", "pi", `{"kind":"path","value":"`+missing+`"}`),
		),
		"match plus unresolvable": listJSON(
			herdrRow("w9:t9", "w9:p9", "pi", `{"kind":"path","value":"`+file+`"}`),
			herdrRow("w8:t8", "w8:p8", "pi", `{"kind":"path","value":"`+missing+`"}`),
		),
		"empty session candidate": listJSON(
			herdrRow("w9:t9", "w9:p9", "pi", `null`),
		),
		"unknown kind candidate": listJSON(
			herdrRow("w9:t9", "w9:p9", "pi", `{"kind":"url","value":"https://x"}`),
		),
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("KANBAN_HERDR_STALE_PANE", "w1:p1")
			t.Setenv("KANBAN_HERDR_LIST_JSON", list)
			report := ClassifyTask(board.Entry{TaskID: "rev-incomplete"}, classifyText("pi wanted", "herdr:w1:t1:w1:p1"))
			testassert.Eq(t, report.Status, Unknown, "report")
		})
	}
}

// A complete lookup that decided every same-agent candidate keeps stopped.
func TestHerdrPathIdentityLookupDecidedZeroStaysStopped(t *testing.T) {
	resetLang(t)
	installPOSIXFakes(t, true)
	other := writePiSessionFile(t, "other")
	t.Setenv("KANBAN_HERDR_STALE_PANE", "w1:p1")
	t.Setenv("KANBAN_HERDR_LIST_JSON", listJSON(
		herdrRow("w9:t9", "w9:p9", "pi", `{"kind":"path","value":"`+other+`"}`),
		herdrRow("w8:t8", "w8:p8", "claude", `{"kind":"id","value":"wanted"}`),
	))
	report := ClassifyTask(board.Entry{TaskID: "rev-zero"}, classifyText("pi wanted", "herdr:w1:t1:w1:p1"))
	testassert.Eq(t, report.Status, Stopped, "report")
}

// Revalidation re-resolves the drifted pane's identity: an identity that
// changed between lookup and revalidation is unknown, never drift evidence.
func TestHerdrPathIdentityRevalidationChanged(t *testing.T) {
	resetLang(t)
	installPOSIXFakes(t, true)
	file := writePiSessionFile(t, "wanted")
	t.Setenv("KANBAN_HERDR_STALE_PANE", "w1:p1")
	t.Setenv("KANBAN_HERDR_AGENT", "pi")
	t.Setenv("KANBAN_HERDR_LIST_JSON", listJSON(
		herdrRow("w9:t9", "w9:p9", "pi", `{"kind":"path","value":"`+file+`"}`),
	))
	for name, tc := range map[string]struct {
		kind, value, want string
	}{
		"re-probe different id":  {"id", "other", Stopped},
		"re-probe unresolvable":  {"path", filepath.Join(t.TempDir(), "gone.jsonl"), Unknown},
		"re-probe same resolved": {"path", file, Drifted},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("KANBAN_HERDR_SESSION_KIND", tc.kind)
			t.Setenv("KANBAN_HERDR_SESSION", tc.value)
			report := ClassifyTask(board.Entry{TaskID: "rev-revalidate"}, classifyText("pi wanted", "herdr:w1:t1:w1:p1"))
			testassert.Eq(t, report.Status, tc.want, "report")
		})
	}
}

// resolvedLookupBackend answers a reverse lookup and records the reference it got.
type resolvedLookupBackend struct {
	terminal.Backend
	address   terminal.Address
	err       error
	reference string
}

func (b *resolvedLookupBackend) Capabilities() terminal.Capabilities {
	return terminal.Capabilities{}
}
func (b *resolvedLookupBackend) ReverseLookup(_ context.Context, _ terminal.Conn, identity terminal.Identity) (terminal.Address, error) {
	b.reference = identity.Reference
	return b.address, b.err
}
func (b *resolvedLookupBackend) Name() string { return "tmux" }
func (b *resolvedLookupBackend) FormatAddress(a terminal.Address) string {
	return "tmux:" + a.Session + ":" + a.Container + ":" + a.Pane
}

func staleCodex(ctx context.Context, backend terminal.Backend, resolve ReferenceResolver) Report {
	return staleReport(ctx, board.Entry{TaskID: "codex-card"}, TaskSession{Agent: "codex"}, "tmux", "s:@1", "stale", "tmux", backend, staleSearch{reverse: true, resolve: resolve})
}

func TestResolvedReferenceFeedsTheReverseLookup(t *testing.T) {
	resetLang(t)
	installPOSIXFakes(t, false)
	backend := &resolvedLookupBackend{address: terminal.Address{Session: "$9", Container: "@9", Pane: "%9"}}
	report := staleCodex(context.Background(), backend, func(context.Context) (string, error) { return "rollout-id", nil })
	testassert.False(t, report.Status != Drifted || backend.reference != "rollout-id" || report.Reference != "rollout-id", "report=%+v reference=%q", report, backend.reference)
	backend.err = &terminal.MatchError{Matches: 0, Cause: errors.New("none")}
	report = staleCodex(context.Background(), backend, func(context.Context) (string, error) { return "rollout-id", nil })
	testassert.False(t, report.Status != Stopped, "report=%+v", report)
}

func TestFailedResolutionIsAProbeFailure(t *testing.T) {
	resetLang(t)
	installPOSIXFakes(t, false)
	report := staleCodex(context.Background(), &resolvedLookupBackend{}, func(context.Context) (string, error) { return "", errors.New("no rollout") })
	testassert.False(t, report.Status != Unknown || report.Evidence != nil || !strings.Contains(report.Detail, "no rollout"), "report=%+v", report)
}

// Without a resolver the classification of check and adoption stays as it was.
func TestStaleCodexWithoutAResolverStaysStopped(t *testing.T) {
	resetLang(t)
	installPOSIXFakes(t, false)
	report := staleCodex(context.Background(), &resolvedLookupBackend{}, nil)
	testassert.False(t, report.Status != Stopped, "report=%+v", report)
}

// The resolver gets the deadline of the classification, not one of its own.
func TestResolutionInheritsTheClassificationDeadline(t *testing.T) {
	resetLang(t)
	installPOSIXFakes(t, false)
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	want, _ := ctx.Deadline()
	var got time.Time
	staleCodex(ctx, &resolvedLookupBackend{}, func(ctx context.Context) (string, error) {
		got, _ = ctx.Deadline()
		return "", ctx.Err()
	})
	testassert.True(t, got.Equal(want), "deadline=%s want %s", got, want)
}

func TestSeveralMatchesAreEvidenceWithTheirCount(t *testing.T) {
	resetLang(t)
	installPOSIXFakes(t, false)
	backend := &resolvedLookupBackend{err: &terminal.MatchError{Matches: 3, Cause: errors.New("several")}}
	report := staleCodex(context.Background(), backend, func(context.Context) (string, error) { return "id", nil })
	testassert.False(t, report.Status != Unknown || report.Evidence == nil || report.Evidence.Matches != 3, "report=%+v", report)
}

// An uncertain identity at the end of the deadline says nothing about the pane, so
// it stays a probe failure. A finished probe that reads the same pane is evidence.
func TestUncertainIdentityIsEvidenceOnlyBeforeTheDeadline(t *testing.T) {
	resetLang(t)
	installPOSIXFakes(t, false)
	pane := terminal.PaneFacts{Agent: "pi", AgentStatus: "idle", AgentSessionKind: "path", AgentSession: "/no/such/session"}
	classify := func(ctx context.Context) Report {
		return classifyAgentFacts(ctx, board.Entry{TaskID: "uncertain"}, TaskSession{Agent: "pi", Reference: "wanted"}, &resolvedLookupBackend{}, terminal.Address{Container: "t1", Pane: "p1"}, "herdr", pane, staleSearch{reverse: true})
	}
	report := classify(context.Background())
	testassert.False(t, report.Status != Unknown || report.Evidence == nil, "report=%+v", report)
	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if report := classify(expired); report.Status != Unknown || report.Evidence != nil {
		t.Fatalf("report=%+v", report)
	}
}

// Evidence only serves recover. kander check and subscribe show an unknown as before.
func TestEvidenceStaysOutOfTheCheckOutput(t *testing.T) {
	resetLang(t)
	plain := Report{TaskID: "task", Status: Unknown, Detail: "reason"}
	marked := plain
	marked.Evidence, marked.Reference = &ExecutorEvidence{Window: "tmux:$1:@1:%1", Matches: 2}, "id"
	testassert.Eq(t, formatReport(plain), formatReport(marked), "%q != %q", formatReport(plain), formatReport(marked))
	before := testkit.MarshalJSON(t, plain)
	after := testkit.MarshalJSON(t, marked)
	testassert.Eq(t, string(before), string(after))
}

const (
	identityHelperEnv = "KANDER_LIVENESS_IDENTITY_HELPER"
	identityOwner     = "codex"
)

// TestProcessIdentityHelper is the fake agent of the regression tests. As "parent"
// it stands for a foreground Kander: it starts a child, prints the child's ID and
// exits when its stdin closes.
func TestProcessIdentityHelper(t *testing.T) {
	switch os.Getenv(identityHelperEnv) {
	case "sleep":
		time.Sleep(time.Minute)
	case "parent":
		child := helperCommand("sleep")
		if err := child.Start(); err != nil {
			fmt.Println("0")
			return
		}
		fmt.Println(child.Process.Pid)
		_, _ = io.Copy(io.Discard, os.Stdin)
	}
}

func helperCommand(mode string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=^TestProcessIdentityHelper$")
	cmd.Env = append(os.Environ(), identityHelperEnv+"="+mode)
	return cmd
}

func startFakeAgent(t *testing.T) *exec.Cmd {
	t.Helper()
	cmd := helperCommand("sleep")
	testassert.NoErr(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	return cmd
}

func observed(t *testing.T, pid int) process.ProcessFacts {
	t.Helper()
	facts, err := process.ObserveProcess(context.Background(), pid)
	testassert.NoErr(t, err)
	return facts
}

// startedForeground puts a card through the same start entrance as kander start.
func startedForeground(t *testing.T, root, slug, window string) (board.Entry, string) {
	t.Helper()
	id := todayID(slug)
	testassert.NoErr(t, testassert.ErrOf(board.NewTask(root, "chore", slug, slug, "en", false)))
	makeReady(t, filepath.Join(root, "backlog", id, "spec.md"))
	todo, err := board.MoveEntry(currentEntry(t, root, id), root, "todo")
	testassert.NoErr(t, err)
	moved, err := board.BeginTaskStart(todo, root, board.TaskStartInput{Owner: identityOwner, Session: identityOwner + " session-1", Window: window})
	testassert.NoErr(t, err)
	s, err := board.ReadSnapshot(root, id)
	testassert.NoErr(t, err)
	return moved, s.Text
}

func recordIdentity(t *testing.T, root string, entry board.Entry, identity board.ExecutionProcess) {
	t.Helper()
	testassert.NoErr(t, testassert.ErrOf(board.RecordExecutionProcess(root, entry, identity)))
}

// foregroundIdentity is what a launcher records for agent, started by this test.
func foregroundIdentity(t *testing.T, pid int) board.ExecutionProcess {
	t.Helper()
	boot, err := process.BootIdentity()
	testassert.NoErr(t, err)
	agent, self := observed(t, pid), observed(t, os.Getpid())
	return board.ExecutionProcess{Launcher: "foreground", KanderPID: self.PID, KanderStart: self.Start, AgentPID: agent.PID, AgentStart: agent.Start, BootID: boot, Executable: agent.Executable}
}

func requireIdentityPlatform(t *testing.T) {
	t.Helper()
	if !process.ProcessIdentitySupported {
		t.Skip("no process identity on this platform")
	}
}

func classified(t *testing.T, root string, entry board.Entry) Report {
	t.Helper()
	s, err := board.ReadSnapshot(root, entry.TaskID)
	testassert.NoErr(t, err)
	return ClassifyTaskContext(context.Background(), s.Entry, s.Text)
}

func TestForegroundProcessLifecycle(t *testing.T) {
	requireIdentityPlatform(t)
	root := tempBoard(t)
	agent := startFakeAgent(t)
	entry, _ := startedForeground(t, root, "identity-alive", "foreground")
	recordIdentity(t, root, entry, foregroundIdentity(t, agent.Process.Pid))
	got := classified(t, root, entry)
	testassert.False(t, got.Status != Alive || !got.ObservationValid || got.Channel != "foreground", "report=%+v", got)
	_ = agent.Process.Kill()
	_ = agent.Wait()
	got = classified(t, root, entry)
	testassert.False(t, got.Status != Stopped || !got.ObservationValid, "report=%+v", got)
}

// A live process that holds the recorded ID is not the executor.
func TestAnotherProcessInTheRecordedIdentityIsNotAlive(t *testing.T) {
	requireIdentityPlatform(t)
	for _, c := range []struct {
		name   string
		damage func(*board.ExecutionProcess)
		want   string
	}{
		{"start time", func(p *board.ExecutionProcess) { p.AgentStart = "1" }, Stopped},
		{"executable", func(p *board.ExecutionProcess) { p.Executable = "other" }, IdentityMismatch},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := tempBoard(t)
			agent := startFakeAgent(t)
			entry, _ := startedForeground(t, root, "identity-occupied", "foreground")
			identity := foregroundIdentity(t, agent.Process.Pid)
			c.damage(&identity)
			recordIdentity(t, root, entry, identity)
			got := classified(t, root, entry)
			testassert.False(t, got.Status != c.want, "report=%+v", got)
		})
	}
}

func TestForegroundStarterExitLeavesTheAgentOrphaned(t *testing.T) {
	requireIdentityPlatform(t)
	root := tempBoard(t)
	starter := helperCommand("parent")
	stdin, err := starter.StdinPipe()
	testassert.NoErr(t, err)
	stdout, err := starter.StdoutPipe()
	testassert.NoErr(t, err)
	testassert.NoErr(t, starter.Start())
	t.Cleanup(func() { _ = starter.Process.Kill(); _ = starter.Wait() })
	line, err := bufio.NewReader(stdout).ReadString('\n')
	testassert.NoErr(t, err)
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	testassert.False(t, err != nil || pid == 0, "child %q err=%v", line, err)
	t.Cleanup(func() {
		if child, err := os.FindProcess(pid); err == nil {
			_ = child.Kill()
		}
	})
	entry, _ := startedForeground(t, root, "identity-orphan", "foreground")
	identity := foregroundIdentity(t, pid)
	boss := observed(t, starter.Process.Pid)
	identity.KanderPID, identity.KanderStart = boss.PID, boss.Start
	recordIdentity(t, root, entry, identity)
	got := classified(t, root, entry)
	testassert.False(t, got.Status != Alive, "report=%+v", got)
	_ = stdin.Close()
	testassert.NoErr(t, starter.Wait())
	if got := classified(t, root, entry); got.Status != AliveOrphaned || !got.ObservationValid {
		t.Fatalf("report=%+v", got)
	}
}

// fakeProcessProbe answers for a fixed process table. A missing ID is gone.
func fakeProcessProbe(t *testing.T, table map[int]process.ProcessFacts, failures map[int]error, boot string, bootErr error, supported bool) {
	t.Helper()
	saved := processProbe
	t.Cleanup(func() { processProbe = saved })
	processProbe.supported = func() bool { return supported }
	processProbe.boot = func() (string, error) { return boot, bootErr }
	processProbe.observe = func(_ context.Context, pid int) (process.ProcessFacts, error) {
		if err := failures[pid]; err != nil {
			return process.ProcessFacts{}, err
		}
		facts, ok := table[pid]
		if !ok {
			return process.ProcessFacts{}, process.ErrProcessGone
		}
		return facts, nil
	}
}

// Every step of the check, in order: the first failed step decides.
func TestProcessIdentitySteps(t *testing.T) {
	const kander, agent = 100, 200
	foreground := board.ExecutionProcess{Launcher: "foreground", KanderPID: kander, KanderStart: "k1", AgentPID: agent, AgentStart: "a1", BootID: "boot-1", Executable: "node"}
	console := board.ExecutionProcess{Launcher: "console", AgentPID: agent, AgentStart: "a1", BootID: "boot-1", Executable: "node"}
	healthy := func() map[int]process.ProcessFacts {
		return map[int]process.ProcessFacts{
			kander: {PID: kander, ParentPID: 1, Start: "k1", Executable: "kander"},
			agent:  {PID: agent, ParentPID: kander, Start: "a1", Executable: "node"},
		}
	}
	denied := fmt.Errorf("%w: test", process.ErrProcessDenied)
	timedOut := errors.New("probe timed out")
	cases := []struct {
		name      string
		identity  board.ExecutionProcess
		edit      func(table map[int]process.ProcessFacts)
		failures  map[int]error
		boot      string
		bootErr   error
		unsupport bool
		owner     string
		cycle     string
		status    string
		detail    string
		valid     bool
	}{
		{name: "unsupported platform", identity: foreground, unsupport: true, status: Unprobeable, detail: "不支持"},
		{name: "reboot", identity: foreground, boot: "boot-2", status: Stopped, detail: "系统已重启", valid: true},
		{name: "boot read failure", identity: foreground, bootErr: timedOut, status: Unknown, detail: "timed out"},
		{name: "boot read denied", identity: foreground, bootErr: denied, status: Unprobeable, detail: "拒绝"},
		{name: "agent gone", identity: foreground, edit: func(m map[int]process.ProcessFacts) { delete(m, agent) }, status: Stopped, detail: "已退出", valid: true},
		{name: "agent denied", identity: foreground, failures: map[int]error{agent: denied}, status: Unprobeable, detail: "拒绝"},
		{name: "agent timeout", identity: foreground, failures: map[int]error{agent: timedOut}, status: Unknown, detail: "timed out"},
		{name: "pid reused", identity: foreground, edit: func(m map[int]process.ProcessFacts) {
			m[agent] = process.ProcessFacts{PID: agent, ParentPID: kander, Start: "a2", Executable: "node"}
		}, status: Stopped, detail: "已复用", valid: true},
		{name: "executable changed", identity: foreground, edit: func(m map[int]process.ProcessFacts) {
			m[agent] = process.ProcessFacts{PID: agent, ParentPID: kander, Start: "a1", Executable: "python"}
		}, status: IdentityMismatch, detail: "python", valid: true},
		{name: "owner changed", identity: foreground, owner: "claude", status: IdentityMismatch, detail: "其他执行", valid: true},
		{name: "cycle changed", identity: foreground, cycle: "2020-01-01 00:00", status: IdentityMismatch, detail: "其他执行", valid: true},
		{name: "starter gone", identity: foreground, edit: func(m map[int]process.ProcessFacts) { delete(m, kander) }, status: AliveOrphaned, detail: "100", valid: true},
		{name: "starter pid reused", identity: foreground, edit: func(m map[int]process.ProcessFacts) {
			m[kander] = process.ProcessFacts{PID: kander, Start: "k2", Executable: "other"}
		}, status: AliveOrphaned, valid: true},
		{name: "starter is no parent", identity: foreground, edit: func(m map[int]process.ProcessFacts) {
			m[agent] = process.ProcessFacts{PID: agent, ParentPID: 1, Start: "a1", Executable: "node"}
		}, status: AliveOrphaned, valid: true},
		{name: "starter denied", identity: foreground, failures: map[int]error{kander: denied}, status: Unprobeable, detail: "拒绝"},
		{name: "starter timeout", identity: foreground, failures: map[int]error{kander: timedOut}, status: Unknown, detail: "timed out"},
		{name: "foreground match", identity: foreground, status: Alive, detail: "200", valid: true},
		{name: "console match", identity: console, edit: func(m map[int]process.ProcessFacts) { delete(m, kander) }, status: Alive, valid: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := tempBoard(t)
			window := c.identity.Launcher
			entry, text := startedForeground(t, root, "identity-steps", window)
			recordIdentity(t, root, entry, c.identity)
			table := healthy()
			if c.edit != nil {
				c.edit(table)
			}
			boot := c.boot
			if boot == "" {
				boot = "boot-1"
			}
			fakeProcessProbe(t, table, c.failures, boot, c.bootErr, !c.unsupport)
			if c.owner != "" {
				text = strings.Replace(text, "- OWNER: "+identityOwner, "- OWNER: "+c.owner, 1)
			}
			if c.cycle != "" {
				text = strings.Replace(text, "- STARTED_AT: "+board.MetadataFrom(text, board.FieldStartedAt), "- STARTED_AT: "+c.cycle, 1)
			}
			got := ClassifyTaskContext(context.Background(), entry, text)
			testassert.False(t, got.Status != c.status || !strings.Contains(got.Detail, c.detail) || got.ObservationValid != c.valid, "report=%+v", got)
		})
	}
}

func TestMissingProcessIdentityIsUnknown(t *testing.T) {
	root := tempBoard(t)
	t.Run("old card", func(t *testing.T) {
		id, path := makeWorking(t, "identity-legacy", "legacy")
		setLocation(t, path, "codex session-1", "foreground")
		testassert.
			// A binary from before the ledger left no record of this card.
			NoErr(t, os.RemoveAll(filepath.Join(root, ".kander", "groups", "00000000-start-group", id)))
		s, err := board.ReadSnapshot(root, id)
		testassert.NoErr(t, err)
		got := ClassifyTaskContext(context.Background(), s.Entry, s.Text)
		testassert.False(t, got.Status != Unknown || !strings.Contains(got.Detail, "旧卡没有进程身份"), "report=%+v", got)
	})
	t.Run("launcher got no identity", func(t *testing.T) {
		entry, _ := startedForeground(t, root, "identity-unrecorded", "console")
		got := classified(t, root, entry)
		testassert.False(t, got.Status != Unknown || !strings.Contains(got.Detail, "启动者没有记录"), "report=%+v", got)
	})
}

// A probe cut short never reads as alive.
func TestAProbeThatEndsEarlyIsNeverAlive(t *testing.T) {
	requireIdentityPlatform(t)
	root := tempBoard(t)
	agent := startFakeAgent(t)
	entry, text := startedForeground(t, root, "identity-canceled", "foreground")
	recordIdentity(t, root, entry, foregroundIdentity(t, agent.Process.Pid))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got := ClassifyTaskContext(ctx, entry, text)
	testassert.False(t, got.Status != Unknown || got.ObservationValid, "report=%+v", got)
}
