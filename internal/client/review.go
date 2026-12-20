package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/dualface/kander/v2/api"
)

func (p *Project) ReviewPlan(ctx context.Context, key string, plan any, claim *Claim) (json.RawMessage, error) {
	return doJSON[json.RawMessage](ctx, p.c, call{method: http.MethodPost, path: p.path("reviews", "plan"), body: plan, key: key, claim: claim})
}

func (p *Project) ReviewAggregate(ctx context.Context, key, batch string, claim *Claim) (json.RawMessage, error) {
	return doJSON[json.RawMessage](ctx, p.c, call{method: http.MethodPost, path: p.path("reviews", "batches", url.PathEscape(batch), "aggregate"), key: key, claim: claim})
}

func (p *Project) ReviewBatchView(ctx context.Context, batch string) (json.RawMessage, error) {
	return doJSON[json.RawMessage](ctx, p.c, call{method: http.MethodGet, path: p.path("reviews", "batches", url.PathEscape(batch), "view")})
}

func (p *Project) ReviewClose(ctx context.Context, key string, request any, claim *Claim) (json.RawMessage, error) {
	return doJSON[json.RawMessage](ctx, p.c, call{method: http.MethodPost, path: p.path("reviews", "close"), body: request, key: key, claim: claim})
}

func (p *Project) ReviewProgress(ctx context.Context, task string) (json.RawMessage, error) {
	return doJSON[json.RawMessage](ctx, p.c, call{method: http.MethodGet, path: p.path("reviews", "progress", url.PathEscape(task))})
}

func (p *Project) ReviewAction(ctx context.Context, key, action string, payload any, claim *Claim) (json.RawMessage, error) {
	return doJSON[json.RawMessage](ctx, p.c, call{method: http.MethodPost, path: p.path("reviews", "actions", url.PathEscape(action)), body: payload, key: key, claim: claim})
}

func (p *Project) ReviewResource(ctx context.Context, kind, id string) (json.RawMessage, error) {
	return doJSON[json.RawMessage](ctx, p.c, call{method: http.MethodGet, path: p.path("reviews", kind, url.PathEscape(id))})
}

func (p *Project) ReviewRuntime(ctx context.Context, key, run, action string, payload any, proof *Claim) (json.RawMessage, error) {
	path := p.path("reviews", "runtime", url.PathEscape(run), url.PathEscape(action))
	if action == "prepare" {
		path = p.path("reviews", "runtime", "prepare")
	}
	return doJSON[json.RawMessage](ctx, p.c, call{method: http.MethodPost, path: path, key: key, body: payload, claim: proof})
}

func (p *Project) ReviewEvidence(ctx context.Context, run, kind, name string) (json.RawMessage, error) {
	path := p.path("reviews", "evidence", url.PathEscape(run), url.PathEscape(kind))
	if name != "" {
		path += "/" + url.PathEscape(name)
	}
	return doJSON[json.RawMessage](ctx, p.c, call{method: http.MethodGet, path: path})
}

func (p *Project) ReviewRemaining(ctx context.Context, ids []string) ([]string, error) {
	return doJSON[[]string](ctx, p.c, call{method: http.MethodPost, path: p.path("reviews", "members"), body: ids})
}

func (p *Project) PreparePublication(ctx context.Context, request api.PublicationPrepare) (api.Publication, error) {
	return doJSON[api.Publication](ctx, p.c, call{method: http.MethodPost, path: p.path("publications"), body: request})
}

func (p *Project) Publication(ctx context.Context, id string) (api.Publication, error) {
	return doJSON[api.Publication](ctx, p.c, call{method: http.MethodGet, path: p.path("publications", url.PathEscape(id))})
}

func (p *Project) ConfirmPublication(ctx context.Context, id string, approval api.PublicationApproval, proof Claim) (api.Publication, error) {
	return doJSON[api.Publication](ctx, p.c, call{method: http.MethodPost, path: p.path("publications", url.PathEscape(id), "confirm"), body: approval, claim: &proof})
}
