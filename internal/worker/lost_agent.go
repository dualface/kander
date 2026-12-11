package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"

	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/workerguards"
)

// StopAgent is provided by the terminal layer. It verifies the locally recorded
// session, stops only that agent and preserves its pane, worktree and branch.
var StopAgent func(context.Context, AgentAddress) error

// StopAgentReady is provided by the terminal layer with StopAgent. It only looks up the terminal
// program StopAgent would run and has no other effect; an error that wraps exec.ErrNotFound
// means the program is not on the PATH of the base environment.
var StopAgentReady func(AgentAddress) error

// The prefixes of StopResult. A not-run stop found no terminal program before it saved its
// intent: nothing ran, so it is tried once more after the PATH could have changed.
const (
	stopNotRun     = "not-run: "
	stopUnresolved = "unresolved: "
)

func (w *loop) stopLost(ctx context.Context, log *slog.Logger, c remote.Credential) {
	w.closeDeliveryScope(keyOf(c))
	w.forgetReplays(keyOf(c))
	target := stopTarget(c)
	switch evalStopLostGate(c, target, StopAgent != nil, StopAgentReady != nil) {
	case workerguards.StopGateActionSkip:
		return
	case workerguards.StopGateActionCheckReadyFirst:
		if !w.stopReady(log, &c, target) {
			return
		}
	}
	// Save intent before the external effect. A worker restart never blindly
	// repeats an uncertain stop against a possibly replaced pane or PID.
	c.StopAttempts = append(c.StopAttempts, target)
	c.StopResult = "pending: " + target
	if err := remote.WriteCredential(w.o.Home, c); err != nil {
		log.Error("agent stop intent could not be saved", "error", err)
		return
	}
	var err error
	switch {
	case c.AgentPID > 0 && w.o.Stop != nil:
		err = w.o.Stop(c.AgentPID)
	case c.AgentPID > 0:
		if c.AgentStart == "" || c.BootID == "" {
			err = errors.New("managed process has no recorded incarnation")
		} else {
			err = process.TerminateObserved(ctx, process.ProcessFacts{PID: c.AgentPID, Start: c.AgentStart}, c.BootID)
		}
	case StopAgent != nil:
		err = StopAgent(ctx, AgentAddress{Window: c.Window, Session: c.Session})
	default:
		err = errors.New("terminal agent stop is unavailable")
	}
	c.StopResult = "stopped: " + target
	if err != nil {
		c.StopResult = stopUnresolved + target + ": " + err.Error()
		log.Error("agent stop unresolved; later submissions remain fenced by the service", "execution", c.ExecutionID, "error", err)
	} else {
		log.Info("lost execution agent stopped", "execution", c.ExecutionID)
	}
	if err := remote.WriteCredential(w.o.Home, c); err != nil {
		log.Error("agent stop receipt could not be saved", "error", err)
	}
}

// stopReady runs the lookup of the terminal program before the stop saves its intent, and
// reports whether the stop goes on. A program that is not found records a not-run result that
// names this worker instance and its PATH generation, and leaves StopAttempts alone: no intent
// was saved and nothing ran. A not-run stop is tried once more, by this instance after its PATH
// changed, or by another instance (after a restart or a handover) once its first resolution
// ended. A second lookup that finds nothing records the target in StopAttempts with an
// unresolved result, which ends the stop for good, across restarts too.
func (w *loop) stopReady(log *slog.Logger, c *remote.Credential, target string) bool {
	// The generation is read before the lookup: a PATH installed while the lookup runs must
	// still count as a change for the next round.
	current := w.env.pathGeneration()
	instance, generation, hasNotRun := parseNotRun(c.StopResult, target)
	pre := evalStopReadyPre(hasNotRun, hasNotRun && instance == w.instance, hasNotRun && current > generation)
	if pre == workerguards.StopPreActionDeferNoLookup {
		return false
	}
	retry := pre == workerguards.StopPreActionLookupRetry
	address := AgentAddress{Window: c.Window, Session: c.Session}
	err := StopAgentReady(address)
	switch evalStopReadyPost(retry, errors.Is(err, exec.ErrNotFound)) {
	case workerguards.StopPostActionProceedStop:
		return true
	case workerguards.StopPostActionSealUnresolved:
		c.StopAttempts = append(c.StopAttempts, target)
		c.StopResult = stopUnresolved + target + ": executable not found"
		log.Error("agent stop unresolved: the terminal program is still not found; later submissions remain fenced by the service", "execution", c.ExecutionID, "error", err)
	case workerguards.StopPostActionRecordNotRun:
		c.StopResult = fmt.Sprintf("%s%s instance=%s path-gen=%d", stopNotRun, target, w.instance, current)
		log.Warn("agent stop not run: the terminal program is not found; it is tried once more after the PATH changed", "execution", c.ExecutionID, "error", err)
	}
	if err := remote.WriteCredential(w.o.Home, *c); err != nil {
		log.Error("agent stop result could not be saved", "error", err)
	}
	return false
}

// parseNotRun reads the worker instance and the PATH generation of a not-run result for target.
func parseNotRun(result, target string) (instance string, generation int, ok bool) {
	rest, found := strings.CutPrefix(result, stopNotRun+target+" ")
	if !found {
		return "", 0, false
	}
	if _, err := fmt.Sscanf(rest, "instance=%s path-gen=%d", &instance, &generation); err != nil {
		return "", 0, false
	}
	return instance, generation, true
}

func stopTarget(c remote.Credential) string {
	return c.StopTarget()
}
