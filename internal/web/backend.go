package web

import (
	"context"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/liveness"
)

type ProjectInfo struct {
	Name      string
	ID        string
	ServerURL string
	Root      string
}

type Backend interface {
	Project() ProjectInfo
	Location(task string) string
	KnownProject(ctx context.Context, name string) (bool, error)
	List(ctx context.Context, search string) (api.TaskList, error)
	Task(ctx context.Context, id string) (api.Task, error)
	Decisions(ctx context.Context, id string) (api.DecisionList, error)
	Document(ctx context.Context, id, path string) (api.Document, error)
	EventStream(ctx context.Context, options api.EventStreamOptions) (api.EventPage, error)
	EventHistory(ctx context.Context, options api.EventHistoryOptions) (api.EventHistoryPage, error)
	SceneIsLocal(task string, claim *api.ClaimView, window, session string) bool
	ObserveAgents(ctx context.Context, inputs []liveness.AgentStatusInput) []liveness.Report
	StartProblem(task api.Task) error
	PreviewStart(ctx context.Context, id, agent, launcher string) (launch.StartPreview, error)
	ContainerLauncher(name string) bool
	Start(ctx context.Context, agent, launcher, id string, expectedRevision *uint64) (launch.StartResult, error)
	Move(ctx context.Context, id string, request api.Move) (api.Task, error)
	Focus(ctx context.Context, window string) (bool, string)
	PreviewChat() (launch.ChatPreview, error)
	StartChat(message string) (launch.ChatResult, error)
}

const (
	readTimeout    = 15 * time.Second
	writeTimeout   = 30 * time.Second
	observeTimeout = 8 * time.Second
	eventWait      = 10 * time.Second
	heartbeat      = 15 * time.Second
	eventBackoff   = 2 * time.Second
)
