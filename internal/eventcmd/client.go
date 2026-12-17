package eventcmd

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

const readOnlyClientID = "readonly-events"

type eventScope struct {
	client    *client.Client
	global    bool
	projectID string
	projects  []string
}

func (s eventScope) history(ctx context.Context, opts api.EventHistoryOptions) (api.EventHistoryPage, error) {
	if s.global {
		opts.Projects = s.projects
		return s.client.EventsHistory(ctx, opts)
	}
	return s.client.Project(s.projectID).EventsHistory(ctx, opts)
}

func (s eventScope) stream(ctx context.Context, opts api.EventStreamOptions) (api.EventPage, error) {
	if s.global {
		opts.Projects = s.projects
		return s.client.Events(ctx, opts)
	}
	return s.client.Project(s.projectID).EventsWithOptions(ctx, opts)
}

func isProjectID(s string) bool {
	if len(s) != 18 || !strings.HasPrefix(s, "p-") {
		return false
	}
	for i := 2; i < len(s); i++ {
		b := s[i]
		if (b < '0' || b > '9') && (b < 'a' || b > 'f') {
			return false
		}
	}
	return true
}

func validateProjectFilter(raw string) error {
	if isProjectID(raw) || api.ValidProjectName(raw) {
		return nil
	}
	return command.Usage("events.invalid_project", command.Escape(raw))
}

func validateServerURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", command.Usage("events.invalid_server", command.Escape(raw))
	}
	return strings.TrimRight(trimmed, "/"), nil
}

func openReadOnlyScope(serverFlag string, projects []string, allProjects bool) (eventScope, error) {
	needBoundProject := !allProjects && len(projects) == 0
	var cfg *config.Config
	var serverURL string
	if serverFlag != "" {
		var err error
		serverURL, err = validateServerURL(serverFlag)
		if err != nil {
			return eventScope{}, err
		}
	}
	if serverURL == "" || needBoundProject {
		restoreOverlay := config.KeepEmptyOverlay()
		loaded, err := config.Load(false)
		restoreOverlay()
		if err != nil {
			return eventScope{}, err
		}
		cfg = loaded
		if serverURL == "" {
			serverURL = config.ServerURL(cfg)
		}
	}
	c, err := client.New(serverURL, readOnlyClientID)
	if err != nil {
		return eventScope{}, err
	}
	if allProjects {
		return eventScope{client: c, global: true}, nil
	}
	if len(projects) > 1 {
		return eventScope{client: c, global: true, projects: projects}, nil
	}
	if len(projects) == 1 {
		projID := projects[0]
		if !isProjectID(projID) {
			projID = api.ProjectID(projID)
		}
		return eventScope{client: c, projectID: projID}, nil
	}
	if cfg == nil || cfg.Project.Name == "" {
		return eventScope{}, command.Coded("not_configured", errors.New(config.Text("remote.not_configured")))
	}
	return eventScope{client: c, projectID: api.ProjectID(cfg.Project.Name)}, nil
}

func isNonTransientTransportError(err error) bool {
	var (
		certVerifyErr *tls.CertificateVerificationError
		recordHdrErr  tls.RecordHeaderError
		unknownAuth   x509.UnknownAuthorityError
		certInvalid   x509.CertificateInvalidError
		hostnameErr   x509.HostnameError
		sysRootsErr   x509.SystemRootsError
		unhandledExt  x509.UnhandledCriticalExtension
		constraintErr x509.ConstraintViolationError
		insecureAlg   x509.InsecureAlgorithmError
	)
	return errors.As(err, &certVerifyErr) ||
		errors.As(err, &recordHdrErr) ||
		errors.As(err, &unknownAuth) ||
		errors.As(err, &certInvalid) ||
		errors.As(err, &hostnameErr) ||
		errors.As(err, &sysRootsErr) ||
		errors.As(err, &unhandledExt) ||
		errors.As(err, &constraintErr) ||
		errors.As(err, &insecureAlg)
}

func isTransientStreamError(err error) bool {
	if isNonTransientTransportError(err) {
		return false
	}
	if client.IsUnreachable(err) {
		return true
	}
	var apiErr *api.Error
	if errors.As(err, &apiErr) {
		return apiErr.Code == api.CodeNotReady || apiErr.Status == http.StatusBadGateway || apiErr.Status == http.StatusGatewayTimeout
	}
	var netErr net.Error
	return errors.As(err, &netErr)
}
