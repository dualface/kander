package client

import (
	"context"
	"github.com/dualface/kander/v2/api"
	"net/http"
)

// Rebind explicitly replaces the trusted repository of an idle project.
func (p *Project) Rebind(ctx context.Context, key string, update api.ProjectBindingUpdate) (api.Project, error) {
	var info api.Project
	err := p.c.do(ctx, call{method: http.MethodPost, path: p.path("binding"), body: update, key: key}, &info)
	return info, err
}
