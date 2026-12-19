package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

func (p *Project) Group(ctx context.Context, id string) (api.GroupView, error) {
	return doJSON[api.GroupView](ctx, p.c, call{method: http.MethodGet, path: p.path("groups", url.PathEscape(id))})
}

func (p *Project) ClaimGroup(ctx context.Context, key, id string, input api.GroupClaim, proof *Claim) (api.GroupGrant, error) {
	return doJSON[api.GroupGrant](ctx, p.c, call{method: http.MethodPost, path: p.path("groups", url.PathEscape(id), "claim"), key: key, body: input, claim: proof})
}

func (p *Project) RenewGroup(ctx context.Context, id string, proof Claim) (api.Renewal, error) {
	return doJSON[api.Renewal](ctx, p.c, call{method: http.MethodPost, path: p.path("groups", url.PathEscape(id), "renew"), claim: &proof})
}

func (p *Project) CoordinatorFacts(ctx context.Context, id string, input board.CoordinatorReconcile) ([]board.CoordinatorGitFacts, error) {
	return doJSON[[]board.CoordinatorGitFacts](ctx, p.c, call{method: http.MethodPost, path: p.path("groups", url.PathEscape(id), "facts"), body: input})
}

func (p *Project) CoordinatorAction(ctx context.Context, key, id, action string, input any, proof Claim) (board.CoordinatorCheckpoint, error) {
	return doJSON[board.CoordinatorCheckpoint](ctx, p.c, call{method: http.MethodPost, path: p.path("groups", url.PathEscape(id), url.PathEscape(action)), key: key, body: input, claim: &proof})
}

func (p *Project) ObserveGroup(ctx context.Context, key, id string, input api.AgentObservation, proof Claim) (api.Renewal, error) {
	return doJSON[api.Renewal](ctx, p.c, call{method: http.MethodPost, path: p.path("groups", url.PathEscape(id), "observation"), key: key, body: input, claim: &proof})
}

func (p *Project) ReleaseGroup(ctx context.Context, key, id string, input api.GroupRelease, proof Claim) (api.Renewal, error) {
	return doJSON[api.Renewal](ctx, p.c, call{method: http.MethodPost, path: p.path("groups", url.PathEscape(id), "release"), key: key, body: input, claim: &proof})
}

func (p *Project) GroupEvidenceCleanup(ctx context.Context, group string) (api.EvidenceCleanup, error) {
	return doJSON[api.EvidenceCleanup](ctx, p.c, call{method: http.MethodGet, path: p.path("groups", url.PathEscape(group), "evidence-cleanup")})
}
