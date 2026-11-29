package worker

import (
	"context"
	"errors"
	"log/slog"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
)

// writeScanPath records the scan's PATH in the host record of home.
func writeScanPath(t *testing.T, home, path string) {
	t.Helper()
	if err := remote.UpdateHostRecord(home, func(r *remote.HostRecord) error {
		r.Scan = &remote.HostScan{Path: path}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// stubPlatformResolver makes kander worker resolve with a resolver that fails at once, so no
// login shell of the machine runs in a test.
func stubPlatformResolver(t *testing.T) {
	t.Helper()
	saved := platformResolver
	platformResolver = func() EnvironmentResolver {
		return func(context.Context, []string) (Resolution, error) {
			return Resolution{}, errors.New("no resolution in tests")
		}
	}
	t.Cleanup(func() { platformResolver = saved })
}

// posixEnv applies the POSIX rules on any platform, so the tests with POSIX paths pass on
// Windows too.
var posixEnv = envPlatform{separator: ":", isAbs: func(p string) bool { return strings.HasPrefix(p, "/") }, clean: path.Clean}

// windowsEnv applies the Windows rules on any platform: `;` lists, names and directories that
// ignore case, drive-letter absolute paths.
var windowsEnv = envPlatform{
	separator: ";",
	foldCase:  true,
	isAbs: func(p string) bool {
		return len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') || strings.HasPrefix(p, `\\`)
	},
	clean: func(p string) string {
		p = strings.ReplaceAll(p, "/", `\`)
		if len(p) > 3 {
			p = strings.TrimRight(p, `\`)
		}
		return p
	},
}

func value(t *testing.T, env []string, name string, fold bool) (string, bool) {
	t.Helper()
	return lookupEnv(env, name, fold)
}

func requireValue(t *testing.T, env []string, name, want string) {
	t.Helper()
	if got, ok := value(t, env, name, false); !ok || got != want {
		t.Fatalf("%s = %q (present %v), want %q in %v", name, got, ok, want, env)
	}
}

func requireAbsent(t *testing.T, env []string, names ...string) {
	t.Helper()
	for _, name := range names {
		if got, ok := value(t, env, name, false); ok {
			t.Fatalf("%s=%q is in the base environment %v", name, got, env)
		}
	}
}

func TestResolvedUserVariablesEnterTheBase(t *testing.T) {
	resolved := []string{"PATH=/a", "ANDROID_HOME=/x", "DSH_HOME=/x", "HC_SOCKET=/hc.sock", "HC_SESSION=work", "HERDR_SOCKET_PATH=/herdr.sock", "GITHUB_TOKEN=t"}
	for _, managed := range []bool{true, false} {
		base := baseFromResolution(posixEnv, resolved, []string{"PATH=/usr/bin"}, "", managed)
		requireValue(t, base, "ANDROID_HOME", "/x")
		requireValue(t, base, "DSH_HOME", "/x")
		requireValue(t, base, "HC_SOCKET", "/hc.sock")
		requireValue(t, base, "HC_SESSION", "work")
		requireValue(t, base, "HERDR_SOCKET_PATH", "/herdr.sock")
		requireValue(t, base, "GITHUB_TOKEN", "t")
	}
}

func TestResolvedExcludedVariablesStayOut(t *testing.T) {
	resolved := []string{"PATH=/a"}
	var names []string
	for _, name := range []string{"TERM", "PWD", "TMUX", "TMUX_PANE", "HC_TERMINAL_ID", "HERDR_PANE_ID", "LUVUS_ENV", "DISPLAY", "SSH_AUTH_SOCK", "STARSHIP_SHELL", "CLAUDECODE", "KANDER_ENV_MARK", "KANDER_RESOLVING_ENVIRONMENT", "VIRTUAL_ENV", "CONDA_PREFIX", "NVM_BIN", "PYENV_VERSION"} {
		resolved = append(resolved, name+"=resolved")
		names = append(names, name)
	}
	requireAbsent(t, baseFromResolution(posixEnv, resolved, []string{"PATH=/usr/bin"}, "", true), names...)
}

func TestManagedServiceEnvironment(t *testing.T) {
	service := []string{"PATH=/usr/bin", "TMUX=/tmp/t,1,0", "HC_TERMINAL_ID=t1", "VIRTUAL_ENV=/v", "SSH_AUTH_SOCK=/a", "KANDER_CLIENT_HOME=/home/c", "DISPLAY=:0"}
	resolved := []string{"PATH=/a", "SSH_AUTH_SOCK=/b"}
	base := baseFromResolution(posixEnv, resolved, service, "", true)
	requireAbsent(t, base, "TMUX", "HC_TERMINAL_ID", "VIRTUAL_ENV")
	requireValue(t, base, "SSH_AUTH_SOCK", "/a")
	requireValue(t, base, "KANDER_CLIENT_HOME", "/home/c")
	requireValue(t, base, "DISPLAY", ":0")
	fallback, _ := fallbackBase(posixEnv, service, "/scan", true)
	requireAbsent(t, fallback, "TMUX", "HC_TERMINAL_ID", "VIRTUAL_ENV")
	requireValue(t, fallback, "SSH_AUTH_SOCK", "/a")
}

func TestUnmanagedServiceEnvironment(t *testing.T) {
	service := []string{
		"PATH=/usr/bin", "SSH_AUTH_SOCK=/a", "DISPLAY=:0", "TMUX_PANE=%3", "HC_TERMINAL_ID=t1",
		"HC_SOCKET=/hc.sock", "HC_SESSION=svc", "HERDR_SOCKET_PATH=/herdr.sock", "TMUX=/tmp/t,1,0", "KANDER_CLIENT_HOME=/home/c",
	}
	base := baseFromResolution(posixEnv, []string{"PATH=/a"}, service, "", false)
	requireAbsent(t, base, "SSH_AUTH_SOCK", "DISPLAY", "TMUX_PANE", "HC_TERMINAL_ID")
	requireValue(t, base, "HC_SOCKET", "/hc.sock")
	requireValue(t, base, "HC_SESSION", "svc")
	requireValue(t, base, "HERDR_SOCKET_PATH", "/herdr.sock")
	requireValue(t, base, "TMUX", "/tmp/t,1,0")
	requireValue(t, base, "KANDER_CLIENT_HOME", "/home/c")
	// A value the resolution has wins over the worker's own.
	base = baseFromResolution(posixEnv, []string{"PATH=/a", "HC_SESSION=resolved"}, service, "", false)
	requireValue(t, base, "HC_SESSION", "resolved")
	fallback, _ := fallbackBase(posixEnv, service, "", false)
	requireAbsent(t, fallback, "SSH_AUTH_SOCK", "DISPLAY", "TMUX_PANE", "HC_TERMINAL_ID")
	requireValue(t, fallback, "TMUX", "/tmp/t,1,0")
}

func TestBasePathOrder(t *testing.T) {
	base := baseFromResolution(posixEnv, []string{"PATH=/r1:/r2:relative::/shared/"}, []string{"PATH=/s1:/r1:/shared"}, "/scan:/r2:/scan2", true)
	requireValue(t, base, "PATH", "/r1:/r2:/shared/:/scan:/scan2:/s1")
	fallback, source := fallbackBase(posixEnv, []string{"PATH=/s1:/scan"}, "/scan:/scan2", true)
	if source != envSourceScanPath {
		t.Fatalf("source %s", source)
	}
	requireValue(t, fallback, "PATH", "/scan:/scan2:/s1")
	inherited, source := fallbackBase(posixEnv, []string{"PATH=/s1"}, "", true)
	if source != envSourceInherited {
		t.Fatalf("source %s", source)
	}
	requireValue(t, inherited, "PATH", "/s1")
}

func TestWindowsRules(t *testing.T) {
	registry := []string{`=C:=C:\Users\u`, `Path=C:\Windows;c:\tools\`, "ANDROID_HOME=C:\\sdk", "WT_SESSION=x"}
	service := []string{`PATH=C:\Tools;D:\old`, "STALE=1", "KANDER_CLIENT_HOME=C:\\c", `=D:=D:\`}
	base := baseFromResolution(windowsEnv, registry, service, `C:\scan;c:\windows`, true)
	requireAbsent(t, base, "STALE", "WT_SESSION", "PATH")
	for _, entry := range base {
		if strings.HasPrefix(entry, "=") {
			t.Fatalf("%s reached the base environment", entry)
		}
	}
	// Path and PATH are one variable: the registry's spelling stays, the lists merge.
	requireValue(t, base, "Path", `C:\Windows;c:\tools\;C:\scan;D:\old`)
	requireValue(t, base, "ANDROID_HOME", `C:\sdk`)
	requireValue(t, base, "KANDER_CLIENT_HOME", `C:\c`)
}

func TestRegistryResolverFailureFallsBackToTheScan(t *testing.T) {
	h := newHarness(t)
	writeScanPath(t, h.home, `C:\scan`)
	sink := &logSink{}
	o := h.workerOptions()
	o.Logger = slog.New(slog.NewJSONHandler(sink, nil))
	o.ResolveEnvironment = registryResolver(func() ([]string, error) { return nil, errors.New("CreateEnvironmentBlock failed") })
	t.Cleanup(func() { process.SetBaseEnvironment(nil) })
	env := newEnvironment(o, windowsEnv)
	env.resolve(t.Context())
	if env.state.source != envSourceScanPath || !strings.Contains(env.state.errText, "CreateEnvironmentBlock failed") {
		t.Fatalf("state %+v", env.state)
	}
	// A registry environment without Path is no result either.
	o.ResolveEnvironment = registryResolver(func() ([]string, error) { return []string{"A=1"}, nil })
	if _, err := o.ResolveEnvironment(t.Context(), nil); err == nil {
		t.Fatal("a registry environment without Path resolved")
	}
	o.ResolveEnvironment = registryResolver(func() ([]string, error) { return []string{"Path=C:\\x"}, nil })
	if r, err := o.ResolveEnvironment(t.Context(), nil); err != nil || r.Source != envSourceUserRegistry {
		t.Fatalf("resolution %+v, %v", r, err)
	}
}

func TestParseEnvDump(t *testing.T) {
	const mark = "0123abcd"
	m := "\x00" + mark + "\x00"
	for _, tc := range []struct {
		name string
		out  string
		ok   bool
	}{
		{"text before the first mark", "welcome to the shell" + m + "PATH=/a\x00A=1\x00" + m + "tail", true},
		{"no second mark", m + "PATH=/a\x00", false},
		{"no mark", "PATH=/a\x00", false},
		{"no PATH", m + "A=1\x00" + m, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, err := parseEnvDump([]byte(tc.out), mark)
			if (err == nil) != tc.ok {
				t.Fatalf("env %v, err %v", env, err)
			}
			if tc.ok && !slices.Equal(env, []string{"PATH=/a", "A=1"}) {
				t.Fatalf("env %v", env)
			}
		})
	}
	env, err := parseEnvDump([]byte(m+"PATH=/a\x00=bad\x00noequals\x00\x00B=x=y\x00"+m), mark)
	if err != nil || !slices.Equal(env, []string{"PATH=/a", "B=x=y"}) {
		t.Fatalf("env %v, err %v", env, err)
	}
}

func TestEnvErrorSummary(t *testing.T) {
	got := envErrorSummary("line one\nline\ttwo\x1b[31m" + strings.Repeat("é", 400))
	if len(got) > envErrorLimit {
		t.Fatalf("%d bytes", len(got))
	}
	for _, r := range got {
		if r < 0x20 || r == 0x7f {
			t.Fatalf("control character in %q", got)
		}
	}
	if !strings.HasPrefix(got, "line one line two [31m") {
		t.Fatalf("summary %q", got)
	}
}

// The kander start of an order keeps the PATH of a base environment a resolution or the
// interactive snapshot produced and uses the scan's PATH otherwise.
func TestStartEnvironmentPathFollowsTheSource(t *testing.T) {
	record := remote.HostRecord{Scan: &remote.HostScan{Path: "/scanned/bin"}}
	base := []string{"PATH=/login/bin:/scanned/bin", "ANDROID_HOME=/x", "KANDER_MANAGED=1"}
	for _, tc := range []struct{ source, path string }{
		{envSourceLoginShell, "/login/bin:/scanned/bin"},
		{envSourceUserRegistry, "/login/bin:/scanned/bin"},
		{envSourceSnapshot, "/login/bin:/scanned/bin"},
		{envSourceScanPath, "/scanned/bin"},
		{envSourceInherited, "/scanned/bin"},
	} {
		env := startEnvironment("/client/home", "so-1", record, remote.ProjectScan{}, base, tc.source)
		requireValue(t, env, "PATH", tc.path)
		requireValue(t, env, "ANDROID_HOME", "/x")
		requireAbsent(t, env, "KANDER_MANAGED")
	}
}
