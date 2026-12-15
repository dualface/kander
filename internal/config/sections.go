package config

import (
	"net"
	"net/url"
	"os"
	"regexp"
	"strings"
)

// Git holds the Git workflow preferences the released rules read.
type Git struct {
	// BranchMode selects the mainline branch that single cards and task group
	// branches integrate into: develop below a stable main (main-develop), or
	// main itself (main-only).
	BranchMode string `json:"branch_mode"`
}

const (
	GitBranchModeMainDevelop = "main-develop"
	GitBranchModeMainOnly    = "main-only"
)

// GitBranchModes lists the accepted values of git.branch_mode.
var GitBranchModes = []string{GitBranchModeMainDevelop, GitBranchModeMainOnly}

func DefaultGit() Git {
	return Git{BranchMode: GitBranchModeMainDevelop}
}

// validateGit accepts a missing key as the default; a config written before
// the section existed therefore keeps the main + develop workflow.
func validateGit(raw any) (Git, error) {
	return validateSingleFieldObject(raw, "config.git_must_be_a_json_object", "branch_mode", DefaultGit(), func(val any, dst *Git) error {
		mode, err := validateChoice(val, GitBranchModes, "git.branch_mode")
		if err != nil {
			return err
		}
		dst.BranchMode = mode
		return nil
	})
}

// MainlineBranch names the branch that single cards and task group branches
// integrate into under the configured branch mode.
func MainlineBranch(cfg *Config) string {
	if cfg == nil {
		return MainlineBranchFor("")
	}
	return MainlineBranchFor(cfg.Git.BranchMode)
}

// MainlineBranchFor names the mainline branch of one branch mode: main for
// main-only, develop otherwise. A branch snapshot of a card or task group
// names its mode; the configuration names the mode of a card without one.
func MainlineBranchFor(mode string) string {
	if mode == GitBranchModeMainOnly {
		return "main"
	}
	return "develop"
}

// GitBranchModeLabel is the localized name of one branch_mode value.
func GitBranchModeLabel(mode string) string {
	switch mode {
	case GitBranchModeMainDevelop:
		return Text("config.git_branch_mode_main_develop")
	case GitBranchModeMainOnly:
		return Text("config.git_branch_mode_main_only")
	}
	return mode
}

// Issue holds the GitHub issue workflow preferences.
type Issue struct {
	// ResultOnDone selects the completion handoff once every card of an issue's
	// work set is complete: publish the result comment without asking (auto),
	// show the draft and wait for consent (ask), or only report readiness (off).
	// Closing the issue always needs separate explicit consent.
	ResultOnDone string `json:"result_on_done"`
}

const (
	IssueResultAuto = "auto"
	IssueResultAsk  = "ask"
	IssueResultOff  = "off"
)

// IssueResultModes lists the accepted values of issue.result_on_done.
var IssueResultModes = []string{IssueResultAuto, IssueResultAsk, IssueResultOff}

func DefaultIssue() Issue {
	return Issue{ResultOnDone: IssueResultAuto}
}

// validateIssue accepts a missing key as the default; a config written before
// the section existed therefore keeps the default handoff.
func validateIssue(raw any) (Issue, error) {
	return validateSingleFieldObject(raw, "config.issue_must_be_a_json_object", "result_on_done", DefaultIssue(), func(val any, dst *Issue) error {
		mode, err := validateChoice(val, IssueResultModes, "issue.result_on_done")
		if err != nil {
			return err
		}
		dst.ResultOnDone = mode
		return nil
	})
}

// IssueResultLabel is the localized name of one result_on_done value.
func IssueResultLabel(mode string) string {
	switch mode {
	case IssueResultAuto, IssueResultAsk, IssueResultOff:
		return Text("config.issue_result_" + mode)
	}
	return mode
}

// DefaultServerURL is used by mandatory service entrances. Tests may replace
// it with an isolated HTTP server; Enabled still checks explicit configuration.
var DefaultServerURL = "http://127.0.0.1:7878"

func ServerURL(cfg *Config) string {
	if cfg != nil && cfg.Server.URL != "" {
		return cfg.Server.URL
	}
	return DefaultServerURL
}

// Server selects the board service a v2 client talks to.
type Server struct {
	URL string `json:"url,omitempty"`
}

// Project names the server project a repository binds to. Hosts with the same
// name on one server share one board.
type Project struct {
	Name string `json:"name,omitempty"`
}

// projectNamePattern copies api.ProjectNamePattern; this package cannot import
// the api package, so an api test pins the two together.
const projectNamePattern = `^[A-Za-z][A-Za-z0-9_-]{0,127}$`

var projectNameRe = regexp.MustCompile(projectNamePattern)

// ValidProjectName reports whether name satisfies the project name rule.
func ValidProjectName(name string) bool { return projectNameRe.MatchString(name) }

// validateServer permits an omitted URL; runtime service entrances resolve
// the effective default through ServerURL.
func validateServer(raw any) (Server, error) {
	return validateSingleFieldObject(raw, "config.server_must_be_a_json_object", "url", Server{}, func(val any, dst *Server) error {
		text, ok := val.(string)
		u, err := url.Parse(text)
		if !ok || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			return configErrorf("config.server_url_invalid")
		}
		dst.URL = strings.TrimRight(text, "/")
		return nil
	})
}

func validateProject(raw any) (Project, error) {
	return validateSingleFieldObject(raw, "config.project_must_be_a_json_object", "name", Project{}, func(val any, dst *Project) error {
		text, ok := val.(string)
		if !ok || !ValidProjectName(text) {
			return configErrorf("config.project_name_invalid")
		}
		dst.Name = text
		return nil
	})
}

// Host names this host to the servers it talks to. Only the scope
// configuration sets it; see ScopeHostName.
type Host struct {
	Name string `json:"name,omitempty"`
}

// hostNamePattern copies api.HostNamePattern; an api test pins the two together.
const hostNamePattern = `^[A-Za-z0-9][A-Za-z0-9-]{0,62}$`

var hostNameRe = regexp.MustCompile(hostNamePattern)

// ValidHostName reports whether name satisfies the host name rule.
func ValidHostName(name string) bool { return hostNameRe.MatchString(name) }

func validateHost(raw any) (Host, error) {
	return validateSingleFieldObject(raw, "config.host_must_be_a_json_object", "name", Host{}, func(val any, dst *Host) error {
		text, ok := val.(string)
		if !ok || !ValidHostName(text) {
			return configErrorf("config.host_name_invalid")
		}
		dst.Name = text
		return nil
	})
}

// Seams of ServerOnThisHost: tests decide the host name and the interface addresses.
var (
	localHostname  = os.Hostname
	interfaceAddrs = net.InterfaceAddrs
	lookupHost     = net.LookupHost
)

// ServerOnThisHost reports whether rawURL names a server on this host: its host is a loopback
// address, localhost, the name of this host, or a name or address that resolves to an address of
// one of this host's interfaces. It only chooses the server mode of the install steps and the
// default of the install wizard; the server self-start keeps accepting loopback addresses only
// (servicectl.Local).
func ServerOnThisHost(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsUnspecified() || localAddress(ip)
	}
	if name, err := localHostname(); err == nil {
		name = strings.ToLower(name)
		if host == name || strings.HasPrefix(name, host+".") || strings.HasPrefix(host, name+".") {
			return true
		}
	}
	addrs, err := lookupHost(host)
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		if ip := net.ParseIP(addr); ip != nil && (ip.IsLoopback() || localAddress(ip)) {
			return true
		}
	}
	return false
}

// localAddress reports whether ip is assigned to an interface of this host.
func localAddress(ip net.IP) bool {
	addrs, err := interfaceAddrs()
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		if network, ok := addr.(*net.IPNet); ok && network.IP.Equal(ip) {
			return true
		}
	}
	return false
}

// ServerURLSources holds the server.url of each configuration layer as written
// in its file, without merging: the scope file (config.json, or the file
// KANDER_CONFIG names) and the project overlay. A failed connection names both,
// so a user who changed one layer can see that the other one is in force.
type ServerURLSources struct {
	// ScopePath is the scope configuration file in force.
	ScopePath string
	// ScopeURL is its server.url; empty when the file or the key is missing.
	ScopeURL string
	// OverlayPath is the project overlay of the directory; empty when there is none.
	OverlayPath string
	// OverlayURL is the overlay's server.url; empty when the key is missing.
	OverlayURL string
}

// ReadServerURLSources reads the server.url of the scope file and of the
// project overlay that dir resolves to (the process working directory when
// empty).
func ReadServerURLSources(dir string) (ServerURLSources, error) {
	var s ServerURLSources
	path, err := ConfigPath()
	if err != nil {
		return s, err
	}
	s.ScopePath = path
	data, err := readConfigBytesWrapped(path)
	if err != nil {
		return s, err
	}
	if data != nil {
		raw, err := decodeJSON(data)
		if err != nil {
			return s, configErrorfWrap(err, "config.failed_to_read_config", path, err.Error())
		}
		if obj, ok := asObject(raw); ok {
			s.ScopeURL = rawServerURL(obj)
		}
	}
	overlayPath, overlay, err := readOverlay(dir)
	if err != nil {
		return s, err
	}
	if overlay != nil {
		s.OverlayPath = overlayPath
		s.OverlayURL = rawServerURL(overlay)
	}
	return s, nil
}

// rawServerURL is the server.url string of a raw configuration document, empty
// when the key is missing or not a string.
func rawServerURL(doc map[string]any) string {
	val, _ := OverlayGet(doc, "server", "url")
	u, _ := val.(string)
	return u
}

// WithServerURLSources returns message followed by the server.url in force,
// where it comes from, and the server.url the project overlay and the scope
// file that dir resolves to (the process working directory when empty) each
// set. Every entry that cannot reach the server reports through it, so the
// text is the same whichever command failed. When the layers cannot be read,
// only the address in force follows: the connection failure stays the error.
func WithServerURLSources(message, effective, dir string) string {
	s, err := ReadServerURLSources(dir)
	if err != nil {
		return message + "\n" + Text("remote.server_url_effective", effective, Text("remote.server_url_sources_unreadable", err.Error()))
	}
	origin := Text("remote.server_url_from_default")
	switch {
	case s.OverlayURL != "":
		origin = Text("remote.server_url_from_project")
	case s.ScopeURL != "":
		origin = Text("remote.server_url_from_global")
	}
	lines := []string{message, Text("remote.server_url_effective", effective, origin)}
	if s.OverlayPath == "" {
		lines = append(lines, Text("remote.server_url_project_none"))
	} else {
		lines = append(lines, Text("remote.server_url_project_line", s.OverlayPath, orUnset(s.OverlayURL)))
	}
	lines = append(lines, Text("remote.server_url_global_line", s.ScopePath, orUnset(s.ScopeURL)))
	return strings.Join(lines, "\n")
}

func orUnset(rawURL string) string {
	if rawURL == "" {
		return Text("remote.server_url_unset")
	}
	return rawURL
}
