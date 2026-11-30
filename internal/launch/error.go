package launch

import (
	"errors"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
)

// CodeExecutableNotFound is the error code of a failure that wraps
// process.ErrExecutableNotFound: an agent, its session allocator, or a
// terminal program is not on PATH.
const CodeExecutableNotFound = "executable_not_found"

func init() { command.RegisterClassifier(classifyExecutableNotFound) }

// classifyExecutableNotFound gives a program missing from PATH its stable code
// and keeps the localized text of the failure.
func classifyExecutableNotFound(err error) (code, message string, ok bool) {
	if errors.Is(err, process.ErrExecutableNotFound) {
		return CodeExecutableNotFound, err.Error(), true
	}
	return "", "", false
}

// Error is a displayable failure of start/resume.
type Error struct {
	Message    string
	Code       string
	PaneOutput string
	// Summary excludes the screen argument while Message keeps its old text.
	Summary string
	// Err is the cause the failure wraps, if any; it is not part of the message.
	Err error
}

func (e *Error) Error() string { return e.Message }

// Unwrap returns the cause, so errors.Is and errors.As reach it.
func (e *Error) Unwrap() error { return e.Err }

func launchError(id string, args ...any) *Error {
	return &Error{Code: id, Message: config.Text(id, args...)}
}

// launchPaneError marks only a real screen argument. Some callers of the same
// message pass a configuration error instead, which must stay in the summary.
func launchPaneError(id string, args ...any) *Error {
	e := launchError(id, args...)
	if len(args) > 0 {
		if output, ok := args[len(args)-1].(string); ok {
			e.PaneOutput = output
			summaryArgs := append([]any(nil), args...)
			summaryArgs[len(summaryArgs)-1] = ""
			e.Summary = config.Text(id, summaryArgs...)
		}
	}
	return e
}

// agentNotInPathError reports an agent executable, or a session allocator,
// that does not resolve on PATH; it wraps process.ErrExecutableNotFound.
func agentNotInPathError(executable string) *Error {
	return &Error{Message: config.Text("launch.agent_is_not_in_path", executable), Err: process.ErrExecutableNotFound}
}

// unavailableAgentError reports an agent the configuration names but this version
// cannot use: an unusable agents entry, or a name only a newer version knows.
func unavailableAgentError(cfg *config.Config, name string) *Error {
	return &Error{Message: config.UnavailableAgentError(cfg, name).Error()}
}

func t(id string, args ...any) string {
	return config.Text(id, args...)
}
