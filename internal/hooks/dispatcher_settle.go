package hooks

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

var errStaleTailSync = errors.New("hook definitions changed during stream head query")

const (
	settlementRetryInitial = 50 * time.Millisecond
	settlementRetryMax     = 2 * time.Second

	tailSyncRetryInitial = 50 * time.Millisecond
	tailSyncRetryMax     = 5 * time.Second
)

type deliverySettlementKind int

const (
	settlementSucceeded deliverySettlementKind = iota
	settlementRetry
	settlementDead
	settlementRelease
)

type pendingSettlement struct {
	deliveryID  int64
	hookName    string
	mode        string
	kind        deliverySettlementKind
	nextAttempt time.Time
	statusCode  int
	lastErr     string
}

type pendingSettlementEntry struct {
	settlement  pendingSettlement
	nextRetryAt time.Time
	attempts    int
}

func (d *Dispatcher) settleDelivery(s pendingSettlement) {
	persistCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := d.applySettlement(persistCtx, s)
	if err == nil || errors.Is(err, ErrStoreClosed) {
		return
	}

	d.logger.Warn("persist hook delivery settlement failed; queuing retry without re-executing delivery",
		"delivery_id", s.deliveryID,
		"hook", s.hookName,
		"error", err,
	)
	d.stateMu.Lock()
	d.pendingSettlements[s.deliveryID] = pendingSettlementEntry{
		settlement:  s,
		nextRetryAt: d.now().UTC().Add(settlementRetryInitial),
		attempts:    1,
	}
	d.stateMu.Unlock()
	if !d.shuttingDown.Load() {
		d.Wake()
	}
}

func (d *Dispatcher) flushPendingSettlements(ctx context.Context, force bool) {
	now := d.now().UTC()
	d.stateMu.Lock()
	if len(d.pendingSettlements) == 0 {
		d.stateMu.Unlock()
		return
	}
	var due []pendingSettlementEntry
	for _, entry := range d.pendingSettlements {
		if force || !entry.nextRetryAt.After(now) {
			due = append(due, entry)
		}
	}
	d.stateMu.Unlock()
	if len(due) == 0 {
		return
	}

	slices.SortFunc(due, func(a, b pendingSettlementEntry) int {
		if a.settlement.deliveryID < b.settlement.deliveryID {
			return -1
		}
		if a.settlement.deliveryID > b.settlement.deliveryID {
			return 1
		}
		return 0
	})

	for _, entry := range due {
		if ctx.Err() != nil && !force {
			return
		}
		persistCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := d.applySettlement(persistCtx, entry.settlement)
		cancel()

		if err == nil {
			d.stateMu.Lock()
			delete(d.pendingSettlements, entry.settlement.deliveryID)
			d.stateMu.Unlock()
			continue
		}
		if errors.Is(err, ErrStoreClosed) {
			d.stateMu.Lock()
			delete(d.pendingSettlements, entry.settlement.deliveryID)
			d.stateMu.Unlock()
			return
		}

		nextAttempts := entry.attempts + 1
		shift := min(nextAttempts-1, 6)
		backoff := min(settlementRetryInitial<<shift, settlementRetryMax)
		d.logger.Warn("retry hook delivery settlement failed",
			"delivery_id", entry.settlement.deliveryID,
			"hook", entry.settlement.hookName,
			"attempt", nextAttempts,
			"error", err,
		)
		d.stateMu.Lock()
		if cur, ok := d.pendingSettlements[entry.settlement.deliveryID]; ok {
			cur.attempts = nextAttempts
			cur.nextRetryAt = d.now().UTC().Add(backoff)
			d.pendingSettlements[entry.settlement.deliveryID] = cur
		}
		d.stateMu.Unlock()
	}
}

func (d *Dispatcher) applySettlement(ctx context.Context, s pendingSettlement) error {
	switch s.kind {
	case settlementSucceeded:
		return d.store.MarkSucceeded(ctx, s.deliveryID, s.statusCode)
	case settlementRetry:
		// Serialize retry persistence against Reload's mode-mismatch cleanup so
		// an in-flight old-mode failure either lands before Reload cleans it up
		// or observes the swapped mode here and settles directly to dead.
		d.defMu.RLock()
		defer d.defMu.RUnlock()
		if reason, mismatched := d.modeMismatchReasonFor(s.hookName, s.mode); mismatched {
			return d.store.MarkDead(ctx, s.deliveryID, s.statusCode, reason)
		}
		return d.store.MarkRetry(ctx, s.deliveryID, s.nextAttempt, s.statusCode, s.lastErr)
	case settlementRelease:
		return d.store.ReleaseClaimed(ctx, s.deliveryID)
	default:
		return d.store.MarkDead(ctx, s.deliveryID, s.statusCode, s.lastErr)
	}
}

func (d *Dispatcher) requestTailSync(immediate bool) {
	if d.streamHeads == nil {
		return
	}
	d.stateMu.Lock()
	if immediate {
		d.tailSyncPending = true
		d.tailSyncAttempts = 0
		d.tailSyncNextRetryAt = time.Time{}
		if d.tailSyncInFlight {
			d.tailSyncDirty = true
		}
	} else if !d.tailSyncPending {
		d.tailSyncPending = true
		d.tailSyncNextRetryAt = time.Time{}
		if d.tailSyncInFlight {
			d.tailSyncDirty = true
		}
	}
	d.stateMu.Unlock()
	if !d.shuttingDown.Load() {
		d.Wake()
	}
}

func (d *Dispatcher) maybeLaunchTailSync(claimCtx context.Context) {
	if d.streamHeads == nil || claimCtx.Err() != nil {
		return
	}
	now := d.now().UTC()
	d.stateMu.Lock()
	if !d.tailSyncPending || d.tailSyncInFlight {
		d.stateMu.Unlock()
		return
	}
	if !d.tailSyncNextRetryAt.IsZero() && d.tailSyncNextRetryAt.After(now) {
		d.stateMu.Unlock()
		return
	}
	d.tailSyncInFlight = true
	d.tailSyncDirty = false
	d.stateMu.Unlock()

	d.tailSyncWG.Go(func() {
		d.runTailSyncPass(claimCtx)
	})
}

func (d *Dispatcher) runTailSyncPass(claimCtx context.Context) {
	syncCtx, cancel := context.WithTimeout(claimCtx, d.streamHeadTimeout)
	err := d.syncTailCursors(syncCtx)
	cancel()

	d.stateMu.Lock()
	d.tailSyncInFlight = false
	if claimCtx.Err() != nil || errors.Is(err, ErrStoreClosed) {
		d.stateMu.Unlock()
		return
	}
	if errors.Is(err, errStaleTailSync) {
		// Definitions changed while StreamHeads was in flight: discard the
		// stale head snapshot without writing cursors and immediately re-run.
		d.tailSyncPending = true
		d.tailSyncAttempts = 0
		d.tailSyncNextRetryAt = time.Time{}
		d.tailSyncDirty = false
	} else if err != nil {
		d.tailSyncPending = true
		d.tailSyncAttempts++
		shift := min(d.tailSyncAttempts-1, 7)
		backoff := min(tailSyncRetryInitial<<shift, tailSyncRetryMax)
		d.tailSyncNextRetryAt = d.now().UTC().Add(backoff)
		d.tailSyncDirty = false
	} else if d.tailSyncDirty {
		d.tailSyncPending = true
		d.tailSyncAttempts = 0
		d.tailSyncNextRetryAt = time.Time{}
		d.tailSyncDirty = false
	} else {
		d.tailSyncPending = false
		d.tailSyncAttempts = 0
		d.tailSyncNextRetryAt = time.Time{}
	}
	d.stateMu.Unlock()

	if !d.shuttingDown.Load() {
		d.Wake()
	}
}

func (d *Dispatcher) syncTailCursors(ctx context.Context) error {
	if d.streamHeads == nil {
		return nil
	}
	snapHookVersions := d.registry.ActiveEnabledVersions()
	if len(snapHookVersions) == 0 {
		return nil
	}
	heads, err := d.streamHeads(ctx)
	if err != nil {
		if !errors.Is(err, context.Canceled) && !errors.Is(err, ErrStoreClosed) {
			d.logger.Warn("query stream heads for hook tail cursor initialization failed", "error", err)
		}
		return err
	}

	d.defMu.RLock()
	defer d.defMu.RUnlock()

	curHookVersions := d.registry.ActiveEnabledVersions()
	var eligible []string
	needResync := false
	for name, curVer := range curHookVersions {
		if snapVer, ok := snapHookVersions[name]; ok && snapVer == curVer {
			eligible = append(eligible, name)
		} else {
			needResync = true
		}
	}
	slices.Sort(eligible)

	var firstErr error
	for _, h := range heads {
		if strings.TrimSpace(h.Epoch) == "" {
			continue
		}
		serverKey := NormalizeServerKey(h.ServerKey)
		for _, hookName := range eligible {
			if _, _, err := d.store.EnsureCursorTail(ctx, serverKey, hookName, h.Epoch, h.HeadSeq); err != nil {
				if !errors.Is(err, context.Canceled) && !errors.Is(err, ErrStoreClosed) {
					d.logger.Warn("initialize hook tail cursor failed", "server_key", serverKey, "hook", hookName, "error", err)
				}
				if firstErr == nil {
					firstErr = err
				}
			}
		}
	}
	if firstErr != nil {
		return firstErr
	}
	if needResync {
		return errStaleTailSync
	}
	return nil
}

func (d *Dispatcher) releaseClaimedDeliveries(claimed []Delivery) {
	for _, del := range claimed {
		d.settleDelivery(pendingSettlement{
			deliveryID: del.ID,
			hookName:   del.HookName,
			kind:       settlementRelease,
		})
	}
}

func (d *Dispatcher) dispatchClaimed(deliveryCtx context.Context, claimed []Delivery, defByName map[string]Definition, snapVer uint64) {
	for _, del := range claimed {
		def, ok := defByName[del.HookName]
		if !ok {
			if d.registry.Version() != snapVer {
				d.settleDelivery(pendingSettlement{
					deliveryID: del.ID,
					hookName:   del.HookName,
					kind:       settlementRelease,
				})
			} else {
				d.settleDelivery(pendingSettlement{
					deliveryID: del.ID,
					hookName:   del.HookName,
					kind:       settlementDead,
					lastErr:    "hook definition is no longer active",
				})
			}
			continue
		}
		if del.Mode != "" && del.Mode != def.Mode {
			if d.registry.Version() != snapVer {
				d.settleDelivery(pendingSettlement{
					deliveryID: del.ID,
					hookName:   del.HookName,
					kind:       settlementRelease,
				})
			} else {
				d.settleDelivery(pendingSettlement{
					deliveryID: del.ID,
					hookName:   del.HookName,
					kind:       settlementDead,
					lastErr:    fmt.Sprintf("hook mode changed from %q to %q since enqueue", del.Mode, def.Mode),
				})
			}
			continue
		}
		d.stateMu.Lock()
		d.inFlightTotal++
		d.inFlightByHook[del.HookName]++
		d.stateMu.Unlock()

		d.workerWG.Go(func() {
			defer func() {
				d.stateMu.Lock()
				d.inFlightTotal--
				d.inFlightByHook[del.HookName]--
				if d.inFlightByHook[del.HookName] <= 0 {
					delete(d.inFlightByHook, del.HookName)
				}
				d.stateMu.Unlock()
				if !d.shuttingDown.Load() {
					d.Wake()
				}
			}()
			d.executeDelivery(deliveryCtx, def, del)
		})
	}
}

func (d *Dispatcher) modeMismatchReasonFor(hookName, mode string) (string, bool) {
	if mode == "" {
		return "", false
	}
	curDef, ok := d.registry.Lookup(hookName)
	if !ok || curDef.Mode == mode {
		return "", false
	}
	return fmt.Sprintf("hook mode changed from %q to %q since enqueue", mode, curDef.Mode), true
}

func (d *Dispatcher) syncedModeVersion() uint64 {
	return d.lastModeSyncVer.Load()
}

func (d *Dispatcher) failMismatchedModeDeliveries(ctx context.Context) bool {
	d.defMu.Lock()
	defer d.defMu.Unlock()
	return d.failMismatchedModeDeliveriesLocked(ctx)
}

func (d *Dispatcher) failMismatchedModeDeliveriesLocked(ctx context.Context) bool {
	defs, ver := d.registry.ActiveSnapshot()
	if len(defs) == 0 {
		if d.registry.Version() == ver {
			d.lastModeSyncVer.Store(ver)
		}
		return true
	}
	activeModes := make(map[string]string, len(defs))
	for _, def := range defs {
		activeModes[def.Name] = def.Mode
	}
	if d.beforeModeCleanupHook != nil {
		d.beforeModeCleanupHook()
	}
	stopped, err := d.store.FailMismatchedModeDeliveries(ctx, activeModes)
	if err != nil {
		if !errors.Is(err, context.Canceled) && !errors.Is(err, ErrStoreClosed) {
			d.logger.Warn("stop mode-mismatched hook deliveries failed", "error", err)
		}
		return false
	}
	if d.registry.Version() == ver {
		d.lastModeSyncVer.Store(ver)
	}
	if stopped > 0 {
		d.logger.Warn("marked queued hook deliveries dead after hook mode change", "count", stopped)
	}
	return true
}
