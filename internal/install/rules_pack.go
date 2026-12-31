package install

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/rulespack"
	"github.com/dualface/kander/v2/internal/version"
	"github.com/dualface/kander/v2/rules"
)

const (
	rulesLockFileName  = "kander-rules.lock"
	rulesSourcePackage = "package"
)

var (
	ErrRulesBusy                  = errors.New("rules directory is busy")
	ErrRulesPackageNotApplicable  = errors.New("rules package is not applicable to the running kander version")
	ErrRulesPackageOlder          = errors.New("rules package is older than the installed rules package")
	ErrRulesPackageAlreadyCurrent = errors.New("rules package is already installed and intact")
	ErrRulesPackageMissingFiles   = errors.New("rules package is missing required rule files")
	ErrRulesStateNewerKander      = errors.New("rules state was written by a newer kander version")
)

var (
	rulesLockTimeout           = 5 * time.Second
	rulesInstallWriteHook      func(step, path string) error
	rulesInstallAfterWriteHook func(step, path string) error
)

type RulesSourceKind string

const (
	RulesSourceEmbedded RulesSourceKind = "embedded"
	RulesSourcePackage  RulesSourceKind = "package"
)

type RulesSource struct {
	Kind    RulesSourceKind
	Version *rulespack.VersionFile
}

type RulesPackageInstallResult struct {
	Version  rulespack.VersionFile
	Added    []string
	Updated  []string
	Removed  []string
	BackedUp []RuleReplacement
}

func RulesVersionPath(paths config.InstallPaths) string {
	return filepath.Join(paths.RulesDir, rulespack.VersionFileName)
}

func RulesLockPath(paths config.InstallPaths) string {
	return filepath.Join(paths.RulesDir, rulesLockFileName)
}

func LockRulesDir(ctx context.Context, paths config.InstallPaths) (func(), error) {
	if err := fs.EnsureInheritedDirectoryPath(paths.RulesDir); err != nil {
		return nil, err
	}
	lockPath := RulesLockPath(paths)
	anchor, err := fileAnchor(lockPath)
	if err != nil {
		return nil, err
	}
	file, err := fs.OpenLockFile(anchor, lockPath)
	if err != nil {
		return nil, err
	}
	lockCtx, cancel := context.WithTimeout(ctx, rulesLockTimeout)
	defer cancel()
	lock, err := fs.LockExclusiveContext(lockCtx, file)
	if err != nil {
		_ = file.Close()
		if errors.Is(err, context.DeadlineExceeded) || (errors.Is(err, context.Canceled) && ctx.Err() == nil) {
			return nil, fmt.Errorf("%w: %s", ErrRulesBusy, config.Text("install.rules_busy"))
		}
		return nil, err
	}
	return sync.OnceFunc(func() {
		_ = lock.Unlock()
		_ = file.Close()
	}), nil
}

func ActiveRulesSource(paths config.InstallPaths) (RulesSource, error) {
	versionData, ok, err := readAnchoredIfExists(RulesVersionPath(paths))
	if err != nil {
		return RulesSource{Kind: RulesSourceEmbedded}, err
	}
	if !ok {
		return RulesSource{Kind: RulesSourceEmbedded}, nil
	}
	stateData, ok, err := readAnchoredIfExists(RulesStatePath(paths))
	if err != nil {
		return RulesSource{Kind: RulesSourceEmbedded}, err
	}
	if !ok {
		return RulesSource{Kind: RulesSourceEmbedded}, nil
	}
	vf, active := rulespack.ActiveVersionFile(version.String(), versionData, stateData)
	if !active {
		return RulesSource{Kind: RulesSourceEmbedded}, nil
	}
	return RulesSource{Kind: RulesSourcePackage, Version: &vf}, nil
}

func ReadVersionFileHashes(paths config.InstallPaths) map[string]string {
	return loadRawVersionFileNames(paths.RulesDir)
}

func loadRawVersionFileNames(dir string) map[string]string {
	data, ok, err := readAnchoredIfExists(filepath.Join(dir, rulespack.VersionFileName))
	if err != nil || !ok {
		return nil
	}
	var raw struct {
		Files map[string]string `json:"files"`
	}
	if err := json.Unmarshal(data, &raw); err != nil || len(raw.Files) == 0 {
		return nil
	}
	out := make(map[string]string, len(raw.Files))
	for name, digest := range raw.Files {
		if rulespack.ValidateRuleName(name) == nil && rulespack.IsValidSHA256(digest) {
			out[name] = digest
		}
	}
	return out
}

func saveRulesVersion(paths config.InstallPaths, vf rulespack.VersionFile) error {
	payload, err := json.MarshalIndent(vf, "", "  ")
	if err != nil {
		return err
	}
	return writeAnchored(RulesVersionPath(paths), append(payload, '\n'), true)
}

func RemoveRulesVersion(paths config.InstallPaths) (bool, error) {
	return removeAnchored(RulesVersionPath(paths))
}

func RecordRulesKanderVersion(paths config.InstallPaths) (bool, error) {
	state, err := loadRulesState(paths)
	if err != nil {
		return false, err
	}
	running := version.String()
	if state.KanderVersion == running {
		return false, nil
	}
	state.KanderVersion = running
	if err := saveRulesState(paths, state); err != nil {
		return false, err
	}
	return true, nil
}

func InspectPackageRules(paths config.InstallPaths, vf rulespack.VersionFile) (RulesReport, error) {
	var report RulesReport
	for _, name := range slices.Sorted(maps.Keys(vf.Files)) {
		want := vf.Files[name]
		data, ok, err := readInstalledRule(paths, name)
		if err != nil {
			return report, err
		}
		if !ok {
			report.Missing = append(report.Missing, name)
			continue
		}
		if fileHash(data) != want {
			report.Modified = append(report.Modified, name)
		}
	}
	return report, nil
}

func SupportsOnlineRulesUpdate() (bool, string) {
	if upgradePolicyDisabled() {
		return false, config.Text("install.rules_update_unsupported_embedded")
	}
	if rulespack.IsDevVersion(version.String()) {
		return false, config.Text("install.rules_update_unsupported_dev", version.String())
	}
	method, _ := upgradeDetectMethod()
	if method == InstallMethodStore {
		return false, config.Text("install.rules_update_unsupported_store")
	}
	return true, ""
}

func validatePackageForInstall(pkg *rulespack.Package) error {
	if pkg == nil {
		return fmt.Errorf("%w: nil package", rulespack.ErrInvalidPackage)
	}
	if err := pkg.Manifest.Validate(); err != nil {
		return err
	}
	if !rulespack.IsValidSHA256(pkg.SHA256) {
		return fmt.Errorf("%w: invalid package sha256", rulespack.ErrInvalidPackage)
	}
	if len(pkg.Files) != len(pkg.Manifest.Files) {
		return fmt.Errorf("%w: package files do not match manifest", rulespack.ErrInvalidPackage)
	}
	for name, want := range pkg.Manifest.Files {
		data, ok := pkg.Files[name]
		if !ok {
			return fmt.Errorf("%w: missing file %q in package", rulespack.ErrInvalidPackage, name)
		}
		if rulespack.SHA256Hex(data) != want {
			return fmt.Errorf("%w: hash mismatch for %q", rulespack.ErrInvalidPackage, name)
		}
	}
	return nil
}

func isKanderOwnedHash(state rulesState, extraHashes map[string]string, name, got string) bool {
	if stamped := state.Files[name]; stamped != "" && got == stamped {
		return true
	}
	if pending := state.Pending[name]; pending != "" && got == pending {
		return true
	}
	if extra := extraHashes[name]; extra != "" && got == extra {
		return true
	}
	if state.Files[name] == "" && state.Pending[name] == "" {
		if want, err := rules.Hash(name); err == nil && got == want {
			return true
		}
		if isPreviousOfficial(name, got) {
			return true
		}
	}
	return false
}

func runInstallWriteStep(step, path string, op func() error) error {
	if rulesInstallWriteHook != nil {
		if err := rulesInstallWriteHook(step, path); err != nil {
			return err
		}
	}
	if err := op(); err != nil {
		return err
	}
	if rulesInstallAfterWriteHook != nil {
		if err := rulesInstallAfterWriteHook(step, path); err != nil {
			return err
		}
	}
	return nil
}

func InstallRulesPackage(ctx context.Context, paths config.InstallPaths, pkg *rulespack.Package) (RulesPackageInstallResult, error) {
	var result RulesPackageInstallResult
	if err := validatePackageForInstall(pkg); err != nil {
		return result, err
	}
	unlock, err := LockRulesDir(ctx, paths)
	if err != nil {
		return result, err
	}
	defer unlock()

	running := version.String()
	if !rulespack.Applicable(running, pkg.Manifest.RulesVersion, pkg.Manifest.Revision, pkg.Manifest.MinKanderVersion) {
		return result, fmt.Errorf("%w: running %s, package %s (min %s)",
			ErrRulesPackageNotApplicable, running, pkg.Manifest.DisplayVersion(), pkg.Manifest.MinKanderVersion)
	}
	var missingRequired []string
	for _, name := range rules.Names() {
		if _, ok := pkg.Manifest.Files[name]; !ok {
			missingRequired = append(missingRequired, name)
		}
	}
	if len(missingRequired) > 0 {
		return result, fmt.Errorf("%w: %s", ErrRulesPackageMissingFiles, strings.Join(missingRequired, ", "))
	}

	state, err := loadRulesState(paths)
	if err != nil {
		return result, err
	}
	if state.KanderVersion != "" && version.Valid(state.KanderVersion) && version.Compare(state.KanderVersion, running) > 0 {
		return result, fmt.Errorf("%w: state records %s, running %s",
			ErrRulesStateNewerKander, state.KanderVersion, running)
	}

	activeSource, err := ActiveRulesSource(paths)
	if err != nil {
		return result, err
	}
	if activeSource.Kind == RulesSourcePackage && activeSource.Version != nil {
		installed := *activeSource.Version
		cmp := rulespack.CompareVersions(pkg.Manifest.RulesVersion, pkg.Manifest.Revision, installed.RulesVersion, installed.Revision)
		if cmp < 0 {
			return result, fmt.Errorf("%w: package %s < installed %s",
				ErrRulesPackageOlder, pkg.Manifest.DisplayVersion(), installed.DisplayVersion())
		}
		if cmp == 0 {
			report, err := InspectPackageRules(paths, installed)
			if err != nil {
				return result, err
			}
			if len(report.Missing) == 0 && len(report.Modified) == 0 {
				return result, fmt.Errorf("%w: %s", ErrRulesPackageAlreadyCurrent, installed.DisplayVersion())
			}
		}
	}

	sortedNames := slices.Sorted(maps.Keys(pkg.Manifest.Files))
	for _, name := range sortedNames {
		dest := filepath.Join(paths.RulesDir, filepath.FromSlash(name))
		if err := rejectDest(dest); err != nil {
			return result, err
		}
		if fs.IsReparsePoint(dest) {
			return result, fmt.Errorf("%s", config.Text("install.rule_backup_refused_link", name))
		}
	}

	oldVersionHashes := loadRawVersionFileNames(paths.RulesDir)

	versionPath := RulesVersionPath(paths)
	if _, err := os.Lstat(versionPath); err == nil {
		if err := runInstallWriteStep("remove_version", versionPath, func() error {
			_, err := RemoveRulesVersion(paths)
			return err
		}); err != nil {
			return result, err
		}
	} else if !os.IsNotExist(err) {
		return result, err
	}

	if state.Files == nil {
		state.Files = map[string]string{}
	}
	for name, pendingHash := range state.Pending {
		if rulespack.ValidateRuleName(name) != nil {
			continue
		}
		if existing, ok, err := readInstalledRule(paths, name); err == nil && ok && fileHash(existing) == pendingHash {
			state.Files[name] = pendingHash
		}
	}
	for _, name := range sortedNames {
		if _, stamped := state.Files[name]; stamped {
			continue
		}
		existing, ok, err := readInstalledRule(paths, name)
		if err != nil {
			return result, err
		}
		if !ok {
			continue
		}
		got := fileHash(existing)
		if isKanderOwnedHash(state, oldVersionHashes, name, got) {
			state.Files[name] = got
		}
	}
	state.Source = rulesSourcePackage
	state.Pending = maps.Clone(pkg.Manifest.Files)
	if err := runInstallWriteStep("write_pending_state", RulesStatePath(paths), func() error {
		return saveRulesState(paths, state)
	}); err != nil {
		return result, err
	}

	for _, name := range sortedNames {
		dest := filepath.Join(paths.RulesDir, filepath.FromSlash(name))
		wantData := pkg.Files[name]
		wantHash := pkg.Manifest.Files[name]

		existing, exists, err := readAnchoredIfExists(dest)
		if err != nil {
			return result, err
		}
		if exists {
			gotHash := fileHash(existing)
			if gotHash == wantHash {
				continue
			}
			if !isKanderOwnedHash(state, oldVersionHashes, name, gotHash) {
				backup, err := uniqueRuleBackupPath(paths.RulesDir, name)
				if err != nil {
					return result, err
				}
				if err := runInstallWriteStep("backup_file", backup, func() error {
					return writeAnchored(backup, existing, false)
				}); err != nil {
					return result, err
				}
				result.BackedUp = append(result.BackedUp, RuleReplacement{Name: name, Backup: backup})
			}
		}

		if err := runInstallWriteStep("write_rule", dest, func() error {
			wrote, err := writeRule(paths, name, wantData)
			if err != nil {
				return err
			}
			if !wrote {
				return fmt.Errorf("%s", config.Text("install.rule_backup_refused_link", name))
			}
			return nil
		}); err != nil {
			return result, err
		}
		if exists {
			result.Updated = append(result.Updated, name)
		} else {
			result.Added = append(result.Added, name)
		}
	}

	obsoleteSet := map[string]struct{}{}
	for name := range state.Files {
		if _, inPkg := pkg.Manifest.Files[name]; !inPkg && rulespack.ValidateRuleName(name) == nil {
			obsoleteSet[name] = struct{}{}
		}
	}
	for name := range oldVersionHashes {
		if _, inPkg := pkg.Manifest.Files[name]; !inPkg && rulespack.ValidateRuleName(name) == nil {
			obsoleteSet[name] = struct{}{}
		}
	}
	for _, name := range retiredRuleNames {
		if _, inPkg := pkg.Manifest.Files[name]; !inPkg {
			obsoleteSet[name] = struct{}{}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(obsoleteSet)) {
		path := filepath.Join(paths.RulesDir, filepath.FromSlash(name))
		info, err := os.Lstat(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return result, err
		}
		if !info.Mode().IsRegular() || fs.IsReparsePoint(path) {
			continue
		}
		data, ok, err := readAnchoredIfExists(path)
		if err != nil {
			return result, err
		}
		if !ok {
			continue
		}
		if !isKanderOwnedHash(state, oldVersionHashes, name, fileHash(data)) {
			continue
		}
		var removed bool
		if err := runInstallWriteStep("remove_obsolete", path, func() error {
			var rerr error
			removed, rerr = removeAnchored(path)
			return rerr
		}); err != nil {
			return result, err
		}
		if removed {
			result.Removed = append(result.Removed, name)
		}
	}

	finalState := rulesState{
		KanderVersion: running,
		Source:        rulesSourcePackage,
		Files:         maps.Clone(pkg.Manifest.Files),
	}
	if err := runInstallWriteStep("write_final_state", RulesStatePath(paths), func() error {
		return saveRulesState(paths, finalState)
	}); err != nil {
		return result, err
	}

	vf := rulespack.VersionFile{
		Schema:           rulespack.SchemaVersion,
		RulesVersion:     pkg.Manifest.RulesVersion,
		Revision:         pkg.Manifest.Revision,
		MinKanderVersion: pkg.Manifest.MinKanderVersion,
		PackageSHA256:    pkg.SHA256,
		Files:            maps.Clone(pkg.Manifest.Files),
	}
	if err := runInstallWriteStep("write_version", versionPath, func() error {
		return saveRulesVersion(paths, vf)
	}); err != nil {
		return result, err
	}
	result.Version = vf
	return result, nil
}

func knownRuleRootFileNames(dir string) []string {
	seen := map[string]struct{}{}
	var out []string
	add := func(name string) {
		if _, ok := seen[name]; ok {
			return
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	for _, name := range rules.Names() {
		add(name)
	}
	add(stateFileName)
	add(rulespack.VersionFileName)
	add(rulesLockFileName)
	if state, err := loadRulesState(config.InstallPaths{RulesDir: dir}); err == nil {
		for _, name := range slices.Sorted(maps.Keys(state.Files)) {
			if rulespack.ValidateRuleName(name) == nil {
				add(name)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(state.Pending)) {
			if rulespack.ValidateRuleName(name) == nil {
				add(name)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(loadRawVersionFileNames(dir))) {
		add(name)
	}
	return out
}
