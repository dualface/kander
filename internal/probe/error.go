package probe

import (
	"context"
	"errors"
	"github.com/dualface/kander/v2/internal/config"
)

// Error is a displayable failure of pane fact collection; it carries no delivery or liveness policy.
type Error struct {
	Message string
	// Err is the cause the failure wraps, if any; it is not part of the message.
	Err error
}

func (e *Error) Error() string { return e.Message }

// Unwrap returns the cause, so errors.Is and errors.As reach it.
func (e *Error) Unwrap() error { return e.Err }

func probeError(id string, args ...any) *Error {
	return &Error{Message: config.Text(id, args...)}
}

// FailureDetail localizes cancellation without discarding the underlying cause.
func FailureDetail(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return config.Text("probe.deadline_exceeded", err.Error())
	}
	if errors.Is(err, context.Canceled) {
		return config.Text("probe.canceled", err.Error())
	}
	return err.Error()
}
