package liveness

import (
	"context"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	_ "github.com/dualface/kander/v2/internal/terminal/builtin"
)

const (
	Alive             = "alive"
	Stopped           = "stopped"
	Drifted           = "drifted"
	Unknown           = "unknown"
	AliveOrphaned     = "alive-orphaned"
	IdentityMismatch  = "identity-mismatch"
	Unprobeable       = "unprobeable"
	RuntimeUnreported = "unreported"
)

var lookPath = process.LookPath

type TaskSession struct {
	Agent     string
	Reference string
	Lookup    config.AgentLookup
}

func (s TaskSession) definition() (config.AgentDefinition, error) {
	return s.Lookup.Agent(s.Agent)
}

type ExecutorEvidence struct {
	Window   string
	Matches  int
	Unmarked bool
}

type ReferenceResolver func(context.Context) (string, error)

type ObservationIdentity struct {
	TaskID    string `json:"task_id"`
	Session   string `json:"session"`
	Window    string `json:"window"`
	Owner     string `json:"owner"`
	StartedAt string `json:"started_at"`
}

func identityFrom(entry board.Entry, text string) ObservationIdentity {
	return ObservationIdentity{
		TaskID:    entry.TaskID,
		Session:   board.MetadataFrom(text, "SESSION"),
		Window:    board.MetadataFrom(text, "WINDOW"),
		Owner:     board.MetadataFrom(text, "OWNER"),
		StartedAt: board.MetadataFrom(text, "STARTED_AT"),
	}
}

type Report struct {
	TaskID           string
	Agent            string
	Status           string
	Channel          string
	Container        string
	Detail           string
	NewWindow        string
	ObservedAt       time.Time           `json:"observed_at"`
	Identity         ObservationIdentity `json:"identity"`
	RuntimeState     string              `json:"runtime_state"`
	ObservationValid bool                `json:"observation_valid"`
	Evidence         *ExecutorEvidence   `json:"-"`
	Reference        string              `json:"-"`
}

func (r Report) ValidFor(entry board.Entry, text string) bool {
	return r.ObservationValid && !r.ObservedAt.IsZero() && r.Identity == identityFrom(entry, text)
}

func t(id string, args ...any) string {
	return config.Text(id, args...)
}
