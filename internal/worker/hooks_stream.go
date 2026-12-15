package worker

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/hooks"
	"github.com/dualface/kander/v2/internal/remote"
)

func (h *hookAgent) watchServer(ctx context.Context, serverKey string, entry hookServerEntry, done chan struct{}) {
	defer h.loopWG.Done()
	defer close(done)

	log := h.log.With("server", serverKey)
	projectNames := make([]string, 0, len(entry.projects))
	projectIDs := make([]string, 0, len(entry.projects))
	projectIDSet := make(map[string]struct{}, len(entry.projects))
	seenName := make(map[string]struct{}, len(entry.projects))
	for _, reg := range entry.projects {
		if reg.Project == "" {
			continue
		}
		if _, dup := seenName[reg.Project]; dup {
			continue
		}
		seenName[reg.Project] = struct{}{}
		pid := api.ProjectID(reg.Project)
		projectNames = append(projectNames, reg.Project)
		projectIDs = append(projectIDs, pid)
		projectIDSet[pid] = struct{}{}
	}
	if len(projectNames) == 0 {
		return
	}

	var (
		cl                     *client.Client
		perProject             = len(projectNames) > api.MaxEventProjectFilters
		loadedRecovery         bool
		cursor                 string
		currentEpoch           string
		initialRecoveryCursor  string
		knownRegVer            uint64
		backoff                time.Duration
		resetTargetSeq         uint64
		resetDiagnosticPending bool
		projectCursors         = map[string]string{}
		projectSeqs            = map[string]uint64{}
		isolatedAt             = map[string]time.Time{}
		backfillProject        = map[string]bool{}
		pending                = map[uint64]api.Event{}
		backfillPending        = map[uint64]api.Event{}
	)

	persistProjectRecovery := func(pid, rawCursor string) {
		ep, seq, ok := parseEventCursor(rawCursor)
		if !ok {
			return
		}
		if err := h.dispatcher.Store().EnsureProjectRecoveryCursor(ctx, serverKey, pid, ep, seq); err != nil {
			log.Warn("persist project recovery cursor failed", "project", pid, "error", err)
		}
	}

	seedMissingRecoveryCursors := func(minCur string) {
		if initialRecoveryCursor == "" && minCur != "" {
			initialRecoveryCursor = minCur
		}
		if initialRecoveryCursor == "" {
			return
		}
		for _, id := range projectIDs {
			if projectCursors[id] == "" {
				projectCursors[id] = initialRecoveryCursor
				if _, iso := isolatedAt[id]; iso {
					persistProjectRecovery(id, initialRecoveryCursor)
				}
			}
		}
	}

	for ctx.Err() == nil {
		if !h.waitBackoff(ctx, backoff) {
			return
		}
		if !loadedRecovery {
			saved, err := h.dispatcher.Store().ListProjectRecoveryCursors(ctx, serverKey)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				backoff = nextHookBackoff(backoff)
				log.Warn("load persisted project recovery cursors failed", "error", err)
				continue
			}
			for pid, rc := range saved {
				if _, known := projectIDSet[pid]; !known {
					continue
				}
				projectCursors[pid] = fmt.Sprintf("%s:%d", rc.Epoch, rc.LastSeq)
				backfillProject[pid] = true
				perProject = true
			}
			loadedRecovery = true
		}
		if cl == nil {
			clientID, err := remote.ClientID(h.o.Home)
			if err != nil {
				backoff = nextHookBackoff(backoff)
				log.Warn("read client identity for hooks failed", "error", err)
				continue
			}
			c, err := client.New(entry.rawURL, clientID)
			if err != nil {
				backoff = nextHookBackoff(backoff)
				log.Warn("create hook event client failed", "error", err)
				continue
			}
			c.Retries = 0
			cl = c
		}

		regVer := h.dispatcher.Registry().Version()
		if !perProject {
			if cursor == "" || regVer != knownRegVer {
				if cursor == "" || h.needsTailInit(ctx, serverKey) {
					page, err := h.pollGlobalEvents(ctx, cl, "", 0, projectNames)
					if shouldFallbackToPerProject(err) {
						perProject = true
						backoff = 0
						log.Info("global event stream rejected filter or forbidden; falling back to per-project event streams", "error", err)
						continue
					}
					if err != nil {
						if ctx.Err() != nil {
							return
						}
						backoff = nextHookBackoff(backoff)
						log.Debug("probe global event tip failed", "error", err)
						continue
					}
					epoch, headSeq, ok := parseEventCursor(page.Cursor)
					if ok {
						if err := h.dispatcher.EnsureTail(ctx, serverKey, epoch, headSeq); err != nil {
							backoff = nextHookBackoff(backoff)
							log.Warn("ensure workstation hook tail cursor failed", "error", err)
							continue
						}
						nextCursor, err := h.minHookCursor(ctx, serverKey, epoch, headSeq)
						if err != nil {
							backoff = nextHookBackoff(backoff)
							log.Warn("compute workstation hook cursor failed", "error", err)
							continue
						}
						cursor = nextCursor
						currentEpoch = epoch
					} else {
						cursor = page.Cursor
					}
				}
				knownRegVer = regVer
			}

			page, err := h.pollGlobalEvents(ctx, cl, cursor, h.o.HookEventWait, projectNames)
			if shouldFallbackToPerProject(err) {
				perProject = true
				backoff = 0
				log.Info("global event stream rejected filter or forbidden; falling back to per-project event streams", "error", err)
				continue
			}
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				backoff = nextHookBackoff(backoff)
				log.Debug("global event poll failed", "error", err)
				continue
			}
			backoff = 0
			if page.Reset {
				resetEpoch, resetSeq, ok := parseEventCursor(page.Cursor)
				if ok {
					if err := h.dispatcher.HandleReset(ctx, serverKey, resetEpoch, resetSeq); err != nil {
						backoff = nextHookBackoff(backoff)
						log.Warn("record workstation hook cursor reset failed", "error", err)
						continue
					}
					currentEpoch = resetEpoch
				}
				cursor = page.Cursor
				continue
			}
			if len(page.Events) > 0 {
				epoch, _, ok := parseEventCursor(page.Cursor)
				if !ok {
					epoch = currentEpoch
				}
				if _, err := h.dispatcher.Ingest(ctx, serverKey, epoch, page.Events); err != nil {
					backoff = nextHookBackoff(backoff)
					log.Warn("ingest workstation hook events failed", "error", err)
					continue
				}
				currentEpoch = epoch
				cursor = page.Cursor
				continue
			}
			cursor = page.Cursor
			if h.o.HookEventWait < time.Second {
				if !h.waitBackoff(ctx, h.o.HookEventWait) {
					return
				}
			}
			continue
		}

		now := h.o.Now()
		retryInterval := h.o.HookRetryInterval
		if retryInterval <= 0 {
			retryInterval = staleProjectRetryInterval
		}
		if regVer != knownRegVer && h.needsTailInit(ctx, serverKey) {
			synced := false
			for _, pid := range projectIDs {
				if isoTime, iso := isolatedAt[pid]; iso && now.Sub(isoTime) < retryInterval {
					continue
				}
				page, err := h.pollProjectEvents(ctx, cl, pid, "", 0)
				if err != nil {
					if isIsolatableProjectError(err) {
						isolatedAt[pid] = now
						backfillProject[pid] = true
						delete(projectSeqs, pid)
						persistProjectRecovery(pid, projectCursors[pid])
						log.Debug("isolated unavailable project during hook tail init", "project", pid, "error", err)
					}
					continue
				}
				delete(isolatedAt, pid)
				epoch, headSeq, ok := parseEventCursor(page.Cursor)
				if ok {
					if err := h.dispatcher.EnsureTail(ctx, serverKey, epoch, headSeq); err != nil {
						backoff = nextHookBackoff(backoff)
						log.Warn("ensure workstation hook tail cursor failed", "error", err)
						break
					}
					minCur, err := h.minHookCursor(ctx, serverKey, epoch, headSeq)
					if err != nil {
						backoff = nextHookBackoff(backoff)
						log.Warn("compute workstation hook cursor failed", "error", err)
						break
					}
					currentEpoch = epoch
					seedMissingRecoveryCursors(minCur)
					_, minSeq, minOK := parseEventCursor(minCur)
					for _, id := range projectIDs {
						if _, iso := isolatedAt[id]; iso {
							continue
						}
						if minOK {
							if _, hasSeq := projectSeqs[id]; !hasSeq {
								if _, parsedSeq, parsedOK := parseEventCursor(projectCursors[id]); parsedOK {
									projectSeqs[id] = parsedSeq
								} else {
									projectSeqs[id] = minSeq
								}
							}
						}
					}
					synced = true
					break
				}
			}
			if !synced {
				if ctx.Err() != nil {
					return
				}
				backoff = nextHookBackoff(backoff)
				continue
			}
			knownRegVer = regVer
		}

		var (
			anySucceeded      bool
			gotEvents         bool
			epochRotated      bool
			finishedBackfills []string
			backfillPageSeqs  = map[string]uint64{}
		)
		nonIsolated := len(projectIDs) - len(isolatedAt)
		for _, pid := range projectIDs {
			if ctx.Err() != nil {
				return
			}
			if isoTime, iso := isolatedAt[pid]; iso && now.Sub(isoTime) < retryInterval {
				continue
			}
			callWait := time.Duration(0)
			if nonIsolated == 1 && len(pending) == 0 && len(backfillPending) == 0 && projectCursors[pid] != "" {
				callWait = h.o.HookEventWait
			}
			for {
				page, err := h.pollProjectEvents(ctx, cl, pid, projectCursors[pid], callWait)
				if err != nil {
					if ctx.Err() != nil {
						return
					}
					if isIsolatableProjectError(err) {
						isolatedAt[pid] = h.o.Now()
						backfillProject[pid] = true
						delete(projectSeqs, pid)
						if projectCursors[pid] != "" {
							persistProjectRecovery(pid, projectCursors[pid])
						} else if initialRecoveryCursor != "" {
							projectCursors[pid] = initialRecoveryCursor
							persistProjectRecovery(pid, initialRecoveryCursor)
						}
						log.Debug("isolated unavailable project from per-project hook stream", "project", pid, "error", err)
					} else {
						log.Debug("per-project event poll failed", "project", pid, "error", err)
					}
					break
				}
				if _, wasIso := isolatedAt[pid]; wasIso {
					delete(isolatedAt, pid)
					backfillProject[pid] = true
				}
				anySucceeded = true
				pageEpoch, pageSeq, ok := parseEventCursor(page.Cursor)
				if page.Reset {
					if projectCursors[pid] == "" {
						if ok {
							if currentEpoch != "" && pageEpoch != currentEpoch {
								clear(pending)
								clear(backfillPending)
								clear(projectSeqs)
								clear(backfillProject)
								resetTargetSeq = 0
								resetDiagnosticPending = false
								initialRecoveryCursor = page.Cursor
								_ = h.dispatcher.Store().ClearProjectRecoveryCursors(ctx, serverKey)
								if err := h.dispatcher.HandleReset(ctx, serverKey, pageEpoch, pageSeq); err != nil {
									log.Warn("record per-project epoch reset failed", "project", pid, "error", err)
								}
								for _, id := range projectIDs {
									projectCursors[id] = page.Cursor
									if _, iso := isolatedAt[id]; !iso {
										projectSeqs[id] = pageSeq
									}
								}
								currentEpoch = pageEpoch
								epochRotated = true
								break
							}
							if err := h.dispatcher.EnsureTail(ctx, serverKey, pageEpoch, pageSeq); err != nil {
								log.Warn("ensure per-project hook tail failed", "project", pid, "error", err)
								break
							}
							minCur, err := h.minHookCursor(ctx, serverKey, pageEpoch, pageSeq)
							if err == nil {
								seedMissingRecoveryCursors(minCur)
								projectCursors[pid] = minCur
								_, minSeq, _ := parseEventCursor(minCur)
								projectSeqs[pid] = minSeq
							} else {
								projectCursors[pid] = page.Cursor
								projectSeqs[pid] = pageSeq
							}
							if currentEpoch == "" {
								currentEpoch = pageEpoch
							}
						} else {
							projectCursors[pid] = page.Cursor
						}
						break
					}
					if ok && currentEpoch != "" && pageEpoch != currentEpoch {
						clear(pending)
						clear(backfillPending)
						clear(projectSeqs)
						clear(backfillProject)
						resetTargetSeq = 0
						resetDiagnosticPending = false
						initialRecoveryCursor = page.Cursor
						_ = h.dispatcher.Store().ClearProjectRecoveryCursors(ctx, serverKey)
						if err := h.dispatcher.HandleReset(ctx, serverKey, pageEpoch, pageSeq); err != nil {
							log.Warn("record per-project epoch reset failed", "project", pid, "error", err)
						}
						for _, id := range projectIDs {
							projectCursors[id] = page.Cursor
							if _, iso := isolatedAt[id]; !iso {
								projectSeqs[id] = pageSeq
							}
						}
						currentEpoch = pageEpoch
						epochRotated = true
						break
					}
					if ok {
						if backfillProject[pid] {
							if curEp, curSeq, curOK := parseEventCursor(projectCursors[pid]); curOK && curEp == pageEpoch {
								if sharedCur, minErr := h.minHookCursor(ctx, serverKey, pageEpoch, pageSeq); minErr == nil {
									if sharedEp, sharedSeq, sharedOK := parseEventCursor(sharedCur); sharedOK && sharedEp == pageEpoch && sharedSeq > curSeq && sharedSeq < pageSeq {
										projectCursors[pid] = sharedCur
										if currentEpoch == "" {
											currentEpoch = pageEpoch
										}
										callWait = 0
										continue
									}
								}
							}
						}
						projectSeqs[pid] = pageSeq
						if pageSeq > resetTargetSeq {
							resetTargetSeq = pageSeq
						}
						resetDiagnosticPending = true
						if currentEpoch == "" {
							currentEpoch = pageEpoch
						}
					}
					projectCursors[pid] = page.Cursor
					if backfillProject[pid] {
						finishedBackfills = append(finishedBackfills, pid)
					}
					break
				}
				if backfillProject[pid] {
					for _, ev := range page.Events {
						backfillPending[ev.Seq] = ev
						gotEvents = true
					}
					if ok {
						backfillPageSeqs[pid] = pageSeq
					}
				} else {
					for _, ev := range page.Events {
						pending[ev.Seq] = ev
						gotEvents = true
					}
				}
				projectCursors[pid] = page.Cursor
				if ok {
					projectSeqs[pid] = pageSeq
					if currentEpoch == "" {
						currentEpoch = pageEpoch
					}
				}
				if !page.HasMore {
					if backfillProject[pid] {
						finishedBackfills = append(finishedBackfills, pid)
					}
					break
				}
				callWait = 0
			}
			if epochRotated {
				break
			}
		}

		if epochRotated {
			backoff = 0
			continue
		}
		if !anySucceeded {
			backoff = nextHookBackoff(backoff)
			continue
		}
		backoff = 0

		if len(backfillPending) > 0 && currentEpoch != "" {
			bfSeqs := make([]uint64, 0, len(backfillPending))
			for seq := range backfillPending {
				bfSeqs = append(bfSeqs, seq)
			}
			slices.Sort(bfSeqs)
			bfEvents := make([]api.Event, 0, len(bfSeqs))
			for _, seq := range bfSeqs {
				bfEvents = append(bfEvents, backfillPending[seq])
			}
			if _, err := h.dispatcher.IngestBackfill(ctx, serverKey, currentEpoch, bfEvents); err != nil {
				backoff = nextHookBackoff(backoff)
				log.Warn("ingest backfill workstation hook events failed", "error", err)
				continue
			}
			clear(backfillPending)
		}
		for _, pid := range finishedBackfills {
			delete(backfillProject, pid)
			delete(backfillPageSeqs, pid)
			if err := h.dispatcher.Store().DeleteProjectRecoveryCursor(ctx, serverKey, pid); err != nil {
				log.Warn("delete project recovery cursor failed", "project", pid, "error", err)
			}
		}
		if currentEpoch != "" {
			for pid, seq := range backfillPageSeqs {
				if err := h.dispatcher.Store().AdvanceProjectRecoveryCursor(ctx, serverKey, pid, currentEpoch, seq); err != nil {
					log.Warn("advance project recovery cursor failed", "project", pid, "error", err)
				}
			}
		}

		var (
			activeCount int
			allHaveSeq  = true
			minSafeSeq  uint64
			hasSafeSeq  bool
		)
		for _, pid := range projectIDs {
			if _, iso := isolatedAt[pid]; iso {
				continue
			}
			activeCount++
			seq, ok := projectSeqs[pid]
			if !ok {
				allHaveSeq = false
				continue
			}
			if !hasSafeSeq || seq < minSafeSeq {
				minSafeSeq = seq
				hasSafeSeq = true
			}
		}

		if activeCount > 0 && allHaveSeq && hasSafeSeq && currentEpoch != "" {
			if len(pending) > 0 {
				var readySeqs []uint64
				for seq := range pending {
					if seq <= minSafeSeq {
						readySeqs = append(readySeqs, seq)
					}
				}
				if len(readySeqs) > 0 {
					slices.Sort(readySeqs)
					ready := make([]api.Event, 0, len(readySeqs))
					for _, seq := range readySeqs {
						ready = append(ready, pending[seq])
					}
					if _, err := h.dispatcher.Ingest(ctx, serverKey, currentEpoch, ready); err != nil {
						backoff = nextHookBackoff(backoff)
						log.Warn("ingest per-project workstation hook events failed", "error", err)
						continue
					}
					for _, seq := range readySeqs {
						delete(pending, seq)
					}
				}
			}
			if resetTargetSeq > 0 {
				reachedTarget := minSafeSeq >= resetTargetSeq
				recordReset := reachedTarget && resetDiagnosticPending
				if err := h.advanceCursorsToWatermark(ctx, serverKey, currentEpoch, minSafeSeq, recordReset); err != nil {
					backoff = nextHookBackoff(backoff)
					log.Warn("advance workstation hook cursors to safe watermark failed", "error", err)
					continue
				}
				if reachedTarget {
					resetTargetSeq = 0
					resetDiagnosticPending = false
				}
			} else if len(finishedBackfills) > 0 {
				if err := h.advanceCursorsToWatermark(ctx, serverKey, currentEpoch, minSafeSeq, false); err != nil {
					backoff = nextHookBackoff(backoff)
					log.Warn("advance workstation hook cursors after backfill failed", "error", err)
					continue
				}
			}
		}

		if !gotEvents {
			switch {
			case len(pending) > 0 || len(backfillPending) > 0:
				if !h.waitBackoff(ctx, min(hookPendingPollPause, h.o.HookEventWait)) {
					return
				}
			case activeCount > 1:
				if !h.waitBackoff(ctx, min(defaultPerProjectPollPause, h.o.HookEventWait)) {
					return
				}
			case h.o.HookEventWait < time.Second:
				if !h.waitBackoff(ctx, h.o.HookEventWait) {
					return
				}
			}
		}
	}
}

func (h *hookAgent) advanceCursorsToWatermark(ctx context.Context, serverKey, epoch string, safeSeq uint64, recordReset bool) error {
	cursors, err := h.dispatcher.Store().ListCursors(ctx, serverKey)
	if err != nil {
		return err
	}
	cursorByHook := make(map[string]hooks.Cursor, len(cursors))
	for _, c := range cursors {
		cursorByHook[c.HookName] = c
	}
	for _, def := range h.dispatcher.Registry().Active() {
		if !def.IsEnabled() {
			continue
		}
		cur, ok := cursorByHook[def.Name]
		if !ok || cur.Epoch != epoch {
			continue
		}
		if recordReset {
			nextSeq := max(cur.LastSeq, safeSeq)
			if _, err := h.dispatcher.Store().RecordCursorReset(ctx, serverKey, def.Name, epoch, nextSeq); err != nil {
				return err
			}
			continue
		}
		if cur.LastSeq < safeSeq {
			if _, err := h.dispatcher.Store().AdvanceCursor(ctx, serverKey, def.Name, epoch, safeSeq); err != nil {
				return err
			}
		}
	}
	return nil
}

func (h *hookAgent) pollGlobalEvents(ctx context.Context, cl *client.Client, cursor string, wait time.Duration, projects []string) (api.EventPage, error) {
	callCtx, cancel := context.WithTimeout(ctx, wait+30*time.Second)
	defer cancel()
	return cl.Events(callCtx, api.EventStreamOptions{
		Cursor:   cursor,
		Wait:     wait,
		Limit:    api.DefaultEventLimit,
		Projects: projects,
	})
}

func (h *hookAgent) pollProjectEvents(ctx context.Context, cl *client.Client, projectID, cursor string, wait time.Duration) (api.EventPage, error) {
	callCtx, cancel := context.WithTimeout(ctx, wait+30*time.Second)
	defer cancel()
	return cl.Project(projectID).EventsWithOptions(callCtx, api.EventStreamOptions{
		Cursor: cursor,
		Wait:   wait,
		Limit:  api.DefaultEventLimit,
	})
}

func (h *hookAgent) needsTailInit(ctx context.Context, serverKey string) bool {
	defs := h.dispatcher.Registry().Active()
	if len(defs) == 0 {
		return false
	}
	cursors, err := h.dispatcher.Store().ListCursors(ctx, serverKey)
	if err != nil {
		return true
	}
	have := make(map[string]struct{}, len(cursors))
	for _, c := range cursors {
		have[c.HookName] = struct{}{}
	}
	for _, def := range defs {
		if !def.IsEnabled() {
			continue
		}
		if _, ok := have[def.Name]; !ok {
			return true
		}
	}
	return false
}

func (h *hookAgent) minHookCursor(ctx context.Context, serverKey, epoch string, headSeq uint64) (string, error) {
	cursors, err := h.dispatcher.Store().ListCursors(ctx, serverKey)
	if err != nil {
		return "", err
	}
	cursorByHook := make(map[string]hooks.Cursor, len(cursors))
	for _, c := range cursors {
		cursorByHook[c.HookName] = c
	}
	var (
		minSeq uint64
		hasMin bool
	)
	for _, def := range h.dispatcher.Registry().Active() {
		if !def.IsEnabled() {
			continue
		}
		cur, ok := cursorByHook[def.Name]
		if !ok {
			continue
		}
		if cur.Epoch != epoch {
			if _, err := h.dispatcher.Store().RecordCursorReset(ctx, serverKey, def.Name, epoch, headSeq); err != nil {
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
		return fmt.Sprintf("%s:%d", epoch, headSeq), nil
	}
	return fmt.Sprintf("%s:%d", epoch, minSeq), nil
}

func parseEventCursor(cursor string) (string, uint64, bool) {
	epoch, rawSeq, ok := strings.Cut(strings.TrimSpace(cursor), ":")
	if !ok || epoch == "" || rawSeq == "" {
		return "", 0, false
	}
	seq, err := strconv.ParseUint(rawSeq, 10, 64)
	if err != nil {
		return "", 0, false
	}
	return epoch, seq, true
}

func isForbiddenError(err error) bool {
	var apiErr *api.Error
	if errors.As(err, &apiErr) {
		return apiErr.Status == http.StatusForbidden || apiErr.Code == api.CodeForbidden
	}
	return false
}

func isNotFoundError(err error) bool {
	var apiErr *api.Error
	if errors.As(err, &apiErr) {
		return apiErr.Status == http.StatusNotFound || apiErr.Code == api.CodeNotFound
	}
	return false
}

func isInvalidRequestError(err error) bool {
	var apiErr *api.Error
	if errors.As(err, &apiErr) {
		return apiErr.Status == http.StatusBadRequest || apiErr.Code == api.CodeInvalidRequest
	}
	return false
}

func isNotReadyError(err error) bool {
	var apiErr *api.Error
	if errors.As(err, &apiErr) {
		return apiErr.Status == http.StatusServiceUnavailable || apiErr.Code == api.CodeNotReady
	}
	return false
}

func shouldFallbackToPerProject(err error) bool {
	return isForbiddenError(err) || isNotFoundError(err) || isInvalidRequestError(err)
}

func isIsolatableProjectError(err error) bool {
	return isNotFoundError(err) || isForbiddenError(err) || isNotReadyError(err)
}

func nextHookBackoff(current time.Duration) time.Duration {
	if current <= 0 {
		return hookEventMinBackoff
	}
	return min(current*2, hookEventMaxBackoff)
}
