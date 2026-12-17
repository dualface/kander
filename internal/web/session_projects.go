package web

import (
	"cmp"
	"context"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

type remoteReadOnlyProject struct {
	info        ProjectInfo
	project     *client.Project
	events      eventSource
	basicEvents func(context.Context, string, time.Duration) (api.EventPage, error)
}

func newRemoteReadOnlyProject(c *client.Client, serverURL string, proj api.Project) ReadOnlyProject {
	handle := c.Project(proj.ID)
	var events eventSource = handle
	return &remoteReadOnlyProject{
		info:        ProjectInfo{ID: proj.ID, Name: proj.Name, ServerURL: serverURL},
		project:     handle,
		events:      events,
		basicEvents: handle.Events,
	}
}

func (p *remoteReadOnlyProject) Info() ProjectInfo { return p.info }

func (p *remoteReadOnlyProject) List(ctx context.Context, search string) (api.TaskList, error) {
	return p.project.ListWithOptions(ctx, api.TaskListOptions{Search: search})
}

func (p *remoteReadOnlyProject) Task(ctx context.Context, id string) (api.Task, error) {
	return p.project.Show(ctx, id)
}

func (p *remoteReadOnlyProject) Decisions(ctx context.Context, id string) (api.DecisionList, error) {
	return p.project.Decisions(ctx, id)
}

func (p *remoteReadOnlyProject) Document(ctx context.Context, id, path string) (api.Document, error) {
	return p.project.Document(ctx, id, path)
}

func (p *remoteReadOnlyProject) EventStream(ctx context.Context, options api.EventStreamOptions) (api.EventPage, error) {
	if p.events == nil {
		return p.basic(ctx, options)
	}
	page, err := p.events.EventsWithOptions(ctx, options)
	if api.IsCode(err, api.CodeProtocolIncompatible) {
		return p.basic(ctx, options)
	}
	return page, err
}

func (p *remoteReadOnlyProject) basic(ctx context.Context, options api.EventStreamOptions) (api.EventPage, error) {
	if p.basicEvents == nil {
		return api.EventPage{}, errEventsUnavailable
	}
	return p.basicEvents(ctx, options.Cursor, options.Wait)
}

func (p *remoteReadOnlyProject) EventHistory(ctx context.Context, options api.EventHistoryOptions) (api.EventHistoryPage, error) {
	if p.events == nil {
		return api.EventHistoryPage{}, errEventsUnavailable
	}
	return p.events.EventsHistory(ctx, options)
}

func (b *sessionBackend) clientHome() (string, error) {
	if b.session != nil && b.session.Home != "" {
		return b.session.Home, nil
	}
	return remote.Home()
}

func (b *sessionBackend) ListProjects(ctx context.Context) []ProjectOption {
	info := b.Project()
	out := []ProjectOption{{ID: info.ID, Name: info.Name, IsLocalCWD: true}}
	if b.session == nil || b.session.Client == nil {
		return out
	}
	home, err := b.clientHome()
	if err != nil {
		return out
	}
	record, err := remote.ReadHostRecord(home)
	if err != nil {
		return out
	}
	origin := config.PolicyOrigin(info.ServerURL)
	seenIDs := map[string]bool{}
	seenNames := map[string]bool{}
	if info.ID != "" {
		seenIDs[info.ID] = true
	}
	if info.Name != "" {
		seenNames[info.Name] = true
	}
	for _, reg := range record.Projects {
		if reg.Project == "" || seenNames[reg.Project] {
			continue
		}
		if config.PolicyOrigin(reg.ServerURL) != origin {
			continue
		}
		proj, err := b.session.Client.ProjectByName(ctx, reg.Project)
		if err != nil || proj.ID == "" {
			continue
		}
		name := cmp.Or(proj.Name, reg.Project)
		if seenIDs[proj.ID] || seenNames[name] {
			continue
		}
		seenIDs[proj.ID] = true
		seenNames[name] = true
		out = append(out, ProjectOption{ID: proj.ID, Name: name, IsLocalCWD: false})
	}
	return out
}

func (b *sessionBackend) OpenReadOnlyProject(ctx context.Context, ref string) (ReadOnlyProject, bool, error) {
	if ref == "" || b.session == nil || b.session.Client == nil {
		return nil, false, nil
	}
	for _, item := range b.ListProjects(ctx) {
		if item.IsLocalCWD {
			continue
		}
		if item.ID == ref || item.Name == ref {
			return newRemoteReadOnlyProject(b.session.Client, b.session.ServerURL, api.Project{ID: item.ID, Name: item.Name}), true, nil
		}
	}
	return nil, false, nil
}
