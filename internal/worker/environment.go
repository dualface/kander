package worker

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
)

// The sources of the base environment, as worker.json records them.
const (
	envSourceLoginShell   = remote.WorkerEnvLoginShell
	envSourceUserRegistry = remote.WorkerEnvUserRegistry
	envSourceScanPath     = remote.WorkerEnvScanPath
	envSourceInherited    = remote.WorkerEnvInherited
)

// resolveTimeout bounds one resolution of the user environment.
const resolveTimeout = 10 * time.Second

// envErrorLimit bounds the error summary of a failed resolution in worker.json and the log.
const envErrorLimit = 512

// EnvResolving is set for the login shell that resolves the user environment, so a startup file
// can skip what does not belong in a background shell.
const EnvResolving = "KANDER_RESOLVING_ENVIRONMENT"

// Resolution is the user environment one resolution found: the entries as the login shell or the
// registry gave them, the source they count as, and the shell that ran (empty on Windows).
type Resolution struct {
	Env    []string
	Source string
	Shell  string
}

// EnvironmentResolver resolves the user environment once. service is the worker's own
// environment without the variables a detached child never inherits.
type EnvironmentResolver func(ctx context.Context, service []string) (Resolution, error)

// envPlatform holds what the merge rules depend on, so the Windows rules run on every platform
// in tests.
type envPlatform struct {
	separator string
	foldCase  bool
	isAbs     func(string) bool
	clean     func(string) string
}

var nativeEnvPlatform = envPlatform{
	separator: string(os.PathListSeparator),
	foldCase:  runtime.GOOS == "windows",
	isAbs:     filepath.IsAbs,
	clean:     filepath.Clean,
}

// baseFromResolution is the base environment of a successful resolution: the resolution without
// the excluded variables, completed with the variables the worker kind keeps from its own
// environment that the resolution does not have. No other variable of the worker's own
// environment is added: a login shell inherits them anyway, and on Windows a variable the
// registry no longer has is stale. The PATH lists the resolution's directories first, then those
// of the scan and of the worker's own PATH that it does not list.
func baseFromResolution(p envPlatform, resolved, service []string, scanPath string, managed bool) []string {
	env := process.FilterResolvedEnvironment(resolved, p.foldCase)
	for _, entry := range process.KeptServiceEntries(service, managed, p.foldCase) {
		name, _, _ := strings.Cut(entry, "=")
		if _, found := lookupEnv(env, name, p.foldCase); !found {
			env = append(env, entry)
		}
	}
	resolvedPath, _ := lookupEnv(env, "PATH", p.foldCase)
	servicePath, _ := lookupEnv(service, "PATH", p.foldCase)
	return withEnv(env, "PATH", mergePathLists(p, resolvedPath, scanPath, servicePath), p.foldCase)
}

// fallbackBase is the base environment without a resolution: the worker's own environment
// without the excluded variables it does not keep, with the scan's PATH first when there is one.
func fallbackBase(p envPlatform, service []string, scanPath string, managed bool) ([]string, string) {
	env := process.FilterServiceEnvironment(service, managed, p.foldCase)
	if mergePathLists(p, scanPath) == "" {
		return env, envSourceInherited
	}
	servicePath, _ := lookupEnv(env, "PATH", p.foldCase)
	return withEnv(env, "PATH", mergePathLists(p, scanPath, servicePath), p.foldCase), envSourceScanPath
}

// mergePathLists joins path lists in order. Empty and relative entries are dropped, and an entry
// that an earlier one names already (after cleaning, ignoring case on Windows) is dropped too.
func mergePathLists(p envPlatform, lists ...string) string {
	var out []string
	seen := map[string]bool{}
	for _, list := range lists {
		for _, dir := range strings.Split(list, p.separator) {
			if dir == "" || !p.isAbs(dir) {
				continue
			}
			key := p.clean(dir)
			if p.foldCase {
				key = strings.ToLower(key)
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, dir)
		}
	}
	return strings.Join(out, p.separator)
}

// lookupEnv returns the value of the last entry of env named name.
func lookupEnv(env []string, name string, foldCase bool) (string, bool) {
	for i := len(env) - 1; i >= 0; i-- {
		key, value, _ := strings.Cut(env[i], "=")
		if key == name || (foldCase && strings.EqualFold(key, name)) {
			return value, true
		}
	}
	return "", false
}

// withEnv sets name to value in env: the first entry of that name keeps its spelling and place,
// and every later entry of the name is dropped. A missing name is appended.
func withEnv(env []string, name, value string, foldCase bool) []string {
	out := make([]string, 0, len(env)+1)
	set := false
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if key != name && (!foldCase || !strings.EqualFold(key, name)) {
			out = append(out, entry)
			continue
		}
		if !set {
			out = append(out, key+"="+value)
			set = true
		}
	}
	if !set {
		out = append(out, name+"="+value)
	}
	return out
}

// requirePath refuses a resolution without a PATH: a user environment without one is not usable
// as the base of every command.
func requirePath(env []string, foldCase bool) error {
	if _, found := lookupEnv(env, "PATH", foldCase); !found {
		return errors.New("the resolved environment has no PATH")
	}
	return nil
}

// registryResolver resolves through generate, the environment the registry holds for the user
// (Windows). Entries whose name starts with `=` are dropped by the exclusion filter later.
func registryResolver(generate func() ([]string, error)) EnvironmentResolver {
	return func(ctx context.Context, _ []string) (Resolution, error) {
		if err := ctx.Err(); err != nil {
			return Resolution{}, err
		}
		env, err := generate()
		if err != nil {
			return Resolution{}, err
		}
		if err := requirePath(env, true); err != nil {
			return Resolution{}, err
		}
		return Resolution{Env: env, Source: envSourceUserRegistry}, nil
	}
}

// parseEnvDump reads the NUL-separated environment the resolution script printed between two
// copies of `\0<mark>\0`. Text the startup files printed before the first mark is ignored.
func parseEnvDump(out []byte, mark string) ([]string, error) {
	delimiter := []byte("\x00" + mark + "\x00")
	start := bytes.Index(out, delimiter)
	if start < 0 {
		return nil, errors.New("the shell printed no environment")
	}
	body := out[start+len(delimiter):]
	end := bytes.Index(body, delimiter)
	if end < 0 {
		return nil, errors.New("the environment the shell printed is incomplete")
	}
	var env []string
	for item := range bytes.SplitSeq(body[:end], []byte{0}) {
		name, _, found := bytes.Cut(item, []byte("="))
		if !found || len(name) == 0 {
			continue
		}
		env = append(env, string(item))
	}
	if err := requirePath(env, false); err != nil {
		return nil, err
	}
	return env, nil
}

// envErrorSummary is an error text fit for worker.json and the log: one line without control
// characters, at most envErrorLimit bytes of valid UTF-8.
func envErrorSummary(text string) string {
	var b strings.Builder
	for _, r := range strings.ToValidUTF8(text, "?") {
		if unicode.IsControl(r) {
			r = ' '
		}
		if b.Len()+utf8.RuneLen(r) > envErrorLimit {
			break
		}
		b.WriteRune(r)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// environmentState is what worker.json records about the base environment.
type environmentState struct {
	source      string
	resolvedAt  time.Time
	attemptedAt time.Time
	errText     string
}

func (s environmentState) apply(r *remote.WorkerRecord) {
	r.EnvSource = s.source
	r.EnvResolvedAt = s.resolvedAt
	r.EnvAttemptedAt = s.attemptedAt
	r.EnvError = s.errText
}

// environment owns the base environment of one worker: the fallback at once, the result of the
// first resolution, and every refresh after it (env_refresh.go). Serve runs the first resolution;
// from then on the refresh supervisor is the only writer of the base environment provider.
type environment struct {
	o        Options
	platform envPlatform
	service  []string

	// mu guards the fields below; it is never held across a resolution or a file write.
	mu sync.Mutex
	// scanPath and scannedAt are the scan fields of host.json the base environment was merged with.
	scanPath  string
	scannedAt time.Time
	// resolved is the environment the last successful resolution found, before the merge, so a
	// new scan PATH can be merged into it again; nil while no resolution succeeded. It only
	// lives in memory.
	resolved []string
	state    environmentState
	// path is the PATH of the installed base environment, and pathGen counts its changes since
	// the first resolution ended.
	path    string
	pathGen int
	warns   warnLimit

	refresh refreshState
}

// newEnvironment sets the fallback base environment, so commands run before the resolution ends
// have the scanned PATH already. It logs nothing: the warning belongs to a failed resolution.
func newEnvironment(o Options, platform envPlatform) *environment {
	e := &environment{o: o, platform: platform, service: process.DaemonEnvironment(), warns: warnLimit{}}
	e.refresh.init()
	// The stamp is taken before the read, so a change between the two is seen at the first check.
	e.refresh.stamp = statHostRecord(o.Home)
	e.scanPath, e.scannedAt = readScan(o.Home)
	env, source := fallbackBase(platform, e.service, e.scanPath, o.Managed)
	process.SetBaseEnvironment(env)
	e.path, _ = lookupEnv(env, "PATH", platform.foldCase)
	e.state.source = source
	return e
}

// readScan reads the scan fields of host.json; an unreadable or missing record has none.
func readScan(home string) (string, time.Time) {
	record, err := remote.ReadHostRecord(home)
	if err != nil || record.Scan == nil {
		return "", time.Time{}
	}
	return record.Scan.Path, record.Scan.ScannedAt
}

// snapshot is the state worker.json records now.
func (e *environment) snapshot() environmentState {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state
}

// source is the current source of the base environment; empty for a nil environment.
func (e *environment) source() string {
	if e == nil {
		return ""
	}
	return e.snapshot().source
}

// pathGeneration counts the changes of the base environment's PATH since the first resolution.
func (e *environment) pathGeneration() int {
	if e == nil {
		return 0
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.pathGen
}

// installLocked replaces the base environment with env and reports whether its PATH changed.
// The caller holds e.mu.
func (e *environment) installLocked(env []string) bool {
	process.SetBaseEnvironment(env)
	path, _ := lookupEnv(env, "PATH", e.platform.foldCase)
	if path == e.path {
		return false
	}
	e.path = path
	e.pathGen++
	return true
}

// runResolution runs one resolution, bounded by resolveTimeout and by ctx.
func (e *environment) runResolution(ctx context.Context) (Resolution, error, time.Duration) {
	ctx, cancel := context.WithTimeout(ctx, resolveTimeout)
	defer cancel()
	begun := e.o.Now()
	resolution, err := e.o.ResolveEnvironment(ctx, e.service)
	return resolution, err, e.o.Now().Sub(begun)
}

// resolve runs the first resolution, bounded by resolveTimeout and by ctx, which a stop request
// or a signal ends, and installs its result. A failure keeps the fallback and logs one warning.
func (e *environment) resolve(ctx context.Context) {
	resolution, err, elapsed := e.runResolution(ctx)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.state.attemptedAt = e.o.Now().UTC()
	if err == nil {
		e.installResolutionLocked(resolution)
		e.o.Logger.Info("worker environment", "source", e.state.source, "shell", resolution.Shell, "elapsed", elapsed.String())
		// The fallback PATH is no change of the PATH a refresh compares against.
		e.pathGen = 0
		return
	}
	e.state.errText = envErrorSummary(err.Error())
	e.o.Logger.Info("worker environment", "source", e.state.source, "shell", resolution.Shell, "elapsed", elapsed.String())
	e.warns.allow(e.state.errText, e.state.attemptedAt)
	e.o.Logger.Warn(fallbackHint(e.state.source), "source", e.state.source, "error", e.state.errText)
}

// installResolutionLocked makes a successful resolution the base environment and reports whether
// its PATH changed. The caller holds e.mu and has set attemptedAt.
func (e *environment) installResolutionLocked(resolution Resolution) bool {
	e.resolved = resolution.Env
	changed := e.installLocked(baseFromResolution(e.platform, resolution.Env, e.service, e.scanPath, e.o.Managed))
	e.state.source = resolution.Source
	e.state.resolvedAt = e.state.attemptedAt
	e.state.errText = ""
	return changed
}

// fallbackHint is the warning of a resolution that failed while no resolution succeeded.
func fallbackHint(source string) string {
	if source == envSourceInherited {
		return "the user environment could not be resolved and no scanned PATH is recorded; external commands use the worker's own environment. Run kander doctor to record the scan, and check the shell startup files"
	}
	return "the user environment could not be resolved; external commands use the scanned PATH. Check the shell startup files, or skip what does not suit a background shell when " + EnvResolving + " is set"
}
