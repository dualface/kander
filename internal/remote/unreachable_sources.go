package remote

import (
	"errors"

	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

// unreachableWithSources adds to a failure to reach the server the server.url
// sources that config.WithServerURLSources renders. The project overlay wins
// over the scope file, so a user who changed only one of them otherwise cannot
// tell why the old address is used. The code and the cause stay; any other
// error is returned unchanged.
func unreachableWithSources(err error, cfg *config.Config, dir string) error {
	if !unreachable(err) {
		return err
	}
	code, message := command.Describe(err)
	return &command.Failure{Code: code, Message: config.WithServerURLSources(message, config.ServerURL(cfg), dir), Err: err}
}

// unreachable reports a transport failure or a failure already coded as an
// unreachable server, such as a local server that is not running.
func unreachable(err error) bool {
	if client.IsUnreachable(err) {
		return true
	}
	var failure *command.Failure
	return errors.As(err, &failure) && failure.Code == CodeUnreachable
}
