// Package install initializes rules and agent integrations and runs the
// first-run wizard. kander install copies the global binary and deletes
// legacy entries when PATH identity does not match. Bare kander asks a
// stderr Y/N question (default no) for the same copy before the board opens.
// A Microsoft Store install (see Packaged) skips both copies.
package install

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

// EnvSkipInstall skips the optional PATH binary-copy prompt when a scope
// config already exists. Missing-config bare launches never offer that prompt;
// the interactive wizard is reached only through `kander install`.
const EnvSkipInstall = "KANDER_SKIP_INSTALL"

// startupStateFileName is the file in which earlier releases recorded the binary version that
// passed the startup doctor gate of bare kander. host.json records the version now; the version
// refresh removes this file, and uninstall removes a leftover one.
const startupStateFileName = "kander-startup-state.json"

var lookupExecutable = os.Executable

// packaged reports MSIX package identity; tests replace it to exercise the
// Microsoft Store paths on any platform.
var packaged = detectPackaged

// Packaged reports whether this process runs with MSIX package identity, that
// is, it was installed from Microsoft Store. The package directory is
// read-only and versioned and the Store owns updates, so a packaged kander
// never replaces its own binary or copies itself onto PATH.
func Packaged() bool { return packaged() }

// HostInstallPolicy limits the install behavior owned by an embedding host.
// Production code only enables fields, before executing commands.
type HostInstallPolicy struct {
	IgnoreHomebrewKander bool
	NoServer             bool
	NoWorkerService      bool
}

var hostInstallPolicy atomic.Pointer[HostInstallPolicy]

// CurrentHostInstallPolicy returns a copy of the process-wide install policy.
func CurrentHostInstallPolicy() HostInstallPolicy {
	if p := hostInstallPolicy.Load(); p != nil {
		return *p
	}
	return HostInstallPolicy{}
}

// SetHostInstallPolicy enables the true fields of p for the rest of the process.
// False fields leave the existing policy unchanged. Only cli.NewRoot calls it
// in production, after validating the host's commands.
func SetHostInstallPolicy(p HostInstallPolicy) {
	for {
		previous := hostInstallPolicy.Load()
		next := p
		if previous != nil {
			next.IgnoreHomebrewKander = next.IgnoreHomebrewKander || previous.IgnoreHomebrewKander
			next.NoServer = next.NoServer || previous.NoServer
			next.NoWorkerService = next.NoWorkerService || previous.NoWorkerService
		}
		if hostInstallPolicy.CompareAndSwap(previous, &next) {
			return
		}
	}
}

// RestoreHostInstallPolicyForTest restores the current policy when t finishes.
// Tests that change the process policy must not run in parallel.
func RestoreHostInstallPolicyForTest(t testing.TB) {
	t.Helper()
	previous := hostInstallPolicy.Load()
	t.Cleanup(func() { hostInstallPolicy.Store(previous) })
}

func binaryName() string {
	return componentBinaryName("kander")
}

func readAnchored(path string) ([]byte, error) {
	anchor, err := fileAnchor(path)
	if err != nil {
		return nil, err
	}
	return fs.ReadRegularFile(anchor, path)
}

func readAnchoredIfExists(path string) ([]byte, bool, error) {
	anchor, err := fileAnchor(path)
	if err != nil {
		return nil, false, err
	}
	return fs.ReadRegularFileIfExists(anchor, path)
}

func writeAnchored(path string, data []byte, replace bool) error {
	anchor, err := fileAnchor(path)
	if err != nil {
		return err
	}
	return fs.WriteBytesAtomicInherited(anchor, path, data, replace)
}

func removeAnchored(path string) (bool, error) {
	anchor, err := fileAnchor(path)
	if err != nil {
		return false, err
	}
	return fs.RemoveNonDirectoryIfExists(anchor, path)
}

func fileAnchor(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" {
		vol := filepath.VolumeName(abs)
		if vol == "" {
			return "", fmt.Errorf("%s", config.Text("config.invalid_install_path", path))
		}
		return vol + `\`, nil
	}
	return string(os.PathSeparator), nil
}

func sameFile(left, right string) bool {
	a, err := filepath.Abs(left)
	if err != nil {
		return false
	}
	b, err := filepath.Abs(right)
	if err != nil {
		return false
	}
	if a == b || (runtime.GOOS == "windows" && equalFoldPath(a, b)) {
		return true
	}
	sa, errA := os.Lstat(a)
	sb, errB := os.Lstat(b)
	return errA == nil && errB == nil && os.SameFile(sa, sb)
}

func equalFoldPath(left, right string) bool {
	return filepath.Clean(left) == filepath.Clean(right) ||
		(runtime.GOOS == "windows" && strings.EqualFold(left, right))
}

// sameResolvedFile reports whether two paths name the same file after following links.
func sameResolvedFile(left, right string) bool {
	a, err := os.Stat(left)
	if err != nil {
		return false
	}
	b, err := os.Stat(right)
	return err == nil && os.SameFile(a, b)
}

// within reports whether path is dir or lies lexically below it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func looksLikeModule(dir string) bool {
	data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return false
	}
	line, _, _ := bytes.Cut(data, []byte("\n"))
	return string(bytes.TrimSuffix(line, []byte("\r"))) == "module github.com/dualface/kander/v2"
}

func inSourceTree() bool {
	exe, err := lookupExecutable()
	if err != nil {
		return false
	}
	dir := filepath.Dir(exe)
	for range 4 {
		if looksLikeModule(dir) {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return false
}

func rejectDest(path string) error {
	_, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if st, statErr := os.Stat(path); statErr == nil && st.IsDir() {
		return fmt.Errorf("%s", config.Text("install.target_is_directory", path))
	}
	return nil
}

func rejectSource(path string) error {
	if fs.IsReparsePoint(path) {
		return fmt.Errorf("%s", config.Text("install.source_is_symlink", path))
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("%s", config.Text("install.source_is_directory", path))
	}
	return nil
}

func resolveSource(source string, copying bool) (string, error) {
	explicit := source != ""
	if !explicit {
		var err error
		source, err = lookupExecutable()
		if err != nil {
			return "", fmt.Errorf("%s", config.Text("install.cannot_resolve_executable"))
		}
		// Resolve package-manager links only for the running POSIX binary.
		// Copying still uses the no-follow reads in internal/fs.
		if runtime.GOOS != "windows" {
			source, err = filepath.EvalSymlinks(source)
			if err != nil {
				return "", err
			}
		}
	}
	source, err := filepath.Abs(source)
	if err != nil {
		return "", err
	}
	if copying || explicit {
		if err := rejectSource(source); err != nil {
			return "", err
		}
	}
	info, err := os.Stat(source)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s", config.Text("install.source_not_regular", source))
	}
	return source, nil
}

// removeRuleMetaFile removes a non-directory file inside paths.RulesDir and returns its path
// when it existed. A missing file is not an error.
func removeRuleMetaFile(paths config.InstallPaths, name string) (string, error) {
	path := filepath.Join(paths.RulesDir, name)
	removed, err := removeAnchored(path)
	if err != nil || !removed {
		return "", err
	}
	return path, nil
}

// RemoveStartupState removes the startup version file earlier releases wrote into the rules
// directory and returns its path when it existed. A missing file is not an error.
func RemoveStartupState(paths config.InstallPaths) (string, error) {
	return removeRuleMetaFile(paths, startupStateFileName)
}

func parseCopyAnswer(line string) bool {
	s := strings.ToLower(strings.TrimSpace(line))
	return s == "y" || s == "yes"
}

func readYesNo(in io.Reader, out io.Writer, prompt string) (bool, error) {
	fmt.Fprint(out, prompt)
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && strings.TrimSpace(line) == "" {
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		return false, err
	}
	return parseCopyAnswer(line), nil
}

// probeVersionLine runs `<path> version` with a short deadline and returns its first line.
func probeVersionLine(path string) (string, error) {
	return probeVersionLineTimeout(path, 5*time.Second)
}

func probeVersionLineTimeout(path string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, command.VersionArguments()...).Output()
	line, _, _ := strings.Cut(string(out), "\n")
	return strings.TrimSpace(line), err
}
