package install

import (
	"cmp"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"

	"github.com/dualface/kander/v2/internal/config"
	kfs "github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/rulespack"
	"github.com/dualface/kander/v2/rules"
)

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
	if kanderOnly && !linked && !override && resolved == filepath.Clean(target) {
		return UninstallItem{Action: UninstallRemove, Path: target}, true
	}
	item := UninstallItem{Action: UninstallEdit, Path: resolved, content: []byte(stripped)}
	if format.Prefix() != "" && !kanderOnly {
		item.Reason = config.Text("install.global_rules_file_modified_kept")
	}
	return item, true
}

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
		if link == filepath.Clean(entry) || sameResolvedFile(target, entry) {
			return true
		}
	}
	return false
}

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

func planPiExtensionRemoval(paths config.InstallPaths) (UninstallItem, bool) {
	outcome, err := inspectPiExtension(paths)
	if outcome.Target == "" && err == nil {
		return UninstallItem{}, false
	}
	path := cmp.Or(outcome.Target, "pi")
	if err != nil {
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

func sortDirsDeepestFirst(dirs []string) {
	slices.SortStableFunc(dirs, func(a, b string) int {
		return cmp.Compare(strings.Count(b, string(os.PathSeparator)), strings.Count(a, string(os.PathSeparator)))
	})
}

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

func planRulesDirRemoval(dir string) ([]UninstallItem, []string) {
	known := map[string]struct{}{
		stateFileName:             {},
		rulespack.VersionFileName: {},
		rulesLockFileName:         {},
		startupStateFileName:      {},
		globalCleanupFileName:     {},
		globalCleanupLockName:     {},
	}
	for _, name := range rules.Names() {
		known[name] = struct{}{}
	}
	retired := map[string]struct{}{}
	for _, name := range retiredRuleNames {
		retired[name] = struct{}{}
	}
	state, _ := loadRulesState(config.InstallPaths{RulesDir: dir})
	versionFiles := loadRawVersionFileNames(dir)
	return walkManagedDir(dir, func(path, rel string, entry fs.DirEntry) UninstallItem {
		if _, ok := known[rel]; ok && entry.Type().IsRegular() {
			return UninstallItem{Action: UninstallRemove, Path: path, rules: true}
		}
		if _, ok := retired[rel]; ok && entry.Type().IsRegular() && !kfs.IsReparsePoint(path) {
			if data, exists, err := readAnchoredIfExists(path); err == nil && exists {
				got := fileHash(data)
				if stamped, managed := state.Files[rel]; (managed && got == stamped) || (!managed && isPreviousOfficial(rel, got)) {
					return UninstallItem{Action: UninstallRemove, Path: path, rules: true, verifiedDigest: got}
				}
			}
		}
		if entry.Type().IsRegular() && !kfs.IsReparsePoint(path) {
			_, inVersion := versionFiles[rel]
			_, inState := state.Files[rel]
			_, inPending := state.Pending[rel]
			if inVersion || inState || inPending {
				if data, exists, err := readAnchoredIfExists(path); err == nil && exists {
					got := fileHash(data)
					if (inVersion && versionFiles[rel] == got) || (inState && state.Files[rel] == got) || (inPending && state.Pending[rel] == got) {
						return UninstallItem{Action: UninstallRemove, Path: path, rules: true, verifiedDigest: got}
					}
				}
			}
		}
		return UninstallItem{Action: UninstallKeep, Path: path, Reason: config.Text("install.uninstall_not_kander_file")}
	})
}

var errSkillRemoval = errors.New("skill removal failed")

type verifiedRemovalOutcome int

const (
	verifiedRemovalMissing verifiedRemovalOutcome = iota
	verifiedRemovalRemoved
	verifiedRemovalKept
)

type uninstallApplyResult struct {
	removedRules int
	changed      []string
	kept         []UninstallItem
}

func applyUninstallItems(items []UninstallItem, out io.Writer) (uninstallApplyResult, error) {
	var failed error
	var result uninstallApplyResult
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
					return result, errors.Join(failed, errSkillRemoval, err)
				}
			} else if item.verifiedDigest != "" {
				var outcome verifiedRemovalOutcome
				outcome, err = removeVerifiedRuleFile(item)
				if err == nil {
					switch outcome {
					case verifiedRemovalMissing:
						continue
					case verifiedRemovalKept:
						result.kept = append(result.kept, UninstallItem{
							Action: UninstallKeep,
							Path:   item.Path,
							Reason: config.Text("install.uninstall_not_kander_file"),
						})
						continue
					}
				}
			} else {
				var removed bool
				removed, err = removeUninstallFile(item.Path)
				if err == nil && !removed {
					continue
				}
			}
			if err == nil && item.rules {
				result.removedRules++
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
		result.changed = append(result.changed, item.Path)
	}
	return result, failed
}

func writeUninstallEdit(item UninstallItem) error {
	observeUninstallWrite(item.Path)
	return writeAnchored(item.Path, item.content, true)
}

func removeUninstallFile(path string) (bool, error) {
	observeUninstallWrite(path)
	return removeAnchored(path)
}

func removeVerifiedRuleFile(item UninstallItem) (verifiedRemovalOutcome, error) {
	info, err := os.Lstat(item.Path)
	if os.IsNotExist(err) {
		return verifiedRemovalMissing, nil
	}
	if err != nil {
		return verifiedRemovalMissing, err
	}
	if !info.Mode().IsRegular() || kfs.IsReparsePoint(item.Path) {
		return verifiedRemovalKept, nil
	}
	data, exists, err := readAnchoredIfExists(item.Path)
	if err != nil {
		return verifiedRemovalMissing, err
	}
	if !exists {
		return verifiedRemovalMissing, nil
	}
	if fileHash(data) != item.verifiedDigest {
		return verifiedRemovalKept, nil
	}
	observeUninstallWrite(item.Path)
	removed, err := removeAnchored(item.Path)
	if err != nil {
		return verifiedRemovalMissing, err
	}
	if !removed {
		return verifiedRemovalMissing, nil
	}
	return verifiedRemovalRemoved, nil
}

var uninstallWriteObserver func(path string)

func observeUninstallWrite(path string) {
	if uninstallWriteObserver != nil {
		uninstallWriteObserver(path)
	}
}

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

func joinFailure(failed error, path string, err error) error {
	return errors.Join(failed, fmt.Errorf("%s: %w", path, err))
}

var (
	uninstallPackaged   = Packaged
	uninstallExecutable = os.Executable
	uninstallVersion    = probeVersionLine
	removeEntry         = kfs.RemoveNonDirectoryIfExists
	startDeferredDelete = startDeferredDeleteHelper
)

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
		if item, ok := planUpdateLockRemoval(filepath.Join(paths.BinDir, updateLockName)); ok {
			items = append(items, item)
		}
	}
	if brew != "" {
		items = append(items, UninstallItem{Action: UninstallSkip, Path: brew, Reason: config.Text("install.uninstall_binary_brew", BrewFormulaName(brewResolved))})
	}
	if winget, ok := FindWingetKander(); ok {
		items = append(items, UninstallItem{Action: UninstallSkip, Path: winget.Exe, Reason: config.Text("install.uninstall_binary_winget", WingetUninstallCommand(winget.PackageID))})
	}
	return items
}

func planUpdateLockRemoval(path string) (UninstallItem, bool) {
	keep := func(err error) (UninstallItem, bool) {
		return UninstallItem{Action: UninstallKeep, Path: path, Reason: err.Error()}, true
	}
	anchor, err := fileAnchor(path)
	if err != nil {
		return keep(err)
	}
	file, err := kfs.OpenSharedRegularFileIfExists(anchor, path)
	if err != nil {
		return keep(err)
	}
	if file == nil {
		return UninstallItem{}, false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return keep(err)
	}
	if info.Size() != 0 {
		return keep(errors.New(config.Text("install.uninstall_not_kander_file")))
	}
	return UninstallItem{Action: UninstallRemove, Path: path, updateLock: info}, true
}

func (item UninstallItem) checkUpdateLock(info os.FileInfo, err error) error {
	if err != nil {
		return err
	}
	if info.Size() != 0 || !os.SameFile(info, item.updateLock) {
		return fmt.Errorf("%s: %s", item.Path, config.Text("install.uninstall_not_kander_file"))
	}
	return nil
}

func holdUninstallUpdateLock(items []UninstallItem) (func(), error) {
	for _, item := range items {
		if item.updateLock == nil {
			continue
		}
		anchor, err := fileAnchor(item.Path)
		if err != nil {
			return nil, err
		}
		open := kfs.OpenExistingLockFile
		if runtime.GOOS == "windows" {
			open = kfs.OpenRegularFileIfExists
		}
		file, err := open(anchor, item.Path)
		if kfs.IsSharingViolation(err) {
			return nil, errors.New(config.Text("gc.client_locked", item.Path))
		}
		if err != nil || file == nil {
			return nil, err
		}
		lock, taken, err := kfs.TryLockExclusive(file)
		if err != nil || !taken {
			file.Close()
			if err == nil {
				err = errors.New(config.Text("gc.client_locked", item.Path))
			}
			return nil, err
		}
		release := sync.OnceFunc(func() {
			lock.Unlock()
			file.Close()
		})
		if err := item.checkUpdateLock(file.Stat()); err != nil {
			release()
			return nil, err
		}
		return release, nil
	}
	return nil, nil
}

func removeUpdateLock(item UninstallItem, release func(), out io.Writer) error {
	anchor, err := fileAnchor(item.Path)
	if err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		release()
	}
	if err := item.checkUpdateLock(os.Lstat(item.Path)); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	observeUninstallWrite(item.Path)
	removed, err := kfs.RemoveRegularFileIfExists(anchor, item.Path)
	if err == nil && removed {
		fmt.Fprintln(out, config.Text("install.uninstall_removed", item.Path))
	}
	return err
}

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

func startDeferredDeleteHelper(path string, pid int) error {
	quoted := "'" + strings.ReplaceAll(path, "'", "''") + "'"
	script := "Wait-Process -Id " + strconv.Itoa(pid) + " -ErrorAction SilentlyContinue; " +
		"Remove-Item -LiteralPath " + quoted + " -Force -ErrorAction SilentlyContinue"
	cmd := process.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-EncodedCommand", encodePowerShell(script))
	process.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func encodePowerShell(script string) string {
	units := utf16.Encode([]rune(script))
	data := make([]byte, 0, 2*len(units))
	for _, u := range units {
		data = append(data, byte(u), byte(u>>8))
	}
	return base64.StdEncoding.EncodeToString(data)
}
