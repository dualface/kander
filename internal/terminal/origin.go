package terminal

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/dualface/kander/v2/internal/process"
)

var originSpacePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func ValidOriginSpace(space string) bool {
	return originSpacePattern.MatchString(space)
}

func ValidOriginEnvName(name string) bool {
	return envNamePattern.MatchString(name) && !isDisallowedOriginEnv(name)
}

func isDisallowedOriginEnv(name string) bool {
	upper := strings.ToUpper(name)
	switch upper {
	case "PATH", "HOME", "USER", "SHELL",
		"SSH_AUTH_SOCK", "SSH_CONNECTION", "SSH_CLIENT", "SSH_TTY",
		"GPG_AGENT_INFO",
		"LD_PRELOAD", "LD_LIBRARY_PATH", "DYLD_INSERT_LIBRARIES", "DYLD_LIBRARY_PATH":
		return true
	}
	for _, prefix := range []string{"KANDER_", "KANBAN_", "AWS_"} {
		if strings.HasPrefix(upper, prefix) {
			return true
		}
	}
	for _, token := range []string{"SECRET", "TOKEN", "PASSWORD", "PASSWD", "CREDENTIAL", "CRED", "PRIVATE_KEY", "API_KEY", "APIKEY", "ACCESS_KEY", "AUTH_KEY", "COOKIE", "AUTH", "URL", "URI", "DSN"} {
		if strings.Contains(upper, token) {
			return true
		}
	}
	return false
}

func OriginEnvKeys(name string) []string {
	backend, ok := Lookup(name)
	if !ok {
		return nil
	}
	declarative, ok := backend.(*DeclarativeBackend)
	if !ok {
		return nil
	}
	seen := map[string]bool{}
	for _, key := range declarative.spec.OriginEnv {
		if ValidOriginEnvName(key) {
			seen[key] = true
		}
	}
	if declarative.spec.OriginPaneEnv != "" && ValidOriginEnvName(declarative.spec.OriginPaneEnv) {
		seen[declarative.spec.OriginPaneEnv] = true
	}
	if len(seen) == 0 {
		return nil
	}
	return slices.Sorted(maps.Keys(seen))
}

func FilterOriginEnv(name string, raw map[string]string) (map[string]string, bool) {
	allowed := OriginEnvKeys(name)
	allowedSet := make(map[string]bool, len(allowed))
	for _, key := range allowed {
		allowedSet[key] = true
	}
	filtered := make(map[string]string, len(raw))
	for key, value := range raw {
		if !allowedSet[key] || strings.ContainsRune(value, '\x00') {
			return nil, false
		}
		if value != "" {
			filtered[key] = value
		}
	}
	return filtered, true
}

func OverlayGetenv(base func(string) string, extra map[string]string) func(string) string {
	if base == nil {
		base = process.Getenv
	}
	if len(extra) == 0 {
		return base
	}
	copied := maps.Clone(extra)
	foldCase := runtime.GOOS == "windows"
	return func(name string) string {
		if value, ok := copied[name]; ok {
			return value
		}
		if foldCase {
			for key, value := range copied {
				if strings.EqualFold(key, name) {
					return value
				}
			}
		}
		return base(name)
	}
}

func (b *DeclarativeBackend) WithOriginEnv(originEnv map[string]string) (*DeclarativeBackend, bool) {
	filtered, ok := FilterOriginEnv(b.launcher, originEnv)
	if !ok {
		return nil, false
	}
	cloned := *b
	cloned.getenv = cloned.launcherGetenv(OverlayGetenv(process.Getenv, filtered))
	return &cloned, true
}

func (b *DeclarativeBackend) OriginReady(ctx context.Context, target Target, windows bool, getenv func(string) string, originEnv map[string]string) bool {
	if !b.supportsPlatform(windows) || !b.Capabilities().Container {
		return false
	}
	if getenv == nil {
		getenv = process.Getenv
	}
	if b.def.Hooks[HookPointBackgroundReady] != "" {
		if !b.backgroundLiveReadyWithEnv(target.Program, windows, getenv, originEnv) {
			return false
		}
	}
	conn := Conn{
		Program:  target.Program,
		Run:      ProbeRunnerWithEnv(originEnv),
		RunInput: ProbeInputRunnerWithEnv(originEnv),
		RunEnv:   ProbeEnvRunnerWithEnv(originEnv),
	}
	scopedGetenv := b.launcherGetenv(getenv)
	for _, point := range slices.Sorted(maps.Keys(b.def.Hooks)) {
		hookName := b.def.Hooks[point]
		if checker, ok := lookupOriginReadyChecker(hookName); ok {
			if !checker(ctx, conn, scopedGetenv) {
				return false
			}
		}
	}
	if b.spec.OriginPaneEnv != "" {
		pane := scopedGetenv(b.spec.OriginPaneEnv)
		if pane == "" {
			return false
		}
		exists, err := b.ContainerExists(ctx, conn, Address{Container: pane, Pane: pane})
		if err != nil || !exists {
			return false
		}
	}
	return true
}

func ResolveSameFamilyBackground(originName string, windows bool, getenv func(string) string, lookPath func(string) (string, error)) (Backend, bool) {
	var owner *loadedDefinition
	for _, loaded := range activeDefinitions() {
		if _, ok := loaded.def.Launchers[originName]; ok {
			owner = loaded
			break
		}
	}
	if owner == nil {
		return nil, false
	}
	var ready []backgroundCandidate
	for _, candidate := range owner.backends {
		if candidate.Name() == originName {
			continue
		}
		program, ok := candidate.backgroundExecutable(windows, getenv, lookPath)
		if !ok {
			continue
		}
		ready = append(ready, backgroundCandidate{backend: candidate, program: program})
	}
	if len(ready) == 0 {
		return nil, false
	}
	slices.SortFunc(ready, func(a, b backgroundCandidate) int {
		return cmp.Or(cmp.Compare(autoPriority(b.backend), autoPriority(a.backend)), cmp.Compare(a.backend.Name(), b.backend.Name()))
	})
	for _, candidate := range ready {
		if candidate.backend.backgroundLiveReady(candidate.program, windows, getenv) {
			return candidate.backend, true
		}
	}
	return nil, false
}

type OriginSpaceCapturer func(ctx context.Context, conn Conn, getenv func(string) string) string

type OriginReadyChecker func(ctx context.Context, conn Conn, getenv func(string) string) bool

var originHooks struct {
	sync.RWMutex
	spaceCapturers map[string]OriginSpaceCapturer
	readyCheckers  map[string]OriginReadyChecker
}

func RegisterOriginSpaceCapturer(hookName string, fn OriginSpaceCapturer) {
	originHooks.Lock()
	defer originHooks.Unlock()
	if originHooks.spaceCapturers == nil {
		originHooks.spaceCapturers = map[string]OriginSpaceCapturer{}
	}
	if _, exists := originHooks.spaceCapturers[hookName]; exists {
		panic(fmt.Sprintf("terminal: origin space capturer %q registered twice", hookName))
	}
	originHooks.spaceCapturers[hookName] = fn
}

func RegisterOriginReadyChecker(hookName string, fn OriginReadyChecker) {
	originHooks.Lock()
	defer originHooks.Unlock()
	if originHooks.readyCheckers == nil {
		originHooks.readyCheckers = map[string]OriginReadyChecker{}
	}
	if _, exists := originHooks.readyCheckers[hookName]; exists {
		panic(fmt.Sprintf("terminal: origin ready checker %q registered twice", hookName))
	}
	originHooks.readyCheckers[hookName] = fn
}

func lookupOriginSpaceCapturer(hookName string) (OriginSpaceCapturer, bool) {
	originHooks.RLock()
	defer originHooks.RUnlock()
	fn, ok := originHooks.spaceCapturers[hookName]
	return fn, ok
}

func lookupOriginReadyChecker(hookName string) (OriginReadyChecker, bool) {
	originHooks.RLock()
	defer originHooks.RUnlock()
	fn, ok := originHooks.readyCheckers[hookName]
	return fn, ok
}

func SnapshotOriginSpace(ctx context.Context, backend Backend, lookPath func(string) (string, error), getenv func(string) string) string {
	declarative, ok := backend.(*DeclarativeBackend)
	if !ok {
		return ""
	}
	hookName := declarative.def.Hooks[HookPointPlaceContainer]
	if hookName == "" {
		return ""
	}
	capturer, ok := lookupOriginSpaceCapturer(hookName)
	if !ok {
		return ""
	}
	program := declarative.def.Binary
	if declarative.spec.Requires.Binary {
		if lookPath == nil {
			return ""
		}
		resolved, err := lookPath(declarative.def.Binary)
		if err != nil {
			return ""
		}
		program = resolved
	}
	if getenv == nil {
		getenv = process.Getenv
	}
	conn := Conn{Program: program, Run: ProbeRunner, RunInput: ProbeInputRunner, RunEnv: ProbeEnvRunner}
	space := strings.TrimSpace(capturer(ctx, conn, declarative.launcherGetenv(getenv)))
	if !ValidOriginSpace(space) {
		return ""
	}
	return space
}
