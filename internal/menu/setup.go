package menu

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/version"
	"github.com/dualface/kander/v2/rules"
)

// The install steps are the one sequence kander install, kander doctor, and the version refresh
// of the subcommands run to bring this host to the running version: the rules, the configuration,
// the legacy cleanup, the stale binary copies, the services, the host record, and the version
// records. No other function runs these steps in order. Install and doctor then record the
// interactive snapshot of the terminal they run in.

// SetupSource names the caller of the install steps.
type SetupSource string

const (
	// SetupInstall is kander install after the confirmation page.
	SetupInstall SetupSource = "install"
	// SetupDoctor is kander doctor, with or without --json, and the doctor of the TUI options.
	SetupDoctor SetupSource = "doctor"
	// SetupRefresh is the version refresh of the subcommands: no services, no questions.
	SetupRefresh SetupSource = "refresh"
)

// ServerMode is where the server of this host's configuration runs.
type ServerMode int

const (
	// ServerModeLocal is a server on this host, installed as a service.
	ServerModeLocal ServerMode = iota + 1
	// ServerModeRemote is a server on another host, which the steps never change.
	ServerModeRemote
	// ServerModeNone leaves the server to the embedding host.
	ServerModeNone
)

// ServerChoice is the server the steps set up: a local server listening at Listen, or the server
// at URL. URL is the server.url the configuration names.
type ServerChoice struct {
	Mode   ServerMode
	Listen string
	URL    string
}

// SetupOptions select what the install steps do.
type SetupOptions struct {
	// Language is the interface language install writes; doctor passes the configured one.
	Language string
	// Server is the server the steps set up; ConfiguredServer derives it from config.json.
	Server ServerChoice
	Source SetupSource
	// Interactive allows the questions doctor keeps (agent and launcher replacement, the
	// session file stores, herdr, PATH cleanup); the steps themselves never ask.
	Interactive bool
	// AdjustConfig is doctor's environment-dependent repair of config.json, run inside the
	// configuration step; nil leaves it out.
	AdjustConfig func(*config.Config)
	// ReportServices, when set, reports the service outcomes as soon as the service step
	// finished, before the host step reports this host; doctor shows them in that order.
	ReportServices func([]ServiceOutcome)
}

// FileOp is what a step did to one file.
type FileOp string

const (
	FileCreate FileOp = "create"
	FileDelete FileOp = "delete"
	FileUpdate FileOp = "update"
	FileKeep   FileOp = "keep"
)

// File groups of the report, in report order.
const (
	fileGroupRules    = "rules"
	fileGroupLegacy   = "legacy"
	fileGroupConfig   = "config"
	fileGroupServices = "services"
	fileGroupState    = "state"
)

// FileRecord is one file a step wrote or checked.
type FileRecord struct {
	Op    FileOp `json:"op"`
	Path  string `json:"path"`
	Note  string `json:"note"`
	group string
}

// SetupResult is what the install steps did.
type SetupResult struct {
	Files    []FileRecord
	Services []ServiceOutcome
	// Failures lists the failed steps; the version records are written only without one.
	Failures []string
	// Pending lists what the version refresh leaves to an interactive doctor.
	Pending []string
	// Cleanup is the outcome of the legacy cleanup.
	Cleanup install.LegacyCleanup
	// ConfigChanges lists the changes the configuration step made.
	ConfigChanges []string
	// Completed reports that every step succeeded and the versions were recorded.
	Completed bool
}

func (r *SetupResult) add(group string, op FileOp, path, note string) {
	r.Files = append(r.Files, FileRecord{Op: op, Path: path, Note: note, group: group})
}

func (r *SetupResult) fail(err error) {
	r.Failures = append(r.Failures, err.Error())
}

// Seams of the steps a test drives without the real host.
var (
	globalInstallPaths = config.GlobalInstallPaths
	cleanLegacy        = install.CleanLegacy
	setupHost          = runHostStep
)

// RunInstallSteps runs the install steps in order. A failed step does not stop the later ones;
// only a run without failures records the version in host.json, and only install and doctor
// record the install completion that bare kander checks.
func RunInstallSteps(opts SetupOptions) SetupResult {
	if install.CurrentHostInstallPolicy().NoServer {
		opts.Server = ServerChoice{Mode: ServerModeNone}
	}
	var result SetupResult
	setSection(sectionFiles)
	paths, err := globalInstallPaths()
	if err != nil {
		result.fail(err)
		return result
	}
	result.syncRules(paths)
	result.repairConfig(opts)
	if opts.Source != SetupRefresh {
		// Only install and doctor clean up what earlier releases left, and report it.
		result.cleanLegacy(paths)
	}
	for _, path := range install.CleanupStaleBinary(paths) {
		result.add(fileGroupState, FileDelete, path, config.Text("setup.note_stale_binary"))
	}
	if opts.Source != SetupRefresh {
		setSection(sectionServices)
		result.Services = setupServices(opts.Server, &result)
		if opts.ReportServices != nil {
			opts.ReportServices(result.Services)
		}
	}
	enterSection(sectionHost)
	home, err := remote.Home()
	if err != nil {
		result.fail(err)
		return result
	}
	setupHost(home, opts.Source, &result)
	setSection(sectionFiles)
	result.recordVersions(paths, home, opts.Source)
	if opts.Source == SetupDoctor || opts.Source == SetupInstall {
		// After every step, so the snapshot is the environment of a run that completed.
		result.recordInteractiveEnv(home, opts.Source)
	}
	return result
}

// syncRules writes the missing and outdated rule files and replaces the locally modified ones
// after a backup of each, then lists the rule files it left unchanged.
func (r *SetupResult) syncRules(paths config.InstallPaths) {
	before, err := install.InspectRules(paths)
	if err != nil {
		r.fail(err)
		return
	}
	stateOp := FileUpdate
	if _, err := os.Lstat(install.RulesStatePath(paths)); os.IsNotExist(err) {
		stateOp = FileCreate
	}
	repair, err := install.RepairRules(paths)
	if err != nil {
		r.fail(errors.New(config.Text("install.failed_to_extract_rules", err.Error())))
	}
	touched := map[string]bool{}
	for _, name := range repair.Created {
		touched[name] = true
		r.add(fileGroupRules, FileCreate, rulePath(paths, name), "")
	}
	for _, name := range repair.Updated {
		touched[name] = true
		r.add(fileGroupRules, FileUpdate, rulePath(paths, name), "")
	}
	stateChanged := repair.StateChanged
	if len(before.Modified) > 0 {
		replaced, err := install.ReplaceModifiedRules(paths, before.Modified)
		for _, item := range replaced.Replaced {
			touched[item.Name] = true
			stateChanged = true
			r.add(fileGroupRules, FileUpdate, rulePath(paths, item.Name), config.Text("setup.note_rule_replaced"))
			r.add(fileGroupRules, FileCreate, item.Backup, config.Text("setup.note_rule_backup"))
		}
		for _, item := range replaced.Failed {
			touched[item.Name] = true
			r.fail(errors.New(config.Text("install.rule_replace_failed", item.Name, item.Err.Error())))
		}
		if err != nil {
			r.fail(err)
		}
	}
	for _, name := range rules.Names() {
		if !touched[name] {
			r.add(fileGroupRules, FileKeep, rulePath(paths, name), "")
		}
	}
	if stateChanged {
		r.add(fileGroupState, stateOp, install.RulesStatePath(paths), "")
	}
}

func rulePath(paths config.InstallPaths, name string) string {
	return filepath.Join(paths.RulesDir, filepath.FromSlash(name))
}

// repairConfig repairs config.json: install and doctor create it when it is missing, the version
// refresh only repairs an existing one. Install writes the language and the server it chose.
func (r *SetupResult) repairConfig(opts SetupOptions) {
	if opts.Source == SetupRefresh {
		exists, err := config.Exists()
		if err != nil {
			r.fail(err)
			return
		}
		if !exists {
			return
		}
	}
	var changes []string
	_, result, err := config.Repair(func(cfg *config.Config) {
		if opts.Source == SetupInstall {
			if opts.Language != "" && cfg.Language != opts.Language {
				cfg.Language = opts.Language
				changes = append(changes, "language")
			}
			if opts.Server.URL != "" && cfg.Server.URL != opts.Server.URL {
				cfg.Server.URL = opts.Server.URL
				changes = append(changes, "server.url")
			}
		}
		if opts.AdjustConfig != nil {
			opts.AdjustConfig(cfg)
		}
	})
	if err != nil {
		r.fail(errors.New(config.Text("menu.config_repair_failed") + err.Error()))
		return
	}
	r.ConfigChanges = changes
	switch {
	case result.Created:
		r.add(fileGroupConfig, FileCreate, result.Path, strings.Join(changes, ", "))
	case result.Changed:
		r.add(fileGroupConfig, FileUpdate, result.Path, strings.Join(changes, ", "))
	default:
		r.add(fileGroupConfig, FileKeep, result.Path, "")
	}
	if result.BackupPath != "" {
		r.add(fileGroupConfig, FileCreate, result.BackupPath, config.Text("setup.note_config_backup"))
	}
}

// cleanLegacy removes what earlier releases wrote into agent directories and the flat rules root.
func (r *SetupResult) cleanLegacy(paths config.InstallPaths) {
	cleanup := cleanLegacy(paths)
	r.Cleanup = cleanup
	for _, path := range cleanup.Removed {
		if slices.Contains(cleanup.Edited, path) {
			r.add(fileGroupLegacy, FileUpdate, path, config.Text("setup.note_legacy_edited"))
		} else {
			r.add(fileGroupLegacy, FileDelete, path, config.Text("setup.note_legacy_removed"))
		}
	}
	for _, path := range cleanup.LegacyRules.Removed {
		r.add(fileGroupLegacy, FileDelete, path, config.Text("setup.note_legacy_rules"))
	}
	for _, path := range cleanup.LegacyRules.Kept {
		hint(config.Text("install.legacy_rule_kept", path))
	}
	for _, item := range cleanup.Kept {
		hint(config.Text("install.global_rules_kept", item.Path, item.Reason))
	}
	if cleanup.Err != nil {
		r.fail(errors.New(config.Text("install.global_rules_cleanup_failed", cleanup.Err.Error())))
	}
}

// runHostStep registers the bound checkout and scans this host. Install and doctor scan with
// this process's PATH and report the conflicts the servers see; the version refresh scans with
// the PATH the last scan recorded and leaves a missing one to doctor.
func runHostStep(home string, source SetupSource, r *SetupResult) {
	if source != SetupRefresh {
		if !reportHost() {
			r.Failures = append(r.Failures, config.Text("setup.host_unhealthy"))
		}
		return
	}
	record, err := remote.ReadHostRecord(home)
	if err != nil {
		r.fail(err)
		return
	}
	if len(record.Projects) == 0 {
		return
	}
	env, ok := recordedScanEnvironment(record)
	if !ok {
		r.Pending = append(r.Pending, config.Text("versionrefresh.scan_needs_doctor"))
		return
	}
	_, problems, err := scanHost(home, time.Now(), env)
	if err != nil {
		r.fail(errors.New(config.Text("host.scan_failed", err.Error())))
		return
	}
	for _, problem := range problems {
		r.Pending = append(r.Pending, config.Text("host.scan_project_failed", problem.Project, problem.Root, problem.Error))
	}
}

// recordVersions finishes a run without failures: it removes the startup file earlier releases
// wrote, records the version in host.json, and for install and doctor the install completion.
func (r *SetupResult) recordVersions(paths config.InstallPaths, home string, source SetupSource) {
	if len(r.Failures) > 0 {
		return
	}
	removed, err := install.RemoveStartupState(paths)
	if err != nil {
		r.fail(err)
		return
	}
	if removed != "" {
		r.add(fileGroupState, FileDelete, removed, config.Text("setup.note_startup_state"))
	}
	running := version.String()
	hostRecord := filepath.Join(home, remote.HostRecordName)
	hostOp := FileUpdate
	if !fileExists(hostRecord) {
		hostOp = FileCreate
	}
	err = remote.UpdateHostRecord(home, func(record *remote.HostRecord) error {
		record.Version = running
		if source != SetupRefresh {
			record.InstalledVersion = running
		}
		return nil
	})
	if err != nil {
		r.fail(err)
		return
	}
	r.add(fileGroupState, hostOp, hostRecord, config.Text("setup.note_host_version", running))
	r.Completed = true
}

// ConfiguredServer is the server choice of a doctor run: server.url of config.json, a local
// server when it names this host, listening where its service definition listens.
func ConfiguredServer() ServerChoice {
	if install.CurrentHostInstallPolicy().NoServer {
		return ServerChoice{Mode: ServerModeNone}
	}
	cfg, err := config.LoadScope(true)
	url := config.ServerURL(nil)
	if err == nil {
		url = config.ServerURL(cfg)
	}
	if !config.ServerOnThisHost(url) {
		return ServerChoice{Mode: ServerModeRemote, URL: url}
	}
	return ServerChoice{Mode: ServerModeLocal, URL: url, Listen: serviceListen(url)}
}

// setupStepsNeeded reports whether the install steps of this version have not completed on
// this host: host.json records no install completion of the running version.
func setupStepsNeeded(home string) (bool, error) {
	record, err := remote.ReadHostRecord(home)
	if err != nil {
		return false, err
	}
	return record.InstalledVersion != version.String(), nil
}
