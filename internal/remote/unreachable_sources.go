package remote

import (
	"errors"
	"strings"

	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

// unreachableWithSources adds to a failure to reach the server the server.url
// in force, where it comes from, and what the project overlay and the scope
// file each set. The project overlay wins over the scope file, so a user who
// changed only one of them otherwise cannot tell why the old address is used.
// Any other error is returned unchanged.
func unreachableWithSources(err error, cfg *config.Config, dir string) error {
	if !unreachable(err) {
		return err
	}
	_, message := command.Describe(err)
	sources, sourcesErr := config.ReadServerURLSources(dir)
	return &command.Failure{Code: CodeUnreachable, Message: message + "\n" + serverURLSourceLines(config.ServerURL(cfg), sources, sourcesErr), Err: err}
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

// serverURLSourceLines renders the effective address and its source, then one
// line per layer. When the layers could not be read, only the effective
// address is named: the connection failure stays the error reported.
func serverURLSourceLines(effective string, s config.ServerURLSources, sourcesErr error) string {
	if sourcesErr != nil {
		return config.Text("remote.server_url_effective", effective, config.Text("remote.server_url_sources_unreadable", sourcesErr.Error()))
	}
	origin := config.Text("remote.server_url_from_default")
	switch {
	case s.OverlayURL != "":
		origin = config.Text("remote.server_url_from_project")
	case s.ScopeURL != "":
		origin = config.Text("remote.server_url_from_global")
	}
	lines := []string{config.Text("remote.server_url_effective", effective, origin)}
	if s.OverlayPath == "" {
		lines = append(lines, config.Text("remote.server_url_project_none"))
	} else {
		lines = append(lines, config.Text("remote.server_url_project_line", s.OverlayPath, orUnset(s.OverlayURL)))
	}
	lines = append(lines, config.Text("remote.server_url_global_line", s.ScopePath, orUnset(s.ScopeURL)))
	return strings.Join(lines, "\n")
}

func orUnset(url string) string {
	if url == "" {
		return config.Text("remote.server_url_unset")
	}
	return url
}
