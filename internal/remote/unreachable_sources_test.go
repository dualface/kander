package remote

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

// sourcesFixture pins English, points the scope file at a temporary config.json
// with scopeURL (no server key when empty), and returns a Git repository with a
// project overlay holding overlayURL (no overlay when empty).
func sourcesFixture(t *testing.T, scopeURL, overlayURL string) (scope, repo, overlay string) {
	t.Helper()
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv(config.EnvLang, "en")
	root := t.TempDir()
	scope = filepath.Join(root, "config.json")
	t.Setenv(config.EnvConfig, scope)
	doc := `{"schema_version":1}`
	if scopeURL != "" {
		doc = `{"schema_version":1,"server":{"url":"` + scopeURL + `"}}`
	}
	if err := os.WriteFile(scope, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	repo = filepath.Join(root, "repo")
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if overlayURL != "" {
		overlay = filepath.Join(repo, config.OverlayFilename)
		if err := os.WriteFile(overlay, []byte(`{"server":{"url":"`+overlayURL+`"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return scope, repo, overlay
}

func TestOpenNamesServerURLSourcesWhenLocalServerIsNotRunning(t *testing.T) {
	cfg, _, _, _ := serverGateFixture(t)
	serverTerminal = func() bool { return false }
	scope, repo, overlay := sourcesFixture(t, "http://lab5900:7979", cfg.Server.URL)
	_, err := OpenWith(t.Context(), cfg, repo, OpenOptions{})
	if err == nil {
		t.Fatal("open succeeded against a stopped server")
	}
	code, message := command.Describe(err)
	want := []string{
		"kander server start",
		"server.url in force: " + cfg.Server.URL + " (from the project config)",
		"  project config " + overlay + ": " + cfg.Server.URL,
		"  global config " + scope + ": http://lab5900:7979",
	}
	for _, part := range want {
		if !strings.Contains(err.Error(), part) || !strings.Contains(message, part) {
			t.Fatalf("missing %q:\nerror: %s\nmessage: %s", part, err, message)
		}
	}
	if code != CodeUnreachable {
		t.Fatalf("code=%s", code)
	}
}

func TestUnreachableTransportErrorNamesDefaultSources(t *testing.T) {
	scope, repo, _ := sourcesFixture(t, "", "")
	cause := &client.TransportError{Err: errors.New("dial tcp 192.0.2.1:7878: connect: connection refused")}
	err := unreachableWithSources(cause, config.DefaultConfig(), repo)
	if !client.IsUnreachable(err) {
		t.Fatalf("annotated error lost the transport failure: %v", err)
	}
	code, message := command.Describe(err)
	want := "cannot reach kander server: server unreachable: dial tcp 192.0.2.1:7878: connect: connection refused\n" +
		"server.url in force: " + config.DefaultServerURL + " (not configured, the default)\n" +
		"  project config: none\n" +
		"  global config " + scope + ": not set"
	if code != CodeUnreachable || message != want || err.Error() != want {
		t.Fatalf("code=%s\nmessage: %s\nerror: %s\nwant: %s", code, message, err, want)
	}
}

func TestOpenLeavesOtherErrorsUnchanged(t *testing.T) {
	_, repo, _ := sourcesFixture(t, "http://lab5900:7979", "")
	_, err := OpenWith(t.Context(), config.DefaultConfig(), repo, OpenOptions{})
	if err != ErrNotConfigured {
		t.Fatalf("err=%v", err)
	}
}
