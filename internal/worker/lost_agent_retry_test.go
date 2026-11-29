package worker

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/remote"
)

// stopRig stops the terminal agent of one lost credential with stubbed terminal hooks.
type stopRig struct {
	*harness
	t       *testing.T
	c       remote.Credential
	found   bool
	readies int
	stops   int
	stopErr error
}

func newStopRig(t *testing.T) *stopRig {
	r := &stopRig{harness: newHarness(t), t: t}
	_, c := r.claimed("terminal-stop")
	// A fresh execution without process facts: the stop goes through the terminal.
	c.ExecutionID, c.AgentPID = "terminal-stop", 0
	c.Window, c.Session = "herdr:w1:t8:w1:p8", "claude session-1"
	c.Lost = true
	if err := remote.WriteCredential(r.home, c); err != nil {
		t.Fatal(err)
	}
	r.c = c
	savedStop, savedReady := StopAgent, StopAgentReady
	t.Cleanup(func() { StopAgent, StopAgentReady = savedStop, savedReady })
	StopAgentReady = func(AgentAddress) error {
		r.readies++
		if saved := r.saved(); len(saved.StopAttempts) != 0 && !strings.HasPrefix(saved.StopResult, stopNotRun) {
			t.Fatal("the lookup ran after the stop intent was saved")
		}
		if r.found {
			return nil
		}
		return &exec.Error{Name: "herdr", Err: exec.ErrNotFound}
	}
	StopAgent = func(context.Context, AgentAddress) error {
		r.stops++
		if len(r.saved().StopAttempts) != 1 {
			t.Fatal("the stop ran before its intent was saved")
		}
		return r.stopErr
	}
	return r
}

func (r *stopRig) saved() remote.Credential {
	all, err := remote.Credentials(r.home)
	if err != nil {
		r.t.Fatal(err)
	}
	for _, c := range all {
		if c.ExecutionID == r.c.ExecutionID {
			return c
		}
	}
	r.t.Fatal("the credential is gone")
	return remote.Credential{}
}

// stop runs the stop of the work loop against the saved credential, as a work round does.
func (r *stopRig) stop() remote.Credential {
	r.loop.stopLost(r.t.Context(), r.loop.o.Logger, r.saved())
	return r.saved()
}

func TestStopWithoutTheTerminalProgramRunsNothing(t *testing.T) {
	r := newStopRig(t)
	saved := r.stop()
	want := fmt.Sprintf("instance=%s path-gen=0", r.loop.instance)
	if !strings.HasPrefix(saved.StopResult, stopNotRun) || !strings.HasSuffix(saved.StopResult, want) {
		t.Fatalf("StopResult %q", saved.StopResult)
	}
	if len(saved.StopAttempts) != 0 || r.stops != 0 {
		t.Fatalf("a not-run stop recorded %v and stopped %d times", saved.StopAttempts, r.stops)
	}
	// Without a change of the PATH the same instance does not look again.
	r.stop()
	if r.readies != 1 || r.stops != 0 {
		t.Fatalf("lookups %d, stops %d", r.readies, r.stops)
	}
}

func TestStopWithTheTerminalProgramKeepsItsOrder(t *testing.T) {
	r := newStopRig(t)
	r.found = true
	saved := r.stop()
	if r.stops != 1 || len(saved.StopAttempts) != 1 || !strings.HasPrefix(saved.StopResult, "stopped: ") {
		t.Fatalf("stops %d, %+v", r.stops, saved)
	}
}

// A not-run stop is tried once more after the PATH of this instance changed; a program found
// then is stopped as usual.
func TestNotRunStopRetriesOnceAfterThePathChanged(t *testing.T) {
	r := newStopRig(t)
	r.loop.env = &environment{}
	r.stop()
	r.loop.env.pathGen = 1
	r.found = true
	saved := r.stop()
	if r.readies != 2 || r.stops != 1 || !strings.HasPrefix(saved.StopResult, "stopped: ") {
		t.Fatalf("lookups %d, stops %d, %q", r.readies, r.stops, saved.StopResult)
	}
}

// Another worker instance tries a not-run stop once; a program still missing then ends the stop
// for good, also for a later instance.
func TestNotRunStopOfAnotherInstanceEndsUnresolved(t *testing.T) {
	r := newStopRig(t)
	r.stop()
	r.loop.instance = newWorkerID()
	saved := r.stop()
	if r.readies != 2 || r.stops != 0 || len(saved.StopAttempts) != 1 || !strings.HasPrefix(saved.StopResult, stopUnresolved) || !strings.Contains(saved.StopResult, "executable not found") {
		t.Fatalf("lookups %d, stops %d, %+v", r.readies, r.stops, saved)
	}
	r.stop()
	r.loop.instance = newWorkerID()
	r.found = true
	r.stop()
	if r.readies != 2 || r.stops != 0 {
		t.Fatalf("an unresolved stop was tried again: lookups %d, stops %d", r.readies, r.stops)
	}
}

// A stop that fails after its intent keeps the existing semantics: recorded, never repeated.
func TestFailedStopIsNotRetried(t *testing.T) {
	r := newStopRig(t)
	r.found = true
	r.stopErr = errors.New("pane moved")
	saved := r.stop()
	if !strings.HasPrefix(saved.StopResult, stopUnresolved) || len(saved.StopAttempts) != 1 {
		t.Fatalf("%+v", saved)
	}
	r.loop.env = &environment{pathGen: 5}
	r.loop.instance = newWorkerID()
	r.stop()
	if r.stops != 1 || r.readies != 1 {
		t.Fatalf("a failed stop was repeated: stops %d, lookups %d", r.stops, r.readies)
	}
}

func TestParseNotRun(t *testing.T) {
	instance, generation, ok := parseNotRun("not-run: abc instance=w-1f path-gen=3", "abc")
	if !ok || instance != "w-1f" || generation != 3 {
		t.Fatalf("%q %d %v", instance, generation, ok)
	}
	for _, result := range []string{"not-run: other instance=w-1f path-gen=3", "pending: abc", "not-run: abc instance=w-1f"} {
		if _, _, ok := parseNotRun(result, "abc"); ok {
			t.Fatalf("parsed %q", result)
		}
	}
}

// A PATH installed while the failing lookup runs still counts as a change for the next round.
func TestNotRunStopKeepsThePathGenerationOfItsLookup(t *testing.T) {
	r := newStopRig(t)
	r.loop.env = &environment{}
	ready := StopAgentReady
	StopAgentReady = func(address AgentAddress) error {
		err := ready(address)
		r.loop.env.pathGen++
		return err
	}
	saved := r.stop()
	if !strings.HasSuffix(saved.StopResult, "path-gen=0") {
		t.Fatalf("StopResult %q", saved.StopResult)
	}
	r.found = true
	r.stop()
	if r.readies != 2 || r.stops != 1 {
		t.Fatalf("lookups %d, stops %d", r.readies, r.stops)
	}
}
