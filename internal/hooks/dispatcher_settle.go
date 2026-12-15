package hooks

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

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
	if err != nil {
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
	heads, err := d.streamHeads(ctx)
	if err != nil {
		if !errors.Is(err, context.Canceled) && !errors.Is(err, ErrStoreClosed) {
			d.logger.Warn("query stream heads for hook tail cursor initialization failed", "error", err)
		}
		return err
	}
	var firstErr error
	for _, h := range heads {
		if strings.TrimSpace(h.Epoch) == "" {
			continue
		}
		if err := d.EnsureTail(ctx, h.ServerKey, h.Epoch, h.HeadSeq); err != nil {
			if !errors.Is(err, context.Canceled) && !errors.Is(err, ErrStoreClosed) {
				d.logger.Warn("initialize hook tail cursor failed", "server_key", h.ServerKey, "error", err)
			}
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

func (d *Dispatcher) syncedModeVersion() uint64 {
	d.modeSyncMu.Lock()
	defer d.modeSyncMu.Unlock()
	return d.lastModeSyncVer
}

func (d *Dispatcher) failMismatchedModeDeliveries(ctx context.Context) {
	d.modeSyncMu.Lock()
	defer d.modeSyncMu.Unlock()

	defs, ver := d.registry.ActiveSnapshot()
	if len(defs) == 0 {
		if d.registry.Version() == ver {
			d.lastModeSyncVer = ver
		}
		return
	}
	activeModes := make(map[string]string, len(defs))
	for _, def := range defs {
		activeModes[def.Name] = def.Mode
	}
	stopped, err := d.store.FailMismatchedModeDeliveries(ctx, activeModes)
	if err != nil {
		if !errors.Is(err, context.Canceled) && !errors.Is(err, ErrStoreClosed) {
			d.logger.Warn("stop mode-mismatched hook deliveries failed", "error", err)
		}
		return
	}
	if d.registry.Version() == ver {
		d.lastModeSyncVer = ver
	}
	if stopped > 0 {
		d.logger.Warn("marked queued hook deliveries dead after hook mode change", "count", stopped)
	}
}
