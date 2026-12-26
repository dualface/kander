package web

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/hooks"
)

type hookDefProblem struct {
	Field   string `json:"field,omitempty"`
	Message string `json:"message"`
}

type hookValidationError struct {
	problems []hookDefProblem
}

func (e *hookValidationError) Error() string { return "the hook definition is invalid" }

var hookKnownFields = map[string]bool{
	"schema_version": true, "name": true, "display_name": true, "enabled": true, "mode": true, "match": true,
	"concurrency": true, "ignore_self": true, "max_hop": true, "webhook": true, "exec": true, "retry": true,
}

var hookFieldRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.\[\]"]*`)

func guessHookField(message string) string {
	token := hookFieldRe.FindString(message)
	token = strings.TrimRight(token, ".")
	head, _, _ := strings.Cut(token, ".")
	head, _, _ = strings.Cut(head, "[")
	if hookKnownFields[head] {
		return token
	}
	return ""
}

func decodeHookDefinition(raw json.RawMessage, sc *hookScrubber) (hooks.Definition, []hookDefProblem) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || trimmed[0] != '{' {
		return hooks.Definition{}, []hookDefProblem{{Field: "definition", Message: "definition must be a JSON object"}}
	}
	var def hooks.Definition
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&def); err != nil {
		message := sc.text(err.Error())
		field := ""
		if rest, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
			field = strings.Trim(rest, `"`)
		}
		return hooks.Definition{}, []hookDefProblem{{Field: field, Message: message}}
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return hooks.Definition{}, []hookDefProblem{{Message: "unexpected trailing JSON content"}}
	}
	return def, nil
}

func mergeRedactedValues(def *hooks.Definition, existing *hooks.Definition) []hookDefProblem {
	var problems []hookDefProblem
	flag := func(field, value string) {
		if containsRedactionMarker(value) {
			problems = append(problems, hookDefProblem{Field: field, Message: "the value contains the redaction placeholder; send the real value or an unchanged redacted value of an existing hook"})
		}
	}
	if def.Webhook != nil {
		if existing != nil && existing.Webhook != nil && def.Webhook.URL == hooks.SanitizeWebhookURLForError(existing.Webhook.URL) {
			def.Webhook.URL = existing.Webhook.URL
		}
		flag("webhook.url", def.Webhook.URL)
		for _, k := range slices.Sorted(maps.Keys(def.Webhook.Headers)) {
			v := def.Webhook.Headers[k]
			if existing != nil && existing.Webhook != nil {
				if old, ok := existing.Webhook.Headers[k]; ok && v == hooks.SanitizeHeaderValue(k, old) {
					def.Webhook.Headers[k] = old
					continue
				}
			}
			flag("webhook.headers."+k, v)
		}
	}
	if def.Exec != nil {
		for _, k := range slices.Sorted(maps.Keys(def.Exec.Env)) {
			v := def.Exec.Env[k]
			if existing != nil && existing.Exec != nil {
				if old, ok := existing.Exec.Env[k]; ok && v == hooks.SanitizeEnvValue(k, old) {
					def.Exec.Env[k] = old
					continue
				}
			}
			flag("exec.env."+k, v)
		}
		for i, arg := range def.Exec.Command {
			flag("exec.command["+strconv.Itoa(i)+"]", arg)
		}
	}
	flag("display_name", def.DisplayName)
	return problems
}

type hookPutResult struct {
	Scope       string     `json:"scope"`
	Name        string     `json:"name"`
	Created     bool       `json:"created"`
	Hook        hookDetail `json:"hook"`
	Reload      string     `json:"reload"`
	ReloadError string     `json:"reload_error,omitempty"`
}

func (t hookTarget) ensureWritable(name string) (fs.Kind, bool, error) {
	if info, err := os.Lstat(t.dir); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", false, newStatusError(http.StatusConflict, "unsafe_path", "the hooks directory is a symbolic link; refusing to write through it")
	}
	kind, exists, err := t.entryKind(name)
	if err != nil {
		return "", false, err
	}
	if exists && kind != fs.KindFile {
		return "", false, newStatusError(http.StatusConflict, "unsafe_path", "the hook file is a symbolic link or not a regular file; refusing to touch it")
	}
	return kind, exists, nil
}

func (m *hookManager) put(ctx context.Context, scope, name string, raw json.RawMessage) (hookPutResult, error) {
	t, err := m.target(ctx, scope)
	if err != nil {
		return hookPutResult{}, err
	}
	hookWriteMu.Lock()
	defer hookWriteMu.Unlock()
	_, exists, err := t.ensureWritable(name)
	if err != nil {
		return hookPutResult{}, err
	}
	sc := m.scrubber()
	def, problems := decodeHookDefinition(raw, sc)
	if len(problems) > 0 {
		return hookPutResult{}, &hookValidationError{problems: problems}
	}
	if def.Name == "" {
		def.Name = name
	}
	if def.Name != name {
		return hookPutResult{}, &hookValidationError{problems: []hookDefProblem{{Field: "name", Message: "name must equal the name in the URL"}}}
	}
	var existing *hooks.Definition
	if exists {
		for _, rep := range t.registry().Load() {
			if rep.Name == name && rep.Def != nil {
				existing = rep.Def
			}
		}
	}
	if problems := mergeRedactedValues(&def, existing); len(problems) > 0 {
		return hookPutResult{}, &hookValidationError{problems: problems}
	}
	data, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		return hookPutResult{}, err
	}
	data = append(data, '\n')
	defDir, err := filepath.Abs(t.dir)
	if err != nil {
		return hookPutResult{}, err
	}
	path := t.path(name)
	if _, err := hooks.ParseDefinition(path, name, defDir, data, t.opts); err != nil {
		sc.add(hookSecretValues(def, m.lookupEnv)...)
		message := sc.text(strings.TrimPrefix(err.Error(), path+": "))
		return hookPutResult{}, &hookValidationError{problems: []hookDefProblem{{Field: guessHookField(message), Message: message}}}
	}
	if _, statErr := os.Lstat(t.dir); os.IsNotExist(statErr) {
		if err := fs.EnsureInheritedDirectoryPath(t.dir); err != nil {
			return hookPutResult{}, err
		}
	}
	if err := fs.WriteTextAtomic(t.root, path, string(data), true); err != nil {
		return hookPutResult{}, err
	}
	detail, err := m.detailOf(ctx, t, name)
	if err != nil {
		return hookPutResult{}, err
	}
	result := hookPutResult{Scope: scope, Name: name, Created: !exists, Hook: detail}
	result.Reload, result.ReloadError = m.afterWrite(ctx, t)
	return result, nil
}

func (m *hookManager) afterWrite(ctx context.Context, t hookTarget) (string, string) {
	if t.scope == hookScopeWorker {
		return "worker_poll", ""
	}
	if !t.state.Online {
		return "server_offline", ""
	}
	if _, err := m.admin.Reload(ctx, t.state.Info); err != nil {
		return "server_reload_failed", m.scrubber().text(err.Error())
	}
	return "server_reloaded", ""
}

type hookDeleteResult struct {
	Scope       string `json:"scope"`
	Name        string `json:"name"`
	Deleted     bool   `json:"deleted"`
	Reload      string `json:"reload"`
	ReloadError string `json:"reload_error,omitempty"`
}

func (m *hookManager) remove(ctx context.Context, scope, name string) (hookDeleteResult, error) {
	t, err := m.target(ctx, scope)
	if err != nil {
		return hookDeleteResult{}, err
	}
	hookWriteMu.Lock()
	defer hookWriteMu.Unlock()
	_, exists, err := t.ensureWritable(name)
	if err != nil {
		return hookDeleteResult{}, err
	}
	if !exists {
		return hookDeleteResult{}, newStatusError(http.StatusNotFound, "not_found", "hook not found in scope "+scope)
	}
	removed, err := fs.RemoveRegularFileIfExists(t.root, t.path(name))
	if err != nil {
		return hookDeleteResult{}, err
	}
	if !removed {
		return hookDeleteResult{}, newStatusError(http.StatusNotFound, "not_found", "hook not found in scope "+scope)
	}
	result := hookDeleteResult{Scope: scope, Name: name, Deleted: true}
	result.Reload, result.ReloadError = m.afterWrite(ctx, t)
	return result, nil
}

type hookReloadItem struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
	Mode        string `json:"mode,omitempty"`
	Enabled     bool   `json:"enabled"`
	Active      bool   `json:"active"`
	Error       string `json:"error,omitempty"`
}

type hookReloadResult struct {
	Scope    string           `json:"scope"`
	Online   bool             `json:"online"`
	Loaded   int              `json:"loaded"`
	Failed   int              `json:"failed"`
	Hooks    []hookReloadItem `json:"hooks"`
	Warnings []string         `json:"warnings"`
}

func (m *hookManager) reload(ctx context.Context, scope string) (hookReloadResult, error) {
	t, err := m.target(ctx, scope)
	if err != nil {
		return hookReloadResult{}, err
	}
	out := hookReloadResult{Scope: scope, Hooks: []hookReloadItem{}, Warnings: []string{}}
	if scope == hookScopeServer && t.state.Online {
		res, err := m.admin.Reload(ctx, t.state.Info)
		if err != nil {
			return out, adminError(m.scrubber(), err)
		}
		sc := m.scrubber()
		out.Online, out.Loaded, out.Failed = true, res.Loaded, res.Failed
		for _, item := range res.Hooks {
			out.Hooks = append(out.Hooks, hookReloadItem{Name: item.Name, DisplayName: sc.clean(item.DisplayName), Mode: item.Mode, Enabled: item.Enabled, Active: item.Active, Error: sc.text(item.Error)})
		}
		return out, nil
	}
	reports := t.registry().Load()
	sc := m.scrubberFor(reports)
	for _, rep := range reports {
		if rep.Name == "" {
			if rep.Err != nil {
				out.Failed++
				out.Warnings = append(out.Warnings, sc.text(rep.Err.Error()))
			}
			continue
		}
		item := hookReloadItem{Name: rep.Name, DisplayName: sc.clean(rep.DisplayName), Mode: rep.Mode, Enabled: rep.Enabled, Active: rep.Active}
		if rep.Err != nil {
			out.Failed++
			item.Error = sc.text(strings.TrimPrefix(rep.Err.Error(), rep.Path+": "))
		} else {
			out.Loaded++
		}
		out.Hooks = append(out.Hooks, item)
	}
	return out, nil
}

func adminError(sc *hookScrubber, err error) error {
	var remote *api.Error
	if errors.As(err, &remote) && remote.Status >= 400 && remote.Status < 500 {
		return newStatusError(http.StatusBadGateway, "server_admin_failed", sc.text(remote.Message))
	}
	return newStatusError(http.StatusBadGateway, "server_admin_failed", sc.text(err.Error()))
}

type hookRetryInput struct {
	Scope      string `json:"scope"`
	DeliveryID int64  `json:"delivery_id,omitempty"`
	HookName   string `json:"hook_name,omitempty"`
	AllDLQ     bool   `json:"all_dlq,omitempty"`
}

type hookRetryResult struct {
	Scope       string  `json:"scope"`
	Online      bool    `json:"online"`
	Requeued    int     `json:"requeued"`
	DeliveryIDs []int64 `json:"delivery_ids"`
}

func (in hookRetryInput) validate() error {
	if in.Scope != hookScopeWorker && in.Scope != hookScopeServer {
		return newStatusError(http.StatusBadRequest, "invalid_scope", "scope must be worker or server")
	}
	if in.HookName != "" && !hooks.ValidHookName(in.HookName) {
		return newStatusError(http.StatusBadRequest, "invalid_name", "hook_name is not a valid hook name")
	}
	if in.DeliveryID < 0 {
		return newStatusError(http.StatusBadRequest, "invalid_request", "delivery_id must be positive")
	}
	switch {
	case in.DeliveryID > 0 && (in.AllDLQ || in.HookName != ""):
		return newStatusError(http.StatusBadRequest, "invalid_request", "delivery_id cannot be combined with hook_name or all_dlq")
	case in.DeliveryID == 0 && !in.AllDLQ:
		return newStatusError(http.StatusBadRequest, "invalid_request", "send delivery_id, or all_dlq=true with an optional hook_name")
	}
	return nil
}

func (m *hookManager) retry(ctx context.Context, in hookRetryInput) (hookRetryResult, error) {
	t, err := m.target(ctx, in.Scope)
	if err != nil {
		return hookRetryResult{}, err
	}
	out := hookRetryResult{Scope: in.Scope, DeliveryIDs: []int64{}}
	var ids []int64
	req := hooks.RequeueRequest{ServerKey: t.serverKey(), HookName: in.HookName, Dead: in.AllDLQ}
	if in.DeliveryID > 0 {
		req.DeliveryIDs = []int64{in.DeliveryID}
	}
	switch {
	case in.Scope == hookScopeServer && t.state.Online:
		out.Online = true
		res, err := m.admin.Retry(ctx, t.state.Info, api.ServerHookRetryRequest{DeliveryIDs: req.DeliveryIDs, HookName: in.HookName, Dead: in.AllDLQ})
		if err != nil {
			return out, adminError(m.scrubber(), err)
		}
		ids = res.DeliveryIDs
	case in.Scope == hookScopeServer:
		unlock, held, err := m.lockServer(t.state.DataDir)
		if err != nil {
			return out, adminError(m.scrubber(), err)
		}
		if !held {
			return out, newStatusError(http.StatusConflict, "server_in_use", "the server data directory is locked by another process")
		}
		defer func() { _ = unlock() }()
		ids, err = m.requeueStore(ctx, t, req)
		if err != nil {
			return out, err
		}
	default:
		ids, err = m.requeueStore(ctx, t, req)
		if err != nil {
			return out, err
		}
	}
	if ids != nil {
		out.DeliveryIDs = ids
	}
	out.Requeued = len(out.DeliveryIDs)
	return out, nil
}

func (m *hookManager) requeueStore(ctx context.Context, t hookTarget, req hooks.RequeueRequest) ([]int64, error) {
	snap, err := hooks.InspectReadOnly(ctx, t.dbPath, hooks.InspectOptions{ServerKey: t.serverKey(), Limit: 1})
	if err != nil {
		return nil, newStatusError(http.StatusInternalServerError, "dispatch_store_failed", m.scrubber().text(err.Error()))
	}
	if !snap.Exists {
		return nil, nil
	}
	store, err := hooks.OpenStore(t.dbPath, m.now)
	if err != nil {
		return nil, newStatusError(http.StatusInternalServerError, "dispatch_store_failed", m.scrubber().text(err.Error()))
	}
	defer store.Close()
	ids, err := store.RequeueDeliveries(ctx, req)
	if err != nil {
		return nil, newStatusError(http.StatusInternalServerError, "dispatch_store_failed", m.scrubber().text(err.Error()))
	}
	return ids, nil
}

type hookDeliveryView struct {
	Scope          string `json:"scope"`
	ID             int64  `json:"id"`
	ServerKey      string `json:"server_key"`
	HookName       string `json:"hook_name"`
	EventID        string `json:"event_id"`
	Seq            uint64 `json:"seq"`
	EventType      string `json:"event_type"`
	ProjectID      string `json:"project_id,omitempty"`
	Status         string `json:"status"`
	Dead           bool   `json:"dead"`
	Attempts       int    `json:"attempts"`
	MaxAttempts    int    `json:"max_attempts"`
	NextAttemptAt  string `json:"next_attempt_at,omitempty"`
	LastStatusCode int    `json:"last_status_code,omitempty"`
	LastError      string `json:"last_error,omitempty"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
}

type hookDeliveryQuery struct {
	Scope    string
	HookName string
	Status   string
	Limit    int
}

type hookDeliveries struct {
	Deliveries           []hookDeliveryView `json:"deliveries"`
	ServerScopeAvailable bool               `json:"server_scope_available"`
	Warnings             []string           `json:"warnings"`
}

func formatHookTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.Format("2006-01-02T15:04:05.000Z07:00")
}

func (m *hookManager) deliveries(ctx context.Context, q hookDeliveryQuery) (hookDeliveries, error) {
	out := hookDeliveries{Deliveries: []hookDeliveryView{}, Warnings: []string{}}
	var views []hookDeliveryView
	collect := func(t hookTarget, items []api.ServerHookDelivery) {
		reports := t.registry().Load()
		sc := m.scrubberFor(reports)
		for _, d := range items {
			views = append(views, hookDeliveryView{
				Scope: t.scope, ID: d.ID, ServerKey: sc.text(d.ServerKey), HookName: d.HookName, EventID: d.EventID, Seq: d.Seq,
				EventType: d.EventType, ProjectID: d.ProjectID, Status: d.Status, Dead: d.Status == hooks.DeliveryStatusDead,
				Attempts: d.Attempts, MaxAttempts: d.MaxAttempts, NextAttemptAt: formatHookTime(d.NextAttemptAt),
				LastStatusCode: d.LastStatusCode, LastError: sc.text(d.LastError),
				CreatedAt: formatHookTime(d.CreatedAt), UpdatedAt: formatHookTime(d.UpdatedAt),
			})
		}
	}
	if q.Scope == hookScopeWorker || q.Scope == hookScopeAll {
		t, err := m.target(ctx, hookScopeWorker)
		if err != nil {
			return out, err
		}
		snap, err := hooks.InspectReadOnly(ctx, t.dbPath, hooks.InspectOptions{HookName: q.HookName, Status: q.Status, Limit: q.Limit})
		if err != nil {
			return out, newStatusError(http.StatusInternalServerError, "dispatch_store_failed", m.scrubber().text(err.Error()))
		}
		collect(t, apiDeliveries(snap.Deliveries))
	}
	if q.Scope == hookScopeServer || q.Scope == hookScopeAll {
		st := m.serverState(ctx)
		out.ServerScopeAvailable = st.Available
		if !st.Available && q.Scope == hookScopeServer {
			return out, errServerHooksUnavailable(st.Reason)
		}
		if st.Available {
			t, err := m.serverTarget(st)
			if err != nil {
				return out, err
			}
			items, err := m.serverDeliveries(ctx, t, q)
			if err != nil {
				return out, err
			}
			collect(t, items)
		}
	}
	slices.SortFunc(views, func(a, b hookDeliveryView) int {
		if c := cmp.Compare(b.CreatedAt, a.CreatedAt); c != 0 {
			return c
		}
		return cmp.Compare(b.ID, a.ID)
	})
	if len(views) > q.Limit {
		views = views[:q.Limit]
	}
	if views != nil {
		out.Deliveries = views
	}
	return out, nil
}

func apiDeliveries(in []hooks.Delivery) []api.ServerHookDelivery {
	out := make([]api.ServerHookDelivery, 0, len(in))
	for _, d := range in {
		out = append(out, d.ToAPI())
	}
	return out
}

func (m *hookManager) serverDeliveries(ctx context.Context, t hookTarget, q hookDeliveryQuery) ([]api.ServerHookDelivery, error) {
	if t.state.Online {
		page, err := m.admin.Deliveries(ctx, t.state.Info, client.ServerHookDeliveriesOptions{Hook: q.HookName, Status: q.Status, Limit: q.Limit})
		if err != nil {
			return nil, adminError(m.scrubber(), err)
		}
		return page.Deliveries, nil
	}
	snap, err := hooks.InspectReadOnly(ctx, t.dbPath, hooks.InspectOptions{ServerKey: hookServerKey, HookName: q.HookName, Status: q.Status, Limit: q.Limit})
	if err != nil {
		return nil, newStatusError(http.StatusInternalServerError, "dispatch_store_failed", m.scrubber().text(err.Error()))
	}
	return apiDeliveries(snap.Deliveries), nil
}
