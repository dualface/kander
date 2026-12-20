package install

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/rules"
)

const (
	globalCleanupFileName = "kander-global-cleanup.json"
	globalCleanupLockName = "kander-global-cleanup.lock"
	legacyRulesDirname    = "kander"
)

type LegacyRulesMigration struct {
	Removed []string
	Kept    []string
}

func legacyRulesDir(paths config.InstallPaths) string {
	if filepath.Base(paths.RulesDir) != legacyRulesDirname {
		return ""
	}
	return filepath.Dir(paths.RulesDir)
}

func legacyRulesEntry(paths config.InstallPaths) string {
	dir := legacyRulesDir(paths)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "KANDER-AGENTS.md")
}

func migrateLegacyRules(paths config.InstallPaths) LegacyRulesMigration {
	var out LegacyRulesMigration
	dir := legacyRulesDir(paths)
	if dir == "" || !agentRulesTargetsResolve(paths) {
		return out
	}
	names := append(rules.Names(), stateFileName)
	for _, name := range names {
		path := filepath.Join(dir, filepath.FromSlash(name))
		info, err := os.Lstat(path)
		if err != nil {
			continue
		}
		if info.IsDir() {
			out.Kept = append(out.Kept, path)
			continue
		}
		if _, err := removeAnchored(path); err != nil {
			out.Kept = append(out.Kept, path)
			continue
		}
		out.Removed = append(out.Removed, path)
	}
	if removed := cleanupAgentsEntryLinkIn(dir); removed != "" {
		out.Removed = append(out.Removed, removed)
	}
	return out
}

func agentRulesTargetsResolve(paths config.InstallPaths) bool {
	for _, agent := range config.EmbeddedAgentNames() {
		if _, err := GlobalRulesTarget(agent, paths); err != nil {
			return false
		}
	}
	return true
}

type LegacyCleanup struct {
	Ran                bool
	Removed            []string
	Edited             []string
	GlobalRulesChanged bool
	Kept               []UninstallItem
	LegacyRules        LegacyRulesMigration
	Err                error
}

func (c LegacyCleanup) Changed() bool { return len(c.Removed) > 0 }

type legacyCleanupPlan struct {
	GlobalItems    []UninstallItem
	ExtensionItems []UninstallItem
	SkillItems     []UninstallItem
	SkillDirs      []string
	Err            error
}

func (p legacyCleanupPlan) allItems() []UninstallItem {
	out := make([]UninstallItem, 0, len(p.GlobalItems)+len(p.ExtensionItems)+len(p.SkillItems))
	out = append(out, p.GlobalItems...)
	out = append(out, p.ExtensionItems...)
	out = append(out, p.SkillItems...)
	return out
}

func planLegacyAgentCleanup(paths config.InstallPaths) legacyCleanupPlan {
	plan := planGlobalInjectionCleanup(paths)
	if item, ok := planPiExtensionRemoval(paths); ok {
		plan.ExtensionItems = append(plan.ExtensionItems, item)
	}
	skillItems, skillDirs := planLeaderSkillsRemoval(paths)
	plan.SkillItems = append(plan.SkillItems, skillItems...)
	plan.SkillDirs = append(plan.SkillDirs, skillDirs...)
	for _, item := range plan.allItems() {
		if item.failed {
			plan.Err = errors.Join(plan.Err, fmt.Errorf("%s: %s", item.Path, item.Reason))
		}
	}
	return plan
}

func planGlobalInjectionCleanup(paths config.InstallPaths) legacyCleanupPlan {
	var plan legacyCleanupPlan
	seen := map[string]struct{}{}
	for _, agent := range config.EmbeddedAgentNames() {
		root, _, err := agentConfigRoot(agent, paths)
		if err != nil {
			plan.GlobalItems = append(plan.GlobalItems, UninstallItem{Action: UninstallKeep, Path: agent, Reason: err.Error(), failed: true})
			continue
		}
		if root == "" {
			continue
		}
		target, err := GlobalRulesTarget(agent, paths)
		if err != nil {
			plan.GlobalItems = append(plan.GlobalItems, UninstallItem{Action: UninstallKeep, Path: agent, Reason: err.Error(), failed: true})
			continue
		}
		if target == "" {
			continue
		}
		planFile := func(path string, override bool) {
			item, ok := planReferenceRemoval(path, override, paths)
			if !ok {
				return
			}
			key := item.Path
			if item.Action != UninstallRemove {
				key = rulesFileKey(item.Path)
			}
			if _, done := seen[key]; done {
				return
			}
			seen[key] = struct{}{}
			plan.GlobalItems = append(plan.GlobalItems, item)
		}
		planFile(target, false)
		if override := rulesOverrideTarget(target); override != "" {
			planFile(override, true)
		}
	}
	return plan
}

func planLeaderSkillsRemoval(paths config.InstallPaths) ([]UninstallItem, []string) {
	var allItems []UninstallItem
	var allDirs []string
	var previousSkillDir string
	for _, agent := range []string{"codex", "claude"} {
		dir, err := leaderTarget(agent, paths)
		if err != nil {
			allItems = append(allItems, UninstallItem{Action: UninstallKeep, Path: agent, Reason: err.Error(), failed: true})
			continue
		}
		if dir == "" || sameSkillDirectory(previousSkillDir, dir) {
			continue
		}
		previousSkillDir = dir
		items, dirs := planLeaderRemoval(dir, paths)
		allItems = append(allItems, items...)
		allDirs = append(allDirs, dirs...)
	}
	return allItems, allDirs
}

func CleanLegacy(paths config.InstallPaths) LegacyCleanup {
	var result LegacyCleanup
	if err := fs.EnsureInheritedDirectoryPath(paths.RulesDir); err != nil {
		result.Err = err
		return result
	}
	lockPath := filepath.Join(paths.RulesDir, globalCleanupLockName)
	anchor, err := fileAnchor(lockPath)
	if err != nil {
		result.Err = err
		return result
	}
	file, err := fs.OpenLockFile(anchor, lockPath)
	if err != nil {
		result.Err = err
		return result
	}
	defer file.Close()
	lock, taken, err := fs.TryLockExclusive(file)
	if err != nil {
		result.Err = err
		return result
	}
	if !taken {
		return result
	}
	defer lock.Unlock()
	plan := planLegacyAgentCleanup(paths)
	result.Ran = true
	result.Err = plan.Err
	for _, item := range plan.allItems() {
		if item.Reason != "" && !item.failed {
			result.Kept = append(result.Kept, item)
		}
	}
	apply := func(items []UninstallItem) ([]string, error) {
		applied, err := applyUninstallItems(items, io.Discard)
		result.Err = errors.Join(result.Err, err)
		result.Removed = append(result.Removed, applied.changed...)
		return applied.changed, err
	}
	changed, _ := apply(plan.GlobalItems)
	result.GlobalRulesChanged = len(changed) > 0
	for _, item := range plan.GlobalItems {
		if item.Action == UninstallEdit && slices.Contains(changed, item.Path) {
			result.Edited = append(result.Edited, item.Path)
		}
	}
	if removed := cleanupAgentsEntryLinkIn(paths.RulesDir); removed != "" {
		result.Removed = append(result.Removed, removed)
	}
	if removed, err := removeRuleMetaFile(paths, globalCleanupFileName); err != nil {
		result.Err = errors.Join(result.Err, err)
	} else if removed != "" {
		result.Removed = append(result.Removed, removed)
	}
	result.LegacyRules = migrateLegacyRules(paths)
	apply(plan.ExtensionItems)
	if skillErr := verifySkillItems(plan.SkillItems); skillErr != nil {
		result.Err = errors.Join(result.Err, skillErr)
	} else if _, removeErr := apply(plan.SkillItems); removeErr == nil {
		result.Err = errors.Join(result.Err, removeEmptyDirs(plan.SkillDirs))
	}
	return result
}

func verifySkillItems(items []UninstallItem) error {
	for _, item := range items {
		if item.skillDigest != "" {
			if err := verifySkillRemoval(item); err != nil {
				return err
			}
		}
	}
	return nil
}
