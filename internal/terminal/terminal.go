package terminal

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
)

type Runner func(ctx context.Context, program string, args []string) (probe.Result, error)

type InputRunner func(ctx context.Context, program string, args []string, input string) (probe.Result, error)

type EnvRunner func(ctx context.Context, program string, args []string, unset []string) (probe.Result, error)

type Conn struct {
	Program  string
	Run      Runner
	RunInput InputRunner
	RunEnv   EnvRunner
}

type Capabilities struct {
	Container         bool
	Focus             bool
	PaneMetadata      bool
	ForegroundProcess bool
	AgentIdentity     bool
	ProgramStatus     bool
	SessionReport     bool
	WaitOutput        bool
	POSIXOnly         bool
	Detached          bool
}

type Address struct {
	Session   string
	Container string
	Pane      string
}

type Target struct {
	Program        string
	Session        string
	SessionExists  bool
	Workspace      string
	Project        string
	Windows        bool
	Title          string
	FallbackSpace  string `json:",omitempty"`
	OriginFallback bool   `json:",omitempty"`
}

type PrepareRequest struct {
	Project  string
	Command  string
	Windows  bool
	LookPath func(string) (string, error)
	Getenv   func(string) string
	TTY      func() bool
}

type PaneFacts struct {
	Gone              bool
	GoneDetail        string
	Command           string
	InMode            string
	Dead              string
	SessionMarker     string
	Agent             string
	AgentStatus       string
	AgentSession      string
	AgentSessionKind  string
	Container         string
	ProgramStatus     bool
	AgentApp          string
	AgentStatusReason string
}

type Topology struct {
	Session   string
	Container string
	PaneCount string
	Panes     []string
}

type Identity struct {
	Agent        string
	Reference    string
	ProcessName  func() (string, error)
	ProcessMatch func(string) bool
	Lookup       config.AgentLookup
}

type SessionReport struct {
	Context   context.Context
	Conn      Conn
	Pane      string
	Agent     string
	Reference string
	Deadline  time.Time
	Now       func() time.Time
}

type FocusResult struct {
	Success bool
	ID      string
	Args    []any
}

type Backend interface {
	Name() string
	Capabilities() Capabilities
	Executable() string
	VersionArgs() []string

	OpaqueAddress(Address) string
	ParseAddress(value string) (Address, bool)
	ParseFocusAddress(fields []string) (Address, bool)

	AutoDetect(getenv func(string) string) bool
	Prepare(PrepareRequest) (Target, error)
	StartedLines(head string, target Target, address Address, getenv func(string) string) []string

	CreateContainer(conn Conn, target Target, cwd, label string) (Address, error)
	WaitReady(conn Conn, pane string, timeoutMS int) error
	RunCommand(conn Conn, pane, cwdQuoted, command string, posix bool) error
	SetSessionMarker(conn Conn, pane, value string) error
	ReportSession(SessionReport) error

	PaneFacts(ctx context.Context, conn Conn, pane string) (PaneFacts, error)
	ReadOutput(ctx context.Context, conn Conn, pane string) (string, error)
	WaitOutput(ctx context.Context, conn Conn, pane, match string, timeoutMS int) error
	DeliverText(ctx context.Context, conn Conn, pane, text string) error
	Topology(ctx context.Context, conn Conn, address Address) (Topology, error)
	ContainerExists(ctx context.Context, conn Conn, address Address) (bool, error)
	ReverseLookup(ctx context.Context, conn Conn, identity Identity) (Address, error)
	Focus(ctx context.Context, conn Conn, address Address) FocusResult
	CloseContainer(ctx context.Context, conn Conn, address Address) error
}

const DefaultReadyTimeout = 15 * time.Second

var ErrUnsupported = errors.New("terminal: operation not supported by this backend")

var ErrNoReportChannel = errors.New("terminal: session report channel is not configured")

type MatchError struct {
	Matches int
	Cause   error
}

func (e *MatchError) Error() string { return e.Cause.Error() }
func (e *MatchError) Unwrap() error { return e.Cause }

type IncompleteLookupError struct {
	Matches    int
	Candidates int
	Cause      error
}

func (e *IncompleteLookupError) Error() string { return e.Cause.Error() }
func (e *IncompleteLookupError) Unwrap() error { return e.Cause }

type SessionMatch int

const (
	SessionMatches SessionMatch = iota
	SessionDiffers
	SessionUncertain
)

func FormatAddress(backend Backend, address Address) string {
	if !backend.Capabilities().Container {
		return backend.Name()
	}
	return backend.Name() + ":" + backend.OpaqueAddress(address)
}

type ErrorKind int

const (
	KindExec ErrorKind = iota + 1
	KindExit
	KindNotJSON
	KindNotObject
	KindMissingResult
	KindInvalidResponse
)

type CommandError struct {
	Kind    ErrorKind
	Message string
	Cause   error
	Code    int
	Stderr  string
}

func (e *CommandError) Error() string { return e.Message }

func (e *CommandError) Unwrap() error { return e.Cause }

func (e *CommandError) Detail() string {
	if e.Kind == KindExec && e.Cause != nil {
		return e.Cause.Error()
	}
	if detail := strings.TrimSpace(e.Stderr); detail != "" {
		return detail
	}
	return "exit " + strconv.Itoa(e.Code)
}

func AsCommandError(err error) (*CommandError, bool) {
	var commandErr *CommandError
	ok := errors.As(err, &commandErr)
	return commandErr, ok
}
