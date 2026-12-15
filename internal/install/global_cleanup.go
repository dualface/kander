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

// Kander writes no files into agent configuration directories; ~/.agents/kander/ is the only
// global rules location. Earlier releases wrote load commands, reference blocks, symlinks, or
// ~/.cursor/rules/kander.mdc into global agent rules files, an AGENTS.md link next to
// KANDER-AGENTS.md, flat rule files in ~/.agents/, the pi rules extension, and the bundled
// kander-leader skill. CleanLegacy removes all of those in one shared entry point, which install
// and doctor run every time, and serializes concurrent runs with a lock file below the rules root.
const (
	// globalCleanupFileName is the marker earlier releases wrote to skip the cleanup at startup;
	// uninstall still removes it.
	globalCleanupFileName = "kander-global-cleanup.json"
	// globalCleanupLockName serializes the cleanup between kander processes.
	globalCleanupLockName = "kander-global-cleanup.lock"
	// legacyRulesDirname is the last element of the current global rules root; earlier releases
	// wrote the rule files one level up, directly into the agents directory.
	legacyRulesDirname = "kander"
)

// LegacyRulesMigration records what the installer did with rule files found at the previous
// global rules location.
type LegacyRulesMigration struct {
	// Removed lists the files deleted from the old root.
	Removed []string
	// Kept lists paths left in place because they could not be removed: directories and
	// files whose removal failed.
	Kept []string
}

// legacyRulesDir returns the flat rules root earlier global installs used, or "" when the
// scope has no previous location to migrate from.
func legacyRulesDir(paths config.InstallPaths) string {
	if filepath.Base(paths.RulesDir) != legacyRulesDirname {
		return ""
	}
	return filepath.Dir(paths.RulesDir)
}

// legacyRulesEntry returns the previous location of the rules entry, or "" when there is none.
func legacyRulesEntry(paths config.InstallPaths) string {
	dir := legacyRulesDir(paths)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "KANDER-AGENTS.md")
}

// migrateLegacyRules deletes the rule files and the installer state file from the previous
// global rules root after the current root has been written. Every file with a rule name goes,
// whatever its content or link status: the old location is retired, and a stale copy there
// would only be read by mistake. Directories are left alone. It never fails the install and
// is silent by design; the result exists for tests and diagnostics. While any agent's global
// rules target cannot be resolved, the migration waits: the global injection cleanup could not
// remove a link aimed at the previous entry there, and deleting the entry would leave the link
// dangling. The cleanup reports the resolution error, and the next successful run migrates.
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
		anchor, err := fileAnchor(path)
		if err != nil {
			out.Kept = append(out.Kept, path)
			continue
		}
		if _, err := fs.RemoveNonDirectoryIfExists(anchor, path); err != nil {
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

// agentRulesTargetsResolve reports whether every embedded agent's global rules target resolves.
func agentRulesTargetsResolve(paths config.InstallPaths) bool {
	for _, agent := range config.EmbeddedAgentNames() {
		if _, err := GlobalRulesTarget(agent, paths); err != nil {
			return false
		}
	}
	return true
}

// LegacyCleanup is the result of one shared legacy cleanup run.
type LegacyCleanup struct {
	// Ran is false when the cleanup was not attempted: another kander process held the lock.
	Ran bool
	// Removed lists the agent-side files Kander removed or rewrote without its content
	// (global rules files, released pi extensions, unmodified managed leader skill files).
	Removed []string
	// Edited lists the files of Removed that were rewritten without the Kander content
	// rather than deleted.
	Edited []string
	// GlobalRulesChanged reports that a global agent rules file lost its Kander reference, so
	// projects now need their own reference (kander init).
	GlobalRulesChanged bool
	// Kept lists the files that stayed by design, with the reason: a modified .mdc rule,
	// a locally edited pi extension, a locally edited or unmanaged leader skill, or a symlink.
	Kept []UninstallItem
	// LegacyRules records rule files removed from or kept at the previous flat rules root.
	LegacyRules LegacyRulesMigration
	// Err joins the failures; the next doctor run tries again.
	Err error
}

// Changed reports whether the cleanup removed or edited any agent-side file.
func (c LegacyCleanup) Changed() bool { return len(c.Removed) > 0 }

// legacyCleanupPlan is everything the shared agent-side cleanup (and uninstall) would change.
type legacyCleanupPlan struct {
	GlobalItems    []UninstallItem
	ExtensionItems []UninstallItem
	SkillItems     []UninstallItem
	SkillDirs      []string
	// Err joins the paths whose inspection failed, including an agent whose configuration
	// directory or rules file could not be resolved.
	Err error
}

func (p legacyCleanupPlan) allItems() []UninstallItem {
	out := make([]UninstallItem, 0, len(p.GlobalItems)+len(p.ExtensionItems)+len(p.SkillItems))
	out = append(out, p.GlobalItems...)
	out = append(out, p.ExtensionItems...)
	out = append(out, p.SkillItems...)
	return out
}

// planLegacyAgentCleanup plans removing everything earlier releases wrote into agent directories:
// global rules files (and AGENTS.override.md), the retired pi rules extension, and the bundled
// kander-leader skills. CleanLegacy and PlanUninstall share this planner.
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

// planGlobalInjectionCleanup plans removing the Kander content from the global rules file of
// every embedded agent, and its existing AGENTS.override.md sibling. A file reached from two
// configuration directories (one rules file linked to another) is planned once.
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

// planLeaderSkillsRemoval plans deleting the bundled kander-leader skills that earlier
// releases installed for codex (~/.agents/skills/kander-leader) and claude
// (<claude config dir>/skills/kander-leader).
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

// CleanLegacy is the single legacy cleanup entry; only install and doctor call it, through the
// install steps, and report what it did in the doctor report.
// Order: global rules cleanup, ~/.agents/kander/AGENTS.md entry link, flat legacy rules
// migration, pi rules extension cleanup, and bundled kander-leader skill cleanup (with digest
// re-verification and empty directory pruning).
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
	// Plan under the lock, so a concurrent run's changes are seen.
	plan := planLegacyAgentCleanup(paths)
	result.Ran = true
	result.Err = plan.Err
	for _, item := range plan.allItems() {
		if item.Reason != "" && !item.failed {
			result.Kept = append(result.Kept, item)
		}
	}
	// 1. Global rules files first, so a symlink to the previous flat entry is removed as a link
	// before migrateLegacyRules deletes that entry.
	_, changed, applyErr := applyUninstallItems(plan.GlobalItems, io.Discard)
	result.Err = errors.Join(result.Err, applyErr)
	result.Removed = append(result.Removed, changed...)
	result.GlobalRulesChanged = len(changed) > 0
	for _, item := range plan.GlobalItems {
		if item.Action == UninstallEdit && slices.Contains(changed, item.Path) {
			result.Edited = append(result.Edited, item.Path)
		}
	}

	// 2. Old AGENTS.md entry next to KANDER-AGENTS.md.
	if removed := cleanupAgentsEntryLink(paths); removed != "" {
		result.Removed = append(result.Removed, removed)
	}

	// 2b. The startup cleanup marker earlier releases wrote.
	if removed, err := removeCleanupMarker(paths); err != nil {
		result.Err = errors.Join(result.Err, err)
	} else if removed != "" {
		result.Removed = append(result.Removed, removed)
	}

	// 3. Flat legacy rules directory (~/.agents/KANDER-*.md).
	result.LegacyRules = migrateLegacyRules(paths)

	// 4. Retired pi rules extension (released digests only).
	_, extChanged, extErr := applyUninstallItems(plan.ExtensionItems, io.Discard)
	result.Err = errors.Join(result.Err, extErr)
	result.Removed = append(result.Removed, extChanged...)

	// 5. Retired bundled kander-leader skills (re-verify every digest before deleting).
	skillErr := verifySkillItems(plan.SkillItems)
	if skillErr != nil {
		result.Err = errors.Join(result.Err, skillErr)
	} else {
		_, skillChanged, removeErr := applyUninstallItems(plan.SkillItems, io.Discard)
		result.Err = errors.Join(result.Err, removeErr)
		result.Removed = append(result.Removed, skillChanged...)
		if removeErr == nil {
			result.Err = errors.Join(result.Err, removeEmptyDirs(plan.SkillDirs))
		}
	}

	return result
}

// verifySkillItems rechecks every planned skill file against its recorded digest before any
// file of the bundle is deleted, matching applyUninstall.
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

// removeCleanupMarker deletes the marker earlier releases wrote to skip the cleanup at startup.
// It returns the removed path, or "" when there was none.
func removeCleanupMarker(paths config.InstallPaths) (string, error) {
	return removeRuleMetaFile(paths, globalCleanupFileName)
}
