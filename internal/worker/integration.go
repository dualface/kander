package worker

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/workerschedule"
)

// An integration lease belongs to the command process that can push the ref.
// It never delivers task requests or reports that command as the task agent.
func (w *loop) integrationWork(ctx context.Context, log *slog.Logger, c remote.Credential) bool {
	observeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	observation := w.observe(observeCtx, c)
	cancel()
	if scheduleAllows(workerschedule.EndLease{Integration: c.ResourceKind == "integration", Stopped: observation.Status == "stopped"}) {
		w.endIntegration(log, c, observation.Reason)
		return false
	}
	return true
}

// endIntegration fences renewals without stopping a command that already exited.
func (w *loop) endIntegration(log *slog.Logger, c remote.Credential, reason string) {
	c.Lost, c.LostReason = true, "integration command ended: "+reason
	target := stopTarget(c)
	c.StopAttempts = append(c.StopAttempts, target)
	c.StopResult = "ended: " + target
	if err := remote.WriteCredential(w.o.Home, c); err != nil {
		if errors.Is(err, remote.ErrCredentialReleased) {
			log.Debug("integration credential already released", "reason", reason)
		} else {
			log.Error("ended integration credential write failed", "error", err)
		}
		return
	}
	w.mu.Lock()
	delete(w.owed, keyOf(c))
	w.mu.Unlock()
	log.Info("integration command ended; lease no longer renewed", "reason", reason, "recovery", "retry with the same operation ID")
}
