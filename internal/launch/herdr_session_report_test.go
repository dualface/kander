package launch

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/spf13/cobra"
)

func TestHerdrCodexDiscoversAndPersistsWithoutNativeHook(t *testing.T) {
	testkit.SkipOnWindows(t, "POSIX launcher fixture")
	for _, reportAvailable := range []bool{true, false} {
		t.Run(fmtBool(reportAvailable), func(t *testing.T) {
			realTimeVirtualSleepClock(t)
			root, home, bin := setupBoard(t)
			log := installHerdr(t, root, bin)
			t.Setenv("CODEX_THREAD_ID", "orchestrator-session")
			task, _ := makeTodo(t, root, "codex-no-native-hook")
			repairRollout(t, task, "old", "old-session", "")
			repairRollout(t, task, "orchestrator", "orchestrator-session", "orchestrate "+task)
			var reports chan map[string]any
			if reportAvailable {
				socket, ch := herdrReportListener(t)
				reports = ch
				t.Setenv("HERDR_SOCKET_PATH", socket)
			} else {
				t.Setenv("HERDR_SOCKET_PATH", "")
			}
			t.Setenv("KANBAN_HERDR_AGENT", "codex")
			id := "fake-codex-" + task
			t.Setenv("KANBAN_HERDR_SESSION", id)
			result, err := localStart(root, "codex", "herdr", task)
			testassert.NoErr(t, err)
			snapshot, err := board.ReadSnapshot(root, task)
			testassert.False(t, err != nil || board.MetadataFrom(snapshot.Text, board.FieldSession) != "codex "+id, "session=%s err=%v", snapshot.Text, err)
			testassert.Eq(t, snapshot.Entry.State, "working", "launch was rolled back")
			testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(log+".close"))), "live container closed")
			testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(filepath.Join(home, ".codex", "hooks.json")))), "native hook was installed")
			if reportAvailable {
				testassert.Eq(t, len(result.Warnings), 0, "warnings")
				select {
				case report := <-reports:
					params := report["params"].(map[string]any)
					testassert.False(t, params["agent_session_id"] != id || params["pane_id"] != "w1:p9", "report=%v", report)
				default:
					t.Fatal("no proactive report")
				}
			} else if len(result.Warnings) != 1 {
				t.Fatalf("warnings=%q", result.Warnings)
			}
		})
	}
}

// Session-report deadlines use the injected clock but are consumed as real time
// by the terminal layer, so this clock must not fall behind real time.
func realTimeVirtualSleepClock(t *testing.T) {
	t.Helper()
	var extra time.Duration
	nowFn = func() time.Time { return time.Now().Add(extra) }
	sleepFn = func(d time.Duration) {
		if d > 0 {
			extra += d
		}
	}
	t.Cleanup(func() {
		nowFn = time.Now
		sleepFn = time.Sleep
	})
}

func fmtBool(value bool) string {
	if value {
		return "reported"
	}
	return "no-channel"
}

func TestCodexDiscoveryRejectsAbsentAndAmbiguousNewSessions(t *testing.T) {
	for _, count := range []int{0, 2} {
		t.Run(fmtBool(count == 0), func(t *testing.T) {
			freezeClock(t)
			root, _, _ := setupBoard(t)
			const task = "task-1"
			launchStart := nowFn()
			repairRollout(t, task, "old", "old-session", "")
			// A new session whose prompt only mentions the task is never a candidate.
			codexRolloutAt(t, task, "orchestrator", "orchestrator-session", "orchestrate "+task, launchStart.Add(time.Second))
			for index := range count {
				name := []string{"first", "second"}[index]
				codexRolloutAt(t, task, name, name+"-session", "", launchStart.Add(time.Second))
			}
			id, err := discoverNewCodexSession(task, launchStart, filepath.Dir(root), sessionDiscoverWait)
			testassert.False(t, err == nil || id != "", "id=%s err=%v", id, err)
		})
	}
}

// herdrReportListener fakes the herdr session-report socket: every accepted
// connection's request line is decoded into the reports channel and answered
// with a success result.
func herdrReportListener(t *testing.T) (socketPath string, reports chan map[string]any) {
	t.Helper()
	// Unix socket names have a small kernel limit, independent of TMPDIR.
	root, err := os.MkdirTemp("", "kh-")
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	socketPath = filepath.Join(root, "herdr-report.sock")
	listener, err := net.Listen("unix", socketPath)
	testassert.NoErr(t, err)
	reports = make(chan map[string]any, 8)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
				line, err := bufio.NewReader(conn).ReadBytes('\n')
				if err != nil {
					return
				}
				var request map[string]any
				if err := json.Unmarshal(line, &request); err != nil {
					return
				}
				reports <- request
				id, _ := request["id"].(string)
				response, _ := json.Marshal(map[string]any{"id": id, "result": map[string]any{"type": "ok"}})
				_, _ = conn.Write(append(response, '\n'))
			}()
		}
	}()
	t.Cleanup(func() { _ = listener.Close() })
	return socketPath, reports
}

// An agent declaring session.file reports its path-kind identity through its
// own integration, so a herdr launch must not send the id-kind
// pane.report_agent_session call or warn about it. An agent without the
// declaration keeps the proactive report, its read-back, and real warnings.
func TestHerdrSessionReportSkipsSessionFileAgents(t *testing.T) {
	testkit.SkipOnWindows(t, "herdr fakes are POSIX")
	root, _, fakeBin := setupBoard(t)
	installHerdr(t, root, fakeBin)
	socketPath, reports := herdrReportListener(t)
	t.Setenv("HERDR_SOCKET_PATH", socketPath)

	piID, piPath := makeTodo(t, root, "herdr-report-pi-skip")
	out, errb, err := capture(t, func() error { return commandStart(root, "pi", "herdr", piID) })
	testassert.NoErr(t, err)
	testassert.Contains(t, out, "已启动: "+piID, "stdout")
	testassert.NotContains(t, errb, "警告", "session.file agent must not warn: stderr")
	select {
	case request := <-reports:
		t.Fatalf("session.file agent must not send an id report: %v", request)
	case <-time.After(300 * time.Millisecond):
	}
	spec, err := os.ReadFile(filepath.Join(root, "working", filepath.Base(filepath.Dir(piPath)), "spec.md"))
	testassert.NoErr(t, err)
	testassert.False(t, !strings.Contains(string(spec), "- SESSION: pi ") || !strings.Contains(string(spec), "- WINDOW: herdr:w1:t9:w1:p9"), "spec=%s", spec)

	// A missing socket must not warn for a session.file agent either: there
	// is no report attempt to fail.
	t.Setenv("HERDR_SOCKET_PATH", filepath.Join(root, "missing-herdr.sock"))
	missID, _ := makeTodo(t, root, "herdr-report-pi-missing-socket")
	_, errb, err = capture(t, func() error { return commandStart(root, "pi", "herdr", missID) })
	testassert.NoErr(t, err)
	testassert.NotContains(t, errb, "警告", "session.file agent must not warn on a missing socket: stderr")

	// An id-type agent without session.file keeps the report and read-back:
	// the request carries this invocation's pane, source, and reference, and
	// a matching read-back produces no warning.
	t.Setenv("HERDR_SOCKET_PATH", socketPath)
	t.Setenv("KANBAN_HERDR_SESSION", "chat-fake-0001")
	cursorID, _ := makeTodo(t, root, "herdr-report-cursor-id")
	_, errb, err = capture(t, func() error { return commandStart(root, "cursor", "herdr", cursorID) })
	testassert.NoErr(t, err)
	testassert.NotContains(t, errb, "警告", "matching read-back must not warn: stderr")
	select {
	case request := <-reports:
		if method, _ := request["method"].(string); method != "pane.report_agent_session" {
			t.Fatalf("method=%v", request["method"])
		}
		params, _ := request["params"].(map[string]any)
		testassert.False(t, params["pane_id"] != "w1:p9" || params["source"] != "herdr:cursor" || params["agent"] != "cursor" || params["agent_session_id"] != "chat-fake-0001", "params=%v", params)
	case <-time.After(5 * time.Second):
		t.Fatal("id-type agent kept no report call")
	}
}

// The plan flag follows the agent definition: only a declared session.file
// suppresses the proactive report.
func TestApplyAgentDeliveryMarksSessionFileDeclaration(t *testing.T) {
	cfg := envConfig("pi", "herdr", nil)
	var plan LaunchPlan
	testassert.NoErr(t, applyAgentDelivery(&plan, cfg, "pi"))
	testassert.True(t, plan.sessionFileDeclared, "pi declares session.file")
	plan = LaunchPlan{}
	testassert.NoErr(t, applyAgentDelivery(&plan, cfg, "cursor"))
	testassert.False(t, plan.sessionFileDeclared, "cursor declares no session.file")
}

func TestCodexDiscoveryBindsLaunchDirectory(t *testing.T) {
	freezeClock(t)
	root, _, _ := setupBoard(t)
	const task = "same-task-in-two-projects"
	cwd := filepath.Dir(root)
	launchStart := nowFn()
	foreign := codexRolloutAt(t, task, "foreign", "foreign-session", "", launchStart.Add(time.Second))
	rewriteRolloutDirectory(t, foreign, t.TempDir())
	id, err := discoverNewCodexSession(task, launchStart, cwd, sessionDiscoverWait)
	testassert.False(t, err == nil || id != "", "foreign-only discovery: id=%s err=%v", id, err)
	codexRolloutAt(t, task, "own", "own-session", "", launchStart.Add(time.Second))
	if id, err := discoverNewCodexSession(task, launchStart, cwd, sessionDiscoverWait); err != nil || id != "own-session" {
		t.Fatalf("local discovery: id=%s err=%v", id, err)
	}
}

func TestHerdrCodexInvalidSnapshotFailsBeforeClaim(t *testing.T) {
	testkit.SkipOnWindows(t, "POSIX launcher fixture")
	root, _, bin := setupBoard(t)
	log := installHerdr(t, root, bin)
	task, _ := makeTodo(t, root, "invalid-session-snapshot")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(codexSessionsRoot()), 0o700))
	testassert.NoErr(t, os.WriteFile(codexSessionsRoot(), []byte("not a directory"), 0o600))
	testassert.Err(t, testassert.ErrOf(localStart(root, "codex", "herdr", task)), "invalid pre-launch snapshot accepted")
	snapshot, err := board.ReadSnapshot(root, task)
	testassert.NoErr(t, err)
	testassert.False(t, snapshot.Entry.State != "todo" || board.MetadataFrom(snapshot.Text, board.FieldOwner) != "", "failed snapshot claimed card")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(log))), "failed snapshot launched a container")
}

// launchSignalRecorder replaces the registration, its undo, and the end of the process, and
// records every starter the commands install.
type launchSignalRecorder struct {
	mu         sync.Mutex
	registered []os.Signal
	events     []string
	exits      []os.Signal
	installed  []*launchInterrupt
}

func stubLaunchSignals(t *testing.T) *launchSignalRecorder {
	t.Helper()
	r := &launchSignalRecorder{}
	notify, stop, exit, install := notifyLaunchSignals, stopLaunchSignals, exitOnLaunchSignal, installLaunchInterrupt
	t.Cleanup(func() {
		notifyLaunchSignals, stopLaunchSignals, exitOnLaunchSignal, installLaunchInterrupt = notify, stop, exit, install
	})
	notifyLaunchSignals = func(_ chan<- os.Signal, signals ...os.Signal) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.registered = append(r.registered, signals...)
	}
	stopLaunchSignals = func(c chan<- os.Signal) {
		r.mu.Lock()
		defer r.mu.Unlock()
		li := r.installed[len(r.installed)-1]
		name := "stop-terminations"
		if c == (chan<- os.Signal)(li.interrupts) {
			name = "stop-interrupts"
		}
		select {
		case <-li.done:
			name += " after-done"
		default:
		}
		r.events = append(r.events, name)
	}
	exitOnLaunchSignal = func(sig os.Signal) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.exits = append(r.exits, sig)
	}
	installLaunchInterrupt = func() *launchInterrupt {
		li := install()
		r.mu.Lock()
		defer r.mu.Unlock()
		r.installed = append(r.installed, li)
		return li
	}
	return r
}

// current is the starter the running command installed.
func (r *launchSignalRecorder) current(t *testing.T) *launchInterrupt {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	testassert.NotEq(t, len(r.installed), 0, "the command installed no signal handling")
	return r.installed[len(r.installed)-1]
}

// send calls the signal handler of the running command, as the forwarding goroutine does.
func (r *launchSignalRecorder) send(t *testing.T, sig os.Signal) {
	t.Helper()
	r.current(t).receive(sig)
}

func (r *launchSignalRecorder) recorded() (registered []os.Signal, events []string, exits []os.Signal) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.registered), slices.Clone(r.events), slices.Clone(r.exits)
}

// wantLaunchSignals is the signal set of a starter on this platform.
func wantLaunchSignals() []os.Signal {
	if runtime.GOOS == "windows" {
		return []os.Signal{os.Interrupt, syscall.SIGTERM}
	}
	return []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}
}

// installRecordedInterrupt installs a starter whose warnings go to the recorder's events.
func installRecordedInterrupt(t *testing.T, r *launchSignalRecorder) *launchInterrupt {
	t.Helper()
	li := installLaunchInterrupt()
	t.Cleanup(li.close)
	li.notify = func(code, text string) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.events = append(r.events, code+": "+text)
	}
	return li
}

// The signal handler and the delivery point take one lock: a signal first makes the delivery
// point fail.
func TestLaunchInterruptSignalBeforeDeliveryPoint(t *testing.T) {
	resetLang(t)
	r := stubLaunchSignals(t)
	li := installRecordedInterrupt(t, r)
	li.receive(os.Interrupt)
	err := li.deliver(false)
	var interrupted *launchInterruptedError
	testassert.False(t, !errors.As(err, &interrupted) || interrupted.Signal != os.Interrupt, "delivery point after the signal: %v", err)
	if err := li.checkpoint(); interruption(err) == nil {
		t.Fatalf("checkpoint after the signal: %v", err)
	}
	select {
	case <-li.done:
	default:
		t.Fatal("done is open after the first signal")
	}
	// Both registrations are undone before done closes and before the warning is printed.
	_, events, _ := r.recorded()
	want := []string{"stop-terminations", "stop-interrupts", "launch_warning: " + config.Text("launchsignal.warning_stopping", "SIGINT") + "\n"}
	testassert.True(t, slices.Equal(events, want), "events = %q, want %q", events, want)
}

// A delivery point first: no later checkpoint fails, and the warning says the launch continues.
func TestLaunchInterruptDeliveryPointBeforeSignal(t *testing.T) {
	resetLang(t)
	r := stubLaunchSignals(t)
	li := installRecordedInterrupt(t, r)
	testassert.NoErr(t, li.deliver(false))
	li.receive(syscall.SIGTERM)
	testassert.NoErr(t, li.checkpoint(), "checkpoint after the delivery point")
	_, events, _ := r.recorded()
	want := []string{"stop-terminations", "stop-interrupts", "launch_warning: " + config.Text("launchsignal.warning_continuing", "SIGTERM") + "\n"}
	testassert.True(t, slices.Equal(events, want), "events = %q, want %q", events, want)
}

// Once a foreground agent exists, SIGINT is the agent's: it is swallowed without a word, and its
// registration stays until the command ends. SIGTERM is handled silently after the delivery point.
func TestLaunchInterruptForegroundAgentKeepsSIGINT(t *testing.T) {
	resetLang(t)
	r := stubLaunchSignals(t)
	li := installRecordedInterrupt(t, r)
	testassert.NoErr(t, li.deliver(true))
	li.receive(os.Interrupt)
	li.receive(syscall.SIGTERM)
	li.receive(os.Interrupt)
	li.finish()
	li.receive(os.Interrupt)
	_, events, exits := r.recorded()
	want := []string{"stop-terminations", "stop-terminations after-done"}
	testassert.False(t, !slices.Equal(events, want) || len(exits) != 0, "events = %q exits = %v, want %q and no exit", events, exits, want)
	li.close()
	_, events, _ = r.recorded()
	testassert.True(t, slices.Contains(events[2:], "stop-interrupts after-done"), "the command end left SIGINT caught: %q", events)
}

// A signal after the first one ends the process with that signal; a swallowed foreground SIGINT
// does not.
func TestLaunchInterruptSecondSignalEndsTheProcess(t *testing.T) {
	resetLang(t)
	r := stubLaunchSignals(t)
	li := installRecordedInterrupt(t, r)
	li.receive(os.Interrupt)
	li.receive(syscall.SIGTERM)
	_, _, exits := r.recorded()
	testassert.True(t, slices.Equal(exits, []os.Signal{syscall.SIGTERM}), "exits = %v", exits)

	r = stubLaunchSignals(t)
	li = installRecordedInterrupt(t, r)
	testassert.NoErr(t, li.deliver(true))
	li.receive(syscall.SIGTERM)
	li.receive(os.Interrupt)
	li.receive(syscall.SIGHUP)
	if _, _, exits := r.recorded(); !slices.Equal(exits, []os.Signal{syscall.SIGHUP}) {
		t.Fatalf("foreground exits = %v", exits)
	}
}

// A signal after the command has its result changes neither the result nor its exit status.
func TestLaunchInterruptAfterResultChangesNothing(t *testing.T) {
	resetLang(t)
	r := stubLaunchSignals(t)
	li := installRecordedInterrupt(t, r)
	li.receive(syscall.SIGTERM)
	err := li.checkpoint()
	proveCancelled(err, "task-1", cancelUnclaimed)
	li.finish()
	before, _ := cancelledFailure(err)
	li.receive(os.Interrupt)
	li.receive(syscall.SIGHUP)
	after, cancelled := cancelledFailure(err)
	testassert.False(t, before != 143 || after != before, "exit status %d -> %d", before, after)
	code, _ := command.Describe(cancelled)
	testassert.False(t, code != "cancelled", "code = %q", code)
	_, _, exits := r.recorded()
	testassert.False(t, len(exits) != 0, "a signal after the result ended the process: %v", exits)

	fresh := installRecordedInterrupt(t, stubLaunchSignals(t))
	fresh.finish()
	fresh.receive(os.Interrupt)
	testassert.NoErr(t, fresh.deliver(false), "a signal after the result stopped the launch")
}

// Only a proven interruption is a cancellation; one joined with a failed rollback is not.
func TestCancelledFailureNeedsAProvenOutcome(t *testing.T) {
	resetLang(t)
	interrupted := func(sig os.Signal) *launchInterruptedError {
		return &launchInterruptedError{Signal: sig, cause: launchError("launchsignal.interrupted", launchSignalName(sig))}
	}
	unproven := interrupted(os.Interrupt)
	testassert.NoErr(t, testassert.ErrOf(cancelledFailure(unproven)), "an unproven interruption is a cancellation")
	joined := interrupted(os.Interrupt)
	err := errors.Join(joined, errors.New("rollback refused"))
	proveCancelled(err, "task-1", cancelRolledBack)
	testassert.NoErr(t, testassert.ErrOf(cancelledFailure(err)), "an interruption joined with another error was proved")
	for sig, want := range map[os.Signal]int{os.Interrupt: 130, syscall.SIGTERM: 143, syscall.SIGHUP: 129} {
		err := interrupted(sig)
		proveCancelled(&LaunchFailure{Err: err}, "task-1", cancelReleased)
		status, cancelled := cancelledFailure(err)
		testassert.False(t, status != want || cancelled == nil || cancelled.Error() != config.Text("launchsignal.cancelled_released", "task-1", launchSignalName(sig)), "%v: %d %v", sig, status, cancelled)
	}
}

// The handle stays out of the receipt key and of the stored intent.
func TestRemoteLaunchInputJSONLeavesOutTheInterrupt(t *testing.T) {
	input := remoteLaunchInput{Agent: "codex", TaskID: "task-1", Message: "m", Takeover: true}
	without := testkit.MarshalJSON(t, input)
	input.Interrupt = &launchInterrupt{}
	with := testkit.MarshalJSON(t, input)
	testassert.True(t, bytes.Equal(with, without), "%s != %s", with, without)
}

// Every wait before the delivery point asks the interrupted hook in every round and returns its
// error.
func TestLaunchWaitsStopAtTheInterruptedHook(t *testing.T) {
	resetLang(t)
	stop := errors.New("interrupted")
	hook := func(calls *int) func() error {
		return func() error {
			*calls++
			if *calls == 2 {
				return stop
			}
			return nil
		}
	}
	for _, kind := range []string{"pane-entry", "recognized", "program", "tui", "rename-ready", "rename-complete"} {
		t.Run(kind, func(t *testing.T) {
			freezeClock(t)
			plan, b := readyDeadlinePlan(t)
			calls := 0
			plan.interrupted = hook(&calls)
			// Nothing in the pane ever becomes ready, so only the hook ends a wait.
			b.screens = []string{"loading"}
			b.facts = terminal.PaneFacts{AgentStatus: "working"}
			plan.PromptDelivery.Ready = &config.PromptReady{Match: "ready", TimeoutMS: 15000}
			var err error
			switch kind {
			case "pane-entry":
				terminal.Register(scriptedPane{})
				shortPaneEntryTimeout(t, time.Minute)
				paneEntryScript.directories, paneEntryScript.facts, paneEntryScript.factsErr = []string{""}, []terminal.PaneFacts{{}}, nil
				paneEntryScript.polls, paneEntryScript.blocked = 0, false
				plan.Launcher = "pane-entry-test"
				_, err = watchPaneEntry(plan, "%1", t.TempDir())
			case "recognized":
				b.programStatus = false
				err = waitAgentRecognized(plan, LaunchOutcome{Pane: "pane"}, nowFn().Add(time.Minute))
			case "program":
				err = waitProgramStatus(plan, LaunchOutcome{Pane: "pane"})
			case "tui":
				_, err = waitAgentTUI(plan, LaunchOutcome{Pane: "pane"})
			case "rename-ready", "rename-complete":
				probe, probeErr := newRenameProbe(plan, LaunchOutcome{Pane: "pane"}, "label")
				testassert.NoErr(t, probeErr)
				if kind == "rename-ready" {
					_, err = probe.waitReady(true, nil)
				} else {
					_, _, _, _, err = probe.waitComplete("/rename label", "", true)
				}
			}
			testassert.False(t, !errors.Is(err, stop) || calls != 2, "err = %v after %d hook calls", err, calls)
		})
	}
}

// runJSON runs run under a command that was given --json and returns its exit status and what
// the command layer wrote to stdout and stderr.
func runJSON(run func() int) (int, string, string) {
	c := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error { return command.Exit(run()) }}
	return commandtest.Capture(func() int { return commandtest.Run(c, "--json") })
}

// The outcome of a reconcile is the result object with --json, with the exit status that the
// text form has; a request that was refused is the error object and prints no checkpoint.
func TestReconcileOutcomeWithJSON(t *testing.T) {
	blocked := board.CoordinatorCheckpoint{Members: map[string]board.CoordinatorMember{"a": {Blocked: &board.CoordinatorBlock{Reason: "x"}}, "b": {}}}
	for _, tc := range []struct {
		name   string
		c      board.CoordinatorCheckpoint
		err    error
		status int
		result string
		notice string
	}{
		{"complete", board.CoordinatorCheckpoint{Members: map[string]board.CoordinatorMember{"a": {}}}, nil, 0, "complete", ""},
		{"partial", blocked, nil, 3, "partial", ""},
		{"failed", blocked, &board.CoordinatorBlockedError{Group: "g", Reason: "x"}, 1, "failed", "reconcile_blocked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, stdout, stderr := runJSON(func() int { return finishReconcile(tc.c, tc.err) })
			testassert.False(t, status != tc.status || stderr != "", "status=%d stderr=%q", status, stderr)
			var decoded struct {
				Result  string           `json:"result"`
				Notices []command.Notice `json:"notices"`
			}
			e := json.Unmarshal([]byte(stdout), &decoded)
			testassert.False(t, e != nil || decoded.Result != tc.result, "%s %v", stdout, e)
			testassert.False(t, (tc.notice == "") != (len(decoded.Notices) == 0) || len(decoded.Notices) > 0 && decoded.Notices[0].Code != tc.notice, "notices=%+v", decoded.Notices)
		})
	}
	status, stdout, stderr := runJSON(func() int { return finishReconcile(board.CoordinatorCheckpoint{}, errors.New("checkpoint CAS")) })
	testassert.False(t, status != 1 || stdout != "" || !strings.Contains(stderr, `"error":{"code":"failed","message":"checkpoint CAS"}`), "refused: status=%d stdout=%q stderr=%q", status, stdout, stderr)
}

// Every launch form (start, resume, orchestrate, issue triage and result, chat) prepares its
// launcher through prepareLaunch, so a launcher that takes the terminal is refused there with
// --json, before a container or an agent exists.
func TestPrepareLaunchRefusesTerminalLaunchersWithJSON(t *testing.T) {
	for _, launcher := range []string{"foreground", "console"} {
		status, stdout, stderr := runJSON(func() int {
			plan, err := prepareLaunch(launcher, t.TempDir(), "start")
			if err == nil {
				t.Errorf("%s: no refusal, plan=%+v", launcher, plan)
				return 0
			}
			return command.FailStatus(2, err)
		})
		testassert.False(t, status != 2 || stdout != "", "%s: status=%d stdout=%q stderr=%q", launcher, status, stdout, stderr)
		var object struct {
			Error command.Notice `json:"error"`
		}
		if err := json.Unmarshal([]byte(stderr), &object); err != nil || object.Error.Code != command.CodeInteractive || !strings.Contains(object.Error.Message, launcher) {
			t.Fatalf("%s: stderr=%q %v", launcher, stderr, err)
		}
	}
}

// A confirmed release prints the claim object with --json and carries the closing remark as the
// notice coordinator_release_final; standard error stays empty.
func TestReleaseResultWithJSON(t *testing.T) {
	f := newReleaseFixture(t)
	status, stdout, stderr := commandtest.Capture(func() int { return RunCoordinatorRemote([]string{"--json", "release", "--end-execution", f.path}) })
	testassert.False(t, status != 0 || stderr != "", "status %d\nstdout=%s\nstderr=%s", status, stdout, stderr)
	var object struct {
		Claim   map[string]any   `json:"claim"`
		Notices []command.Notice `json:"notices"`
	}
	err := json.Unmarshal([]byte(stdout), &object)
	testassert.False(t, err != nil || object.Claim["status"] != "released", "result %s: %v", stdout, err)
	testassert.False(t, len(object.Notices) != 1 || object.Notices[0].Code != "coordinator_release_final" || !strings.Contains(object.Notices[0].Message, f.group), "notices %+v", object.Notices)
}

// An unconfirmed or misplaced --end-execution is a usage error object before any request.
func TestReleaseArgumentErrorsWithJSON(t *testing.T) {
	f := newReleaseFixture(t)
	f.requests.Store(0)
	for _, args := range [][]string{{"release", f.path}, {"release", f.path, "--end-execution"}, {"claim", "--end-execution", f.path}} {
		status, stdout, stderr := commandtest.Capture(func() int { return RunCoordinatorRemote(append([]string{"--json"}, args...)) })
		testassert.False(t, status != 2 || stdout != "" || !strings.Contains(stderr, `"code":"usage"`), "%v: status %d\nstdout=%s\nstderr=%s", args, status, stdout, stderr)
	}
	testassert.Eq(t, f.requests.Load(), 0, "the commands sent")
}

// stubKimiDiscovery returns one new session id after the pre-launch snapshot.
func stubKimiDiscovery(t *testing.T, id string) {
	t.Helper()
	previous := enumerateSessionsFn
	calls := 0
	enumerateSessionsFn = func(context.Context, *config.SessionDiscovery, *process.AgentProgram, string, string) ([]string, error) {
		calls++
		if calls == 1 {
			return nil, nil
		}
		return []string{id}, nil
	}
	t.Cleanup(func() { enumerateSessionsFn = previous })
}

func TestKimiStartDeliversPromptToPane(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, bin := setupBoard(t)
	_ = bin
	t.Setenv("KANBAN_TMUX_PANE_OUTPUT", "Never Ask  /repo  context: 0%")
	stubKimiDiscovery(t, "kimi-ses-1")
	var captured []string
	previous := newShellInvocation
	newShellInvocation = func(p process.AgentProgram, args []string, env map[string]string) (process.ProcessInvocation, error) {
		captured = append([]string{}, args...)
		return previous(p, args, env)
	}
	t.Cleanup(func() { newShellInvocation = previous })
	id, _ := makeTodo(t, root, "kimi-pane")
	testassert.NoErr(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, "kimi", "tmux", id) })))
	joined := strings.Join(captured, "\n")
	testassert.NotContains(t, joined, "UTF-8 task file", "prompt leaked into kimi argv: %q", captured)
	testassert.Contains(t, joined, "--auto", "kimi argv missing --auto: %q", captured)
	sent := mustRead(t, filepath.Join(root, "tmux.log")+".send-keys")
	testassert.False(t, !strings.Contains(sent, "UTF-8 task file") || !strings.Contains(sent, "Enter"), "prompt was not delivered to the pane: %q", sent)
	snapshot, err := board.ReadSnapshot(root, id)
	testassert.NoErr(t, err)
	testassert.Contains(t, snapshot.Text, "- SESSION: kimi kimi-ses-1\n", "discovered session was not persisted")
}

func TestKimiTrustDialogBlocksDelivery(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	stubKimiDiscovery(t, "kimi-ses-blocked")
	t.Setenv("KANBAN_TMUX_BLOCKED_OUTPUT", "Trust this folder?\nTrust this folder\nDon't trust")
	id, _ := makeTodo(t, root, "kimi-trust")
	_, _, err := capture(t, func() error { return commandStart(root, "kimi", "tmux", id) })
	testassert.Err(t, err, "trust dialog must block the launch")
	testassert.Contains(t, err.Error(), "trust the launch directory", "blocked reason missing")
	_, stat := os.Stat(filepath.Join(root, "tmux.log") + ".send-keys")
	testassert.True(t, os.IsNotExist(stat), "prompt was sent while the trust dialog was up: %v", stat)
}

func TestKimiStartDeliversPromptThroughHerdr(t *testing.T) {
	testkit.SkipOnWindows(t, "herdr fakes are POSIX")
	root, _, bin := setupBoard(t)
	herdrLog := installHerdr(t, root, bin)
	t.Setenv("KANBAN_HERDR_OUTPUT", "Never Ask  /repo  context: 0%")
	stubKimiDiscovery(t, "kimi-ses-2")
	id, _ := makeTodo(t, root, "kimi-herdr")
	testassert.NoErr(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, "kimi", "herdr", id) })))
	prompt := mustRead(t, herdrLog+".prompt")
	testassert.False(t, !strings.Contains(prompt, "agent\nprompt") || !strings.Contains(prompt, "UTF-8 task file"), "herdr did not deliver the prompt: %q", prompt)
	snapshot, err := board.ReadSnapshot(root, id)
	testassert.NoErr(t, err)
	testassert.Contains(t, snapshot.Text, "- SESSION: kimi kimi-ses-2\n", "discovered session was not persisted")
}

func TestKimiRejectsDirectLaunchers(t *testing.T) {
	testkit.SkipOnWindows(t, "POSIX fakes")
	root, _, _ := setupBoard(t)
	stubKimiDiscovery(t, "kimi-ses-direct")
	stdinIsTTY, stdoutIsTTY, stderrIsTTY = func() bool { return true }, func() bool { return true }, func() bool { return true }
	t.Cleanup(func() {
		stdinIsTTY = func() bool { return fileIsTTY(os.Stdin) }
		stdoutIsTTY = func() bool { return fileIsTTY(os.Stdout) }
		stderrIsTTY = func() bool { return fileIsTTY(os.Stderr) }
	})
	id, _ := makeTodo(t, root, "kimi-foreground")
	_, _, err := capture(t, func() error { return commandStart(root, "kimi", "foreground", id) })
	testassert.False(t, err == nil || !strings.Contains(err.Error(), "tmux") || !strings.Contains(err.Error(), "herdr"), "foreground: %v", err)
}
