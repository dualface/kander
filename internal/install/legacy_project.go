package install

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	kfs "github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/rules"
)

const binaryProbeTimeout = 10 * time.Second

type LegacyProjectInstall struct {
	Root   string
	Items  []UninstallItem
	Dirs   []string
	Config *LegacyProjectConfig
}

func (l LegacyProjectInstall) Found() bool { return len(l.Items) > 0 || l.Config != nil }

type LegacyProjectConfig struct {
	Path      string
	Overlay   string
	Migrate   []string
	Conflicts []string
	Retained  []string
	Err       error
	values    map[string]any
}

func (c LegacyProjectConfig) Removable() bool {
	return c.Err == nil && len(c.Conflicts) == 0 && len(c.Retained) == 0
}

const legacyBinaryCheck = "binary"

func InspectLegacyProjectInstall(root string) LegacyProjectInstall {
	plan := LegacyProjectInstall{Root: root}
	install := filepath.Join(root, config.LegacyProjectInstallDirname)
	info, err := os.Lstat(install)
	switch {
	case os.IsNotExist(err):
	case err != nil:
		plan.keep(install, err.Error())
	case !info.IsDir() || kfs.IsReparsePoint(install):
		plan.keep(install, config.Text("install.target_is_symlink", install))
	default:
		plan.planBinaries(filepath.Join(install, "bin"))
		plan.planRules(filepath.Join(install, "rules"))
		plan.planShare(filepath.Join(install, "share"))
		plan.planConfig(filepath.Join(install, "config.json"))
		plan.planOther(install)
		plan.Dirs = append(plan.Dirs, install)
	}
	legacyScope := config.InstallPaths{RulesDir: filepath.Join(install, "rules")}
	for _, dir := range []string{filepath.Join(root, ".agents", "skills", leaderName), filepath.Join(root, ".claude", "skills", leaderName)} {
		items, dirs := planLeaderRemoval(dir, legacyScope)
		plan.Items = append(plan.Items, items...)
		plan.Dirs = append(plan.Dirs, dirs...)
		if len(dirs) > 0 {
			plan.Dirs = append(plan.Dirs, filepath.Dir(dir), filepath.Dir(filepath.Dir(dir)))
		}
	}
	plan.planExtension(root)
	plan.planExclude(root)
	sortDirsDeepestFirst(plan.Dirs)
	return plan
}

func (l *LegacyProjectInstall) keep(path, reason string) {
	l.Items = append(l.Items, UninstallItem{Action: UninstallKeep, Path: path, Reason: reason})
}

func (l *LegacyProjectInstall) remove(path string) {
	l.Items = append(l.Items, UninstallItem{Action: UninstallRemove, Path: path})
}

func (l *LegacyProjectInstall) entries(dir string) []os.DirEntry {
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		l.keep(dir, err.Error())
		return nil
	}
	if !info.IsDir() || kfs.IsReparsePoint(dir) {
		l.keep(dir, config.Text("install.target_is_symlink", dir))
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		l.keep(dir, err.Error())
	}
	return entries
}

func (l *LegacyProjectInstall) planBinaries(dir string) {
	entries := l.entries(dir)
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if entry.Name() == binaryName() && entry.Type().IsRegular() {
			l.Items = append(l.Items, UninstallItem{Action: UninstallRemove, Path: path, Reason: legacyBinaryCheck})
			continue
		}
		l.keep(path, config.Text("install.uninstall_not_kander_file"))
	}
	if entries != nil {
		l.Dirs = append(l.Dirs, dir)
	}
}

func (l *LegacyProjectInstall) planRules(dir string) {
	state := map[string]struct{}{stateFileName: {}, startupStateFileName: {}}
	items, dirs := walkManagedDir(dir, func(path, name string, entry fs.DirEntry) UninstallItem {
		if _, ok := state[name]; ok && entry.Type().IsRegular() {
			return UninstallItem{Action: UninstallRemove, Path: path}
		}
		if entry.Type().IsRegular() {
			if digest, ok := releasedRule(name, path); ok {
				return UninstallItem{Action: UninstallRemove, Path: path, verifiedDigest: digest}
			}
		}
		return UninstallItem{Action: UninstallKeep, Path: path, Reason: config.Text("install.uninstall_not_kander_file")}
	})
	l.Items = append(l.Items, items...)
	l.Dirs = append(l.Dirs, dirs...)
}

func releasedRule(name, path string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	digest := fileHash(data)
	if isPreviousOfficial(name, digest) {
		return digest, true
	}
	want, err := rules.Hash(name)
	if err == nil && digest == want {
		return digest, true
	}
	return "", false
}

func (l *LegacyProjectInstall) planShare(dir string) {
	if l.entries(dir) == nil {
		return
	}
	global := ""
	if paths, err := config.GlobalInstallPaths(); err == nil {
		global = paths.ShareDir
	}
	_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && path != dir && !entry.IsDir() {
			l.keep(path, config.Text("projectrules.legacy_share_kept", global))
		}
		return nil
	})
}

func (l *LegacyProjectInstall) planOther(install string) {
	for _, entry := range l.entries(install) {
		switch entry.Name() {
		case "bin", "rules", "share", "config.json":
			continue
		}
		l.keep(filepath.Join(install, entry.Name()), config.Text("install.uninstall_not_kander_file"))
	}
}

func (l *LegacyProjectInstall) planExtension(root string) {
	target := filepath.Join(root, filepath.FromSlash(piProjectExtensionRelative))
	if err := rejectReparseChain(root, target); err != nil {
		l.keep(target, err.Error())
		return
	}
	data, found, err := kfs.ReadRegularFileIfExists(root, target)
	switch {
	case err != nil:
		l.keep(target, err.Error())
	case !found:
	case classifyExtensionContent(data) == ExtensionModified:
		l.keep(target, config.Text("install.uninstall_extension_modified"))
	default:
		l.remove(target)
		l.Dirs = append(l.Dirs, filepath.Dir(target), filepath.Dir(filepath.Dir(target)))
	}
}

func (l *LegacyProjectInstall) planExclude(root string) {
	exclude, err := config.GitInfoExcludePath(root)
	if err != nil {
		return
	}
	data, err := os.ReadFile(exclude)
	if err != nil {
		return
	}
	lines := strings.SplitAfter(string(data), "\n")
	kept := lines[:0:0]
	for _, line := range lines {
		if strings.TrimRight(line, "\r\n") == config.LegacyProjectGitExcludePattern {
			continue
		}
		kept = append(kept, line)
	}
	if len(kept) == len(lines) {
		return
	}
	l.Items = append(l.Items, UninstallItem{Action: UninstallEdit, Path: exclude, content: []byte(strings.Join(kept, ""))})
}

var overlayScopeOnly = []string{"schema_version", "welcome_complete", "install_rules", "rules"}

func (l *LegacyProjectInstall) planConfig(path string) {
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return
	}
	plan := &LegacyProjectConfig{Path: path, Overlay: filepath.Join(l.Root, config.OverlayFilename)}
	l.Config = plan
	data, found, err := kfs.ReadRegularFileIfExists(l.Root, path)
	if err == nil && !found {
		err = errors.New(config.Text("menu.not_found", path))
	}
	var values map[string]any
	if err == nil {
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber()
		err = decoder.Decode(&values)
	}
	overlay := map[string]any{}
	if err == nil {
		overlay, err = config.ReadOverlayFile(plan.Overlay)
	}
	if err != nil {
		plan.Err = err
		return
	}
	plan.values = map[string]any{}
	for key, value := range values {
		switch {
		case slices.Contains(overlayScopeOnly, key):
			continue
		case key == "agents":
			value = plan.stripAgentScopeKeys(value)
			if stripped, ok := value.(map[string]any); ok && len(stripped) == 0 {
				continue
			}
		}
		if _, ok := overlay[key]; ok {
			plan.Conflicts = append(plan.Conflicts, key)
			continue
		}
		plan.Migrate = append(plan.Migrate, key)
		plan.values[key] = value
	}
	slices.Sort(plan.Migrate)
	slices.Sort(plan.Conflicts)
	slices.Sort(plan.Retained)
}

func (c *LegacyProjectConfig) stripAgentScopeKeys(value any) any {
	agents, ok := value.(map[string]any)
	if !ok {
		return value
	}
	out := map[string]any{}
	for name, raw := range agents {
		entry, ok := raw.(map[string]any)
		if !ok {
			out[name] = raw
			continue
		}
		copied := map[string]any{}
		for key, field := range entry {
			switch {
			case key == "install_rules":
			case key == "config_dir":
				if field != "" {
					c.Retained = append(c.Retained, "agents."+name+"."+key)
				}
			default:
				copied[key] = field
			}
		}
		if len(copied) > 0 {
			out[name] = copied
		}
	}
	return out
}

type LegacyProjectRepair struct {
	Removed       []string
	Kept          []UninstallItem
	Migrated      []string
	ConfigRemoved bool
}

func RepairLegacyProjectInstall(plan LegacyProjectInstall) (LegacyProjectRepair, error) {
	return repairLegacyProjectInstall(plan, true)
}

func RepairLegacyProjectInstallNoExec(plan LegacyProjectInstall) (LegacyProjectRepair, error) {
	return repairLegacyProjectInstall(plan, false)
}

func repairLegacyProjectInstall(plan LegacyProjectInstall, probeBinary bool) (LegacyProjectRepair, error) {
	var out LegacyProjectRepair
	var failed error
	items := make([]UninstallItem, 0, len(plan.Items))
	for _, item := range plan.Items {
		if item.Action == UninstallRemove && item.Reason == legacyBinaryCheck {
			if !probeBinary {
				out.Kept = append(out.Kept, UninstallItem{
					Action: UninstallKeep,
					Path:   item.Path,
					Reason: config.Text("projectrules.legacy_binary_unconfirmed"),
				})
				continue
			}
			if reason := confirmKanderBinary(item.Path); reason != "" {
				out.Kept = append(out.Kept, UninstallItem{Action: UninstallKeep, Path: item.Path, Reason: reason})
				continue
			}
			item.Reason = ""
		}
		items = append(items, item)
	}
	if plan.Config != nil && plan.Config.Err == nil {
		migrated, removed, err := migrateLegacyConfig(*plan.Config)
		out.Migrated, out.ConfigRemoved = migrated, removed
		failed = errors.Join(failed, err)
	}
	applied, err := applyUninstallItems(items, io.Discard)
	out.Kept = append(out.Kept, applied.kept...)
	out.Removed = applied.changed
	failed = errors.Join(failed, err)
	failed = errors.Join(failed, removeEmptyDirs(plan.Dirs))
	return out, failed
}

func confirmKanderBinary(path string) string {
	line, err := probeVersionLineTimeout(path, binaryProbeTimeout)
	if err != nil || !strings.HasPrefix(line, "kander ") {
		return config.Text("projectrules.legacy_binary_unconfirmed")
	}
	return ""
}

func migrateLegacyConfig(plan LegacyProjectConfig) ([]string, bool, error) {
	if len(plan.Migrate) > 0 {
		baseline, err := config.ReadOverlayFile(plan.Overlay)
		if err != nil {
			return nil, false, err
		}
		overlay := config.CloneOverlay(baseline)
		for _, key := range plan.Migrate {
			overlay[key] = plan.values[key]
		}
		if _, err := config.SaveOverlayIfUnchanged(plan.Overlay, overlay, baseline); err != nil {
			return nil, false, fmt.Errorf("%s: %w", plan.Overlay, err)
		}
	}
	if !plan.Removable() {
		return plan.Migrate, false, nil
	}
	_, err := removeAnchored(plan.Path)
	return plan.Migrate, err == nil, err
}
