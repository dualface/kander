package install

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

// Kander writes no files into agent configuration directories; ~/.agents/kander/ is the only
// global rules location. Earlier releases wrote load commands, reference blocks, symlinks, or
// ~/.cursor/rules/kander.mdc into global agent rules files, an AGENTS.md link next to
// KANDER-AGENTS.md, flat rule files in ~/.agents/, the pi rules extension, and the bundled
// kander-leader skill. CleanLegacy removes all of those in one shared entry point, records the
// finished configuration directories and cleanup version in a marker file below the rules root,
// and serializes concurrent runs with a lock file next to it.
const (
	// globalCleanupFileName records the cleanup version and configuration directories whose
	// legacy artifacts have already been cleaned.
	globalCleanupFileName = "kander-global-cleanup.json"
	// globalCleanupLockName serializes the cleanup between kander processes.
	globalCleanupLockName = "kander-global-cleanup.lock"
	// legacyCleanupVersion bumps whenever new cleanup items are added, so existing markers
	// written by an older release (version 0) trigger one automatic pass for the new items.
	legacyCleanupVersion = 2
)

// globalCleanupState is the content of the marker file.
type globalCleanupState struct {
	Version    int      `json:"version,omitzero"`
	ConfigDirs []string `json:"config_dirs"`
}

// LegacyCleanup is the result of one shared legacy cleanup run.
type LegacyCleanup struct {
	// Ran is false when the cleanup was not attempted: every configuration directory was
	// already recorded at the current cleanup version, or another kander process held the lock.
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
	// Err joins the failures; the marker is not written, so the next run tries again.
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
	ConfigDirs     []string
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
	dirs := map[string]struct{}{}
	for _, agent := range config.ExecutionAgents {
		root, _, err := agentConfigRoot(agent, paths)
		if err != nil {
			plan.GlobalItems = append(plan.GlobalItems, UninstallItem{Action: UninstallKeep, Path: agent, Reason: err.Error(), failed: true})
			continue
		}
		if root == "" {
			continue
		}
		dirs[configDirKey(root)] = struct{}{}
		target, err := GlobalRulesTarget(agent, paths)
		if err != nil {
			plan.GlobalItems = append(plan.GlobalItems, UninstallItem{Action: UninstallKeep, Path: agent, Reason: err.Error(), failed: true})
			continue
		}
		if target == "" {
			continue
		}
		files := []struct {
			path     string
			override bool
		}{{target, false}}
		if override := rulesOverrideTarget(target); override != "" {
			files = append(files, struct {
				path     string
				override bool
			}{override, true})
		}
		for _, file := range files {
			item, ok := planReferenceRemoval(file.path, file.override, paths)
			if !ok {
				continue
			}
			key := item.Path
			if item.Action != UninstallRemove {
				key = rulesFileKey(item.Path)
			}
			if _, done := seen[key]; done {
				continue
			}
			seen[key] = struct{}{}
			plan.GlobalItems = append(plan.GlobalItems, item)
		}
	}
	for dir := range dirs {
		plan.ConfigDirs = append(plan.ConfigDirs, dir)
	}
	slices.Sort(plan.ConfigDirs)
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

// configDirKey normalizes a configuration directory for the marker: its path with symlinks
// resolved when it exists, otherwise the cleaned path.
func configDirKey(dir string) string {
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		return resolved
	}
	return filepath.Clean(dir)
}

// AutoCleanLegacy is the shared cleanup every kander command runs first: it skips when the
// marker already records every configuration directory at the current cleanup version, so it
// acts once per directory per cleanup version. It never asks a question and never fails the command.
func AutoCleanLegacy(paths config.InstallPaths) LegacyCleanup {
	if testing.Testing() && !autoCleanInjected.Load() {
		// A test of another package that runs a command must never touch the real home.
		return LegacyCleanup{}
	}
	// Without the rules root, the cleanup runs only when there is something to remove: an
	// earlier release may have installed the flat layout (~/.agents/KANDER-AGENTS.md),
	// written global rules references, or installed the pi extension or leader skill, while
	// a home Kander never used gets no marker or lock.
	if info, err := os.Lstat(paths.RulesDir); (err != nil || !info.IsDir()) && !planRemovesContent(planLegacyAgentCleanup(paths)) {
		return LegacyCleanup{}
	}
	return CleanLegacy(paths, false)
}

// planRemovesContent reports whether the plan edits or removes any file.
func planRemovesContent(plan legacyCleanupPlan) bool {
	return slices.ContainsFunc(plan.allItems(), func(item UninstallItem) bool {
		return item.Action == UninstallEdit || item.Action == UninstallRemove
	})
}

// autoCleanInjected lets a test of the automatic cleanup run it; every other test skips it.
var autoCleanInjected atomic.Bool

// CleanLegacy is the single legacy cleanup entry shared by install, doctor, version refresh,
// and startup auto-cleanup. When force is true it runs regardless of the marker; when false
// it skips if every current configuration directory is already recorded at legacyCleanupVersion.
// Order: global rules cleanup, ~/.agents/kander/AGENTS.md entry link, flat legacy rules
// migration, pi rules extension cleanup, and bundled kander-leader skill cleanup (with digest
// re-verification and empty directory pruning).
func CleanLegacy(paths config.InstallPaths, force bool) LegacyCleanup {
	var result LegacyCleanup
	plan := planLegacyAgentCleanup(paths)
	if !force && plan.Err == nil && globalCleanupRecorded(paths, plan.ConfigDirs) {
		return result
	}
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
	// Another process may have finished between the first plan and the lock: plan again.
	plan = planLegacyAgentCleanup(paths)
	if !force && plan.Err == nil && globalCleanupRecorded(paths, plan.ConfigDirs) {
		return result
	}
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

	if result.Err != nil {
		return result
	}
	if err := recordGlobalCleanup(paths, plan.ConfigDirs); err != nil {
		result.Err = err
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

// GlobalCleanupPath is the marker file the legacy cleanup writes.
func GlobalCleanupPath(paths config.InstallPaths) string {
	return filepath.Join(paths.RulesDir, globalCleanupFileName)
}

// globalCleanupRecorded reports whether the marker records every directory of dirs at the
// current cleanup version.
func globalCleanupRecorded(paths config.InstallPaths, dirs []string) bool {
	state, err := loadGlobalCleanup(paths)
	if err != nil || state.Version < legacyCleanupVersion {
		return false
	}
	for _, dir := range dirs {
		if !slices.Contains(state.ConfigDirs, dir) {
			return false
		}
	}
	return true
}

func loadGlobalCleanup(paths config.InstallPaths) (globalCleanupState, error) {
	var state globalCleanupState
	path := filepath.Join(paths.RulesDir, globalCleanupFileName)
	anchor, err := fileAnchor(path)
	if err != nil {
		return state, err
	}
	data, ok, err := fs.ReadRegularFileIfExists(anchor, path)
	if err != nil || !ok {
		return state, err
	}
	if err := json.Unmarshal(data, &state); err != nil {
		// A damaged marker only means the cleanup runs again.
		return globalCleanupState{}, nil
	}
	return state, nil
}

// recordGlobalCleanup adds dirs to the marker at legacyCleanupVersion. When upgrading from an
// older marker version, previously recorded directories are reset so switching back to another
// environment runs the new cleanup items there once as well.
func recordGlobalCleanup(paths config.InstallPaths, dirs []string) error {
	state, err := loadGlobalCleanup(paths)
	if err != nil {
		return err
	}
	if state.Version < legacyCleanupVersion {
		state.ConfigDirs = nil
	}
	state.Version = legacyCleanupVersion
	for _, dir := range dirs {
		if !slices.Contains(state.ConfigDirs, dir) {
			state.ConfigDirs = append(state.ConfigDirs, dir)
		}
	}
	slices.Sort(state.ConfigDirs)
	payload, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(paths.RulesDir, globalCleanupFileName)
	anchor, err := fileAnchor(path)
	if err != nil {
		return err
	}
	return fs.WriteBytesAtomicInherited(anchor, path, append(payload, '\n'), true)
}

// LegacyCleanupNotices renders the outcome of a legacy cleanup as notice lines, one code each:
// what was removed (with the follow-up kander init), what was kept and why, and what failed.
// A cleanup that did nothing renders nothing.
func LegacyCleanupNotices(result LegacyCleanup) []LegacyCleanupNotice {
	var out []LegacyCleanupNotice
	if result.Changed() {
		out = append(out, LegacyCleanupNotice{Code: NoticeGlobalRulesCleaned, Text: config.Text("install.global_rules_cleaned", joinLines(result.Removed))})
	}
	for _, item := range result.Kept {
		out = append(out, LegacyCleanupNotice{Code: NoticeGlobalRulesKept, Text: config.Text("install.global_rules_kept", item.Path, item.Reason)})
	}
	if result.Err != nil {
		out = append(out, LegacyCleanupNotice{Code: NoticeGlobalRulesCleanupFailed, Text: config.Text("install.global_rules_cleanup_failed", result.Err.Error())})
	}
	return out
}

// LegacyCleanupNotice is one line of the cleanup outcome with its --json notice code.
type LegacyCleanupNotice struct {
	Code string
	Text string
}

// Notice codes of the legacy agent-directory cleanup.
const (
	NoticeGlobalRulesCleaned       = "global_rules_cleaned"
	NoticeGlobalRulesKept          = "global_rules_kept"
	NoticeGlobalRulesCleanupFailed = "global_rules_cleanup_failed"
)

func joinLines(paths []string) string {
	return strings.Join(paths, ", ")
}
