package hookcmd

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/hooks"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicectl"
)

type testOptions struct {
	name           string
	scope          string
	dataDir        string
	eventFile      string
	eventType      string
	project        string
	task           string
	state          string
	prevState      string
	fire           bool
	schema         bool
	hasEventFile   bool
	hasType        bool
	hasEventFields bool
}

func validateTestOptions(opts testOptions) error {
	if opts.hasEventFile && (opts.hasType || opts.hasEventFields) {
		return usageErrorf("hook.test_event_conflict")
	}
	if opts.hasEventFile && strings.TrimSpace(opts.eventFile) == "" {
		return usageErrorf("hook.test_event_file_empty")
	}
	if opts.hasType && strings.TrimSpace(opts.eventType) == "" {
		return usageErrorf("hook.test_type_empty")
	}
	return nil
}

type testFireResult struct {
	Succeeded  bool   `json:"succeeded"`
	Retryable  bool   `json:"retryable"`
	StatusCode int    `json:"status_code,omitzero"`
	DurationMS int64  `json:"duration_ms"`
	Error      string `json:"error,omitempty"`
}

type testResult struct {
	Scope    string                `json:"scope"`
	Hook     string                `json:"hook"`
	Mode     string                `json:"mode"`
	Matched  bool                  `json:"matched"`
	Reason   string                `json:"reason"`
	Fired    bool                  `json:"fired"`
	Event    api.Event             `json:"event"`
	Webhook  *hooks.WebhookPreview `json:"webhook,omitempty"`
	Exec     *hooks.ExecPreview    `json:"exec,omitempty"`
	Delivery *testFireResult       `json:"delivery,omitempty"`
}

func configuredServerURL() string {
	cfg, err := config.Load(false)
	if err != nil || cfg == nil {
		return ""
	}
	return strings.TrimSpace(cfg.Server.URL)
}

func resolveWorkerTarget(def hooks.Definition, ev api.Event) (serverURL string, projectRoot string, err error) {
	fallback := configuredServerURL()
	home, err := clientHomeDir()
	if err != nil {
		return "", "", err
	}
	rec, err := remote.ReadHostRecord(home)
	if err != nil {
		return "", "", err
	}

	var matched []remote.ProjectRegistration
	for _, reg := range rec.Projects {
		if len(def.Match.Servers) > 0 && !matchesServerFilter(def.Match.Servers, reg.ServerURL) {
			continue
		}
		if ev.ProjectID != "" && reg.EffectiveProjectID() == ev.ProjectID ||
			ev.ProjectID == "" && ev.ProjectName != "" && reg.Project == ev.ProjectName {
			matched = append(matched, reg)
		}
	}

	if len(matched) == 1 {
		return matched[0].ServerURL, matched[0].Root, nil
	}
	if len(matched) > 1 {
		normFallback := hooks.NormalizeServerKey(fallback)
		var fallbackMatched []remote.ProjectRegistration
		for _, reg := range matched {
			if normFallback != "" && hooks.NormalizeServerKey(reg.ServerURL) == normFallback {
				fallbackMatched = append(fallbackMatched, reg)
			}
		}
		if len(fallbackMatched) == 1 {
			return fallbackMatched[0].ServerURL, fallbackMatched[0].Root, nil
		}
		projLabel := ev.ProjectName
		if projLabel == "" {
			projLabel = ev.ProjectID
		}
		return "", "", errors.New(config.Text("hook.test_project_root_ambiguous", projLabel))
	}

	selectedURL := fallback
	if def.Mode == hooks.ModeExec && def.Exec != nil && def.Exec.EffectiveCWD() == hooks.CWDProject {
		projLabel := ev.ProjectName
		if projLabel == "" {
			projLabel = ev.ProjectID
		}
		return "", "", errors.New(config.Text("hook.test_project_root_missing", projLabel, selectedURL))
	}
	return selectedURL, "", nil
}

func runTest(opts testOptions, out, diagnostics io.Writer) error {
	dataDir, err := resolveDataDir(opts.dataDir)
	if err != nil {
		return fail(diagnostics, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), hookOpTimeout)
	defer cancel()

	resolved, err := resolveNamedHook(ctx, opts.name, opts.scope, dataDir)
	if err != nil {
		var ue *command.UsageError
		if errors.As(err, &ue) {
			return err
		}
		return fail(diagnostics, err)
	}
	rep := resolved.report
	if rep.Err != nil || rep.Def == nil {
		return fail(diagnostics, fmt.Errorf("%s", config.Text("hook.invalid_definition", opts.name, rep.Err)))
	}
	def := *rep.Def

	ev, err := buildTestEvent(opts, def, resolved.scope, dataDir)
	if err != nil {
		return fail(diagnostics, err)
	}

	serverKey := serverHookKey
	serverURL := ""
	projectRoot := ""
	if resolved.scope == scopeWorker {
		resolvedURL, resolvedRoot, targetErr := resolveWorkerTarget(def, ev)
		if targetErr != nil {
			return fail(diagnostics, targetErr)
		}
		serverURL = resolvedURL
		projectRoot = resolvedRoot
		serverKey = hooks.NormalizeServerKey(serverURL)
	}

	matched, reason := hooks.Matches(def, serverKey, ev)

	payloadBytes, err := json.Marshal(ev)
	if err != nil {
		return fail(diagnostics, err)
	}
	input := hooks.DeliveryInput{
		DeliveryID:  0,
		Attempt:     1,
		MaxAttempts: 1,
		ServerURL:   serverURL,
		ProjectRoot: projectRoot,
		Event:       ev,
		RawPayload:  payloadBytes,
	}

	res := testResult{
		Scope:   resolved.scope,
		Hook:    def.Name,
		Mode:    def.Mode,
		Matched: matched,
		Reason:  reason,
		Fired:   opts.fire,
		Event:   ev,
	}

	webhookDriver := hooks.NewWebhookDriver(hooks.WebhookDriverOptions{
		AllowPrivateWebhookTargets: true,
		Now:                        nowFunc,
	})
	defer webhookDriver.CloseIdleConnections()
	execDriver := hooks.NewExecDriver(hooks.ExecDriverOptions{
		Now: nowFunc,
	})

	switch def.Mode {
	case hooks.ModeWebhook:
		if opts.fire || !matched {
			preview := webhookDriver.PreviewWebhook(def, input)
			res.Webhook = &preview
		} else {
			preview, previewErr := webhookDriver.PrepareWebhookPreview(def, input)
			if previewErr != nil {
				return fail(diagnostics, previewErr)
			}
			res.Webhook = &preview
		}
	case hooks.ModeExec:
		if opts.fire || !matched {
			if preview, previewErr := execDriver.PreviewExec(def, input); previewErr == nil {
				res.Exec = &preview
			}
		} else {
			preview, previewErr := execDriver.PrepareExecPreview(def, input)
			if previewErr != nil {
				return fail(diagnostics, previewErr)
			}
			res.Exec = &preview
		}
	}

	exitCode := 0
	if opts.fire {
		var deliv hooks.DeliveryResult
		switch def.Mode {
		case hooks.ModeWebhook:
			deliv = webhookDriver.Deliver(ctx, def, input)
		case hooks.ModeExec:
			deliv = execDriver.Deliver(ctx, def, input)
		}
		res.Delivery = &testFireResult{
			Succeeded:  deliv.Succeeded,
			Retryable:  deliv.Retryable,
			StatusCode: deliv.StatusCode,
			DurationMS: deliv.Duration.Milliseconds(),
			Error:      deliv.Error,
		}
		if !deliv.Succeeded {
			exitCode = 1
			if res.Webhook != nil && def.Webhook != nil {
				res.Webhook.URL = hooks.SanitizeWebhookURLForError(def.Webhook.URL)
			}
		}
	}

	if command.JSON() {
		return command.Exit(command.ResultStatus(res, exitCode))
	}

	fmt.Fprintln(out, config.Text("hook.test_match", res.Hook, res.Scope, res.Matched, res.Reason))
	if res.Webhook != nil {
		fmt.Fprintln(out, config.Text("hook.test_webhook_preview", res.Webhook.Method, res.Webhook.URL, res.Webhook.Signed))
		for _, k := range slices.Sorted(maps.Keys(res.Webhook.Headers)) {
			fmt.Fprintln(out, config.Text("hook.test_kv_entry", "header", k, res.Webhook.Headers[k]))
		}
	}
	if res.Exec != nil {
		argv := append([]string{res.Exec.Command}, res.Exec.Args...)
		fmt.Fprintln(out, config.Text("hook.test_exec_preview", strings.Join(argv, " "), res.Exec.CWD))
		for _, k := range slices.Sorted(maps.Keys(res.Exec.CustomEnv)) {
			fmt.Fprintln(out, config.Text("hook.test_kv_entry", "env", k, res.Exec.CustomEnv[k]))
		}
		for _, k := range slices.Sorted(maps.Keys(res.Exec.InjectedEnv)) {
			fmt.Fprintln(out, config.Text("hook.test_kv_entry", "injected_env", k, res.Exec.InjectedEnv[k]))
		}
	}
	if res.Delivery != nil {
		if res.Delivery.Succeeded {
			fmt.Fprintln(out, config.Text("hook.test_fire_ok", res.Delivery.StatusCode, res.Delivery.DurationMS))
		} else {
			fmt.Fprintln(out, config.Text("hook.test_fire_fail", res.Delivery.StatusCode, res.Delivery.DurationMS, res.Delivery.Error))
		}
	}
	return command.Exit(exitCode)
}

func buildTestEvent(opts testOptions, def hooks.Definition, scope, dataDir string) (api.Event, error) {
	if opts.hasEventFile {
		data, err := command.ReadInput(opts.eventFile, command.MaxJSONInputBytes)
		if err != nil {
			return api.Event{}, err
		}
		ev, err := decodeTestEvent(data, opts.eventFile)
		if err != nil {
			return api.Event{}, err
		}
		if ev.EventID == "" {
			ev.EventID = "test:0"
		}
		if ev.At.IsZero() {
			ev.At = nowFunc().UTC()
		}
		if opts.fire || ev.Source == "" {
			ev.Source = "hook-test"
		}
		if opts.fire {
			ev.Hop = 0
		}
		return ev, nil
	}

	evType := strings.TrimSpace(opts.eventType)
	if evType == "" {
		evType = sampleEventTypeForHook(def.Match.Events)
	}
	projectID, projectName, err := resolveTestProject(opts.project, def, scope, dataDir)
	if err != nil {
		return api.Event{}, err
	}
	return api.Event{
		EventID:     "test:0",
		Seq:         0,
		At:          nowFunc().UTC(),
		ProjectID:   projectID,
		ProjectName: projectName,
		Type:        evType,
		TaskID:      opts.task,
		State:       opts.state,
		PrevState:   opts.prevState,
		Source:      "hook-test",
		Hop:         0,
	}, nil
}

func resolveTestProject(project string, def hooks.Definition, scope, dataDir string) (id, name string, err error) {
	isID := api.ValidProjectID(project)
	switch {
	case isID:
		id = project
	case api.ValidProjectName(project):
		name = project
	default:
		return project, project, nil
	}
	if scope != scopeWorker {
		registered, found, err := servicectl.FindRegisteredProject(dataDir, id, name)
		if err != nil {
			return "", "", err
		}
		if found {
			return registered.ID, registered.Name, nil
		}
		return cmp.Or(id, api.ProjectID(project)), project, nil
	}
	home, err := clientHomeDir()
	if err != nil {
		return "", "", err
	}
	record, err := remote.ReadHostRecord(home)
	if err != nil {
		return "", "", err
	}
	configured := hooks.NormalizeServerKey(configuredServerURL())
	names, preferred := map[string]string{}, map[string]string{}
	for _, reg := range record.Projects {
		regID := reg.EffectiveProjectID()
		if isID && regID != id || !isID && reg.Project != name || len(def.Match.Servers) > 0 && !matchesServerFilter(def.Match.Servers, reg.ServerURL) {
			continue
		}
		if configured != "" && hooks.NormalizeServerKey(reg.ServerURL) == configured {
			preferred[regID] = reg.Project
		}
		names[regID] = reg.Project
	}
	if len(preferred) > 0 {
		names = preferred
	}
	if len(names) > 1 {
		return "", "", errors.New(config.Text("hook.test_project_root_ambiguous", project))
	}
	for regID, regName := range names {
		return regID, regName, nil
	}
	return cmp.Or(id, api.ProjectID(project)), project, nil
}

func decodeTestEvent(data []byte, source string) (api.Event, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return api.Event{}, fmt.Errorf("parse event file %q: %w", source, err)
	}
	if raw == nil {
		return api.Event{}, fmt.Errorf("parse event file %q: event JSON must be an object", source)
	}
	if rawEvents, ok := raw["events"]; ok {
		if bytes.Equal(bytes.TrimSpace(rawEvents), []byte("null")) {
			return api.Event{}, fmt.Errorf("parse event file %q: event history page contains no events", source)
		}
		var events []api.Event
		if err := json.Unmarshal(rawEvents, &events); err != nil {
			return api.Event{}, fmt.Errorf("parse event file %q: %w", source, err)
		}
		if len(events) == 0 {
			return api.Event{}, fmt.Errorf("parse event file %q: event history page contains no events", source)
		}
		if len(events) > 1 {
			return api.Event{}, fmt.Errorf("parse event file %q: event history page contains %d events; pass a single event (for example with --limit 1)", source, len(events))
		}
		return events[0], nil
	}
	var ev api.Event
	if err := json.Unmarshal(data, &ev); err != nil {
		return api.Event{}, fmt.Errorf("parse event file %q: %w", source, err)
	}
	return ev, nil
}

func sampleEventTypeForHook(patterns []string) string {
	for _, p := range patterns {
		if p == "*" {
			return api.EventTypeTaskMoved
		}
		if strings.HasSuffix(p, ".*") {
			prefix := strings.TrimSuffix(p, ".*")
			switch prefix {
			case "task":
				return api.EventTypeTaskMoved
			case "review":
				return api.EventTypeReviewClosed
			case "request":
				return api.EventTypeRequestCreated
			default:
				return prefix + ".event"
			}
		}
		if p != "" {
			return p
		}
	}
	return api.EventTypeTaskMoved
}
