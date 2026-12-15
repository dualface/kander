package hooks

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dualface/kander/v2/api"
)

const (
	// DefaultMaxConcurrentDeliveries is the default global concurrency semaphore
	// across all hooks managed by one Dispatcher.
	DefaultMaxConcurrentDeliveries = 16
	// DefaultRescanInterval is how often Dispatcher rescans the hooks directory.
	DefaultRescanInterval = 5 * time.Second
	// DefaultPruneInterval is how often Dispatcher runs dispatch.sqlite pruning.
	DefaultPruneInterval = 15 * time.Minute
	// DefaultPollInterval is the fallback polling interval for due retry_wait rows.
	DefaultPollInterval = 1 * time.Second
	// DefaultStreamHeadTimeout bounds each asynchronous StreamHeads tail-sync call.
	DefaultStreamHeadTimeout = 5 * time.Second

	maxClaimSnapshotRetries = 3
)

// StreamHead identifies the authoritative head sequence of one event stream so
// newly hot-loaded hooks initialize their cursors at head_seq instead of
// consuming pre-existing catch-up backlog.
type StreamHead struct {
	ServerKey string
	Epoch     string
	HeadSeq   uint64
}

// ProjectRootResolver maps (serverKey, projectID, projectName) to a local
// repository checkout root for worker hooks using exec.cwd == "project".
type ProjectRootResolver func(serverKey, projectID, projectName string) string

// DispatcherOptions configures a Dispatcher instance.
type DispatcherOptions struct {
	Store                   *Store
	Registry                *Registry
	Webhook                 *WebhookDriver
	Exec                    *ExecDriver
	MaxConcurrentDeliveries int
	RescanInterval          time.Duration
	PruneInterval           time.Duration
	PollInterval            time.Duration
	PruneOptions            PruneOptions
	ProjectRoot             ProjectRootResolver
	ServerURL               func(serverKey string) string
	StreamHeads             func(ctx context.Context) ([]StreamHead, error)
	StreamHeadTimeout       time.Duration
	Logger                  *slog.Logger
	Now                     func() time.Time
	JitterSource            func() float64
	CloseStoreOnShutdown    bool
}

// Dispatcher coordinates hook definition hot-reloading, event matching and
// ingestion, bounded concurrent delivery with per-hook ordering, jittered
// exponential backoff, periodic ledger pruning, and graceful drain on shutdown.
type Dispatcher struct {
	store                *Store
	registry             *Registry
	webhook              *WebhookDriver
	exec                 *ExecDriver
	maxConcurrent        int
	rescanInterval       time.Duration
	pruneInterval        time.Duration
	pollInterval         time.Duration
	pruneOpts            PruneOptions
	projectRoot          ProjectRootResolver
	serverURL            func(string) string
	streamHeads          func(context.Context) ([]StreamHead, error)
	streamHeadTimeout    time.Duration
	logger               *slog.Logger
	now                  func() time.Time
	jitter               func() float64
	closeStoreOnShutdown bool

	wakeCh chan struct{}

	lifecycleMu    sync.Mutex
	started        bool
	stopped        bool
	claimCancel    context.CancelFunc
	deliveryCancel context.CancelFunc
	loopWG         sync.WaitGroup
	workerWG       sync.WaitGroup
	tailSyncWG     sync.WaitGroup

	modeSyncMu      sync.Mutex
	lastModeSyncVer uint64

	stateMu             sync.Mutex
	inFlightTotal       int
	inFlightByHook      map[string]int
	pendingSettlements  map[int64]pendingSettlementEntry
	tailSyncPending     bool
	tailSyncInFlight    bool
	tailSyncDirty       bool
	tailSyncNextRetryAt time.Time
	tailSyncAttempts    int
	shuttingDown        atomic.Bool

	beforeClaimHook func() // test-only interleaving seam before ClaimDue
}

// NewDispatcher validates opts, performs an initial hook registry load, and
// constructs a Dispatcher ready for Start.
func NewDispatcher(opts DispatcherOptions) (*Dispatcher, error) {
	if opts.Store == nil {
		return nil, errors.New("hooks: Dispatcher requires a non-nil Store")
	}
	if opts.Registry == nil {
		return nil, errors.New("hooks: Dispatcher requires a non-nil Registry")
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	webhook := opts.Webhook
	if webhook == nil {
		webhook = NewWebhookDriver(WebhookDriverOptions{Now: now})
	}
	execDriver := opts.Exec
	if execDriver == nil {
		execDriver = NewExecDriver(ExecDriverOptions{Now: now})
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	jitter := opts.JitterSource
	if jitter == nil {
		jitter = func() float64 {
			return rand.Float64()*2 - 1 // uniform in [-1, 1]
		}
	}

	d := &Dispatcher{
		store:                opts.Store,
		registry:             opts.Registry,
		webhook:              webhook,
		exec:                 execDriver,
		maxConcurrent:        cmp.Or(opts.MaxConcurrentDeliveries, DefaultMaxConcurrentDeliveries),
		rescanInterval:       cmp.Or(opts.RescanInterval, DefaultRescanInterval),
		pruneInterval:        cmp.Or(opts.PruneInterval, DefaultPruneInterval),
		pollInterval:         cmp.Or(opts.PollInterval, DefaultPollInterval),
		pruneOpts:            opts.PruneOptions,
		projectRoot:          opts.ProjectRoot,
		serverURL:            opts.ServerURL,
		streamHeads:          opts.StreamHeads,
		streamHeadTimeout:    cmp.Or(opts.StreamHeadTimeout, DefaultStreamHeadTimeout),
		logger:               logger,
		now:                  now,
		jitter:               jitter,
		closeStoreOnShutdown: opts.CloseStoreOnShutdown,
		wakeCh:               make(chan struct{}, 1),
		inFlightByHook:       make(map[string]int),
		pendingSettlements:   make(map[int64]pendingSettlementEntry),
	}
	d.registry.Load()
	return d, nil
}

// Store returns the underlying persistent delivery Store.
func (d *Dispatcher) Store() *Store {
	return d.store
}

// Registry returns the hook definition Registry.
func (d *Dispatcher) Registry() *Registry {
	return d.registry
}

// Start runs crash recovery on dispatch.sqlite and launches the background
// scheduling loop. Calling Start more than once returns nil without launching
// duplicate loops.
func (d *Dispatcher) Start(ctx context.Context) error {
	d.lifecycleMu.Lock()
	defer d.lifecycleMu.Unlock()
	if d.stopped {
		return errors.New("hooks: dispatcher already shut down")
	}
	if d.started {
		return nil
	}

	dead, retry, err := d.store.RecoverInterrupted(ctx)
	if err != nil {
		return fmt.Errorf("recover interrupted hook deliveries: %w", err)
	}
	if dead > 0 || retry > 0 {
		d.logger.Warn("recovered interrupted hook deliveries on startup",
			"marked_dead", dead,
			"marked_retry_wait", retry,
		)
	}
	d.failMismatchedModeDeliveries(ctx)
	d.requestTailSync(true)

	claimCtx, claimCancel := context.WithCancel(ctx)
	deliveryCtx, deliveryCancel := context.WithCancel(context.Background())
	d.claimCancel = claimCancel
	d.deliveryCancel = deliveryCancel
	d.started = true

	d.loopWG.Go(func() {
		d.loop(claimCtx, deliveryCtx)
	})
	d.Wake()
	return nil
}

// Shutdown stops claiming new deliveries, waits for all in-flight deliveries
// to drain cleanly (canceling in-flight executions if ctx expires first),
// closes idle webhook connections, and optionally closes dispatch.sqlite.
func (d *Dispatcher) Shutdown(ctx context.Context) error {
	d.lifecycleMu.Lock()
	if d.stopped {
		d.lifecycleMu.Unlock()
		return nil
	}
	d.stopped = true
	d.shuttingDown.Store(true)
	started := d.started
	claimCancel := d.claimCancel
	deliveryCancel := d.deliveryCancel
	d.lifecycleMu.Unlock()

	if claimCancel != nil {
		claimCancel()
	}
	if started {
		d.loopWG.Wait()

		workersDone := make(chan struct{})
		go func() {
			d.workerWG.Wait()
			close(workersDone)
		}()

		select {
		case <-workersDone:
		case <-ctx.Done():
			if deliveryCancel != nil {
				deliveryCancel()
			}
			<-workersDone
		}

		tailDone := make(chan struct{})
		go func() {
			d.tailSyncWG.Wait()
			close(tailDone)
		}()
		select {
		case <-tailDone:
		case <-ctx.Done():
		}
	}
	if deliveryCancel != nil {
		deliveryCancel()
	}

	// Best-effort final flush of any pending settlements whose earlier SQLite
	// write failed transiently before closing the store.
	flushCtx := ctx
	if flushCtx == nil || flushCtx.Err() != nil {
		var cancel context.CancelFunc
		flushCtx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
	}
	d.flushPendingSettlements(flushCtx, true)

	d.webhook.CloseIdleConnections()
	if d.closeStoreOnShutdown {
		return d.store.Close()
	}
	return nil
}

// Wake signals the scheduling loop to inspect due deliveries immediately.
func (d *Dispatcher) Wake() {
	select {
	case d.wakeCh <- struct{}{}:
	default:
	}
}

// EnsureTail initializes cursors at (epoch, headSeq) for any currently active
// enabled hook that does not yet have a cursor for serverKey.
func (d *Dispatcher) EnsureTail(ctx context.Context, serverKey, epoch string, headSeq uint64) error {
	serverKey = NormalizeServerKey(serverKey)
	for _, def := range d.registry.Active() {
		if !def.IsEnabled() {
			continue
		}
		if _, _, err := d.store.EnsureCursorTail(ctx, serverKey, def.Name, epoch, headSeq); err != nil {
			return err
		}
	}
	return nil
}

// Ingest matches events against currently active enabled hooks that already
// have an initialized tail cursor for serverKey, idempotently persists matching
// deliveries and cursor advances in one transaction, and wakes the scheduler
// when new rows were enqueued. Hooks without a cursor are skipped until
// EnsureTail (or StreamHeads) initializes them at head_seq so hot-loaded hooks
// never consume pre-existing catch-up backlog.
func (d *Dispatcher) Ingest(ctx context.Context, serverKey, epoch string, events []api.Event) (int, error) {
	if len(events) == 0 {
		return 0, nil
	}
	serverKey = NormalizeServerKey(serverKey)
	defs := d.registry.Active()
	if len(defs) == 0 {
		return 0, nil
	}

	existingCursors, err := d.store.ListCursors(ctx, serverKey)
	if err != nil {
		return 0, err
	}
	cursorByHook := make(map[string]Cursor, len(existingCursors))
	for _, c := range existingCursors {
		cursorByHook[c.HookName] = c
	}

	var maxSeq uint64
	for _, ev := range events {
		if ev.Seq > maxSeq {
			maxSeq = ev.Seq
		}
	}

	cursorUpdates := make(map[string]uint64, len(defs))
	var entries []IngestEntry
	sawUninitialized := false
	for _, def := range defs {
		if !def.IsEnabled() {
			continue
		}
		cur, hasCur := cursorByHook[def.Name]
		if !hasCur {
			// Require explicit tail initialization before matching any batch so
			// a hook hot-loaded during backlog catch-up never receives old events.
			sawUninitialized = true
			continue
		}
		hookMaxSeq := maxSeq
		if cur.Epoch == epoch && cur.LastSeq > hookMaxSeq {
			hookMaxSeq = cur.LastSeq
		}
		cursorUpdates[def.Name] = hookMaxSeq

		for _, ev := range events {
			if cur.Epoch == epoch && ev.Seq <= cur.LastSeq {
				continue
			}
			if ok, _ := Matches(def, serverKey, ev); ok {
				entries = append(entries, IngestEntry{
					HookName:    def.Name,
					Mode:        def.Mode,
					Event:       ev,
					MaxAttempts: def.EffectiveMaxAttempts(),
				})
			}
		}
	}

	if sawUninitialized {
		d.requestTailSync(false)
	}

	if len(cursorUpdates) == 0 && len(entries) == 0 {
		return 0, nil
	}

	inserted, err := d.store.IngestBatch(ctx, serverKey, epoch, cursorUpdates, entries)
	if err != nil {
		return 0, err
	}
	if inserted > 0 {
		d.Wake()
	}
	return inserted, nil
}

// HandleReset logs a cursor-reset warning and advances all active enabled hook
// cursors for serverKey to (newEpoch, newSeq), recording reset_count and
// last_reset_at in dispatch.sqlite.
func (d *Dispatcher) HandleReset(ctx context.Context, serverKey, newEpoch string, newSeq uint64) error {
	serverKey = NormalizeServerKey(serverKey)
	d.logger.Warn("event stream cursor reset; advancing hook cursors",
		"server_key", serverKey,
		"epoch", newEpoch,
		"seq", newSeq,
	)
	for _, def := range d.registry.Active() {
		if !def.IsEnabled() {
			continue
		}
		if _, err := d.store.RecordCursorReset(ctx, serverKey, def.Name, newEpoch, newSeq); err != nil {
			return err
		}
	}
	return nil
}

// MinPinnedSeq returns the minimum last_seq across currently enabled active
// hooks for (serverKey, epoch) updated within pinMaxAge of now (default 7d).
func (d *Dispatcher) MinPinnedSeq(ctx context.Context, serverKey, epoch string, now time.Time, pinMaxAge time.Duration) (uint64, error) {
	defs := d.registry.Active()
	enabled := make([]string, 0, len(defs))
	for _, def := range defs {
		if def.IsEnabled() {
			enabled = append(enabled, def.Name)
		}
	}
	return d.store.MinPinnedSeq(ctx, serverKey, epoch, enabled, now, pinMaxAge)
}

// Reload forces an immediate full reload of the hooks directory, stops queued
// deliveries incompatible with changed hook modes, schedules asynchronous tail
// cursor initialization for newly added hooks when StreamHeads is configured,
// wakes the scheduler, and returns (loadedCount, failedCount, reports).
func (d *Dispatcher) Reload() (loaded int, failed int, reports []LoadReport) {
	reports = d.registry.Load()
	for _, rep := range reports {
		if rep.Active && rep.Err == nil {
			loaded++
		} else if rep.Err != nil {
			failed++
		}
	}
	opCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	d.failMismatchedModeDeliveries(opCtx)
	d.requestTailSync(true)
	d.Wake()
	return loaded, failed, reports
}

// Requeue resets matching deliveries back to pending and wakes the scheduler.
func (d *Dispatcher) Requeue(ctx context.Context, req RequeueRequest) ([]int64, error) {
	ids, err := d.store.RequeueDeliveries(ctx, req)
	if err != nil {
		return nil, err
	}
	if len(ids) > 0 {
		d.Wake()
	}
	return ids, nil
}

// HookSummaries builds secret-free ServerHookSummary rows combining Registry
// load reports with dispatch.sqlite cursors and delivery counts.
func (d *Dispatcher) HookSummaries(ctx context.Context, serverKey, headEpoch string, headSeq uint64) ([]api.ServerHookSummary, error) {
	serverKey = NormalizeServerKey(serverKey)
	reports := d.registry.Reports()
	cursors, err := d.store.ListCursors(ctx, serverKey)
	if err != nil {
		return nil, err
	}
	counts, err := d.store.CountDeliveriesByHook(ctx, serverKey)
	if err != nil {
		return nil, err
	}
	cursorByHook := make(map[string]Cursor, len(cursors))
	for _, c := range cursors {
		cursorByHook[c.HookName] = c
	}

	summaries := make([]api.ServerHookSummary, 0, len(reports))
	for _, rep := range reports {
		summary := api.ServerHookSummary{
			Name:        rep.Name,
			DisplayName: rep.DisplayName,
			Path:        rep.Path,
			Mode:        rep.Mode,
			Enabled:     rep.Enabled,
			Active:      rep.Active,
		}
		if rep.Err != nil {
			summary.Error = rep.Err.Error()
		}
		if rep.Def != nil {
			summary.Events = append([]string(nil), rep.Def.Match.Events...)
			summary.Projects = append([]string(nil), rep.Def.Match.Projects...)
			summary.Concurrency = rep.Def.EffectiveConcurrency()
			summary.MaxHop = rep.Def.EffectiveMaxHop()
			summary.IgnoreSelf = rep.Def.IsIgnoreSelf()
		}
		if cur, ok := cursorByHook[rep.Name]; ok {
			summary.Epoch = cur.Epoch
			summary.LastSeq = cur.LastSeq
			summary.ResetCount = cur.ResetCount
			summary.LastResetAt = cur.LastResetAt
			if headEpoch != "" && cur.Epoch == headEpoch && headSeq > cur.LastSeq {
				summary.Lag = headSeq - cur.LastSeq
			}
		}
		if cnt, ok := counts[rep.Name]; ok {
			summary.PendingCount = cnt.Pending
			summary.RetryWaitCount = cnt.RetryWait
			summary.DeadCount = cnt.Dead
		}
		summaries = append(summaries, summary)
	}
	return summaries, nil
}

// ComputeBackoff calculates initial * 2^(attempt-1) capped at maxBackoff with
// ±20% jitter (where jitter is in [-1, 1]). If retryAfter > 0, it acts as a
// floor capped at maxBackoff.
func ComputeBackoff(attempt int, initial, maxBackoff, retryAfter time.Duration, jitter float64) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if initial <= 0 {
		initial = DefaultInitialBackoff
	}
	if maxBackoff < initial {
		maxBackoff = initial
	}
	delay := initial
	for range attempt - 1 {
		if delay >= maxBackoff/2 {
			delay = maxBackoff
			break
		}
		delay *= 2
	}
	delay = min(delay, maxBackoff)

	jitter = max(-1.0, min(1.0, jitter))
	scaled := time.Duration(float64(delay) * (1.0 + 0.2*jitter))
	if scaled < time.Millisecond {
		scaled = time.Millisecond
	}
	if scaled > maxBackoff {
		scaled = maxBackoff
	}
	if retryAfter > 0 {
		scaled = min(max(scaled, retryAfter), maxBackoff)
	}
	return scaled
}

// --- Internal scheduling loop & delivery worker ---

func (d *Dispatcher) loop(claimCtx, deliveryCtx context.Context) {
	rescanTicker := time.NewTicker(d.rescanInterval)
	defer rescanTicker.Stop()

	pruneTicker := time.NewTicker(d.pruneInterval)
	defer pruneTicker.Stop()

	pollTimer := time.NewTimer(d.pollInterval)
	defer pollTimer.Stop()

	resetPoll := func() {
		wait := d.nextPollDelay(claimCtx)
		if !pollTimer.Stop() {
			select {
			case <-pollTimer.C:
			default:
			}
		}
		pollTimer.Reset(wait)
	}

	for {
		select {
		case <-claimCtx.Done():
			return
		case <-d.wakeCh:
			d.maybeLaunchTailSync(claimCtx)
			d.dispatchAvailable(claimCtx, deliveryCtx)
			resetPoll()
		case <-pollTimer.C:
			d.maybeLaunchTailSync(claimCtx)
			d.dispatchAvailable(claimCtx, deliveryCtx)
			resetPoll()
		case <-rescanTicker.C:
			changed, reports := d.registry.ReloadIfChanged()
			if changed {
				for _, rep := range reports {
					if rep.Err != nil {
						d.logger.Warn("hook definition reload error", "hook", rep.Name, "path", rep.Path, "error", rep.Err)
					}
				}
				d.failMismatchedModeDeliveries(claimCtx)
				d.requestTailSync(true)
				d.maybeLaunchTailSync(claimCtx)
				d.dispatchAvailable(claimCtx, deliveryCtx)
				resetPoll()
			}
		case <-pruneTicker.C:
			pruneOpts := d.pruneOpts
			pruneOpts.Now = d.now().UTC()
			if _, err := d.store.Prune(claimCtx, pruneOpts); err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, ErrStoreClosed) {
				d.logger.Warn("hook delivery ledger prune failed", "error", err)
			}
		}
	}
}

func (d *Dispatcher) nextPollDelay(ctx context.Context) time.Duration {
	wait := d.pollInterval
	now := d.now().UTC()

	d.stateMu.Lock()
	for _, entry := range d.pendingSettlements {
		until := entry.nextRetryAt.Sub(now)
		if until <= 0 {
			wait = min(wait, 10*time.Millisecond)
		} else {
			wait = min(wait, until)
		}
	}
	if d.streamHeads != nil && d.tailSyncPending && !d.tailSyncInFlight {
		if d.tailSyncNextRetryAt.IsZero() {
			wait = min(wait, 10*time.Millisecond)
		} else {
			until := d.tailSyncNextRetryAt.Sub(now)
			if until <= 0 {
				wait = min(wait, 10*time.Millisecond)
			} else {
				wait = min(wait, until)
			}
		}
	}
	d.stateMu.Unlock()

	dueAt, hasDue, err := d.store.NextDueAt(ctx)
	if err != nil || !hasDue || dueAt.IsZero() {
		return wait
	}
	until := dueAt.Sub(now)
	if until <= 0 {
		return min(50*time.Millisecond, wait)
	}
	return min(until, wait)
}

func (d *Dispatcher) dispatchAvailable(claimCtx, deliveryCtx context.Context) {
	if claimCtx.Err() != nil {
		return
	}
	d.flushPendingSettlements(claimCtx, false)

	for range maxClaimSnapshotRetries {
		if claimCtx.Err() != nil {
			return
		}
		defs, snapVer := d.registry.ActiveSnapshot()
		if snapVer != d.syncedModeVersion() {
			d.failMismatchedModeDeliveries(claimCtx)
			defs, snapVer = d.registry.ActiveSnapshot()
		}
		if len(defs) == 0 {
			return
		}

		defByName := make(map[string]Definition, len(defs))
		allowed := make(map[string]int, len(defs))
		strictOrder := make(map[string]bool)
		hookModes := make(map[string]string, len(defs))

		d.stateMu.Lock()
		globalAvail := d.maxConcurrent - d.inFlightTotal
		if globalAvail <= 0 {
			d.stateMu.Unlock()
			return
		}
		for _, def := range defs {
			if !def.IsEnabled() {
				continue
			}
			defByName[def.Name] = def
			hookModes[def.Name] = def.Mode
			conc := def.EffectiveConcurrency()
			avail := conc - d.inFlightByHook[def.Name]
			if avail > 0 {
				allowed[def.Name] = avail
			}
			if conc == 1 {
				strictOrder[def.Name] = true
			}
		}
		d.stateMu.Unlock()

		if len(allowed) == 0 {
			return
		}

		if d.beforeClaimHook != nil {
			d.beforeClaimHook()
		}

		claimed, err := d.store.ClaimDue(claimCtx, ClaimDueOptions{
			Limit:            globalAvail,
			Now:              d.now().UTC(),
			AllowedHooks:     allowed,
			StrictOrderHooks: strictOrder,
			HookModes:        hookModes,
		})
		if err != nil {
			if !errors.Is(err, context.Canceled) && !errors.Is(err, ErrStoreClosed) {
				d.logger.Warn("claim due hook deliveries failed", "error", err)
			}
			return
		}

		if d.registry.Version() != snapVer {
			if len(claimed) == 0 {
				// Reload happened while holding a stale snapshot; retry immediately
				// with the fresh definition snapshot so valid new deliveries claim.
				continue
			}
			freshDefs, freshVer := d.registry.ActiveSnapshot()
			freshByName := make(map[string]Definition, len(freshDefs))
			for _, def := range freshDefs {
				if def.IsEnabled() {
					freshByName[def.Name] = def
				}
			}
			d.dispatchClaimed(deliveryCtx, claimed, freshByName, freshVer)
			if !d.shuttingDown.Load() {
				d.Wake()
			}
			return
		}

		if len(claimed) == 0 {
			return
		}
		d.dispatchClaimed(deliveryCtx, claimed, defByName, snapVer)
		return
	}
	if !d.shuttingDown.Load() {
		d.Wake()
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

func (d *Dispatcher) executeDelivery(ctx context.Context, def Definition, del Delivery) {
	var ev api.Event
	if err := json.Unmarshal([]byte(del.Payload), &ev); err != nil {
		d.settleDelivery(pendingSettlement{
			deliveryID: del.ID,
			hookName:   del.HookName,
			kind:       settlementDead,
			lastErr:    fmt.Sprintf("corrupt stored event payload: %v", err),
		})
		return
	}
	// Preserve the authoritative event_id column from dispatch.sqlite.
	if del.EventID != "" {
		ev.EventID = del.EventID
	}

	serverURL := ""
	if d.serverURL != nil {
		serverURL = d.serverURL(del.ServerKey)
	} else if strings.HasPrefix(del.ServerKey, "http://") || strings.HasPrefix(del.ServerKey, "https://") {
		serverURL = del.ServerKey
	}
	projectRoot := ""
	if d.projectRoot != nil {
		projectRoot = d.projectRoot(del.ServerKey, ev.ProjectID, ev.ProjectName)
	}

	input := DeliveryInput{
		DeliveryID:  del.ID,
		Attempt:     del.Attempts,
		MaxAttempts: del.MaxAttempts,
		ServerURL:   serverURL,
		ProjectRoot: projectRoot,
		Event:       ev,
		RawPayload:  []byte(del.Payload),
	}

	var result DeliveryResult
	switch def.Mode {
	case ModeWebhook:
		result = d.webhook.Deliver(ctx, def, input)
	case ModeExec:
		result = d.exec.Deliver(ctx, def, input)
	default:
		result = DeliveryResult{
			Succeeded: false,
			Retryable: false,
			Error:     fmt.Sprintf("unsupported hook mode %q", def.Mode),
		}
	}

	if result.Succeeded {
		d.settleDelivery(pendingSettlement{
			deliveryID: del.ID,
			hookName:   del.HookName,
			kind:       settlementSucceeded,
			statusCode: result.StatusCode,
		})
		return
	}

	// If Shutdown forced cancellation of in-flight deliveries after its drain
	// timeout expired, settle using crash-recovery semantics.
	if ctx.Err() != nil {
		if del.Attempts >= del.MaxAttempts || del.MaxAttempts <= 1 || (def.Mode == ModeExec && def.EffectiveMaxAttempts() <= 1) {
			d.settleDelivery(pendingSettlement{
				deliveryID: del.ID,
				hookName:   del.HookName,
				kind:       settlementDead,
				statusCode: result.StatusCode,
				lastErr:    interruptedExitError,
			})
		} else {
			d.settleDelivery(pendingSettlement{
				deliveryID:  del.ID,
				hookName:    del.HookName,
				kind:        settlementRetry,
				nextAttempt: d.now().UTC(),
				statusCode:  result.StatusCode,
				lastErr:     interruptedExitError,
			})
		}
		return
	}

	if result.Retryable && del.Attempts < del.MaxAttempts {
		delay := ComputeBackoff(
			del.Attempts,
			def.EffectiveInitialBackoff(),
			def.EffectiveMaxBackoff(),
			result.RetryAfter,
			d.jitter(),
		)
		d.settleDelivery(pendingSettlement{
			deliveryID:  del.ID,
			hookName:    del.HookName,
			kind:        settlementRetry,
			nextAttempt: d.now().UTC().Add(delay),
			statusCode:  result.StatusCode,
			lastErr:     result.Error,
		})
		return
	}

	d.settleDelivery(pendingSettlement{
		deliveryID: del.ID,
		hookName:   del.HookName,
		kind:       settlementDead,
		statusCode: result.StatusCode,
		lastErr:    result.Error,
	})
}
