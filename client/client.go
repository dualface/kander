package client

import (
	"context"
	"net/http"
	"time"

	"github.com/dualface/kander/v2/api"
	core "github.com/dualface/kander/v2/internal/client"
)

func SetDefaultTransport(transport http.RoundTripper) { core.SetDefaultTransport(transport) }

type Client struct {
	impl *core.Client
}

func New(serverURL, clientID string) (*Client, error) {
	c, err := core.New(serverURL, clientID)
	if err != nil {
		return nil, err
	}
	return &Client{impl: c}, nil
}

func (c *Client) Version(ctx context.Context) (api.VersionInfo, error) {
	return c.impl.Version(ctx)
}

func (c *Client) Register(ctx context.Context, name, remote string) (api.Project, error) {
	return c.impl.Register(ctx, name, remote)
}

func (c *Client) Projects(ctx context.Context) (api.ProjectList, error) {
	return c.impl.Projects(ctx)
}

func (c *Client) ProjectByName(ctx context.Context, name string) (api.Project, error) {
	return c.impl.ProjectByName(ctx, name)
}

func (c *Client) Project(id string) *Project { return &Project{impl: c.impl.Project(id)} }

func (c *Client) Events(ctx context.Context, opts api.EventStreamOptions) (api.EventPage, error) {
	return c.impl.Events(ctx, opts)
}

func (c *Client) EventsHistory(ctx context.Context, opts api.EventHistoryOptions) (api.EventHistoryPage, error) {
	return c.impl.EventsHistory(ctx, opts)
}

type Project struct {
	impl *core.Project
}

func (p *Project) Rebind(ctx context.Context, key string, update api.ProjectBindingUpdate) (api.Project, error) {
	return p.impl.Rebind(ctx, key, update)
}

func (p *Project) Rename(ctx context.Context, key string, rename api.ProjectRename) (api.Project, error) {
	return p.impl.Rename(ctx, key, rename)
}

func (p *Project) List(ctx context.Context, state string) (api.TaskList, error) {
	return p.impl.List(ctx, state)
}

func (p *Project) ListWithOptions(ctx context.Context, options api.TaskListOptions) (api.TaskList, error) {
	return p.impl.ListWithOptions(ctx, options)
}

func (p *Project) Show(ctx context.Context, id string) (api.Task, error) {
	return p.impl.Show(ctx, id)
}

func (p *Project) Document(ctx context.Context, id, path string) (api.Document, error) {
	return p.impl.Document(ctx, id, path)
}

func (p *Project) NewTask(ctx context.Context, key string, req api.NewTask) (api.Task, error) {
	return p.impl.NewTask(ctx, key, req)
}

func (p *Project) Assign(ctx context.Context, key, id string, req api.Assign) (api.Task, error) {
	return p.impl.Assign(ctx, key, id, req)
}

func (p *Project) Confirm(ctx context.Context, key, id string, req api.Confirm) (api.Task, error) {
	return p.impl.Confirm(ctx, key, id, req)
}

func (p *Project) Events(ctx context.Context, cursor string, wait time.Duration) (api.EventPage, error) {
	return p.impl.Events(ctx, cursor, wait)
}

func (p *Project) EventsWithOptions(ctx context.Context, opts api.EventStreamOptions) (api.EventPage, error) {
	return p.impl.EventsWithOptions(ctx, opts)
}

func (p *Project) EventsHistory(ctx context.Context, opts api.EventHistoryOptions) (api.EventHistoryPage, error) {
	return p.impl.EventsHistory(ctx, opts)
}
