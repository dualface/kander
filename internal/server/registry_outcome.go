package server

import (
	"errors"
	"fmt"
	"slices"

	"github.com/dualface/kander/v2/api"
)

const registryUndecidedMessage = "the project registry write failed and the registry could not be read back, so the change may or may not be saved; restart the server to settle it from the registry on disk, then inspect the project before retrying"

type registryOutcome uint8

const (
	registryUndecided registryOutcome = iota
	registryKept
	registryReplaced
)

func (s *Server) failedRegistryOutcome(projectID string, revisions func(registry) map[string]uint64, previous, next uint64) (registryOutcome, error) {
	if s.registryReadFault != nil {
		if err := s.registryReadFault(); err != nil {
			return registryUndecided, err
		}
	}
	reg, _, err := readRegistryState(s.data)
	if err != nil {
		return registryUndecided, err
	}
	if !slices.ContainsFunc(reg.Projects, func(r registryProject) bool { return r.ID == projectID }) {
		return registryUndecided, errors.New("projects.json does not list project " + projectID)
	}
	switch revision := revisions(reg)[projectID]; revision {
	case next:
		return registryReplaced, nil
	case previous:
		return registryKept, nil
	default:
		return registryUndecided, fmt.Errorf("projects.json holds revision %d for project %s, want %d or %d", revision, projectID, previous, next)
	}
}

func (p *project) settleFailedRegistryWrite(cause error, revisions func(registry) map[string]uint64, previous, next uint64, restore, void func()) error {
	outcome, readErr := p.server.failedRegistryOutcome(p.info.ID, revisions, previous, next)
	switch outcome {
	case registryReplaced:
		p.log().Warn("registry write reported an error after the new revision reached the disk", "revision", next, "error", cause)
		return nil
	case registryKept:
		restore()
		void()
		return cause
	default:
		restore()
		p.bindingBroken, p.renameBroken = true, true
		p.log().Error("registry write failed and its outcome is unknown until the server restarts", "revision", next, "error", cause, "read_error", readErr)
		return apiError(api.CodeInternal, registryUndecidedMessage)
	}
}
