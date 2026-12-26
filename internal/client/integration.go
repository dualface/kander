package client

import (
	"context"
	"net/http"

	"github.com/dualface/kander/v2/api"
)

func (p *Project) Integration(ctx context.Context, id string) (api.Integration, error) {
	return doJSON[api.Integration](ctx, p.c, call{method: http.MethodGet, path: p.path("integrations", id)})
}

func (p *Project) ClaimIntegration(ctx context.Context, key string, input api.IntegrationRequest, authority Claim) (api.IntegrationGrant, error) {
	if input.GroupID != "" || len(input.Members) != 1 || input.Purpose != "deliver" {
		return api.IntegrationGrant{}, &api.Error{Code: api.CodeInvalidRequest, Message: "expected a single task delivery"}
	}
	return doJSON[api.IntegrationGrant](ctx, p.c, call{method: http.MethodPost, path: p.path("integrations", api.IntegrationID(input.TargetRef), "claim"), body: input, key: key, claim: &authority})
}

func (p *Project) IntegrationAction(ctx context.Context, key, id string, input api.IntegrationCommand, proof Claim) (api.Integration, error) {
	return doJSON[api.Integration](ctx, p.c, call{method: http.MethodPost, path: p.path("integrations", id), body: input, key: key, claim: &proof})
}

func (p *Project) RenewIntegration(ctx context.Context, id string, proof Claim) (api.Renewal, error) {
	return doJSON[api.Renewal](ctx, p.c, call{method: http.MethodPost, path: p.path("integrations", id, "renew"), claim: &proof})
}

func (p *Project) IntegrationObservation(ctx context.Context, id string) (api.IntegrationObservation, error) {
	return doJSON[api.IntegrationObservation](ctx, p.c, call{method: http.MethodGet, path: p.path("integrations", id, "observation")})
}

func (p *Project) IntegrationExecution(ctx context.Context, id, execution string) (api.Integration, error) {
	return doJSON[api.Integration](ctx, p.c, call{method: http.MethodGet, path: p.path("integrations", id, "executions", execution)})
}

func (p *Project) TaskIntegration(ctx context.Context, task string) (api.Integration, error) {
	return doJSON[api.Integration](ctx, p.c, call{method: http.MethodGet, path: p.path("tasks", task, "integration")})
}

func (p *Project) TaskEvidenceCleanup(ctx context.Context, task string) (api.EvidenceCleanup, error) {
	return doJSON[api.EvidenceCleanup](ctx, p.c, call{method: http.MethodGet, path: p.path("tasks", task, "evidence-cleanup")})
}
