package install

import (
	"cmp"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/dualface/kander/v2/internal/config"
	kfs "github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/rules"
)

// planReferenceRemoval plans dropping the Kander load commands from one global rules file. A
// file left with only blank lines, or a .mdc rule left with only the alwaysApply frontmatter
// Kander wrote, is deleted; an AGENTS.override.md sibling and a symlinked rules file are only
// edited, and a .mdc rule the user changed keeps its other content. A rules file that is a
// symlink to the Kander rules entry, current or previous, is removed as a link.
func planReferenceRemoval(target string, override bool, paths config.InstallPaths) (UninstallItem, bool) {
	keep := func(reason string) (UninstallItem, bool) {
		return UninstallItem{Action: UninstallKeep, Path: target, Reason: reason}, true
	}
	fail := func(err error) (UninstallItem, bool) {
		return UninstallItem{Action: UninstallKeep, Path: target, Reason: err.Error(), failed: true}, true
	}
	info, err := os.Lstat(target)
	if os.IsNotExist(err) {
		return UninstallItem{}, false
	}
	if err != nil {
		return fail(err)
	}
	linked := info.Mode()&os.ModeSymlink != 0
	if linked && linksToRulesEntry(target, paths) {
		// The link itself goes, never its target; it is removed below the resolved directory
		// so the removal does not walk through a symlinked config directory.
		dir, err := filepath.EvalSymlinks(filepath.Dir(target))
		if err != nil {
			return fail(err)
		}
		return UninstallItem{Action: UninstallRemove, Path: filepath.Join(dir, filepath.Base(target))}, true
	}
	format := fileFormatFor(target)
	if key := format.SymlinkRefusal(); linked && key != "" {
		return keep(config.Text(key, target))
	}
	// The write goes to the real path, so a config directory the user keeps behind a symlink
	// is edited in place.
	resolved, err := realRulesPath(target, linked)
	if err != nil {
		return fail(err)
	}
	if info, err := os.Stat(resolved); err != nil {
		return fail(err)
	} else if !info.Mode().IsRegular() {
		return fail(fmt.Errorf("%s", config.Text("menu.cannot_read", target)))
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return fail(err)
	}
	stripped, removed := RemoveRulesReferences(string(data))
	if removed == 0 {
		return UninstallItem{}, false
	}
	rest := strings.TrimSpace(stripped)
	kanderOnly := rest == "" || format.OnlyKander(rest)
	// Deletion never follows a symlink: a file whose directory is reached through one is
	// emptied of the Kander lines instead.
	if kanderOnly && !linked && !override && resolved == filepath.Clean(target) {
		return UninstallItem{Action: UninstallRemove, Path: target}, true
	}
	item := UninstallItem{Action: UninstallEdit, Path: resolved, content: []byte(stripped)}
	if format.Prefix() != "" && !kanderOnly {
		// A rule file Kander created and the user changed afterwards stays without the
		// Kander load command; it is reported as kept.
		item.Reason = config.Text("install.global_rules_file_modified_kept")
	}
	return item, true
}

// linksToRulesEntry reports whether target is a symlink to the Kander rules entry: the current
// one, or the previous global entry, whose link may already dangle.
func linksToRulesEntry(target string, paths config.InstallPaths) bool {
	link, err := os.Readlink(target)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(link) {
		link = filepath.Join(filepath.Dir(target), link)
	}
	link = filepath.Clean(link)
	entries := []string{RulesEntry(paths)}
	if legacy := legacyRulesEntry(paths); legacy != "" {
		entries = append(entries, legacy)
	}
	for _, entry := range entries {
		if link == filepath.Clean(entry) || sameResolved(target, entry) {
			return true
		}
	}
	return false
}

// realRulesPath resolves a rules file to the path without symlinks: the link target for a
// symlinked file, otherwise the file below its resolved directory.
func realRulesPath(target string, linked bool) (string, error) {
	if linked {
		return filepath.EvalSymlinks(target)
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(target))
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, filepath.Base(target)), nil
}

// planPiExtensionRemoval plans deleting the retired global pi rules extension when its
// digest matches a released version; a locally modified copy or a path behind a symlink stays.
func planPiExtensionRemoval(paths config.InstallPaths) (UninstallItem, bool) {
	outcome, err := inspectPiExtension(paths)
	if outcome.Target == "" && err == nil {
		return UninstallItem{}, false
	}
	path := cmp.Or(outcome.Target, "pi")
	if err != nil {
		// Unresolvable config dir (no target yet) blocks marking the cleanup complete; a
		// reparse point or unreadable target stays kept and reported without deleting through it.
		return UninstallItem{Action: UninstallKeep, Path: path, Reason: err.Error(), failed: outcome.Target == ""}, true
	}
	switch outcome.Status {
	case ExtensionReleased:
		return UninstallItem{Action: UninstallRemove, Path: path}, true
	case ExtensionModified:
		return UninstallItem{Action: UninstallKeep, Path: path, Reason: config.Text("install.uninstall_extension_modified")}, true
	default:
		return UninstallItem{}, false
	}
}

// sortDirsDeepestFirst orders directories by descending path-separator depth so a parent is
// only tried after its children are gone.
func sortDirsDeepestFirst(dirs []string) {
	slices.SortStableFunc(dirs, func(a, b string) int {
		return cmp.Compare(strings.Count(b, string(os.PathSeparator)), strings.Count(a, string(os.PathSeparator)))
	})
}

// walkManagedDir walks a non-symlink directory without following symlinks, collecting
// directories for empty-dir pruning and classifying every file entry with classify.
func walkManagedDir(dir string, classify func(path, rel string, entry fs.DirEntry) UninstallItem) ([]UninstallItem, []string) {
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return []UninstallItem{{Action: UninstallKeep, Path: dir, Reason: err.Error()}}, nil
	}
	if info.Mode()&os.ModeSymlink != 0 || kfs.IsReparsePoint(dir) || !info.IsDir() {
		return []UninstallItem{{Action: UninstallKeep, Path: dir, Reason: config.Text("install.target_is_symlink", dir)}}, nil
	}
	var items []UninstallItem
	dirs := []string{dir}
	walkErr := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			items = append(items, UninstallItem{Action: UninstallKeep, Path: path, Reason: err.Error()})
			return nil
		}
		if path == dir {
			return nil
		}
		if entry.IsDir() {
			dirs = append(dirs, path)
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		items = append(items, classify(path, filepath.ToSlash(rel), entry))
		return nil
	})
	if walkErr != nil {
		items = append(items, UninstallItem{Action: UninstallKeep, Path: dir, Reason: walkErr.Error()})
	}
	sortDirsDeepestFirst(dirs)
	return items, dirs
}

// planRulesDirRemoval plans deleting the rule files and state files Kander installs into the
// rules directory; every other entry stays and is reported. Symlinks are never followed.
func planRulesDirRemoval(dir string) ([]UninstallItem, []string) {
	known := map[string]struct{}{stateFileName: {}, startupStateFileName: {}, globalCleanupFileName: {}, globalCleanupLockName: {}}
	for _, name := range rules.Names() {
		known[name] = struct{}{}
	}
	return walkManagedDir(dir, func(path, rel string, entry fs.DirEntry) UninstallItem {
		if _, ok := known[rel]; ok && entry.Type().IsRegular() {
			return UninstallItem{Action: UninstallRemove, Path: path, rules: true}
		}
		return UninstallItem{Action: UninstallKeep, Path: path, Reason: config.Text("install.uninstall_not_kander_file")}
	})
}

// errSkillRemoval marks a failed removal of a bundled skill file, which stops the uninstall so
// the receipt stays and a later run can finish the bundle.
var errSkillRemoval = errors.New("skill removal failed")

// applyUninstallItems edits and removes the planned paths, reporting each to out, and returns
// the number of removed rules directory files, the paths it changed, and every failure joined.
func applyUninstallItems(items []UninstallItem, out io.Writer) (int, []string, error) {
	var failed error
	var changed []string
	removedRules := 0
	for _, item := range items {
		var err error
		switch item.Action {
		case UninstallEdit:
			err = writeUninstallEdit(item)
			if err == nil {
				fmt.Fprintln(out, config.Text("install.uninstall_edited", item.Path))
			}
		case UninstallRemove:
			if item.skillDigest != "" {
				if err = removeSkillFile(item); err != nil {
					// Keep the receipt so a later run can finish this bundle.
					return removedRules, changed, errors.Join(failed, errSkillRemoval, err)
				}
			} else {
				err = removeUninstallFile(item.Path)
			}
			if err == nil && item.rules {
				removedRules++
			} else if err == nil {
				fmt.Fprintln(out, config.Text("install.uninstall_removed", item.Path))
			}
		default:
			continue
		}
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("%s: %w", item.Path, err))
			continue
		}
		changed = append(changed, item.Path)
	}
	return removedRules, changed, failed
}

func writeUninstallEdit(item UninstallItem) error {
	anchor, err := fileAnchor(item.Path)
	if err != nil {
		return err
	}
	observeUninstallWrite(item.Path)
	return kfs.WriteBytesAtomicInherited(anchor, item.Path, item.content, true)
}

func removeUninstallFile(path string) error {
	anchor, err := fileAnchor(path)
	if err != nil {
		return err
	}
	observeUninstallWrite(path)
	_, err = kfs.RemoveNonDirectoryIfExists(anchor, path)
	return err
}

// uninstallWriteObserver sees every path the uninstall file layer is about to change; tests
// record it to prove what uninstall itself writes and deletes.
var uninstallWriteObserver func(path string)

func observeUninstallWrite(path string) {
	if uninstallWriteObserver != nil {
		uninstallWriteObserver(path)
	}
}

// removeEmptyDirs deletes each listed directory that is empty, children first.
func removeEmptyDirs(dirs []string) error {
	var failed error
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) > 0 {
			continue
		}
		anchor, err := fileAnchor(dir)
		if err == nil {
			observeUninstallWrite(dir)
			_, err = kfs.RemoveEmptyDirectoryIfExists(anchor, dir)
		}
		if err != nil {
			failed = joinFailure(failed, dir, err)
		}
	}
	return failed
}

// joinFailure adds the failure of one path to the failures so far.
func joinFailure(failed error, path string, err error) error {
	return errors.Join(failed, fmt.Errorf("%s: %w", path, err))
}

// The global entry is the kander the user runs from PATH. A direct install copies it into the
// global bin directory, which uninstall deletes. Homebrew links it from the Cellar, and WinGet and
// the Microsoft Store install it inside a package: uninstall leaves those to their package manager.
var (
	// uninstallPackaged reports a Microsoft Store (MSIX) install.
	uninstallPackaged = Packaged
	// uninstallExecutable is the running binary.
	uninstallExecutable = os.Executable
	// uninstallVersion runs `<path> version` and returns its first output line.
	uninstallVersion = probeVersionLine
	// removeEntry deletes the global entry without following a link.
	removeEntry = kfs.RemoveNonDirectoryIfExists
	// startDeferredDelete starts a detached helper that deletes path once process pid exited.
	startDeferredDelete = startDeferredDeleteHelper
)

// planBinaryRemoval plans the global entry: deleted when it is a kander binary the installer
// copied, skipped with the package manager's uninstall when Homebrew, WinGet, or the Microsoft
// Store owns it, and kept with the reason otherwise.
func planBinaryRemoval(paths config.InstallPaths) []UninstallItem {
	if uninstallPackaged() {
		exe, _ := uninstallExecutable()
		return []UninstallItem{{Action: UninstallSkip, Path: exe, Reason: config.Text("install.uninstall_binary_msix")}}
	}
	entry := filepath.Join(paths.BinDir, binaryName())
	var items []UninstallItem
	keep := func(reason string) {
		items = append(items, UninstallItem{Action: UninstallKeep, Path: entry, Reason: reason})
	}
	// The Homebrew kander counts wherever its prefix is, also off PATH.
	var brew, brewResolved string
	if found, ok := lookupBrewKander(); ok {
		brew, brewResolved = found.Link, found.Resolved
	}
	info, err := os.Lstat(entry)
	switch {
	case os.IsNotExist(err):
	case err != nil:
		keep(err.Error())
	case info.Mode()&os.ModeSymlink != 0:
		if resolved, err := filepath.EvalSymlinks(entry); err == nil && isBrewManaged(resolved) {
			brew = entry
			brewResolved = resolved
			break
		}
		keep(config.Text("install.uninstall_binary_symlink"))
	case kfs.IsReparsePoint(entry) || !info.Mode().IsRegular():
		keep(config.Text("install.uninstall_binary_symlink"))
	default:
		line, err := uninstallVersion(entry)
		if err != nil || !strings.HasPrefix(line, "kander ") {
			keep(config.Text("install.uninstall_binary_not_kander", strings.TrimSpace(line)))
			break
		}
		items = append(items, UninstallItem{Action: UninstallRemove, Path: entry})
	}
	if brew != "" {
		items = append(items, UninstallItem{Action: UninstallSkip, Path: brew, Reason: config.Text("install.uninstall_binary_brew", BrewFormulaName(brewResolved))})
	}
	if winget, ok := FindWingetKander(); ok {
		items = append(items, UninstallItem{Action: UninstallSkip, Path: winget.Exe, Reason: config.Text("install.uninstall_binary_winget", WingetUninstallCommand(winget.PackageID))})
	}
	return items
}

// removeBinary deletes the global entry. Windows refuses to delete a running executable: the
// entry is then renamed to <name>.old in its directory, and a detached helper deletes that file
// after this process exited. The renamed file is returned as an outcome: removed by the helper,
// or kept with the reason when the helper cannot start (the next install deletes it).
func removeBinary(item UninstallItem, out io.Writer) (*UninstallItem, error) {
	anchor, err := fileAnchor(item.Path)
	if err != nil {
		return nil, err
	}
	observeUninstallWrite(item.Path)
	_, err = removeEntry(anchor, item.Path)
	if err == nil {
		fmt.Fprintln(out, config.Text("install.uninstall_removed", item.Path))
		return nil, nil
	}
	if !asideOnBusy() || !fileIsBusy(err) {
		return nil, err
	}
	aside, renameErr := moveBusyAside(anchor, item.Path, observeUninstallWrite)
	if renameErr != nil {
		return nil, errors.Join(err, renameErr)
	}
	if err := startDeferredDelete(aside, os.Getpid()); err != nil {
		reason := config.Text("install.uninstall_binary_left", item.Path, aside, err)
		fmt.Fprintln(out, reason)
		return &UninstallItem{Action: UninstallKeep, Path: aside, Reason: reason}, nil
	}
	reason := config.Text("install.uninstall_binary_deferred", item.Path, aside)
	fmt.Fprintln(out, reason)
	return &UninstallItem{Action: UninstallRemove, Path: aside, Reason: reason}, nil
}

// startDeferredDeleteHelper starts a hidden, detached PowerShell that waits for process pid to
// exit and then deletes path. The script is passed encoded, so no path needs shell quoting. It
// is used on Windows only, where a running executable cannot be deleted.
func startDeferredDeleteHelper(path string, pid int) error {
	quoted := "'" + strings.ReplaceAll(path, "'", "''") + "'"
	script := "Wait-Process -Id " + strconv.Itoa(pid) + " -ErrorAction SilentlyContinue; " +
		"Remove-Item -LiteralPath " + quoted + " -Force -ErrorAction SilentlyContinue"
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-EncodedCommand", encodePowerShell(script))
	process.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// encodePowerShell encodes a script for -EncodedCommand: base64 of its UTF-16LE bytes.
func encodePowerShell(script string) string {
	units := utf16.Encode([]rune(script))
	data := make([]byte, 0, 2*len(units))
	for _, u := range units {
		data = append(data, byte(u), byte(u>>8))
	}
	return base64.StdEncoding.EncodeToString(data)
}
