package remote

import (
	"github.com/dualface/kander/v2/internal/statemachine/integrationaction"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclient"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclientguards"
)

// IntegrationClientTrace records one observed IntegrationClient kernel step.
type IntegrationClientTrace struct {
	Before   integrationclient.State
	Event    integrationclient.Event
	Expected integrationclient.State
	Actual   integrationclient.State
	Accepted bool
}

// IntegrationActionTrace records one observed IntegrationAction kernel step.
type IntegrationActionTrace struct {
	Action   string
	Before   integrationaction.State
	Event    integrationaction.Event
	Expected integrationaction.State
	Actual   integrationaction.State
	Accepted bool
}

// IntegrationGuardTrace records one observed IntegrationClientGuards step.
type IntegrationGuardTrace struct {
	Event    integrationclientguards.Event
	Next     integrationclientguards.State
	Accepted bool
}

// ObserveIntegrationKernels attaches test observers to s so black-box tests can
// assert projection(after) == Step(projection(before), event) on every real
// Integrate run and inspect which guard and action steps fired.
func ObserveIntegrationKernels(
	s *Session,
	onClient func(IntegrationClientTrace),
	onAction func(IntegrationActionTrace),
	onGuard func(IntegrationGuardTrace),
) {
	if onClient != nil {
		s.integrationClientObserver = func(before integrationclient.State, ev integrationclient.Event, expected integrationclient.State, actual integrationclient.State, ok bool) {
			onClient(IntegrationClientTrace{
				Before:   before,
				Event:    ev,
				Expected: expected,
				Actual:   actual,
				Accepted: ok,
			})
		}
	} else {
		s.integrationClientObserver = nil
	}
	if onAction != nil {
		s.integrationActionObserver = func(action string, before integrationaction.State, ev integrationaction.Event, expected integrationaction.State, actual integrationaction.State, ok bool) {
			onAction(IntegrationActionTrace{
				Action:   action,
				Before:   before,
				Event:    ev,
				Expected: expected,
				Actual:   actual,
				Accepted: ok,
			})
		}
	} else {
		s.integrationActionObserver = nil
	}
	if onGuard != nil {
		s.integrationGuardObserver = func(ev integrationclientguards.Event, next integrationclientguards.State, ok bool) {
			onGuard(IntegrationGuardTrace{
				Event:    ev,
				Next:     next,
				Accepted: ok,
			})
		}
	} else {
		s.integrationGuardObserver = nil
	}
}

// InjectAutoMergeRefCrash installs a test-only hook invoked immediately after
// recordAutoMerge runs git update-ref and before state.Attempts is persisted.
// Returning a non-nil error simulates SIGKILL (skipping defer dropAutoMerge).
func InjectAutoMergeRefCrash(s *Session, fn func(executionID string) error) {
	s.afterAutoMergeRefHook = fn
}
