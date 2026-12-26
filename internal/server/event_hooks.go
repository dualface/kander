package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/hooks"
	"github.com/dualface/kander/v2/internal/server/eventstore"
)

const (
	serverHookKey              = "local"
	defaultHookShutdownTimeout = 5 * time.Second
	hookRetryDelay             = 200 * time.Millisecond
)

type ServerHooksPolicy struct {
	Enabled                    bool
	HooksDir                   string
	AllowExecHooks             bool
	AllowPrivateWebhookTargets bool
	PinMaxAge                  time.Duration
	MaxConcurrentDeliveries    int
}

type serverHookNotification struct {
	event  api.Event
	cursor string
	reset  bool
}

func (s *Server) hookPinMaxAge() time.Duration {
	return cmp.Or(s.hooksPolicy.PinMaxAge, hooks.DefaultPinMaxAge)
}

func (s *Server) initEventHooks() error {
	hooksRoot := s.data
	hooksDir := filepath.Join(s.data, hooks.HooksDirName)
	if custom := strings.TrimSpace(s.hooksPolicy.HooksDir); custom != "" {
		absDir, err := filepath.Abs(custom)
		if err != nil {
			return fmt.Errorf("resolve hooks directory %q: %w", custom, err)
		}
		hooksDir = filepath.Clean(absDir)
		hooksRoot = hooksDir
	} else {
		absDir, err := filepath.Abs(hooksDir)
		if err != nil {
			return fmt.Errorf("resolve hooks directory %q: %w", hooksDir, err)
		}
		hooksDir = filepath.Clean(absDir)
	}
	s.resolvedHooksDir = hooksDir

	store, err := hooks.OpenStore(filepath.Join(s.data, hooks.DispatchDBName), s.now)
	if err != nil {
		return err
	}

	reg := hooks.NewRegistry(hooksRoot, hooksDir, hooks.LoadOptions{
		Role:           hooks.HostRoleServer,
		AllowExecHooks: s.hooksPolicy.AllowExecHooks,
	})
	webhookDriver := hooks.NewWebhookDriver(hooks.WebhookDriverOptions{
		AllowPrivateWebhookTargets: s.hooksPolicy.AllowPrivateWebhookTargets,
		Now:                        s.now,
		Version:                    s.version,
	})
	execDriver := hooks.NewExecDriver(hooks.ExecDriverOptions{
		Now: s.now,
	})

	disp, err := hooks.NewDispatcher(hooks.DispatcherOptions{
		Store:                   store,
		Registry:                reg,
		Webhook:                 webhookDriver,
		Exec:                    execDriver,
		MaxConcurrentDeliveries: s.hooksPolicy.MaxConcurrentDeliveries,
		StreamHeads: func(ctx context.Context) ([]hooks.StreamHead, error) {
			if s.events == nil {
				return nil, nil
			}
			_, headSeq, err := s.events.headCursor(ctx)
			if err != nil {
				return nil, err
			}
			return []hooks.StreamHead{{
				ServerKey: serverHookKey,
				Epoch:     s.events.epoch(),
				HeadSeq:   headSeq,
			}}, nil
		},
		Logger:               s.log.With("component", "hooks"),
		Now:                  s.now,
		CloseStoreOnShutdown: false,
	})
	if err != nil {
		return errors.Join(err, store.Close())
	}

	for _, rep := range reg.Reports() {
		if rep.Err != nil {
			s.log.Warn("server hook definition load error", "hook", rep.Name, "path", rep.Path, "error", rep.Err)
		}
	}

	if s.events != nil {
		_, headSeq, err := s.events.headCursor(context.Background())
		if err != nil {
			return errors.Join(err, store.Close())
		}
		if err := disp.EnsureTail(context.Background(), serverHookKey, s.events.epoch(), headSeq); err != nil {
			return errors.Join(err, store.Close())
		}
	}

	s.eventHooks = disp
	userPin := s.minPinnedEventSeq
	pinMaxAge := s.hookPinMaxAge()
	s.minPinnedEventSeq = func() uint64 {
		var pinned uint64
		if userPin != nil {
			pinned = userPin()
		}
		hookPin := s.currentHookPinnedSeq(pinMaxAge)
		if hookPin > 0 && (pinned == 0 || hookPin < pinned) {
			pinned = hookPin
		}
		return pinned
	}
	return nil
}

func (s *Server) currentHookPinnedSeq(pinMaxAge time.Duration) uint64 {
	if s.eventHooks == nil || s.events == nil {
		return 0
	}
	pin, err := s.eventHooks.MinPinnedSeq(context.Background(), serverHookKey, s.events.epoch(), s.now(), pinMaxAge)
	if err != nil {
		if errors.Is(err, hooks.ErrStoreClosed) {
			return s.finalHookPinnedSeq.Load()
		}
		s.log.Warn("compute hook min pinned event seq failed", "error", err)
		return 0
	}
	return pin
}

func (s *Server) runHookDispatcher() {
	if s.eventHooks == nil || s.events == nil {
		return
	}
	defer func() {
		drainCtx, cancel := context.WithTimeout(context.Background(), defaultHookShutdownTimeout)
		defer cancel()
		if err := s.eventHooks.Shutdown(drainCtx); err != nil {
			s.log.Warn("event hook dispatcher shutdown failed", "error", err)
		}
		if pin, err := s.eventHooks.MinPinnedSeq(drainCtx, serverHookKey, s.events.epoch(), s.now(), s.hookPinMaxAge()); err == nil {
			s.finalHookPinnedSeq.Store(pin)
		}
		if err := s.eventHooks.Store().Close(); err != nil {
			s.log.Warn("close hook dispatch store failed", "error", err)
		}
	}()

	if err := s.eventHooks.Start(s.shutdown); err != nil {
		if s.shutdown.Err() == nil {
			s.log.Error("event hook dispatcher failed to start", "error", err)
		}
		return
	}

	cursor, err := s.initialHookCursor(s.shutdown)
	if err != nil {
		if s.shutdown.Err() == nil {
			s.log.Error("initialize server hook cursor failed", "error", err)
		}
		return
	}

	for s.shutdown.Err() == nil {
		cursor, err = s.catchUpHookEvents(s.shutdown, cursor)
		if err != nil {
			if s.shutdown.Err() != nil || errors.Is(err, eventstore.ErrClosed) || errors.Is(err, hooks.ErrStoreClosed) {
				return
			}
			s.log.Warn("server hook event catch-up failed", "error", err)
			if !waitHookRetry(s.shutdown, hookRetryDelay) {
				return
			}
			continue
		}

		subCtx, subCancel := context.WithCancel(s.shutdown)
		ch, err := SubscribeAll(subCtx, s, cursor, SubscribeFilter{}, func(ev api.Event, cur string, reset bool) serverHookNotification {
			return serverHookNotification{event: ev, cursor: cur, reset: reset}
		})
		if err != nil {
			subCancel()
			if s.shutdown.Err() != nil || errors.Is(err, eventstore.ErrClosed) || api.IsCode(err, api.CodeNotReady) {
				return
			}
			s.log.Warn("server hook event subscribe failed", "error", err)
			if !waitHookRetry(s.shutdown, hookRetryDelay) {
				return
			}
			continue
		}

		cursor = s.consumeHookSubscription(ch, cursor)
		subCancel()
	}
}

func (s *Server) initialHookCursor(ctx context.Context) (string, error) {
	headCursor, headSeq, err := s.events.headCursor(ctx)
	if err != nil {
		return "", err
	}
	epoch := s.events.epoch()
	if err := s.eventHooks.EnsureTail(ctx, serverHookKey, epoch, headSeq); err != nil {
		return "", err
	}

	cursors, err := s.eventHooks.Store().ListCursors(ctx, serverHookKey)
	if err != nil {
		return "", err
	}
	cursorByHook := make(map[string]hooks.Cursor, len(cursors))
	for _, c := range cursors {
		cursorByHook[c.HookName] = c
	}

	defs := s.eventHooks.Registry().Active()
	var (
		minSeq uint64
		hasMin bool
	)
	for _, def := range defs {
		if !def.IsEnabled() {
			continue
		}
		cur, ok := cursorByHook[def.Name]
		if !ok {
			continue
		}
		if cur.Epoch != epoch {
			if _, err := s.eventHooks.Store().RecordCursorReset(ctx, serverHookKey, def.Name, epoch, headSeq); err != nil {
				return "", err
			}
			continue
		}
		if !hasMin || cur.LastSeq < minSeq {
			minSeq = cur.LastSeq
			hasMin = true
		}
	}
	if !hasMin {
		return headCursor, nil
	}
	return eventstore.FormatCursor(epoch, minSeq), nil
}

func (s *Server) catchUpHookEvents(ctx context.Context, cursor string) (string, error) {
	epoch := s.events.epoch()
	for {
		if err := ctx.Err(); err != nil {
			return cursor, err
		}
		page, err := s.events.store.ReadPage(ctx, eventstore.ReadPageRequest{
			Cursor: cursor,
			Limit:  api.MaxEventLimit,
		})
		if err != nil {
			return cursor, err
		}
		if page.Reset {
			resetEpoch, resetSeq, ok := eventstore.ParseCursor(page.Cursor)
			if !ok {
				resetEpoch = epoch
				_, resetSeq, _ = s.events.headCursor(ctx)
			}
			if err := s.eventHooks.HandleReset(ctx, serverHookKey, resetEpoch, resetSeq); err != nil {
				return cursor, err
			}
			return page.Cursor, nil
		}
		if len(page.Events) > 0 {
			if _, err := s.eventHooks.Ingest(ctx, serverHookKey, epoch, page.Events); err != nil {
				return cursor, err
			}
		}
		cursor = page.Cursor
		if !page.HasMore {
			return cursor, nil
		}
	}
}

func (s *Server) consumeHookSubscription(ch <-chan serverHookNotification, cursor string) string {
	epoch := s.events.epoch()
	for {
		select {
		case <-s.shutdown.Done():
			return cursor
		case notif, ok := <-ch:
			if !ok {
				return cursor
			}
			if notif.reset {
				return cursor
			}
			batch := []api.Event{notif.event}
			lastCursor := notif.cursor
			sawReset := false
		drain:
			for len(batch) < subscriptionBuffer {
				select {
				case next, ok := <-ch:
					if !ok {
						break drain
					}
					if next.reset {
						sawReset = true
						break drain
					}
					batch = append(batch, next.event)
					lastCursor = next.cursor
				default:
					break drain
				}
			}
			if _, err := s.eventHooks.Ingest(s.shutdown, serverHookKey, epoch, batch); err != nil {
				if s.shutdown.Err() != nil || errors.Is(err, hooks.ErrStoreClosed) {
					return cursor
				}
				s.log.Warn("server hook event ingest failed", "error", err)
				waitHookRetry(s.shutdown, hookRetryDelay)
				return cursor
			}
			cursor = lastCursor
			if sawReset {
				return cursor
			}
		}
	}
}

func waitHookRetry(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func writeAdminHookError(w http.ResponseWriter, err error) {
	w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	switch {
	case errors.Is(err, hooks.ErrInvalidQuery):
		writeJSONResponse(w, http.StatusBadRequest, api.Error{Code: api.CodeInvalidRequest, Message: err.Error()})
	case errors.Is(err, hooks.ErrStoreClosed), errors.Is(err, eventstore.ErrClosed):
		writeJSONResponse(w, http.StatusServiceUnavailable, closingError())
	default:
		ae := asAPIError(err)
		writeJSONResponse(w, ae.Status, ae)
	}
}

func (s *Server) serverHooksListRoute(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	var (
		headSeq uint64
		epoch   string
	)
	if s.events != nil {
		var err error
		_, headSeq, err = s.events.headCursor(r.Context())
		if err != nil {
			writeAdminHookError(w, err)
			return
		}
		epoch = s.events.epoch()
	}
	if s.eventHooks == nil {
		writeJSONResponse(w, http.StatusOK, api.ServerHookList{
			Hooks:   []api.ServerHookSummary{},
			HeadSeq: headSeq,
			Epoch:   epoch,
		})
		return
	}
	summaries, err := s.eventHooks.HookSummaries(r.Context(), serverHookKey, epoch, headSeq)
	if err != nil {
		writeAdminHookError(w, err)
		return
	}
	if summaries == nil {
		summaries = []api.ServerHookSummary{}
	}
	writeJSONResponse(w, http.StatusOK, api.ServerHookList{
		Hooks:   summaries,
		HeadSeq: headSeq,
		Epoch:   epoch,
	})
}

func (s *Server) serverHookDeliveriesRoute(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	q, apiErr := parseQueryValues(r.URL.RawQuery)
	if apiErr != nil {
		writeAdminHookError(w, apiErr)
		return
	}
	hookName, apiErr := singleQueryParam(q, "hook")
	if apiErr != nil {
		writeAdminHookError(w, apiErr)
		return
	}
	status, apiErr := singleQueryParam(q, "status")
	if apiErr != nil {
		writeAdminHookError(w, apiErr)
		return
	}
	limit := hooks.DefaultDeliveryListLimit
	if q.Has("limit") {
		raw, apiErr := singleQueryParam(q, "limit")
		if apiErr != nil {
			writeAdminHookError(w, apiErr)
			return
		}
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > hooks.MaxDeliveryListLimit || strconv.Itoa(v) != raw {
			writeAdminHookError(w, apiError(api.CodeInvalidRequest, fmt.Sprintf("limit must be an integer between 1 and %d", hooks.MaxDeliveryListLimit)))
			return
		}
		limit = v
	}
	var beforeID int64
	if q.Has("before_id") {
		raw, apiErr := singleQueryParam(q, "before_id")
		if apiErr != nil {
			writeAdminHookError(w, apiErr)
			return
		}
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v <= 0 || strconv.FormatInt(v, 10) != raw {
			writeAdminHookError(w, apiError(api.CodeInvalidRequest, "before_id must be a positive integer"))
			return
		}
		beforeID = v
	}
	if s.eventHooks == nil {
		if status != "" {
			switch status {
			case hooks.DeliveryStatusPending, hooks.DeliveryStatusRunning, hooks.DeliveryStatusRetryWait, hooks.DeliveryStatusSucceeded, hooks.DeliveryStatusDead:
			default:
				writeAdminHookError(w, apiError(api.CodeInvalidRequest, fmt.Sprintf("unsupported status %q", status)))
				return
			}
		}
		writeJSONResponse(w, http.StatusOK, api.ServerHookDeliveryPage{
			Deliveries: []api.ServerHookDelivery{},
		})
		return
	}
	deliveries, hasMore, nextBeforeID, err := s.eventHooks.Store().ListDeliveries(r.Context(), hooks.DeliveryFilter{
		ServerKey: serverHookKey,
		HookName:  hookName,
		Status:    status,
		BeforeID:  beforeID,
		Limit:     limit,
	})
	if err != nil {
		writeAdminHookError(w, err)
		return
	}
	out := make([]api.ServerHookDelivery, 0, len(deliveries))
	for _, d := range deliveries {
		out = append(out, d.ToAPI())
	}
	writeJSONResponse(w, http.StatusOK, api.ServerHookDeliveryPage{
		Deliveries:   out,
		HasMore:      hasMore,
		NextBeforeID: nextBeforeID,
	})
}

func (s *Server) serverHookRetryRoute(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	var req api.ServerHookRetryRequest
	if err := decode(r, &req); err != nil {
		writeAdminHookError(w, err)
		return
	}
	if len(req.DeliveryIDs) == 0 && !req.Dead {
		writeAdminHookError(w, apiError(api.CodeInvalidRequest, "specify delivery_ids or dead=true"))
		return
	}
	if s.eventHooks == nil {
		writeJSONResponse(w, http.StatusOK, api.ServerHookRetryResult{
			Requeued:    0,
			DeliveryIDs: []int64{},
		})
		return
	}
	ids, err := s.eventHooks.Requeue(r.Context(), hooks.RequeueRequest{
		ServerKey:   serverHookKey,
		HookName:    req.HookName,
		DeliveryIDs: req.DeliveryIDs,
		Dead:        req.Dead,
	})
	if err != nil {
		writeAdminHookError(w, err)
		return
	}
	if ids == nil {
		ids = []int64{}
	}
	writeJSONResponse(w, http.StatusOK, api.ServerHookRetryResult{
		Requeued:    len(ids),
		DeliveryIDs: ids,
	})
}

func (s *Server) serverHookReloadRoute(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	if s.eventHooks == nil {
		writeJSONResponse(w, http.StatusOK, api.ServerHookReloadResult{
			Loaded: 0,
			Failed: 0,
			Hooks:  []api.ServerHookSummary{},
		})
		return
	}
	loaded, failed, reports := s.eventHooks.Reload()
	for _, rep := range reports {
		if rep.Err != nil {
			s.log.Warn("server hook reload error", "hook", rep.Name, "path", rep.Path, "error", rep.Err)
		}
	}
	var (
		headSeq uint64
		epoch   string
	)
	if s.events != nil {
		var err error
		_, headSeq, err = s.events.headCursor(r.Context())
		if err != nil {
			writeAdminHookError(w, err)
			return
		}
		epoch = s.events.epoch()
		if err := s.eventHooks.EnsureTail(r.Context(), serverHookKey, epoch, headSeq); err != nil {
			writeAdminHookError(w, err)
			return
		}
	}
	summaries, err := s.eventHooks.HookSummaries(r.Context(), serverHookKey, epoch, headSeq)
	if err != nil {
		writeAdminHookError(w, err)
		return
	}
	if summaries == nil {
		summaries = []api.ServerHookSummary{}
	}
	writeJSONResponse(w, http.StatusOK, api.ServerHookReloadResult{
		Loaded: loaded,
		Failed: failed,
		Hooks:  summaries,
	})
}
