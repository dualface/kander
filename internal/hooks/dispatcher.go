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
	DefaultMaxConcurrentDeliveries = 16

	DefaultRescanInterval = 5 * time.Second

	DefaultPruneInterval = 15 * time.Minute

	DefaultPollInterval = 1 * time.Second

	DefaultStreamHeadTimeout = 5 * time.Second

	maxClaimSnapshotRetries = 3
)

type StreamHead struct {
	ServerKey string
	Epoch     string
	HeadSeq   uint64
}

type ProjectRootResolver func(serverKey, projectID, projectName string) string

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

	defMu           sync.RWMutex
	lastModeSyncVer atomic.Uint64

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

	beforeClaimHook       func()
	beforeModeCleanupHook func()
}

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
	if webhook == nil && opts.Registry.opts.Role != HostRoleWorker {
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
			return rand.Float64()*2 - 1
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

func (d *Dispatcher) Store() *Store {
	return d.store
}

func (d *Dispatcher) Registry() *Registry {
	return d.registry
}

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

func (d *Dispatcher) Wake() {
	select {
	case d.wakeCh <- struct{}{}:
	default:
	}
}

func (d *Dispatcher) EnsureTail(ctx context.Context, serverKey, epoch string, headSeq uint64) error {
	serverKey = NormalizeServerKey(serverKey)
	d.defMu.RLock()
	defer d.defMu.RUnlock()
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

func (d *Dispatcher) Ingest(ctx context.Context, serverKey, epoch string, events []api.Event) (int, error) {
	return d.ingest(ctx, serverKey, epoch, events, false)
}

func (d *Dispatcher) IngestBackfill(ctx context.Context, serverKey, epoch string, events []api.Event) (int, error) {
	return d.ingest(ctx, serverKey, epoch, events, true)
}

func (d *Dispatcher) ingest(ctx context.Context, serverKey, epoch string, events []api.Event, allowBackfill bool) (int, error) {
	if len(events) == 0 {
		return 0, nil
	}
	serverKey = NormalizeServerKey(serverKey)

	inserted, sawUninitialized, err := d.ingestLocked(ctx, serverKey, epoch, events, allowBackfill)
	if err != nil {
		return 0, err
	}
	if sawUninitialized {
		d.requestTailSync(false)
	}
	if inserted > 0 {
		d.Wake()
	}
	return inserted, nil
}

func (d *Dispatcher) ingestLocked(ctx context.Context, serverKey, epoch string, events []api.Event, allowBackfill bool) (int, bool, error) {
	d.defMu.RLock()
	defer d.defMu.RUnlock()

	defs := d.registry.Active()
	if len(defs) == 0 {
		return 0, false, nil
	}

	existingCursors, err := d.store.ListCursors(ctx, serverKey)
	if err != nil {
		return 0, false, err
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

			sawUninitialized = true
			continue
		}
		if !allowBackfill {
			hookMaxSeq := maxSeq
			if cur.Epoch == epoch && cur.LastSeq > hookMaxSeq {
				hookMaxSeq = cur.LastSeq
			}
			cursorUpdates[def.Name] = hookMaxSeq
		}

		for _, ev := range events {
			if allowBackfill {
				if cur.Epoch == epoch && ev.Seq <= cur.InitialSeq {
					continue
				}
			} else if cur.Epoch == epoch && ev.Seq <= cur.LastSeq {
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

	if len(cursorUpdates) == 0 && len(entries) == 0 {
		return 0, sawUninitialized, nil
	}

	inserted, err := d.store.IngestBatch(ctx, serverKey, epoch, cursorUpdates, entries)
	return inserted, sawUninitialized, err
}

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

func (d *Dispatcher) Reload() (loaded int, failed int, reports []LoadReport) {
	opCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	d.defMu.Lock()
	reports = d.registry.Load()
	d.failMismatchedModeDeliveriesLocked(opCtx)
	d.defMu.Unlock()

	for _, rep := range reports {
		if rep.Active && rep.Err == nil {
			loaded++
		} else if rep.Err != nil {
			failed++
		}
	}
	d.requestTailSync(true)
	d.Wake()
	return loaded, failed, reports
}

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

func (d *Dispatcher) ensureLegacyModeIndex(ctx context.Context) {
	if err := d.store.EnsureLegacyModeIndex(ctx); err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, ErrStoreClosed) {
		d.logger.Warn("backfill hook legacy mode index failed", "error", err)
	}
}

func (d *Dispatcher) loop(claimCtx, deliveryCtx context.Context) {
	d.ensureLegacyModeIndex(claimCtx)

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
			d.defMu.Lock()
			changed, reports := d.registry.ReloadIfChanged()
			if changed {
				d.failMismatchedModeDeliveriesLocked(claimCtx)
			}
			d.defMu.Unlock()
			if changed {
				for _, rep := range reports {
					if rep.Err != nil {
						d.logger.Warn("hook definition reload error", "hook", rep.Name, "path", rep.Path, "error", rep.Err)
					}
				}
				d.requestTailSync(true)
				d.maybeLaunchTailSync(claimCtx)
				d.dispatchAvailable(claimCtx, deliveryCtx)
				resetPoll()
			}
		case <-pruneTicker.C:
			d.ensureLegacyModeIndex(claimCtx)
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

		claimed, sawModeMismatch, err := d.store.claimDue(claimCtx, ClaimDueOptions{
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
			d.releaseClaimedDeliveries(claimed)
			continue
		}

		if len(claimed) == 0 {
			if sawModeMismatch && d.failMismatchedModeDeliveries(claimCtx) {

				continue
			}
			return
		}
		d.dispatchClaimed(deliveryCtx, claimed, defByName, snapVer)
		if sawModeMismatch {
			d.failMismatchedModeDeliveries(claimCtx)
			if !d.shuttingDown.Load() {
				d.Wake()
			}
		}
		return
	}
	if !d.shuttingDown.Load() {
		d.Wake()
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
		if d.webhook == nil {
			result = DeliveryResult{
				Succeeded: false,
				Retryable: false,
				Error:     "webhook hooks are not allowed on workstation worker",
			}
		} else {
			result = d.webhook.Deliver(ctx, def, input)
		}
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
				mode:        del.Mode,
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
			mode:        del.Mode,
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
