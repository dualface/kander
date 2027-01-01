package install

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
)

const EnvSkipInstall = "KANDER_SKIP_INSTALL"

const startupStateFileName = "kander-startup-state.json"

var lookupExecutable = os.Executable

var packaged = process.Packaged

func Packaged() bool { return packaged() }

func SetPackagedForTest(t testing.TB, value bool) {
	t.Helper()
	previous := packaged
	packaged = func() bool { return value }
	t.Cleanup(func() { packaged = previous })
}

type HostInstallPolicy struct {
	IgnoreHomebrewKander bool
	NoServer             bool
	NoWorkerService      bool
}

var hostInstallPolicy atomic.Pointer[HostInstallPolicy]

func CurrentHostInstallPolicy() HostInstallPolicy {
	if p := hostInstallPolicy.Load(); p != nil {
		return *p
	}
	return HostInstallPolicy{}
}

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
	return removeEntry(anchor, path)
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

func sameResolvedFile(left, right string) bool {
	a, err := os.Stat(left)
	if err != nil {
		return false
	}
	b, err := os.Stat(right)
	return err == nil && os.SameFile(a, b)
}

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

func removeRuleMetaFile(paths config.InstallPaths, name string) (string, error) {
	path := filepath.Join(paths.RulesDir, name)
	removed, err := removeAnchored(path)
	if err != nil || !removed {
		return "", err
	}
	return path, nil
}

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

const defaultVersionProbeTimeout = 5 * time.Second

var versionProbeTimeout = defaultVersionProbeTimeout

func ProbeBinaryVersion(ctx context.Context, path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("probe binary version: empty binary path")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, versionProbeTimeout)
		defer cancel()
	}
	cmd := process.CommandContext(ctx, path, command.VersionArguments()...)
	cmd.WaitDelay = 200 * time.Millisecond
	out, err := cmd.Output()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", fmt.Errorf("probe binary version %q: %w", path, ctxErr)
		}
		return "", fmt.Errorf("probe binary version %q: %w", path, err)
	}
	line, _, _ := strings.Cut(string(out), "\n")
	line = strings.TrimSuffix(line, "\r")
	version, ok := strings.CutPrefix(line, "kander ")
	if !ok {
		return "", fmt.Errorf("probe binary version %q: unexpected version output %q", path, line)
	}
	version = strings.TrimSpace(version)
	if version == "" {
		return "", fmt.Errorf("probe binary version %q: empty version in output %q", path, line)
	}
	return version, nil
}

func probeVersionLine(path string) (string, error) {
	return probeVersionLineTimeout(path, defaultVersionProbeTimeout)
}

func probeVersionLineTimeout(path string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := process.CommandContext(ctx, path, command.VersionArguments()...).Output()
	line, _, _ := strings.Cut(string(out), "\n")
	return strings.TrimSpace(line), err
}
