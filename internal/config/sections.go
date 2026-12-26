package config

import (
	"net"
	"net/url"
	"os"
	"regexp"
	"strings"
)

type Git struct {
	BranchMode string `json:"branch_mode"`
}

const (
	GitBranchModeMainDevelop = "main-develop"
	GitBranchModeMainOnly    = "main-only"
)

var GitBranchModes = []string{GitBranchModeMainDevelop, GitBranchModeMainOnly}

func DefaultGit() Git {
	return Git{BranchMode: GitBranchModeMainDevelop}
}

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

func MainlineBranch(cfg *Config) string {
	if cfg == nil {
		return MainlineBranchFor("")
	}
	return MainlineBranchFor(cfg.Git.BranchMode)
}

func MainlineBranchFor(mode string) string {
	if mode == GitBranchModeMainOnly {
		return "main"
	}
	return "develop"
}

func GitBranchModeLabel(mode string) string {
	switch mode {
	case GitBranchModeMainDevelop:
		return Text("config.git_branch_mode_main_develop")
	case GitBranchModeMainOnly:
		return Text("config.git_branch_mode_main_only")
	}
	return mode
}

type Issue struct {
	ResultOnDone string `json:"result_on_done"`
}

const (
	IssueResultAuto = "auto"
	IssueResultAsk  = "ask"
	IssueResultOff  = "off"
)

var IssueResultModes = []string{IssueResultAuto, IssueResultAsk, IssueResultOff}

func DefaultIssue() Issue {
	return Issue{ResultOnDone: IssueResultAuto}
}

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

func IssueResultLabel(mode string) string {
	switch mode {
	case IssueResultAuto, IssueResultAsk, IssueResultOff:
		return Text("config.issue_result_" + mode)
	}
	return mode
}

var DefaultServerURL = "http://127.0.0.1:7878"

func ServerURL(cfg *Config) string {
	if cfg != nil && cfg.Server.URL != "" {
		return cfg.Server.URL
	}
	return DefaultServerURL
}

type Server struct {
	URL string `json:"url,omitempty"`
}

type Project struct {
	Name string `json:"name,omitempty"`
	ID   string `json:"id,omitempty"`
}

const projectNamePattern = `^[A-Za-z][A-Za-z0-9_-]{0,127}$`

var projectNameRe = regexp.MustCompile(projectNamePattern)

func ValidProjectName(name string) bool { return projectNameRe.MatchString(name) }

const projectIDPattern = `^p-[0-9a-f]{16}$`

var projectIDRe = regexp.MustCompile(projectIDPattern)

func ValidProjectID(id string) bool { return projectIDRe.MatchString(id) }

func EffectiveProjectID(cfg *Config) string {
	switch {
	case cfg == nil:
		return ""
	case cfg.Project.ID != "":
		return cfg.Project.ID
	case cfg.Project.Name != "":
		return ProjectIDForName(cfg.Project.Name)
	}
	return ""
}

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
	project, err := validateSingleFieldObject(raw, "config.project_must_be_a_json_object", "name", Project{}, func(val any, dst *Project) error {
		text, ok := val.(string)
		if !ok || !ValidProjectName(text) {
			return configErrorf("config.project_name_invalid")
		}
		dst.Name = text
		return nil
	})
	if err != nil {
		return Project{}, err
	}
	return validateSingleFieldObject(raw, "config.project_must_be_a_json_object", "id", project, func(val any, dst *Project) error {
		text, ok := val.(string)
		if !ok || text != "" && !ValidProjectID(text) {
			return configErrorf("config.project_id_invalid")
		}
		dst.ID = text
		return nil
	})
}

type Host struct {
	Name string `json:"name,omitempty"`
}

const hostNamePattern = `^[A-Za-z0-9][A-Za-z0-9-]{0,62}$`

var hostNameRe = regexp.MustCompile(hostNamePattern)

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

var (
	localHostname  = os.Hostname
	interfaceAddrs = net.InterfaceAddrs
	lookupHost     = net.LookupHost
)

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

type ServerURLSources struct {
	ScopePath string

	ScopeURL string

	OverlayPath string

	OverlayURL string
}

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
		tree, err := parseJSONTree(data)
		if err != nil {
			return s, configErrorfWrap(err, "config.failed_to_read_config", path, err.Error())
		}
		if tree.kind == '{' {
			s.ScopeURL, _ = tree.stringAt("server", "url")
		}
	}
	overlayPath, overlay, err := readOverlayTree(dir)
	if err != nil {
		return s, err
	}
	if overlay != nil {
		s.OverlayPath = overlayPath
		s.OverlayURL, _ = overlay.stringAt("server", "url")
	}
	return s, nil
}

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
