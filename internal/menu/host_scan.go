package menu

import (
	"context"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
)

type projectScanProblem struct {
	Project, Root, Error string
}

type scanEnvironment struct {
	path        string
	resolve     func(def config.AgentDefinition) (*process.AgentProgram, error)
	lookPath    func(name string) (string, error)
	agentEnv    func(name string) string
	launcherEnv func(name string) string
	recordedEnv map[string]string
}

func processScanEnvironment() scanEnvironment {
	return scanEnvironment{
		path:        os.Getenv("PATH"),
		resolve:     config.ResolveAgentProgram,
		lookPath:    exec.LookPath,
		agentEnv:    os.Getenv,
		launcherEnv: os.Getenv,
	}
}

func recordedScanEnvironment(record remote.HostRecord) (scanEnvironment, bool) {
	if record.Scan == nil || record.Scan.Path == "" {
		return scanEnvironment{}, false
	}
	path := record.Scan.Path
	values := map[string]string{}
	for _, project := range record.Scan.Projects {
		for _, agent := range project.Agents {
			maps.Copy(values, agent.Env)
		}
	}
	maps.Copy(values, record.Scan.Env)
	return scanEnvironment{
		path: path,
		resolve: func(def config.AgentDefinition) (*process.AgentProgram, error) {
			return config.ResolveAgentProgramIn(def, path)
		},
		lookPath:    func(name string) (string, error) { return process.LookPathIn(path, name) },
		agentEnv:    func(name string) string { return values[name] },
		launcherEnv: os.Getenv,
		recordedEnv: values,
	}, true
}

func scanHost(home string, now time.Time, env scanEnvironment) (remote.HostScan, []projectScanProblem, error) {
	record, err := remote.ReadHostRecord(home)
	if err != nil {
		return remote.HostScan{}, nil, err
	}
	scan := remote.HostScan{ScannedAt: now.UTC(), Projects: []remote.ProjectScan{}}
	if len(record.Projects) == 0 {
		return scan, nil, nil
	}
	scan = remote.HostScan{ScannedAt: now.UTC(), Path: env.path, Env: maps.Clone(env.recordedEnv), Projects: []remote.ProjectScan{}}
	if env.recordedEnv == nil {
		scan.Env = map[string]string{}
	}
	launchers := terminal.BackgroundLaunchers(runtime.GOOS == "windows", env.launcherEnv, env.lookPath)
	if launchers == nil {
		launchers = []string{}
	}
	var problems []projectScanProblem
	for _, reg := range record.Projects {
		entry := remote.ProjectScan{ServerURL: reg.ServerURL, ProjectID: reg.EffectiveProjectID(), Project: reg.Project, Agents: []remote.AgentScan{}, Launchers: launchers}
		cfg, err := config.LoadFor(reg.Root)
		if err != nil {
			problems = append(problems, projectScanProblem{Project: reg.Project, Root: reg.Root, Error: err.Error()})
			entry.Launchers = []string{}
			scan.Projects = append(scan.Projects, entry)
			continue
		}
		entry.Agents = scanAgents(cfg, env)
		scan.Projects = append(scan.Projects, entry)
		if env.recordedEnv == nil {
			recordConfigEnv(cfg, env.agentEnv, scan.Env)
		}
	}
	if err := remote.StoreHostScan(home, scan); err != nil {
		return remote.HostScan{}, nil, err
	}
	return scan, problems, nil
}

func recordConfigEnv(cfg *config.Config, getenv func(string) string, into map[string]string) {
	for _, name := range config.AgentNames() {
		spec, ok := config.RulesSpec(name)
		if !ok {
			continue
		}
		for _, variable := range spec.ConfigEnv {
			if value := getenv(variable.Name); value != "" {
				into[variable.Name] = value
			}
		}
	}
}

func scanAgents(cfg *config.Config, env scanEnvironment) []remote.AgentScan {
	agents := []remote.AgentScan{}
	for _, name := range config.AgentNames() {
		program, err := env.resolve(config.AgentFor(name))
		if err != nil || program == nil {
			continue
		}
		path, err := filepath.Abs(program.Path)
		if err != nil {
			continue
		}
		agent := remote.AgentScan{Name: name, Path: path}
		if spec, ok := config.RulesSpec(name); ok {
			for _, variable := range spec.ConfigEnv {
				if value := env.agentEnv(variable.Name); value != "" {
					if agent.Env == nil {
						agent.Env = map[string]string{}
					}
					agent.Env[variable.Name] = value
				}
			}
		}
		agents = append(agents, agent)
	}
	return agents
}

func refreshHostScan() {
	home, err := remote.Home()
	if err != nil {
		return
	}
	record, err := remote.ReadHostRecord(home)
	if err != nil || len(record.Projects) == 0 {
		return
	}
	_, _, _ = scanHost(home, time.Now(), processScanEnvironment())
}

type hostReportResult struct {
	healthy bool
	fatal   bool
}

func reportHost() bool {
	return runHostReport().healthy
}

func runHostReport() hostReportResult {
	home, err := remote.Home()
	if err != nil {
		warning(err.Error())
		return hostReportResult{healthy: false, fatal: true}
	}
	res := hostReportResult{healthy: true}
	if cfg, err := config.Load(false); err == nil && cfg.Project.Name != "" {
		if !registerBoundCheckout(home, cfg) {
			res.healthy = false
			res.fatal = true
		}
	}
	scan, problems, err := scanHost(home, time.Now(), processScanEnvironment())
	if err != nil {
		warning(config.Text("host.scan_failed", err.Error()))
		return hostReportResult{healthy: false, fatal: true}
	}
	if len(scan.Projects) == 0 {
		hint(config.Text("host.scan_no_projects"))
		return res
	}
	for _, problem := range problems {
		res.healthy = false
		warning(config.Text("host.scan_project_failed", problem.Project, problem.Root, problem.Error))
	}
	for _, p := range scan.Projects {
		names := make([]string, 0, len(p.Agents))
		for _, agent := range p.Agents {
			names = append(names, agent.Name)
		}
		success(config.Text("host.scan_project", p.Project, p.ServerURL, listText(names), listText(p.Launchers)))
	}
	record, err := remote.ReadHostRecord(home)
	if err != nil {
		warning(err.Error())
		return hostReportResult{healthy: false, fatal: true}
	}
	conflicts := reportHostConflicts(home, record)
	res.healthy = conflicts.healthy && res.healthy
	res.fatal = conflicts.fatal || res.fatal
	return res
}

func listText(names []string) string {
	if len(names) == 0 {
		return config.Text("host.none")
	}
	return strings.Join(names, ", ")
}

func registerBoundCheckout(home string, cfg *config.Config) bool {
	cwd, err := os.Getwd()
	if err != nil {
		warning(err.Error())
		return false
	}
	root, ok := remote.RegistrationRoot(cwd)
	if !ok {
		return true
	}
	registered, added, err := remote.RegisterProjectIfMissing(home, config.ServerURL(cfg), boundProjectID(home, root, cfg), cfg.Project.Name, root, time.Now())
	switch {
	case err != nil:
		warning(config.Text("host.registration_failed", err.Error()))
		return false
	case added:
		success(config.Text("host.registration_added", cfg.Project.Name, root))
	case registered != root:
		warning(config.Text("host.registration_elsewhere", cfg.Project.Name, registered, root))
	default:
		success(config.Text("host.registration_present", cfg.Project.Name, root))
	}
	return true
}

func boundProjectID(home, root string, cfg *config.Config) string {
	if cfg.Project.ID != "" {
		return cfg.Project.ID
	}
	url := config.ServerURL(cfg)
	if info, err := lookupProject(url, "", cfg.Project.Name); err == nil {
		return info.ID
	}
	if record, err := remote.ReadHostRecord(home); err == nil {
		named := slices.DeleteFunc(record.Projects, func(reg remote.ProjectRegistration) bool {
			return reg.ServerURL != url || reg.Project != cfg.Project.Name
		})
		if i := slices.IndexFunc(named, func(reg remote.ProjectRegistration) bool { return reg.Root == root }); i >= 0 {
			return named[i].EffectiveProjectID()
		}
		if len(named) == 1 {
			return named[0].EffectiveProjectID()
		}
	}
	return config.EffectiveProjectID(cfg)
}

func reportRegistrations(c *client.Client, home string, record remote.HostRecord) bool {
	healthy := true
	for _, reg := range record.Projects {
		if reg.ServerURL != c.ServerURL() {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := remote.CheckRegistration(ctx, c, reg, home)
		undecided := remote.RegistrationUndecided(ctx, err)
		cancel()
		switch {
		case undecided:
			hint(config.Text("host.registration_unchecked", reg.Project, reg.ServerURL, err.Error()))
		case err != nil:
			healthy = false
			var mismatch remote.RegistrationError
			renamed := errors.As(err, &mismatch) && mismatch.Renamed
			warning(config.Text("host.registration_mismatch", reg.Project, reg.EffectiveProjectID(), reg.ServerURL, err.Error(), reg.Root, renamed))
		}
	}
	return healthy
}

func reportHostConflicts(home string, record remote.HostRecord) hostReportResult {
	id, err := remote.ClientID(home)
	if err != nil {
		warning(err.Error())
		return hostReportResult{healthy: false, fatal: true}
	}
	name, err := remote.HostName(home)
	if err != nil {
		warning(err.Error())
		return hostReportResult{healthy: false, fatal: true}
	}
	res := hostReportResult{healthy: true}
	for _, url := range record.ServerURLs() {
		c, err := client.New(url, id)
		if err != nil {
			warning(err.Error())
			res.healthy = false
			res.fatal = true
			continue
		}
		c.Retries = 0
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		list, err := c.Hosts(ctx)
		cancel()
		if err != nil {
			hint(config.Text("host.hosts_unavailable", url, err.Error()))
			var refused *api.Error
			if client.IsKanderAPIError(err) && errors.As(err, &refused) && refused.Code != api.CodeProtocolIncompatible {
				res.healthy = reportRegistrations(c, home, record) && res.healthy
			} else {
				hint(config.Text("host.registrations_skipped", url))
			}
			continue
		}
		res.healthy = reportRegistrations(c, home, record) && res.healthy
		self := slices.IndexFunc(list.Hosts, func(h api.Host) bool { return h.ClientID == id })
		for _, h := range list.Hosts {
			if h.Name == name && h.ClientID != id {
				res.healthy = false
				warning(config.Text("host.name_conflict", url, name, h.ClientID))
			}
		}
		switch {
		case self < 0:
			hint(config.Text("host.not_reported", url, name))
		case list.Hosts[self].Conflict == api.ConflictClientID:
			res.healthy = false
			warning(config.Text("host.client_id_conflict", url, id))
		default:
			success(config.Text("host.reported", url, name))
		}
	}
	return res
}
