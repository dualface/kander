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
)

// renewConcurrency is the most renewals in flight at once. The server
// serializes the renewals of one project, so a higher cap would only turn
// server queueing into client timeouts.
const renewConcurrency = 8

// credentialKey is the identity of one credential. An execution that
// coordinates its own group holds a task credential and a group credential
// under one execution ID, so the execution ID alone is not an identity.
type credentialKey struct{ ServerURL, ProjectID, ResourceKind, TaskID, ExecutionID string }

func keyOf(c remote.Credential) credentialKey {
	return credentialKey{c.ServerURL, c.ProjectID, c.ResourceKind, c.TaskID, c.ExecutionID}
}

// renewInterval is the interval at which the server expects the credential to
// be renewed.
func renewInterval(c remote.Credential) time.Duration {
	if interval := c.RenewInterval.Std(); interval > 0 {
		return interval
	}
	return 15 * time.Second
}

func (w *loop) credentialLog(c remote.Credential) *slog.Logger {
	return w.o.Logger.With("project", c.ProjectID, "task", c.TaskID, "generation", c.Generation, "execution", c.ExecutionID)
}

// renewals is the running renewal loop.
type renewals struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// startRenewals starts the renewal loop; it does nothing while the loop runs.
// The first batch runs at once, the next ones every tick.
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

// stopRenewals cancels the renewal loop and waits until it has exited. A
// renewal in flight is cancelled with it and is not counted as an outage.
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

// renewRound renews every due credential, at most renewConcurrency at a time,
// and returns when all of them are done.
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

// renewBounded calls renew for every credential, at most renewConcurrency at a
// time, and returns when the calls are done. It stops dispatching when it sees
// that ctx ended; a call may still start with an ended context when a slot was
// free at the same moment, so renew checks the context itself.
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

// renewDue reports whether the credential is due: its last renewal is one
// renewal interval old, and a failed attempt was not made within that interval.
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

// renewOne renews one credential and acts on the answer of the server. Only
// the answer of the server ends an execution.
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
	var renewal api.Renewal
	if c.ResourceKind == "integration" {
		renewal, err = project.RenewIntegration(callCtx, c.TaskID, *c.Claim())
	} else if c.ResourceKind == "group" {
		renewal, err = project.RenewGroup(callCtx, c.TaskID, *c.Claim())
	} else {
		renewal, err = project.Renew(callCtx, c.TaskID, *c.Claim())
	}
	if err != nil && ctx.Err() != nil {
		// The renewal loop was stopped: the call was cancelled, not refused.
		return
	}
	result.kind = renewalAnswered
	if client.IsUnreachable(err) {
		result.kind, result.err = renewalTransport, err
	} else {
		w.serverAnswered(c.ServerURL, w.o.Now())
	}
	switch {
	case err == nil:
		w.reconnected(log, c, now)
		c.RenewedAt = now
		if err := remote.WriteCredential(w.o.Home, c); err != nil && !errors.Is(err, remote.ErrCredentialReleased) {
			log.Error("credential write failed", "error", err)
		}
		w.mu.Lock()
		w.owed[keyOf(c)] = struct{}{}
		w.mu.Unlock()
		w.notePolicy(c, renewal)
	case api.IsCode(err, api.CodeTakenOver):
		// A newer generation took the lease over: this execution may never
		// write again.
		w.markLost(log, c, err.Error())
	case api.IsCode(err, api.CodeLeaseInvalid) || api.IsCode(err, api.CodeHeldByOther) || api.IsCode(err, api.CodeNotFound) || c.ResourceKind == "integration" && api.IsCode(err, api.CodeRevisionConflict):
		// A released claim is a normal end; a lost or replaced one ends this
		// execution. Only the server's own view decides: a lease refusal while
		// the view still shows this generation active or lapsed proves
		// nothing. An integration revision conflict is decisive by itself: the
		// members its claim froze changed under an unchanged lease.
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
		switch {
		case lookupErr != nil && !api.IsCode(lookupErr, api.CodeNotFound):
			// The refusal cannot be read against the server's view yet.
			w.retry(c, now, errors.Join(err, lookupErr), false)
		case claim != nil && claim.Generation == c.Generation && claim.Status == api.ClaimReleased:
			// The owed work goes first: a log call can block, and the work loop
			// must not start a step for a claim the server released.
			w.withdrawWork(c)
			log.Info("claim released; credential removed")
			if err := remote.RemoveCredential(w.o.Home, c); err != nil {
				log.Error("credential removal failed", "error", err)
			}
		case claim != nil && claim.Generation == c.Generation && api.ClaimStands(claim.Status) && !api.IsCode(err, api.CodeRevisionConflict):
			// The refusal proves nothing while the server's view still shows
			// this generation, so it is retried every renewal interval like an
			// outage; without a disconnect record it would be retried every tick.
			// The wait starts at the refusal, not at the start of the call.
			w.retry(c, w.o.Now(), fmt.Errorf("%w; the server still shows generation %d %s", err, claim.Generation, claim.Status), false)
		default:
			w.markLost(log, c, err.Error())
		}
	default:
		// The server is unreachable or failing. Only the server decides the
		// lease: a lapsed lease is renewed when the server is back, and only a
		// takeover ends this execution, so the agent keeps working.
		w.retry(c, now, err, client.IsUnreachable(err))
	}
	return
}

// withdrawWork cancels the work step a credential is owed. A renewal that the
// server did not confirm, or the release of the claim, supersedes the earlier
// confirmation: a work step still waiting behind a slow one must not run for it.
func (w *loop) withdrawWork(c remote.Credential) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.owed, keyOf(c))
}

// retry records a renewal that did not reach a decision of the server; the
// next attempt waits one renewal interval, and the work owed from an earlier
// confirmation is withdrawn. It never marks the credential lost or stops the
// agent.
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
	// Transport failures are logged only after the whole round is classified.
	if !deferLog {
		w.logRetry(c, now)
	}
}

// reconnected logs the first confirmed renewal after failed ones.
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

// markLost records on the credential that its lease is lost and leaves the
// agent to the work loop. It reports whether the mark was saved: when the write
// fails the credential stays unmarked, and the next renewal gets the same
// answer from the server.
func (w *loop) markLost(log *slog.Logger, c remote.Credential, reason string) bool {
	c.Lost, c.LostReason = true, reason
	log.Warn("lease lost", "reason", reason)
	if err := remote.WriteCredential(w.o.Home, c); err != nil {
		log.Error("credential write failed; agent stop is deferred", "error", err)
		return false
	}
	// One lock covers both maps: a work step that finds the owed entry gone
	// is sure the mark is already there.
	w.mu.Lock()
	defer w.mu.Unlock()
	key := keyOf(c)
	delete(w.owed, key)
	w.lostMarks[key] = struct{}{}
	return true
}
