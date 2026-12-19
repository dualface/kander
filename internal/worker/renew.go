package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/workerguards"
)

const renewConcurrency = 8

type credentialKey struct{ ServerURL, ProjectID, ResourceKind, TaskID, ExecutionID string }

func keyOf(c remote.Credential) credentialKey {
	return credentialKey{c.ServerURL, c.ProjectID, c.ResourceKind, c.TaskID, c.ExecutionID}
}

func renewInterval(c remote.Credential) time.Duration {
	if interval := c.RenewInterval.Std(); interval > 0 {
		return interval
	}
	return 15 * time.Second
}

func (w *loop) credentialLog(c remote.Credential) *slog.Logger {
	return w.o.Logger.With("project", c.ProjectID, "task", c.TaskID, "generation", c.Generation, "execution", c.ExecutionID)
}

type renewals struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func (w *loop) startRenewals(ctx context.Context) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.renewing != nil {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	r := &renewals{cancel: cancel, done: make(chan struct{})}
	w.renewing = r
	tick := w.o.Tick
	if tick <= 0 {
		tick = time.Second
	}
	go func() {
		defer close(r.done)
		ticker := time.NewTicker(tick)
		defer ticker.Stop()
		for {
			w.renewRound(ctx)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (w *loop) stopRenewals() {
	w.mu.Lock()
	r := w.renewing
	w.renewing = nil
	w.mu.Unlock()
	if r == nil {
		return
	}
	r.cancel()
	<-r.done
}

func (w *loop) renewRound(ctx context.Context) {
	started := w.o.Now()
	credentials, err := w.credentials()
	if err != nil {
		if ctx.Err() == nil {
			w.o.Logger.Error("renewal round failed", "error", err)
		}
		return
	}
	var due []remote.Credential
	for _, c := range credentials {
		if !c.Lost && w.renewDue(c, started) {
			due = append(due, c)
		}
	}
	due = w.gateRenewals(due, started)
	var resultsMu sync.Mutex
	var results []renewalResult
	renewBounded(ctx, due, func(ctx context.Context, c remote.Credential) {
		result := w.renewOne(ctx, c)
		resultsMu.Lock()
		results = append(results, result)
		resultsMu.Unlock()
	})
	if ctx.Err() == nil {
		w.recordRenewalResults(started, credentials, results)
	}
	if ctx.Err() == nil {
		w.warnSlow("renewal round exceeded the renewal interval", started, credentials)
	}
}

func renewBounded(ctx context.Context, due []remote.Credential, renew func(context.Context, remote.Credential)) {
	var wg sync.WaitGroup
	slots := make(chan struct{}, renewConcurrency)
	for _, c := range due {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return
		}
		wg.Go(func() {
			defer func() { <-slots }()
			renew(ctx, c)
		})
	}
	wg.Wait()
}

func (w *loop) renewDue(c remote.Credential, now time.Time) bool {
	interval := renewInterval(c)
	if now.Sub(c.RenewedAt) < interval {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	o, known := w.disconnected[keyOf(c)]
	return !known || now.Sub(o.last) >= interval
}

func (w *loop) renewOne(ctx context.Context, c remote.Credential) (result renewalResult) {
	result.credential = c
	if ctx.Err() != nil {
		return
	}
	now := w.o.Now()
	interval := renewInterval(c)
	log := w.credentialLog(c)
	cl, err := w.client(c)
	if err != nil {
		w.retry(c, now, err, false)
		result.kind = renewalLocal
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, min(interval, 10*time.Second))
	defer cancel()
	w.mu.Lock()
	if s := w.servers[c.ServerURL]; s != nil {
		o, failed := w.disconnected[keyOf(c)]
		result.probe = failed && !o.last.Before(s.since)
		s.attempts++
	}
	w.mu.Unlock()
	project := cl.Project(c.ProjectID)
	sendRenew := func() (api.Renewal, error) {
		if c.ResourceKind == "integration" {
			return project.RenewIntegration(callCtx, c.TaskID, *c.Claim())
		}
		if c.ResourceKind == "group" {
			return project.RenewGroup(callCtx, c.TaskID, *c.Claim())
		}
		return project.Renew(callCtx, c.TaskID, *c.Claim())
	}
	var renewal api.Renewal
	renewal, err = sendRenew()
	if api.IsCode(err, api.CodeProtocolIncompatible) {
		if _, verErr := cl.CheckCompatible(callCtx); verErr == nil {
			renewal, err = sendRenew()
		}
	}
	if err != nil && ctx.Err() != nil {
		return
	}
	result.kind = renewalAnswered
	if client.IsUnreachable(err) {
		result.kind, result.err = renewalTransport, err
	} else {
		w.serverAnswered(c.ServerURL, w.o.Now())
	}
	switch evalRenewInitial(err, c.ResourceKind) {
	case workerguards.RenewFirstActionConfirmed:
		w.reconnected(log, c, now)
		c.RenewedAt = now
		if err := remote.WriteCredential(w.o.Home, c); err != nil && !errors.Is(err, remote.ErrCredentialReleased) {
			log.Error("credential write failed", "error", err)
		}
		w.mu.Lock()
		if c.SharedWorktreeID == "" {
			w.owed[keyOf(c)] = struct{}{}
		}
		w.mu.Unlock()
		w.notePolicy(c, renewal)
	case workerguards.RenewFirstActionMarkLost:
		w.markLost(log, c, err.Error())
	case workerguards.RenewFirstActionInspectView:
		var claim *api.ClaimView
		var lookupErr error
		if c.ResourceKind == "integration" {
			var value api.Integration
			if value, lookupErr = project.Integration(callCtx, c.TaskID); lookupErr == nil {
				claim = &api.ClaimView{Generation: value.Generation, Status: value.Status}
			}
		} else if c.ResourceKind == "group" {
			var value api.GroupView
			if value, lookupErr = project.Group(callCtx, c.TaskID); lookupErr == nil {
				claim = value.Claim
			}
		} else {
			var value api.Task
			if value, lookupErr = project.Show(callCtx, c.TaskID); lookupErr == nil {
				claim = value.Claim
			}
		}
		if ctx.Err() != nil {
			return
		}
		switch evalRenewViewCheck(lookupErr, claim, c.Generation, err) {
		case workerguards.RenewViewActionRetry:
			w.retry(c, now, errors.Join(err, lookupErr), false)
		case workerguards.RenewViewActionRemoveReleased:
			w.withdrawWork(c)
			log.Info("claim released; credential removed")
			if err := remote.RemoveCredential(w.o.Home, c); err != nil {
				log.Error("credential removal failed", "error", err)
			}
		case workerguards.RenewViewActionRetryStillStanding:
			w.retry(c, w.o.Now(), fmt.Errorf("%w; the server still shows generation %d %s", err, claim.Generation, claim.Status), false)
		default:
			w.markLost(log, c, err.Error())
		}
	default:
		w.retry(c, now, err, client.IsUnreachable(err))
	}
	return
}

func (w *loop) withdrawWork(c remote.Credential) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.owed, keyOf(c))
}

func (w *loop) retry(c remote.Credential, now time.Time, err error, deferLog bool) {
	w.mu.Lock()
	key := keyOf(c)
	delete(w.owed, key)
	o, known := w.disconnected[key]
	if !known {
		o.since = now
	}
	o.last = now
	o.attempts++
	o.reason = err.Error()
	w.disconnected[key] = o
	w.mu.Unlock()
	if !deferLog {
		w.logRetry(c, now)
	}
}

func (w *loop) reconnected(log *slog.Logger, c remote.Credential, now time.Time) {
	w.mu.Lock()
	key := keyOf(c)
	o, known := w.disconnected[key]
	delete(w.disconnected, key)
	w.mu.Unlock()
	if known {
		log.Info("renewal confirmed again", "disconnected_for", now.Sub(o.since))
	}
}

func (w *loop) markLost(log *slog.Logger, c remote.Credential, reason string) bool {
	c.Lost, c.LostReason = true, reason
	log.Warn("lease lost", "reason", reason)
	if err := remote.WriteCredential(w.o.Home, c); err != nil {
		log.Error("credential write failed; agent stop is deferred", "error", err)
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	key := keyOf(c)
	delete(w.owed, key)
	w.lostMarks[key] = struct{}{}
	return true
}
