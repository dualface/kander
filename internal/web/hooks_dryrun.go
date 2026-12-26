package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/hooks"
	"github.com/dualface/kander/v2/internal/remote"
)

type hookTestEvent struct {
	Type      string `json:"type"`
	Kind      string `json:"kind"`
	Project   string `json:"project"`
	ProjectID string `json:"project_id"`
	TaskID    string `json:"task_id"`
	State     string `json:"state"`
	PrevState string `json:"prev_state"`
	Actor     string `json:"actor"`
	Source    string `json:"source"`
	Hop       int    `json:"hop"`
	ServerURL string `json:"server_url"`
}

type hookTestInput struct {
	Event *hookTestEvent `json:"event"`
}

type hookTestEventView struct {
	EventID   string `json:"event_id"`
	Type      string `json:"type"`
	Kind      string `json:"kind,omitempty"`
	Project   string `json:"project,omitempty"`
	ProjectID string `json:"project_id,omitempty"`
	TaskID    string `json:"task_id,omitempty"`
	State     string `json:"state,omitempty"`
	PrevState string `json:"prev_state,omitempty"`
	Actor     string `json:"actor,omitempty"`
	Source    string `json:"source"`
	Hop       int    `json:"hop"`
}

type hookWebhookPreviewView struct {
	Method        string            `json:"method"`
	URL           string            `json:"url"`
	Headers       map[string]string `json:"headers"`
	Signed        bool              `json:"signed"`
	PayloadLength int               `json:"payload_length"`
}

type hookExecPreviewView struct {
	Command     string            `json:"command"`
	Args        []string          `json:"args"`
	CWD         string            `json:"cwd"`
	Stdin       string            `json:"stdin"`
	CustomEnv   map[string]string `json:"custom_env"`
	InjectedEnv map[string]string `json:"injected_env"`
}

type hookTestResult struct {
	DryRun   bool                    `json:"dry_run"`
	Scope    string                  `json:"scope"`
	Hook     string                  `json:"hook"`
	Mode     string                  `json:"mode"`
	Matched  bool                    `json:"matched"`
	Reason   string                  `json:"reason"`
	Event    hookTestEventView       `json:"event"`
	Webhook  *hookWebhookPreviewView `json:"webhook,omitempty"`
	Exec     *hookExecPreviewView    `json:"exec,omitempty"`
	Problems []string                `json:"problems"`
}

func validHookTestText(value string) bool {
	return utf8.ValidString(value) && utf8.RuneCountInString(value) <= 256 && strings.IndexFunc(value, unicode.IsControl) < 0
}

func (in hookTestInput) validate() error {
	if in.Event == nil {
		return nil
	}
	ev := in.Event
	if ev.Type != "" && !api.ValidEventType(ev.Type) {
		return newStatusError(http.StatusBadRequest, "invalid_request", "event.type is not a valid event type")
	}
	for field, value := range map[string]string{
		"kind": ev.Kind, "project": ev.Project, "project_id": ev.ProjectID, "task_id": ev.TaskID,
		"state": ev.State, "prev_state": ev.PrevState, "actor": ev.Actor, "source": ev.Source, "server_url": ev.ServerURL,
	} {
		if !validHookTestText(value) {
			return newStatusError(http.StatusBadRequest, "invalid_request", "event."+field+" must be single-line text of at most 256 characters")
		}
	}
	if ev.Hop < 0 || ev.Hop > api.MaxEventHop {
		return newStatusError(http.StatusBadRequest, "invalid_request", "event.hop is out of range")
	}
	return nil
}

func (m *hookManager) buildTestEvent(def hooks.Definition, in *hookTestEvent) (api.Event, error) {
	ev := api.Event{EventID: "test:0", At: m.now().UTC(), Source: "hook-test"}
	if in == nil {
		in = &hookTestEvent{}
	}
	ev.Type = strings.TrimSpace(in.Type)
	if ev.Type == "" {
		ev.Type = hookSampleEventType(def.Match.Events)
	}
	ev.Kind, ev.ProjectName, ev.ProjectID = in.Kind, in.Project, in.ProjectID
	if ev.ProjectID == "" && in.Project != "" && api.ValidProjectName(in.Project) {
		id, err := m.testProjectID(in.Project)
		if err != nil {
			return api.Event{}, err
		}
		ev.ProjectID = id
	}
	ev.TaskID, ev.State, ev.PrevState, ev.Actor, ev.Hop = in.TaskID, in.State, in.PrevState, in.Actor, in.Hop
	if in.Source != "" {
		ev.Source = in.Source
	}
	return ev, nil
}

func (m *hookManager) testProjectID(project string) (string, error) {
	if m.project.ID != "" && m.project.Name == project {
		return m.project.ID, nil
	}
	if api.ValidProjectID(project) {
		return project, nil
	}
	if home, err := m.clientHome(); err == nil {
		if record, err := remote.ReadHostRecord(home); err == nil {
			origin, id := config.PolicyOrigin(m.serverURL), ""
			for _, reg := range record.Projects {
				if reg.Project != project || config.PolicyOrigin(reg.ServerURL) != origin {
					continue
				}
				if id != "" && id != reg.EffectiveProjectID() {
					return "", newStatusError(http.StatusBadRequest, "invalid_request", config.Text("hook.test_project_root_ambiguous", project))
				}
				id = reg.EffectiveProjectID()
			}
			if id != "" {
				return id, nil
			}
		}
	}
	return api.ProjectID(project), nil
}

func hookSampleEventType(patterns []string) string {
	for _, p := range patterns {
		switch {
		case p == "*" || p == "":
			return api.EventTypeTaskMoved
		case strings.HasSuffix(p, ".*"):
			switch prefix := strings.TrimSuffix(p, ".*"); prefix {
			case "task":
				return api.EventTypeTaskMoved
			case "review":
				return api.EventTypeReviewClosed
			case "request":
				return api.EventTypeRequestCreated
			default:
				return prefix + ".event"
			}
		default:
			return p
		}
	}
	return api.EventTypeTaskMoved
}

func (m *hookManager) dryRun(ctx context.Context, scope, name string, raw json.RawMessage) (hookTestResult, error) {
	var in hookTestInput
	if len(bytes.TrimSpace(raw)) > 0 {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			return hookTestResult{}, newStatusError(http.StatusBadRequest, "invalid_request", "the request body is not valid")
		}
	}
	if err := in.validate(); err != nil {
		return hookTestResult{}, err
	}
	t, err := m.target(ctx, scope)
	if err != nil {
		return hookTestResult{}, err
	}
	var rep *hooks.LoadReport
	reports := t.registry().Load()
	for i := range reports {
		if reports[i].Name == name {
			rep = &reports[i]
		}
	}
	if rep == nil {
		return hookTestResult{}, newStatusError(http.StatusNotFound, "not_found", "hook not found in scope "+scope)
	}
	sc := m.scrubberFor(reports)
	if rep.Err != nil || rep.Def == nil {
		message := "the hook definition is invalid"
		if rep.Err != nil {
			message = sc.text(strings.TrimPrefix(rep.Err.Error(), rep.Path+": "))
		}
		return hookTestResult{}, newStatusError(http.StatusUnprocessableEntity, "hook_invalid", message)
	}
	def := *rep.Def
	ev, err := m.buildTestEvent(def, in.Event)
	if err != nil {
		return hookTestResult{}, err
	}

	serverURL, serverKey, projectRoot := "", hookServerKey, ""
	if scope == hookScopeWorker {
		serverURL = m.serverURL
		if in.Event != nil && in.Event.ServerURL != "" {
			serverURL = in.Event.ServerURL
		}
		serverKey = hooks.NormalizeServerKey(serverURL)
		if ev.ProjectName == m.project.Name && m.project.Name != "" || ev.ProjectID == m.project.ID && m.project.ID != "" {
			projectRoot = m.project.Root
		}
	}
	matched, reason := hooks.Matches(def, serverKey, ev)
	payload, err := json.Marshal(ev)
	if err != nil {
		return hookTestResult{}, err
	}
	input := hooks.DeliveryInput{Attempt: 1, MaxAttempts: 1, ServerURL: serverURL, ProjectRoot: projectRoot, Event: ev, RawPayload: payload}

	res := hookTestResult{
		DryRun: true, Scope: scope, Hook: def.Name, Mode: def.Mode, Matched: matched, Reason: sc.clean(reason),
		Event: hookTestEventView{
			EventID: ev.EventID, Type: ev.Type, Kind: ev.Kind, Project: ev.ProjectName, ProjectID: ev.ProjectID, TaskID: ev.TaskID,
			State: ev.State, PrevState: ev.PrevState, Actor: ev.Actor, Source: ev.Source, Hop: ev.Hop,
		},
		Problems: []string{},
	}
	switch def.Mode {
	case hooks.ModeWebhook:
		driver := hooks.NewWebhookDriver(hooks.WebhookDriverOptions{LookupEnv: m.lookupEnv, Now: m.now})
		defer driver.CloseIdleConnections()
		preview, prepErr := driver.PrepareWebhookPreview(def, input)
		if prepErr != nil {
			res.Problems = append(res.Problems, sc.text(prepErr.Error()))
			preview = driver.PreviewWebhook(def, input)
		}
		view := &hookWebhookPreviewView{
			Method: preview.Method, URL: sc.clean(hooks.SanitizeWebhookURLForError(def.Webhook.URL)), Headers: sc.headersPreview(preview.Headers, def),
			Signed: preview.Signed, PayloadLength: preview.PayloadLength,
		}
		res.Webhook = view
	case hooks.ModeExec:
		driver := hooks.NewExecDriver(hooks.ExecDriverOptions{BaseEnv: m.baseEnv, Now: m.now})
		preview, prepErr := driver.PrepareExecPreview(def, input)
		if prepErr != nil {
			res.Problems = append(res.Problems, sc.text(prepErr.Error()))
			preview, prepErr = driver.PreviewExec(def, input)
		}
		if prepErr == nil {
			injected := sc.env(preview.InjectedEnv)
			injected["KANDER_SERVER_URL"] = sc.clean(hooks.SanitizeWebhookURLForError(preview.InjectedEnv["KANDER_SERVER_URL"]))
			if preview.InjectedEnv["KANDER_SERVER_URL"] == "" {
				injected["KANDER_SERVER_URL"] = ""
			}
			res.Exec = &hookExecPreviewView{
				Command: sc.clean(preview.Command), Args: nonNilStrings(sc.cleanList(preview.Args)), CWD: sc.clean(preview.CWD),
				Stdin: preview.Stdin, CustomEnv: sc.env(preview.CustomEnv), InjectedEnv: injected,
			}
		} else {
			res.Problems = append(res.Problems, sc.text(prepErr.Error()))
		}
	}
	return res, nil
}

func (s *hookScrubber) headersPreview(in map[string]string, def hooks.Definition) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		if _, custom := def.Webhook.Headers[k]; custom {
			out[k] = s.clean(hooks.SanitizeHeaderValue(k, v))
			continue
		}
		out[k] = s.clean(v)
	}
	return out
}
