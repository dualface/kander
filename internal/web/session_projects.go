package web

import (
	"cmp"
	"context"
	"slices"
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

const projectListProbeTimeout = 5 * time.Second

func projectListProbeContext(ctx context.Context) (context.Context, context.CancelFunc) {
	limit := projectListProbeTimeout
	if deadline, ok := ctx.Deadline(); ok {
		if half := time.Until(deadline) / 2; half > 0 && half < limit {
			limit = half
		}
	}
	return context.WithTimeout(ctx, limit)
}

func (b *sessionBackend) ListProjects(ctx context.Context) []ProjectOption {
	info := b.Project()
	out := []ProjectOption{{ID: info.ID, Name: info.Name, IsLocalCWD: true}}
	if b.session == nil || b.session.Client == nil || ctx.Err() != nil {
		return out
	}
	probeCtx, cancel := projectListProbeContext(ctx)
	list, err := b.session.Client.Projects(probeCtx)
	cancel()
	if err == nil {
		return appendServerProjects(out, info, list.Projects)
	}
	if ctx.Err() != nil {
		return out
	}
	return b.listHostRecordProjects(ctx, out, info)
}

func appendServerProjects(out []ProjectOption, active ProjectInfo, projects []api.Project) []ProjectOption {
	seenIDs := map[string]bool{}
	seenNames := map[string]bool{}
	if active.ID != "" {
		seenIDs[active.ID] = true
	}
	if active.Name != "" {
		seenNames[active.Name] = true
	}
	var others []ProjectOption
	for _, proj := range projects {
		if proj.ID == "" || proj.Name == "" || seenIDs[proj.ID] || seenNames[proj.Name] {
			continue
		}
		seenIDs[proj.ID] = true
		seenNames[proj.Name] = true
		others = append(others, ProjectOption{ID: proj.ID, Name: proj.Name, IsLocalCWD: false})
	}
	slices.SortFunc(others, func(a, b ProjectOption) int {
		if c := cmp.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return append(out, others...)
}

func (b *sessionBackend) listHostRecordProjects(ctx context.Context, out []ProjectOption, info ProjectInfo) []ProjectOption {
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
		projectID := reg.EffectiveProjectID()
		if projectID == "" || seenIDs[projectID] {
			continue
		}
		if config.PolicyOrigin(reg.ServerURL) != origin {
			continue
		}
		proj, err := b.session.Client.Project(projectID).Info(ctx)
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

func (b *sessionBackend) OverviewEventStream(ctx context.Context, options api.EventStreamOptions) (api.EventPage, error) {
	if b.session == nil || b.session.Client == nil {
		return api.EventPage{}, errEventsUnavailable
	}
	return b.session.Client.Events(ctx, options)
}
