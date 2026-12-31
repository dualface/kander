package config

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/rulespack"
	"github.com/dualface/kander/v2/internal/version"
	"github.com/dualface/kander/v2/rules"
)

var gitOverrideVars = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR"}

func lexicalAbsolute(path string) (string, error) {
	expanded := expandUser(path)
	abs, err := filepath.Abs(expanded)
	if err != nil {
		return "", configErrorfWrap(err, "config.invalid_install_path", path)
	}
	return abs, nil
}

func sameDirName(left, right string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(left, right)
	}
	return left == right
}

func unsafePathError(path string) *Error {
	return configErrorf("config.path_component_must_not_be_a_symlink_reparse_point", path)
}

func rejectLeafReparse(path string) error {
	if _, err := os.Lstat(path); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return configErrorfWrap(err, "config.failed_to_inspect_path", path)
	}
	if fs.IsReparsePoint(path) {
		return unsafePathError(path)
	}
	return nil
}

func ensureWindowsPathNofollowSafe(path string) (string, error) {
	abs, err := lexicalAbsolute(path)
	if err != nil {
		return "", err
	}
	vol := filepath.VolumeName(abs)
	if vol == "" {
		return "", configErrorf("config.invalid_install_path", path)
	}
	current := vol
	if !strings.HasSuffix(current, string(os.PathSeparator)) {
		current += string(os.PathSeparator)
	}
	rest := strings.TrimPrefix(abs, current)
	if rest == abs {
		rest = strings.TrimPrefix(abs, vol)
		rest = strings.TrimPrefix(rest, string(os.PathSeparator))
	}
	if rest == "" {
		return abs, nil
	}
	for part := range strings.SplitSeq(rest, string(os.PathSeparator)) {
		if part == "" {
			continue
		}
		current = filepath.Join(current, part)
		if _, err := os.Lstat(current); err != nil {
			if os.IsNotExist(err) {
				break
			}
			return "", configErrorfWrap(err, "config.failed_to_inspect_path", current)
		}
		if fs.IsReparsePoint(current) {
			return "", unsafePathError(current)
		}
	}
	return abs, nil
}

func gitSubprocessEnv() []string {
	env := process.Environ()
	out := make([]string, 0, len(env))
	blocked := makeKeySet(gitOverrideVars)
	for _, item := range env {
		name, _, _ := strings.Cut(item, "=")
		if runtime.GOOS == "windows" {
			name = strings.ToUpper(name)
		}
		if containsKey(blocked, name) {
			continue
		}
		out = append(out, item)
	}
	return out
}

func gitCommand(args ...string) *exec.Cmd {
	program, err := process.LookPath("git")
	if err != nil {
		program = "git"
	}
	cmd := process.Command(program, args...)
	cmd.Env = gitSubprocessEnv()
	return cmd
}

func gitMainWorktree(directory string) (string, error) {
	target, err := lexicalAbsolute(directory)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(target)
	if err != nil || !info.IsDir() {
		return "", nil
	}
	output, err := gitCommand("-C", target, "worktree", "list", "--porcelain").Output()
	if err != nil {
		return "", nil
	}
	for line := range strings.SplitSeq(string(output), "\n") {
		if worktree, ok := strings.CutPrefix(line, "worktree "); ok {
			return lexicalAbsolute(worktree)
		}
	}
	return "", nil
}

func globalInstallPaths() (InstallPaths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return InstallPaths{}, configErrorfWrap(err, "config.cannot_resolve_home_directory")
	}
	return InstallPaths{
		ConfigPath: filepath.Join(home, ".config", "kander", "config.json"),
		RulesDir:   filepath.Join(home, ".agents", "kander"),
		BinDir:     filepath.Join(home, ".local", "bin"),
		ShareDir:   filepath.Join(home, ".local", "share", "kander"),
	}, nil
}

func GlobalInstallPaths() (InstallPaths, error) {
	return globalInstallPaths()
}

func CurrentInstallPaths() (InstallPaths, error) {
	return globalInstallPaths()
}

func LegacyProjectInstallRoot() (string, bool) {
	exe, err := os.Executable()
	if err != nil {
		return "", false
	}
	return LegacyProjectInstallRootOf(exe)
}

func LegacyProjectInstallRootOf(entry string) (string, bool) {
	source, err := lexicalAbsolute(entry)
	if err != nil {
		return "", false
	}
	binDir := filepath.Dir(source)
	installRoot := filepath.Dir(binDir)
	if !sameDirName(filepath.Base(binDir), "bin") || !sameDirName(filepath.Base(installRoot), LegacyProjectInstallDirname) {
		return "", false
	}
	return installRoot, true
}

func MainWorktree(directory string) (string, error) {
	return gitMainWorktree(directory)
}

func GitInfoExcludePath(gitRoot string) (string, error) {
	output, err := gitCommand("-C", gitRoot, "rev-parse", "--git-path", "info/exclude").Output()
	if err != nil {
		return "", configErrorfWrap(err, "board.cannot_locate_git_info_exclude")
	}
	exclude := strings.TrimSpace(string(output))
	if exclude == "" {
		return "", configErrorf("board.cannot_locate_git_info_exclude")
	}
	if !filepath.IsAbs(exclude) {
		exclude = filepath.Join(gitRoot, exclude)
	}
	return lexicalAbsolute(exclude)
}

func volumeAnchor(abs string) (string, error) {
	if runtime.GOOS == "windows" {
		vol := filepath.VolumeName(abs)
		if vol == "" {
			return "", configErrorf("config.invalid_install_path", abs)
		}
		return vol + `\`, nil
	}
	return string(os.PathSeparator), nil
}

func ConfigPath() (string, error) {
	if override := os.Getenv(EnvConfig); override != "" {
		return expandUser(override), nil
	}
	paths, err := globalInstallPaths()
	if err != nil {
		return "", err
	}
	return paths.ConfigPath, nil
}

var defaultLauncherNames = []string{"auto", "tmux", "tmux-session", "herdr", "herdr-core", "luvus", "foreground", "console"}

var launcherRegistry struct {
	sync.Mutex
	names   []string
	sources []func() []string
}

func DefaultLauncherNames() []string {
	return slices.Clone(defaultLauncherNames)
}

func RegisterLauncherNames(names ...string) {
	launcherRegistry.Lock()
	defer launcherRegistry.Unlock()
	for _, name := range names {
		if name == "" || contains(launcherRegistry.names, name) {
			continue
		}
		launcherRegistry.names = append(launcherRegistry.names, name)
	}
}

func RegisterLauncherNameSource(source func() []string) {
	launcherRegistry.Lock()
	defer launcherRegistry.Unlock()
	launcherRegistry.sources = append(launcherRegistry.sources, source)
}

func RegisteredLauncherNames() []string {
	launcherRegistry.Lock()
	defer launcherRegistry.Unlock()
	return slices.Clone(launcherRegistry.names)
}

func LauncherNames() []string {
	launcherRegistry.Lock()
	out := slices.Clone(defaultLauncherNames)
	registered := slices.Clone(launcherRegistry.names)
	sources := slices.Clone(launcherRegistry.sources)
	launcherRegistry.Unlock()

	for _, source := range sources {
		registered = append(registered, source()...)
	}
	for _, name := range registered {
		if name != "" && !contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

func ValidLauncherName(name string) bool {
	return contains(LauncherNames(), name)
}

func ReadRulesFile(paths InstallPaths, name string, warn io.Writer) ([]byte, error) {
	if paths.RulesDir == "" {
		warn = nil
	}
	data, source, err := rules.Installed(paths.RulesDir, name)
	if err != nil {
		return nil, err
	}
	warnEmbeddedFallback(warn, paths.RulesDir, name, source)
	return data, nil
}

func RenderRulesTemplate(paths InstallPaths, name string, data any, warn io.Writer) (string, error) {
	if paths.RulesDir == "" {
		warn = nil
	}
	text, source, err := rules.Render(paths.RulesDir, name, data)
	if err != nil {
		return "", err
	}
	warnEmbeddedFallback(warn, paths.RulesDir, name, source)
	return text, nil
}

func RenderRulesTemplateSet(paths InstallPaths, dir, name string, data any, warn io.Writer) (string, error) {
	if paths.RulesDir == "" {
		warn = nil
	}
	text, source, err := rules.RenderSet(paths.RulesDir, dir, name, data)
	if err != nil {
		return "", err
	}
	warnEmbeddedFallback(warn, paths.RulesDir, dir, source)
	return text, nil
}

func ActiveRulesPackage(rulesDir string) (rulespack.VersionFile, bool) {
	if rulesDir == "" {
		return rulespack.VersionFile{}, false
	}
	versionData, ok, err := fs.ReadRegularFileIfExists(rulesDir, filepath.Join(rulesDir, rulespack.VersionFileName))
	if err != nil || !ok {
		return rulespack.VersionFile{}, false
	}
	stateData, ok, err := fs.ReadRegularFileIfExists(rulesDir, filepath.Join(rulesDir, rulespack.StateFileName))
	if err != nil || !ok {
		return rulespack.VersionFile{}, false
	}
	return rulespack.ActiveVersionFile(version.String(), versionData, stateData)
}

func rulesPackageCovers(vf rulespack.VersionFile, name string) bool {
	if _, listed := vf.Files[name]; listed {
		return true
	}
	prefix := strings.TrimSuffix(name, "/") + "/"
	for file := range vf.Files {
		if strings.HasPrefix(file, prefix) {
			return true
		}
	}
	return false
}

type fallbackWarnKey struct {
	rulesDir  string
	name      string
	repairCmd string
}

var warnedFallbacks sync.Map

func warnEmbeddedFallback(warn io.Writer, rulesDir, name string, source rules.Source) {
	if warn == nil || source != rules.SourceEmbedded {
		return
	}
	repairCmd := "kander doctor"
	if vf, ok := ActiveRulesPackage(rulesDir); ok && rulesPackageCovers(vf, name) {
		repairCmd = "kander update"
	}
	key := fallbackWarnKey{rulesDir: rulesDir, name: name, repairCmd: repairCmd}
	if _, seen := warnedFallbacks.LoadOrStore(key, true); seen {
		return
	}
	fmt.Fprintln(warn, Text("install.rules_embedded_fallback", name, repairCmd))
}

const (
	commandContractsDir = rules.SnippetsDir + "/commands"

	rulesRootPlaceholder = "<rules root>"
)

func CommandReadSentence(rulesRoot string) string {
	return "Before running any `kander` command in this session, read `" + rulesRoot + "/" + commandContractsDir +
		"/INDEX.md` once. Before the first use of a command, read its contract file up to `## Output`, unless a snippet you follow says that it replaces the contract; read that section when you use the output, and `## Rejections` when the command refuses or fails."
}

func ContractRoot() (shown, dir string) {
	paths, err := CurrentInstallPaths()
	if err != nil || paths.RulesDir == "" {
		return rulesRootPlaceholder, ""
	}
	return process.AgentPath(filepath.Clean(paths.RulesDir)), paths.RulesDir
}
