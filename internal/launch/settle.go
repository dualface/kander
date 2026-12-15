package launch

import (
	"errors"
	"fmt"

	"github.com/dualface/kander/v2/internal/command"
)

// exitUnresolved separates an unresolved start from a failed one (1) and a usage
// error (2), so a script can tell the three results of a start apart.
const exitUnresolved = 3

// launchVerdict says what a failed launcher may destroy.
type launchVerdict int

const (
	// verdictCleanup: no executor evidence; close the container and roll back.
	verdictCleanup launchVerdict = iota
	// verdictKeep: an executor may be working; keep the container and the card.
	verdictKeep
	// verdictSuperseded: another execution owns the card; touch nothing.
	verdictSuperseded
)

// UnresolvedError is the third result of a start: the launch failed late and an
// executor may be working, so nothing was closed or rolled back.
type UnresolvedError struct {
	TaskID      string
	Window      string
	Reason      string
	Command     string
	resumeRound *resumeRoundFailure
	// Unmarked: the pane at Window carries no session marker, so no probe can
	// prove its executor alive and a takeover leaves that executor running.
	Unmarked bool
	// Repairable: adoption can write the missing marker first (markerRepairable).
	Repairable bool
	// hold keeps a foreground executor attached to this terminal.
	hold func()
}

// Error is the fixed line scripts match on.
func (e *UnresolvedError) Error() string {
	return fmt.Sprintf("started-unresolved: %s window=%s reason=%s", e.TaskID, orNA(e.Window), e.Reason)
}

// adoptBlocked reports a pane without a session marker that adoption cannot
// mark either.
func (e *UnresolvedError) adoptBlocked() bool {
	return e.Unmarked && !e.Repairable
}

// NextSteps names the ways out that can work. A retried start is not one of
// them, and adoption is not one for a pane it can neither prove nor mark.
func (e *UnresolvedError) NextSteps() []string {
	if e.resumeRound != nil {
		return e.resumeRound.nextSteps(e)
	}
	takeover := fmt.Sprintf("%s resume %s --agent <agent> --decision <reference> --message <message>", e.Command, e.TaskID)
	if e.adoptBlocked() {
		return []string{t("launch.unmarked_executor_stop_first", e.Window), takeover}
	}
	return []string{fmt.Sprintf("%s resume %s --adopt --decision <reference>", e.Command, e.TaskID), takeover}
}

// stepAside reports a launch ended by a takeover, an adoption, or a release.
// That is a normal exit. A foreground executor keeps the terminal until it ends.
func stepAside(task string, plan LaunchPlan, outcome LaunchOutcome) {
	fmt.Println(t("launch.superseded", task))
	if plan.OccupiesTerminal() && outcome.Wait != nil {
		_, _ = outcome.Wait()
	}
}

// exitLaunch turns the result of a start or a takeover into its exit status.
func exitLaunch(err error) int {
	var diagnostic *diagnosticFailure
	_ = errors.As(err, &diagnostic)
	// JSON notices must be queued before the error object is emitted.
	if command.JSON() {
		diagnostic.notify()
	}
	var unresolved *UnresolvedError
	if status, cancelled := cancelledFailure(err); cancelled != nil && !errors.As(err, &unresolved) {
		code := command.FailStatus(status, cancelled)
		if !command.JSON() {
			diagnostic.notify()
		}
		return code
	}
	if !errors.As(err, &unresolved) {
		code := fail(err)
		if !command.JSON() {
			diagnostic.notify()
		}
		return code
	}
	if command.JSON() {
		return command.FailStatus(exitUnresolved, unresolvedFailure(unresolved))
	}
	fmt.Println(unresolved.Error())
	fmt.Println(t(unresolved.nextStepsHeader()))
	for _, step := range unresolved.NextSteps() {
		fmt.Println("  " + step)
	}
	diagnostic.notify()
	if unresolved.hold != nil {
		unresolved.hold()
	}
	return exitUnresolved
}
