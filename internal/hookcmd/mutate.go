package hookcmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/hooks"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server/eventstore"
	"github.com/dualface/kander/v2/internal/servicectl"
)

type retryOptions struct {
	deliveryID int64
	hookName   string
	dead       bool
	scope      string
	dataDir    string
}

func parseRetryOptions(args []string, hookName string, dead, hasHook bool, scope, dataDir string) (retryOptions, error) {
	if len(args) == 1 {
		if hasHook || dead {
			return retryOptions{}, usageErrorf("hook.retry_args_conflict")
		}
		id, err := parsePositiveInt64(args[0])
		if err != nil {
			return retryOptions{}, usageErrorf("hook.invalid_delivery_id", args[0])
		}
		return retryOptions{
			deliveryID: id,
			scope:      scope,
			dataDir:    dataDir,
		}, nil
	}
	if !hasHook || strings.TrimSpace(hookName) == "" || !dead {
		return retryOptions{}, usageErrorf("hook.retry_requires_target")
	}
	return retryOptions{
		hookName: strings.TrimSpace(hookName),
		dead:     true,
		scope:    scope,
		dataDir:  dataDir,
	}, nil
}

type retryResult struct {
	Scope       string  `json:"scope"`
	Online      bool    `json:"online"`
	Requeued    int     `json:"requeued"`
	DeliveryIDs []int64 `json:"delivery_ids"`
}

func runRetry(opts retryOptions, out, diagnostics io.Writer) error {
	dataDir, err := resolveDataDir(opts.dataDir)
	if err != nil {
		return fail(diagnostics, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), hookOpTimeout)
	defer cancel()

	resolvedScope := opts.scope
	if resolvedScope == "" {
		if opts.hookName != "" {
			resolved, err := resolveNamedHook(ctx, opts.hookName, "", dataDir)
			if err != nil {
				var ue *command.UsageError
				if errors.As(err, &ue) {
					return err
				}
				return fail(diagnostics, err)
			}
			resolvedScope = resolved.scope
		} else {
			return usageErrorf("hook.retry_scope_required")
		}
	}

	var (
		ids    []int64
		online bool
	)

	if resolvedScope == scopeServer {
		info, isOnline, err := resolveOnlineServer(ctx, dataDir)
		if err != nil {
			return fail(diagnostics, err)
		}
		if isOnline {
			online = true
			req := api.ServerHookRetryRequest{
				HookName: opts.hookName,
				Dead:     opts.dead,
			}
			if opts.deliveryID > 0 {
				req.DeliveryIDs = []int64{opts.deliveryID}
			}
			res, err := servicectl.HookRetry(ctx, info, req)
			if err != nil {
				return fail(diagnostics, err)
			}
			ids = res.DeliveryIDs
		} else {
			unlock, held, err := acquireServerLockNoWait(dataDir)
			if err != nil {
				return fail(diagnostics, err)
			}
			if !held {
				return failCoded(diagnostics, "server_in_use", errors.New(config.Text("hook.server_lock_held", dataDir)))
			}
			defer func() { _ = unlock() }()
			ids, err = requeueOfflineStore(ctx, filepath.Join(dataDir, hooks.DispatchDBName), serverHookKey, opts)
			if err != nil {
				return fail(diagnostics, err)
			}
		}
	} else {
		home, err := clientHomeDir()
		if err != nil {
			return fail(diagnostics, err)
		}
		ids, err = requeueOfflineStore(ctx, filepath.Join(home, hooks.DispatchDBName), "", opts)
		if err != nil {
			return fail(diagnostics, err)
		}
	}

	if ids == nil {
		ids = []int64{}
	}
	res := retryResult{
		Scope:       resolvedScope,
		Online:      online,
		Requeued:    len(ids),
		DeliveryIDs: ids,
	}
	if command.JSON() {
		return command.Exit(command.Result(res))
	}
	fmt.Fprintln(out, config.Text("hook.retry_done", res.Scope, res.Requeued))
	return nil
}

func requeueOfflineStore(ctx context.Context, dbPath, serverKey string, opts retryOptions) ([]int64, error) {
	store, err := hooks.OpenStore(dbPath, nowFunc)
	if err != nil {
		return nil, err
	}
	defer store.Close()

	req := hooks.RequeueRequest{
		ServerKey: serverKey,
		HookName:  opts.hookName,
		Dead:      opts.dead,
	}
	if opts.deliveryID > 0 {
		req.DeliveryIDs = []int64{opts.deliveryID}
	}
	return store.RequeueDeliveries(ctx, req)
}

type replayOptions struct {
	name      string
	eventID   string
	since     *time.Time
	until     *time.Time
	limit     int
	scope     string
	serverURL string
	hasServer bool
	dataDir   string
}

func parseReplayOptions(name, eventID, sinceRaw, untilRaw string, limit int, scope, serverURL, dataDir string, hasEventID, hasSince, hasUntil, hasServer bool) (replayOptions, error) {
	if limit < 1 || limit > maxReplayLimit {
		return replayOptions{}, usageErrorf("hook.invalid_limit", limit, maxReplayLimit)
	}
	if hasEventID == hasSince {
		return replayOptions{}, usageErrorf("hook.replay_selector_required")
	}
	if hasEventID {
		trimmed := strings.TrimSpace(eventID)
		if trimmed == "" {
			return replayOptions{}, usageErrorf("hook.replay_event_id_empty")
		}
		if _, seq, ok := eventstore.ParseCursor(trimmed); !ok || seq == 0 {
			return replayOptions{}, usageErrorf("hook.invalid_event_id", trimmed)
		}
		if hasUntil {
			return replayOptions{}, usageErrorf("hook.replay_until_requires_since")
		}
	}
	var sincePtr, untilPtr *time.Time
	if hasSince {
		t, err := parseTimestamp(sinceRaw)
		if err != nil {
			return replayOptions{}, usageErrorf("hook.invalid_time", "--since", sinceRaw)
		}
		sincePtr = &t
	}
	if hasUntil {
		t, err := parseTimestamp(untilRaw)
		if err != nil {
			return replayOptions{}, usageErrorf("hook.invalid_time", "--until", untilRaw)
		}
		untilPtr = &t
		if sincePtr != nil && sincePtr.After(*untilPtr) {
			return replayOptions{}, usageErrorf("hook.replay_since_after_until")
		}
	}
	if scope == scopeServer && hasServer {
		return replayOptions{}, usageErrorf("hook.replay_server_flag_worker_only")
	}
	return replayOptions{
		name:      name,
		eventID:   strings.TrimSpace(eventID),
		since:     sincePtr,
		until:     untilPtr,
		limit:     limit,
		scope:     scope,
		serverURL: strings.TrimSpace(serverURL),
		hasServer: hasServer,
		dataDir:   dataDir,
	}, nil
}

func parseTimestamp(raw string) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, errors.New("empty timestamp")
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC(), nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, err
	}
	return t.UTC(), nil
}

type replayResult struct {
	Scope       string  `json:"scope"`
	Hook        string  `json:"hook"`
	Enqueued    int     `json:"enqueued"`
	DeliveryIDs []int64 `json:"delivery_ids"`
}

func directoryLoadError(reports []hooks.LoadReport, hooksDir string) error {
	cleanDir := filepath.Clean(hooksDir)
	for _, rep := range reports {
		if rep.Name == "" && rep.Err != nil && filepath.Clean(rep.Path) == cleanDir {
			return rep.Err
		}
	}
	return nil
}

func resolveReplayScope(ctx context.Context, name, scope, dataDir string) (string, hooks.LoadReport, error) {
	switch scope {
	case scopeWorker:
		reps, _, err := loadWorkerReports()
		if err != nil {
			return "", hooks.LoadReport{}, err
		}
		found, ok := findReport(reps, name)
		if !ok {
			return "", hooks.LoadReport{}, errors.New(config.Text("hook.not_found_in_scope", name, scopeWorker))
		}
		return scopeWorker, found, nil
	case scopeServer:
		return scopeServer, hooks.LoadReport{}, nil
	default:
		workerReps, _, err := loadWorkerReports()
		if err != nil {
			return "", hooks.LoadReport{}, err
		}
		wRep, wOK := findReport(workerReps, name)

		var sOK bool
		_, online, foundOnline, onlineErr := loadOnlineServerHook(ctx, dataDir, name)
		if onlineErr != nil {
			return "", hooks.LoadReport{}, usageErrorf("hook.replay_scope_ambiguous_server_unknown", name)
		}
		if online {
			sOK = foundOnline
		} else {
			serverReps, hooksDir, offlineErr := loadOfflineServerReports(dataDir)
			if offlineErr != nil || directoryLoadError(serverReps, hooksDir) != nil {
				return "", hooks.LoadReport{}, usageErrorf("hook.replay_scope_ambiguous_server_unknown", name)
			}
			_, sOK = findReport(serverReps, name)
		}
		switch {
		case wOK && sOK:
			return "", hooks.LoadReport{}, usageErrorf("hook.ambiguous_scope", name)
		case wOK:
			return scopeWorker, wRep, nil
		case sOK:
			return scopeServer, hooks.LoadReport{}, nil
		default:
			return "", hooks.LoadReport{}, errors.New(config.Text("hook.not_found", name))
		}
	}
}

func runReplay(opts replayOptions, out, diagnostics io.Writer) error {
	dataDir, err := resolveDataDir(opts.dataDir)
	if err != nil {
		return fail(diagnostics, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), hookOpTimeout)
	defer cancel()

	resolvedScope, rep, err := resolveReplayScope(ctx, opts.name, opts.scope, dataDir)
	if err != nil {
		var ue *command.UsageError
		if errors.As(err, &ue) {
			return err
		}
		return fail(diagnostics, err)
	}
	if resolvedScope == scopeServer && opts.hasServer {
		return usageErrorf("hook.replay_server_flag_worker_only")
	}

	var ids []int64
	if resolvedScope == scopeServer {
		ids, err = runServerOfflineReplay(ctx, dataDir, opts)
	} else {
		if rep.Err != nil || rep.Def == nil {
			return fail(diagnostics, fmt.Errorf("%s", config.Text("hook.invalid_definition", opts.name, rep.Err)))
		}
		ids, err = runWorkerReplay(ctx, *rep.Def, opts)
	}
	if err != nil {
		var f *command.Failure
		if errors.As(err, &f) {
			return failCoded(diagnostics, f.Code, f.Err)
		}
		return fail(diagnostics, err)
	}
	if ids == nil {
		ids = []int64{}
	}
	res := replayResult{
		Scope:       resolvedScope,
		Hook:        opts.name,
		Enqueued:    len(ids),
		DeliveryIDs: ids,
	}
	if command.JSON() {
		return command.Exit(command.Result(res))
	}
	fmt.Fprintln(out, config.Text("hook.replay_done", res.Scope, res.Hook, res.Enqueued))
	return nil
}

func runServerOfflineReplay(ctx context.Context, dataDir string, opts replayOptions) ([]int64, error) {
	unlock, held, err := acquireServerLockNoWait(dataDir)
	if err != nil {
		return nil, err
	}
	if !held {
		return nil, command.Coded("server_in_use", errors.New(config.Text("hook.replay_server_running", dataDir)))
	}
	defer func() { _ = unlock() }()

	serverReps, hooksDir, err := loadOfflineServerReports(dataDir)
	if err != nil {
		return nil, err
	}
	if dirErr := directoryLoadError(serverReps, hooksDir); dirErr != nil {
		return nil, dirErr
	}
	rep, ok := findReport(serverReps, opts.name)
	if !ok {
		return nil, errors.New(config.Text("hook.not_found_in_scope", opts.name, scopeServer))
	}
	if rep.Err != nil || rep.Def == nil {
		return nil, fmt.Errorf("%s", config.Text("hook.invalid_definition", opts.name, rep.Err))
	}
	def := *rep.Def

	evStore, err := eventstore.Open(dataDir, nowFunc)
	if err != nil {
		return nil, err
	}
	defer evStore.Close()

	matched, err := queryLocalEventStoreForReplay(ctx, evStore, def, opts)
	if err != nil {
		return nil, err
	}
	if len(matched) == 0 {
		return nil, nil
	}

	dispatchStore, err := hooks.OpenStore(filepath.Join(dataDir, hooks.DispatchDBName), nowFunc)
	if err != nil {
		return nil, err
	}
	defer dispatchStore.Close()

	return dispatchStore.EnqueueReplay(ctx, serverHookKey, def.Name, def.Mode, matched, def.EffectiveMaxAttempts())
}

func queryLocalEventStoreForReplay(ctx context.Context, store *eventstore.Store, def hooks.Definition, opts replayOptions) ([]api.Event, error) {
	if opts.eventID != "" {
		wantEpoch, wantSeq, ok := eventstore.ParseCursor(opts.eventID)
		if !ok || wantSeq == 0 {
			return nil, nil
		}
		if wantEpoch != store.Epoch() {
			return nil, nil
		}
		page, err := store.QueryHistory(ctx, eventstore.HistoryRequest{
			Order:    "asc",
			AfterSeq: wantSeq - 1,
			Limit:    1,
		})
		if err != nil {
			return nil, err
		}
		for _, ev := range page.Events {
			if ev.EventID == opts.eventID {
				if ok, _ := hooks.Matches(def, serverHookKey, ev); ok {
					return []api.Event{ev}, nil
				}
			}
		}
		return nil, nil
	}

	var (
		matched  []api.Event
		afterSeq uint64
	)
	for len(matched) < opts.limit {
		page, err := store.QueryHistory(ctx, eventstore.HistoryRequest{
			Types:    def.Match.Events,
			Since:    opts.since,
			Until:    opts.until,
			AfterSeq: afterSeq,
			Order:    "asc",
			Limit:    min(api.MaxEventLimit, max(opts.limit-len(matched), 100)),
		})
		if err != nil {
			return nil, err
		}
		for _, ev := range page.Events {
			if ok, _ := hooks.Matches(def, serverHookKey, ev); ok {
				matched = append(matched, ev)
				if len(matched) >= opts.limit {
					break
				}
			}
		}
		if !page.HasMore || page.NextAfterSeq <= afterSeq {
			break
		}
		afterSeq = page.NextAfterSeq
	}
	return matched, nil
}

func runWorkerReplay(ctx context.Context, def hooks.Definition, opts replayOptions) ([]int64, error) {
	home, err := clientHomeDir()
	if err != nil {
		return nil, err
	}
	hostRec, err := remote.ReadHostRecord(home)
	if err != nil {
		return nil, err
	}

	var servers []string
	if opts.serverURL != "" {
		servers = []string{opts.serverURL}
	} else {
		for _, rawURL := range hostRec.ServerURLs() {
			if len(def.Match.Servers) == 0 || matchesServerFilter(def.Match.Servers, rawURL) {
				servers = append(servers, rawURL)
			}
		}
	}
	if len(servers) == 0 {
		return nil, errors.New(config.Text("hook.replay_no_servers", def.Name))
	}

	clientID, err := remote.ClientID(home)
	if err != nil {
		return nil, err
	}

	var batches []hooks.ReplayBatch
	remaining := opts.limit
	for _, srvURL := range servers {
		if remaining <= 0 {
			break
		}
		c, err := client.New(srvURL, clientID)
		if err != nil {
			return nil, err
		}
		events, err := fetchWorkerReplayEvents(ctx, c, srvURL, hostRec, def, opts, remaining)
		if err != nil {
			return nil, err
		}
		if len(events) == 0 {
			continue
		}
		batches = append(batches, hooks.ReplayBatch{
			ServerKey: srvURL,
			Events:    events,
		})
		remaining -= len(events)
	}
	if len(batches) == 0 {
		return nil, nil
	}

	dispatchStore, err := hooks.OpenStore(filepath.Join(home, hooks.DispatchDBName), nowFunc)
	if err != nil {
		return nil, err
	}
	defer dispatchStore.Close()

	return dispatchStore.EnqueueReplayBatch(ctx, def.Name, def.Mode, batches, def.EffectiveMaxAttempts())
}

func fetchWorkerReplayEvents(ctx context.Context, c *client.Client, serverURL string, hostRec remote.HostRecord, def hooks.Definition, opts replayOptions, limit int) ([]api.Event, error) {
	events, err := queryHistoryEndpoint(ctx, func(ctx context.Context, q api.EventHistoryOptions) (api.EventHistoryPage, error) {
		return c.EventsHistory(ctx, q)
	}, serverURL, def, opts, limit)
	if err == nil {
		return events, nil
	}
	if !isForbiddenError(err) {
		return nil, err
	}

	normTarget := hooks.NormalizeServerKey(serverURL)
	var projects []string
	for _, reg := range hostRec.Projects {
		if hooks.NormalizeServerKey(reg.ServerURL) == normTarget {
			projects = append(projects, reg.Project)
		}
	}
	slices.Sort(projects)
	projects = slices.Compact(projects)
	if len(projects) == 0 {
		return nil, err
	}

	seen := map[string]struct{}{}
	var combined []api.Event
	for _, projName := range projects {
		projID := api.ProjectID(projName)
		projEvents, pErr := queryHistoryEndpoint(ctx, func(ctx context.Context, q api.EventHistoryOptions) (api.EventHistoryPage, error) {
			return c.Project(projID).EventsHistory(ctx, q)
		}, serverURL, def, opts, limit)
		if pErr != nil {
			return nil, pErr
		}
		for _, ev := range projEvents {
			if _, dup := seen[ev.EventID]; dup {
				continue
			}
			seen[ev.EventID] = struct{}{}
			combined = append(combined, ev)
		}
	}
	slices.SortFunc(combined, func(a, b api.Event) int {
		if c := cmp.Compare(a.Seq, b.Seq); c != 0 {
			return c
		}
		return cmp.Compare(a.EventID, b.EventID)
	})
	if len(combined) > limit {
		combined = combined[:limit]
	}
	return combined, nil
}

func queryHistoryEndpoint(
	ctx context.Context,
	fetch func(context.Context, api.EventHistoryOptions) (api.EventHistoryPage, error),
	serverURL string,
	def hooks.Definition,
	opts replayOptions,
	limit int,
) ([]api.Event, error) {
	if opts.eventID != "" {
		_, wantSeq, ok := eventstore.ParseCursor(opts.eventID)
		if !ok || wantSeq == 0 {
			return nil, nil
		}
		page, err := fetch(ctx, api.EventHistoryOptions{
			Order:    "asc",
			AfterSeq: wantSeq - 1,
			Limit:    1,
		})
		if err != nil {
			return nil, err
		}
		for _, ev := range page.Events {
			if ev.EventID == opts.eventID {
				if matched, _ := hooks.Matches(def, serverURL, ev); matched {
					return []api.Event{ev}, nil
				}
			}
		}
		return nil, nil
	}

	var (
		matched  []api.Event
		afterSeq uint64
	)
	for len(matched) < limit {
		page, err := fetch(ctx, api.EventHistoryOptions{
			Types:    def.Match.Events,
			Since:    opts.since,
			Until:    opts.until,
			AfterSeq: afterSeq,
			Order:    "asc",
			Limit:    min(api.MaxEventLimit, max(limit-len(matched), 100)),
		})
		if err != nil {
			return nil, err
		}
		for _, ev := range page.Events {
			if ok, _ := hooks.Matches(def, serverURL, ev); ok {
				matched = append(matched, ev)
				if len(matched) >= limit {
					break
				}
			}
		}
		if !page.HasMore || page.NextAfterSeq <= afterSeq {
			break
		}
		afterSeq = page.NextAfterSeq
	}
	return matched, nil
}

func isForbiddenError(err error) bool {
	if api.IsCode(err, api.CodeForbidden) {
		return true
	}
	var apiErr *api.Error
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusForbidden
}

func matchesServerFilter(allowed []string, rawURL string) bool {
	norm := hooks.NormalizeServerKey(rawURL)
	return slices.ContainsFunc(allowed, func(candidate string) bool {
		return hooks.NormalizeServerKey(candidate) == norm
	})
}
