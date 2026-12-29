package svcinstall

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
)

type Installed struct {
	Kind     Kind
	Manager  string
	Location string
	Managed  bool
	Spec     Spec
}

func Manager() string { return current().name() }

const LoginManager = "windows-run"

func ManagerAt(location string) string {
	if strings.HasPrefix(location, `HKCU\`) {
		return LoginManager
	}
	return Manager()
}

func Location(k Kind) string { return current().location(k) }

func Available(ctx context.Context) error { return current().available(ctx) }

func Lookup(ctx context.Context, k Kind) (Installed, bool, error) {
	p := current()
	if mp, ok := p.(msixPlatform); ok {
		return mp.manager.LookupRole(ctx, k)
	}
	data, found, err := p.read(ctx, k)
	if err != nil || !found {
		return Installed{}, false, err
	}
	inst := Installed{Kind: k, Manager: p.name(), Location: p.location(k)}
	inst.Manager = ManagerAt(inst.Location)
	if m, ok := decodeMarker(data); ok && m.Kind == k {
		inst.Managed, inst.Spec = true, m.Spec
	}
	return inst, true, nil
}

type LoginOrphan struct {
	Installed
}

func (e *LoginOrphan) Error() string {
	return config.Text("service.login_orphan", e.Location, e.Kind)
}

func LookupForRemoval(ctx context.Context, k Kind) (Installed, bool, error) {
	inst, found, err := Lookup(ctx, k)
	var orphan *LoginOrphan
	if errors.As(err, &orphan) {
		return orphan.Installed, true, nil
	}
	return inst, found, err
}

func ManagedFor(ctx context.Context, k Kind) (Installed, bool, error) {
	home, err := config.ClientHome()
	if err != nil {
		return Installed{}, false, err
	}
	return ManagedForHome(ctx, k, home)
}

func ManagedForHome(ctx context.Context, k Kind, home string) (Installed, bool, error) {
	if process.Managed() {
		return Installed{}, false, nil
	}
	inst, found, err := Lookup(ctx, k)
	if err != nil || !found || !inst.Managed {
		return Installed{}, false, err
	}
	if !ServesHome(inst.Spec, home) {
		return Installed{}, false, nil
	}
	return inst, true, nil
}

func SpecHome(s Spec) (string, error) {
	if s.ClientHome != "" {
		return s.ClientHome, nil
	}
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		return "", err
	}
	return filepath.Join(paths.ShareDir, "client"), nil
}

func ServesHome(s Spec, home string) bool {
	own, err := SpecHome(s)
	return err == nil && samePath(own, home)
}

func ManagerStops() bool {
	return Manager() != "schtasks"
}

func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

type ForeignError struct{ Location string }

func (e *ForeignError) Error() string { return config.Text("service.foreign_definition", e.Location) }

type Prepared struct {
	Kind           Kind
	Location       string
	Found, Changed bool
	Previous       Spec
	PreviousSchema int
	data           []byte
}

func Prepare(ctx context.Context, s Spec) (Prepared, error) {
	p := current()
	data, err := p.render(s)
	if err != nil {
		return Prepared{}, err
	}
	installed, found, err := p.read(ctx, s.Kind)
	if err != nil {
		return Prepared{}, err
	}
	prepared := Prepared{Kind: s.Kind, Location: p.location(s.Kind), Found: found, Changed: true, data: data}
	if found {
		m, ok := decodeMarker(installed)
		if !ok || m.Kind != s.Kind {
			return Prepared{}, &ForeignError{Location: prepared.Location}
		}
		prepared.Previous, prepared.PreviousSchema, prepared.Changed = m.Spec, m.Schema, !p.same(installed, data)
	}
	return prepared, nil
}

func (p Prepared) Write(ctx context.Context) error {
	if p.data == nil {
		return errors.New("svcinstall: nothing prepared")
	}
	return current().write(ctx, p.Kind, p.data)
}

func Start(ctx context.Context, k Kind) error { return current().start(ctx, k) }

func Stop(ctx context.Context, k Kind) error { return current().stop(ctx, k) }

func Restart(ctx context.Context, k Kind) error { return current().restart(ctx, k) }

func Remove(ctx context.Context, k Kind) error { return current().remove(ctx, k) }

func StateOf(ctx context.Context, k Kind) (State, error) { return current().state(ctx, k) }

func Linger(ctx context.Context) (enabled, known, applies bool) {
	s, ok := current().(systemd)
	if !ok {
		return false, false, false
	}
	enabled, known = s.linger(ctx)
	return enabled, known, true
}

func LingerUser() string {
	if s, ok := current().(systemd); ok {
		return s.user
	}
	return ""
}
