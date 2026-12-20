package launch

import (
	"errors"
	"fmt"

	"github.com/dualface/kander/v2/internal/command"
)

const exitUnresolved = 3

type launchVerdict int

const (
	verdictCleanup launchVerdict = iota

	verdictKeep

	verdictSuperseded
)

type UnresolvedError struct {
	TaskID  string
	Window  string
	Reason  string
	Command string

	Unmarked bool

	Repairable bool

	hold func()
}

func (e *UnresolvedError) Error() string {
	return fmt.Sprintf("started-unresolved: %s window=%s reason=%s", e.TaskID, orNA(e.Window), e.Reason)
}

func (e *UnresolvedError) adoptBlocked() bool {
	return e.Unmarked && !e.Repairable
}

func (e *UnresolvedError) NextSteps() []string {

	takeover := fmt.Sprintf("%s resume %s --agent <agent> --decision <reference> --message <message>", e.Command, e.TaskID)
	if e.adoptBlocked() {
		return []string{t("launch.unmarked_executor_stop_first", e.Window), takeover}
	}
	return []string{fmt.Sprintf("%s resume %s --adopt --decision <reference>", e.Command, e.TaskID), takeover}
}

func stepAside(task string, plan LaunchPlan, outcome LaunchOutcome) {
	fmt.Println(t("launch.superseded", task))
	if plan.OccupiesTerminal() && outcome.Wait != nil {
		_, _ = outcome.Wait()
	}
}

func exitLaunch(err error) int {
	var diagnostic *diagnosticFailure
	_ = errors.As(err, &diagnostic)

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
