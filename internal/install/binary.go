package install

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

// ErrNoGlobalEntry reports a host without a global kander: kander install has not run.
var ErrNoGlobalEntry = errors.New("no global kander entry")

// GlobalEntry returns the global entry: the kander a service definition and the background
// worker start. A Homebrew kander wins wherever PATH puts it (FindBrewKander), so another
// binary earlier on PATH never becomes the entry; otherwise it is the entry the installer
// copied. A Homebrew entry is the link in the Homebrew bin directory, never its Cellar target, so
// the definition still names the current version after an upgrade. A WinGet kander comes next:
// WinGet replaces its package executable in place, so that path names the current version too.
// The caller refuses a Microsoft Store install before: its executable lives in a versioned
// package directory.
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

// RunningFromGlobalEntry reports whether the running binary is the global entry: both resolve
// to the same file, so a Homebrew bin link to the running Cellar binary counts. A Microsoft
// Store install always counts: its package executable is the only entry it has.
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

// Request is a complete, non-interactive binary installation request.
type Request struct {
	Source       string
	DeleteLegacy bool
	// CopyBinary opts into the binary copy into the global bin directory.
	CopyBinary bool
}

// Result records what Perform wrote.
type Result struct {
	Paths         config.InstallPaths
	DestBinary    string
	RunBinary     string
	Copied        bool
	Legacy        []string
	LegacyRemoved bool
	// StaleRemoved lists the rename-aside copies removed after the copy.
	StaleRemoved []string
}

// Perform copies the binary into the global bin directory when requested and removes the
// legacy entries. RunBinary is the entry used afterward. Everything else an installation
// writes (the rules, the configuration, the legacy cleanup, the services, the host record) is
// the work of the install steps kander install runs after Perform, which doctor and the
// version refresh share.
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
	anchor, err := fileAnchor(path)
	if err != nil {
		return nil, err
	}
	return fs.ReadRegularFile(anchor, path)
}

var (
	writeExec   = fs.WriteExecutableAtomicInherited
	fileIsBusy  = fs.IsBusyFile
	asideOnBusy = windowsBusyAside
)

func windowsBusyAside() bool {
	return runtime.GOOS == "windows"
}

// moveBusyAside renames a busy Windows executable to <path>.old after clearing
// any stale rename-aside copy.
func moveBusyAside(anchor, path string, observe func(string)) (string, error) {
	aside := path + ".old"
	if observe != nil {
		observe(aside)
	}
	_, _ = fs.RemoveNonDirectoryIfExists(anchor, aside)
	if err := fs.Rename(anchor, path, aside); err != nil {
		return "", err
	}
	return aside, nil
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
		if restoreErr := fs.Rename(anchor, aside, dest); restoreErr != nil {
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

// CleanupStaleBinary removes leftover Windows rename-aside component copies.
func CleanupStaleBinary(paths config.InstallPaths) []string {
	if runtime.GOOS != "windows" {
		return nil
	}
	var removed []string
	for _, name := range []string{binaryName(), componentBinaryName("kander-server")} {
		aside := filepath.Join(paths.BinDir, name+".old")
		anchor, err := fileAnchor(aside)
		if err != nil {
			continue
		}
		if gone, _ := fs.RemoveNonDirectoryIfExists(anchor, aside); gone {
			removed = append(removed, aside)
		}
	}
	return removed
}

// componentBinaryName also names obsolete binaries removed by uninstall.
func componentBinaryName(component string) string {
	if runtime.GOOS == "windows" {
		return component + ".exe"
	}
	return component
}

type copyConfirm func(check pathCheck, dest string) (bool, error)

var confirmCopy copyConfirm = runCopyYesNo

// startupInteractive gates the startup copy prompt on a terminal; tests replace it.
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

// offerCopy reports whether kander install should copy the running binary to
// the global entry. PATH identity match skips the copy; otherwise it copies
// without asking. A Microsoft Store install never copies: its execution alias
// is already on PATH and a copy would leave the Store's update channel. A host
// with a Homebrew kander never copies either: the Homebrew kander is the global
// entry, wherever PATH puts it, and neither does a host with a WinGet kander, for the same
// reason.
func offerCopy() bool {
	return !Packaged() && !homebrewInstalled() && !wingetInstalled() && !inspectPath("").Matches
}

// InstallRequest is the binary installation kander install performs: the copy when the running
// binary is not the PATH entry, and the removal of legacy entries.
func InstallRequest() Request {
	return Request{CopyBinary: offerCopy(), DeleteLegacy: true}
}

// WarnPath warns when current is not the first kander on PATH.
func WarnPath(current string) {
	warnPath(current)
}

func warnPath(current string) {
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

// CheckStartupCopy offers a binary-only install before the board opens when a
// scope config already exists. handled means the caller must return code (after
// a handoff, cancellation, or error). Missing-config bare launches skip this
// prompt and open the board options panel after doctor; post-install startup
// also skips it so declining or copying cannot cause a prompt loop in one launch.
// A Microsoft Store install and a host with a Homebrew or WinGet kander skip it
// as well; see offerCopy.
func CheckStartupCopy() (handled bool, code int) {
	if Packaged() || os.Getenv(EnvSkipInstall) != "" || startupInteractive() != nil || inSourceTree() || homebrewInstalled() || wingetInstalled() {
		return false, 0
	}
	entry, err := lookupExecutable()
	if err != nil {
		fmt.Fprintln(os.Stderr, config.Text("install.path_unknown", err.Error()))
		return false, 0
	}
	// A binary left in a retired project install (.kander/bin/) is not offered as the global
	// copy: it may be older than the global one, and the migration notice points at doctor.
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
	source, err := resolveSource("", true)
	if err == nil {
		err = rejectDest(dest)
		if err == nil {
			err = fs.EnsureInheritedDirectoryPath(paths.BinDir)
		}
		if err == nil {
			_, err = installBinary(source, dest)
		}
		if err == nil {
			CleanupStaleBinary(paths)
			warnPath(dest)
			err = launchInstalled(dest, config.ResolveLanguage())
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, config.Text("install.copy_failed", err.Error()))
		return true, 1
	}
	return true, 0
}
