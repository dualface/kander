package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

type Project struct {
	c  *Client
	id string
}

func (p *Project) ID() string { return p.id }

func (p *Project) path(parts ...string) string {
	escaped := make([]string, 0, len(parts)+2)
	escaped = append(escaped, "/api/v1/projects", url.PathEscape(p.id))
	escaped = append(escaped, parts...)
	return strings.Join(escaped, "/")
}

func taskPath(id string, rest ...string) []string {
	return append([]string{"tasks", url.PathEscape(id)}, rest...)
}

func documentPath(path string) string {
	parts := strings.Split(path, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

func (p *Project) Info(ctx context.Context) (api.Project, error) {
	return doJSON[api.Project](ctx, p.c, call{method: http.MethodGet, path: p.path()})
}

func (p *Project) Rebind(ctx context.Context, key string, update api.ProjectBindingUpdate) (api.Project, error) {
	return doJSON[api.Project](ctx, p.c, call{method: http.MethodPost, path: p.path("binding"), body: update, key: key})
}

func (p *Project) Policy(ctx context.Context) (api.ProjectPolicy, error) {
	return doJSON[api.ProjectPolicy](ctx, p.c, call{method: http.MethodGet, path: p.path("policy")})
}

func (p *Project) PutPolicy(ctx context.Context, key string, write api.PolicyWrite) (api.ProjectPolicy, error) {
	return doJSON[api.ProjectPolicy](ctx, p.c, call{method: http.MethodPut, path: p.path("policy"), body: write, key: key})
}

func (p *Project) Snapshot(ctx context.Context, query api.SnapshotQuery) (api.BoardSnapshot, error) {
	return doJSON[api.BoardSnapshot](ctx, p.c, call{method: http.MethodPost, path: p.path("snapshot"), body: query})
}

func (p *Project) Check(ctx context.Context, query api.CheckQuery) (api.CheckResult, error) {
	return doJSON[api.CheckResult](ctx, p.c, call{method: http.MethodPost, path: p.path("check"), body: query})
}

func (p *Project) List(ctx context.Context, state string) (api.TaskList, error) {
	return p.ListWithOptions(ctx, api.TaskListOptions{State: state})
}

func (p *Project) ListWithOptions(ctx context.Context, options api.TaskListOptions) (api.TaskList, error) {
	q := url.Values{}
	for name, value := range map[string]string{
		"state": options.State, "assignee": options.Assignee, "submitter": options.Submitter,
		"group": options.Group, "q": options.Search, "cursor": options.Cursor, "decision_mode": string(options.DecisionMode),
	} {
		if value != "" {
			q.Set(name, value)
		}
	}
	if options.Limit != 0 {
		q.Set("limit", strconv.Itoa(options.Limit))
	}
	return doJSON[api.TaskList](ctx, p.c, call{method: http.MethodGet, path: p.path("tasks"), query: q})
}

func (p *Project) Show(ctx context.Context, id string) (api.Task, error) {
	return doJSON[api.Task](ctx, p.c, call{method: http.MethodGet, path: p.path(taskPath(id)...)})
}

func (p *Project) NewTask(ctx context.Context, key string, req api.NewTask) (api.Task, error) {
	return doJSON[api.Task](ctx, p.c, call{method: http.MethodPost, path: p.path("tasks"), body: req, key: key})
}

func (p *Project) Assign(ctx context.Context, key, id string, req api.Assign) (api.Task, error) {
	return doJSON[api.Task](ctx, p.c, call{method: http.MethodPost, path: p.path(taskPath(id, "assignee")...), body: req, key: key})
}

func (p *Project) Confirm(ctx context.Context, key, id string, req api.Confirm) (api.Task, error) {
	return doJSON[api.Task](ctx, p.c, call{method: http.MethodPost, path: p.path(taskPath(id, "confirm")...), body: req, key: key})
}

func (p *Project) Document(ctx context.Context, id, path string) (api.Document, error) {
	return doJSON[api.Document](ctx, p.c, call{method: http.MethodGet, path: p.path(taskPath(id, "documents", documentPath(path))...)})
}

func (p *Project) PutDocument(ctx context.Context, key, id string, doc api.Document, claim *Claim) (api.Task, error) {
	sum := sha256.Sum256([]byte(doc.Text))
	doc.SHA256 = hex.EncodeToString(sum[:])
	return doJSON[api.Task](ctx, p.c, call{method: http.MethodPut, path: p.path(taskPath(id, "documents", documentPath(doc.Path))...), body: doc, key: key, claim: claim})
}

func (p *Project) Move(ctx context.Context, key, id string, req api.Move, claim *Claim) (api.Task, error) {
	return doJSON[api.Task](ctx, p.c, call{method: http.MethodPost, path: p.path(taskPath(id, "move")...), body: req, key: key, claim: claim})
}

func (p *Project) Claim(ctx context.Context, key, id string, req api.ClaimRequest) (api.ClaimGrant, error) {
	return doJSON[api.ClaimGrant](ctx, p.c, call{method: http.MethodPost, path: p.path(taskPath(id, "claim")...), body: req, key: key})
}

func (p *Project) Takeover(ctx context.Context, key, id string, req api.ClaimRequest) (api.ClaimGrant, error) {
	if req.ExpectedRevision == 0 {
		observed, err := p.Show(ctx, id)
		if err != nil {
			return api.ClaimGrant{}, err
		}
		req.ExpectedRevision = observed.Revision
	}
	return doJSON[api.ClaimGrant](ctx, p.c, call{method: http.MethodPost, path: p.path(taskPath(id, "takeover")...), body: req, key: key})
}

func (p *Project) Handoff(ctx context.Context, key, task string, input api.ClaimRequest, proof Claim) (api.ClaimGrant, error) {
	return doJSON[api.ClaimGrant](ctx, p.c, call{method: http.MethodPost, path: p.path(taskPath(task, "takeover")...), body: input, key: key, claim: &proof})
}

func (p *Project) Reclaim(ctx context.Context, key, id string, req api.ClaimRequest) (api.ClaimGrant, error) {
	return doJSON[api.ClaimGrant](ctx, p.c, call{method: http.MethodPost, path: p.path(taskPath(id, "reclaim")...), body: req, key: key})
}

func (p *Project) Execution(ctx context.Context, key, id string, update api.ExecutionUpdate, claim Claim) (api.Task, error) {
	return doJSON[api.Task](ctx, p.c, call{method: http.MethodPost, path: p.path(taskPath(id, "execution")...), body: update, key: key, claim: &claim})
}

func (p *Project) ExecutionRecord(ctx context.Context, task string) (board.ExecutionRecord, error) {
	return doJSON[board.ExecutionRecord](ctx, p.c, call{method: http.MethodGet, path: p.path(taskPath(task, "execution", "record")...)})
}

func (p *Project) ExecutionState(ctx context.Context, task string, proof Claim) (api.ExecutionState, error) {
	return doJSON[api.ExecutionState](ctx, p.c, call{method: http.MethodGet, path: p.path(taskPath(task, "execution")...), claim: &proof})
}

func (p *Project) Renew(ctx context.Context, id string, claim Claim) (api.Renewal, error) {
	return doJSON[api.Renewal](ctx, p.c, call{method: http.MethodPost, path: p.path(taskPath(id, "renew")...), claim: &claim, key: NewKey()})
}

func (p *Project) ObserveAgent(ctx context.Context, key, task string, observation api.AgentObservation, proof Claim) (api.ClaimView, error) {
	return doJSON[api.ClaimView](ctx, p.c, call{method: http.MethodPost, path: p.path(taskPath(task, "observation")...), key: key, body: observation, claim: &proof})
}

func (p *Project) Requests(ctx context.Context, id string) ([]api.CollabRequest, error) {
	return doJSON[[]api.CollabRequest](ctx, p.c, call{method: http.MethodGet, path: p.path(taskPath(id, "requests")...)})
}

func (p *Project) CreateRequest(ctx context.Context, key, id string, req api.NewCollabRequest) (api.CollabRequest, error) {
	if req.FromClient == "" {
		req.FromClient = p.c.clientID
	}
	return doJSON[api.CollabRequest](ctx, p.c, call{method: http.MethodPost, path: p.path(taskPath(id, "requests")...), body: req, key: key})
}

func (p *Project) AnswerRequest(ctx context.Context, key, id, requestID string, answer api.CollabAnswer, claim Claim) (api.CollabRequest, error) {
	return doJSON[api.CollabRequest](ctx, p.c, call{method: http.MethodPost, path: p.path(taskPath(id, "requests", url.PathEscape(requestID), "answer")...), body: answer, key: key, claim: &claim})
}

func (p *Project) Events(ctx context.Context, cursor string, wait time.Duration) (api.EventPage, error) {
	q := url.Values{"cursor": {cursor}, "wait": {strconv.Itoa(int(wait / time.Second))}}
	return doJSON[api.EventPage](ctx, p.c, call{method: http.MethodGet, path: p.path("events"), query: q})
}

func (p *Project) EventsWithOptions(ctx context.Context, opts api.EventStreamOptions) (api.EventPage, error) {
	if err := p.c.requireEventProtocol(ctx); err != nil {
		return api.EventPage{}, err
	}
	return doJSON[api.EventPage](ctx, p.c, call{method: http.MethodGet, path: p.path("events"), query: encodeEventStreamQuery(opts, false)})
}

func (p *Project) EventsHistory(ctx context.Context, opts api.EventHistoryOptions) (api.EventHistoryPage, error) {
	if err := p.c.requireEventProtocol(ctx); err != nil {
		return api.EventHistoryPage{}, err
	}
	return doJSON[api.EventHistoryPage](ctx, p.c, call{method: http.MethodGet, path: p.path("events", "history"), query: encodeEventHistoryQuery(opts, false)})
}

func (p *Project) RecordDecision(ctx context.Context, key, id string, kind api.DecisionKind, req api.DecisionInput) (api.DecisionRecord, error) {
	if !kind.Valid() {
		return api.DecisionRecord{}, &api.Error{Code: api.CodeInvalidRequest}
	}
	return doJSON[api.DecisionRecord](ctx, p.c, call{method: http.MethodPost, path: p.path(taskPath(id, "decisions", string(kind))...), body: req, key: key})
}

func (p *Project) Decisions(ctx context.Context, id string) (api.DecisionList, error) {
	return doJSON[api.DecisionList](ctx, p.c, call{method: http.MethodGet, path: p.path(taskPath(id, "decisions")...)})
}

func (p *Project) SetDecisionMode(ctx context.Context, key, id string, req api.SetDecisionMode) (api.DecisionModeResult, error) {
	return doJSON[api.DecisionModeResult](ctx, p.c, call{method: http.MethodPost, path: p.path(taskPath(id, "decision-mode")...), body: req, key: key})
}

func (p *Project) PublishDelivery(ctx context.Context, key string, input api.DeliveryEvidence, proof Claim) (api.DeliveryEvidence, error) {
	return doJSON[api.DeliveryEvidence](ctx, p.c, call{method: http.MethodPost, path: p.path(taskPath(input.TaskID, "deliveries")...), key: key, body: input, claim: &proof})
}

func (p *Project) Delivery(ctx context.Context, task, commit string) (api.DeliveryEvidence, error) {
	return doJSON[api.DeliveryEvidence](ctx, p.c, call{method: http.MethodGet, path: p.path(taskPath(task, "deliveries", url.PathEscape(commit))...)})
}

func (p *Project) Dispatch(ctx context.Context, task, id string) (board.Dispatch, error) {
	return doJSON[board.Dispatch](ctx, p.c, call{method: http.MethodGet, path: p.path(taskPath(task, "dispatches", url.PathEscape(id))...)})
}

func (p *Project) DispatchAction(ctx context.Context, key, task, action string, input api.DispatchCommand, proof Claim) (board.Dispatch, error) {
	return doJSON[board.Dispatch](ctx, p.c, call{method: http.MethodPost, path: p.path(taskPath(task, "dispatches", "actions", url.PathEscape(action))...), key: key, body: input, claim: &proof})
}

func (p *Project) DispatchRange(ctx context.Context, task string) (board.ReviewGitEdge, error) {
	return doJSON[board.ReviewGitEdge](ctx, p.c, call{method: http.MethodGet, path: p.path(taskPath(task, "dispatches", "review-range")...)})
}

func (p *Project) ValidateDispatch(ctx context.Context, task, id string) error {
	var out struct {
		Valid bool `json:"valid"`
	}
	return p.c.do(ctx, call{method: http.MethodGet, path: p.path(taskPath(task, "dispatches", url.PathEscape(id), "validate")...)}, &out)
}

func (p *Project) CreateStartOrder(ctx context.Context, key string, req api.NewStartOrder) (api.StartOrder, error) {
	return doJSON[api.StartOrder](ctx, p.c, call{method: http.MethodPost, path: p.path("start-orders"), body: req, key: key})
}

func (p *Project) StartOrder(ctx context.Context, id string) (api.StartOrder, error) {
	return doJSON[api.StartOrder](ctx, p.c, call{method: http.MethodGet, path: p.path("start-orders", url.PathEscape(id))})
}

func (p *Project) AcceptStartOrder(ctx context.Context, key, id string) (api.StartOrder, error) {
	return doJSON[api.StartOrder](ctx, p.c, call{method: http.MethodPost, path: p.path("start-orders", url.PathEscape(id), "accept"), key: key})
}

func (p *Project) FailStartOrder(ctx context.Context, key, id string, failure api.StartOrderFailure) (api.StartOrder, error) {
	return doJSON[api.StartOrder](ctx, p.c, call{method: http.MethodPost, path: p.path("start-orders", url.PathEscape(id), "fail"), body: failure, key: key})
}

func (p *Project) CancelStartOrder(ctx context.Context, key, id string) (api.StartOrder, error) {
	return doJSON[api.StartOrder](ctx, p.c, call{method: http.MethodPost, path: p.path("start-orders", url.PathEscape(id), "cancel"), key: key})
}

func (p *Project) ImportIssue(ctx context.Context, key string, request api.IssueImport) (json.RawMessage, error) {
	return doJSON[json.RawMessage](ctx, p.c, call{method: http.MethodPost, path: p.path("issues", "import"), body: request, key: key})
}

func (p *Project) IssueIndex(ctx context.Context) (json.RawMessage, error) {
	return doJSON[json.RawMessage](ctx, p.c, call{method: http.MethodGet, path: p.path("issues", "index")})
}

func (p *Project) IssueResult(ctx context.Context, input api.IssueResultQuery) (api.IssueResultState, error) {
	return doJSON[api.IssueResultState](ctx, p.c, call{method: http.MethodPost, path: p.path("issues", "results", "view"), body: input})
}

func (p *Project) SaveIssueResult(ctx context.Context, key string, input api.IssueResultWrite) (api.IssueResultState, error) {
	return doJSON[api.IssueResultState](ctx, p.c, call{method: http.MethodPost, path: p.path("issues", "results", "save"), body: input, key: key})
}

type ResidualFilter struct {
	State           string
	Task            string
	Group           string
	Categories      []string
	Source          string
	IncludeDeferred bool
}

func (p *Project) RecordResiduals(ctx context.Context, key, id string, req api.ResidualRecord, claim *Claim) (api.ResidualRecordResult, error) {
	return doJSON[api.ResidualRecordResult](ctx, p.c, call{method: http.MethodPut, path: p.path(taskPath(id, "residuals")...), body: req, key: key, claim: claim})
}

func (p *Project) Residuals(ctx context.Context, f ResidualFilter) (api.ResidualList, error) {
	q := url.Values{}
	for name, value := range map[string]string{"state": f.State, "task": f.Task, "group": f.Group, "source": f.Source} {
		if value != "" {
			q.Set(name, value)
		}
	}
	for _, c := range f.Categories {
		q.Add("category", c)
	}
	if f.IncludeDeferred {
		q.Set("include_deferred", "true")
	}
	return doJSON[api.ResidualList](ctx, p.c, call{method: http.MethodGet, path: p.path("residuals"), query: q})
}

func (p *Project) Residual(ctx context.Context, item string) (api.ResidualDetail, error) {
	return doJSON[api.ResidualDetail](ctx, p.c, call{method: http.MethodGet, path: p.path("residuals", url.PathEscape(item))})
}

func (p *Project) TriageResiduals(ctx context.Context, key, kind string, req api.ResidualTriageRequest) (api.ResidualTriageResult, error) {
	if kind != api.ResidualAuthorAgent && kind != api.ResidualAuthorHuman && kind != api.ResidualAuthorLeader {
		return api.ResidualTriageResult{}, &api.Error{Code: api.CodeInvalidRequest}
	}
	return doJSON[api.ResidualTriageResult](ctx, p.c, call{method: http.MethodPost, path: p.path("residuals", "triage", kind), body: req, key: key})
}

func (p *Project) AcceptResidualProposals(ctx context.Context, key, kind string, req api.ResidualAcceptRequest) (api.ResidualTriageResult, error) {
	if kind != api.ResidualAuthorHuman && kind != api.ResidualAuthorLeader {
		return api.ResidualTriageResult{}, &api.Error{Code: api.CodeInvalidRequest}
	}
	return doJSON[api.ResidualTriageResult](ctx, p.c, call{method: http.MethodPost, path: p.path("residuals", "accept", kind), body: req, key: key})
}
