// Package server embeds the Kander project service in a host process.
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

// Options configure an embedded instance. DataDir must be an absolute path.
// Zero lease durations and a nil Logger use the service defaults.
type Options struct {
	// DataDir is the absolute path of the host's Kander data directory.
	DataDir string
	// TTL is the duration of a claim lease.
	TTL time.Duration
	// RenewInterval is the recommended interval between lease renewals.
	RenewInterval time.Duration
	// Logger receives server diagnostics and board remarks.
	Logger *slog.Logger
	// Version is the build identifier reported by the service.
	Version string
	// Hooks supply optional host authorization and attribution.
	Hooks Hooks
	// ImportUploadLimits bound the board uploads of the import route, both
	// the request body and the manifest. Nil uses
	// api.DefaultImportUploadLimits. Every field must be positive and
	// Manifest must fit in 32 bits, or Open fails.
	ImportUploadLimits *api.ImportUploadLimits
	// EventMaxAge caps event retention age; zero uses the default (30d).
	EventMaxAge time.Duration
	// EventMaxRows caps retained rows in events.sqlite; zero uses the default (200,000).
	EventMaxRows int64
	// MinPinnedEventSeq, when set, protects events with seq >= returned value from pruning.
	MinPinnedEventSeq func() uint64
}

// Hooks provide the host's request policy and caller identity.
// Requests can invoke the hooks concurrently.
type Hooks struct {
	// Authorize is called once for an eligible request before any board access.
	// A nil hook allows the request. An error denies it without exposing its text.
	Authorize func(context.Context, Request) error
	// AuthorizeAssignment runs after route authorization and assignee
	// validation, before board locking or idempotency handling, even on replay.
	// ErrAssigneeRejected maps to HTTP 400, other errors to HTTP 403.
	// The response never includes the host's error text.
	AuthorizeAssignment func(context.Context, Assignment) error
	// Attribution takes the accepted request's context and reports the host's
	// caller identity. When set, a false result denies attributed operations
	// instead of falling back to a caller-supplied value.
	Attribution func(context.Context) (string, bool)
}

// Request describes the matched route and its authorization scope. Pattern
// is the registered method and path template, while Method is the actual HTTP
// method. Project is the registered name for ProjectID, when known. ProjectID,
// Task and Group come only from the matching URL path parameters.
type Request struct {
	// Pattern is the registered method and path template.
	Pattern string
	// Method is the incoming HTTP method.
	Method string
	// Project is the registered name, or empty when not known or scoped.
	Project string
	// ProjectID is the matched project ID, or empty on a host-level route.
	ProjectID string
	// Task is the matched task ID, or empty when not scoped to a task.
	Task string
	// Group is the matched group ID, or empty when not scoped to a group.
	Group string
}

// Assignment describes the assignee value proposed by an assignment request.
type Assignment struct {
	// Request is the same route scope supplied to Authorize.
	Request Request
	// Assignee is the validated, normalized value that would be written.
	Assignee string
}

// ErrAssigneeRejected reports that the host rejected the assignee as invalid.
// Return it, or wrap it, from Hooks.AuthorizeAssignment to deny with HTTP 400.
var ErrAssigneeRejected = core.ErrAssigneeRejected

// Route describes one pattern registered by Handler.
type Route struct {
	// Pattern is the registered method and path template.
	Pattern string
	// Authorized reports whether eligible requests pass through Authorize.
	Authorized bool
}

// Routes returns a fresh list of the patterns Handler registers, in registration
// order. It does not open a data directory.
func Routes() []Route {
	inventory := core.Routes()
	routes := make([]Route, len(inventory))
	for i, r := range inventory {
		routes[i] = Route(r)
	}
	return routes
}

// SubscribeFilter narrows a server-wide SubscribeAll stream.
// Projects accepts project IDs or registered project names; empty matches all projects.
// Types accepts exact canonical event types or <domain>.* wildcards; empty matches all types.
type SubscribeFilter struct {
	Projects []string
	Types    []string
}

// Notification contains a project event or a reset of the subscriber's view.
// Cursor is the position of Event or, on Reset, the current position of the log.
type Notification struct {
	// Event is the recorded event. It is zero on reset.
	Event api.Event
	// Cursor is the event position or the stream tip at reset.
	Cursor string
	// Reset requires the subscriber to refresh its view of the board.
	Reset bool
}

// Server is an opened Kander service with exclusive use of its data directory.
type Server struct {
	impl *core.Server
}

// Open locks the data directory and recovers its projects. It does not listen
// on a socket, register signal handlers, or manage the host process. One project
// failing to open does not make Open fail: its cause goes to Options.Logger,
// background retries continue, and requests and calls naming it return not_ready.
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
		DataDir: options.DataDir, TTL: options.TTL, RenewInterval: options.RenewInterval,
		Logger: logger, Version: options.Version, Hooks: hooks, ImportUploadLimits: options.ImportUploadLimits,
		EventMaxAge: options.EventMaxAge, EventMaxRows: options.EventMaxRows, MinPinnedEventSeq: options.MinPinnedEventSeq,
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

// Handler returns the service's /api/v1 routes. Wrap it in the host's
// authentication middleware and mount it at the root of its URL space.
func (s *Server) Handler() http.Handler { return s.impl.Handler() }

// TaskAccess returns current attribution, state and revision for a task in a
// project identified by its ID. It does not invoke authorization hooks and can
// be called from one. A missing resource returns api.CodeNotFound, and an
// untrusted index returns api.CodeIndexRebuilding. A registered project that
// failed to open returns api.CodeNotReady. Hosts should deny on errors.
func (s *Server) TaskAccess(ctx context.Context, projectID, taskID string) (api.TaskAccess, error) {
	return s.impl.TaskAccess(ctx, projectID, taskID)
}

// Subscribe streams events for a registered project by ID, after the given
// /events or snapshot cursor. A stale or empty cursor starts with a reset.
// A slow reader can also receive a reset and should refresh its board view.
// The channel closes on context cancellation or service shutdown. A registered
// project that failed to open returns api.CodeNotReady.
func (s *Server) Subscribe(ctx context.Context, projectID, cursor string) (<-chan Notification, error) {
	return core.Subscribe(ctx, s.impl, projectID, cursor, func(event api.Event, cursor string, reset bool) Notification {
		return Notification{Event: event, Cursor: cursor, Reset: reset}
	})
}

// SubscribeAll streams server-wide events after cursor, optionally filtered by
// project IDs/names and canonical event types or <domain>.* wildcards. A stale
// or empty cursor starts with a reset, and a slow reader receives a reset
// without blocking writers. The channel closes on context cancellation or
// service shutdown.
func (s *Server) SubscribeAll(ctx context.Context, cursor string, filter SubscribeFilter) (<-chan Notification, error) {
	return core.SubscribeAll(ctx, s.impl, cursor, core.SubscribeFilter{
		Projects: filter.Projects,
		Types:    filter.Types,
	}, func(event api.Event, cursor string, reset bool) Notification {
		return Notification{Event: event, Cursor: cursor, Reset: reset}
	})
}

// Close cancels subscriptions and rejects new project operations, including
// those still waiting for a project lock, with not_ready. It waits for
// operations already holding project locks before releasing the data
// directory lock. The host should stop accepting requests and drain handlers
// first to avoid failing queued requests.
func (s *Server) Close() error { return s.impl.Close() }
