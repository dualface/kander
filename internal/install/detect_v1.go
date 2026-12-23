package install

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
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
	if path == "" {
		return false
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	anchor, err := fileAnchor(abs)
	if err != nil {
		return false
	}
	if err := rejectReparseChain(anchor, abs); err != nil {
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
	safeConfigPath := ""
	if cfgPath, err := config.ConfigPath(); err == nil && cfgPath != "" && pathChainSafe(cfgPath) {
		safeConfigPath = cfgPath
		if _, found, err := readAnchoredIfExists(cfgPath); err == nil && found {
			out.HasScopeConfig = true
		}
	}
	if paths, err := config.GlobalInstallPaths(); err == nil {
		safePaths := paths
		safePaths.ConfigPath = safeConfigPath
		out.HasLegacyFlatRules = hasLegacyFlatRules(safePaths)
		out.HasLegacyGlobalInjections = hasLegacyGlobalInjections(safePaths)
	}
	if cwd != "" && pathChainSafe(cwd) {
		targetDir := cwd
		if mainRoot, err := config.MainWorktree(cwd); err == nil && mainRoot != "" && pathChainSafe(mainRoot) {
			targetDir = mainRoot
			out.HasLegacyProjectInstall = hasNoFollowLegacyProjectInstall(mainRoot)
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
	if !pathChainSafe(home) {
		return false
	}
	data, found, err := kfs.ReadRegularFileIfExists(home, filepath.Join(home, "host.json"))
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
		if inst, found, err := svcinstall.Lookup(ctx, kind); err == nil && found && inst.Managed {
			return true
		}
	}
	return false
}

func pathChainSafe(path string) bool {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	anchor, err := fileAnchor(abs)
	if err != nil {
		return false
	}
	return rejectReparseChain(anchor, abs) == nil
}

func safeAgentConfigRoot(agent string, paths config.InstallPaths) (string, bool) {
	if paths.ConfigPath != "" && pathChainSafe(paths.ConfigPath) {
		root, _, err := agentConfigRoot(agent, paths)
		if err != nil || root == "" || !pathChainSafe(root) {
			return "", false
		}
		return root, true
	}
	return safeAgentEnvOrDefaultRoot(agent)
}

func safeAgentEnvOrDefaultRoot(agent string) (string, bool) {
	spec, ok := config.RulesSpec(agent)
	if !ok {
		return "", false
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
		if err != nil {
			return "", false
		}
		if env.Join != "" {
			root = filepath.Join(root, filepath.FromSlash(env.Join))
		}
		if !pathChainSafe(root) {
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
	if !pathChainSafe(root) {
		return "", false
	}
	return root, true
}

func hasLegacyFlatRules(paths config.InstallPaths) bool {
	dir := legacyRulesDir(paths)
	if dir == "" || !pathChainSafe(dir) {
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

func safeGlobalAgentTarget(agent, relative string, paths config.InstallPaths) (string, bool) {
	spec, ok := config.RulesSpec(agent)
	if !ok {
		return "", false
	}
	root, ok := safeAgentConfigRoot(agent, paths)
	if !ok {
		return "", false
	}
	configHome := spec.LegacyConfigHome
	if configHome == "" {
		configHome = spec.ConfigHome
	}
	return filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(relative, configHome+"/"))), true
}

func hasLegacyGlobalInjections(paths config.InstallPaths) bool {
	for _, agent := range config.EmbeddedAgentNames() {
		spec, ok := config.RulesSpec(agent)
		if !ok || strings.TrimSpace(spec.Global) == "" {
			continue
		}
		target, ok := safeGlobalAgentTarget(agent, spec.Global, paths)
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
	if hasNoFollowPiExtension(paths) {
		return true
	}
	return hasNoFollowLeaderSkill(paths)
}

func hasNoFollowPiExtension(paths config.InstallPaths) bool {
	target, ok := safeGlobalAgentTarget("pi", piGlobalExtensionRelative, paths)
	if !ok || !pathChainSafe(target) {
		return false
	}
	data, found, err := readAnchoredIfExists(target)
	if err != nil || !found {
		return false
	}
	return classifyExtensionContent(data) != ExtensionModified
}

func hasNoFollowLeaderSkill(paths config.InstallPaths) bool {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return false
	}
	dirs := []string{filepath.Join(home, ".agents", "skills", leaderName)}
	if claudeRoot, ok := safeAgentConfigRoot("claude", paths); ok {
		dirs = append(dirs, filepath.Join(claudeRoot, "skills", leaderName))
	}
	for _, dir := range dirs {
		if !pathChainSafe(dir) {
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
	if !pathChainSafe(dir) {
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

func hasNoFollowLegacyProjectInstall(root string) bool {
	if !pathChainSafe(root) {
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
		if !pathChainSafe(dir) {
			continue
		}
		items, _ := planLeaderRemoval(dir, legacyScope)
		plan.Items = append(plan.Items, items...)
	}
	plan.planExtension(root)
	if plan.Found() {
		return true
	}
	return hasNoFollowLegacyExclude(root)
}

func hasNoFollowLegacyExclude(root string) bool {
	exclude, err := config.GitInfoExcludePath(root)
	if err != nil || exclude == "" || !pathChainSafe(exclude) {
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
	if !pathChainSafe(overlayPath) {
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
