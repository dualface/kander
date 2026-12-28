package svcinstall

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sync"

	"github.com/dualface/kander/v2/internal/fs"
)

var (
	msixRuntimeMu         sync.RWMutex
	registeredMSIXRuntime map[Kind]MSIXRoleRuntime
)

func RegisterMSIXRuntime(runtime map[Kind]MSIXRoleRuntime) {
	msixRuntimeMu.Lock()
	defer msixRuntimeMu.Unlock()
	registeredMSIXRuntime = maps.Clone(runtime)
}

func defaultMSIXManager() *MSIXManager {
	msixRuntimeMu.RLock()
	rt := maps.Clone(registeredMSIXRuntime)
	msixRuntimeMu.RUnlock()
	return &MSIXManager{Runtime: rt}
}

func (m *MSIXManager) WithRoleInstallLock(ctx context.Context, kind Kind, fn func() error) error {
	if _, ok := ParseKind(string(kind)); !ok {
		return &MSIXConfigError{Reason: fmt.Sprintf("unknown service role %q", kind)}
	}
	_, dir, err := m.ensureStateDir()
	if err != nil {
		return err
	}
	file, err := fs.OpenLockFile(dir, filepath.Join(dir, msixInstallLockName(kind)))
	if err != nil {
		return err
	}
	defer file.Close()
	lock, err := fs.LockExclusiveContext(ctx, file)
	if err != nil {
		return err
	}
	defer lock.Unlock()
	return fn()
}

func (m *MSIXManager) StoreLocation() (string, error) {
	_, dir, err := m.stateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, msixStoreFileName), nil
}

func (m *MSIXManager) BuildPreviewSpec(kind Kind, roles MSIXRoles) (Spec, error) {
	exe, err := m.executable()
	if err != nil {
		return Spec{}, err
	}
	defaultHome, err := m.defaultClientHome()
	if err != nil {
		return Spec{}, err
	}
	spec, ok, err := BuildMSIXRoleSpec(kind, roles, exe, defaultHome)
	if err != nil {
		return Spec{}, err
	}
	if !ok {
		return Spec{}, &MSIXConfigError{Reason: fmt.Sprintf("role %s was not materialized", kind)}
	}
	return spec, nil
}

func (m *MSIXManager) LookupRole(ctx context.Context, kind Kind) (Installed, bool, error) {
	if _, ok := ParseKind(string(kind)); !ok {
		return Installed{}, false, &MSIXConfigError{Reason: fmt.Sprintf("unknown service role %q", kind)}
	}
	pfn, dir, err := m.stateDir()
	if err != nil {
		return Installed{}, false, err
	}
	location := filepath.Join(dir, msixStoreFileName)
	if _, statErr := os.Stat(dir); os.IsNotExist(statErr) {
		return Installed{}, false, nil
	} else if statErr != nil {
		return Installed{}, false, statErr
	}
	store, found, err := readMSIXStoreFile(dir, pfn, m.taskID())
	if err != nil {
		return Installed{}, false, err
	}
	if !found || !store.Roles.Has(kind) {
		return Installed{}, false, nil
	}
	exe, err := m.executable()
	if err != nil {
		return Installed{}, false, err
	}
	defaultHome, err := m.defaultClientHome()
	if err != nil {
		return Installed{}, false, err
	}
	spec, ok, err := BuildMSIXRoleSpec(kind, store.Roles, exe, defaultHome)
	if err != nil || !ok {
		return Installed{}, false, err
	}
	return Installed{
		Kind:     kind,
		Manager:  MSIXManagerName,
		Location: location,
		Managed:  true,
		Spec:     spec,
	}, true, nil
}

type msixPlatform struct {
	manager *MSIXManager
}

var errMSIXDirectAPI = errors.New("svcinstall: MSIX services use MSIXManager directly")

func (msixPlatform) name() string { return MSIXManagerName }

func (m msixPlatform) available(context.Context) error {
	_, err := m.manager.packageFamilyName()
	return err
}

func (m msixPlatform) location(Kind) string {
	loc, err := m.manager.StoreLocation()
	if err != nil {
		return msixStoreFileName
	}
	return loc
}

func (msixPlatform) render(Spec) ([]byte, error)                      { return nil, errMSIXDirectAPI }
func (msixPlatform) read(context.Context, Kind) ([]byte, bool, error) { return nil, false, errMSIXDirectAPI }
func (msixPlatform) same([]byte, []byte) bool                         { return false }
func (msixPlatform) write(context.Context, Kind, []byte) error        { return errMSIXDirectAPI }

func (m msixPlatform) start(ctx context.Context, k Kind) error {
	_, err := m.manager.StartRole(ctx, k)
	return err
}

func (m msixPlatform) stop(ctx context.Context, k Kind) error {
	_, err := m.manager.StopRole(ctx, k)
	return err
}

func (m msixPlatform) restart(ctx context.Context, k Kind) error {
	if _, err := m.manager.StopRole(ctx, k); err != nil {
		return err
	}
	_, err := m.manager.StartRole(ctx, k)
	return err
}

func (m msixPlatform) remove(ctx context.Context, k Kind) error {
	_, err := m.manager.RemoveRole(ctx, k)
	return err
}

func (m msixPlatform) state(ctx context.Context, k Kind) (State, error) {
	st, err := m.manager.InspectRole(ctx, k)
	if err != nil {
		return State{}, err
	}
	if st.StartupError != "" {
		return State{Loaded: st.Registered, Active: string(st.StartupState)}, errors.New(st.StartupError)
	}
	return State{Loaded: st.Registered, Active: string(st.StartupState), Running: st.Running && st.Managed}, nil
}
