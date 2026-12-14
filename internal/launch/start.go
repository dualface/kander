package launch

import "github.com/dualface/kander/v2/internal/board"

// StartResult describes a started task. Foreground callers must consume Outcome.Wait.
type StartResult struct {
	executionID string
	TaskID      string
	Size        string
	Tier        string
	Agent       string
	Plan        LaunchPlan
	Outcome     LaunchOutcome
	// Superseded: a takeover, an adoption, or a release ended this start attempt
	// first. The start stepped aside and that is not a failure.
	Superseded bool
	Warnings   []string
}

// StartPreview contains read-only defaults for a start confirmation.
type StartPreview struct {
	Warnings []string
	TaskID   string
	State    string
	Size     string
	Tier     string
	Agent    string
	Launcher string
}

// StartProblem runs, read-only, the checks the TUI start path makes for one
// backlog card: the todo gate of the backlog -> todo move, then the card form
// check of start. It returns the first check the card fails, or nil. It reads
// no configuration, and nothing is moved, written or launched.
func StartProblem(entry board.Entry, text string) error {
	if problem := board.ValidateTodoContract(entry.Kind, text); problem != nil {
		return problem
	}
	return board.ValidateMutable(entry, text)
}
