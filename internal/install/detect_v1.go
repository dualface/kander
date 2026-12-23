package install

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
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
	if cfgPath, err := config.ConfigPath(); err == nil && cfgPath != "" {
		if _, found, err := readAnchoredIfExists(cfgPath); err == nil && found {
			out.HasScopeConfig = true
		}
	}
	if paths, err := config.GlobalInstallPaths(); err == nil {
		out.HasLegacyFlatRules = hasLegacyFlatRules(paths)
		out.HasLegacyGlobalInjections = hasLegacyGlobalInjections(paths)
	}
	if cwd != "" && pathChainSafe(cwd) {
		targetDir := cwd
		if mainRoot, err := config.MainWorktree(cwd); err == nil && mainRoot != "" && pathChainSafe(mainRoot) {
			targetDir = mainRoot
			if InspectLegacyProjectInstall(mainRoot).Found() {
				out.HasLegacyProjectInstall = true
			}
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
	return hasManagedV2Service(home)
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

func hasManagedV2Service(home string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), v1ServiceLookupTimeout)
	defer cancel()
	if home != "" {
		if inst, found, err := svcinstall.ManagedForHome(ctx, svcinstall.KindWorker, home); err == nil && found && inst.Managed {
			return true
		}
	} else {
		if inst, found, err := svcinstall.Lookup(ctx, svcinstall.KindWorker); err == nil && found && inst.Managed {
			return true
		}
	}
	if inst, found, err := svcinstall.Lookup(ctx, svcinstall.KindServer); err == nil && found && inst.Managed {
		return true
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

func hasLegacyGlobalInjections(paths config.InstallPaths) bool {
	for _, agent := range config.EmbeddedAgentNames() {
		root, _, err := agentConfigRoot(agent, paths)
		if err != nil || root == "" || !pathChainSafe(root) {
			continue
		}
		target, err := GlobalRulesTarget(agent, paths)
		if err != nil || target == "" {
			continue
		}
		if hasNoFollowLegacyRulesRef(target, paths) {
			return true
		}
		if override := rulesOverrideTarget(target); override != "" && hasNoFollowLegacyRulesRef(override, paths) {
			return true
		}
	}
	if item, ok := planPiExtensionRemoval(paths); ok && !item.failed && (item.Action == UninstallRemove || item.Action == UninstallEdit) {
		return true
	}
	skillItems, _ := planLeaderSkillsRemoval(paths)
	for _, item := range skillItems {
		if !item.failed && (item.Action == UninstallRemove || item.Action == UninstallEdit) {
			return true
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
		return info.Mode()&os.ModeSymlink != 0 && linksToRulesEntry(target, paths)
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
