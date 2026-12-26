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

var StopAgent func(context.Context, AgentAddress) error

var StopAgentReady func(AgentAddress) error

const (
	stopNotRun     = "not-run: "
	stopUnresolved = "unresolved: "
)

func (w *loop) stopLost(ctx context.Context, log *slog.Logger, c remote.Credential) {
	w.closeDeliveryScope(keyOf(c))
	w.forgetReplays(keyOf(c))
	if c.SharedWorktreeID != "" {
		return
	}
	target := stopTarget(c)
	switch evalStopLostGate(c, target, StopAgent != nil, StopAgentReady != nil) {
	case workerguards.StopGateActionSkip:
		return
	case workerguards.StopGateActionCheckReadyFirst:
		if !w.stopReady(log, &c, target) {
			return
		}
	}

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

func (w *loop) stopReady(log *slog.Logger, c *remote.Credential, target string) bool {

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
