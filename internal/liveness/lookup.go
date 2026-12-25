package liveness

import (
	"context"
	"strings"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/terminal"
)

func ParseTaskSession(text string) *TaskSession {
	return ParseSessionValue(board.MetadataFrom(text, board.FieldSession))
}

func ParseSessionValue(value string) *TaskSession {
	if value == "" {
		return nil
	}
	parts := strings.Fields(value)
	if len(parts) == 0 {
		return nil
	}
	agent := parts[0]
	reference := ""
	if len(parts) > 1 {
		reference = parts[1]
	}
	if !config.ValidAgentName(agent) || len(parts) > 2 || (reference != "" && !config.ValidSessionReference(reference)) {
		return nil
	}
	return &TaskSession{Agent: agent, Reference: reference}
}

func lookupIdentity(session TaskSession) terminal.Identity {
	var (
		loaded  bool
		def     config.AgentDefinition
		loadErr error
	)
	load := func() (config.AgentDefinition, error) {
		if !loaded {
			def, loadErr = session.definition()
			loaded = true
		}
		return def, loadErr
	}
	return terminal.Identity{
		Agent:     session.Agent,
		Reference: session.Reference,
		ProcessName: func() (string, error) {
			d, err := load()
			return d.ProcessName, err
		},
		ProcessMatch: func(actual string) bool {
			d, err := load()
			return err == nil && d.MatchesProcessName(actual)
		},
		Lookup: session.Lookup,
	}
}

func ReverseLookup(ctx context.Context, backend terminal.Backend, program string, session TaskSession) (terminal.Address, error) {
	return backend.ReverseLookup(ctx, terminal.Conn{Program: program, Run: terminal.ProbeRunner}, lookupIdentity(session))
}
