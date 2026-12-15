package client

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"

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

func (p *Project) Integration(ctx context.Context, id string) (api.Integration, error) {
	return doJSON[api.Integration](ctx, p.c, call{method: http.MethodGet, path: p.path("integrations", id)})
}

func (p *Project) ClaimIntegration(ctx context.Context, key string, input api.IntegrationRequest, authority Claim) (api.IntegrationGrant, error) {
	if input.GroupID != "" && len(input.Members) > api.RosterPartLimit {
		if p.c.requestProtocol() < 8 {
			return api.IntegrationGrant{}, &api.Error{Code: api.CodeProtocolIncompatible, Message: "large integration rosters require server protocol 8"}
		}
		return p.claimIntegrationRoster(ctx, key, input, authority)
	}
	return doJSON[api.IntegrationGrant](ctx, p.c, call{method: http.MethodPost, path: p.path("integrations", api.IntegrationID(input.TargetRef), "claim"), body: input, key: key, claim: &authority})
}

func (p *Project) claimIntegrationRoster(ctx context.Context, key string, input api.IntegrationRequest, authority Claim) (api.IntegrationGrant, error) {
	var grant api.IntegrationGrant
	input.Members = slices.Clone(input.Members)
	slices.SortFunc(input.Members, func(a, b api.IntegrationMember) int { return strings.Compare(a.TaskID, b.TaskID) })
	digest, err := api.IntegrationRosterDigest(input)
	if err != nil {
		return grant, err
	}
	base := p.path("integrations", api.IntegrationID(input.TargetRef), "rosters", digest)
	members, edges := input.Members, input.Edges
	input.Members, input.Edges = nil, nil
	if key == "" {
		key = NewKey()
	}
	final := call{method: http.MethodPost, path: base + "/claim", body: input, key: key, claim: &authority}
	err = p.c.do(ctx, final, &grant)
	if !api.IsCode(err, api.CodeRosterIncomplete) {
		return grant, err
	}
	count := (max(len(members), len(edges))-1)/api.RosterPartLimit + 1
	for i := range count {
		m := min(len(members), api.RosterPartLimit)
		e := min(len(edges), api.RosterPartLimit)
		part := api.IntegrationRosterPart{GroupID: input.GroupID, ActorExecutionID: input.ActorExecutionID, ExecutionID: input.ExecutionID,
			Index: uint64(i), Count: uint64(count), Members: members[:m], Edges: edges[:e]}
		if err := p.c.do(ctx, call{method: http.MethodPost, path: base + "/parts", body: part, claim: &authority}, nil); err != nil {
			return grant, err
		}
		members, edges = members[m:], edges[e:]
	}
	err = p.c.do(ctx, final, &grant)
	return grant, err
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

func (p *Project) GroupEvidenceCleanup(ctx context.Context, group string) (api.EvidenceCleanup, error) {
	return doJSON[api.EvidenceCleanup](ctx, p.c, call{method: http.MethodGet, path: p.path("groups", url.PathEscape(group), "evidence-cleanup")})
}
