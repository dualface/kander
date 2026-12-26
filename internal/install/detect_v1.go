package install

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	kfs "github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/svcinstall"
	"github.com/dualface/kander/v2/rules"
)

type V1Detection struct {
	Detected                  bool
	HasScopeConfig            bool
	HasLegacyFlatRules        bool
	HasLegacyGlobalInjections bool
	HasLegacyProjectInstall   bool
	CWDV1BoardDir             string
}

var v1BoardStateDirs = []string{"backlog", "todo", "working", "review", "done", "archived", "trash"}

const v1ServiceLookupTimeout = 5 * time.Second

func IsV1BoardDir(path string) bool {
	if !rawPathSafe(path) {
		return false
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	info, err := os.Lstat(abs)
	if err != nil || !info.IsDir() || kfs.IsReparsePoint(abs) {
		return false
	}
	for _, state := range v1BoardStateDirs {
		statePath := filepath.Join(abs, state)
		st, err := os.Lstat(statePath)
		if err == nil && st.IsDir() && !kfs.IsReparsePoint(statePath) {
			return true
		}
	}
	return false
}

func DetectV1Installation(cwd string) V1Detection {
	if hasV2Installation() {
		return V1Detection{}
	}
	var out V1Detection
	var agentConfigDirs map[string]string
	if cfgPath, err := config.ConfigPath(); err == nil && cfgPath != "" && rawPathSafe(cfgPath) {
		if data, found, err := readAnchoredIfExists(cfgPath); err == nil && found {
			if !configLooksV2(data) {
				out.HasScopeConfig = true
			}
			agentConfigDirs = parseAgentConfigDirs(data)
		}
	}
	if paths, err := config.GlobalInstallPaths(); err == nil {
		out.HasLegacyFlatRules = hasLegacyFlatRules(paths)
		out.HasLegacyGlobalInjections = hasLegacyGlobalInjections(paths, agentConfigDirs)
	}
	if cwd != "" && rawPathSafe(cwd) {
		targetDir := cwd
		if mainRoot, commonDir, ok := findNoFollowGitMainWorktree(cwd); ok {
			targetDir = mainRoot
			out.HasLegacyProjectInstall = hasNoFollowLegacyProjectInstall(mainRoot, commonDir)
		}
		if !checkoutBoundToV2(targetDir) {
			boardDir := filepath.Join(targetDir, "kanban")
			if IsV1BoardDir(boardDir) {
				out.CWDV1BoardDir = boardDir
			}
		}
	}
	out.Detected = out.HasScopeConfig || out.HasLegacyFlatRules || out.HasLegacyGlobalInjections || out.HasLegacyProjectInstall || out.CWDV1BoardDir != ""
	return out
}

func configLooksV2(data []byte) bool {
	var raw struct {
		Server  map[string]any `json:"server"`
		Host    map[string]any `json:"host"`
		Project map[string]any `json:"project"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return false
	}
	return len(raw.Server) > 0 || len(raw.Host) > 0 || len(raw.Project) > 0
}

func parseAgentConfigDirs(data []byte) map[string]string {
	var raw struct {
		Agents map[string]struct {
			ConfigDir string `json:"config_dir"`
		} `json:"agents"`
	}
	if err := json.Unmarshal(data, &raw); err != nil || len(raw.Agents) == 0 {
		return nil
	}
	out := make(map[string]string, len(raw.Agents))
	for name, entry := range raw.Agents {
		if entry.ConfigDir != "" {
			out[name] = entry.ConfigDir
		}
	}
	return out
}

func hasV2Installation() bool {
	home, err := config.ClientHome()
	if err == nil && home != "" {
		if hostHasInstalledVersion(home) {
			return true
		}
	}
	return hasManagedV2Service()
}

func hostHasInstalledVersion(home string) bool {
	if !rawPathSafe(home) {
		return false
	}
	hostPath := filepath.Join(home, "host.json")
	if !rawPathSafe(hostPath) {
		return false
	}
	data, found, err := kfs.ReadRegularFileIfExists(home, hostPath)
	if err != nil || !found {
		return false
	}
	var rec struct {
		InstalledVersion string `json:"installed_version"`
	}
	if err := json.Unmarshal(data, &rec); err != nil {
		return false
	}
	return rec.InstalledVersion != ""
}

func hasManagedV2Service() bool {
	ctx, cancel := context.WithTimeout(context.Background(), v1ServiceLookupTimeout)
	defer cancel()
	for _, kind := range svcinstall.Kinds {
		loc := svcinstall.Location(kind)
		if filepath.IsAbs(loc) && !rawPathSafe(loc) {
			continue
		}
		if inst, found, err := svcinstall.Lookup(ctx, kind); err == nil && found && inst.Managed {
			return true
		}
	}
	return false
}

func rawPathSafe(raw string) bool {
	if raw == "" {
		return false
	}
	raw = filepath.FromSlash(raw)
	var current string
	var rest string
	if filepath.IsAbs(raw) {
		anchor, err := fileAnchor(raw)
		if err != nil {
			return false
		}
		current = anchor
		var ok bool
		rest, ok = trimAnchorPrefix(raw, anchor)
		if !ok {
			return false
		}
	} else {
		wd, err := os.Getwd()
		if err != nil || !rawPathSafe(wd) {
			return false
		}
		current = wd
		rest = raw
	}
	missing := false
	for part := range strings.SplitSeq(filepath.ToSlash(rest), "/") {
		switch part {
		case "", ".":
			continue
		case "..":
			if missing {
				return false
			}
			current = filepath.Dir(current)
		default:
			current = filepath.Join(current, part)
			if missing {
				continue
			}
			info, err := os.Lstat(current)
			if err != nil {
				if os.IsNotExist(err) {
					missing = true
					continue
				}
				return false
			}
			if info.Mode()&os.ModeSymlink != 0 || kfs.IsReparsePoint(current) {
				return false
			}
		}
	}
	return true
}

func trimAnchorPrefix(path, anchor string) (string, bool) {
	if rest, ok := strings.CutPrefix(path, anchor); ok {
		return rest, true
	}
	if runtime.GOOS == "windows" {
		if len(path) >= len(anchor) && strings.EqualFold(path[:len(anchor)], anchor) {
			return path[len(anchor):], true
		}
		if strings.EqualFold(path+`\`, anchor) {
			return "", true
		}
	}
	return "", false
}

func joinRawPath(base, rel string) string {
	if base == "" {
		return rel
	}
	if strings.HasSuffix(base, string(os.PathSeparator)) {
		return base + rel
	}
	return base + string(os.PathSeparator) + rel
}

func findNoFollowGitMainWorktree(cwd string) (mainRoot, commonDir string, ok bool) {
	abs, err := filepath.Abs(cwd)
	if err != nil || !rawPathSafe(abs) {
		return "", "", false
	}
	cur := abs
	for {
		dotGit := filepath.Join(cur, ".git")
		info, err := os.Lstat(dotGit)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 || kfs.IsReparsePoint(dotGit) {
				return "", "", false
			}
			if info.IsDir() {
				return cur, dotGit, true
			}
			if info.Mode().IsRegular() {
				data, found, err := readAnchoredIfExists(dotGit)
				if err != nil || !found {
					return "", "", false
				}
				line, _, _ := strings.Cut(string(data), "\n")
				target, hasPrefix := strings.CutPrefix(strings.TrimSpace(line), "gitdir:")
				if !hasPrefix {
					return "", "", false
				}
				target = strings.TrimSpace(target)
				if target == "" {
					return "", "", false
				}
				target = filepath.FromSlash(target)
				if !filepath.IsAbs(target) {
					target = joinRawPath(cur, target)
				}
				if !rawPathSafe(target) {
					return "", "", false
				}
				gitDir, err := filepath.Abs(target)
				if err != nil {
					return "", "", false
				}
				commonFile := filepath.Join(gitDir, "commondir")
				if _, lerr := os.Lstat(commonFile); os.IsNotExist(lerr) {
					return cur, gitDir, true
				}
				if !rawPathSafe(commonFile) {
					return "", "", false
				}
				cdata, cfound, cerr := readAnchoredIfExists(commonFile)
				if cerr != nil || !cfound {
					return "", "", false
				}
				rel := strings.TrimSpace(string(cdata))
				if rel == "" {
					return "", "", false
				}
				candidate := filepath.FromSlash(rel)
				if !filepath.IsAbs(candidate) {
					candidate = joinRawPath(gitDir, candidate)
				}
				if !rawPathSafe(candidate) {
					return "", "", false
				}
				common, rerr := filepath.Abs(candidate)
				if rerr != nil {
					return "", "", false
				}
				if filepath.Base(common) != ".git" {
					return "", "", false
				}
				root := filepath.Dir(common)
				if !rawPathSafe(root) {
					return "", "", false
				}
				return root, common, true
			}
			return "", "", false
		}
		if !os.IsNotExist(err) {
			return "", "", false
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", "", false
		}
		cur = parent
	}
}

func safeAgentConfigRoot(agent string, configuredDirs map[string]string) (string, bool) {
	spec, ok := config.RulesSpec(agent)
	if !ok {
		return "", false
	}
	if configured := configuredDirs[agent]; configured != "" {
		root, err := config.ExpandConfigDir(configured)
		if err != nil || root == "" || !rawPathSafe(root) {
			return "", false
		}
		return root, true
	}
	configEnv := spec.LegacyConfigEnv
	configHome := spec.LegacyConfigHome
	if configHome == "" {
		configHome = spec.ConfigHome
		configEnv = spec.ConfigEnv
	}
	for _, env := range configEnv {
		value := os.Getenv(env.Name)
		if value == "" || (env.AbsoluteOnly && !filepath.IsAbs(value)) {
			continue
		}
		root, err := config.ExpandConfigDir(value)
		if err != nil || !rawPathSafe(root) {
			return "", false
		}
		if env.Join != "" {
			root = filepath.Join(root, filepath.FromSlash(env.Join))
		}
		if !rawPathSafe(root) {
			return "", false
		}
		return root, true
	}
	if configHome == "" {
		return "", false
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", false
	}
	root := filepath.Join(home, filepath.FromSlash(configHome))
	if !rawPathSafe(root) {
		return "", false
	}
	return root, true
}

func safeGlobalAgentTarget(agent, relative string, configuredDirs map[string]string) (string, bool) {
	spec, ok := config.RulesSpec(agent)
	if !ok {
		return "", false
	}
	root, ok := safeAgentConfigRoot(agent, configuredDirs)
	if !ok {
		return "", false
	}
	configHome := spec.LegacyConfigHome
	if configHome == "" {
		configHome = spec.ConfigHome
	}
	return filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(relative, configHome+"/"))), true
}

func hasLegacyFlatRules(paths config.InstallPaths) bool {
	dir := legacyRulesDir(paths)
	if dir == "" || !rawPathSafe(dir) {
		return false
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() || kfs.IsReparsePoint(dir) {
		return false
	}
	names := append(rules.Names(), stateFileName)
	for _, name := range names {
		path := filepath.Join(dir, filepath.FromSlash(name))
		info, err := os.Lstat(path)
		if err != nil {
			continue
		}
		if info.Mode().IsRegular() && !kfs.IsReparsePoint(path) {
			return true
		}
	}
	entry := legacyRulesEntry(paths)
	if entry != "" {
		if info, err := os.Lstat(entry); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

func hasLegacyGlobalInjections(paths config.InstallPaths, configuredDirs map[string]string) bool {
	for _, agent := range config.EmbeddedAgentNames() {
		spec, ok := config.RulesSpec(agent)
		if !ok || strings.TrimSpace(spec.Global) == "" {
			continue
		}
		target, ok := safeGlobalAgentTarget(agent, spec.Global, configuredDirs)
		if !ok {
			continue
		}
		if hasNoFollowLegacyRulesRef(target, paths) {
			return true
		}
		if override := rulesOverrideTarget(target); override != "" && hasNoFollowLegacyRulesRef(override, paths) {
			return true
		}
	}
	if hasNoFollowPiExtension(configuredDirs) {
		return true
	}
	return hasNoFollowLeaderSkill(paths, configuredDirs)
}

func hasNoFollowPiExtension(configuredDirs map[string]string) bool {
	target, ok := safeGlobalAgentTarget("pi", piGlobalExtensionRelative, configuredDirs)
	if !ok || !rawPathSafe(target) {
		return false
	}
	data, found, err := readAnchoredIfExists(target)
	if err != nil || !found {
		return false
	}
	return classifyExtensionContent(data) != ExtensionModified
}

func hasNoFollowLeaderSkill(paths config.InstallPaths, configuredDirs map[string]string) bool {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return false
	}
	dirs := []string{filepath.Join(home, ".agents", "skills", leaderName)}
	if claudeRoot, ok := safeAgentConfigRoot("claude", configuredDirs); ok {
		dirs = append(dirs, filepath.Join(claudeRoot, "skills", leaderName))
	}
	for _, dir := range dirs {
		if !rawPathSafe(dir) {
			continue
		}
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || kfs.IsReparsePoint(dir) {
			continue
		}
		items, _ := planLeaderRemoval(dir, paths)
		for _, item := range items {
			if !item.failed && (item.Action == UninstallRemove || item.Action == UninstallEdit) {
				return true
			}
		}
	}
	return false
}

func hasNoFollowLegacyRulesRef(target string, paths config.InstallPaths) bool {
	dir := filepath.Dir(target)
	if !rawPathSafe(dir) {
		return false
	}
	info, err := os.Lstat(target)
	if err != nil {
		return false
	}
	if info.Mode()&os.ModeSymlink != 0 || kfs.IsReparsePoint(target) {
		return info.Mode()&os.ModeSymlink != 0 && directLinkToRulesEntry(target, paths)
	}
	if !info.Mode().IsRegular() {
		return false
	}
	data, found, err := readAnchoredIfExists(target)
	if err != nil || !found {
		return false
	}
	_, removed := RemoveRulesReferences(string(data))
	return removed > 0
}

func directLinkToRulesEntry(target string, paths config.InstallPaths) bool {
	link, err := os.Readlink(target)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(link) {
		link = filepath.Join(filepath.Dir(target), link)
	}
	link = filepath.Clean(link)
	if link == filepath.Clean(RulesEntry(paths)) {
		return true
	}
	if legacy := legacyRulesEntry(paths); legacy != "" && link == filepath.Clean(legacy) {
		return true
	}
	return false
}

func hasNoFollowLegacyProjectInstall(root, commonDir string) bool {
	if !rawPathSafe(root) {
		return false
	}
	plan := LegacyProjectInstall{Root: root}
	installDir := filepath.Join(root, config.LegacyProjectInstallDirname)
	if info, err := os.Lstat(installDir); err == nil && info.IsDir() && !kfs.IsReparsePoint(installDir) {
		plan.planBinaries(filepath.Join(installDir, "bin"))
		plan.planRules(filepath.Join(installDir, "rules"))
		plan.planShare(filepath.Join(installDir, "share"))
		plan.planConfig(filepath.Join(installDir, "config.json"))
		plan.planOther(installDir)
	}
	legacyScope := config.InstallPaths{RulesDir: filepath.Join(installDir, "rules")}
	for _, dir := range []string{
		filepath.Join(root, ".agents", "skills", leaderName),
		filepath.Join(root, ".claude", "skills", leaderName),
	} {
		if !rawPathSafe(dir) {
			continue
		}
		items, _ := planLeaderRemoval(dir, legacyScope)
		plan.Items = append(plan.Items, items...)
	}
	plan.planExtension(root)
	if plan.Found() {
		return true
	}
	return hasNoFollowLegacyExclude(commonDir)
}

func hasNoFollowLegacyExclude(commonDir string) bool {
	if commonDir == "" {
		return false
	}
	exclude := filepath.Join(commonDir, "info", "exclude")
	if !rawPathSafe(exclude) {
		return false
	}
	data, found, err := readAnchoredIfExists(exclude)
	if err != nil || !found {
		return false
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if strings.TrimRight(line, "\r\n") == config.LegacyProjectGitExcludePattern {
			return true
		}
	}
	return false
}

func checkoutBoundToV2(dir string) bool {
	overlayPath := filepath.Join(dir, config.OverlayFilename)
	if !rawPathSafe(overlayPath) {
		return false
	}
	info, err := os.Lstat(overlayPath)
	if err != nil || !info.Mode().IsRegular() || kfs.IsReparsePoint(overlayPath) {
		return false
	}
	overlay, err := config.ReadOverlayFile(overlayPath)
	if err != nil {
		return false
	}
	raw, ok := config.OverlayGet(overlay, "project", "name")
	if !ok {
		return false
	}
	name, _ := raw.(string)
	return name != ""
}
