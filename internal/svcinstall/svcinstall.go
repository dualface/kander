package svcinstall

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
)

type Kind string

const (
	KindServer Kind = "server"
	KindWorker Kind = "worker"
)

var Kinds = []Kind{KindServer, KindWorker}

func ParseKind(name string) (Kind, bool) {
	switch Kind(name) {
	case KindServer, KindWorker:
		return Kind(name), true
	}
	return "", false
}

type Spec struct {
	Kind       Kind     `json:"kind"`
	Executable string   `json:"executable"`
	Args       []string `json:"args"`
	ClientHome string   `json:"client_home,omitempty"`
	WorkDir    string   `json:"work_dir"`
	LogPath    string   `json:"log"`
}

func (s Spec) Flag(name string) (string, bool) {
	for i, arg := range s.Args {
		if arg == name && i+1 < len(s.Args) {
			return s.Args[i+1], true
		}
	}
	return "", false
}

type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

const commandTimeout = 15 * time.Second

func runCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

func commandError(name string, args []string, output []byte, err error) error {
	text := strings.TrimSpace(string(output))
	if text == "" {
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, text)
}

type State struct {
	Loaded  bool   `json:"loaded"`
	Active  string `json:"active"`
	Running bool   `json:"running"`
}

var ErrProtocolStop = errors.New("the service manager does not stop this service")

type platform interface {
	name() string
	available(ctx context.Context) error
	location(k Kind) string
	render(s Spec) ([]byte, error)
	read(ctx context.Context, k Kind) (data []byte, found bool, err error)
	same(installed, rendered []byte) bool
	write(ctx context.Context, k Kind, data []byte) error
	start(ctx context.Context, k Kind) error
	stop(ctx context.Context, k Kind) error
	restart(ctx context.Context, k Kind) error
	remove(ctx context.Context, k Kind) error
	state(ctx context.Context, k Kind) (State, error)
}

var (
	overrideMu sync.Mutex
	override   platform
)

func current() platform {
	overrideMu.Lock()
	defer overrideMu.Unlock()
	if override != nil {
		return override
	}
	if testing.Testing() {
		return inert{}
	}
	if process.Packaged() {
		return msixPlatform{manager: defaultMSIXManager()}
	}
	return detect(runtime.GOOS, runCommand)
}

func CurrentMSIXManager() *MSIXManager {
	if mp, ok := current().(msixPlatform); ok {
		return mp.manager
	}
	return nil
}

func detect(goos string, run Runner) platform {
	home, _ := os.UserHomeDir()
	switch goos {
	case "linux":
		dir := os.Getenv("XDG_CONFIG_HOME")
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(home, ".config")
		}
		return systemd{dir: filepath.Join(dir, "systemd", "user"), run: run, user: currentUserName()}
	case "darwin":
		return launchd{dir: filepath.Join(home, "Library", "LaunchAgents"), uid: fmt.Sprint(os.Getuid()), run: run}
	case "windows":
		return nativeTasks(schtasks{run: run, user: currentUserName(), temp: os.TempDir()})
	}
	return unsupported{goos: goos}
}

type TestPlatform struct {
	GOOS      string
	Dir       string
	Run       Runner
	User, UID string
	Temp      string
}

func UseForTest(t testing.TB, p TestPlatform) {
	t.Helper()
	var chosen platform
	switch p.GOOS {
	case "linux":
		chosen = systemd{dir: p.Dir, run: p.Run, user: p.User}
	case "darwin":
		chosen = launchd{dir: p.Dir, uid: p.UID, run: p.Run}
	case "windows":
		chosen = schtasks{run: p.Run, user: p.User, temp: p.Temp}
	default:
		t.Fatalf("svcinstall: no test platform for %q", p.GOOS)
	}
	overrideMu.Lock()
	previous := override
	override = chosen
	overrideMu.Unlock()
	t.Cleanup(func() {
		overrideMu.Lock()
		override = previous
		overrideMu.Unlock()
	})
}

func UseMSIXForTest(t testing.TB, mgr *MSIXManager) {
	t.Helper()
	if mgr == nil {
		t.Fatal("svcinstall: UseMSIXForTest requires a non-nil MSIXManager")
	}
	overrideMu.Lock()
	previous := override
	override = msixPlatform{manager: mgr}
	overrideMu.Unlock()
	t.Cleanup(func() {
		overrideMu.Lock()
		override = previous
		overrideMu.Unlock()
	})
}

type inert struct{}

var errInert = errors.New("svcinstall: no service manager in a test binary")

func (inert) name() string                                     { return "none" }
func (inert) available(context.Context) error                  { return errInert }
func (inert) location(k Kind) string                           { return string(k) }
func (inert) render(Spec) ([]byte, error)                      { return nil, errInert }
func (inert) read(context.Context, Kind) ([]byte, bool, error) { return nil, false, nil }
func (inert) same([]byte, []byte) bool                         { return false }
func (inert) write(context.Context, Kind, []byte) error        { return errInert }
func (inert) start(context.Context, Kind) error                { return errInert }
func (inert) stop(context.Context, Kind) error                 { return errInert }
func (inert) restart(context.Context, Kind) error              { return errInert }
func (inert) remove(context.Context, Kind) error               { return errInert }
func (inert) state(context.Context, Kind) (State, error)       { return State{}, nil }

type unsupported struct{ goos string }

func (u unsupported) err() error                                       { return errors.New(config.Text("service.unsupported_os", u.goos)) }
func (u unsupported) name() string                                     { return "none" }
func (u unsupported) available(context.Context) error                  { return u.err() }
func (u unsupported) location(k Kind) string                           { return string(k) }
func (u unsupported) render(Spec) ([]byte, error)                      { return nil, u.err() }
func (u unsupported) read(context.Context, Kind) ([]byte, bool, error) { return nil, false, nil }
func (u unsupported) same([]byte, []byte) bool                         { return false }
func (u unsupported) write(context.Context, Kind, []byte) error        { return u.err() }
func (u unsupported) start(context.Context, Kind) error                { return u.err() }
func (u unsupported) stop(context.Context, Kind) error                 { return u.err() }
func (u unsupported) restart(context.Context, Kind) error              { return u.err() }
func (u unsupported) remove(context.Context, Kind) error               { return u.err() }
func (u unsupported) state(context.Context, Kind) (State, error)       { return State{}, nil }
