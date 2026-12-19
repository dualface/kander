package client

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

func (c *Client) requireHandoffProtocol(ctx context.Context) error {
	if c.requestProtocol() >= api.HandoffProtocolVersion {
		return nil
	}
	info, err := c.Version(ctx)
	if err != nil {
		return err
	}
	if info.Protocol < api.HandoffProtocolVersion {
		return &api.Error{
			Code:    api.CodeProtocolIncompatible,
			Message: "handoff operations require server protocol " + strconv.Itoa(api.HandoffProtocolVersion),
		}
	}
	return nil
}

func (p *Project) TaskHandoff(ctx context.Context, id string) (api.TaskHandoffView, error) {
	if err := p.c.requireHandoffProtocol(ctx); err != nil {
		return api.TaskHandoffView{}, err
	}
	return doJSON[api.TaskHandoffView](ctx, p.c, call{method: http.MethodGet, path: p.path(taskPath(id, "handoff")...)})
}

func (p *Project) CommitHandoff(ctx context.Context, key, id string, req api.HandoffCommitRequest, claim Claim) (api.HandoffCommitResult, error) {
	if err := p.c.requireHandoffProtocol(ctx); err != nil {
		return api.HandoffCommitResult{}, err
	}
	hdr := http.Header{}
	if req.StopWriteProof != "" {
		hdr.Set(api.HeaderHandoffStopWriteToken, req.StopWriteProof)
	}
	return doJSON[api.HandoffCommitResult](ctx, p.c, call{headers: hdr,
		method: http.MethodPost, path: p.path(taskPath(id, "handoff")...), body: req, key: key, claim: &claim,
	})
}

func (p *Project) ConfirmHandoffStopWrite(ctx context.Context, key, id string, req api.HandoffStopWriteRequest, claim Claim) (api.HandoffStopWriteResult, error) {
	if err := p.c.requireHandoffProtocol(ctx); err != nil {
		return api.HandoffStopWriteResult{}, err
	}
	return doJSON[api.HandoffStopWriteResult](ctx, p.c, call{
		method: http.MethodPost, path: p.path(taskPath(id, "handoff", "stop-write")...), body: req, key: key, claim: &claim,
	})
}

func (p *Project) ConfirmHandoffStopWriteWithToken(ctx context.Context, key, id string, req api.HandoffStopWriteRequest, stopWriteToken string) (api.HandoffStopWriteResult, error) {
	if err := p.c.requireHandoffProtocol(ctx); err != nil {
		return api.HandoffStopWriteResult{}, err
	}
	hdr := http.Header{}
	if stopWriteToken != "" {
		hdr.Set(api.HeaderHandoffStopWriteToken, stopWriteToken)
	}
	return doJSON[api.HandoffStopWriteResult](ctx, p.c, call{
		method: http.MethodPost, path: p.path(taskPath(id, "handoff", "stop-write")...), body: req, key: key, headers: hdr,
	})
}

func (p *Project) CreateStartAuthorization(ctx context.Context, key string, req api.NewStartAuthorization) (board.StartAuthorization, error) {
	if req.Schedule {
		if err := p.c.requireScheduleProtocol(ctx); err != nil {
			return api.StartAuthorization{}, err
		}
	}
	if err := p.c.requireHandoffProtocol(ctx); err != nil {
		return board.StartAuthorization{}, err
	}
	return doJSON[board.StartAuthorization](ctx, p.c, call{
		method: http.MethodPost, path: p.path("start-authorizations"), body: req, key: key,
	})
}

func (p *Project) StartAuthorizations(ctx context.Context, taskID, status string) (api.StartAuthorizationList, error) {
	if err := p.c.requireHandoffProtocol(ctx); err != nil {
		return api.StartAuthorizationList{}, err
	}
	q := url.Values{}
	if taskID != "" {
		q.Set("task", taskID)
	}
	if status != "" {
		q.Set("status", status)
	}
	return doJSON[api.StartAuthorizationList](ctx, p.c, call{
		method: http.MethodGet, path: p.path("start-authorizations"), query: q,
	})
}

func (p *Project) RevokeStartAuthorization(ctx context.Context, key, authID string, req api.RevokeStartAuthorization) (board.StartAuthorization, error) {
	if err := p.c.requireHandoffProtocol(ctx); err != nil {
		return board.StartAuthorization{}, err
	}
	return doJSON[board.StartAuthorization](ctx, p.c, call{
		method: http.MethodPost, path: p.path("start-authorizations", url.PathEscape(authID), "revoke"), body: req, key: key,
	})
}

func (p *Project) HandoffIntents(ctx context.Context, taskID, status string) (api.HandoffIntentList, error) {
	if err := p.c.requireHandoffProtocol(ctx); err != nil {
		return api.HandoffIntentList{}, err
	}
	q := url.Values{}
	if taskID != "" {
		q.Set("task", taskID)
	}
	if status != "" {
		q.Set("status", status)
	}
	return doJSON[api.HandoffIntentList](ctx, p.c, call{
		method: http.MethodGet, path: p.path("handoff-intents"), query: q,
	})
}

func (p *Project) EnsureHandoffIntent(ctx context.Context, key string, req api.EnsureHandoffIntentRequest) (api.EnsureHandoffIntentResult, error) {
	if err := p.c.requireHandoffProtocol(ctx); err != nil {
		return api.EnsureHandoffIntentResult{}, err
	}
	return doJSON[api.EnsureHandoffIntentResult](ctx, p.c, call{
		method: http.MethodPost, path: p.path("handoff-intents"), body: req, key: key,
	})
}

func (c *Client) requireScheduleProtocol(ctx context.Context) error {
	if c.Protocol() == 0 {
		if _, err := c.CheckCompatible(ctx); err != nil {
			return err
		}
	}
	if c.requestProtocol() < api.ScheduleProtocolVersion {
		return &api.Error{Code: api.CodeProtocolIncompatible, Message: "scheduled starts require protocol 14"}
	}
	return nil
}

func (p *Project) ReportStartCheckFailure(ctx context.Context, key, id string, req api.StartCheckFailure) (api.ScheduledStart, error) {
	if err := p.c.requireScheduleProtocol(ctx); err != nil {
		return api.ScheduledStart{}, err
	}
	return doJSON[api.ScheduledStart](ctx, p.c, call{method: http.MethodPost, path: p.path("start-authorizations", url.PathEscape(id), "check-failure"), body: req, key: key})
}

func (p *Project) FinishHandoff(ctx context.Context, key, id string, req api.HandoffFinishRequest) (api.HandoffFinish, error) {
	if p.c.requestProtocol() < api.FinishProtocolVersion {
		return api.HandoffFinish{}, &api.Error{Code: api.CodeProtocolIncompatible, Message: "handoff finish requires protocol 15"}
	}
	return doJSON[api.HandoffFinish](ctx, p.c, call{method: http.MethodPost, path: p.path(taskPath(id, "handoff", "finish")...), body: req, key: key})
}
