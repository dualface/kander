package web

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/focus"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/liveness"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
)

type eventSource interface {
	EventsWithOptions(context.Context, api.EventStreamOptions) (api.EventPage, error)
	EventsHistory(context.Context, api.EventHistoryOptions) (api.EventHistoryPage, error)
}

type sessionBackend struct {
	session     *remote.Session
	cwd         string
	events      eventSource
	basicEvents func(context.Context, string, time.Duration) (api.EventPage, error)
}

func NewSessionBackend(session *remote.Session, cwd string) Backend {
	events, _ := session.Project.(eventSource)
	return &sessionBackend{session: session, cwd: cwd, events: events, basicEvents: session.Project.Events}
}

func (b *sessionBackend) Project() ProjectInfo {
	return ProjectInfo{Name: b.session.Info.Name, ID: b.session.Info.ID, ServerURL: b.session.ServerURL, Root: b.session.Location("")}
}

func (b *sessionBackend) Location(task string) string { return b.session.Location(task) }

func (b *sessionBackend) KnownProject(ctx context.Context, name string) (bool, error) {
	_, err := b.session.Client.ProjectByName(ctx, name)
	if err == nil {
		return true, nil
	}
	if api.IsCode(err, api.CodeNotFound) {
		return false, nil
	}
	return false, err
}

func (b *sessionBackend) List(ctx context.Context, search string) (api.TaskList, error) {
	return b.session.Project.ListWithOptions(ctx, api.TaskListOptions{Search: search})
}

func (b *sessionBackend) Task(ctx context.Context, id string) (api.Task, error) {
	return b.session.Project.Show(ctx, id)
}

func (b *sessionBackend) Decisions(ctx context.Context, id string) (api.DecisionList, error) {
	return b.session.Project.Decisions(ctx, id)
}

func (b *sessionBackend) Document(ctx context.Context, id, path string) (api.Document, error) {
	return b.session.Project.Document(ctx, id, path)
}

var errEventsUnavailable = errors.New("the board service does not provide Protocol 11 events")

func (b *sessionBackend) EventStream(ctx context.Context, options api.EventStreamOptions) (api.EventPage, error) {
	if b.events == nil {
		return b.basic(ctx, options)
	}
	page, err := b.events.EventsWithOptions(ctx, options)
	if api.IsCode(err, api.CodeProtocolIncompatible) {
		return b.basic(ctx, options)
	}
	return page, err
}

func (b *sessionBackend) basic(ctx context.Context, options api.EventStreamOptions) (api.EventPage, error) {
	if b.basicEvents == nil {
		return api.EventPage{}, errEventsUnavailable
	}
	return b.basicEvents(ctx, options.Cursor, options.Wait)
}

func (b *sessionBackend) EventHistory(ctx context.Context, options api.EventHistoryOptions) (api.EventHistoryPage, error) {
	if b.events == nil {
		return api.EventHistoryPage{}, errEventsUnavailable
	}
	return b.events.EventsHistory(ctx, options)
}

func (b *sessionBackend) SceneIsLocal(task string, claim *api.ClaimView, window, session string) bool {
	return b.session.SceneIsLocal(task, claim, window, session)
}

func (b *sessionBackend) ObserveAgents(ctx context.Context, inputs []liveness.AgentStatusInput) []liveness.Report {
	return liveness.ObserveAgentStatus(ctx, inputs, liveness.BatchOptions{})
}

func (b *sessionBackend) StartProblem(task api.Task) error {
	entry := board.Entry{
		TaskID: task.TaskID, State: task.State, Kind: board.MetadataFrom(task.Text, board.FieldSize),
		Path: b.session.Location(task.TaskID), Document: b.session.Location(task.TaskID) + "/spec.md",
	}
	return launch.StartProblem(entry, task.Text)
}

func (b *sessionBackend) PreviewStart(ctx context.Context, id, agent, launcher string) (launch.StartPreview, error) {
	return launch.PreviewRemoteStartWithOptions(ctx, b.session, id, agent, launcher)
}

func (b *sessionBackend) ContainerLauncher(name string) bool {
	return terminal.HasCapability(name, func(c terminal.Capabilities) bool { return c.Container })
}

func (b *sessionBackend) Start(_ context.Context, agent, launcher, id string, expectedRevision *uint64) (launch.StartResult, error) {
	return launch.StartRemoteWithExpectedRevision(agent, launcher, id, expectedRevision)
}

func (b *sessionBackend) Move(ctx context.Context, id string, request api.Move) (api.Task, error) {
	return b.session.MoveTask(ctx, id, request)
}

func (b *sessionBackend) Focus(ctx context.Context, window string) (bool, string) {
	result := focus.Window(ctx, window)
	return result.Success, result.Message
}

func (b *sessionBackend) PreviewChat() (launch.ChatPreview, error) { return launch.PreviewChat() }

func (b *sessionBackend) StartChat(message string) (launch.ChatResult, error) {
	return launch.StartChat(launch.ChatRequest{Root: filepath.Join(remote.ProjectDir(b.cwd), "task-context"), Message: message})
}
