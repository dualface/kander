package process

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
)

// baseEnvironment holds the environment the worker gives every external command it runs, and
// whose PATH it looks programs up in. Only the worker sets it; every other process leaves it
// unset and runs commands with its own environment. It is replaced as a whole, so a command
// started at any time sees one complete environment, never half of an old and half of a new one.
// The process environment itself is never changed.
var baseEnvironment atomic.Pointer[[]string]

// envNamesFoldCase reports whether variable names ignore case, as on Windows; tests set it to
// check the Windows semantics on any platform.
var envNamesFoldCase = runtime.GOOS == "windows"

// SetBaseEnvironment replaces the base environment with a copy of env. A nil env clears it, so
// Environ, Getenv, and LookPath fall back to the process environment again.
func SetBaseEnvironment(env []string) {
	if env == nil {
		baseEnvironment.Store(nil)
		return
	}
	copied := slices.Clone(env)
	baseEnvironment.Store(&copied)
}

// Environ returns a copy of the base environment, or os.Environ when none is set.
func Environ() []string {
	if env := baseEnvironment.Load(); env != nil {
		return slices.Clone(*env)
	}
	return os.Environ()
}

// Getenv reads one variable of the base environment, or of the process environment when none is
// set. On Windows the name ignores case: a registry environment spells PATH as Path.
func Getenv(name string) string {
	if env := baseEnvironment.Load(); env != nil {
		return lookupEntry(*env, name, envNamesFoldCase)
	}
	return os.Getenv(name)
}

// LookPath is exec.LookPath with the PATH of the base environment, or exec.LookPath itself when
// none is set. A result is never cached: the base environment can change. A name that is not
// found is reported to the callback OnLookPathMiss registered, after the search and before the
// error returns.
func LookPath(name string) (string, error) {
	var found string
	var err error
	if env := baseEnvironment.Load(); env != nil {
		found, err = LookPathIn(lookupEntry(*env, "PATH", envNamesFoldCase), name)
	} else {
		found, err = exec.LookPath(name)
	}
	if errors.Is(err, exec.ErrNotFound) {
		if miss := lookPathMiss.Load(); miss != nil {
			(*miss)(name)
		}
	}
	return found, err
}

// lookPathMiss holds the callback of a LookPath that found nothing.
var lookPathMiss atomic.Pointer[func(name string)]

// OnLookPathMiss registers fn to be called with the name every time LookPath does not find a
// program, replacing an earlier callback. Only the worker registers one: it refreshes its base
// environment, whose PATH may be stale. fn runs on the caller's goroutine and must not block.
// The returned function removes fn, unless another callback replaced it meanwhile.
func OnLookPathMiss(fn func(name string)) (unregister func()) {
	registered := &fn
	lookPathMiss.Store(registered)
	return func() { lookPathMiss.CompareAndSwap(registered, nil) }
}

// lookupEntry returns the value of the last entry of env named name, as the process environment
// resolves a repeated name.
func lookupEntry(env []string, name string, foldCase bool) string {
	for _, entry := range slices.Backward(env) {
		key, value, _ := strings.Cut(entry, "=")
		if sameEnvName(key, name, foldCase) {
			return value
		}
	}
	return ""
}
