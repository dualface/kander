package client

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
)

func (p *Project) Integration(ctx context.Context, id string) (api.Integration, error) {
	var value api.Integration
	err := p.c.do(ctx, call{method: http.MethodGet, path: p.path("integrations", id)}, &value)
	return value, err
}
func (p *Project) ClaimIntegration(ctx context.Context, key string, input api.IntegrationRequest, authority Claim) (api.IntegrationGrant, error) {
	if input.GroupID != "" && len(input.Members) > api.RosterPartLimit {
		if p.c.requestProtocol() < 8 {
			return api.IntegrationGrant{}, &api.Error{Code: api.CodeProtocolIncompatible, Message: "large integration rosters require server protocol 8"}
		}
		return p.claimIntegrationRoster(ctx, key, input, authority)
	}
	var value api.IntegrationGrant
	err := p.c.do(ctx, call{method: http.MethodPost, path: p.path("integrations", api.IntegrationID(input.TargetRef), "claim"), body: input, key: key, claim: &authority}, &value)
	return value, err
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
	// Try the final call first so a lost grant is replayable after lease expiry.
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
	var value api.Integration
	err := p.c.do(ctx, call{method: http.MethodPost, path: p.path("integrations", id), body: input, key: key, claim: &proof}, &value)
	return value, err
}
func (p *Project) RenewIntegration(ctx context.Context, id string, proof Claim) (api.Renewal, error) {
	var value api.Renewal
	err := p.c.do(ctx, call{method: http.MethodPost, path: p.path("integrations", id, "renew"), claim: &proof}, &value)
	return value, err
}

func (p *Project) IntegrationObservation(ctx context.Context, id string) (api.IntegrationObservation, error) {
	var value api.IntegrationObservation
	err := p.c.do(ctx, call{method: http.MethodGet, path: p.path("integrations", id, "observation")}, &value)
	return value, err
}

func (p *Project) IntegrationExecution(ctx context.Context, id, execution string) (api.Integration, error) {
	var value api.Integration
	err := p.c.do(ctx, call{method: http.MethodGet, path: p.path("integrations", id, "executions", execution)}, &value)
	return value, err
}

func (p *Project) TaskIntegration(ctx context.Context, task string) (api.Integration, error) {
	var value api.Integration
	err := p.c.do(ctx, call{method: http.MethodGet, path: p.path("tasks", task, "integration")}, &value)
	return value, err
}

// TaskEvidenceCleanup reads the cleanup scope of the Git evidence of a card;
// a card of a task group answers with its group.
func (p *Project) TaskEvidenceCleanup(ctx context.Context, task string) (api.EvidenceCleanup, error) {
	var value api.EvidenceCleanup
	err := p.c.do(ctx, call{method: http.MethodGet, path: p.path("tasks", task, "evidence-cleanup")}, &value)
	return value, err
}

// GroupEvidenceCleanup reads the cleanup scope of the Git evidence of a task
// group.
func (p *Project) GroupEvidenceCleanup(ctx context.Context, group string) (api.EvidenceCleanup, error) {
	var value api.EvidenceCleanup
	err := p.c.do(ctx, call{method: http.MethodGet, path: p.path("groups", url.PathEscape(group), "evidence-cleanup")}, &value)
	return value, err
}
