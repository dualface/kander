package server

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	core "github.com/dualface/kander/v2/internal/server"
)

type ServerHooksPolicy struct {
	Enabled                    bool
	HooksDir                   string
	AllowExecHooks             bool
	AllowPrivateWebhookTargets bool
	PinMaxAge                  time.Duration
	MaxConcurrentDeliveries    int
}

type Options struct {
	DataDir            string
	TTL                time.Duration
	RenewInterval      time.Duration
	Logger             *slog.Logger
	Version            string
	Hooks              Hooks
	HooksPolicy        ServerHooksPolicy
	ImportUploadLimits *api.ImportUploadLimits
	EventMaxAge        time.Duration
	EventMaxRows       int64
	MinPinnedEventSeq  func() uint64
	RulesAutoUpdate    bool
}

type Hooks struct {
	Authorize           func(context.Context, Request) error
	AuthorizeAssignment func(context.Context, Assignment) error
	Attribution         func(context.Context) (string, bool)
}

type Request struct {
	Pattern   string
	Method    string
	Project   string
	ProjectID string
	Task      string
	Group     string
}

type Assignment struct {
	Request  Request
	Assignee string
}

var ErrAssigneeRejected = core.ErrAssigneeRejected

type Route struct {
	Pattern    string
	Authorized bool
}

func Routes() []Route {
	inventory := core.Routes()
	routes := make([]Route, len(inventory))
	for i, r := range inventory {
		routes[i] = Route(r)
	}
	return routes
}

type SubscribeFilter struct {
	Projects []string
	Types    []string
}

type Notification struct {
	Event  api.Event
	Cursor string
	Reset  bool
}

type Server struct {
	impl *core.Server
}

func Open(options Options) (*Server, error) {
	hooks := core.Hooks{Attribution: options.Hooks.Attribution}
	if authorize := options.Hooks.Authorize; authorize != nil {
		hooks.Authorize = func(ctx context.Context, r core.Request) error {
			return authorize(ctx, Request(r))
		}
	}
	if authorize := options.Hooks.AuthorizeAssignment; authorize != nil {
		hooks.AuthorizeAssignment = func(ctx context.Context, a core.Assignment) error {
			return authorize(ctx, Assignment{Request: Request(a.Request), Assignee: a.Assignee})
		}
	}
	logger := options.Logger
	if logger == nil {
		logger = slog.New(slog.NewJSONHandler(os.Stderr, nil))
	}
	s, err := core.Open(core.Options{
		DataDir:            options.DataDir,
		TTL:                options.TTL,
		RenewInterval:      options.RenewInterval,
		Logger:             logger,
		Version:            options.Version,
		Hooks:              hooks,
		HooksPolicy:        core.ServerHooksPolicy(options.HooksPolicy),
		ImportUploadLimits: options.ImportUploadLimits,
		EventMaxAge:        options.EventMaxAge,
		EventMaxRows:       options.EventMaxRows,
		MinPinnedEventSeq:  options.MinPinnedEventSeq,
		RulesAutoUpdate:    options.RulesAutoUpdate,
		Remarks: func(code, text string) {
			level := slog.LevelWarn
			if code == "board_journal_partitioned" {
				level = slog.LevelInfo
			}
			logger.Log(context.Background(), level, "board remark", "code", code, "text", strings.TrimRight(text, "\r\n"))
		},
	})
	if err != nil {
		return nil, err
	}
	return &Server{impl: s}, nil
}

func (s *Server) Handler() http.Handler { return s.impl.Handler() }

func (s *Server) TaskAccess(ctx context.Context, projectID, taskID string) (api.TaskAccess, error) {
	return s.impl.TaskAccess(ctx, projectID, taskID)
}

func (s *Server) Subscribe(ctx context.Context, projectID, cursor string) (<-chan Notification, error) {
	return core.Subscribe(ctx, s.impl, projectID, cursor, func(event api.Event, cursor string, reset bool) Notification {
		return Notification{Event: event, Cursor: cursor, Reset: reset}
	})
}

func (s *Server) SubscribeAll(ctx context.Context, cursor string, filter SubscribeFilter) (<-chan Notification, error) {
	return core.SubscribeAll(ctx, s.impl, cursor, core.SubscribeFilter{
		Projects: filter.Projects,
		Types:    filter.Types,
	}, func(event api.Event, cursor string, reset bool) Notification {
		return Notification{Event: event, Cursor: cursor, Reset: reset}
	})
}

func (s *Server) Close() error { return s.impl.Close() }
