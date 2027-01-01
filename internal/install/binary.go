package install

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

var ErrNoGlobalEntry = errors.New("no global kander entry")

func GlobalEntry() (string, error) {
	if brew, ok := lookupBrewKander(); ok {
		return brew.Link, nil
	}
	if winget, ok := FindWingetKander(); ok {
		return winget.Exe, nil
	}
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		return "", err
	}
	direct := filepath.Join(paths.BinDir, binaryName())
	if first, err := firstPathBinary(os.Getenv("PATH"), pathNames()); err == nil && first != "" && sameFile(first, direct) {
		return direct, nil
	}
	if info, err := os.Lstat(direct); err == nil && info.Mode().IsRegular() {
		return direct, nil
	}
	return "", errors.Join(ErrNoGlobalEntry, errors.New(config.Text("service.no_global_entry", direct)))
}

func RunningFromGlobalEntry() (bool, error) {
	if Packaged() {
		return true, nil
	}
	running, err := lookupExecutable()
	if err != nil {
		return false, err
	}
	entry, err := GlobalEntry()
	if errors.Is(err, ErrNoGlobalEntry) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return sameResolvedFile(running, entry), nil
}

type Request struct {
	Source       string
	DeleteLegacy bool
	CopyBinary   bool
}

type Result struct {
	Paths         config.InstallPaths
	DestBinary    string
	RunBinary     string
	Copied        bool
	Legacy        []string
	LegacyRemoved bool
	StaleRemoved  []string
}

func Perform(req Request) (Result, error) {
	var result Result
	copyBinary := req.CopyBinary
	source, err := resolveSource(req.Source, copyBinary)
	if err != nil {
		return result, err
	}
	result.RunBinary = source
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		return result, err
	}
	result.Paths = paths
	dest := filepath.Join(paths.BinDir, binaryName())
	if copyBinary {
		result.DestBinary = dest
		if err := rejectDest(dest); err != nil {
			return result, err
		}
	}
	legacy, err := scanLegacy(paths.BinDir)
	if err != nil {
		return result, err
	}
	result.Legacy = legacy
	dirs := []string{paths.ShareDir}
	if copyBinary {
		dirs = append([]string{paths.BinDir}, dirs...)
	}
	for _, dir := range dirs {
		if err := fs.EnsureInheritedDirectoryPath(dir); err != nil {
			return result, err
		}
	}
	if copyBinary {
		result.Copied, err = installBinary(source, dest)
		if err != nil {
			return result, fmt.Errorf("%s", config.Text("install.failed_to_write_binary", err.Error()))
		}
		result.RunBinary = dest
	}
	if req.DeleteLegacy && len(result.Legacy) > 0 {
		if !destIsExecutable(result.RunBinary) {
			return result, fmt.Errorf("%s", config.Text("install.new_entry_not_executable", result.RunBinary))
		}
		if err := removeLegacy(paths.BinDir, result.Legacy); err != nil {
			return result, err
		}
		result.LegacyRemoved = true
	}
	if copyBinary {
		result.StaleRemoved = CleanupStaleBinary(paths)
	}
	return result, nil
}

func installBinary(source, dest string) (bool, error) {
	if sameFile(source, dest) {
		return false, nil
	}
	data, err := readSource(source)
	if err != nil {
		return false, err
	}
	if err := writeBinary(dest, data); err != nil {
		return false, err
	}
	return true, nil
}

func readSource(path string) ([]byte, error) {
	if err := rejectSource(path); err != nil {
		return nil, err
	}
	return readAnchored(path)
}

const maxBusyAsideAttempts = 16

var (
	writeExec       = fs.WriteExecutableAtomicInherited
	fileIsBusy      = fs.IsBusyFile
	asideOnBusy     = windowsBusyAside
	removeAside     = fs.RemoveNonDirectoryIfExists
	renameAnchored  = fs.Rename
	removeStaleFile = fs.RemoveRegularFileIfExists
	busyAsideSeq    atomic.Uint64
)

func windowsBusyAside() bool {
	return runtime.GOOS == "windows"
}

func moveBusyAside(anchor, path string, observe func(string)) (string, error) {
	primary := path + ".old"
	if observe != nil {
		observe(primary)
	}
	_, removeErr := removeAside(anchor, primary)
	renameErr := renameAnchored(anchor, path, primary)
	if renameErr == nil {
		return primary, nil
	}
	if !fileIsBusy(removeErr) && !fileIsBusy(renameErr) && !errors.Is(renameErr, os.ErrExist) {
		return "", renameErr
	}
	pid := os.Getpid()
	var lastErr error
	for range maxBusyAsideAttempts {
		candidate := fmt.Sprintf("%s.old.%d-%d", path, pid, busyAsideSeq.Add(1))
		err := renameAnchored(anchor, path, candidate)
		if err == nil {
			if observe != nil {
				observe(candidate)
			}
			return candidate, nil
		}
		lastErr = err
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return "", lastErr
}

func writeBinary(dest string, data []byte) error {
	anchor, err := fileAnchor(dest)
	if err != nil {
		return err
	}
	CleanupStaleBinary(config.InstallPaths{BinDir: filepath.Dir(dest)})
	err = writeExec(anchor, dest, data, true)
	if err == nil {
		return nil
	}
	if !asideOnBusy() || !fileIsBusy(err) {
		return err
	}
	aside, renameErr := moveBusyAside(anchor, dest, nil)
	if renameErr != nil {
		return err
	}
	if writeErr := writeExec(anchor, dest, data, false); writeErr != nil {
		if restoreErr := renameAnchored(anchor, aside, dest); restoreErr != nil {
			return fmt.Errorf("write replacement: %w; restore original: %v", writeErr, restoreErr)
		}
		return writeErr
	}
	return nil
}

func legacyNames() []string {
	if runtime.GOOS == "windows" {
		return []string{
			"onevoke", "onevoke.exe", "onevoke.cmd",
			"kanban", "kanban.exe", "kanban.cmd",
			"onevoke-review", "onevoke-review.exe", "onevoke-review.cmd",
			"onevoke-review.sh",
		}
	}
	return []string{"onevoke", "kanban", "onevoke-review.sh", "onevoke-review"}
}

func scanLegacy(binDir string) ([]string, error) {
	var found []string
	for _, name := range legacyNames() {
		target := filepath.Join(binDir, name)
		_, lerr := os.Lstat(target)
		if lerr != nil {
			if os.IsNotExist(lerr) {
				continue
			}
			return nil, lerr
		}
		if st, err := os.Stat(target); err == nil && st.IsDir() {
			return nil, fmt.Errorf("%s", config.Text("install.legacy_is_directory", target))
		}
		found = append(found, name)
	}
	return found, nil
}

func removeLegacy(binDir string, names []string) error {
	anchor, err := fileAnchor(binDir)
	if err != nil {
		return err
	}
	for _, name := range names {
		if _, err := fs.RemoveNonDirectoryIfExists(anchor, filepath.Join(binDir, name)); err != nil {
			return err
		}
	}
	return nil
}

func destIsExecutable(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode()&0o111 != 0
}

func CleanupStaleBinary(paths config.InstallPaths) []string {
	if runtime.GOOS != "windows" {
		return nil
	}
	return cleanupStaleBinaryInDir(paths.BinDir, []string{binaryName(), componentBinaryName("kander-server")})
}

func isStaleBinaryName(entryName string, names []string) bool {
	for _, name := range names {
		old := name + ".old"
		prefix := old + "."
		if entryName == old || strings.HasPrefix(entryName, prefix) {
			return true
		}
		if runtime.GOOS == "windows" {
			if strings.EqualFold(entryName, old) {
				return true
			}
			if len(entryName) >= len(prefix) && strings.EqualFold(entryName[:len(prefix)], prefix) {
				return true
			}
		}
	}
	return false
}

func cleanupStaleBinaryInDir(binDir string, names []string) []string {
	if binDir == "" {
		return nil
	}
	anchor, err := fileAnchor(binDir)
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir(binDir)
	if err != nil {
		return nil
	}
	var removed []string
	for _, entry := range entries {
		name := entry.Name()
		if !isStaleBinaryName(name, names) {
			continue
		}
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		full := filepath.Join(binDir, name)
		if fs.IsReparsePoint(full) {
			continue
		}
		if gone, err := removeStaleFile(anchor, full); err == nil && gone {
			removed = append(removed, full)
		}
	}
	return removed
}

func componentBinaryName(component string) string {
	if runtime.GOOS == "windows" {
		return component + ".exe"
	}
	return component
}

type copyConfirm func(check pathCheck, dest string) (bool, error)

var confirmCopy copyConfirm = runCopyYesNo

var startupInteractive = RequireInteractive

var (
	copyPromptIn  io.Reader = os.Stdin
	copyPromptOut io.Writer = os.Stderr
)

func copyDescription(check pathCheck, dest string) string {
	description := config.Text("install.copy_current", check.Current)
	if check.Err != nil {
		description += "\n" + config.Text("install.path_unknown", check.Err.Error())
	} else if check.Found == "" {
		description += "\n" + config.Text("install.path_missing")
	} else {
		description += "\n" + config.Text("install.path_conflict", check.Found)
	}
	return description + "\n" + config.Text("install.copy_destination", dest)
}

func runCopyYesNo(check pathCheck, dest string) (bool, error) {
	fmt.Fprintln(copyPromptOut, config.Text("install.copy_question"))
	fmt.Fprintln(copyPromptOut, copyDescription(check, dest))
	return readYesNo(copyPromptIn, copyPromptOut, config.Text("install.copy_yn"))
}

func offerCopy() bool {
	return !Packaged() && !homebrewInstalled() && !wingetInstalled() && !inspectPath("").Matches
}

func InstallRequest() Request {
	return Request{CopyBinary: offerCopy(), DeleteLegacy: true}
}

func WarnPath(current string) {
	check := inspectPath(current)
	if check.Matches {
		return
	}
	fmt.Fprintln(os.Stderr, config.Text("install.path_adjust", filepath.Dir(current)))
	if check.Found != "" {
		fmt.Fprintln(os.Stderr, config.Text("install.path_conflict", check.Found))
	}
	if check.Err != nil {
		fmt.Fprintln(os.Stderr, config.Text("install.path_unknown", check.Err.Error()))
	}
}

func CheckStartupCopy() (handled bool, code int) {
	if Packaged() || os.Getenv(EnvSkipInstall) != "" || startupInteractive() != nil || inSourceTree() || homebrewInstalled() || wingetInstalled() {
		return false, 0
	}
	entry, err := lookupExecutable()
	if err != nil {
		fmt.Fprintln(os.Stderr, config.Text("install.path_unknown", err.Error()))
		return false, 0
	}
	if _, legacy := config.LegacyProjectInstallRootOf(entry); legacy {
		return false, 0
	}
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return true, 1
	}
	return copyForStartup(paths)
}

func copyForStartup(paths config.InstallPaths) (bool, int) {
	check := inspectPath("")
	if check.Matches {
		return false, 0
	}
	dest := filepath.Join(paths.BinDir, binaryName())
	copy, err := confirmCopy(check, dest)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return true, 1
	}
	if !copy {
		return false, 0
	}
	copyErr := func() error {
		source, err := resolveSource("", true)
		if err != nil {
			return err
		}
		if err := rejectDest(dest); err != nil {
			return err
		}
		if err := fs.EnsureInheritedDirectoryPath(paths.BinDir); err != nil {
			return err
		}
		if _, err := installBinary(source, dest); err != nil {
			return err
		}
		CleanupStaleBinary(paths)
		WarnPath(dest)
		return launchCopied(dest, config.ResolveLanguage())
	}()
	if copyErr != nil {
		fmt.Fprintln(os.Stderr, config.Text("install.copy_failed", copyErr.Error()))
		return true, 1
	}
	return true, 0
}
