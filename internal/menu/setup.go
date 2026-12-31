package menu

import (
	"context"
	"errors"
	"maps"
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

type SetupSource string

const (
	SetupInstall SetupSource = "install"
	SetupDoctor  SetupSource = "doctor"
	SetupRefresh SetupSource = "refresh"
)

type ServerMode int

const (
	ServerModeLocal ServerMode = iota + 1
	ServerModeRemote
	ServerModeNone
)

type ServerChoice struct {
	Mode   ServerMode
	Listen string
	URL    string
}

type SetupOptions struct {
	Language       string
	Server         ServerChoice
	Source         SetupSource
	Interactive    bool
	AdjustConfig   func(*config.Config)
	OnConfigBackup func(backupPath string)
	ReportServices func([]ServiceOutcome)
	QuietProgress  bool
}

type FileOp string

const (
	FileCreate FileOp = "create"
	FileDelete FileOp = "delete"
	FileUpdate FileOp = "update"
	FileKeep   FileOp = "keep"
)

const (
	fileGroupRules    = "rules"
	fileGroupLegacy   = "legacy"
	fileGroupConfig   = "config"
	fileGroupServices = "services"
	fileGroupState    = "state"
)

type FileRecord struct {
	Op    FileOp `json:"op"`
	Path  string `json:"path"`
	Note  string `json:"note"`
	group string
}

type SetupResult struct {
	Files              []FileRecord
	Services           []ServiceOutcome
	Failures           []string
	reportedFailures   []int
	Pending            []string
	Cleanup            install.LegacyCleanup
	ConfigChanges      []string
	ConfigRepaired     bool
	ConfigBackupPath   string
	HostUnhealthy      bool
	Completed          bool
	RulesVersion       string
	PackageRulesReport install.RulesReport
}

func (r *SetupResult) add(group string, op FileOp, path, note string) {
	r.Files = append(r.Files, FileRecord{Op: op, Path: path, Note: note, group: group})
}

func (r *SetupResult) fail(err error) {
	r.Failures = append(r.Failures, err.Error())
}

var (
	globalInstallPaths  = config.GlobalInstallPaths
	cleanLegacy         = install.CleanLegacy
	setupHost           = runHostStep
	repairEmbeddedRules = install.RepairEmbeddedRulesFromVersion
)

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
		result.cleanLegacy(paths)
	}
	for _, path := range install.CleanupStaleBinary(paths) {
		result.add(fileGroupState, FileDelete, path, config.Text("setup.note_stale_binary"))
	}
	if opts.Source != SetupRefresh {
		setSection(sectionServices)
		result.Services = setupServicesWith(opts.Server, opts.QuietProgress, &result)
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
		result.recordInteractiveEnv(home, opts.Source)
	}
	return result
}

func (r *SetupResult) syncRules(paths config.InstallPaths) {
	unlock, err := install.LockRulesDir(context.Background(), paths)
	if err != nil {
		r.fail(err)
		return
	}
	defer unlock()

	source, err := install.ActiveRulesSource(paths)
	if err != nil {
		r.fail(err)
		return
	}
	if source.Kind == install.RulesSourcePackage && source.Version != nil {
		r.RulesVersion = source.Version.DisplayVersion()
		stateChanged, err := install.RecordRulesKanderVersion(paths)
		if err != nil {
			r.fail(err)
			return
		}
		report, err := install.InspectPackageRules(paths, *source.Version)
		if err != nil {
			r.fail(err)
			return
		}
		r.PackageRulesReport = report
		if len(report.Missing) > 0 {
			r.Pending = append(r.Pending, config.Text("doctor.rules_package_missing", r.RulesVersion, strings.Join(report.Missing, ", ")))
		}
		if len(report.Modified) > 0 {
			r.Pending = append(r.Pending, config.Text("doctor.rules_package_modified", r.RulesVersion, strings.Join(report.Modified, ", ")))
		}
		for _, name := range slices.Sorted(maps.Keys(source.Version.Files)) {
			r.add(fileGroupRules, FileKeep, rulePath(paths, name), "")
		}
		if stateChanged {
			r.add(fileGroupState, FileUpdate, install.RulesStatePath(paths), "")
		}
		return
	}

	extraVersionFiles := install.ReadVersionFileHashes(paths)
	removedVersion, err := install.RemoveRulesVersion(paths)
	if err != nil {
		r.fail(err)
		return
	}
	if removedVersion {
		r.add(fileGroupState, FileDelete, install.RulesVersionPath(paths), "")
	}

	before, err := install.InspectRules(paths)
	if err != nil {
		r.fail(err)
		return
	}
	stateOp := FileUpdate
	if _, err := os.Lstat(install.RulesStatePath(paths)); os.IsNotExist(err) {
		stateOp = FileCreate
	}
	repair, err := repairEmbeddedRules(paths, extraVersionFiles)
	if err != nil {
		r.fail(errors.New(config.Text("install.failed_to_extract_rules", err.Error())))
	}
	touched := map[string]bool{}
	for _, name := range repair.Removed {
		r.add(fileGroupRules, FileDelete, rulePath(paths, name), "")
	}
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
	_, result, err := config.RepairWithBackupHook(func(cfg *config.Config) {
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
	}, opts.OnConfigBackup)
	if err != nil {
		r.fail(errors.New(config.Text("menu.config_repair_failed") + err.Error()))
		return
	}
	r.ConfigChanges = changes
	r.ConfigRepaired = true
	r.ConfigBackupPath = result.BackupPath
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

func runHostStep(home string, source SetupSource, r *SetupResult) {
	if source != SetupRefresh {
		res := runHostReport()
		if !res.healthy {
			r.HostUnhealthy = true
		}
		if res.fatal {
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
		record.SetVersion(running)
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

func setupStepsNeeded(home string) (bool, error) {
	record, err := remote.ReadHostRecord(home)
	if err != nil {
		return false, err
	}
	return record.InstalledVersion != version.String(), nil
}
