package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/dualface/kander/v2/api"
)

// ResidualFilter selects the items of a residual listing.
type ResidualFilter struct {
	State           string
	Task            string
	Group           string
	Categories      []string
	Source          string
	IncludeDeferred bool
}

// RecordResiduals writes a card's completion record under its claim.
func (p *Project) RecordResiduals(ctx context.Context, key, id string, req api.ResidualRecord, claim *Claim) (api.ResidualRecordResult, error) {
	var out api.ResidualRecordResult
	err := p.c.do(ctx, call{method: http.MethodPut, path: p.path(taskPath(id, "residuals")...), body: req, key: key, claim: claim}, &out)
	return out, err
}

// Residuals lists the items of the project's residual ledger.
func (p *Project) Residuals(ctx context.Context, f ResidualFilter) (api.ResidualList, error) {
	var out api.ResidualList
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
	err := p.c.do(ctx, call{method: http.MethodGet, path: p.path("residuals"), query: q}, &out)
	return out, err
}

// Residual reads one item with every triage record of it.
func (p *Project) Residual(ctx context.Context, item string) (api.ResidualDetail, error) {
	var out api.ResidualDetail
	err := p.c.do(ctx, call{method: http.MethodGet, path: p.path("residuals", url.PathEscape(item))}, &out)
	return out, err
}

// TriageResiduals appends a batch of triage records of one author kind.
func (p *Project) TriageResiduals(ctx context.Context, key, kind string, req api.ResidualTriageRequest) (api.ResidualTriageResult, error) {
	var out api.ResidualTriageResult
	if kind != api.ResidualAuthorAgent && kind != api.ResidualAuthorHuman && kind != api.ResidualAuthorLeader {
		return out, &api.Error{Code: api.CodeInvalidRequest}
	}
	err := p.c.do(ctx, call{method: http.MethodPost, path: p.path("residuals", "triage", kind), body: req, key: key}, &out)
	return out, err
}

// AcceptResidualProposals turns the pending proposals the request selects
// into decisions of one author kind.
func (p *Project) AcceptResidualProposals(ctx context.Context, key, kind string, req api.ResidualAcceptRequest) (api.ResidualTriageResult, error) {
	var out api.ResidualTriageResult
	if kind != api.ResidualAuthorHuman && kind != api.ResidualAuthorLeader {
		return out, &api.Error{Code: api.CodeInvalidRequest}
	}
	err := p.c.do(ctx, call{method: http.MethodPost, path: p.path("residuals", "accept", kind), body: req, key: key}, &out)
	return out, err
}
