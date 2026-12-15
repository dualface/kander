package terminal

import (
	"cmp"
	"math"
	"slices"
	"sync"

	"github.com/dualface/kander/v2/internal/config"
)

// Auto is the launcher name resolved at start time rather than a backend.
const Auto = "auto"

var registry struct {
	sync.RWMutex
	order    []string
	backends map[string]Backend
}

func init() {
	config.RegisterLauncherNames(Auto)
}

// Register adds a backend and registers its launcher name with configuration
// validation. Registering the same name again replaces nothing and is a no-op.
func Register(backend Backend) {
	registry.Lock()
	defer registry.Unlock()
	if registry.backends == nil {
		registry.backends = map[string]Backend{}
	}
	name := backend.Name()
	if _, exists := registry.backends[name]; exists {
		return
	}
	registry.backends[name] = backend
	registry.order = append(registry.order, name)
	config.RegisterLauncherNames(name)
}

// lookupGoBackend returns a backend registered as Go code.
func lookupGoBackend(name string) (Backend, bool) {
	registry.RLock()
	defer registry.RUnlock()
	backend, ok := registry.backends[name]
	return backend, ok
}

// Lookup returns the backend of a launcher name: a Go backend, or a launcher
// of the active terminal definitions.
func Lookup(name string) (Backend, bool) {
	if backend, ok := lookupGoBackend(name); ok {
		return backend, true
	}
	for _, backend := range definitionBackends() {
		if backend.Name() == name {
			return backend, true
		}
	}
	return nil, false
}

// Backends returns the Go backends in registration order, followed by the
// launchers of the active definitions.
func Backends() []Backend {
	registry.RLock()
	out := make([]Backend, 0, len(registry.order))
	for _, name := range registry.order {
		out = append(out, registry.backends[name])
	}
	registry.RUnlock()
	return append(out, definitionBackends()...)
}

// ParseWindow finds the container backend that owns a WINDOW value.
func ParseWindow(value string) (Backend, Address, bool) {
	for _, backend := range Backends() {
		if !backend.Capabilities().Container {
			continue
		}
		if address, ok := backend.ParseAddress(value); ok {
			return backend, address, true
		}
	}
	return nil, Address{}, false
}

// autoPrioritizer is implemented by definition launchers.
type autoPrioritizer interface {
	AutoPriority() int
}

// ResolveAuto returns the backend auto resolution selects on this platform;
// ok is false when none applies. Go backends keep registration order and come
// first; definition launchers follow in descending auto_priority.
func ResolveAuto(windows bool, getenv func(string) string) (Backend, bool) {
	backends := Backends()
	slices.SortStableFunc(backends, func(a, b Backend) int { return cmp.Compare(autoPriority(b), autoPriority(a)) })
	for _, backend := range backends {
		if windows && backend.Capabilities().POSIXOnly {
			continue
		}
		if backend.AutoDetect(getenv) {
			return backend, true
		}
	}
	return nil, false
}

// autoPriority ranks Go backends above every definition launcher.
func autoPriority(backend Backend) int {
	if prioritized, ok := backend.(autoPrioritizer); ok {
		return prioritized.AutoPriority()
	}
	return math.MaxInt
}

// SupportsPlatform reports whether a definition launcher allows the platform
// (native Windows when windows is set, POSIX otherwise), by the rule Prepare
// applies to the active definition. For a Go backend it checks only POSIXOnly,
// so true does not mean that Prepare accepts: console refuses POSIX.
func SupportsPlatform(backend Backend, windows bool) bool {
	if declarative, ok := backend.(*DeclarativeBackend); ok {
		return declarative.supportsPlatform(windows)
	}
	return !windows || !backend.Capabilities().POSIXOnly
}

// HasCapability reports whether the named launcher has a capability; unknown
// names (including auto) have none.
func HasCapability(name string, has func(Capabilities) bool) bool {
	backend, ok := Lookup(name)
	return ok && has(backend.Capabilities())
}

// FindBackend returns the first registered backend whose capabilities match.
func FindBackend(match func(Capabilities) bool) (Backend, bool) {
	for _, backend := range Backends() {
		if match(backend.Capabilities()) {
			return backend, true
		}
	}
	return nil, false
}

// AddressFreeBackend is the backend that locates a session without a recorded
// WINDOW address (a pane override, or a card without WINDOW): the first one
// whose panes report agent identity by themselves. A program status backend
// is never chosen: its panes carry the session only in the marker Kander
// wrote at launch, which such a card never recorded.
func AddressFreeBackend() (Backend, bool) {
	return FindBackend(func(c Capabilities) bool { return c.AgentIdentity && !c.ProgramStatus })
}

// BackgroundLaunchers lists, in name order, the launchers a process without a
// terminal can start an agent with on this platform: a container launcher whose
// definition declares background, whose platform matches, whose required binary
// lookPath finds, and whose required variables getenv holds.
func BackgroundLaunchers(windows bool, getenv func(string) string, lookPath func(string) (string, error)) []string {
	var names []string
	for _, backend := range Backends() {
		declarative, ok := backend.(*DeclarativeBackend)
		if !ok || !declarative.backgroundReady(windows, getenv, lookPath) {
			continue
		}
		names = append(names, backend.Name())
	}
	slices.Sort(names)
	return names
}
