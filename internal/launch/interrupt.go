package launch

import (
	"errors"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/statemachine/clientadoption"
)

// Signal handling of a start or a resume that starts a new execution (the starter): the first
// signal before the delivery point stops the launch at its next checkpoint, and the failure path
// of that position cleans up; the first signal after the delivery point lets the launch finish,
// because the agent may already have the task. Every later signal ends the process at once. The
// delivery point and the signal handler take one lock, so exactly one of them wins. See
// docs/launch-and-delivery.md "Signals during a launch".

// Replaced by tests: the registration and its undo, and the end of the process for a second
// signal that was already queued when the first one restored the default disposition.
var (
	notifyLaunchSignals = signal.Notify
	stopLaunchSignals   = signal.Stop
	exitOnLaunchSignal  = exitWithLaunchSignal
	// installLaunchInterrupt is the installation the commands call; tests wrap it to reach the
	// handler of the command they run.
	installLaunchInterrupt = startLaunchInterrupt
)

// launchInterrupt is the signal state of one starter. A nil *launchInterrupt is a launch without
// signal handling (the TUI): every method is a no-op that reports no interruption.
type launchInterrupt struct {
	mu sync.Mutex
	// first is the first signal, nil until one arrived.
	first os.Signal
	// delivered: the delivery point passed; the agent may have the task.
	delivered bool
	// foregroundAgent: a foreground agent shares the terminal from now on, so SIGINT is its own.
	foregroundAgent bool
	// finished: the command has its result; signals no longer change it.
	finished bool
	// done closes with the first signal.
	done chan struct{}
	// interrupts receives SIGINT; terminations the other signals of launchTerminateSignals.
	interrupts, terminations chan os.Signal
	quit                     chan struct{}
	closed                   bool
	// notify prints a launch warning; tests record it.
	notify func(code, text string)
}

// startLaunchInterrupt registers the signals and starts the goroutine that forwards them to
// receive. The caller ends it with close.
func startLaunchInterrupt() *launchInterrupt {
	li := &launchInterrupt{
		done:         make(chan struct{}),
		interrupts:   make(chan os.Signal, 1),
		terminations: make(chan os.Signal, len(launchTerminateSignals)),
		quit:         make(chan struct{}),
		notify:       command.Notify,
	}
	// The signals are caught, never ignored: an ignored signal stays ignored across exec, so the
	// foreground agent and the terminal programs would inherit it. A caught signal is reset by exec.
	notifyLaunchSignals(li.interrupts, os.Interrupt)
	notifyLaunchSignals(li.terminations, launchTerminateSignals...)
	go li.forward()
	return li
}

func (li *launchInterrupt) forward() {
	for {
		select {
		case sig := <-li.interrupts:
			li.receive(sig)
		case sig := <-li.terminations:
			li.receive(sig)
		case <-li.quit:
			return
		}
	}
}

// receive is the signal handler. Tests call it directly at their test points.
func (li *launchInterrupt) receive(sig os.Signal) {
	if li == nil {
		return
	}
	li.mu.Lock()
	defer li.mu.Unlock()
	decision, ok := clientadoption.Step(clientadoption.Initial(clientadoption.Params{}), clientadoption.Signal{
		Finished: li.finished, Foreground: li.foregroundAgent, Interrupt: sig == os.Interrupt, Seen: li.first != nil, Delivered: li.delivered,
	}, clientadoption.Params{})
	if !ok {
		return
	}
	switch decision.Phase {
	case clientadoption.ProtocolPhaseStopping, clientadoption.ProtocolPhaseContinuing, clientadoption.ProtocolPhaseSilent:
	// The first signal that belongs to this launch.
	case clientadoption.ProtocolPhaseExitNow:
		// A signal that was queued before the first one restored the default disposition.
		exitOnLaunchSignal(sig)
		return
	default:
		return
	}
	li.first = sig
	// The default disposition comes back first, so a second signal ends the process even
	// while the cleanup below blocks.
	stopLaunchSignals(li.terminations)
	if !li.foregroundAgent {
		stopLaunchSignals(li.interrupts)
	}
	close(li.done)
	switch decision.Phase {
	case clientadoption.ProtocolPhaseStopping:
		li.notify("launch_warning", t("launchsignal.warning_stopping", launchSignalName(sig))+"\n")
	case clientadoption.ProtocolPhaseContinuing:
		li.notify("launch_warning", t("launchsignal.warning_continuing", launchSignalName(sig))+"\n")
	}
}

// checkpoint returns the interruption when the first signal arrived before the delivery point.
func (li *launchInterrupt) checkpoint() error {
	if li == nil {
		return nil
	}
	li.mu.Lock()
	defer li.mu.Unlock()
	if adoptionAllows(clientadoption.Checkpoint{Delivered: li.delivered, Seen: li.first != nil}) {
		return nil
	}
	return li.interrupted()
}

// deliver passes the delivery point unless the first signal came first; then it returns the
// interruption and the agent must not receive the task. foreground says that the agent will
// share the terminal of the starter.
func (li *launchInterrupt) deliver(foreground bool) error {
	if li == nil {
		return nil
	}
	li.mu.Lock()
	defer li.mu.Unlock()
	if !adoptionAllows(clientadoption.Deliver{Seen: li.first != nil}) {
		return li.interrupted()
	}
	li.delivered = true
	li.foregroundAgent = foreground
	return nil
}

// interrupted reports a refused checkpoint or delivery. The caller holds mu.
func (li *launchInterrupt) interrupted() error {
	if li.first == nil {
		return launchError("launchsignal.interrupted", "unknown")
	}
	return &launchInterruptedError{Signal: li.first, cause: launchError("launchsignal.interrupted", launchSignalName(li.first))}
}

// passDelivery marks the delivery point as passed without a delivery of its own: the part of a
// resume after its launch, where the agent may already work on the task.
func (li *launchInterrupt) passDelivery() {
	if li == nil {
		return
	}
	li.mu.Lock()
	defer li.mu.Unlock()
	li.delivered = true
}

// finish records that the command has its result: the default disposition comes back for every
// signal but the SIGINT of a foreground agent, which stays caught until the command ends.
func (li *launchInterrupt) finish() {
	if li == nil {
		return
	}
	li.mu.Lock()
	defer li.mu.Unlock()
	li.finished = true
	stopLaunchSignals(li.terminations)
	if !li.foregroundAgent {
		stopLaunchSignals(li.interrupts)
	}
}

// close undoes every registration when the command ends.
func (li *launchInterrupt) close() {
	if li == nil {
		return
	}
	li.mu.Lock()
	defer li.mu.Unlock()
	if li.closed {
		return
	}
	li.closed = true
	stopLaunchSignals(li.interrupts)
	stopLaunchSignals(li.terminations)
	close(li.quit)
}

// cancelOutcome is the card state a failure path proved after an interruption.
type cancelOutcome int

const (
	// cancelUnproven: no failure path proved the state of the card.
	cancelUnproven cancelOutcome = iota
	// cancelUnclaimed: the claim request was never sent.
	cancelUnclaimed
	// cancelRolledBack: the start was rolled back; the card is in todo/ again.
	cancelRolledBack
	// cancelReleased: the new generation of a takeover or a native resume was released.
	cancelReleased
)

// launchInterruptedError is the error a checkpoint, a hook, or the delivery point returns after
// the first signal. It carries no error code of its own: only a failure path that proved the
// card state sets outcome, and only then does the command report the cancelled result.
type launchInterruptedError struct {
	Signal  os.Signal
	outcome cancelOutcome
	// task is the card whose state the failure path proved.
	task  string
	cause *Error
}

func (e *launchInterruptedError) Error() string { return e.cause.Error() }

// Unwrap gives the launch error its message ID, which the launch diagnostics record as the code.
func (e *launchInterruptedError) Unwrap() error { return e.cause }

// interruption returns err itself when it is the error of an interruption, never one wrapped by
// another step: an error that only contains it proves nothing.
func interruption(err error) *launchInterruptedError {
	if interrupted, ok := err.(*launchInterruptedError); ok {
		return interrupted
	}
	if failure, ok := err.(*LaunchFailure); ok {
		return interruption(failure.Err)
	}
	return nil
}

// proveCancelled records the state of task that a failure path proved for an interruption
// error; other errors stay as they are.
func proveCancelled(err error, task string, outcome cancelOutcome) {
	if interrupted := interruption(err); interrupted != nil {
		interrupted.task, interrupted.outcome = task, outcome
	}
}

// releasedOutcome is the outcome of a successful rollback: a start returns to todo/, a takeover
// or a native resume releases its new generation.
func releasedOutcome(takeover bool) cancelOutcome {
	if takeover {
		return cancelReleased
	}
	return cancelRolledBack
}

// cancelledFailure is the error object of a cancelled launch and its exit status (128 plus the
// signal number), or nil when err is no proven cancellation.
func cancelledFailure(err error) (int, error) {
	var interrupted *launchInterruptedError
	if !errors.As(err, &interrupted) || !adoptionAllows(clientadoption.Cancellation{
		Interrupted: interrupted.Signal != nil, Unclaimed: interrupted.outcome == cancelUnclaimed,
		RolledBack: interrupted.outcome == cancelRolledBack, Released: interrupted.outcome == cancelReleased,
	}) {
		return 0, nil
	}
	id := map[cancelOutcome]string{
		cancelUnclaimed:  "launchsignal.cancelled_unclaimed",
		cancelRolledBack: "launchsignal.cancelled_rolled_back",
		cancelReleased:   "launchsignal.cancelled_released",
	}[interrupted.outcome]
	message := t(id, interrupted.task, launchSignalName(interrupted.Signal))
	return launchSignalExitCode(interrupted.Signal), command.Coded("cancelled", errors.New(message))
}

// launchSignalExitCode is 128 plus the signal number, as a shell reports a process the signal
// ended.
func launchSignalExitCode(sig os.Signal) int {
	if s, ok := sig.(syscall.Signal); ok {
		return 128 + int(s)
	}
	return 130
}

func launchSignalName(sig os.Signal) string {
	switch sig {
	case os.Interrupt:
		return "SIGINT"
	case syscall.SIGTERM:
		return "SIGTERM"
	case syscall.SIGHUP:
		return "SIGHUP"
	}
	return sig.String()
}
