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

// gitSubprocessEnv is process.Environ without the Git override variables: in the worker the base
// environment, anywhere else the process environment.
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

// gitCommand is a git command found through the PATH of process.LookPath, with
// gitSubprocessEnv. A git that cannot be found keeps its name, so running it reports that.
func gitCommand(args ...string) *exec.Cmd {
	program, err := process.LookPath("git")
	if err != nil {
		program = "git"
	}
	cmd := exec.Command(program, args...)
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

// GlobalInstallPaths returns the HOME-scoped install layout.
func GlobalInstallPaths() (InstallPaths, error) {
	return globalInstallPaths()
}

// CurrentInstallPaths returns the install paths in force. Kander has one install scope, the
// global one, whatever directory the running binary lives in.
func CurrentInstallPaths() (InstallPaths, error) {
	return globalInstallPaths()
}

// LegacyProjectInstallRoot reports the retired project install directory the running binary
// lives in: an entry inside a directory named .kander/bin/ (the layout earlier releases wrote
// into a Git main worktree). It only names the directory for the migration notice; the binary
// still runs with the global paths.
func LegacyProjectInstallRoot() (string, bool) {
	exe, err := os.Executable()
	if err != nil {
		return "", false
	}
	return LegacyProjectInstallRootOf(exe)
}

// LegacyProjectInstallRootOf is LegacyProjectInstallRoot for the given entry path.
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

// MainWorktree returns the Git main worktree of directory, or "" when directory is not inside
// a Git checkout. Git override variables of the environment are ignored.
func MainWorktree(directory string) (string, error) {
	return gitMainWorktree(directory)
}

// GitInfoExcludePath returns the repository-local exclude file of the checkout at gitRoot.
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

// ConfigPath returns the config file path in force; KANDER_CONFIG overrides the scope default.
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

// defaultLauncherNames is the built-in launcher set. It stays valid whether or
// not a terminal backend registered anything, so this package keeps its
// validation behavior when used alone or in single-package tests.
var defaultLauncherNames = []string{"auto", "tmux", "tmux-session", "herdr", "herdr-core", "luvus", "foreground", "console"}

var launcherRegistry struct {
	sync.Mutex
	names   []string
	sources []func() []string
}

// DefaultLauncherNames returns the built-in launcher set.
func DefaultLauncherNames() []string {
	return slices.Clone(defaultLauncherNames)
}

// RegisterLauncherNames adds launcher names that configuration validation
// accepts. The terminal layer calls it from package init, before any
// configuration is validated; repeated names are ignored. This package never
// imports the terminal layer.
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

// RegisterLauncherNameSource adds a function that supplies launcher names when
// they are needed. The terminal layer uses it for definitions loaded lazily
// from share directories, which cannot be known at package init. A source must
// not call back into launcher name validation.
func RegisterLauncherNameSource(source func() []string) {
	launcherRegistry.Lock()
	defer launcherRegistry.Unlock()
	launcherRegistry.sources = append(launcherRegistry.sources, source)
}

// RegisteredLauncherNames returns only the explicitly registered names, in
// registration order.
func RegisteredLauncherNames() []string {
	launcherRegistry.Lock()
	defer launcherRegistry.Unlock()
	return slices.Clone(launcherRegistry.names)
}

// LauncherNames returns every valid launcher name: the built-in defaults in
// their fixed order, followed by registered names and then source-supplied
// names that are not already listed.
func LauncherNames() []string {
	launcherRegistry.Lock()
	out := slices.Clone(defaultLauncherNames)
	registered := slices.Clone(launcherRegistry.names)
	sources := slices.Clone(launcherRegistry.sources)
	launcherRegistry.Unlock()
	// Sources run outside the lock: they may read files and configuration paths.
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

// ValidLauncherName reports whether name is a default or registered launcher.
func ValidLauncherName(name string) bool {
	return contains(LauncherNames(), name)
}

// ReadRulesFile returns the installed copy of the rules-root file name (a slash-separated
// path such as "snippets/README.md"). When the installed copy is missing, the embedded copy
// is used and one localized line goes to warn, so the user learns to run `kander doctor`.
func ReadRulesFile(paths InstallPaths, name string, warn io.Writer) ([]byte, error) {
	if paths.RulesDir == "" {
		warn = nil // no installation to compare against
	}
	data, source, err := rules.Installed(paths.RulesDir, name)
	if err != nil {
		return nil, err
	}
	warnEmbeddedFallback(warn, name, source)
	return data, nil
}

// RenderRulesTemplate renders the template at name (below templates/) with data, reading the
// installed copy like ReadRulesFile. A missing data key or a template error fails the whole
// render.
func RenderRulesTemplate(paths InstallPaths, name string, data any, warn io.Writer) (string, error) {
	if paths.RulesDir == "" {
		warn = nil
	}
	text, source, err := rules.Render(paths.RulesDir, name, data)
	if err != nil {
		return "", err
	}
	warnEmbeddedFallback(warn, name, source)
	return text, nil
}

// RenderRulesTemplateSet renders the template named name from the set of every file below dir
// (for example "templates/review"), so templates in that directory may include each other.
// Installed copies win over embedded ones like RenderRulesTemplate.
func RenderRulesTemplateSet(paths InstallPaths, dir, name string, data any, warn io.Writer) (string, error) {
	if paths.RulesDir == "" {
		warn = nil
	}
	text, source, err := rules.RenderSet(paths.RulesDir, dir, name, data)
	if err != nil {
		return "", err
	}
	warnEmbeddedFallback(warn, dir, source)
	return text, nil
}

// warnedFallbacks remembers the names already reported, so one command run prints the
// embedded-fallback hint once per file instead of once per render.
var warnedFallbacks sync.Map

func warnEmbeddedFallback(warn io.Writer, name string, source rules.Source) {
	if warn == nil || source != rules.SourceEmbedded {
		return
	}
	if _, seen := warnedFallbacks.LoadOrStore(name, true); seen {
		return
	}
	fmt.Fprintln(warn, Text("install.rules_embedded_fallback", name))
}

const (
	// commandContractsDir is the rules-root directory that holds one contract file per command.
	commandContractsDir = rules.SnippetsDir + "/commands"
	// rulesRootPlaceholder stands in for the rules root when no installation can be resolved.
	rulesRootPlaceholder = "<rules root>"
)

// CommandReadSentence is the conditional read sentence every rule file, prompt, and help
// output repeats verbatim, with rulesRoot in place of the rules root.
func CommandReadSentence(rulesRoot string) string {
	return "Before running any `kander` command in this session, read `" + rulesRoot + "/" + commandContractsDir +
		"/README.md` once. Before the first use of a command, read its contract file."
}

// ContractRoot returns the rules root of the current scope as an agent addresses it, and the
// directory it names on disk. Without a resolvable installation the root is a placeholder and
// the directory is empty.
func ContractRoot() (shown, dir string) {
	paths, err := CurrentInstallPaths()
	if err != nil || paths.RulesDir == "" {
		return rulesRootPlaceholder, ""
	}
	return process.AgentPath(filepath.Clean(paths.RulesDir)), paths.RulesDir
}
