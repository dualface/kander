// Package testkit provides cross-platform standard-library test fixtures for
// Kander tests. It depends only on the Go standard library and
// internal/testassert so every internal package can import it without cycles.
//
// Language isolation stays in internal/i18n/langtest, and fake terminal
// executables stay in internal/terminal/terminaltest.
package testkit

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

// IsolatedHome creates a temporary home directory, points POSIX, XDG, Windows,
// and KANDER_CLIENT_HOME variables at it via tb.Setenv, and unsets ambient
// Kander execution and configuration overrides.
func IsolatedHome(tb testing.TB) string {
	tb.Helper()
	home := tb.TempDir()
	env := map[string]string{
		"HOME":               home,
		"XDG_CONFIG_HOME":    filepath.Join(home, ".config"),
		"XDG_DATA_HOME":      filepath.Join(home, ".local", "share"),
		"XDG_STATE_HOME":     filepath.Join(home, ".local", "state"),
		"XDG_CACHE_HOME":     filepath.Join(home, ".cache"),
		"KANDER_CLIENT_HOME": filepath.Join(home, ".local", "share", "kander", "client"),
		"USERPROFILE":        home,
		"APPDATA":            filepath.Join(home, "AppData", "Roaming"),
		"LOCALAPPDATA":       filepath.Join(home, "AppData", "Local"),
	}
	for k, v := range env {
		tb.Setenv(k, v)
	}
	for _, k := range []string{
		"KANDER_CONFIG",
		"KANDER_EXECUTION_ID",
		"KANDER_COORDINATOR_EXECUTION_ID",
		"KANDER_START_ORDER",
	} {
		unsetEnv(tb, k)
	}
	return home
}

func unsetEnv(tb testing.TB, key string) {
	tb.Helper()
	tb.Setenv(key, "")
	testassert.NoErr(tb, os.Unsetenv(key), "unset %s", key)
}

// WriteFile creates parent directories and writes content to path.
func WriteFile(tb testing.TB, path, content string) {
	tb.Helper()
	testassert.NoErr(tb, os.MkdirAll(filepath.Dir(path), 0o755), "mkdir %s", filepath.Dir(path))
	testassert.NoErr(tb, os.WriteFile(path, []byte(content), 0o644), "write %s", path)
}

// ReadFile reads path and returns its contents as a string.
func ReadFile(tb testing.TB, path string) string {
	tb.Helper()
	data, err := os.ReadFile(path)
	return string(testassert.Must(tb, data, err, "read %s", path))
}

// ReadJSON reads path and unmarshals its JSON content into a value of type T.
func ReadJSON[T any](tb testing.TB, path string) T {
	tb.Helper()
	data, err := os.ReadFile(path)
	testassert.NoErr(tb, err, "read %s", path)
	var out T
	testassert.NoErr(tb, json.Unmarshal(data, &out), "unmarshal %s", path)
	return out
}

// MarshalJSON marshals v to JSON bytes and fails the test on error.
func MarshalJSON(tb testing.TB, v any) []byte {
	tb.Helper()
	data, err := json.Marshal(v)
	return testassert.Must(tb, data, err, "marshal json")
}

// UnmarshalJSON unmarshals data into a value of type T and fails the test on error.
func UnmarshalJSON[T any](tb testing.TB, data []byte) T {
	tb.Helper()
	var out T
	testassert.NoErr(tb, json.Unmarshal(data, &out), "unmarshal json")
	return out
}

// WriteJSON marshals v as indented JSON and writes it to path.
func WriteJSON(tb testing.TB, path string, v any) {
	tb.Helper()
	raw, err := json.MarshalIndent(v, "", "  ")
	data := testassert.Must(tb, raw, err, "marshal json %s", path)
	data = append(data, '\n')
	testassert.NoErr(tb, os.MkdirAll(filepath.Dir(path), 0o755), "mkdir %s", filepath.Dir(path))
	testassert.NoErr(tb, os.WriteFile(path, data, 0o644), "write %s", path)
}

// ConfigOption customizes WriteConfig.
type ConfigOption func(*configOpts)

type configOpts struct {
	setEnv bool
}

// SetConfigEnv sets KANDER_CONFIG to the written configuration file path via tb.Setenv.
func SetConfigEnv() ConfigOption {
	return func(o *configOpts) { o.setEnv = true }
}

// WriteConfig writes a JSON configuration file using only the standard library
// (never importing internal/config). When cfg is a string or []byte, its bytes
// are written verbatim; otherwise cfg is marshaled as indented JSON.
func WriteConfig(tb testing.TB, path string, cfg any, opts ...ConfigOption) {
	tb.Helper()
	var o configOpts
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	var data []byte
	switch v := cfg.(type) {
	case string:
		data = []byte(v)
	case []byte:
		data = v
	default:
		raw, err := json.MarshalIndent(v, "", "  ")
		data = testassert.Must(tb, raw, err, "marshal config %s", path)
		data = append(data, '\n')
	}
	testassert.NoErr(tb, os.MkdirAll(filepath.Dir(path), 0o755), "mkdir %s", filepath.Dir(path))
	testassert.NoErr(tb, os.WriteFile(path, data, 0o600), "write config %s", path)
	if o.setEnv {
		tb.Setenv("KANDER_CONFIG", path)
	}
}

// WriteExecutable writes an executable script into dir and returns its path.
// On Windows, a name without an extension receives the .cmd suffix.
func WriteExecutable(tb testing.TB, dir, name, script string) string {
	tb.Helper()
	testassert.NoErr(tb, os.MkdirAll(dir, 0o755), "mkdir %s", dir)
	if runtime.GOOS == "windows" && filepath.Ext(name) == "" {
		name += ".cmd"
	}
	path := filepath.Join(dir, name)
	testassert.NoErr(tb, os.WriteFile(path, []byte(script), 0o755), "write executable %s", path)
	return path
}

// SkipOnWindows skips the current test on Windows with an optional reason.
func SkipOnWindows(tb testing.TB, reason ...string) {
	tb.Helper()
	skipOnOS(tb, runtime.GOOS, reason...)
}

func skipOnOS(tb testing.TB, goos string, reason ...string) {
	tb.Helper()
	if goos != "windows" {
		return
	}
	if len(reason) > 0 && reason[0] != "" {
		tb.Skip(reason[0])
	}
	tb.Skip("POSIX-only test")
}

// NewJSONServer starts an httptest.Server whose responses default to
// application/json and registers tb.Cleanup(srv.Close).
func NewJSONServer(tb testing.TB, handler http.Handler) *httptest.Server {
	tb.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		handler.ServeHTTP(w, r)
	}))
	tb.Cleanup(srv.Close)
	return srv
}
