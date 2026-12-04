package launch

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/terminal"
)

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
	if len(r.installed) == 0 {
		t.Fatal("the command installed no signal handling")
	}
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
	if !errors.As(err, &interrupted) || interrupted.Signal != os.Interrupt {
		t.Fatalf("delivery point after the signal: %v", err)
	}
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
	if !slices.Equal(events, want) {
		t.Fatalf("events = %q, want %q", events, want)
	}
}

// A delivery point first: no later checkpoint fails, and the warning says the launch continues.
func TestLaunchInterruptDeliveryPointBeforeSignal(t *testing.T) {
	resetLang(t)
	r := stubLaunchSignals(t)
	li := installRecordedInterrupt(t, r)
	if err := li.deliver(false); err != nil {
		t.Fatal(err)
	}
	li.receive(syscall.SIGTERM)
	if err := li.checkpoint(); err != nil {
		t.Fatalf("checkpoint after the delivery point: %v", err)
	}
	_, events, _ := r.recorded()
	want := []string{"stop-terminations", "stop-interrupts", "launch_warning: " + config.Text("launchsignal.warning_continuing", "SIGTERM") + "\n"}
	if !slices.Equal(events, want) {
		t.Fatalf("events = %q, want %q", events, want)
	}
}

// Once a foreground agent exists, SIGINT is the agent's: it is swallowed without a word, and its
// registration stays until the command ends. SIGTERM is handled silently after the delivery point.
func TestLaunchInterruptForegroundAgentKeepsSIGINT(t *testing.T) {
	resetLang(t)
	r := stubLaunchSignals(t)
	li := installRecordedInterrupt(t, r)
	if err := li.deliver(true); err != nil {
		t.Fatal(err)
	}
	li.receive(os.Interrupt)
	li.receive(syscall.SIGTERM)
	li.receive(os.Interrupt)
	li.finish()
	li.receive(os.Interrupt)
	_, events, exits := r.recorded()
	if want := []string{"stop-terminations", "stop-terminations after-done"}; !slices.Equal(events, want) || len(exits) != 0 {
		t.Fatalf("events = %q exits = %v, want %q and no exit", events, exits, want)
	}
	li.close()
	_, events, _ = r.recorded()
	if !slices.Contains(events[2:], "stop-interrupts after-done") {
		t.Fatalf("the command end left SIGINT caught: %q", events)
	}
}

// A signal after the first one ends the process with that signal; a swallowed foreground SIGINT
// does not.
func TestLaunchInterruptSecondSignalEndsTheProcess(t *testing.T) {
	resetLang(t)
	r := stubLaunchSignals(t)
	li := installRecordedInterrupt(t, r)
	li.receive(os.Interrupt)
	li.receive(syscall.SIGTERM)
	if _, _, exits := r.recorded(); !slices.Equal(exits, []os.Signal{syscall.SIGTERM}) {
		t.Fatalf("exits = %v", exits)
	}

	r = stubLaunchSignals(t)
	li = installRecordedInterrupt(t, r)
	if err := li.deliver(true); err != nil {
		t.Fatal(err)
	}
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
	if before != 143 || after != before {
		t.Fatalf("exit status %d -> %d", before, after)
	}
	if code, _ := command.Describe(cancelled); code != "cancelled" {
		t.Fatalf("code = %q", code)
	}
	if _, _, exits := r.recorded(); len(exits) != 0 {
		t.Fatalf("a signal after the result ended the process: %v", exits)
	}

	fresh := installRecordedInterrupt(t, stubLaunchSignals(t))
	fresh.finish()
	fresh.receive(os.Interrupt)
	if err := fresh.deliver(false); err != nil {
		t.Fatalf("a signal after the result stopped the launch: %v", err)
	}
}

// Only a proven interruption is a cancellation; one joined with a failed rollback is not.
func TestCancelledFailureNeedsAProvenOutcome(t *testing.T) {
	resetLang(t)
	interrupted := func(sig os.Signal) *launchInterruptedError {
		return &launchInterruptedError{Signal: sig, cause: launchError("launchsignal.interrupted", launchSignalName(sig))}
	}
	unproven := interrupted(os.Interrupt)
	if _, cancelled := cancelledFailure(unproven); cancelled != nil {
		t.Fatal("an unproven interruption is a cancellation")
	}
	joined := interrupted(os.Interrupt)
	err := errors.Join(joined, errors.New("rollback refused"))
	proveCancelled(err, "task-1", cancelRolledBack)
	if _, cancelled := cancelledFailure(err); cancelled != nil {
		t.Fatal("an interruption joined with another error was proved")
	}
	for sig, want := range map[os.Signal]int{os.Interrupt: 130, syscall.SIGTERM: 143, syscall.SIGHUP: 129} {
		err := interrupted(sig)
		proveCancelled(&LaunchFailure{Err: err}, "task-1", cancelReleased)
		status, cancelled := cancelledFailure(err)
		if status != want || cancelled == nil || cancelled.Error() != config.Text("launchsignal.cancelled_released", "task-1", launchSignalName(sig)) {
			t.Fatalf("%v: %d %v", sig, status, cancelled)
		}
	}
}

// The handle stays out of the receipt key and of the stored intent.
func TestRemoteLaunchInputJSONLeavesOutTheInterrupt(t *testing.T) {
	input := remoteLaunchInput{Agent: "codex", TaskID: "task-1", Message: "m", Takeover: true}
	without, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	input.Interrupt = &launchInterrupt{}
	with, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(with, without) {
		t.Fatalf("%s != %s", with, without)
	}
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
				if probeErr != nil {
					t.Fatal(probeErr)
				}
				if kind == "rename-ready" {
					_, err = probe.waitReady(true, nil)
				} else {
					_, _, _, _, err = probe.waitComplete("/rename label", "", true)
				}
			}
			if !errors.Is(err, stop) || calls != 2 {
				t.Fatalf("err = %v after %d hook calls", err, calls)
			}
		})
	}
}
