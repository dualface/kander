package hookcmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/hooks"
	"github.com/dualface/kander/v2/internal/servicectl"
)

type hookListEntry struct {
	Scope          string    `json:"scope"`
	Online         bool      `json:"online"`
	Name           string    `json:"name"`
	DisplayName    string    `json:"display_name,omitempty"`
	Path           string    `json:"path"`
	Mode           string    `json:"mode,omitempty"`
	Enabled        bool      `json:"enabled"`
	Active         bool      `json:"active"`
	Error          string    `json:"error,omitempty"`
	Events         []string  `json:"events,omitempty"`
	Projects       []string  `json:"projects,omitempty"`
	Epoch          string    `json:"epoch,omitempty"`
	LastSeq        uint64    `json:"last_seq"`
	Lag            uint64    `json:"lag"`
	ResetCount     uint64    `json:"reset_count"`
	LastResetAt    time.Time `json:"last_reset_at,omitzero"`
	PendingCount   int64     `json:"pending_count"`
	RetryWaitCount int64     `json:"retry_wait_count"`
	DeadCount      int64     `json:"dead_count"`
}

func runList(scope, explicitData string, out, diagnostics io.Writer) error {
	dataDir, err := resolveDataDir(explicitData)
	if err != nil {
		return fail(diagnostics, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), hookOpTimeout)
	defer cancel()

	entries := []hookListEntry{}
	if scope == scopeWorker || scope == scopeAll {
		workerEntries, err := collectWorkerList(ctx)
		if err != nil {
			return fail(diagnostics, err)
		}
		entries = append(entries, workerEntries...)
	}
	if scope == scopeServer || scope == scopeAll {
		serverEntries, err := collectServerList(ctx, dataDir)
		if err != nil {
			return fail(diagnostics, err)
		}
		entries = append(entries, serverEntries...)
	}

	if command.JSON() {
		return command.Exit(command.Result(struct {
			Hooks []hookListEntry `json:"hooks"`
		}{Hooks: entries}))
	}
	if len(entries) == 0 {
		fmt.Fprintln(out, config.Text("hook.list_empty"))
		return nil
	}
	for _, entry := range entries {
		status := "enabled"
		if entry.Error != "" {
			status = "invalid"
		} else if !entry.Enabled {
			status = "disabled"
		}
		detail := entry.Mode
		if entry.Error != "" {
			detail = entry.Error
		}
		fmt.Fprintln(out, config.Text("hook.list_entry", entry.Scope, entry.Name, status, detail, entry.PendingCount, entry.RetryWaitCount, entry.DeadCount))
	}
	return nil
}

func collectWorkerList(ctx context.Context) ([]hookListEntry, error) {
	reps, _, err := loadWorkerReports()
	if err != nil {
		return nil, err
	}
	home, err := clientHomeDir()
	if err != nil {
		return nil, err
	}
	snap, err := hooks.InspectReadOnly(ctx, filepath.Join(home, hooks.DispatchDBName), hooks.InspectOptions{Limit: 1})
	if err != nil {
		return nil, err
	}
	return buildOfflineListEntries(scopeWorker, reps, snap), nil
}

func collectServerList(ctx context.Context, dataDir string) ([]hookListEntry, error) {
	info, online, err := resolveOnlineServer(ctx, dataDir)
	if err != nil {
		return nil, err
	}
	if online {
		list, err := servicectl.Hooks(ctx, info)
		if err != nil {
			return nil, err
		}
		entries := make([]hookListEntry, 0, len(list.Hooks))
		for _, item := range list.Hooks {
			entries = append(entries, hookListEntry{
				Scope:          scopeServer,
				Online:         true,
				Name:           item.Name,
				DisplayName:    item.DisplayName,
				Path:           item.Path,
				Mode:           item.Mode,
				Enabled:        item.Enabled,
				Active:         item.Active,
				Error:          item.Error,
				Events:         item.Events,
				Projects:       item.Projects,
				Epoch:          item.Epoch,
				LastSeq:        item.LastSeq,
				Lag:            item.Lag,
				ResetCount:     item.ResetCount,
				LastResetAt:    item.LastResetAt,
				PendingCount:   item.PendingCount,
				RetryWaitCount: item.RetryWaitCount,
				DeadCount:      item.DeadCount,
			})
		}
		return entries, nil
	}
	reps, _ := loadServerReports(dataDir)
	snap, err := hooks.InspectReadOnly(ctx, filepath.Join(dataDir, hooks.DispatchDBName), hooks.InspectOptions{
		ServerKey: serverHookKey,
		Limit:     1,
	})
	if err != nil {
		return nil, err
	}
	return buildOfflineListEntries(scopeServer, reps, snap), nil
}

func buildOfflineListEntries(scope string, reps []hooks.LoadReport, snap hooks.ReadOnlySnapshot) []hookListEntry {
	counts := aggregateHookCounts(snap.CountsByHook)
	cursors := latestCursorByHook(snap.Cursors)
	entries := make([]hookListEntry, 0, len(reps))
	for _, rep := range reps {
		entry := hookListEntry{
			Scope:       scope,
			Online:      false,
			Name:        rep.Name,
			DisplayName: rep.DisplayName,
			Path:        rep.Path,
			Mode:        rep.Mode,
			Enabled:     rep.Enabled,
			Active:      rep.Active,
		}
		if rep.Err != nil {
			entry.Error = rep.Err.Error()
		}
		if rep.Def != nil {
			entry.Events = slices.Clone(rep.Def.Match.Events)
			entry.Projects = slices.Clone(rep.Def.Match.Projects)
		}
		if cur, ok := cursors[rep.Name]; ok {
			entry.Epoch = cur.Epoch
			entry.LastSeq = cur.LastSeq
			entry.ResetCount = cur.ResetCount
			entry.LastResetAt = cur.LastResetAt
		}
		if c, ok := counts[rep.Name]; ok {
			entry.PendingCount = c.Pending
			entry.RetryWaitCount = c.RetryWait
			entry.DeadCount = c.Dead
		}
		entries = append(entries, entry)
	}
	return entries
}

func aggregateHookCounts(byServer map[string]map[string]hooks.HookCounts) map[string]hooks.HookCounts {
	out := make(map[string]hooks.HookCounts)
	for _, byHook := range byServer {
		for name, c := range byHook {
			prev := out[name]
			prev.Pending += c.Pending
			prev.Running += c.Running
			prev.RetryWait += c.RetryWait
			prev.Succeeded += c.Succeeded
			prev.Dead += c.Dead
			out[name] = prev
		}
	}
	return out
}

func latestCursorByHook(cursors []hooks.Cursor) map[string]hooks.Cursor {
	out := make(map[string]hooks.Cursor)
	for _, cur := range cursors {
		prev, exists := out[cur.HookName]
		if !exists || cur.LastSeq > prev.LastSeq {
			out[cur.HookName] = cur
		}
	}
	return out
}

type hookCursorView struct {
	ServerKey   string    `json:"server_key,omitempty"`
	Epoch       string    `json:"epoch,omitempty"`
	LastSeq     uint64    `json:"last_seq"`
	Lag         uint64    `json:"lag,omitzero"`
	ResetCount  uint64    `json:"reset_count"`
	LastResetAt time.Time `json:"last_reset_at,omitzero"`
}

type hookCountsView struct {
	Pending   int64 `json:"pending"`
	Running   int64 `json:"running"`
	RetryWait int64 `json:"retry_wait"`
	Succeeded int64 `json:"succeeded"`
	Dead      int64 `json:"dead"`
}

type showResult struct {
	Scope       string            `json:"scope"`
	Online      bool              `json:"online"`
	Name        string            `json:"name"`
	DisplayName string            `json:"display_name,omitempty"`
	Path        string            `json:"path"`
	Mode        string            `json:"mode,omitempty"`
	Enabled     bool              `json:"enabled"`
	Active      bool              `json:"active"`
	Error       string            `json:"error,omitempty"`
	Definition  *hooks.Definition `json:"definition,omitempty"`
	Cursors     []hookCursorView  `json:"cursors"`
	Counts      hookCountsView    `json:"counts"`
}

func sanitizeDefinition(def *hooks.Definition) *hooks.Definition {
	if def == nil {
		return nil
	}
	sanitized := hooks.SanitizeDefinition(*def)
	return &sanitized
}

func runShow(name, scope, explicitData string, out, diagnostics io.Writer) error {
	dataDir, err := resolveDataDir(explicitData)
	if err != nil {
		return fail(diagnostics, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), hookOpTimeout)
	defer cancel()

	resolved, err := resolveNamedHook(ctx, name, scope, dataDir)
	if err != nil {
		var ue *command.UsageError
		if errors.As(err, &ue) {
			return err
		}
		return fail(diagnostics, err)
	}
	rep := resolved.report

	res := showResult{
		Scope:       resolved.scope,
		Online:      resolved.online,
		Name:        rep.Name,
		DisplayName: rep.DisplayName,
		Path:        rep.Path,
		Mode:        rep.Mode,
		Enabled:     rep.Enabled,
		Active:      rep.Active,
		Definition:  sanitizeDefinition(rep.Def),
		Cursors:     []hookCursorView{},
	}
	if rep.Err != nil {
		res.Error = rep.Err.Error()
	}

	if resolved.scope == scopeServer {
		if resolved.online && resolved.onlineSummary != nil {
			item := *resolved.onlineSummary
			res.Cursors = append(res.Cursors, hookCursorView{
				ServerKey:   serverHookKey,
				Epoch:       item.Epoch,
				LastSeq:     item.LastSeq,
				Lag:         item.Lag,
				ResetCount:  item.ResetCount,
				LastResetAt: item.LastResetAt,
			})
			res.Counts.Pending = item.PendingCount
			res.Counts.RetryWait = item.RetryWaitCount
			res.Counts.Dead = item.DeadCount
		} else {
			snap, err := hooks.InspectReadOnly(ctx, filepath.Join(dataDir, hooks.DispatchDBName), hooks.InspectOptions{
				ServerKey: serverHookKey,
				HookName:  rep.Name,
				Limit:     1,
			})
			if err != nil {
				return fail(diagnostics, err)
			}
			fillShowSnapshot(&res, rep.Name, snap)
		}
	} else {
		home, err := clientHomeDir()
		if err != nil {
			return fail(diagnostics, err)
		}
		snap, err := hooks.InspectReadOnly(ctx, filepath.Join(home, hooks.DispatchDBName), hooks.InspectOptions{
			HookName: rep.Name,
			Limit:    1,
		})
		if err != nil {
			return fail(diagnostics, err)
		}
		fillShowSnapshot(&res, rep.Name, snap)
	}

	if command.JSON() {
		return command.Exit(command.Result(res))
	}
	fmt.Fprintln(out, config.Text("hook.show_header", res.Name, res.Scope, res.Path))
	if res.Error != "" {
		fmt.Fprintln(out, config.Text("hook.show_error", res.Error))
	} else if res.Definition != nil {
		fmt.Fprintln(out, config.Text("hook.show_summary", res.Mode, res.Enabled, strings.Join(res.Definition.Match.Events, ", ")))
		if res.Definition.Webhook != nil {
			fmt.Fprintln(out, config.Text("hook.show_webhook", res.Definition.Webhook.EffectiveMethod(), res.Definition.Webhook.URL))
			if res.Definition.Webhook.Signing != nil {
				if res.Definition.Webhook.Signing.SecretEnv != "" {
					fmt.Fprintln(out, config.Text("hook.show_signing_env", res.Definition.Webhook.Signing.EffectiveAlgorithm(), res.Definition.Webhook.Signing.SecretEnv))
				}
				if res.Definition.Webhook.Signing.SecretFile != "" {
					fmt.Fprintln(out, config.Text("hook.show_signing_file", res.Definition.Webhook.Signing.EffectiveAlgorithm(), res.Definition.Webhook.Signing.SecretFile))
				}
			}
		}
		if res.Definition.Exec != nil {
			fmt.Fprintln(out, config.Text("hook.show_exec", strings.Join(res.Definition.Exec.Command, " "), res.Definition.Exec.EffectiveCWD()))
			if len(res.Definition.Exec.Env) > 0 {
				keys := slices.Sorted(maps.Keys(res.Definition.Exec.Env))
				fmt.Fprintln(out, config.Text("hook.show_env_keys", strings.Join(keys, ", ")))
			}
		}
	}
	fmt.Fprintln(out, config.Text("hook.show_counts", res.Counts.Pending, res.Counts.RetryWait, res.Counts.Dead))
	return nil
}

func fillShowSnapshot(res *showResult, name string, snap hooks.ReadOnlySnapshot) {
	for _, cur := range snap.Cursors {
		if cur.HookName == name {
			res.Cursors = append(res.Cursors, hookCursorView{
				ServerKey:   cur.ServerKey,
				Epoch:       cur.Epoch,
				LastSeq:     cur.LastSeq,
				ResetCount:  cur.ResetCount,
				LastResetAt: cur.LastResetAt,
			})
		}
	}
	counts := aggregateHookCounts(snap.CountsByHook)
	if c, ok := counts[name]; ok {
		res.Counts = hookCountsView{
			Pending:   c.Pending,
			Running:   c.Running,
			RetryWait: c.RetryWait,
			Succeeded: c.Succeeded,
			Dead:      c.Dead,
		}
	}
}

type checkEntry struct {
	Scope   string `json:"scope"`
	Name    string `json:"name"`
	Path    string `json:"path"`
	Mode    string `json:"mode,omitempty"`
	Enabled bool   `json:"enabled"`
	Status  string `json:"status"`
	Detail  string `json:"detail"`
}

type checkResult struct {
	OK       bool         `json:"ok"`
	Checked  int          `json:"checked"`
	Errors   int          `json:"errors"`
	Warnings int          `json:"warnings"`
	Results  []checkEntry `json:"results"`
	Notices  []string     `json:"warnings_list,omitempty"`
}

func runCheck(name, scope, explicitData string, out, diagnostics io.Writer) error {
	dataDir, err := resolveDataDir(explicitData)
	if err != nil {
		return fail(diagnostics, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), hookOpTimeout)
	defer cancel()

	res := checkResult{
		OK:      true,
		Results: []checkEntry{},
	}
	pathList := os.Getenv("PATH")
	enabledWorkerHooks := 0
	foundNamed := false

	inspectScope := func(sc string, reps []hooks.LoadReport) {
		for _, rep := range reps {
			if name != "" && rep.Name != name {
				continue
			}
			foundNamed = true
			res.Checked++
			if sc == scopeWorker && rep.Err == nil && rep.Enabled {
				enabledWorkerHooks++
			}
			entry := checkEntry{
				Scope:   sc,
				Name:    rep.Name,
				Path:    rep.Path,
				Mode:    rep.Mode,
				Enabled: rep.Enabled,
			}
			if rep.Err != nil {
				entry.Status = "fail"
				entry.Detail = rep.Err.Error()
				res.Errors++
				res.OK = false
				res.Results = append(res.Results, entry)
				continue
			}
			if rep.Def != nil && rep.Def.Mode == hooks.ModeExec && rep.Def.Exec != nil {
				prog, resolveErr := hooks.ResolveExecProgram(rep.Def.DefinitionDir, rep.Def.Exec.Command[0], pathList)
				if resolveErr != nil {
					entry.Status = "fail"
					entry.Detail = resolveErr.Error()
					res.Errors++
					res.OK = false
					res.Results = append(res.Results, entry)
					continue
				}
				if prog == nil {
					entry.Status = "fail"
					entry.Detail = config.Text("hook.check_exec_missing", rep.Def.Exec.Command[0])
					res.Errors++
					res.OK = false
					res.Results = append(res.Results, entry)
					continue
				}
			}
			entry.Status = "pass"
			entry.Detail = config.Text("hook.check_ok", rep.Path)
			res.Results = append(res.Results, entry)
		}
	}

	if scope == scopeWorker || scope == scopeAll {
		workerReps, _, err := loadWorkerReports()
		if err != nil {
			return fail(diagnostics, err)
		}
		inspectScope(scopeWorker, workerReps)
	}
	if scope == scopeServer || scope == scopeAll {
		info, online, err := resolveOnlineServer(ctx, dataDir)
		if err != nil {
			return fail(diagnostics, err)
		}
		if online {
			list, err := servicectl.Hooks(ctx, info)
			if err != nil {
				return fail(diagnostics, err)
			}
			serverReps := make([]hooks.LoadReport, 0, len(list.Hooks))
			for _, item := range list.Hooks {
				serverReps = append(serverReps, reportFromOnlineSummary(item))
			}
			inspectScope(scopeServer, serverReps)
		} else {
			serverReps, _ := loadServerReports(dataDir)
			inspectScope(scopeServer, serverReps)
		}
	}

	if name != "" && !foundNamed {
		return fail(diagnostics, errors.New(config.Text("hook.not_found", name)))
	}

	if (scope == scopeWorker || scope == scopeAll) && enabledWorkerHooks > 0 && !hostInstallPolicy().NoWorkerService {
		home, homeErr := clientHomeDir()
		if homeErr == nil {
			managed, checkErr := workerServiceActive(ctx, home)
			if checkErr == nil && !managed {
				warnMsg := config.Text("hook.worker_service_hint")
				res.Warnings++
				res.Notices = append(res.Notices, warnMsg)
			}
		}
	}

	status := 0
	if !res.OK {
		status = 1
	}
	if command.JSON() {
		return command.Exit(command.ResultStatus(res, status))
	}
	if len(res.Results) == 0 {
		fmt.Fprintln(out, config.Text("hook.list_empty"))
	}
	for _, entry := range res.Results {
		fmt.Fprintln(out, config.Text("hook.check_entry", entry.Status, entry.Scope, entry.Name, entry.Detail))
	}
	for _, warnMsg := range res.Notices {
		fmt.Fprintln(out, config.Text("hook.warning_line", warnMsg))
	}
	return command.Exit(status)
}

type deliveryEntry struct {
	Scope string `json:"scope"`
	api.ServerHookDelivery
}

func runDeliveries(name, scope, explicitData, status string, limit int, out, diagnostics io.Writer) error {
	dataDir, err := resolveDataDir(explicitData)
	if err != nil {
		return fail(diagnostics, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), hookOpTimeout)
	defer cancel()

	entries := []deliveryEntry{}
	if scope == scopeWorker || scope == scopeAll {
		home, err := clientHomeDir()
		if err != nil {
			return fail(diagnostics, err)
		}
		snap, err := hooks.InspectReadOnly(ctx, filepath.Join(home, hooks.DispatchDBName), hooks.InspectOptions{
			HookName: name,
			Status:   status,
			Limit:    limit,
		})
		if err != nil {
			return fail(diagnostics, err)
		}
		for _, d := range snap.Deliveries {
			entries = append(entries, deliveryEntry{Scope: scopeWorker, ServerHookDelivery: d.ToAPI()})
		}
	}
	if scope == scopeServer || scope == scopeAll {
		info, online, err := resolveOnlineServer(ctx, dataDir)
		if err != nil {
			return fail(diagnostics, err)
		}
		if online {
			page, err := servicectl.HookDeliveries(ctx, info, client.ServerHookDeliveriesOptions{
				Hook:   name,
				Status: status,
				Limit:  limit,
			})
			if err != nil {
				return fail(diagnostics, err)
			}
			for _, d := range page.Deliveries {
				entries = append(entries, deliveryEntry{Scope: scopeServer, ServerHookDelivery: d})
			}
		} else {
			snap, err := hooks.InspectReadOnly(ctx, filepath.Join(dataDir, hooks.DispatchDBName), hooks.InspectOptions{
				ServerKey: serverHookKey,
				HookName:  name,
				Status:    status,
				Limit:     limit,
			})
			if err != nil {
				return fail(diagnostics, err)
			}
			for _, d := range snap.Deliveries {
				entries = append(entries, deliveryEntry{Scope: scopeServer, ServerHookDelivery: d.ToAPI()})
			}
		}
	}

	slices.SortFunc(entries, func(a, b deliveryEntry) int {
		if c := b.CreatedAt.Compare(a.CreatedAt); c != 0 {
			return c
		}
		return cmp.Compare(b.ID, a.ID)
	})
	if len(entries) > limit {
		entries = entries[:limit]
	}

	if command.JSON() {
		return command.Exit(command.Result(struct {
			Deliveries []deliveryEntry `json:"deliveries"`
		}{Deliveries: entries}))
	}
	if len(entries) == 0 {
		fmt.Fprintln(out, config.Text("hook.deliveries_empty"))
		return nil
	}
	for _, d := range entries {
		errText := d.LastError
		if errText == "" {
			errText = "-"
		}
		fmt.Fprintln(out, config.Text("hook.delivery_entry", d.Scope, d.ID, d.HookName, d.EventType, d.Status, d.Attempts, d.MaxAttempts, errText))
	}
	return nil
}

type reloadScopeResult struct {
	Scope  string                  `json:"scope"`
	Online bool                    `json:"online"`
	Loaded int                     `json:"loaded"`
	Failed int                     `json:"failed"`
	Hooks  []api.ServerHookSummary `json:"hooks"`
}

func runReload(scope, explicitData string, out, diagnostics io.Writer) error {
	dataDir, err := resolveDataDir(explicitData)
	if err != nil {
		return fail(diagnostics, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), hookOpTimeout)
	defer cancel()

	results := []reloadScopeResult{}
	totalFailed := 0

	if scope == scopeWorker || scope == scopeAll {
		reps, _, err := loadWorkerReports()
		if err != nil {
			return fail(diagnostics, err)
		}
		res := summarizeOfflineReload(scopeWorker, reps)
		totalFailed += res.Failed
		results = append(results, res)
	}
	if scope == scopeServer || scope == scopeAll {
		info, online, err := resolveOnlineServer(ctx, dataDir)
		if err != nil {
			return fail(diagnostics, err)
		}
		if online {
			reloaded, err := servicectl.HookReload(ctx, info)
			if err != nil {
				return fail(diagnostics, err)
			}
			hookList := reloaded.Hooks
			if hookList == nil {
				hookList = []api.ServerHookSummary{}
			}
			totalFailed += reloaded.Failed
			results = append(results, reloadScopeResult{
				Scope:  scopeServer,
				Online: true,
				Loaded: reloaded.Loaded,
				Failed: reloaded.Failed,
				Hooks:  hookList,
			})
		} else {
			reps, _ := loadServerReports(dataDir)
			res := summarizeOfflineReload(scopeServer, reps)
			totalFailed += res.Failed
			results = append(results, res)
		}
	}

	status := 0
	if totalFailed > 0 {
		status = 1
	}
	if command.JSON() {
		return command.Exit(command.ResultStatus(struct {
			Scopes []reloadScopeResult `json:"scopes"`
		}{Scopes: results}, status))
	}
	for _, r := range results {
		mode := "offline"
		if r.Online {
			mode = "online"
		}
		fmt.Fprintln(out, config.Text("hook.reload_entry", r.Scope, mode, r.Loaded, r.Failed))
	}
	return command.Exit(status)
}

func summarizeOfflineReload(scope string, reps []hooks.LoadReport) reloadScopeResult {
	loaded, failed := 0, 0
	summaries := make([]api.ServerHookSummary, 0, len(reps))
	for _, rep := range reps {
		sum := api.ServerHookSummary{
			Name:        rep.Name,
			DisplayName: rep.DisplayName,
			Path:        rep.Path,
			Mode:        rep.Mode,
			Enabled:     rep.Enabled,
			Active:      rep.Active,
		}
		if rep.Err != nil {
			failed++
			sum.Error = rep.Err.Error()
		} else {
			loaded++
			if rep.Def != nil {
				sum.Events = slices.Clone(rep.Def.Match.Events)
				sum.Projects = slices.Clone(rep.Def.Match.Projects)
				sum.Concurrency = rep.Def.EffectiveConcurrency()
				sum.MaxHop = rep.Def.EffectiveMaxHop()
				sum.IgnoreSelf = rep.Def.IsIgnoreSelf()
			}
		}
		summaries = append(summaries, sum)
	}
	return reloadScopeResult{
		Scope:  scope,
		Online: false,
		Loaded: loaded,
		Failed: failed,
		Hooks:  summaries,
	}
}
