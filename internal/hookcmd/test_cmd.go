package hookcmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/hooks"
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

func runTest(opts testOptions, out, diagnostics io.Writer) error {
	dataDir, err := resolveDataDir(opts.dataDir)
	if err != nil {
		return fail(diagnostics, err)
	}
	resolvedScope, rep, err := resolveNamedHook(opts.name, opts.scope, dataDir)
	if err != nil {
		var ue *command.UsageError
		if errors.As(err, &ue) {
			return err
		}
		return fail(diagnostics, err)
	}
	if rep.Err != nil || rep.Def == nil {
		return fail(diagnostics, fmt.Errorf("%s", config.Text("hook.invalid_definition", opts.name, rep.Err)))
	}
	def := *rep.Def

	ev, err := buildTestEvent(opts, def)
	if err != nil {
		return fail(diagnostics, err)
	}

	serverKey := serverHookKey
	serverURL := ""
	if resolvedScope == scopeWorker {
		serverURL = fallbackServerURL()
		if serverURL == "" && len(def.Match.Servers) > 0 {
			serverURL = def.Match.Servers[0]
		}
		serverKey = hooks.NormalizeServerKey(serverURL)
	}

	matched, reason := hooks.Matches(def, serverKey, ev)

	payloadBytes, err := json.Marshal(ev)
	if err != nil {
		return fail(diagnostics, err)
	}
	cwd, _ := os.Getwd()
	input := hooks.DeliveryInput{
		DeliveryID:  0,
		Attempt:     1,
		MaxAttempts: 1,
		ServerURL:   serverURL,
		ProjectRoot: cwd,
		Event:       ev,
		RawPayload:  payloadBytes,
	}

	res := testResult{
		Scope:   resolvedScope,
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
		preview := webhookDriver.PreviewWebhook(def, input)
		res.Webhook = &preview
	case hooks.ModeExec:
		preview, previewErr := execDriver.PreviewExec(def, input)
		if previewErr != nil {
			return fail(diagnostics, previewErr)
		}
		res.Exec = &preview
	}

	exitCode := 0
	if opts.fire {
		ctx, cancel := context.WithTimeout(context.Background(), hookOpTimeout)
		defer cancel()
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
		}
	}

	if command.JSON() {
		return command.Exit(command.ResultStatus(res, exitCode))
	}

	fmt.Fprintln(out, config.Text("hook.test_match", res.Hook, res.Scope, res.Matched, res.Reason))
	if res.Webhook != nil {
		fmt.Fprintln(out, config.Text("hook.test_webhook_preview", res.Webhook.Method, res.Webhook.URL, res.Webhook.Signed))
	}
	if res.Exec != nil {
		argv := append([]string{res.Exec.Command}, res.Exec.Args...)
		fmt.Fprintln(out, config.Text("hook.test_exec_preview", strings.Join(argv, " "), res.Exec.CWD))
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

func buildTestEvent(opts testOptions, def hooks.Definition) (api.Event, error) {
	if opts.hasEventFile {
		data, err := os.ReadFile(opts.eventFile)
		if err != nil {
			return api.Event{}, err
		}
		var ev api.Event
		if err := json.Unmarshal(data, &ev); err != nil {
			return api.Event{}, fmt.Errorf("parse event file %q: %w", opts.eventFile, err)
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
	projectID := ""
	if opts.project != "" {
		if api.ValidProjectName(opts.project) {
			projectID = api.ProjectID(opts.project)
		} else {
			projectID = opts.project
		}
	}
	return api.Event{
		EventID:     "test:0",
		Seq:         0,
		At:          nowFunc().UTC(),
		ProjectID:   projectID,
		ProjectName: opts.project,
		Type:        evType,
		TaskID:      opts.task,
		State:       opts.state,
		PrevState:   opts.prevState,
		Source:      "hook-test",
		Hop:         0,
	}, nil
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
			case "dispatch":
				return api.EventTypeDispatchChanged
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
