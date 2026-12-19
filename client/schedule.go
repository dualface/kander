package client

import (
	"context"

	"github.com/dualface/kander/v2/api"
)

func (p *Project) CreateStartAuthorization(ctx context.Context, key string, req api.NewStartAuthorization) (api.StartAuthorization, error) {
	return p.impl.CreateStartAuthorization(ctx, key, req)
}
func (p *Project) StartAuthorizations(ctx context.Context, task, status string) (api.StartAuthorizationList, error) {
	return p.impl.StartAuthorizations(ctx, task, status)
}
func (p *Project) RevokeStartAuthorization(ctx context.Context, key, id string, req api.RevokeStartAuthorization) (api.StartAuthorization, error) {
	return p.impl.RevokeStartAuthorization(ctx, key, id, req)
}
func (p *Project) TaskHandoff(ctx context.Context, task string) (api.TaskHandoffView, error) {
	return p.impl.TaskHandoff(ctx, task)
}

func (p *Project) FinishHandoff(ctx context.Context, key, id string, req api.HandoffFinishRequest) (api.HandoffFinish, error) {
	return p.impl.FinishHandoff(ctx, key, id, req)
}
