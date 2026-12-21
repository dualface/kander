package terminal

import (
	"cmp"
	"math"
	"slices"
	"sync"

	"github.com/dualface/kander/v2/internal/config"
)

const Auto = "auto"

var registry struct {
	sync.RWMutex
	order    []string
	backends map[string]Backend
}

func init() {
	config.RegisterLauncherNames(Auto)
}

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

func lookupGoBackend(name string) (Backend, bool) {
	registry.RLock()
	defer registry.RUnlock()
	backend, ok := registry.backends[name]
	return backend, ok
}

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

func Backends() []Backend {
	registry.RLock()
	out := make([]Backend, 0, len(registry.order))
	for _, name := range registry.order {
		out = append(out, registry.backends[name])
	}
	registry.RUnlock()
	return append(out, definitionBackends()...)
}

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

type autoPrioritizer interface {
	AutoPriority() int
}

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

func autoPriority(backend Backend) int {
	if prioritized, ok := backend.(autoPrioritizer); ok {
		return prioritized.AutoPriority()
	}
	return math.MaxInt
}

func SupportsPlatform(backend Backend, windows bool) bool {
	if declarative, ok := backend.(*DeclarativeBackend); ok {
		return declarative.supportsPlatform(windows)
	}
	return !windows || !backend.Capabilities().POSIXOnly
}

func HasCapability(name string, has func(Capabilities) bool) bool {
	backend, ok := Lookup(name)
	return ok && has(backend.Capabilities())
}

func FindBackend(match func(Capabilities) bool) (Backend, bool) {
	for _, backend := range Backends() {
		if match(backend.Capabilities()) {
			return backend, true
		}
	}
	return nil, false
}

func AddressFreeBackend() (Backend, bool) {
	return FindBackend(func(c Capabilities) bool { return c.AgentIdentity && !c.ProgramStatus })
}

func backgroundBackends(windows bool, getenv func(string) string, lookPath func(string) (string, error)) []*DeclarativeBackend {
	var ready []*DeclarativeBackend
	for _, backend := range Backends() {
		declarative, ok := backend.(*DeclarativeBackend)
		if !ok || !declarative.backgroundReady(windows, getenv, lookPath) {
			continue
		}
		ready = append(ready, declarative)
	}
	return ready
}

func BackgroundLaunchers(windows bool, getenv func(string) string, lookPath func(string) (string, error)) []string {
	var names []string
	for _, backend := range backgroundBackends(windows, getenv, lookPath) {
		names = append(names, backend.Name())
	}
	slices.Sort(names)
	return names
}

func ResolveBackground(windows bool, getenv func(string) string, lookPath func(string) (string, error)) (Backend, bool) {
	ready := backgroundBackends(windows, getenv, lookPath)
	if len(ready) == 0 {
		return nil, false
	}
	slices.SortFunc(ready, func(a, b *DeclarativeBackend) int {
		return cmp.Or(cmp.Compare(autoPriority(b), autoPriority(a)), cmp.Compare(a.Name(), b.Name()))
	})
	return ready[0], true
}
