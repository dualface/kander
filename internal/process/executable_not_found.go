package process

import "errors"

// ErrExecutableNotFound is the cause of a failure to find a program a command needs on PATH:
// an execution agent, its session allocator, or a terminal program. Errors that report such a
// failure wrap it, so a caller recognizes the case with errors.Is whatever language the message
// is in; with --json it is reported with the code executable_not_found.
var ErrExecutableNotFound = errors.New("executable not found")
