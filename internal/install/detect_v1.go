package install

import (
	"os"
	"path/filepath"

	"github.com/dualface/kander/v2/internal/config"
	kfs "github.com/dualface/kander/v2/internal/fs"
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

func IsV1BoardDir(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || kfs.IsReparsePoint(path) {
		return false
	}
	for _, state := range v1BoardStateDirs {
		statePath := filepath.Join(path, state)
		st, err := os.Lstat(statePath)
		if err == nil && st.IsDir() && !kfs.IsReparsePoint(statePath) {
			return true
		}
	}
	return false
}

func DetectV1Installation(cwd string, hasV2Install bool) V1Detection {
	if hasV2Install {
		return V1Detection{}
	}
	var out V1Detection
	if cfgPath, err := config.ConfigPath(); err == nil && cfgPath != "" {
		if info, err := os.Lstat(cfgPath); err == nil && info.Mode().IsRegular() && !kfs.IsReparsePoint(cfgPath) {
			out.HasScopeConfig = true
		}
	}
	if paths, err := config.GlobalInstallPaths(); err == nil {
		out.HasLegacyFlatRules = hasLegacyFlatRules(paths)
		out.HasLegacyGlobalInjections = hasLegacyGlobalInjections(paths)
	}
	if cwd != "" {
		targetDir := cwd
		if mainRoot, err := config.MainWorktree(cwd); err == nil && mainRoot != "" {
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

func hasLegacyFlatRules(paths config.InstallPaths) bool {
	dir := legacyRulesDir(paths)
	if dir == "" {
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
	plan := planLegacyAgentCleanup(paths)
	for _, item := range plan.allItems() {
		if item.failed {
			continue
		}
		if item.Action == UninstallRemove || item.Action == UninstallEdit {
			return true
		}
	}
	return false
}

func checkoutBoundToV2(dir string) bool {
	overlayPath := filepath.Join(dir, config.OverlayFilename)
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
